package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// The tests' stores do not wait for the disk (store.NoSyncEnv). storetest
// says so for every other package's; it imports this one, so here it is
// said again.
func TestMain(m *testing.M) {
	if os.Getenv(store.NoSyncEnv) == "" {
		os.Setenv(store.NoSyncEnv, "1")
	}
	os.Exit(m.Run())
}

func checkProvidersKindsSayInstallLoginAndKeyStatus(t *testing.T) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))

	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	must(os.WriteFile(claude, []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", bin)

	oldGOOS, oldGOARCH := providerGOOS, providerGOARCH
	t.Cleanup(func() {
		providerGOOS, providerGOARCH = oldGOOS, oldGOARCH
	})
	providerGOOS, providerGOARCH = "darwin", "arm64"

	key, err := store.HarnessKeyFile(st.HomeDir(), "claude", "jo")
	must(err)
	must(os.MkdirAll(filepath.Dir(key), 0o700))
	must(os.WriteFile(key, []byte("ANTHROPIC_API_KEY=stand-in-key\n"), 0o600))

	board, err := providersBoard(ctx, st)
	must(err)
	byKind := map[string]ProviderKind{}
	for _, row := range board.Kinds {
		byKind[row.Kind] = row
	}
	claudeRow := byKind["claude"]
	if !claudeRow.Installed || !claudeRow.Fetch || claudeRow.SignedIn != "key" ||
		!slices.Equal(claudeRow.Ways, []string{"Claude subscription", "Anthropic Console (API usage billing)", "API key"}) {
		t.Errorf("claude row = %+v", claudeRow)
	}
	codexRow := byKind["codex"]
	if codexRow.Installed || !codexRow.Fetch || !slices.Equal(codexRow.Ways, []string{"ChatGPT", "API key"}) || codexRow.SignedIn != "" {
		t.Errorf("codex row = %+v", codexRow)
	}
	if byKind["copilot"].Fetch {
		t.Errorf("copilot row has a fetch: %+v", byKind["copilot"])
	}

	must(st.LogDispatch(ctx, "", "session_harness_error", "yard", map[string]any{"kind": "codex", "reason": store.ReasonNotLoggedIn}))
	must(st.LogDispatch(ctx, "", "login_led", "yard", map[string]any{"kind": "codex", "step": "logged_in_elsewhere"}))
	kinds := []ProviderKind{{Kind: "codex"}, {Kind: "kimi", InUse: true}}
	signedIn, err := providerSignedIns(ctx, st, kinds)
	must(err)
	if signedIn["codex"] != "login" {
		t.Errorf("codex signed_in after logged_in_elsewhere = %q, want login", signedIn["codex"])
	}

	must(st.LogDispatch(ctx, "", "session_harness_error", "yard", map[string]any{"kind": "kimi", "reason": store.ReasonNotLoggedIn}))
	signedIn, err = providerSignedIns(ctx, st, kinds)
	must(err)
	if signedIn["kimi"] != "" {
		t.Errorf("kimi signed_in after latest error = %q, want empty", signedIn["kimi"])
	}
	must(st.LogDispatch(ctx, "", "login_led", "yard", map[string]any{"kind": "kimi", "step": "logged_in_elsewhere"}))
	signedIn, err = providerSignedIns(ctx, st, kinds)
	must(err)
	if signedIn["kimi"] != "login" {
		t.Errorf("kimi signed_in after later login = %q, want login", signedIn["kimi"])
	}
}

func TestProvidersListsGroupsCrewAndModels(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	empty, err := providersBoard(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Providers == nil || len(empty.Providers) != 0 {
		t.Fatalf("empty providers = %v, want an empty list", empty.Providers)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SetSetting(ctx, store.DefaultKindSetting, "claude", "jo"))
	// A source that maps claude and nothing else: keepers burns a provider no
	// source lists, coder is of a kind none maps.
	_, err = st.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: [quokka-limits, \"{provider}\", --json]\n  kinds: { claude: claude }\n", "jo")
	must(err)
	must(st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "model": "opus"}}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "keepers", Runner: "herdr", Config: map[string]any{"kind": "claude", "provider": "claude-team"}}, "jo"))
	if _, err := st.AddRoute(ctx, store.Route{Stage: "new", Group: "builders"}, "jo"); err != nil {
		t.Fatal(err)
	}
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"model": "sonnet"}}, "jo")
	must(err)
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "coder", Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "jo")
	must(err)

	oldModels, oldLister := providersModels, providersHasModelLister
	t.Cleanup(func() {
		providersModels, providersHasModelLister = oldModels, oldLister
	})
	providersHasModelLister = func(kind string) bool { return kind == "claude" || kind == "codex" }
	providersModels = func(h store.Harness, ctx context.Context) ([]string, error) {
		if h.Kind == "claude" {
			return []string{"opus", "sonnet"}, nil
		}
		if h.Kind == "codex" {
			return nil, errors.New("codex models unavailable")
		}
		return nil, nil
	}

	board, err := providersBoard(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	var claude *ProviderKind
	for i := range board.Kinds {
		if board.Kinds[i].Kind == "claude" {
			claude = &board.Kinds[i]
		}
		if board.Kinds[i].Kind == "grok" && board.Kinds[i].ModelsUnknown != "not in use" {
			t.Errorf("grok models_unknown = %q, want not in use", board.Kinds[i].ModelsUnknown)
		}
	}
	if claude == nil {
		t.Fatal("claude kind absent")
	}
	if !claude.InUse || claude.SignedIn != "login" || len(claude.Groups) != 2 || claude.Groups[0].Name != "builders" || claude.Groups[0].Model != "opus" ||
		len(claude.Crew) != 1 || claude.Crew[0].Name != "yardmaster" || claude.Crew[0].Model != "sonnet" {
		t.Fatalf("claude row = %+v", claude)
	}
	if !claude.Groups[0].Routed || claude.Groups[1].Routed || claude.Crew[0].Routed {
		t.Fatalf("claude routing = groups %+v, crew %+v; want builders routed only", claude.Groups, claude.Crew)
	}
	// What each burns: its setting where it has one, though no source lists
	// it, else its kind's mapping, the default kind's for yardmaster, else
	// nothing. The kind row still says who makes the harness.
	burns := map[string]string{}
	for _, row := range board.Kinds {
		for _, u := range row.Groups {
			burns["group "+u.Name] = u.Provider
		}
		for _, u := range row.Crew {
			burns["crew "+u.Name] = u.Provider
		}
	}
	wantBurns := map[string]string{"group builders": "claude", "group keepers": "claude-team", "crew yardmaster": "claude", "crew coder": ""}
	if !maps.Equal(burns, wantBurns) || claude.Provider != "Anthropic" {
		t.Errorf("providers burned = %v, claude made by %q, want %v and Anthropic", burns, claude.Provider, wantBurns)
	}
	// The makers table names the one word a source maps, and not the setting
	// that no source does.
	if want := []ProviderName{{Name: "claude", Label: "Anthropic"}}; !slices.Equal(board.Providers, want) {
		t.Errorf("providers = %v, want %v", board.Providers, want)
	}
	if len(claude.Models) != 2 || claude.ModelsUnknown != "" {
		t.Fatalf("claude models = %v, unknown %q", claude.Models, claude.ModelsUnknown)
	}
	var codex *ProviderKind
	for i := range board.Kinds {
		if board.Kinds[i].Kind == "codex" {
			codex = &board.Kinds[i]
		}
	}
	if codex == nil || !codex.InUse || len(codex.Crew) != 1 || codex.Crew[0].Name != "coder" ||
		codex.Crew[0].Model != "" || codex.ModelsUnknown != "codex models unavailable" {
		t.Fatalf("codex row = %+v", codex)
	}
	// A word takes the first maker, by source name and then kind name, and
	// needs one: the unmapped makerless pi is absent.
	declare := func(name, kinds string) {
		t.Helper()
		text := "name: " + name + "\nlimits:\n  command: [" + name + "-limits, \"{provider}\", --json]\n  kinds: " + kinds + "\n"
		_, err := st.PutSource(ctx, name+".yaml", text, "jo")
		must(err)
	}
	declare("ant", "{ kimi: shared, codex: shared }")
	declare("bee", "{ grok: shared, copilot: github, pi: bare }")
	wantProviders := []ProviderName{{Name: "claude", Label: "Anthropic"}, {Name: "github", Label: "GitHub"}, {Name: "shared", Label: "OpenAI"}}
	for range 20 {
		ordered, err := providersBoard(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ordered.Providers, wantProviders) {
			t.Fatalf("providers = %v, want %v", ordered.Providers, wantProviders)
		}
	}
	data, err := json.Marshal(board)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"name":"keepers","model":"","provider":"claude-team","routed":false}`, `"providers":[{"name":"claude","label":"Anthropic"}]`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("board JSON lacks %s: %s", want, data)
		}
	}
	var encoded struct {
		Kinds []struct {
			Kind          string          `json:"kind"`
			Models        json.RawMessage `json:"models"`
			ModelsUnknown string          `json:"models_unknown"`
		} `json:"kinds"`
	}
	if err := json.Unmarshal(data, &encoded); err != nil {
		t.Fatal(err)
	}
	for _, row := range encoded.Kinds {
		if row.Kind == "codex" {
			if string(row.Models) != `[]` || row.ModelsUnknown != "codex models unavailable" {
				t.Fatalf("codex JSON row = %s", data)
			}
			checkProvidersKindsSayInstallLoginAndKeyStatus(t)
			return
		}
	}
	t.Fatalf("codex JSON row absent: %s", data)
}

// Routes carries what each link would do now, judged from the windows the
// daemon last told: the limits command of the source is never run, however
// the route reads its provider. A second source maps another kind to the same
// provider name, so the route must use the source that answers for its kind.
func TestRoutesJudgesNowWithoutTheLimitsCommand(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	ran, cmd := filepath.Join(dir, "ran"), filepath.Join(dir, "limits")
	must(os.WriteFile(cmd, []byte("#!/bin/sh\ntouch '"+ran+"'\nexit 1\n"), 0o755))
	_, err = st.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: ['"+cmd+"', \"{provider}\", --json]\n  kinds: { claude: anthropic }\n", "jo")
	must(err)
	_, err = st.PutSource(ctx, "alpha.yaml", "name: alpha\nlimits:\n  command: ['"+cmd+"', \"{provider}\", --json]\n  kinds: { kimi: anthropic }\n", "jo")
	must(err)
	must(st.LogDispatch(ctx, "", "limits_read", "yard", map[string]any{"source": "quokka", "provider": "anthropic", "login": "ambient",
		"windows": []map[string]any{{"label": "5h", "used_percent": 46}}, "unknown": ""}))
	must(st.LogDispatch(ctx, "", "limits_read", "yard", map[string]any{"source": "alpha", "provider": "anthropic", "login": "ambient",
		"windows": []map[string]any{{"label": "5h", "used_percent": 96}}, "unknown": ""}))
	must(st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 2}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "spare-builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 1}, "jo"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "new", Group: "builders", When: "5h<40", Else: []store.RouteGroup{{Name: "spare-builders"}}}, "jo")
	must(err)

	rec := httptest.NewRecorder()
	Handler(st, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/call/Routes", strings.NewReader("{}")))
	var reply struct {
		Result []struct {
			Group string `json:"group"`
			Now   []struct{ Group, State, Why string }
		} `json:"result"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &reply))
	if len(reply.Result) != 1 || reply.Result[0].Group != "builders" {
		t.Fatalf("Routes answered %s, want the one route", rec.Body.Bytes())
	}
	now := reply.Result[0].Now
	if len(now) != 2 || now[0].Group != "builders" || now[0].State != "held" || !strings.Contains(now[0].Why, "46%") ||
		now[1].Group != "spare-builders" || now[1].State != "takes" {
		t.Errorf("Routes' now = %+v, want builders held by its 5h window at 46%%, then spare-builders takes", now)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Routes ran the source's limits command (%v)", err)
	}
}

