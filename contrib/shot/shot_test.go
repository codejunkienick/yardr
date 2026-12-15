package shot

// These tests run the reference screenshot script against pages of their
// own: an httptest server on loopback, never the network and never Dokku.
// The script runs without the box's proxy variables, so a box behind a
// proxy runs the same suite; the tests that need a proxy set their own.
// The shot itself needs headless Chrome, which the machine running the
// tests may not have, may give no display to draw on (macOS Chrome then
// hangs), may write the shot and then never exit, or may be
// too loaded for it to finish; then that test skips. A stand-in Chrome
// proves the script passes the page through with the right flags. The refusals need no Chrome: the script checks the file and the
// page first. Nothing waits on Chrome without a deadline: the script stops
// it after SHOT_TIMEOUT, and the tests stop the script at their context's.
// SHOT_TIMEOUT is what a test gives the script, the script's input, and is
// not scaled; the context's deadline, every wait for a stand-in and every
// bound on how long a run took are written for an idle box and sized to the
// machine (testload.Scale), as in the other contrib suites.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/testload"
)

// The stand-ins below are links to one launcher (scripttest), not new
// executable files: the first run of a new file waits behind the machine's
// other first runs on macOS, and that wait would come out of the script's
// SHOT_TIMEOUT and the test's context. The launchers are in a directory of
// their own, which this removes after the run.
//
// The script's TMPDIR (suiteTmp) is another: the script makes its throwaway
// profile there and removes it when it exits, but a test that kills it outright
// (a Chrome that does not finish) gives its trap no chance to.
func TestMain(m *testing.M) {
	// go test -short omits this suite. Its real Chrome and its deadline
	// tests are the long pole of a quiet full run; the landing, the quiet
	// run and CI pass no -short, so they still run it (docs/testing.md,
	// A short run). testing.Short panics until the flags are parsed, and
	// m.Run is what parses them, after the work this return skips.
	flag.Parse()
	if testing.Short() {
		os.Exit(0)
	}
	var err error
	if suiteTmp, err = os.MkdirTemp("", "yardr-shot-"); err != nil {
		panic(err)
	}
	code := m.Run()
	scripttest.Remove()
	os.RemoveAll(suiteTmp)
	os.Exit(code)
}

// suiteTmp is the TMPDIR every run of the script gets (scriptEnv): one
// directory for the whole run of the suite, made for it by TestMain and
// removed with it, so that the profile of a script that was killed outright
// goes too, and none is left in the machine's TMPDIR.
var suiteTmp string

// page is one local page at /page; every other path is missing.
func page(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body><h1>shot</h1></body></html>"))
	})
	mux.HandleFunc("/redirect-to-missing", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/missing", http.StatusFound)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// shotTimeout is the script's own Chrome bound, a minute: what
// TestShotWritesAWindowSizedPNG gives it as SHOT_TIMEOUT where the machine is
// not loaded (windowTimeout), and, for an idle box, how long a test waits on
// the script (shotFuse).
const shotTimeout = time.Minute

// shotLoadTimeout is the deadline the window-sized-PNG test gives a
// loaded machine: ten seconds, twenty times a prompt Chrome's half a
// second. Under load that test skips a Chrome that misses its deadline,
// so the full minute would be spent only to skip (yardr-c2vt: 65-72 s
// under -race on a loaded machine, 6 s quiet).
const shotLoadTimeout = 10 * time.Second

// hostGiveUp is how long a host-failure line gets before the run is stopped.
// It is the loaded deadline. The test of a process that is still running
// shortens it, so the stop is the thing the test waits for.
var hostGiveUp = shotLoadTimeout

// shotFuse is how long a test waits on the script before it gives up on it:
// a fuse against a script that hangs, not a measure of it. It is written for
// an idle box and sized to the machine (testload.Scale), so a script that was
// only slow under a landing's load is not failed for it. The deadline a test
// gives the script as SHOT_TIMEOUT is the script's input and is not scaled.
func shotFuse() time.Duration {
	return testload.Scale(shotTimeout)
}

// shotCtx gives runShot its deadline: the tests never wait on the script
// past shotFuse, whatever Chrome does.
func shotCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), shotFuse())
	t.Cleanup(cancel)
	return ctx
}

// windowTimeout is the deadline TestShotWritesAWindowSizedPNG gives the
// shot: the full minute when quiet, short under load, where a stalled
// Chrome skips instead of failing.
func windowTimeout() time.Duration {
	if underLoad() {
		return shotLoadTimeout
	}
	return shotTimeout
}

// runShot runs the script with args and env added to its own, without the
// box's proxy variables (scriptEnv). The script's Chrome can hang under
// load, so ctx carries the deadline: at it the script's process group is
// killed whole (a wrapper script's child would otherwise keep the output
// pipe open past the timeout) and runShot returns what was printed so far
// with the reason, in the script's own Chrome-timeout words.
func runShot(ctx context.Context, t *testing.T, args []string, env ...string) (int, string) {
	t.Helper()
	rc, out, err := runShotCmd(ctx, args, env...)
	if err != nil {
		t.Fatalf("shot %v: %v", args, err)
	}
	return rc, out
}

// runShotCmd is runShot without the test: a caller that arms the deadline
// after the stand-in is ready runs the script ahead of that, from another
// goroutine, where the test must not fail.
func runShotCmd(ctx context.Context, args []string, env ...string) (int, string, error) {
	// A child, so a host that cannot run Chrome can stop this run without
	// cancelling the caller's context (runStarted).
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	return runStarted(ctx, stop, exec.CommandContext(ctx, "./shot", args...), env)
}

// runShotTermIgnored is runShotCmd for a script started by something that
// ignores TERM, as a supervisor can: the ignore is inherited through the exec,
// so the script's shell and everything it forks start with it, and a TERM to
// any of them does nothing.
func runShotTermIgnored(ctx context.Context, args []string, env ...string) (int, string, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", `trap '' TERM; exec ./shot "$@"`, "sh"}, args...)...)
	return runStarted(ctx, stop, cmd, env)
}

// runStarted runs cmd, which starts the script, as runShotCmd describes.
// stop ends cmd's context. A Chrome that logs a host failure
// (hostFailureMarkers) and is still running shotLoadTimeout later is stopped
// then. Those lines mean this host's Chrome will not finish a shot the
// script can use. A bus warning is not one of them: Chrome prints "Failed
// to connect to the bus" and still finishes, so a timeout beside that line
// can be a real hang and is left to the quiet minute, where it fails
// (windowVerdict).
func runStarted(ctx context.Context, stop context.CancelFunc, cmd *exec.Cmd, env []string) (int, string, error) {
	start := time.Now()
	cmd.Env = scriptEnv(env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	w := &hostWatch{stop: stop}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	w.halt()
	out := []byte(w.String())
	return shotResult(ctx, start, out, err)
}

// shotResult is what runStarted makes of cmd.Run. A script that exited on its
// own keeps that status, even when the host deadline also fired while its
// output was still draining: a non-zero exit beside a host-failure line is
// the script's own refusal, and windowVerdict fails it. A deadline that
// stopped a process still running is the timeout. ErrWaitDelay is a script
// that exited 0 while something it started still held its output, a success
// (yardr-8ybv). A signalled exit (ExitCode -1) is the deadline's kill, not
// an exit the script chose.
func shotResult(ctx context.Context, start time.Time, out []byte, err error) (int, string, error) {
	if err == nil {
		return 0, string(out), nil
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return exit.ExitCode(), string(out), nil
	case errors.Is(err, exec.ErrWaitDelay):
		return 0, string(out), nil
	case ctx.Err() != nil:
		return 1, string(out) + "shot: chrome did not finish within " + timeoutSecs(ctx, start) + "\n", nil
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out), nil
	default:
		return 0, "", err
	}
}

// hostWatch is the script's combined output. On the first line that says this
// host cannot run Chrome, it arms the loaded deadline and stops the run if
// the script is still going then (runStarted). A Chrome that prints the line
// and exits inside the deadline is left alone: halt runs when the run returns
// and drops the timer.
type hostWatch struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	timer   *time.Timer
	stop    context.CancelFunc
	stopped bool
}

func (w *hostWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	// The whole log is not scanned again. A host-failure line can be printed
	// for the whole deadline, and each write would otherwise copy the log so
	// far (hostFailureWritten).
	if w.timer == nil && !w.stopped && hostFailureWritten(w.buf.Bytes(), len(p)) {
		w.timer = time.AfterFunc(hostGiveUp, w.stop)
	}
	return n, err
}

func (w *hostWatch) halt() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
	}
}

func (w *hostWatch) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// timeoutSecs words ctx's deadline as whole seconds ("60s"), the script's
// SHOT_TIMEOUT shape, so a timeout from either reads the same. A context
// with no deadline, or one stopped while its deadline is still ahead (a
// host that cannot run Chrome, at the loaded deadline), words the time the
// run took instead.
func timeoutSecs(ctx context.Context, start time.Time) string {
	d := time.Since(start)
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < time.Second {
		d = deadline.Sub(start)
	}
	if s := int(d.Seconds() + 0.5); s > 0 {
		return strconv.Itoa(s) + "s"
	}
	return "0s"
}

// scriptEnv is the script's environment: its own, without the proxy
// variables, plus env. curl honours the proxy for every host, so the box's
// proxy would bend every test that checks a page (a proxy that answers
// nothing fails them all); each test that needs a proxy sets its own. Its
// TMPDIR is the suite's (suiteTmp), the last of an environment's repeats of a
// name being the one that counts.
func scriptEnv(env ...string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(env)+1)
	for _, kv := range base {
		if name, _, _ := strings.Cut(kv, "="); isProxyVar(name) {
			continue
		}
		out = append(out, kv)
	}
	return append(append(out, "TMPDIR="+suiteTmp), env...)
}

// isProxyVar reports whether name is a proxy variable curl honours.
func isProxyVar(name string) bool {
	switch strings.ToLower(name) {
	case "http_proxy", "https_proxy", "all_proxy", "no_proxy":
		return true
	}
	return false
}

// underLoad reports whether a slow Chrome is the machine's fault, not the
// shot's: the landing suite, and any run with the race detector, load the
// machine enough that headless Chrome can miss its minute, and so does
// whatever else the machine is doing, which the gate's factor or its load
// average shows (machineLoaded): a plain full run beside other work is as
// slow.
func underLoad() bool {
	return os.Getenv("YARDR_LANDING") != "" || race() || machineLoaded()
}

// machineLoaded reports whether the machine is too loaded for a timing
// verdict: testload.Loaded, the one answer every suite shares. It is the gate's
// factor above 1 or the machine's own one-minute load average past its core
// count (loadedmachine in .yardr/test, rule R1 in docs/testing.md), read as
// this is asked, and a load that cannot be read is no load: an unknown load
// excuses no hang, as it passes no package there.
func machineLoaded() bool {
	return testload.Loaded()
}

// race reports whether the test binary was built with the race detector,
// read from its build info.
func race() bool {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range bi.Settings {
		if s.Key == "-race" {
			return s.Value == "true"
		}
	}
	return false
}

