package web_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/telemetry"
	"yardr.dev/yardr/internal/web"
)

// addressAttr is an attribute of a page that holds an address the browser
// asks for: a link, an asset, a form's action, an htmx request or the
// stream.
var addressAttr = regexp.MustCompile(`\s(href|src|action|formaction|hx-[a-z-]+|sse-connect)="([^"]*)"`)

// outsidePrefix is each address of markup that names a path of the view's
// without prefix in front of it, as "attr=value". An address of another
// origin (//host/...) is not the view's.
func outsidePrefix(markup, prefix string) []string {
	var out []string
	for _, m := range addressAttr.FindAllStringSubmatch(markup, -1) {
		v := html.UnescapeString(m[2])
		if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") && !strings.HasPrefix(v, prefix+"/") {
			out = append(out, m[1]+"="+v)
		}
	}
	return out
}

// Behind the edge, which serves the view under /y/<name>/ and names that
// base path in X-Forwarded-Prefix, every address the view writes (on a
// page, in the stream's fragments, in a redirect) stands under it, and the
// edge's own re-authentication returns there. A header the edge could not
// have sent, or one sent to a view out of JWT mode, changes nothing.
func TestBasePathFromEdge(t *testing.T) {
	t.Parallel()
	const prefix = "/y/t"
	ctx := context.Background()
	y := newApproveYard(t, true)
	y.own.SetTelemetrySwitch(telemetry.Switch{})
	jo := y.token("jo@example.net")
	under := []string{"X-Forwarded-Prefix", prefix}

	// A yard with something on each page: a bead with an ask and a note
	// with a file, a second it is blocked by, a letter and a session.
	asked, blocker := y.bead("asked"), y.bead("blocker")
	card := y.askRun(asked.ID, "jo", "settings", "set", "max_sessions", "20")
	shot, err := y.st.PutBlob(ctx, shotPNG)
	must(t, err)
	page, err := y.st.PutBlob(ctx, pageHTML)
	must(t, err)
	_, err = y.st.AddNotedAs(ctx, asked.ID, "the run", "yardmaster", "", store.BlobFile{Hash: shot.Hash}, store.BlobFile{Hash: page.Hash})
	must(t, err)
	published, err := y.st.PublishPage(ctx, store.NewPage{
		Title: "A published page", For: "jo", Note: "first draft",
		Files: []store.BlobFile{{Hash: page.Hash, Name: "report.html"}},
	}, "jo")
	must(t, err)
	must(t, y.st.AddDep(ctx, blocker.ID, asked.ID, "blocks", "", "", "jo"))
	must(t, y.st.Mail(ctx, "jo", "the shed is painted", "yardmaster"))
	must(t, y.st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 5}, "jo"))
	sess, err := y.st.Claim(ctx, blocker.ID, "builders", "new", "dispatcher")
	must(t, err)
	must(t, y.st.MarkRunning(ctx, sess.ID, map[string]any{"agent": "one"}))

	// Every page the view links, from the window's pages on: each link
	// found is followed as the edge passes it on, its prefix taken off.
	queue := []string{"/", "/line", "/beads/" + asked.ID, fmt.Sprintf("/beads/%s/asks/%d", asked.ID, card), "/pages", "/pages/" + published.Bead.ID, "/flows", "/depots", "/depots/home", "/beads", "/sessions",
		"/previews", "/deps", "/crew", "/talk", "/talk?with=yardmaster", "/config", "/groups", "/routes", "/people", "/peers",
		"/limits", "/telemetry", "/nowhere"}
	seen := map[string]bool{}
	for len(queue) > 0 && len(seen) < 200 {
		page := queue[0]
		queue = queue[1:]
		if seen[page] {
			continue
		}
		seen[page] = true
		r := y.getNoFollow(page, jo, under...)
		if r.status >= 500 || (r.status != http.StatusOK && r.status != http.StatusNotFound) {
			t.Errorf("GET %s under %s: %d:\n%s", page, prefix, r.status, r.body)
			continue
		}
		if !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") {
			continue
		}
		if !strings.Contains(r.body, `href="`+prefix+`/"`) {
			t.Errorf("GET %s under %s: no link to the yard's own page", page, prefix)
		}
		for _, bad := range outsidePrefix(r.body, prefix) {
			t.Errorf("GET %s under %s: %s", page, prefix, bad)
		}
		for _, m := range addressAttr.FindAllStringSubmatch(r.body, -1) {
			v := html.UnescapeString(m[2])
			if path, ok := strings.CutPrefix(v, prefix); ok && m[1] == "href" && !strings.HasPrefix(path, "/blobs/") {
				queue = append(queue, path)
			}
		}
	}
	t.Logf("crawled %d addresses under %s", len(seen), prefix)
	// One card's own address, the link a push carries: its form posts under
	// the base path too.
	if r := y.getNoFollow(fmt.Sprintf("/beads/%s/asks/%d", asked.ID, card), jo, under...); r.status != http.StatusOK ||
		!strings.Contains(r.body, `action="`+prefix+`/beads/`+asked.ID+`"`) {
		t.Errorf("the card's own page under %s: %d:\n%s", prefix, r.status, r.body)
	}
	if len(seen) < 25 {
		t.Errorf("the crawl reached %d pages, want the window's and the bead's: %v", len(seen), seen)
	}

	// Through the edge the sandbox origin is not forwarded, so neither a
	// bead's page note nor a published page viewer carries a Run/run link
	// (nor a dangling separator in the version list), while Open/blob links
	// remain under the prefix. Without the prefix both still carry them.
	if r := y.getNoFollow("/beads/"+asked.ID, jo); r.status != http.StatusOK || !strings.Contains(r.body, `>run</a>`) {
		t.Errorf("GET /beads/%s without prefix: want run link, status %d", asked.ID, r.status)
	}
	if r := y.getNoFollow("/beads/"+asked.ID, jo, under...); r.status != http.StatusOK ||
		strings.Contains(r.body, `>run</a>`) || !strings.Contains(r.body, `href="`+prefix+`/blobs/note/`) {
		t.Errorf("GET /beads/%s under %s: want inert blob link and no run link, status %d", asked.ID, prefix, r.status)
	}
	if r := y.getNoFollow("/pages/"+published.Bead.ID, jo); r.status != http.StatusOK ||
		!strings.Contains(r.body, `>Run</a>`) || !strings.Contains(r.body, `>run</a>`) {
		t.Errorf("GET /pages/%s without prefix: want Run and run links, status %d", published.Bead.ID, r.status)
	}
	if r := y.getNoFollow("/pages/"+published.Bead.ID, jo, under...); r.status != http.StatusOK ||
		strings.Contains(r.body, `>Run</a>`) || strings.Contains(r.body, `>run</a>`) ||
		strings.Contains(r.body, `<span class="wv-sep">·</span> <span class="wv-faint">`) ||
		!strings.Contains(r.body, `href="`+prefix+`/blobs/`+page.Hash+`/report.html"`) ||
		!strings.Contains(r.body, `>Open</a>`) {
		t.Errorf("GET /pages/%s under %s: want Open link and no Run/run links or dangling separator, status %d", published.Bead.ID, prefix, r.status)
	}

	// The stream's fragments: the feed's entry and a bead's card.
	head, err := y.st.Head(ctx)
	must(t, err)
	streams := map[string]*stream{}
	for _, format := range []string{"", "home", "card"} {
		target := fmt.Sprintf("%s/events?after=%d", y.ts.URL, head)
		if format != "" {
			target += "&format=" + format
		}
		streams[format] = openStream(t, target, append([]string{web.DefaultJWTHeader, jo}, under...)...)
	}
	_, err = y.st.Advance(ctx, asked.ID, "review", store.Expect{}, "jo")
	must(t, err)
	for format, s := range streams {
		fr := s.next(t)
		var markup string
		for _, m := range fr.msgs {
			markup += m.data
		}
		if format != "home" && !strings.Contains(markup, `href="`+prefix+`/beads/`+asked.ID+`"`) {
			t.Errorf("the stream (format %q): no link to the bead under %s:\n%s", format, prefix, markup)
		}
		for _, bad := range outsidePrefix(markup, prefix) {
			t.Errorf("the stream (format %q): %s", format, bad)
		}
	}

	// A form's redirect, and the strong sign-in's return through the edge.
	r := y.post("/talk?with=yardmaster", jo, url.Values{"text": {"thanks"}}, under...)
	if r.status != http.StatusSeeOther || r.header.Get("Location") != prefix+"/talk?with=yardmaster" {
		t.Errorf("POST /talk under %s: %d, Location %q", prefix, r.status, r.header.Get("Location"))
	}
	must(t, y.st.SetSetting(ctx, store.DelegationSetting, "false", "jo"))
	for _, hx := range []bool{false, true} {
		headers := under
		if hx {
			headers = append([]string{"HX-Request", "true"}, under...)
		}
		r := y.post("/config/delegation", jo, url.Values{"action": {"mail"}}, headers...)
		to := r.header.Get("Location")
		if hx {
			to = r.header.Get("HX-Redirect")
		}
		loc, err := url.Parse(to)
		// The re-authentication is the edge's own, at its root; the page it
		// returns to is the view's.
		if err != nil || loc.Path != "/edge/reauth" || !strings.HasPrefix(loc.Query().Get("return_to"), prefix+"/config/delegation/fresh/") {
			t.Errorf("raising delegation under %s (htmx %v): %d %q", prefix, hx, r.status, to)
		}
	}

	// A header the edge could not have sent is no base path.
	for _, bad := range []string{"/y/T", "/y/t/", "/y/-t", "/x/t", "y/t", "//evil.example.net", "/y/t/../..", "/y/" + strings.Repeat("a", 64)} {
		r := y.getNoFollow("/beads/"+asked.ID, jo, "X-Forwarded-Prefix", bad)
		if r.status != http.StatusOK || !strings.Contains(r.body, `href="/"`) || strings.Contains(r.body, `="`+bad) {
			t.Errorf("X-Forwarded-Prefix %q: %d, the page is not the plain one", bad, r.status)
		}
	}

	// Out of JWT mode the header is no one's to send: the view on its own
	// address writes the paths as they are. The rows end with the age of their
	// bead, which may tick between the two requests, so the pages are compared
	// without their digits; a prefix written into one adds letters and slashes,
	// which stay.
	f := newFixture(t)
	f.populate()
	plain, with := f.get("/beads"), f.get("/beads", under...)
	if plain.status != http.StatusOK || sameWhole(with.body) != sameWhole(plain.body) {
		t.Errorf("out of JWT mode X-Forwarded-Prefix changed the page")
	}
}
