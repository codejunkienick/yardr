package hooks

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"yardr.dev/yardr/internal/jwtkeys"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// jwtLeeway is the clock skew a token's expiry and not-before allow, as the
// web view's gateway token has.
const jwtLeeway = time.Minute

// jwksSets share the cached keys of each declared address across deliveries.
// A set is not handed out until its initial load ends, so a concurrent check
// cannot overwrite that load with an older response. jwksTransport carries
// the fetches in tests, the default where it is nil.
type jwksCache struct {
	set   *jwtkeys.Set
	ready chan struct{}
}

var (
	jwksMu        sync.Mutex
	jwksSets      = map[string]*jwksCache{}
	jwksTransport http.RoundTripper
)

func jwksSet(ctx context.Context, url string) *jwtkeys.Set {
	jwksMu.Lock()
	cached := jwksSets[url]
	fresh := cached == nil
	if fresh {
		cached = &jwksCache{
			set:   &jwtkeys.Set{URL: url, UserAgent: "yardr-hooks", Transport: jwksTransport},
			ready: make(chan struct{}),
		}
		jwksSets[url] = cached
	}
	jwksMu.Unlock()
	if fresh {
		// The load is every waiter's, not the first sender's: one who
		// hangs up does not abort it (the fetch's timeout bounds it), or
		// the set would hold no keys and answer 503 through the cooldown.
		_ = cached.set.Load(context.WithoutCancel(ctx))
		close(cached.ready)
	} else {
		<-cached.ready
	}
	return cached.set
}

// detailed is a refusal whose words the hook's record keeps beside the
// receiver's word for it (Receiver.refuse): which claim failed and the
// audience the token named, so that a mistyped endpoint address is found
// in one look. The words are cut and made printable, since a sender chose
// the audience of a token that failed before its signature was checked.
type detailed struct {
	error
	detail string
}

func (e detailed) Unwrap() error { return e.error }

// maxDetail cuts a refusal's words, the token's audience among them.
const maxDetail = 300

// tokenRefused is a refusal of the token, naming why and the audience it
// named, "none" where it named none.
func tokenRefused(aud, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	msg += " (the token's audience: " + aud + ")"
	msg = printable(msg, maxDetail)
	return detailed{unauthorized("%s", msg), msg}
}

// unavailableBecause is a check that could not be made, said in the hook's
// record as a refusal of the token is.
func unavailableBecause(format string, args ...any) error {
	msg := printable(fmt.Sprintf(format, args...), maxDetail)
	return detailed{fmt.Errorf("%w: %s", ErrUnavailable, msg), msg}
}

// claimOf names the claim behind a refusal of jwtkeys.Check, whose text is
// the reason in a few words; a refusal that is the token's whole (its
// signature, its form, its key) names none.
var claimOf = map[string]string{
	"expired":              "exp",
	"it never expires":     "exp",
	"not yet valid":        "nbf",
	"another issuer's":     "iss",
	"for another audience": "aud",
}

