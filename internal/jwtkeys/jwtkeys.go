// Package jwtkeys checks a signed token against the public keys its signer
// publishes as a JWKS. A Set holds the keys of one address: it fetches them,
// keeps them and replaces them, and Check verifies a token's signature,
// issuer, audience, expiry and not-before against them. Whom a token speaks
// for is the caller's to decide, from the claims Check returns.
package jwtkeys

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Bounds on a key set: a fetch answers within the timeout or not at all; a
// set over the size bound is no key set; the keys held are replaced hourly
// and, for a key id they do not name, at most once a minute.
const (
	fetchTimeout       = 10 * time.Second
	keysMax            = 1 << 20
	refreshEvery       = time.Hour
	unknownKIDCooldown = time.Minute
)

// ErrNoKeys is a check that could not be made: no key is held to check a
// token against, and none could be fetched (LastError says why). Every other
// error of Check refuses the token, and its text says why in a few words.
var ErrNoKeys = errors.New("no keys to check a token against")

// Set is the public keys of one JWKS address. The exported fields are set
// before the first use, and a Set is then safe for concurrent use.
type Set struct {
	// URL is where the keys are fetched from.
	URL string
	// UserAgent names the caller to it.
	UserAgent string
	// PlainHosts are the hosts a redirect may reach over plain http besides
	// the loopback (checkRedirect).
	PlainHosts []string
	// RefreshFailed is told of a refresh that replaced nothing, so the keys
	// held keep serving; nil tells nobody. Load returns its own error.
	RefreshFailed func(error)
	// Transport carries the fetches, http.DefaultTransport where it is nil.
	Transport http.RoundTripper

	// mu guards keys, the public keys by key id; fetched, the last fetch
	// that replaced them; attempted, the last refresh whatever came of it;
	// fetching, the in-flight refresh every caller shares; and fetchErr,
	// what the last refresh failed with.
	mu        sync.Mutex
	keys      map[string]any
	fetched   time.Time
	attempted time.Time
	fetching  chan struct{}
	fetchErr  error
}

// Load fetches the keys and keeps them, for a caller that starts with keys,
// never without.
func (s *Set) Load(ctx context.Context) error {
	keys, err := s.fetch(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		// A hook checks the same set after Load. Remember a failed first
		// fetch so Check observes the cooldown instead of immediately
		// asking the issuer a second time.
		s.attempted, s.fetchErr = time.Now(), err
		return err
	}
	// The first fetch is the start's, not a refresh's: an unknown key id
	// refetches right away, and the cooldown bounds the ones after it.
	s.keys, s.fetched, s.fetchErr = keys, time.Now(), nil
	return nil
}

// LastError is what the last refresh failed with, nil when it did not.
func (s *Set) LastError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetchErr
}

// Expect is what a token must name for Check to take it.
type Expect struct {
	Issuer   string
	Audience string
	// Leeway is the clock skew expiry and not-before allow.
	Leeway time.Duration
	// Now is the clock they are judged against, the wall clock where it is
	// nil.
	Now func() time.Time
}

// Check is token's claims when a key of the set signed it, with RS256 or
// ES256, it names want's issuer and audience, and it has neither expired nor
// yet to become valid; a token that never expires is refused. It returns
// ErrNoKeys when no key is held to check it against, and otherwise an error
// whose text is the reason the token is refused.
func (s *Set) Check(ctx context.Context, token string, want Expect) (jwt.MapClaims, error) {
	// The library checks no issuer at all when the one it is given is empty,
	// so a caller that names none, or no audience, is refused.
	if want.Issuer == "" || want.Audience == "" {
		return nil, errors.New("no issuer or audience to check it against")
	}
	kid, alg, claims, ok := peekToken(token)
	if !ok {
		return nil, errors.New("malformed")
	}
	// What the signers sign with: anything else is refused before any key is
	// read, so no token picks its own algorithm.
	switch alg {
	case "RS256", "ES256":
	default:
		return nil, errors.New("signed with " + alg)
	}
	// Presence only: the values are checked after the signature proves them,
	// but a token without them cannot verify, so no key is read.
	for _, missing := range []struct{ claim, why string }{
		{"exp", "it never expires"},
		{"aud", "for another audience"},
		{"iss", "another issuer's"},
	} {
		if _, ok := claims[missing.claim]; !ok {
			return nil, errors.New(missing.why)
		}
	}
	// An hour's keys are replaced when the fetch answers; when it fails the
	// old ones keep serving.
	s.refreshIfDue(ctx, refreshEvery, refreshEvery)
	key, held := s.keyFor(ctx, kid)
	switch {
	case held == 0:
		return nil, ErrNoKeys
	case key == nil:
		return nil, errors.New("signed with an unknown key")
	}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256", "ES256"}),
		jwt.WithIssuer(want.Issuer),
		jwt.WithAudience(want.Audience),
		jwt.WithLeeway(want.Leeway),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(want.Now),
	)
	verified := jwt.MapClaims{}
	if _, err := parser.ParseWithClaims(token, verified, func(*jwt.Token) (any, error) { return key, nil }); err != nil {
		return nil, errors.New(invalidWhy(err))
	}
	return verified, nil
}

