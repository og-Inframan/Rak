package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Fast2SMS's WhatsApp API, as its documentation says it (docs.fast2sms.com,
// read 2026-11-28; the pages are listed in docs/plans/whatsapp.md).
//
// Every request carries the account's API key in the Authorization header,
// as the rest of Fast2SMS's API does ("Authorization"), the same key RAK Kit
// sends codes with.
//
// Sending ("Send Session Message", META Format (Advanced), and "Send Template
// (with variable)"): POST /dev/whatsapp/{version}/{phone_number_id}/messages,
// whose body is Meta's Cloud API message as Meta writes it (messaging_product
// "whatsapp", recipient_type "individual", to, type, and the type's object):
// text, interactive (type button: up to 3 reply buttons; list; cta_url) and
// template (name, language.code, components of body parameters). version is
// v26.0, the docs' default. A message sent is answered as Meta answers one:
// {"messaging_product", "contacts": [{"input", "wa_id"}], "messages": [{"id",
// "message_status"}]}. Session messages are for the 24 hours after the
// person's last message ("Sends a session message within 24 hours of the
// user's reply"); outside them only a template may be sent.
//
// UNCONFIRMED: what a refusal of these looks like. The docs show no error
// answer for them; Fast2SMS's own API answers 400 or 401 with {"return":
// false, "status_code", "message"} ("Error Code List"), and Meta's is
// {"error": {"message", "code", ...}}. errorOf reads either, and any other
// body as Fast2SMS's words cut short.
//
// Marking a message read, with a typing indicator: the same endpoint, body
// {"messaging_product": "whatsapp", "status": "read", "message_id",
// "typing_indicator": {"type": "text"}} ("Typing_Indicator").
//
// The account's numbers: GET /dev/dlt_manager/whatsapp?type=number ("Get WABA
// & Template Details"), {"success": true, "data": [{"waba_id",
// "phone_number_id", "number", "verified_name", "connection_status", ...}]},
// and with type=template each number's "templates" ([{"template_name",
// "status", "language", "category", ...}]). Its example writes waba_id and
// phone_number_id as JSON numbers, its schema as strings: either is read.
//
// The limits of a message, as Meta's Cloud API documents them (read
// 2026-11-28, developers.facebook.com/docs/whatsapp/cloud-api/messages): a
// text body 4096 characters; reply buttons: up to 3, a title 20 characters,
// an ID 256, a body 1024, a footer 60; a list: a body 4096, its button 20,
// up to 10 rows across up to 10 sections, a row's title 24, its description
// 72, its ID 200, a section's title 24, a header and a footer 60.
// UNCONFIRMED: that Fast2SMS passes these on unchanged (its docs name the
// fields alone).

// Fast2SMSURL is Fast2SMS's API.
const Fast2SMSURL = "https://www.fast2sms.com"

// GraphVersion is the Cloud API version in the path of Fast2SMS's META
// format, its docs' default.
const GraphVersion = "v26.0"

// timeout is how long a request to Fast2SMS may take.
const timeout = 15 * time.Second

// Meta's limits of a message (above).
const (
	MaxText         = 4096
	MaxButtons      = 3
	MaxButtonTitle  = 20
	MaxButtonID     = 256
	MaxButtonsBody  = 1024
	MaxFooter       = 60
	MaxListBody     = 4096
	MaxListButton   = 20
	MaxListRows     = 10
	MaxRowTitle     = 24
	MaxRowDesc      = 72
	MaxRowID        = 200
	MaxSectionTitle = 24
	MaxCTADisplay   = 20
)

// Client is Fast2SMS's WhatsApp API. Its key is unexported and it never
// prints it: not in an error, not as a value.
type Client struct {
	// BaseURL is Fast2SMSURL, a test's server in tests.
	BaseURL string
	// Version is GraphVersion unless set.
	Version string
	// HTTP is held to timeout and follows no redirect.
	HTTP *http.Client
	key  string
}

// NewClient is a client of the Fast2SMS account whose API key is apiKey.
func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL: Fast2SMSURL,
		Version: GraphVersion,
		HTTP: &http.Client{
			Timeout: timeout,
			// A redirect is an answer that is not Fast2SMS's, and its next hop
			// would be sent the key.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		key: apiKey,
	}
}

