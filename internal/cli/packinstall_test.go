package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
)

// yardr pack install installs what a pack's declarations need that
// the machine lacks, from the pack's own install file, and changes
// nothing where the program already stands. A program whose need names
// no install is named as the operator's to install, and nothing runs
// for it. The test sets the process PATH, so it stays sequential, and
// its installs are fixture programs only.
func TestPackInstall(t *testing.T) {
	a := packApp(t)
	requireNonInteractive(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("FAKE_TOOL_BIN", "")
	dir := t.TempDir()
	files := map[string]string{
		"pack.yaml":    "name: needful\nkind: source\nsources:\n  needful:\n    declaration: needful.yaml\n",
		"needful.yaml": "name: needful\nbase: https://needful.example.com\ncredential: { env: NEED_TOKEN }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\nneeds:\n  - { program: fake-tool, env: FAKE_TOOL_BIN, install: [install-fake] }\n  - { program: fake-bare }\n",
		"install-fake": "#!/bin/sh\nset -eu\nd=${PATH%%:*}\nprintf '#!/bin/sh\\nexit 0\\n' > \"$d/fake-tool\"\nchmod +x \"$d/fake-tool\"\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := run(t, a.packCmd(), "install", dir)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	const bare = "fake-bare is not on this machine, and connector needful names no install for it: install it with the machine's package manager"
	if !strings.Contains(out, "installed fake-tool for connector needful") || !strings.Contains(out, bare) {
		t.Fatalf("the install said:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(bin, "fake-tool")); err != nil {
		t.Fatalf("fake-tool does not stand in %s after the install: %v", bin, err)
	}
	if _, err := os.Stat(filepath.Join(bin, "fake-bare")); err == nil {
		t.Fatalf("fake-bare stands in %s: nothing installs a program that names no install", bin)
	}
	// With the one it installs here, the program with no install is what is
	// left: its line alone, never the sentence that says nothing is.
	out, err = run(t, a.packCmd(), "install", dir)
	if err != nil {
		t.Fatalf("install again: %v\n%s", err, out)
	}
	if !strings.Contains(out, bare) || strings.Contains(out, "installed") || strings.Contains(out, "every program") {
		t.Fatalf("the second install said:\n%s", out)
	}
	a.json = true
	out, err = run(t, a.packCmd(), "install", dir)
	a.json = false
	if err != nil {
		t.Fatalf("install --json: %v\n%s", err, out)
	}
	var res packInstallResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Pack != "needful" || len(res.Installed) != 0 || !slices.Equal(res.Missing, []string{"fake-bare"}) {
		t.Fatalf("install --json = %s (%v), want fake-bare missing and nothing installed", out, err)
	}
	if err := os.WriteFile(filepath.Join(bin, "fake-bare"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.packCmd(), "install", dir)
	if err != nil {
		t.Fatalf("install with both: %v\n%s", err, out)
	}
	if !strings.Contains(out, "every program it declares it needs is on this machine") || strings.Contains(out, "names no install") {
		t.Fatalf("the install with both programs there said:\n%s", out)
	}
}

// yardr pack install <line> --tool <tool> -- <program> [args...] checks its
// form, validates the recorded tool need (including depot disambiguation and
// peer-only refusal), runs the command without a shell, re-checks the tool,
// and notes the result on --bead only when --bead is passed.
func TestPackInstallTool(t *testing.T) {
	a := packApp(t)
	requireNonInteractive(t)
	ctx := context.Background()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")

	// Form refusals: each names the form.
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"--tool without --", []string{"install", "toolline", "--tool", "mytool"}, "line install <line> --tool <tool>"},
		{"--tool with nothing after --", []string{"install", "toolline", "--tool", "mytool", "--"}, "line install <line> --tool <tool>"},
		{"empty --tool", []string{"install", "toolline", "--tool", "", "--", "/bin/sh", "-c", "exit 0"}, "line install <line> --tool <tool>"},
		{"words after -- without --tool", []string{"install", "toolline", "--", "/bin/sh", "-c", "exit 0"}, "line install <line> --tool <tool>"},
		{"words after -- with no line and no --tool", []string{"install", "--", "/bin/sh", "-c", "exit 0"}, "line install <line> --tool <tool>"},
		{"no line before --", []string{"install", "--tool", "mytool", "--", "/bin/sh", "-c", "exit 0"}, "line install <line> --tool <tool>"},
		{"two args before --", []string{"install", "a", "b", "--tool", "mytool", "--", "/bin/sh", "-c", "exit 0"}, "line install <line> --tool <tool>"},
		{"--depot without --tool", []string{"install", "toolline", "--depot", "web"}, "line install <line> --tool <tool>"},
		{"--bead without --tool", []string{"install", "toolline", "--bead", "yardr-1"}, "line install <line> --tool <tool>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := run(t, a.packCmd(), tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("args %v: err = %v, want %q", tc.args, err, tc.want)
			}
		})
	}

	dir := writeNeedPack(t, `name: toolline
api: 9
kind: git
needs:
  - name: mytool
    check: [mytool, --version]
  - connector: github
flows:
  default:
    stages:
      new: { group: builders, file: flows/new.md, outcomes: { done: done } }
      done: { end: true }
groups:
  builders: { agent: roles/builder.md }
`)
	if out, err := run(t, a.packCmd(), "apply", dir, "--depot", "web", "--yes", "--bind", "builders=claude"); err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}

	// Refuses a tool the line does not need (and a connector name).
	for _, wrong := range []string{"other-tool", "github"} {
		_, err := run(t, a.packCmd(), "install", "toolline", "--tool", wrong, "--", "/bin/sh", "-c", "exit 0")
		want := "the line toolline does not need " + wrong + ": yardr line needs toolline add " + wrong
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("wrong tool %q: err = %v, want %q", wrong, err, want)
		}
	}
	_, err := run(t, a.packCmd(), "install", "absentline", "--tool", "mytool", "--depot", "web", "--", "/bin/sh", "-c", "exit 0")
	if want := "the line absentline does not need mytool: yardr line needs absentline add mytool"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("unimported line err = %v, want %q", err, want)
	}

	bead, err := a.st.CreateBead(ctx, store.NewBead{Title: "install tool"}, "me")
	if err != nil {
		t.Fatal(err)
	}

	// Program exits 0 but leaves the tool missing: fails naming the tool,
	// writes no note without --bead, writes the failure note with --bead.
	_, err = run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--", "/bin/sh", "-c", "echo noisy-stdout; exit 0")
	if err == nil || !strings.Contains(err.Error(), "it answered 0 and mytool is still not on this machine") {
		t.Fatalf("noop install err = %v, want still-missing refusal", err)
	}
	notes, err := a.st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Fatalf("notes written without --bead: %+v", notes)
	}
	_, err = run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--bead", bead.ID, "--", "/bin/sh", "-c", "exit 0")
	if err == nil || !strings.Contains(err.Error(), "it answered 0 and mytool is still not on this machine") {
		t.Fatalf("noop install with --bead err = %v", err)
	}
	notes, err = a.st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0].Text, "it answered 0 and mytool is still not on this machine") || notes[0].Author != "me" {
		t.Fatalf("failure note = %+v", notes)
	}

	// Program installs a version that fails the check command: fails with stderr's first line.
	badInstaller := filepath.Join(t.TempDir(), "install-bad")
	writeTestTool(t, badInstaller, "#!/bin/sh\nset -eu\nd=${PATH%%:*}\nprintf '#!/bin/sh\\necho need version 2+ >&2\\nexit 1\\n' > \"$d/mytool\"\nchmod +x \"$d/mytool\"\n")
	_, err = run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--bead", bead.ID, "--", badInstaller)
	if err == nil || !strings.Contains(err.Error(), "need version 2+") {
		t.Fatalf("bad check err = %v, want stderr first line", err)
	}
	notes, err = a.st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || !strings.Contains(notes[1].Text, "need version 2+") {
		t.Fatalf("check-failure note = %+v", notes)
	}

	// Program installs a working stand-in and prints noisy stdout: stdout is
	// held to one line without the installer's output, --json prints the four
	// fields, and --bead writes the installed line as a note.
	goodInstaller := filepath.Join(t.TempDir(), "install-good")
	writeTestTool(t, goodInstaller, "#!/bin/sh\nset -eu\necho noisy-installer-output\nd=${PATH%%:*}\nprintf '#!/bin/sh\\necho 2.0.1\\nexit 0\\n' > \"$d/mytool\"\nchmod +x \"$d/mytool\"\n")
	out, err := run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--", goodInstaller)
	if err != nil {
		t.Fatalf("good install: %v\n%s", err, out)
	}
	wantLine := "installed mytool for line toolline: mytool: ok 2.0.1"
	if strings.TrimSpace(out) != wantLine {
		t.Fatalf("good install stdout = %q, want %q", out, wantLine)
	}
	notes, err = a.st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 {
		t.Fatalf("success without --bead wrote a note: %+v", notes)
	}

	// --json returns {line, tool, status, detail}.
	a.json = true
	jsonOut, err := run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--", goodInstaller)
	a.json = false
	if err != nil {
		t.Fatalf("good install --json: %v\n%s", err, jsonOut)
	}
	var gotJSON map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &gotJSON); err != nil {
		t.Fatalf("unmarshal %s: %v", jsonOut, err)
	}
	if gotJSON["line"] != "toolline" || gotJSON["tool"] != "mytool" || gotJSON["status"] != "ok" || gotJSON["detail"] != "2.0.1" {
		t.Fatalf("json = %+v", gotJSON)
	}

	// With --bead, writes the installed line as a note.
	out, err = run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--bead", bead.ID, "--", goodInstaller)
	if err != nil {
		t.Fatalf("good install --bead: %v\n%s", err, out)
	}
	notes, err = a.st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 || notes[2].Text != wantLine || notes[2].Author != "me" {
		t.Fatalf("success note = %+v", notes)
	}

	// Two depots with differing definitions of the same tool: refused without
	// --depot, accepted with --depot.
	if err := a.st.PutDepot(ctx, store.Depot{Name: "other", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	dirOther := writeNeedPack(t, `name: toolline
api: 9
kind: git
needs:
  - mytool
flows:
  default:
    stages:
      new: { group: builders, file: flows/new.md, outcomes: { done: done } }
      done: { end: true }
groups:
  builders: { agent: roles/builder.md }
`)
	if out, err := run(t, a.packCmd(), "apply", dirOther, "--depot", "other", "--yes", "--bind", "builders=claude"); err != nil {
		t.Fatalf("apply other: %v\n%s", err, out)
	}
	if _, err := run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--", goodInstaller); err == nil || !strings.Contains(err.Error(), "--depot") {
		t.Fatalf("differing depot entries err = %v, want --depot hint", err)
	}
	if out, err := run(t, a.packCmd(), "install", "toolline", "--tool", "mytool", "--depot", "other", "--", goodInstaller); err != nil || strings.TrimSpace(out) != "installed mytool for line toolline: mytool: ok" {
		t.Fatalf("with --depot other: out=%q err=%v", out, err)
	}

	// A line worked only by peer runners is refused.
	linkedTo(t, a, "remote")
	if _, err := a.st.AllowPeer(ctx, "remote", store.PeerAllow{Send: []string{"bead"}}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.PutGroup(ctx, store.Group{Name: "peerdep-builders", Runner: store.PeerRunner, Config: map[string]any{store.GroupPeer: "remote"}}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.PutDepot(ctx, store.Depot{Name: "peerdep", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	peerDir := writeNeedPack(t, `name: peertoolline
api: 9
kind: git
needs:
  - mytool
flows:
  default:
    stages:
      new: { group: builders, file: flows/new.md, outcomes: { done: done } }
      done: { end: true }
groups:
  builders: { agent: roles/builder.md }
`)
	if out, err := run(t, a.packCmd(), "apply", peerDir, "--depot", "peerdep", "--yes"); err != nil {
		t.Fatalf("apply peerdep: %v\n%s", err, out)
	}
	_, err = run(t, a.packCmd(), "install", "peertoolline", "--tool", "mytool", "--", goodInstaller)
	wantPeer := "line peertoolline is worked only by peer runners: install mytool on the peer's machine"
	if err == nil || !strings.Contains(err.Error(), wantPeer) {
		t.Fatalf("peer-only err = %v, want %q", err, wantPeer)
	}
}

// End-to-end in an isolated yard with a real yardr server: a general card for
// `yardr pack install <line> --tool <tool> -- <script>` shows the command
// whole, approving it answers `started`, the script installs the stand-in tool
// on PATH, a note on the card's bead says `installed <tool> for line <line>:
// <tool>: ok ...`, `yardr pack needs` says `ok`, `general_cards=false` refuses
// the same card, and one-word `pack install <pack>` still belongs to the
// pack install row.
func TestPackInstallToolGeneralCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	yardrBin := filepath.Join(t.TempDir(), "yardr")
	build := exec.CommandContext(ctx, "go", "build", "-o", yardrBin, "yardr.dev/yardr")
	if testRealHome != "" {
		build.Env = append(os.Environ(), "HOME="+testRealHome)
	}
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build yardr: %v\n%s", err, out)
	}

	toolBin := t.TempDir()
	fakeHome := t.TempDir()
	home := shortDir(t, "pi")
	env := []string{
		"PATH=" + toolBin + ":/usr/bin:/bin",
		"HOME=" + fakeHome,
		"YARDR_HOME=" + home,
	}

	srvCtx, srvCancel := context.WithCancel(ctx)
	srvCmd := exec.CommandContext(srvCtx, yardrBin, "--home", home, "server", "run")
	srvCmd.Env = env
	var srvLog strings.Builder
	srvCmd.Stdout = &srvLog
	srvCmd.Stderr = &srvLog
	if err := srvCmd.Start(); err != nil {
		t.Fatalf("start yardr server: %v", err)
	}
	srvDone := make(chan error, 1)
	go func() { srvDone <- srvCmd.Wait() }()
	cfg := &config.Config{Home: home}
	t.Cleanup(func() {
		_ = server.Stop(cfg)
		srvCancel()
		select {
		case <-srvDone:
		case <-time.After(10 * time.Second):
			_ = srvCmd.Process.Kill()
			<-srvDone
		}
	})

	deadline := time.Now().Add(testload.Scale(15 * time.Second))
	for !server.Running(ctx, cfg) {
		select {
		case err := <-srvDone:
			t.Fatalf("yardr server exited early: %v\n%s", err, srvLog.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("yardr server did not come up in time:\n%s", srvLog.String())
		}
		time.Sleep(25 * time.Millisecond)
	}

	st, err := server.Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })

	runYardr := func(actor string, args ...string) (string, error) {
		full := append([]string{"--home", home}, args...)
		if actor != "" {
			full = append([]string{"--home", home, "--actor", actor}, args...)
		}
		cmd := exec.CommandContext(ctx, yardrBin, full...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	if err := st.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Base: "main"}, "mckean"); err != nil {
		t.Fatal(err)
	}

	lineDir := writeNeedPack(t, `name: cardline
api: 9
kind: git
needs:
  - name: standintool
    check: [standintool, --version]
flows:
  default:
    stages:
      new: { group: builders, file: flows/new.md, outcomes: { done: done } }
      done: { end: true }
groups:
  builders: { agent: roles/builder.md }
`)
	if out, err := runYardr("mckean", "pack", "apply", lineDir, "--depot", "web", "--yes", "--bind", "builders=claude"); err != nil {
		t.Fatalf("pack apply: %v\n%s", err, out)
	}
	needsOut, err := runYardr("mckean", "pack", "needs", "cardline")
	if err != nil {
		t.Fatalf("pack needs before: %v\n%s", err, needsOut)
	}
	if !strings.Contains(needsOut, "standintool: missing; install it with ") {
		t.Fatalf("pack needs before = %s", needsOut)
	}

	bead, err := st.CreateBead(ctx, store.NewBead{Title: "Install standintool"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}

	// One-word `pack install <pack>` still belongs to the pack install row and
	// is refused on the general card (parsePackInstall unchanged).
	if out, err := runYardr("yardmaster", "bead", "ask", bead.ID, "Install pack?", "--to", "mckean", "--context", "test",
		"--run-word", "pack", "--run-word", "install", "--run-word", "telegram"); err == nil || !strings.Contains(out, "pack install <name>") {
		t.Fatalf("one-word pack install on general card = %v\n%s, want pack install row refusal", err, out)
	}

	// File the general card for `pack install cardline --tool standintool -- <script>`.
	installScript := filepath.Join(t.TempDir(), "install-standin")
	writeTestTool(t, installScript, "#!/bin/sh\nset -eu\nd=${PATH%%:*}\nprintf '#!/bin/sh\\necho 2.3.4\\nexit 0\\n' > \"$d/standintool\"\nchmod +x \"$d/standintool\"\n")
	askOut, err := runYardr("yardmaster", "bead", "ask", bead.ID, "Install standintool for cardline?", "--to", "mckean",
		"--context", "cardline needs standintool on this machine",
		"--run-word", "pack", "--run-word", "install", "--run-word", "cardline",
		"--run-word", "--tool", "--run-word", "standintool",
		"--run-word", "--", "--run-word", installScript)
	if err != nil {
		t.Fatalf("file general card: %v\n%s", err, askOut)
	}
	showOut, err := runYardr("mckean", "bead", "show", bead.ID)
	if err != nil {
		t.Fatalf("bead show: %v\n%s", err, showOut)
	}
	wantCmd := "yardr pack install cardline --tool standintool -- " + installScript
	if !strings.Contains(showOut, wantCmd) {
		t.Fatalf("card does not show command whole (%q):\n%s", wantCmd, showOut)
	}

	notes, err := st.Notes(ctx, bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) == 0 {
		t.Fatalf("bead has no ask note")
	}
	askSeq := notes[len(notes)-1].Seq

	// Approving the card carries it out detached: carry answers `started`, the
	// script installs standintool on PATH, and a note records the result.
	if _, err := st.ApproveAsk(ctx, bead.ID, askSeq, "mckean", true, nil, 0); err != nil {
		t.Fatalf("ApproveAsk: %v", err)
	}
	wantStarted := "started " + wantCmd + "; the result is noted on " + bead.ID + " within 15 minutes"
	wantNote := "installed standintool for line cardline: standintool: ok 2.3.4"
	pollDeadline := time.Now().Add(testload.Scale(15 * time.Second))
	gotStarted, gotNote := false, false
	for !gotStarted || !gotNote {
		ns, err := st.Notes(ctx, bead.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range store.ResolveAsks(ns, time.Now()) {
			if r.Note.Seq == askSeq && r.Current != nil && r.Current.Answer.Ran != nil && !r.Current.Answer.Ran.Failed && r.Current.Answer.Ran.Result == wantStarted {
				gotStarted = true
			}
		}
		for _, n := range ns {
			if n.Text == wantNote && n.Author == "mckean" {
				gotNote = true
			}
		}
		if gotStarted && gotNote {
			break
		}
		if time.Now().After(pollDeadline) {
			t.Fatalf("timed out waiting for started=%v note=%v; notes=%+v", gotStarted, gotNote, ns)
		}
		time.Sleep(25 * time.Millisecond)
	}

	needsAfter, err := runYardr("mckean", "pack", "needs", "cardline")
	if err != nil {
		t.Fatalf("pack needs after: %v\n%s", err, needsAfter)
	}
	if !strings.Contains(needsAfter, "standintool: ok 2.3.4") {
		t.Fatalf("pack needs after = %s, want ok 2.3.4", needsAfter)
	}

	// With general_cards set to false, the same card is refused with the
	// general card's own refusal.
	if err := st.SetSetting(ctx, store.GeneralCardsSetting, "false", "mckean"); err != nil {
		t.Fatal(err)
	}
	if out, err := runYardr("yardmaster", "bead", "ask", bead.ID, "Install again?", "--to", "mckean",
		"--context", "test",
		"--run-word", "pack", "--run-word", "install", "--run-word", "cardline",
		"--run-word", "--tool", "--run-word", "standintool",
		"--run-word", "--", "--run-word", installScript); err == nil || !strings.Contains(out, "general run cards are off") {
		t.Fatalf("general_cards=false: err=%v out=%s, want general run cards are off", err, out)
	}
}
