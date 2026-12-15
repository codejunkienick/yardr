package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/eta"
	"yardr.dev/yardr/internal/jwtkeys"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
)

// SetDescribeServer replaces the server probe GET /health reads, for tests;
// it returns what restores the real one.
func SetDescribeServer(fn func(context.Context, *config.Config) (server.Info, bool)) (restore func()) {
	prev := describeServer
	describeServer = fn
	return func() { describeServer = prev }
}

// CSRF is the value the forms of a view that acts carry, for a test that
// sends a write the way a browser does.
func (s *Server) CSRF() string { return s.csrfValue() }

// Streams is how many /events streams are open.
func (s *Server) Streams() int { return int(s.streams.Load()) }

// SetStreamWrite sets how long a stream waits on a client that takes
// nothing before it drops it.
func (s *Server) SetStreamWrite(d time.Duration) { s.streamWrite = d }

// SetStreamLimits sets how many streams are open at once: max from off
// loopback and again from loopback, perAddr from one address off loopback.
func (s *Server) SetStreamLimits(max, perAddr int) { s.streamMax, s.streamPerAddr = max, perAddr }

// StreamKey is what a stream from remote is counted under.
func StreamKey(remote string) string { return streamKey(remote) }

// SetLimitsEvery sets how long one ask of the limits source stands in the
// view's own reader, the one it reads a store through.
func (s *Server) SetLimitsEvery(d time.Duration) { s.limits.Every = d }

// Age is how the pages say a duration.
func Age(d time.Duration) string { return age(d) }

// RunnerOf is the runner that owns a session and what it runs there, as
// the sessions page shows it.
func RunnerOf(s store.Session) string { return runnerOf(s) }

// DropJWTKeys leaves the view with no keys and none to fetch, for tests of
// the answer with no usable keys.
func (s *Server) DropJWTKeys() { s.jwt.keys = &jwtkeys.Set{} }

// FreshSession verifies the request's gateway token as a request to the
// view would and asks the freshness question of what it verified: the status
// a refusal answered with (200 when the token verified), and the answer. On
// a view that acts as a user (ActAs) the request holds the view's cookie, so
// that it acts as that user and the question has to be answered without a
// gateway.
func (s *Server) FreshSession(r *http.Request, since time.Time) (status int, fresh bool) {
	w := httptest.NewRecorder()
	r, ok := s.verifyJWT(w, r)
	if !ok {
		return w.Code, false
	}
	if s.token != nil {
		r = r.WithContext(context.WithValue(r.Context(), tokenHeldKey{}, true))
	}
	return http.StatusOK, s.freshSession(r.Context(), since)
}

// Unified is old and new as the history's diff.
func Unified(old, new string) string { return unified(old, new) }

// Updated is what an update's event says it changed.
func Updated(data map[string]any) string { return updated(data) }

// ClosedToday are the beads that closed on now's date, the newest first, at
// most ten, and how many closed in all.
func ClosedToday(beads []store.Bead, now time.Time) ([]HomeClosed, int) {
	return closedToday(beads, now)
}

// LandedSince are the beads that landed in the depot in the day before
// now, the newest first.
func LandedSince(beads []store.Bead, d *HomeDepot, now time.Time) []store.Bead {
	return landedSince(beads, d, now)
}

// FlowList regroups the overview and the closed read into one flow's list:
// d is the depot's overview row, j its flow's index.
func FlowList(d *HomeDepot, j int, open []store.Bead, all []store.Bead, now time.Time, manual map[string]bool) *FlowPage {
	return flowPage(d, j, open, all, now, manual)
}

// ProviderOf is the subscription a herdr group or crew member with cfg
// burns, resolved against as without asking.
func ProviderOf(runner string, cfg map[string]any, as []limits.Answerer) string {
	return providerOf(runner, cfg, as)
}

// SetEstimates serves canned estimates, for tests that pin the surfaces.
func (s *Server) SetEstimates(fn func(ctx context.Context, st store.API, ids []string, now time.Time) (map[string]*eta.Result, error)) {
	s.estimates = fn
}

// AgeFreshPending moves every challenge waiting at the gateway back by d,
// for tests of how long one waits.
func (s *Server) AgeFreshPending(d time.Duration) {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	for st, ch := range s.freshPending {
		ch.at = ch.at.Add(-d)
		s.freshPending[st] = ch
	}
}

// ReadAsks is readAsks: a bead's notes read as the page and the history say
// their asks, for a test that needs notes no call of the store writes.
func ReadAsks(notes []store.Note, now time.Time, marks map[string]string) askNotes {
	return readAsks(store.ResolveAsks(notes, now), marks, true)
}

// Of is what the note says where a line has room for its words alone.
func (a askNotes) Of(n store.Note) string { return a.of(n) }

// Head is what the note says where one line is all there is room for.
func (a askNotes) Head(n store.Note) string { return a.head(n) }

// ElementID is the id of an element named for names of the yard, which htmx
// can find by it.
func ElementID(kind string, parts ...string) string { return elementID(kind, parts...) }

// DefaultedAsks is defaultedAsks at now, for a test of the window that moves
// the clock the asks taken by default are read against.
func DefaultedAsks(rows []store.DecidedAsk, now time.Time) []DefaultAsk {
	return defaultedAsks(rows, now)
}

// PairingQRSVG is the QR code of text as the pairing's answer draws it, for
// a test that holds the page's text to its QR code.
func PairingQRSVG(text string) string {
	svg, _ := pairingQR(text)
	return string(svg)
}
