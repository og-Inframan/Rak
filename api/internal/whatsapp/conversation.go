package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/og-inframan/rak/api/internal/store"
)

// person is the one a message is from: their number's link, their account,
// and the web API as them.
type person struct {
	phone string
	n     store.WhatsAppNumber
	u     store.User
	web   caller
}

// handle answers one message, and says in a few words what it came to (kept
// on the message, never its text).
func (b *Bot) handle(ctx context.Context, m store.WhatsAppInbound) string {
	if m.Kind != store.InboundOther {
		// Read, and RAK typing, while it answers: best effort.
		go func() {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := b.cfg.Sender.MarkRead(rctx, b.phoneNumberID(), m.ID, true); err != nil {
				b.log.Info("whatsapp: a message could not be marked read", "message", shortID(m.ID), "error", err.Error())
			}
		}()
	}
	if m.Kind == store.InboundText {
		if code := store.FindLinkCode(m.Text); code != "" {
			return b.link(ctx, m.Phone, code)
		}
	}
	n, u, made, err := b.st.WhatsAppPerson(ctx, m.Phone, m.Name)
	if err != nil {
		b.log.Error("whatsapp: a number's account could not be read", "number", maskNumber(m.Phone), "error", err.Error())
		b.sendText(ctx, m.Phone, "RAK could not open your account just now. Send your message again in a moment.", "error")
		return "account not read"
	}
	p := person{phone: m.Phone, n: n, u: u, web: caller{web: b.web, u: u}}
	if made {
		b.log.Info("whatsapp: a new account", "user", u.ID, "number", maskNumber(m.Phone))
		b.welcome(ctx, p)
		if m.Kind == store.InboundText && isGreeting(m.Text) {
			return "welcomed"
		}
	}
	switch m.Kind {
	case store.InboundOther:
		// A photo (a logo, a screenshot) is taken on RAK's web app: Fast2SMS's
		// way to fetch a picture sent here is not read yet.
		b.sendText(ctx, p.phone, "I can read words and taps here, not photos, voice notes or files. "+
			"To send a photo (your logo, a screenshot), send *web* and attach it in RAK in your browser.", "other")
		return "not text"
	case store.InboundReply:
		return b.reply(ctx, p, m)
	}
	return b.text(ctx, p, m.Text)
}

// text answers words: a command, or a message to the planner.
func (b *Bot) text(ctx context.Context, p person, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "empty"
	}
	cmd, rest := commandOf(text)
	switch cmd {
	case cmdHelp:
		b.help(ctx, p)
		return "help"
	case cmdApps:
		b.apps(ctx, p)
		return "apps"
	case cmdNew:
		return b.newApp(ctx, p, rest)
	case cmdStatus:
		b.status(ctx, p)
		return "status"
	case cmdStop:
		return b.optOut(ctx, p, true)
	case cmdStart:
		return b.optOut(ctx, p, false)
	case cmdWeb:
		b.openWeb(ctx, p)
		return "web"
	case cmdBuild:
		return b.buildAsked(ctx, p)
	}
	pr, ok := b.currentProject(ctx, &p, true)
	if !ok {
		return "no project"
	}
	// Another app altogether: a new one, or this one? (newapp.go)
	if b.askWhichApp(ctx, p, pr, text) {
		return "asked which app"
	}
	// Letters for the planner's questions ("1a 2b") are the card's answers.
	if body, ok := b.answersOf(ctx, p, pr.ID, text); ok {
		if note, refused := b.chat(ctx, p, pr, body, true); !refused {
			return note
		}
	}
	note, _ := b.chat(ctx, p, pr, map[string]any{"text": cutRunes(text, maxMessage)}, false)
	return note
}

// maxMessage is the longest a message the planner is sent may be: the web's
// MaxMessage, so a whole spec pasted into WhatsApp reaches the planner as it
// does from the web. A longer one is cut, never refused.
const maxMessage = 20000

