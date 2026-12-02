package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
)

func init() {
	window := func(prefix string) []field {
		return []field{
			{prefix + "limits", "object?", "the provider's report; absent when nothing is known, and `limits_unknown` says why"},
			{prefix + "limits.source", "string", "the source of the yard that answered"},
			{prefix + "limits.provider", "string", "the name the provider gave itself"},
			{prefix + "limits.asked_at", "time", "when the source's command was run: an answer stands a minute, so a read within it is the same answer"},
			{prefix + "limits.plan", "string?", "the plan the provider names; absent where it names none"},
			{prefix + "limits.windows", "array", "the windows of the usage limit: five hours, a week"},
			{prefix + "limits.windows[].label", "string", "the provider's name for the window"},
			{prefix + "limits.windows[].model", "string?", "the one model the window counts for; absent on a window every model draws from"},
			{prefix + "limits.windows[].target_percent", "number?", "the share of the window that has passed; absent where the provider does not say"},
			{prefix + "limits.windows[].used_percent", "number?", "how far the window is used; absent where the provider does not say"},
			{prefix + "limits.windows[].resets_at", "time?", "when the window resets; absent where it is not known"},
			{prefix + "limits.windows[].used", "number?", "how much of the window is used, counted; absent where the provider does not count"},
			{prefix + "limits.windows[].limit", "number?", "how much the window holds, counted; absent where the provider does not count"},
			{prefix + "window", "string?", "the window that is used up and resets last, which an agent burning it waits for; absent while none is used up"},
			{prefix + "resets_at", "time?", "when that window resets; absent while none is used up or its reset is not known"},
			{prefix + "limits_unknown", "string?", "why nothing is known, in a line; absent when the report is there"},
		}
	}
	fields := []field{
		{"limits", "array", "one entry per provider the yard burns, or with `kind` or `group` the one asked for; empty when nothing was asked"},
		{"limits[].provider", "string?", "the provider; absent with `kind` or `group`"},
		{"limits[].kind", "string?", "the harness kind asked for, with `kind` or `group`; absent otherwise"},
		{"limits[].group", "string?", "the group whose login was read, with `group`; absent otherwise"},
		{"limits[].kinds", "array of string?", "the harness kinds burning the provider, each once; absent with `kind` or `group`"},
		{"limits[].burned_by", "array of string?", "who burns it: `group builders`, `crew member yardmaster`, `the yard's default`; absent with `kind` or `group`"},
	}
	fields = append(fields, window("limits[].")...)
	fields = append(fields, field{"sources", "array", "one entry per source that answers for itself, or with `kind` naming one that one alone"},
		field{"sources[].source", "string", "the source"},
		field{"sources[].group", "string?", "the group whose login env the source was asked under, with `group`; absent otherwise"})
	fields = append(fields, window("sources[].")...)
	fields = append(fields, field{"unmapped", "array of string", "the kinds in use that no source resolves, each once; empty with `kind` or `group`"},
		field{"head", "number", "the yard's head from before the read"})
	apiOperatorCalls = append(apiOperatorCalls, apiCall{
		method: "Limits",
		says:   "Reads what `yardr limits --json` answers: what the subscriptions the yard burns still carry, as the sources that say limits answer (a source with a `limits` key: `yardr source --help`), beside the yard's head from before the read. With no argument it is every provider a group, a crew member or the yard's `default_kind` burns, each with the kinds burning it and who burns it, every source that answers for itself (the yard's own machine among them), and the kinds in use that no source resolves under `unmapped`; it is what the Limits page shows. With `kind` it is that kind alone, or the source of that name that answers for itself; with `group` it is the kind that group burns, through its provider setting, asked with the login entries of the group's `env_file` so the answer is for the login the group burns, and beside `kind` that kind under the group's login. A provider that fails, or that no source answers for, is an entry with `limits_unknown`, not an error; a group the yard has not is `not-found`. It changes nothing in the store, but a read may run a source's limits command, as the yard's own user, for at most 30 seconds: each provider, source, kind and group is asked at most once a minute, and every read in that minute, and every read made while the command runs, shares that one answer, whether it comes on the socket, on the listener or from the Limits page of `yardr web`, which reads through the socket. On the socket it is any caller's read, as the command is; on the listener it is there for a device of the operator and for no other caller, since the windows are of the operator's accounts. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).",
		args: []field{
			{"kind", "string", "the harness kind, or the source that answers for itself, to read alone; left out, every provider in use"},
			{"group", "string", "the group whose login is read, with its login entries; left out, the yard's own login"},
		},
		requests: []string{`{}`, `{"group":"builders"}`, `{"kind":"credits","group":"builders"}`},
		fields:   fields,
	})
}

