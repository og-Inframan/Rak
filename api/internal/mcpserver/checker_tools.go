package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// RAK's checker's tools (docs/plans/haiku-checker.md): an agent of a
// project's builder application, checker-<slug>, reports a check of what was
// just released (rak_report_check) and an investigation of a reported bug
// (rak_report_investigation), the one RAK runs it for, which RAK knows by
// the run the gateway names; and, with the builders of an engine app, it
// fetches the engine to boot the app in its run (rak_engine_binary, which
// .rak/engine.sh calls a chunk at a time).

// EngineBinary is the engine's tools' binary (engine.Tools is one).
type EngineBinary interface {
	Binary(ctx context.Context, offset, length int64) (engine.BinaryChunk, error)
}

// checker is the slug of the app whose checker calls: the agent
// <slug>-builder/checker-<slug>; ok is false for any other caller.
func (c caller) checker() (slug string, ok bool) {
	app, service, found := strings.Cut(c.agent, "/")
	if !found {
		return "", false
	}
	slug, ok = template.CheckerOf(service)
	if !ok || app != template.BuilderApplication(slug) {
		return "", false
	}
	return slug, true
}

const engineBinarySchema = `{"type":"object","properties":{
"offset":{"type":"integer","minimum":0,"description":"Where in the gzip to read from: 0, then each answer's offset + length, until done."}},
"additionalProperties":false}`

// engineBinaryTool is the engine itself, for an engine app's builders and
// the checker: .rak/engine.sh reads it, never a person.
var engineBinaryTool = tool{
	Name: "engine_binary",
	Description: "Reads rak-engine itself, gzipped, a chunk of up to 4 MiB at a time as base64 (data, offset, length, " +
		"total, sha256, done), for `sh .rak/engine.sh start`, which calls it and boots the app on backend/app.yaml in your " +
		"run. Never call it yourself: run the script.",
	InputSchema: json.RawMessage(engineBinarySchema),
}

const reportCheckSchema = `{"type":"object","properties":{
"verdict":{"type":"string","enum":["pass","issues"],"description":"pass or issues in a verification run. Omit when preparing tests."},
"acceptance_test":{"type":"string","minLength":1,"maxLength":12000,"description":"In a test preparation run only: the executable POSIX shell acceptance test script."},
"acceptance_passed":{"type":"boolean","description":"In verification only: true after you ran the required acceptance suite and it passed."},
"design_reviewed":{"type":"boolean","description":"In verification only: true after comparing the required selected mockup and implemented home at both 390 and 1280 CSS pixels."},
"acceptance_fix":{"type":"string","minLength":1,"maxLength":12000,"description":"In verification only, where the acceptance script itself is wrong (not the app): the whole corrected POSIX shell script, starting #!/bin/sh, which you ran: the script as it was with only its wrong lines changed, never a placeholder or a new script. RAK keeps your last one as the step's tests from now on. Correct only the script's mistakes; never drop or loosen an assertion of what the step asks."},
"summary":{"type":"string","minLength":1,"maxLength":600,"description":"What you tried and what you found, in a line or two."},
"issues":{"type":"array","maxItems":8,"description":"With issues: each a thing broken or missing in this step, the most important first.","items":{"type":"object","properties":{
"what":{"type":"string","minLength":1,"maxLength":600,"description":"What is wrong, in a sentence."},
"where":{"type":"string","maxLength":300,"description":"The page's path, the route or the file."},
"reproduce":{"type":"string","maxLength":1200,"description":"The request or the steps that show it: what happens, and what should."}},
"required":["what"],"additionalProperties":false}}},
"additionalProperties":false}`

