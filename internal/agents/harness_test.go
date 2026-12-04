package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"yardr.dev/yardr/internal/store"
)

// The files yardr is built with are read (a file that is not would have
// stopped the test binary at its start), every one is of the shape this
// yardr reads, and they are offered in the order the forms have always had,
// claude first: that one is what a yard is created on when nothing says
// otherwise.
func TestHarnessFiles(t *testing.T) {
	var kinds []string
	for _, h := range Harnesses {
		kinds = append(kinds, h.Kind)
		if h.Version != store.FileVersion || h.Label == "" {
			t.Errorf("%s: version %d, label %q", h.Kind, h.Version, h.Label)
		}
		if h.Models == nil {
			t.Errorf("%s has a file and no way to list its models (models)", h.Kind)
		}
		wantModel := "--model"
		if h.Kind == "opencode" {
			// opencode 2.x takes --model on run and mini only, not on the
			// interactive command yardr starts, so its file names none.
			wantModel = ""
		}
		if h.Flags.Model != wantModel {
			t.Errorf("%s model flag %q, want %q", h.Kind, h.Flags.Model, wantModel)
		}
		if named := h.Forget != nil; named != (h.Kind == "codex") {
			t.Errorf("%s: names a forget = %v; only codex does yet", h.Kind, named)
		}
		if h.Kind == "codex" && h.Forget != nil {
			if want := []string{"delete", "--force", "{session}"}; h.Forget.AfterDays != 7 || !slices.Equal(h.Forget.Args, want) {
				t.Errorf("codex forget = %+v, want 7 days and %q", *h.Forget, want)
			}
		}
		// opencode takes its model in its environment instead; no other
		// kind names one today.
		if h.Kind == "opencode" {
			if e := h.Flags.ModelEnv; e == nil || e.Var != "OPENCODE_CONFIG_CONTENT" || e.Value != `{"model":"{model}"}` {
				t.Errorf("opencode model environment %+v, want OPENCODE_CONFIG_CONTENT={\"model\":\"{model}\"}", e)
			}
		} else if h.Flags.ModelEnv != nil {
			t.Errorf("%s names a model environment %+v, want none", h.Kind, h.Flags.ModelEnv)
		}
	}
	if want := []string{"claude", "codex", "grok", "kimi", "opencode", "pi", "agy", "copilot", "kiro", "muse"}; !slices.Equal(kinds, want) {
		t.Errorf("kinds with a file: %v, want %v", kinds, want)
	}
	// How each kind takes an effort, as its file says it: Claude Code and Muse
	// by a flag, Codex as the setting its -c sets. A kind with no entry takes
	// none, and a group of it refuses the key.
	wantEffort := map[string]string{
		"agy":    "--effort {level} (low medium high xhigh max)",
		"claude": "--effort {level} (low medium high xhigh max)",
		"codex":  "-c model_reasoning_effort={level} (low medium high xhigh max ultra)",
		"muse":   "--reasoning-effort {level} (none minimal low medium high xhigh max ultra)",
	}
	for _, h := range Harnesses {
		got := ""
		if e := h.Flags.Effort; e != nil {
			got = strings.Join(e.Args, " ") + " (" + strings.Join(e.Levels, " ") + ")"
		}
		if got != wantEffort[h.Kind] {
			t.Errorf("%s: effort %q, want %q", h.Kind, got, wantEffort[h.Kind])
		}
	}
	wantProvider := map[string]string{"agy": "Google", "claude": "Anthropic", "codex": "OpenAI", "copilot": "GitHub", "grok": "xAI", "kimi": "Moonshot", "kiro": "AWS", "muse": "Meta"}
	for _, h := range Harnesses {
		if h.Provider != wantProvider[h.Kind] {
			t.Errorf("%s: provider %q, want %q", h.Kind, h.Provider, wantProvider[h.Kind])
		}
	}
	// Who each kind's program says it is, where its output was run and can be
	// cited (version_contains); the others take any program that answers.
	// Each is what the real program printed, the line it was read from.
	wantContains := map[string]string{"claude": "Claude Code", "codex": "codex-cli", "copilot": "GitHub Copilot CLI"}
	printed := map[string]string{"claude": "2.1.310 (Claude Code)", "codex": "codex-cli 0.160.1", "copilot": "GitHub Copilot CLI 1.0.117."}
	for _, h := range Harnesses {
		if got := VersionContains(h.Kind); got != wantContains[h.Kind] {
			t.Errorf("%s: version_contains %q, want %q", h.Kind, got, wantContains[h.Kind])
		}
		if line, ok := printed[h.Kind]; ok && !strings.Contains(line, VersionContains(h.Kind)) {
			t.Errorf("%s: the real output %q does not say %q", h.Kind, line, VersionContains(h.Kind))
		}
	}
}

// A kind with no file is the unknown kind: no marks, no error lines, no
// flags, no model source, no dialog answered, no login screen named.
func TestKindWithNoFile(t *testing.T) {
	for _, kind := range []string{"gemini", "cursor", "nope", ""} {
		h, ok := Lookup(kind)
		if ok || h.Marks.Input != "" || h.Marks.Message != "" || len(h.Marks.PlaceholderSGR) != 0 || h.Errors != nil || h.Dialogs != nil || h.Login != nil || h.LoginRecipe != nil || h.LoginEnv != nil || h.Background != nil || h.Model != nil || h.Trust != nil || h.ApiKey != nil || h.Onboarding != nil || h.Label != "" || h.Provider != "" ||
			h.Flags.Unattended != nil || h.Flags.Always != nil || h.Flags.Permissions != nil {
			t.Errorf("%q: %v, %+v; want nothing known", kind, ok, h)
		}
		if UnattendedArgs(kind) != nil || VersionArgs(kind) != nil || VersionContains(kind) != "" || OneShotArgs(kind, "x") != nil || TrustEnv(kind, false) != nil {
			t.Errorf("%q has flags", kind)
		}
		if ms, err := Models(h, t.Context()); ms != nil || err != nil {
			t.Errorf("%q lists models: %v, %v", kind, ms, err)
		}
	}
	if got := InstallHint("cursor"); got != "see cursor's own documentation; it must be on PATH as cursor-agent" {
		t.Errorf("install hint of a kind with no file: %q", got)
	}
	if got := InstallHint("kimi"); got != "see Kimi's own documentation; it must be on PATH as kimi" {
		t.Errorf("install hint of a kind whose file names none: %q", got)
	}
}

func TestKindConfigDefault(t *testing.T) {
	for _, c := range []struct {
		cfg  map[string]any
		want string
	}{
		{nil, DefaultKind},
		{map[string]any{}, DefaultKind},
		{map[string]any{"kind": ""}, DefaultKind},
		{map[string]any{"kind": "codex"}, "codex"},
		{map[string]any{"kind": 42}, DefaultKind},
	} {
		if got := Kind(c.cfg); got != c.want {
			t.Errorf("Kind(%v) = %q, want %q", c.cfg, got, c.want)
		}
	}
}

// What only some files say every agent runs with: Codex's are no shared
// daemon (yardr-8bhk) and no upgrade of itself at start (yardr-bcx5), and
// Kiro's is the chat subcommand, so its flags are chat's (yardr-7wq2).
func TestAlwaysFlags(t *testing.T) {
	for _, h := range Harnesses {
		want := []string(nil)
		switch h.Kind {
		case "codex":
			want = []string{"--no-daemon", "--config=check_for_update_on_startup=false"}
		case "kiro":
			want = []string{"chat"}
		}
		if !slices.Equal(h.Flags.Always, want) {
			t.Errorf("%s: always %v, want %v", h.Kind, h.Flags.Always, want)
		}
	}
}

func loadFiles(t *testing.T, files map[string]string) ([]store.Harness, error) {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return Load(fsys)
}

// A kind with a file that the display order does not name follows those it
// names, by name; and a kind is found by its aliases too.
func TestLoadOrderAndAliases(t *testing.T) {
	hs, err := loadFiles(t, map[string]string{
		"qwen.yaml":   "version: 1\nlabel: Qwen\n",
		"pi.yaml":     "version: 1\nlabel: pi\n",
		"amp.yaml":    "version: 1\nlabel: Amp\naliases: [ampcode]\n",
		"claude.yaml": "version: 1\nlabel: Claude Code\n",
		"notes.txt":   "not a harness",
	})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, h := range hs {
		kinds = append(kinds, h.Kind)
	}
	if want := []string{"claude", "pi", "amp", "qwen"}; !slices.Equal(kinds, want) {
		t.Errorf("order %v, want %v", kinds, want)
	}
	if by := index(hs); by["ampcode"].Kind != "amp" || by["amp"].Label != "Amp" {
		t.Errorf("by name: %+v", by)
	}
}

// The trust dialogs yardr answers itself: Claude Code's folder-trust
// question, Kimi's, Codex's, Muse's and agy's, each the text that marks
// it, the answers that accept it and the mark of its selected answer, as
// the harness prints them (yardr-bgnn, yardr-mdz4, yardr-q7rd). Kimi names
// two answers: 2.2.0 renamed 'Trust this folder' to 'Trust and continue'
// (yardr-k9ew). No other kind names one.
func TestTrust(t *testing.T) {
	for _, h := range Harnesses {
		if (h.Trust != nil) != (h.Kind == "claude" || h.Kind == "kimi" || h.Kind == "codex" || h.Kind == "muse" || h.Kind == "agy") {
			t.Errorf("%s: trust %+v; only claude's, kimi's, codex's, muse's and agy's files name one", h.Kind, h.Trust)
		}
	}
	claude, _ := Lookup("claude")
	if claude.Trust == nil || claude.Trust.Dialog != "Quick safety check:" || !slices.Equal(claude.Trust.Answers, []string{"Yes, I trust this folder"}) || claude.Trust.Cursor != "❯" {
		t.Errorf("claude: trust %+v", claude.Trust)
	}
	kimi, _ := Lookup("kimi")
	if kimi.Trust == nil || kimi.Trust.Dialog != "Trust this folder?" || !slices.Equal(kimi.Trust.Answers, []string{"Trust this folder", "Trust and continue"}) || kimi.Trust.Cursor != "❯" || !slices.Equal(kimi.Trust.Env, []string{"KIMI_CODE_TRUST_WORKSPACE=1"}) || !slices.Equal(kimi.Trust.EnvNames, []string{"KIMI_CODE_TRUST_WORKSPACE"}) {
		t.Errorf("kimi: trust %+v", kimi.Trust)
	}
	codex, _ := Lookup("codex")
	if codex.Trust == nil || codex.Trust.Dialog != "Trust this folder?" || !slices.Equal(codex.Trust.Answers, []string{"1. Trust and continue"}) || codex.Trust.Cursor != "›" {
		t.Errorf("codex: trust %+v", codex.Trust)
	}
	muse, _ := Lookup("muse")
	if muse.Trust == nil || muse.Trust.Dialog != "Do you trust this workspace?" || !slices.Equal(muse.Trust.Answers, []string{"1  Trust and continue"}) || muse.Trust.Cursor != "⟩" {
		t.Errorf("muse: trust %+v", muse.Trust)
	}
	agy, _ := Lookup("agy")
	if agy.Trust == nil || agy.Trust.Dialog != "Do you trust the contents of this project?" || !slices.Equal(agy.Trust.Answers, []string{"Yes, I trust this folder"}) || agy.Trust.Cursor != ">" {
		t.Errorf("agy: trust %+v", agy.Trust)
	}
}

// Kimi 2.2.0 can skip the trust dialog with KIMI_CODE_TRUST_WORKSPACE=1,
// but the runner sets this only when automatic trust is enabled. The name,
// but not the value, is exposed in JSON.
func TestTrustEnv(t *testing.T) {
	for _, h := range Harnesses {
		if (h.Trust != nil && len(h.Trust.Env) > 0) != (h.Kind == "kimi") {
			t.Errorf("%s: trust env %v; only kimi's file names any", h.Kind, h.Trust)
		}
	}
	if got := TrustEnv("kimi", true); !slices.Equal(got, []string{"KIMI_CODE_TRUST_WORKSPACE=1"}) {
		t.Errorf("kimi: trust env %v", got)
	}
	if got := TrustEnv("kimi", false); !slices.Equal(got, []string{"KIMI_CODE_TRUST_WORKSPACE="}) {
		t.Errorf("kimi trust=false: trust env %v", got)
	}
	if got := TrustEnv("cursor", true); got != nil {
		t.Errorf("a kind with no file has trust env: %v", got)
	}
}

// The switch that turns a harness's own memory off in a session the yard
// starts, as the files say it: claude's is the environment, codex's an
// argument that its own enabling argument keeps out, and no other kind names
// one (yardr-2eka).
func TestMemoryOff(t *testing.T) {
	t.Parallel()
	env, args, unless := MemoryOff("claude")
	if !slices.Equal(env, []string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"}) || args != nil || unless != nil {
		t.Errorf("claude: env %v args %v unless %v", env, args, unless)
	}
	env, args, unless = MemoryOff("codex")
	if env != nil || !slices.Equal(args, []string{"--disable", "memories"}) || !slices.Equal(unless, []string{"--enable", "memories"}) {
		t.Errorf("codex: env %v args %v unless %v", env, args, unless)
	}
	for _, kind := range []string{"kimi", "muse", "cursor", ""} {
		if env, args, unless := MemoryOff(kind); env != nil || args != nil || unless != nil {
			t.Errorf("%s: env %v args %v unless %v, want none", kind, env, args, unless)
		}
	}
}

// Where a harness keeps its own per-directory memory: claude's project
// directory encodes the working dir, every character outside letters,
// digits and "-" as "-", and nothing else names one (yardr-2eka).
func TestMemoryDir(t *testing.T) {
	t.Parallel()
	claude, ok := MemoryDir("claude", "/Users/mckean", "/Users/mckean")
	if !ok || claude != "/Users/mckean/.claude/projects/-Users-mckean/memory" {
		t.Errorf("claude home: %q, %v", claude, ok)
	}
	project, ok := MemoryDir("claude", "/Users/mckean", "/Users/mckean/projects/repos/yardr")
	if !ok || project != "/Users/mckean/.claude/projects/-Users-mckean-projects-repos-yardr/memory" {
		t.Errorf("claude project: %q, %v", project, ok)
	}
	if dir, ok := MemoryDir("codex", "/Users/mckean", "/Users/mckean"); ok || dir != "" {
		t.Errorf("codex: %q, %v, want none", dir, ok)
	}
	if dir, ok := MemoryDir("cursor", "/Users/mckean", "/Users/mckean"); ok || dir != "" {
		t.Errorf("cursor: %q, %v, want none", dir, ok)
	}
}

// Four kinds name a dialog their harness draws in place of its input:
// Kimi's question to a session that sat idle past its cache (yardr-vsen),
// Claude Code's auto mode offer (yardr-xk55), Codex's offer to switch
// models at its rate limit (yardr-dzjx) and agy's start-up notice
// (yardr-7xf1). Either of the lines a question may begin with is its
// dialog's, and no other kind has a dialog.
func TestDialogs(t *testing.T) {
	for _, h := range Harnesses {
		if (len(h.Dialogs) > 0) != (h.Kind == "kimi" || h.Kind == "claude" || h.Kind == "codex" || h.Kind == "agy") {
			t.Errorf("%s: dialogs %+v; only kimi's, claude's, codex's and agy's files name one", h.Kind, h.Dialogs)
		}
	}
	// agy's notice by its dismiss line, whatever it announces; the words
	// in a message are not it.
	agy, _ := Lookup("agy")
	for line, want := range map[string]string{
		"┃ esc to dismiss":                 "notice",
		"┃ Gemini 4 Carbon now available!": "",
		"press esc to dismiss the notice":  "",
		"┃ esc to dismiss, then continue":  "",
	} {
		got := ""
		for _, d := range agy.Dialogs {
			if d.Matches(line) {
				got = d.Dialog
			}
		}
		if got != want {
			t.Errorf("agy: %q is of dialog %q, want %q", line, got, want)
		}
	}
	// Claude Code's offer to set auto mode up (yardr-xk55), by its title as
	// the pane of a builder showed it; the same words mid-sentence are not it.
	claude, _ := Lookup("claude")
	for line, want := range map[string]string{
		"Teach auto mode about your environment?":                "auto_mode_setup",
		"Auto mode works better when it knows your environment.": "",
		"❯ 1. Yes": "",
		"It asked: Teach auto mode about your environment? I said no": "",
	} {
		got := ""
		for _, d := range claude.Dialogs {
			if d.Matches(line) {
				got = d.Dialog
			}
		}
		if got != want {
			t.Errorf("claude: %q is of dialog %q, want %q", line, got, want)
		}
	}
	kimi, _ := Lookup("kimi")
	of := func(line string) string {
		for _, d := range kimi.Dialogs {
			if d.Matches(line) {
				return d.Dialog
			}
		}
		return ""
	}
	for line, want := range map[string]string{
		"This session has been idle for 44m and is ~198k tokens.":                     "cache_menu",
		"Cache expired — the next message re-sends the entire history at full price.": "cache_menu",
		"❯ Compact and continue    one-time compact cost":                             "",
		"I saw that This session has been idle for a while":                           "",
	} {
		if got := of(line); got != want {
			t.Errorf("%q is of dialog %q, want %q", line, got, want)
		}
	}
	// Codex's offer to switch models at its rate limit (yardr-dzjx): its
	// title and its subtitle, as 0.160.1 draws them. Its selected option
	// is no line of the dialog, and neither is the error's own suggestion
	// to switch models.
	codex, _ := Lookup("codex")
	at := func(line string) string {
		for _, d := range codex.Dialogs {
			if d.Matches(line) {
				return d.Dialog
			}
		}
		return ""
	}
	for line, want := range map[string]string{
		"Approaching rate limits":                      "rate_limit_switch",
		"Switch to gpt-6-luna for lower credit usage?": "rate_limit_switch",
		"› 1. Switch to gpt-6-luna":                    "",
		"1. Switch to gpt-6-luna":                      "",
		"2. Keep current model":                        "",
		"You’ve hit your usage limit for gpt-6-astra. Switch to another model now, or try again at Oct 28th, 2026 12:35 PM.": "",
		"Switch to another model now, or try again at Oct 28th, 2026 12:35 PM.":                                              "",
		"An agent approaching rate limits soon":                                                                              "",
	} {
		if got := at(line); got != want {
			t.Errorf("codex: %q is of dialog %q, want %q", line, got, want)
		}
	}
}

