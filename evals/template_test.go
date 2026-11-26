package main

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/template"
)

// What RAK commits to a new project's repository, through the template
// package the orchestrator uses: inframan.yaml's two applications (the
// starter app, its pages alone until a step needs the server, and the
// builders that extend it on their own, in RAK's namespace beside the MCP
// server they ask for their next task), the starter app itself, the design
// skills and a README, the project's slug in them; and the server's
// declaration, with the project's RAK Kit key, as a step that needs it is
// given it. shared/inframan_yaml's rak_manifests_test.go holds the
// inframan.yaml to the validator.
func TestTheTemplateRendersForAProject(t *testing.T) {
	key := kit.AppKey([]byte("the-evals-kit-secret-of-forty-characters"), "crumb-and-co")
	vars := template.Vars{template.VarKitURL: "https://kit-rak.prod-f498af8b.alpha.inframan.live", template.VarKitKey: key,
		template.VarRAKOrigin: "https://rak.inframan.live"}
	files, err := template.Render("crumb-and-co", vars)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"README.md", "inframan.yaml", "frontend/package.json", "frontend/package-lock.json",
		"backend/go.mod", "backend/main.go", ".rak/skills/impeccable/SKILL.md", ".rak/skills/frontend-design/SKILL.md",
		".rak/skills/landing-page-design/SKILL.md"} {
		if _, ok := files[want]; !ok {
			t.Errorf("the template has no %s", want)
		}
	}
	yaml := string(files["inframan.yaml"])
	for _, want := range []string{"application: crumb-and-co ", "namespace: crumb-and-co ", "        path: frontend\n",
		"\n  crumb-and-co-builder:\n", "application: " + template.BuilderApplication("crumb-and-co") + " ", "namespace: rak ",
		"builder-crumb-and-co:", "steps-crumb-and-co:", "target: service/rak/mcp"} {
		if !strings.Contains(yaml, want) {
			t.Errorf("the project's inframan.yaml does not say %q", want)
		}
	}
	server, changed, err := template.ApplyBackend(files["inframan.yaml"], "crumb-and-co", template.Backend{Vars: vars})
	if err != nil || !changed {
		t.Fatalf("the server's declaration: %v, %v", changed, err)
	}
	for _, want := range []string{"        path: .\n", "DATABASE_URL: postgres/crumb-and-co-db", "crumb-and-co-db:", `RAK_KIT_KEY: "` + key + `"`} {
		if !strings.Contains(string(server), want) {
			t.Errorf("the project's inframan.yaml with its server does not say %q", want)
		}
	}
	for _, name := range []string{"inframan.yaml", "README.md", "frontend/nginx.conf"} {
		if strings.Contains(string(files[name]), "__APP__") || strings.Contains(string(files[name]), "__RAK_KIT_") {
			t.Errorf("%s still has a placeholder", name)
		}
	}
	if !strings.HasPrefix(string(files["README.md"]), "# crumb-and-co\n") {
		t.Errorf("the README begins %q", strings.SplitN(string(files["README.md"]), "\n", 2)[0])
	}
}