// String, GoString and LogValue say where the client sends, never its key.
func (c Client) String() string       { return "Fast2SMS WhatsApp(" + c.BaseURL + ")" }
func (c Client) GoString() string     { return c.String() }
func (c Client) LogValue() slog.Value { return slog.StringValue(c.String()) }

// Message is a message to send: Meta's Cloud API body, without its
// messaging_product, recipient_type and to, which Send adds.
type Message struct {
	Type        string       `json:"type"`
	Text        *TextBody    `json:"text,omitempty"`
	Interactive *Interactive `json:"interactive,omitempty"`
	Template    *Template    `json:"template,omitempty"`
	Image       *ImageBody   `json:"image,omitempty"`
}

// ImageBody is a picture WhatsApp fetches from its link (a JPEG or a PNG of
// 5 MB at most, at a public HTTPS address), with a caption under it (Meta's
// "image": {"link", "caption"}; a caption is 1024 characters at most).
type ImageBody struct {
	Link    string `json:"link"`
	Caption string `json:"caption,omitempty"`
}

// MaxCaption is the longest a picture's caption is.
const MaxCaption = 1024

// ImageMessage is a picture with a caption under it.
func ImageMessage(link, caption string) Message {
	return Message{Type: "image", Image: &ImageBody{Link: link, Caption: cutRunes(caption, MaxCaption)}}
}

// Kind is the message's kind as RAK keeps it: text, buttons, picture (a
// picture with buttons under it), list, cta or template.
func (m Message) Kind() string {
	if m.Interactive != nil {
		switch m.Interactive.Type {
		case "button":
			if h := m.Interactive.Header; h != nil && h.Type == "image" {
				return "picture"
			}
			return "buttons"
		case "cta_url":
			return "cta"
		}
		return m.Interactive.Type
	}
	return m.Type
}

type TextBody struct {
	Body       string `json:"body"`
	PreviewURL bool   `json:"preview_url"`
}

type Interactive struct {
	Type   string     `json:"type"`
	Header *Header    `json:"header,omitempty"`
	Body   TextOnly   `json:"body"`
	Footer *TextOnly  `json:"footer,omitempty"`
	Action ActionBody `json:"action"`
}

// Header is an interactive message's header: words (type text) or a
// picture WhatsApp fetches from its link (type image, Meta's "header":
// {"type": "image", "image": {"link": "https://..."}}): a JPEG or a PNG of 5
// MB at most, at a public HTTPS address.
type Header struct {
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	Image *Media `json:"image,omitempty"`
}

// Media is a picture (or a document, a video) by the address WhatsApp
// fetches it from.
type Media struct {
	Link string `json:"link"`
}

type TextOnly struct {
	Text string `json:"text"`
}

type ActionBody struct {
	// Buttons are a reply-buttons message's.
	Buttons []ReplyButton `json:"buttons,omitempty"`
	// Button and Sections are a list's.
	Button   string    `json:"button,omitempty"`
	Sections []Section `json:"sections,omitempty"`
	// Name and Parameters are a CTA URL button's.
	Name       string     `json:"name,omitempty"`
	Parameters *CTAParams `json:"parameters,omitempty"`
}

type ReplyButton struct {
	Type  string `json:"type"`
	Reply Reply  `json:"reply"`
}

type Reply struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type Section struct {
	Title string `json:"title,omitempty"`
	Rows  []Row  `json:"rows"`
}

type Row struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

type CTAParams struct {
	DisplayText string `json:"display_text"`
	URL         string `json:"url"`
}

type Template struct {
	Name       string              `json:"name"`
	Language   TemplateLanguage    `json:"language"`
	Components []TemplateComponent `json:"components,omitempty"`
}

type TemplateLanguage struct {
	Code string `json:"code"`
}

type TemplateComponent struct {
	Type       string          `json:"type"`
	Parameters []TemplateParam `json:"parameters"`
}

type TemplateParam struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Button is a reply button: its ID comes back when it is tapped.
type Button struct {
	ID, Title string
}

// TextMessage is words, at most MaxText of them.
func TextMessage(body string) Message {
	return Message{Type: "text", Text: &TextBody{Body: cutRunes(body, MaxText)}}
}