// standin is a SHOT_CHROME that shoots nothing: it records its arguments
// and writes want to the --screenshot target, so the test sees what flags
// the script passed and what file it named.
func standin(t *testing.T, want string, exitCode int) (env []string, args string) {
	t.Helper()
	dir := t.TempDir()
	args = filepath.Join(dir, "args")
	bin := filepath.Join(dir, "chrome")
	script := "#!/bin/sh\n" +
		"echo \"$@\" >" + args + "\n" +
		"for a in \"$@\"; do case \"$a\" in --screenshot=*) out=${a#--screenshot=};; esac; done\n"
	if want != "" {
		script += "printf '%s' '" + want + "' >\"$out\"\n"
	}
	script += "exit " + strconv.Itoa(exitCode) + "\n"
	scripttest.Write(t, bin, script)
	return []string{"SHOT_CHROME=" + bin}, args
}

func TestShotIsExecutable(t *testing.T) {
	info, err := os.Stat("shot")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Error("contrib/shot/shot must be executable")
	}
}

func TestShotUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"http://127.0.0.1/"}, {"a", "b", "c"}} {
		if rc, out := runShot(shotCtx(t), t, args); rc != 2 || !strings.Contains(out, "shot <url> <file>") {
			t.Errorf("shot %v: exit %d, %q, want exit 2 with the usage", args, rc, out)
		}
	}
}

// frameStandin is a SHOT_CHROME like standin's that also keeps the frame:
// where the script shoots through a wrapper, the stand-in copies the file://
// page it was passed to wrap, since the throwaway profile is gone by the
// time the test looks. On a direct shot wrap is never written.
func frameStandin(t *testing.T, want string, exitCode int) (env []string, args, wrap string) {
	t.Helper()
	dir := t.TempDir()
	args = filepath.Join(dir, "args")
	wrap = filepath.Join(dir, "wrap.html")
	bin := filepath.Join(dir, "chrome")
	script := "#!/bin/sh\n" +
		"echo \"$@\" >" + args + "\n" +
		"for a in \"$@\"; do case \"$a\" in --screenshot=*) out=${a#--screenshot=};; esac; done\n" +
		"for a in \"$@\"; do case \"$a\" in file://*) cp \"${a#file://}\" " + wrap + " 2>/dev/null;; esac; done\n"
	if want != "" {
		script += "printf '%s' '" + want + "' >\"$out\"\n"
	}
	script += "exit " + strconv.Itoa(exitCode) + "\n"
	scripttest.Write(t, bin, script)
	return []string{"SHOT_CHROME=" + bin}, args, wrap
}

// The script passes the page to Chrome with its flags, and removes the
// throwaway profile afterwards. The window is 1280 wide where SHOT_WIDTH is
// unset (or empty, as SHOT_TIMEOUT's is) and as wide as it says where it is
// set, and 800 high either way; Chrome is passed one window flag, never two
// that disagree. Under 500 wide Chrome is passed a frame of that width
// holding the page, not the page itself, since no narrower window lays out
// narrower; at 500 and above the page goes direct.
func TestShotPassesFlagsToChrome(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	for _, c := range []struct {
		name   string
		env    []string
		width  string // the shot's width, as the window flag and the frame carry it
		window string // the one window flag Chrome is passed
		wrap   bool   // Chrome is passed a frame page, not the page itself
	}{
		{"SHOT_WIDTH unset", nil, "1280", "--window-size=1280,800", false},
		{"SHOT_WIDTH empty", []string{"SHOT_WIDTH="}, "1280", "--window-size=1280,800", false},
		{"SHOT_WIDTH=390", []string{"SHOT_WIDTH=390"}, "390", "--window-size=390,800", true},
		{"SHOT_WIDTH=499", []string{"SHOT_WIDTH=499"}, "499", "--window-size=499,800", true},
		{"SHOT_WIDTH=500", []string{"SHOT_WIDTH=500"}, "500", "--window-size=500,800", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, argsFile, wrapFile := frameStandin(t, "shot", 0)
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, outText := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, append(env, c.env...)...)
			if rc != 0 {
				t.Fatalf("shot: exit %d: %s", rc, outText)
			}
			got, err := os.ReadFile(out)
			if err != nil || string(got) != "shot" {
				t.Fatalf("shot wrote %q, %v, want the stand-in's bytes", got, err)
			}
			raw, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			args := string(raw)
			for _, want := range []string{"--headless", "--disable-gpu",
				"--screenshot=" + out} {
				if !strings.Contains(args, want) {
					t.Errorf("Chrome was passed %q, which lacks %s", args, want)
				}
			}
			var windows []string
			for _, field := range strings.Fields(args) {
				if strings.HasPrefix(field, "--window-size=") {
					windows = append(windows, field)
				}
			}
			if !slices.Equal(windows, []string{c.window}) {
				t.Errorf("Chrome was passed %q, want the one window flag %s", args, c.window)
			}
			prof := ""
			for _, field := range strings.Fields(args) {
				if rest, ok := strings.CutPrefix(field, "--user-data-dir="); ok {
					prof = rest
				}
			}
			if prof == "" {
				t.Fatalf("Chrome was passed %q, with no --user-data-dir", args)
			}
			// A script killed outright leaves its profile where it made it, so
			// the suite's TMPDIR is where the profile has to be.
			if filepath.Dir(prof) != suiteTmp {
				t.Errorf("the throwaway profile %s is not in the suite's TMPDIR %s", prof, suiteTmp)
			}
			if c.wrap {
				if strings.Contains(args, s.URL+"/page") {
					t.Errorf("Chrome was passed %q, which names the page instead of its frame", args)
				}
				if !strings.Contains(args, "file://"+prof+"/") {
					t.Errorf("Chrome was passed %q, with no frame in the throwaway profile %s", args, prof)
				}
				wrap, err := os.ReadFile(wrapFile)
				if err != nil {
					t.Fatalf("the stand-in kept no frame: %v", err)
				}
				for _, want := range []string{"<iframe", `src="` + s.URL + "/page" + `"`,
					`width="` + c.width + `"`, `height="800"`, "margin:0"} {
					if !strings.Contains(string(wrap), want) {
						t.Errorf("the frame is %q, which lacks %s", wrap, want)
					}
				}
			} else {
				if !strings.Contains(args, s.URL+"/page") {
					t.Errorf("Chrome was passed %q, which lacks the page", args)
				}
				if _, err := os.Stat(wrapFile); !os.IsNotExist(err) {
					t.Errorf("Chrome was passed a frame where the page goes direct: %v", err)
				}
			}
			if _, err := os.Stat(prof); !os.IsNotExist(err) {
				t.Errorf("the throwaway profile %s is still there: %v", prof, err)
			}
		})
	}
}

// With SHOT_WAIT set, Chrome is passed a virtual-time budget of that many
// seconds in milliseconds, so a page whose assets arrive late is shot with
// them; without it, unset or empty, Chrome is passed no budget flag at all,
// exactly the flags it takes today. The budget composes with a narrow
// window: a framed shot carries it too.
func TestShotPassesWaitBudgetToChrome(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	for _, c := range []struct {
		name   string
		env    []string
		budget string // the budget flag Chrome is passed, or "" for none
	}{
		{"SHOT_WAIT unset", nil, ""},
		{"SHOT_WAIT empty", []string{"SHOT_WAIT="}, ""},
		{"SHOT_WAIT=1", []string{"SHOT_WAIT=1"}, "--virtual-time-budget=1000"},
		{"SHOT_WAIT=5", []string{"SHOT_WAIT=5"}, "--virtual-time-budget=5000"},
		{"SHOT_WAIT=5 at SHOT_WIDTH=390", []string{"SHOT_WAIT=5", "SHOT_WIDTH=390"}, "--virtual-time-budget=5000"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, argsFile := standin(t, "shot", 0)
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, append(env, c.env...)...)
			if rc != 0 {
				t.Fatalf("shot: exit %d: %s", rc, text)
			}
			raw, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			args := string(raw)
			var budgets []string
			for _, field := range strings.Fields(args) {
				if strings.HasPrefix(field, "--virtual-time-budget=") {
					budgets = append(budgets, field)
				}
			}
			switch {
			case c.budget == "" && len(budgets) != 0:
				t.Errorf("Chrome was passed %q, want no virtual-time budget without SHOT_WAIT", args)
			case c.budget != "" && !slices.Equal(budgets, []string{c.budget}):
				t.Errorf("Chrome was passed %q, want the one budget flag %s", args, c.budget)
			}
			if !strings.Contains(args, s.URL+"/page") && !strings.Contains(args, "file://") {
				t.Errorf("Chrome was passed %q, which names neither the page nor its frame", args)
			}
		})
	}
}

// The frame carries the page's URL in an attribute, so what would break out
// of it is escaped: &<>". The page is never fetched here, a stand-in curl
// answers, since the URL's only purpose is what the frame makes of it.
func TestShotEscapesTheFramedURL(t *testing.T) {
	s := page(t)
	dir := t.TempDir()
	fake := filepath.Join(dir, "curl")
	scripttest.Write(t, fake, "#!/bin/sh\nexit 0\n")
	env, argsFile, wrapFile := frameStandin(t, "shot", 0)
	env = append(env, "SHOT_WIDTH=390", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	url := s.URL + `/page?a=1&b=<2>&c="3"`
	out := filepath.Join(t.TempDir(), "shot.png")
	rc, text := runShot(shotCtx(t), t, []string{url, out}, env...)
	if rc != 0 {
		t.Fatalf("shot: exit %d: %s", rc, text)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), url) {
		t.Errorf("Chrome was passed %q, which names the page instead of its frame", raw)
	}
	wrap, err := os.ReadFile(wrapFile)
	if err != nil {
		t.Fatalf("the stand-in kept no frame: %v", err)
	}
	want := `src="` + s.URL + `/page?a=1&amp;b=&lt;2&gt;&amp;c=&quot;3&quot;"`
	if !strings.Contains(string(wrap), want) {
		t.Errorf("the frame is %q, which lacks %s", wrap, want)
	}
}

// Under 500 wide the page is shot through a frame, so one that forbids
// framing is refused naming the header, before Chrome runs and with no file;
// at 500 and above the same page shoots direct, and a page whose policy
// names no frame rule shoots framed.
func TestShotRefusesAFramingForbiddenPage(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	framed := "<html><body>shot</body></html>"
	mux := http.NewServeMux()
	mux.HandleFunc("/deny", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		_, _ = w.Write([]byte(framed))
	})
	mux.HandleFunc("/sameorigin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		_, _ = w.Write([]byte(framed))
	})
	mux.HandleFunc("/lower", func(w http.ResponseWriter, r *http.Request) {
		w.Header()["x-frame-options"] = []string{"DENY"}
		_, _ = w.Write([]byte(framed))
	})
	mux.HandleFunc("/ancestors-none", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		_, _ = w.Write([]byte(framed))
	})
	mux.HandleFunc("/ancestors-mixed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'")
		_, _ = w.Write([]byte(framed))
	})
	mux.HandleFunc("/csp-other", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		_, _ = w.Write([]byte(framed))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	for _, c := range []struct {
		name   string
		path   string
		width  string
		refuse bool
		token  string // the header the refusal names
	}{
		{"DENY", "/deny", "390", true, "X-Frame-Options"},
		{"SAMEORIGIN", "/sameorigin", "390", true, "X-Frame-Options"},
		{"lowercase", "/lower", "390", true, "X-Frame-Options"},
		{"frame-ancestors alone", "/ancestors-none", "390", true, "frame-ancestors"},
		{"frame-ancestors among others", "/ancestors-mixed", "390", true, "frame-ancestors"},
		{"a policy with no frame rule shoots", "/csp-other", "390", false, ""},
		{"a forbidden page shoots direct at 1280", "/deny", "1280", false, ""},
		{"a forbidden page shoots direct at 500", "/ancestors-none", "500", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, argsFile := standin(t, "shot", 0)
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{s.URL + c.path, out}, append(env, "SHOT_WIDTH="+c.width)...)
			if !c.refuse {
				if rc != 0 {
					t.Fatalf("shot: exit %d: %s", rc, text)
				}
				if got, err := os.ReadFile(out); err != nil || string(got) != "shot" {
					t.Fatalf("shot wrote %q, %v, want the stand-in's bytes", got, err)
				}
				return
			}
			if rc == 0 {
				t.Fatalf("shot %s at %s: exit 0, want a refusal", c.path, c.width)
			}
			for _, want := range []string{s.URL + c.path, c.token} {
				if !strings.Contains(text, want) {
					t.Errorf("shot %s at %s: %q, which does not name %s", c.path, c.width, text, want)
				}
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for a page that forbids framing")
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("a shot of it is at %s", out)
			}
		})
	}
}