// Claude Code's login screen is one a file names (yardr-m519): its menu
// of login methods and its browser sign-in, as 2.1.288 drew them with no
// credentials. Muse's is the other (yardr-dx5f): its two login methods,
// each with and without the hint that follows the selection, and its
// footer, as 1.4.9 drew them. No other kind names one.
func TestLogin(t *testing.T) {
	for _, h := range Harnesses {
		if (len(h.Login) > 0) != (h.Kind == "claude" || h.Kind == "muse") {
			t.Errorf("%s: login %+v; only claude's and muse's files name one", h.Kind, h.Login)
		}
	}
	claude, _ := Lookup("claude")
	at := func(line string) bool {
		for _, l := range claude.Login {
			if l.Matches(line) {
				return true
			}
		}
		return false
	}
	for line, want := range map[string]bool{
		"Select login method:":         true,
		"Paste code here if prompted>": true,
		"❯ 1. Claude account with subscription · Pro, Max, Team, or Enterprise": false,
		"Browser didn't open? Use the url below to sign in (c to copy)":         false,
		"Not logged in · Run /login":                                            false,
		"Please run /login to continue":                                         false,
	} {
		if got := at(line); got != want {
			t.Errorf("%q is of the login screen: %v, want %v", line, got, want)
		}
	}
	muse, _ := Lookup("muse")
	museAt := func(line string) bool {
		for _, l := range muse.Login {
			if l.Matches(line) {
				return true
			}
		}
		return false
	}
	for line, want := range map[string]bool{
		"Log in with browser · Enter to choose":          true,
		"Log in with browser":                            true,
		"Set an API key · Enter to choose":               true,
		"Set an API key":                                 true,
		"↓↑ to select · Esc to quit":                     true,
		"Muse Code 1.4.9":                                false,
		"❯ Log in with browser · Enter to choose":        false,
		"Use Up/Down or 1/2, then Enter. Esc quits.":     false,
		"muse-spark-1.3 · max · /tmp/work · Auto-review": false,
	} {
		if got := museAt(line); got != want {
			t.Errorf("%q is of the login screen: %v, want %v", line, got, want)
		}
	}
}

// The lines for a shell an agent left running in the background are the
// ones a file names: Claude Code's (yardr-zjhw: the line that ends the
// turn and the status line, as 2.1.288 drew them in two builders' panes)
// and Muse Code's (yardr-kh12: the status line under its input, read live
// from a builder's pane, 20 Oct 2026, 1.4.9). No other kind names one.
func TestBackground(t *testing.T) {
	for _, h := range Harnesses {
		if (len(h.Background) > 0) != (h.Kind == "claude" || h.Kind == "muse") {
			t.Errorf("%s: background %+v; only claude's and muse's files name one", h.Kind, h.Background)
		}
	}
	runs := func(h store.Harness, line string) bool {
		for _, b := range h.Background {
			if b.Matches(line) {
				return true
			}
		}
		return false
	}
	claude, _ := Lookup("claude")
	for line, want := range map[string]bool{
		"✻ Brewed for 48s · done 12:44 AM · 1 shell still running":     true,
		"✻ Sautéed for 8m 17s · done 1:16 AM · 2 shells still running": true,
		"⏵⏵ auto mode on · 1 shell · ← 1 agent · ↓ to manage":          true,
		"1 shell · ↓ to manage":                                        true,
		"⏵⏵ auto mode on · 3 shells":                                   true,
		"✻ Brewed for 48s · done 12:44 AM":                             false,
		"⏵⏵ auto mode on · ← 1 agent · ↓ to manage":                    false,
		"⏺ The depot test runs in 1 shell; I wait for it.":             false,
		"⏺ I saw 1 shell still running and stopped it.":                false,
		"✻ Waiting for 1 background agent to finish":                   false,
	} {
		if got := runs(claude, line); got != want {
			t.Errorf("claude: %q says background work runs: %v, want %v", line, got, want)
		}
	}
	muse, _ := Lookup("muse")
	for line, want := range map[string]bool{
		"└ ◆ Run depot test gate in worktree  running          27m 03s":           true,
		"└ ◆ Build the docs  running  5s":                                         true,
		"└ ◈ Re-run depot gate on commit  running                     5m 34s":     true,
		"└ Managed command · running · Work: work.v2.managed_bash.sha256.eb19...": false,
		"└ (ctrl+b to send to background)":                                        false,
		"◇ Checked terminal bash session — running (7s · esc to interrupt)":       false,
		"Run depot test gate in worktree  running  14m 01s":                       false,
		" Backgrounded · Run depot test gate in worktree · 5m · ctrl+o":           false,
		"◆ Ran command · Verify gate tests still … · ✓ · 0.2s · ctrl+o":           false,
		"main · ↓ to select":                               false,
		"muse-spark-1.3 · max · /tmp/work · Auto-review":   false,
		"◆ Still blocked on the gate run — no result yet.": false,
		"◆ The build is still running 5m":                  false,
	} {
		if got := runs(muse, line); got != want {
			t.Errorf("muse: %q says background work runs: %v, want %v", line, got, want)
		}
	}
}

// The models the files suggest a person pick (yardr-tv3s): each the id the
// kind's --model flag takes and the label to show it by, with the one
// frontier model a yardmaster should run on marked. Claude Code's are its
// --model aliases, which do not go stale when a version ships; the other
// ids were read from the harness's own config or session files, as each
// file's comment says. A file may name none: grok, opencode and pi name
// none, and a kind with no file has no list.
func TestOffers(t *testing.T) {
	for kind, want := range map[string][]store.Offer{
		"claude": {
			{Model: "opus", Label: "Opus 5.5", Recommended: "yardmaster"},
			{Model: "fable", Label: "Fable 5.1"},
			{Model: "sonnet", Label: "Sonnet 5"},
		},
		"codex": {
			{Model: "gpt-6-luna", Label: "GPT-6 Luna", Recommended: "yardmaster"},
			{Model: "gpt-6-astra", Label: "GPT-6 Astra"},
		},
		"kimi": {
			{Model: "kimi-code/k3", Label: "K3", Recommended: "yardmaster"},
			{Model: "kimi-code/k3-256k", Label: "K3-256k"},
			{Model: "kimi-code/kimi-for-coding", Label: "K2.8 Preview"},
		},
		"muse": {
			{Model: "muse-spark-1.3-contributor", Label: "Spark 1.3 Contributor", Recommended: "yardmaster"},
			{Model: "muse-wonder-1.0", Label: "Wonder 1.0"},
		},
		"kiro": {
			{Model: "claude-opus-5.5", Label: "Opus 5.5", Recommended: "yardmaster"},
			{Model: "auto", Label: "Auto"},
			{Model: "claude-sonnet-4.5", Label: "Sonnet 4.5"},
		},
	} {
		h, _ := Lookup(kind)
		if !slices.Equal(h.Offers, want) {
			t.Errorf("%s: offers %+v, want %+v", kind, h.Offers, want)
		}
	}
	for _, h := range Harnesses {
		marked := 0
		for _, o := range h.Offers {
			if o.Recommended != "" {
				marked++
			}
		}
		want := 0
		if len(h.Offers) > 0 {
			want = 1
		} else if h.Kind == "claude" || h.Kind == "codex" || h.Kind == "kimi" || h.Kind == "muse" || h.Kind == "kiro" {
			t.Errorf("%s names no model to pick from", h.Kind)
		}
		if marked != want {
			t.Errorf("%s: %d recommended of %d offers, want %d", h.Kind, marked, len(h.Offers), want)
		}
	}
	if h, _ := Lookup("cursor"); h.Offers != nil {
		t.Errorf("a kind with no file offers models: %+v", h.Offers)
	}
	// A file with the list passes the check, and one without it does too.
	hs, err := loadFiles(t, map[string]string{
		"claude.yaml": "version: 1\nlabel: x\noffers: [{model: a, label: A, recommended: yardmaster}, {model: b, label: B}]\n",
		"pi.yaml":     "version: 1\nlabel: pi\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hs[0].Offers) != 2 || hs[0].Offers[0].Recommended != "yardmaster" || hs[1].Offers != nil {
		t.Errorf("loaded offers: %+v, %+v", hs[0].Offers, hs[1].Offers)
	}
}

// The one hint a file has is kimi's, for a prompt at a reset that its cache
// menu keeps (yardr-5yww): the sentence the shared hint had until then,
// word for word. No other kind adds to a hint.
func TestHints(t *testing.T) {
	for _, h := range Harnesses {
		want := store.Hints{}
		if h.Kind == "kimi" {
			want.Reset = "Kimi asks what to do with a session that sat idle, and keeps the prompt until it is answered"
		}
		if h.Hints != want {
			t.Errorf("%s: hints %+v, want %+v", h.Kind, h.Hints, want)
		}
	}
	if h, _ := Lookup("cursor"); h.Hints != (store.Hints{}) {
		t.Errorf("a kind with no file has hints: %+v", h.Hints)
	}
}

// Claude Code's login command is the one recipe (yardr-p7ex): the lines
// `claude auth login` of 2.1.288 printed on pipes, with no credentials. The
// address is the one group of a whole line and nothing but https, and the
// line it waits on is read before it has ended. No other kind has a recipe.
func TestLoginRecipe(t *testing.T) {
	for _, h := range Harnesses {
		if (h.LoginRecipe != nil) != (h.Kind == "claude" || h.Kind == "codex") {
			t.Errorf("%s: login recipe %+v; only claude and codex have one", h.Kind, h.LoginRecipe)
		}
	}
	claude, _ := Lookup("claude")
	r := claude.LoginRecipe
	if strings.Join(r.Argv, " ") != "auth login" || len(r.Methods) != 2 {
		t.Fatalf("recipe: %+v", r)
	}
	if m, ok := r.Method("Anthropic Console (API usage billing)"); !ok || strings.Join(m.Args, " ") != "--console" {
		t.Errorf("the console's method: %v, %+v", ok, m)
	}
	if _, ok := r.Method("--console"); ok {
		t.Error("a flag is taken for a method's label")
	}
	const page = "https://claude.com/cai/oauth/authorize?code=true&client_id=9d1c&state=x"
	for line, want := range map[string]string{
		"If the browser didn't open, visit: " + page:                    page,
		"  If the browser didn’t open, visit: " + page + "\r":           page,
		"If the browser didn't open, visit: http://claude.com/a":        "",
		"If the browser didn't open, visit: file:///etc/passwd":         "",
		"If the browser didn't open, visit: " + page + " and more":      "",
		"Opening browser to sign in…":                                   "",
		"Browser didn't open? Use the url below to sign in (c to copy)": "",
	} {
		if got := r.Page(line); got != want {
			t.Errorf("the page of %q: %q, want %q", line, got, want)
		}
	}
	for line, want := range map[string]bool{
		"Paste code here if prompted > ": true,
		"Paste code here if prompted":    true,
		"Paste code here if prom":        false,
		"Opening browser to sign in…":    false,
	} {
		if got := r.Waits(line); got != want {
			t.Errorf("waits on %q: %v, want %v", line, got, want)
		}
	}

	codex, _ := Lookup("codex")
	r = codex.LoginRecipe
	if strings.Join(r.Argv, " ") != "login" || len(r.Methods) != 1 || r.Methods[0].Label != "ChatGPT" ||
		strings.Join(r.Methods[0].Args, " ") != "--device-auth" {
		t.Fatalf("codex recipe: %+v", r)
	}
	const codexPage = "https://auth.openai.com/codex/device"
	if got := r.Page(codexPage); got != codexPage {
		t.Errorf("codex page: %q", got)
	}
	if got := r.CodeValue("E4OI-N0Y4B"); got != "E4OI-N0Y4B" {
		t.Errorf("codex code: %q", got)
	}
	if r.Input != "" {
		t.Errorf("codex recipe names input: %q", r.Input)
	}
}

// Claude and Codex name the variables of API keys and the dialogs for one:
// other kinds are logged in some other way, and their questions are left
// for a human.
func TestLoginEnv(t *testing.T) {
	for _, h := range Harnesses {
		if (h.LoginEnv != nil) != (h.Kind == "claude" || h.Kind == "codex") {
			t.Errorf("%s: login_env %v; only claude and codex name one", h.Kind, h.LoginEnv)
		}
		if (h.ApiKey != nil) != (h.Kind == "claude") {
			t.Errorf("%s: api_key %+v; only claude names one", h.Kind, h.ApiKey)
		}
	}
	claude, _ := Lookup("claude")
	if !slices.Equal(claude.LoginEnv, []string{"ANTHROPIC_API_KEY"}) {
		t.Errorf("claude's login_env: %v", claude.LoginEnv)
	}
	k := claude.ApiKey
	if k.Dialog != "Do you want to use this API key?" || !slices.Equal(k.Answers, []string{"Yes"}) || k.Cursor != "❯" {
		t.Errorf("claude's api_key: %+v", k)
	}
	codex, _ := Lookup("codex")
	if !slices.Equal(codex.LoginEnv, []string{"CODEX_API_KEY"}) {
		t.Errorf("codex's login_env: %v", codex.LoginEnv)
	}
}

// A group's env_file is another login to read only by the entries that carry
// the login its kind's harness signs in with: its login_env, and the home_env
// of its model and session sources. What else it sets, build caps and flags,
// is no login, and a file of nothing else is the machine's, which is nil, as
// no file is. A kind whose file names no such variable has no entry that
// carries a login, and a kind with no file at all keeps every entry, since
// nothing says which does.
func TestLoginEntries(t *testing.T) {
	caps := []string{"GOMAXPROCS=2", "GOFLAGS=-trimpath", "CARGO_BUILD_JOBS=2"}
	for _, c := range []struct {
		what, kind string
		env        []string
		want       []string
	}{
		{"no entries", "claude", nil, nil},
		{"build caps alone", "claude", caps, nil},
		{"claude's home beside build caps", "claude", []string{"GOMAXPROCS=2", "CLAUDE_CONFIG_DIR=/logins/ada", "GOFLAGS=-trimpath"}, []string{"CLAUDE_CONFIG_DIR=/logins/ada"}},
		{"claude's API key", "claude", []string{"ANTHROPIC_API_KEY=sk-x", "GOMAXPROCS=2"}, []string{"ANTHROPIC_API_KEY=sk-x"}},
		{"both of claude's", "claude", []string{"CLAUDE_CONFIG_DIR=/logins/ada", "ANTHROPIC_API_KEY=sk-x"}, []string{"CLAUDE_CONFIG_DIR=/logins/ada", "ANTHROPIC_API_KEY=sk-x"}},
		{"codex's home", "codex", []string{"GOMAXPROCS=2", "CODEX_HOME=/logins/ada"}, []string{"CODEX_HOME=/logins/ada"}},
		{"pi's home", "pi", []string{"PI_CODING_AGENT_DIR=/logins/ada"}, []string{"PI_CODING_AGENT_DIR=/logins/ada"}},
		{"another kind's login", "codex", []string{"CLAUDE_CONFIG_DIR=/logins/ada", "ANTHROPIC_API_KEY=sk-x"}, nil},
		{"a harness that names no login variable", "kimi", []string{"CODEX_HOME=/logins/ada", "KIMI_HOME=/logins/ada"}, nil},
		{"a kind with no harness file", "nosuchkind", []string{"GOMAXPROCS=2", "FORGE_HOME=/logins/ada"}, []string{"GOMAXPROCS=2", "FORGE_HOME=/logins/ada"}},
	} {
		got := LoginEntries(c.kind, c.env)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: LoginEntries(%q, %q) = %q, want %q", c.what, c.kind, c.env, got, c.want)
		}
		// None left is nil, whichever way it came.
		if len(c.want) == 0 && got != nil {
			t.Errorf("%s: LoginEntries(%q, %q) = %#v, want nil", c.what, c.kind, c.env, got)
		}
	}
}

