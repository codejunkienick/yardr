package runner

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// After a daemon replace nothing waits for an exec session's process, so
// it exits into a zombie. Alive must reap it and call it gone, and the next
// pass must end the session, or the group's slot stays taken forever.
func TestExecZombieEndsTheSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	mustT(t, st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "exit 0", "dir": t.TempDir()}}, "me"))
	_, err := st.AddRoute(ctx, store.Route{Stage: "merge", Group: "assembly"}, "me")
	mustT(t, err)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "land it", Stage: "merge"}, "t")
	mustT(t, err)

	e := &Exec{noReap: true}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"exec": e},
		Backoff: time.Hour}
	mustT(t, d.Reconcile(ctx))
	got, err := st.GetBead(ctx, b.ID)
	mustT(t, err)
	if got.Session == nil {
		t.Fatalf("not started: %+v", got)
	}
	s, err := st.GetSession(ctx, *got.Session)
	mustT(t, err)
	pid, err := pidOf(s.Handle)
	mustT(t, err)
	if _, ok := UintOf(s.Handle["start"]); !ok {
		t.Fatalf("handle has no start time: %v", s.Handle)
	}

	// Wait for the zombie: the process has exited and nobody reaped it.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, err := procStat(pid); err == nil && st.state == 'Z' {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("process never became a zombie")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("kill(0) on a zombie: %v; the test no longer shows the bug", err)
	}

	mustT(t, d.Reconcile(ctx))
	s, err = st.GetSession(ctx, s.ID)
	mustT(t, err)
	if s.State != "died" {
		t.Fatalf("session state = %q, want died", s.State)
	}
	if _, err := procStat(pid); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("zombie not reaped: %v", err)
	}
	if alive, err := e.Alive(ctx, s.Handle); alive || err != nil {
		t.Fatalf("Alive = %v, %v after reaping", alive, err)
	}
}

// A handle whose pid now belongs to a later process is dead, and Stop
// leaves that process alone.
func TestExecStalePidIsNotOurs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	mustT(t, cmd.Start())
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })

	real, err := procStat(pid)
	mustT(t, err)
	e := &Exec{}
	ours := map[string]any{"pid": pid, "start": float64(real.start)}
	if alive, err := e.Alive(ctx, ours); !alive || err != nil {
		t.Fatalf("Alive with matching start = %v, %v", alive, err)
	}
	stale := map[string]any{"pid": pid, "log": "x", "start": float64(real.start - 1)}
	if alive, err := e.Alive(ctx, stale); alive || err != nil {
		t.Fatalf("Alive with stale start = %v, %v", alive, err)
	}
	mustT(t, e.Stop(ctx, stale))
	select {
	case <-exited:
		t.Fatal("Stop signalled a process the session does not own")
	case <-time.After(300 * time.Millisecond):
	}
}

// A cmd that is no string (`--set cmd=true` stores the boolean) fails the
// session with what was stored and how the string is written, where it said
// only that the group has no cmd. group add refuses such a group; this is
// for one that came another way.
func TestExecSaysWhatCmdIsWhenItIsNoString(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	start := func(cfg map[string]any) error {
		_, err := (&Exec{noReap: true}).Start(ctx, dispatch.Job{
			Bead:    store.Bead{ID: "b-1"},
			Session: store.Session{ID: "s-1"},
			Group:   store.Group{Name: "tick", Runner: "exec", Config: cfg},
		})
		return err
	}
	for want, cfg := range map[string]map[string]any{
		`group tick: exec runner needs config.cmd as a string, got the JSON boolean true; write --set 'cmd="true"'`:  {"cmd": true},
		`group tick: exec runner needs config.cmd as a string, got the JSON number 1.5; write --set 'cmd="1.5"'`:     {"cmd": 1.5},
		`group tick: exec runner needs config.dir as a string, got the JSON object {"a":1}; write --set 'dir="..."'`: {"cmd": "true", "dir": map[string]any{"a": 1.0}},
		"group tick: exec runner needs config.cmd": {},
	} {
		if err := start(cfg); err == nil || err.Error() != want {
			t.Errorf("Start(%v) = %v, want %s", cfg, err, want)
		}
	}
	if err := start(map[string]any{"cmd": "true", "dir": t.TempDir(), "log": t.TempDir() + "/log"}); err != nil {
		t.Fatalf("the string true is a command: %v", err)
	}
	// A key nothing reads is no reason not to run: the group was stored
	// before the store refused one, and doctor reports it.
	if err := start(map[string]any{"cmd": "true", "dir": t.TempDir(), "log": t.TempDir() + "/log", "idel": "5m"}); err != nil {
		t.Fatalf("a key nothing reads stopped the session: %v", err)
	}
}

