package kit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Plans and credits in the kit: an app's plan decides whether its codes are
// texted, a test number is texted nothing and signs in with its owner's
// code, and a paid plan's codes are charged to the owner.

// The memory store the other tracks test against is the kit's billing too.
var _ Billing = (*storefake.Store)(nil)

// fakeBilling is Billing in memory: each owner's plan, the credits they were
// granted, and what was charged them.
type fakeBilling struct {
	mu       sync.Mutex
	accounts map[string]store.Account
	// granted is each owner's credits this period; an owner it does not
	// name has 8.
	granted map[string]int64
	charges []store.CreditEntry
	// fail is each method's error, by name.
	fail map[string]error
	// accountReads counts Account's calls.
	accountReads int
}

func newFakeBilling() *fakeBilling {
	return &fakeBilling{accounts: map[string]store.Account{}, granted: map[string]int64{}, fail: map[string]error{}}
}

func (f *fakeBilling) Account(_ context.Context, userID string, now time.Time) (store.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accountReads++
	if err := f.fail["Account"]; err != nil {
		return store.Account{}, err
	}
	a, ok := f.accounts[userID]
	if !ok || a.Plan == plans.Free || a.PlanUntil == nil || !a.PlanUntil.After(now) {
		return store.Account{UserID: userID, Plan: plans.Free}, nil
	}
	return a, nil
}

func (f *fakeBilling) spentLocked(userID string) int64 {
	var n int64
	for _, e := range f.charges {
		if e.UserID == userID {
			n += e.Milli
		}
	}
	return n
}

func (f *fakeBilling) CurrentPeriod(_ context.Context, userID string, now time.Time) (store.CreditPeriod, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail["CurrentPeriod"]; err != nil {
		return store.CreditPeriod{}, err
	}
	granted, ok := f.granted[userID]
	if !ok {
		granted = 8 * plans.MilliPerCredit
	}
	return store.CreditPeriod{ID: "period-" + userID, UserID: userID, StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		GrantedMilli: granted, SpentMilli: f.spentLocked(userID)}, nil
}

func (f *fakeBilling) Charge(_ context.Context, e store.CreditEntry, now time.Time) (store.CreditEntry, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail["Charge"]; err != nil {
		return store.CreditEntry{}, false, err
	}
	for _, have := range f.charges {
		if have.Ref == e.Ref && have.RefID == e.RefID {
			return have, false, nil
		}
	}
	e.ID, e.CreatedAt = int64(len(f.charges)+1), now
	f.charges = append(f.charges, e)
	return e, true, nil
}

// setPlan puts the owner on plan for a day.
func (f *fakeBilling) setPlan(userID string, plan plans.ID, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	until := now.Add(24 * time.Hour)
	f.accounts[userID] = store.Account{UserID: userID, Plan: plan, PlanUntil: &until}
}

// setBalance leaves the owner milli-credits this period.
func (f *fakeBilling) setBalance(userID string, milli int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.granted[userID] = milli + f.spentLocked(userID)
}

func (f *fakeBilling) setFail(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[method] = err
}

func (f *fakeBilling) charged() []store.CreditEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.CreditEntry(nil), f.charges...)
}

func (f *fakeBilling) reads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accountReads
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// The sentences the app shows.
const (
	notOnPlanWords  = "Phone codes are not on this app's plan. Sign in with Google."
	outOfCreditWord = "Sign-in codes are paused until this app's owner has credits again."
)