// peekToken is the key id, the algorithm and the claims the token names,
// before anything of it is trusted: the lookup needs the id, and
// verification still proves the signature.
func peekToken(raw string) (kid, alg string, claims jwt.MapClaims, ok bool) {
	claims = jwt.MapClaims{}
	tok, _, err := new(jwt.Parser).ParseUnverified(raw, claims)
	if err != nil {
		return "", "", nil, false
	}
	alg, _ = tok.Header["alg"].(string)
	if alg == "" {
		return "", "", nil, false
	}
	kid, _ = tok.Header["kid"].(string)
	return kid, alg, claims, true
}

// invalidWhy is why the token failed verification, in the refusal's words.
func invalidWhy(err error) string {
	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return "expired"
	case errors.Is(err, jwt.ErrTokenNotValidYet), errors.Is(err, jwt.ErrTokenUsedBeforeIssued):
		return "not yet valid"
	case errors.Is(err, jwt.ErrTokenInvalidIssuer):
		return "another issuer's"
	case errors.Is(err, jwt.ErrTokenInvalidAudience):
		return "for another audience"
	case errors.Is(err, jwt.ErrTokenMalformed):
		return "malformed"
	case errors.Is(err, jwt.ErrTokenSignatureInvalid):
		return "bad signature"
	default:
		return "invalid"
	}
}

// keyFor is the key kid names, fetching once when no cached key has that id,
// so a rotation lands without a restart. A token with no kid takes the key when
// exactly one is cached, else none. It also says how many keys are cached:
// none at all is ErrNoKeys, an unknown one of some a refusal.
func (s *Set) keyFor(ctx context.Context, kid string) (any, int) {
	if key, n := s.lookup(kid); key != nil {
		return key, n
	}
	// An unknown key id, or no keys at all: at most one fetch a minute
	// answers these, shared by every caller, so misses cannot burst the
	// issuer; a failed refresh keeps the cached keys serving. A set that
	// fetches on first use and failed then tries again within the minute,
	// not at the hourly refresh.
	s.refreshIfDue(ctx, 0, unknownKIDCooldown)
	return s.lookup(kid)
}

// lookup is the key kid names among the cached keys, and how many those are.
func (s *Set) lookup(kid string) (any, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kid == "" && len(s.keys) == 1 {
		for _, key := range s.keys {
			return key, 1
		}
	}
	return s.keys[kid], len(s.keys)
}

// refreshIfDue replaces the cached keys when they are older than maxAge and no
// fetch ran in the last cooldown: one in-flight fetch is shared by every
// caller, and the cached keys keep serving when it fails. A refresh that
// carries no usable key is a failure too.
func (s *Set) refreshIfDue(ctx context.Context, maxAge, cooldown time.Duration) {
	s.mu.Lock()
	for s.fetching != nil {
		done := s.fetching
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
		s.mu.Lock()
	}
	if time.Since(s.fetched) < maxAge || time.Since(s.attempted) < cooldown {
		s.mu.Unlock()
		return
	}
	s.attempted = time.Now()
	s.fetching = make(chan struct{})
	s.mu.Unlock()
	// The fetch is every waiter's, not the caller's that started it: one who
	// hangs up does not abort it (the client's timeout bounds it), or one
	// cancelled miss a minute would keep a rotation out.
	keys, err := s.fetch(context.WithoutCancel(ctx))
	s.mu.Lock()
	if s.fetchErr = err; err == nil {
		s.keys, s.fetched = keys, time.Now()
	}
	close(s.fetching)
	s.fetching = nil
	s.mu.Unlock()
	// Told with the lock let go, so that what is told may ask the Set.
	if err != nil && s.RefreshFailed != nil {
		s.RefreshFailed(err)
	}
}

// fetch is the key set at the URL: fetched with a short timeout, read up to
// the bound, and held to RSA and EC public keys.
func (s *Set) fetch(ctx context.Context) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	client := &http.Client{Transport: s.Transport, Timeout: fetchTimeout, CheckRedirect: s.checkRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, keysMax+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > keysMax {
		return nil, errors.New("over the 1 MiB bound")
	}
	return parseJWKS(raw)
}

