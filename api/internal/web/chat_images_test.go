package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// photoJPEG is a photo of w×h, its first segment an EXIF one that says where
// it was taken, as a phone's does.
func photoJPEG(t *testing.T, w, h int, where string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += 4 {
		for x := 0; x < w; x += 4 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	raw := b.Bytes()
	payload := append([]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x00"), []byte(where)...)
	seg := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(append(append([]byte{}, raw[:2]...), append(seg, payload...)...), raw[2:]...)
}

// logoPNG is a logo of w×h with transparency around it.
func logoPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := h / 4; y < 3*h/4; y++ {
		for x := w / 4; x < 3*w/4; x++ {
			img.Set(x, y, color.NRGBA{200, 40, 40, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// uploadImage posts an image for the project's next message, and answers
// the status and what it said.
func (c *customer) uploadImage(projectID, name string, data []byte) (int, map[string]any) {
	c.rig.t.Helper()
	body, kind := uploadForm(c.rig.t, formPart{field: "file", fileName: name, data: data})
	req, _ := http.NewRequest("POST", c.rig.srv.URL+"/api/projects/"+projectID+"/images", body)
	req.Header.Set("Content-Type", kind)
	req.Header.Set(auth.CSRFHeader, "1")
	resp, err := c.client.Do(req)
	if err != nil {
		c.rig.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(raw, &out); err != nil {
		c.rig.t.Fatalf("upload %d: %s", resp.StatusCode, raw)
	}
	return resp.StatusCode, out
}

// imageID is an upload's image's ID, its answer read.
func (c *customer) imageID(projectID, name string, data []byte) string {
	c.rig.t.Helper()
	status, out := c.uploadImage(projectID, name, data)
	if status != 200 {
		c.rig.t.Fatalf("upload %d: %v", status, out)
	}
	return out["image"].(map[string]any)["id"].(string)
}

func (c *customer) getBytes(path string) (int, string, []byte) {
	c.rig.t.Helper()
	resp := c.request("GET", path, nil, false)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), raw
}

// chatWith sends a message's body as the web app does, and reads the
// answer's events; a refusal before the stream is its status and code.
func (c *customer) chatWith(projectID string, body any) (int, string, []event) {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/projects/"+projectID+"/messages", body, true)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e apiError
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return resp.StatusCode, e.Code, nil
	}
	return 200, "", readEvents(c.rig.t, resp.Body)
}

// An image is written again as it is uploaded: at most ImageMaxSide on its
// longest side, with nothing of its file but its pixels (no EXIF, so not
// where it was taken), a thumbnail beside it; a logo's transparency is kept.
// Only the project's customer reads it.
func TestAnImageIsKeptSmallerWithNothingOfItsFile(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ana, eve := r.customer("ana@bakery.example"), r.customer("eve@example.com")
	pr := ana.project("Ana's Bakery")

	photo := photoJPEG(t, 2400, 1200, "GPS 12.9716N 77.5946E, Ana's phone")
	status, out := ana.uploadImage(pr.ID, "IMG_2041.HEIC", photo)
	if status != 200 {
		t.Fatalf("upload %d: %v", status, out)
	}
	img := out["image"].(map[string]any)
	id := img["id"].(string)
	if !store.ValidImageID(id) || img["width"] != float64(ImageMaxSide) || img["height"] != float64(784) ||
		img["content_type"] != "image/jpeg" || img["name"] != "IMG_2041.jpg" || img["sent"] != false ||
		img["thumb_url"] != "/api/projects/"+pr.ID+"/images/"+id+"?size=thumb" {
		t.Fatalf("the image is %v", img)
	}
	code, kind, data := ana.getBytes("/api/projects/" + pr.ID + "/images/" + id)
	if code != 200 || kind != "image/jpeg" {
		t.Fatalf("read %d %s", code, kind)
	}
	if bytes.Contains(data, []byte("GPS")) || bytes.Contains(data, []byte("Exif")) {
		t.Fatal("the image kept its EXIF")
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != ImageMaxSide || cfg.Height != 784 {
		t.Fatalf("the image read as %+v, %v", cfg, err)
	}
	code, _, thumb := ana.getBytes("/api/projects/" + pr.ID + "/images/" + id + "?size=thumb")
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumb)); code != 200 || err != nil || cfg.Width != ImageThumbSide {
		t.Fatalf("the thumbnail is %d %+v %v", code, cfg, err)
	}
	if code, _, _ := eve.getBytes("/api/projects/" + pr.ID + "/images/" + id); code != 404 {
		t.Fatalf("another customer read it: %d", code)
	}
	// Another project of hers does not have it.
	other := ana.project("Ana's Salon")
	if code, _, _ := ana.getBytes("/api/projects/" + other.ID + "/images/" + id); code != 404 {
		t.Fatalf("another project has it: %d", code)
	}

	status, out = ana.uploadImage(pr.ID, "logo.png", logoPNG(t, 600, 400))
	if logo := out["image"].(map[string]any); status != 200 || logo["content_type"] != "image/png" || logo["width"] != float64(600) {
		t.Fatalf("the logo %d: %v", status, out)
	}

	// What is no image is refused, whatever it is called.
	for _, file := range [][]byte{[]byte("<?php echo 'hi';"), []byte{}} {
		if status, out := ana.uploadImage(pr.ID, "photo.jpg", file); status != 400 || out["code"] != "not_an_image" {
			t.Fatalf("a file that is no image: %d %v", status, out)
		}
	}
	if status, _ := eve.uploadImage(pr.ID, "x.jpg", photo); status != 404 {
		t.Fatalf("another customer uploaded to it: %d", status)
	}
}

// A message carries the images uploaded for it: the planner is told each by
// its ID, and how it looks at one; the transcript keeps them. An image is
// sent once, a few at most, with words or alone, never with a card's reply.
func TestAMessageCarriesItsImagesToThePlanner(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ana := r.customer("ana@bakery.example")
	pr := ana.project("Ana's Bakery")
	logo := ana.imageID(pr.ID, "logo.png", logoPNG(t, 300, 300))
	shop := ana.imageID(pr.ID, "shop.jpg", photoJPEG(t, 400, 300, ""))

	status, code, events := ana.chatWith(pr.ID, map[string]any{"text": "Here's my logo and my shop.", "images": []string{logo, shop}})
	if status != 200 {
		t.Fatalf("sent %d %s", status, code)
	}
	msg := events[0].data["message"].(map[string]any)
	imgs := msg["data"].(map[string]any)["images"].([]any)
	if events[0].name != "message" || msg["text"] != "Here's my logo and my shop." || len(imgs) != 2 ||
		imgs[0].(map[string]any)["id"] != logo || imgs[1].(map[string]any)["name"] != "shop.jpg" {
		t.Fatalf("the message is %v", events[0])
	}
	sent := r.planner.sentMessages()
	if len(sent) != 1 {
		t.Fatalf("the planner was sent %v", sent)
	}
	for _, want := range []string{"Here's my logo and my shop.", "The customer attached 2 images:", "[image " + logo + ": logo.png, 300×300]",
		"[image " + shop + ": shop.jpg, 400×300]", "rak_get_image"} {
		if !strings.Contains(sent[0].text, want) {
			t.Errorf("the planner was not sent %q: %q", want, sent[0].text)
		}
	}
	var transcript struct{ Messages []store.Message }
	ana.do("GET", "/api/projects/"+pr.ID+"/messages", nil, &transcript)
	if got := store.ImagesOf(transcript.Messages[0]); len(got) != 2 || got[0].ID != logo {
		t.Fatalf("the transcript keeps %+v", transcript.Messages[0])
	}
	var list struct{ Images []imageView }
	if ana.do("GET", "/api/projects/"+pr.ID+"/images", nil, &list); len(list.Images) != 2 || !list.Images[0].Sent {
		t.Fatalf("the project's images are %+v", list.Images)
	}

	// Sent once.
	if status, code, _ := ana.chatWith(pr.ID, map[string]any{"text": "again", "images": []string{logo}}); status != 409 || code != "images_gone" {
		t.Fatalf("sent twice: %d %s", status, code)
	}
	// An image alone.
	cake := ana.imageID(pr.ID, "cake.jpg", photoJPEG(t, 200, 200, ""))
	if status, code, _ := ana.chatWith(pr.ID, map[string]any{"images": []string{cake}}); status != 200 {
		t.Fatalf("an image alone: %d %s", status, code)
	}
	if last := r.planner.sentMessages(); !strings.HasPrefix(last[len(last)-1].text, "The customer attached an image:\n[image "+cake) {
		t.Fatalf("an image alone was sent as %q", last[len(last)-1].text)
	}
	// Five, a made-up one, or with a card's reply: refused before anything.
	five := []string{}
	for i := 0; i < 5; i++ {
		five = append(five, ana.imageID(pr.ID, "a.jpg", photoJPEG(t, 50, 50, "")))
	}
	if status, code, _ := ana.chatWith(pr.ID, map[string]any{"text": "many", "images": five}); status != 400 || code != "too_many_images" {
		t.Fatalf("five: %d %s", status, code)
	}
	if status, code, _ := ana.chatWith(pr.ID, map[string]any{"text": "x", "images": []string{"img_../../etc"}}); status != 400 || code != "invalid_images" {
		t.Fatalf("a made-up one: %d %s", status, code)
	}
	if status, _, _ := ana.chatWith(pr.ID, map[string]any{"answers": map[string]any{"message_id": 1}, "images": five[:1]}); status != 400 {
		t.Fatalf("with answers: %d", status)
	}
	if n := len(r.planner.sentMessages()); n != 2 {
		t.Fatalf("the planner was sent %d messages", n)
	}
}

// The light planner cannot see images: it is told so, and asks.
func TestTheLightPlannerIsToldItCannotSeeImages(t *testing.T) {
	r := newRig(t, options{lite: true})
	ravi := r.customer("ravi@dairy.example")
	pr := ravi.project("Ravi's Dairy")
	logo := ravi.imageID(pr.ID, "logo.png", logoPNG(t, 100, 100))
	if status, code, _ := ravi.chatWith(pr.ID, map[string]any{"text": "My logo", "images": []string{logo}}); status != 200 {
		t.Fatalf("sent %d %s", status, code)
	}
	sent := r.lite.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].text, "[image "+logo) || !strings.Contains(sent[0].text, "You cannot see images") ||
		strings.Contains(sent[0].text, "rak_get_image") {
		t.Fatalf("the light planner was sent %v", sent)
	}
}

// A conversation started again is told the images earlier messages carried.
func TestASeedNamesTheImagesSaid(t *testing.T) {
	data, _ := json.Marshal(store.MessageImages{Images: []store.MessageImage{{ID: "img_abcdefghjkmn", Name: "logo.png", Width: 300, Height: 200}}})
	seed := Seed([]store.Message{
		{ID: 1, Role: store.RoleUser, Text: "My logo", Data: data},
		{ID: 2, Role: store.RoleAssistant, Text: "A fine logo."},
		{ID: 3, Role: store.RoleUser, Data: data},
	}, 0)
	for _, want := range []string{"Customer: My logo [image img_abcdefghjkmn: logo.png, 300×200]", "Planner: A fine logo.",
		"Customer: [image img_abcdefghjkmn: logo.png, 300×200]"} {
		if !strings.Contains(seed, want) {
			t.Errorf("the seed has no %q:\n%s", want, seed)
		}
	}
}
