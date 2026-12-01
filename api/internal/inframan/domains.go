package inframan

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	sdk "github.com/inframan-tech/inframan-go"
)

// A customer's own domain, as Inframan serves it: added to the
// infrastructure once its DNS points at the infrastructure's ingress (the
// load balancer list_domains names), Inframan verifies DNS and issues its
// certificate through Let's Encrypt, and a service serves it once its
// inframan.yaml lists it and a release of that file is out
// (inframan-backend/internal/capabilities/domains.go).

// domainRoutes are the domain capabilities RAK calls, as the backend
// declares them: added to routes, which the adapter registers.
var domainRoutes = map[string]sdk.Route{
	"list_domains": {Method: http.MethodGet, Path: "/v1/capabilities/domains",
		In: map[string]string{"infrastructure_id": "query"}},
	"add_domain": {Method: http.MethodPost, Path: "/v1/capabilities/infrastructures/:infrastructure_id/domains",
		In: map[string]string{"infrastructure_id": "path", "domain": "body", "type": "body"}},
	"get_domain_status": {Method: http.MethodGet, Path: "/v1/capabilities/infrastructures/:infrastructure_id/domains/:domain_id/status",
		In: map[string]string{"infrastructure_id": "path", "domain_id": "path"}},
	"retry_domain": {Method: http.MethodPost, Path: "/v1/capabilities/infrastructures/:infrastructure_id/domains/:domain_id/retry",
		In: map[string]string{"infrastructure_id": "path", "domain_id": "path"}},
	// A person's alone on Inframan (SurfaceHuman): a service account is
	// refused it (ErrDomainHumanOnly) until Inframan gives it agents.
	"delete_domain": {Method: http.MethodDelete, Path: "/v1/capabilities/infrastructures/:infrastructure_id/domains/:domain_id",
		In: map[string]string{"infrastructure_id": "path", "domain_id": "path"}},
}

func init() {
	for name, r := range domainRoutes {
		routes[name] = r
	}
}