// With no config.log a session logs under the yard's home, where it was the
// system temp dir: an isolated yard, whose environment has no TMPDIR, left
// one file per session in /tmp that removing the yard did not take
// (yardr-q2g8). config.log still wins.
func TestExecLogsUnderTheHome(t *testing.T) {
	// Serial: sets TMPDIR.
	ctx := context.Background()
	home, tmp := filepath.Join(t.TempDir(), "home"), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := &Exec{Home: home, noReap: true}
	start := func(session string, cfg map[string]any) string {
		t.Helper()
		h, err := e.Start(ctx, dispatch.Job{
			Bead:    store.Bead{ID: "b-1"},
			Session: store.Session{ID: session},
			Group:   store.Group{Name: "tick", Runner: "exec", Config: cfg},
		})
		mustT(t, err)
		pid, err := pidOf(h)
		mustT(t, err)
		_, _ = syscall.Wait4(pid, nil, 0, nil) // the command's output is all written
		log, _ := h["log"].(string)
		if b, err := os.ReadFile(log); err != nil || string(b) != "said\n" {
			t.Errorf("session %s: log %s holds %q (%v), want what the command said", session, log, b, err)
		}
		return log
	}
	if got, want := start("s-1", map[string]any{"cmd": "echo said"}), filepath.Join(home, "logs", "sessions", "yard-s-1.log"); got != want {
		t.Errorf("default log = %s, want %s", got, want)
	}
	set := filepath.Join(t.TempDir(), "own.log")
	if got := start("s-2", map[string]any{"cmd": "echo said", "log": set}); got != set {
		t.Errorf("log with config.log = %s, want %s", got, set)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("the temp dir holds %v (%v), want nothing", left, err)
	}
}

// An exec group's command starts with no descriptor above 2 that the daemon
// holds: os/exec closes none in a child, and the ones the C library opens for
// the daemon (a socket the resolver keeps on macOS) carry no close-on-exec
// flag (yardr-b4ep). This holds files open with the flag cleared, as libc
// leaves its own, and the command probes every one and says which answer. A
// script's own closing is no cover for it: not every sh can close what is
// above 9 (closefds in contrib/assembly), and an exec group's command need
// not be a script of ours.
func TestExecStartsWithNoInheritedFile(t *testing.T) {
	// Serial: it clears close-on-exec on files of the process, which the
	// sweep of any other start would mark again before this one's.
	ctx := context.Background()
	record := filepath.Join(t.TempDir(), "fds")
	var probes []string
	for i := 0; i < 3; i++ {
		f, err := os.Open(os.DevNull)
		mustT(t, err)
		// Place probes above the low descriptors shells reserve for script
		// inputs and saved redirections (e.g. fd 10 in dash/bash) and below
		// bash's fd 255. F_DUPFD leaves close-on-exec cleared by POSIX.
		fd, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_DUPFD, 64)
		f.Close()
		if errno != 0 {
			t.Fatal(errno)
		}
		dup := os.NewFile(fd, os.DevNull)
		t.Cleanup(func() { dup.Close() })
		probes = append(probes, strconv.Itoa(int(fd)))
	}
	cmd := "for probe in " + strings.Join(probes, " ") + "; do" +
		` [ -e /dev/fd/$probe ] || [ -L /dev/fd/$probe ] || continue; echo "leaked $probe" >>` + record + "; done" +
		"; echo done >>" + record
	e := &Exec{Home: filepath.Join(t.TempDir(), "home"), noReap: true}
	h, err := e.Start(ctx, dispatch.Job{
		Bead:    store.Bead{ID: "b-1"},
		Session: store.Session{ID: "s-1"},
		Group:   store.Group{Name: "tick", Runner: "exec", Config: map[string]any{"cmd": cmd}},
	})
	mustT(t, err)
	pid, err := pidOf(h)
	mustT(t, err)
	_, _ = syscall.Wait4(pid, nil, 0, nil) // the probe has said what it saw
	if got, err := os.ReadFile(record); err != nil || string(got) != "done\n" {
		t.Errorf("the command held descriptors %s open, and the probe says %q (%v), want only done", strings.Join(probes, ", "), got, err)
	}
}

