package jwtkeys

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer   = "https://issuer.example.com"
	testAudience = "https://yard.example.net/hooks/ada"
)

// signer is an ES256 key and the id its key set publishes it under.
type signer struct {
	kid string
	key *ecdsa.PrivateKey
}

func newSigner(t *testing.T, kid string) signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{kid, key}
}

// sign is a token the signer signed, naming the test's issuer and audience,
// that expires five minutes past exp.
func (s signer) sign(t *testing.T, exp time.Time, set ...func(jwt.MapClaims)) string {
	t.Helper()
	claims := jwt.MapClaims{"iss": testIssuer, "aud": testAudience, "exp": exp.Add(5 * time.Minute).Unix()}
	for _, f := range set {
		f(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = s.kid
	signed, err := tok.SignedString(s.key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// keySet is the signers' public keys as a JWKS document.
func keySet(t *testing.T, signers ...signer) string {
	t.Helper()
	var keys []map[string]any
	for _, s := range signers {
		point, err := s.key.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		size := (len(point) - 1) / 2
		keys = append(keys, map[string]any{
			"kty": "EC", "kid": s.kid, "crv": "P-256",
			"x": base64.RawURLEncoding.EncodeToString(point[1 : 1+size]),
			"y": base64.RawURLEncoding.EncodeToString(point[1+size:]),
		})
	}
	raw, err := json.Marshal(map[string]any{"keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// keyServer serves a key set the test changes, counting its fetches.
type keyServer struct {
	ts      *httptest.Server
	fetches atomic.Int64

	mu     sync.Mutex
	doc    string
	status int
}

func newKeyServer(t *testing.T, doc string) *keyServer {
	t.Helper()
	k := &keyServer{doc: doc}
	k.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		k.fetches.Add(1)
		k.mu.Lock()
		doc, status := k.doc, k.status
		k.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, doc)
	}))
	t.Cleanup(k.ts.Close)
	return k
}

func (k *keyServer) serve(doc string, status int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.doc, k.status = doc, status
}

// age moves the set's fetch and attempt back by d, as if the keys were that
// much older.
func age(s *Set, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetched = s.fetched.Add(-d)
	s.attempted = s.attempted.Add(-d)
}

// verdict is what Check says of token: "" when it takes it, else why not.
func verdict(t *testing.T, s *Set, token string, want Expect) string {
	t.Helper()
	claims, err := s.Check(context.Background(), token, want)
	switch {
	case err != nil:
		return err.Error()
	case claims["iss"] != testIssuer:
		t.Errorf("the claims of a token taken are %v", claims)
	}
	return ""
}

// Expiry and not-before are judged by the clock the caller gives, with its
// leeway, and by the wall clock where it gives none: the token here is long
// past by the wall clock.
func TestCheckJudgesByTheCallersClock(t *testing.T) {
	t.Parallel()
	a := newSigner(t, "a")
	s := &Set{URL: newKeyServer(t, keySet(t, a)).ts.URL}
	at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	token := a.sign(t, at, func(c jwt.MapClaims) { c["nbf"] = at.Unix() })
	clock := func(d time.Duration) func() time.Time {
		return func() time.Time { return at.Add(d) }
	}
	for _, c := range []struct {
		name   string
		now    func() time.Time
		leeway time.Duration
		want   string
	}{
		{"inside its life", clock(time.Minute), time.Minute, ""},
		{"before it, within the leeway", clock(-30 * time.Second), time.Minute, ""},
		{"before it, past the leeway", clock(-2 * time.Minute), time.Minute, "not yet valid"},
		{"after it, within the leeway", clock(5*time.Minute + 30*time.Second), time.Minute, ""},
		{"after it, no leeway", clock(5*time.Minute + 30*time.Second), 0, "expired"},
		{"after it, past the leeway", clock(7 * time.Minute), time.Minute, "expired"},
		{"the wall clock", nil, time.Minute, "expired"},
	} {
		want := Expect{Issuer: testIssuer, Audience: testAudience, Leeway: c.leeway, Now: c.now}
		if got := verdict(t, s, token, want); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A caller that names no issuer or no audience is refused: a check against
// nothing would take whatever the token names, as the library's does for an
// issuer.
func TestCheckNeedsAnIssuerAndAnAudience(t *testing.T) {
	t.Parallel()
	a := newSigner(t, "a")
	s := &Set{URL: newKeyServer(t, keySet(t, a)).ts.URL}
	token := a.sign(t, time.Now())
	for _, want := range []Expect{{}, {Issuer: testIssuer}, {Audience: testAudience}} {
		if got := verdict(t, s, token, want); !strings.Contains(got, "no issuer or audience") {
			t.Errorf("%+v: %q, want the check refused", want, got)
		}
	}
}

// With no key held and none to be fetched the check cannot be made, which is
// no refusal of the token, and LastError says why.
func TestCheckWithNoKeys(t *testing.T) {
	t.Parallel()
	a := newSigner(t, "a")
	srv := newKeyServer(t, "")
	srv.serve("", http.StatusInternalServerError)
	s := &Set{URL: srv.ts.URL}
	_, err := s.Check(context.Background(), a.sign(t, time.Now()), Expect{Issuer: testIssuer, Audience: testAudience})
	if !errors.Is(err, ErrNoKeys) {
		t.Fatalf("Check = %v, want ErrNoKeys", err)
	}
	if last := s.LastError(); last == nil || !strings.Contains(last.Error(), "http 500") {
		t.Errorf("LastError = %v, want http 500", last)
	}
	// A set that fetches on first use tries again within a minute, not at
	// the hourly refresh: a caller that never loaded is not left an hour
	// without keys by one failed fetch.
	want := Expect{Issuer: testIssuer, Audience: testAudience}
	srv.serve(keySet(t, a), 0)
	if got := verdict(t, s, a.sign(t, time.Now()), want); got != ErrNoKeys.Error() || srv.fetches.Load() != 1 {
		t.Errorf("within the minute: %q after %d fetches, want ErrNoKeys after 1", got, srv.fetches.Load())
	}
	age(s, 2*time.Minute)
	if got := verdict(t, s, a.sign(t, time.Now()), want); got != "" || srv.fetches.Load() != 2 {
		t.Errorf("after the minute: %q after %d fetches, want taken after 2", got, srv.fetches.Load())
	}

	// Hooks load the shared set before checking. A failed Load counts as
	// the first attempt too, so Check does not fetch again before the minute.
	srv.serve("", http.StatusInternalServerError)
	loaded := &Set{URL: srv.ts.URL}
	if err := loaded.Load(context.Background()); err == nil {
		t.Fatal("Load succeeded with the key server down")
	}
	srv.serve(keySet(t, a), 0)
	if got := verdict(t, loaded, a.sign(t, time.Now()), want); got != ErrNoKeys.Error() || srv.fetches.Load() != 3 {
		t.Errorf("after a failed Load: %q after %d fetches, want ErrNoKeys without an immediate retry", got, srv.fetches.Load())
	}
	age(loaded, 2*time.Minute)
	if got := verdict(t, loaded, a.sign(t, time.Now()), want); got != "" || srv.fetches.Load() != 4 {
		t.Errorf("after the Load cooldown: %q after %d fetches, want taken after 4", got, srv.fetches.Load())
	}
}

// An hour's keys are replaced on a check; when the fetch fails the old ones
// keep serving, the caller is told, and the next hour fetches again.
func TestHourlyRefresh(t *testing.T) {
	t.Parallel()
	a, b := newSigner(t, "a"), newSigner(t, "b")
	srv := newKeyServer(t, keySet(t, a))
	var told atomic.Int64
	s := &Set{URL: srv.ts.URL, RefreshFailed: func(error) { told.Add(1) }}
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old, rotated := a.sign(t, now), b.sign(t, now)
	want := Expect{Issuer: testIssuer, Audience: testAudience, Leeway: time.Minute}
	check := func(what, token, wantVerdict string, fetches int64) {
		t.Helper()
		if got := verdict(t, s, token, want); got != wantVerdict {
			t.Errorf("%s: %q, want %q", what, got, wantVerdict)
		}
		if n := srv.fetches.Load(); n != fetches {
			t.Errorf("%s: fetched %d times, want %d", what, n, fetches)
		}
	}

	srv.serve(keySet(t, b), 0)
	age(s, 2*time.Hour)
	check("the rotated key, after the hour", rotated, "", 2)
	// The old key is gone with the old set: rotation by replacement.
	check("the retired key", old, "signed with an unknown key", 2)

	srv.serve("", http.StatusInternalServerError)
	age(s, 2*time.Hour)
	check("a failed refresh serves from the cache", rotated, "", 3)
	check("and the failed hour waits out its hour", rotated, "", 3)
	if n := told.Load(); n != 1 {
		t.Errorf("RefreshFailed was told %d times, want 1", n)
	}
}
