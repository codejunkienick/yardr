package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A pairing card that names no --url is given the address a device reaches
// the yard at. A hosted yard whose link to the edge is up gives the edge's
// whatever its own listener is, since that may be on loopback, which a
// device on another machine calls as itself; every other yard gives its
// listener's own address, or the edge's where it listens nowhere and its
// link is up. A yard with neither is refused, naming --url.
func TestPairAddressFor(t *testing.T) {
	const edgeURL = "https://edge.example.net"
	for _, c := range []struct {
		name     string
		hosted   bool
		listener string // where the listener is, "" where the yard listens nowhere
		linkUp   bool
		want     string // the address given, "" where the card is refused
	}{
		{"hosted, loopback listener, link up", true, "127.0.0.1:8790", true, edgeURL},
		{"hosted, loopback listener, link down", true, "127.0.0.1:8790", false, "http://127.0.0.1:8790"},
		{"not hosted, loopback listener, link up", false, "127.0.0.1:8790", true, "http://127.0.0.1:8790"},
		{"not hosted, no listener, link up", false, "", true, edgeURL},
		{"hosted, no listener, link down", true, "", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			cfg := home(t)
			api, st := storetest.NewOwnedIn(t, cfg.Home)
			_, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			edge := store.Edge{URL: edgeURL, Key: store.Public(key), Handle: "ada", Name: "home"}
			if err := api.SetSetting(ctx, store.EdgeSetting, edge.String(), "jo"); err != nil {
				t.Fatal(err)
			}
			if c.hosted {
				if err := api.SetSetting(ctx, store.HostedSetting, "true", "jo"); err != nil {
					t.Fatal(err)
				}
			}
			// What the server says of its listener and its link is read only while
			// the pidfile names the process that wrote it.
			if err := os.WriteFile(cfg.PIDFile(), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.listener != "" {
				if err := hooks.WriteListener(cfg, hooks.Listener{Addr: c.listener, From: hooks.FromSetting}); err != nil {
					t.Fatal(err)
				}
			}
			link := edgelink.State{URL: edgeURL, Handle: "ada", Up: c.linkUp, Since: time.Now()}
			if !c.linkUp {
				link.Reason = edgelink.DownUnreached
			}
			if err := edgelink.WriteState(cfg, link); err != nil {
				t.Fatal(err)
			}

			got, err := pairAddressFor(cfg, st)()
			if c.want == "" {
				if err == nil || got != "" || !strings.Contains(err.Error(), "--url") {
					t.Errorf("pairAddressFor = %q, %v, want a refusal naming --url", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("pairAddressFor = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}
