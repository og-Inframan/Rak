package main

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/template"
)

// What RAK commits to a new project's repository, through the template
// package the orchestrator uses: the builder's inframan.yaml and a README,
// the project's slug in each. shared/inframan_yaml's rak_manifests_test.go
// holds the inframan.yaml to the validator.
func TestTheTemplateRendersForAProject(t *testing.T) {
	files, err := template.Render("crumb-and-co")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"README.md", "inframan.yaml"}) {
		t.Fatalf("the template renders %v", names)
	}
	yaml := string(files["inframan.yaml"])
	for _, want := range []string{"application: crumb-and-co ", "namespace: crumb-and-co ", "API_URL: service/crumb-and-co/api"} {
		if !strings.Contains(yaml, want) {
			t.Errorf("the project's inframan.yaml does not say %q", want)
		}
	}
	for name, content := range files {
		if strings.Contains(string(content), "__APP__") {
			t.Errorf("%s still says __APP__", name)
		}
	}
	if !strings.HasPrefix(string(files["README.md"]), "# crumb-and-co\n") {
		t.Errorf("the README begins %q", strings.SplitN(string(files["README.md"]), "\n", 2)[0])
	}
}
