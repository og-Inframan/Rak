package domains

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// MaxLength is the longest domain DNS has room for.
const MaxLength = 253

// DefaultReserved are the domains no customer's domain may be or be under:
// RAK's and Inframan's own, whose addresses RAK and the platform give.
var DefaultReserved = []string{"inframan.live", "inframan.cloud"}

// specialTLDs are the last labels of names that are no one's public domain:
// the ones reserved for tests, examples, local networks and the like.
var specialTLDs = map[string]bool{
	"localhost": true, "local": true, "internal": true, "invalid": true, "test": true, "example": true,
	"onion": true, "arpa": true, "lan": true, "home": true, "corp": true, "intranet": true, "private": true,
	"localdomain": true, "svc": true,
}

// Clean is the domain a person typed as RAK keeps it: in lower case, with
// no scheme, port, path or trailing dot, and why it is no domain RAK can
// serve ("" where it is one). reserved are the domains it may not be, nor be
// under, beside DefaultReserved.
func Clean(typed string, reserved []string) (domain, problem string) {
	s := strings.TrimSpace(typed)
	if s == "" {
		return "", "Type your domain, like shop.example.com."
	}
	if u, err := url.Parse(s); err == nil && u.Scheme != "" && u.Host != "" {
		if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
			return "", "Type the domain alone, like shop.example.com: no page after it."
		}
		s = u.Host
	} else if strings.ContainsAny(s, "/?#") {
		return "", "Type the domain alone, like shop.example.com: no https:// or page after it."
	}
	if strings.Contains(s, "@") {
		return "", "Type a domain, like shop.example.com, not an email address."
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimSuffix(strings.ToLower(s), ".")
	if net.ParseIP(s) != nil {
		return "", "Type a domain, like shop.example.com, not an IP address."
	}
	for _, r := range s {
		if r > 0x7f {
			return "", "Write the domain in Latin letters, or as its xn-- name, which your domain's provider shows."
		}
	}
	if strings.HasPrefix(s, "*") {
		return "", "Add one domain at a time, like shop.example.com: a wildcard is not taken."
	}
	if len(s) > MaxLength {
		return "", fmt.Sprintf("That is too long for a domain: %d characters at most.", MaxLength)
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return "", "Type the whole domain, with its ending, like shop.example.com."
	}
	for _, l := range labels {
		if why := labelProblem(l); why != "" {
			return "", why
		}
	}
	tld := labels[len(labels)-1]
	if tld[0] < 'a' || tld[0] > 'z' {
		return "", "That domain's ending is not one: it starts with a letter, like .com or .in."
	}
	if specialTLDs[tld] {
		return "", fmt.Sprintf("A .%s name is not on the internet: add a domain people can visit.", tld)
	}
	for _, r := range append(append([]string{}, DefaultReserved...), reserved...) {
		r = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r)), ".")
		if r != "" && (s == r || strings.HasSuffix(s, "."+r)) {
			return "", "That is RAK's own address. Add a domain of your own, like shop.example.com."
		}
	}
	return s, ""
}

// labelProblem is why l is no label of a domain, "" where it is one.
func labelProblem(l string) string {
	switch {
	case l == "":
		return "That domain has two dots together, or starts or ends with one."
	case len(l) > 63:
		return "Each part of a domain between its dots is 63 characters at most."
	case l[0] == '-' || l[len(l)-1] == '-':
		return "A part of a domain does not start or end with a hyphen."
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return "A domain is letters, digits, hyphens and dots alone."
		}
	}
	return ""
}

// Reserved is the domain of an address (RAK's own, a hosting's), for
// Clean's reserved; "" where it has none.
func Reserved(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