// ButtonsMessage is words with up to three reply buttons under them.
func ButtonsMessage(body, footer string, buttons []Button) Message {
	in := &Interactive{Type: "button", Body: TextOnly{Text: cutRunes(body, MaxButtonsBody)}}
	if footer != "" {
		in.Footer = &TextOnly{Text: cutRunes(footer, MaxFooter)}
	}
	for i, b := range buttons {
		if i == MaxButtons {
			break
		}
		in.Action.Buttons = append(in.Action.Buttons, ReplyButton{Type: "reply",
			Reply: Reply{ID: cutRunes(b.ID, MaxButtonID), Title: cutWord(b.Title, MaxButtonTitle)}})
	}
	return Message{Type: "interactive", Interactive: in}
}

// ImageButtonsMessage is a picture, words under it and up to three reply
// buttons: ButtonsMessage with the picture at link as its header.
func ImageButtonsMessage(link, body, footer string, buttons []Button) Message {
	m := ButtonsMessage(body, footer, buttons)
	m.Interactive.Header = &Header{Type: "image", Image: &Media{Link: link}}
	return m
}

// ListMessage is words with a button that opens a list of up to ten rows.
func ListMessage(body, footer, button string, sections []Section) Message {
	in := &Interactive{Type: "list", Body: TextOnly{Text: cutRunes(body, MaxListBody)},
		Action: ActionBody{Button: cutWord(button, MaxListButton)}}
	if footer != "" {
		in.Footer = &TextOnly{Text: cutRunes(footer, MaxFooter)}
	}
	rows := 0
	for _, s := range sections {
		out := Section{Title: cutWord(s.Title, MaxSectionTitle)}
		for _, r := range s.Rows {
			if rows == MaxListRows {
				break
			}
			rows++
			out.Rows = append(out.Rows, Row{ID: cutRunes(r.ID, MaxRowID), Title: cutWord(r.Title, MaxRowTitle),
				Description: cutWord(r.Description, MaxRowDesc)})
		}
		if len(out.Rows) > 0 {
			in.Action.Sections = append(in.Action.Sections, out)
		}
	}
	return Message{Type: "interactive", Interactive: in}
}

// CTAMessage is words with one button that opens an address.
func CTAMessage(body, footer, display, link string) Message {
	in := &Interactive{Type: "cta_url", Body: TextOnly{Text: cutRunes(body, MaxButtonsBody)},
		Action: ActionBody{Name: "cta_url", Parameters: &CTAParams{DisplayText: cutWord(display, MaxCTADisplay), URL: link}}}
	if footer != "" {
		in.Footer = &TextOnly{Text: cutRunes(footer, MaxFooter)}
	}
	return Message{Type: "interactive", Interactive: in}
}

// TemplateMessage is an approved template, its body's variables params in
// order. Meta refuses a parameter with a new line, a tab or more than four
// spaces in a row, so each is made one line.
func TemplateMessage(name, language string, params []string) Message {
	t := &Template{Name: name, Language: TemplateLanguage{Code: language}}
	if len(params) > 0 {
		c := TemplateComponent{Type: "body"}
		for _, p := range params {
			c.Parameters = append(c.Parameters, TemplateParam{Type: "text", Text: oneLine(p, 300)})
		}
		t.Components = []TemplateComponent{c}
	}
	return Message{Type: "template", Template: t}
}

