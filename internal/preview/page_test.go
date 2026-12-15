package preview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A page that stands without a row is given one on the first pass after a
// start, and nothing that stops an app or a watch stops it: not that start,
// not standing idle and not its age. A request for it is the page handler's.
func TestAPageRowStandsAndIsAnsweredByThePageHandler(t *testing.T) {
	y := newYard(t)
	ctx := context.Background()
	// The bead alone, with no publish, is what a page published before pages
	// had rows looks like to the pass.
	b, err := y.st.CreateBead(ctx, store.NewBead{Title: "kept", Type: store.TypePage, Stage: store.StagePage}, "ada")
	must(t, err)
	app := store.WatchApp(b.ID)
	var got []string
	y.sup.WithPages(func(w http.ResponseWriter, _ *http.Request, page, rest string) {
		got = append(got, page+" "+rest)
		w.WriteHeader(http.StatusTeapot)
	})
	srv := httptest.NewServer(y.sup.Handler())
	defer srv.Close()

	y.sup.reconcile(ctx, true)
	if row := y.state(app); row.Kind != store.PreviewKindPage || row.State != store.PreviewRunning || row.Bead != b.ID {
		t.Fatalf("the standing page's row after the first pass = %+v", row)
	}
	old := time.Now().Add(-store.PreviewAgeLimit - time.Hour)
	y.update(t, app, store.PreviewUpdate{LastRequest: &old, StartedAt: &old})
	y.sup.reconcile(ctx, false)
	if row := y.state(app); row.State != store.PreviewRunning {
		t.Fatalf("a page's row, idle and old = %s (%s), want running", row.State, row.StateDetail)
	}

	for _, path := range []string{"/", "/v/2/"} {
		if status, _, _ := fetch(t, "GET", srv.URL+"/preview/"+app+path); status != http.StatusTeapot {
			t.Fatalf("GET %s of a page's row = %d, want the page handler's answer", path, status)
		}
	}
	if status, _, _ := fetch(t, "GET", srv.URL+"/preview/"+app); status != http.StatusNotFound {
		t.Errorf("GET without the page endpoint's trailing slash = %d, want 404", status)
	}
	if want := []string{b.ID + " ", b.ID + " v/2/"}; !slices.Equal(got, want) {
		t.Fatalf("the page handler was asked %q, want %q", got, want)
	}
	if at := y.state(app).LastRequestAt; at == nil || !at.After(old) {
		t.Errorf("a request left the page's row last asked for at %v", at)
	}

	y.sup.WithPages(nil)
	if status, _, _ := fetch(t, "GET", srv.URL+"/preview/"+app+"/"); status != http.StatusNotFound {
		t.Errorf("a page's row with no handler = %d, want 404", status)
	}
}
