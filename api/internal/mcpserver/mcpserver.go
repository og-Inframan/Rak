// Package mcpserver is the MCP server RAK's planner agent calls through the
// agent gateway (docs/plans/rak-platform.md, C3): it knows the project by the
// conversation the gateway names in X-Inframan-Conversation.
//
// It is the Streamable HTTP transport, as little of it as serves: one POST a
// request, one JSON-RPC message in it, one JSON object back, and nothing kept
// between requests. A client that opens with initialize (OpenCode, the
// planner's harness, opens with 2025-11-25) is answered as its revision
// reads; an Mcp-Session-Id it sends is ignored, and a GET, for a stream, is
// 405, which a client takes as "no stream" and works on without. A request
// of the stateless revision (one that names its revision in _meta) is
// answered by that revision's rules too.
package mcpserver

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// ConversationHeader is where the agent gateway names the planner's
// conversation whose call it carries.
const ConversationHeader = "X-Inframan-Conversation"

// The protocol's revisions.
const (
	// versionHandshake is the newest revision that opens with initialize,
	// and the one a client asking for another is answered with.
	versionHandshake = "2025-11-25"
	// versionStateless is the first revision without a handshake.
	versionStateless = "2026-07-28"
	// metaProtocolVersion is where a stateless request names its revision.
	metaProtocolVersion = "io.modelcontextprotocol/protocolVersion"
	metaServerInfo      = "io.modelcontextprotocol/serverInfo"
)

var handshakeVersions = []string{versionHandshake, "2025-06-18", "2025-03-26"}

// JSON-RPC's error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeUnauthorized   = -32001
)

// maxBody is the most one request carries: a spec of 20,000 characters,
// escaped, with room.
const maxBody = 1 << 20

// The limits of the tools' inputs, in characters.
const (
	MaxTitle       = 120
	MaxSummary     = 600
	MaxMarkdown    = 20000
	MaxDescription = 4000
)

// NotOurs is every tool's answer to a call of a conversation RAK did not
// start.
const NotOurs = "This conversation is not one of RAK's."

var serverInfo = map[string]string{"name": "rak", "version": "1"}

// New is the server's handler, mounted at /mcp. token is the bearer token the
// gateway adds (the planner's mcp secret); "" accepts any caller (tests).
func New(st store.Store, token string) http.Handler {
	return &server{store: st, token: token, log: slog.Default()}
}

