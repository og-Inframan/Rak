package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestOnlyPublicAddressesArePublic(t *testing.T) {
	g := Guard{Extra: mustPrefixes("203.0.114.0/24")}
	for addr, want := range map[string]bool{
		// The public internet: Google Fonts, Unsplash, a CDN.
		"142.250.183.10":       true,
		"151.101.1.195":        true,
		"8.8.8.8":              true,
		"2607:f8b0:4004:c07::": true,
		"2a04:4e42::347":       true,
		// Loopback.
		"127.0.0.1":     false,
		"127.1.2.3":     false,
		"::1":           false,
		"::ffff:7f00:1": false, // 127.0.0.1, mapped
		// Private.
		"10.0.0.1":        false,
		"10.96.0.10":      false, // a cluster's DNS
		"172.16.5.4":      false,
		"172.31.255.255":  false,
		"192.168.1.1":     false,
		"fd12:3456::1":    false,
		"::ffff:10.1.2.3": false,
		// Link-local, the cloud's metadata servers among them.
		"169.254.169.254": false,
		"169.254.1.1":     false,
		"fd00:ec2::254":   false,
		"fe80::1":         false,
		// Shared address space (CGNAT).
		"100.64.0.1":      false,
		"100.127.255.254": false,
		// Multicast, unspecified, broadcast and reserved.
		"224.0.0.1":       false,
		"239.255.255.250": false,
		"ff02::1":         false,
		"0.0.0.0":         false,
		"::":              false,
		"255.255.255.255": false,
		"240.0.0.1":       false,
		// Documentation, benchmarks, and IPv4 carried inside IPv6.
		"192.0.2.1":       false,
		"198.18.0.1":      false,
		"64:ff9b::7f00:1": false,
		"2002:7f00:1::":   false,
		"2001:0:4136::1":  false,
		"2001:db8::1":     false,
		// GKE's default range of Services, and a range the service is told.
		"34.118.224.10": false,
		"34.118.239.1":  false,
		"34.118.240.1":  true,
		"203.0.114.9":   false,
	} {
		if got := g.Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v", addr, got)
		}
	}
	if g.Public(netip.Addr{}) {
		t.Error("no address is public")
	}
}

func TestOnlyHTTPAndHTTPSToPublicNamesAreAskedFor(t *testing.T) {
	g := Guard{}
	for raw, ok := range map[string]bool{
		"https://fonts.googleapis.com/css2?family=Inter":          true,
		"https://fonts.gstatic.com/s/inter/v13/a.woff2":           true,
		"http://images.unsplash.com/photo-1?w=800":                true,
		"https://images.unsplash.com:443/photo-1":                 true,
		"http://142.250.183.10/":                                  true,
		"https://[2607:f8b0:4004:c07::]/":                         true,
		"http://127.0.0.1/secret":                                 false,
		"http://169.254.169.254/latest/meta-data/":                false,
		"http://[::1]/":                                           false,
		"http://localhost/":                                       false,
		"http://metadata/computeMetadata/v1/":                     false,
		"http://metadata.google.internal/computeMetadata/v1/":     false,
		"http://api-v12-00001.rak.svc.cluster.local/api/projects": false,
		"http://api.rak.svc/":                                     false,
		"http://kubernetes.default.svc/":                          false,
		"http://printer.local/":                                   false,
		"http://2130706433/":                                      false, // 127.0.0.1 as a number
		"http://0177.0.0.1/":                                      false, // and in octal
		"http://0x7f.0.0.1/":                                      false,
		"https://fonts.googleapis.com:8443/":                      false,
		"http://images.unsplash.com:8080/":                        false,
		"https://user:pass@images.unsplash.com/":                  false,
		"ftp://images.unsplash.com/":                              false,
		"file:///etc/passwd":                                      false,
		"gopher://images.unsplash.com/":                           false,
		"https://design.shots.invalid/a.css":                      false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.CheckURL(u); (err == nil) != ok {
			t.Errorf("CheckURL(%s) = %v", raw, err)
		}
	}
}

// resolverOf answers each name with its addresses, as a resolver that a
// design's own DNS answers would be.
type resolverOf map[string][]string

func (r resolverOf) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addrs, ok := r[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	var out []netip.Addr
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

// A public name that resolves to an address inside (a design's own DNS,
// made to): refused before anything is dialled, and every name looked up
// as it is, never through the search domains.
func TestANameThatResolvesInsideIsRefused(t *testing.T) {
	hit := 0
	canary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit++ }))
	defer canary.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(canary.URL, "http://"), ":")
	f := NewPublicFetcher(Guard{}, resolverOf{
		"rebind.rak-test.dev.": {"127.0.0.1"},
		"mixed.rak-test.dev.":  {"142.250.183.10", "10.0.0.5"},
		"meta.rak-test.dev.":   {"169.254.169.254"},
	})
	for _, name := range []string{"rebind", "mixed", "meta", "nowhere"} {
		_, err := f.Fetch(context.Background(), http.MethodGet, "http://"+name+".rak-test.dev/secret", http.Header{})
		if err == nil {
			t.Errorf("%s: fetched", name)
		}
	}
	// The dialer itself refuses what is not public, whatever asks it.
	d := dialer{guard: Guard{}, resolver: resolverOf{}}
	if _, err := d.DialContext(context.Background(), "tcp", "127.0.0.1:"+port); !errors.Is(err, errRefused) {
		t.Errorf("dialled loopback: %v", err)
	}
	if hit != 0 {
		t.Fatalf("the canary was asked %d times", hit)
	}
	if _, err := f.Fetch(context.Background(), http.MethodPost, "https://images.unsplash.com/", http.Header{}); err == nil {
		t.Error("a POST was sent")
	}
}

func TestMoreRangesAreRead(t *testing.T) {
	got, err := ParsePrefixes(" 34.118.0.0/16, 10.80.0.0/14 ,,")
	if err != nil || len(got) != 2 || got[0].String() != "34.118.0.0/16" || got[1].String() != "10.80.0.0/14" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := ParsePrefixes("34.118.0.0"); err == nil {
		t.Fatal("an address alone read as a range")
	}
}
