package kit

import (
	"strings"
	"testing"
	"time"
)

func TestParseStaffReadsTheSettingAsRAKAppsDo(t *testing.T) {
	list, err := ParseStaff("Asha.Bakes@Gmail.com (owner), +91 98765 43210\n09123456789, 919000000001")
	if err != nil {
		t.Fatal(err)
	}
	want := []Staff{
		{Email: "asha.bakes@gmail.com", Owner: true},
		{Phone: "+919876543210"},
		{Phone: "+919123456789"},
		{Phone: "+919000000001"},
	}
	if len(list) != len(want) {
		t.Fatalf("%v", list)
	}
	for i := range want {
		if list[i] != want[i] {
			t.Errorf("entry %d is %+v, want %+v", i, list[i], want[i])
		}
	}
	if got := strings.Join(StaffWho(list), ","); got != "asha.bakes@gmail.com,+919876543210,+919123456789,+919000000001" {
		t.Fatalf("StaffWho %s", got)
	}
	if list[0].String() != "asha.bakes@gmail.com (owner)" {
		t.Fatalf("String %q", list[0].String())
	}
}

func TestParseStaffRefusesWhatItCannotRead(t *testing.T) {
	for setting, says := range map[string]string{
		"":                                   "names no one",
		"a@b.example,,c@d.example":           "empty entry",
		"Asha <asha@example.com>":            "no name",
		"asha@":                              "not an email",
		"12345":                              "neither",
		"+1 415 555 0100":                    "neither",
		"asha@example.com, ASHA@example.com": "twice",
		"asha@example.com (Owner)":           "no name",
	} {
		_, err := ParseStaff(setting)
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("ParseStaff(%q) = %v, want an error saying %q", setting, err, says)
		}
	}
}

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"9876543210": "+919876543210", "+91 98765 43210": "+919876543210", "09876543210": "+919876543210",
		"919876543210": "+919876543210", "5876543210": "", "98765": "", "+1 9876543210": "",
	} {
		got, ok := NormalizePhone(in)
		if got != want || ok != (want != "") {
			t.Errorf("NormalizePhone(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
}

func TestThePINOpensAndHoldsOffGuessing(t *testing.T) {
	now := time.Now()
	p := NewPIN(" 4321 ", func() time.Time { return now })
	if !p.Set() {
		t.Fatal("no PIN set")
	}
	if r := p.Check("v1", "4321"); r != nil {
		t.Fatalf("the right PIN: %+v", r)
	}
	for i := range MaxWrongPINs {
		r := p.Check("v1", "0000")
		if r == nil || r.Code != "wrong_pin" || r.Status != 401 {
			t.Fatalf("wrong PIN %d: %+v", i, r)
		}
	}
	if r := p.Check("v1", "4321"); r == nil || r.Code != "too_many" || r.Status != 429 || r.Wait <= 0 {
		t.Fatalf("after 10 wrong, the right PIN: %+v", r)
	}
	if r := p.Check("v2", "4321"); r != nil {
		t.Fatalf("another visitor: %+v", r)
	}
	now = now.Add(PINWindow)
	if r := p.Check("v1", "4321"); r != nil {
		t.Fatalf("after the window: %+v", r)
	}
	if r := NewPIN("", nil).Check("v", "4321"); r == nil || r.Code != "no_pin" {
		t.Fatalf("no PIN set: %+v", r)
	}
}

func TestVisitorIsTheIngresssAddress(t *testing.T) {
	if got := Visitor([]string{"1.1.1.1, 203.0.113.7"}, "10.0.0.1"); got != "203.0.113.7" {
		t.Fatalf("%q", got)
	}
	if got := Visitor(nil, "10.0.0.1"); got != "10.0.0.1" {
		t.Fatalf("%q", got)
	}
}
