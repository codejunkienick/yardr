package web

import (
	"context"
	"net/http"

	"yardr.dev/yardr/internal/limits"
)

// Limits is /limits: what `yardr limits` answers with no kind named, one
// entry per provider in use, one per source that answers for itself, and
// `unmapped` naming the kinds in use that resolve to nothing, beside the
// yard's head from before the read, as the lists have it. It has a page
// under the Config entry, as the lists do. The model and its reading are
// internal/limits's, shared with the Limits call of the socket.
type Limits limits.Snapshot

// Line is the stage head's line under the title: how many providers the yard
// burns, and the sources that answer for themselves where there are any.
func (l Limits) Line() string {
	line := countWords(len(l.Limits), "provider", "providers")
	if len(l.Sources) > 0 {
		line += " and " + countWords(len(l.Sources), "source", "sources")
	}
	return line
}

// ProviderLimits is what one ask came to, for one provider: what `yardr
// limits --json` prints per provider, field for field.
type ProviderLimits = limits.ProviderLimits

// SourceLimits is what one ask came to, for a source that answers for
// itself: what `yardr limits --json` prints per source under sources.
type SourceLimits = limits.SourceLimits

// limitsCount is how many entries /limits draws (limits.Count). It asks none
// of the sources, so a page that says only the number, Settings' list, runs
// no command: handleLimits is what asks.
func (s *Server) limitsCount(ctx context.Context) (int, error) {
	return limits.Count(ctx, s.st, s.home)
}

// limitsCaller is a store that answers the Limits call itself: the
// daemon's client (rpc.Client), whose one reader the socket and the
// listener share.
type limitsCaller interface {
	Limits(ctx context.Context, kind, group string) (*limits.Snapshot, error)
}

// handleLimits answers /limits: what `yardr limits` answers with no kind
// named, beside the head from before the read, as a page under the Config
// entry and as the same JSON field for field. A GET may run the
// operator's command: at most one run per provider and per source a minute,
// however often the route is read; reads in between share the last answer,
// and concurrent reads the one run on its way (limits.Reader). Over the
// daemon's client that reader is the daemon's, shared with the Limits call
// on the socket and the listener; over a store it is the server's own. The
// page reads through this handler, so its re-read costs no extra run. A
// provider that fails nulls its entry without failing the route; a
// provider no source answers for is not asked, and is not known with why.
// The answer is one shape, the command's, on loopback and with --unsafe
// alike.
func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	var out *limits.Snapshot
	var err error
	if lc, ok := s.st.(limitsCaller); ok {
		out, err = lc.Limits(r.Context(), "", "")
	} else {
		out, err = s.limits.Read(r.Context(), s.st, s.home, "", "")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respond(w, r, Page{Template: "limits", Kind: "table", Title: "Limits", Data: Limits(*out), head: out.Head, stream: "seq", live: liveStage})
}