// The first-start screens a kind's file names for yardr to answer in turn
// in a fresh home (yardr-dffh): Claude Code's theme picker and its security
// notes, each as the pty read them. The picker opens with its cursor on
// Dark mode, which the ✔ marks as the current theme; the security notes
// name no cursor and are answered with Enter alone. The offer of its
// fullscreen renderer is the last: it opens with its cursor on Yes, and the
// answer is Not now, which is the second line, so the cursor is moved there.
// No other kind names any.
func TestOnboarding(t *testing.T) {
	for _, h := range Harnesses {
		if (len(h.Onboarding) > 0) != (h.Kind == "claude") {
			t.Errorf("%s: onboarding %+v; only claude's file names any", h.Kind, h.Onboarding)
		}
	}
	claude, _ := Lookup("claude")
	want := []store.Trust{
		{Dialog: "Choose the text style", Answers: []string{"✔ Dark mode"}, Cursor: "❯"},
		{Dialog: "Security notes:", Answers: []string{"Press Enter to continue…"}},
		{Dialog: "Try the new fullscreen renderer?", Answers: []string{"2. Not now"}, Cursor: "❯"},
	}
	if len(claude.Onboarding) != len(want) {
		t.Fatalf("claude's onboarding: %+v, want %d entries", claude.Onboarding, len(want))
	}
	for i, w := range want {
		got := claude.Onboarding[i]
		if got.Dialog != w.Dialog || !slices.Equal(got.Answers, w.Answers) || got.Cursor != w.Cursor || len(got.Env) != 0 {
			t.Errorf("claude's onboarding entry %d: %+v, want %+v", i+1, got, w)
		}
	}
}

