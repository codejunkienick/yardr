package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// envHerdr is a fake herdr logging every call to the returned file.
func envHerdr(t *testing.T, wt string) (*Herdr, string, *bytes.Buffer) {
	calls := filepath.Join(t.TempDir(), "calls")
	var logs bytes.Buffer
	h := &Herdr{YardHome: "/y", YardBin: "/bin/yardr",
		Log:    slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Socket: fakeHerdrAPI(t, calls),
		Bin: fakeHerdrBin(t, `printf '%s\n' "$*" >> `+calls+`
case "$1 $2" in
  "worktree create") echo '{"result":{"workspace":{"workspace_id":"w1"},"tab":{"tab_id":"t1"},"root_pane":{"pane_id":"p1"},"worktree":{"path":"`+wt+`"}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)}
	return h, calls, &logs
}

func readCalls(t *testing.T, path string) string {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

// checkEnvStart asserts the env file's entry reached the socket request
// that opens the pane (paneCall: workspace.create or tab.create) and
// nothing that went through the herdr binary, where a command line shows
// in ps; that the identity was not overridden by the file; that the pane
// has no editor for git to open (a crew member's and a bead agent's alike);
// and that the value shows in neither the handle nor the logs.
func checkEnvStart(t *testing.T, calls, paneCall, actor string, handle map[string]any, logs string) {
	t.Helper()
	env := envOf(apiCall(t, calls, paneCall))
	if env["LINEAR_API_KEY"] != envSecret {
		t.Errorf("%s lacks the env file's entry: %v", paneCall, env)
	}
	if env["YARDR_ACTOR"] != actor {
		t.Errorf("env file overrode the identity: %v", env)
	}
	if env["GIT_EDITOR"] != "true" {
		t.Errorf("%s lacks GIT_EDITOR=true, so a git rebase --continue in it parks on an editor: %v", paneCall, env)
	}
	if cli := cliCalls(calls); strings.Contains(cli, "--env") || strings.Contains(cli, envSecret) || strings.Contains(cli, "LINEAR_API_KEY") {
		t.Errorf("the pane environment went on a command line:\n%s", cli)
	}
	if h := fmt.Sprint(handle); strings.Contains(h, envSecret) {
		t.Errorf("handle holds the value: %s", h)
	}
	if strings.Contains(logs, envSecret) {
		t.Errorf("logs show the value:\n%s", logs)
	}
	if !strings.Contains(logs, "LINEAR_API_KEY") {
		t.Errorf("debug log lacks the key names:\n%s", logs)
	}
}

func TestStartCrewLoadsEnvFile(t *testing.T) {
	t.Parallel()
	h, calls, logs := envHerdr(t, "")
	r := store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: map[string]any{"env_file": envFileT(t, 0o600)}}
	handle, err := h.StartCrew(context.Background(), r, "")
	if err != nil {
		t.Fatal(err)
	}
	checkEnvStart(t, readCalls(t, calls), "workspace.create", "yardmaster", handle, logs.String())
}

// A crew pane's HOME, when its env_file sets one apart from the daemon's,
// reaches the pane and is kept on the handle for the indexed session reads;
// without one the handle carries none and the reads use the daemon's home.
func TestStartCrewRecordsPaneHome(t *testing.T) {
	t.Parallel()
	pane := t.TempDir()
	file := filepath.Join(t.TempDir(), "home.env")
	if err := os.WriteFile(file, []byte("HOME="+pane+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, calls, _ := envHerdr(t, "")
	r := store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: map[string]any{"kind": "agy", "env_file": file}}
	handle, err := h.StartCrew(context.Background(), r, "")
	if err != nil {
		t.Fatal(err)
	}
	if handle[paneHome] != pane {
		t.Errorf("handle pane_home = %v, want %s", handle[paneHome], pane)
	}
	if env := envOf(apiCall(t, readCalls(t, calls), "workspace.create")); env["HOME"] != pane {
		t.Errorf("pane HOME = %q, want %s", env["HOME"], pane)
	}
	h, _, _ = envHerdr(t, "")
	r = store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: map[string]any{"kind": "agy"}}
	handle, err = h.StartCrew(context.Background(), r, "")
	if err != nil {
		t.Fatal(err)
	}
	if handle[paneHome] != nil {
		t.Errorf("handle pane_home = %v, want none", handle[paneHome])
	}
}

func TestHerdrStartLoadsGroupEnvFile(t *testing.T) {
	t.Parallel()
	wt := seedEmptyRepo(t)
	h, calls, logs := envHerdr(t, wt)
	h.YardHome = t.TempDir()
	job := dispatch.Job{
		Bead:    store.Bead{ID: "yard-13", Stage: "review"},
		Group:   store.Group{Name: "yard-review", Config: map[string]any{"env_file": envFileT(t, 0o600)}},
		Depot:   &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"},
		Session: store.Session{ID: "s1"},
	}
	handle, err := h.Start(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	checkEnvStart(t, readCalls(t, calls), "tab.create", "yard-13-review", handle, logs.String())
}

func TestHerdrCodexUsesLaunchHome(t *testing.T) {
	ctx := context.Background()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Setenv("HOME", t.TempDir())
	daemon := t.TempDir()
	t.Setenv("CODEX_HOME", daemon)
	scripttest.Write(t, filepath.Join(bin, "codex"), `#!/bin/sh
if [ "$1" = delete ] && [ "$2" = --force ] && [ -f "$CODEX_HOME/$3" ]; then
  exec rm "$CODEX_HOME/$3"
fi
echo 'Error: failed to delete session' >&2
exit 1
`)
	for _, launch := range []string{"worktree", "directory", "crew"} {
		t.Run(launch, func(t *testing.T) {
			home := t.TempDir()
			file := filepath.Join(t.TempDir(), "group.env")
			put := func(path, content string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			put(file, "CODEX_HOME="+home+"\nLINEAR_API_KEY="+envSecret+"\n")
			cfg := map[string]any{"kind": "codex", "env_file": file}
			var wt string
			if launch == "worktree" {
				wt = seedEmptyRepo(t)
			}
			h, calls, logs := envHerdr(t, wt)
			h.YardHome = t.TempDir()
			depot := &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"}
			if launch == "directory" {
				depot.Kind = store.DepotDir
			}
			var handle map[string]any
			var err error
			paneCall := "tab.create"
			if launch == "crew" {
				paneCall = "workspace.create"
				handle, err = h.StartCrew(ctx, store.CrewMember{Name: "yardmaster", Dir: depot.Path, Config: cfg}, "")
			} else {
				handle, err = h.Start(ctx, dispatch.Job{
					Bead: store.Bead{ID: "yard-13", Stage: "build"}, Group: store.Group{Name: "builders", Config: cfg},
					Depot: depot, Session: store.Session{ID: "s1"},
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			callLog := readCalls(t, calls)
			actor := "yard-13-build"
			if launch == "crew" {
				actor = "yardmaster"
			}
			checkEnvStart(t, callLog, paneCall, actor, handle, logs.String())
			if got := envOf(apiCall(t, callLog, paneCall))["CODEX_HOME"]; got != home {
				t.Fatalf("pane CODEX_HOME = %q, want %q", got, home)
			}
			if got := handle[agentHomeKey]; got != home {
				t.Errorf("handle agent_home = %v, want %q", got, home)
			}
			put(file, "CODEX_HOME="+t.TempDir()+"\n")
			const id = "12345678-1234-4123-8123-123456789abc"
			handle[agentSession] = id
			path := filepath.Join(home, "sessions", "2026", "11", "13", "rollout-2026-11-13T10-00-00-"+id+".jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			put(path, `{"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":20,"output_tokens":5}}}}`+"\n")
			u, _, missing, err := h.Usage(ctx, handle, time.Time{}, false)
			if err != nil || missing != "" || u.Input != 20 || u.Output != 5 {
				t.Errorf("Usage = %+v, %q, %v, want the launch home's count", u, missing, err)
			}
			record := filepath.Join(home, id)
			put(record, "")
			if missing, err := h.Forget(ctx, handle); err != nil || missing != "" {
				t.Errorf("Forget = %q, %v, want deletion in the launch home", missing, err)
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Errorf("session record after Forget: %v, want removed", err)
			}
			daemonRecord := filepath.Join(daemon, id)
			put(daemonRecord, "")
			if missing, err := h.Forget(ctx, handle); missing != "" || err == nil || !strings.HasSuffix(err.Error(), "Error: failed to delete session") {
				t.Errorf("Forget after deletion = %q, %v, want the harness failure", missing, err)
			}
			if _, err := os.Stat(daemonRecord); err != nil {
				t.Fatalf("Forget touched the daemon's home: %v", err)
			}
			delete(handle, agentHomeKey)
			if missing, err := h.Forget(ctx, handle); err != nil || missing != "" {
				t.Errorf("Forget with a legacy handle = %q, %v, want deletion in the daemon's home", missing, err)
			}
		})
	}
}

// Kimi 2.2.0 skips its trust dialog with KIMI_CODE_TRUST_WORKSPACE=1, so
// the runner sets it only when automatic trust is allowed. Its env_file
// cannot override the harness setting or turn the bypass on when trust=false.
func TestHerdrStartSetsTrustEnv(t *testing.T) {
	t.Parallel()
	cleared := func(env map[string]string) bool {
		v, ok := env["KIMI_CODE_TRUST_WORKSPACE"]
		return ok && v == ""
	}
	start := func(t *testing.T, cfg map[string]any) map[string]string {
		t.Helper()
		wt := seedEmptyRepo(t)
		h, calls, _ := envHerdr(t, wt)
		h.YardHome = t.TempDir()
		job := dispatch.Job{
			Bead:    store.Bead{ID: "yard-13", Stage: "build"},
			Group:   store.Group{Name: "g", Config: cfg},
			Depot:   &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"},
			Session: store.Session{ID: "s1"},
		}
		if _, err := h.Start(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		return envOf(apiCall(t, readCalls(t, calls), "tab.create"))
	}
	if env := start(t, map[string]any{"kind": "kimi"}); env["KIMI_CODE_TRUST_WORKSPACE"] != "1" {
		t.Errorf("kimi tab.create lacks the harness entry: %v", env)
	}
	over := filepath.Join(t.TempDir(), "g.env")
	if err := os.WriteFile(over, []byte("KIMI_CODE_TRUST_WORKSPACE=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := start(t, map[string]any{"kind": "kimi", "env_file": over}); env["KIMI_CODE_TRUST_WORKSPACE"] != "1" {
		t.Errorf("env_file overrode the harness entry: %v", env)
	}
	if env := start(t, map[string]any{"kind": "kimi", "trust": false}); !cleared(env) {
		t.Errorf("trust=false does not clear Kimi's dialog bypass: %v", env)
	}
	trustOver := filepath.Join(t.TempDir(), "trust.env")
	if err := os.WriteFile(trustOver, []byte("KIMI_CODE_TRUST_WORKSPACE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := start(t, map[string]any{"kind": "kimi", "trust": false, "env_file": trustOver}); !cleared(env) {
		t.Errorf("env_file bypassed trust=false: %v", env)
	}
	if env := start(t, map[string]any{"kind": "claude"}); env["KIMI_CODE_TRUST_WORKSPACE"] != "" {
		t.Errorf("claude tab.create carries kimi's entry: %v", env)
	}
}

func TestStartCrewSetsTrustEnv(t *testing.T) {
	t.Parallel()
	h, calls, _ := envHerdr(t, "")
	r := store.CrewMember{Name: "kimi-security", Dir: t.TempDir(), Config: map[string]any{"kind": "kimi"}}
	if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
		t.Fatal(err)
	}
	env := envOf(apiCall(t, readCalls(t, calls), "workspace.create"))
	if env["KIMI_CODE_TRUST_WORKSPACE"] != "1" {
		t.Errorf("kimi workspace.create lacks the harness entry: %v", env)
	}
	trustOver := filepath.Join(t.TempDir(), "trust.env")
	if err := os.WriteFile(trustOver, []byte("KIMI_CODE_TRUST_WORKSPACE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, calls, _ = envHerdr(t, "")
	r.Config = map[string]any{"kind": "kimi", "trust": false, "env_file": trustOver}
	if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
		t.Fatal(err)
	}
	env = envOf(apiCall(t, readCalls(t, calls), "workspace.create"))
	if v, ok := env["KIMI_CODE_TRUST_WORKSPACE"]; !ok || v != "" {
		t.Errorf("crew env_file bypassed trust=false: %v", env)
	}

	// A Claude crew member starting in the home its pane sees seeds the
	// trust store before workspace.create.
	home := t.TempDir()
	key := realPath(home)
	storePath := filepath.Join(home, ".claude.json")
	body, err := json.Marshal(map[string]any{"projects": map[string]any{
		key: map[string]any{"hasTrustDialogAccepted": false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	homeEnv := filepath.Join(t.TempDir(), "home.env")
	if err := os.WriteFile(homeEnv, []byte("HOME="+home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, _, _ = envHerdr(t, "")
	h.YardHome = home
	r = store.CrewMember{Name: "yardmaster", Dir: home,
		Config: map[string]any{"kind": "claude", "env_file": homeEnv}}
	if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
		t.Fatal(err)
	}
	var seeded map[string]any
	if body, err := os.ReadFile(storePath); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(body, &seeded); err != nil {
		t.Fatal(err)
	}
	projects, _ := seeded["projects"].(map[string]any)
	entry, _ := projects[key].(map[string]any)
	if entry["hasTrustDialogAccepted"] != true {
		t.Fatalf("the home dir is not trusted: %v", seeded)
	}
	other := t.TempDir()
	h, _, _ = envHerdr(t, "")
	h.YardHome = home
	r.Dir = other
	if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("store created away from the home: %v", err)
	}
}

// yardr-2eka: a session the yard starts has no memory but the yard's, so a
// claude pane starts with CLAUDE_CODE_DISABLE_AUTO_MEMORY=1, crew and
// group alike. Its env file wins for the variable: 0 turns the harness's
// own memory back on. No other kind carries the variable.
func TestHerdrStartSetsMemoryOff(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, cfg map[string]any) map[string]string {
		t.Helper()
		wt := seedEmptyRepo(t)
		h, calls, _ := envHerdr(t, wt)
		h.YardHome = t.TempDir()
		job := dispatch.Job{
			Bead:    store.Bead{ID: "yard-13", Stage: "build"},
			Group:   store.Group{Name: "g", Config: cfg},
			Depot:   &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"},
			Session: store.Session{ID: "s1"},
		}
		if _, err := h.Start(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		return envOf(apiCall(t, readCalls(t, calls), "tab.create"))
	}
	if env := start(t, map[string]any{"kind": "claude"}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1" {
		t.Errorf("claude tab.create lacks the memory switch: %v", env)
	}
	on := filepath.Join(t.TempDir(), "on.env")
	if err := os.WriteFile(on, []byte("CLAUDE_CODE_DISABLE_AUTO_MEMORY=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := start(t, map[string]any{"kind": "claude", "env_file": on}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "0" {
		t.Errorf("the yard's switch overrode the env file's 0: %v", env)
	}
	for _, kind := range []string{"codex", "kimi"} {
		if env := start(t, map[string]any{"kind": kind}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "" {
			t.Errorf("%s tab.create carries claude's switch: %v", kind, env)
		}
	}
}

func TestStartCrewSetsMemoryOff(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, cfg map[string]any) map[string]string {
		t.Helper()
		h, calls, _ := envHerdr(t, "")
		r := store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: cfg}
		if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
			t.Fatal(err)
		}
		return envOf(apiCall(t, readCalls(t, calls), "workspace.create"))
	}
	if env := start(t, map[string]any{"kind": "claude"}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1" {
		t.Errorf("claude workspace.create lacks the memory switch: %v", env)
	}
	on := filepath.Join(t.TempDir(), "on.env")
	if err := os.WriteFile(on, []byte("CLAUDE_CODE_DISABLE_AUTO_MEMORY=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := start(t, map[string]any{"kind": "claude", "env_file": on}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "0" {
		t.Errorf("the yard's switch overrode the env file's 0: %v", env)
	}
	if env := start(t, map[string]any{"kind": "codex"}); env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "" {
		t.Errorf("codex workspace.create carries claude's switch: %v", env)
	}
}

// An env file the session cannot read refuses the start before herdr is
// asked for anything, as Blocked.
func TestStartRefusalsBlockBeforeHerdr(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "nope.env")
	for name, path := range map[string]string{"0644": envFileT(t, 0o644), "0640": envFileT(t, 0o640),
		"missing": missing, "directory": t.TempDir()} {
		h, calls, logs := envHerdr(t, "")
		cfg := map[string]any{"env_file": path}
		_, rerr := h.StartCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: cfg}, "")
		h.YardHome = t.TempDir()
		_, gerr := h.Start(context.Background(), dispatch.Job{Bead: store.Bead{ID: "yard-13", Stage: "new"},
			Group: store.Group{Name: "g", Config: cfg}, Depot: &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"}})
		for who, err := range map[string]error{"crew": rerr, "group": gerr} {
			if !dispatch.IsBlocked(err) {
				t.Errorf("%s %s: err = %v, want Blocked", name, who, err)
			} else if strings.Contains(err.Error(), envSecret) || !strings.Contains(err.Error(), "env_file") {
				t.Errorf("%s %s: error %q", name, who, err)
			}
		}
		if c := readCalls(t, calls); c != "" {
			t.Errorf("%s: herdr called despite the refusal:\n%s", name, c)
		}
		if strings.Contains(logs.String(), envSecret) {
			t.Errorf("%s: logs show the value", name)
		}
	}
}

// opencode 2.x takes no --model on its interactive command, so a group of
// that kind carries its model in the pane's OPENCODE_CONFIG_CONTENT, a
// whole config as JSON, and its agent starts with no --model word. No
// model sets no entry, as no flag is passed then either.
func TestHerdrStartSetsModelEnv(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, cfg map[string]any, metadata map[string]any) (map[string]string, string) {
		t.Helper()
		wt := seedEmptyRepo(t)
		h, calls, _ := envHerdr(t, wt)
		h.YardHome = t.TempDir()
		job := dispatch.Job{
			Bead:    store.Bead{ID: "yard-13", Stage: "build", Metadata: metadata},
			Group:   store.Group{Name: "g", Config: cfg},
			Depot:   &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"},
			Session: store.Session{ID: "s1"},
		}
		if _, err := h.Start(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		raw := readCalls(t, calls)
		return envOf(apiCall(t, raw, "tab.create")), cliCalls(raw)
	}
	env, cli := start(t, map[string]any{"kind": "opencode", "model": "opencode/big-pickle"}, nil)
	if env["OPENCODE_CONFIG_CONTENT"] != `{"model":"opencode/big-pickle"}` {
		t.Errorf("opencode tab.create lacks its model entry: %v", env)
	}
	if strings.Contains(cli, "--model") {
		t.Errorf("opencode's agent was started with a model flag:\n%s", cli)
	}
	if env, _ = start(t, map[string]any{"kind": "opencode", "model": "opencode/big-pickle"}, map[string]any{"model": "other/model"}); env["OPENCODE_CONFIG_CONTENT"] != `{"model":"other/model"}` {
		t.Errorf("the bead's model did not win in the entry: %v", env)
	}
	env, _ = start(t, map[string]any{"kind": "opencode"}, nil)
	if _, ok := env["OPENCODE_CONFIG_CONTENT"]; ok {
		t.Errorf("no model set an entry: %v", env)
	}
	env, cli = start(t, map[string]any{"kind": "claude", "model": "opus"}, nil)
	if _, ok := env["OPENCODE_CONFIG_CONTENT"]; ok {
		t.Errorf("claude tab.create carries opencode's entry: %v", env)
	}
	if !strings.Contains(cli, "--model opus") {
		t.Errorf("claude's agent was not started with its model flag:\n%s", cli)
	}
	// A dir depot's session takes the same entry through startDir.
	wt := seedEmptyRepo(t)
	h, calls, _ := envHerdr(t, wt)
	h.YardHome = t.TempDir()
	dir := t.TempDir()
	if _, err := h.Start(context.Background(), dispatch.Job{
		Bead:    store.Bead{ID: "yard-13", Stage: "build"},
		Group:   store.Group{Name: "g", Config: map[string]any{"kind": "opencode", "model": "opencode/big-pickle"}},
		Depot:   &store.Depot{Name: "yard", Path: dir, Base: "main", Kind: store.DepotDir},
		Session: store.Session{ID: "s1"},
	}); err != nil {
		t.Fatal(err)
	}
	if env := envOf(apiCall(t, readCalls(t, calls), "tab.create")); env["OPENCODE_CONFIG_CONTENT"] != `{"model":"opencode/big-pickle"}` {
		t.Errorf("dir depot tab.create lacks its model entry: %v", env)
	}
}

func TestStartCrewSetsModelEnv(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, cfg map[string]any) map[string]string {
		t.Helper()
		h, calls, _ := envHerdr(t, "")
		r := store.CrewMember{Name: "r", Dir: t.TempDir(), Config: cfg}
		if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
			t.Fatal(err)
		}
		return envOf(apiCall(t, readCalls(t, calls), "workspace.create"))
	}
	if env := start(t, map[string]any{"kind": "opencode", "model": "opencode/big-pickle"}); env["OPENCODE_CONFIG_CONTENT"] != `{"model":"opencode/big-pickle"}` {
		t.Errorf("opencode workspace.create lacks its model entry: %v", env)
	}
	env := start(t, map[string]any{"kind": "opencode"})
	if _, ok := env["OPENCODE_CONFIG_CONTENT"]; ok {
		t.Errorf("no model set an entry: %v", env)
	}
	env = start(t, map[string]any{"kind": "claude", "model": "opus"})
	if _, ok := env["OPENCODE_CONFIG_CONTENT"]; ok {
		t.Errorf("claude workspace.create carries opencode's entry: %v", env)
	}
}

// A crew member's herdr agent and workspace carry the yard's name, so two
// yards on one machine (herdr lists their agents together, and refuses a
// second "yardmaster") are told apart: the `name` setting, else the home's
// directory name; a yard with neither names them after the crew member alone.
func TestStartCrewNamesTheYard(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		home, setting, agent, label string
	}{
		{"/Users/jo/.yardr", "", "yardr-yardmaster", "yardr yardmaster"},
		{"/tmp/y1", "", "y1-yardmaster", "y1 yardmaster"},
		{"/tmp/y1", "Prod/Web", "prod-web-yardmaster", "Prod/Web yardmaster"},
		{"", "", "yardmaster", "yardmaster"},
	} {
		h, calls, _ := envHerdr(t, "")
		h.YardHome = tc.home
		if tc.setting != "" {
			st := storetest.New(t)
			if err := st.SetSetting(context.Background(), "name", tc.setting, "me"); err != nil {
				t.Fatal(err)
			}
			h.Store = st
			if _, err := st.PutCrew(context.Background(), store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "me"); err != nil {
				t.Fatal(err)
			}
			h.Bin = fakeHerdrBin(t, `printf '%s\n' "$*" >> `+calls+`