const reportInvestigationSchema = `{"type":"object","properties":{
"reproduced":{"type":"boolean","description":"Whether you saw the bug happen, in your run or on the live app."},
"cause":{"type":"string","maxLength":2000,"description":"Why it happens: the rule, access, flow, field or code, and how."},
"evidence":{"type":"array","maxItems":10,"items":{"type":"string","minLength":1,"maxLength":2000},"description":"What shows it: each a request and what it answered, or what a page showed."},
"fix_task":{"type":"string","maxLength":4000,"description":"The exact change that fixes it, for the builder: which file, what to change, and how to check it is fixed. Where not reproduced, your best lead."},
"summary":{"type":"string","minLength":1,"maxLength":2000,"description":"What you tried and found, in a line or two."}},
"required":["reproduced","summary"],"additionalProperties":false}`

// checkerTools are the checker's.
var checkerTools = []tool{
	{
		Name: "report_check",
		Description: "In a preparation run, report only acceptance_test, an executable shell script. " +
			"In a verification run, report the check of the step RAK just released: verdict pass, or issues " +
			"with each issue (what, where, how to reproduce). RAK hands the issues to the builder to fix. Only in a check: an " +
			"investigation reports with rak_report_investigation.",
		InputSchema: json.RawMessage(reportCheckSchema),
	},
	{
		Name: "report_investigation",
		Description: "Reports your investigation of a reported bug, once, at its end: whether you reproduced it, its cause, " +
			"the evidence that shows it (requests and their answers, what a page showed), and the exact fix task for the " +
			"builder. Only in an investigation: a check reports with rak_report_check.",
		InputSchema: json.RawMessage(reportInvestigationSchema),
	},
	engineBinaryTool,
}

// The checker's tools' refusals.
const (
	NotTheCheckers    = "rak_report_check and rak_report_investigation are RAK's checker's tools: RAK's checker of an app calls them, and no one else."
	CheckerToolsAlone = "You are RAK's checker: your tools are rak_report_check, rak_report_investigation and rak_engine_binary."
	noBinary          = "RAK's engine tools are not set up here, so the engine cannot be fetched: try the live app instead."
)

// isCheckerTool says a tool is the checker's report.
func isCheckerTool(t tool) bool { return t.Name == "report_check" || t.Name == "report_investigation" }

// argsOf is a call's arguments, or why they are refused.
func argsOf(raw json.RawMessage) (map[string]any, string) {
	args := map[string]any{}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && string(trimmed) != "null" {
		if json.Unmarshal(raw, &args) != nil {
			return nil, "The tool's arguments are not a JSON object."
		}
	}
	return args, ""
}

// checkerCall answers the checker of slug's call of t.
func (s *server) checkerCall(ctx context.Context, c caller, slug string, t tool, raw json.RawMessage) map[string]any {
	args, why := argsOf(raw)
	if why != "" {
		return refusal(why)
	}
	switch t.Name {
	case "engine_binary":
		return s.engineBinary(ctx, args)
	case "report_check":
		return s.reportCheck(ctx, c, slug, args)
	case "report_investigation":
		return s.reportInvestigation(ctx, c, slug, args)
	}
	return refusal(CheckerToolsAlone)
}

// engineBinary is a chunk of the engine's binary, as its tools serve it.
func (s *server) engineBinary(ctx context.Context, args map[string]any) map[string]any {
	if why := unexpected(args, "offset"); why != "" {
		return refusal(why)
	}
	var offset int64
	if v, ok := args["offset"]; ok {
		n, ok := v.(float64)
		if !ok || n < 0 || n != math.Trunc(n) || n > math.MaxInt32 {
			return refusal("offset is where to read from: 0, then each answer's offset + length.")
		}
		offset = int64(n)
	}
	bin, ok := s.opts.EngineTools.(EngineBinary)
	if !ok || s.opts.EngineTools == nil {
		return refusal(noBinary)
	}
	chunk, err := bin.Binary(ctx, offset, engine.MaxBinaryChunk)
	if err != nil {
		s.log.Warn("mcp: the engine's binary", "err", err)
		return refusal(engineUnreachable)
	}
	length := int64(len(chunk.Data))
	return result(map[string]any{
		"data": base64.StdEncoding.EncodeToString(chunk.Data), "offset": offset, "length": length,
		"total": chunk.Total, "sha256": chunk.SHA256, "done": offset+length >= chunk.Total,
	})
}

