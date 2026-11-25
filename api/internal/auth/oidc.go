package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// GoogleIssuer is Google's OpenID Connect issuer.
const GoogleIssuer = "https://accounts.google.com"

// Skew is how far apart RAK's clock and Google's may be.
const Skew = 60 * time.Second

const (
	discoveryFor = time.Hour
	// keysAtMostEvery is how often a token signed by a key RAK does not know
	// may make it fetch the keys again.
	keysAtMostEvery = time.Minute
)

// Provider is an OpenID Connect provider (Google), its discovery document and
// keys fetched as they are needed and kept. RAK's own sign-in and RAK Kit's
// (internal/kit) share it.
type Provider struct {
	issuer       string
	clientID     string
	clientSecret string
	http         *http.Client
	now          func() time.Time

	mu          sync.Mutex
	disc        Discovery
	discAt      time.Time
	keys        map[string]*rsa.PublicKey
	keysFetched time.Time
}

// NewProvider is the issuer's provider (Google's: GoogleIssuer) for an OAuth
// client. now is the clock (time.Now where nil).
func NewProvider(issuer, clientID, clientSecret string, client *http.Client, now func() time.Time) *Provider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &Provider{issuer: strings.TrimSuffix(issuer, "/"), clientID: clientID, clientSecret: clientSecret,
		http: client, now: now}
}

// Discovery is the part of a provider's discovery document RAK reads.
type Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// Discovery is the provider's document, read again after an hour.
func (p *Provider) Discovery(ctx context.Context) (Discovery, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.disc.TokenEndpoint != "" && p.now().Sub(p.discAt) < discoveryFor {
		return p.disc, nil
	}
	var d Discovery
	if err := p.getJSON(ctx, p.issuer+"/.well-known/openid-configuration", &d); err != nil {
		if p.disc.TokenEndpoint != "" {
			return p.disc, nil // the one read before serves while the provider does not answer
		}
		return Discovery{}, fmt.Errorf("the sign-in provider's discovery document could not be read: %w", err)
	}
	if strings.TrimSuffix(d.Issuer, "/") != p.issuer {
		return Discovery{}, fmt.Errorf("the discovery document names the issuer %q, not %q", d.Issuer, p.issuer)
	}
	for _, u := range []string{d.AuthorizationEndpoint, d.TokenEndpoint, d.JWKSURI} {
		if parsed, err := url.Parse(u); err != nil || parsed.Scheme != "https" && !strings.HasPrefix(p.issuer, "http://") {
			return Discovery{}, fmt.Errorf("the discovery document's endpoint %q is not an https address", u)
		}
	}
	p.disc, p.discAt = d, p.now()
	return d, nil
}

func (p *Provider) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// key is the provider's RSA key of an ID, its keys fetched again for one not
// known, at most once a minute.
func (p *Provider) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	d, err := p.Discovery(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if k, ok := p.keys[kid]; ok {
		return k, nil
	}
	if !p.keysFetched.IsZero() && p.now().Sub(p.keysFetched) < keysAtMostEvery {
		return nil, fmt.Errorf("the token is signed by key %q, which the provider does not have", kid)
	}
	p.keysFetched = p.now()
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := p.getJSON(ctx, d.JWKSURI, &set); err != nil {
		return nil, fmt.Errorf("the provider's keys could not be read: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != "RS256") {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.N, "="))
		e, err2 := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.E, "="))
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		exp := 0
		for _, b := range e {
			exp = exp<<8 | int(b)
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
		if pub.N.BitLen() < 2048 || exp < 3 {
			continue
		}
		keys[k.Kid] = pub
	}
	p.keys = keys
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("the token is signed by key %q, which the provider does not have", kid)
}

// Exchange trades an authorization code (and its PKCE verifier) for the
// provider's ID token.
func (p *Provider) Exchange(ctx context.Context, code, verifier, redirectURI string) (string, error) {
	d, err := p.Discovery(ctx)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("the provider's token endpoint could not be reached: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
		Desc    string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("the provider's token answer (%d) could not be read: %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the provider refused the code (%d): %s %s", resp.StatusCode, body.Error, body.Desc)
	}
	if body.IDToken == "" {
		return "", errors.New("the provider's token answer holds no ID token")
	}
	return body.IDToken, nil
}

