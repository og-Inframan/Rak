package admin

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
)

func TestTheBuiltAdminIsEmbedded(t *testing.T) {
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatalf("index.html: %v (run npm run build in engine/admin)", err)
	}
	if !strings.Contains(string(index), `src="/admin/assets/`) {
		t.Fatalf("index.html does not load its script from /admin/assets/:\n%s", index)
	}
	assets, err := fs.ReadDir(FS(), "assets")
	if err != nil || len(assets) == 0 {
		t.Fatalf("assets/: %v, %d files", err, len(assets))
	}
}

// The admin installs as an app of its own on a phone's home screen: its
// manifest, at /admin/manifest.json (JSON, so the engine serves it as
// such), opens /admin/ full screen, and names icons the build has.
func TestTheAdminInstallsAsAnApp(t *testing.T) {
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<link rel="manifest" href="/admin/manifest.json" />`, `<link rel="apple-touch-icon" href="/admin/icon-192.png" />`} {
		if !strings.Contains(string(index), want) {
			t.Errorf("index.html does not have %s", want)
		}
	}
	raw, err := fs.ReadFile(FS(), "manifest.json")
	if err != nil {
		t.Fatalf("manifest.json: %v (run npm run build in engine/admin)", err)
	}
	var m struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		StartURL string `json:"start_url"`
		Scope    string `json:"scope"`
		Display  string `json:"display"`
		Icons    []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if m.ID != "/admin/" || m.StartURL != "/admin/" || m.Scope != "/admin/" || m.Display != "standalone" || m.Name == "" {
		t.Errorf("manifest.json: %+v", m)
	}
	sizes := map[string]bool{}
	for _, icon := range m.Icons {
		name, ok := strings.CutPrefix(icon.Src, "/admin/")
		if !ok || icon.Type != "image/png" {
			t.Errorf("an icon not of the admin's own, or not a PNG: %+v", icon)
			continue
		}
		b, err := fs.ReadFile(FS(), name)
		if err != nil || !strings.HasPrefix(string(b), "\x89PNG") {
			t.Errorf("%s: %v", name, err)
		}
		sizes[icon.Sizes] = true
	}
	if !sizes["192x192"] || !sizes["512x512"] {
		t.Errorf("the icons' sizes: %v", sizes)
	}
}
