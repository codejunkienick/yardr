package config

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"runtime"
	"strings"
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

	t.Run("bounds a child that keeps stdout open after exit", func(t *testing.T) {
		c := Command{
			What:      "test command",
			Argv:      []string{"sh", "-c", "sleep 0.2 &"},
			Dir:       t.TempDir(),
			Timeout:   5 * time.Second,
			Max:       1024,
			waitDelay: 50 * time.Millisecond,
		}
		_, err := c.Output(context.Background())
		if !errors.Is(err, exec.ErrWaitDelay) {
			t.Fatalf("err = %v, want %v", err, exec.ErrWaitDelay)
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