// A file yardr cannot go by is refused whole, with what is wrong with it.
func TestLoadRefuses(t *testing.T) {
	// A usage entry reads the session file the model source names.
	model := "model: {home: .x, glob: '{session}.jsonl', field: m}\n"
	for name, c := range map[string]struct{ file, body, want string }{
		"another shape":                       {"claude.yaml", "version: 2\nlabel: x\n", "version 2: this yardr reads version 1"},
		"no version":                          {"claude.yaml", "label: x\n", "version 0"},
		"a field not known":                   {"claude.yaml", "version: 1\nlabel: x\nscreens: []\n", "field screens not found"},
		"no herdr kind":                       {"nope.yaml", "version: 1\nlabel: x\n", "nope is no kind herdr starts"},
		"no label":                            {"claude.yaml", "version: 1\n", "no label"},
		"a reason unknown":                    {"claude.yaml", "version: 1\nlabel: x\nerrors: [{reason: broken, pattern: '^x'}]\n", `reason "broken"`},
		"a pattern unread":                    {"claude.yaml", "version: 1\nlabel: x\nerrors: [{reason: other, pattern: '^(x'}]\n", "missing closing )"},
		"an empty pattern":                    {"claude.yaml", "version: 1\nlabel: x\nerrors: [{reason: other}]\n", `pattern ""`},
		"a dialog with no word":               {"claude.yaml", "version: 1\nlabel: x\ndialogs: [{pattern: '^x'}]\n", "no word to call the dialog by"},
		"a dialog's pattern":                  {"claude.yaml", "version: 1\nlabel: x\ndialogs: [{dialog: menu, pattern: '^(x'}]\n", "dialogs: pattern"},
		"a dialog with no pattern":            {"claude.yaml", "version: 1\nlabel: x\ndialogs: [{dialog: menu}]\n", `dialogs: pattern ""`},
		"a login's pattern":                   {"claude.yaml", "version: 1\nlabel: x\nlogin: [{pattern: '^(x'}]\n", "login: pattern"},
		"a login with no pattern":             {"claude.yaml", "version: 1\nlabel: x\nlogin: [{}]\n", `login: pattern ""`},
		"a recipe with no command":            {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {verified: {from: x 1, on: 2026-10-13}, open_url: '(https://x)'}\n", "login_recipe: no argv"},
		"a recipe not verified":               {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {argv: [login], open_url: '(https://x)'}\n", "login_recipe: verified.from"},
		"a recipe with no address":            {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {verified: {from: x 1, on: 2026-10-13}, argv: [login], open_url: 'visit'}\n", "open_url: pattern \"visit\" needs one group"},
		"a recipe's code":                     {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {verified: {from: x 1, on: 2026-10-13}, argv: [login], open_url: '(x)', code: '^(x'}\n", "code: pattern"},
		"a recipe's input":                    {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {verified: {from: x 1, on: 2026-10-13}, argv: [login], open_url: '(x)', input: '^(x'}\n", "input: pattern"},
		"a method with no flag":               {"claude.yaml", "version: 1\nlabel: x\nlogin_recipe: {verified: {from: x 1, on: 2026-10-13}, argv: [login], open_url: '(x)', methods: [{label: a}]}\n", "methods: one without label or args"},
		"a background's pattern":              {"claude.yaml", "version: 1\nlabel: x\nbackground: [{pattern: '^(x'}]\n", "background: pattern"},
		"background, no pattern":              {"claude.yaml", "version: 1\nlabel: x\nbackground: [{}]\n", `background: pattern ""`},
		"a hint not known":                    {"claude.yaml", "version: 1\nlabel: x\nhints: {idle: x}\n", "field idle not found"},
		"marks, no input":                     {"claude.yaml", "version: 1\nlabel: x\nmarks: {message: '>'}\n", "without input"},
		"marks, placeholder without input":    {"claude.yaml", "version: 1\nlabel: x\nmarks: {placeholder: 'ask'}\n", "without input"},
		"marks, hint colour without input":    {"claude.yaml", "version: 1\nlabel: x\nmarks: {placeholder_sgr: ['38;2;1;2;3']}\n", "without input"},
		"marks, hint colour no colour":        {"claude.yaml", "version: 1\nlabel: x\nmarks: {input: '>', placeholder_sgr: ['grey']}\n", `placeholder_sgr "grey"`},
		"marks, hint colour too short":        {"claude.yaml", "version: 1\nlabel: x\nmarks: {input: '>', placeholder_sgr: ['38;2;1;2']}\n", "want 38;2;r;g;b or 38;5;n"},
		"marks, hint colour out of range":     {"claude.yaml", "version: 1\nlabel: x\nmarks: {input: '>', placeholder_sgr: ['38;5;999']}\n", "want 38;2;r;g;b or 38;5;n"},
		"marks, second hint colour no colour": {"claude.yaml", "version: 1\nlabel: x\nmarks: {input: '>', placeholder_sgr: ['38;2;1;2;3', 'grey']}\n", `placeholder_sgr "grey"`},
		"trust, no answers":                   {"claude.yaml", "version: 1\nlabel: x\ntrust: {dialog: 'Are you sure?'}\n", "names its text, its accepting answers and its cursor"},
		"trust, answers empty":                {"claude.yaml", "version: 1\nlabel: x\ntrust: {dialog: 'Are you sure?', answers: [], cursor: '>'}\n", "names its text, its accepting answers and its cursor"},
		"trust, no dialog":                    {"claude.yaml", "version: 1\nlabel: x\ntrust: {answers: ['Yes']}\n", "names its text, its accepting answers and its cursor"},
		"trust, no cursor":                    {"claude.yaml", "version: 1\nlabel: x\ntrust: {dialog: 'Are you sure?', answers: ['Yes']}\n", "names its text, its accepting answers and its cursor"},
		"trust env, no KEY=VALUE":             {"claude.yaml", "version: 1\nlabel: x\ntrust: {dialog: 'Trust?', answers: ['Yes'], cursor: '>', env: ['JUSTAKEY']}\n", "trust.env: entry 1: want KEY=VALUE"},
		"trust env, bad key":                  {"claude.yaml", "version: 1\nlabel: x\ntrust: {dialog: 'Trust?', answers: ['Yes'], cursor: '>', env: ['1BAD=x']}\n", "trust.env: entry 1: want KEY=VALUE"},
		"models, two ways":                    {"claude.yaml", "version: 1\nlabel: x\nmodels: {run: [x], list: [a], pick: x}\n", "exactly one of run, file and list"},
		"models, no way":                      {"claude.yaml", "version: 1\nlabel: x\nmodels: {pick: x}\n", "exactly one of run, file and list"},
		"models, list with pick":              {"claude.yaml", "version: 1\nlabel: x\nmodels: {list: [a], pick: x}\n", "no from, to or pick"},
		"models, run with no pick":            {"claude.yaml", "version: 1\nlabel: x\nmodels: {run: [x]}\n", "pick is needed"},
		"models, pick unread":                 {"claude.yaml", "version: 1\nlabel: x\nmodels: {file: ~/x, pick: '(x'}\n", "models: pick"},
		"models, file absolute":               {"claude.yaml", "version: 1\nlabel: x\nmodels: {file: /etc/x, pick: '(x)'}\n", "not a clean path under the home"},
		"models, file climbs out":             {"claude.yaml", "version: 1\nlabel: x\nmodels: {file: '~/../x', pick: '(x)'}\n", "not a clean path under the home"},
		"models, file relative":               {"claude.yaml", "version: 1\nlabel: x\nmodels: {file: x, pick: '(x)'}\n", "not a clean path under the home"},
		"models, glob climbs out":             {"claude.yaml", "version: 1\nlabel: x\nmodels: {file: '~/a/../../*.json', pick: '(x)'}\n", "not a clean path under the home"},
		"seed, outside the home":              {"claude.yaml", "version: 1\nlabel: x\nseed: {file: ../x.json, onboarded: [a]}\n", "not a path under the home"},
		"seed, no key":                        {"claude.yaml", "version: 1\nlabel: x\nseed: {file: x.json}\n", "names no key"},
		"seed, empty key":                     {"claude.yaml", "version: 1\nlabel: x\nseed: {file: x.json, trusted: [a, '']}\n", "an empty key"},
		"memory_off, nothing":                 {"claude.yaml", "version: 1\nlabel: x\nmemory_off: {}\n", "neither env nor args"},
		"memory_off, unless alone":            {"claude.yaml", "version: 1\nlabel: x\nmemory_off: {env: [A=1], unless: [--x]}\n", "unless without args"},
		"memory_off, env no KEY=VALUE":        {"claude.yaml", "version: 1\nlabel: x\nmemory_off: {env: [A]}\n", "memory_off.env: entry 1"},
		"memory_dir, no project":              {"claude.yaml", "version: 1\nlabel: x\nmemory_dir: .x/memory\n", "memory_dir"},
		"brief_args, no dir":                  {"claude.yaml", "version: 1\nlabel: x\nbrief_args: [--add-dir]\n", "brief_args: no {dir}"},
		"any session's":                       {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 'a/*.jsonl', field: model}\n", "has no {session}"},
		"model, no field":                     {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: '{session}.jsonl'}\n", "home and field are needed"},
		"session, no home":                    {"claude.yaml", "version: 1\nlabel: x\nsession: {glob: '{session}.jsonl'}\n", "home is needed"},
		"session, no id":                      {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '*.jsonl'}\n", "glob has no {session}"},
		"session, glob escapes":               {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '../{session}.jsonl'}\n", "glob must stay"},
		"session, index no field":             {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, at: t}}\n", "file, field and at are needed"},
		"session, index no time":              {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: .}}\n", "file, field and at are needed"},
		"session, index escape":               {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: ../index.json, field: ., at: t}}\n", "file must stay"},
		"session, empty field key":            {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: a..b, at: t}}\n", "empty key"},
		"session, index at_unit":              {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: ., at: t, at_unit: h}}\n", `index: at_unit "h" is none of s, ms, us`},
		"session, index no prompt":            {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: ., at: t}}\n", "index: prompt needs type, field, open and close"},
		"session, prompt no close":            {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: ., at: t, prompt: {type: USER_INPUT, field: content, open: '<USER_REQUEST>'}}}\n", "index: prompt needs type, field, open and close"},
		"session, unknown field":              {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl', index: {file: index.json, field: ., at: t, latest: true}}\n", "field latest not found"},
		"session, no index or model":          {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: '{session}.jsonl'}\n", "no session id to read it by"},
		"a nameless preset":                   {"claude.yaml", "version: 1\nlabel: x\nflags: {permissions: [{args: [--yes]}]}\n", "without label or args"},
		"model flag is not a flag":            {"claude.yaml", "version: 1\nlabel: x\nflags: {model: model}\n", "is not a flag"},
		"model_env, no var":                   {"claude.yaml", "version: 1\nlabel: x\nflags: {model_env: {value: '{model}'}}\n", "flags.model_env.var: the variable that carries the model is needed"},
		"model_env, a var that is no name":    {"claude.yaml", "version: 1\nlabel: x\nflags: {model_env: {var: '1BAD', value: '{model}'}}\n", `flags.model_env.var: "1BAD" is no name of a variable`},
		"model_env, no model in the value":    {"claude.yaml", "version: 1\nlabel: x\nflags: {model_env: {var: X_MODEL, value: 'x'}}\n", "flags.model_env.value: {model} is in the value, once"},
		"model_env, the model twice":          {"claude.yaml", "version: 1\nlabel: x\nflags: {model_env: {var: X_MODEL, value: '{model} {model}'}}\n", "flags.model_env.value: {model} is in the value, once"},
		"model_env with a model flag":         {"claude.yaml", "version: 1\nlabel: x\nflags: {model: --model, model_env: {var: X_MODEL, value: '{model}'}}\n", "flags.model_env: a kind takes its model by its flag or by its environment, not both"},
		"model_env, a field not known":        {"claude.yaml", "version: 1\nlabel: x\nflags: {model_env: {var: X_MODEL, value: '{model}', env: X}}\n", "field env not found"},
		"effort, no flag first":               {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: ['{level}', --effort], levels: [low]}}\n", "flags.effort.args: the first word is the flag"},
		"effort, no words":                    {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {levels: [low]}}\n", "flags.effort.args: the first word is the flag"},
		"effort, no level in the words":       {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, max], levels: [low]}}\n", "flags.effort.args: {level} is in one word, once"},
		"effort, the level twice":             {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, '{level}', '{level}'], levels: [low]}}\n", "flags.effort.args: {level} is in one word, once"},
		"effort, no levels":                   {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, '{level}']}}\n", "flags.effort.levels: the levels the harness takes are needed"},
		"effort, a level with a space":        {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, '{level}'], levels: ['very high']}}\n", `flags.effort.levels: "very high" is no level`},
		"effort, an alias that is no flag":    {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, '{level}'], levels: [low], aliases: [effort]}}\n", `flags.effort.aliases: "effort" is no flag`},
		"effort, a field not known":           {"claude.yaml", "version: 1\nlabel: x\nflags: {effort: {args: [--effort, '{level}'], levels: [low], default: low}}\n", "field default not found"},
		"version text, no version flag":       {"claude.yaml", "version: 1\nlabel: x\nflags: {version_contains: Claude Code}\n", "flags.version_contains: without flags.version"},
		"two recommended":                     {"claude.yaml", "version: 1\nlabel: x\noffers: [{model: a, label: A, recommended: yardmaster}, {model: b, label: B, recommended: yardmaster}]\n", "offers: 2 recommended, want exactly one"},
		"none recommended":                    {"claude.yaml", "version: 1\nlabel: x\noffers: [{model: a, label: A}, {model: b, label: B}]\n", "offers: 0 recommended, want exactly one"},
		"an offer without a model":            {"claude.yaml", "version: 1\nlabel: x\noffers: [{label: A, recommended: yardmaster}, {model: b, label: B}]\n", "offers: one without a model id"},
		"an offer without a label":            {"claude.yaml", "version: 1\nlabel: x\noffers: [{model: a, recommended: yardmaster}, {model: b, label: B}]\n", "offers: one without a label"},
		"too few offers":                      {"claude.yaml", "version: 1\nlabel: x\noffers: [{model: a, label: A, recommended: yardmaster}]\n", "offers: 1 entries, want 2 to 4"},
		"too many offers":                     {"claude.yaml", "version: 1\nlabel: x\noffers: [{model: a, label: A, recommended: yardmaster}, {model: b, label: B}, {model: c, label: C}, {model: d, label: D}, {model: e, label: E}]\n", "offers: 5 entries, want 2 to 4"},
		"login_env, no variable":              {"claude.yaml", "version: 1\nlabel: x\nlogin_env: ['1BAD']\n", `login_env: "1BAD" is no name of a variable`},
		"login_env, named twice":              {"claude.yaml", "version: 1\nlabel: x\nlogin_env: [A_KEY, A_KEY]\n", `login_env: "A_KEY" is named twice`},
		"api_key, no answers":                 {"claude.yaml", "version: 1\nlabel: x\napi_key: {dialog: 'Use it?'}\n", "names its text, its accepting answers and its cursor"},
		"api_key, no dialog":                  {"claude.yaml", "version: 1\nlabel: x\napi_key: {answers: ['Yes']}\n", "names its text, its accepting answers and its cursor"},
		"api_key, no cursor":                  {"claude.yaml", "version: 1\nlabel: x\napi_key: {dialog: 'Use it?', answers: ['Yes']}\n", "names its text, its accepting answers and its cursor"},
		"api_key, env":                        {"claude.yaml", "version: 1\nlabel: x\napi_key: {dialog: 'Use it?', answers: ['Yes'], cursor: '>', env: ['A=1']}\n", "api_key takes no env"},
		"onboarding, no answers":              {"claude.yaml", "version: 1\nlabel: x\nonboarding: [{dialog: 'Pick one'}]\n", "onboarding: entry 1: a screen yardr answers names its text and its accepting answers"},
		"onboarding, no dialog":               {"claude.yaml", "version: 1\nlabel: x\nonboarding: [{answers: ['Yes']}]\n", "onboarding: entry 1: a screen yardr answers names its text and its accepting answers"},
		"onboarding, env":                     {"claude.yaml", "version: 1\nlabel: x\nonboarding: [{dialog: 'Pick one', answers: ['Yes'], env: ['A=1']}]\n", "onboarding: entry 1 takes no env"},
		"usage, no model":                     {"claude.yaml", "version: 1\nlabel: x\nusage: [{usage: u, input: i}]\n", "usage: without a model source"},
		"usage, no path":                      {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{input: i}]\n", "usage: entry 1: usage is needed"},
		"usage, no fields":                    {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u}]\n", "usage: entry 1: none of input, output, cache_read and cache_write names a field"},
		"usage, a field not known":            {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, total: t}]\n", "field total not found"},
		"usage, an unknown read":              {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, read: all}]\n", `usage: entry 1: read "all" is neither last nor sum`},
		"usage, a key and no sum":             {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, key: id}]\n", "usage: entry 1: key counts one line for each of its values under read: sum"},
		"usage, a key and read last":          {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, key: id, read: last}]\n", "usage: entry 1: key counts one line for each of its values under read: sum"},
		"usage, an unknown at_unit":           {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, at: t, at_unit: ns}]\n", `usage: entry 1: at_unit "ns" is none of s, ms, us`},
		"usage, cache in input of none":       {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i, cache_in_input: true}]\n", "usage: entry 1: cache_in_input names no cache_read"},
		"usage, cache in input without input": {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, cache_read: c, cache_in_input: true}]\n", "usage: entry 1: cache_in_input names no input"},
		"usage, the second entry is wrong":    {"claude.yaml", "version: 1\nlabel: x\n" + model + "usage: [{usage: u, input: i}, {usage: u}]\n", "usage: entry 2:"},
		"workspace, no field":                 {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/f.jsonl', field: m, workspace: {type: t, at: at}}\n", "workspace: field is needed"},
		"workspace, no at":                    {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/f.jsonl', field: m, workspace: {type: t, field: f}}\n", "workspace: at is needed"},
		"workspace, an unknown at_unit":       {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/f.jsonl', field: m, workspace: {field: f, at: t, at_unit: ns}}\n", `workspace: at_unit "ns" is none of s, ms, us`},
		"workspace, a field not known":        {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/f.jsonl', field: m, workspace: {field: f, at: t, when: x}}\n", "field when not found"},
		"workspace, {session} inside a word":  {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: '{session}.jsonl', field: m, workspace: {field: f, at: t}}\n", "workspace: glob"},
		"workspace, {session} twice":          {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/{session}/f.jsonl', field: m, workspace: {field: f, at: t}}\n", "workspace: glob"},
		"workspace, no field and no segment":  {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{session}/f.jsonl', field: m, workspace: {at: t}}\n", "or a {workspace} segment in the glob"},
		"workspace, field and segment":        {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{workspace}/{session}/f.jsonl', field: m, workspace: {field: f, at: t}}\n", "both name the worktree"},
		"workspace, type with segment":        {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{workspace}/{session}/f.jsonl', field: m, workspace: {type: y, at: t}}\n", "workspace: type names the line"},
		"workspace, segment inside a word":    {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/w-{workspace}/{session}/f.jsonl', field: m, workspace: {at: t}}\n", "inside a longer segment, so a matched file names no worktree"},
		"workspace, segment twice":            {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: '{workspace}/{workspace}/{session}/f.jsonl', field: m, workspace: {at: t}}\n", "more than once"},
		"workspace, segment and no at":        {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{workspace}/{session}/f.jsonl', field: m, workspace: {at_unit: us}}\n", "workspace: at is needed"},
		"model, segment and no workspace":     {"claude.yaml", "version: 1\nlabel: x\nmodel: {home: .x, glob: 's/{workspace}/{session}/f.jsonl', field: m}\n", "no workspace: block matches by it"},
		"session, segment in its glob":        {"claude.yaml", "version: 1\nlabel: x\nsession: {home: .x, glob: 's/{workspace}/{session}.jsonl'}\n", "glob holds {workspace}"},
		"forget, no days":                     {"claude.yaml", "version: 1\nlabel: x\nforget: {args: [delete, '{session}']}\n", "forget.after_days: 0 is not"},
		"forget, no arguments":                {"claude.yaml", "version: 1\nlabel: x\nforget: {after_days: 7}\n", "forget.args: the arguments"},
		"forget, no id":                       {"claude.yaml", "version: 1\nlabel: x\nforget: {after_days: 7, args: [delete, --force]}\n", "forget.args: 0 words are {session}"},
		"forget, the id twice":                {"claude.yaml", "version: 1\nlabel: x\nforget: {after_days: 7, args: [delete, '{session}', '{session}']}\n", "forget.args: 2 words are {session}"},
		"forget, the id inside a word":        {"claude.yaml", "version: 1\nlabel: x\nforget: {after_days: 7, args: [delete, '--id={session}']}\n", `forget.args: "--id={session}" holds braces`},
		"forget, no program to name":          {"claude.yaml", "version: 1\nlabel: x\nforget: {after_days: 7, args: [delete, '{session}'], program: rm}\n", "field program not found"},
	} {
		if _, err := loadFiles(t, map[string]string{c.file: c.body}); err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), c.file) {
			t.Errorf("%s: %v, want %q and the file's name", name, err, c.want)
		}
	}
	if _, err := loadFiles(t, map[string]string{
		"amp.yaml":    "version: 1\nlabel: Amp\naliases: [claude]\n",
		"claude.yaml": "version: 1\nlabel: Claude Code\n",
	}); err == nil || !strings.Contains(err.Error(), "claude is already amp's name") {
		t.Errorf("an alias that is another kind: %v", err)
	}
}

// A file names its hint's colours as SGR parameters, read in canonical
// shape; muse's are the greys its 1.4.25 hints are drawn in, and Kiro keeps
// its named words alone.
func TestPlaceholderSGR(t *testing.T) {
	hs, err := loadFiles(t, map[string]string{
		"claude.yaml": "version: 1\nlabel: x\nmarks: {input: '>', placeholder_sgr: ['38;5;007']}\n",
	})
	if err != nil || len(hs) != 1 || len(hs[0].Marks.PlaceholderSGR) != 1 || hs[0].Marks.PlaceholderSGR[0] != "38;5;7" {
		t.Fatalf("a padded colour: %+v, %v; want [38;5;7]", hs, err)
	}
	muse, ok := Lookup("muse")
	if want := []string{"38;2;103;108;116", "38;2;114;116;131"}; !ok || !slices.Equal(muse.Marks.PlaceholderSGR, want) {
		t.Errorf("muse's placeholder_sgr: %q, %v; want %q", muse.Marks.PlaceholderSGR, ok, want)
	}
	kiro, _ := Lookup("kiro")
	if len(kiro.Marks.PlaceholderSGR) != 0 {
		t.Errorf("kiro's placeholder_sgr: %q; its named words still tell it", kiro.Marks.PlaceholderSGR)
	}
}

// The model of a session is read from one line of the agent's own file: the
// string at the field's path, in a line of the type asked for. A line of
// another type, one without the field, one that is not JSON and a name the
// harness made up itself name none. Muse's lines name their type
// "payload_type" (type_field): its startup metadata and its nested
// permission records name none. pi's lines are all of type "message": only
// an assistant's names a model, and its model_change line, which says what the
// session was started with, is none of them.
func TestModelIn(t *testing.T) {
	claude, _ := Lookup("claude")
	codex, _ := Lookup("codex")
	muse, _ := Lookup("muse")
	pi, _ := Lookup("pi")
	grok, _ := Lookup("grok")
	for _, c := range []struct {
		src        *store.ModelSource
		line, want string
	}{
		// Grok's lines are trimmed from updates.jsonl of Grok 1.0.98: only a
		// user_message_chunk names the model it was sent to.
		{grok.Model, `{"timestamp":1796396400,"timestamp_us":1796396400123456,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"(the brief)"},"_meta":{"modelId":"grok-4.7","promptIndex":0}}}}`, "grok-4.7"},
		{grok.Model, `{"timestamp":1796396401,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}},"_meta":{"totalTokens":20113}}}`, ""},
		{grok.Model, `{"timestamp":1796396402,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","usage":{"inputTokens":20113,"outputTokens":9}}}}`, ""},
		{claude.Model, `{"type":"assistant","message":{"model":"claude-fable-5-1"}}`, "claude-fable-5-1"},
		{claude.Model, `{"type":"user","message":{"model":"claude-fable-5-1"}}`, ""},
		{claude.Model, `{"type":"assistant","message":{"model":"<synthetic>"}}`, ""},
		{claude.Model, `{"type":"assistant","message":"hello"}`, ""},
		{claude.Model, `{"type":"assistant","message":{"model":7}}`, ""},
		{claude.Model, `{"type":"assistant","mess`, ""},
		{claude.Model, ``, ""},
		{codex.Model, `{"type":"turn_context","payload":{"model":"gpt-6-luna"}}`, "gpt-6-luna"},
		{codex.Model, `{"type":"session_meta","payload":{"model":"other"}}`, ""},
		{muse.Model, `{"payload_type":"run.model.configured","payload":{"record":{"model_id":"muse-spark-1.3-contributor"}}}`, "muse-spark-1.3-contributor"},
		{muse.Model, `{"payload_type":"runtime.session.metadata","payload":{"record":{"model_id":"muse-spark-1.3"}}}`, ""},
		{muse.Model, `{"children":[{"child_index":0,"record_json":"{\"payload_type\":\"runtime.session.permission_format_declared\"}"}]}`, ""},
		{muse.Model, `{"type":"run.model.configured","payload":{"record":{"model_id":"muse-spark-1.3"}}}`, ""},
		{muse.Model, `{"payload_type":"run.model.configured","payload":{"record":{"model_id":7}}}`, ""},
		{muse.Model, `{"payload_type":"run.model.configured`, ""},
		{pi.Model, `{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","api":"openai-completions","provider":"deepseek","model":"deepseek-v4-flash","stopReason":"stop"}}`, "deepseek-v4-flash"},
		{pi.Model, `{"type":"message","id":"u1","parentId":"m1","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`, ""},
		{pi.Model, `{"type":"message","id":"t1","parentId":"a1","message":{"role":"toolResult","toolName":"bash","isError":false}}`, ""},
		{pi.Model, `{"type":"model_change","id":"m1","parentId":null,"provider":"deepseek","modelId":"deepseek-v4-flash"}`, ""},
		{pi.Model, `{"type":"session","version":3,"id":"s1","timestamp":"2026-10-28T09:00:00.000Z","cwd":"/work/w"}`, ""},
		{&store.ModelSource{Field: "model"}, `{"type":"anything","model":"m"}`, "m"},
		{&store.ModelSource{TypeField: "kind", Type: "a", Field: "model"}, `{"kind":"a","model":"m"}`, "m"},
		{&store.ModelSource{TypeField: "kind", Type: "a", Field: "model"}, `{"kind":"b","model":"m"}`, ""},
	} {
		if got := c.src.ModelIn([]byte(c.line)); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.src.Field, c.line, got, c.want)
		}
	}
	if got, want := codex.Model.Pattern("/h", "x1"), "/h/sessions/*/*/*/rollout-*-x1.jsonl"; got != want {
		t.Errorf("pattern %q, want %q", got, want)
	}
	if got, want := muse.Model.Pattern("/h", "x1"), "/h/sessions/[0-9]*/[0-9]*/[0-9]*/x1/session.jsonl"; got != want {
		t.Errorf("pattern %q, want %q", got, want)
	}
	// Grok's session is found under whatever worktree directory it stands in.
	if got, want := grok.Model.Pattern("/h", "x1"), "/h/sessions/*/x1/updates.jsonl"; got != want {
		t.Errorf("pattern %q, want %q", got, want)
	}
	if got, want := grok.SessionFile().Pattern("/h", "x1"), "/h/sessions/*/x1/updates.jsonl"; got != want {
		t.Errorf("session file pattern %q, want %q", got, want)
	}
	// pi's id is its file's name, which herdr's path for the session ends in.
	if got, want := pi.Model.Pattern("/h", "2026-10-28T09-00-00-000Z_s1.jsonl"), "/h/sessions/*/2026-10-28T09-00-00-000Z_s1.jsonl"; got != want {
		t.Errorf("pattern %q, want %q", got, want)
	}
}

// A line of a session file holds its worktree towards the worktree match,
// when it is of the workspace type and names one, and its own time,
// whatever its type. The Muse lines are trimmed from a real file (1.4.12):
// its first is a retained_frame wrapper with no time of its own, its
// second the metadata that names the worktree. Copilot uses session.start
// in events.jsonl to name its worktree and start time.
func TestWorkspaceIn(t *testing.T) {
	claude, _ := Lookup("claude")
	codex, _ := Lookup("codex")
	copilot, _ := Lookup("copilot")
	muse, _ := Lookup("muse")
	if muse.Model.Workspace == nil {
		t.Fatal("muse declares no workspace")
	}
	if copilot.Model.Workspace == nil {
		t.Fatal("Copilot declares no workspace")
	}
	if claude.Model.Workspace != nil || codex.Model.Workspace != nil {
		t.Fatal("Claude or Codex unexpectedly matches its sessions by worktree")
	}
	grok, _ := Lookup("grok")
	if grok.Model.Workspace == nil || grok.Model.Workspace.Field != "" || !grok.Model.WorktreeInGlob() || muse.Model.WorktreeInGlob() {
		t.Fatalf("grok's worktree is its glob's {workspace}, muse's a line's field: %+v, %+v", grok.Model, muse.Model)
	}
	grokAt := time.Date(2026, 12, 4, 13, 57, 31, 123456000, time.UTC)
	at := time.Date(2026, 10, 21, 18, 46, 17, 253217000, time.UTC)
	copilotAt := time.Date(2026, 11, 30, 10, 24, 49, 0, time.UTC)
	any := &store.ModelSource{Workspace: &store.WorkspaceSource{Field: "ws", At: "at"}}
	for _, c := range []struct {
		src       *store.ModelSource
		line      string
		workspace string
		when      time.Time
		ok        bool
	}{
		{muse.Model, `{"sequence":3,"recorded_at":1792608377253217,"payload_type":"runtime.session.metadata","payload":{"record":{"workspace_root":"/work/w"}}}`, "/work/w", at, true},
		{muse.Model, `{"sequence":3,"recorded_at":1792608377253217,"payload_type":"runtime.session.metadata","payload":{"record":{"workspace_root":"/elsewhere"}}}`, "/elsewhere", at, true},
		{copilot.Model, `{"type":"session.start","data":{"context":{"cwd":"/work/copilot"},"startTime":"2026-11-30T10:24:49Z"}}`, "/work/copilot", copilotAt, true},
		{muse.Model, `{"sequence":3,"payload_type":"runtime.session.metadata","payload":{"record":{"workspace_root":"/work/w"}}}`, "/work/w", time.Time{}, true},
		{muse.Model, `{"sequence":62,"recorded_at":1792608377253217,"payload":{"event":{"kind":"goal_usage_attribution"}}}`, "", at, true},
		{muse.Model, `{"payload_type":"run.model.configured","payload":{"record":{"model_id":"muse-spark-1.3"}}}`, "", time.Time{}, false},
		{muse.Model, `{"type":"runtime.session.metadata","recorded_at":1792608377253217,"payload":{"record":{"workspace_root":"/work/w"}}}`, "", at, true},
		{muse.Model, `{"payload_type":"runtime.session.metadata","payload":{"record":{"workspace_root":7}}}`, "", time.Time{}, false},
		{muse.Model, `{"retained_frame":"session_permission_transaction","children":[{"child_index":0,"record_json":"{\"sequence\":1,\"recorded_at\":1792608377191311}"}]}`, "", time.Time{}, false},
		{muse.Model, `{"payload_type":"runtime.session.metadata`, "", time.Time{}, false},
		{muse.Model, ``, "", time.Time{}, false},
		{claude.Model, `{"type":"assistant","timestamp":"2026-10-21T18:46:17Z"}`, "", time.Time{}, false},
		{any, `{"type":"anything","ws":"/work/w","at":"2026-10-21T18:46:17.253217Z"}`, "/work/w", at, true},
		{any, `{"ws":"/work/w"}`, "/work/w", time.Time{}, true},
		{any, `{"at":"2026-10-21T18:46:17.253217Z"}`, "", at, true},
		// Grok's lines name no worktree, its path does: a line gives its time alone.
		{grok.Model, fmt.Sprintf(`{"timestamp":%d,"timestamp_us":%d,"method":"session/update","params":{"update":{"sessionUpdate":"user_message_chunk"}}}`, grokAt.Unix(), grokAt.UnixMicro()), "", grokAt, true},
		{grok.Model, `{"timestamp":1796396400,"method":"session/update","params":{"update":{"sessionUpdate":"user_message_chunk"}}}`, "", time.Time{}, false},
		{grok.Model, `{"timestamp_us":1796396400123456,"cwd":"/work/w","params":{"update":{"workspace":"/work/w"}}}`, "", time.UnixMicro(1796396400123456).UTC(), true},
	} {
		got, ok := c.src.WorkspaceIn([]byte(c.line))
		if got.Workspace != c.workspace || !got.At.Equal(c.when) || ok != c.ok {
			t.Errorf("%s in %.80q: %+v, %v; want {%q %v}, %v", c.src.Field, c.line, got, ok, c.workspace, c.when, c.ok)
		}
	}
}

// A matched file names its session in the segment where the glob has
// {session}. A path outside the harness's own directory, one with not the
// glob's segments, and a glob that holds {session} inside a longer word,
// as codex's does, name none. herdr names a pi session by the path of its
// file, and the id is the file's name, which pi's glob holds whole.
func TestSessionIn(t *testing.T) {
	muse, _ := Lookup("muse")
	codex, _ := Lookup("codex")
	pi, _ := Lookup("pi")
	for _, c := range []struct {
		src       *store.ModelSource
		dir, path string
		want      string
		ok        bool
	}{
		{muse.Model, "/h", "/h/sessions/2026/10/21/abc/session.jsonl", "abc", true},
		{muse.Model, "/h", "/h/sessions/2026/10/21/abc/def/session.jsonl", "", false},
		{muse.Model, "/h", "/h/sessions/2026/10/21/session.jsonl", "", false},
		{muse.Model, "/h", "/h", "", false},
		{muse.Model, "/h", "/other/sessions/2026/10/21/abc/session.jsonl", "", false},
		{muse.Model, "/h", "/h/../sessions/2026/10/21/abc/session.jsonl", "", false},
		{codex.Model, "/h", "/h/sessions/2026/10/21/rollout-2026-10-21T20-10-45-x1.jsonl", "", false},
		{pi.Model, "/h", "/h/sessions/--work-w--/2026-10-28T09-00-00-000Z_s1.jsonl", "2026-10-28T09-00-00-000Z_s1.jsonl", true},
		{pi.Model, "/h", "/h/sessions/2026-10-28T09-00-00-000Z_s1.jsonl", "", false},
		{pi.Model, "/h", "/h/sessions/--work-w--/sub/2026-10-28T09-00-00-000Z_s1.jsonl", "", false},
		{pi.Model, "/h", "/other/sessions/--work-w--/2026-10-28T09-00-00-000Z_s1.jsonl", "", false},
	} {
		if got, ok := c.src.SessionIn(c.dir, c.path); got != c.want || ok != c.ok {
			t.Errorf("%s in %s under %s: %q, %v; want %q, %v", c.src.Glob, c.path, c.dir, got, ok, c.want, c.ok)
		}
	}
	// Grok's path names its worktree percent-encoded, / as %2F, in the
	// segment where its glob has {workspace}; the id stands beside it.
	grok, _ := Lookup("grok")
	for _, c := range []struct {
		dir, path string
		id        string
		worktree  string
		ok        bool
	}{
		{"/h", "/h/sessions/%2Fwork%2Fcrew/s1/updates.jsonl", "s1", "/work/crew", true},
		{"/h", "/h/sessions/%2Fwork%2Fyard%2Fwt%2Fyardr-ab.c_d~e/s1/updates.jsonl", "s1", "/work/yard/wt/yardr-ab.c_d~e", true},
		{"/h", "/h/sessions/%2Fwork%2Fa%20b%2B/s1/updates.jsonl", "s1", "/work/a b+", true},
		{"/h", "/h/sessions/%2Fwork%2Fbad%ZZ/s1/updates.jsonl", "s1", "", false},
		{"/h", "/h/sessions/s1/updates.jsonl", "", "", false},
		{"/h", "/other/sessions/%2Fwork%2Fcrew/s1/updates.jsonl", "", "", false},
	} {
		id, okID := grok.Model.SessionIn(c.dir, c.path)
		worktree, ok := grok.Model.WorktreeInPath(c.dir, c.path)
		if id != c.id || okID != (c.id != "") || worktree != c.worktree || ok != c.ok {
			t.Errorf("grok %s: id %q, %v, worktree %q, %v; want %q, %q, %v", c.path, id, okID, worktree, ok, c.id, c.worktree, c.ok)
		}
	}
	if w, ok := muse.Model.WorktreeInPath("/h", "/h/sessions/2026/10/21/abc/session.jsonl"); ok || w != "" {
		t.Errorf("muse's glob holds no {workspace}, and its path named %q", w)
	}
}

// A trust dialog's answers arrive as one string or a list, and the file's
// old `answer` still reads as one (yardr-tzkk): a renamed answer is one
// added line, and a file written either way reads. Both keys at once is
// refused, as a key the dialog has none of.
func TestTrustAnswerForms(t *testing.T) {
	file := func(trust string) map[string]string {
		return map[string]string{"claude.yaml": "version: 1\nlabel: x\ntrust:\n" + trust}
	}
	for _, c := range []struct {
		name  string
		trust string
		want  []string
	}{
		{"a list", "  dialog: 'Sure?'\n  answers: ['Yes', 'Yes please']\n  cursor: '>'\n", []string{"Yes", "Yes please"}},
		{"one string", "  dialog: 'Sure?'\n  answers: 'Yes'\n  cursor: '>'\n", []string{"Yes"}},
		{"the old answer", "  dialog: 'Sure?'\n  answer: 'Yes'\n  cursor: '>'\n", []string{"Yes"}},
		{"a list under the old answer", "  dialog: 'Sure?'\n  answer: ['Yes', 'Yes please']\n  cursor: '>'\n", []string{"Yes", "Yes please"}},
	} {
		hs, err := loadFiles(t, file(c.trust))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := hs[0].Trust.Answers; !slices.Equal(got, c.want) {
			t.Errorf("%s: answers %q, want %q", c.name, got, c.want)
		}
	}
	for name, trust := range map[string]string{
		"both keys":                    "  dialog: 'Sure?'\n  answer: 'Yes'\n  answers: ['Yes']\n  cursor: '>'\n",
		"answers a number":             "  dialog: 'Sure?'\n  answers: 3\n  cursor: '>'\n",
		"a number among answers":       "  dialog: 'Sure?'\n  answers: ['Yes', 3]\n  cursor: '>'\n",
		"a key the dialog has none of": "  dialog: 'Sure?'\n  answers: ['Yes']\n  cursor: '>'\n  colour: red\n",
	} {
		if _, err := loadFiles(t, file(trust)); err == nil {
			t.Errorf("%s: loaded, want refused", name)
		} else if name == "both keys" && !strings.Contains(err.Error(), "under two names") {
			t.Errorf("%s: error %q, want it to name the two keys", name, err)
		} else if name == "a key the dialog has none of" && !strings.Contains(err.Error(), "field colour not found") {
			t.Errorf("%s: error %q, want it to name the key", name, err)
		}
	}
}

// One line of a pane shows a trust dialog's mark at either edge, and one
// of its answers exact with the cursor off, the cursor saying which is
// selected. The runner answers by this, and the daemon tells a dialog with
// none of the answers by it.
func TestTrustShowsLines(t *testing.T) {
	claude, _ := Lookup("claude")
	yes := claude.Trust.Answers[0]
	for line, want := range map[string]bool{
		"Quick safety check:": true,
		"Quick safety check: Is this a project you created or one you trust?": true,
		"own code). Quick safety check:":                                      true,
		"Quick safety checklist:":                                             false,
		"the Quick safety check: is over":                                     false,
		" ❯ " + yes:                                                           false,
	} {
		if got := claude.Trust.ShowsDialog(line); got != want {
			t.Errorf("ShowsDialog(%q) = %v, want %v", line, got, want)
		}
	}
	for _, c := range []struct {
		line     string
		answer   string
		selected bool
	}{
		{" ❯ " + yes, yes, true},
		{"   " + yes, yes, false},
		{yes, yes, false},
		{"   No, exit", "", false},
		{"❯ Please choose " + yes, "", false},
		{"I typed: " + yes + ", honest", "", false},
		{"Quick safety check:", "", false},
	} {
		if answer, selected := claude.Trust.ShowsAnswer(c.line); answer != c.answer || selected != c.selected {
			t.Errorf("ShowsAnswer(%q) = %q, %v; want %q, %v", c.line, answer, selected, c.answer, c.selected)
		}
	}
}

// The installed harness's version is the first line its file's version
// flags print; "" when there is nothing to ask or no answer to read.
func TestHarnessVersion(t *testing.T) {
	ctx := context.Background()
	if got := HarnessVersion(ctx, "cursor"); got != "" {
		t.Errorf("a kind with no file: version %q, want none", got)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := HarnessVersion(ctx, "kimi"); got != "" {
		t.Errorf("a harness not installed here: version %q, want none", got)
	}
	// The scripts sleep by absolute path: PATH above holds the fake tool
	// alone, so a bare sleep would fail and answer at once instead. The
	// hanging one execs its sleep, so the timeout kills the sleeper itself
	// instead of leaving it holding the output pipe open.
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "kimi"), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A script's start alone is slow under load, so the answering cases run
	// under a bound far longer than a person's (the doctor tests' shape);
	// the slow stand-in below runs under the bound itself, and only the
	// hanging case runs short.
	old := harnessVersionTimeout
	harnessVersionTimeout = 30 * time.Second
	defer func() { harnessVersionTimeout = old }()
	write("#!/bin/sh\necho\necho 'kimi-code 2.9.9 (ae6bbc1 2026-10-20)'\necho noise\n")
	if got, want := HarnessVersion(ctx, "kimi"), "kimi-code 2.9.9 (ae6bbc1 2026-10-20)"; got != want {
		t.Errorf("version %q, want %q", got, want)
	}
	write("#!/bin/sh\necho boom >&2\nexit 1\n")
	if got := HarnessVersion(ctx, "kimi"); got != "" {
		t.Errorf("a failing harness: version %q, want none", got)
	}
	// Past the old five seconds, within the twenty now allowed: a slow
	// answer still yields its version.
	harnessVersionTimeout = old
	write("#!/bin/sh\n/bin/sleep 6\necho 'kimi-code 2.9.9 (ae6bbc1 2026-10-20)'\n")
	if got, want := HarnessVersion(ctx, "kimi"), "kimi-code 2.9.9 (ae6bbc1 2026-10-20)"; got != want {
		t.Errorf("a slow harness: version %q, want %q", got, want)
	}
	write("#!/bin/sh\nexec /bin/sleep 30\n")
	harnessVersionTimeout = 50 * time.Millisecond
	if got := HarnessVersion(ctx, "kimi"); got != "" {
		t.Errorf("a hanging harness: version %q, want none", got)
	}
}

// Claude adds input and cache; Muse and Codex input already includes cache;
// pi names its own fields for the same three.
func TestContextSource(t *testing.T) {
	for _, h := range Harnesses {
		if h.Kind == "pi" {
			if h.Context == nil || h.Context.TypeField != "message.role" || h.Context.Type != "assistant" ||
				h.Context.Usage != "message.usage" || !slices.Equal(h.Context.Tokens, []string{"input", "cacheRead", "cacheWrite"}) ||
				h.Context.Window != 0 || h.Context.WindowField != "" {
				t.Fatalf("pi's context source = %+v", h.Context)
			}
			continue
		}
		if h.Kind == "claude" {
			if h.Context == nil || h.Context.Type != "assistant" || h.Context.Usage != "message.usage" || h.Context.Window != 0 {
				t.Fatalf("claude's context source = %+v", h.Context)
			}
			continue
		}
		if h.Kind == "muse" {
			if h.Context == nil || h.Context.TypeField != "payload.event.kind" || h.Context.Type != "model_completed" ||
				h.Context.Usage != "payload.event.usage" || !slices.Equal(h.Context.Tokens, []string{"input_tokens"}) || h.Context.Window != 1007997 {
				t.Fatalf("Muse's context source = %+v", h.Context)
			}
			continue
		}
		if h.Kind == "codex" {
			if h.Context == nil || h.Context.TypeField != "payload.type" || h.Context.Type != "token_count" ||
				h.Context.Usage != "payload.info.last_token_usage" || !slices.Equal(h.Context.Tokens, []string{"input_tokens"}) ||
				h.Context.Window != 0 || h.Context.WindowField != "payload.info.model_context_window" {
				t.Fatalf("Codex's context source = %+v", h.Context)
			}
			continue
		}
		if h.Kind == "copilot" {
			if h.Context == nil || h.Context.Type != "session.usage_record" ||
				h.Context.Usage != "data.usage" || !slices.Equal(h.Context.Tokens, []string{"inputTokens", "cacheReadTokens", "cacheWriteTokens"}) {
				t.Fatalf("Copilot's context source = %+v", h.Context)
			}
			if h.Session == nil || h.Session.Home != ".copilot" ||
				h.Session.Glob != "session-state/{session}/events.jsonl" {
				t.Fatalf("Copilot's session locator = %+v", h.Session)
			}
			continue
		}
		if h.Kind == "grok" {
			if h.Context == nil || h.Context.Type != "" || h.Context.Usage != "params._meta" ||
				!slices.Equal(h.Context.Tokens, []string{"totalTokens"}) || h.Context.Window != 256000 ||
				h.Context.WindowFile != "signals.json" || h.Context.WindowField != "contextWindowTokens" ||
				h.Context.ResetType != "" || h.Context.ModelField != "" {
				t.Fatalf("Grok's context source = %+v", h.Context)
			}
			continue
		}
		if h.Kind == "agy" {
			windows := map[string]int{}
			if h.Context != nil {
				windows = h.Context.ModelWindows
			}
			if h.Context == nil || h.Context.Type != "PLANNER_RESPONSE" || h.Context.Usage != "." ||
				!slices.Equal(h.Context.Tokens, []string{"input_tokens", "cache_read_tokens"}) ||
				h.Context.ResetType != "CHECKPOINT" || h.Context.ModelField != "model" || h.Context.Window != 0 ||
				len(windows) != 24 || windows["gemini-4-hydrogen-high"] != 1048576 ||
				windows["gemini-3.8-flash-low"] != 1048576 || windows["claude-opus-5-5-high"] != 1000000 ||
				windows["claude-sonnet-5-5-medium"] != 1000000 || windows["gpt-oss-120b-medium"] != 131072 {
				t.Fatalf("agy's context source = %+v", h.Context)
			}
			for _, effort := range []string{"low", "medium", "high", "xhigh"} {
				model := "gemini-4-neon-" + effort
				if got := windows[model]; got != 1048576 {
					t.Errorf("%s window = %d, want 1048576", model, got)
				}
			}
			for _, id := range []string{"gemini-pro-orchestrator", "gemini-pro-orchestrator-neon", "gemini-pro-orchestrator-argon"} {
				if _, has := windows[id]; has {
					t.Fatalf("agy's model windows name %s, whose pairing states no window", id)
				}
			}
			if h.Session == nil || h.Session.Home != ".gemini/antigravity-cli" ||
				h.Session.Glob != "brain/{session}/.system_generated/logs/transcript.jsonl" || h.Session.Index == nil ||
				h.Session.Index.File != "cache/last_conversations.json" || h.Session.Index.Field != "." || h.Session.Index.At != "created_at" {
				t.Fatalf("agy's session locator = %+v", h.Session)
			}
			// The newlines are part of the wrapper: the prompt stands on a line of its own.
			if want := (store.SessionPrompt{Type: "USER_INPUT", Field: "content", Open: "<USER_REQUEST>\n", Close: "\n</USER_REQUEST>"}); h.Session.Index.Prompt == nil || *h.Session.Index.Prompt != want {
				t.Fatalf("agy's first prompt = %+v, want %+v", h.Session.Index.Prompt, want)
			}
			if h.Model != nil {
				t.Fatal("agy declares a model reader; the session keeps its group's configured model")
			}
			continue
		}
		if h.Context != nil {
			t.Errorf("%s names a context source: %+v", h.Kind, h.Context)
		}
	}
	claude, _ := Lookup("claude")
	lines := []string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":7}}}`,
		`not json at all`,
		`{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":200,"output_tokens":3}}}`,
		`{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"API Error"}],"usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}},"isApiErrorMessage":true}`,
	}
	var used int
	var ok bool
	for _, line := range lines {
		if n, has := claude.Context.UsageIn([]byte(line)); has {
			used, ok = n, true
		}
	}
	// The errored turn's all-zero usage is no reading, so the good turn
	// before it stands.
	if !ok || used != 202 {
		t.Fatalf("last use = %d, %v; want 202, true", used, ok)
	}
	// A usage object with none of the fields is no reading.
	if n, ok := claude.Context.UsageIn([]byte(`{"type":"assistant","message":{"usage":{"output_tokens":3}}}`)); ok || n != 0 {
		t.Fatalf("output tokens alone = %d, %v; want 0, false", n, ok)
	}
	// A file that names its own token fields and type key is read by those.
	custom := store.ContextSource{Type: "turn", TypeField: "kind", Usage: "use", Tokens: []string{"total_tokens"}}
	if n, ok := custom.UsageIn([]byte(`{"kind":"turn","use":{"total_tokens":9}}`)); !ok || n != 9 {
		t.Fatalf("custom source = %d, %v; want 9, true", n, ok)
	}
	if _, ok := custom.UsageIn([]byte(`{"type":"turn","use":{"total_tokens":9}}`)); ok {
		t.Fatal("the type is read from type_field, not type")
	}

	// Grok's lines are trimmed from updates.jsonl of Grok 1.0.98 (4 Dec 2026),
	// content and ids left out: every line of a request carries its size at
	// params._meta.totalTokens, net of what Grok trimmed from it, and the
	// lines with no _meta (the user's, a turn's end) read nothing. The last
	// is the session's: 53,319 here, as its signals.json said.
	grok, _ := Lookup("grok")
	used, ok = 0, false
	for _, c := range []struct {
		line string
		used int
		ok   bool
	}{
		{`{"timestamp":1796396400,"timestamp_us":1796396400123456,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"user_message_chunk","_meta":{"modelId":"grok-4.7","promptIndex":0}}}}`, 0, false},
		{`{"timestamp":1796396404,"timestamp_us":1796396404000000,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk"},"_meta":{"totalTokens":20113,"requestTrimmedTokens":0,"updateType":"thought"}}}`, 20113, true},
		{`{"timestamp":1796396409,"timestamp_us":1796396409000000,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"t1"},"_meta":{"totalTokens":48211,"requestTrimmedTokens":0}}}`, 48211, true},
		// Grok trimmed 3,000 tokens from this request: the total already falls by them.
		{`{"timestamp":1796396415,"timestamp_us":1796396415000000,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"},"_meta":{"totalTokens":53319,"requestTrimmedTokens":3000}}}`, 53319, true},
		{`{"timestamp":1796396416,"timestamp_us":1796396416000000,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","usage":{"inputTokens":121432,"outputTokens":1205,"totalTokens":122637,"cachedReadTokens":98112,"cacheCreationTokens":0}},"_meta":{"agentTimestampMs":1796396416000}}}`, 0, false},
	} {
		n, has := grok.Context.UsageIn([]byte(c.line))
		if n != c.used || has != c.ok {
			t.Errorf("grok in %.90q: %d, %v; want %d, %v", c.line, n, has, c.used, c.ok)
		}
		if has {
			used, ok = n, true
		}
	}
	if !ok || used != 53319 || 100*used/grok.Context.Window != 20 {
		t.Errorf("grok's last use = %d, %v; want 53,319, 20%% of 256k", used, ok)
	}

	// pi's lines are trimmed from real session files of pi 0.84.3 (session
	// format 3): the first seven are one session's, with three turns at 150k
	// of use, nearly all of it cache read; the next two are the first turns of
	// another, the first of which writes the cache the second reads. A
	// message's type is always "message" and its role is in message.role. What
	// is left out is each message's content, its ids and its cost.
	pi, _ := Lookup("pi")
	for _, c := range []struct {
		line string
		used int
		ok   bool
	}{
		{`{"type":"session","version":3,"id":"s1","timestamp":"2026-10-28T09:00:00.000Z","cwd":"/work/w"}`, 0, false},
		{`{"type":"model_change","id":"m1","parentId":null,"provider":"kimi-coding","modelId":"k3"}`, 0, false},
		{`{"type":"message","id":"u1","parentId":"m1","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`, 0, false},
		{`{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","provider":"kimi-coding","model":"k3","usage":{"input":809,"output":188,"cacheRead":149760,"cacheWrite":0,"cacheWrite1h":0,"reasoning":69,"totalTokens":150757},"stopReason":"toolUse"}}`, 150569, true},
		{`{"type":"message","id":"t1","parentId":"a1","message":{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"ok"}],"isError":false}}`, 0, false},
		{`{"type":"message","id":"a2","parentId":"t1","message":{"role":"assistant","provider":"kimi-coding","model":"k3","usage":{"input":367,"output":163,"cacheRead":150528,"cacheWrite":0,"cacheWrite1h":0,"reasoning":0,"totalTokens":151058},"stopReason":"toolUse"}}`, 150895, true},
		{`{"type":"message","id":"a3","parentId":"t2","message":{"role":"assistant","provider":"kimi-coding","model":"k3","usage":{"input":329,"output":789,"cacheRead":150784,"cacheWrite":0,"cacheWrite1h":0,"reasoning":34,"totalTokens":151902},"stopReason":"toolUse"}}`, 151113, true},
		{`{"type":"message","id":"b1","parentId":"u2","message":{"role":"assistant","provider":"github-copilot","model":"claude-sonnet-4.6","usage":{"input":3,"output":142,"cacheRead":0,"cacheWrite":4551,"cacheWrite1h":0,"reasoning":27,"totalTokens":4696},"stopReason":"toolUse"}}`, 4554, true},
		{`{"type":"message","id":"b2","parentId":"t3","message":{"role":"assistant","provider":"github-copilot","model":"claude-sonnet-4.6","usage":{"input":1,"output":249,"cacheRead":4551,"cacheWrite":275,"cacheWrite1h":0,"reasoning":0,"totalTokens":5076},"stopReason":"stop"}}`, 4827, true},
		// The same turn with what pi's source fills for a cache kept an hour:
		// the part of cacheWrite that was, which is not added again.
		{`{"type":"message","id":"b2","parentId":"t3","message":{"role":"assistant","provider":"github-copilot","model":"claude-sonnet-4.6","usage":{"input":1,"output":249,"cacheRead":4551,"cacheWrite":275,"cacheWrite1h":275,"reasoning":0,"totalTokens":5076},"stopReason":"stop"}}`, 4827, true},
	} {
		if used, ok := pi.Context.UsageIn([]byte(c.line)); used != c.used || ok != c.ok {
			t.Errorf("pi in %.90q: %d, %v; want %d, %v", c.line, used, ok, c.used, c.ok)
		}
	}
}

// A context source without a usage path, without a locator for the
// session file it reads, or with an empty token field is refused, not
// half read.
func TestContextSourceChecked(t *testing.T) {
	model := "model:\n  home: .x\n  glob: s/{session}.jsonl\n  field: m.model\n"
	session := "session:\n  home: .x\n  glob: s/{session}.jsonl\n  index:\n    file: index.json\n    field: .\n    at: at\n" +
		"    prompt:\n      type: USER_INPUT\n      field: content\n      open: \"<USER_REQUEST>\\n\"\n      close: \"\\n</USER_REQUEST>\"\n"
	for name, body := range map[string]string{
		"no usage":              "version: 1\nlabel: Q\n" + model + "context:\n  type: assistant\n",
		"no model":              "version: 1\nlabel: Q\ncontext:\n  type: assistant\n  usage: message.usage\n",
		"no field":              "version: 1\nlabel: Q\n" + model + "context:\n  type: assistant\n  usage: message.usage\n  tokens: [input_tokens, '']\n",
		"negative window":       "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window: -1\n",
		"two windows":           "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window: 258400\n  window_field: info.window\n",
		"empty key":             "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window_field: info..window\n",
		"model without windows": "version: 1\nlabel: Q\n" + session + "context:\n  usage: .\n  model_field: model\n",
		"windows without model": "version: 1\nlabel: Q\n" + session + "context:\n  usage: .\n  model_windows: {x: 123456}\n",
		"fixed and model window": "version: 1\nlabel: Q\n" + session +
			"context:\n  usage: .\n  window: 123456\n  model_field: model\n  model_windows: {x: 123456}\n",
		"nonpositive model window": "version: 1\nlabel: Q\n" + session + "context:\n  usage: .\n  model_field: model\n  model_windows: {x: 0}\n",
		"reset on usage type":      "version: 1\nlabel: Q\n" + session + "context:\n  usage: .\n  type: reply\n  reset_type: reply\n",
		"reset without type":       "version: 1\nlabel: Q\n" + session + "context:\n  usage: .\n  reset_type: done\n",
		"window file, no field":    "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window_file: signals.json\n",
		"window file in a dir":     "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window_file: ../signals.json\n  window_field: w\n",
		"window file the dir":      "version: 1\nlabel: Q\n" + model + "context:\n  usage: message.usage\n  window_file: ..\n  window_field: w\n",
		"window file and model": "version: 1\nlabel: Q\n" + session +
			"context:\n  usage: .\n  window_file: signals.json\n  window_field: w\n  model_field: model\n  model_windows: {x: 123456}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadFiles(t, map[string]string{"qwen.yaml": body}); err == nil {
				t.Fatalf("loaded: %s", body)
			}
		})
	}
	if _, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" + model +
		"context:\n  type: assistant\n  usage: message.usage\n"}); err != nil {
		t.Fatalf("a whole source is refused: %v", err)
	}
	if _, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" + session +
		"context:\n  type: PLANNER_RESPONSE\n  usage: .\n"}); err != nil {
		t.Fatalf("a source on an indexed session locator is refused: %v", err)
	}
	if _, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" +
		"session:\n  home: .x\n  glob: s/{session}.jsonl\n" +
		"context:\n  type: PLANNER_RESPONSE\n  usage: .\n"}); err == nil {
		t.Fatalf("a source on a session locator with no index or model loaded")
	}
	if hs, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" + model +
		"context:\n  usage: message.usage\n  window: 123456\n"}); err != nil || hs[0].Context.Window != 123456 {
		t.Fatalf("declared window: %v, %v", hs, err)
	}
	if hs, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" + model +
		"context:\n  usage: message.usage\n  window_field: info.window\n"}); err != nil || hs[0].Context.WindowField != "info.window" {
		t.Fatalf("reported window: %v, %v", hs, err)
	}
	// A window read beside the session file may have a window until it is there.
	if hs, err := loadFiles(t, map[string]string{"qwen.yaml": "version: 1\nlabel: Q\n" + model +
		"context:\n  usage: message.usage\n  window_file: signals.json\n  window_field: w\n  window: 256000\n"}); err != nil || hs[0].Context.WindowFile != "signals.json" {
		t.Fatalf("window beside the session file: %v, %v", hs, err)
	}
}

