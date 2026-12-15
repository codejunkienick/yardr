package preview

import (
	"context"
	"net/http"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A kept page (store.PreviewKindPage) is a preview that runs nothing, as a
// watch is: the edge gives it a host of its own, and the supervisor answers
// there with the page's versions. Its row is the store's, made when the page
// is published and gone with it, so nothing here starts, ends or reaps it.

// PageServer answers a request on a kept page's row: page is the page's bead,
// and rest the path past the app. The server builds it from internal/web
// (KeptPageHandler), where the policies a page runs under are.
type PageServer func(w http.ResponseWriter, r *http.Request, page, rest string)

// WithPages gives the supervisor, before it runs, what answers its kept pages'
// rows, and returns it.
func (s *Supervisor) WithPages(pages PageServer) *Supervisor {
	s.pages = pages
	return s
}

// keepPageRows gives the pages published before a page had one their rows, on
// the supervisor's first pass; the report that pass wakes then asks the edge
// for each one's host.
func (s *Supervisor) keepPageRows(ctx context.Context) {
	if err := s.Store.KeepPageRows(ctx); err != nil {
		s.Log.Warn("preview: the kept pages' rows are not made", "err", err)
	}
}

// servePreviewPage is servePreview for a kept page: the request is counted in
// flight and is the row's latest, as a watch's is, and the answer is the
// server's page handler's.
func (s *Supervisor) servePreviewPage(w http.ResponseWriter, r *http.Request, p *store.Preview, rest string) {
	leave, ok := s.admit(w, r, p.App)
	if !ok {
		return
	}
	defer leave()
	now := time.Now()
	_, _ = s.Store.UpdatePreview(r.Context(), p.App, store.PreviewUpdate{LastRequest: &now})
	if s.pages == nil {
		http.NotFound(w, r)
		return
	}
	s.pages(w, r, p.Bead, rest)
}
