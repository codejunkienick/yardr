package store_test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestWatchAppFoldsABeadIdToAPreviewName(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{
		"yardr-e385":                    "yardr-e385",
		"yardr.dev-02ye":                "yardr-dev-02ye",
		"Yardr_Hosted--x9wd":            "yardr-hosted-x9wd",
		"-odd.-":                        "odd",
		"a-very-long-depot-prefix-ab12": "a-very-long-depot-prefix-ab12",
		"a-really-very-long-depot-prefix-name-ab12": "ry-long-depot-prefix-name-ab12",
	} {
		got := store.WatchApp(id)
		if got != want {
			t.Errorf("WatchApp(%q) = %q, want %q", id, got, want)
		}
		if err := store.CheckPreviewApp(got); err != nil {
			t.Errorf("WatchApp(%q) = %q, which no preview may be named: %v", id, got, err)
		}
	}
}

// watchYard is a yard whose operator is jo, with a bead the builders work
// (originator kim) whose herdr session recorded a worktree holding a site,
// a mockups directory, a dot directory and links, and the session's pane.
type watchYard struct {
	s    *store.Store
	bead *store.Bead
	sess *store.Session
	wt   string // the worktree, links resolved
	link string // the path the session recorded for it
}

func newWatchYard(t *testing.T) *watchYard {
	t.Helper()
	_, s := storetest.NewOwned(t)
	ctx := context.Background()
	for _, u := range []string{"jo", "kim", "lee"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDepot(ctx, store.Depot{Name: "yardr.dev", Base: "origin/main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	putFlow(t, s, "yardr.dev", "", outcomeFlow)
	if err := s.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 4}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "site", Depot: "yardr.dev", Stage: "new", For: "kim"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Claim(ctx, b.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	// The worktree is reached through a link, as macOS's temporary
	// directory is, so the directory a watch records is the resolved one.
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	if err := os.Symlink(real, wt); err != nil {
		t.Fatal(err)
	}
	for dir, files := range map[string][]string{
		".":              {"index.html"},
		"mockups":        {"home.html"},
		".git":           {"config"},
		"mockups/.draft": {"x.html"},
	} {
		if err := os.MkdirAll(filepath.Join(real, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(real, dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	outside := t.TempDir()
	for name, target := range map[string]string{"out": outside, "in": filepath.Join(real, "mockups"), "hidden": filepath.Join(real, ".git")} {
		if err := os.Symlink(target, filepath.Join(real, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetHandle(ctx, sess.ID, map[string]any{"worktree": wt, "agent": "yardr-a-new"}); err != nil {
		t.Fatal(err)
	}
	return &watchYard{s: s, bead: b, sess: sess, wt: real, link: wt}
}

// pane makes this test process the pane of session sess, and no other
// session's: the store tells a call's origin by its records of panes.
func (y *watchYard) pane(t *testing.T, sess *store.Session, agent string) context.Context {
	t.Helper()
	ctx := context.Background()
	me := os.Getpid()
	handle := map[string]any{"agent": agent, "shell_pid": me}
	if st, err := peer.Describe(me); err == nil {
		handle["shell_start"] = st.Start
	}
	if sess.ID == y.sess.ID {
		handle["worktree"] = y.link
	}
	if err := y.s.SetHandle(ctx, sess.ID, handle); err != nil {
		t.Fatal(err)
	}
	return store.WithCaller(ctx, me)
}

func TestWatchPreviewServesADirectoryOfTheWorktree(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()
	real := y.wt

	p, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.App, "yardr-dev-") || p.Kind != store.PreviewKindWatch || p.Bead != y.bead.ID ||
		p.Stage != "new" || p.State != store.PreviewRunning || p.Dir != real || p.Depot != "yardr.dev" ||
		p.Proposer != "jo" || p.StartedAt == nil || p.Command != "" || p.Port != 0 || p.Approval != nil {
		t.Fatalf("watch = %+v, want a running watch of %s's stage new on %s", p, y.bead.ID, real)
	}
	if got, err := y.s.GetPreview(ctx, p.App); err != nil || got.Dir != real {
		t.Fatalf("the registry holds %+v, %v", got, err)
	}

	// A directory of the worktree, by name, by a link inside it, and by its
	// own path.
	for _, dir := range []string{"mockups", "in", filepath.Join(real, "mockups")} {
		got, err := y.s.WatchPreview(ctx, y.bead.ID, dir, "", "jo")
		if err != nil {
			t.Fatalf("watch of %s: %v", dir, err)
		}
		if want := filepath.Join(real, "mockups"); got.Dir != want {
			t.Errorf("watch of %s serves %s, want %s", dir, got.Dir, want)
		}
	}

	// What is not a directory of the worktree, or is reached through a dot.
	for dir, want := range map[string]string{
		"../":            "not inside its worktree",
		"out":            "not inside its worktree",
		os.TempDir():     "not inside its worktree",
		".git":           "reached through .git",
		"hidden":         "reached through .git",
		"mockups/.draft": "reached through .draft",
		"index.html":     "not a directory",
		"nowhere":        "not a directory of its worktree",
	} {
		if _, err := y.s.WatchPreview(ctx, y.bead.ID, dir, "", "jo"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("watch of %q = %v, want a refusal saying %q", dir, err, want)
		}
	}
	if got, _ := y.s.GetPreview(ctx, p.App); got.Dir != filepath.Join(real, "mockups") {
		t.Fatalf("a refused watch changed the one standing: %+v", got)
	}
}

// A watch started through a stage keeps it on its record and names it in
// its event; a stage the bead's flow does not have is refused, while a
// bead no flow governs may be watched through any stage, as it may move
// to any.
func TestWatchPreviewThroughStage(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()

	p, err := y.s.WatchPreview(ctx, y.bead.ID, "", "review", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if p.Stage != "new" || p.Through != "review" {
		t.Fatalf("watch = %+v, want stage new through review", p)
	}
	evs, err := y.s.EventsOfKind(ctx, "preview_watched", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Data["stage"] != "new" || evs[0].Data["through"] != "review" {
		t.Fatalf("preview_watched events = %+v, want one naming stage new through review", evs)
	}

	// The stage it began in is a through stage too: later-ness is not enforced.
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "new", "jo"); err != nil {
		t.Fatalf("watch through its own stage: %v", err)
	}
	// A stage the flow does not have is refused, and leaves the standing watch.
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "nowhere", "jo"); err == nil || !strings.Contains(err.Error(), "stage nowhere is not in flow") {
		t.Fatalf("watch through nowhere = %v", err)
	}
	if got, _ := y.s.GetPreview(ctx, p.App); got.Through != "new" {
		t.Fatalf("a refused watch changed the one standing: %+v", got)
	}
	// Without the flag there is no through stage, and the event names none.
	plain, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if plain.Through != "" {
		t.Fatalf("watch without through = %+v", plain)
	}
	evs, err = y.s.EventsOfKind(ctx, "preview_watched", 10)
	if err != nil {
		t.Fatal(err)
	}
	if last := evs[len(evs)-1]; last.Data["stage"] != "new" {
		t.Fatalf("last preview_watched event = %+v, want the plain watch's", last)
	} else if _, ok := last.Data["through"]; ok {
		t.Fatalf("plain watch's event names through: %+v", last.Data)
	}

	// A bead no flow governs is watched through any stage.
	if err := y.s.PutDepot(ctx, store.Depot{Name: "plain", Base: "origin/main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	free, err := y.s.CreateBead(ctx, store.NewBead{Title: "flowless", Depot: "plain", Stage: "new"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := y.s.Claim(ctx, free.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.s.SetHandle(ctx, sess.ID, map[string]any{"worktree": y.link}); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.WatchPreview(ctx, free.ID, "", "anywhere", "jo"); err != nil {
		t.Fatalf("watch of a bead no flow governs: %v", err)
	}
}

func TestWatchPreviewHasToHaveAWorktreeAndAnOpenBead(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()
	b2, err := y.s.CreateBead(ctx, store.NewBead{Title: "no session", Depot: "yardr.dev", Stage: "new"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.WatchPreview(ctx, b2.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), "no worktree to watch") {
		t.Fatalf("watch of a bead with no session = %v", err)
	}
	// A session that recorded no worktree, a cleaned one and one whose
	// directory is gone are no worktree either.
	sess, err := y.s.Claim(ctx, b2.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.s.SetHandle(ctx, sess.ID, map[string]any{"worktree": filepath.Join(t.TempDir(), "gone")}); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.WatchPreview(ctx, b2.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), "no worktree to watch") {
		t.Fatalf("watch of a bead whose worktree is gone = %v", err)
	}
	// A dir depot's bead is worked in the depot's directory itself.
	if err := y.s.SetHandle(ctx, sess.ID, map[string]any{"dir": y.wt}); err != nil {
		t.Fatal(err)
	}
	if p, err := y.s.WatchPreview(ctx, b2.ID, "mockups", "", "jo"); err != nil || p.Dir != filepath.Join(y.wt, "mockups") {
		t.Fatalf("watch of a dir depot's bead = %+v, %v", p, err)
	}
	if _, err := y.s.CloseBead(ctx, b2.ID, "done", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.WatchPreview(ctx, b2.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), "is closed") {
		t.Fatalf("watch of a closed bead = %v", err)
	}
}

func TestWatchPreviewIsForTheBeadsAgentItsOriginatorAndAnOperator(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()
	refused := "only an agent working " + y.bead.ID + ", the user it is for or the operator (jo) may watch its files"

	// Nobody who is not one of the three.
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "lee"); err == nil || !strings.Contains(err.Error(), refused+"; this is lee") {
		t.Fatalf("watch by lee = %v, want %q", err, refused)
	}
	if got, err := y.s.Previews(ctx); err != nil || len(got) != 0 {
		t.Fatalf("a refused watch left %+v, %v", got, err)
	}
	// The user the bead is for.
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "kim"); err != nil {
		t.Fatalf("watch by the originator: %v", err)
	}

	// The pane of another bead's agent is refused, whatever actor it names,
	// and the pane of this bead's agent passes.
	b2, err := y.s.CreateBead(ctx, store.NewBead{Title: "other", Depot: "yardr.dev", Stage: "new"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := y.s.Claim(ctx, b2.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	pane := y.pane(t, other, "yardr-b-new")
	if _, err := y.s.WatchPreview(pane, y.bead.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), refused+"; this is yardr-b-new") {
		t.Fatalf("watch from another bead's pane = %v, want %q", err, refused)
	}
	if err := y.s.SetHandle(ctx, other.ID, map[string]any{"agent": "yardr-b-new"}); err != nil {
		t.Fatal(err)
	}
	pane = y.pane(t, y.sess, "yardr-a-new")
	p, err := y.s.WatchPreview(pane, y.bead.ID, "mockups", "", "lee")
	if err != nil {
		t.Fatalf("watch from the bead's own pane: %v", err)
	}
	if p.Proposer != "yardr-a-new" {
		t.Fatalf("a pane's watch is started by %q, want its agent", p.Proposer)
	}
	// Who started a watch may stop it, and an operator may.
	if _, err := y.s.PreviewStop(pane, p.App, "lee"); err != nil {
		t.Fatalf("stop by the agent that started the watch: %v", err)
	}
	if _, err := y.s.PreviewStop(ctx, p.App, "lee"); err == nil {
		t.Fatal("lee stopped a watch they did not start")
	}

	// A command the agent leaves running in the background, as
	// `( yardr preview watch ... & )` does, has no parent but init's by the
	// time it calls. It is of the pane it was started in, whatever actor it
	// names, while the command line that started it runs: the session it
	// stays in has that command line's shell for its leader.
	orphan, endLeader := startOrphan(t)
	left := store.WithCaller(ctx, orphan)
	if kind, err := y.s.CallerOf(left); err != nil || kind != store.CallerBead {
		t.Fatalf("the agent's backgrounded command is %v, %v, want the pane of a bead's session", kind, err)
	}
	p, err = y.s.WatchPreview(left, y.bead.ID, "mockups", "", "lee")
	if err != nil {
		t.Fatalf("watch from the agent's backgrounded command: %v", err)
	}
	if p.Proposer != "yardr-a-new" {
		t.Fatalf("a backgrounded command's watch is started by %q, want its pane's agent", p.Proposer)
	}
	// Another bead's agent is told the same way: its backgrounded command
	// is refused, as its pane is.
	if err := y.s.SetHandle(ctx, y.sess.ID, map[string]any{"agent": "yardr-a-new", "worktree": y.link}); err != nil {
		t.Fatal(err)
	}
	y.pane(t, other, "yardr-b-new")
	if _, err := y.s.WatchPreview(left, y.bead.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), refused+"; this is yardr-b-new") {
		t.Fatalf("watch from another bead's backgrounded command = %v, want %q", err, refused)
	}
	// Once the command line that started it has ended, nothing says where
	// the command came from. The words say what was not found, not that the
	// agent it names is a stranger; a call that names no session is a person's.
	endLeader()
	if err := y.s.SetHandle(ctx, other.ID, map[string]any{"agent": "yardr-b-new"}); err != nil {
		t.Fatal(err)
	}
	y.pane(t, y.sess, "yardr-a-new")
	_, err = y.s.WatchPreview(store.WithSession(left, y.sess.ID), y.bead.ID, "", "", "yardr-a-new")
	if err == nil || !strings.Contains(err.Error(), refused+"; this call says it is yardr-a-new of session "+y.sess.ID+", but no process above it is in that session's pane") {
		t.Fatalf("watch from a command left running past its shell = %v", err)
	}
	if _, err := y.s.WatchPreview(left, y.bead.ID, "", "", "lee"); err == nil || !strings.Contains(err.Error(), refused+"; this is lee") {
		t.Fatalf("watch by lee from a command left running = %v", err)
	}
}

// startOrphan starts a shell that leads a session of its own, as a command a
// harness runs does, under this process, which is the pane's shell; the shell
// starts a command in the background from a subshell that ends at once, and
// the command's pid is answered. The command is then init's child but stays
// in the shell's session for as long as the shell runs; endLeader ends it.
func startOrphan(t *testing.T) (orphan int, endLeader func()) {
	t.Helper()
	cmd := exec.Command("sh", "-c", "( sleep 300 >/dev/null 2>&1 </dev/null & echo $! ); echo ready; read _")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if _, err := cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := false
	endLeader = func() {
		if !ended {
			ended = true
			cmd.Process.Kill()
			cmd.Wait()
		}
	}
	t.Cleanup(func() {
		endLeader()
		if orphan > 0 {
			syscall.Kill(orphan, syscall.SIGKILL)
		}
	})
	// "ready" comes once the subshell has ended, so the command has been
	// given to init when it is read.
	r := bufio.NewReader(out)
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("the backgrounded command's pid: %v", err)
	}
	if orphan, err = strconv.Atoi(strings.TrimSpace(line)); err != nil {
		t.Fatalf("the backgrounded command's pid %q: %v", line, err)
	}
	if ready, err := r.ReadString('\n'); err != nil || strings.TrimSpace(ready) != "ready" {
		t.Fatalf("the shell says %q, %v, want ready", ready, err)
	}
	return orphan, endLeader
}

func TestWatchPreviewStartsAnEndedWatchInPlace(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()
	first, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "jo")
	if err != nil {
		t.Fatal(err)
	}
	// The edge gave it a host while it ran. An update that names none leaves
	// the host, so the one that ends the watch keeps it.
	host := "p-12.preview.example.net"
	if _, err := y.s.UpdatePreview(ctx, first.App, store.PreviewUpdate{Host: &host}); err != nil {
		t.Fatal(err)
	}
	// It ends, its last request long ago; the bead is in another stage when
	// it is watched again.
	ended := "stage left"
	long := first.StartedAt.AddDate(0, 0, -3)
	if _, err := y.s.UpdatePreview(ctx, first.App, store.PreviewUpdate{State: store.PreviewStopped, StateDetail: &ended, LastRequest: &long}); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.Advance(ctx, y.bead.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	again, err := y.s.WatchPreview(ctx, y.bead.ID, "mockups", "", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if again.App != first.App || again.State != store.PreviewRunning || again.StateDetail != "" || again.Stage != "review" ||
		again.LastRequestAt != nil || !again.StartedAt.After(*first.StartedAt) || !strings.HasSuffix(again.Dir, "mockups") {
		t.Fatalf("watched again = %+v, want the same app running from now in review", again)
	}
	if again.Host != host {
		t.Fatalf("watched again has host %q, want the %q it had: the address stands", again.Host, host)
	}
	if all, _ := y.s.Previews(ctx); len(all) != 1 {
		t.Fatalf("the yard holds %d previews, want the one watch", len(all))
	}
	// The supervisor clears a host the edge no longer stands behind.
	none := ""
	if cleared, err := y.s.UpdatePreview(ctx, again.App, store.PreviewUpdate{Host: &none}); err != nil || cleared.Host != "" {
		t.Fatalf("clearing the host = %+v, %v", cleared, err)
	}

	// A preview of the name that is an app is not overwritten, and nothing a
	// watch is can be approved.
	if _, err := y.s.ApprovePreview(ctx, again.App, "jo"); err == nil {
		t.Fatal("a watch was approved")
	}
	if _, err := y.s.RestartPreview(ctx, again.App, "jo"); err == nil {
		t.Fatal("a watch was restarted as an app")
	}
	if _, err := y.s.PreviewStop(ctx, again.App, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.ForgetPreview(ctx, again.App, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.ProposePreview(ctx, store.NewPreview{App: again.App, Command: "serve", Dir: y.wt, Port: 8080}, "builder"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "jo"); err == nil || !strings.Contains(err.Error(), "already in the yard") {
		t.Fatalf("watch under the name of an app preview = %v", err)
	}
}

func TestWatchesAndPagesTakeNoneOfTheAppPreviewPlaces(t *testing.T) {
	t.Parallel()
	y := newWatchYard(t)
	ctx := context.Background()
	if _, err := y.s.WatchPreview(ctx, y.bead.ID, "", "", "jo"); err != nil {
		t.Fatal(err)
	}
	ref := putHTML(t, y.s, ctx, "kept")
	if _, err := y.s.PublishPage(ctx, store.NewPage{Title: "Kept", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo"); err != nil {
		t.Fatal(err)
	}
	for i := range store.PreviewLimit {
		np := store.NewPreview{App: "app" + string(rune('a'+i)), Command: "serve", Dir: y.wt, Port: 8080 + i}
		if _, err := y.s.ProposePreview(ctx, np, "builder"); err != nil {
			t.Fatalf("app preview %d with a watch and a page standing: %v", i+1, err)
		}
	}
	np := store.NewPreview{App: "appz", Command: "serve", Dir: y.wt, Port: 8099}
	if _, err := y.s.ProposePreview(ctx, np, "builder"); err == nil || !strings.Contains(err.Error(), "the most it may") {
		t.Fatalf("a fourth app preview = %v, want the limit", err)
	}
}