// reply answers a tap of one of RAK's buttons or list rows, by its ID.
func (b *Bot) reply(ctx context.Context, p person, m store.WhatsAppInbound) string {
	parts := strings.Split(m.ReplyID, ":")
	switch {
	case len(parts) == 2 && parts[0] == "cmd":
		switch parts[1] {
		case "apps":
			b.apps(ctx, p)
		case "status":
			b.status(ctx, p)
		case "web":
			b.openWeb(ctx, p)
		case "new":
			return b.newApp(ctx, p, "")
		case "help":
			b.help(ctx, p)
		case "build":
			return b.buildAsked(ctx, p)
		default:
			b.help(ctx, p)
		}
		return "tap " + parts[1]
	case len(parts) == 2 && parts[0] == "p":
		return b.switchProject(ctx, p, parts[1])
	case m.ReplyID == replyNewApp || (len(parts) == 3 && parts[0] == "n" && parts[1] == "keep"):
		return b.whichAppTapped(ctx, p, m.ReplyID)
	case len(parts) == 4 && parts[0] == "pal":
		card, err1 := strconv.ParseInt(parts[2], 10, 64)
		i, err2 := strconv.Atoi(parts[3])
		pr, ok := b.ownProject(ctx, &p, parts[1])
		if err1 != nil || err2 != nil || !ok {
			return "a palette not found"
		}
		note, _ := b.chat(ctx, p, pr, map[string]any{"choose": map[string]any{"message_id": card, "index": i}}, false)
		return note
	case len(parts) == 5 && parts[0] == "q":
		return b.answerTap(ctx, p, parts)
	case len(parts) == 4 && parts[0] == "b":
		design, err := strconv.ParseInt(parts[3], 10, 64)
		pr, ok := b.ownProject(ctx, &p, parts[1])
		if err != nil || !ok {
			return "a design not found"
		}
		return b.build(ctx, p, pr, parts[2], design)
	case len(parts) == 3 && parts[0] == "c":
		pr, ok := b.ownProject(ctx, &p, parts[1])
		if !ok {
			return "a change not found"
		}
		return b.acceptChange(ctx, p, pr, parts[2])
	}
	// A button RAK did not make (or no longer reads): its words.
	return b.text(ctx, p, m.Text)
}

// ---- Projects ----

type projectAnswer struct {
	Project store.Project        `json:"project"`
	Spec    *store.Spec          `json:"spec"`
	Change  *store.ChangeRequest `json:"change"`
	Build   *store.Build         `json:"build"`
	Builds  []store.Build        `json:"builds"`
}

func (b *Bot) projects(ctx context.Context, p person) ([]store.Project, error) {
	var out struct {
		Projects []store.Project `json:"projects"`
	}
	err := p.web.json(ctx, http.MethodGet, "/api/projects", nil, &out)
	return out.Projects, err
}

// currentProject is the project the person's messages go to: the one they
// chose, else their newest, else (with orMake) a new one. ok is false where
// there is none, and they are told why.
func (b *Bot) currentProject(ctx context.Context, p *person, orMake bool) (store.Project, bool) {
	list, err := b.projects(ctx, *p)
	if err != nil {
		b.failed(ctx, *p, "the projects could not be read", err)
		return store.Project{}, false
	}
	for _, pr := range list {
		if pr.ID == p.n.ProjectID {
			return pr, true
		}
	}
	if len(list) > 0 {
		b.choose(ctx, p, list[0].ID)
		return list[0], true
	}
	if !orMake {
		b.sendText(ctx, p.phone, "You have no apps yet. Tell me about the app you'd like, and we'll plan it together.", "no project")
		return store.Project{}, false
	}
	return b.makeProject(ctx, p)
}

// newProjectName is what a project made on WhatsApp is called until its plan
// names it.
const newProjectName = "New app"