// waitRun waits RunWait for find to find what the run is of: a run's call
// can come before the orchestrator keeps its run.
func waitRun[T any](ctx context.Context, s *server, find func() (T, error)) (T, error) {
	deadline := s.opts.Now().Add(s.opts.RunWait)
	for {
		v, err := find()
		if !errors.Is(err, store.ErrNotFound) || !s.opts.Now().Before(deadline) {
			return v, err
		}
		if err := s.opts.Sleep(ctx, s.opts.TaskPoll); err != nil {
			var zero T
			return zero, store.ErrNotFound
		}
	}
}

// ofProject says the project projectID is the app of slug's.
func (s *server) ofProject(ctx context.Context, projectID, slug string) (bool, error) {
	p, err := s.store.Project(ctx, projectID)
	if err != nil {
		return false, err
	}
	return p.Slug == slug, nil
}

// textArg is args[name], a string of at most max characters, trimmed; ok
// false where it is something else. required refuses "".
func textArg(args map[string]any, name string, max int, required bool) (string, bool) {
	v, has := args[name]
	if !has || v == nil {
		return "", !required
	}
	s, ok := v.(string)
	s = strings.TrimSpace(s)
	if !ok || utf8.RuneCountInString(s) > max || (required && s == "") {
		return "", false
	}
	return s, true
}

// reportCheck keeps the checker's report of the check its run is.
func (s *server) reportCheck(ctx context.Context, c caller, slug string, args map[string]any) map[string]any {
	checks, ok := s.store.(store.CheckStore)
	if !ok {
		return refusal("RAK keeps no checks here: end the run with your summary.")
	}
	if _, preparing := args["acceptance_test"]; preparing {
		return s.reportAcceptance(ctx, checks, c, slug, args)
	}
	if why := unexpected(args, "verdict", "summary", "issues", "acceptance_passed", "design_reviewed", "acceptance_fix"); why != "" {
		return refusal(why)
	}
	verdict, _ := args["verdict"].(string)
	if verdict != store.VerdictPass && verdict != store.VerdictIssues {
		return refusal(`verdict is "pass" or "issues".`)
	}
	summary, ok := textArg(args, "summary", MaxSummary, true)
	if !ok {
		return refusal("summary is what you tried and found, a line or two of text, 600 characters at most.")
	}
	if why := markupProblem("summary", summary, "verdict", "issues"); why != "" {
		return refusal(why)
	}
	var issues []store.CheckIssue
	if raw, has := args["issues"]; has && raw != nil {
		list, ok := raw.([]any)
		if !ok || len(list) > buildtask.MaxCheckIssues {
			return refusal("issues is a list of eight at most: {\"what\", \"where\", \"reproduce\"} each.")
		}
		for i, v := range list {
			m, ok := v.(map[string]any)
			if !ok {
				return refusal("each issue is an object: {\"what\", \"where\", \"reproduce\"}.")
			}
			if why := unexpected(m, "what", "where", "reproduce"); why != "" {
				return refusal(strings.Replace(why, "The tool takes", "An issue takes", 1))
			}
			what, ok1 := textArg(m, "what", 600, true)
			where, ok2 := textArg(m, "where", 300, false)
			repro, ok3 := textArg(m, "reproduce", 1200, false)
			if !ok1 || !ok2 || !ok3 {
				return refusal("issue " + strconv.Itoa(i+1) + ": what is required (600 characters), where 300 at most, reproduce 1,200 at most.")
			}
			for _, f := range []struct{ name, text string }{{"what", what}, {"where", where}, {"reproduce", repro}} {
				path := "issues[" + strconv.Itoa(i) + "]." + f.name
				if why := markupProblem(path, f.text, "what", "where", "reproduce", "issues", "verdict"); why != "" {
					return refusal(why)
				}
			}
			issues = append(issues, store.CheckIssue{What: what, Where: where, Reproduce: repro})
		}
	}
	switch {
	case verdict == store.VerdictIssues && len(issues) == 0:
		return refusal("A verdict of issues lists them: each what is wrong, where and how to reproduce it.")
	case verdict == store.VerdictPass && len(issues) > 0:
		return refusal("A pass lists no issues: send verdict issues with them, or pass without.")
	}
	if c.run == "" {
		return refusal("RAK knows a check by its run, and this call names none.")
	}
	ck, err := waitRun(ctx, s, func() (store.Check, error) { return checks.CheckOfRun(ctx, c.run) })
	if errors.Is(err, store.ErrNotFound) {
		return refusal("This run is not a check of RAK's: an investigation reports with rak_report_investigation.")
	}
	if err != nil {
		s.log.Error("mcp: report_check: the run's check could not be read", "run", c.run, "err", err)
		return refusal(unreadable)
	}
	if mine, err := s.ofProject(ctx, ck.ProjectID, slug); err != nil || !mine {
		return refusal("This run is not a check of this app's.")
	}
	if ck.PreparesAcceptance() {
		return refusal("This is an acceptance preparation run: report only acceptance_test.")
	}
	if raw, has := args["acceptance_fix"]; has && raw != nil {
		if why := s.correctAcceptance(ctx, checks, ck, raw); why != "" {
			return refusal(why)
		}
	}
	if verdict == store.VerdictPass {
		reviewed, _ := args["design_reviewed"].(bool)
		if ck.DesignRequired && !reviewed {
			return refusal("Compare the selected design and the implemented home at phone and desktop widths and report design_reviewed: true with a pass, or report issues.")
		}
		suites, err := checks.ChecksOf(ctx, ck.ProjectID, store.AcceptanceSubject(ck.Subject))
		if err != nil {
			return refusal(unreadable)
		}
		passed, _ := args["acceptance_passed"].(bool)
		for _, suite := range suites {
			if suite.Status == store.CheckPassed && !passed {
				return refusal("Run the checker-written acceptance tests and report acceptance_passed: true with a pass, or report issues.")
			}
		}
	}
	if err := checks.ReportCheck(ctx, ck.ID, verdict, summary, issues); errors.Is(err, store.ErrConflict) {
		return refusal("RAK has this check's verdict already, and its check has ended: end the run with your summary.")
	} else if err != nil {
		s.log.Error("mcp: report_check: the report could not be kept", "check", ck.ID, "err", err)
		return refusal(unreadable)
	}
	return result(map[string]any{"kept": true, "next": "End the run with a line of what you tried and found."})
}

