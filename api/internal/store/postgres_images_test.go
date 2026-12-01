package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// chatImage is an uploaded image of the project's, its bytes made up.
func chatImage(projectID, userID, name, contentType string) ChatImage {
	return ChatImage{ProjectID: projectID, UserID: userID, Name: name, ContentType: contentType, Width: 800, Height: 600,
		Data: []byte("the image of " + name), Thumb: []byte("the thumbnail of " + name), ThumbType: contentType}
}

// An image is kept unsent, read with its bytes by its project alone, and sent
// with the one message that carries it; a second message, or another
// project's, is refused it.
func TestAnImageIsSentWithOneMessage(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p, other := newProject(t, st, u, "Bakery"), newProject(t, st, u, "Salon")

	logo := must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, "logo.png", "image/png")))
	shop := must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, "shop.jpg", "image/jpeg")))
	if !ValidImageID(logo.ID) || logo.MessageID != nil || logo.Bytes != len("the image of logo.png") || logo.Data != nil {
		t.Fatalf("kept %+v", logo)
	}
	if got, err := st.ChatImageData(ctx, p.ID, logo.ID); err != nil || !bytes.Equal(got.Data, []byte("the image of logo.png")) ||
		!bytes.Equal(got.Thumb, []byte("the thumbnail of logo.png")) || got.ThumbType != "image/png" {
		t.Fatalf("read %+v, %v", got, err)
	}
	if _, err := st.ChatImageData(ctx, other.ID, logo.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project read it: %v", err)
	}
	// Not sent yet: not listed.
	if imgs := must(st.ChatImages(ctx, p.ID)); len(imgs) != 0 {
		t.Fatalf("listed before it was sent: %+v", imgs)
	}

	msg, err := st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "My logo and my shop."}, []string{shop.ID, logo.ID})
	if err != nil {
		t.Fatal(err)
	}
	got := ImagesOf(msg)
	if msg.Kind != KindText || len(got) != 2 || got[0].ID != shop.ID || got[1].ID != logo.ID || got[1].Name != "logo.png" ||
		got[1].ContentType != "image/png" || got[0].Width != 800 {
		t.Fatalf("the message is %+v (%+v)", msg, got)
	}
	if msgs := must(st.Messages(ctx, p.ID, 0)); len(msgs) != 1 || len(ImagesOf(msgs[0])) != 2 {
		t.Fatalf("the transcript is %+v", msgs)
	}
	imgs := must(st.ChatImages(ctx, p.ID))
	if len(imgs) != 2 || imgs[0].MessageID == nil || *imgs[0].MessageID != msg.ID {
		t.Fatalf("listed %+v", imgs)
	}

	// Sent already, or not the project's: refused, and nothing kept.
	if _, err := st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "again"}, []string{logo.ID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("sent twice: %v", err)
	}
	salon := must(st.AddChatImage(ctx, chatImage(other.ID, u.ID, "salon.jpg", "image/jpeg")))
	if _, err := st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "theirs"}, []string{salon.ID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("another project's: %v", err)
	}
	if msgs := must(st.Messages(ctx, p.ID, 0)); len(msgs) != 1 {
		t.Fatalf("a refused message was kept: %+v", msgs)
	}
	// An image-only message, of no words.
	alone := must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, "cake.jpg", "image/jpeg")))
	if m, err := st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser}, []string{alone.ID}); err != nil || m.Text != "" || len(ImagesOf(m)) != 1 {
		t.Fatalf("an image alone: %+v, %v", m, err)
	}
	// Only the customer's words carry images.
	data, _ := json.Marshal(MessageImages{Images: []MessageImage{{ID: logo.ID, Name: "logo.png"}}})
	if _, err := st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Text: "x", Data: data}); err == nil {
		t.Fatal("the planner's words carried images")
	}
	if _, err := st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "x", Data: json.RawMessage(`{"other":1}`)}); err == nil {
		t.Fatal("a text message carried data that is not its images")
	}
}