func (b *Bot) makeProject(ctx context.Context, p *person) (store.Project, bool) {
	var out struct {
		Project store.Project `json:"project"`
	}
	if err := p.web.json(ctx, http.MethodPost, "/api/projects", map[string]string{"name": newProjectName}, &out); err != nil {
		b.failed(ctx, *p, "a project could not be made", err)
		return store.Project{}, false
	}
	b.choose(ctx, p, out.Project.ID)
	b.log.Info("whatsapp: a project made", "user", p.u.ID, "project", out.Project.ID)
	return out.Project, true
}

// ownProject is the person's project id, made the one their messages go to;
// false (and they are told) where it is not theirs or not there.
func (b *Bot) ownProject(ctx context.Context, p *person, id string) (store.Project, bool) {
	var out projectAnswer
	if err := p.web.json(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id), nil, &out); err != nil {
		b.failed(ctx, *p, "a project could not be read", err)
		return store.Project{}, false
	}
	if p.n.ProjectID != id {
		b.choose(ctx, p, id)
	}
	return out.Project, true
}

func (b *Bot) choose(ctx context.Context, p *person, projectID string) {
	if err := b.st.SetWhatsAppProject(ctx, p.phone, projectID); err != nil {
		b.log.Warn("whatsapp: the project a number chose could not be kept", "user", p.u.ID, "error", err.Error())
		return
	}
	p.n.ProjectID = projectID
}

func (b *Bot) switchProject(ctx context.Context, p person, id string) string {
	pr, ok := b.ownProject(ctx, &p, id)
	if !ok {
		return "a project not found"
	}
	b.sendText(ctx, p.phone, fmt.Sprintf("Now on *%s*. %s", oneLine(pr.Name, 80), statusWords(pr, nil)), "switch")
	return "switched"
}

func (b *Bot) newApp(ctx context.Context, p person, first string) string {
	pr, ok := b.makeProject(ctx, &p)
	if !ok {
		return "no project"
	}
	if strings.TrimSpace(first) == "" {
		b.sendText(ctx, p.phone, "A new app ✨ Tell me about it: what is it for, and who will use it?", "new")
		return "new app"
	}
	note, _ := b.chat(ctx, p, pr, map[string]any{"text": cutRunes(first, maxMessage)}, false)
	return note
}

// ---- What the person is told ----

func (b *Bot) welcome(ctx context.Context, p person) {
	hi := "Hi"
	if name := firstName(p.u.Name); name != "" {
		hi += " " + name
	}
	b.sendText(ctx, p.phone, hi+"! I'm RAK 👋\n\n"+
		"Tell me about the app you'd like (what it's for, and who will use it) and I'll plan it with you, "+
		"design it, and build it, right here on WhatsApp.\n\n"+
		"You're on the Free plan. Type *help* any time to see what I can do.", "welcome")
}

func (b *Bot) help(ctx context.Context, p person) {
	body := "Here's what I understand:\n\n" +
		"- Tell me about your app in your own words, and I'll plan it with you.\n" +
		"- *new app*: start another app.\n" +
		"- *my apps*: see your apps, and switch between them.\n" +
		"- *status*: where your app is, and your credits.\n" +
		"- *build*: show the Build it buttons again.\n" +
		"- *web*: open RAK in your browser, signed in.\n" +
		"- *stop*: no more updates here (*start* turns them on again).\n\n" +
		"Hindi works too: *naya app*, *mere apps*, *madad*, *band*."
	b.sendButtons(ctx, p.phone, body, "", []Button{{ID: "cmd:apps", Title: "My apps"}, {ID: "cmd:status", Title: "Status"},
		{ID: "cmd:web", Title: "Open on the web"}}, "help")
}

