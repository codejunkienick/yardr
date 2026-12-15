package dispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

// A want registered as the refresher's loop leaves still runs (yardr-4n4z):
// the loop clears its flag under the decision's lock, so the registration
// starts a new loop instead of standing with none to run it. The hook runs
// in the old exit gap, where without the fix the want would strand.
func TestLimitsWantRegisteredAsLoopLeavesStillRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	dir := t.TempDir()
	asked, script := filepath.Join(dir, "asked"), filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\necho \"$1\" >>"+asked+"\necho '{\"provider\":\"Kimi\",\"windows\":[]}'\n")
	if _, err := s.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: ["+script+
		", \"{provider}\", --json]\n  kinds: { kimi: moonshot }\n", "me"); err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{Store: s, Home: dir}
	t.Cleanup(d.stopLimitsRefresher)
	as, err := limits.Answerers(ctx, s, d.Home)
	if err != nil {
		t.Fatal(err)
	}
	a, name, ok := limits.Resolve(as, "kimi", "")
	if !ok {
		t.Fatal("no source answers for kimi")
	}
	want := limitWant{
		key: a.Source + "\x00" + name + "\x00" + limitsEnvScope(nil),
		age: time.Minute, answerer: a, kind: "kimi", name: name,
	}
	hooked := make(chan struct{})
	d.limitsMu.Lock()
	var once bool
	d.limitsIdleHook = func() {
		d.limitsMu.Lock()
		if once {
			d.limitsMu.Unlock()
			return
		}
		once = true
		d.limitsMu.Unlock()
		// Warm, so the loop exits once the run lands and the test leaks
		// no goroutine.
		d.registerLimitWant(want, true)
		close(hooked)
	}
	d.limitsMu.Unlock()
	d.ensureLimitsRefresher(context.Background(), false, nil)
	fuse := testload.Scale(WaitFuse)
	select {
	case <-hooked:
	case <-time.After(fuse):
		t.Fatalf("the loop did not leave within %s", fuse)
	}
	for end := time.Now().Add(fuse); ; time.Sleep(5 * time.Millisecond) {
		b, _ := os.ReadFile(asked)
		if got := strings.Fields(string(b)); len(got) == 1 {
			break
		}
		if time.Now().After(end) {
			d.limitsMu.Lock()
			wants, loop, running := len(d.limitsWants), d.limitsLoop, 0
			for _, w := range d.limitsWants {
				if w.running {
					running++
				}
			}
			d.limitsMu.Unlock()
			b, _ := os.ReadFile(asked)
			t.Fatalf("the provider was run for %q, want once: the want registered as the loop left did not run (wants=%d running=%d loop=%v)",
				strings.Fields(string(b)), wants, running, loop)
		}
	}
	for end := time.Now().Add(fuse); ; time.Sleep(5 * time.Millisecond) {
		d.limitsMu.Lock()
		idle := !d.limitsLoop && len(d.limitsWants) == 0
		d.limitsMu.Unlock()
		if idle {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the refresher did not go idle within %s", fuse)
		}
	}
	d.limitsMu.Lock()
	_, kept := d.limitsAsked[want.key]
	d.limitsMu.Unlock()
	if !kept {
		t.Fatalf("the cache keeps no answer for %q after the run", want.key)
	}
	// The run the loop started tells the store of its first answer, after it
	// has woken the pass: the event is waited for, not the clock.
	for end := time.Now().Add(fuse); ; time.Sleep(5 * time.Millisecond) {
		evs, err := s.EventsOfKind(ctx, "limits_read", 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) == 1 {
			if evs[0].Data["source"] != "quokka" || evs[0].Data["provider"] != name || evs[0].Data["login"] != "ambient" {
				t.Fatalf("the run told the store %v, want its source, provider and login", evs[0].Data)
			}
			break
		}
		if len(evs) > 1 || time.Now().After(end) {
			t.Fatalf("the run told the store %d limits_read events, want 1 within %s", len(evs), fuse)
		}
	}
}

