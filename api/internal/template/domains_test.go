package template

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// webDomains is the app's web service's domains as the file reads, and
// whether it has the key.
func webDomains(t *testing.T, file []byte, app string) ([]string, bool) {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(file, &doc); err != nil {
		t.Fatalf("the file does not read: %v\n%s", err, file)
	}
	path := []string{"services", "web"}
	if _, two := doc["applications"]; two {
		path = append([]string{"applications", app}, path...)
	}
	web, _ := dig(doc, path...).(map[string]any)
	raw, ok := web[DomainsKey]
	if !ok {
		return nil, false
	}
	var out []string
	for _, n := range raw.([]any) {
		out = append(out, n.(string))
	}
	return out, true
}

// The template's web service is given its own domains after its auto_domain,
// on one line, beside its more automatic addresses; asked again, the file is
// unchanged; given others, the line is written over; given none, it is taken
// out, and the file is what it was, byte for byte.
func TestApplyWebDomainsToTheTemplate(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	out, changed, err := ApplyWebDomains(file, slug, []string{"shop.example.com"})
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	want := strings.Replace(string(file), "        auto_domain: true\n",
		"        auto_domain: true\n        domains: [shop.example.com]   "+domainsComment+"\n", 1)
	if string(out) != want {
		t.Fatalf("got:\n%s", out)
	}
	if got, _ := webDomains(t, out, slug); strings.Join(got, ",") != "shop.example.com" {
		t.Fatalf("the domains read %v", got)
	}
	if again, changed, err := ApplyWebDomains(out, slug, []string{"shop.example.com"}); err != nil || changed || string(again) != string(out) {
		t.Fatalf("again: %v %v", changed, err)
	}
	two, changed, err := ApplyWebDomains(out, slug, []string{"shop.example.com", "partners.example.com"})
	if err != nil || !changed || string(two) != strings.Replace(want, "[shop.example.com]", "[shop.example.com, partners.example.com]", 1) {
		t.Fatalf("two: %v %v\n%s", changed, err, two)
	}

	// Beside the project's other apps' addresses, each list kept as it is.
	named, _, err := ApplyAppNames(two, slug, []string{"partner"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := webNames(t, named, slug, true); strings.Join(got, ",") != "partner" {
		t.Fatalf("the names beside the domains read %v", got)
	}
	if got, _ := webDomains(t, named, slug); len(got) != 2 {
		t.Fatalf("the domains beside the names read %v", got)
	}
	none, changed, err := ApplyWebDomains(named, slug, nil)
	if err != nil || !changed {
		t.Fatalf("none: %v %v", changed, err)
	}
	if _, has := webDomains(t, none, slug); has {
		t.Fatalf("taken out, the domains are still there:\n%s", none)
	}
	back, _, err := ApplyAppNames(none, slug, nil)
	if err != nil || string(back) != string(file) {
		t.Fatalf("both taken out, the file is not the template's: %v\n%s", err, back)
	}
}

// A file of one application, the domains written as a list of the file's
// own, and a file that already says them.
func TestApplyWebDomainsInPlace(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		domains        []string
	}{
		{name: "added after port, with no auto_domain",
			in:      "application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n    path: frontend\n",
			domains: []string{"shop.example.com"},
			want:    "application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n    path: frontend\n    domains: [shop.example.com]   " + domainsComment + "\n"},
		{name: "a block list written over",
			in:      "application: shop\nservices:\n  web:\n    type: web\n    domains:\n      - old.example.com\n    port: 8080\n",
			domains: []string{"shop.example.com"},
			want:    "application: shop\nservices:\n  web:\n    type: web\n    domains: [shop.example.com]   " + domainsComment + "\n    port: 8080\n"},
		{name: "a list on one line, its comment kept",
			in:      "application: shop\nservices:\n  web:\n    type: web\n    domains: [old.example.com]  # mine\n",
			domains: []string{"shop.example.com", "www.shop.example.com"},
			want:    "application: shop\nservices:\n  web:\n    type: web\n    domains: [shop.example.com, www.shop.example.com]  # mine\n"},
		{name: "taken out",
			in:      "application: shop\nservices:\n  web:\n    type: web\n    domains: [shop.example.com]\n    port: 8080\n",
			domains: nil,
			want:    "application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n"},
	} {
		out, changed, err := ApplyWebDomains([]byte(c.in), "shop", c.domains)
		if err != nil || !changed || string(out) != c.want {
			t.Errorf("%s: %v %v\n%q\nwant\n%q", c.name, changed, err, out, c.want)
		}
	}
	in := "application: shop\nservices:\n  web:\n    type: web\n"
	if out, changed, err := ApplyWebDomains([]byte(in), "shop", nil); err != nil || changed || string(out) != in {
		t.Fatalf("none to take out: %v %v", changed, err)
	}
}

// What cannot be written in place, or is no domain, is refused: a web
// service with a domain of its own, a list of more than names, one written
// as a block on one line, a domain that is none.
func TestApplyWebDomainsRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		in      string
		domains []string
	}{
		"a domain of its own": {"application: shop\nservices:\n  web:\n    type: web\n    domain: shop.example.com\n", []string{"www.example.com"}},
		"a list of routes": {"application: shop\nservices:\n  web:\n    type: web\n    domains:\n      - {domain: a.example.com, path_prefix: /x}\n",
			[]string{"shop.example.com"}},
		"web on one line":    {"application: shop\nservices:\n  web: {type: web, port: 8080}\n", []string{"shop.example.com"}},
		"no web":             {"application: shop\nservices:\n  api:\n    type: web\n", []string{"shop.example.com"}},
		"not a domain":       {"application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n", []string{"https://shop.example.com"}},
		"one word":           {"application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n", []string{"localhost"}},
		"a domain twice":     {"application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n", []string{"a.example.com", "a.example.com"}},
		"upper case":         {"application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n", []string{"Shop.Example.com"}},
		"another app's file": {"application: cafe\nservices:\n  web:\n    type: web\n    port: 8080\n", []string{"shop.example.com"}},
	} {
		if _, _, err := ApplyWebDomains([]byte(c.in), "shop", c.domains); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// domains.json is the same bytes for the same domains, its keys in order.
func TestDomainsJSON(t *testing.T) {
	got := string(DomainsJSON(map[string]string{"partners.example.com": "partner", "shop.example.com": ""}))
	want := "{\n  \"domains\": {\n    \"partners.example.com\": \"partner\",\n    \"shop.example.com\": \"\"\n  }\n}\n"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if got := string(DomainsJSON(nil)); got != "{\n  \"domains\": {}\n}\n" {
		t.Fatalf("none: %q", got)
	}
}

// apps.js reads domains.json where a repository has one, and only then: a
// repository whose apps have no domain of their own has no such file.
func TestAppsJSReadsTheOwnDomains(t *testing.T) {
	js := string(AppsJS())
	for _, want := range []string{"import.meta.glob('./domains.json'", "export const DOMAINS", "export function appOfDomain(hostname"} {
		if !strings.Contains(js, want) {
			t.Errorf("apps.js does not say %q", want)
		}
	}
	if strings.Contains(js, "import domains from") || strings.Contains(js, "from './domains.json'") {
		t.Error("apps.js imports domains.json, which a repository may not have")
	}
	if _, ok := rendered(t)[DomainsJSONFile]; ok {
		t.Error("a new repository has a domains.json")
	}
}