// ProviderStatus is read from the store alone, as the daemon told it: the
// latest limits_read of each provider and login that the daemon carried when
// it last started or has told of since, which source answers for
// each kind, the groups that start agents and may start none, and the kinds
// whose latest not_logged_in error no login_led has answered since. It runs
// no agent and no command, and no list of it is null.
func TestProviderStatusReadsTheStoreAlone(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	empty, err := providerStatus(ctx, st)
	must(err)
	raw, err := json.Marshal(empty)
	must(err)
	for _, list := range []string{"limits", "paused", "signed_out"} {
		if !strings.Contains(string(raw), `"`+list+`":[]`) {
			t.Errorf("a yard that has told nothing answers %s, want %s an empty array", raw, list)
		}
	}

	// A source that answers for two kinds, as a limits file of the operator's
	// does, and the kinds no source names.
	_, err = st.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: [quokka-limits, \"{provider}\", --json]\n  kinds: { claude: anthropic, kimi: moonshot }\n", "jo")
	must(err)
	told := func(provider, login, plan, unknown string, windows ...map[string]any) {
		t.Helper()
		if windows == nil {
			windows = []map[string]any{}
		}
		must(st.LogDispatch(ctx, "", "limits_read", "yard", map[string]any{
			"source": "quokka", "provider": provider, "login": login, "plan": plan, "windows": windows, "unknown": unknown}))
	}
	resets := "2026-12-01T17:00:00Z"
	told("anthropic", "ambient", "Max", "", map[string]any{"label": "5h", "used_percent": 42, "resets_at": resets})
	told("anthropic", "env:2f8a", "Pro", "", map[string]any{"label": "5h", "used_percent": 7})
	told("anthropic", "ambient", "Max", "", map[string]any{"label": "5h", "used_percent": 46, "resets_at": resets},
		map[string]any{"label": "weekly", "model": "Fable", "used": 38, "limit": 100})
	told("moonshot", "ambient", "", "source quokka: limits command quokka-limits moonshot --json: exit status 1")

	// A paused group is one of agents with a limit of 0: a group of a kind
	// or a herdr group that names none, and no exec group.
	must(st.SetSetting(ctx, store.DefaultKindSetting, "claude", "jo"))
	for _, g := range []store.Group{
		{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 2},
		{Name: "night-builders", Runner: "herdr", Config: map[string]any{"kind": "codex"}, Limit: 2},
		{Name: "plain-builders", Runner: "herdr", Limit: 2},
		{Name: "land", Runner: "exec", Config: map[string]any{"cmd": "true"}, Limit: 2},
	} {
		must(st.PutGroup(ctx, g, "jo"))
		if g.Name != "builders" {
			// A limit of 0 put with a group is the runner's default; one
			// named in an edit pauses it.
			_, err := st.SetGroup(ctx, g.Name, store.GroupEdit{Limit: new(int)}, "jo")
			must(err)
		}
	}

	// A sign-in lost, and got back, by kind: codex was lost and led back in;
	// kimi was led in and lost again; claude was lost, asked about, and met
	// another error after; copilot was lost and logged in outside the yard,
	// which the daemon saw when its session worked again; pi was logged in
	// that way and lost again; grok never met it.
	harnessError := func(kind, reason, crew, group string) {
		t.Helper()
		data := map[string]any{"kind": kind, "reason": reason}
		if crew != "" {
			data["crew"] = crew
		}
		if group != "" {
			data["group"] = group
		}
		must(st.LogDispatch(ctx, "", "session_harness_error", "yard", data))
	}
	led := func(kind, step string) {
		t.Helper()
		must(st.LogDispatch(ctx, "", "login_led", "yard", map[string]any{"kind": kind, "step": step, "crew": "coder"}))
	}
	harnessError("codex", store.ReasonNotLoggedIn, "coder", "")
	led("codex", "logged_in")
	led("kimi", "logged_in")
	harnessError("kimi", store.ReasonNotLoggedIn, "", "night-builders")
	harnessError("claude", store.ReasonNotLoggedIn, "yardmaster", "")
	led("claude", "asked")
	harnessError("claude", store.ReasonRateLimited, "", "builders")
	harnessError("copilot", store.ReasonNotLoggedIn, "", "builders")
	led("copilot", "logged_in_elsewhere")
	harnessError("pi", store.ReasonNotLoggedIn, "", "builders")
	led("pi", "logged_in_elsewhere")
	harnessError("pi", store.ReasonNotLoggedIn, "", "night-builders")
	harnessError("grok", store.ReasonRateLimited, "", "builders")

	board, err := providerStatus(ctx, st)
	must(err)

	if len(board.Limits) != 3 {
		t.Fatalf("limits = %+v, want one row for each provider and login", board.Limits)
	}
	ambient, other, failed := board.Limits[0], board.Limits[1], board.Limits[2]
	if ambient.Source != "quokka" || ambient.Provider != "anthropic" || ambient.Login != "ambient" || ambient.Plan != "Max" ||
		len(ambient.Windows) != 2 || *ambient.Windows[0].UsedPercent != 46 || ambient.Windows[1].Model != "Fable" || ambient.At.IsZero() {
		t.Errorf("the ambient login's row is %+v, want the later of its two events, windows and all", ambient)
	}
	if other.Provider != "anthropic" || other.Login != "env:2f8a" || other.Plan != "Pro" || len(other.Windows) != 1 {
		t.Errorf("the other login's row is %+v, want its own", other)
	}
	if failed.Provider != "moonshot" || failed.Windows == nil || len(failed.Windows) != 0 || failed.Plan != "" || !strings.Contains(failed.Unknown, "exit status 1") {
		t.Errorf("the failed provider's row is %+v, want its words and no windows (an empty array)", failed)
	}

	// A daemon that starts says which logins it carries, and a row of another
	// that was told before that start is left out: a login it no longer reads
	// gets no more events, which no age tells from a quiet one it does read. A
	// start that says none, or says it in no list of strings, leaves every
	// row, and the latest start decides, whether the daemon was started or
	// replaced.
	limitsAre := func(what string, want ...string) {
		t.Helper()
		board, err := providerStatus(ctx, st)
		must(err)
		var got []string
		for _, row := range board.Limits {
			got = append(got, row.Provider+" "+row.Login)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: limits rows are %v, want %v", what, got, want)
		}
	}
	start := func(kind string, data map[string]any) {
		t.Helper()
		must(st.LogDispatch(ctx, "", kind, "yard", data))
	}
	start("daemon_started", map[string]any{"to": "v1"})
	limitsAre("a start that lists no logins", "anthropic ambient", "anthropic env:2f8a", "moonshot ambient")
	start("daemon_replaced", map[string]any{"from": "v1", "to": "v2", "logins": []string{"ambient"}})
	limitsAre("a start that carries ambient alone, over the one before it", "anthropic ambient", "moonshot ambient")
	told("anthropic", "env:7b3e", "Pro", "")
	limitsAre("a login not carried, told since that start", "anthropic ambient", "anthropic env:7b3e", "moonshot ambient")
	start("daemon_started", map[string]any{"to": "v3", "logins": []string{"ambient", "env:2f8a"}})
	limitsAre("a later start that carries another login", "anthropic ambient", "anthropic env:2f8a", "moonshot ambient")
	start("daemon_replaced", map[string]any{"from": "v3", "to": "v4", "logins": []any{"ambient", 5}})
	limitsAre("a start whose logins are no list of strings", "anthropic ambient", "anthropic env:2f8a", "anthropic env:7b3e", "moonshot ambient")
	start("daemon_started", map[string]any{"to": "v5", "logins": []any{"ambient", nil}})
	limitsAre("a start whose logins contain null", "anthropic ambient", "anthropic env:2f8a", "anthropic env:7b3e", "moonshot ambient")

	if len(board.Kinds) != len(agents.Harnesses) {
		t.Fatalf("kinds = %+v, want one for each of the %d harness kinds", board.Kinds, len(agents.Harnesses))
	}
	for i, row := range board.Kinds {
		if row.Kind != agents.Harnesses[i].Kind {
			t.Fatalf("kind %d is %s, want %s: the harnesses' order", i, row.Kind, agents.Harnesses[i].Kind)
		}
		switch row.Kind {
		case "claude":
			if row.Source != "quokka" || row.Provider != "anthropic" || row.Unknown != "" {
				t.Errorf("claude's row is %+v, want the source and provider that answer for it", row)
			}
		case "kimi":
			if row.Source != "quokka" || row.Provider != "moonshot" || row.Unknown != "" {
				t.Errorf("kimi's row is %+v", row)
			}
		case "agy":
			if row.Source != "" || row.Provider != "" || !strings.Contains(row.Unknown, "no source of this yard says the limits of agy") {
				t.Errorf("agy's row is %+v, want no source and the words of there being none", row)
			}
		}
	}

	if want := []PausedGroup{{Group: "night-builders", Kind: "codex"}, {Group: "plain-builders", Kind: "claude"}}; !slices.Equal(board.Paused, want) {
		t.Errorf("paused = %+v, want %+v: groups of agents at limit 0, by their kind or the yard's default", board.Paused, want)
	}

	if len(board.SignedOut) != 3 {
		t.Fatalf("signed_out = %+v, want claude, kimi and pi: not copilot, whose login was made outside the yard", board.SignedOut)
	}
	claude, kimi, pi := board.SignedOut[0], board.SignedOut[1], board.SignedOut[2]
	if claude.Kind != "claude" || claude.Crew != "yardmaster" || claude.Group != "" || claude.At.IsZero() {
		t.Errorf("claude's sign-in row is %+v: asked about is not logged in, and a later error of another reason does not say it is", claude)
	}
	if kimi.Kind != "kimi" || kimi.Crew != "" || kimi.Group != "night-builders" {
		t.Errorf("kimi's sign-in row is %+v: lost after it was led", kimi)
	}
	if pi.Kind != "pi" || pi.Group != "night-builders" {
		t.Errorf("pi's sign-in row is %+v: the error after the login made outside the yard, not the one before", pi)
	}
}

