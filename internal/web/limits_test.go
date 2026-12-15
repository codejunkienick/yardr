package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/web"
)

// limitsSource stores quokka, a source that runs a stand-in for kimi and
// claude. The stand-in appends its provider argument to the asked file each
// time it runs, then does body. It returns the asked file.
func limitsSource(t *testing.T, f *fixture, body string) string {
	t.Helper()
	return limitsSourceAs(t, f, "quokka", "{ kimi: moonshot, claude: claude }", body)
}

// limitsSourceAs is limitsSource for a source named name with the kinds
// table given, for a yard with more than one source.
//
// The command is a stand-in, not an executable file written here: Linux does
// not start a file while any process holds it open for writing (text file
// busy), and these tests run side by side, each starting processes. A fork of
// one made while another was writing its script carries that descriptor until
// it execs, and the other's first run then did not start: an answer of none
// and no line in the asked file, which a test of how often the source is
// asked read as an ask too few (yardr-kmtc). A stand-in's executable is a
// launcher that no test writes again.
//
// Adding a source is the operator's, so it is added as the yard's operator
// where it has one (depotActor).
func limitsSourceAs(t *testing.T, f *fixture, name, kinds, body string) string {
	t.Helper()
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	script := filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\necho \"$1\" >>"+asked+"\n"+body+"\n")
	text := "name: " + name + "\nabout: A stand-in for a provider of limits.\nlimits:\n  command: [" + script + ", \"{provider}\", --json]\n  kinds: " + kinds + "\n"
	ctx := context.Background()
	if _, err := f.st.PutSource(ctx, name+".yaml", text, f.depotActor(ctx)); err != nil {
		t.Fatal(err)
	}
	// The command runs in the yard's home, which the fixture names but does
	// not make.
	if err := os.MkdirAll(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	return asked
}

// putGroup runs a herdr group named name with cfg on the yard, as its
// operator where it has one: a group's kind is the operator's to set.
func putGroup(t *testing.T, f *fixture, name string, cfg map[string]any) {
	t.Helper()
	ctx := context.Background()
	must(t, f.st.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Config: cfg}, f.depotActor(ctx)))
}

// limitsAnswer is a report with a 5h window used up that resets in 42
// minutes and some seconds, and a weekly one that is not.
func limitsAnswer() string {
	in := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	return fmt.Sprintf(`echo '{"provider":"Kimi","plan":"pro","windows":[{"label":"5h","used_percent":100,"resets_at":%q,"used":100,"limit":100},{"label":"Weekly","used_percent":38,"resets_at":%q}]}'`,
		in(42*time.Minute+20*time.Second), in(81*time.Hour+20*time.Second))
}

