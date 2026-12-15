package config

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
)

// A command's timeout kills its group, but only while its leader is still
// the command: a pid the kernel has handed to another process since is
// never signalled. A leader that is gone may still have a child in the
// group, so the signal goes ahead then. (yardr-4wfs: the kills after the
// command was reaped fired at whatever group had the pid next.)
func TestCommandTimeout(t *testing.T) {
	t.Run("signals only its own group", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			baseline  func() (peer.Stat, error)
			current   func() (peer.Stat, error)
			wantKills int
		}{
			{
				name:      "a pid another process reused is never signalled",
				baseline:  func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 7}, nil },
				current:   func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 8}, nil },
				wantKills: 0,
			},
			{
				name:      "an unreadable process table is not a missing leader",
				baseline:  func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 7}, nil },
				current:   func() (peer.Stat, error) { return peer.Stat{}, errors.New("process table unavailable") },
				wantKills: 0,
			},
			{
				name:      "an unknown leader is never signalled",
				baseline:  func() (peer.Stat, error) { return peer.Stat{}, fs.ErrNotExist },
				current:   func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 8}, nil },
				wantKills: 0,
			},
			{
				name:      "a gone leader may still have a child: signalled",
				baseline:  func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 7}, nil },
				current:   func() (peer.Stat, error) { return peer.Stat{}, fs.ErrNotExist },
				wantKills: 3,
			},
			{
				name:      "the command's own leader is signalled",
				baseline:  func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 7}, nil },
				current:   func() (peer.Stat, error) { return peer.Stat{State: 'R', Start: 7}, nil },
				wantKills: 3,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				var kills []int
				c := Command{
					What: "test command", Argv: []string{"sleep", "0.2"},
					Dir: t.TempDir(), Timeout: 20 * time.Millisecond, Max: 1024,
					describe: func(pid int) (peer.Stat, error) {
						calls++
						if calls == 1 {
							return tc.baseline()
						}
						return tc.current()
					},
					kill: func(pid int, sig syscall.Signal) error {
						if sig != syscall.SIGKILL || pid >= 0 {
							t.Errorf("signal(%d, %v), want SIGKILL to the group", pid, sig)
						}
						kills = append(kills, pid)
						return nil
					},
				}
				_, err := c.Output(context.Background())
				if err == nil || !strings.Contains(err.Error(), "no answer within 20ms") {
					t.Fatalf("err = %v, want the timeout", err)
				}
				if len(kills) != tc.wantKills {
					t.Fatalf("kills = %d, want %d", len(kills), tc.wantKills)
				}
			})
		}
	})

	t.Run("takes an exited leader for exited, reaped or not", func(t *testing.T) {
		cmd := exec.Command("true")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		awaitExit(cmd.Process.Pid)
		if !(Command{}).exited(cmd.Process) {
			t.Error("a leader still to be reaped reads as running")
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		if !(Command{}).exited(cmd.Process) {
			t.Error("a reaped leader reads as running")
		}
	})

	t.Run("names its group's state at the timeout", func(t *testing.T) {
		// Only Linux tells a group's states; elsewhere the error is as it was.
		if runtime.GOOS != "linux" {
			t.Skip("a process group's states are read from Linux's /proc")
		}
		// "; :" keeps the shell from exec'ing sleep, so the group holds both.
		c := Command{What: "test command", Argv: []string{"sh", "-c", "sleep 30; :"}, Dir: t.TempDir(), Timeout: 300 * time.Millisecond, Max: 1024}
		_, err := c.Output(context.Background())
		if err == nil || !strings.Contains(err.Error(), "its group at the timeout:") || !strings.Contains(err.Error(), "sleep S") {
			t.Fatalf("err = %v, want its group's states at the timeout, sleep S among them", err)
		}
	})

	t.Run("says whose deadline ended it", func(t *testing.T) {
		// A command's Timeout runs on a child of the caller's context, so
		// either deadline ends it the same way and only the text tells them
		// apart. The ending deadline is 20 ms away and the other is an hour,
		// so how fast the machine is cannot make it the other one.
		const soon, hour = 20 * time.Millisecond, time.Hour
		within := func(d time.Duration) func() (context.Context, context.CancelFunc) {
			return func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), d)
			}
		}
		gaveUp := func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}
		for _, tc := range []struct {
			name    string
			caller  func() (context.Context, context.CancelFunc)
			timeout time.Duration
			want    string
		}{
			{"the caller's deadline is the nearer", within(soon), hour, "test command: no answer before the caller's deadline"},
			{"its own timeout is the nearer", within(hour), soon, "test command: no answer within 20ms"},
			// The final two cases enter Output with a caller context that has
			// already expired or been canceled, so its state is unambiguous.
			{"both are past before it runs", within(-time.Second), time.Nanosecond, "test command: no answer before the caller's deadline"},
			{"the caller gave up", gaveUp, hour, "test command: context canceled"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := tc.caller()
				defer cancel()
				c := Command{What: "test command", Argv: []string{"sleep", "300"}, Dir: t.TempDir(), Timeout: tc.timeout, Max: 1024}
				// A prefix: on Linux its own timeout's error goes on to say
				// what its group was doing.
				if _, err := c.Output(ctx); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
					t.Fatalf("err = %v, want %q", err, tc.want)
				}
			})
		}
	})
}