// A setting outside its accepted values is refused naming the variable, and
// Chrome never runs. An invalid SHOT_ANY_STATUS or SHOT_WAIT is checked
// before the page is fetched, so their cases use a port nothing listens on.
func TestShotRefusesABadSetting(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	shut := closedAddr(t)
	for _, tc := range []struct {
		setting string
		values  []string
		url     string
		refusal func(string) string
	}{
		{
			setting: "SHOT_WIDTH",
			values:  []string{"abc", "0", "00", "-5", "12.5", "390px", "3 90", "99999999999999999999"},
			url:     s.URL + "/page",
			refusal: func(value string) string {
				return "SHOT_WIDTH=" + value + " is not a positive number of pixels"
			},
		},
		{
			setting: "SHOT_ANY_STATUS",
			values:  []string{"yes", "true", "2", "01", "00", "-1", " 1", "1 "},
			url:     "http://" + shut + "/page",
			refusal: func(value string) string {
				return "SHOT_ANY_STATUS=" + value + " is not 1 (on) or 0 (off)"
			},
		},
		{
			setting: "SHOT_WAIT",
			values:  []string{"abc", "0", "00", "-5", "12.5", "5s", "3 0", "99999999999999999999"},
			url:     "http://" + shut + "/page",
			refusal: func(value string) string {
				return "SHOT_WAIT=" + value + " is not a positive number of seconds"
			},
		},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			for _, value := range tc.values {
				t.Run(value, func(t *testing.T) {
					env, argsFile := standin(t, "shot", 0)
					out := filepath.Join(t.TempDir(), "shot.png")
					rc, text := runShot(shotCtx(t), t, []string{tc.url, out}, append(env, tc.setting+"="+value)...)
					if want := tc.refusal(value); rc != 1 || !strings.Contains(text, want) {
						t.Errorf("%s=%q: exit %d, %q, want exit 1 with %q", tc.setting, value, rc, text, want)
					}
					if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
						t.Errorf("%s=%q: Chrome ran despite the refusal: %v", tc.setting, value, err)
					}
					if _, err := os.Stat(out); !os.IsNotExist(err) {
						t.Errorf("%s=%q: a shot is at %s", tc.setting, value, out)
					}
				})
			}
		})
	}
}

// A loopback page shoots however the proxy variables are set: the check
// bypasses the proxy for loopback, the way Go's clients do, so a proxy
// that answers nothing cannot fail it. no_proxy names another host, so
// the bypass must come from the script and not the environment.
func TestShotBypassesADeadProxyForLoopback(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	// A proxy that answers nothing: listened on and closed.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String()
	l.Close()
	env, _ := standin(t, "shot", 0)
	env = append(env,
		"http_proxy="+dead, "https_proxy="+dead, "all_proxy="+dead,
		"HTTP_PROXY="+dead, "HTTPS_PROXY="+dead, "ALL_PROXY="+dead,
		"no_proxy=example.invalid", "NO_PROXY=example.invalid",
	)
	out := filepath.Join(t.TempDir(), "shot.png")
	rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, env...)
	if rc != 0 {
		t.Fatalf("a loopback page past a dead proxy: exit %d: %s", rc, text)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "shot" {
		t.Fatalf("shot wrote %q, %v, want the stand-in's bytes", got, err)
	}
}

// The check carries --noproxy with the page's host exactly for a loopback
// page (Go's bypass set: 127.0.0.0/8, ::1 and localhost); a remote page
// keeps no flag, so it goes through the proxy it may need. A stand-in
// curl records its arguments instead of fetching, so the table pins the
// match with no network.
func TestShotBypassesTheProxyOnlyForLoopback(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want string // the --noproxy host, or "" for no flag
	}{
		{"127.0.0.1", "http://127.0.0.1:9/page", "127.0.0.1"},
		{"127.0.0.2", "http://127.0.0.2/page", "127.0.0.2"},
		{"127.1.2.3 over https", "https://127.1.2.3:443/page", "127.1.2.3"},
		{"behind userinfo", "http://ada@127.0.0.1/page", "127.0.0.1"},
		{"localhost", "http://localhost:9/page", "localhost"},
		{"localhost in uppercase", "http://LOCALHOST/page", "localhost"},
		{"localhost with query and no path", "http://LOCALHOST?x=1", "localhost"},
		{"::1", "http://[::1]:9/page", "::1"},
		{"128.0.0.1 is not loopback", "http://128.0.0.1/page", ""},
		{"an octet over 255 is not an address", "http://127.999.1.1/page", ""},
		{"an octet with a leading zero is not an address", "http://127.00.0.1/page", ""},
		{"another octet with a leading zero is not an address", "http://127.0.01.1/page", ""},
		{"a fifth part is not an address", "http://127.0.0.1.5/page", ""},
		{"a trailing dot is not a dotted quad", "http://127.0.0.1./page", ""},
		{"a name starting with 127. is not an address", "http://127.0.0.1.example/page", ""},
		{"a remote name", "http://example.com/page", ""},
		{"a remote address", "http://203.0.113.7/page", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			curlArgs := filepath.Join(dir, "curl-args")
			fake := filepath.Join(dir, "curl")
			script := "#!/bin/sh\n" +
				"echo \"$@\" >" + curlArgs + "\n" +
				"exit 0\n"
			scripttest.Write(t, fake, script)
			env, _ := standin(t, "shot", 0)
			env = append(env, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{tc.url, out}, env...)
			if rc != 0 {
				t.Fatalf("shot %s: exit %d: %s", tc.url, rc, text)
			}
			raw, err := os.ReadFile(curlArgs)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			fields := strings.Fields(string(raw))
			for i, field := range fields {
				if rest, ok := strings.CutPrefix(field, "--noproxy="); ok {
					got = rest
				} else if field == "--noproxy" && i+1 < len(fields) {
					got = fields[i+1]
				}
			}
			if got != tc.want {
				t.Errorf("shot %s: curl got --noproxy %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}

// A remote page's check still goes through the proxy: with only a proxy
// set, a page no direct fetch could reach shoots, and the proxy saw the
// check in proxy form.
func TestShotChecksARemotePageThroughTheProxy(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	var mu sync.Mutex
	saw := ""
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		saw = r.RequestURI
		mu.Unlock()
	}))
	t.Cleanup(proxy.Close)
	env, _ := standin(t, "shot", 0)
	env = append(env, "http_proxy="+proxy.URL, "HTTP_PROXY="+proxy.URL)
	remote := "http://proxy-check.invalid/page"
	out := filepath.Join(t.TempDir(), "shot.png")
	rc, text := runShot(shotCtx(t), t, []string{remote, out}, env...)
	if rc != 0 {
		t.Fatalf("a remote page through a proxy: exit %d: %s", rc, text)
	}
	mu.Lock()
	defer mu.Unlock()
	if saw != remote {
		t.Errorf("the proxy saw %q, want the page's absolute URI", saw)
	}
}

// A missing page is refused with its reason, and Chrome never runs.
func TestShotRefusesAMissingPage(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	// A port nothing listens on: listened on and closed.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shut := l.Addr().String()
	l.Close()
	for name, url := range map[string]string{
		"a path the server does not have": s.URL + "/missing",
		"a redirect to a missing path":    s.URL + "/redirect-to-missing",
		"a port nothing listens on":       "http://" + shut + "/page",
	} {
		t.Run(name, func(t *testing.T) {
			env, argsFile := standin(t, "shot", 0)
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{url, out}, env...)
			if rc == 0 {
				t.Fatalf("shot %s: exit 0, want a refusal", url)
			}
			if !strings.Contains(text, url) {
				t.Errorf("shot %s: %q, which does not name the page", url, text)
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for a missing page")
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("a shot of a missing page is at %s", out)
			}
		})
	}
	if _, text := runShot(shotCtx(t), t, []string{s.URL + "/missing", filepath.Join(t.TempDir(), "shot.png")}); !strings.Contains(text, "404") {
		t.Errorf("a missing path is refused with %q, which carries no reason", text)
	}
}

// errorPages is a local server of the answers the script's page check tells
// apart: error pages that send a body (the refusal page of a rate limit, a 429
// asking for a minute's wait, among them), the same statuses sent bare, a
// redirect to each kind (http.Redirect sends a body of its own, which must not
// count as the final answer's), a redirect loop and an ordinary page.
func errorPages(t *testing.T) *httptest.Server {
	t.Helper()
	withBody := func(status int, retryAfter string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte("<html><body><h1>" + http.StatusText(status) + "</h1></body></html>"))
		}
	}
	bare := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }
	}
	redirect := func(to string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/too-many", withBody(http.StatusTooManyRequests, "60"))
	mux.HandleFunc("/unavailable", withBody(http.StatusServiceUnavailable, ""))
	mux.HandleFunc("/not-found", withBody(http.StatusNotFound, ""))
	mux.HandleFunc("/bare-429", bare(http.StatusTooManyRequests))
	mux.HandleFunc("/bare-503", bare(http.StatusServiceUnavailable))
	mux.HandleFunc("/redirect-to-too-many", redirect("/too-many"))
	mux.HandleFunc("/redirect-to-bare", redirect("/bare-429"))
	mux.HandleFunc("/loop", redirect("/loop"))
	mux.HandleFunc("/page", withBody(http.StatusOK, ""))
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// closedAddr is the address of a port nothing listens on: listened on and
// closed.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// shootsOrRefuses runs the script on url with env and checks what it did.
// With no refusal given the page is shot: Chrome was passed the page and the
// file holds its bytes. With one it is refused: the output names the page and
// carries every word of the refusal, Chrome never ran and no file was written.
func shootsOrRefuses(t *testing.T, url string, refusal []string, env ...string) {
	t.Helper()
	chrome, argsFile := standin(t, "shot", 0)
	out := filepath.Join(t.TempDir(), "shot.png")
	rc, text := runShot(shotCtx(t), t, []string{url, out}, append(chrome, env...)...)
	if refusal == nil {
		if rc != 0 {
			t.Fatalf("shot %s with %q: exit %d: %s", url, env, rc, text)
		}
		if got, err := os.ReadFile(out); err != nil || string(got) != "shot" {
			t.Errorf("shot %s with %q wrote %q, %v, want the stand-in's bytes", url, env, got, err)
		}
		if raw, err := os.ReadFile(argsFile); err != nil || !strings.Contains(string(raw), url) {
			t.Errorf("shot %s with %q passed Chrome %q, %v, want the page", url, env, raw, err)
		}
		return
	}
	if rc == 0 {
		t.Fatalf("shot %s with %q: exit 0, want a refusal", url, env)
	}
	for _, want := range append([]string{url}, refusal...) {
		if !strings.Contains(text, want) {
			t.Errorf("shot %s with %q: %q, which lacks %q", url, env, text, want)
		}
	}
	if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
		t.Errorf("shot %s with %q: Chrome ran for a refused page", url, env)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("shot %s with %q: a shot of a refused page is at %s", url, env, out)
	}
}