// Domain is a custom domain as Inframan has it.
type Domain struct {
	ID   string `json:"id"`
	Name string `json:"domain"`
	// Status is pending or provisioning while its certificate is issued,
	// active once it serves HTTPS, failed where issuing it gave up.
	Status string `json:"status"`
	// Error is why it failed, in Inframan's words.
	Error     string    `json:"error_message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Inframan's statuses of a domain.
const (
	DomainPending      = "pending"
	DomainProvisioning = "provisioning"
	DomainActive       = "active"
	DomainFailed       = "failed"
)

// DomainTarget is where a domain's DNS record points: the infrastructure's
// load balancer, its addresses for A records (one, or one a zone on AWS),
// or a host name for a CNAME.
type DomainTarget struct {
	Addresses []string `json:"addresses,omitempty"`
	Host      string   `json:"host,omitempty"`
}

// Domains is what RAK asks of Inframan of its customers' own domains, on the
// infrastructure every project runs on. The SDK's Platform has it.
type Domains interface {
	// DomainTarget is where a domain's DNS record must point.
	DomainTarget(ctx context.Context, infraID string) (DomainTarget, error)
	// FindDomain is the infrastructure's domain of the name, ok false where
	// it has none.
	FindDomain(ctx context.Context, infraID, name string) (Domain, bool, error)
	// AddDomain adds the domain and starts its certificate. A domain whose
	// DNS does not point at the load balancer yet is ErrDomainDNS, one
	// registered already ErrDomainRegistered.
	AddDomain(ctx context.Context, infraID, name string) (Domain, error)
	// DomainStatus is the domain as Inframan has it now; ErrDomainNotFound
	// where Inframan has none of the ID.
	DomainStatus(ctx context.Context, infraID, id string) (Domain, error)
	// RetryDomain issues a failed domain's certificate again; ErrDomainDNS
	// where its DNS still points elsewhere.
	RetryDomain(ctx context.Context, infraID, id string) (Domain, error)
	// DeleteDomain takes the domain off the infrastructure: its gateway and
	// its certificate. ErrDomainHumanOnly where Inframan lets a person alone
	// do it.
	DeleteDomain(ctx context.Context, infraID, id string) error
}

// DomainPlatform is Domains and the releases that serve a domain once it is
// in an app's inframan.yaml.
type DomainPlatform interface {
	Domains
	// Releases is the application's releases, newest first.
	Releases(ctx context.Context, appID string) ([]Release, error)
}

// NewDomains is DomainPlatform over the SDK's client.
func NewDomains(c *sdk.Client) DomainPlatform {
	return NewSDKWith(c, SDKOptions{}).(*sdkPlatform)
}

// The refusals of a domain call that are the domain's, not Inframan's
// failure. A *DomainRefusal is one of them, with Inframan's words.
var (
	// ErrDomainDNS is a domain whose DNS does not point at the
	// infrastructure's load balancer (yet).
	ErrDomainDNS = errors.New("inframan: the domain's DNS does not point at the infrastructure")
	// ErrDomainRegistered is a domain Inframan has already.
	ErrDomainRegistered = errors.New("inframan: the domain is registered already")
	// ErrDomainNotFound is a domain ID Inframan has none of.
	ErrDomainNotFound = errors.New("inframan: no such domain")
	// ErrDomainNotFailed is a retry of a domain that has not failed.
	ErrDomainNotFailed = errors.New("inframan: the domain has not failed")
	// ErrDomainHumanOnly is a call Inframan lets a person alone make.
	ErrDomainHumanOnly = errors.New("inframan: a person alone may do this on Inframan")
)

// DomainRefusal is a domain call Inframan refused for the domain: Kind is
// one of the errors above, Message Inframan's words.
type DomainRefusal struct {
	Kind    error
	Message string
}

func (r *DomainRefusal) Error() string { return r.Message }
func (r *DomainRefusal) Unwrap() error { return r.Kind }

// domainRefusal reads a domain call's error: one of Inframan's refusals of
// the domain as a *DomainRefusal (the domain capabilities answer them with
// their sentence alone, most with 500), any other as it is.
func domainRefusal(err error) error {
	var e *sdk.Error
	if !errors.As(err, &e) {
		return err
	}
	msg := strings.TrimSpace(e.Message)
	lower := strings.ToLower(msg)
	refused := func(kind error) error { return &DomainRefusal{Kind: kind, Message: msg} }
	switch {
	case e.Status == http.StatusForbidden && e.Code == "service_account_scope":
		return refused(ErrDomainHumanOnly)
	case strings.Contains(lower, "dns verification failed"):
		return refused(ErrDomainDNS)
	case strings.Contains(lower, "already registered"):
		return refused(ErrDomainRegistered)
	case strings.Contains(lower, "only failed domains"):
		return refused(ErrDomainNotFailed)
	case e.Status == http.StatusNotFound && strings.Contains(lower, "domain not found"):
		return refused(ErrDomainNotFound)
	}
	return err
}

// DNSDetail is what Inframan said of a domain's DNS: "domain "x" resolves to
// 1.2.3.4, but expected 5.6.7.8 — …", without its "DNS verification failed:"
// before it. "" for an error that is not ErrDomainDNS.
func DNSDetail(err error) string {
	var r *DomainRefusal
	if !errors.As(err, &r) || !errors.Is(r.Kind, ErrDomainDNS) {
		return ""
	}
	msg := r.Message
	if i := strings.Index(strings.ToLower(msg), "dns verification failed"); i >= 0 {
		msg = strings.TrimLeft(msg[i+len("dns verification failed"):], ": ")
	}
	return strings.TrimSpace(msg)
}

type domainListing struct {
	Domains            []Domain `json:"domains"`
	LoadBalancerIP     string   `json:"load_balancer_ip"`
	ApplicationAddress string   `json:"application_address"`
}

func (p *sdkPlatform) domains(ctx context.Context, infraID string) (domainListing, error) {
	var l domainListing
	err := p.c.Call(ctx, "list_domains", map[string]any{"infrastructure_id": infraID}, &l)
	return l, err
}

func (p *sdkPlatform) DomainTarget(ctx context.Context, infraID string) (DomainTarget, error) {
	l, err := p.domains(ctx, infraID)
	if err != nil {
		return DomainTarget{}, err
	}
	return targetOf(l.LoadBalancerIP), nil
}

// targetOf is a recorded load_balancer_ip as a record: its addresses
// (comma-separated on AWS), or a host name.
func targetOf(recorded string) DomainTarget {
	var t DomainTarget
	for _, a := range strings.Split(recorded, ",") {
		a = strings.TrimSpace(a)
		switch {
		case a == "":
		case net.ParseIP(a) != nil:
			t.Addresses = append(t.Addresses, a)
		case t.Host == "":
			t.Host = strings.TrimSuffix(strings.ToLower(a), ".")
		}
	}
	if len(t.Addresses) > 0 {
		t.Host = ""
	}
	return t
}

func (p *sdkPlatform) FindDomain(ctx context.Context, infraID, name string) (Domain, bool, error) {
	l, err := p.domains(ctx, infraID)
	if err != nil {
		return Domain{}, false, err
	}
	for _, d := range l.Domains {
		if strings.EqualFold(d.Name, name) {
			return d, true, nil
		}
	}
	return Domain{}, false, nil
}

func (p *sdkPlatform) AddDomain(ctx context.Context, infraID, name string) (Domain, error) {
	var out struct {
		Domain Domain `json:"domain"`
	}
	if err := p.c.Call(ctx, "add_domain", map[string]any{"infrastructure_id": infraID, "domain": name}, &out); err != nil {
		return Domain{}, domainRefusal(err)
	}
	return out.Domain, nil
}

func (p *sdkPlatform) DomainStatus(ctx context.Context, infraID, id string) (Domain, error) {
	var d Domain
	if err := p.c.Call(ctx, "get_domain_status", map[string]any{"infrastructure_id": infraID, "domain_id": id}, &d); err != nil {
		return Domain{}, domainRefusal(err)
	}
	return d, nil
}

func (p *sdkPlatform) RetryDomain(ctx context.Context, infraID, id string) (Domain, error) {
	var out struct {
		Domain Domain `json:"domain"`
	}
	if err := p.c.Call(ctx, "retry_domain", map[string]any{"infrastructure_id": infraID, "domain_id": id}, &out); err != nil {
		return Domain{}, domainRefusal(err)
	}
	return out.Domain, nil
}

func (p *sdkPlatform) DeleteDomain(ctx context.Context, infraID, id string) error {
	if err := p.c.Call(ctx, "delete_domain", map[string]any{"infrastructure_id": infraID, "domain_id": id}, nil); err != nil {
		return domainRefusal(err)
	}
	return nil
}
