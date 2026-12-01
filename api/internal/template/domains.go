package template

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// A customer's own domains (internal/domains): each of a project's apps may
// be served at domains its owner has, beside its automatic address. All of a
// project's apps are its one web service, so the domains are web's
// (domains: in inframan.yaml, ApplyWebDomains, which Inframan routes to web
// once each is active there), and the frontend tells which app a domain is
// of from domains.json (DomainsJSON), which apps.js reads where it is. RAK
// writes both; the builder reads them and never edits them.

// DomainsKey is the web service's key of its own domains.
const DomainsKey = "domains"

// DomainsJSONFile is which of the project's apps each of its own domains
// is (DomainsJSON); a repository whose apps have none has no such file.
const DomainsJSONFile = "frontend/src/rak/domains.json"

// domainsComment is what RAK writes after the domains it writes.
const domainsComment = "# the app's own domains, each live once its certificate is issued: RAK writes these"

// domainRe is a domain ApplyWebDomains writes: a DNS name of two labels or
// more, in lower case (internal/domains checks a domain's every rule).
var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ApplyWebDomains makes the app's web service served at domains, as
// ApplyAppNames does of its more automatic addresses: its domains exactly
// these, on one line, added after its auto_domain where it has none, or
// written over the list there; taken out where domains is empty. A web
// service with a domain of its own (domain:) is refused, as Inframan refuses
// both. Every other byte of the file is kept, and the result is read back.
func ApplyWebDomains(file []byte, app string, domains []string) (out []byte, changed bool, err error) {
	seen := map[string]bool{}
	for _, d := range domains {
		if !domainRe.MatchString(d) || !strings.Contains(d, ".") || seen[d] {
			return nil, false, fmt.Errorf("template: %q is not a domain, or is written twice", d)
		}
		seen[d] = true
	}
	return applyWebList(file, app, webList{key: DomainsKey, comment: domainsComment,
		what: "give the app's web service its own domains", refuseBeside: []string{"domain"}}, domains)
}

// DomainsJSON is domains.json for domains (domain → the project's app it
// is of, "" its main app): {"domains": {...}}, indented, its keys in order,
// ending with a line break, so the same domains are always the same bytes.
func DomainsJSON(domains map[string]string) []byte {
	if domains == nil {
		domains = map[string]string{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(struct {
		Domains map[string]string `json:"domains"`
	}{domains}); err != nil {
		panic(fmt.Sprintf("template: domains.json: %v", err)) // strings alone never fail
	}
	return b.Bytes()
}