// A page that answers 4xx or 5xx is shot only when the person shooting says it
// is meant to (SHOT_ANY_STATUS=1), since an error page and a missing route can
// answer alike, and then only if it sends a body: a bare answer has nothing to
// render, and Chrome shoots nothing for it, or its own error page. What curl
// cannot get an answer from (a closed port, a redirect loop) is refused either
// way, and the page's own status decides, not that of a redirect on the way.
func TestShotShootsAnErrorPageOnlyWhenTold(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := errorPages(t)
	shut := closedAddr(t)
	for _, c := range []struct {
		name    string
		url     string
		off, on []string // the words of the refusal with the switch off and on; nil: the page is shot
	}{
		{"a 429 with a body", s.URL + "/too-many", []string{"429"}, nil},
		{"a 503 with a body", s.URL + "/unavailable", []string{"503"}, nil},
		{"a 404 with a body", s.URL + "/not-found", []string{"404"}, nil},
		{"a redirect to a 429 with a body", s.URL + "/redirect-to-too-many", []string{"429"}, nil},
		{"a 429 with no body", s.URL + "/bare-429", []string{"429"}, []string{"empty answer", "429"}},
		{"a 503 with no body", s.URL + "/bare-503", []string{"503"}, []string{"empty answer", "503"}},
		{"a redirect with a body to a 429 with none", s.URL + "/redirect-to-bare", []string{"429"}, []string{"empty answer", "429"}},
		{"a redirect loop", s.URL + "/loop", []string{"redirects"}, []string{"redirects"}},
		{"a port nothing listens on", "http://" + shut + "/page", []string{"Failed to connect"}, []string{"Failed to connect"}},
		{"a page that answers 200", s.URL + "/page", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			shootsOrRefuses(t, c.url, c.off)
			shootsOrRefuses(t, c.url, c.on, "SHOT_ANY_STATUS=1")
		})
	}
	// Off is unset, as above, and just as much empty or 0.
	for _, off := range []string{"SHOT_ANY_STATUS=", "SHOT_ANY_STATUS=0"} {
		t.Run(off, func(t *testing.T) {
			shootsOrRefuses(t, s.URL+"/too-many", []string{"429"}, off)
		})
	}
}

// The final answer's body is kept only where SHOT_ANY_STATUS=1 asks the empty-
// answer check of it: without the switch the fetch discards the body, as it
// always did, so a page that never stops sending cannot fill the disk in the
// minute curl is given. A stand-in Chrome keeps a link to each file of the
// throwaway profile it is run with, the one place the body could be, for the
// test to look at once the script has removed the profile as it exits; the
// page's headers, which the script does keep there, show the files are the
// profile's. Their modes are read with os.Stat and not from an ls -l listing,
// whose mode field ends in a character of its own for a file that carries an
// extended attribute ("@", which macOS puts on the files some processes make)
// or an ACL ("+").
func TestShotKeepsNoBodyUnlessTold(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := errorPages(t)
	dir := t.TempDir()
	// A link is the very file the script made, with the mode it gave it. It needs
	// the profile's filesystem, and this directory is under the machine's temp dir
	// as the script's TMPDIR (suiteTmp) is. Each run replaces the last one's, as
	// the listing was; a link that cannot be made fails the stand-in, so that the
	// shot reports why.
	kept := filepath.Join(dir, "kept")
	bin := filepath.Join(dir, "chrome")
	scripttest.Write(t, bin, "#!/bin/sh\n"+
		"for a in \"$@\"; do case \"$a\" in\n"+
		"  --user-data-dir=*) prof=${a#--user-data-dir=};;\n"+
		"  --screenshot=*) out=${a#--screenshot=};;\n"+
		"esac; done\n"+
		"kept=\""+kept+"\"\n"+
		"rm -rf \"$kept\" && mkdir \"$kept\" && ln \"${prof:?}\"/* \"$kept\" || exit 1\n"+
		"printf shot >\"$out\"\n")
	const want os.FileMode = 0o600
	profileModes := func() map[string]os.FileMode {
		t.Helper()
		modes := make(map[string]os.FileMode)
		for _, name := range []string{"headers", "body"} {
			info, err := os.Stat(filepath.Join(kept, name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			modes[name] = info.Mode().Perm()
		}
		return modes
	}
	out := filepath.Join(t.TempDir(), "shot.png")
	if rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, "SHOT_CHROME="+bin); rc != 0 {
		t.Fatalf("shot: exit %d: %s", rc, text)
	}
	modes := profileModes()
	if _, ok := modes["headers"]; !ok {
		t.Fatalf("the profile holds %v, want the page's headers", modes)
	}
	if _, ok := modes["body"]; ok {
		t.Errorf("the profile holds %v: the body of a page was kept without SHOT_ANY_STATUS=1", modes)
	}
	if modes["headers"] != want {
		t.Errorf("the profile's headers have mode %v, want %v", modes["headers"], want)
	}

	out = filepath.Join(t.TempDir(), "error-shot.png")
	if rc, text := runShot(shotCtx(t), t, []string{s.URL + "/too-many", out}, "SHOT_CHROME="+bin, "SHOT_ANY_STATUS=1"); rc != 0 {
		t.Fatalf("shot the error page: exit %d: %s", rc, text)
	}
	modes = profileModes()
	for _, name := range []string{"headers", "body"} {
		mode, ok := modes[name]
		switch {
		case !ok:
			t.Errorf("the profile holds %v, want its %s", modes, name)
		case mode != want:
			t.Errorf("the profile's %s have mode %v, want %v", name, mode, want)
		}
	}
}

// An unwritable file is refused with its reason, and Chrome never runs.
func TestShotRefusesAnUnwritableFile(t *testing.T) {
	s := page(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	nowrite := filepath.Join(dir, "nowrite")
	if err := os.Mkdir(nowrite, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(nowrite, 0o755) })
	readonly := filepath.Join(dir, "readonly.png")
	if err := os.WriteFile(readonly, []byte("old shot"), 0o444); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"a directory that does not exist": filepath.Join(dir, "gone", "shot.png"),
		"a directory":                     sub,
		"a directory not writable":        filepath.Join(nowrite, "shot.png"),
		"an existing file not writable":   readonly,
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "not writable") && os.Geteuid() == 0 {
				t.Skip("root writes anywhere")
			}
			env, argsFile := standin(t, "shot", 0)
			rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, env...)
			if rc == 0 {
				t.Fatalf("shot to %s: exit 0, want a refusal", out)
			}
			if !strings.Contains(text, out) {
				t.Errorf("shot to %s: %q, which does not name the file", out, text)
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for an unwritable file")
			}
		})
	}
}

// A nonzero Chrome exit is a failed shot even if it left a non-empty file, and
// the script says so once Chrome has ended: it stops its watchdog and does not
// wait it out. The watchdog is a copy of the script's shell, and a TERM to it
// that comes before it has reset the traps it copied is dropped. Only a Chrome
// that ends before the copy has run meets that, an instant stand-in, and the
// busier the machine the likelier it is: the script then waited SHOT_TIMEOUT
// and its grace (65 s) after a Chrome that had exited 7, and called it one that
// did not finish (yardr-h9pb). The second row is that loss without the timing:
// whatever starts the script ignores TERM, so TERM stops neither the watchdog
// nor its timer, and the script has to stop both with other signals.
func TestShotReportsChromeFailure(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	for _, tc := range []struct {
		name string
		run  func(ctx context.Context, args []string, env ...string) (int, string, error)
	}{
		{"started as it is", runShotCmd},
		{"started with TERM ignored", runShotTermIgnored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := standin(t, "partial shot", 7)
			out := filepath.Join(t.TempDir(), "shot.png")
			if err := os.WriteFile(out, []byte("stale shot"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{s.URL + "/page", out}
			rc, text, err := tc.run(shotCtx(t), args, env...)
			if err != nil {
				t.Fatalf("shot %v: %v", args, err)
			}
			if rc != 7 || !strings.Contains(text, "Chrome failed with exit 7") {
				t.Errorf("failed Chrome shot: exit %d, %q, want exit 7 and its reason", rc, text)
			}
		})
	}
}

// A successful Chrome exit that writes nothing is still a failed shot, even
// when the destination held an older screenshot.
func TestShotRefusesAnEmptyShot(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	env, _ := standin(t, "", 0)
	out := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(out, []byte("stale shot"), 0o644); err != nil {
		t.Fatal(err)
	}
	rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, env...)
	if rc == 0 || !strings.Contains(text, "Chrome shot nothing") {
		t.Errorf("empty Chrome shot: exit %d, %q, want an empty-shot refusal", rc, text)
	}
	if got, err := os.ReadFile(out); err != nil || len(got) != 0 {
		t.Errorf("old screenshot remains after an empty shot: %q, %v", got, err)
	}
}

// SHOT_CHROME names the binary; one that is not there is refused with its
// reason.
func TestShotRefusesAnUnusableChrome(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	out := filepath.Join(t.TempDir(), "shot.png")
	rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, "SHOT_CHROME="+filepath.Join(t.TempDir(), "gone"))
	if rc == 0 || !strings.Contains(text, "SHOT_CHROME=") || !strings.Contains(text, "is not executable") {
		t.Errorf("an unusable SHOT_CHROME: exit %d, %q", rc, text)
	}
}

// pngSize reads the dimensions of a PNG from its header.
func pngSize(t *testing.T, path string) (uint32, uint32) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 24 || !bytes.Equal(raw[:8], []byte("\x89PNG\r\n\x1a\n")) || string(raw[12:16]) != "IHDR" {
		t.Fatalf("%s is %d bytes, not a PNG", path, len(raw))
	}
	return binary.BigEndian.Uint32(raw[16:20]), binary.BigEndian.Uint32(raw[20:24])
}

// displayLinkFailure is the line headless Chrome on macOS prints, over and
// over, when it cannot make a display link for the host's display
// ("CVDisplayLinkCreateWithCGDisplay failed. CVReturn: -6670"), and then
// does not finish, so the script's deadline ends the shot (yardr-zkfj). That
// is the host's to give, not the script's: a shot that times out beside it
// is skipped however quiet the machine.
const displayLinkFailure = "CVDisplayLinkCreateWithCGDisplay failed"

// verdict is what TestShotWritesAWindowSizedPNG makes of one run of the script.
type verdict int

