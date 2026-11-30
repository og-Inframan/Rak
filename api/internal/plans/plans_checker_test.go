package plans

import "testing"

// TestTheCheckerIsOnForHaikuAndFullBuilders: a plan's steps are checked by
// RAK's checker where its builders are Haiku (Showcase) or full (Pro), and
// not where they are lite (Free, Go Live).
func TestTheCheckerIsOnForHaikuAndFullBuilders(t *testing.T) {
	for id, p := range plans {
		if want := p.Agents == AgentsHaiku || p.Agents == AgentsFull; p.Checker != want {
			t.Errorf("%s: Checker is %v, its agents %s", id, p.Checker, p.Agents)
		}
	}
	for _, id := range []ID{Showcase, Pro} {
		if !Of(id).Checker {
			t.Errorf("%s has no checker", id)
		}
	}
	for _, id := range []ID{Free, GoLive} {
		if Of(id).Checker {
			t.Errorf("%s has a checker", id)
		}
	}
}