func (b *Bot) apps(ctx context.Context, p person) {
	list, err := b.projects(ctx, p)
	if err != nil {
		b.failed(ctx, p, "the projects could not be read", err)
		return
	}
	if len(list) == 0 {
		b.sendText(ctx, p.phone, "You have no apps yet. Tell me about the app you'd like, and we'll plan it together.", "apps")
		return
	}
	var rows []Row
	for _, pr := range list {
		if len(rows) == MaxListRows-1 {
			break
		}
		desc := shortStatus(pr.Status)
		if pr.ID == p.n.ProjectID {
			desc = "Now · " + desc
		}
		rows = append(rows, Row{ID: "p:" + pr.ID, Title: pr.Name, Description: desc})
	}
	rows = append(rows, Row{ID: "cmd:new", Title: "➕ A new app", Description: "Start planning another app"})
	b.sendList(ctx, p.phone, fmt.Sprintf("Your apps (%d). Pick one to work on it here.", len(list)), "", "My apps",
		[]Section{{Title: "Your apps", Rows: rows}}, "apps")
}

func (b *Bot) status(ctx context.Context, p person) {
	pr, ok := b.currentProject(ctx, &p, false)
	if !ok {
		return
	}
	var out projectAnswer
	if err := p.web.json(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(pr.ID), nil, &out); err != nil {
		b.failed(ctx, p, "a project could not be read", err)
		return
	}
	words := fmt.Sprintf("*%s*\n%s", oneLine(out.Project.Name, 80), statusWords(out.Project, out.Build))
	var acct struct {
		Plan struct {
			Name string `json:"name"`
		} `json:"plan"`
		Period struct {
			BalanceWords string `json:"balance_words"`
		} `json:"period"`
	}
	if err := p.web.json(ctx, http.MethodGet, "/api/account", nil, &acct); err == nil && acct.Period.BalanceWords != "" {
		words += fmt.Sprintf("\n\nYou're on %s, with %s credits left this month.", acct.Plan.Name, acct.Period.BalanceWords)
	}
	b.sendButtons(ctx, p.phone, words, "", []Button{{ID: "cmd:web", Title: "Open on the web"}, {ID: "cmd:apps", Title: "My apps"}}, "status")
}

// statusWords is where a project is, in the person's words.
func statusWords(pr store.Project, active *store.Build) string {
	switch pr.Status {
	case store.ProjectChatting:
		return "We're still planning it. Tell me more, or answer the planner's questions."
	case store.ProjectSpecProposed:
		return "Its plan is ready: pick a palette and a design, then tap *Build it*."
	case store.ProjectBuilding:
		if active != nil && active.Step > 0 {
			return fmt.Sprintf("RAK is building step %d. I'll tell you here when it's live.", active.Step)
		}
		return "RAK is building it. I'll tell you here when it's live."
	case store.ProjectLive:
		return "It's live: " + pr.LiveURL
	case store.ProjectChanging:
		w := "It's live at " + pr.LiveURL + ", and RAK is "
		if active != nil && active.Kind != store.BuildChange && active.Step > 0 {
			return w + fmt.Sprintf("building step %d.", active.Step)
		}
		return w + "making a change."
	case store.ProjectFailed:
		why := strings.TrimSpace(pr.Error)
		if why == "" {
			return "Its last build didn't go live. Tell the planner, and it can help you try again."
		}
		return "Its last build didn't go live: " + oneLine(why, 300) + " Tell the planner, and it can help you try again."
	}
	return ""
}

func shortStatus(s store.ProjectStatus) string {
	switch s {
	case store.ProjectChatting:
		return "Planning"
	case store.ProjectSpecProposed:
		return "Plan ready"
	case store.ProjectBuilding:
		return "Being built"
	case store.ProjectLive:
		return "Live"
	case store.ProjectChanging:
		return "Live, changing"
	case store.ProjectFailed:
		return "Needs another try"
	}
	return string(s)
}

func (b *Bot) optOut(ctx context.Context, p person, out bool) string {
	if err := b.st.SetWhatsAppOptOut(ctx, p.phone, out); err != nil {
		b.failed(ctx, p, "a number's updates could not be set", err)
		return "opt-out failed"
	}
	if out {
		b.sendText(ctx, p.phone, "Done: no more updates here. I'll still answer when you write. Send *start* to turn updates on again.", "stop")
		return "stopped"
	}
	b.sendText(ctx, p.phone, "Updates are on: I'll message you here as your app is built and goes live. Send *stop* to turn them off.", "start")
	return "started"
}

