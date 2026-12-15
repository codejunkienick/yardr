package source

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// HookJWT is a scheme of hook.verify: a header carries a token the source's
// signer signed, checked against the keys it publishes as a JWKS, and the
// claims the declaration names.
const HookJWT = "jwt"

// The placeholders a value of scheme jwt may name: the hook's public
// address (hook_public_url, a slash, the hook's name) and the hook's secret
// file, which holds the one value a hook keeps of its own.
const (
	HookURLPlaceholder    = "{hook_url}"
	HookSecretPlaceholder = "{secret}"
)

// hookJWTKeys are the keys of hook.verify that scheme jwt alone reads.
var hookJWTKeys = []string{"token", "jwks", "issuer", "audience", "claims", "strip"}

// HookJWTVerify is what scheme jwt checks a delivery by. Nothing in it is a
// secret: the keys are public, and the value the hook's secret file holds
// for {secret} (an address) is the one thing a hook keeps per hook.
type HookJWTVerify struct {
	// Token is where the token arrives: a header, past a prefix.
	Token HookTokenAt `json:"token"`
	// JWKS is the HTTPS address of the signer's public keys.
	JWKS string `json:"jwks"`
	// Issuer is the issuers a token may name, any one of them.
	Issuer []string `json:"issuer"`
	// Audience is the audience the token must name; it may name
	// {hook_url} and {secret}.
	Audience string `json:"audience"`
	// Claims are the token's other claims the declaration requires, in
	// the file's order: each equals its text, filled in as Audience is,
	// or its boolean.
	Claims []HookClaim `json:"claims,omitempty"`
	// Strip are the dot paths of the body's fields taken out before the
	// body is kept, hashed or handed to normalize: a body that repeats the
	// token would otherwise keep it, and hash differently on each retry.
	Strip []string `json:"strip,omitempty"`
}

// HookTokenAt is where a token arrives: the header, past Prefix ("Bearer "),
// which is matched without regard to case, as an HTTP scheme is.
type HookTokenAt struct {
	Header string `json:"header"`
	Prefix string `json:"prefix,omitempty"`
}

// HookClaim is one claim a token must carry: Value is a string, which may
// name the placeholders, or a bool.
type HookClaim struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

// FillHookJWT is s with {hook_url} and {secret} filled in, in one pass, so
// that a value filled in is not read for placeholders in its turn.
func FillHookJWT(s, hookURL, secret string) string {
	return strings.NewReplacer(HookURLPlaceholder, hookURL, HookSecretPlaceholder, secret).Replace(s)
}

