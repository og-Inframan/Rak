package inframan

import (
	"strings"
	"testing"
)

func TestJudgeOutputReadsWhatTestsAndBuildsSay(t *testing.T) {
	for out, want := range map[string]string{
		// vitest
		" ✓ src/pages/Menu.test.jsx (4 tests) 120ms\n\n Test Files  3 passed (3)\n      Tests  12 passed (12)": OutcomePassed,
		" ❯ src/pages/Menu.test.jsx (4 tests | 1 failed)\n Test Files  1 failed | 2 passed (3)":                OutcomeFailed,
		// go test
		"ok  \tapp\t0.012s\n?   \tapp/internal/db\t[no test files]\nok  \tapp/internal/orders\t0.3s": OutcomePassed,
		"--- FAIL: TestOrders (0.00s)\nFAIL\nFAIL\tapp/internal/orders\t0.2s":                        OutcomeFailed,
		// a build
		"vite v5.4.21 building for production...\n✓ 42 modules transformed.\n✓ built in 1.23s": OutcomePassed,
		"error during build:\nCould not resolve './Cart'":                                      OutcomeFailed,
		"src/App.tsx(3,1): error TS2322: Type 'string' is not assignable":                      OutcomeFailed,
		"npm error code 1\nnpm error path /workspace/frontend":                                 OutcomeFailed,
		"# app/internal/orders\ninternal/orders/orders.go:12:2: undefined: x\nexit status 1":   OutcomeFailed,
		// what says neither
		"Wrote file successfully.":               "",
		"?   \tapp/internal/db\t[no test files]": "",
		"":                                       "",
		"0 failed":                               "",
	} {
		if got := judgeOutput(out); got != want {
			t.Errorf("judgeOutput(%q) = %q, want %q", out, got, want)
		}
	}
	// The summary is at the end of a long output.
	long := strings.Repeat("a line of output\n", 2000) + "Tests  5 passed (5)"
	if got := judgeOutput(long); got != OutcomePassed {
		t.Errorf("a long output's end was not read: %q", got)
	}
}

func TestToolSaysIsTheBuildersOwnFewWords(t *testing.T) {
	for _, c := range []struct{ tool, input, want string }{
		{"bash", `{"command":"npm test","description":"Run the frontend tests"}`, "Run the frontend tests"},
		{"bash", `{"command":"npm test"}`, ""},
		{"todo", `{"todos":[{"content":"Plan","status":"completed"},{"content":"Add the cart\nwith totals","status":"in_progress"}]}`, "Add the cart"},
		{"todo", `{"todos":[{"content":"Plan","status":"pending"}]}`, ""},
		{"subagents", `{"description":"Review the menu","prompt":"a long prompt"}`, "Review the menu"},
		{"write", `{"filePath":"a.js","content":"x"}`, ""},
		{"bash", `not json`, ""},
		{"bash", `{"description":"` + strings.Repeat("x", 150) + `"}`, strings.Repeat("x", 100) + "…"},
	} {
		if got := toolSays(c.tool, c.input); got != c.want {
			t.Errorf("toolSays(%s, %s) = %q, want %q", c.tool, c.input, got, c.want)
		}
	}
}