// An asset is given a file once, the project's alone; its bytes are read
// until it is in the repository.
func TestAnAssetIsGivenItsFileOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := newProject(t, st, u, "Bakery")
	var ids []string
	for _, name := range []string{"IMG_0001.PNG", "cake one.jpg", "cake two.jpg", "unsent.jpg"} {
		kind := "image/jpeg"
		if name == "IMG_0001.PNG" {
			kind = "image/png"
		}
		ids = append(ids, must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, name, kind))).ID)
	}
	must(st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "these"}, ids[:3]))

	if _, err := st.MarkImageAsset(ctx, p.ID, ids[3], "a photo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unsent image marked: %v", err)
	}
	logo := must(st.MarkImageAsset(ctx, p.ID, ids[0], "  The app's logo "))
	if logo.AssetUse != "The app's logo" || logo.AssetPath != AssetDir+"/the-app-s-logo.png" || logo.AssetURL() != "/uploads/the-app-s-logo.png" {
		t.Fatalf("marked %+v (%s)", logo, logo.AssetURL())
	}
	one := must(st.MarkImageAsset(ctx, p.ID, ids[1], "Photo of a cake"))
	two := must(st.MarkImageAsset(ctx, p.ID, ids[2], "photo of a cake"))
	if one.AssetPath != AssetDir+"/photo-of-a-cake.jpg" || two.AssetPath != AssetDir+"/photo-of-a-cake-2.jpg" {
		t.Fatalf("two of a use: %s and %s", one.AssetPath, two.AssetPath)
	}
	// Marked again: the new use, the same file.
	if again := must(st.MarkImageAsset(ctx, p.ID, ids[1], "The chocolate cake")); again.AssetPath != one.AssetPath || again.AssetUse != "The chocolate cake" {
		t.Fatalf("marked again %+v", again)
	}
	if _, err := st.MarkImageAsset(ctx, p.ID, ids[1], ""); err == nil {
		t.Fatal("an asset of no use")
	}

	assets := must(st.ProjectAssets(ctx, p.ID))
	if len(assets) != 3 {
		t.Fatalf("assets %+v", assets)
	}
	for _, a := range assets {
		if len(a.Data) == 0 {
			t.Fatalf("an asset not in the repository was read without its bytes: %+v", a)
		}
	}
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if err := st.MarkAssetsCommitted(ctx, p.ID, []string{ids[0], ids[1]}, at); err != nil {
		t.Fatal(err)
	}
	for _, a := range must(st.ProjectAssets(ctx, p.ID)) {
		committed := a.ID == ids[0] || a.ID == ids[1]
		if (a.CommittedAt != nil) != committed || (len(a.Data) > 0) == committed {
			t.Fatalf("after the commit %+v", a)
		}
	}
	// No asset again: one in the repository keeps its file.
	gone := must(st.UnmarkImageAsset(ctx, p.ID, ids[0]))
	if gone.IsAsset() || gone.AssetPath != logo.AssetPath || gone.CommittedAt == nil {
		t.Fatalf("unmarked %+v", gone)
	}
	if n := len(must(st.ProjectAssets(ctx, p.ID))); n != 2 {
		t.Fatalf("%d assets after one was unmarked", n)
	}
	manifest := AssetsManifestText(must(st.ProjectAssets(ctx, p.ID)))
	if !bytes.Contains([]byte(manifest), []byte("`/uploads/photo-of-a-cake.jpg` ("+AssetDir+"/photo-of-a-cake.jpg, 800×600): The chocolate cake")) {
		t.Fatalf("the manifest is %s", manifest)
	}
}

// The customer's uploads are counted, and those never sent swept after a
// while.
func TestImagesAreCountedAndTheUnsentSwept(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := newProject(t, st, u, "Bakery")
	sent := must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, "a.jpg", "image/jpeg")))
	must(st.AddChatImage(ctx, chatImage(p.ID, u.ID, "b.jpg", "image/jpeg")))
	must(st.AddMessageWithImages(ctx, Message{ProjectID: p.ID, Role: RoleUser, Text: "a"}, []string{sent.ID}))
	byUser, inProject, err := st.ChatImageCounts(ctx, u.ID, p.ID, time.Now().Add(-time.Hour))
	if err != nil || byUser != 2 || inProject != 2 {
		t.Fatalf("%d by the user, %d in the project, %v", byUser, inProject, err)
	}
	if byUser, _, _ := st.ChatImageCounts(ctx, u.ID, p.ID, time.Now().Add(time.Hour)); byUser != 0 {
		t.Fatalf("%d since a time to come", byUser)
	}
	if err := st.SweepChatImages(ctx, p.ID, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, inProject, _ := st.ChatImageCounts(ctx, u.ID, p.ID, time.Now()); inProject != 1 {
		t.Fatalf("%d kept after the sweep", inProject)
	}
	if _, err := st.ChatImage(ctx, p.ID, sent.ID); err != nil {
		t.Fatalf("the sent one was swept: %v", err)
	}
}

func TestImageNamesAndFiles(t *testing.T) {
	for _, c := range []struct{ name, ext, want string }{
		{"IMG_0042.HEIC", "jpg", "IMG_0042.jpg"},
		{"../../etc/passwd", "png", "passwd.png"},
		{`C:\Users\ana\logo.webp`, "png", "logo.png"},
		{".hidden", "jpg", "image.jpg"},
		{"", "jpg", "image.jpg"},
		{"a\x00b\nc.jpg", "jpg", "abc.jpg"},
	} {
		if got := CleanImageName(c.name, c.ext); got != c.want {
			t.Errorf("CleanImageName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		use, name, kind string
		n               int
		want            string
	}{
		{"the app's logo", "x.png", "image/png", 1, AssetDir + "/the-app-s-logo.png"},
		{"", "Shop Front.jpg", "image/jpeg", 1, AssetDir + "/shop-front.jpg"},
		{"!!!", "???.jpg", "image/jpeg", 3, AssetDir + "/image-3.jpg"},
		{"Photo of the chocolate truffle cake, our best seller", "a.jpg", "image/jpeg", 1, AssetDir + "/photo-of-the-chocolate-truffle-cake-our-b.jpg"},
	} {
		if got := AssetFileName(c.use, c.name, c.kind, c.n); got != c.want {
			t.Errorf("AssetFileName(%q, %q) = %q, want %q", c.use, c.name, got, c.want)
		}
	}
	if !ValidImageID(must(NewImageID())) || ValidImageID("img_ABC") || ValidImageID("img_../../etc/x") {
		t.Error("image IDs")
	}
}