// Names reports whether any value of the check names the placeholder p.
func (j *HookJWTVerify) Names(p string) bool {
	if j == nil {
		return false
	}
	if strings.Contains(j.Audience, p) {
		return true
	}
	for _, c := range j.Claims {
		if s, ok := c.Value.(string); ok && strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// hookJWT reads scheme jwt's keys of hook.verify. other are the keys of
// the other schemes the file gave (signed, signature, algorithm, key,
// timestamp), each refused: a token carries its own signature, algorithm
// and times, and the hook's secret is no key here.
func (r *reader) hookJWT(e entry, keys []entry, other []*entry) *HookJWTVerify {
	j := &HookJWTVerify{}
	for _, f := range other {
		if f != nil {
			r.errf(f.v, f.path, "is not for scheme %s: the token carries its own signature, algorithm and times (token, jwks, issuer, audience, claims)", HookJWT)
		}
	}
	seen := map[string]bool{}
	for _, f := range keys {
		seen[f.key] = true
		switch f.key {
		case "token":
			j.Token = r.hookTokenAt(f)
		case "jwks":
			if s, ok := r.str(f.v, f.path); ok {
				u, err := url.Parse(s)
				switch {
				case err != nil || u.Scheme != "https" || u.Host == "":
					r.errf(f.v, f.path, "the keys are fetched over HTTPS (https://www.googleapis.com/oauth2/v3/certs)")
				case u.User != nil:
					// A URL's user information would send Basic auth on the fetch
					// and expose it wherever the address is shown.
					r.errf(f.v, f.path, "the keys address cannot carry credentials")
				default:
					j.JWKS = s
				}
			}
		case "issuer":
			j.Issuer = r.strs(f.v, f.path)
			if f.v.Kind == yaml.SequenceNode && len(f.v.Content) == 0 {
				r.errf(f.v, f.path, "an empty list: name the issuers a token may name (https://accounts.google.com)")
			}
			for _, s := range j.Issuer {
				if s == "" {
					r.errf(f.v, f.path, "an empty issuer: name the issuers a token may name")
				}
			}
		case "audience":
			if s, ok := r.str(f.v, f.path); ok && r.jwtValue(f, s) {
				j.Audience = s
			}
		case "claims":
			for _, c := range r.entries(f.v, f.path) {
				switch {
				case c.v.Kind == yaml.ScalarNode && c.v.Tag == "!!bool":
					if b, ok := r.boolean(c.v, c.path); ok {
						j.Claims = append(j.Claims, HookClaim{c.key, b})
					}
				case c.v.Kind == yaml.ScalarNode && c.v.Tag == "!!str":
					if s, ok := r.str(c.v, c.path); ok && r.jwtValue(c, s) {
						j.Claims = append(j.Claims, HookClaim{c.key, s})
					}
				default:
					r.errf(c.v, c.path, "want text or true or false, got %s", describe(c.v))
				}
			}
		case "strip":
			for _, s := range r.strs(f.v, f.path) {
				if !hookPath(s) {
					r.errf(f.v, f.path, "%q: a dot path into the body (authorizationEventObject.systemIdToken)", s)
					continue
				}
				j.Strip = append(j.Strip, s)
			}
		}
	}
	for _, need := range []struct{ key, what string }{
		{"token", "the header the token arrives in ({ header: Authorization, prefix: \"Bearer \" })"},
		{"jwks", "the HTTPS address of the signer's keys"},
		{"issuer", "the issuers a token may name"},
		{"audience", "the audience a token must name ({hook_url})"},
	} {
		if !seen[need.key] {
			r.errf(e.v, join(e.path, need.key), "missing: %s", need.what)
		}
	}
	return j
}

// jwtDelivery refuses a delivery id read from where the token is: the
// token's header or a field strip takes out. The id is kept on the
// delivery, in its dedupe keys and in the receiver's log, so naming one of
// those would keep the bearer token itself, as scheme secret refuses for
// its secret.
func (r *reader) jwtDelivery(e entry, v HookVerify) {
	if v.JWT.Token.Header != "" && strings.EqualFold(v.JWT.Token.Header, v.Delivery.Header) {
		r.errf(e.v, join(e.path, "header"), "the header %s holding the token cannot also name the delivery id", v.JWT.Token.Header)
	}
	if v.Delivery.Body == "" {
		return
	}
	for _, p := range v.JWT.Strip {
		if v.Delivery.Body == p || strings.HasPrefix(v.Delivery.Body, p+".") {
			r.errf(e.v, join(e.path, "body"), "the body field %q is stripped, so it cannot also name the delivery id", v.Delivery.Body)
		}
	}
}

// hookTokenAt reads where a token arrives: the header, past the prefix.
func (r *reader) hookTokenAt(e entry) HookTokenAt {
	t := HookTokenAt{}
	var header bool
	for _, f := range r.entries(e.v, e.path, "header", "prefix") {
		switch f.key {
		case "header":
			header = true
			if name, ok := r.str(f.v, f.path); ok && !headerName.MatchString(name) {
				r.errf(f.v, f.path, "%q is no name of a header: this is the header the token arrives in (Authorization)", name)
			} else if ok {
				t.Header = name
			}
		case "prefix":
			if f.v.Kind == yaml.ScalarNode && f.v.Tag == "!!str" {
				// An explicit "" is no prefix, as leaving it out is.
				t.Prefix = f.v.Value
			} else {
				r.errf(f.v, f.path, "want a string, got %s", describe(f.v))
			}
		}
	}
	if e.v.Kind == yaml.MappingNode && !header {
		r.errf(e.v, join(e.path, "header"), "missing: the header the token arrives in (Authorization)")
	}
	return t
}

// jwtPlaceholder is a placeholder in a value of scheme jwt.
var jwtPlaceholder = regexp.MustCompile(`\{[^{}]*\}`)

// jwtValue reports whether s, a value the token's claim is compared with,
// names no placeholder but {hook_url} and {secret}, and no brace outside
// one. One mistake is one line, as elsewhere.
func (r *reader) jwtValue(e entry, s string) bool {
	for _, m := range jwtPlaceholder.FindAllString(s, -1) {
		if m != HookURLPlaceholder && m != HookSecretPlaceholder {
			r.errf(e.v, e.path, "%q: unknown placeholder %s: a value names %s and %s alone", s, m, HookURLPlaceholder, HookSecretPlaceholder)
			return false
		}
	}
	if strings.ContainsAny(jwtPlaceholder.ReplaceAllString(s, ""), "{}") {
		r.errf(e.v, e.path, "%q: a brace that is no placeholder: a value names %s and %s alone", s, HookURLPlaceholder, HookSecretPlaceholder)
		return false
	}
	return true
}

// Says is what scheme jwt checks, in words, for the hook card and `yardr
// hook list` alike: every value of the declaration is quoted, as the file's
// other values are, so the sentence holds no control character whatever
// the author wrote.
func (j *HookJWTVerify) Says() string {
	prefix := "with no prefix"
	if j.Token.Prefix != "" {
		prefix = fmt.Sprintf("past the prefix %q", j.Token.Prefix)
	}
	issuers := make([]string, len(j.Issuer))
	for i, s := range j.Issuer {
		issuers[i] = strconv.Quote(s)
	}
	line := fmt.Sprintf("a token in the header %s %s, signed RS256 or ES256 by a key published at %q (scheme %s), naming the issuer %s and the audience %q, within a minute of its times",
		j.Token.Header, prefix, j.JWKS, HookJWT, strings.Join(issuers, " or "), j.Audience)
	var claims []string
	for _, c := range j.Claims {
		if s, ok := c.Value.(string); ok {
			claims = append(claims, fmt.Sprintf("%q %q", c.Name, s))
		} else {
			claims = append(claims, fmt.Sprintf("%q %v", c.Name, c.Value))
		}
	}
	if len(claims) > 0 {
		line += ", and the claims " + strings.Join(claims, ", ")
	}
	var filled []string
	if j.Names(HookURLPlaceholder) {
		filled = append(filled, HookURLPlaceholder+" is the hook's public address (hook_public_url, a slash, its name)")
	}
	if j.Names(HookSecretPlaceholder) {
		filled = append(filled, HookSecretPlaceholder+" is what its secret file holds")
	}
	if len(filled) > 0 {
		line += ", where " + strings.Join(filled, " and ")
	}
	if len(j.Strip) > 0 {
		paths := make([]string, len(j.Strip))
		for i, p := range j.Strip {
			paths[i] = strconv.Quote(p)
		}
		line += "; the body's fields " + strings.Join(paths, ", ") + " are taken out before it is kept or handed on"
	}
	return line
}
