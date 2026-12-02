package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// withScreens saves a walkthrough of f's project: a home screen with its
// picture, and an orders screen with none.
func withScreens(t *testing.T, f *fixture) {
	t.Helper()
	m, err := store.ParseWalkthrough([]byte(`{"sections": ["Shop", "Admin"], "screens": [
{"id": "home", "section": "shop", "title": "Home", "say": "The cakes.", "how": ["Open the app"],
"shot": ".rak/walkthrough/home.png", "url_path": "/"},
{"id": "orders", "section": "admin", "title": "Orders", "say": "Every order.", "how": ["Open /admin", "Tap Orders"],
"shot": ".rak/walkthrough/orders.png", "url_path": "/admin/c/orders", "role": "owner"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.st.SaveWalkthrough(context.Background(), store.WalkthroughSave{ProjectID: f.project.ID, CommitSHA: "abc", Manifest: m,
		Shots: map[string]store.WalkthroughShot{"home": {BlobSHA: strings.Repeat("a", 40),
			Image: &store.WalkthroughImage{ContentType: "image/png", Width: 1, Height: 1, Data: []byte("png"), Thumb: []byte("t"), ThumbType: "image/png"}}}}); err != nil {
		t.Fatal(err)
	}
}

func TestViewScreen(t *testing.T) {
	f := newFixture(t)
	if text, isErr, _ := toolResult(t, f.post(t, call("view_screen", nil), nil)); !isErr || !strings.Contains(text, "no pictures") {
		t.Fatalf("with no walkthrough: %v %q", isErr, text)
	}
	withScreens(t, f)

	text, isErr, res := toolResult(t, f.post(t, call("view_screen", nil), nil))
	if isErr {
		t.Fatal(text)
	}
	var list []screenView
	if err := json.Unmarshal(must(json.Marshal(res["screens"])), &list); err != nil || len(list) != 2 ||
		list[0].ID != "home" || !list[0].Picture || list[1].ID != "orders" || list[1].Picture || list[1].URLPath != "/admin/c/orders" {
		t.Fatalf("the list: %v", res)
	}

	// A screen with its picture is answered as an image.
	a := f.post(t, call("view_screen", map[string]any{"screen_id": "home"}), nil)
	content := a.body["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("home: %s", a.raw)
	}
	img := content[1].(map[string]any)
	if img["type"] != "image" || img["mimeType"] != "image/png" || img["data"] != base64.StdEncoding.EncodeToString([]byte("png")) {
		t.Fatalf("home's picture: %v", img)
	}
	if !strings.Contains(content[0].(map[string]any)["text"].(string), `"title":"Home"`) {
		t.Fatalf("home's words: %v", content[0])
	}

	// One with none is answered in words.
	text, isErr, res = toolResult(t, f.post(t, call("view_screen", map[string]any{"screen_id": "orders"}), nil))
	if isErr || !strings.Contains(res["note"].(string), "no picture") {
		t.Fatalf("orders: %q", text)
	}

	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"an unknown id":  {map[string]any{"screen_id": "nope"}, "no screen of that id"},
		"an extra field": {map[string]any{"screen_id": "home", "size": 2}, "takes no argument size"},
	} {
		if text, isErr, _ := toolResult(t, f.post(t, call("view_screen", c.args), nil)); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
}

func TestStartRedesignGivesTheScreens(t *testing.T) {
	f := newFixture(t)
	liveWithDesign(t, f)
	withScreens(t, f)
	text, isErr, res := toolResult(t, f.post(t, call("start_redesign", nil), nil))
	if isErr {
		t.Fatal(text)
	}
	if screens, _ := res["screens"].([]any); len(screens) != 2 || strings.Contains(res["note"].(string), "no pictures") {
		t.Fatalf("started %v", res)
	}
}
