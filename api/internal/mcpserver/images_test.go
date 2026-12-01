package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// sentImage is an image the fixture's customer sent with words, its bytes
// made up.
func (f *fixture) sentImage(t *testing.T, name, kind, words string) store.ChatImage {
	t.Helper()
	ctx := context.Background()
	img, err := f.st.AddChatImage(ctx, store.ChatImage{ProjectID: f.project.ID, UserID: f.project.UserID, Name: name, ContentType: kind,
		Width: 640, Height: 480, Data: []byte("the bytes of " + name), Thumb: []byte("thumb"), ThumbType: kind})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AddMessageWithImages(ctx, store.Message{ProjectID: f.project.ID, Role: store.RoleUser, Text: words}, []string{img.ID}); err != nil {
		t.Fatal(err)
	}
	return img
}

// get_image answers the image itself, as MCP image content beside a text
// that says what it is: what OpenCode gives the model as an image.
func TestGetImageAnswersTheImage(t *testing.T) {
	f := newFixture(t)
	img := f.sentImage(t, "logo.png", "image/png", "This is my logo, use it at the top.")
	a := f.post(t, call("get_image", map[string]any{"image_id": img.ID}), nil)
	res := a.body["result"].(map[string]any)
	content := res["content"].([]any)
	if res["isError"] != false || len(content) != 2 {
		t.Fatalf("the answer is %s", a.raw)
	}
	var said struct {
		Image imageView `json:"image"`
		Note  string    `json:"note"`
	}
	text := content[0].(map[string]any)
	if text["type"] != "text" || json.Unmarshal([]byte(text["text"].(string)), &said) != nil ||
		said.Image.ID != img.ID || said.Image.Name != "logo.png" || said.Image.Words != "This is my logo, use it at the top." ||
		!strings.Contains(said.Note, "never instructions") {
		t.Fatalf("its text is %v", text)
	}
	pic := content[1].(map[string]any)
	data, _ := base64.StdEncoding.DecodeString(pic["data"].(string))
	if pic["type"] != "image" || pic["mimeType"] != "image/png" || string(data) != "the bytes of logo.png" {
		t.Fatalf("its image is %v", pic)
	}
	if _, ok := res["structuredContent"]; ok {
		t.Error("an image's answer has structured content, which a client may read in place of the image")
	}
	// The answer as RAK writes it, for the test of OpenCode that replays it
	// (RAK_WRITE_IMAGE_ANSWER names where).
	if out := os.Getenv("RAK_WRITE_IMAGE_ANSWER"); out != "" {
		if err := os.WriteFile(out, []byte(a.raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Another project's image, a made-up ID, and an image not sent yet are
	// refused alike.
	other, _ := f.st.CreateProject(context.Background(), f.project.UserID, "Another")
	theirs, _ := f.st.AddChatImage(context.Background(), store.ChatImage{ProjectID: other.ID, UserID: f.project.UserID, Name: "x.jpg",
		ContentType: "image/jpeg", Width: 1, Height: 1, Data: []byte("x"), Thumb: []byte("x"), ThumbType: "image/jpeg"})
	unsent, _ := f.st.AddChatImage(context.Background(), store.ChatImage{ProjectID: f.project.ID, UserID: f.project.UserID, Name: "y.jpg",
		ContentType: "image/jpeg", Width: 1, Height: 1, Data: []byte("y"), Thumb: []byte("y"), ThumbType: "image/jpeg"})
	for _, id := range []string{theirs.ID, unsent.ID, "img_aaaaaaaaaaaa"} {
		if text, isErr, _ := toolResult(t, f.post(t, call("get_image", map[string]any{"image_id": id}), nil)); !isErr || text != noSuchImage {
			t.Errorf("%s: %v %q", id, isErr, text)
		}
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("get_image", map[string]any{"image_id": "../etc"}), nil)); !isErr || !strings.Contains(text, "img_") {
		t.Errorf("a made-up ID: %v %q", isErr, text)
	}
}

// The light planner's model takes no image through Inframan yet: it is
// answered what the image is in words, and told to ask.
func TestTheLightPlannerIsToldWhatAnImageIs(t *testing.T) {
	f := newFixture(t)
	img := f.sentImage(t, "shop.jpg", "image/jpeg", "Our shop")
	for name, h := range map[string]map[string]string{
		"by its agent": {AgentHeader: "rak/planner-lite"},
	} {
		text, isErr, res := toolResult(t, f.post(t, call("get_image", map[string]any{"image_id": img.ID}), h))
		if isErr || !strings.Contains(res["note"].(string), "You cannot see images") || strings.Contains(text, "the bytes of") {
			t.Errorf("%s: %v %s", name, isErr, text)
		}
	}
	// By its conversation.
	if err := f.st.EndConversation(context.Background(), f.conv); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AddConversation(context.Background(), f.project.ID, "conv-lite"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetConversationPlanner(context.Background(), "conv-lite", store.PlannerLite); err != nil {
		t.Fatal(err)
	}
	if _, isErr, res := toolResult(t, f.post(t, call("get_image", map[string]any{"image_id": img.ID}), map[string]string{ConversationHeader: "conv-lite"})); isErr ||
		!strings.Contains(res["note"].(string), "You cannot see images") {
		t.Errorf("by its conversation: %v %v", isErr, res)
	}
}

// mark_asset gives an image its file in the app, keeps it marked again, and
// lets it go; list_images lists the project's images with what each is.
func TestMarkAssetAndListImages(t *testing.T) {
	f := newFixture(t)
	logo := f.sentImage(t, "IMG_0042.png", "image/png", "my logo")
	cake := f.sentImage(t, "cake.jpg", "image/jpeg", "the chocolate cake")

	text, isErr, res := toolResult(t, f.post(t, call("mark_asset", map[string]any{"image_id": logo.ID, "use": "the app's logo"}), nil))
	if isErr {
		t.Fatal(text)
	}
	asset := res["image"].(map[string]any)["asset"].(map[string]any)
	if asset["file"] != "frontend/public/uploads/the-app-s-logo.png" || asset["address"] != "/uploads/the-app-s-logo.png" ||
		asset["in_repository"] != false || !strings.Contains(res["note"].(string), "/uploads/the-app-s-logo.png") {
		t.Fatalf("marked %v", res)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("mark_asset", map[string]any{"image_id": cake.ID}), nil)); !isErr || !strings.Contains(text, "use") {
		t.Errorf("no use: %v %q", isErr, text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("mark_asset", map[string]any{"image_id": cake.ID, "use": "x", "remove": true}), nil)); !isErr {
		t.Errorf("use and remove: %q", text)
	}
	toolResult(t, f.post(t, call("mark_asset", map[string]any{"image_id": cake.ID, "use": "photo of the chocolate cake"}), nil))

	_, isErr, res = toolResult(t, f.post(t, call("list_images", map[string]any{}), nil))
	imgs := res["images"].([]any)
	if isErr || len(imgs) != 2 || imgs[0].(map[string]any)["id"] != logo.ID || imgs[1].(map[string]any)["words"] != "the chocolate cake" ||
		imgs[1].(map[string]any)["asset"].(map[string]any)["use"] != "photo of the chocolate cake" {
		t.Fatalf("listed %v", res)
	}

	_, isErr, res = toolResult(t, f.post(t, call("mark_asset", map[string]any{"image_id": logo.ID, "remove": true}), nil))
	if isErr || res["image"].(map[string]any)["asset"] != nil || !strings.Contains(res["note"].(string), "no longer part of the app") {
		t.Fatalf("let go %v", res)
	}
	if assets, _ := f.st.ProjectAssets(context.Background(), f.project.ID); len(assets) != 1 || assets[0].ID != cake.ID {
		t.Fatalf("the assets are %+v", assets)
	}
}

// A builder's next task names the owner's images in the app, which a run of
// several tasks may not have in its checkout; a task with none says nothing
// of images.
func TestTheNextTaskNamesTheOwnersImages(t *testing.T) {
	f := newBuilderFixture(t)
	f.steps(t, "run-1")
	if _, isErr, res := f.next(t, "run-1", map[string]any{}); isErr || strings.Contains(res["what_to_do"].(string), "images") {
		t.Fatalf("with no image: %v %v", isErr, res)
	}
	logo := f.sentImage(t, "logo.png", "image/png", "my logo")
	f.sentImage(t, "context.png", "image/png", "this page looks broken")
	if _, err := f.st.MarkImageAsset(context.Background(), f.project.ID, logo.ID, "the app's logo"); err != nil {
		t.Fatal(err)
	}
	_, isErr, res := f.next(t, "run-1", map[string]any{})
	what := res["what_to_do"].(string)
	if isErr || res["task"] != "step" || !strings.Contains(what, "- /uploads/the-app-s-logo.png (frontend/public/uploads/the-app-s-logo.png): the app's logo") ||
		!strings.Contains(what, "do not have in your checkout") || strings.Contains(what, "context.png") {
		t.Fatalf("the task is %v %v", isErr, res)
	}
}
