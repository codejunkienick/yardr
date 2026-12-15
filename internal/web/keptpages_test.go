package web_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

func TestKeptPagesWebBoundaryViewerAndSandbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pf := newPagesFixture(t)
	st := pf.st
	must(t, func() error { _, err := st.AddUser(ctx, "op", "op"); return err }())
	must(t, st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	for _, u := range []string{"ada", "bob"} {
		must(t, func() error { _, err := st.AddUser(ctx, u, "op"); return err }())
	}

	// Views over the same store and home: anonymous (pf), ada (--as), bob (--as), op (--as).
	viewFor := func(user string) *fixture {
		t.Helper()
		f := &fixture{t: t, client: testClient(t), st: st, home: pf.home}
		return f.as(t, user)
	}
	ada := viewFor("ada")
	bob := viewFor("bob")
	op := viewFor("op")

	work, err := st.CreateBead(ctx, store.NewBead{Title: "work bead", Type: "task", For: "ada"}, "ada")
	must(t, err)
	otherWork, err := st.CreateBead(ctx, store.NewBead{Title: "other work", Type: "task", For: "bob"}, "bob")
	must(t, err)

	privHTML := []byte("<!doctype html><title>Private Report</title><h1>Private Report</h1>")
	privV2HTML := []byte("<!doctype html><title>Private Report v2</title><h1>Private Report v2</h1><script>document.title='ran'</script>")
	sharedHTML := []byte("<!doctype html><title>Shared Brief</title><h1>Shared Brief</h1>")
	dualHTML := []byte("<!doctype html><title>Dual Page</title><h1>Dual Page</h1>")
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")
	csvBytes := []byte("month,total\nnov,42\n")

	put := func(b []byte) *store.BlobRef {
		t.Helper()
		r, err := st.PutBlob(ctx, b)
		must(t, err)
		return r
	}
	privRef1 := put(privHTML)
	privRef2 := put(privV2HTML)
	sharedRef := put(sharedHTML)
	dualRef := put(dualHTML)
	imgRef := put(pngBytes)
	csvRef := put(csvBytes)

	// Attach dualRef to a generic work bead to verify ordinary note pages keep today's policies.
	workNote, err := st.AddNotedAs(ctx, otherWork.ID, "ordinary note page", "bob", "", store.BlobFile{Hash: dualRef.Hash, Name: "dual.html"})
	must(t, err)

	// A depot work bead of type "page" stays work: listed in /beads, absent from /pages, keeps run links.
	workPage, err := st.CreateBead(ctx, store.NewBead{Title: "Website pricing page", Type: "page", Stage: "backlog", For: "ada"}, "ada")
	must(t, err)
	_, err = st.AddNotedAs(ctx, workPage.ID, "mockup attached", "ada", "", store.BlobFile{Hash: dualRef.Hash, Name: "mock.html"})
	must(t, err)

	// Publish version 1 and version 2 of Ada's private page from work.
	priv1, err := st.PublishPage(ctx, store.NewPage{
		Title: "Private October numbers", For: "ada", FromBead: work.ID, Note: "first secret draft",
		Files: []store.BlobFile{{Hash: privRef1.Hash, Name: "report.html"}, {Hash: dualRef.Hash, Name: "dual.html"}},
	}, "ada")
	must(t, err)
	priv2, err := st.PublishPage(ctx, store.NewPage{
		ID: priv1.Bead.ID, FromBead: work.ID, Note: "second secret draft",
		Files: []store.BlobFile{
			{Hash: privRef2.Hash, Name: "report-v2.html"},
			{Hash: imgRef.Hash, Name: "chart.png"},
			{Hash: csvRef.Hash, Name: "numbers.csv"},
		},
	}, "ada")
	must(t, err)

	// Publish a shared page.
	shared, err := st.PublishPage(ctx, store.NewPage{
		Title: "Shared release note", For: "ada", Note: "public to yard",
		Files: []store.BlobFile{{Hash: sharedRef.Hash, Name: "release.html"}},
	}, "ada")
	must(t, err)
	_, err = st.SharePage(ctx, shared.Bead.ID, true, "ada")
	must(t, err)

	// 1. /pages list (HTML + JSON): anonymous sees none, bob sees only shared, ada and op see both.
	var anonList, bobList, adaList, opList web.PagesList
	pf.getJSON("/pages", &anonList)
	if len(anonList.Pages) != 0 {
		t.Errorf("anonymous /pages = %+v, want empty", anonList.Pages)
	}
	if body := pf.get("/pages").body; !strings.Contains(body, "Pages") || strings.Contains(body, "Private October numbers") || strings.Contains(body, "Shared release note") {
		t.Errorf("anonymous /pages HTML leaked pages: %s", body)
	}
	bob.getJSON("/pages", &bobList)
	if len(bobList.Pages) != 1 || bobList.Pages[0].ID != shared.Bead.ID {
		t.Errorf("bob /pages = %+v, want only shared", bobList.Pages)
	}
	ada.getJSON("/pages", &adaList)
	op.getJSON("/pages", &opList)
	if len(adaList.Pages) != 2 || len(opList.Pages) != 2 {
		t.Errorf("ada=%d op=%d /pages, want 2 each", len(adaList.Pages), len(opList.Pages))
	}
	// Run link is never offered on /pages list.
	if body := ada.get("/pages").body; strings.Contains(body, ":8789/") {
		t.Errorf("/pages list must not offer run links: %s", body)
	}

	// 2. /pages/<id> viewer: anonymous and bob get 404 for private, unknown id and work bead get 404.
	for _, r := range []resp{
		pf.get("/pages/" + priv1.Bead.ID),
		pf.get("/pages/" + shared.Bead.ID),
		bob.get("/pages/" + priv1.Bead.ID),
		ada.get("/pages/yd-nope"),
		ada.get("/pages/" + work.ID),
		ada.get("/pages/" + workPage.ID),
	} {
		if r.status != http.StatusNotFound {
			t.Errorf("expected 404, got %d: %.200s", r.status, r.body)
		}
		if strings.Contains(r.body, "Private October numbers") || strings.Contains(r.body, "first secret draft") {
			t.Errorf("404 leaked private page words: %s", r.body)
		}
	}
	// Bob sees shared page viewer; Ada sees private viewer with current files, inline image, inert open, run, download, versions, page_from link, comment box.
	if r := bob.get("/pages/" + shared.Bead.ID); r.status != 200 || !strings.Contains(r.body, "Shared release note") {
		t.Errorf("bob /pages/shared = %d", r.status)
	}
	viewerBody := ada.get("/pages/" + priv1.Bead.ID).body
	for _, want := range []string{
		"Private October numbers",
		`href="/beads/` + work.ID + `"`,
		`href="/blobs/` + privRef2.Hash + `/report-v2.html"`,
		`:8789/blobs/` + privRef2.Hash + `/report-v2.html`,
		`<img src="/blobs/` + imgRef.Hash + `/chart.png"`,
		`href="/blobs/` + csvRef.Hash + `/numbers.csv"`,
		">file · ",
		"first secret draft",
		"second secret draft",
		`name="comment"`,
	} {
		if !strings.Contains(viewerBody, want) {
			t.Errorf("viewer missing %q", want)
		}
	}
	var viewerJSON web.PageViewer
	ada.getJSON("/pages/"+priv1.Bead.ID, &viewerJSON)
	if viewerJSON.Version != 2 || len(viewerJSON.Versions) != 2 || viewerJSON.PageFrom != work.ID {
		t.Errorf("viewer JSON = %+v", viewerJSON)
	}

	// 3. Comment from viewer via POST /pages/<id>: stands on bead and writes comment pointer on work.
	if r := bob.postForm("/pages/"+priv1.Bead.ID, url.Values{"comment": {"sneak"}}, "Origin", bob.ts.URL); r.status != http.StatusNotFound {
		t.Errorf("bob POST /pages/priv = %d, want 404", r.status)
	}
	if r := ada.postForm("/pages/"+priv1.Bead.ID, url.Values{"comment": {"please check Q4"}}, "Origin", ada.ts.URL); r.status != http.StatusSeeOther || r.header.Get("Location") != "/pages/"+priv1.Bead.ID {
		t.Errorf("ada POST /pages/priv = %d (%q)", r.status, r.header.Get("Location"))
	}
	if body := ada.get("/pages/" + priv1.Bead.ID).body; !strings.Contains(body, "please check Q4") {
		t.Errorf("comment not shown on viewer")
	}

	// 4. /beads/<id>: private page 404 for bob and anonymous with zero leak; 200 for ada with no run link.
	for _, r := range []resp{
		pf.get("/beads/" + priv1.Bead.ID),
		bob.get("/beads/" + priv1.Bead.ID),
	} {
		if r.status != http.StatusNotFound {
			t.Errorf("/beads/priv status = %d, want 404", r.status)
		}
		for _, leak := range []string{"Private October numbers", "first secret draft", "please check Q4", privRef1.Hash} {
			if strings.Contains(r.body, leak) {
				t.Errorf("/beads/priv leaked %q", leak)
			}
		}
	}
	if body := ada.get("/beads/" + priv1.Bead.ID).body; !strings.Contains(body, "Private October numbers") || strings.Contains(body, ":8789/") {
		t.Errorf("ada /beads/priv should render without run links")
	}
	if body := ada.get("/beads").body; !strings.Contains(body, "Website pricing page") || strings.Contains(body, "Private October numbers") {
		t.Errorf("/beads should list work bead of type page and omit kept pages")
	}
	if body := ada.get("/beads/" + workPage.ID).body; !strings.Contains(body, "Website pricing page") || !strings.Contains(body, ":8789/") {
		t.Errorf("/beads/workPage should render with run link for its attached page")
	}

	// 5. Pointer notes on /beads/<work>: hidden from bob and anonymous (notes + history), visible to ada.
	for _, r := range []resp{pf.get("/beads/" + work.ID), bob.get("/beads/" + work.ID)} {
		if r.status != 200 {
			t.Fatalf("/beads/work status = %d", r.status)
		}
		for _, leak := range []string{"published version", "a comment arrived on a page", priv1.Bead.ID} {
			if strings.Contains(r.body, leak) {
				t.Errorf("/beads/work leaked pointer %q to non-leg-holder", leak)
			}
		}
	}
	if body := ada.get("/beads/" + work.ID).body; !strings.Contains(body, "published version 1 of a page") || !strings.Contains(body, "a comment arrived on a page") {
		t.Errorf("ada /beads/work missing pointer notes")
	}

	// 6. Blobs: page-only hashes gated on view (/blobs/<hash>, /blobs/note/<seq>/<n>), open on sandbox origin;
	// dual hash and generic note page keep today's policies and no serve-time dressing.
	for _, path := range []string{
		"/blobs/" + privRef2.Hash,
		fmt.Sprintf("/blobs/note/%d/1", priv2.Note.Seq),
	} {
		if r := pf.get(path); r.status != http.StatusNotFound {
			t.Errorf("anonymous GET %s = %d, want 404", path, r.status)
		}
		if r := bob.get(path); r.status != http.StatusNotFound {
			t.Errorf("bob GET %s = %d, want 404", path, r.status)
		}
		r := ada.get(path)
		if r.status != 200 || r.body != string(privV2HTML) || !strings.Contains(r.header.Get("Content-Security-Policy"), "script-src 'none'") {
			t.Errorf("ada GET %s = %d csp=%q body=%q", path, r.status, r.header.Get("Content-Security-Policy"), r.body)
		}
		// Sandbox origin serves private page under scriptedPolicy with no serve-time dressing.
		sr := pf.getPages(path)
		if sr.status != 200 || sr.body != string(privV2HTML) || !strings.Contains(sr.header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
			t.Errorf("sandbox GET %s = %d csp=%q", path, sr.status, sr.header.Get("Content-Security-Policy"))
		}
	}
	// Dual hash and generic note page stay accessible to anyone under existing policies.
	if r := pf.get("/blobs/" + dualRef.Hash); r.status != 200 || r.body != string(dualHTML) {
		t.Errorf("anonymous GET dual hash = %d", r.status)
	}
	if r := pf.get(fmt.Sprintf("/blobs/note/%d/1", workNote.Seq)); r.status != 200 || r.body != string(dualHTML) {
		t.Errorf("anonymous GET generic note page = %d", r.status)
	}
	// CSV file downloads as attachment.
	if r := ada.get("/blobs/" + csvRef.Hash + "/numbers.csv"); r.status != 200 || !strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("CSV download = %d cd=%q", r.status, r.header.Get("Content-Disposition"))
	}

	// 7. Home's feed: first page, paged (?before), JSON, and ?all=1 drop private page & pointers for bob and anonymous.
	head, err := st.Head(ctx)
	must(t, err)
	for _, target := range []string{"/", "/?all=1", fmt.Sprintf("/?before=%d", head)} {
		for _, r := range []resp{
			pf.get(target),
			pf.get(target, "Accept", "application/json"),
			bob.get(target),
			bob.get(target, "Accept", "application/json"),
		} {
			for _, leak := range []string{priv1.Bead.ID, "Private October numbers", "first secret draft", "please check Q4", "published version 1 of a page", "a comment arrived on a page"} {
				if strings.Contains(r.body, leak) {
					t.Errorf("feed %s leaked %q to non-leg-holder", target, leak)
				}
			}
		}
	}
	if body := ada.get("/?all=1").body; !strings.Contains(body, "Private October numbers") || !strings.Contains(body, "published version 1 of a page") {
		t.Errorf("ada /?all=1 should include own page and pointer notes")
	}

	// 8. Web /events stream: bob and anonymous get no data for private page or pointer notes; ada gets them.
	streamBody := func(v *fixture) string {
		t.Helper()
		var hdrs []string
		if v.session != nil {
			hdrs = []string{"Cookie", v.session.Name + "=" + v.session.Value}
		}
		s := v.stream(t, "/events?format=json&after=0", hdrs...)
		defer s.cancel()
		var sb strings.Builder
		for range head {
			fr := s.next(t)
			sb.WriteString(fr.data)
			sb.WriteByte('\n')
		}
		return sb.String()
	}
	bobStream := streamBody(bob)
	for _, line := range strings.Split(bobStream, "\n") {
		if strings.Contains(line, priv1.Bead.ID) {
			t.Errorf("bob /events leaked private page id: %s", line)
		}
		if strings.Contains(line, `"bead":"`+work.ID+`"`) && strings.Contains(line, `"kind":"noted"`) {
			t.Errorf("bob /events leaked pointer noted event: %s", line)
		}
	}
	adaStream := streamBody(ada)
	if !strings.Contains(adaStream, priv1.Bead.ID) {
		t.Errorf("ada /events missing own private page")
	}

	// 9. The page's own address, which the supervisor answers for the edge: the
	// current version's page and each version's, under the sandbox origin's
	// policy, with no viewer asked for, and nothing else.
	sup := preview.New(pf.st.(*store.Store), pf.home, nil).WithPages(web.KeptPageHandler(st, pf.home, nil))
	endpoint := httptest.NewServer(sup.Handler())
	defer shut(endpoint)
	at := func(method, rest string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, endpoint.URL+"/preview/"+store.WatchApp(priv1.Bead.ID)+"/"+rest, nil)
		must(t, err)
		res, err := pf.client.Do(req)
		must(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		must(t, err)
		return res, string(body)
	}
	walls := func(what string, h http.Header) {
		t.Helper()
		assertScriptedPolicy(t, h.Get("Content-Security-Policy"))
		for name, want := range map[string]string{
			"Connection-Allowlist": "(response-origin)", "Cache-Control": "no-store", "X-Robots-Tag": "noindex",
			"Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", what, name, got, want)
			}
		}
	}
	for rest, want := range map[string][]byte{"": privV2HTML, "v/2/": privV2HTML, "v/1/": privHTML} {
		res, body := at(http.MethodGet, rest)
		if res.StatusCode != http.StatusOK || body != string(want) || res.Header.Get("Content-Type") != privRef1.Type {
			t.Errorf("the page's address + %q = %d %q %q, want that version's page", rest, res.StatusCode, res.Header.Get("Content-Type"), body)
		}
		walls(rest, res.Header)
	}
	headResponse := httptest.NewRecorder()
	web.KeptPageHandler(st, pf.home, nil)(headResponse, httptest.NewRequest(http.MethodHead, "/", nil), priv1.Bead.ID, "")
	if headResponse.Code != http.StatusOK || headResponse.Body.Len() != 0 {
		t.Errorf("HEAD of a page's address = %d with %d body bytes, want 200 and no body", headResponse.Code, headResponse.Body.Len())
	}
	walls("HEAD", headResponse.Header())
	for _, rest := range []string{"v/3/", "v/0/", "v/01/", "v/+1/", "v/1", "v//", "/", "report.html", "v/2/chart.png", "blobs/" + imgRef.Hash} {
		res, body := at(http.MethodGet, rest)
		if res.StatusCode != http.StatusNotFound || strings.Contains(body, "Private Report") {
			t.Errorf("the page's address + %q = %d %q, want 404", rest, res.StatusCode, body)
		}
		walls(rest, res.Header)
	}
	if res, _ := at(http.MethodPost, ""); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST of a page's address = %d, want 405", res.StatusCode)
	}

	// 10. Erased page: retained events reach no user on /events or home feed while tombstone stands.
	must(t, st.ErasePage(ctx, priv1.Bead.ID, "ada"))
	if res, _ := at(http.MethodGet, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("an erased page's address = %d, want 404", res.StatusCode)
	}
	headAfter, err := st.Head(ctx)
	must(t, err)
	for _, v := range []*fixture{ada, op, bob} {
		for _, target := range []string{"/", "/?all=1"} {
			r := v.get(target, "Accept", "application/json")
			for _, leak := range []string{priv1.Bead.ID, priv1.Bead.UUID, "Private October numbers", "published version 1 of a page"} {
				if strings.Contains(r.body, leak) {
					t.Errorf("erased page leaked %q in feed %s", leak, target)
				}
			}
		}
		var hdrs []string
		if v.session != nil {
			hdrs = []string{"Cookie", v.session.Name + "=" + v.session.Value}
		}
		s := v.stream(t, "/events?format=json&after=0", hdrs...)
		for range headAfter {
			fr := s.next(t)
			if strings.Contains(fr.data, priv1.Bead.ID) || strings.Contains(fr.data, priv1.Bead.UUID) {
				t.Errorf("erased page leaked in /events: %s", fr.data)
			}
		}
		s.cancel()
	}
}