// A stop signals only the session's own process group: the leader's pid
// and start time must still match the handle. A pid that is gone, or that
// another process has reused, is never signalled, and neither ESRCH nor
// EPERM from the signal is an error. (yardr-4wfs: the stop of a stale
// session signalled whatever process had the pid next — twice a landing's
// go test — and a group id of another user's answered EPERM, which the
// teardown retried forever.)
func TestExecStopSignalsOnlyAVerifiedLeader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const pid = 424242
	type sent struct {
		pid int
		sig syscall.Signal
	}
	term := []sent{{-pid, syscall.SIGTERM}}
	for _, tc := range []struct {
		name     string
		handle   map[string]any
		describe func(pid int) (stat, error)
		kill     func(pid int, sig syscall.Signal) error
		alive    bool
		want     []sent
	}{
		{
			name:     "a pid with no process is never signalled",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{}, fs.ErrNotExist },
			kill: func(pid int, sig syscall.Signal) error {
				t.Errorf("signal(%d, %v) on a gone pid", pid, sig)
				return nil
			},
		},
		{
			name:     "a pid another process reused is never signalled",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{state: 'R', start: 8}, nil },
			kill: func(pid int, sig syscall.Signal) error {
				t.Errorf("signal(%d, %v) on a reused pid", pid, sig)
				return nil
			},
		},
		{
			name:     "a handle with no start time owns nothing verifiable",
			handle:   map[string]any{"pid": pid},
			describe: func(pid int) (stat, error) { return stat{state: 'S', start: 7}, nil },
			kill: func(pid int, sig syscall.Signal) error {
				t.Errorf("signal(%d, %v) on an unverifiable pid", pid, sig)
				return nil
			},
		},
		{
			name:     "the session's own leader is signalled as a group",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{state: 'S', start: 7}, nil },
			kill:     func(pid int, sig syscall.Signal) error { return nil },
			alive:    true,
			want:     term,
		},
		{
			name:     "the session's own zombie is signalled for what it left behind",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{state: 'Z', start: 7}, nil },
			kill:     func(pid int, sig syscall.Signal) error { return nil },
			want:     term,
		},
		{
			name:     "EPERM signals nothing of ours: gone, not an error",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{state: 'S', start: 7}, nil },
			kill:     func(pid int, sig syscall.Signal) error { return syscall.EPERM },
			alive:    true,
			want:     term,
		},
		{
			name:     "ESRCH is a gone group: not an error",
			handle:   map[string]any{"pid": pid, "start": 7},
			describe: func(pid int) (stat, error) { return stat{state: 'S', start: 7}, nil },
			kill:     func(pid int, sig syscall.Signal) error { return syscall.ESRCH },
			alive:    true,
			want:     term,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []sent
			e := &Exec{describe: tc.describe, kill: func(pid int, s syscall.Signal) error {
				got = append(got, sent{pid, s})
				return tc.kill(pid, s)
			}}
			if alive, err := e.Alive(ctx, tc.handle); alive != tc.alive || err != nil {
				t.Fatalf("Alive = %v, %v; want %v", alive, err, tc.alive)
			}
			if err := e.Stop(ctx, tc.handle); err != nil {
				t.Fatalf("Stop = %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("signals = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExecStopRetriesWhenProcessIdentityIsUnknown(t *testing.T) {
	t.Parallel()
	wantErr := errors.New("process table unavailable")
	var signals []int
	e := &Exec{
		describe: func(int) (stat, error) { return stat{}, wantErr },
		kill: func(pid int, _ syscall.Signal) error {
			signals = append(signals, pid)
			return nil
		},
	}
	err := e.Stop(context.Background(), map[string]any{"pid": 424242, "start": 7})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Stop = %v, want %v so teardown can retry", err, wantErr)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %v, want none while identity is unknown", signals)
	}
}

// A live session whose process is gone ends, and its stop signals nothing
// and is not retried: the next pass has nothing left to stop.
func TestExecStaleSessionEndsAndStopsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	mustT(t, st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "exit 0", "dir": t.TempDir()}}, "me"))
	_, err := st.AddRoute(ctx, store.Route{Stage: "merge", Group: "assembly"}, "me")
	mustT(t, err)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "land it", Stage: "merge"}, "t")
	mustT(t, err)

	const stalePid = 424242
	type sent struct {
		pid int
		sig syscall.Signal
	}
	var signals []sent
	e := &Exec{noReap: true,
		describe: func(pid int) (stat, error) {
			if pid == stalePid {
				return stat{}, fs.ErrNotExist
			}
			return procStat(pid)
		},
		kill: func(pid int, s syscall.Signal) error {
			signals = append(signals, sent{pid, s})
			return nil
		}}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"exec": e},
		Backoff: time.Hour}
	mustT(t, d.Reconcile(ctx))
	got, err := st.GetBead(ctx, b.ID)
	mustT(t, err)
	if got.Session == nil {
		t.Fatalf("not started: %+v", got)
	}
	s, err := st.GetSession(ctx, *got.Session)
	mustT(t, err)
	realPid, err := pidOf(s.Handle)
	mustT(t, err)
	t.Cleanup(func() {
		_, _ = syscall.Wait4(realPid, nil, syscall.WNOHANG, nil) // exit 0, abandoned
	})

	mustT(t, st.SetHandle(ctx, s.ID, map[string]any{"pid": stalePid, "start": 7}))
	mustT(t, d.Reconcile(ctx))
	s, err = st.GetSession(ctx, s.ID)
	mustT(t, err)
	if s.State != "died" {
		t.Fatalf("session state = %q, want died", s.State)
	}
	if !s.Stopped {
		t.Fatal("stale session not marked stopped")
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %v, want none: a gone pid is never signalled", signals)
	}
	mustT(t, d.Reconcile(ctx))
	if len(signals) != 0 {
		t.Fatalf("signals after a second pass = %v, want none", signals)
	}
	if u, err := st.Unstopped(ctx); err != nil || len(u) != 0 {
		t.Fatalf("Unstopped = %v, %v; want none", u, err)
	}
}