type server struct {
	store store.Store
	token string
	log   *slog.Logger
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type params struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Name            string          `json:"name"`
	Arguments       json.RawMessage `json:"arguments"`
	Meta            map[string]any  `json:"_meta"`
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		// No stream on GET, and no session to end with DELETE.
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, nil, codeInvalidRequest, "RAK's MCP server is called with POST")
		return
	}
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="rak"`)
		writeError(w, http.StatusUnauthorized, nil, codeUnauthorized, "RAK's MCP server takes its caller's bearer token")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, nil, codeInvalidRequest, "a request carries 1 MiB at most")
		return
	}
	if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '[' {
		writeError(w, http.StatusBadRequest, nil, codeInvalidRequest, "a batch is not taken: send one JSON-RPC message a request")
		return
	}
	var req rpcRequest
	if json.Unmarshal(body, &req) != nil {
		writeError(w, http.StatusBadRequest, nil, codeParseError, "the request is not one JSON-RPC message")
		return
	}
	var p params
	if len(req.Params) > 0 && string(req.Params) != "null" {
		if json.Unmarshal(req.Params, &p) != nil {
			writeError(w, http.StatusBadRequest, req.ID, codeInvalidRequest, "the request's params are not an object")
			return
		}
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeError(w, http.StatusBadRequest, req.ID, codeInvalidRequest, "the request is not a JSON-RPC 2.0 request")
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// notifications/initialized, and whatever else a client only says.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	version, _ := p.Meta[metaProtocolVersion].(string)
	stateless := version >= versionStateless || req.Method == "server/discover"

	switch req.Method {
	case "initialize":
		if stateless {
			break
		}
		writeResult(w, req.ID, false, map[string]any{
			"protocolVersion": handshakeVersion(p.ProtocolVersion),
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      serverInfo,
		})
		return
	case "ping":
		writeResult(w, req.ID, stateless, map[string]any{})
		return
	case "server/discover":
		writeResult(w, req.ID, true, map[string]any{
			"supportedVersions": append([]string{versionStateless}, handshakeVersions...),
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"ttlMs":             0,
			"cacheScope":        "private",
		})
		return
	case "tools/list":
		result := map[string]any{"tools": tools}
		if stateless {
			result["ttlMs"], result["cacheScope"] = 0, "private"
		}
		writeResult(w, req.ID, stateless, result)
		return
	case "tools/call":
		tool, ok := toolNamed(p.Name)
		if !ok {
			writeError(w, http.StatusOK, req.ID, codeInvalidParams, "Unknown tool: "+cleanName(p.Name))
			return
		}
		result := s.call(r.Context(), r.Header.Get(ConversationHeader), tool, p.Arguments)
		writeResult(w, req.ID, stateless, result)
		return
	}
	status := http.StatusOK
	if stateless {
		status = http.StatusNotFound
	}
	writeError(w, status, req.ID, codeMethodNotFound, "Method not found: "+cleanName(req.Method))
}

// authorized compares the bearer token in constant time.
func (s *server) authorized(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	auth := r.Header.Get("Authorization")
	got, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok {
		got = ""
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func handshakeVersion(asked string) string {
	for _, v := range handshakeVersions {
		if v == asked {
			return asked
		}
	}
	return versionHandshake
}

func cleanName(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func writeResult(w http.ResponseWriter, id json.RawMessage, stateless bool, result map[string]any) {
	if stateless {
		result["resultType"] = "complete"
		meta, _ := result["_meta"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		meta[metaServerInfo] = serverInfo
		result["_meta"] = meta
	}
	writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func writeError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeRPC(w, status, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func writeRPC(w http.ResponseWriter, status int, resp rpcResponse) {
	body, err := json.Marshal(resp)
	if err != nil {
		http.Error(w, "the answer could not be written", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// The tools.

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

var tools = []tool{
	{
		Name: "get_project",
		Description: "Reads the project this conversation is about: its name and status (chatting, spec_proposed, " +
			"building, live, changing or failed), its live address and any error, the newest spec you proposed " +
			"(version, title, summary, status), the newest build (status, stage, pull request, error) and the newest " +
			"change request. Call it first in a conversation, and whenever the customer asks how things stand.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	},
	{
		Name: "propose_spec",
		Description: "Proposes what to build: a title, a summary of a few sentences, and the full spec in Markdown, " +
			"which the builder reads as SPEC.md. It replaces the spec you proposed before. It builds nothing: the " +
			"customer reads it and presses Build it to start the build. Not for a live app: propose a change " +
			"with propose_change.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"title":{"type":"string","minLength":1,"maxLength":120,"description":"The app's name and what it is, on one line."},` +
			`"summary":{"type":"string","minLength":1,"maxLength":600,"description":"What the app does, in a few sentences the customer reads."},` +
			`"markdown":{"type":"string","minLength":1,"maxLength":20000,"description":"The whole spec, in Markdown: pages, data, who uses it and how."}},` +
			`"required":["title","summary","markdown"],"additionalProperties":false}`),
	},
	{
		Name: "get_build_status",
		Description: "Reads the project's newest build: its status (queued, running, succeeded or failed, or none), the " +
			"stage it is at, its last ten progress lines, the app's live address and any error, in words the " +
			"customer can read.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	},
	{
		Name: "propose_change",
		Description: "Proposes a change to the live app: what to change, in plain words the builder can act on. It " +
			"replaces the change you proposed before. It changes nothing: the customer reads it and accepts it to " +
			"start the change. Only for a live app.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"description":{"type":"string","minLength":1,"maxLength":4000,"description":"What to change and why, as the builder should read it."}},` +
			`"required":["description"],"additionalProperties":false}`),
	},
}

func toolNamed(name string) (tool, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return tool{}, false
}