// verifyJWT checks a delivery of scheme jwt, in the order design yardr-p32z
// gives: a token in the header, past the prefix, of three parts; one of the
// declared issuers; the signature by a key the JWKS address publishes, the
// audience, and expiry and not-before with a minute of leeway, judged when
// the edge received a delivery it kept; then each declared claim. A token
// is read before anything of it is trusted only to pick the issuer from
// the declared list and to show its audience on a refusal. No keys and no
// public address are a check that cannot be made, ErrUnavailable, so the
// sender retries; everything else is ErrUnauthorized.
func (d Declared) verifyJWT(r *http.Request, secret []byte, now time.Time) error {
	j := d.D.Hook.Verify.JWT
	if j == nil {
		// The reader always sets it with the scheme, so only a
		// declaration built by hand lacks it; it verifies nothing.
		return unauthorized("the hook's verify names no token to check")
	}
	if d.HookURL == "" {
		return unavailableBecause("%s is not set, so the JWT hook has no public address (yardr settings set %s https://<host>/hooks)", store.HookPublicURLSetting, store.HookPublicURLSetting)
	}
	header := strings.TrimSpace(r.Header.Get(j.Token.Header))
	if len(header) < len(j.Token.Prefix) || !strings.EqualFold(header[:len(j.Token.Prefix)], j.Token.Prefix) {
		return unauthorized("missing or malformed %s", j.Token.Header)
	}
	token := header[len(j.Token.Prefix):]
	named, ok := peekClaims(token)
	if !ok {
		return unauthorized("missing or malformed %s", j.Token.Header)
	}
	audValue, hasAudience := named["aud"]
	aud := audienceOf(audValue, hasAudience)
	iss, _ := named["iss"].(string)
	if !slices.Contains(j.Issuer, iss) {
		return tokenRefused(aud, "claim iss: another issuer's")
	}
	at := now
	if received, ok := edgeReceived(r.Context()); ok {
		at = received
	}
	fill := func(s string) string { return source.FillHookJWT(s, d.HookURL, string(secret)) }
	set := jwksSet(r.Context(), j.JWKS)
	claims, err := set.Check(r.Context(), token, jwtkeys.Expect{Issuer: iss, Audience: fill(j.Audience), Leeway: jwtLeeway, Now: func() time.Time { return at }})
	switch {
	case errors.Is(err, jwtkeys.ErrNoKeys):
		return unavailableBecause("no keys to check the token against from %s: %v", j.JWKS, set.LastError())
	case err != nil && claimOf[err.Error()] != "":
		return tokenRefused(aud, "claim %s: %v", claimOf[err.Error()], err)
	case err != nil:
		return tokenRefused(aud, "the token: %v", err)
	}
	for _, c := range j.Claims {
		var held bool
		switch want := c.Value.(type) {
		case bool:
			got, ok := claims[c.Name].(bool)
			held = ok && got == want
		case string:
			got, ok := claims[c.Name].(string)
			held = ok && got == fill(want)
		}
		if !held {
			return tokenRefused(aud, "claim %s: not what the hook takes", c.Name)
		}
	}
	return nil
}

// peekClaims is the claims a token of three parts names, unverified.
func peekClaims(token string) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil || claims == nil {
		return nil, false
	}
	return claims, true
}

// audienceOf is the audience a token names, as text: one, or several
// between commas, and what it said where the claim is not text.
func audienceOf(v any, present bool) string {
	if !present {
		return "none"
	}
	switch a := v.(type) {
	case string:
		if a == "" {
			return `""`
		}
		return a
	case []any:
		if len(a) == 0 {
			return "[]"
		}
		var each []string
		for _, x := range a {
			if s, ok := x.(string); ok {
				each = append(each, s)
			}
		}
		if len(each) == len(a) {
			return strings.Join(each, ", ")
		}
	}
	raw, err := json.Marshal(v)
	if err == nil {
		return string(raw)
	}
	return fmt.Sprintf("%T", v)
}

// strips are the dot paths of the body's fields taken out before a verified
// body is kept, hashed or handed to normalize: the secret's with scheme
// secret, and the declared ones with scheme jwt.
func (d Declared) strips() []string {
	v := d.D.Hook.Verify
	switch {
	case v.Scheme == source.HookSecret && v.Signature.Body != "":
		return []string{v.Signature.Body}
	case v.JWT != nil:
		return v.JWT.Strip
	}
	return nil
}

// withheld is the header the scheme reads its proof from, which reaches no
// command: the secret's with scheme secret, the token's with scheme jwt.
func (d Declared) withheld() string {
	v := d.D.Hook.Verify
	switch {
	case v.Scheme == source.HookSecret:
		return v.Signature.Header
	case v.JWT != nil:
		return v.JWT.Token.Header
	}
	return ""
}