// A refresh whose ask fails runs against defaults() on a dispatcher with a
// nil Log (yardr-j59p): the run's tail must not read d.Log, which a pass's
// defaults() writes with no lock. The run starts on its own goroutine, as
// startDueLimitRefreshes starts it; the start channel puts the write after
// the spawn, and the done channel joins the tail, so both accesses always
// execute and are unordered without the fix. The ask fails with no process:
// the kind is mapped by no source. The failure is told to the store as a
// limits_read event, which the dispatcher needs one for.
func TestLimitRefreshFailureAgainstDefaults(t *testing.T) {
	t.Parallel()
	d := &Dispatcher{Store: storetest.New(t)} // nil Log, as the tests build it
	want := limitWant{
		key: "test\x00", age: time.Minute, answerer: limits.Answerer{
			Source: "test", Limits: &source.Limits{},
		}, kind: "kimi",
	}
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		close(started)
		d.runLimitRefresh(context.Background(), want, time.Now())
		close(done)
	}()
	<-started
	d.defaults()
	<-done
	d.limitsMu.Lock()
	ans, ok := d.limitsAsked[want.key]
	d.limitsMu.Unlock()
	if !ok || ans.err == nil {
		t.Fatalf("answer kept = %+v, ok = %v, want the ask's failure kept", ans, ok)
	}
}

// limitsReportJSON is what a provider's command prints: its plan and
// windows, each one limitsWindowJSON.
func limitsReportJSON(plan string, windows ...string) string {
	return fmt.Sprintf(`{"provider":"Kimi","plan":%q,"windows":[%s]}`, plan, strings.Join(windows, ","))
}

// limitsWindowJSON is one window of such an answer; resets "" says none.
func limitsWindowJSON(label string, used float64, resets string) string {
	w := fmt.Sprintf(`{"label":%q,"used_percent":%v`, label, used)
	if resets != "" {
		w += fmt.Sprintf(`,"resets_at":%q`, resets)
	}
	return w + "}"
}