// APIError is Fast2SMS's, or Meta's through it, refusing a request.
type APIError struct {
	Status int
	// Code is the refusal's code: Meta's (131047 for a session message
	// outside the 24 hours) or Fast2SMS's status_code.
	Code    int
	Message string
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("fast2sms whatsapp: refused (HTTP %d, code %d): %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("fast2sms whatsapp: refused (HTTP %d): %s", e.Status, e.Message)
}

// CodeOutsideWindow is Meta's refusal of a session message more than 24
// hours after the person's last message ("Re-engagement message"), as Meta
// documents its error codes. UNCONFIRMED: that Fast2SMS passes Meta's code on.
const CodeOutsideWindow = 131047

// OutsideWindow says err is the refusal of a message sent outside the 24
// hours.
func OutsideWindow(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Code == CodeOutsideWindow
}

// Send sends m to the number to (digits, its country's code first) from the
// phone number phoneNumberID, and returns WhatsApp's ID for it.
func (c *Client) Send(ctx context.Context, phoneNumberID, to string, m Message) (string, error) {
	if !allDigits(phoneNumberID) || phoneNumberID == "" {
		return "", errors.New("fast2sms whatsapp: the phone number ID is digits alone")
	}
	if !allDigits(to) || len(to) < 8 || len(to) > 15 {
		return "", errors.New("fast2sms whatsapp: the number is 8 to 15 digits, its country's code first")
	}
	body := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": to, "type": m.Type}
	switch {
	case m.Text != nil:
		body["text"] = m.Text
	case m.Interactive != nil:
		body["interactive"] = m.Interactive
	case m.Template != nil:
		body["template"] = m.Template
	case m.Image != nil:
		body["image"] = m.Image
	default:
		return "", errors.New("fast2sms whatsapp: a message needs its text, interactive, template or image")
	}
	var out struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := c.do(ctx, http.MethodPost, c.messagesPath(phoneNumberID), body, &out); err != nil {
		return "", hideNumber(err, to)
	}
	if len(out.Messages) == 0 || out.Messages[0].ID == "" {
		return "", errors.New("fast2sms whatsapp: the answer named no message")
	}
	return out.Messages[0].ID, nil
}

// MarkRead marks the person's message read, and shows them RAK typing
// while it answers (WhatsApp shows it for 25 seconds at most, or until RAK's
// answer).
func (c *Client) MarkRead(ctx context.Context, phoneNumberID, messageID string, typing bool) error {
	body := map[string]any{"messaging_product": "whatsapp", "status": "read", "message_id": messageID}
	if typing {
		body["typing_indicator"] = map[string]string{"type": "text"}
	}
	return c.do(ctx, http.MethodPost, c.messagesPath(phoneNumberID), body, nil)
}

func (c *Client) messagesPath(phoneNumberID string) string {
	v := c.Version
	if v == "" {
		v = GraphVersion
	}
	return "/dev/whatsapp/" + url.PathEscape(v) + "/" + url.PathEscape(phoneNumberID) + "/messages"
}

// Number is one of the account's WhatsApp numbers.
type Number struct {
	WABAID        string
	PhoneNumberID string
	// Number is its digits, its country's code first.
	Number           string
	VerifiedName     string
	ConnectionStatus string
	Templates        []TemplateInfo
}

// Connected says WhatsApp has the number connected to the account.
func (n Number) Connected() bool { return strings.EqualFold(n.ConnectionStatus, "CONNECTED") }

// TemplateInfo is one of a number's templates.
type TemplateInfo struct {
	Name     string
	Status   string
	Language string
	Category string
}

// Approved says Meta approved the template.
func (t TemplateInfo) Approved() bool { return strings.EqualFold(t.Status, "approved") }

// flexString is a value the docs write as a string in one place and a number
// in another.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexString(n.String())
	return nil
}

