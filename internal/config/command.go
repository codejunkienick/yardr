package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"yardr.dev/yardr/internal/peer"
)

// commandKillAgain is how long after the kill of a command's group the
// group is killed again: time for a child that was being forked to be there.
const commandKillAgain = 50 * time.Millisecond

// CommandWaitDelay is how long cmd.Wait gives the I/O goroutines after the
// command exits or is killed before closing their pipes. One second expires
// under heavy CPU load before Go schedules the pipe-copy goroutines of a
// cleanly exited command; ten seconds still bounds a child that escaped the
// group and held stdout or stderr open. A variable so that internal/server's
// shell card test, which leaves a job holding the output, need not wait it
// out.
var CommandWaitDelay = 10 * time.Second

// Command is a program the operator named in a setting, which the yard runs
// for what it prints: a crew member's env_command, the command of a source
// that says a subscription's limits. It is run without a shell, its stdin
// closed unless Stdin says what it reads, in a process group of its own
// that is killed whole if the program still runs when Timeout is over, so
// that nothing of it is left behind.
type Command struct {
	// What names the command in an error: the setting and the argv.
	What string
	// Argv is the program and its arguments. The program is found as
	// envProgram says: a leading ~/ is the user's home, a relative path with
	// a directory in it is from Dir, a bare name is looked up on PATH.
	Argv []string
	// Dir is where it runs.
	Dir string
	// Env is its environment; nil is the caller's.
	Env []string
	// Stdin is what it reads; nil is a closed stdin.
	Stdin []byte
	// Timeout bounds the run, and Max what it may print on stdout, in bytes.
	Timeout time.Duration
	Max     int

	// describe, kill and waitDelay are hooks for tests; zero uses the real
	// ones (peer.Describe, syscall.Kill, CommandWaitDelay).
	describe  func(pid int) (peer.Stat, error)
	kill      func(pid int, sig syscall.Signal) error
	waitDelay time.Duration
}

// Output runs the command and returns what it printed on stdout. An error
// names the command, an exit status or the timeout (its own, or the
// caller's deadline when that came first), and the last lines of its
// stderr: never its stdout.
func (c Command) Output(ctx context.Context) ([]byte, error) {
	out, _, err := c.OutputWithStderr(ctx)
	return out, err
}

// OutputWithStderr runs the command like Output and also returns the last
// lines of stderr, whether it succeeded or failed. This lets a caller report
// an invalid answer or a refusal without ever exposing the command's stdout.
func (c Command) OutputWithStderr(ctx context.Context) ([]byte, string, error) {
	stdout, stderr := &capped{max: c.Max}, &tail{max: 4096}
	atTimeout, cctx, err := c.run(ctx, stdout, stderr)
	lines := stderr.lines()
	switch {
	case errors.Is(cctx, context.DeadlineExceeded):
		// A deadline ended the run, and cctx cannot say whose: a caller whose
		// 10 s wait ended a command with 30 s of its own must not be told it
		// had 30. So the caller's ctx is asked before Timeout is named. With
		// both passed by now there is no telling which was first, and the
		// caller's is said, by this order.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, lines, fmt.Errorf("%s: no answer before the caller's deadline%s", c.What, lines)
		}
		return nil, lines, fmt.Errorf("%s: no answer within %s%s%s", c.What, c.Timeout, atTimeout, lines)
	case cctx != nil:
		return nil, lines, fmt.Errorf("%s: %w", c.What, cctx)
	case err != nil:
		// An exit status, or why it could not be run: neither holds
		// anything the command printed.
		return nil, lines, fmt.Errorf("%s: %w%s", c.What, err, lines)
	case stdout.over:
		return nil, lines, fmt.Errorf("%s: printed more than %d bytes%s", c.What, c.Max, lines)
	}
	return stdout.buf.Bytes(), lines, nil
}

// runStderr is the most of its stderr Run returns: the end, where a
// program says what went wrong.
const runStderr = 2048