const (
	shotMade    verdict = iota // the script exited 0: the PNG is there to check
	shotSkipped                // the host or the load, not the shot, is why it is not
	shotFailed                 // the script is at fault
)

// hostFailureMarkers are lines that mean this host's Chrome will not finish
// a shot the script can use. The display link is the macOS hang that never
// ends (yardr-zkfj). "bytes written to file" is Chrome's own line that the
// screenshot is done: past the loaded deadline the process has finished the
// shot and will not exit. A bus warning is not a marker. Chrome prints
// "Failed to connect to the bus" and still finishes, so a timeout beside
// that line can be a real hang and must fail.
var hostFailureMarkers = []string{displayLinkFailure, "bytes written to file"}

// hostFailureTail is how many bytes before a write still count: one less than
// the longest marker, so a marker cut between two writes is still seen. The
// rest of the log is left alone.
var hostFailureTail = func() int {
	n := 1
	for _, m := range hostFailureMarkers {
		if len(m) > n {
			n = len(m)
		}
	}
	return n - 1
}()

// hostFailureWritten reports whether a host-failure marker is in the bytes
// just written, or split onto them from the write before. wrote is how many
// of buf's trailing bytes are new.
func hostFailureWritten(buf []byte, wrote int) bool {
	if wrote > len(buf) {
		wrote = len(buf)
	}
	start := len(buf) - wrote
	if start > hostFailureTail {
		start -= hostFailureTail
	} else {
		start = 0
	}
	window := buf[start:]
	for _, m := range hostFailureMarkers {
		if bytes.Contains(window, []byte(m)) {
			return true
		}
	}
	return false
}

// chromeHostFailure is the first line of text that holds a host-failure
// marker (hostFailureMarkers), trimmed, or "".
func chromeHostFailure(text string) string {
	for _, sub := range hostFailureMarkers {
		if line := lineWith(text, sub); line != "" {
			return line
		}
	}
	return ""
}

// windowVerdict judges a run of the script that exited rc and printed text,
// on a machine that is loaded or not, and says why unless the shot was made.
// A Chrome that missed its deadline is skipped when it printed a host failure
// (chromeHostFailure), or when the machine is loaded; one that misses it
// silently on a quiet machine is a real hang, and fails. A Chrome that failed
// any other way fails the shot, loaded or not, including one that printed a
// host failure and then exited: that is the script's own refusal, not a hang.
func windowVerdict(rc int, text string, loaded bool) (verdict, string) {
	switch {
	case rc != 0 && strings.Contains(text, "no headless Chrome"):
		return shotSkipped, "no headless Chrome: " + strings.TrimSpace(text)
	case strings.Contains(text, "chrome did not finish within"):
		if line := chromeHostFailure(text); line != "" {
			why := "chrome wrote the shot and did not exit: "
			if strings.Contains(line, displayLinkFailure) {
				why = "chrome cannot make a display link on this host, and did not finish: "
			}
			return shotSkipped, why + line + "; " + lineWith(text, "chrome did not finish within")
		}
		if loaded {
			return shotSkipped, "chrome missed its deadline under load: " + strings.TrimSpace(text)
		}
	case rc == 0:
		return shotMade, ""
	}
	return shotFailed, fmt.Sprintf("shot: exit %d: %s", rc, text)
}

// lineWith is the first line of text that holds sub, trimmed, or "".
func lineWith(text, sub string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, sub) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// widthPage is one local page at /page whose background tells the width it
// was laid out at: pink past 420 px, green at or under it. A shot laid out
// 390 wide shows green; the left slice of a 500-wide layout shows pink, the
// rule never having fired.
func widthPage(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><head><style>body{background:#ffc0cb}@media(max-width:420px){body{background:#008000}}</style></head><body></body></html>"))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// shotPixel decodes path as a PNG and returns the 8-bit RGB of its centre
// pixel, which on widthPage's empty page is the page's own background.
func shotPixel(t *testing.T, path string) (uint8, uint8, uint8) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s is not a PNG: %v", path, err)
	}
	b := img.Bounds()
	r, g, bl, _ := img.At((b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2).RGBA()
	return uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)
}

// closeTo reports whether each channel of got is within 8 of want: flat CSS
// fills render exact, and the slack is for rounding alone. Pink and green
// differ by 64 or more in every channel, so no slack bridges them.
func closeTo(r, g, b, wantR, wantG, wantB uint8) bool {
	diff := func(a, c uint8) uint8 {
		if a > c {
			return a - c
		}
		return c - a
	}
	return diff(r, wantR) <= 8 && diff(g, wantG) <= 8 && diff(b, wantB) <= 8
}

// A script that exited on its own keeps that status when the context is
// already cancelled: the deadline can fire while its output is still
// draining, and that must not become a timeout. The stand-in that is still
// running is the other half, the process the deadline stops. Its wait is
// the stop itself, so a slow schedule only lengthens it.
func TestShotKeepsAnExitThatBeatTheHostDeadline(t *testing.T) {
	t.Run("exited 7", func(t *testing.T) {
		exit7 := exec.Command("sh", "-c", "exit 7").Run()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		out := []byte("4718 bytes written to file shot.png\n")
		rc, text, err := shotResult(ctx, time.Now(), out, exit7)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "did not finish") || rc != 7 {
			t.Fatalf("exit %d, output %q, want exit 7 without a timeout", rc, text)
		}
		if v, why := windowVerdict(rc, text, false); v != shotFailed {
			t.Fatalf("verdict %d (%s), want a failure", v, why)
		}
	})
	t.Run("output held after exit 0", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rc, text, err := shotResult(ctx, time.Now(), []byte("4718 bytes written to file shot.png\n"), exec.ErrWaitDelay)
		if err != nil || rc != 0 || strings.Contains(text, "did not finish") {
			t.Fatalf("exit %d, err %v, output %q, want a success", rc, err, text)
		}
	})
	t.Run("still running", func(t *testing.T) {
		if _, err := exec.LookPath("curl"); err != nil {
			t.Skip("no curl: it checks the page before the shot")
		}
		prev := hostGiveUp
		hostGiveUp = 200 * time.Millisecond
		t.Cleanup(func() { hostGiveUp = prev })
		s := page(t)
		dir := t.TempDir()
		bin := filepath.Join(dir, "chrome")
		scripttest.Write(t, bin, "#!/bin/sh\necho '4718 bytes written to file shot.png'\nexec sleep 30\n")
		rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", filepath.Join(t.TempDir(), "shot.png")}, "SHOT_CHROME="+bin)
		if v, why := windowVerdict(rc, text, false); v != shotSkipped || !strings.Contains(text, "did not finish") {
			t.Fatalf("a Chrome still running: verdict %d (%s), exit %d, output %q, want a timeout skip", v, why, rc, text)
		}
	})
}

// The shot itself, with real Chrome against the local page: a window-sized
// PNG, 1280x800 and, where SHOT_WIDTH says so, a phone's 390x800, each
// showing the page laid out at that width and not a crop of a wider one.
// The pixel size alone cannot tell those apart, so each case also reads the
// page's own width in its background, alongside the size. A window that
// narrow is Chrome's to give and not only the script's to ask for, so the
// stand-in's check of the flag is not enough. A machine with no Chrome skips
// it; the stand-in test above proves the flags there. So does a Chrome that
// cannot make a display link, or writes the shot and then does not exit
// (runStarted stops that at the loaded deadline). A bus warning is neither:
// Chrome prints it and still finishes, so a quiet timeout beside it fails.
// Under load the deadline is short and a Chrome that misses it skips too,
// with the reason
// (windowVerdict): a slow machine or a host whose Chrome cannot finish is
// not a failure of the shot code, and the skip must not cost the full
// minute. A skip ends the test, so the second shot is taken only where the
// first was made, and a skip costs one deadline.
func TestShotWritesAWindowSizedPNG(t *testing.T) {
	// Chrome can exit after writing the shot while one of its helpers still
	// holds stdout or stderr. This stand-in makes that process relationship
	// certain and checks that the harness still reports the script's success.
	t.Run("helper_holds_output", func(t *testing.T) {
		if _, err := exec.LookPath("curl"); err != nil {
			t.Skip("no curl: it checks the page before the shot")
		}
		s := page(t)
		dir := t.TempDir()
		pids := filepath.Join(dir, "pids")
		bin := filepath.Join(dir, "chrome")
		scripttest.Write(t, bin, "#!/bin/sh\n"+
			"echo 'chrome has written the shot'\n"+
			"for a in \"$@\"; do case \"$a\" in --screenshot=*) out=${a#--screenshot=};; esac; done\n"+
			"printf shot >\"$out\"\n"+
			"sleep 30 &\n"+
			"echo $! >"+pids+"\n")
		// The script does not stop the helper, so the test does, and whatever
		// the run does: the cleanup is registered before it.
		t.Cleanup(func() { reap(pids) })
		out := filepath.Join(t.TempDir(), "shot.png")
		rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, "SHOT_CHROME="+bin)
		if rc != 0 || !strings.Contains(text, "chrome has written the shot") {
			t.Errorf("a shot with a helper holding its output: exit %d, %q, want exit 0 with what Chrome printed", rc, text)
		}
		if got, err := os.ReadFile(out); err != nil || string(got) != "shot" {
			t.Errorf("shot wrote %q, %v, want the stand-in's bytes", got, err)
		}
		raw, err := os.ReadFile(pids)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || pid <= 0 {
			t.Fatalf("the stand-in recorded %q, not a PID", raw)
		}
		if err := syscall.Kill(pid, 0); err != nil {
			t.Errorf("the helper (pid %d) was gone when the run returned: %v, so it held no pipe open", pid, err)
		}
	})

	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := widthPage(t)
	timeout := windowTimeout()
	for _, c := range []struct {
		env     []string
		w, h    uint32
		r, g, b uint8 // the background the page shows laid out w wide
	}{
		{nil, 1280, 800, 0xff, 0xc0, 0xcb},
		{[]string{"SHOT_WIDTH=390"}, 390, 800, 0x00, 0x80, 0x00},
	} {
		out := filepath.Join(t.TempDir(), "shot.png")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		rc, text := runShot(ctx, t, []string{s.URL + "/page", out},
			append([]string{"SHOT_TIMEOUT=" + strconv.Itoa(int(timeout/time.Second))}, c.env...)...)
		cancel()
		// The load is read after the shot: a minute's wait is long enough for
		// the machine to have been quiet at its start and busy by its end.
		switch v, why := windowVerdict(rc, text, underLoad()); v {
		case shotSkipped:
			t.Skip(why)
		case shotFailed:
			t.Fatal(why)
		}
		if w, h := pngSize(t, out); w != c.w || h != c.h {
			t.Errorf("the shot with %q is %dx%d, want %dx%d", c.env, w, h, c.w, c.h)
		}
		if r, g, b := shotPixel(t, out); !closeTo(r, g, b, c.r, c.g, c.b) {
			t.Errorf("the shot with %q shows #%02x%02x%02x, want the #%02x%02x%02x of a page laid out %d wide", c.env, r, g, b, c.r, c.g, c.b, c.w)
		}
	}
}

