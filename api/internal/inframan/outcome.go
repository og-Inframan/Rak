package inframan

import (
	"encoding/json"
	"regexp"
	"strings"
)

// toolSays is what the builder said a tool call is for, in its own few words:
// a command's description, the task its task list marks in progress, what it
// asked a helper to do. "" where it said nothing of the kind. Never the
// call's input whole.
func toolSays(tool, input string) string {
	var fields map[string]any
	if json.Unmarshal([]byte(input), &fields) != nil {
		return ""
	}
	var s string
	switch tool {
	case "bash", "subagents":
		s, _ = fields["description"].(string)
	case "todo", "todowrite":
		todos, _ := fields["todos"].([]any)
		for _, t := range todos {
			item, _ := t.(map[string]any)
			if status, _ := item["status"].(string); status == "in_progress" {
				s, _ = item["content"].(string)
				break
			}
		}
	default:
		return ""
	}
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}

// What a test run's or a build's output ends with when it failed, and when
// it passed: vitest's and jest's summaries, go test's and go build's, npm's
// and vite's, TypeScript's.
var (
	failedOutput = []*regexp.Regexp{
		regexp.MustCompile(`\b[1-9][0-9]* (failed|failing)\b`),
		regexp.MustCompile(`(?m)^\s*FAIL\b`),
		regexp.MustCompile(`--- FAIL`),
		regexp.MustCompile(`npm (ERR!|error)`),
		regexp.MustCompile(`(?i)error during build`),
		regexp.MustCompile(`\berror TS[0-9]+`),
		regexp.MustCompile(`exit status [1-9]`),
		regexp.MustCompile(`ELIFECYCLE`),
		regexp.MustCompile(`(?i)\bbuild failed\b`),
		regexp.MustCompile(`(?i)\btests? failed\b`),
		regexp.MustCompile(`Command failed`),
		regexp.MustCompile(`(?m)^panic: `),
	}
	passedOutput = []*regexp.Regexp{
		regexp.MustCompile(`\b[0-9]+ passed\b`),
		regexp.MustCompile(`(?m)^ok\s`),
		regexp.MustCompile(`(?m)^\s*PASS\b`),
		regexp.MustCompile(`\bbuilt in [0-9]`),
		regexp.MustCompile(`(?i)\ball tests passed\b`),
	}
)

// outcomeTail is how much of an output's end is read: where its summary is.
const outcomeTail = 4000

// judgeOutput is how a tool's output says it came out: OutcomeFailed where
// it says something failed, OutcomePassed where it says what ran passed, ""
// where it says neither (most outputs: a file written, a search's matches).
// Only the verdict leaves here.
func judgeOutput(text string) string {
	if len(text) > outcomeTail {
		text = text[len(text)-outcomeTail:]
	}
	for _, re := range failedOutput {
		if re.MatchString(text) {
			return OutcomeFailed
		}
	}
	for _, re := range passedOutput {
		if re.MatchString(text) {
			return OutcomePassed
		}
	}
	return ""
}