// correctAcceptance keeps the checker's correction of the acceptance tests
// of the step check ck is of, as their newest version (RAK puts it on the
// main branch), or says why not. The same script as the newest kept is kept
// once. A run keeps only its last correction: one it sent before is set
// aside, so a draft never stands as a version of the step's tests. And a
// correction keeps most of the script it corrects (correctsScript): a
// placeholder for the script, or one that rewrites it, is refused.
func (s *server) correctAcceptance(ctx context.Context, checks store.CheckStore, ck store.Check, raw any) string {
	script, ok := raw.(string)
	if !ok || !strings.HasPrefix(script, "#!/bin/sh\n") || strings.ContainsRune(script, 0) || len(script) > store.MaxAcceptanceTestSize {
		return "acceptance_fix is the whole corrected POSIX shell script, starting with #!/bin/sh (at most 12,000 characters)."
	}
	subject := store.AcceptanceSubject(ck.Subject)
	for try := 0; try < 3; try++ {
		suites, err := checks.ChecksOf(ctx, ck.ProjectID, subject)
		if err != nil {
			s.log.Error("mcp: report_check: the acceptance tests could not be read", "check", ck.ID, "err", err)
			return unreadable
		}
		base, newest := "", ""
		var drafts []store.Check
		for _, suite := range suites {
			if suite.Status != store.CheckPassed {
				continue
			}
			newest = suite.Summary
			if correctionOf(suite, ck) {
				drafts = append(drafts, suite)
			} else {
				base = suite.Summary
			}
		}
		if base == "" {
			return "This step has no acceptance tests of RAK's to correct: leave out acceptance_fix."
		}
		if newest == script+"\n" {
			return ""
		}
		if why := correctsScript(base, script); why != "" {
			return why
		}
		round := 1
		if len(suites) > 0 {
			round = suites[len(suites)-1].Round + 1
		}
		kept, err := checks.CreateCheck(ctx, store.Check{ProjectID: ck.ProjectID, BuildID: ck.BuildID, Seq: ck.Seq,
			Subject: subject, Round: round})
		if errors.Is(err, store.ErrConflict) {
			continue // another kept a version meanwhile: read them again
		}
		if err == nil {
			err = checks.ReportCheck(ctx, kept.ID, store.VerdictPass, script+"\n", nil)
		}
		if err == nil {
			err = checks.FinishCheck(ctx, kept.ID, store.CheckPassed, 0)
		}
		for _, draft := range drafts {
			if err == nil {
				err = checks.FinishCheck(ctx, draft.ID, store.CheckNoVerdict, 0)
			}
		}
		if err != nil {
			s.log.Error("mcp: report_check: the corrected acceptance tests could not be kept", "check", ck.ID, "err", err)
			return unreadable
		}
		s.log.Info("mcp: report_check: acceptance tests corrected", "check", ck.ID, "subject", subject, "round", round,
			"drafts_set_aside", len(drafts))
		return ""
	}
	return unreadable
}