func TestCommandWaitDelay(t *testing.T) {
	t.Run("default leaves room for loaded I/O goroutines", func(t *testing.T) {
		if got := (Command{}).effectiveWaitDelay(); got != 10*time.Second {
			t.Fatalf("effectiveWaitDelay() = %s, want 10s", got)
		}
	})

	// The timeout may pass while Wait still waits for the pipes. The program
	// had ended on its own by then, so the answer is the same. A caller's
	// context can end in the same gap between the leader's exit and Wait.
	t.Run("bounds a child that keeps stdout open after exit", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, script   string
			timeout, delay time.Duration
			late           bool // cancel once the leader has exited, before Wait
		}{
			{"before the timeout", "sleep 30 & echo $! >job.pid", 5 * time.Second, 50 * time.Millisecond, false},
			{"past the timeout", "sleep 30 & echo $! >job.pid", 1500 * time.Millisecond, 2 * time.Second, false},
			{"caller cancelled after the exit", "sleep 30 & echo $! >job.pid", time.Minute, 50 * time.Millisecond, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				killJobAtCleanup(t, dir)
				signalled := false
				c := Command{
					What:      "test command",
					Argv:      []string{"sh", "-c", tc.script},
					Dir:       dir,
					Timeout:   tc.timeout,
					Max:       1024,
					waitDelay: tc.delay,
					kill: func(pid int, sig syscall.Signal) error {
						signalled = true
						return syscall.Kill(pid, sig)
					},
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tc.late {
					var once sync.Once
					c.describe = func(pid int) (peer.Stat, error) {
						once.Do(func() {
							awaitExit(pid)
							cancel()
						})
						return peer.Describe(pid)
					}
				}
				_, err := c.Output(ctx)
				if !errors.Is(err, exec.ErrWaitDelay) {
					t.Fatalf("err = %v, want %v", err, exec.ErrWaitDelay)
				}
				if pid := jobPid(dir); signalled || pid == 0 || syscall.Kill(pid, 0) != nil {
					t.Errorf("job pid %d is not left running (group signalled: %v)", pid, signalled)
				}
			})
		}
	})

	// Run answers for a run that exited 0 whatever still holds its output:
	// exit 0, and stderr says what is missing. A job that let go of the
	// pipes is no part of that, and a run that failed keeps its own status.
	// Every job runs on, among them one whose wait outlasted the timeout and
	// one whose context ended once the leader had, before Wait.
	t.Run("Run answers a run whose job holds its output as run", func(t *testing.T) {
		t.Parallel()
		held := func(delay string) string {
			return "[its output was still open " + delay + " after it exited: something it started in the background holds it; what that prints is not here]"
		}
		for _, tc := range []struct {
			name, script string
			delay        time.Duration // 0: the real one, which a clean end never waits out
			timeout      time.Duration // 0: a minute, which no case waits out
			late         bool          // the context ends once the leader has exited, before Wait
			stderr       string
			exit         int
		}{
			{name: "a job that let go of the pipes", script: "sleep 30 >/dev/null 2>&1 & echo $! >job.pid"},
			{name: "a job that holds them", script: "sleep 30 & echo $! >job.pid", delay: 50 * time.Millisecond, stderr: held("50ms")},
			{name: "a job that holds them after exit 3", script: "sleep 30 & echo $! >job.pid; exit 3", delay: 50 * time.Millisecond, exit: 3},
			{name: "a job that holds them past the timeout", script: "sleep 30 & echo $! >job.pid", delay: 2 * time.Second, timeout: 1500 * time.Millisecond, stderr: held("2s")},
			{name: "a job that holds them, cancelled after the exit", script: "sleep 30 & echo $! >job.pid", delay: 50 * time.Millisecond, late: true, stderr: held("50ms")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				killJobAtCleanup(t, dir)
				timeout := tc.timeout
				if timeout == 0 {
					timeout = time.Minute
				}
				signalled := false
				c := Command{What: "test command", Argv: []string{"sh", "-c", tc.script}, Dir: dir,
					Timeout: timeout, Max: 1024, waitDelay: tc.delay,
					kill: func(pid int, sig syscall.Signal) error {
						signalled = true
						return syscall.Kill(pid, sig)
					}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tc.late {
					// The first read of the leader is between Start and Wait. A
					// context ended there, the leader gone, has os/exec call
					// Cancel for a command that has exited.
					var once sync.Once
					c.describe = func(pid int) (peer.Stat, error) {
						once.Do(func() {
							awaitExit(pid)
							cancel()
						})
						return peer.Describe(pid)
					}
				}
				_, stderr, exit, err := c.Run(ctx)
				if err != nil || exit != tc.exit || stderr != tc.stderr {
					t.Errorf("Run = stderr %q, exit %d, %v; want stderr %q, exit %d", stderr, exit, err, tc.stderr, tc.exit)
				}
				// kill -0 alone would miss a kill just sent: the job answers it
				// until it is reaped.
				if pid := jobPid(dir); signalled || pid == 0 || syscall.Kill(pid, 0) != nil {
					t.Errorf("job pid %d is not left running (group signalled: %v)", pid, signalled)
				}
			})
		}
	})
}