// What a session used is read from lines of the agent's own file. These are
// trimmed from real transcripts, read on 22 Oct 2026: the builder session of
// yardr-mnc8 (Claude Code 2.1.288), the review of the same bead (codex-cli
// 0.160.1), and the review-security session of yardr-58xw (Muse Code 1.4.11)
// with four single records of other Muse sessions. What is left out is what no
// reading names: message content, bookkeeping keys, the rate limits, the text
// of the user line, and a Muse record's ids and owner keys.
var (
	// The first lines of the builder session: the user's, then 8 assistant
	// lines that are 5 messages, since the lines of one message repeat its
	// usage (the first message has one line, the second two, the third three).
	claudeLines = []string{
		`{"type":"user","timestamp":"2026-10-21T19:34:43.883Z","message":{"role":"user","content":"(the brief)"}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:48.246Z","message":{"id":"msg_011CgFweBRXKGoR2hEx6yoiJ","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":19126,"cache_read_input_tokens":27018,"output_tokens":107,"output_tokens_details":{"thinking_tokens":0}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:52.398Z","message":{"id":"msg_011CgFweY4kkJxVFnA6eEYRm","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":13583,"cache_read_input_tokens":46144,"output_tokens":168,"output_tokens_details":{"thinking_tokens":19}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:53.257Z","message":{"id":"msg_011CgFweY4kkJxVFnA6eEYRm","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":13583,"cache_read_input_tokens":46144,"output_tokens":168,"output_tokens_details":{"thinking_tokens":19}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:55.873Z","message":{"id":"msg_011CgFwerz3BxAP2kKW4BjFm","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":1802,"cache_read_input_tokens":59727,"output_tokens":339,"output_tokens_details":{"thinking_tokens":52}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:56.499Z","message":{"id":"msg_011CgFwerz3BxAP2kKW4BjFm","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":1802,"cache_read_input_tokens":59727,"output_tokens":339,"output_tokens_details":{"thinking_tokens":52}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:34:57.579Z","message":{"id":"msg_011CgFwerz3BxAP2kKW4BjFm","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":1802,"cache_read_input_tokens":59727,"output_tokens":339,"output_tokens_details":{"thinking_tokens":52}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:35:00.199Z","message":{"id":"msg_011CgFwfBJctjAPdtfzqaDWx","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":5325,"cache_read_input_tokens":61529,"output_tokens":137,"output_tokens_details":{"thinking_tokens":0}}}}`,
		`{"type":"assistant","timestamp":"2026-10-21T19:35:02.968Z","message":{"id":"msg_011CgFwfN32WcU1xs6fcMw4q","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":1079,"cache_read_input_tokens":66854,"output_tokens":180,"output_tokens_details":{"thinking_tokens":0}}}}`,
	}
	// The last line of that file, whole: Claude Code's own totals as it exited,
	// one entry for each model it called.
	claudeCostState = `{"type":"cost-state","sessionId":"4b176be6-9160-4463-9056-17f3f0c8a34f","totalCostUSD":8.198233400000003,"totalAPIDuration":901193,"totalAPIDurationWithoutRetries":898403,"totalToolDuration":332809,"totalLinesAdded":474,"totalLinesRemoved":0,"totalDuration":2155171,"startTime":1792611279681,"modelUsage":{"claude-haiku-4-5-20251001":{"inputTokens":960,"outputTokens":23,"thinkingTokens":0,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"webSearchRequests":0,"costUSD":0.001075},"claude-opus-5-5":{"inputTokens":752,"outputTokens":74978,"thinkingTokens":17031,"cacheReadInputTokens":23562912,"cacheCreationInputTokens":247751,"webSearchRequests":0,"costUSD":8.197158400000003}},"hasUnknownModelCost":false}`
	// The review session: lines that are no count (the turn's start, its
	// context, and a per-call record that carries a usage object but no
	// payload.type), then the session's first, 27th and last token_count. The
	// last is the session's total: 11,714,314 input, 11,487,872 of them
	// cached, and 45,824 output.
	codexLines = []string{
		`{"timestamp":"2026-10-21T20:10:45.638Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"timestamp":"2026-10-21T20:10:48.457Z","ordinal":7,"type":"turn_context","payload":{"model":"gpt-6-luna"}}`,
		`{"timestamp":"2026-10-21T20:10:53.936Z","ordinal":15,"type":"token_usage_record","payload":{"response_id":"resp_0a65e4e92bef6c0a016ad91c4ad7188191af4581bc55501c19","usage":{"input_tokens":18104,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":368,"reasoning_output_tokens":62,"total_tokens":18472}}}`,
		`{"timestamp":"2026-10-21T20:10:55.310Z","ordinal":21,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":18104,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":368,"reasoning_output_tokens":62,"total_tokens":18472},"last_token_usage":{"input_tokens":18104,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":368,"reasoning_output_tokens":62,"total_tokens":18472},"model_context_window":258400}}}`,
		`{"timestamp":"2026-10-21T20:14:55.079Z","ordinal":291,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":2879571,"cached_input_tokens":2709248,"cache_write_input_tokens":0,"output_tokens":25036,"reasoning_output_tokens":17421,"total_tokens":2904607},"last_token_usage":{"input_tokens":147789,"cached_input_tokens":146688,"cache_write_input_tokens":0,"output_tokens":450,"reasoning_output_tokens":211,"total_tokens":148239},"model_context_window":258400}}}`,
		`{"timestamp":"2026-10-21T20:34:17.164Z","ordinal":681,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":11714314,"cached_input_tokens":11487872,"cache_write_input_tokens":0,"output_tokens":45824,"reasoning_output_tokens":33352,"total_tokens":11760138},"last_token_usage":{"input_tokens":194899,"cached_input_tokens":193408,"cache_write_input_tokens":0,"output_tokens":114,"reasoning_output_tokens":33,"total_tokens":195013},"model_context_window":258400}}}`,
	}
	// A token_count that carries no info. Constructed: none of the files read
	// has one, but the key is there for a call that has not been counted yet.
	codexNoInfo = `{"timestamp":"2026-10-21T20:34:18.000Z","ordinal":682,"type":"event_msg","payload":{"type":"token_count","info":null}}`
	// The review-security session of yardr-58xw (Muse Code 1.4.11, session
	// 01a15ff7-2751-7242-aac0-8b7ab996e852), in the order of its file: the 41
	// goal_usage_attribution records with tokens (24 of the main agent, 17 of
	// side sessions), the first tool record and the first reminder record, which
	// hold zeros, and its first three model_completed lines, which carry the
	// tokens of the main agent's records a second time and are no reading. The
	// keys no reading names are left out, but for sequence, which finds the line
	// in the file. Section 2 has the session as 205,114 fresh input, 1,752,134
	// cache read and 26,241 output; Muse reports its input as 1,957,248.
	museLines = strings.Split(strings.TrimSpace(`
{"sequence":62,"recorded_at":1792611402569623,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":27979,"output_tokens":111,"cached_tokens":0,"reasoning_tokens":6,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":63,"recorded_at":1792611402574676,"payload":{"event":{"kind":"model_completed","usage":{"input_tokens":27979,"output_tokens":111,"cached_tokens":0,"cache_write_tokens":0,"cache_read_tokens":0,"reasoning_tokens":6},"finish_reason":"tool_calls","model":"muse-spark-1.3-contributor","estimated_prompt_tokens":28257}}}
{"sequence":76,"recorded_at":1792611402731623,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"tool","quantity":{"unit":"tokens","reported":false,"input_tokens":0,"output_tokens":0,"cached_tokens":0,"reasoning_tokens":0,"main_llm_steps":0},"owner":{"requester_kind":"main"}}}}}
{"sequence":94,"recorded_at":1792611406610256,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":36689,"output_tokens":182,"cached_tokens":27633,"reasoning_tokens":54,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":95,"recorded_at":1792611406623611,"payload":{"event":{"kind":"model_completed","usage":{"input_tokens":36689,"output_tokens":182,"cached_tokens":27633,"cache_write_tokens":0,"cache_read_tokens":27633,"reasoning_tokens":54},"finish_reason":"tool_calls","model":"muse-spark-1.3-contributor","estimated_prompt_tokens":36945}}}
{"sequence":131,"recorded_at":1792611409361356,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":44285,"output_tokens":120,"cached_tokens":36593,"reasoning_tokens":10,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":132,"recorded_at":1792611409379240,"payload":{"event":{"kind":"model_completed","usage":{"input_tokens":44285,"output_tokens":120,"cached_tokens":36593,"cache_write_tokens":0,"cache_read_tokens":36593,"reasoning_tokens":10},"finish_reason":"tool_calls","model":"muse-spark-1.3-contributor","estimated_prompt_tokens":44541}}}
{"sequence":151,"recorded_at":1792611410214922,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":15467,"output_tokens":461,"cached_tokens":0,"reasoning_tokens":285,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":174,"recorded_at":1792611414888354,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":44852,"output_tokens":89,"cached_tokens":44273,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":212,"recorded_at":1792611420014088,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":58244,"output_tokens":115,"cached_tokens":44785,"reasoning_tokens":7,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":230,"recorded_at":1792611420427190,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18596,"output_tokens":552,"cached_tokens":15345,"reasoning_tokens":363,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":261,"recorded_at":1792611453966577,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":59078,"output_tokens":3404,"cached_tokens":58225,"reasoning_tokens":3056,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":288,"recorded_at":1792611454689412,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":16135,"output_tokens":451,"cached_tokens":15217,"reasoning_tokens":287,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":312,"recorded_at":1792611458774096,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":62424,"output_tokens":251,"cached_tokens":58993,"reasoning_tokens":20,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":364,"recorded_at":1792611517802153,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":63666,"output_tokens":6252,"cached_tokens":62321,"reasoning_tokens":5831,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":392,"recorded_at":1792611518439601,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":16366,"output_tokens":543,"cached_tokens":15985,"reasoning_tokens":353,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":419,"recorded_at":1792611532949848,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":70800,"output_tokens":1454,"cached_tokens":63601,"reasoning_tokens":1205,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":446,"recorded_at":1792611533230280,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18732,"output_tokens":825,"cached_tokens":16241,"reasoning_tokens":600,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":470,"recorded_at":1792611536022789,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":73824,"output_tokens":155,"cached_tokens":70769,"reasoning_tokens":51,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":502,"recorded_at":1792611543033576,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":74362,"output_tokens":837,"cached_tokens":73713,"reasoning_tokens":190,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":531,"recorded_at":1792611543450491,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":17180,"output_tokens":265,"cached_tokens":15217,"reasoning_tokens":96,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":554,"recorded_at":1792611546801911,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":75737,"output_tokens":159,"cached_tokens":74353,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":572,"recorded_at":1792611569378628,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18844,"output_tokens":554,"cached_tokens":17009,"reasoning_tokens":336,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":577,"recorded_at":1792611569417929,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"reminder","quantity":{"unit":"tokens","reported":false,"input_tokens":0,"output_tokens":0,"cached_tokens":0,"reasoning_tokens":0,"main_llm_steps":0},"owner":{"requester_kind":"main"}}}}}
{"sequence":599,"recorded_at":1792611583474904,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":76368,"output_tokens":728,"cached_tokens":75633,"reasoning_tokens":45,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":617,"recorded_at":1792611583692464,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":19419,"output_tokens":378,"cached_tokens":18673,"reasoning_tokens":205,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":640,"recorded_at":1792611588886002,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":77743,"output_tokens":156,"cached_tokens":76273,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":658,"recorded_at":1792611604150773,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":16815,"output_tokens":257,"cached_tokens":15217,"reasoning_tokens":86,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":683,"recorded_at":1792611607407799,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":78001,"output_tokens":243,"cached_tokens":77681,"reasoning_tokens":59,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":703,"recorded_at":1792611652038385,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":17057,"output_tokens":242,"cached_tokens":16625,"reasoning_tokens":65,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":728,"recorded_at":1792611659056492,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":78380,"output_tokens":469,"cached_tokens":77937,"reasoning_tokens":117,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":746,"recorded_at":1792611659278356,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":17386,"output_tokens":277,"cached_tokens":16881,"reasoning_tokens":108,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":769,"recorded_at":1792611663173012,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":78940,"output_tokens":137,"cached_tokens":78321,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":805,"recorded_at":1792611666750006,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":79247,"output_tokens":187,"cached_tokens":78833,"reasoning_tokens":44,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":822,"recorded_at":1792611967037447,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":17848,"output_tokens":865,"cached_tokens":17265,"reasoning_tokens":641,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":848,"recorded_at":1792611973978802,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":79893,"output_tokens":352,"cached_tokens":79217,"reasoning_tokens":280,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":867,"recorded_at":1792612115141839,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18714,"output_tokens":292,"cached_tokens":17649,"reasoning_tokens":122,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":899,"recorded_at":1792612130508088,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":80837,"output_tokens":1363,"cached_tokens":79857,"reasoning_tokens":609,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":917,"recorded_at":1792612130695913,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":19373,"output_tokens":518,"cached_tokens":18545,"reasoning_tokens":355,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":941,"recorded_at":1792612136685117,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":82260,"output_tokens":288,"cached_tokens":80753,"reasoning_tokens":196,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":959,"recorded_at":1792612136855729,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":17512,"output_tokens":348,"cached_tokens":15217,"reasoning_tokens":178,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":986,"recorded_at":1792612147828208,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":82950,"output_tokens":1176,"cached_tokens":82161,"reasoning_tokens":491,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":1003,"recorded_at":1792612148035677,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18022,"output_tokens":375,"cached_tokens":17265,"reasoning_tokens":200,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
{"sequence":1026,"recorded_at":1792612152967445,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":84144,"output_tokens":92,"cached_tokens":0,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":1058,"recorded_at":1792612156345898,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":84332,"output_tokens":89,"cached_tokens":84081,"reasoning_tokens":0,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}
{"sequence":1076,"recorded_at":1792612156566996,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":18747,"output_tokens":629,"cached_tokens":17777,"reasoning_tokens":433,"main_llm_steps":0},"owner":{"requester_kind":"reminder"}}}}}
`), "\n")
	// A main call whose output holds its reasoning: output 435, of which 337 is
	// reasoning (session 01a15ffe-04a4-7ae1-bc89-6a8e20c19124, sequence 103).
	museReasoning = `{"sequence":103,"recorded_at":1792611858226113,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":29089,"output_tokens":435,"cached_tokens":25457,"reasoning_tokens":337,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}`
	// Of the 69,243 records that have reasoning on 22 Oct, the one with the most
	// of it in its output: 25,292 of 25,649, 98.6 per cent (session
	// 01a14165-7534-7ec2-a648-1eb7f034afe9, sequence 216).
	museMostReasoning = `{"sequence":216,"recorded_at":1792098848491005,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":41572,"output_tokens":25649,"cached_tokens":38001,"reasoning_tokens":25292,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}`
	// A record stamped 1792616839253217, which is 21:07:19.253217 UTC on 21 Oct
	// 2026 (session 01a16049-dfbc-72a3-93be-66c25007dd7e, sequence 62).
	museInstant = `{"sequence":62,"recorded_at":1792616839253217,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"provider","quantity":{"unit":"tokens","reported":true,"input_tokens":28072,"output_tokens":111,"cached_tokens":0,"reasoning_tokens":5,"main_llm_steps":1},"owner":{"requester_kind":"main"}}}}}`
	// The call that wrote the summary of a compaction, which the session paid
	// for (session 01a12c6d-3a28-7761-95fc-cad9c797e536, sequence 15808).
	museCompaction = `{"sequence":15808,"recorded_at":1791751513262918,"payload":{"event":{"kind":"goal_usage_attribution","record":{"usage_family":"compaction","quantity":{"unit":"tokens","reported":true,"input_tokens":229076,"output_tokens":1783,"cached_tokens":0,"reasoning_tokens":0,"main_llm_steps":0},"owner":{"requester_kind":"main"}}}}}`
)