// Numbers is the account's WhatsApp numbers, with their templates where
// templates is set.
func (c *Client) Numbers(ctx context.Context, templates bool) ([]Number, error) {
	kind := "number"
	if templates {
		kind = "template"
	}
	var out struct {
		Data []struct {
			WABAID           flexString `json:"waba_id"`
			PhoneNumberID    flexString `json:"phone_number_id"`
			Number           flexString `json:"number"`
			VerifiedName     string     `json:"verified_name"`
			ConnectionStatus string     `json:"connection_status"`
			Templates        []struct {
				Name     string `json:"template_name"`
				Status   string `json:"status"`
				Language string `json:"language"`
				Category string `json:"category"`
			} `json:"templates"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/dev/dlt_manager/whatsapp?type="+kind, nil, &out); err != nil {
		return nil, err
	}
	numbers := make([]Number, 0, len(out.Data))
	for _, d := range out.Data {
		n := Number{WABAID: string(d.WABAID), PhoneNumberID: string(d.PhoneNumberID), Number: digitsOf(string(d.Number)),
			VerifiedName: d.VerifiedName, ConnectionStatus: d.ConnectionStatus}
		for _, t := range d.Templates {
			n.Templates = append(n.Templates, TemplateInfo{Name: t.Name, Status: t.Status, Language: t.Language, Category: t.Category})
		}
		numbers = append(numbers, n)
	}
	return numbers, nil
}

// do sends a request and reads its JSON answer into out (nil: none read).
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	if c.key == "" {
		return errors.New("fast2sms whatsapp: no API key is set")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("fast2sms whatsapp: the request could not be written: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, reader)
	if err != nil {
		return c.scrub(fmt.Errorf("fast2sms whatsapp: the request could not be made: %w", err))
	}
	req.Header.Set("Authorization", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		var nerr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
			return errors.New("fast2sms whatsapp: no answer in time")
		}
		return c.scrub(fmt.Errorf("fast2sms whatsapp: no answer: %w", err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return c.scrub(fmt.Errorf("fast2sms whatsapp: the answer (HTTP %d) could not be read: %w", resp.StatusCode, err))
	}
	if api := errorOf(resp.StatusCode, raw); api != nil {
		api.Message = c.scrubText(api.Message)
		return api
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("fast2sms whatsapp: answered HTTP %d, and not with the JSON it documents", resp.StatusCode)
	}
	return nil
}

// errorOf is the refusal an answer is, or nil for one that is not: Meta's
// error object, Fast2SMS's return or status false, or any status not 2xx.
func errorOf(status int, raw []byte) *APIError {
	var body struct {
		Error *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
			Data    *struct {
				Details string `json:"details"`
			} `json:"error_data"`
		} `json:"error"`
		Return     *bool           `json:"return"`
		Success    json.RawMessage `json:"success"`
		Status     json.RawMessage `json:"status"`
		StatusCode int             `json:"status_code"`
		Message    json.RawMessage `json:"message"`
	}
	parsed := json.Unmarshal(raw, &body) == nil
	switch {
	case parsed && body.Error != nil:
		msg := body.Error.Message
		if body.Error.Data != nil && body.Error.Data.Details != "" {
			msg += ": " + body.Error.Data.Details
		}
		return &APIError{Status: status, Code: body.Error.Code, Message: cut(msg)}
	case parsed && body.Return != nil && !*body.Return:
		return &APIError{Status: status, Code: body.StatusCode, Message: messageText(body.Message)}
	case parsed && (isFalse(body.Success) || isFalse(body.Status)):
		return &APIError{Status: status, Code: body.StatusCode, Message: messageText(body.Message)}
	case status/100 != 2:
		words := messageText(body.Message)
		if !parsed || words == "no message" {
			words = cut(string(raw))
		}
		if words == "" {
			words = http.StatusText(status)
		}
		return &APIError{Status: status, Code: body.StatusCode, Message: words}
	}
	return nil
}

func isFalse(raw json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	return s == "false" || strings.EqualFold(s, "error") || strings.EqualFold(s, "failed")
}

// scrub is err with the key, should any part of it carry it, taken out.
// hideNumber is err with the number it was sent to hidden but its last four
// digits, where a refusal echoes it: an error is logged.
func hideNumber(err error, to string) error {
	if to == "" || !strings.Contains(err.Error(), to) {
		return err
	}
	hidden := "…" + to[len(to)-4:]
	var api *APIError
	if errors.As(err, &api) {
		api.Message = strings.ReplaceAll(api.Message, to, hidden)
		if !strings.Contains(err.Error(), to) {
			return err
		}
	}
	return errors.New(strings.ReplaceAll(err.Error(), to, hidden))
}

func (c *Client) scrub(err error) error {
	if c.key == "" || !strings.Contains(err.Error(), c.key) {
		return err
	}
	return errors.New(c.scrubText(err.Error()))
}

func (c *Client) scrubText(s string) string {
	if c.key == "" {
		return s
	}
	return strings.ReplaceAll(s, c.key, "[key]")
}

// messageText is Fast2SMS's message, a string or a list of them, cut to a
// line a log can hold.
func messageText(raw json.RawMessage) string {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return cut(one)
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return cut(strings.Join(many, "; "))
	}
	if len(raw) == 0 {
		return "no message"
	}
	return cut(string(raw))
}

func cut(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// digitsOf is the digits of s alone.
func digitsOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cutRunes is s at most max runes long, an ellipsis its last where cut.
func cutRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// cutWord is s on one line at most max runes long, cut at a word where it
// can be.
func cutWord(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	c := string(r[:max-1])
	if i := strings.LastIndex(c, " "); i > (max-1)/2 {
		c = c[:i]
	}
	return strings.TrimRight(c, " ,;:.-") + "…"
}

// oneLine is s on one line, no tab and no run of spaces, cut at max runes:
// what a template's parameter may be.
func oneLine(s string, max int) string { return cutWord(s, max) }

// itoa is strconv.Itoa, for the few numbers the messages say.
func itoa(n int) string { return strconv.Itoa(n) }