// askedFor are the provider names the stand-in was run for, in order.
func askedFor(t *testing.T, asked string) string {
	t.Helper()
	b, err := os.ReadFile(asked)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// useKinds runs the yard on kinds: the default first, then one herdr group
// per rest kind.
func useKinds(t *testing.T, f *fixture, def string, rest ...string) {
	t.Helper()
	ctx := context.Background()
	if def != "" {
		must(t, f.st.SetSetting(ctx, "default_kind", def, "me"))
	}
	for i, kind := range rest {
		must(t, f.st.PutGroup(ctx, store.Group{Name: fmt.Sprintf("g%d", i), Runner: "herdr",
			Config: map[string]any{"kind": kind}}, "me"))
	}
}

// /limits answers what `yardr limits` answers with no kind named, one entry
// per provider in use with the burning kinds and users, and unmapped naming
// the kinds in use that resolve to nothing, beside the head from before the
// read. A yard with nothing in use still answers the built-in machine. It
// has a page, so only a client that asks for JSON gets it.
func TestLimits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	// The yard's home is made: the built-in machine reads its volume.
	must(t, os.MkdirAll(f.home, 0o755))
	var empty web.Limits
	r := f.getJSON("/limits", &empty)
	if r.header.Get("Content-Type") != "application/json" || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("type %q, cache %q", r.header.Get("Content-Type"), r.header.Get("Cache-Control"))
	}
	head, err := f.st.Head(ctx)
	must(t, err)
	if len(empty.Limits) != 0 || len(empty.Sources) != 1 || len(empty.Unmapped) != 0 || empty.Head != head {
		t.Errorf("an empty yard: %+v, want the built-in machine alone and head %d", empty, head)
	} else if s := empty.Sources[0]; s.Source != "machine" || s.Limits == nil || s.Limits.Provider != "machine" ||
		len(s.Limits.Windows) < 4 || s.Unknown != "" {
		t.Errorf("an empty yard's source: %+v, want the built-in machine answered", s)
	}
	if strings.Contains(r.body, "null") {
		t.Errorf("an empty yard answers %s, want no null", r.body)
	}

	asked := limitsSource(t, f, limitsAnswer())
	// A source and nothing in use: the providers ask nothing, and the
	// built-in answers beside them.
	var bare web.Limits
	f.getJSON("/limits", &bare)
	if len(bare.Limits) != 0 || len(bare.Unmapped) != 0 || len(bare.Sources) != 1 || bare.Sources[0].Source != "machine" {
		t.Fatalf("a source with nothing in use: %+v, want the built-in machine alone", bare)
	}
	if got := askedFor(t, asked); got != "" {
		t.Fatalf("asked = %q, want nothing asked", got)
	}

	useKinds(t, f, "claude", "kimi", "codex")
	head, err = f.st.Head(ctx)
	must(t, err)
	// Only a client that asks for JSON gets it.
	list, at := f.listOf("/limits", "limits", "Accept", "application/json")
	if len(list.([]any)) != 2 || at != head {
		t.Errorf("/limits: %d entries, head %d, want 2 and %d", len(list.([]any)), at, head)
	}
	// A browser, plain curl and */* get the page.
	for _, headers := range [][]string{nil, {"Accept", "text/html"}, {"Accept", "*/*"}} {
		r := f.get("/limits", headers...)
		if r.status != 200 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") {
			t.Errorf("/limits %v: status %d, type %q, want the page", headers, r.status, r.header.Get("Content-Type"))
		}
	}
	var got web.Limits
	f.getJSON("/limits", &got)
	if !reflect.DeepEqual(got.Unmapped, []string{"codex"}) {
		t.Errorf("unmapped = %v, want [codex]: in use and resolving to nothing", got.Unmapped)
	}
	if len(got.Limits) != 2 || got.Limits[0].Provider != "claude" || got.Limits[1].Provider != "moonshot" {
		t.Fatalf("limits = %+v, want the default's provider first, then kimi's", got.Limits)
	}
	if d := got.Limits[0]; !reflect.DeepEqual(d.Kinds, []string{"claude"}) ||
		!reflect.DeepEqual(d.BurnedBy, []string{"the yard's default"}) {
		t.Errorf("claude's row burns %+v for %+v, want [claude] for [the yard's default]", d.Kinds, d.BurnedBy)
	}
	k := got.Limits[1]
	if !reflect.DeepEqual(k.Kinds, []string{"kimi"}) || !reflect.DeepEqual(k.BurnedBy, []string{"group g0"}) {
		t.Errorf("moonshot's row burns %+v for %+v, want [kimi] for [group g0]", k.Kinds, k.BurnedBy)
	}
	if k.Limits == nil || k.Limits.Source != "quokka" || k.Limits.Provider != "Kimi" || k.Limits.Plan != "pro" ||
		len(k.Limits.Windows) != 2 || k.Limits.Windows[0].Label != "5h" || k.Window != "5h" || k.Unknown != "" ||
		time.Since(k.Limits.AskedAt) > time.Minute {
		t.Errorf("kimi's entry: %+v", k)
	}
	if k.ResetsAt == nil || time.Until(*k.ResetsAt) < 40*time.Minute || time.Until(*k.ResetsAt) > 43*time.Minute {
		t.Errorf("kimi's entry resets at %v, want the used-up 5h window's, in about 42m", k.ResetsAt)
	}
	if w := k.Limits.Windows[1]; w.Label != "Weekly" || w.UsedPercent == nil || *w.UsedPercent != 38 {
		t.Errorf("kimi's weekly window: %+v", w)
	}
	// Each provider asked once, by its name: codex resolves to nothing.
	if got := askedFor(t, asked); got != "claude moonshot" {
		t.Errorf("asked = %q", got)
	}
	// A list is read only, as every page.
	if r := f.do("POST", "/limits"); r.status != 405 {
		t.Errorf("POST /limits: status %d", r.status)
	}
}