// tally is what src reads from lines as the runner reads a file: each line
// through UsageIn, and those that read added in the order of the file.
func tally(src store.UsageSource, lines ...string) (store.Usage, bool) {
	t := src.Tally()
	for _, line := range lines {
		if l, ok := src.UsageIn([]byte(line)); ok {
			t.Add(l)
		}
	}
	return t.Usage()
}

// Claude's file, Codex's and Muse's say where a session's count is read, and
// their own entries, run over lines of real transcripts, give the figures the
// design reads off the whole files (docs/design/2026-10-21-yardr-qbqq-session-tokens.md,
// section 2): Claude Code's own totals with its side calls added to the main
// model's, the message lines of the fallback counted once for each message.id
// and not once for each line, Codex's last token_count, and the sum of Muse's
// records over a whole session, its side calls included. The input stays as
// the harness reports it and the fresh input is beside it: the same number for
// Claude, whose input is apart from its cache, and the input less the cache for
// Codex and Muse, whose input holds it. No other kind names a source yet.
func TestUsageSources(t *testing.T) {
	for _, h := range Harnesses {
		if want := map[string]int{"claude": 2, "codex": 1, "copilot": 2, "muse": 1, "grok": 1}[h.Kind]; len(h.Usage) != want {
			t.Errorf("%s names %d usage sources, want %d", h.Kind, len(h.Usage), want)
		}
	}

	claude, _ := Lookup("claude")
	totals, lines := claude.Usage[0], claude.Usage[1]
	if totals.Partial || !lines.Partial {
		t.Errorf("partial: cost-state %v, message lines %v; only the lines fall short of the session", totals.Partial, lines.Partial)
	}
	session := append(slices.Clone(claudeLines), claudeCostState)

	// Opus 752 / 74,978 / 23,562,912 / 247,751, and Haiku's 960 and 23 for the
	// calls that have no line of their own. Claude reports its input apart from
	// its cache, so the fresh input is that input.
	if got, ok := tally(totals, session...); !ok || got != (store.Usage{Input: 752 + 960, FreshInput: 752 + 960, Output: 74978 + 23, CacheRead: 23562912, CacheWrite: 247751}) {
		t.Errorf("cost-state reads %+v, %v", got, ok)
	}
	// A session still running has written no cost-state line: that is no count,
	// not a count of 0, so the caller can wait for it.
	if got, ok := tally(totals, claudeLines...); ok {
		t.Errorf("a file with no cost-state line reads %+v", got)
	}
	l, ok := totals.UsageIn([]byte(claudeCostState))
	if !ok || !l.At.IsZero() || l.Key != "" {
		t.Errorf("cost-state line: %+v, %v; it has no time of its own and no key", l, ok)
	}

	// 5 messages in 8 lines: counted once for each message.id, not once for each line.
	if got, ok := tally(lines, session...); !ok || got != (store.Usage{Input: 10, FreshInput: 10, Output: 931, CacheRead: 261272, CacheWrite: 40915}) {
		t.Errorf("message lines read %+v, %v; want each of the 5 messages once", got, ok)
	}
	every := lines
	every.Key = ""
	if got, _ := tally(every, session...); got != (store.Usage{Input: 16, FreshInput: 16, Output: 1777, CacheRead: 426870, CacheWrite: 58102}) {
		t.Errorf("every line read %+v; this is what the key keeps out", got)
	}
	l, ok = lines.UsageIn([]byte(claudeLines[1]))
	if want := time.Date(2026, 10, 21, 19, 34, 48, 246_000_000, time.UTC); !ok || !l.At.Equal(want) || l.Key != "msg_011CgFweBRXKGoR2hEx6yoiJ" ||
		l.Usage != (store.Usage{Input: 2, FreshInput: 2, Output: 107, CacheRead: 27018, CacheWrite: 19126}) {
		t.Errorf("first assistant line: %+v, %v", l, ok)
	}
	for _, line := range []string{claudeLines[0], claudeCostState} {
		if l, ok := lines.UsageIn([]byte(line)); ok {
			t.Errorf("the message lines read %s: %+v", line[:20], l)
		}
	}

	copilot, _ := Lookup("copilot")
	copilotRecord := `{"type":"session.usage_record","data":{"usage":{"inputTokens":28947,"outputTokens":55,"cacheReadTokens":0,"cacheWriteTokens":28937,"reasoningTokens":40,"model":"claude-haiku-4.5"}}}`
	copilotShutdown := `{"type":"session.shutdown","data":{"accountingSnapshot":{"modelMetrics":{"claude-haiku-4.5":{"usage":{"inputTokens":28947,"outputTokens":55,"cacheReadTokens":0,"cacheWriteTokens":28937}}},"totalPremiumRequestCost":0.33}}}`
	if got, ok := tally(copilot.Usage[0], copilotRecord, copilotShutdown); !ok ||
		got != (store.Usage{Input: 28947, FreshInput: 28947, Output: 55, CacheRead: 0, CacheWrite: 28937}) {
		t.Errorf("Copilot shutdown reads %+v, %v", got, ok)
	}
	if got, ok := tally(copilot.Usage[1], copilotRecord); !ok ||
		got != (store.Usage{Input: 28947, FreshInput: 28947, Output: 55, CacheRead: 0, CacheWrite: 28937}) ||
		!copilot.Usage[1].Partial {
		t.Errorf("Copilot fallback reads %+v, %v, partial %v", got, ok, copilot.Usage[1].Partial)
	}
	if got, ok := copilot.Context.UsageIn([]byte(copilotRecord)); !ok ||
		got != 28947+28937 {
		t.Errorf("Copilot context reads %d, %v", got, ok)
	}

	// The context source reads the lines it always did: the last assistant
	// line's input and cache tokens, 2 + 1,079 + 66,854.
	var used int
	for _, line := range session {
		if n, has := claude.Context.UsageIn([]byte(line)); has {
			used = n
		}
	}
	if used != 2+1079+66854 {
		t.Errorf("claude's context use over the same lines = %d, want 67935", used)
	}

	codex, _ := Lookup("codex")
	last := codex.Usage[0]
	if last.Partial {
		t.Error("codex's last token_count falls short of the session")
	}
	// No token_count yet is no count; each one after is the running total, so
	// the last read is the session's. Its input is Codex's own, the cache in it,
	// and the fresh input beside it is that input less the cache.
	if got, ok := tally(last, codexLines[:3]...); ok {
		t.Errorf("lines before the first token_count read %+v", got)
	}
	for _, c := range []struct {
		upto int
		want store.Usage
	}{
		{4, store.Usage{Input: 18104, FreshInput: 18104, Output: 368}},
		{5, store.Usage{Input: 2879571, FreshInput: 2879571 - 2709248, Output: 25036, CacheRead: 2709248}},
		{6, store.Usage{Input: 11714314, FreshInput: 11714314 - 11487872, Output: 45824, CacheRead: 11487872}},
	} {
		if got, ok := tally(last, codexLines[:c.upto]...); !ok || got != c.want {
			t.Errorf("first %d lines read %+v, %v; want %+v", c.upto, got, ok, c.want)
		}
	}
	// A token_count with no info is passed over, and so is the per-call record
	// whose usage object sits beside no payload.type: neither takes the place
	// of the total before it.
	for _, line := range []string{codexNoInfo, codexLines[2]} {
		if l, ok := last.UsageIn([]byte(line)); ok {
			t.Errorf("%s read: %+v", line[:60], l)
		}
	}
	if got, _ := tally(last, append(slices.Clone(codexLines), codexNoInfo)...); got.Output != 45824 {
		t.Errorf("a token_count with no info after the total changed it to %+v", got)
	}
	l, ok = last.UsageIn([]byte(codexLines[5]))
	if want := time.Date(2026, 10, 21, 20, 34, 17, 164_000_000, time.UTC); !ok || !l.At.Equal(want) {
		t.Errorf("last token_count's time: %v, %v; want %v", l.At, ok, want)
	}

	muse, _ := Lookup("muse")
	records := muse.Usage[0]
	if records.Partial {
		t.Error("muse's sum of the records falls short of the session")
	}
	// Muse writes no total, so the session's count is the sum of its records:
	// the review-security session of yardr-58xw adds up to section 2's row for
	// it, 205,114 fresh input, 1,752,134 cache read and 26,241 output, with the
	// input as Muse reports it, 1,957,248, beside the fresh input. The same
	// records hold 16,984 reasoning tokens, which are inside the output and are
	// not added to it.
	if got, ok := tally(records, museLines...); !ok || got != (store.Usage{Input: 1957248, FreshInput: 205114, Output: 26241, CacheRead: 1752134}) {
		t.Errorf("muse's records read %+v, %v; want 205,114 fresh input, 1,752,134 cache read, 26,241 output", got, ok)
	}
	// The 41 records with tokens and the tool and reminder records are read,
	// each with a time to place it by; the model_completed lines carry the
	// same tokens a second time and are not.
	reads := 0
	for _, line := range museLines {
		if l, ok := records.UsageIn([]byte(line)); ok {
			reads++
			if l.At.IsZero() {
				t.Errorf("muse record has no time: %.80s", line)
			}
		}
	}
	if reads != 43 {
		t.Errorf("muse's source reads %d of the %d lines, want the 43 usage records", reads, len(museLines))
	}
	for _, c := range []struct {
		name, line string
		want       store.Usage
	}{
		// 435 is the output; 337 of it is thinking. Added on top the call would
		// have 772 output tokens.
		{"reasoning inside the output", museReasoning, store.Usage{Input: 29089, FreshInput: 29089 - 25457, Output: 435, CacheRead: 25457}},
		{"the most reasoning in an output", museMostReasoning, store.Usage{Input: 41572, FreshInput: 41572 - 38001, Output: 25649, CacheRead: 38001}},
		// The call that wrote a compaction's summary is a call of the session.
		{"a compaction call", museCompaction, store.Usage{Input: 229076, FreshInput: 229076, Output: 1783}},
	} {
		if l, ok := records.UsageIn([]byte(c.line)); !ok || l.Usage != c.want {
			t.Errorf("muse, %s: %+v, %v; want %+v", c.name, l.Usage, ok, c.want)
		}
	}
	// recorded_at is Unix time in microseconds.
	l, ok = records.UsageIn([]byte(museInstant))
	if want := time.Date(2026, 10, 21, 21, 7, 19, 253_217_000, time.UTC); !ok || !l.At.Equal(want) {
		t.Errorf("muse record's time: %v, %v; want %v", l.At, ok, want)
	}

	// Grok writes each turn's tokens once, on its turn_completed line, so the
	// session's count is their sum. Synthetic content in Grok 1.0.98's shape,
	// with the counts of two real turns: the input includes its cache read,
	// so the fresh input is the input less it; the reasoning is inside the
	// output and is not added; the cache writes of real turns are 0, and one
	// that is not is read as the write. A turn ended with no usage, and the
	// lines of other types, add nothing.
	grok, _ := Lookup("grok")
	turns := grok.Usage[0]
	if turns.Partial {
		t.Error("grok's sum of its turns falls short of the session")
	}
	grokLines := []string{
		`{"timestamp":1796396400,"timestamp_us":1796396400123456,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"user_message_chunk","_meta":{"modelId":"grok-4.7","promptIndex":0}}}}`,
		`{"timestamp":1796396404,"method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk"},"_meta":{"totalTokens":20113,"requestTrimmedTokens":0}}}`,
		`{"timestamp":1796396416,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn","usage":{"inputTokens":121432,"outputTokens":1205,"totalTokens":122637,"cachedReadTokens":98112,"cacheCreationTokens":0,"reasoningTokens":611,"modelCalls":4}}}}`,
		`{"timestamp":1796396500,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","stop_reason":"cancelled"}}}`,
		`{"timestamp":1796396600,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn","usage":{"inputTokens":1166924,"outputTokens":8432,"totalTokens":1175356,"cachedReadTokens":1136576,"cacheCreationTokens":0,"reasoningTokens":5120,"modelCalls":31}}}}`,
		`{"timestamp":1796396601,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"session_recap"}}}`,
	}
	if got, ok := tally(turns, grokLines[:2]...); ok {
		t.Errorf("grok lines before a turn ended read %+v", got)
	}
	if got, ok := tally(turns, grokLines...); !ok || got != (store.Usage{Input: 1288356, FreshInput: 1288356 - 1234688, Output: 9637, CacheRead: 1234688}) {
		t.Errorf("grok's turns read %+v, %v; want 1,288,356 input, 1,234,688 of it cached, 9,637 output", got, ok)
	}
	written := `{"timestamp":1796396700,"method":"_x.ai/session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn","usage":{"inputTokens":121432,"outputTokens":1205,"totalTokens":122637,"cachedReadTokens":98112,"cacheCreationTokens":17}}}}`
	if got, ok := tally(turns, written); !ok || got != (store.Usage{Input: 121432, FreshInput: 121432 - 98112, Output: 1205, CacheRead: 98112, CacheWrite: 17}) {
		t.Errorf("grok's turn with a cache write reads %+v, %v; want 17 written", got, ok)
	}
	if l, ok := turns.UsageIn([]byte(grokLines[2])); !ok || !l.At.Equal(time.Unix(1796396416, 0)) {
		t.Errorf("grok turn's time: %+v, %v; want Unix seconds 1796396416", l, ok)
	}
	// Every unit a file may name is one it loads with.
	for _, unit := range []string{"s", "ms", "us"} {
		body := "version: 1\nlabel: Q\nmodel: {home: .x, glob: '{session}.jsonl', field: m}\nusage: [{usage: u, input: i, at: t, at_unit: " + unit + "}]\n"
		if hs, err := loadFiles(t, map[string]string{"qwen.yaml": body}); err != nil || len(hs[0].Usage) != 1 || hs[0].Usage[0].AtUnit != unit {
			t.Errorf("at_unit %s: %+v, %v", unit, hs, err)
		}
	}
}