// Run runs the command for everything it shows, whatever the ending: its
// stdout, the first Max bytes with a cut marked with the whole length;
// the last 2,048 bytes of its stderr; and its exit status. The error says
// how a run that did not end on its own ended, without What, since its
// caller shows it as the first line of what ran: stopped at the timeout
// (the group killed as OutputWithStderr kills it), ended by a signal, or
// never started. Its exit is then -1. A program that exited 0 and left
// something holding its output is one that ran: exit 0, no error, and a
// last line of stderr that says so.
func (c Command) Run(ctx context.Context) ([]byte, string, int, error) {
	stdout, stderr := &capped{max: c.Max}, &tail{max: runStderr}
	_, cctx, err := c.run(ctx, stdout, stderr)
	out := stdout.buf.Bytes()
	if stdout.over {
		out = append(out, fmt.Sprintf("\n[cut: the first %d of %d bytes]", c.Max, stdout.total)...)
	}
	out, errText := []byte(strings.ToValidUTF8(string(out), "")), strings.ToValidUTF8(string(stderr.buf), "")
	var exit *exec.ExitError
	switch {
	case errors.Is(cctx, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return out, errText, -1, fmt.Errorf("stopped at the caller's deadline")
	case errors.Is(cctx, context.DeadlineExceeded):
		return out, errText, -1, fmt.Errorf("stopped after %s", c.Timeout)
	case cctx != nil:
		return out, errText, -1, fmt.Errorf("stopped: %w", cctx)
	case errors.As(err, &exit):
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return out, errText, -1, fmt.Errorf("ended by %s", ws.Signal())
		}
		return out, errText, exit.ExitCode(), nil
	case errors.Is(err, exec.ErrWaitDelay):
		// Wait says this only of a program that exited 0, while something it
		// started still holds its output. That is a run, with what had come
		// by then, and a line saying that the rest is not here.
		if errText != "" && !strings.HasSuffix(errText, "\n") {
			errText += "\n"
		}
		errText += fmt.Sprintf("[its output was still open %s after it exited: something it started in the background holds it; what that prints is not here]", c.effectiveWaitDelay())
		return out, errText, 0, nil
	case err != nil:
		return out, errText, -1, fmt.Errorf("it did not start: %w", err)
	}
	return out, errText, 0, nil
}

// run starts the command with stdout and stderr as given, in a process
// group of its own, and waits for it. When the context ends, the group is
// killed only if its leader still runs. It answers what its group was doing
// at the timeout, how its context ended (nil where the command ended first),
// and Wait's error or why it could not start.
func (c Command) run(ctx context.Context, stdout, stderr io.Writer) (string, error, error) {
	prog, err := envProgram(c.Argv[0], c.Dir)
	if err != nil {
		return "", nil, err
	}
	// cctx ends at Timeout or when the caller's ctx does, whichever is first,
	// and reads the same either way. ctx keeps its name for that: asking it
	// afterwards is how the two are told apart.
	cctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, prog, c.Argv[1:]...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// The whole group is killed at the timeout, and the pipes are given up
	// a moment later: a command that is a script leaves a child behind
	// (the tool it waits on) which would hold them open otherwise.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// start is the leader's start time, read once it runs. Every kill
	// below verifies the pid is still ours first: a reaped pid may
	// already belong to another group, which must never be signalled. A
	// leader that is gone may still have a child in the group, so the
	// signal goes ahead then; one that another process reused is left
	// alone, as is one whose start was never read. Ready closes once the
	// start is read or given up on, so a kill racing the start waits for
	// it instead.
	ready := make(chan struct{})
	var start uint64
	known := false
	kill := func() error {
		<-ready
		if !known {
			return nil
		}
		st, err := c.statOf(cmd.Process.Pid)
		if err == nil && st.Start != start {
			return nil // reused: another process has the pid now
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err // identity is unknown: do not signal the group
		}
		return c.signal(-cmd.Process.Pid, syscall.SIGKILL)
	}
	// Before the first kill the group is still as the timeout found it, so
	// that is when it is read, for the error to say whether a child stood
	// stalled or had not yet been started. Wait returns only after Cancel
	// has run, so the text is read after Wait with no lock, and so is
	// whether it stopped the command.
	var atTimeout string
	// The context can also end after the command has, while Wait waits for
	// output that something it started holds, and cctx reads the same then.
	// So only a Cancel that found the command still running says that the
	// context ended the run.
	canceled := false

	// One kill is not enough: a child the command's shell is forking as
	// the kill lands is missed by it (seen on macOS) and left running, in
	// the group, when the shell is gone. It is there a moment later, so
	// the group is killed again then, and once more when the pipes have
	// been given up, for a child that took longer to appear.
	cmd.Cancel = func() error {
		// Like a kill, this waits for Start's read of the leader.
		<-ready
		// os/exec can call this after the command has exited, when its
		// watcher finds the context ended before Wait has come for its
		// answer. Nothing is stopped then, and what the command started is
		// left running.
		if c.exited(cmd.Process) {
			return os.ErrProcessDone
		}
		canceled = true
		atTimeout = groupState(cmd.Process.Pid)
		err := kill()
		time.Sleep(commandKillAgain)
		kill()
		return err
	}
	cmd.WaitDelay = c.effectiveWaitDelay()
	// Start and Wait, not Run, so the leader's start time is read while
	// it runs.
	if serr := cmd.Start(); serr != nil {
		close(ready)
		err = serr
	} else {
		if st, serr := c.statOf(cmd.Process.Pid); serr == nil {
			start, known = st.Start, true
		}
		close(ready)
		err = cmd.Wait()
	}
	// The group is killed a last time where Cancel stopped the command. One
	// that started and was not stopped ended first, whatever the context
	// has said since; one that did not start may owe that to the context.
	ended := cctx.Err()
	switch {
	case canceled:
		kill()
	case cmd.Process != nil:
		ended = nil
	}
	return atTimeout, ended, err
}