// After a daemon replace nothing waits for an exec session's process, but
// the session is still the daemon's to supervise: passes keep it while it
// runs and end it once it exits. (noReap stands in for the replace: a
// start without the reaper goroutine the exec dropped.)
func TestExecAdoptedSessionRunsUntilItsProcessExits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	mustT(t, st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "sleep 30", "dir": t.TempDir()}}, "me"))
	_, err := st.AddRoute(ctx, store.Route{Stage: "merge", Group: "assembly"}, "me")
	mustT(t, err)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "land it", Stage: "merge"}, "t")
	mustT(t, err)

	e := &Exec{noReap: true}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"exec": e},
		Backoff: time.Hour}
	mustT(t, d.Reconcile(ctx))
	got, err := st.GetBead(ctx, b.ID)
	mustT(t, err)
	if got.Session == nil {
		t.Fatalf("not started: %+v", got)
	}
	s, err := st.GetSession(ctx, *got.Session)
	mustT(t, err)
	pid, err := pidOf(s.Handle)
	mustT(t, err)
	start, ok := UintOf(s.Handle["start"])
	if !ok {
		t.Fatalf("handle has no start time: %v", s.Handle)
	}
	t.Cleanup(func() {
		// Whatever is left of our own process, and only that.
		if st, err := procStat(pid); err == nil && st.start == start {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
	})

	// Adopted, not ended: pass after pass it still runs.
	mustT(t, d.Reconcile(ctx))
	s, err = st.GetSession(ctx, s.ID)
	mustT(t, err)
	if s.State != "running" {
		t.Fatalf("adopted session state = %q, want running", s.State)
	}

	// Its process exits: the next pass ends the session and reaps it.
	mustT(t, e.Stop(ctx, s.Handle))
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := procStat(pid)
		if errors.Is(err, fs.ErrNotExist) || st.state == 'Z' {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stopped process never exited")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mustT(t, d.Reconcile(ctx))
	s, err = st.GetSession(ctx, s.ID)
	mustT(t, err)
	if s.State != "died" {
		t.Fatalf("session state = %q, want died", s.State)
	}
	if _, err := procStat(pid); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the adopted process was not reaped: %v", err)
	}
	if !s.Stopped {
		t.Fatal("ended adopted session not marked stopped")
	}
}

