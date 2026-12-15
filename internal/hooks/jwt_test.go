package hooks_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// The stand-in signer's words: Google's issuer, the add-on service account
// a hook keeps in its secret file, and the hook's public address.
const (
	jwtIssuer  = "https://accounts.google.com"
	jwtEmail   = "service-1@gcp-sa-gsuiteaddons.iam.gserviceaccount.com"
	jwtHooks   = "https://yard.example.net/hooks"
	jwtHookURL = jwtHooks + "/chat"
)

// jwtKey is an RSA key of the stand-in signer and the id its key set
// publishes it under.
type jwtKey struct {
	kid string
	key *rsa.PrivateKey
}

// jwtKeys are made once for the package: an RSA key takes a while to make.
var jwtKeys = sync.OnceValue(func() [2]jwtKey {
	var keys [2]jwtKey
	for i, kid := range []string{"a", "b"} {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		keys[i] = jwtKey{kid, k}
	}
	return keys
})

// sign is a token the key signed, as Google signs one for an add-on app:
// valid from a minute before at to an hour after it, for the hook's
// address, the add-on account's email verified. set changes the claims.
func (k jwtKey) sign(t *testing.T, at time.Time, set ...func(jwt.MapClaims)) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": jwtIssuer, "aud": jwtHookURL, "email": jwtEmail, "email_verified": true,
		"iat": at.Add(-time.Minute).Unix(), "exp": at.Add(time.Hour).Unix(),
	}
	for _, f := range set {
		f(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = k.kid
	signed, err := tok.SignedString(k.key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// jwkOf is the key's public half as a JWK.
func jwkOf(k jwtKey) map[string]any {
	return map[string]any{
		"kty": "RSA", "kid": k.kid, "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(k.key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.key.E)).Bytes()),
	}
}

// jwtServer is the stand-in key server: HTTPS on the loopback, serving the
// keys the test names, or a failure, and counting its fetches.
type jwtServer struct {
	srv     *httptest.Server
	fetches atomic.Int64

	mu     sync.Mutex
	keys   []jwtKey
	status int
}

func newJWTServer(t *testing.T, keys ...jwtKey) *jwtServer {
	t.Helper()
	s := &jwtServer{keys: keys}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.fetches.Add(1)
		s.mu.Lock()
		keys, status := s.keys, s.status
		s.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		var set []map[string]any
		for _, k := range keys {
			set = append(set, jwkOf(k))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": set})
	}))
	t.Cleanup(s.srv.Close)
	// Every TLS stand-in httptest makes has one certificate, so any of
	// their clients trusts them all.
	hooks.SetJWKSTransport(s.srv.Client().Transport)
	return s
}

func (s *jwtServer) serve(status int, keys ...jwtKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys, s.status = keys, status
}

// jwtVerifyBlock is the design's verify block for an add-on Chat app, with
// the keys at the stand-in.
func jwtVerifyBlock(jwks string, audience ...string) string {
	aud := "{hook_url}"
	if len(audience) > 0 && audience[0] != "" {
		aud = audience[0]
	}
	return "  verify:\n    scheme: jwt\n" +
		"    token: { header: Authorization, prefix: \"Bearer \" }\n" +
		"    jwks: " + jwks + "\n" +
		"    issuer: [https://accounts.google.com, accounts.google.com]\n" +
		"    audience: \"" + aud + "\"\n" +
		"    claims: { email: \"{secret}\", email_verified: true }\n" +
		"    strip: [authorizationEventObject.systemIdToken]\n" +
		"    delivery: { body: chat.messagePayload.message.name }\n"
}

func jwtDeclaration(t *testing.T, jwks string) *source.Declaration {
	t.Helper()
	d, err := source.Parse("chat.yaml", []byte("name: chat\nhook:\n"+jwtVerifyBlock(jwks)+"  bodies: unique\n  normalize: [normalize]\n"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// chatBody is an add-on event naming message, repeating token as Chat does.
func chatBody(message, token string) []byte {
	b, _ := json.Marshal(map[string]any{
		"chat":                     map[string]any{"messagePayload": map[string]any{"message": map[string]any{"name": message, "text": "hi"}}},
		"authorizationEventObject": map[string]any{"systemIdToken": token},
	})
	return b
}

// verifyJWT is what the declared adapter says of a delivery bearing header,
// to the hook at hookURL, at now; ctx marks a delivery the edge kept.
func verifyJWT(ctx context.Context, d *source.Declaration, hookURL, header string, now time.Time) (string, error) {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/hooks/chat", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	return hooks.Declared{D: d, HookURL: hookURL}.Verify(req, chatBody("spaces/S/messages/M", "t"), []byte(jwtEmail), now)
}

// testDeclaredVerifyJWT is the JWT scheme's step in TestDeclaredVerify: a
// good token is taken and names its delivery by the message; each claim that
// fails is refused by name, with the audience the token named; a token not
// signed as the declaration says is refused before its key is read; a
// refusal of the token is 401, and a check that cannot be made is 503.
func testDeclaredVerifyJWT(t *testing.T) {
	t.Helper()
	keys := jwtKeys()
	a, b := keys[0], keys[1]
	srv := newJWTServer(t, a)
	d := jwtDeclaration(t, srv.srv.URL)
	now := time.Now()
	hs256, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": jwtIssuer, "aud": jwtHookURL, "email": jwtEmail, "email_verified": true, "exp": now.Add(time.Hour).Unix()}).SignedString(x509.MarshalPKCS1PublicKey(&a.key.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	none, err := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"iss": jwtIssuer, "aud": jwtHookURL, "email": jwtEmail, "email_verified": true, "exp": now.Add(time.Hour).Unix()}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, header, want string
		unavailable        bool
	}{
		{"a good token", "Bearer " + a.sign(t, now), "", false},
		{"the prefix in another case", "bearer " + a.sign(t, now), "", false},
		{"no header", "", "missing or malformed Authorization", false},
		{"no prefix", a.sign(t, now), "missing or malformed Authorization", false},
		{"two parts", "Bearer x.y", "missing or malformed Authorization", false},
		{"expired", "Bearer " + a.sign(t, now.Add(-2*time.Hour)), "claim exp: expired (the token's audience: " + jwtHookURL + ")", false},
		{"not yet valid", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["nbf"] = now.Add(10 * time.Minute).Unix() }), "claim nbf: not yet valid", false},
		{"another issuer", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["iss"] = "https://issuer.example.com" }), "claim iss: another issuer's", false},
		{"another audience", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["aud"] = "https://yard.example.net/hooks/other" }), "claim aud: for another audience (the token's audience: https://yard.example.net/hooks/other)", false},
		{"no audience", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { delete(c, "aud") }), "claim aud: for another audience (the token's audience: none)", false},
		{"another project's email", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["email"] = "service-2@gcp-sa-gsuiteaddons.iam.gserviceaccount.com" }), "claim email: not what the hook takes (the token's audience: " + jwtHookURL + ")", false},
		{"an unverified email", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["email_verified"] = false }), "claim email_verified: not what the hook takes", false},
		{"an email verified as text", "Bearer " + a.sign(t, now, func(c jwt.MapClaims) { c["email_verified"] = "true" }), "claim email_verified: not what the hook takes", false},
		{"alg none", "Bearer " + none, "the token: signed with none", false},
		{"HS256 with the public key as its secret", "Bearer " + hs256, "the token: signed with HS256", false},
		{"no public address", "Bearer " + a.sign(t, now), "hook_public_url is not set", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hookURL := jwtHookURL
			if tc.unavailable {
				hookURL = ""
			}
			delivery, err := verifyJWT(context.Background(), d, hookURL, tc.header, now)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tc.want == "" && delivery != "spaces/S/messages/M":
				t.Fatalf("delivery = %q, want the message's name", delivery)
			case tc.want == "":
			case err == nil || !strings.Contains(err.Error(), tc.want):
				t.Fatalf("err = %v, want %q", err, tc.want)
			case tc.unavailable != errors.Is(err, hooks.ErrUnavailable), !tc.unavailable && !errors.Is(err, hooks.ErrUnauthorized):
				t.Fatalf("err = %v: unavailable %v, want %v", err, errors.Is(err, hooks.ErrUnavailable), tc.unavailable)
			}
		})
	}
	if n := srv.fetches.Load(); n != 1 {
		t.Errorf("the keys were fetched %d times, want once and kept", n)
	}

	// A delivery the edge kept past the token's life is judged at the time
	// the edge received it.
	old := now.Add(-3 * time.Hour)
	token := "Bearer " + a.sign(t, old)
	if _, err := verifyJWT(context.Background(), d, jwtHookURL, token, now); err == nil || !strings.Contains(err.Error(), "claim exp") {
		t.Errorf("an old token judged now: %v", err)
	}
	if _, err := verifyJWT(hooks.WithEdgeReceived(context.Background(), old.Add(time.Minute)), d, jwtHookURL, token, now); err != nil {
		t.Errorf("an old token judged when the edge received it: %v", err)
	}

	// An unknown key id fetches once, then is refused; the key server
	// down with keys kept still verifies the keys it held.
	srv.serve(http.StatusInternalServerError)
	if _, err := verifyJWT(context.Background(), d, jwtHookURL, "Bearer "+b.sign(t, now), now); err == nil || !strings.Contains(err.Error(), "signed with an unknown key") {
		t.Errorf("an unknown key: %v", err)
	}
	if _, err := verifyJWT(context.Background(), d, jwtHookURL, "Bearer "+b.sign(t, now), now); err == nil || srv.fetches.Load() != 2 {
		t.Errorf("an unknown key again: %v after %d fetches, want refused after 2", err, srv.fetches.Load())
	}
	if _, err := verifyJWT(context.Background(), d, jwtHookURL, "Bearer "+a.sign(t, now), now); err != nil {
		t.Errorf("the key held, with the key server down: %v", err)
	}

	// A new key id fetches the rotated set once, which replaces the old
	// keys; the retired key is then refused.
	rotated := newJWTServer(t, a)
	rotatedDecl := jwtDeclaration(t, rotated.srv.URL)
	if _, err := verifyJWT(context.Background(), rotatedDecl, jwtHookURL, "Bearer "+a.sign(t, now), now); err != nil {
		t.Fatal(err)
	}
	rotated.serve(0, b)
	if _, err := verifyJWT(context.Background(), rotatedDecl, jwtHookURL, "Bearer "+b.sign(t, now), now); err != nil {
		t.Errorf("the rotated key: %v", err)
	}
	if _, err := verifyJWT(context.Background(), rotatedDecl, jwtHookURL, "Bearer "+a.sign(t, now), now); err == nil || !strings.Contains(err.Error(), "signed with an unknown key") {
		t.Errorf("the retired key: %v", err)
	}

	down := newJWTServer(t)
	down.serve(http.StatusInternalServerError)
	_, err = verifyJWT(context.Background(), jwtDeclaration(t, down.srv.URL), jwtHookURL, "Bearer "+a.sign(t, now), now)
	if !errors.Is(err, hooks.ErrUnavailable) || !strings.Contains(err.Error(), "no keys to check the token against") || !strings.Contains(err.Error(), "http 500") {
		t.Errorf("no keys at all: %v", err)
	}
	if n := down.fetches.Load(); n != 1 {
		t.Errorf("a failed first JWKS load fetched %d times, want one before the retry cooldown", n)
	}
}