// apiLimitsFixtures declares the doc's limits sources: aiquokka, the doc
// yard's source for claude and kimi (apiProvidersFixtures), given a command
// that answers for claude with a weekly window used up; credits, which answers
// for itself; gauge, which answers for itself and is not signed in; and
// machine, which answers for itself in place of the built-in, whose
// figures are the machine's of the moment. Group nightshift burns a
// provider no source names.
func apiLimitsFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	home := st.HomeDir()
	// gauge's program is the file its declaration brought, so its
	// refusal names the program as the file does, not by a test's path.
	gauge := filepath.Join(home, "sources", "gauge", "gauge")
	if err := os.MkdirAll(filepath.Dir(gauge), 0o755); err != nil {
		t.Fatal(err)
	}
	scripttest.Write(t, gauge, "#!/bin/sh\necho 'gauge: not signed in' >&2\nexit 1\n")
	script := filepath.Join(t.TempDir(), "provider")
	scripttest.Write(t, script, `#!/bin/sh
case "$1" in
--machine) echo '{"provider":"machine","windows":[{"label":"load","used_percent":12},{"label":"disk","used_percent":41,"used":41,"limit":100}]}' ;;
--credits) echo '{"provider":"Credits","plan":"team","windows":[{"label":"Monthly","target_percent":60,"used_percent":100,"used":500,"limit":500,"resets_at":"2030-02-01T00:00:00Z"},{"label":"Monthly Opus","model":"Opus","used_percent":20,"resets_at":"2030-02-01T00:00:00Z"}]}' ;;
*) echo '{"provider":"Claude","plan":"max","windows":[{"label":"5h","used_percent":24,"target_percent":40,"used":24,"limit":100,"resets_at":"2030-01-01T19:00:00Z"},{"label":"Weekly","used_percent":100,"resets_at":"2030-01-04T14:27:00Z"},{"label":"Weekly Fable","model":"Fable","used_percent":67,"resets_at":"2030-01-04T14:27:00Z"}]}' ;;
esac
`)
	for name, limits := range map[string]string{
		"aiquokka": "  command: [" + script + ", \"{provider}\", --json]\n  kinds: { claude: claude, kimi: moonshot }\n",
		"credits":  "  command: [" + script + ", --credits]\n",
		"gauge":    "  command: [gauge, --self]\n",
		"machine":  "  command: [" + script + ", --machine]\n",
	} {
		text := "name: " + name + "\nabout: A stand-in for a provider of limits.\nlimits:\n" + limits
		if _, err := st.PutSource(ctx, name+".yaml", text, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	night := store.Group{Name: "nightshift", Runner: "herdr", Config: map[string]any{"kind": "claude", "provider": "zai"}, Limit: 1}
	if err := st.PutGroup(ctx, night, "jo"); err != nil {
		t.Fatal(err)
	}
}

// limitsYard is a yard on a socket whose source quokka runs a stand-in for
// kimi and claude: it appends its provider argument and the
// CLAUDE_CONFIG_DIR its env carries to the asked file each time it runs,
// then does body. Group g0 burns kimi, and group night claude under the
// login its env_file names.
func limitsYard(t *testing.T, body string) (st *store.Store, hc *http.Client, asked string) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	asked = limitsSource(t, st, "me", body)
	sock := socket(t)
	serve(t, sock, Handler(st, nil).ServeHTTP)
	return st, overSocket(sock), asked
}

// limitsSource has by give st limitsYard's source quokka and groups g0 and
// night, and returns the file the stand-in appends each run to.
func limitsSource(t *testing.T, st *store.Store, by, body string) (asked string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	asked = filepath.Join(dir, "asked")
	script := filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\necho \"$1 ${CLAUDE_CONFIG_DIR:-}\" >>"+asked+"\n"+body+"\n")
	text := "name: quokka\nabout: A stand-in for a provider of limits.\nlimits:\n  command: [" + script + ", \"{provider}\", --json]\n  kinds: { kimi: moonshot, claude: claude }\n"
	if _, err := st.PutSource(ctx, "quokka.yaml", text, by); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "night.env")
	if err := os.WriteFile(env, []byte("CLAUDE_CONFIG_DIR=night\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, g := range []store.Group{
		{Name: "g0", Runner: "herdr", Config: map[string]any{"kind": "kimi"}},
		{Name: "night", Runner: "herdr", Config: map[string]any{"kind": "claude", "env_file": env}},
	} {
		if err := st.PutGroup(ctx, g, by); err != nil {
			t.Fatal(err)
		}
	}
	return asked
}

