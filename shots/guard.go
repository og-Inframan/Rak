package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// A design is HTML an AI wrote from a customer's words, so whatever it asks
// for is asked by someone RAK does not trust. Chromium is never let onto the
// network itself: every request it makes is paused (the DevTools Fetch
// domain) and answered by this file's fetcher, which reaches public
// addresses alone, over http and https, on their usual ports, and dials the
// very address it checked, so a name that resolves to one address when it is
// checked and to another when it is dialled reaches nothing. Chromium is
// also started with a proxy that does not answer and a resolver that finds
// nothing (render.go), so anything of it that slipped past the pause would
// reach nowhere.

// errRefused is an address the fetcher will not reach.
var errRefused = errors.New("shots: not a public address")

// blocked are the ranges that are not the public internet, beyond what
// netip's own checks say: shared address space (CGNAT), the ranges for
// documentation, benchmarks and protocol assignments, the ones that carry an
// IPv4 address inside IPv6 (NAT64, 6to4, Teredo), and GKE's default range
// of a cluster's Services, which is public on paper and inside every cluster
// RAK runs in.
var blocked = mustPrefixes(
	"0.0.0.0/8",       // this network
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // shared address space (CGNAT)
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, the cloud's metadata server among them
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relays
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, and broadcast
	"34.118.224.0/20", // GKE's default range of Services
	"::/128",          // unspecified
	"::1/128",         // loopback
	"::ffff:0:0/96",   // IPv4-mapped (unmapped before it is checked)
	"64:ff9b::/96",    // NAT64
	"64:ff9b:1::/48",  // local NAT64
	"100::/64",        // discard
	"2001::/23",       // IETF protocol assignments, Teredo among them
	"2001:db8::/32",   // documentation
	"2002::/16",       // 6to4
	"fc00::/7",        // unique local, AWS's fd00:ec2::254 metadata among them
	"fe80::/10",       // link-local
	"ff00::/8",        // multicast
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// ParsePrefixes reads a comma-separated list of CIDR ranges
// (SHOTS_BLOCK_CIDRS): more ranges the fetcher refuses, such as a cluster's
// own pod and Service ranges where they look public.
func ParsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR range", part)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// Guard says which addresses are public.
type Guard struct {
	// Extra are ranges refused beyond the built-in ones.
	Extra []netip.Prefix
}

// Public says addr is on the public internet: not loopback, private,
// link-local, shared (CGNAT), multicast, unspecified, a cloud's metadata
// server, nor any range in blocked or g.Extra.
func (g Guard) Public(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.Zone() != "" {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() || addr.IsMulticast() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		!addr.IsGlobalUnicast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(addr) {
			return false
		}
	}
	for _, p := range g.Extra {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// internalSuffixes are names that are a network's own, whatever they
// resolve to: a cluster's Services among them.
var internalSuffixes = []string{".local", ".localhost", ".internal", ".svc", ".cluster.local", ".invalid", ".test",
	".example", ".home.arpa", ".lan", ".intranet", ".corp", ".private"}

// CheckURL says whether the fetcher may ask for u at all, before any name is
// resolved: http or https, on its scheme's port, to a name with a dot (a
// name without one is the network's own, found through its search domains)
// or a public address, with no user in it.
func (g Guard) CheckURL(u *url.URL) error {
	if u == nil {
		return errRefused
	}
	switch u.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("shots: %s: addresses are http or https alone", u.Scheme)
	}
	if u.User != nil {
		return errors.New("shots: an address with a user in it")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return errors.New("shots: an address with no host")
	}
	if port := u.Port(); port != "" && !(u.Scheme == "http" && port == "80") && !(u.Scheme == "https" && port == "443") {
		return fmt.Errorf("shots: port %s: only 80 for http and 443 for https", port)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !g.Public(addr) {
			return errRefused
		}
		return nil
	}
	if strings.Trim(host, "0123456789.") == "" || strings.HasPrefix(host, "0x") {
		// Digits and dots that are not an address netip reads, such as
		// 2130706433 or 0177.0.0.1: other software reads them as one.
		return errRefused
	}
	if !strings.Contains(host, ".") || host == "localhost" {
		return errRefused
	}
	for _, s := range internalSuffixes {
		if strings.HasSuffix(host, s) {
			return errRefused
		}
	}
	return nil
}

// Resolver finds a name's addresses (net.DefaultResolver).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// dialer reaches only what Guard says is public: it resolves a name itself,
// refuses it where any of its addresses is not public, dials one it
// checked, and checks the address the connection is to once more as it is
// made.
type dialer struct {
	guard    Guard
	resolver Resolver
	timeout  time.Duration
}

func (d dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else {
		// A name with a trailing dot is looked up as it is: a resolver's
		// search domains (a cluster's svc.cluster.local) are not tried.
		fqdn := strings.TrimSuffix(host, ".") + "."
		addrs, err = d.resolver.LookupNetIP(ctx, "ip", fqdn)
		if err != nil {
			return nil, fmt.Errorf("shots: %s could not be resolved", host)
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("shots: %s has no address", host)
	}
	for _, a := range addrs {
		if !d.guard.Public(a) {
			return nil, errRefused
		}
	}
	nd := &net.Dialer{Timeout: d.timeout, Control: func(_, addr string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(addr)
		if err != nil || !d.guard.Public(ap.Addr()) {
			return errRefused
		}
		return nil
	}}
	var last error
	for _, a := range addrs {
		c, err := nd.DialContext(ctx, network, net.JoinHostPort(a.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

// Resource is one of a page's resources, as the fetcher got it.
type Resource struct {
	Status int
	Header http.Header
	Body   []byte
}

// Fetcher gets a page's resource for Chromium.
type Fetcher interface {
	Fetch(ctx context.Context, method, rawURL string, header http.Header) (Resource, error)
}

// PublicFetcher gets resources from public addresses alone, following at
// most five redirects, each checked as the first.
type PublicFetcher struct {
	Guard Guard
	// MaxBytes is the most one resource may be (8 MiB).
	MaxBytes int64
	client   *http.Client
}

// NewPublicFetcher is a fetcher of public addresses, its names resolved by
// resolver (net.DefaultResolver where nil).
func NewPublicFetcher(g Guard, resolver Resolver) *PublicFetcher {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	d := dialer{guard: g, resolver: resolver, timeout: 5 * time.Second}
	tr := &http.Transport{
		// Never the environment's proxy: a proxy would dial for it, past the
		// checks.
		Proxy:                 nil,
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	f := &PublicFetcher{Guard: g, MaxBytes: 8 << 20}
	f.client = &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("shots: too many redirects")
			}
			return g.CheckURL(req.URL)
		},
	}
	return f
}

// forwarded are the request's headers a resource is asked with: what the
// server needs to answer as it would answer Chromium (Google Fonts says a
// font's format by the user agent), and nothing of RAK's.
var forwarded = []string{"Accept", "Accept-Language", "User-Agent", "Origin", "Referer"}

func (f *PublicFetcher) Fetch(ctx context.Context, method, rawURL string, header http.Header) (Resource, error) {
	if method != http.MethodGet && method != http.MethodHead {
		return Resource{}, fmt.Errorf("shots: %s: a design asks for its resources with GET alone", method)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return Resource{}, errors.New("shots: an address that cannot be read")
	}
	if err := f.Guard.CheckURL(u); err != nil {
		return Resource{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return Resource{}, err
	}
	for _, h := range forwarded {
		if v := header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return Resource{}, err
	}
	defer resp.Body.Close()
	max := f.MaxBytes
	if max <= 0 {
		max = 8 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return Resource{}, err
	}
	if int64(len(body)) > max {
		return Resource{}, fmt.Errorf("shots: a resource of more than %d bytes", max)
	}
	return Resource{Status: resp.StatusCode, Header: answerHeaders(resp.Header), Body: body}, nil
}

// answerHeaders are a resource's headers as Chromium is given them: what it
// needs to use the resource (its type, and whether another origin may), and
// none that would describe the body as it came over the wire, which the
// fetcher has already decoded and read whole.
func answerHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, k := range []string{"Content-Type", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials",
		"Timing-Allow-Origin", "Cross-Origin-Resource-Policy", "Last-Modified", "Etag"} {
		if v := h.Values(k); len(v) > 0 {
			out[k] = v
		}
	}
	return out
}
