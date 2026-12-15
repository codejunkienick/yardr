package hooks

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

type jwksRoundTripFunc func(*http.Request) (*http.Response, error)

func (f jwksRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJWKSSetLoadsBeforeReturning(t *testing.T) {
	var calls atomic.Int64
	jwksMu.Lock()
	old := jwksTransport
	jwksTransport = jwksRoundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("unexpected fetch")
	})
	jwksMu.Unlock()
	t.Cleanup(func() {
		jwksMu.Lock()
		jwksTransport = old
		jwksMu.Unlock()
	})

	set := jwksSet(context.Background(), "https://keys.example.net/certs")
	if set == nil || calls.Load() != 1 {
		t.Fatalf("jwksSet returned before its initial fetch: set %v, calls %d", set, calls.Load())
	}
}

// A sender who hangs up while its delivery fetches a hook's keys must not
// abort that fetch: the set would then hold no keys and refuse every other
// sender with 503 for the cooldown that follows a failed fetch.
func TestJWKSSetLoadOutlivesTheFirstCaller(t *testing.T) {
	jwksMu.Lock()
	old := jwksTransport
	jwksTransport = jwksRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("fetched")
	})
	jwksMu.Unlock()
	t.Cleanup(func() {
		jwksMu.Lock()
		jwksTransport = old
		jwksMu.Unlock()
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	set := jwksSet(ctx, "https://keys.example.net/hangup")
	if err := set.LastError(); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("the initial fetch ran under the caller's context: %v", err)
	}
}