// groupState says what each process of group pgid is doing, for the
// own-timeout error: each member's program and state in pid order
// ("sh S, sleep S"), or "no process" for an empty group. Where the OS
// cannot tell (anywhere but Linux) or the read fails, it says nothing.
func groupState(pgid int) string {
	ms, err := peer.Group(pgid)
	if err != nil {
		return ""
	}
	each := make([]string, len(ms))
	for i, m := range ms {
		each[i] = m.Comm + " " + string(m.State)
	}
	if len(each) == 0 {
		each = []string{"no process"}
	}
	return "; its group at the timeout: " + strings.Join(each, ", ")
}

// effectiveWaitDelay is the WaitDelay cmd.Wait uses: waitDelay when a test
// sets one, else CommandWaitDelay.
func (c Command) effectiveWaitDelay() time.Duration {
	if c.waitDelay > 0 {
		return c.waitDelay
	}
	return CommandWaitDelay
}

// statOf reads what the OS says of the process pid, from the fake table
// in tests, from the OS otherwise.
func (c Command) statOf(pid int) (peer.Stat, error) {
	if c.describe != nil {
		return c.describe(pid)
	}
	return peer.Describe(pid)
}

// exited reports whether the leader p has exited. One still to be reaped
// takes a signal as a running process does, so only its state tells; a
// reaped one has no state left to read, and takes no signal. It is asked in
// that order because Wait may reap it between the two.
func (c Command) exited(p *os.Process) bool {
	if st, err := c.statOf(p.Pid); err == nil && st.State == 'Z' {
		return true
	}
	return errors.Is(p.Signal(syscall.Signal(0)), os.ErrProcessDone)
}

// signal sends sig to pid (negative: the process group), through the
// fake table in tests.
func (c Command) signal(pid int, sig syscall.Signal) error {
	if c.kill != nil {
		return c.kill(pid, sig)
	}
	return syscall.Kill(pid, sig)
}

// Missing reports why the command's program cannot be found, without
// running it; nil when it can.
func (c Command) Missing() error {
	prog, err := envProgram(c.Argv[0], c.Dir)
	if err == nil {
		_, err = exec.LookPath(prog)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", c.What, err)
	}
	return nil
}

// capped keeps the first max bytes written to it and notes that there were
// more.
type capped struct {
	buf   bytes.Buffer
	max   int
	over  bool
	total int // every byte written, kept or not
}

func (c *capped) Write(p []byte) (int, error) {
	c.total += len(p)
	if room := c.max - c.buf.Len(); len(p) > room {
		c.over = true
		c.buf.Write(p[:max(room, 0)])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

// tail keeps the last max bytes written to it.
type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

// lines is the last few lines kept, as the end of an error: what the
// command said went wrong. Empty when it said nothing.
func (t *tail) lines() string {
	const keep = 5
	var out []string
	for _, l := range strings.Split(string(t.buf), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return ""
	}
	if len(out) > keep {
		out = out[len(out)-keep:]
	}
	return "; its stderr ended: " + strings.Join(out, " | ")
}
