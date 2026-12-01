package whatsapp

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

func TestMarkdownAsWhatsAppShowsIt(t *testing.T) {
	cases := []struct{ in, want string }{
		{"**Bold** and *italic* and __bold__ and _italic_", "*Bold* and _italic_ and *bold* and _italic_"},
		{"# The plan\n\n## Pages", "*The plan*\n\n*Pages*"},
		{"## **Already bold**", "*Already bold*"},
		{"* one\n* two\n  + three", "- one\n- two\n  - three"},
		{"See [the menu](https://x.example/menu) or <https://x.example>", "See the menu (https://x.example/menu) or https://x.example"},
		{"[https://x.example](https://x.example)", "https://x.example"},
		{"![A cake](https://x.example/c.jpg)", "A cake: https://x.example/c.jpg"},
		{"~~old~~ new", "~old~ new"},
		{"Use `**not bold**` here", "Use `**not bold**` here"},
		{"```go\nfmt.Println(\"*x*\")\n```", "```fmt.Println(\"*x*\")```"},
		{"| Item | Price |\n|---|---:|\n| Cake | ₹500 |", "Item · Price\nCake · ₹500"},
		{"one\n\n---\n\ntwo", "one\n\ntwo"},
		{"a<br>b", "a\nb"},
		{"too\n\n\n\nmany", "too\n\nmany"},
		{"2 * 3 * 4 = 24", "2 * 3 * 4 = 24"},
	}
	for _, tc := range cases {
		if got := ToWhatsApp(tc.in); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

func TestLongWordsAreSplitWithinWhatsAppsLimits(t *testing.T) {
	para := strings.Repeat("A sentence of the plan. ", 40)
	text := strings.Repeat(para+"\n\n", 12)
	parts := Split(text, 1000)
	if len(parts) < 10 {
		t.Fatalf("%d parts", len(parts))
	}
	joined := 0
	for _, p := range parts {
		if n := utf8.RuneCountInString(p); n > 1000 || n == 0 {
			t.Fatalf("a part of %d runes", n)
		}
		joined += utf8.RuneCountInString(p)
	}
	if joined < utf8.RuneCountInString(strings.TrimSpace(text))-len(parts)*4 {
		t.Fatal("words were lost")
	}
	// One word longer than a part, and Hindi.
	if parts := Split(strings.Repeat("क", 2500), 1000); len(parts) != 3 || !utf8.ValidString(parts[0]) {
		t.Fatalf("%d", len(parts))
	}
	if Split("  ", 100) != nil {
		t.Fatal("nothing split into something")
	}
}

func TestQuestionsAsWordsAndAnswersByLetter(t *testing.T) {
	q := store.QuestionsCard{Intro: "A few things first.", Questions: []store.Question{
		{ID: "who", Text: "Who uses the app?", Options: []store.Option{{Label: "People in town"}, {Label: "Shopkeepers", Hint: "They list what they sell"}, {Label: "Both"}}},
		{ID: "look", Text: "How should it feel?", Multiple: true, Other: true, Options: []store.Option{{Label: "Warm"}, {Label: "Calm"}, {Label: "Bold"}}},
	}}
	words := QuestionsWords(q)
	for _, want := range []string{"A few things first.", "*1. Who uses the app?* (pick one)", "b) Shopkeepers — They list what they sell",
		"*2. How should it feel?* (pick any)", "c) Bold", "*1a 2b*"} {
		if !strings.Contains(words, want) {
			t.Errorf("no %q in\n%s", want, words)
		}
	}
	answers, ok := ParseAnswers("1c 2ab", q)
	if !ok || len(answers) != 2 {
		t.Fatalf("%v %v", answers, ok)
	}
	byID := map[string][]string{}
	for _, a := range answers {
		byID[a.QuestionID] = a.Choices
	}
	if strings.Join(byID["who"], ",") != "Both" || strings.Join(byID["look"], ",") != "Warm,Calm" {
		t.Fatalf("%v", byID)
	}
	for _, ok := range []string{"1: c, 2: a b", "1C 2A", "2a"} {
		if _, parsed := ParseAnswers(ok, q); !parsed {
			t.Errorf("%q not read", ok)
		}
	}
	for _, not := range []string{"1ab", "3a", "1d", "a", "I like 2 shops", "1a 1a", "hello", ""} {
		if _, parsed := ParseAnswers(not, q); parsed {
			t.Errorf("%q read as answers", not)
		}
	}
	one := store.QuestionsCard{Questions: q.Questions[:1]}
	if a, ok := ParseAnswers("b", one); !ok || a[0].Choices[0] != "Shopkeepers" {
		t.Fatalf("one question: %v %v", a, ok)
	}
	if _, ok := ParseAnswers("ok", one); ok {
		t.Fatal("a word read as letters")
	}
}

func TestCommandsInPlainWordsAndHindi(t *testing.T) {
	cases := map[string]command{
		"help": cmdHelp, "Help!": cmdHelp, "मदद": cmdHelp, "madad": cmdHelp,
		"my apps": cmdApps, "My Apps.": cmdApps, "mere apps": cmdApps, "मेरे ऐप": cmdApps,
		"new app": cmdNew, "naya app": cmdNew, "नया ऐप": cmdNew,
		"status": cmdStatus, "STOP": cmdStop, "band karo": cmdStop, "बंद": cmdStop, "start": cmdStart,
		"web": cmdWeb, "build it": cmdBuild, "बनाओ": cmdBuild,
		"stop the bookings at 6pm": cmdNone, "help me plan a bakery app": cmdNone, "I want an app": cmdNone,
	}
	for text, want := range cases {
		if got, _ := commandOf(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	if c, rest := commandOf("New app: a booking app for my salon"); c != cmdNew || rest != "a booking app for my salon" {
		t.Fatalf("%v %q", c, rest)
	}
	if !isGreeting("Hi 👋") || !isGreeting("namaste") || isGreeting("hi, I want a shop app") {
		t.Fatal("greetings")
	}
}

func TestNumbersAreHidden(t *testing.T) {
	if got := maskNumber("919876543210"); got != "…3210" {
		t.Fatal(got)
	}
	if got := hiddenNumber("919876543210"); got != "+91 ••••• •3210" {
		t.Fatal(got)
	}
	if got := hiddenNumber("15551234567"); got != "+1 ••••• •4567" {
		t.Fatal(got)
	}
}