case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
		}
		handle, err := h.StartCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: t.TempDir()}, "")
		if err != nil {
			t.Fatal(err)
		}
		got := readCalls(t, calls)
		ws := apiCall(t, got, "workspace.create")
		if ws["label"] != tc.label || ws["focus"] != false || !strings.Contains(got, "\nagent start "+tc.agent+" --kind claude") ||
			handle["agent"] != tc.agent {
			t.Errorf("home %q, name %q: agent %v, calls:\n%s", tc.home, tc.setting, handle["agent"], got)
		}
	}
}

// listHerdr is envHerdr whose `agent list` answers with the content of the
// returned file: one agent per line, "<name> <cwd> <pane>".
func listHerdr(t *testing.T) (h *Herdr, calls, agents string) {
	h, calls, _ = envHerdr(t, "")
	agents = filepath.Join(t.TempDir(), "agents")
	h.YardHome = "/tmp/y1"
	h.Bin = fakeHerdrBin(t, `printf '%s\n' "$*" >> `+calls+`
if [ "$1 $2" = "agent list" ]; then
  printf '{"result":{"type":"agent_list","agents":['
  sep=
  while read -r name cwd pane; do
    printf '%s{"name":"%s","cwd":"%s","pane_id":"%s","agent_status":"idle"}' "$sep" "$name" "$cwd" "$pane"
    sep=,
  done < `+agents+`
  echo ']}}'
else
  echo '{"result":{"type":"ok"}}'
fi`)
	setAgents(t, agents)
	return h, calls, agents
}