// A run of the refresher tells the store what the provider said as a
// limits_read event, the first time since the daemon started and then only
// where a person reading the windows would see a difference (limits_read.go);
// what a source says of itself is told by the same rule, in steps of ten points
// and not five, as a source_read event and no limits_read. The provider is a
// script that prints the file the
// test rewrites between runs, and each run is the refresher's own.
func TestLimitRefreshTellsTheStoreWhatChanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	dir := t.TempDir()
	answer, script := filepath.Join(dir, "answer"), filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\ncat "+answer+"\n")
	for file, text := range map[string]string{
		"quokka.yaml":  "name: quokka\nlimits:\n  command: [" + script + ", \"{provider}\", --json]\n  kinds: { kimi: moonshot }\n",
		"selfsrc.yaml": "name: selfsrc\nlimits:\n  command: [" + script + "]\n",
	} {
		if _, err := s.PutSource(ctx, file, text, "me"); err != nil {
			t.Fatal(err)
		}
	}
	d := &Dispatcher{Store: s, Home: dir}
	as, err := limits.Answerers(ctx, s, d.Home)
	if err != nil {
		t.Fatal(err)
	}
	a, name, ok := limits.Resolve(as, "kimi", "")
	self, selfOK := limits.SelfAnswerer(as, "selfsrc")
	if !ok || !selfOK {
		t.Fatalf("no source answers for kimi (%v) or for itself (%v)", ok, selfOK)
	}
	want := limitWant{
		key: a.Source + "\x00" + name + "\x00" + limitsEnvScope(nil),
		age: time.Minute, answerer: a, kind: "kimi", name: name,
	}
	// The same provider read under another login, which a group's env_file
	// gives, and a source's own key.
	env := []string{"KIMI_LOGIN=second"}
	other := want
	other.answerer.Env = env
	other.key = a.Source + "\x00" + name + "\x00" + limitsEnvScope(env)
	own := limitWant{key: self.Source + "\x00", age: time.Minute, answerer: self, isSource: true}

	run := func(w limitWant, out string) {
		t.Helper()
		if err := os.WriteFile(answer, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
		d.runLimitRefresh(ctx, w, time.Now())
	}
	toldAs := func(kind string) []store.Event {
		t.Helper()
		evs, err := s.EventsOfKind(ctx, kind, 100)
		if err != nil {
			t.Fatal(err)
		}
		return evs
	}
	told := func() []store.Event { return toldAs("limits_read") }
	windows := func(t *testing.T, data map[string]any) []any {
		t.Helper()
		ws, ok := data["windows"].([]any)
		if !ok {
			t.Fatalf("windows = %#v, want an array", data["windows"])
		}
		return ws
	}

	const noon, later = "2026-12-01T12:00:00Z", "2026-12-01T17:00:00Z"
	five := func(used float64) string { return limitsWindowJSON("5h", used, noon) }
	week := limitsWindowJSON("weekly", 10, "")
	// resetsAt is the answer with both windows and the 5h one's reset moved.
	resetsAt := func(resets string) string {
		return limitsReportJSON("Max", limitsWindowJSON("5h", 46, resets), week)
	}
	usedUp := limitsReportJSON("Max", limitsWindowJSON("5h", 100, later))
	type answerStep struct {
		what   string
		out    string
		told   bool
		inside func(t *testing.T, data map[string]any)
	}
	steps := []answerStep{
		{"the first answer since the daemon started", limitsReportJSON("Pro", five(42)), true, func(t *testing.T, data map[string]any) {
			if data["source"] != "quokka" || data["provider"] != "moonshot" || data["login"] != "ambient" ||
				data["plan"] != "Pro" || data["unknown"] != "" {
				t.Errorf("the event says %v", data)
			}
			if ws := windows(t, data); len(ws) != 1 || ws[0].(map[string]any)["used_percent"] != 42.0 {
				t.Errorf("the event's windows are %v, want the 5h window at 42", ws)
			}
		}},
		{"the same answer again", limitsReportJSON("Pro", five(42)), false, nil},
		{"41% after 42%, in the same step of five", limitsReportJSON("Pro", five(41)), false, nil},
		{"46% after 42%, in the next", limitsReportJSON("Pro", five(46)), true, nil},
		{"the plan", limitsReportJSON("Max", five(46)), true, nil},
		{"a window more", limitsReportJSON("Max", five(46), week), true, nil},
		{"the same windows in another order", limitsReportJSON("Max", week, five(46)), false, nil},
		{"a reset that moved within a second", resetsAt("2026-12-01T12:00:00.100Z"), false, nil},
		{"a reset that moved again within the jitter", resetsAt("2026-12-01T12:00:00.200Z"), false, nil},
		{"a reset that moved by 30 s", resetsAt("2026-12-01T12:00:30Z"), true, nil},
		{"a reset 10 s past the one told", resetsAt("2026-12-01T12:00:40Z"), false, nil},
		{"a reset 11 s past the one told, 1 s past the one read", resetsAt("2026-12-01T12:00:41Z"), true, nil},
		{"a reset that moved back by more than the jitter", resetsAt(noon), true, nil},
		{"a window less", limitsReportJSON("Max", limitsWindowJSON("5h", 46, later)), true, nil},
		{"a window used up", usedUp, true, nil},
		{"a failure", "not json", true, func(t *testing.T, data map[string]any) {
			if ws := windows(t, data); len(ws) != 0 || data["plan"] != "" {
				t.Errorf("a failure tells plan %q and windows %v, want none", data["plan"], ws)
			}
			if got, _ := data["unknown"].(string); !strings.Contains(got, "not the JSON object") {
				t.Errorf("a failure tells unknown %q, want why the answer was not read", got)
			}
		}},
		{"the same failure again", "not json", false, nil},
		{"a failure in other words", "", true, func(t *testing.T, data map[string]any) {
			if got, _ := data["unknown"].(string); !strings.Contains(got, "it printed nothing") {
				t.Errorf("a failure tells unknown %q, want what it was", got)
			}
		}},
		{"an answer after a failure, the one before it", usedUp, true, func(t *testing.T, data map[string]any) {
			if data["unknown"] != "" || len(windows(t, data)) != 1 {
				t.Errorf("the event after a failure says %v, want the answer and no unknown", data)
			}
		}},
	}
	n := 0
	for _, step := range steps {
		run(want, step.out)
		if step.told {
			n++
		}
		evs := told()
		if len(evs) != n {
			t.Fatalf("%s: %d limits_read events, want %d", step.what, len(evs), n)
		}
		if step.inside != nil {
			step.inside(t, evs[len(evs)-1].Data)
		}
	}

	// A second login of the provider has a memory of its own: it is told the
	// answer the first has been told, once, under its own login.
	run(other, usedUp)
	evs := told()
	if len(evs) != n+1 {
		t.Fatalf("a second login's first answer: %d events, want %d", len(evs), n+1)
	}
	if login, _ := evs[n].Data["login"].(string); login == "ambient" || !strings.HasPrefix(login, "env:") || strings.Contains(login, "second") {
		t.Errorf("the second login is told as %q, want a digest of its environment and not the environment", login)
	}
	run(other, usedUp)
	run(want, usedUp)
	if got := len(told()); got != n+1 {
		t.Fatalf("each login told again what it had been told: %d events, want %d", got, n+1)
	}
	n++

	// A source's own windows are the machine's, not a provider's: told by the
	// same rule, in steps of ten points, as an event of their own kind that
	// names no login and no plan, and the provider is the report's word, not
	// the source's name. None of the provider's runs above told one, and none
	// of these tells a limits_read.
	if got := len(toldAs("source_read")); got != 0 {
		t.Fatalf("a provider's runs told %d source_read events, want none", got)
	}
	load := func(provider string, used float64, plan string) string {
		return fmt.Sprintf(`{"provider":%q,"plan":%q,"windows":[{"label":"load","used_percent":%v},{"label":"mem","used_percent":30}]}`, provider, plan, used)
	}
	sourceSteps := []answerStep{
		{"the first answer since the daemon started", load("hostbox", 81, ""), true, func(t *testing.T, data map[string]any) {
			if data["source"] != "selfsrc" || data["provider"] != "hostbox" || data["unknown"] != "" {
				t.Errorf("the event says %v", data)
			}
			for _, key := range []string{"login", "plan"} {
				if _, has := data[key]; has {
					t.Errorf("the event of a source has %q: %v", key, data)
				}
			}
			ws := windows(t, data)
			if len(ws) != 2 || ws[0].(map[string]any)["label"] != "load" || ws[0].(map[string]any)["used_percent"] != 81.0 {
				t.Errorf("the event's windows are %v, want load at 81 and mem", ws)
			}
		}},
		{"the same answer again", load("hostbox", 81, ""), false, nil},
		{"88% after 81%, in the same step of ten, though not of five", load("hostbox", 88, ""), false, nil},
		{"91% after 81%, in the next", load("hostbox", 91, ""), true, nil},
		{"the same answer with a different plan", load("hostbox", 91, "Pro"), false, nil},
		{"the report's provider changes", load("anotherbox", 91, "Pro"), true, func(t *testing.T, data map[string]any) {
			if data["provider"] != "anotherbox" {
				t.Errorf("the event says provider %v, want anotherbox", data["provider"])
			}
		}},
		{"a failure", "not json", true, func(t *testing.T, data map[string]any) {
			if ws := windows(t, data); len(ws) != 0 || data["provider"] != "" {
				t.Errorf("a failure tells provider %q and windows %v, want none", data["provider"], ws)
			}
			if got, _ := data["unknown"].(string); !strings.Contains(got, "not the JSON object") {
				t.Errorf("a failure tells unknown %q, want why the answer was not read", got)
			}
		}},
		{"an answer after a failure, the one before it", load("anotherbox", 91, ""), true, nil},
	}
	m := 0
	for _, step := range sourceSteps {
		run(own, step.out)
		if step.told {
			m++
		}
		evs := toldAs("source_read")
		if len(evs) != m {
			t.Fatalf("%s: %d source_read events, want %d", step.what, len(evs), m)
		}
		if step.inside != nil {
			step.inside(t, evs[len(evs)-1].Data)
		}
		if got := len(told()); got != n {
			t.Fatalf("%s: a source's answer was told as limits_read: %d events, want %d", step.what, got, n)
		}
	}

	// A run the stopping daemon cut short tells nothing, and is not held to
	// have: the answer it would have told is told by the next.
	cut, stop := context.WithCancel(ctx)
	stop()
	moved := limitsReportJSON("Max", limitsWindowJSON("5h", 100, noon))
	if err := os.WriteFile(answer, []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	d.runLimitRefresh(cut, want, time.Now())
	if got := len(told()); got != n {
		t.Fatalf("a run cut short told the store: %d events, want %d", got, n)
	}
	run(want, moved)
	if got := len(told()); got != n+1 {
		t.Fatalf("the answer after a run cut short: %d events, want %d", got, n+1)
	}

	// A source's own run is cut short as a provider's is.
	high := load("hostbox", 90, "")
	if err := os.WriteFile(answer, []byte(high), 0o600); err != nil {
		t.Fatal(err)
	}
	d.runLimitRefresh(cut, own, time.Now())
	if got := len(toldAs("source_read")); got != m {
		t.Fatalf("a source's run cut short told the store: %d events, want %d", got, m)
	}
	run(own, high)
	if got := len(toldAs("source_read")); got != m+1 {
		t.Fatalf("a source's answer after a run cut short: %d events, want %d", got, m+1)
	}
}

// A group's env_file is another login to read only by the entries that carry
// the login its kind's harness signs in with, which entries those are being
// agents' to say (TestLoginEntries). What else it sets, build caps and
// flags, is no login: such a file reads under the machine's key, "ambient",
// as a group with no file does, and a login in another file beside other
// entries is the same key (groupEnv).
func TestGroupEnvKeepsOnlyTheEntriesThatCarryTheLogin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	group := func(name, text string) store.Group {
		t.Helper()
		g := store.Group{Name: name, Runner: "herdr", Config: map[string]any{}}
		if text != "" {
			file := filepath.Join(dir, name+".env")
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			g.Config["env_file"] = file
		}
		return g
	}
	const caps = "GOMAXPROCS=2\nGOFLAGS=-trimpath\nCARGO_BUILD_JOBS=2\n"
	// The file's entries go through the kind's filter, and a read of nothing is
	// nil, the machine's login, whichever way it came.
	got, err := groupEnv(group("beside", caps+"CLAUDE_CONFIG_DIR=/logins/ada\n"), "claude")
	if want := []string{"CLAUDE_CONFIG_DIR=/logins/ada"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("groupEnv of a login beside build caps = %q, %v; want %q", got, err, want)
	}
	for what, g := range map[string]store.Group{"build caps alone": group("alone", caps), "no env_file": group("nofile", "")} {
		if got, err := groupEnv(g, "claude"); err != nil || got != nil {
			t.Errorf("groupEnv of %s = %#v, %v; want nil", what, got, err)
		}
	}

	// One login is one key, whichever file names it and whatever the file sets
	// besides; another login, or a file of caps alone, is not that key.
	scope := func(name, kind, text string) string {
		t.Helper()
		env, err := groupEnv(group(name, text), kind)
		if err != nil {
			t.Fatal(err)
		}
		return limitsEnvScope(env)
	}
	ada := scope("ada", "claude", caps+"CLAUDE_CONFIG_DIR=/logins/ada\n")
	if again := scope("ada-again", "claude", "CLAUDE_CONFIG_DIR=/logins/ada\nGOMAXPROCS=8\n"); again != ada {
		t.Errorf("one login in two files reads as %q and %q, want one key", ada, again)
	}
	if hal := scope("hal", "claude", caps+"CLAUDE_CONFIG_DIR=/logins/hal\n"); hal == ada || hal == "ambient" {
		t.Errorf("hal's login reads as %q beside ada's %q, want a key of its own", hal, ada)
	}
	if only := scope("caps", "claude", caps); only != "ambient" || only != scope("none", "claude", "") {
		t.Errorf("build caps alone read as %q, want the machine's key, ambient, as no file does", only)
	}

	// An env_file the read cannot take is no login: the error names the group
	// and the read knows nothing.
	missing := store.Group{Name: "g", Runner: "herdr", Config: map[string]any{"env_file": filepath.Join(dir, "missing.env")}}
	if env, err := groupEnv(missing, "claude"); err == nil || !strings.Contains(err.Error(), "group g") || env != nil {
		t.Errorf("a missing env_file read as %q, %v; want no entries and an error naming the group", env, err)
	}
}