// A stop for a session whose process is gone must not touch the process
// group that has the freed pid now: here a group whose leader exited,
// standing in for the next landing's go test. (yardr-4wfs: two landings
// died this way.)
func TestReplacedDaemonLeavesAnUnrelatedGroupAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// A group that outlives its leader: sh exits at once, its sleep stays
	// in the group. The sleep's output goes nowhere: it would otherwise
	// hold the pipe Wait waits on open for its whole 30 seconds.
	cmd := exec.Command("sh", "-c", "sleep 30 </dev/null >/dev/null 2>&1 & echo $!")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	mustT(t, cmd.Start())
	leader := cmd.Process.Pid
	mustT(t, cmd.Wait()) // reaps the leader; its pid is free again
	sleep, err := strconv.Atoi(strings.TrimSpace(out.String()))
	mustT(t, err)
	sleepStat, err := procStat(sleep)
	mustT(t, err)
	t.Cleanup(func() {
		if st, err := procStat(sleep); err == nil && st.start == sleepStat.start {
			_ = syscall.Kill(sleep, syscall.SIGKILL)
		}
	})
	if _, err := procStat(leader); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the leader's pid is not free: %v; the test no longer shows the bug", err)
	}

	st := storetest.New(t)
	mustT(t, st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "exit 0", "dir": t.TempDir()}}, "me"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "merge", Group: "assembly"}, "me")
	mustT(t, err)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "landed", Stage: "merge"}, "t")
	mustT(t, err)
	// The stale record of a landing that merged: ended, never stopped.
	sess, err := st.Claim(ctx, b.ID, "assembly", "merge", "yard")
	mustT(t, err)
	mustT(t, st.SetHandle(ctx, sess.ID, map[string]any{"pid": leader, "start": 1}))
	mustT(t, st.EndSession(ctx, sess.ID, "died", "the script exited"))
	if _, err := st.SetHold(ctx, b.ID, true, store.Expect{}, "t"); err != nil {
		t.Fatalf("hold: %v", err)
	}

	type sent struct {
		pid int
		sig syscall.Signal
	}
	var signals []sent
	e := &Exec{kill: func(pid int, s syscall.Signal) error {
		signals = append(signals, sent{pid, s})
		return syscall.Kill(pid, s)
	}}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"exec": e},
		Backoff: time.Hour}
	mustT(t, d.Reconcile(ctx))

	if len(signals) != 0 {
		t.Fatalf("signals = %v, want none: a gone pid is never signalled", signals)
	}
	if err := syscall.Kill(sleep, 0); err != nil {
		t.Fatalf("the unrelated sleep (pid %d) is gone (%v): the stop signalled its group", sleep, err)
	}
	s, err := st.GetSession(ctx, sess.ID)
	mustT(t, err)
	if !s.Stopped {
		t.Fatal("the stale session was not marked stopped")
	}
	if u, err := st.Unstopped(ctx); err != nil || len(u) != 0 {
		t.Fatalf("Unstopped = %v, %v; want none", u, err)
	}
}

// An exec group's command inherits the daemon's environment, and the
// daemon may have started with neither USER nor LOGNAME
// (server.ServerEnv passes none): each one missing or empty is the OS's
// own name for the process's uid instead, so a script that looks the user
// up by name answers with one. One the daemon has is kept, once.
func TestExecEnvCarriesUser(t *testing.T) {
	// Serial: sets USER and LOGNAME.
	me, err := config.LookupUsername(user.Current)
	if err != nil || me == "" {
		t.Skipf("the system names no user for this process: %v", err)
	}
	named := func(env []string, key string) (string, int) {
		var got string
		n := 0
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); k == key {
				got, n = v, n+1
			}
		}
		return got, n
	}
	check := func(t *testing.T, env []string, wantUser, wantLogin string) {
		t.Helper()
		if got, n := named(env, "USER"); got != wantUser || n != 1 {
			t.Fatalf("USER = %q (%d entries), want %q once", got, n, wantUser)
		}
		if got, n := named(env, "LOGNAME"); got != wantLogin || n != 1 {
			t.Fatalf("LOGNAME = %q (%d entries), want %q once", got, n, wantLogin)
		}
	}
	t.Run("kept", func(t *testing.T) {
		t.Setenv("USER", "exec-user")
		t.Setenv("LOGNAME", "exec-login")
		check(t, inherited(dispatch.Job{}), "exec-user", "exec-login")
	})
	t.Run("unset", func(t *testing.T) {
		unset := func(k string) {
			if v, ok := os.LookupEnv(k); ok {
				t.Cleanup(func() { os.Setenv(k, v) })
			}
			os.Unsetenv(k)
		}
		unset("USER")
		unset("LOGNAME")
		check(t, inherited(dispatch.Job{}), me, me)
	})
	t.Run("empty", func(t *testing.T) {
		t.Setenv("USER", "")
		t.Setenv("LOGNAME", "")
		check(t, inherited(dispatch.Job{}), me, me)
	})
}