func setAgents(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(append(lines, ""), "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Which of herdr's agents already is a crew member: one under the crew member's
// herdr name wherever it runs, or one under its bare name in its directory
// (herdr reports a cwd with its symlinks resolved). Not the session the
// store recorded for it, not an agent of another name or of the bare name
// somewhere else, and not an agent herdr detected but nobody named.
func TestLiveCrew(t *testing.T) {
	t.Parallel()
	real := t.TempDir()
	dir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, dir); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]any{"agent": "y1-yardmaster", "pane": "w1:p1"}
	for name, tc := range map[string]struct {
		agents []string
		handle map[string]any
		want   string // "<name> <pane>", "" for none
	}{
		"none":                         {nil, nil, ""},
		"herdr name":                   {[]string{"y1-yardmaster /elsewhere w3:p1"}, nil, "y1-yardmaster w3:p1"},
		"bare name in its dir":         {[]string{"other /x w2:p1", "yardmaster " + real + " w3:p1"}, nil, "yardmaster w3:p1"},
		"bare name elsewhere":          {[]string{"yardmaster /elsewhere w3:p1"}, nil, ""},
		"another yard's":               {[]string{"y2-yardmaster " + real + " w3:p1"}, nil, ""},
		"unnamed":                      {[]string{" " + real + " w3:p1"}, nil, ""},
		"its own recorded session":     {[]string{"y1-yardmaster " + real + " w1:p1"}, own, ""},
		"its name in another pane":     {[]string{"y1-yardmaster " + real + " w9:p1"}, own, "y1-yardmaster w9:p1"},
		"bare name beside its own":     {[]string{"y1-yardmaster " + real + " w1:p1", "yardmaster " + real + " w3:p1"}, own, "yardmaster w3:p1"},
		"bare name, a stopped handle":  {[]string{"yardmaster " + real + " w3:p1"}, own, "yardmaster w3:p1"},
		"herdr name, no handle's pane": {[]string{"y1-yardmaster " + real + " w3:p1"}, map[string]any{"agent": "y1-yardmaster"}, "y1-yardmaster w3:p1"},
	} {
		h, calls, agents := listHerdr(t)
		setAgents(t, agents, tc.agents...)
		got, err := h.LiveCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: dir, Handle: tc.handle}, "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found := ""
		if got != nil {
			found = got.Name + " " + got.Pane
		}
		if found != tc.want {
			t.Errorf("%s: found %q, want %q", name, found, tc.want)
		}
		if c := readCalls(t, calls); strings.TrimSpace(c) != "agent list" {
			t.Errorf("%s: looking did more than list agents:\n%s", name, c)
		}
	}
	// A crew member with no dir runs in the yard's home.
	h, _, agents := listHerdr(t)
	h.YardHome = dir
	setAgents(t, agents, "yardmaster "+real+" w3:p1")
	if got, err := h.LiveCrew(context.Background(), store.CrewMember{Name: "yardmaster"}, ""); err != nil || got == nil {
		t.Errorf("bare name in the yard's home: %v %v", got, err)
	}
	// herdr down: an error, never "none".
	down := &Herdr{Bin: fakeHerdrBin(t, `echo '{"error":{"code":"server_not_running","message":"no herdr server"}}' >&2; exit 1`)}
	if got, err := down.LiveCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: dir}, ""); got != nil || !dispatch.IsRuntime(err) {
		t.Errorf("herdr down: %v %v, want a runtime error", got, err)
	}
}