// result is a tool call's answer: its JSON as text, or a sentence as an error.
func result(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return refusal("RAK could not write its answer.")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(raw)}},
		"structuredContent": v,
		"isError":           false,
	}
}

func refusal(sentence string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": sentence}},
		"isError": true,
	}
}

const unreadable = "RAK could not read the project just now. Try again in a moment."

func (s *server) call(ctx context.Context, conversation string, t tool, raw json.RawMessage) map[string]any {
	if conversation == "" {
		return refusal(NotOurs)
	}
	project, err := s.store.ProjectOfConversation(ctx, conversation)
	if errors.Is(err, store.ErrNotFound) {
		return refusal(NotOurs)
	}
	if err != nil {
		s.log.Error("mcp: the conversation's project could not be read", "err", err)
		return refusal(unreadable)
	}
	args := map[string]any{}
	if len(bytes.TrimSpace(raw)) > 0 && string(bytes.TrimSpace(raw)) != "null" {
		if json.Unmarshal(raw, &args) != nil {
			return refusal("The tool's arguments are not a JSON object.")
		}
	}
	switch t.Name {
	case "get_project":
		return s.getProject(ctx, project)
	case "get_build_status":
		return s.getBuildStatus(ctx, project)
	case "propose_spec":
		return s.proposeSpec(ctx, project, args)
	case "propose_change":
		return s.proposeChange(ctx, project, args)
	}
	return refusal("RAK has no such tool.")
}

// text is a string argument trimmed, or why it is refused.
func text(args map[string]any, name string, max int) (string, string) {
	v, ok := args[name]
	if !ok || v == nil {
		return "", name + " is required."
	}
	s, ok := v.(string)
	if !ok {
		return "", name + " must be text."
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", name + " is required."
	}
	if n := utf8.RuneCountInString(s); n > max {
		return "", name + " is at most " + strconv.Itoa(max) + " characters; this one is " + strconv.Itoa(n) + "."
	}
	return s, ""
}

// unexpected says the arguments name none but the tool's own.
func unexpected(args map[string]any, allowed ...string) string {
	for k := range args {
		known := false
		for _, a := range allowed {
			known = known || k == a
		}
		if !known {
			return "The tool takes no argument " + cleanName(k) + "."
		}
	}
	return ""
}

type projectView struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	LiveURL string `json:"live_url"`
	Error   string `json:"error"`
}