// A host-failure line is looked for in the bytes just written, plus the tail
// of the write before, so a line cut between two writes is still seen and a
// line already passed is not copied again on every later write.
func TestHostFailureWrittenSeesAMarkerSplitAcrossWrites(t *testing.T) {
	marker := "bytes written to file"
	cut := 10
	buf := []byte("log " + marker[:cut])
	if hostFailureWritten(buf, cut) {
		t.Fatal("a prefix of the written-shot line counted as the line")
	}
	buf = append(buf, marker[cut:]...)
	if !hostFailureWritten(buf, len(marker)-cut) {
		t.Fatal("the written-shot line was split across writes and missed")
	}
	bus := []byte("Failed to connect to the bus: Failed to connect to socket /run/dbus/system_bus_socket: No such file or directory\n")
	if hostFailureWritten(bus, len(bus)) {
		t.Fatal("a bus warning counted as a host failure")
	}
	// Far enough back that the overlap no longer reaches it.
	buf = append(buf, bytes.Repeat([]byte("x"), hostFailureTail+1)...)
	buf = append(buf, 'y')
	if hostFailureWritten(buf, 1) {
		t.Fatal("a later write rescanned the bus line from earlier in the log")
	}
	buf = append(buf, displayLinkFailure...)
	if !hostFailureWritten(buf, len(displayLinkFailure)) {
		t.Fatal("the display-link line in the new bytes was missed")
	}
}

// The verdict on a run that timed out (yardr-zkfj): a Chrome that printed
// the display link failure is skipped, quiet or loaded; one that printed
// nothing of the kind is skipped only on a loaded machine, and fails on a
// quiet one, since a real hang must; and what did not time out is judged as
// before, a Chrome that failed or a shot that was made whatever the load.
func TestWindowVerdict(t *testing.T) {
	const timedOut = "shot: chrome did not finish within 60s\n"
	display := "[1234:5678:1021/090000.000000:ERROR:display_link_mac.cc(1)] " + displayLinkFailure + ". CVReturn: -6670\n"
	for _, c := range []struct {
		name   string
		rc     int
		text   string
		loaded bool
		want   verdict
		why    string // a word the reason must carry
	}{
		{"shot made", 0, "", false, shotMade, ""},
		{"shot made under load", 0, "", true, shotMade, ""},
		{"no Chrome", 1, "shot: no headless Chrome found (looked for chromium)\n", false, shotSkipped, "no headless Chrome"},
		{"display link failure, quiet", 1, display + display + timedOut, false, shotSkipped, "display link"},
		{"display link failure, loaded", 1, display + timedOut, true, shotSkipped, "display link"},
		{"silent hang, quiet", 1, timedOut, false, shotFailed, "did not finish"},
		{"hang with other output, quiet", 1, "chrome is warming up\n" + timedOut, false, shotFailed, "warming up"},
		{"silent hang, loaded", 1, timedOut, true, shotSkipped, "under load"},
		{"Chrome failed, loaded", 7, "shot: http://127.0.0.1/page: Chrome failed with exit 7\n", true, shotFailed, "exit 7"},
		{"display link failure without a timeout", 7, display + "shot: http://127.0.0.1/page: Chrome failed with exit 7\n", false, shotFailed, "exit 7"},
		{"bus warning and a timeout, quiet", 1, "Failed to connect to the bus: Failed to connect to socket /run/dbus/system_bus_socket: No such file or directory\n" + timedOut, false, shotFailed, "did not finish"},
		{"bus warning and a timeout, loaded", 1, "Failed to connect to the bus: Connection refused\n" + timedOut, true, shotSkipped, "under load"},
		{"bus warning without a timeout", 7, "Failed to connect to the bus: Connection refused\nshot: http://127.0.0.1/page: Chrome failed with exit 7\n", false, shotFailed, "exit 7"},
		{"shot written and then a timeout, quiet", 1, "4718 bytes written to file /tmp/shot.png\n" + timedOut, false, shotSkipped, "wrote the shot"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, why := windowVerdict(c.rc, c.text, c.loaded)
			if v != c.want || !strings.Contains(why, c.why) {
				t.Errorf("windowVerdict(%d, %q, loaded=%v) = %d, %q, want %d with %q in the reason", c.rc, c.text, c.loaded, v, why, c.want, c.why)
			}
		})
	}
}

// The verdict on the script's own output, from a stand-in Chrome that hangs
// (yardr-zkfj): one that prints the display link failure first is skipped on
// a quiet machine, and one that prints nothing of the kind still fails
// there. The script's deadline is a second, started once the stand-in is
// ready as in TestShotKillsAChromeThatDoesNotFinish, so the failure line is
// printed before it is.
func TestWindowVerdictOfAHungChrome(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	for _, c := range []struct {
		name, line string
		want       verdict
	}{
		{"prints the display link failure", displayLinkFailure + ". CVReturn: -6670", shotSkipped},
		{"prints nothing", "", shotFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, pids := sleeper(t, c.line, false)
			env = append(env, readySleep(t, pids)...)
			env = append(env, "SHOT_TIMEOUT=1")
			rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", filepath.Join(t.TempDir(), "shot.png")}, env...)
			// Quiet is given, not read: the machine this runs on may be busy.
			if v, why := windowVerdict(rc, text, false); v != c.want {
				t.Errorf("a Chrome that hangs and %s: verdict %d (%s), want %d; exit %d, output %q", c.name, v, why, c.want, rc, text)
			}
			dead(t, pids)
		})
	}
}

// Under load a Chrome that never answers must fail fast: the window-sized
// test skips a stalled Chrome there, so its deadline is short, and the
// package stays inside the 60 s budget (docs/testing.md R1). A sleeper
// stands in for the stalled Chrome; the bound is three times the loaded
// deadline, sized to the machine, waited on, not slept for.
func TestShotWindowTimeoutIsShortUnderLoad(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	t.Setenv("YARDR_LANDING", "1")
	if !underLoad() {
		t.Fatal("YARDR_LANDING=1 must read as under load")
	}
	s := page(t)
	env, pids := sleeper(t, "chrome is warming up", false)
	timeout := windowTimeout()
	env = append(env, "SHOT_TIMEOUT="+strconv.Itoa(int(timeout/time.Second)))
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	start := time.Now()
	rc, text := runShot(ctx, t, []string{s.URL + "/page", filepath.Join(t.TempDir(), "shot.png")}, env...)
	if rc == 0 || !strings.Contains(text, "chrome did not finish within") {
		t.Fatalf("a Chrome past the loaded deadline: exit %d, %q, want a refusal naming the deadline", rc, text)
	}
	if dt, within := time.Since(start), testload.Scale(3*shotLoadTimeout); dt > within {
		t.Errorf("the refusal took %s, want the loaded deadline of %s (within %s)", dt.Round(time.Millisecond), timeout, within)
	}
	dead(t, pids)
}

// sleeper is a SHOT_CHROME that prints line and never finishes: it sleeps
// past every deadline the test gives it. It records the PIDs the test must
// find dead afterwards in pids: its own, and with child its sleeper's, so a
// group kill is told from one that took Chrome's own process alone.
func sleeper(t *testing.T, line string, child bool) (env []string, pids string) {
	t.Helper()
	dir := t.TempDir()
	pids = filepath.Join(dir, "pids")
	bin := filepath.Join(dir, "chrome")
	script := "#!/bin/sh\necho '" + line + "'\necho $$ >" + pids + "\n"
	if child {
		script += "sleep 30 & echo $! >>" + pids + "\nwait\n"
	} else {
		script += "exec sleep 30\n"
	}
	scripttest.Write(t, bin, script)
	return []string{"SHOT_CHROME=" + bin}, pids
}

// dead fails the test unless every PID in pids is gone: the kill the
// timeout promises, waited on, not slept for. A killed process nobody has
// waited for counts as gone (testload.Running): where PID 1 does not reap, what
// the script killed and orphaned stays a zombie that kill -0 answers for.
func dead(t *testing.T, pids string) {
	deadWithin(t, pids, 10*time.Second)
}