// chatNormalize records what it was handed in the file argv[1] names.
const chatNormalize = `#!/bin/sh
cat > "$1"
printf '%s' '{"type":"message","action":"create","text":"hi"}'
`

// jwtDepot is a yard with a hook chat of a jwt source whose keys are at
// jwks, the add-on account's address in the hook's secret file, and
// hook_public_url set to jwtHooks unless public is false. stdin is where
// normalize writes what it was handed.
func jwtDepot(t *testing.T, jwks string, public bool, audience ...string) (r *depot, stdin string) {
	t.Helper()
	home := t.TempDir()
	r = newDepot(t)
	r.rc = hooks.NewReceiver(r.own, home, nil)
	r.srv.Config.Handler = r.rc.Handler()
	ctx := context.Background()
	stdin = filepath.Join(home, "stdin.json")
	text := "name: chat\nhook:\n" + jwtVerifyBlock(jwks, audience...) + "  bodies: unique\n  normalize: [normalize, " + stdin + "]\n"
	d, err := source.Parse("chat.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	declDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(declDir, "normalize"), []byte(chatNormalize), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := d.CopyCommandFiles(declDir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	if _, err := r.st.PutSource(ctx, "chat.yaml", text, "me"); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(home, "chat.secret")
	if err := os.WriteFile(secretFile, []byte(jwtEmail+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.PutHook(ctx, store.Hook{Name: "chat", Source: "chat", SecretFile: secretFile}, "me"); err != nil {
		t.Fatal(err)
	}
	if public {
		if err := r.st.SetSetting(ctx, store.HookPublicURLSetting, jwtHooks+"/", "me"); err != nil {
			t.Fatal(err)
		}
	}
	return r, stdin
}
