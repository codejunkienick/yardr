package jwtkeys

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The JWKS redirect rule lets plain http through to the loopback, for
// tests, and to the hosts the Set names, as the web view names the hosted
// router; any other http target is refused, and an https fetch is never
// downgraded, to a named host either.
func TestCheckRedirect(t *testing.T) {
	t.Parallel()
	set := &Set{PlainHosts: []string{"router"}}
	for _, c := range []struct {
		name string
		to   string
		via  string
		want string // "" allows
	}{
		{"https target", "https://keys.example.net/jwks", "http://127.0.0.1/certs", ""},
		{"loopback target", "http://127.0.0.1:9/jwks", "http://127.0.0.1/certs", ""},
		{"localhost target", "http://localhost:9/jwks", "http://127.0.0.1/certs", ""},
		{"router target", "http://router:8080/jwks.json", "http://router:8080/certs", ""},
		{"router target in another case", "http://Router:8080/jwks.json", "http://router:8080/certs", ""},
		{"another single-label host", "http://gateway/jwks.json", "http://127.0.0.1/certs", "non-loopback"},
		{"a public host", "http://keys.example.net/jwks", "http://127.0.0.1/certs", "non-loopback"},
		{"a subdomain of the router", "http://router.example.net/jwks", "http://127.0.0.1/certs", "non-loopback"},
		{"a downgrade to the loopback", "http://127.0.0.1:9/jwks", "https://keys.example.net/certs", "HTTPS-to-HTTP"},
		{"a downgrade to the router", "http://router:8080/jwks.json", "https://keys.example.net/certs", "HTTPS-to-HTTP"},
	} {
		to, err := url.Parse(c.to)
		if err != nil {
			t.Fatal(err)
		}
		via, err := url.Parse(c.via)
		if err != nil {
			t.Fatal(err)
		}
		err = set.checkRedirect(&http.Request{URL: to}, []*http.Request{{URL: via}})
		if c.want == "" && err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
		} else if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: = %v, want a refusal naming %q", c.name, err, c.want)
		}
	}
	router := &http.Request{URL: &url.URL{Scheme: "http", Host: "router:8080"}}
	if err := (&Set{}).checkRedirect(router, []*http.Request{router}); err == nil {
		t.Error("a Set that names no plain host followed a redirect to one")
	}
}
