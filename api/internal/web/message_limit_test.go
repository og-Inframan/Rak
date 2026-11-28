package web

import (
	"os"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 4000: "4,000", 20000: "20,000", 1234567: "1,234,567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

// The longest message a customer may send reaches the planner whole: a
// conversation started again is the seed, a blank line and the message, and
// every agent that reads a customer's messages takes that many characters
// (RAK's inframan.yaml, limits.message_chars). Else the planner's runtime
// refuses it with message_too_long, after the api took it.
func TestThePlannersTakeTheLongestMessage(t *testing.T) {
	raw, err := os.ReadFile("../../../inframan.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Agent struct {
				Limits struct {
					MessageChars int `yaml:"message_chars"`
				} `yaml:"limits"`
			} `yaml:"agent"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	need := SeedChars + utf8.RuneCountInString("\n\n") + MaxMessage
	for _, name := range []string{"planner", "planner-lite", "designer"} {
		svc, ok := file.Services[name]
		if !ok {
			t.Fatalf("inframan.yaml has no %s", name)
		}
		if got := svc.Agent.Limits.MessageChars; got < need {
			t.Errorf("%s takes %d characters a message, and a customer's may reach it at %d", name, got, need)
		}
	}
}
