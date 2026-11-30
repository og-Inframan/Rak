package plans

import "testing"

// TestTheCheckerIsTheHaikuBuildersPlansAlone: a plan's steps are checked by
// RAK's checker where its builders are Haiku, and nowhere else.
func TestTheCheckerIsTheHaikuBuildersPlansAlone(t *testing.T) {
	for id, p := range plans {
		if want := p.Agents == AgentsHaiku; p.Checker != want {
			t.Errorf("%s: Checker is %v, its agents %s", id, p.Checker, p.Agents)
		}
	}
	if !Of(Showcase).Checker {
		t.Error("Showcase, the Haiku builders' plan, has no checker")
	}
}