// limitsReport is a report with a 5h window used up.
const limitsReport = `echo '{"provider":"Kimi","windows":[{"label":"5h","used_percent":100,"resets_at":"2030-01-01T19:00:00Z"},{"label":"Weekly","used_percent":38}]}'`

// limitsOf makes the Limits call with body and reads its result, failing
// the test on an error.
func limitsOf(t *testing.T, hc *http.Client, body string) limits.Snapshot {
	t.Helper()
	var reply struct {
		Result *limits.Snapshot `json:"result"`
		Error  *wireError       `json:"error"`
	}
	raw := post(t, hc, "Limits", body)
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("Limits %s: %v: %s", body, err, raw)
	}
	if reply.Error != nil || reply.Result == nil {
		t.Fatalf("Limits %s: %s", body, raw)
	}
	return *reply.Result
}

// askedLines are the runs of the stand-in, one "<provider> <login>" each.
func askedLines(t *testing.T, asked string) []string {
	t.Helper()
	b, err := os.ReadFile(asked)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for l := range strings.Lines(string(b)) {
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

// Limits over the socket answers what `yardr limits --json` answers: with
// no argument every provider in use and every source that answers for
// itself, beside the head; with group the group's kind under its login;
// with kind that kind, or the source of its name.
func TestLimitsCall(t *testing.T) {
	t.Parallel()
	st, hc, asked := limitsYard(t, limitsReport)
	head, err := st.Head(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	all := limitsOf(t, hc, `{}`)
	if all.Head != head || len(all.Unmapped) != 0 || len(all.Limits) != 2 {
		t.Fatalf("the snapshot is %+v, want moonshot and claude at head %d", all, head)
	}
	if p := all.Limits[0]; p.Provider != "moonshot" || !reflect.DeepEqual(p.Kinds, []string{"kimi"}) ||
		!reflect.DeepEqual(p.BurnedBy, []string{"group g0"}) || p.Limits == nil || p.Window != "5h" || p.Kind != "" {
		t.Errorf("moonshot's entry is %+v", p)
	}
	if p := all.Limits[1]; p.Provider != "claude" || !reflect.DeepEqual(p.BurnedBy, []string{"group night"}) {
		t.Errorf("claude's entry is %+v", p)
	}
	if len(all.Sources) != 1 || all.Sources[0].Source != limits.MachineSource {
		t.Errorf("the sources are %+v, want the built-in machine", all.Sources)
	}
	// The whole snapshot is the yard's own login: no group's env.
	if got := askedLines(t, asked); !reflect.DeepEqual(got, []string{"moonshot", "claude"}) {
		t.Errorf("asked %q, want moonshot and claude on the yard's login", got)
	}

	night := limitsOf(t, hc, `{"group":"night"}`)
	if len(night.Limits) != 1 || len(night.Sources) != 0 || len(night.Unmapped) != 0 {
		t.Fatalf("the group read is %+v, want one entry", night)
	}
	if p := night.Limits[0]; p.Kind != "claude" || p.Group != "night" || p.Provider != "" || p.Limits == nil || p.Unknown != "" {
		t.Errorf("night's entry is %+v, want claude under its login", p)
	}
	if got := askedLines(t, asked); len(got) != 3 || got[2] != "claude night" {
		t.Errorf("asked %q, want claude asked under night's login", got)
	}

	kimi := limitsOf(t, hc, `{"kind":"kimi"}`)
	if len(kimi.Limits) != 1 || kimi.Limits[0].Kind != "kimi" || kimi.Limits[0].Group != "" || kimi.Limits[0].Window != "5h" {
		t.Errorf("the kind read is %+v", kimi)
	}
	machine := limitsOf(t, hc, `{"kind":"machine"}`)
	if len(machine.Limits) != 0 || len(machine.Sources) != 1 || machine.Sources[0].Source != limits.MachineSource {
		t.Errorf("the machine read is %+v, want the source alone", machine)
	}
	nobody := limitsOf(t, hc, `{"kind":"grok"}`)
	if len(nobody.Limits) != 1 || nobody.Limits[0].Limits != nil ||
		nobody.Limits[0].Unknown != (&limits.NoSource{Kind: "grok"}).Error() {
		t.Errorf("a kind no source lists is %+v", nobody)
	}

	// The JSON is the command's, field for field: a provider's row names
	// no kind, a kind's names no provider, and an empty list is [].
	raw := string(post(t, hc, "Limits", `{"kind":"kimi"}`))
	for _, absent := range []string{`"provider":"moonshot"`, `"burned_by"`, `"kinds"`, "null"} {
		if strings.Contains(raw, absent) {
			t.Errorf("the kind read holds %s: %s", absent, raw)
		}
	}
	if !strings.Contains(raw, `"sources":[]`) || !strings.Contains(raw, `"unmapped":[]`) {
		t.Errorf("the kind read's empty lists are not []: %s", raw)
	}

	var refused struct{ Error *wireError }
	if err := json.Unmarshal(post(t, hc, "Limits", `{"group":"absent"}`), &refused); err != nil || refused.Error == nil || refused.Error.Code != "not-found" {
		t.Errorf("a group the yard has not is answered %+v (%v), want not-found", refused.Error, err)
	}
}

// Concurrent reads share the one run on its way, and a read within the
// minute shares the last answer: one run per target, however often the
// call is made. Each target is its own: a group's read is not the
// provider's.
func TestLimitsCallCoalesces(t *testing.T) {
	t.Parallel()
	_, hc, asked := limitsYard(t, "sleep 0.5; "+limitsReport)
	const readers = 8
	got := make([]limits.Snapshot, readers)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { got[i] = limitsOf(t, hc, `{}`) })
	}
	wg.Wait()
	for i := range got {
		if !reflect.DeepEqual(got[i], got[0]) {
			t.Fatalf("reader %d read %+v, reader 0 %+v", i, got[i], got[0])
		}
	}
	if lines := askedLines(t, asked); !reflect.DeepEqual(lines, []string{"moonshot", "claude"}) {
		t.Fatalf("asked %q, want one run per provider shared by %d readers", lines, readers)
	}
	again := limitsOf(t, hc, `{}`)
	if !reflect.DeepEqual(again.Limits, got[0].Limits) {
		t.Errorf("a read within the minute is %+v, want the last answer %+v", again.Limits, got[0].Limits)
	}
	limitsOf(t, hc, `{"group":"night"}`)
	limitsOf(t, hc, `{"group":"night"}`)
	if lines := askedLines(t, asked); !reflect.DeepEqual(lines, []string{"moonshot", "claude", "claude night"}) {
		t.Errorf("asked %q, want one more run, for night's login", lines)
	}
}

// On the listener Limits is the operator's: a device of the operator reads
// it from the yard's own machine, as the socket answers it, and to a
// member's device it is a method the yard does not have.
func TestLimitsListener(t *testing.T) {
	t.Parallel()
	st, u, token := userYard(t)
	h := u.Handler()
	tablet, err := st.AddDevice(context.Background(), "sam", "tablet", "jo")
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result *limits.Snapshot `json:"result"`
	}
	raw := localCall(t, h, token, "Limits", `{"kind":"grok"}`)
	if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Result == nil || len(reply.Result.Limits) != 1 || reply.Result.Limits[0].Kind != "grok" {
		t.Errorf("the operator's device is answered %s (%v), want grok's entry", raw, err)
	}
	none, _ := json.Marshal(noSuchMethod("Limits"))
	if got := localCall(t, h, tablet.Token, "Limits", `{}`); got != string(none) {
		t.Errorf("sam's device is answered %s, want %s", got, none)
	}
}