// correctionOf is whether the kept version of the acceptance tests was a
// correction sent by the run of check ck: kept while ck ran, by no run of its
// own (RAK keeps a correction for the check that sent it).
func correctionOf(version, ck store.Check) bool {
	return version.RunID == "" && version.BuildID == ck.BuildID && version.Seq == ck.Seq &&
		!version.CreatedAt.Before(ck.CreatedAt)
}

// minKeptShare is the least share of the corrected script's lines a
// correction keeps as they were. A correction changes the lines that are
// wrong; a script that keeps less is a placeholder for it, or a rewrite.
const minKeptShare = 0.5

// correctsScript says why fix is no correction of script, or "": fix must
// keep at least minKeptShare of script's lines (its non-blank lines but the
// first, compared trimmed).
func correctsScript(script, fix string) string {
	lines := func(s string) []string {
		var out []string
		for i, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(l); i > 0 && l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	have := map[string]int{}
	for _, l := range lines(fix) {
		have[l]++
	}
	was := lines(script)
	kept := 0
	for _, l := range was {
		if have[l] > 0 {
			have[l]--
			kept++
		}
	}
	if len(was) == 0 || float64(kept) >= minKeptShare*float64(len(was)) {
		return ""
	}
	return fmt.Sprintf("acceptance_fix keeps %d of the %d lines of the script it corrects. Send the whole script, "+
		"as you ran it, with only its wrong lines changed: never a placeholder or a part of it, and never a new script.", kept, len(was))
}

func (s *server) reportAcceptance(ctx context.Context, checks store.CheckStore, c caller, slug string, args map[string]any) map[string]any {
	if why := unexpected(args, "acceptance_test"); why != "" {
		return refusal(why)
	}
	script, ok := textArg(args, "acceptance_test", store.MaxAcceptanceTestSize, true)
	if !ok || !strings.HasPrefix(script, "#!/bin/sh\n") || strings.ContainsRune(script, 0) {
		return refusal("acceptance_test must be a nonempty POSIX shell script starting with #!/bin/sh (at most 12,000 characters).")
	}
	if c.run == "" {
		return refusal("RAK knows an acceptance check by its run, and this call names none.")
	}
	ck, err := waitRun(ctx, s, func() (store.Check, error) { return checks.CheckOfRun(ctx, c.run) })
	if err != nil || !ck.PreparesAcceptance() {
		return refusal("This run is not an acceptance preparation run.")
	}
	if mine, err := s.ofProject(ctx, ck.ProjectID, slug); err != nil || !mine {
		return refusal("This run is not a check of this app's.")
	}
	if err := checks.ReportCheck(ctx, ck.ID, store.VerdictPass, script+"\n", nil); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return refusal("This acceptance preparation run has ended.")
		}
		s.log.Error("mcp: report acceptance: the script could not be kept", "check", ck.ID, "err", err)
		return refusal(unreadable)
	}
	return result(map[string]any{"kept": true, "next": "End the run with a brief summary."})
}

