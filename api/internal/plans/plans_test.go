package plans

import "testing"

func TestCreditsOfWhatRAKSpends(t *testing.T) {
	r := DefaultRates
	cases := []struct {
		micros, milli int64
	}{
		{0, 0},
		{1, 1},              // a millionth of a dollar is never nothing
		{1_000_000, 8_800},  // $1 is ₹88, 8.8 credits
		{3_590_000, 31_592}, // Opus step 1 as measured: ₹316, 31.6 credits
		{113_637, 1_001},    // just over ₹10
	}
	for _, c := range cases {
		if got := r.MilliOfMicros(c.micros); got != c.milli {
			t.Errorf("MilliOfMicros(%d) = %d, want %d", c.micros, got, c.milli)
		}
	}
	if got := r.MilliOfPaise(r.SMSPaise); got != 25 {
		t.Errorf("an SMS is %d milli-credits", got)
	}
	if got := r.PaiseOfMilli(8 * MilliPerCredit); got != 80_00 {
		t.Errorf("8 credits cost %d paise", got)
	}
}

func TestCreditsReadAsTheCustomerSeesThem(t *testing.T) {
	for milli, want := range map[int64]string{8000: "8.0", 6499: "6.4", 99: "0.0", 0: "0.0", -1: "-0.1", -1500: "-1.5"} {
		if got := Credits(milli); got != want {
			t.Errorf("Credits(%d) = %q, want %q", milli, got, want)
		}
	}
}

func TestPricesWithGST(t *testing.T) {
	gl, _ := ProductOf(GoLiveMonth)
	if WithGST(gl.PricePaise) != 588_82 || Rupees(gl.PricePaise) != "₹499" {
		t.Fatalf("Go Live: %d %s", WithGST(gl.PricePaise), Rupees(gl.PricePaise))
	}
	pro, _ := ProductOf(ProMonth)
	if Rupees(pro.PricePaise) != "₹1,760" || Rupees(WithGST(pro.PricePaise)) != "₹2,076.80" {
		t.Fatalf("Pro: %s %s", Rupees(pro.PricePaise), Rupees(WithGST(pro.PricePaise)))
	}
	if Rupees(1234567_00) != "₹12,34,567" {
		t.Fatalf("grouping %s", Rupees(1234567_00))
	}
}

func TestPlansAndShapes(t *testing.T) {
	if Of("nope").ID != Free || !Known(Pro) || Known("nope") {
		t.Fatal("unknown plans read as free")
	}
	free := Of(Free)
	if free.ShapeOn(false) != (Shape{AgentsLite, HostingAlwaysOn}) || free.ShapeOn(true) != (Shape{AgentsLite, HostingScaleToZero}) {
		t.Fatal("free's shape")
	}
	for _, p := range All() {
		s, ok := ParseShape(p.Shape().String())
		if !ok || s != p.Shape() {
			t.Fatalf("%s's shape does not read back", p.ID)
		}
	}
	if _, ok := ParseShape(""); ok {
		t.Fatal("an empty shape read")
	}
	if s, ok := ParseShape("haiku/scale_to_zero"); !ok || s != (Shape{AgentsHaiku, HostingScaleToZero}) {
		t.Fatal("the Haiku shape does not read back")
	}
	if low, high := StepCredits(AgentsHaiku); low != 1 || high != 3 {
		t.Fatalf("a Haiku step's estimate %d to %d", low, high)
	}
	if Of(Pro).MinToBuild() != MinToBuildFull || Of(Free).MinToBuild() != MinToBuildLite {
		t.Fatal("gates")
	}
	if len(Products()) != 4 || Products()[0].ID != GoLiveMonth || Products()[3].ID != DoneForYou {
		t.Fatal("products' order")
	}
}

// Showcase is RAK's own: Pro's planner and designs, its builders on Haiku,
// on Free's hosting and shared database, given from the admin alone, never
// listed or sold.
func TestShowcaseIsProsAgentsOnFreesHosting(t *testing.T) {
	s := Of(Showcase)
	if !Known(Showcase) || s.ID != Showcase || !s.Internal {
		t.Fatalf("%+v", s)
	}
	if s.Shape() != (Shape{AgentsHaiku, HostingScaleToZero}) || s.Designs != Of(Pro).Designs || s.MinToBuild() != MinToBuildLite {
		t.Fatalf("its shape %v, designs %d", s.Shape(), s.Designs)
	}
	if !s.Gallery || s.MaxApps <= Of(Pro).MaxApps {
		t.Fatalf("%+v", s)
	}
	for _, p := range All() {
		if p.ID == Showcase || p.Internal {
			t.Fatal("All lists an internal plan")
		}
	}
	given := Given()
	if len(given) != len(All())+1 || given[len(given)-1].ID != Showcase {
		t.Fatalf("Given %v", given)
	}
	for _, p := range Products() {
		if p.Plan == Showcase {
			t.Fatal("Showcase is sold")
		}
	}
}

// An Android app of a live app (docs/plans/android-app.md) is Go Live's and
// Pro's, never Free's; Go Live is the cheapest plan with it.
func TestAndroidAppsAreGoLiveAndPros(t *testing.T) {
	for id, want := range map[ID]bool{Free: false, GoLive: true, Pro: true, Showcase: true} {
		if got := Of(id).Android; got != want {
			t.Errorf("%s's Android is %v, want %v", id, got, want)
		}
	}
	p, ok := CheapestWith(func(p Plan) bool { return p.Android })
	if !ok || p.ID != GoLive {
		t.Fatalf("the cheapest plan with Android is %v %v", p.ID, ok)
	}
	if _, ok := CheapestWith(func(Plan) bool { return false }); ok {
		t.Fatal("a plan of nothing")
	}
}

// An app's own domain is Go Live's and Pro's (and Showcase's, RAK's own),
// never Free's; Go Live is the cheapest plan with it.
func TestCustomDomainsAreGoLiveAndPros(t *testing.T) {
	for id, want := range map[ID]bool{Free: false, GoLive: true, Pro: true, Showcase: true} {
		if got := Of(id).CustomDomains; got != want {
			t.Errorf("%s's CustomDomains is %v, want %v", id, got, want)
		}
	}
	if p, ok := CheapestWith(func(p Plan) bool { return p.CustomDomains }); !ok || p.ID != GoLive {
		t.Fatalf("the cheapest plan with own domains is %v %v", p.ID, ok)
	}
}

// Online payments through the owner's own Razorpay account are the paid
// plans', and Showcase's (RAK's own apps, on test keys).
func TestPaymentsAreThePaidPlans(t *testing.T) {
	for id, want := range map[ID]bool{Free: false, GoLive: true, Pro: true, Showcase: true} {
		if got := Of(id).Payments; got != want {
			t.Errorf("%s's Payments is %v, want %v", id, got, want)
		}
	}
	if p, ok := CheapestWith(func(p Plan) bool { return p.Payments }); !ok || p.ID != GoLive {
		t.Errorf("the cheapest plan with payments is %v", p.ID)
	}
}