func (b *Bot) openWeb(ctx context.Context, p person) {
	next := "/projects"
	if pr, ok := b.currentProject(ctx, &p, false); ok {
		next = "/projects/" + url.PathEscape(pr.ID)
	}
	link := b.signInLink(ctx, p.u.ID, next)
	b.sendCTA(ctx, p.phone, "Here's RAK on the web, signed in as you. The link works once, for "+
		minutesWords(b.cfg.SignInFor)+": send *web* again for another.", "", "Open RAK", link, "signin")
}

// link spends a link code sent from WhatsApp.
func (b *Bot) link(ctx context.Context, phone, code string) string {
	out, u, err := b.st.LinkWhatsApp(ctx, code, phone, b.cfg.Now())
	if err != nil {
		b.log.Error("whatsapp: a link code could not be read", "number", maskNumber(phone), "error", err.Error())
		b.sendText(ctx, phone, "RAK could not connect your number just now. Send the message again in a moment.", "link")
		return "link failed"
	}
	switch out {
	case store.LinkDone:
		b.log.Info("whatsapp: a number connected", "user", u.ID, "number", maskNumber(phone))
		b.sendText(ctx, phone, "Done ✅ This WhatsApp number is connected to your RAK account. "+
			"Chat with me here about your apps, and I'll message you as they're built and go live. Type *help* for more.", "link")
	case store.LinkAlready:
		b.sendText(ctx, phone, "This number is connected to your RAK account already. Type *help* to see what I can do.", "link")
	case store.LinkTaken:
		b.sendText(ctx, phone, "This WhatsApp number already has a RAK account of its own, so it can't be connected to another. "+
			"Keep using it here, or disconnect it from that account first (on the web, Your plan and credits, WhatsApp).", "link")
	default:
		b.sendText(ctx, phone, "That code has run out or was used already. Press *Connect WhatsApp* on RAK's web page again for a new one.", "link")
	}
	return "link " + string(out)
}

// failed tells the person RAK could not do what they asked: the web API's
// own sentence where it refused, with where to go for a refusal of the plan.
func (b *Bot) failed(ctx context.Context, p person, what string, err error) {
	var ref *refusal
	if errors.As(err, &ref) {
		b.log.Info("whatsapp: refused", "user", p.u.ID, "what", what, "status", ref.Status, "code", ref.Code)
		b.sendText(ctx, p.phone, b.refusalWords(ref), "refused")
		return
	}
	b.log.Error("whatsapp: "+what, "user", p.u.ID, "error", err.Error())
	b.sendText(ctx, p.phone, "Something went wrong at RAK. Try again in a moment.", "error")
}

// refusalWords is a refusal as the person reads it.
func (b *Bot) refusalWords(r *refusal) string {
	words := r.Message
	switch r.Code {
	case "out_of_credits", "plan_limit":
		words += "\n\nSee the plans: " + b.cfg.PublicURL + "/pricing"
	case "not_found", "spec_not_found", "design_not_found", "change_not_found", "card_not_found":
		words = "That isn't here any more. Type *status* to see where your app is."
	}
	return words
}

func (b *Bot) sendButtons(ctx context.Context, phone, body, footer string, buttons []Button, ref string) bool {
	_, err := b.send(ctx, phone, ButtonsMessage(body, footer, buttons), ref)
	return err == nil
}

func (b *Bot) sendList(ctx context.Context, phone, body, footer, button string, sections []Section, ref string) bool {
	_, err := b.send(ctx, phone, ListMessage(body, footer, button, sections), ref)
	return err == nil
}

func (b *Bot) sendCTA(ctx context.Context, phone, body, footer, display, link, ref string) bool {
	_, err := b.send(ctx, phone, CTAMessage(body, footer, display, link), ref)
	if err != nil {
		// A link in words where the button did not go.
		return b.sendText(ctx, phone, body+"\n\n"+link, ref)
	}
	return true
}