// A script that runs past its exec group's timeout is stopped by the yard:
// the session fails with a reason naming the timeout, the bead is released
// with a note saying why, and the freed slot starts the next bead on the
// next pass. A group without the setting waits as before (see
// TestExecAdoptedSessionRunsUntilItsProcessExits).
func TestExecTimeoutEndsTheSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	mustT(t, st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "sleep 30", "dir": t.TempDir(), "timeout": "1s"}}, "me"))
	_, err := st.AddRoute(ctx, store.Route{Stage: "merge", Group: "assembly"}, "me")
	mustT(t, err)
	first, err := st.CreateBead(ctx, store.NewBead{Title: "land it", Stage: "merge"}, "t")
	mustT(t, err)
	next, err := st.CreateBead(ctx, store.NewBead{Title: "land it too", Stage: "merge"}, "t")
	mustT(t, err)

	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"exec": &Exec{}},
		Backoff: time.Hour, Interval: time.Hour} // the timeout, not the fallback tick, wakes the next pass
	mustT(t, d.Reconcile(ctx))
	got, err := st.GetBead(ctx, first.ID)
	mustT(t, err)
	if got.Session == nil {
		t.Fatalf("not started: %+v", got)
	}
	sess := *got.Session
	s, err := st.GetSession(ctx, sess)
	mustT(t, err)
	pid, err := pidOf(s.Handle)
	mustT(t, err)
	start, ok := UintOf(s.Handle["start"])
	if !ok {
		t.Fatalf("handle has no start time: %v", s.Handle)
	}
	// Whatever is left of our own sessions at the end, and only that: the
	// timed-out script is stopped by the pass, the next bead's still runs.
	var second string
	runCtx, stopRun := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() { runDone <- d.Run(runCtx) }()
	t.Cleanup(func() {
		stopRun()
		<-runDone
		for _, id := range []string{sess, second} {
			if id == "" {
				continue
			}
			s, err := st.GetSession(ctx, id)
			if err != nil {
				continue
			}
			pid, err := pidOf(s.Handle)
			start, ok := UintOf(s.Handle["start"])
			if err != nil || !ok {
				continue
			}
			if st, err := procStat(pid); err == nil && st.start == start {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
			_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
		}
	})

	// Run schedules a pass at the timeout instead of waiting for its regular
	// interval. Poll the outcome, not the clock.
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err = st.GetSession(ctx, sess)
		mustT(t, err)
		if s.State == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session still %s 10 s after its 1 s timeout", s.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if s.Error == nil || !strings.Contains(*s.Error, "timeout 1s") {
		t.Fatalf("failed session names %v, want timeout 1s", s.Error)
	}
	stopDeadline := time.Now().Add(5 * time.Second)
	for {
		st, err := procStat(pid)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && (st.start != start || st.state == 'Z')) {
			break
		}
		if time.Now().After(stopDeadline) {
			t.Fatalf("timed-out script process %d is still running: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err = st.GetBead(ctx, first.ID)
	mustT(t, err)
	if got.Session != nil {
		t.Fatalf("timed-out bead still holds its session: %+v", got)
	}
	notes, err := st.Notes(ctx, first.ID)
	mustT(t, err)
	var found bool
	for _, n := range notes {
		if strings.Contains(n.Text, sess) && strings.Contains(n.Text, "timeout") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no note on the bead names the timed-out session: %+v", notes)
	}
	var secondBead *store.Bead
	deadline = time.Now().Add(10 * time.Second)
	for {
		secondBead, err = st.GetBead(ctx, next.ID)
		mustT(t, err)
		if secondBead.Session != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the timed-out session's slot did not free for the next bead")
		}
		time.Sleep(50 * time.Millisecond)
	}
	second = *secondBead.Session
}