// reportInvestigation keeps the investigator's report of the investigation
// its run is.
func (s *server) reportInvestigation(ctx context.Context, c caller, slug string, args map[string]any) map[string]any {
	invs, ok := s.store.(store.InvestigationStore)
	if !ok {
		return refusal("RAK keeps no investigations here: end the run with your summary.")
	}
	if why := unexpected(args, "reproduced", "cause", "evidence", "fix_task", "summary"); why != "" {
		return refusal(why)
	}
	reproduced, ok := args["reproduced"].(bool)
	if !ok {
		return refusal("reproduced is true or false: whether you saw the bug happen.")
	}
	r := store.InvestigationReport{Reproduced: reproduced}
	r.Cause, _ = args["cause"].(string)
	r.FixTask, _ = args["fix_task"].(string)
	r.Summary, _ = args["summary"].(string)
	if raw, has := args["evidence"]; has && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return refusal("evidence is a list of strings: each a request and what it answered, or what a page showed.")
		}
		for _, v := range list {
			e, ok := v.(string)
			if !ok {
				return refusal("evidence is a list of strings: each a request and what it answered, or what a page showed.")
			}
			r.Evidence = append(r.Evidence, e)
		}
	}
	if why := reportMarkupProblem(r); why != "" {
		return refusal(why)
	}
	if why := store.ReportProblem(r); why != "" {
		return refusal(upperFirst(why) + ".")
	}
	if c.run == "" {
		return refusal("RAK knows an investigation by its run, and this call names none.")
	}
	inv, err := waitRun(ctx, s, func() (store.Investigation, error) { return invs.InvestigationOfRun(ctx, c.run) })
	if errors.Is(err, store.ErrNotFound) {
		return refusal("This run is not an investigation of RAK's: a check reports with rak_report_check.")
	}
	if err != nil {
		s.log.Error("mcp: report_investigation: the run's investigation could not be read", "run", c.run, "err", err)
		return refusal(unreadable)
	}
	if mine, err := s.ofProject(ctx, inv.ProjectID, slug); err != nil || !mine {
		return refusal("This run is not an investigation of this app's.")
	}
	if err := invs.ReportInvestigation(ctx, inv.ID, r); errors.Is(err, store.ErrConflict) {
		return refusal("RAK has this investigation's report already, and it has ended: end the run with your summary.")
	} else if err != nil {
		s.log.Error("mcp: report_investigation: the report could not be kept", "investigation", inv.ID, "err", err)
		return refusal(unreadable)
	}
	return result(map[string]any{"kept": true, "next": "End the run with a line of what you tried and found."})
}

// reportArgs are rak_report_investigation's arguments' names, whose closing
// tags in a text mark a call whose arguments ran into one another.
var reportArgs = []string{"reproduced", "cause", "evidence", "fix_task", "summary"}

// reportMarkupProblem is why an investigation's report is refused for the
// tool-call markup one of its texts holds, "" where none does.
func reportMarkupProblem(r store.InvestigationReport) string {
	for _, f := range []struct{ path, text string }{{"summary", r.Summary}, {"cause", r.Cause}, {"fix_task", r.FixTask}} {
		if why := markupProblem(f.path, f.text, reportArgs...); why != "" {
			return why
		}
	}
	for i, e := range r.Evidence {
		if why := markupProblem("evidence["+strconv.Itoa(i)+"]", e, reportArgs...); why != "" {
			return why
		}
	}
	return ""
}