// deadWithin is dead with its own fuse, written for an idle box like the
// others and sized to the machine.
func deadWithin(t *testing.T, pids string, within time.Duration) {
	t.Helper()
	raw, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	within = testload.Scale(within)
	giveUp := time.Now().Add(within)
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 0 {
			t.Fatalf("the stand-in recorded %q, not a PID", field)
		}
		for testload.Running(pid) {
			if time.Now().After(giveUp) {
				t.Fatalf("process %d is still alive after %s", pid, within)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// reap kills every PID in pids, for a test whose stand-in leaves a process
// running on purpose: the script under test does not stop it, so the test must.
// A PID already gone, or a file never written, is nothing to reap.
func reap(pids string) {
	raw, err := os.ReadFile(pids)
	if err != nil {
		return
	}
	for _, field := range strings.Fields(string(raw)) {
		if pid, err := strconv.Atoi(field); err == nil && pid > 0 {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// readyFuse is how long a test waits for a stand-in Chrome to be ready, for
// an idle box: ready sizes it to the machine, and so does the sleep
// readySleep holds for the same stand-in (readyLooks).
const readyFuse = 30 * time.Second

// ready waits for the stand-in to be ready: the pids file it writes on
// start, up to within, sized to the machine. Under load the stand-in can take
// seconds to be scheduled; the deadline the test then takes must not start
// before this returns. It returns when the file appeared, so the kill after
// it is told from one that took the whole bound.
func ready(t *testing.T, pids string, within time.Duration) time.Time {
	t.Helper()
	within = testload.Scale(within)
	giveUp := time.Now().Add(within)
	for {
		if _, err := os.Stat(pids); err == nil {
			return time.Now()
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", pids, err)
		}
		if time.Now().After(giveUp) {
			t.Fatalf("%s did not appear within %s", pids, within)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readyLooks is how many looks of a tenth of a second readySleep's sleep takes
// for the stand-in: the fuse ready waits for it, sized to the machine, so that
// the sleep does not give up, and the watchdog's clock start, before ready has.
func readyLooks() int {
	return int(testload.Scale(readyFuse) / (100 * time.Millisecond))
}

// readySleep is a sleep for the timeout test: the script's watchdog must
// not start its SHOT_TIMEOUT clock before the stand-in Chrome is ready, so
// this sleep waits for readyFile (the pids file the stand-in writes on
// start), with a generous bound (readyLooks), and then sleeps as asked. Past
// the bound it sleeps anyway, and the test fails on its assertions instead of
// hanging.
func readySleep(t *testing.T, readyFile string) []string {
	t.Helper()
	realSleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep: the shot watchdog uses it")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"i=0\n" +
		"while [ ! -e \"$SHOT_SLEEP_READY\" ] && [ \"$i\" -lt " + strconv.Itoa(readyLooks()) + " ]; do \"$SHOT_REAL_SLEEP\" 0.1; i=$((i+1)); done\n" +
		"exec \"$SHOT_REAL_SLEEP\" \"$@\"\n"
	scripttest.Write(t, filepath.Join(dir, "sleep"), script)
	return []string{
		"SHOT_REAL_SLEEP=" + realSleep,
		"SHOT_SLEEP_READY=" + readyFile,
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
}

// A Chrome that finishes promptly must not leave the watchdog's sleep
// running for the whole timeout.
func TestShotStopsItsWatchdogAfterChromeExits(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	realSleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep: the shot watchdog uses it")
	}
	s := page(t)
	env, argsFile := standin(t, "png", 0)
	realChrome := strings.TrimPrefix(env[0], "SHOT_CHROME=")
	dir := t.TempDir()
	chrome := filepath.Join(dir, "chrome")
	// Wait for the watchdog's sleep to record its PID before Chrome exits:
	// a fixed sleep can lose the race under load and let USR1 stop the
	// watchdog before sleep ever writes sleep-pids.
	script := "#!/bin/sh\n" +
		"i=0\n" +
		"while [ ! -s \"$SHOT_SLEEP_PIDS\" ] && [ \"$i\" -lt " + strconv.Itoa(readyLooks()) + " ]; do \"$SHOT_REAL_SLEEP\" 0.1; i=$((i+1)); done\n" +
		"exec \"$SHOT_REAL_CHROME\" \"$@\"\n"
	scripttest.Write(t, chrome, script)
	traceDir := t.TempDir()
	sleepPIDs := filepath.Join(t.TempDir(), "sleep-pids")
	t.Cleanup(func() { reap(sleepPIDs) })
	sleepScript := "#!/bin/sh\n" +
		"echo $$ >\"$SHOT_SLEEP_PIDS.tmp\"\n" +
		"mv \"$SHOT_SLEEP_PIDS.tmp\" \"$SHOT_SLEEP_PIDS\"\n" +
		"exec \"$SHOT_REAL_SLEEP\" \"$@\"\n"
	scripttest.Write(t, filepath.Join(traceDir, "sleep"), sleepScript)
	env = append(env,
		"SHOT_CHROME="+chrome,
		"SHOT_REAL_CHROME="+realChrome,
		"SHOT_REAL_SLEEP="+realSleep,
		"SHOT_SLEEP_PIDS="+sleepPIDs,
		"SHOT_TIMEOUT=60",
		"PATH="+traceDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", filepath.Join(t.TempDir(), "shot.png")}, env...)
	if rc != 0 {
		t.Fatalf("shot: exit %d: %s", rc, text)
	}
	if _, err := os.Stat(argsFile); err != nil {
		t.Fatal(err)
	}
	deadWithin(t, sleepPIDs, time.Second)
}

// A Chrome that sleeps past its deadline is killed, and the shot fails with
// what it printed so far and the reason, within about a second: the script's
// own bound and runShot's context each do it, so a hung Chrome hangs neither
// a builder nor the suite. Neither one-second clock starts before the
// stand-in is ready: under load it can take seconds to be scheduled, and a
// deadline that fires first kills a Chrome that never ran, leaving the test
// a missing pids file instead of the refusal.
func TestShotKillsAChromeThatDoesNotFinish(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	t.Run("a killed child nobody waited for", func(t *testing.T) {
		sleep := exec.Command("sleep", "300")
		if err := sleep.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = sleep.Process.Kill()
			_ = sleep.Wait()
		})
		pids := filepath.Join(t.TempDir(), "pids")
		if err := os.WriteFile(pids, []byte(strconv.Itoa(sleep.Process.Pid)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// The test does not wait for the killed child until cleanup, so it is
		// a zombie for dead to count as gone even where init reaps orphans.
		if err := sleep.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		dead(t, pids)
	})
	t.Run("the script's SHOT_TIMEOUT", func(t *testing.T) {
		env, pids := sleeper(t, "chrome is warming up", false)
		// The watchdog's clock waits for the stand-in: sleep holds it
		// until the pids file appears.
		env = append(env, readySleep(t, pids)...)
		env = append(env, "SHOT_TIMEOUT=1")
		out := filepath.Join(t.TempDir(), "shot.png")
		rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, env...)
		if rc == 0 || !strings.Contains(text, "chrome did not finish within 1s") {
			t.Errorf("a Chrome past SHOT_TIMEOUT: exit %d, %q, want a refusal naming the deadline", rc, text)
		}
		if !strings.Contains(text, "chrome is warming up") {
			t.Errorf("the refusal is %q, without what Chrome printed", text)
		}
		dead(t, pids)
	})
	t.Run("runShot's context deadline", func(t *testing.T) {
		env, pids := sleeper(t, "chrome is warming up", true)
		out := filepath.Join(t.TempDir(), "shot.png")
		// The deadline starts when the test says so: the run starts with
		// no deadline but a backstop, the test waits for the stand-in's
		// pids file, and only then takes the second.
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		backstop := time.AfterFunc(shotFuse(), cancel)
		t.Cleanup(func() { backstop.Stop() })
		type outcome struct {
			rc   int
			text string
			err  error
		}
		done := make(chan outcome, 1)
		go func() {
			rc, text, err := runShotCmd(ctx, []string{s.URL + "/page", out}, env...)
			done <- outcome{rc, text, err}
		}()
		readyAt := ready(t, pids, readyFuse)
		kill := time.AfterFunc(time.Second, cancel)
		defer kill.Stop()
		res := <-done
		if res.err != nil {
			t.Fatalf("shot: %v", res.err)
		}
		if res.rc == 0 || !strings.Contains(res.text, "chrome did not finish within") {
			t.Errorf("a Chrome past the deadline: exit %d, %q, want a refusal naming the deadline", res.rc, res.text)
		}
		if !strings.Contains(res.text, "chrome is warming up") {
			t.Errorf("the refusal is %q, without what Chrome printed", res.text)
		}
		if dt, within := time.Since(readyAt), testload.Scale(10*time.Second); dt > within {
			t.Errorf("the kill took %s after the stand-in was ready, want the test's one-second deadline (within %s)", dt.Round(time.Millisecond), within)
		}
		dead(t, pids)
	})
}

// A script stopped by SIGTERM stops its Chrome with it: the script exits
// 143 with the stopped line, the Chrome is dead even when it ignores TERM
// (so the trap's grace path KILLs it), and the throwaway profile is gone.
// The signal goes to the script's pid alone: a group kill would take the
// stand-in and prove nothing. TERM stands for the three trap lines, which
// are identical but for the signal and the exit code.
func TestShotStopsChromeWhenTheScriptIsStopped(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	argsFile := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "chrome")
	script := "#!/bin/sh\n" +
		"trap '' TERM\n" +
		"echo \"$@\" >" + argsFile + "\n" +
		"echo $$ >" + pids + "\n" +
		"exec sleep 30\n"
	scripttest.Write(t, bin, script)
	out := filepath.Join(t.TempDir(), "shot.png")
	combined, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./shot", s.URL+"/page", out)
	cmd.Env = scriptEnv("SHOT_CHROME=" + bin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A file, not a buffer: a buffer's pipe stays open in an orphaned
	// stand-in, and Wait waits out its sleep instead of returning at the
	// script's exit, so dead below would pass without any kill.
	cmd.Stdout = combined
	cmd.Stderr = combined
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { syscall.Kill(-pgid, syscall.SIGKILL) })
	backstop := time.AfterFunc(shotFuse(), func() { syscall.Kill(-pgid, syscall.SIGKILL) })
	defer backstop.Stop()
	ready(t, pids, readyFuse)
	if err := syscall.Kill(pgid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	rc := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("shot: %v", err)
		}
		rc = exit.ExitCode()
	}
	rawOut, err := os.ReadFile(combined.Name())
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawOut)
	if rc != 143 || !strings.Contains(text, "shot: stopped by SIGTERM; Chrome stopped") {
		t.Errorf("a stopped script: exit %d, %q, want exit 143 with the stopped line", rc, text)
	}
	dead(t, pids)
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	prof := ""
	for _, field := range strings.Fields(string(raw)) {
		if rest, ok := strings.CutPrefix(field, "--user-data-dir="); ok {
			prof = rest
		}
	}
	if prof == "" {
		t.Fatalf("Chrome was passed %q, with no --user-data-dir", string(raw))
	}
	if _, err := os.Stat(prof); !os.IsNotExist(err) {
		t.Errorf("the throwaway profile %s is still there: %v", prof, err)
	}
}

// A Chrome that never finishes must fail at its deadline on every run, not
// just usually: the watchdog once lost its TERM to a timer that had forked
// but not exec'd, waited out its 5 s grace sleep, and returned SHOT_TIMEOUT
// + 5 s about one run in ten (yardr-pt36). Each run is timed from the
// stand-in's ready marker, so process startup under load does not consume
// the watchdog's allowance. The bound is the timeout plus four seconds:
// normal runs take about a second, slow ones over six. Like the other
// bounds on how long a run took it is sized to the machine
// (testload.Scale), so a loaded machine permits proportionally more
// scheduling time for each run, including in a plain run where the gate
// supplied no factor.
//
// One slow run does not fail the test; two do (slowFails). A correct run
// can still take SHOT_TIMEOUT plus the grace: the watchdog fires on time
// and its TERM kills Chrome at once, but a scheduling stall on the path
// that stops the watchdog then lets the grace sleep run whole, and the
// run ends at six seconds with the right refusal (yardr-mjze: one run in
// 400 on a quiet Mac, the neighbours fast). Sustained load is already
// absorbed by the scaling; what the scale cannot see is a burst the load
// average has not caught up with. A watchdog that lost its stop is slow
// on every run, not one, so the count keeps that verdict.
func TestShotTimesOutAtItsDeadlineEveryRun(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl: it checks the page before the shot")
	}
	s := page(t)
	const runs = 10
	var slow []string
	for i := 0; i < runs; i++ {
		env, pids := sleeper(t, "chrome is warming up", false)
		// The watchdog's clock waits for the stand-in: sleep holds it
		// until the pids file appears.
		env = append(env, readySleep(t, pids)...)
		env = append(env, "SHOT_TIMEOUT=1")
		out := filepath.Join(t.TempDir(), "shot.png")
		type outcome struct {
			rc   int
			text string
			err  error
		}
		done := make(chan outcome, 1)
		ctx := shotCtx(t)
		go func() {
			rc, text, err := runShotCmd(ctx, []string{s.URL + "/page", out}, env...)
			done <- outcome{rc, text, err}
		}()
		readyAt := ready(t, pids, readyFuse)
		res := <-done
		if res.err != nil {
			t.Fatalf("run %d of %d: shot: %v", i+1, runs, res.err)
		}
		if res.rc == 0 || !strings.Contains(res.text, "chrome did not finish within 1s") {
			t.Errorf("run %d of %d: exit %d, %q, want a refusal naming the deadline", i+1, runs, res.rc, res.text)
		}
		if dt, within := time.Since(readyAt), testload.Scale(5*time.Second); dt > within {
			slow = append(slow, fmt.Sprintf("run %d of %d: the refusal took %s after Chrome was ready, want within SHOT_TIMEOUT + 4 s (within %s here)", i+1, runs, dt.Round(time.Millisecond), within))
		}
		dead(t, pids)
	}
	for _, s := range slow {
		t.Logf("%s", s)
	}
	if slowFails(len(slow)) {
		t.Errorf("%d of %d runs exceeded the bound: %s", len(slow), runs, strings.Join(slow, "; "))
	}
}

// slowLimit is how many runs of TestShotTimesOutAtItsDeadlineEveryRun may
// exceed the bound before the test fails: one slow run is a scheduling
// stall the grace absorbed, two is the watchdog losing its stop.
const slowLimit = 2

// slowFails reports whether slow slow runs fail the deadline test.
func slowFails(slow int) bool {
	return slow >= slowLimit
}

// The verdict on the deadline test's slow runs: none or one passes, two
// fails, and a watchdog that lost its stop on every run fails with them.
func TestSlowFails(t *testing.T) {
	for _, c := range []struct {
		slow int
		want bool
	}{
		{0, false},
		{1, false},
		{2, true},
		{10, true},
	} {
		if got := slowFails(c.slow); got != c.want {
			t.Errorf("slowFails(%d) = %v, want %v", c.slow, got, c.want)
		}
	}
}

// A slow Chrome is the machine's fault on the landing suite, under the race
// detector, on a machine the gate found loaded and on one whose load is past
// its cores, and the shot's own anywhere else. The machine's own load is
// pinned, as the gate's tests pin theirs, and so is the gate's factor, which a
// race leg gives this test too, so what it finds does not depend on what else
// is running.
func TestUnderLoad(t *testing.T) {
	t.Setenv("YARDR_TEST_LOADAVG", "1.5")
	t.Setenv("YARDR_TEST_CORES", "10")
	t.Setenv(config.Key(testload.Env), "")
	t.Setenv("YARDR_LANDING", "1")
	if !underLoad() {
		t.Error("underLoad with YARDR_LANDING=1 is false")
	}
	t.Setenv("YARDR_LANDING", "")
	if underLoad() != race() {
		t.Errorf("underLoad without YARDR_LANDING is %v with race %v", underLoad(), race())
	}
	t.Setenv("YARDR_TEST_LOADAVG", "72.4")
	if !underLoad() {
		t.Error("underLoad on a machine at load 72.4 on 10 cores is false")
	}
	t.Setenv("YARDR_TEST_LOADAVG", "1.5")
	t.Setenv(config.Key(testload.Env), "2.5")
	if !underLoad() {
		t.Error("underLoad where the gate gave the leg a factor of 2.5 is false")
	}
}

// The machine is loaded when its one-minute load average is past its core
// count, as the gate's loadedmachine says; at the count is not past it, and
// a load or a count that cannot be read is no load (yardr-zkfj). Where the gate
// found it loaded when it gave the leg its factor, a factor above 1, it is
// loaded however it reads now, or whether it reads at all; a factor of 1, or
// one that is no factor, says nothing, and the reading decides.
func TestMachineLoaded(t *testing.T) {
	for _, c := range []struct {
		avg, cores string
		factor     string // the gate's YARDR_TEST_LOAD
		want       bool
	}{
		{"72.4", "10", "", true},
		{"10.5", "10", "", true},
		{"10", "10", "", false},
		{"1.5", "10", "", false},
		{"", "10", "", false},
		{"unknown", "10", "", false},
		{"72.4", "", "", false},
		{"72.4", "0", "", false},
		{"1.5", "10", "2.5", true},
		{"1.5", "10", "1.1", true},
		{"unknown", "10", "4.0", true},
		{"", "", "4.0", true},
		{"72.4", "10", "1.0", true},
		{"1.5", "10", "1.0", false},
		{"72.4", "10", "heavy", true},
		{"1.5", "10", "0.5", false},
	} {
		t.Run(fmt.Sprintf("%s on %s, factor %s", c.avg, c.cores, c.factor), func(t *testing.T) {
			t.Setenv("YARDR_TEST_LOADAVG", c.avg)
			t.Setenv("YARDR_TEST_CORES", c.cores)
			t.Setenv(config.Key(testload.Env), c.factor)
			if got := machineLoaded(); got != c.want {
				t.Errorf("machineLoaded at load %q on %q cores with factor %q is %v, want %v", c.avg, c.cores, c.factor, got, c.want)
			}
		})
	}
}

// The suite's fuses follow the factor testload gives the run, the larger of the
// gate's and the machine's own: the wait on the script, and the looks
// readySleep's sleep takes for a stand-in, which are as long as the wait for it
// that ready makes, or the sleep would start the watchdog's clock before ready
// gave up. Neither is a measure of the script: SHOT_TIMEOUT, the deadline a
// test gives it, is its input and stays as the test sets it. The machine is
// pinned, as in the tests above, so what the fuses are does not depend on what
// else it is running.
func TestFusesAreSizedToTheMachine(t *testing.T) {
	for _, c := range []struct {
		factor string // the gate's YARDR_TEST_LOAD
		avg    string // the machine's YARDR_TEST_LOADAVG, on 10 cores
		fuse   time.Duration
		looks  int
	}{
		{"", "1.5", time.Minute, 300},
		{"1.0", "1.5", time.Minute, 300},
		{"2.5", "1.5", 150 * time.Second, 750},
		{"4.0", "1.5", 4 * time.Minute, 1200},
		{"", "25", 150 * time.Second, 750},
		{"2.5", "25", 150 * time.Second, 750},
		{"1.5", "35", 210 * time.Second, 1050},
		{"4.0", "100", 4 * time.Minute, 1200},
	} {
		t.Run(fmt.Sprintf("factor %q on load %s", c.factor, c.avg), func(t *testing.T) {
			t.Setenv("YARDR_TEST_LOADAVG", c.avg)
			t.Setenv("YARDR_TEST_CORES", "10")
			t.Setenv(config.Key(testload.Env), c.factor)
			if got := shotFuse(); got != c.fuse {
				t.Errorf("shotFuse at factor %q on load %s is %s, want %s", c.factor, c.avg, got, c.fuse)
			}
			if got := readyLooks(); got != c.looks {
				t.Errorf("readyLooks at factor %q on load %s is %d, want %d", c.factor, c.avg, got, c.looks)
			}
		})
	}
}

// The URL is a web page's and nothing else: one that starts with a dash
// would be read as an option by curl and by Chrome, and a file: URL would
// shoot a file of this machine into a note. Neither reaches curl or Chrome.
func TestShotRefusesAURLThatIsNotAWebPage(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, "planted")
	for name, url := range map[string]string{
		"an option to Chrome":    "--remote-debugging-port=0",
		"an option to curl":      "-o" + planted,
		"a file of this machine": "file://" + secret,
		"no scheme":              "127.0.0.1/page",
		"nothing":                "",
	} {
		t.Run(name, func(t *testing.T) {
			env, argsFile := standin(t, "shot", 0)
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{url, out}, env...)
			if rc != 2 || !strings.Contains(text, "http:// or https://") {
				t.Errorf("shot %q: exit %d, %q, want exit 2 naming the schemes", url, rc, text)
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for a URL that is not a web page")
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("a shot of it is at %s", out)
			}
			if _, err := os.Stat(planted); !os.IsNotExist(err) {
				t.Error("curl took the URL as an option and wrote a file")
			}
		})
	}
}

// A #fragment that names a place in the page is refused: headless Chrome
// shoots the page as it loads and cannot be told to scroll, so a shot of
// <url>#delete would be the page's top, a blank frame or one caught in a smooth
// scroll, and exit 0 all the same. The refusal exits 2 before the page is
// fetched (the page is missing in one row, which a fetch would refuse with exit
// 1) and before Chrome runs or the file is touched, and names the agent-browser
// steps that do shoot the place, with the page's address, the fragment, the
// file and the shot's width in them. The eval reads the fragment from the
// page's location, so quotes and percent-encoded IDs do not become part of its
// JavaScript. A route the page renders and an empty fragment name no place, and
// are shot with the URL as given.
func TestShotRefusesAFragment(t *testing.T) {
	s := page(t)
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	for _, c := range []struct {
		name  string
		path  string // appended to the page server's address
		id    string // the text after the first #
		width string // SHOT_WIDTH, unset where empty
		view  string // the width the recipe sets
	}{
		{"a section id", "/privacy/#delete", "delete", "", "1280"},
		{"after a query", "/page?a=b#top", "top", "", "1280"},
		{"a later # is part of it", "/page#delete#/x", "delete#/x", "", "1280"},
		{"a quoted id", "/page#it's", "it's", "", "1280"},
		{"a percent-encoded id", "/page#privacy%20policy", "privacy%20policy", "", "1280"},
		{"at the width set for the shot", "/page#delete", "delete", "390", "390"},
	} {
		t.Run("refuses "+c.name, func(t *testing.T) {
			env, argsFile := standin(t, "shot", 0)
			if c.width != "" {
				env = append(env, "SHOT_WIDTH="+c.width)
			}
			url := s.URL + c.path
			out := filepath.Join(t.TempDir(), "shot.png")
			rc, text := runShot(shotCtx(t), t, []string{url, out}, env...)
			want := "shot: " + url + ": a #" + c.id + " is a place in the page, and headless Chrome shoots the page as it loads, not that place; " +
				"drive the page with agent-browser (set viewport " + c.view + " 800, open " + quote(url) + ", " +
				`eval "document.getElementById(decodeURIComponent(location.hash.slice(1))).scrollIntoView({behavior:'instant',block:'start'})", screenshot ` + quote(out) + ")"
			if rc != 2 || !strings.Contains(text, want) {
				t.Errorf("shot %q: exit %d, %q, want exit 2 with %q", url, rc, text, want)
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for a fragment that names a place in the page")
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("a shot of it is at %s", out)
			}
		})
	}
	for _, c := range []struct{ name, fragment string }{
		{"a route", "#/settings"},
		{"a hash-bang route", "#!/x"},
		{"a route with a later #", "#/a#b"},
		{"an empty fragment", "#"},
	} {
		t.Run("shoots "+c.name, func(t *testing.T) {
			if _, err := exec.LookPath("curl"); err != nil {
				t.Skip("no curl: it checks the page before the shot")
			}
			env, argsFile := standin(t, "shot", 0)
			url := s.URL + "/page" + c.fragment
			out := filepath.Join(t.TempDir(), "shot.png")
			if rc, text := runShot(shotCtx(t), t, []string{url, out}, env...); rc != 0 {
				t.Errorf("shot %q: exit %d, %q, want a shot", url, rc, text)
			}
			if args, err := os.ReadFile(argsFile); err != nil || !strings.Contains(string(args), url) {
				t.Errorf("Chrome was given %q, %v, want %s with its fragment", args, err, url)
			}
			if got, err := os.ReadFile(out); err != nil || string(got) != "shot" {
				t.Errorf("the shot is %q, %v, want what Chrome wrote", got, err)
			}
		})
	}
}

// The file is not followed through a symbolic link: a link planted at a
// path a builder is known to shoot to (the role's /tmp/shot-<bead>.png)
// must not have its target emptied and overwritten.
func TestShotRefusesASymlinkedFile(t *testing.T) {
	s := page(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("not a shot"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{
		"a link to a file":  target,
		"a link to nothing": filepath.Join(dir, "gone"),
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "shot.png")
			if err := os.Symlink(to, out); err != nil {
				t.Fatal(err)
			}
			env, argsFile := standin(t, "shot", 0)
			rc, text := runShot(shotCtx(t), t, []string{s.URL + "/page", out}, env...)
			if rc == 0 || !strings.Contains(text, out) || !strings.Contains(text, "symbolic link") {
				t.Errorf("shot to %s: exit %d, %q, want a refusal naming the link", out, rc, text)
			}
			if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
				t.Error("Chrome ran for a symlinked file")
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "not a shot" {
				t.Errorf("the link's target is now %q, %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "gone")); !os.IsNotExist(err) {
				t.Error("the shot was written through a dangling link")
			}
		})
	}
}