type specView struct {
	Version int    `json:"version"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

type buildView struct {
	Status string `json:"status"`
	Stage  string `json:"stage"`
	PRURL  string `json:"pr_url"`
	Error  string `json:"error"`
}

type changeView struct {
	Description string `json:"description"`
	Status      string `json:"status"`
}

// newestBuild is the project's build running or queued, else its newest.
func (s *server) newestBuild(ctx context.Context, projectID string) (store.Build, bool, error) {
	b, err := s.store.ActiveBuild(ctx, projectID)
	if err == nil {
		return b, true, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Build{}, false, err
	}
	builds, err := s.store.BuildsOf(ctx, projectID)
	if err != nil {
		return store.Build{}, false, err
	}
	var newest *store.Build
	for i := range builds {
		if newest == nil || builds[i].CreatedAt.After(newest.CreatedAt) {
			newest = &builds[i]
		}
	}
	if newest == nil {
		return store.Build{}, false, nil
	}
	return *newest, true, nil
}

func (s *server) getProject(ctx context.Context, p store.Project) map[string]any {
	out := map[string]any{"project": projectView{Name: p.Name, Status: string(p.Status), LiveURL: p.LiveURL, Error: p.Error}}
	spec, err := s.store.LatestSpec(ctx, p.ID)
	switch {
	case err == nil:
		out["spec"] = specView{Version: spec.Version, Title: spec.Title, Summary: spec.Summary, Status: string(spec.Status)}
	case !errors.Is(err, store.ErrNotFound):
		return refusal(unreadable)
	}
	b, ok, err := s.newestBuild(ctx, p.ID)
	if err != nil {
		return refusal(unreadable)
	}
	if ok {
		out["build"] = buildView{Status: string(b.Status), Stage: string(b.Stage), PRURL: b.PRURL, Error: b.Error}
	}
	ch, err := s.store.LatestChange(ctx, p.ID)
	switch {
	case err == nil:
		out["change"] = changeView{Description: ch.Description, Status: string(ch.Status)}
	case !errors.Is(err, store.ErrNotFound):
		return refusal(unreadable)
	}
	return result(out)
}

type eventView struct {
	At      string `json:"at"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

func (s *server) getBuildStatus(ctx context.Context, p store.Project) map[string]any {
	b, ok, err := s.newestBuild(ctx, p.ID)
	if err != nil {
		return refusal(unreadable)
	}
	out := map[string]any{"status": "none", "stage": "", "events": []eventView{}, "live_url": p.LiveURL, "error": p.Error}
	if !ok {
		return result(out)
	}
	events, err := s.store.BuildEvents(ctx, b.ID, 0)
	if err != nil {
		return refusal(unreadable)
	}
	if len(events) > 10 {
		events = events[len(events)-10:]
	}
	views := make([]eventView, 0, len(events))
	for _, e := range events {
		views = append(views, eventView{At: e.At.UTC().Format("2006-01-02T15:04:05Z"), Stage: string(e.Stage), Message: e.Message})
	}
	out["status"], out["stage"], out["events"] = string(b.Status), string(b.Stage), views
	if b.Error != "" {
		out["error"] = b.Error
	}
	return result(out)
}

func (s *server) proposeSpec(ctx context.Context, p store.Project, args map[string]any) map[string]any {
	if why := unexpected(args, "title", "summary", "markdown"); why != "" {
		return refusal(why)
	}
	title, why := text(args, "title", MaxTitle)
	if why != "" {
		return refusal(why)
	}
	summary, why := text(args, "summary", MaxSummary)
	if why != "" {
		return refusal(why)
	}
	markdown, why := text(args, "markdown", MaxMarkdown)
	if why != "" {
		return refusal(why)
	}
	switch p.Status {
	case store.ProjectBuilding:
		return refusal("The app is being built from the spec the customer accepted, so a new spec cannot be proposed now. Call get_build_status to follow it.")
	case store.ProjectLive, store.ProjectChanging:
		return refusal("The app is live, so its spec is not proposed again: propose what to change with propose_change.")
	}
	spec, err := s.store.ProposeSpec(ctx, p.ID, title, summary, markdown, nil)
	if errors.Is(err, store.ErrConflict) {
		return refusal("The spec could not be proposed while the project is " + string(p.Status) + ".")
	}
	if err != nil {
		s.log.Error("mcp: propose_spec", "err", err)
		return refusal("RAK could not keep the spec just now. Try again in a moment.")
	}
	return result(map[string]any{
		"spec_version": spec.Version,
		"note": "The spec is shown to the customer with a Build it button. Nothing is built until they press it: " +
			"tell them to read it and press Build it, or say what to change.",
	})
}

func (s *server) proposeChange(ctx context.Context, p store.Project, args map[string]any) map[string]any {
	if why := unexpected(args, "description"); why != "" {
		return refusal(why)
	}
	description, why := text(args, "description", MaxDescription)
	if why != "" {
		return refusal(why)
	}
	switch p.Status {
	case store.ProjectLive:
	case store.ProjectChanging:
		return refusal("A change to the app is being made now. Propose the next one once it is done: get_build_status follows it.")
	default:
		return refusal("A change is proposed only for a live app, and this one is " + string(p.Status) + ".")
	}
	ch, err := s.store.ProposeChange(ctx, p.ID, description)
	if errors.Is(err, store.ErrConflict) {
		return refusal("The change could not be proposed while the project is " + string(p.Status) + ".")
	}
	if err != nil {
		s.log.Error("mcp: propose_change", "err", err)
		return refusal("RAK could not keep the change just now. Try again in a moment.")
	}
	return result(map[string]any{
		"change_id": ch.ID,
		"note": "The change is shown to the customer to accept. Nothing changes until they accept it: tell them " +
			"to read it and accept it, or say what to change.",
	})
}