// Only the process that owns the store records webhook deliveries or logs
// events of any kind; over the socket a client may log dispatch decisions
// and nothing else, so it cannot forge a `hook` event.
func TestSocketCannotForgeEvents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	sock := socket(t)
	h := Handler(st, nil)
	serve(t, sock, h.ServeHTTP)
	c := NewClient(sock)
	ctx := context.Background()

	for _, m := range []string{"RecordHook", "LogEvent"} {
		err := c.call(ctx, m, nil, "linear", map[string]any{"type": "comment"}, []byte("{}"))
		if err == nil || !strings.Contains(err.Error(), "no such method "+m) {
			t.Errorf("%s over the socket: %v", m, err)
		}
	}
	if err := c.LogDispatch(ctx, "", "hook", "hook:linear", map[string]any{"source": "linear"}); err == nil {
		t.Error("LogDispatch accepted a hook event")
	}
	if err := c.LogDispatch(ctx, "", "daemon_replaced", "yard", nil); err != nil {
		t.Fatalf("dispatch event: %v", err)
	}
	evs, err := st.Events(ctx, "", 10)
	if err != nil || len(evs) != 1 || evs[0].Kind != "daemon_replaced" {
		t.Fatalf("events: %+v %v", evs, err)
	}
}

// The witness header is the user and their authentication time in seconds
// since the epoch, apart by one space; anything else refuses the call. No
// second before the epoch counts: one names no authentication time, which
// the gate refuses in its own words.
func TestParseFreshWitness(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_700_000_000, 0).UTC()
	for _, c := range []struct {
		name string
		raw  string
		want store.FreshWitness
		ok   bool
	}{
		{"user and time", "jo 1700000000", store.FreshWitness{User: "jo", AuthTime: at}, true},
		{"no time before the epoch", "jo 0", store.FreshWitness{User: "jo"}, true},
		{"before the epoch", "jo -3", store.FreshWitness{User: "jo"}, true},
		{"no user", " 1700000000", store.FreshWitness{}, false},
		{"no time", "jo", store.FreshWitness{}, false},
		{"no time after the space", "jo ", store.FreshWitness{}, false},
		{"a time that is no number", "jo now", store.FreshWitness{}, false},
		{"a second space", "jo 1700000000 x", store.FreshWitness{}, false},
		{"empty", "", store.FreshWitness{}, false},
	} {
		fw, err := parseFreshWitness(c.raw)
		if ok := err == nil; ok != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
			continue
		}
		if c.ok && fw != c.want {
			t.Errorf("%s: witness = %+v, want %+v", c.name, fw, c.want)
		}
	}
}

