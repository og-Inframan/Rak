package store

import "testing"

func TestLookOf(t *testing.T) {
	sunrise := testPalette
	old := ChosenDesign{DesignCard: DesignCard{Name: "Old", Palette: sunrise}}
	harbour := sunrise
	harbour.Name = "Harbour"
	newer := ChosenDesign{DesignCard: DesignCard{Name: "New", Palette: harbour}}
	spec := &Spec{Palette: &sunrise, Design: &old}
	if pal, d := LookOf(spec, nil); pal.Name != "Sunrise" || d.Name != "Old" {
		t.Fatalf("the spec's: %v %v", pal, d)
	}
	rs := []Redesign{{Status: RedesignProposed, Design: &newer}, {Status: RedesignDone, Design: &newer}}
	if pal, d := LookOf(spec, rs); pal.Name != "Harbour" || d.Name != "New" {
		t.Fatalf("the redesign's: %v %v", pal, d)
	}
	if pal, d := LookOf(&Spec{Palette: &sunrise}, rs[:1]); pal.Name != "Sunrise" || d != nil {
		t.Fatalf("a palette alone: %v %v", pal, d)
	}
	if pal, d := LookOf(nil, nil); pal != nil || d != nil {
		t.Fatalf("none: %v %v", pal, d)
	}
}