// Identity is who an ID token says signed in.
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// audience is a token's aud: one string or several.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("aud is neither a string nor a list of them")
	}
	*a = many
	return nil
}

// flexBool reads true and "true" alike, as Google has written both.
type flexBool struct{ set, value bool }

func (f *flexBool) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "true":
		*f = flexBool{set: true, value: true}
	case "false":
		*f = flexBool{set: true, value: false}
	default:
		return errors.New("email_verified is neither true nor false")
	}
	return nil
}

type idClaims struct {
	Iss           string   `json:"iss"`
	Aud           audience `json:"aud"`
	Azp           string   `json:"azp"`
	Sub           string   `json:"sub"`
	Email         string   `json:"email"`
	EmailVerified flexBool `json:"email_verified"`
	Name          string   `json:"name"`
	Picture       string   `json:"picture"`
	Nonce         string   `json:"nonce"`
	Exp           float64  `json:"exp"`
	Iat           float64  `json:"iat"`
}

// verify is VerifyIDToken for RAK's own sign-in, which takes only an account
// whose email is verified.
func (p *Provider) verify(ctx context.Context, token, nonce string) (Identity, error) {
	who, err := p.VerifyIDToken(ctx, token, nonce)
	switch {
	case err != nil:
		return Identity{}, err
	case !who.EmailVerified:
		return Identity{}, errors.New("the account's email is not verified")
	case who.Email == "":
		return Identity{}, errors.New("the ID token names no email")
	}
	return who, nil
}

// VerifyIDToken checks an ID token, signed with RS256 by a key of the
// provider's, for the client and the sign-in's nonce, and says who it names:
// its subject, and its email (whether verified or not), name and picture as
// the token gives them.
func (p *Provider) VerifyIDToken(ctx context.Context, token, nonce string) (Identity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Identity{}, errors.New("the ID token is not a JWT")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return Identity{}, fmt.Errorf("the ID token's header: %w", err)
	}
	if header.Alg != "RS256" {
		return Identity{}, fmt.Errorf("the ID token is signed with %q, not RS256", header.Alg)
	}
	key, err := p.key(ctx, header.Kid)
	if err != nil {
		return Identity{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Identity{}, errors.New("the ID token's signature is not base64url")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return Identity{}, errors.New("the ID token's signature does not verify")
	}
	var c idClaims
	if err := decodeSegment(parts[1], &c); err != nil {
		return Identity{}, fmt.Errorf("the ID token's claims: %w", err)
	}
	now := p.now()
	switch {
	case c.Iss != p.issuer && c.Iss != strings.TrimPrefix(p.issuer, "https://"):
		return Identity{}, fmt.Errorf("the ID token is issued by %q", c.Iss)
	case !c.Aud.has(p.clientID):
		return Identity{}, errors.New("the ID token is for another client")
	case len(c.Aud) > 1 && c.Azp != p.clientID:
		return Identity{}, errors.New("the ID token was given to another client")
	case c.Exp == 0 || now.After(time.Unix(int64(c.Exp), 0).Add(Skew)):
		return Identity{}, errors.New("the ID token has expired")
	case c.Iat == 0 || time.Unix(int64(c.Iat), 0).After(now.Add(Skew)):
		return Identity{}, errors.New("the ID token is issued in the future")
	case nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1:
		return Identity{}, errors.New("the ID token is not this sign-in's (its nonce differs)")
	case c.Sub == "":
		return Identity{}, errors.New("the ID token names no subject")
	}
	return Identity{Subject: c.Sub, Email: c.Email, EmailVerified: c.EmailVerified.set && c.EmailVerified.value,
		Name: c.Name, Picture: c.Picture}, nil
}

func (a audience) has(s string) bool {
	for _, v := range a {
		if v == s {
			return true
		}
	}
	return false
}

func decodeSegment(seg string, out any) error {
	raw, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return errors.New("not base64url")
	}
	return json.Unmarshal(raw, out)
}