// Found live (2026-10-03): the daemon started yardr-yardmaster beside a
// pane that had been the yardmaster since noon. Through the dispatcher,
// under either name: the crew member is refused without a workspace being
// created or an agent started, one crew_blocked names agent and pane
// however often it is tried, and the crew member starts once the agent is
// gone.
func TestCrewNotStartedBesideALiveHerdrAgent(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []string{"yardmaster " + dir + " w7:p1", "y1-yardmaster /elsewhere w7:p1"} {
		agent, _, _ := strings.Cut(foreign, " ")
		ctx := context.Background()
		h, calls, agents := listHerdr(t)
		st := storetest.New(t)
		if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: dir}, "me"); err != nil {
			t.Fatal(err)
		}
		d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"herdr": h}}
		setAgents(t, agents, foreign)
		for range 3 {
			if err := d.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
		}
		r, _ := st.GetCrew(ctx, "yardmaster")
		got := readCalls(t, calls)
		if r.Live() || r.Failures != 0 || strings.Contains(got, "workspace.create") || strings.Contains(got, "agent start") {
			t.Fatalf("%s: started beside it: %+v\n%s", agent, r, got)
		}
		var reasons []string
		evs, _ := st.Events(ctx, r.Journal, 100)
		for _, e := range evs {
			if e.Kind == "crew_blocked" {
				reasons = append(reasons, fmt.Sprint(e.Data["reason"]))
			}
		}
		if len(reasons) != 1 || !strings.Contains(reasons[0], `"`+agent+`"`) || !strings.Contains(reasons[0], "w7:p1") {
			t.Fatalf("%s: crew_blocked = %q, want one naming agent and pane", agent, reasons)
		}
		setAgents(t, agents)
		if err := d.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		r, _ = st.GetCrew(ctx, "yardmaster")
		if got := readCalls(t, calls); !r.Live() || r.Handle["agent"] != "y1-yardmaster" || !strings.Contains(got, "workspace.create") {
			t.Fatalf("%s: not started once it was gone: %+v\n%s", agent, r, got)
		}
	}
}