func TestATestNumberIsTextedNothingOnAnyPlan(t *testing.T) {
	for _, plan := range []plans.ID{plans.Free, plans.GoLive, plans.Pro} {
		t.Run(string(plan), func(t *testing.T) {
			h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plan}})
			h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
			// More sends than a texted number may be sent in an hour, at once:
			// nothing is sent, so nothing is held back.
			for i := 0; i < otpPhoneHourly+2; i++ {
				status, out := h.send("bakery", "", "+91 98765 43210")
				if status != http.StatusOK {
					t.Fatalf("send %d to a test number: %d %v", i, status, out)
				}
				wantJSON(t, out, map[string]any{"sent": true, "expires_in": 300, "resend_after": 30})
			}
			if n := len(h.fast.sent()); n != 0 {
				t.Errorf("Fast2SMS was sent %d texts, want none", n)
			}
			if used := h.quota.Used("bakery", KindOTP, h.clock.Now()); used != 0 {
				t.Errorf("the quota counts %d codes, want none: a test number is texted nothing", used)
			}
			if c := h.billing.charged(); len(c) != 0 {
				t.Errorf("charged %v, want nothing", c)
			}
			if h.store.Hash("bakery", "+919876543210") != nil {
				t.Error("a code was kept for a test number")
			}
			// Its code is the one its owner set, and it is not used up.
			for i := 0; i < 3; i++ {
				_, out := h.verify("bakery", "09876543210", "424 242")
				wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
			}
		})
	}

	// The sends counted against no limit of the number's: once it is no test
	// number, a paid app texts it at once.
	h := newOTPHarness(t, otpOptions{})
	h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	for i := 0; i < otpPhoneHourly+2; i++ {
		if status, out := h.send("bakery", "", "9876543210"); status != http.StatusOK {
			t.Fatalf("send %d: %d %v", i, status, out)
		}
	}
	h.numbers.Delete("bakery", "9876543210")
	h.mustSend("bakery", "", "9876543210")
	if c := h.billing.charged(); len(c) != 1 {
		t.Errorf("charged %d codes, want the one texted", len(c))
	}
}

func TestAPlanWithoutPhoneCodesTextsNoOtherNumber(t *testing.T) {
	h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plans.Free}})
	status, out := h.send("bakery", "203.0.113.5", "9876543210")
	if status != http.StatusForbidden || out["code"] != "phone_codes_not_on_plan" || out["error"] != notOnPlanWords {
		t.Fatalf("a Free app's send: %d %v, want 403 phone_codes_not_on_plan", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts, want none", n)
	}
	if used := h.quota.Used("bakery", KindOTP, h.clock.Now()); used != 0 {
		t.Errorf("the quota counts %d codes, want none", used)
	}
	if c := h.billing.charged(); len(c) != 0 {
		t.Errorf("charged %v, want nothing", c)
	}
	// The refusal counted against no limit: a paid app texts the number at
	// once, and the Free app's verify finds no code.
	h.mustSend("salon", "203.0.113.5", "9876543210")
	_, out = h.verify("bakery", "9876543210", "123456")
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
	// A bad number is still a bad number first.
	if status, out := h.send("bakery", "", "12345"); status != http.StatusBadRequest || out["code"] != "bad_phone" {
		t.Errorf("a bad number on Free: %d %v, want 400 bad_phone", status, out)
	}
	// The zero plan, an app whose plan nobody set, gives no codes either.
	h.server.apps = testApps{"bakery": {Slug: "bakery", Owner: "owner-bakery"}}
	if status, out := h.send("bakery", "", "9123456789"); status != http.StatusForbidden || out["code"] != "phone_codes_not_on_plan" {
		t.Errorf("an app with no plan: %d %v, want 403", status, out)
	}
}

