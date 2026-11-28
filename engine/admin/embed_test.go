package admin

import (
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