// A herdr session never has the settings of the yard's server: not from the
// daemon's environment, not from an env file, and not from herdr's own,
// which a pane starts with and yardr can only set over. So each is on the
// request that opens the pane, set to nothing, which reads as unset: an
// agent's trial server, or a test it runs, does not listen on this yard's
// webhook address (yardr-t9n1).
func TestHerdrSessionsGetNoServerSettings(t *testing.T) {
	// Serial: sets the daemon's environment.
	for _, n := range serverSettingNames {
		t.Setenv(n, "the-daemons")
	}
	envFile := filepath.Join(t.TempDir(), "group.env")
	if err := os.WriteFile(envFile, []byte("LINEAR_API_KEY="+envSecret+"\nYARDR_HOOK_ADDR=127.0.0.1:1\nYARDR_WEB_ADDR=127.0.0.1:2\nYARDR_BDP_ADDR=127.0.0.1:3\nYARDR_EVENT_RETENTION=1d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(calls, paneCall string) {
		t.Helper()
		env := envOf(apiCall(t, calls, paneCall))
		for _, n := range serverSettingNames {
			if v, set := env[n]; !set || v != "" {
				t.Errorf("%s env has %s=%q (set %v), want it set to nothing: %v", paneCall, n, v, set, env)
			}
		}
		if env["LINEAR_API_KEY"] != envSecret {
			t.Errorf("%s lost the env file's other entry: %v", paneCall, env)
		}
	}

	wt := seedEmptyRepo(t)
	h, calls, _ := envHerdr(t, wt)
	h.YardHome = t.TempDir()
	job := dispatch.Job{
		Bead:    store.Bead{ID: "yard-13", Stage: "new"},
		Group:   store.Group{Name: "yard-builders", Config: map[string]any{"env_file": envFile}},
		Depot:   &store.Depot{Name: "yard", Path: t.TempDir(), Base: "main"},
		Session: store.Session{ID: "s1"},
	}
	if _, err := h.Start(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	check(readCalls(t, calls), "tab.create")

	h, calls, _ = envHerdr(t, "")
	r := store.CrewMember{Name: "yardmaster", Dir: t.TempDir(), Config: map[string]any{"env_file": envFile}}
	if _, err := h.StartCrew(context.Background(), r, ""); err != nil {
		t.Fatal(err)
	}
	check(readCalls(t, calls), "workspace.create")
}

// A crew member's handle names the shell of its pane, as a bead session's
// does: by it the store knows a command run in the pane as the crew member's,
// whatever actor the command names (store's release of a peer's bead).
// A herdr that does not tell leaves the handle without it.
func TestStartCrewRecordsItsShell(t *testing.T) {
	t.Parallel()
	h, calls, _ := envHerdr(t, "")
	h.Bin = fakeHerdrBin(t, `printf '%s\n' "$*" >> `+calls+`
case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
	handle, err := h.StartCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: t.TempDir()}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := readCalls(t, calls)
	if handle["shell_pid"] != os.Getpid() || handle["shell_start"] == nil || !strings.Contains(got, "pane process-info --pane ") {
		t.Fatalf("shell_pid = %v, shell_start = %v, want this process %d:\n%s", handle["shell_pid"], handle["shell_start"], os.Getpid(), got)
	}
	// The shell is asked for before the agent is started in it.
	if strings.Index(got, "pane process-info") > strings.Index(got, "agent start") {
		t.Fatalf("the shell was asked for after the agent started:\n%s", got)
	}
	plain, _, _ := envHerdr(t, "")
	if handle, err := plain.StartCrew(context.Background(), store.CrewMember{Name: "yardmaster", Dir: t.TempDir()}, ""); err != nil || handle["shell_pid"] != nil {
		t.Fatalf("a herdr that tells no shell: handle %v, %v", handle, err)
	}
}