func TestAPaidPlansCodesAreChargedToItsOwner(t *testing.T) {
	for _, plan := range []plans.ID{plans.GoLive, plans.Pro} {
		t.Run(string(plan), func(t *testing.T) {
			h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plan}})
			h.mustSend("bakery", "", "9876543210")
			first := h.store.ID("bakery", "+919876543210")
			if !uuidPattern.MatchString(first) {
				t.Fatalf("the code's row has the ID %q, want a UUID", first)
			}
			want := store.CreditEntry{ID: 1, UserID: "owner-bakery", ProjectID: "project-bakery",
				Milli: plans.DefaultRates.MilliOfPaise(plans.DefaultRates.SMSPaise), Ref: store.RefSMS, RefID: first,
				Note: "Sign-in code by SMS", CreatedAt: h.clock.Now()}
			if c := h.billing.charged(); len(c) != 1 || c[0] != want {
				t.Fatalf("charged %+v, want %+v", c, want)
			}
			if want.Milli != 25 {
				t.Errorf("an SMS at 25 paise and ₹10 a credit is %d milli-credits, want 25", want.Milli)
			}

			// Each code texted is charged once, for its own row.
			h.clock.Advance(otpResendAfter)
			h.mustSend("bakery", "", "9876543210")
			second := h.store.ID("bakery", "+919876543210")
			c := h.billing.charged()
			if len(c) != 2 || second == first || c[1].RefID != second {
				t.Fatalf("after a second code: %+v (row %s)", c, second)
			}
			// Another app's codes are its owner's.
			h.mustSend("salon", "", "9123456789")
			if c := h.billing.charged(); len(c) != 3 || c[2].UserID != "owner-salon" || c[2].ProjectID != "project-salon" {
				t.Fatalf("the other app's code: %+v", c)
			}
		})
	}
}

func TestACodeIsChargedAtTheKitsRates(t *testing.T) {
	h := newOTPHarness(t, otpOptions{rates: plans.Rates{SMSPaise: 40, PaisePerCredit: 500}})
	h.mustSend("bakery", "", "9876543210")
	// 40 paise at ₹5 a credit: 0.08 credits.
	if c := h.billing.charged(); len(c) != 1 || c[0].Milli != 80 {
		t.Fatalf("charged %+v, want 80 milli-credits", c)
	}
	if h.server.cfg.Rates.PaisePerDollar != plans.DefaultRates.PaisePerDollar {
		t.Errorf("a rate not given is %d, want the default", h.server.cfg.Rates.PaisePerDollar)
	}
}

func TestNoCodeIsTextedWhileTheOwnerHasNoCredits(t *testing.T) {
	h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plans.Pro}})
	for _, balance := range []int64{0, -25} {
		h.billing.setBalance("owner-bakery", balance)
		status, out := h.send("bakery", "", "9876543210")
		if status != http.StatusForbidden || out["code"] != "owner_out_of_credits" || out["error"] != outOfCreditWord {
			t.Fatalf("a send with %d milli-credits left: %d %v, want 403 owner_out_of_credits", balance, status, out)
		}
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts, want none", n)
	}
	if used := h.quota.Used("bakery", KindOTP, h.clock.Now()); used != 0 {
		t.Errorf("the quota counts %d codes, want none", used)
	}
	if c := h.billing.charged(); len(c) != 0 {
		t.Errorf("charged %v, want nothing", c)
	}
	// A test number signs in all the same: it costs nothing.
	h.numbers.Set("bakery", "9123456789", TestCodeHash(testKeySecret, "bakery", "9123456789", "424242"))
	if status, out := h.send("bakery", "", "9123456789"); status != http.StatusOK {
		t.Fatalf("a test number with no credits: %d %v", status, out)
	}
	// With credits again, at once: the refusals counted against no limit.
	// The charge may take the balance below zero, by the one code.
	h.billing.setBalance("owner-bakery", 1)
	h.mustSend("bakery", "", "9876543210")
	h.clock.Advance(otpResendAfter)
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusForbidden || out["code"] != "owner_out_of_credits" {
		t.Fatalf("after the code that spent the last credit: %d %v, want 403", status, out)
	}
	// Another owner's app is not paused.
	h.mustSend("salon", "", "9876543211")
}

