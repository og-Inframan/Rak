package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTheClientSendsAsFast2SMSDocumentsIt(t *testing.T) {
	var got struct {
		path, auth, contentType string
		body                    map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.auth, got.contentType = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got.body)
		_, _ = io.WriteString(w, `{"messaging_product":"whatsapp","contacts":[{"input":"919876543210","wa_id":"919876543210"}],"messages":[{"id":"wamid.HBgM","message_status":"accepted"}]}`)
	}))
	defer srv.Close()
	c := NewClient(testKey)
	c.BaseURL = srv.URL
	ctx := context.Background()

	id, err := c.Send(ctx, testNumberID, "919876543210", TextMessage("Hello"))
	if err != nil || id != "wamid.HBgM" {
		t.Fatalf("%q %v", id, err)
	}
	if got.path != "/dev/whatsapp/v26.0/"+testNumberID+"/messages" || got.auth != testKey || got.contentType != "application/json" {
		t.Fatalf("%+v", got)
	}
	if got.body["messaging_product"] != "whatsapp" || got.body["recipient_type"] != "individual" || got.body["to"] != "919876543210" ||
		got.body["type"] != "text" || got.body["text"].(map[string]any)["body"] != "Hello" {
		t.Fatalf("the body %v", got.body)
	}

	// Reply buttons, held to Meta's limits.
	long := strings.Repeat("word ", 300)
	_, err = c.Send(ctx, testNumberID, "919876543210", ButtonsMessage(long, "a footer", []Button{
		{ID: "b:1", Title: "Build with the first design"}, {ID: "b:2", Title: "Two"}, {ID: "b:3", Title: "Three"}, {ID: "b:4", Title: "Four"}}))
	if err != nil {
		t.Fatal(err)
	}
	in := got.body["interactive"].(map[string]any)
	buttons := in["action"].(map[string]any)["buttons"].([]any)
	if in["type"] != "button" || len(buttons) != 3 || len([]rune(in["body"].(map[string]any)["text"].(string))) > MaxButtonsBody {
		t.Fatalf("%v", in)
	}
	first := buttons[0].(map[string]any)["reply"].(map[string]any)
	if first["id"] != "b:1" || len([]rune(first["title"].(string))) > MaxButtonTitle {
		t.Fatalf("%v", first)
	}

	// A template, its parameters on one line.
	_, err = c.Send(ctx, testNumberID, "919876543210", TemplateMessage("rak_app_live", "en", []string{"Rosie's\nBakery", "https://x.example"}))
	if err != nil {
		t.Fatal(err)
	}
	tpl := got.body["template"].(map[string]any)
	params := tpl["components"].([]any)[0].(map[string]any)["parameters"].([]any)
	if tpl["name"] != "rak_app_live" || tpl["language"].(map[string]any)["code"] != "en" || params[0].(map[string]any)["text"] != "Rosie's Bakery" {
		t.Fatalf("%v", tpl)
	}

	// Read, with RAK typing.
	if err := c.MarkRead(ctx, testNumberID, "wamid.in", true); err != nil {
		t.Fatal(err)
	}
	if got.body["status"] != "read" || got.body["message_id"] != "wamid.in" || got.body["typing_indicator"] == nil {
		t.Fatalf("%v", got.body)
	}
	if _, err := c.Send(ctx, "not-digits", "919876543210", TextMessage("x")); err == nil {
		t.Fatal("a phone number ID that is not one")
	}
	if _, err := c.Send(ctx, testNumberID, "+91 98765", TextMessage("x")); err == nil {
		t.Fatal("a number that is not one")
	}
}

func TestTheClientSaysNothingOfTheKey(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   int
		words  string
	}{
		{400, `{"error":{"message":"Re-engagement message","code":131047,"error_data":{"details":"More than 24 hours have passed"}}}`, 131047, "Re-engagement message: More than 24 hours"},
		{401, `{"return":false,"status_code":412,"message":"Invalid Authentication, Check Authorization Key ` + testKey + `"}`, 412, "Invalid Authentication"},
		{200, `{"return":false,"status_code":416,"message":["You don't have sufficient wallet balance"]}`, 416, "sufficient wallet"},
		{502, `<html>bad gateway</html>`, 0, "bad gateway"},
		{400, `{"error":{"message":"(#131030) 919876543210 is not in the allowed list","code":131030}}`, 131030, "…3210 is not in the allowed list"},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		c := NewClient(testKey)
		c.BaseURL = srv.URL
		_, err := c.Send(context.Background(), testNumberID, "919876543210", TextMessage("x"))
		srv.Close()
		var api *APIError
		if !errors.As(err, &api) || api.Code != tc.code || !strings.Contains(err.Error(), tc.words) {
			t.Fatalf("%d %s: %v", tc.status, tc.body, err)
		}
		if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "919876543210") {
			t.Fatalf("the error says the key or the number: %v", err)
		}
		if tc.code == CodeOutsideWindow && !OutsideWindow(err) {
			t.Fatal("outside the window")
		}
	}
	c := NewClient(testKey)
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%#v", c), fmt.Sprintf("%+v", *c), fmt.Sprintf("%v", c)} {
		if strings.Contains(s, testKey) {
			t.Fatalf("printed, the client says its key: %s", s)
		}
	}
}

func TestTheClientFollowsNoRedirectAndGivesUpInTime(t *testing.T) {
	asked := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++ }))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient(testKey)
	c.BaseURL = srv.URL
	if _, err := c.Send(context.Background(), testNumberID, "919876543210", TextMessage("x")); err == nil {
		t.Fatal("a redirect taken for an answer")
	}
	if asked != 0 {
		t.Fatal("the redirect was followed, the key with it")
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) }))
	defer slow.Close()
	c.BaseURL = slow.URL
	c.HTTP.Timeout = 50 * time.Millisecond
	if _, err := c.Send(context.Background(), testNumberID, "919876543210", TextMessage("x")); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("%v", err)
	}
}

func TestTheAccountsNumbersAndTemplates(t *testing.T) {
	f := newFakeF2S(t)
	f.set(func(f *fakeF2S) { f.templates = []string{"rak_app_live"} })
	c := f.client()
	numbers, err := c.Numbers(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	// The docs write the IDs as numbers: read as their digits.
	if len(numbers) != 1 || numbers[0].PhoneNumberID != testNumberID || numbers[0].WABAID != "999000000000001" ||
		numbers[0].Number != testNumber || !numbers[0].Connected() {
		t.Fatalf("%+v", numbers)
	}
	if len(numbers[0].Templates) != 1 || !numbers[0].Templates[0].Approved() {
		t.Fatalf("%+v", numbers[0].Templates)
	}
	// Strings, as its schema writes them, too.
	f.set(func(f *fakeF2S) {
		f.numbers = `{"success":true,"data":[{"waba_id":"1","phone_number_id":"222","number":"+91 90000 00002","connection_status":"CONNECTED"}]}`
	})
	numbers, err = c.Numbers(context.Background(), false)
	if err != nil || numbers[0].PhoneNumberID != "222" || numbers[0].Number != "919000000002" {
		t.Fatalf("%+v %v", numbers, err)
	}
}