// A fresh sign-in crosses the socket on its header: the store's gate reads
// it back and witnesses the approval, a stale one is refused there, and a
// header that names no user and time refuses the call before it is made.
func TestSocketCarriesAFreshWitness(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.WebJWTPrivilegedSessionMaxAgeSetting, "15m", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: "/yard",
		Config: map[string]any{"kind": "claude", "args": []string{"--careful"}}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the users"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(name string) uint64 {
		t.Helper()
		seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Add " + name + "?",
			To: "jo", Context: []string{"they join the yard"},
			Run: &store.AskRun{Argv: []string{"user", "add", name}}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	sock := socket(t)
	h := Handler(st, nil)
	serve(t, sock, h.ServeHTTP)
	c := NewClient(sock)

	seq := ask("bob")
	fresh := store.WithFreshWitness(ctx, "jo", time.Now())
	if _, err := c.ApproveAsk(fresh, b.ID, seq, "jo", true, nil); err != nil {
		t.Fatalf("approving over the socket under a fresh sign-in = %v", err)
	}
	if _, err := st.GetUser(ctx, "bob"); err != nil {
		t.Fatalf("the approval added no user: %v", err)
	}
	evs, err := st.Events(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	witnessed := false
	for _, e := range evs {
		if w, _ := e.Data["witness"].(string); w == store.WitnessFreshSignIn {
			witnessed = true
		}
	}
	if !witnessed {
		t.Fatalf("no event is witnessed a fresh sign-in: %+v", evs)
	}

	stale := ask("carol")
	if _, err := c.ApproveAsk(store.WithFreshWitness(ctx, "jo", time.Now().Add(-time.Hour)), b.ID, stale, "jo", true, nil); err == nil ||
		!strings.Contains(err.Error(), "outside the gateway's window") {
		t.Fatalf("approving over the socket under a stale sign-in = %v", err)
	}
	if _, err := st.GetUser(ctx, "carol"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refused approval added carol: %v", err)
	}

	// The same socket carries a local connection name through its header,
	// marking that call's write; a call without the header stays plain.
	if err := c.AddNote(store.WithConnection(ctx, "openclaw"), b.ID, "from my client", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := c.AddNote(ctx, b.ID, "from a terminal", "jo"); err != nil {
		t.Fatal(err)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var noteViasFromNotes []string
	noteViaBySeq := make(map[string]string)
	for _, n := range notes {
		if n.Kind == "note" {
			noteViasFromNotes = append(noteViasFromNotes, n.Via)
			noteViaBySeq[fmt.Sprint(n.Seq)] = n.Via
		}
	}
	if len(noteViasFromNotes) != 2 || noteViasFromNotes[0] != "openclaw" || noteViasFromNotes[1] != "" {
		t.Fatalf("the notes' via = %v, want openclaw then none", noteViasFromNotes)
	}
	noteEvents, err := st.Events(ctx, b.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var noteVias []string
	for _, e := range noteEvents {
		if e.Kind == "noted" {
			if seq, ok := e.Data["note"]; ok {
				if _, matches := noteViaBySeq[fmt.Sprint(seq)]; matches {
					noteVias = append(noteVias, store.Via(e))
				}
			}
		}
	}
	if len(noteVias) != 2 || noteVias[0] != "openclaw" || noteVias[1] != "" {
		t.Fatalf("the noted events' via = %v, want openclaw then none", noteVias)
	}

	req := httptest.NewRequest(http.MethodPost, "/call/Head", strings.NewReader("[]"))
	req.Header.Set(FreshWitnessHeader, "bogus")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var r struct {
		Error *wireError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error == nil || r.Error.Message != "the call's fresh witness names no user and time" {
		t.Fatalf("a malformed witness header answers %+v", r.Error)
	}

	req = httptest.NewRequest(http.MethodPost, "/call/Head", strings.NewReader("[]"))
	req.Header.Set(DelegatedPackHeader, "0")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error == nil || r.Error.Message != "the call's delegated apply record names no id" {
		t.Fatalf("a malformed delegated pack header answers %+v", r.Error)
	}
}