func TestACodeFast2SMSDidNotTextIsNotCharged(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	h.fast.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"return":false,"status_code":996,"message":"Before using OTP SMS API, complete KYC."}`))
	})
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusBadGateway {
		t.Fatalf("send: %d %v, want 502", status, out)
	}
	if c := h.billing.charged(); len(c) != 0 {
		t.Errorf("charged %v for a code not texted", c)
	}
}

func TestACodeTextedIsSentEvenWhereItsChargeIsLost(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	h.billing.setFail("Charge", errors.New("the database went away"))
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusOK || out["sent"] != true {
		t.Fatalf("send: %d %v: the person has their code", status, out)
	}
	logs := h.logs.String()
	id := h.store.ID("bakery", "+919876543210")
	if !strings.Contains(logs, "could not be charged") || !strings.Contains(logs, id) || !strings.Contains(logs, "owner-bakery") {
		t.Errorf("the log does not name the charge lost: %s", logs)
	}
}

func TestCreditsThatCannotBeReadTextNothing(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	h.billing.setFail("CurrentPeriod", errors.New("the database went away"))
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send: %d %v, want 503 unavailable", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
	// It counted against no limit.
	h.billing.setFail("CurrentPeriod", nil)
	h.mustSend("bakery", "", "9876543210")

	// A kit with no billing texts no paid plan's code, and still signs in a
	// test number.
	h = newOTPHarness(t, otpOptions{noBilling: true})
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send with no billing: %d %v, want 503 unavailable", status, out)
	}
	h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusOK {
		t.Fatalf("a test number with no billing: %d %v", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
}

// An app whose plan could not be read texts no code, and is served what asks
// nothing of its plan: its test numbers sign in.
func TestAPlanThatCannotBeReadTextsNothing(t *testing.T) {
	h := newOTPHarness(t, otpOptions{})
	app := testApp("bakery", plans.Pro)
	app.Plan, app.PlanError = plans.Plan{}, errors.New("the database went away")
	h.server.apps = testApps{"bakery": app}
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send: %d %v, want 503 unavailable", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
	if logs := h.logs.String(); !strings.Contains(logs, "plan could not be read") {
		t.Errorf("the log: %s", logs)
	}
	h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusOK {
		t.Fatalf("a test number: %d %v", status, out)
	}
	_, out := h.verify("bakery", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
}

// brokenTestNumbers cannot be read.
type brokenTestNumbers struct{}

func (brokenTestNumbers) TestNumber(context.Context, string, string) (TestNumber, bool, error) {
	return TestNumber{}, false, errors.New("the database went away")
}

func TestTestNumbersThatCannotBeReadAreUnavailable(t *testing.T) {
	h := newOTPHarness(t, otpOptions{numbers: brokenTestNumbers{}})
	if status, out := h.send("bakery", "", "9876543210"); status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("send: %d %v, want 503 unavailable", status, out)
	}
	if status, out := h.verify("bakery", "9876543210", "123456"); status != http.StatusServiceUnavailable || out["code"] != "unavailable" {
		t.Fatalf("verify: %d %v, want 503 unavailable", status, out)
	}
	if n := len(h.fast.sent()); n != 0 {
		t.Errorf("Fast2SMS was sent %d texts", n)
	}
}

func TestATestNumbersCodeIsTheOneItsOwnerSet(t *testing.T) {
	h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plans.Free, "salon": plans.Free}})
	// RAK's api keeps a number as NormalizePhone gives it, its 10 digits,
	// and hashes the code with them; a try is the number in any form.
	h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	h.numbers.Set("bakery", "9123456789", TestCodeHash(testKeySecret, "bakery", "9123456789", "135790"))
	for phone, code := range map[string]string{
		"+91 98765 43210": "424242",
		"9123456789":      "135790",
		"091234 56789":    "135790",
		"919876543210":    "424242",
	} {
		digits, _ := normalizePhone(phone)
		_, out := h.verify("bakery", phone, code)
		wantJSON(t, out, map[string]any{"verified": true, "phone": "+91" + digits})
	}
	// A hash made with the number written another way is not its code's.
	h.numbers.Set("bakery", "9000000001", TestCodeHash(testKeySecret, "bakery", "919000000001", "246802"))
	_, out := h.verify("bakery", "9000000001", "246802")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	_, out = h.verify("bakery", "9876543210", "135790")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})

	// Another app's number is not this app's, and a code hashed for this
	// app opens no other's: the hash names the app.
	_, out = h.verify("salon", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": false, "expired": true})
	h.numbers.Set("salon", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	_, out = h.verify("salon", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	// Nor is a sent code's hash a test code's.
	h.numbers.Set("salon", "9123456789", codeHash(testKeySecret, "salon", "+919123456789", "424242"))
	_, out = h.verify("salon", "9123456789", "424242")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
}

func TestATestNumberTakesFiveWrongCodesIn15Minutes(t *testing.T) {
	h := newOTPHarness(t, otpOptions{plans: map[string]plans.ID{"bakery": plans.Free}})
	h.numbers.Set("bakery", "9876543210", TestCodeHash(testKeySecret, "bakery", "9876543210", "424242"))
	h.numbers.Set("salon", "9876543210", TestCodeHash(testKeySecret, "salon", "9876543210", "424242"))

	_, out := h.verify("bakery", "9876543210", "000000")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 4})
	// The right code is no wrong try.
	_, out = h.verify("bakery", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
	h.clock.Advance(time.Minute)
	for left := 3; left >= 0; left-- {
		_, out := h.verify("bakery", "9876543210", "111111")
		wantJSON(t, out, map[string]any{"verified": false, "attempts_left": left})
	}
	// Five wrong: the number takes no try, the right code among them, until
	// the first is 15 minutes old.
	status, body, header := h.call("/v1/otp/verify", "bakery", "", map[string]string{"phone": "9876543210", "code": "424242"})
	if status != http.StatusTooManyRequests || body["code"] != "too_many" || body["retry_after"] != float64(14*60) {
		t.Fatalf("a try after five wrong: %d %v, want 429 too_many, retry_after 840", status, body)
	}
	if header.Get("Retry-After") != "840" {
		t.Errorf("Retry-After is %q", header.Get("Retry-After"))
	}
	if msg, _ := body["error"].(string); !strings.Contains(msg, "too many wrong codes") || !strings.Contains(msg, "14 minutes") {
		t.Errorf("the refusal says %q", msg)
	}
	// Another app's test number of the same phone is held apart, and a send
	// still answers as one sent.
	_, out = h.verify("salon", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
	if status, _ := h.send("bakery", "", "9876543210"); status != http.StatusOK {
		t.Errorf("a send to a locked test number: %d, want 200", status)
	}
	// A send replaces no test code, so it frees no tries.
	if status, _ := h.verify("bakery", "9876543210", "424242"); status != http.StatusTooManyRequests {
		t.Errorf("a try after a send: %d, want 429", status)
	}

	h.clock.Advance(14*time.Minute - time.Second)
	if status, _ := h.verify("bakery", "9876543210", "424242"); status != http.StatusTooManyRequests {
		t.Errorf("a second before the first wrong code is 15 minutes old: %d, want 429", status)
	}
	h.clock.Advance(time.Second)
	_, out = h.verify("bakery", "9876543210", "424242")
	wantJSON(t, out, map[string]any{"verified": true, "phone": "+919876543210"})
	_, out = h.verify("bakery", "9876543210", "000000")
	wantJSON(t, out, map[string]any{"verified": false, "attempts_left": 0})
}

// The kit's charge, through the memory store the other tracks test against:
// the plan is the account's, the balance its period's, and the charge its
// period's entry.
func TestACodeIsChargedThroughRAKsBilling(t *testing.T) {
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	st := storefake.New(clock.Now)
	ctx := context.Background()
	owner, err := st.UpsertGoogleUser(ctx, "owner@example.com", "Owner", "sub-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SetPlan(ctx, owner.ID, plans.GoLive, ptr(clock.Now().Add(30*24*time.Hour)), clock.Now()); err != nil {
		t.Fatal(err)
	}
	h := newOTPHarness(t, otpOptions{billing: st})
	h.server.cfg.Now = clock.Now
	h.server.apps = testApps{"bakery": {Slug: "bakery", ProjectID: "project-bakery", Owner: owner.ID,
		Plan: mustPlanOf(t, st, owner.ID, clock.Now)}}
	h.mustSend("bakery", "", "9876543210")
	entries, err := st.CreditEntries(ctx, owner.ID, 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries: %+v %v", entries, err)
	}
	e := entries[0]
	if e.Ref != store.RefSMS || e.RefID != h.store.ID("bakery", "+919876543210") || e.Milli != 25 || e.Note != "Sign-in code by SMS" {
		t.Fatalf("the entry is %+v", e)
	}
	period, err := st.CurrentPeriod(ctx, owner.ID, clock.Now())
	if err != nil || period.BalanceMilli() != 30*plans.MilliPerCredit-25 {
		t.Fatalf("the balance after one code: %+v %v", period, err)
	}
}

func ptr[T any](v T) *T { return &v }

func mustPlanOf(t *testing.T, accounts Accounts, owner string, now func() time.Time) plans.Plan {
	t.Helper()
	p, err := newPlanCache(accounts, now).planOf(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAnOwnersPlanIsKeptAMinute(t *testing.T) {
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	b := newFakeBilling()
	c := newPlanCache(b, clock.Now)
	ctx := context.Background()
	planOf := func(owner string) plans.ID {
		t.Helper()
		p, err := c.planOf(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	if p := planOf("u1"); p != plans.Free || b.reads() != 1 {
		t.Fatalf("an owner who never paid: %s, %d reads", p, b.reads())
	}
	b.setPlan("u1", plans.GoLive, clock.Now())
	clock.Advance(planLifetime - time.Second)
	if p := planOf("u1"); p != plans.Free || b.reads() != 1 {
		t.Fatalf("within the minute: %s, %d reads, want the plan kept", p, b.reads())
	}
	clock.Advance(time.Second)
	if p := planOf("u1"); p != plans.GoLive || b.reads() != 2 {
		t.Fatalf("a minute on: %s, %d reads, want the plan read again", p, b.reads())
	}
	// Owners are kept apart.
	if p := planOf("u2"); p != plans.Free || b.reads() != 3 {
		t.Fatalf("another owner: %s, %d reads", p, b.reads())
	}

	// A paid plan that ends within the minute is read again as it ends.
	until := clock.Now().Add(planLifetime + 20*time.Second)
	b.mu.Lock()
	b.accounts["u3"] = store.Account{UserID: "u3", Plan: plans.Pro, PlanUntil: &until}
	b.mu.Unlock()
	if p := planOf("u3"); p != plans.Pro {
		t.Fatalf("u3: %s", p)
	}
	clock.Advance(planLifetime)
	if p := planOf("u3"); p != plans.Pro {
		t.Fatalf("u3 a minute on: %s", p)
	}
	clock.Advance(20 * time.Second)
	if p := planOf("u3"); p != plans.Free {
		t.Fatalf("u3 as its plan ends: %s, want Free at once", p)
	}

	// A plan that could not be read is an error, and is not kept.
	b.setFail("Account", errors.New("the database went away"))
	if _, err := c.planOf(ctx, "u4"); err == nil {
		t.Fatal("an unreadable plan read as one")
	}
	b.setFail("Account", nil)
	reads := b.reads()
	if p := planOf("u4"); p != plans.Free || b.reads() != reads+1 {
		t.Fatalf("u4 after the error: %s, %d reads", p, b.reads()-reads)
	}
}

func TestPlansKeptAreBounded(t *testing.T) {
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	c := newPlanCache(newFakeBilling(), clock.Now)
	for i := 0; i < maxKeptPlans+10; i++ {
		if _, err := c.planOf(context.Background(), fmt.Sprint("owner-", i)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(c.kept); n > maxKeptPlans {
		t.Fatalf("%d plans kept, want %d at most", n, maxKeptPlans)
	}
}

func TestACodeIDIsAUUID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id, err := newCodeID()
		if err != nil || !uuidPattern.MatchString(id) || seen[id] {
			t.Fatalf("%q %v", id, err)
		}
		seen[id] = true
	}
}