// A group with exit=outcome has its session's exit left in a file beside the
// log when its process ends, for dispatch to read (Exiter): by the reaper
// Start runs, and, once a daemon replaced itself and no reaper is left, by
// Alive as it reaps the zombie. Once Alive calls the process gone its exit is
// there to read, with the end of the log, whichever of the two left it. A
// group without the setting leaves no file, and its sessions have no exit to
// read.
func TestExecLeavesItsExitForTheYardToRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name      string
		cmd       string
		setting   bool
		adopted   bool // started without a reaper, as after a daemon replace
		removeLog bool
		want      int // the status read
		tail      string
	}{
		{name: "status 0", cmd: "echo built; exit 0", setting: true, want: 0, tail: "built"},
		{name: "another status", cmd: "echo one; echo two >&2; exit 3", setting: true, want: 3, tail: "one\ntwo"},
		{name: "a process a signal ended", cmd: "echo gone; kill -9 $$", setting: true, want: 128 + int(syscall.SIGKILL), tail: "gone"},
		{name: "log unavailable", cmd: "exit 0", setting: true, removeLog: true, want: 0, tail: "(log not readable)"},
		{name: "adopted, status 0", cmd: "echo built; exit 0", setting: true, adopted: true, want: 0, tail: "built"},
		{name: "adopted, another status", cmd: "echo one; exit 4", setting: true, adopted: true, want: 4, tail: "one"},
		{name: "no setting, no exit", cmd: "exit 3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := &Exec{Home: filepath.Join(t.TempDir(), "home"), noReap: c.adopted}
			cfg := map[string]any{"cmd": c.cmd, "dir": t.TempDir()}
			if c.setting {
				cfg["exit"] = "outcome"
			}
			h, err := e.Start(ctx, dispatch.Job{
				Bead:    store.Bead{ID: "b-1"},
				Session: store.Session{ID: "s-1"},
				Group:   store.Group{Name: "gate", Runner: "exec", Config: cfg},
			})
			mustT(t, err)
			log, _ := h["log"].(string)
			if got, _ := h["exit"].(string); c.setting && got != log+".exit" || !c.setting && got != "" {
				t.Fatalf("handle's exit = %q beside the log %s, want %v", got, log, c.setting)
			}
			// What the daemon's pass does: ask until the process is gone, and
			// then, at once, for its exit. The exit asked for a session that is
			// still running would be the reaper's to wait for.
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if alive, err := e.Alive(ctx, h); err != nil {
					t.Fatal(err)
				} else if !alive {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the process never ended")
				}
			}
			if c.removeLog {
				if err := os.Remove(log); err != nil {
					t.Fatal(err)
				}
			}
			x, ok := e.Exit(ctx, h, 20)
			if ok != c.setting || x.Code != c.want || x.Tail != c.tail {
				t.Errorf("Exit = %+v, %v; want status %d with the log's end %q, %v", x, ok, c.want, c.tail, c.setting)
			}
			if _, err := os.Stat(log + ".exit"); c.setting == errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the exit file's state = %v, want it to exist: %v", err, c.setting)
			}
		})
	}
}

// One file holds the exits of a group's sessions that share a log, and a
// line is found by the process it names, its pid and start time: another
// session's line, a reused pid's and a line that is cut or not one are never
// taken for it, and the last of two for one process stands.
func TestExitLineIsFoundByItsProcess(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gate.log.exit")
	mustT(t, os.WriteFile(path, []byte("100 5 0\n200 7 3\nnot a line\n300 9\n100 6 1\n200 7 4\n"), 0o600))
	for _, c := range []struct {
		pid   int
		start uint64
		want  int
		ok    bool
	}{
		{100, 5, 0, true},
		{100, 6, 1, true}, // the pid again, a later process
		{100, 7, 0, false},
		{200, 7, 4, true}, // the last line for it
		{300, 9, 0, false},
		{400, 1, 0, false},
	} {
		if got, ok := exitLine(path, c.pid, c.start); got != c.want || ok != c.ok {
			t.Errorf("exitLine(%d, %d) = %d, %v; want %d, %v", c.pid, c.start, got, ok, c.want, c.ok)
		}
	}
	if _, ok := exitLine(filepath.Join(t.TempDir(), "none"), 100, 5); ok {
		t.Error("a file that does not exist holds an exit")
	}
}