// checkRedirect keeps a redirect to another insecure URL from undoing the
// address's HTTPS. Plain http goes to the loopback, which tests and a local
// issuer use, and to the PlainHosts; neither can redirect key retrieval to a
// public HTTP host or downgrade an HTTPS fetch.
func (s *Set) checkRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme == "https" {
		return nil
	}
	if req.URL.Scheme != "http" || !s.plainHost(req.URL.Hostname()) {
		return errors.New("refusing an HTTP redirect to a non-loopback JWKS URL")
	}
	if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" {
		return errors.New("refusing an HTTPS-to-HTTP JWKS redirect")
	}
	return nil
}

// plainHost reports whether a redirect may reach host over plain http: it is
// this machine's loopback, as written, or one of the PlainHosts.
func (s *Set) plainHost(host string) bool {
	if ip := net.ParseIP(host); strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback() {
		return true
	}
	return slices.ContainsFunc(s.PlainHosts, func(h string) bool { return strings.EqualFold(h, host) })
}

// parseJWKS is the set's RSA and EC public keys by key id. Keys of any other
// kind, and keys with no id in a set of more than one, are skipped: a token
// names its key, and one key needs no name.
func parseJWKS(raw []byte) (map[string]any, error) {
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, fmt.Errorf("not a key set: %w", err)
	}
	var list []struct {
		kid string
		key any
	}
	for _, k := range set.Keys {
		var (
			key any
			err error
		)
		switch k.Kty {
		case "RSA":
			key, err = jwkRSA(k.N, k.E)
		case "EC":
			key, err = jwkEC(k.Crv, k.X, k.Y)
		default:
			continue
		}
		if err != nil {
			continue
		}
		list = append(list, struct {
			kid string
			key any
		}{k.Kid, key})
	}
	out := map[string]any{}
	for _, u := range list {
		if u.kid == "" && len(list) != 1 {
			continue
		}
		out[u.kid] = u.key
	}
	if len(out) == 0 {
		return nil, errors.New("no usable keys in it (RSA or EC keys)")
	}
	return out, nil
}

// jwkRSA is the key a JWK's RSA modulus and exponent name.
func jwkRSA(n, e string) (*rsa.PublicKey, error) {
	nb, err := base64.RawURLEncoding.DecodeString(n)
	if err != nil || len(nb) == 0 {
		return nil, errors.New("no modulus")
	}
	eb, err := base64.RawURLEncoding.DecodeString(e)
	if err != nil || len(eb) == 0 {
		return nil, errors.New("no exponent")
	}
	ei := new(big.Int).SetBytes(eb)
	if !ei.IsInt64() || ei.Int64() <= 0 {
		return nil, errors.New("no exponent")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(ei.Int64())}, nil
}

// jwkEC is the key a JWK's curve and coordinates name.
func jwkEC(crv, x, y string) (*ecdsa.PublicKey, error) {
	var curve elliptic.Curve
	switch crv {
	case "P-256":
		curve = elliptic.P256()
	case "P-384":
		curve = elliptic.P384()
	case "P-521":
		curve = elliptic.P521()
	default:
		return nil, fmt.Errorf("curve %s", crv)
	}
	xb, err := base64.RawURLEncoding.DecodeString(x)
	if err != nil || len(xb) == 0 {
		return nil, errors.New("no x")
	}
	yb, err := base64.RawURLEncoding.DecodeString(y)
	if err != nil || len(yb) == 0 {
		return nil, errors.New("no y")
	}
	// ParseUncompressedPublicKey takes the point at the field's width and
	// refuses one that is off the curve or is the point at infinity, as the
	// IsOnCurve this replaces did. A coordinate is the integer it names,
	// though, and a set whose producer dropped its leading zero bytes, or
	// added some, has always been taken: so each goes in at the field's width
	// unless the integer has no room in the field.
	bits := curve.Params().BitSize
	xi, yi := new(big.Int).SetBytes(xb), new(big.Int).SetBytes(yb)
	if xi.BitLen() > bits || yi.BitLen() > bits {
		return nil, fmt.Errorf("not a point on %s", crv)
	}
	size := (bits + 7) / 8
	point := make([]byte, 1+2*size)
	point[0] = 4 // uncompressed
	xi.FillBytes(point[1 : 1+size])
	yi.FillBytes(point[1+size:])
	key, err := ecdsa.ParseUncompressedPublicKey(curve, point)
	if err != nil {
		return nil, fmt.Errorf("not a point on %s", crv)
	}
	return key, nil
}
