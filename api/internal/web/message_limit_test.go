package web

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/og-inframan/rak/api/internal/store"
)

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 4000: "4,000", 20000: "20,000", 1234567: "1,234,567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

// The longest message a customer may send reaches the planner whole: a
// conversation started again is the seed, a blank line and the message (its
// words and its images named, chat_images.go), and every agent that reads a
// customer's messages takes that many characters (RAK's inframan.yaml,
// limits.message_chars). Else the planner's runtime refuses it with
// message_too_long, after the api took it.
func TestThePlannersTakeTheLongestMessage(t *testing.T) {
	raw, err := os.ReadFile("../../../inframan.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Type  string `yaml:"type"`
			Agent struct {
				Run    string `yaml:"run"`
				Limits struct {
					MessageChars int `yaml:"message_chars"`
				} `yaml:"limits"`
			} `yaml:"agent"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	// The longest a message is told: every character a customer may type,
	// and as many images as a message carries, each with the longest name.
	imgs := make([]store.MessageImage, store.MaxImagesPerMessage)
	for i := range imgs {
		imgs[i] = store.MessageImage{ID: fmt.Sprintf("img_%012d", i), Name: strings.Repeat("n", store.MaxImageName),
			Width: ImageMaxSide, Height: ImageMaxSide}
	}
	data, _ := json.Marshal(store.MessageImages{Images: imgs})
	longest := 0
	for _, which := range []string{store.PlannerFull, store.PlannerLite, store.PlannerDesign} {
		m := store.Message{Role: store.RoleUser, Kind: store.KindText, Text: strings.Repeat("é", MaxMessage), Data: data}
		longest = max(longest, utf8.RuneCountInString(promptOf(m, which)))
	}
	need := SeedChars + utf8.RuneCountInString("\n\n") + longest

	// Each planner, and any agent that is always on (a conversation's).
	names := []string{"planner", "planner-lite", "designer"}
	for _, name := range names {
		if _, ok := file.Services[name]; !ok {
			t.Fatalf("inframan.yaml has no %s", name)
		}
	}
	for name, svc := range file.Services {
		if svc.Type == "agent" && svc.Agent.Run == "always" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if got := file.Services[name].Agent.Limits.MessageChars; got < need {
			t.Errorf("%s takes %d characters a message, and a customer's may reach it at %d", name, got, need)
		}
	}
}