// The daemon's socket and listener read through its one reader
// (HandlerLimits, SetLimits): within the minute a target runs once,
// whichever of them asks first.
func TestLimitsSharedBySocketAndListener(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"socket", "listener"} {
		t.Run(first+" first", func(t *testing.T) {
			t.Parallel()
			st, u, token := userYard(t)
			asked := limitsSource(t, st, "jo", limitsReport)
			lim := limits.NewReader()
			u.SetLimits(lim)
			sock := socket(t)
			serve(t, sock, HandlerLimits(st, nil, lim).ServeHTTP)
			hc := overSocket(sock)
			reads := map[string]func(body string) limits.Snapshot{
				"socket": func(body string) limits.Snapshot { return limitsOf(t, hc, body) },
				"listener": func(body string) limits.Snapshot {
					var reply struct {
						Result *limits.Snapshot `json:"result"`
					}
					raw := localCall(t, u.Handler(), token, "Limits", body)
					if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Result == nil {
						t.Fatalf("the listener answered %s (%v)", raw, err)
					}
					return *reply.Result
				},
			}
			second := map[string]string{"socket": "listener", "listener": "socket"}[first]
			for _, body := range []string{`{}`, `{"group":"night"}`} {
				a, b := reads[first](body), reads[second](body)
				if !reflect.DeepEqual(a.Limits, b.Limits) {
					t.Errorf("%s: the %s read %+v, the %s %+v", body, first, a.Limits, second, b.Limits)
				}
			}
			if got := askedLines(t, asked); !reflect.DeepEqual(slices.Sorted(slices.Values(got)), []string{"claude", "claude night", "moonshot"}) {
				t.Errorf("asked %q, want one run per target across the socket and the listener", got)
			}
		})
	}
}
