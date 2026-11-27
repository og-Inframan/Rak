package config

import (
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// Plans and credits' settings (docs/plans/plans-and-credits.md): each has its
// default, and a value that cannot be read stops the api.
func TestThePlansSettingsDefaults(t *testing.T) {
	c, err := LoadAPI(env(apiEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.PlannerLiteURL != "" || c.DesignerURL != "" || c.KnativeReady || len(c.AdminEmails) != 0 || c.FreeDBInstall != "" {
		t.Fatalf("unset: %q %q %v %v %q", c.PlannerLiteURL, c.DesignerURL, c.KnativeReady, c.AdminEmails, c.FreeDBInstall)
	}
	if c.FreeDayCapPaise != 500_00 || c.FreeMonthCapPaise != 10_000_00 {
		t.Fatalf("Free's caps %d %d", c.FreeDayCapPaise, c.FreeMonthCapPaise)
	}
	if c.Rates != plans.DefaultRates || c.PlanSyncEvery != 5*time.Minute {
		t.Fatalf("rates %+v, sync every %v", c.Rates, c.PlanSyncEvery)
	}
	if c.PaymentsReady() {
		t.Fatal("payments with no Razorpay account")
	}
}

func TestThePlansSettings(t *testing.T) {
	m := apiEnv()
	m["PLANNER_LITE_URL"] = "http://planner-lite-v1-00001.rak.svc.cluster.local/"
	m["DESIGNER_URL"] = "http://designer-v1-00001.rak.svc.cluster.local/"
	m["RAK_KNATIVE_READY"] = "true"
	m["RAK_FREE_DB_INSTALL"] = " rak-free-apps "
	m["RAK_ADMIN_EMAILS"] = " ana@rak.example, ,ravi@rak.example "
	m["RAK_FREE_DAY_CAP_RUPEES"] = "0"
	m["RAK_FREE_MONTH_CAP_RUPEES"] = "2500"
	m["RAK_PAISE_PER_DOLLAR"] = "9000"
	m["RAK_PAISE_PER_CREDIT"] = "500"
	m["RAK_SMS_PAISE"] = "30"
	m["RAK_PLAN_SYNC_EVERY"] = "90s"
	m["RAZORPAY_KEY_ID"] = "rzp_live_abc"
	m["RAZORPAY_KEY_SECRET"] = "shh"
	m["RAZORPAY_WEBHOOK_SECRET"] = "hook"
	c, err := LoadAPI(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.PlannerLiteURL != "http://planner-lite-v1-00001.rak.svc.cluster.local" || !c.KnativeReady || c.FreeDBInstall != "rak-free-apps" {
		t.Fatalf("%q %v %q", c.PlannerLiteURL, c.KnativeReady, c.FreeDBInstall)
	}
	if c.DesignerURL != "http://designer-v1-00001.rak.svc.cluster.local" {
		t.Fatalf("the designer %q", c.DesignerURL)
	}
	if strings.Join(c.AdminEmails, "|") != "ana@rak.example|ravi@rak.example" {
		t.Fatalf("admins %q", c.AdminEmails)
	}
	if c.FreeDayCapPaise != 0 || c.FreeMonthCapPaise != 2500_00 {
		t.Fatalf("caps %d %d", c.FreeDayCapPaise, c.FreeMonthCapPaise)
	}
	if c.Rates != (plans.Rates{PaisePerDollar: 9000, PaisePerCredit: 500, SMSPaise: 30}) || c.PlanSyncEvery != 90*time.Second {
		t.Fatalf("rates %+v, every %v", c.Rates, c.PlanSyncEvery)
	}
	if !c.PaymentsReady() || c.Razorpay != (Razorpay{KeyID: "rzp_live_abc", KeySecret: "shh", WebhookSecret: "hook"}) {
		t.Fatalf("razorpay %+v", c.Razorpay)
	}
}

func TestWhatStopsTheAPIInThePlansSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		set  map[string]string
		says string
	}{
		"a lite planner of nowhere":  {map[string]string{"PLANNER_LITE_URL": "planner-lite:8080"}, "PLANNER_LITE_URL is"},
		"a designer of nowhere":      {map[string]string{"DESIGNER_URL": "designer:8080"}, "DESIGNER_URL is"},
		"knative of maybe":           {map[string]string{"RAK_KNATIVE_READY": "maybe"}, "RAK_KNATIVE_READY is \"maybe\": it must be true or false"},
		"a shared database of words": {map[string]string{"RAK_FREE_DB_INSTALL": "Free Apps"}, "RAK_FREE_DB_INSTALL is \"Free Apps\": it must be an install's name"},
		"a cap below nothing":        {map[string]string{"RAK_FREE_DAY_CAP_RUPEES": "-1"}, "RAK_FREE_DAY_CAP_RUPEES is \"-1\": it must be a whole number, 0 or more"},
		"a cap of words":             {map[string]string{"RAK_FREE_MONTH_CAP_RUPEES": "lots"}, "RAK_FREE_MONTH_CAP_RUPEES"},
		"a rupee of nothing":         {map[string]string{"RAK_PAISE_PER_DOLLAR": "0"}, "RAK_PAISE_PER_DOLLAR"},
		"a credit of nothing":        {map[string]string{"RAK_PAISE_PER_CREDIT": "0"}, "RAK_PAISE_PER_CREDIT"},
		"an SMS below nothing":       {map[string]string{"RAK_SMS_PAISE": "-5"}, "RAK_SMS_PAISE"},
		"a sync of words":            {map[string]string{"RAK_PLAN_SYNC_EVERY": "often"}, "RAK_PLAN_SYNC_EVERY is \"often\": it must be a duration"},
		"a sync of nothing":          {map[string]string{"RAK_PLAN_SYNC_EVERY": "0s"}, "RAK_PLAN_SYNC_EVERY"},
		"a key id without a secret":  {map[string]string{"RAZORPAY_KEY_ID": "rzp", "RAZORPAY_WEBHOOK_SECRET": "h"}, "RAZORPAY_KEY_SECRET is not set"},
		"a secret without a key id":  {map[string]string{"RAZORPAY_KEY_SECRET": "s"}, "RAZORPAY_KEY_ID is not set"},
		"payments with no webhooks":  {map[string]string{"RAZORPAY_KEY_ID": "rzp", "RAZORPAY_KEY_SECRET": "s"}, "RAZORPAY_WEBHOOK_SECRET is not set"},
	} {
		t.Run(name, func(t *testing.T) {
			m := apiEnv()
			for k, v := range tc.set {
				m[k] = v
			}
			if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("got %v, want it to say %q", err, tc.says)
			}
		})
	}
}

func TestTheKitReadsTheRatesTheAPIDoes(t *testing.T) {
	k, err := LoadKit(env(kitEnv()))
	if err != nil || k.Rates != plans.DefaultRates {
		t.Fatalf("default rates %+v %v", k.Rates, err)
	}
	e := kitEnv()
	e["RAK_SMS_PAISE"] = "40"
	if k, err := LoadKit(env(e)); err != nil || k.Rates.SMSPaise != 40 {
		t.Fatalf("RAK_SMS_PAISE %+v %v", k.Rates, err)
	}
}