// selfSource stores machine, a source that answers for itself: the
// stand-in appends a line to the asked file each time it runs, then does
// body. It returns the asked file. A stand-in, as limitsSourceAs has it.
func selfSource(t *testing.T, f *fixture, body string) string {
	t.Helper()
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	script := filepath.Join(dir, "machine")
	scripttest.Write(t, script, "#!/bin/sh\necho ran >>"+asked+"\n"+body+"\n")
	text := "name: machine\nlimits:\n  command: [" + script + "]\n"
	if _, err := f.st.PutSource(context.Background(), "machine.yaml", text, "me"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	return asked
}

// selfAnswer is a report with the load, swap and disk windows, each with
// its target.
func selfAnswer() string {
	return `echo '{"provider":"machine","windows":[` +
		`{"label":"load","used_percent":12.5,"target_percent":80},` +
		`{"label":"swap","used_percent":10,"target_percent":85},` +
		`{"label":"disk","used_percent":40,"target_percent":90}]}'`
}

// /limits answers one entry per source that answers for itself beside the
// providers, whether or not a kind is in use, and the page shows its
// windows with their targets. The minute's cache holds for sources as for
// providers: a second read asks nothing again.
func TestLimitsOfASourceThatAnswersForItself(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	asked := selfSource(t, f, selfAnswer())
	var got web.Limits
	f.getJSON("/limits", &got)
	if len(got.Limits) != 0 || len(got.Unmapped) != 0 || len(got.Sources) != 1 {
		t.Fatalf("limits = %+v, want the one source and nothing else", got)
	}
	if s := got.Sources[0]; s.Source != "machine" || s.Limits == nil || s.Limits.Provider != "machine" ||
		len(s.Limits.Windows) != 3 || s.Limits.Windows[0].Label != "load" || s.Unknown != "" {
		t.Fatalf("the source's entry = %+v", s)
	}
	if w := got.Sources[0].Limits.Windows[0]; w.UsedPercent == nil || *w.UsedPercent != 12.5 ||
		w.TargetPercent == nil || *w.TargetPercent != 80 {
		t.Fatalf("the load window = %+v", w)
	}
	if got := askedFor(t, asked); got != "ran" {
		t.Fatalf("asked = %q, want the source once, with no kind in use", got)
	}
	// A second read shares the last answer; the page shows the windows.
	var again web.Limits
	f.getJSON("/limits", &again)
	if len(again.Sources) != 1 || again.Sources[0].Limits == nil {
		t.Fatalf("a second read: %+v", again)
	}
	if got := askedFor(t, asked); got != "ran" {
		t.Fatalf("asked = %q, want nothing asked again within the minute", got)
	}
	r := f.get("/limits", "Accept", "text/html")
	page := squash(r.body)
	if r.status != 200 || !strings.Contains(page, `<h2 class="wv-sh"><span>machine</span></h2>`) ||
		!strings.Contains(page, `<td class="wv-name">load</td><td>12.5% used <meter class="wv-meter" min="0" max="100" value="12.5"></meter></td><td>80%</td>`) {
		t.Errorf("the page shows no machine windows:\n%s", r.body)
	}
}

// Providers the yard burns are asked once however many burn them, and each
// row names who: groups, crew members and the yard's default. A provider
// setting is asked as named even where no table lists the kind, and a
// provider no source names is not known, with who burns it.
func TestLimitsByProvider(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	asked := limitsSource(t, f, limitsAnswer())
	putGroup(t, f, "builders", map[string]any{"kind": "kimi"})
	putGroup(t, f, "more", map[string]any{"kind": "kimi"})
	putGroup(t, f, "reviewers", map[string]any{"kind": "codex"})
	var got web.Limits
	f.getJSON("/limits", &got)
	if len(got.Limits) != 1 {
		t.Fatalf("limits = %+v, want the one provider in use a source answers for", got.Limits)
	}
	row := got.Limits[0]
	if row.Provider != "moonshot" || !reflect.DeepEqual(row.Kinds, []string{"kimi"}) ||
		!reflect.DeepEqual(row.BurnedBy, []string{"group builders", "group more"}) ||
		row.Limits == nil || row.Window != "5h" || row.Unknown != "" {
		t.Fatalf("moonshot's row = %+v", row)
	}
	if !reflect.DeepEqual(got.Unmapped, []string{"codex"}) {
		t.Fatalf("unmapped = %v, want [codex]", got.Unmapped)
	}
	if asked := askedFor(t, asked); asked != "moonshot" {
		t.Fatalf("asked = %q, want kimi's provider once for both groups", asked)
	}

	// A crew member and the yard's default burn their providers too, and
	// appear on the row: none burns without its user. Who burns a provider
	// is fresh every read: only the ask stands a minute.
	_, err := f.st.PutCrew(ctx, store.CrewMember{Name: "scribe", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "me")
	must(t, err)
	must(t, f.st.SetSetting(ctx, store.DefaultKindSetting, "kimi", "me"))
	// Fresh, every read: decoding reuses the rows it has, so a row that
	// loses its report would keep the last read's.
	got = web.Limits{}
	f.getJSON("/limits", &got)
	if len(got.Limits) != 2 || got.Limits[0].Provider != "moonshot" || got.Limits[1].Provider != "claude" {
		t.Fatalf("limits = %+v, want moonshot, then the crew member's provider", got.Limits)
	}
	if row := got.Limits[0]; !reflect.DeepEqual(row.Kinds, []string{"kimi"}) ||
		!reflect.DeepEqual(row.BurnedBy, []string{"the yard's default", "group builders", "group more"}) {
		t.Errorf("moonshot's row burns %+v for %+v", row.Kinds, row.BurnedBy)
	}
	if row := got.Limits[1]; !reflect.DeepEqual(row.Kinds, []string{"claude"}) ||
		!reflect.DeepEqual(row.BurnedBy, []string{"crew member scribe"}) || row.Limits == nil {
		t.Errorf("claude's row = %+v", row)
	}
	if asked := askedFor(t, asked); asked != "moonshot claude" {
		t.Errorf("asked = %q, want the new provider once and no second ask of moonshot", asked)
	}

	// A group with provider=zai whose kind no table lists is asked as zai
	// through the source naming it, beside the rest: one ask per provider.
	askedWombat := limitsSourceAs(t, f, "wombat", "{ grok: zai }", `echo '{"provider":"Z.ai","windows":[{"label":"5h","used_percent":12,"used":12,"limit":100}]}'`)
	putGroup(t, f, "zap", map[string]any{"kind": "pi", "provider": "zai"})
	got = web.Limits{}
	f.getJSON("/limits", &got)
	if len(got.Limits) != 3 || got.Limits[2].Provider != "zai" {
		t.Fatalf("limits = %+v, want zai's row beside the rest", got.Limits)
	}
	if row := got.Limits[2]; !reflect.DeepEqual(row.Kinds, []string{"pi"}) ||
		!reflect.DeepEqual(row.BurnedBy, []string{"group zap"}) ||
		row.Limits == nil || row.Limits.Source != "wombat" || row.Limits.Provider != "Z.ai" || row.Unknown != "" {
		t.Errorf("zai's row = %+v", row)
	}
	if asked := askedFor(t, askedWombat); asked != "zai" {
		t.Errorf("asked wombat = %q, want the setting's provider, once", asked)
	}
	if asked := askedFor(t, asked); asked != "moonshot claude" {
		t.Errorf("asked quokka = %q, want nothing further asked", asked)
	}

	// A provider no source names is not known, with who burns it, and
	// nothing is asked for it.
	putGroup(t, f, "zap", map[string]any{"kind": "pi", "provider": "openai"})
	got = web.Limits{}
	f.getJSON("/limits", &got)
	if len(got.Limits) != 3 || got.Limits[2].Provider != "openai" {
		t.Fatalf("limits = %+v, want the unanswered provider's row beside the rest", got.Limits)
	}
	if row := got.Limits[2]; !reflect.DeepEqual(row.Kinds, []string{"pi"}) ||
		!reflect.DeepEqual(row.BurnedBy, []string{"group zap"}) || row.Limits != nil ||
		!strings.Contains(row.Unknown, "no source of this yard answers for provider openai") {
		t.Errorf("openai's row = %+v", row)
	}
	if asked := askedFor(t, askedWombat); asked != "zai" {
		t.Errorf("asked wombat = %q, want nothing further asked", asked)
	}
	if asked := askedFor(t, asked); asked != "moonshot claude" {
		t.Errorf("asked quokka = %q, want nothing further asked", asked)
	}
	if !reflect.DeepEqual(got.Unmapped, []string{"codex"}) {
		t.Errorf("unmapped = %v, want [codex]: the setting's kind is grouped, not unmapped", got.Unmapped)
	}
}

// The limits page renders the rows `yardr limits` prints: each provider in
// use with who burns it, its windows, how far each is used and when it
// resets, which window an agent waits for, and the kinds that resolve to
// nothing. A re-read costs no extra provider run: the page reads through
// the same handler, which answers from its last ask until the minute is up.
func TestLimitsPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	asked := limitsSource(t, f, limitsAnswer())
	// The declared machine wins over the built-in, so the page's machine
	// section is the stand-in's fixed answer and reads the same twice.
	selfSource(t, f, selfAnswer())
	useKinds(t, f, "claude", "kimi", "codex")
	page := squash(f.get("/limits").body)
	for _, want := range []string{
		`<article class="wv-page" data-kind="table">`,
		`<h1 class="wv-title">Limits</h1><p class="wv-meta">2 providers and 1 source</p>`,
		`<h2 class="wv-sh"><span>moonshot</span></h2>`,
		`<h2 class="wv-sh"><span>claude</span></h2>`,
		`<thead><tr><th>window</th><th>used</th><th>target</th><th>resets</th></tr></thead>`,
		`burned by</dt><dd>the yard&#39;s default (kind claude)</dd>`,
		`burned by</dt><dd>group g0 (kind kimi)</dd>`,
		`<dt>source</dt><dd>quokka says (provider Kimi, plan pro)</dd>`,
		// A window's use in words with a meter beside them, and a window used up
		// says so in red.
		`100% used (100 of 100) <meter class="wv-meter" min="0" max="100" value="100"></meter><span class="wv-fault">used up</span>`,
		`38% used <meter class="wv-meter" min="0" max="100" value="38"></meter></td>`,
		`waits for</dt><dd>the 5h window, which resets`,
		`<h2 class="wv-sh"><span>Not asked</span></h2><p class="wv-text">codex <span class="wv-dim">— in use here, and listed by no source</span></p>`,
		`<a class="wv-row" href="/limits" aria-current="page">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("/limits lacks %s", want)
		}
	}
	// Each used-up provider marks its 5h window once; the weekly window is
	// not marked, and neither provider waits on nothing. The declared
	// machine's no window is used up is the third.
	if n := strings.Count(page, "used up"); n != 3 {
		t.Errorf("/limits says used up %d times, want three (one mark per provider, one for the machine)", n)
	}
	// Another read renders the same page and runs nothing.
	if first, second := f.get("/limits").body, f.get("/limits").body; first != second {
		t.Error("two reads of the page differ")
	}
	if got := askedFor(t, asked); got != "claude moonshot" {
		t.Errorf("asked = %q, want each provider once", got)
	}

	// An empty yard shows the built-in machine's windows.
	g := newFixture(t)
	must(t, os.MkdirAll(g.home, 0o755))
	if body := squash(g.get("/limits").body); !strings.Contains(body, `<h2 class="wv-sh"><span>machine</span></h2>`) ||
		strings.Contains(body, "This yard has no limits to show.") {
		t.Errorf("/limits of an empty yard shows no machine section: %s", body)
	}
	// A declared machine that answers for kinds instead of itself takes
	// the name: the built-in yields, and an empty yard says so.
	h := newFixture(t)
	limitsSourceAs(t, h, "machine", "{ kimi: kimi }", limitsAnswer())
	if body := h.get("/limits").body; !strings.Contains(body, "This yard has no limits to show.") {
		t.Errorf("/limits with a machine that answers for nothing of its own lacks its line: %s", body)
	}
}

// What a provider's command wrote is shown as text, never as markup;
// JSON carries it as it is.
func TestLimitsEscapes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const evil = `<script>alert(1)</script>`
	limitsSource(t, f, `echo "`+evil+`" >&2; exit 1`)
	useKinds(t, f, "", "kimi")
	page := f.get("/limits").body
	if strings.Contains(page, "<script>alert") {
		t.Error("/limits carries what the command wrote as markup")
	}
	if !strings.Contains(page, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Error("/limits does not show the reason as text")
	}
	var got web.Limits
	f.getJSON("/limits", &got)
	if len(got.Limits) != 1 || got.Limits[0].Provider != "moonshot" ||
		!strings.Contains(got.Limits[0].Unknown, evil) {
		t.Errorf("JSON changed what was written: %+v", got.Limits)
	}
}

// /limits asks the source at most once a minute per provider, however often
// it is read: the second read shares the last answer and runs nothing.
func TestLimitsCached(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	asked := limitsSource(t, f, limitsAnswer())
	useKinds(t, f, "", "kimi")
	first := f.get("/limits", "Accept", "application/json")
	second := f.get("/limits", "Accept", "application/json")
	if first.body != second.body {
		t.Errorf("two reads differ:\n%s\n%s", first.body, second.body)
	}
	if got := askedFor(t, asked); got != "moonshot" {
		t.Errorf("asked = %q, want kimi's provider once", got)
	}
}

// Once the last answer is older than the minute, the next read asks again.
// The test sets the window to a nanosecond and waits for no time to pass: an
// ask is stamped when its run starts and a read waits for its run, so the
// answer is older than the window by the time the first read returns, however
// busy the machine is. The window is the view's own reader's, so the view
// reads a store, not the daemon's client, even under YARDR_TEST_RPC.
func TestLimitsAskedAgain(t *testing.T) {
	t.Parallel()
	st := storetest.Open(t, filepath.Join(t.TempDir(), "yard.db"))
	home := t.TempDir()
	srv, err := web.NewServer(st, home, nil)
	must(t, err)
	srv.SetLimitsEvery(time.Nanosecond)
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f := &fixture{t: t, client: testClient(t), st: st, ts: ts, home: home}
	asked := limitsSource(t, f, limitsAnswer())
	useKinds(t, f, "", "kimi")
	f.get("/limits", "Accept", "application/json")
	f.get("/limits", "Accept", "application/json")
	if got := askedFor(t, asked); got != "moonshot moonshot" {
		t.Errorf("asked = %q, want kimi's provider again after the minute", got)
	}
}

// Concurrent reads share the one run on its way and never start a second
// per provider.
func TestLimitsConcurrent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	asked := limitsSource(t, f, "sleep 0.5; "+limitsAnswer())
	useKinds(t, f, "", "kimi")
	const readers = 10
	bodies := make([]string, readers)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := f.get("/limits", "Accept", "application/json")
			if r.status != 200 {
				t.Errorf("status %d: %s", r.status, r.body)
				return
			}
			bodies[i] = r.body
		}()
	}
	wg.Wait()
	for i := range bodies {
		if bodies[i] == "" || bodies[i] != bodies[0] {
			t.Fatalf("reader %d differs: %q", i, bodies[i])
		}
	}
	if got := askedFor(t, asked); got != "moonshot" {
		t.Errorf("asked = %q, want one run shared by %d readers", got, readers)
	}
}

// A failing provider nulls its entry without failing the route, and the
// null stands like any answer: no run per read.
func TestLimitsFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	asked := limitsSource(t, f, `echo "aiquokka: kimi: not logged in" >&2; exit 1`)
	useKinds(t, f, "", "kimi")
	r := f.get("/limits", "Accept", "application/json")
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	var raw struct {
		Limits []map[string]any `json:"limits"`
	}
	must(t, json.Unmarshal([]byte(r.body), &raw))
	if len(raw.Limits) != 1 || raw.Limits[0]["provider"] != "moonshot" {
		t.Fatalf("limits = %v", raw.Limits)
	}
	entry := raw.Limits[0]
	if _, null := entry["limits"]; null {
		t.Errorf("the failed entry carries a report: %v", entry)
	}
	if _, window := entry["window"]; window {
		t.Errorf("the failed entry carries a window: %v", entry)
	}
	if !reflect.DeepEqual(entry["kinds"], []any{"kimi"}) ||
		!reflect.DeepEqual(entry["burned_by"], []any{"group g0"}) {
		t.Errorf("the failed entry names no user: %v", entry)
	}
	reason, _ := entry["limits_unknown"].(string)
	if !strings.Contains(reason, "source quokka: limits command ") ||
		!strings.Contains(reason, "aiquokka: kimi: not logged in") {
		t.Errorf("limits_unknown = %q", reason)
	}
	second := f.get("/limits", "Accept", "application/json")
	if second.body != r.body {
		t.Errorf("the null is not kept:\n%s\n%s", r.body, second.body)
	}
	if got := askedFor(t, asked); got != "moonshot" {
		t.Errorf("asked = %q, want one run", got)
	}
}

// Each run is bounded by the 30-second Timeout: a provider that hangs is a
// null entry, not a hanging route.
func TestLimitsTimeout(t *testing.T) {
	old := limits.Timeout
	limits.Timeout = 100 * time.Millisecond
	defer func() { limits.Timeout = old }()
	f := newFixture(t)
	limitsSource(t, f, "sleep 300; "+limitsAnswer())
	useKinds(t, f, "", "kimi")
	start := time.Now()
	var got web.Limits
	f.getJSON("/limits", &got)
	// Not the provider's sleep, and far from what a busy machine takes to
	// start a script and kill it (yardr-gdes).
	if took := time.Since(start); took > 2*time.Minute {
		t.Errorf("the route took %s for a hanging provider", took)
	}
	if len(got.Limits) != 1 || got.Limits[0].Limits != nil ||
		!strings.Contains(got.Limits[0].Unknown, "no answer within 100ms") {
		t.Errorf("limits = %+v", got.Limits)
	}
}

// One shape, the command's, on loopback and with --unsafe alike: the same
// bytes under a network name as under a loopback one.
func TestLimitsUnsafeSame(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	home := t.TempDir()
	srv, err := web.NewServer(st, home, nil)
	must(t, err)
	srv.AllowNetwork("testhost")
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f := &fixture{t: t, client: testClient(t), st: st, ts: ts, home: home}
	limitsSource(t, f, limitsAnswer())
	useKinds(t, f, "", "kimi")
	loopback := f.get("/limits", "Accept", "application/json")
	network := f.get("/limits", "Host", "10.0.0.1:8791", "Accept", "application/json")
	if loopback.status != 200 || network.status != 200 {
		t.Fatalf("loopback %d, network %d", loopback.status, network.status)
	}
	if loopback.body != network.body {
		t.Errorf("the network answer differs:\n%s\n%s", loopback.body, network.body)
	}
}

// Over the daemon's client /limits reads through the daemon's one reader,
// which the Limits call on its socket and on its listener share: within the
// minute a provider runs once, whichever of the three asks first.
func TestLimitsThroughTheDaemon(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"web", "socket", "listener"} {
		t.Run(first+" first", func(t *testing.T) {
			t.Parallel()
			// A unix socket's path is capped, so the yard's home is short.
			home, err := os.MkdirTemp("", "yl")
			must(t, err)
			t.Cleanup(func() { os.RemoveAll(home) })
			c := config.At(home)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			must(t, err)
			c.HookAddr = ln.Addr().String()
			must(t, ln.Close())
			ctx := context.Background()
			st := storetest.Open(t, c.DBPath())
			_, err = st.AddUser(ctx, "jo", "jo")
			must(t, err)
			must(t, st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
			phone, err := st.AddDevice(ctx, "jo", "phone", "jo")
			must(t, err)
			f := &fixture{t: t, st: st, home: home}
			asked := limitsSource(t, f, limitsAnswer())
			putGroup(t, f, "g0", map[string]any{"kind": "kimi"})
			must(t, st.Close(ctx))

			run, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- server.Run(run, c, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
			t.Cleanup(func() {
				stop()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Error("server did not stop")
				}
			})
			// Wait for the server this test runs, and never start one:
			// server.Connect would start this binary as `server run` if
			// the one above had not answered yet.
			for fuse := time.Now().Add(30 * time.Second); !server.Running(ctx, c); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(fuse) {
					t.Fatal("the in-process server did not answer")
				}
			}
			client := rpc.NewClient(c.Socket())
			srv, err := web.NewServer(client, home, nil)
			must(t, err)
			ts := httptest.NewServer(srv)
			t.Cleanup(func() { shut(ts) })
			wf := &fixture{t: t, client: testClient(t), st: client, ts: ts, home: home}

			reads := map[string]func() []web.ProviderLimits{
				"web": func() []web.ProviderLimits {
					var got web.Limits
					must(t, json.Unmarshal([]byte(wf.get("/limits", "Accept", "application/json").body), &got))
					return got.Limits
				},
				"socket": func() []web.ProviderLimits {
					got, err := client.Limits(ctx, "", "")
					must(t, err)
					return got.Limits
				},
				"listener": func() []web.ProviderLimits {
					var reply struct {
						Result *limits.Snapshot `json:"result"`
					}
					req, err := http.NewRequest(http.MethodPost, "http://"+c.HookAddr+"/user/call/Limits", strings.NewReader(`{}`))
					must(t, err)
					req.Header.Set("Authorization", "Bearer "+phone.Token)
					resp, err := wf.client.Do(req)
					must(t, err)
					defer resp.Body.Close()
					if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || reply.Result == nil {
						t.Fatalf("the listener answered %d (%v)", resp.StatusCode, err)
					}
					return reply.Result.Limits
				},
			}
			want := reads[first]()
			for _, by := range []string{"web", "socket", "listener"} {
				if got := reads[by](); !reflect.DeepEqual(got, want) {
					t.Errorf("the %s read %+v, the %s first %+v", by, got, first, want)
				}
			}
			if got := askedFor(t, asked); got != "moonshot" {
				t.Errorf("asked = %q, want moonshot once across the page, the socket and the listener", got)
			}
		})
	}
}