// One line of the session file reads as the counts at the source's Usage path
// in a line of its Type, in the five ways a store.UsageSource goes beyond a
// store.ContextSource: a type in a path of keys, a * that adds up a map, the four
// counts by name (the input as the line has it, and beside it the fresh input,
// which is the input less the cache when the harness counts the cache in it),
// a key that tells a line from a repeat, and a time.
func TestUsageIn(t *testing.T) {
	for _, c := range []struct {
		name string
		src  store.UsageSource
		line string
		want store.UsageLine
		ok   bool
	}{
		{"a type in one key", store.UsageSource{Type: "turn", TypeField: "kind", Usage: "use", Input: "in"}, `{"kind":"turn","use":{"in":3}}`, store.UsageLine{Usage: store.Usage{Input: 3, FreshInput: 3}}, true},
		{"the type is read from type_field", store.UsageSource{Type: "turn", TypeField: "kind", Usage: "use", Input: "in"}, `{"type":"turn","use":{"in":3}}`, store.UsageLine{}, false},
		{"the key is type by default", store.UsageSource{Type: "turn", Usage: "use", Input: "in"}, `{"type":"turn","use":{"in":3}}`, store.UsageLine{Usage: store.Usage{Input: 3, FreshInput: 3}}, true},
		{"a type in a path", store.UsageSource{Type: "x", TypeField: "a.b", Usage: "u", Input: "i"}, `{"a":{"b":"x"},"u":{"i":3}}`, store.UsageLine{Usage: store.Usage{Input: 3, FreshInput: 3}}, true},
		{"another type in a path", store.UsageSource{Type: "x", TypeField: "a.b", Usage: "u", Input: "i"}, `{"a":{"b":"y"},"u":{"i":3}}`, store.UsageLine{}, false},
		{"a path through what is no object", store.UsageSource{Type: "x", TypeField: "a.b", Usage: "u", Input: "i"}, `{"a":"x","u":{"i":3}}`, store.UsageLine{}, false},
		{"a path with no type named reads any line", store.UsageSource{Usage: "u", Input: "i"}, `{"u":{"i":1}}`, store.UsageLine{Usage: store.Usage{Input: 1, FreshInput: 1}}, true},

		{"every value of a map", store.UsageSource{Usage: "m.*", Input: "i", Output: "o"}, `{"m":{"a":{"i":1,"o":10},"b":{"i":2},"c":7}}`, store.UsageLine{Usage: store.Usage{Input: 3, FreshInput: 3, Output: 10}}, true},
		{"a * in the middle of the path", store.UsageSource{Usage: "m.*.n", Input: "i"}, `{"m":{"a":{"n":{"i":1}},"b":{"n":{"i":2}},"c":{"x":{"i":9}}}}`, store.UsageLine{Usage: store.Usage{Input: 3, FreshInput: 3}}, true},
		{"a * where there is no map", store.UsageSource{Usage: "m.*", Input: "i"}, `{"m":5}`, store.UsageLine{}, false},
		{"a * over an empty map", store.UsageSource{Usage: "m.*", Input: "i"}, `{"m":{}}`, store.UsageLine{}, false},

		{"a count the object lacks reads 0", store.UsageSource{Usage: "u", Input: "i", Output: "o"}, `{"u":{"o":5}}`, store.UsageLine{Usage: store.Usage{Output: 5}}, true},
		{"a count no field is named for reads 0", store.UsageSource{Usage: "u", Input: "i"}, `{"u":{"i":4,"o":9}}`, store.UsageLine{Usage: store.Usage{Input: 4, FreshInput: 4}}, true},
		{"none of the fields", store.UsageSource{Usage: "u", Input: "i", Output: "o"}, `{"u":{"x":5}}`, store.UsageLine{}, false},
		{"a field that is no number", store.UsageSource{Usage: "u", Input: "i"}, `{"u":{"i":"5"}}`, store.UsageLine{}, false},
		{"all four", store.UsageSource{Usage: "u", Input: "i", Output: "o", CacheRead: "r", CacheWrite: "w"}, `{"u":{"i":1,"o":2,"r":3,"w":4}}`, store.UsageLine{Usage: store.Usage{Input: 1, FreshInput: 1, Output: 2, CacheRead: 3, CacheWrite: 4}}, true},
		{"the cache is in the input", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c", CacheInInput: true}, `{"u":{"i":100,"c":40}}`, store.UsageLine{Usage: store.Usage{Input: 100, FreshInput: 60, CacheRead: 40}}, true},
		{"the cache is in the input, and a write and an output beside it", store.UsageSource{Usage: "u", Input: "i", Output: "o", CacheRead: "r", CacheWrite: "w", CacheInInput: true}, `{"u":{"i":100,"o":2,"r":40,"w":4}}`, store.UsageLine{Usage: store.Usage{Input: 100, FreshInput: 60, Output: 2, CacheRead: 40, CacheWrite: 4}}, true},
		{"the cache is in the input, and none of it was read", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c", CacheInInput: true}, `{"u":{"i":100,"c":0}}`, store.UsageLine{Usage: store.Usage{Input: 100, FreshInput: 100}}, true},
		{"the cache is beside the input", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c"}, `{"u":{"i":100,"c":40}}`, store.UsageLine{Usage: store.Usage{Input: 100, FreshInput: 100, CacheRead: 40}}, true},
		{"the path is not an object", store.UsageSource{Usage: "u", Input: "i"}, `{"u":[{"i":1}]}`, store.UsageLine{}, false},

		{"a key", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "m.id"}, `{"m":{"id":"a"},"u":{"i":1}}`, store.UsageLine{Usage: store.Usage{Input: 1, FreshInput: 1}, Key: "a"}, true},
		{"no key in the line", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "m.id"}, `{"m":{},"u":{"i":1}}`, store.UsageLine{}, false},
		{"a key that is no string", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "m.id"}, `{"m":{"id":7},"u":{"i":1}}`, store.UsageLine{}, false},
		{"an empty key", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "m.id"}, `{"m":{"id":""},"u":{"i":1}}`, store.UsageLine{}, false},

		{"not JSON", store.UsageSource{Usage: "u", Input: "i"}, `nope`, store.UsageLine{}, false},
		{"cut short", store.UsageSource{Usage: "u", Input: "i"}, `{"u":{"i":`, store.UsageLine{}, false},
		{"no line", store.UsageSource{Usage: "u", Input: "i"}, ``, store.UsageLine{}, false},
		{"null", store.UsageSource{Usage: "u", Input: "i"}, `null`, store.UsageLine{}, false},
		{"an array", store.UsageSource{Usage: "u", Input: "i"}, `[{"u":{"i":1}}]`, store.UsageLine{}, false},
	} {
		got, ok := c.src.UsageIn([]byte(c.line))
		if ok != c.ok || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}

	// The line's time, whatever way the file gives it: the same instant as an
	// RFC 3339 string (Claude's and Codex's timestamp, with an offset too) and
	// as Unix time in microseconds, milliseconds or seconds (1792616839253217
	// is 21:07:19.253217 UTC on 21 Oct 2026, as Muse stamps its lines).
	instant := time.Date(2026, 10, 21, 21, 7, 19, 253_217_000, time.UTC)
	for _, c := range []struct {
		name, at, unit, line string
		want                 time.Time
	}{
		{"RFC 3339", "timestamp", "", `{"timestamp":"2026-10-21T21:07:19.253217Z","u":{"i":1}}`, instant},
		{"RFC 3339 with an offset", "timestamp", "", `{"timestamp":"2026-10-21T22:07:19.253217+01:00","u":{"i":1}}`, instant},
		{"RFC 3339, milliseconds", "timestamp", "", `{"timestamp":"2026-10-21T21:07:19.253Z","u":{"i":1}}`, instant.Add(-217 * time.Microsecond)},
		{"microseconds", "t", "us", `{"t":1792616839253217,"u":{"i":1}}`, instant},
		{"milliseconds", "t", "ms", `{"t":1792616839253,"u":{"i":1}}`, instant.Add(-217 * time.Microsecond)},
		{"seconds", "t", "s", `{"t":1792616839,"u":{"i":1}}`, instant.Add(-253_217 * time.Microsecond)},
		{"seconds by default", "t", "", `{"t":1792616839,"u":{"i":1}}`, instant.Add(-253_217 * time.Microsecond)},
		{"seconds with a fraction", "t", "s", `{"t":1792616839.5,"u":{"i":1}}`, instant.Add(246_783 * time.Microsecond)},
		{"in a path", "meta.at", "us", `{"meta":{"at":1792616839253217},"u":{"i":1}}`, instant},
	} {
		src := store.UsageSource{Usage: "u", Input: "i", At: c.at, AtUnit: c.unit}
		if got, ok := src.UsageIn([]byte(c.line)); !ok || !got.At.Equal(c.want) || got.Usage.Input != 1 {
			t.Errorf("%s: %v, %v; want %v", c.name, got.At, ok, c.want)
		}
	}
	// A time that is not there, or does not read, leaves the counts and no time.
	for name, c := range map[string]struct {
		src  store.UsageSource
		line string
	}{
		"no at named":             {store.UsageSource{Usage: "u", Input: "i"}, `{"timestamp":"2026-10-21T21:07:19Z","u":{"i":1}}`},
		"none in the line":        {store.UsageSource{Usage: "u", Input: "i", At: "timestamp"}, `{"u":{"i":1}}`},
		"no time":                 {store.UsageSource{Usage: "u", Input: "i", At: "timestamp"}, `{"timestamp":"yesterday","u":{"i":1}}`},
		"not a string":            {store.UsageSource{Usage: "u", Input: "i", At: "timestamp"}, `{"timestamp":true,"u":{"i":1}}`},
		"a number as RFC 3339":    {store.UsageSource{Usage: "u", Input: "i", At: "timestamp"}, `{"timestamp":"1792616839","u":{"i":1}}`},
		"a unit no file may name": {store.UsageSource{Usage: "u", Input: "i", At: "t", AtUnit: "ns"}, `{"t":1792616839253217000,"u":{"i":1}}`},
	} {
		if got, ok := c.src.UsageIn([]byte(c.line)); !ok || !got.At.IsZero() || got.Usage.Input != 1 {
			t.Errorf("%s: %+v, %v; want the count and no time", name, got, ok)
		}
	}
}