// ---- Commands ----

type command int

const (
	cmdNone command = iota
	cmdHelp
	cmdApps
	cmdNew
	cmdStatus
	cmdStop
	cmdStart
	cmdWeb
	cmdBuild
)

// commands are the words, alone in a message, that are a command, in
// English, Hinglish and Hindi.
var commands = map[string]command{
	"help": cmdHelp, "menu": cmdHelp, "commands": cmdHelp, "madad": cmdHelp, "मदद": cmdHelp, "?": cmdHelp,
	"my apps": cmdApps, "apps": cmdApps, "my app": cmdApps, "my projects": cmdApps, "projects": cmdApps,
	"mere apps": cmdApps, "mera app": cmdApps, "mere app": cmdApps, "मेरे ऐप": cmdApps, "मेरे ऐप्स": cmdApps, "मेरा ऐप": cmdApps,
	"new": cmdNew, "new app": cmdNew, "new project": cmdNew, "another app": cmdNew,
	"naya app": cmdNew, "nayi app": cmdNew, "naya": cmdNew, "नया ऐप": cmdNew, "नया": cmdNew,
	"status": cmdStatus, "progress": cmdStatus, "स्टेटस": cmdStatus, "kya hua": cmdStatus, "क्या हुआ": cmdStatus,
	"stop": cmdStop, "unsubscribe": cmdStop, "band": cmdStop, "band karo": cmdStop, "बंद": cmdStop, "बंद करो": cmdStop,
	"start": cmdStart, "subscribe": cmdStart, "shuru": cmdStart, "shuru karo": cmdStart, "शुरू": cmdStart, "शुरू करो": cmdStart,
	"web": cmdWeb, "open": cmdWeb, "link": cmdWeb, "login": cmdWeb, "log in": cmdWeb, "sign in": cmdWeb, "website": cmdWeb,
	"build": cmdBuild, "build it": cmdBuild, "banao": cmdBuild, "बनाओ": cmdBuild,
}

// commandOf is the command a message is, and for "new app: …" the words
// after it; cmdNone for any other message.
func commandOf(text string) (command, string) {
	t := strings.ToLower(strings.TrimSpace(text))
	t = strings.TrimRightFunc(t, func(r rune) bool { return r == '.' || r == '!' || r == '।' || unicode.IsSpace(r) })
	t = strings.Join(strings.Fields(t), " ")
	if c, ok := commands[t]; ok {
		return c, ""
	}
	for _, prefix := range []string{"new app", "naya app", "nayi app", "नया ऐप"} {
		if rest, ok := strings.CutPrefix(t, prefix); ok && rest != "" && (rest[0] == ':' || rest[0] == ' ' || rest[0] == '-') {
			words := strings.TrimLeft(strings.TrimSpace(text)[len(prefix):], " :-")
			return cmdNew, strings.TrimSpace(words)
		}
	}
	return cmdNone, ""
}

var greetings = map[string]bool{"hi": true, "hii": true, "hello": true, "hey": true, "hlo": true, "namaste": true,
	"namaskar": true, "नमस्ते": true, "नमस्कार": true, "hola": true, "good morning": true, "good evening": true, "start": true}

// isGreeting says a message is a hello alone.
func isGreeting(text string) bool {
	t := strings.ToLower(strings.Trim(strings.TrimSpace(text), ".!👋🙏 "))
	return greetings[strings.Join(strings.Fields(t), " ")]
}

func firstName(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return ""
	}
	return cutWord(f[0], 30)
}

func minutesWords(d time.Duration) string {
	m := int(d / time.Minute)
	if m <= 1 {
		return "a minute"
	}
	return strconv.Itoa(m) + " minutes"
}

// decodeData is a card's data.
func decodeData[T any](raw json.RawMessage) (T, bool) {
	var v T
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return v, false
	}
	return v, true
}
