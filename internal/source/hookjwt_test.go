package source

import (
	"reflect"
	"strings"
	"testing"
)

// jwtLines are the keys of a good verify block of scheme jwt, by key.
var jwtLines = []struct{ key, line string }{
	{"scheme", "    scheme: jwt\n"},
	{"token", "    token: { header: Authorization, prefix: \"Bearer \" }\n"},
	{"jwks", "    jwks: https://www.googleapis.com/oauth2/v3/certs\n"},
	{"issuer", "    issuer: [https://accounts.google.com, accounts.google.com]\n"},
	{"audience", "    audience: \"{hook_url}\"\n"},
	{"claims", "    claims: { email: \"{secret}\", email_verified: true }\n"},
	{"strip", "    strip: [authorizationEventObject.systemIdToken]\n"},
	{"delivery", "    delivery: { body: chat.messagePayload.message.name }\n"},
}

// jwtVerify is a verify block of scheme jwt with the key named replaced by
// with ("" with no with leaves it out); a key no line names adds with.
func jwtVerify(key string, with ...string) string {
	var b strings.Builder
	b.WriteString("  verify:\n")
	for _, l := range jwtLines {
		if l.key == key {
			b.WriteString(strings.Join(with, ""))
			continue
		}
		b.WriteString(l.line)
	}
	if key == "" {
		b.WriteString(strings.Join(with, ""))
	}
	return b.String()
}

// A verify block of scheme jwt reads into what the receiver checks: the
// token's header and prefix, the keys' address, the issuers, the audience
// and the claims as written, in the file's order, and the fields to strip.
func TestParseHookJWT(t *testing.T) {
	d, err := Parse("q.yaml", []byte("name: q\nhook:\n"+jwtVerify("")+"  bodies: unique\n  normalize: [normalize]\n"))
	if err != nil {
		t.Fatal(err)
	}
	v := d.Hook.Verify
	want := &HookJWTVerify{
		Token:    HookTokenAt{Header: "Authorization", Prefix: "Bearer "},
		JWKS:     "https://www.googleapis.com/oauth2/v3/certs",
		Issuer:   []string{"https://accounts.google.com", "accounts.google.com"},
		Audience: "{hook_url}",
		Claims:   []HookClaim{{"email", "{secret}"}, {"email_verified", true}},
		Strip:    []string{"authorizationEventObject.systemIdToken"},
	}
	if v.Scheme != HookJWT || !reflect.DeepEqual(v.JWT, want) || v.Delivery.Body != "chat.messagePayload.message.name" {
		t.Fatalf("verify = %+v, jwt = %+v", v, v.JWT)
	}
	if !v.JWT.Names(HookURLPlaceholder) || !v.JWT.Names(HookSecretPlaceholder) || v.JWT.Names("{other}") {
		t.Errorf("Names misreads %+v", v.JWT)
	}
	// Filled in one pass: a value filled in is not read again.
	if got := FillHookJWT("{hook_url}|{secret}", "{secret}", "s"); got != "{secret}|s" {
		t.Errorf("FillHookJWT = %q", got)
	}
}