// A tally keeps what the source's read says: the last line that read, the sum
// of every line, or the sum of the last line for each key; none at all while
// no line has read.
func TestUsageTally(t *testing.T) {
	lines := []string{
		`{"u":{"i":1},"id":"a"}`,
		`{"u":{"i":10},"id":"b"}`,
		`{"nothing":"here"}`,
		`{"u":{"i":100},"id":"a"}`,
		`{"u":{"i":1000}}`, // no id
	}
	// The same shape with a cache in each input, so that the fresh input and the
	// input differ and the tally has to carry both.
	cached := []string{
		`{"u":{"i":100,"c":40},"id":"a"}`,
		`{"u":{"i":10,"c":4},"id":"b"}`,
		`{"u":{"i":1000,"c":400},"id":"a"}`,
	}
	for _, c := range []struct {
		name  string
		src   store.UsageSource
		lines []string
		want  store.Usage
		ok    bool
	}{
		{"last, the default", store.UsageSource{Usage: "u", Input: "i"}, lines, store.Usage{Input: 1000, FreshInput: 1000}, true},
		{"last, by name", store.UsageSource{Usage: "u", Input: "i", Read: "last"}, lines[:4], store.Usage{Input: 100, FreshInput: 100}, true},
		{"sum", store.UsageSource{Usage: "u", Input: "i", Read: "sum"}, lines, store.Usage{Input: 1111, FreshInput: 1111}, true},
		{"sum, once for each key, the last line of each", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "id"}, lines, store.Usage{Input: 110, FreshInput: 110}, true},
		{"sum, once for each key, the first line of one key", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "id"}, lines[:2], store.Usage{Input: 11, FreshInput: 11}, true},
		{"no line", store.UsageSource{Usage: "u", Input: "i"}, nil, store.Usage{}, false},
		{"no line that reads", store.UsageSource{Usage: "u", Input: "i", Read: "sum"}, lines[2:3], store.Usage{}, false},
		{"no line that has a key", store.UsageSource{Usage: "u", Input: "i", Read: "sum", Key: "id"}, lines[2:3], store.Usage{}, false},
		{"a line of 0 is a count", store.UsageSource{Usage: "u", Input: "i", Read: "sum"}, []string{`{"u":{"i":0}}`}, store.Usage{}, true},
		{"last, with the cache in the input", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c", CacheInInput: true}, cached, store.Usage{Input: 1000, FreshInput: 600, CacheRead: 400}, true},
		{"sum, with the cache in the input", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c", CacheInInput: true, Read: "sum"}, cached, store.Usage{Input: 1110, FreshInput: 666, CacheRead: 444}, true},
		{"sum, once for each key, with the cache in the input", store.UsageSource{Usage: "u", Input: "i", CacheRead: "c", CacheInInput: true, Read: "sum", Key: "id"}, cached, store.Usage{Input: 1010, FreshInput: 606, CacheRead: 404}, true},
	} {
		if got, ok := tally(c.src, c.lines...); got != c.want || ok != c.ok {
			t.Errorf("%s: %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