// Alive may call a process gone in the moment between its reaper's wait
// returning and its line being written, so Exit waits for a reaper of this
// daemon that has not finished (and for none that has, nor one of another
// process with its pid): without it that pass would find no exit and end the
// session as died, though the process ended with one.
func TestExitWaitsForTheReaperLeavingIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := &Exec{}
	path := filepath.Join(t.TempDir(), "gate.log.exit")
	h := map[string]any{"pid": 77, "start": uint64(5), "exit": path}
	// A later process with the pid has a reaper of its own, which this
	// session's exit does not wait for.
	e.reaping.Store(reapKey{77, 6}, make(chan struct{}))
	done := make(chan struct{})
	e.reaping.Store(reapKey{77, 5}, done)
	answered := make(chan dispatch.Exit, 1)
	go func() {
		x, _ := e.Exit(ctx, h, 20)
		answered <- x
	}()
	select {
	case x := <-answered:
		t.Fatalf("Exit answered %+v while the reaper had not left its line", x)
	case <-time.After(50 * time.Millisecond):
	}
	mustT(t, os.WriteFile(path, []byte("77 5 2\n"), 0o600))
	close(done)
	select {
	case x := <-answered:
		if x.Code != 2 {
			t.Errorf("Exit = %+v, want the status the reaper left", x)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Exit did not answer once the reaper had finished")
	}
}

// The gate script a card can add: an exec group with exit=outcome, whose
// script moves nothing, has its bead moved by its exit under a real
// dispatcher and store, with the end of its log as the note, whichever waited
// for the process: the reaper Start runs, or Alive once a daemon replaced
// itself. The dispatcher finds the runner's Exit by an interface assertion
// that no compiler checks, so this is also what holds Exec to dispatch.Exiter.
func TestExecGateScriptEndsByItsExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		cmd     string
		adopted bool // started without a reaper, as after a daemon replace
		stage   string
		note    string // what the yard's note says of the exit
		tail    string // and of the end of the log
	}{
		{"status 0", "echo staging is up; exit 0", false, "staged", "status 0, so the yard reported done", "staging is up"},
		{"another status", "echo staging said no; exit 3", false, "rejected", "status 3, so the yard reported failed", "staging said no"},
		{"adopted, status 0", "echo staging is up; exit 0", true, "staged", "status 0, so the yard reported done", "staging is up"},
		{"adopted, another status", "echo staging said no; exit 3", true, "rejected", "status 3, so the yard reported failed", "staging said no"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := storetest.New(t)
			mustT(t, st.PutDepot(ctx, store.Depot{Name: "web", Path: t.TempDir()}, "me"))
			flow, err := store.ParseFlow("gate -> staged on done | rejected on failed\nstaged terminal\nrejected terminal\n")
			mustT(t, err)
			flow.Name = "web"
			_, err = st.PutFlow(ctx, *flow, "me")
			mustT(t, err)
			mustT(t, st.SetFlowPointer(ctx, "web", "", "web", "me"))
			mustT(t, st.PutGroup(ctx, store.Group{Name: "stager", Runner: "exec", Limit: 1,
				Config: map[string]any{"cmd": c.cmd, "exit": "outcome"}}, "me"))
			_, err = st.AddRoute(ctx, store.Route{Stage: "gate", Group: "stager"}, "me")
			mustT(t, err)
			bead, err := st.CreateBead(ctx, store.NewBead{Title: "stage it", Stage: "gate", Depot: "web"}, "me")
			mustT(t, err)
			d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{
				"exec": &Exec{Home: filepath.Join(t.TempDir(), "home"), noReap: c.adopted}}, Backoff: time.Hour}

			// A pass starts the script, and each later one that finds its
			// process gone ends the session by the exit.
			var got *store.Bead
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				mustT(t, d.Reconcile(ctx))
				got, err = st.GetBead(ctx, bead.ID)
				mustT(t, err)
				if got.Stage != "gate" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the bead is still in gate, its session %v", got.Session)
				}
			}
			if got.Stage != c.stage || got.Session != nil {
				t.Fatalf("bead at %s with session %v, want %s with none", got.Stage, got.Session, c.stage)
			}
			notes, err := st.Notes(ctx, bead.ID)
			mustT(t, err)
			var yard []string
			for _, n := range notes {
				if n.Author == "yard" {
					yard = append(yard, n.Text)
				}
			}
			if len(yard) != 1 || !strings.Contains(yard[0], c.note) || !strings.Contains(yard[0], c.tail) {
				t.Errorf("the yard's notes = %q, want one saying %q and carrying the log's end %q", yard, c.note, c.tail)
			}
			evs, err := st.Events(ctx, bead.ID, 1000)
			mustT(t, err)
			for _, e := range evs {
				if e.Kind == "session_died" || e.Kind == "session_failed" {
					t.Errorf("the session ended as %s: %v", e.Kind, e.Data)
				}
			}
		})
	}
}