// awaitExit waits for pid, a child not yet waited for, to have exited.
func awaitExit(pid int) {
	for fuse := time.Now().Add(10 * time.Second); time.Now().Before(fuse); time.Sleep(time.Millisecond) {
		if st, err := peer.Describe(pid); err != nil || st.State == 'Z' {
			return
		}
	}
}

// jobPid is the pid a test's script wrote to job.pid in dir, 0 when it wrote
// none.
func jobPid(dir string) int {
	b, _ := os.ReadFile(filepath.Join(dir, "job.pid"))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

// killJobAtCleanup has the job a test's script left running in dir killed
// when the test ends.
func killJobAtCleanup(t *testing.T, dir string) {
	t.Cleanup(func() {
		if pid := jobPid(dir); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

// Run answers both streams and the exit status whatever the ending: a
// non-zero exit keeps its stdout, a stdout past Max is cut with its whole
// length marked, stderr keeps its last 2,048 bytes, and a run that did not
// end on its own says how it ended with exit -1.
func TestCommandRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name, script string
		timeout      time.Duration
		stdout       string
		stderr       string
		exit         int
		err          string
	}{
		{name: "exit 0", script: "echo out; echo err >&2", stdout: "out\n", stderr: "err\n"},
		{name: "exit 3 keeps both streams", script: "echo out; echo err >&2; exit 3", stdout: "out\n", stderr: "err\n", exit: 3},
		{name: "a long stdout is cut and marked", script: "head -c 20 /dev/zero | tr '\\0' a",
			stdout: "aaaaaaaaaa\n[cut: the first 10 of 20 bytes]"},
		{name: "a long stderr keeps its tail", script: "head -c 3000 /dev/zero | tr '\\0' e >&2; printf z >&2",
			stderr: strings.Repeat("e", runStderr-1) + "z"},
		{name: "a signal", script: "echo before; kill -9 $$", stdout: "before\n", exit: -1, err: "ended by killed"},
		{name: "the timeout", script: "echo before; sleep 30", timeout: 200 * time.Millisecond, stdout: "before\n", exit: -1, err: "stopped after 200ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			out, stderr, exit, err := Command{What: "a test", Argv: []string{"/bin/sh", "-c", tc.script}, Dir: t.TempDir(), Timeout: timeout, Max: 10}.Run(ctx)
			if string(out) != tc.stdout || stderr != tc.stderr || exit != tc.exit {
				t.Errorf("Run = %q, %q, exit %d; want %q, %q, exit %d", out, stderr, exit, tc.stdout, tc.stderr, tc.exit)
			}
			if (err == nil) != (tc.err == "") || err != nil && err.Error() != tc.err {
				t.Errorf("Run's error = %v, want %q", err, tc.err)
			}
		})
	}
	if _, _, exit, err := (Command{What: "a test", Argv: []string{"/no/such/program"}, Timeout: time.Minute, Max: 10}).Run(ctx); exit != -1 ||
		err == nil || !strings.HasPrefix(err.Error(), "it did not start: ") {
		t.Errorf("a program that is not there: exit %d, %v", exit, err)
	}
}
