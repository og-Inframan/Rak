package whatsapp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/store"
)

// A live moment whose note shows the way to what went live is told on
// WhatsApp with each screen's picture after it, its step as the caption, and
// the steps with no picture in words; WhatsApp fetches each picture by a
// signed address, and outside the 24 hours a template alone is sent.
func TestALiveMomentSendsTheWayScreenByScreen(t *testing.T) {
	r := newRig(t, func(c *Config) { c.ShotSecret = []byte("a shot secret of thirty-two bytes!!") })
	ctx := context.Background()
	r.say(rosie, "hi")
	r.f.take()
	_, u, _, _ := r.st.WhatsAppPerson(ctx, rosie, "")
	pr, err := r.st.CreateProject(ctx, u.ID, "Rosie's Cakes")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetWhatsAppProject(ctx, rosie, pr.ID); err != nil {
		t.Fatal(err)
	}
	m, err := store.ParseWalkthrough([]byte(`{"sections": ["Admin"], "screens": [
{"id": "admin-home", "section": "admin", "title": "Admin", "say": "Your admin.", "how": ["Open /admin"], "shot": ".rak/walkthrough/admin-home.png"},
{"id": "partners", "section": "admin", "title": "Partners", "say": "Every partner.", "how": ["Open /admin", "Tap Partners"], "shot": ".rak/walkthrough/partners.png"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	pic := []byte("\xff\xd8 a picture")
	wt, _, err := r.st.SaveWalkthrough(ctx, store.WalkthroughSave{ProjectID: pr.ID, CommitSHA: "abc", Manifest: m,
		Shots: map[string]store.WalkthroughShot{"admin-home": {BlobSHA: strings.Repeat("1", 40), Image: &store.WalkthroughImage{
			ContentType: "image/jpeg", Width: 390, Height: 844, Data: pic, Thumb: []byte("t"), ThumbType: "image/jpeg"}}}})
	if err != nil {
		t.Fatal(err)
	}
	home, _ := wt.Manifest.Screen("admin-home")
	live := "https://web-rosies-cakes.prod.inframan.live"
	card := &store.NoticeCard{Event: store.NoticeChangeLive, URL: live, Where: "/admin → Partners",
		Screens: []store.NoticeScreen{{ID: "admin-home", Title: "Admin", How: []string{"Open /admin"}, Say: "Your admin.", ImageID: home.ImageID},
			{ID: "partners", Title: "Partners", How: []string{"Tap Partners"}, Say: "Every partner."}}}
	moment := func(id int64) notify.WhatsAppMoment {
		w := notify.WordsFor(store.MomentChangeLive, store.MomentSource{ProjectID: pr.ID}, card, pr.Name, publicURL)
		return notify.WhatsAppMoment{MessageID: id, ProjectID: pr.ID, UserID: u.ID, Kind: store.MomentChangeLive, Words: w,
			Card: card, ProjectName: pr.Name}
	}
	if !r.bot.Tell(ctx, moment(1)) {
		t.Fatal("not told")
	}
	sent := r.f.take()
	if len(sent) != 3 || sent[0].Interactive == nil || sent[1].Image == nil || sent[2].Text == nil {
		t.Fatalf("sent %+v", sent)
	}
	if body := sent[0].Body(); !strings.Contains(body, "Find it: /admin → Partners.") {
		t.Fatalf("the live message says %q", body)
	}
	if c := sent[1].Image.Caption; c != "1. Admin: Open /admin. Your admin." {
		t.Fatalf("the picture's caption is %q", c)
	}
	if txt := sent[2].Body(); txt != "2. Partners: Tap Partners. Every partner." {
		t.Fatalf("the step with no picture is %q", txt)
	}
	// WhatsApp fetches the picture from its signed address.
	link := sent[1].Image.Link
	if !strings.HasPrefix(link, publicURL+WalkthroughPath) || !strings.HasSuffix(link, ".jpg") {
		t.Fatalf("its link is %q", link)
	}
	get := func(path string) (int, []byte) {
		resp, err := r.srv.Client().Get(r.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	path := strings.TrimPrefix(link, publicURL)
	if code, body := get(path); code != http.StatusOK || !bytes.Equal(body, pic) {
		t.Fatalf("its picture: %d %q", code, body)
	}
	if code, _ := get(strings.Replace(path, WalkthroughPath, WalkthroughPath+"x", 1)); code != http.StatusNotFound {
		t.Fatalf("a token RAK did not sign: %d", code)
	}
	if code, _ := get(ShotPath + strings.TrimPrefix(path, WalkthroughPath)); code != http.StatusNotFound {
		t.Fatalf("a walkthrough's token read as a design's: %d", code)
	}

	// A day on, the window is closed: the template alone.
	r.clock.add(25 * time.Hour)
	if !r.bot.Tell(ctx, moment(2)) {
		t.Fatal("not told by its template")
	}
	if sent := r.f.take(); len(sent) != 1 || sent[0].Template == nil {
		t.Fatalf("outside the window: %+v", sent)
	}
}
