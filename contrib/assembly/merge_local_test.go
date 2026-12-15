package assembly

// These tests run merge-local the way an assembly group does: started by the
// exec runner with the environment it builds, against a yardr server of
// their own (a short YARDR_HOME in a temp dir, for the unix socket path
// limit) and a throwaway repository.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

var yardrBin string

// gitEnv keeps git off the developer's configuration and gives it a name
// to commit as. The configuration it reads instead is the file TestMain writes
// from gitConfig, which GIT_CONFIG_GLOBAL names.
var gitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t",
	"GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}

// gitConfig is what git reads in place of the developer's configuration, and
// it has git start no maintenance of its own. A commit, a push, a fetch and a
// fast-forward merge each end by running `git maintenance run --auto`, which
// by default detaches: it forks a daemon and returns, and the daemon takes the
// repository's objects/maintenance.lock a moment later and drops it a moment
// after that, a moment the scheduler stretches on a loaded box. A template is
// copied the instant its build returns (copyTree), so a copy that lists the
// lock can find it gone when it stats it (yardr-03av). Nothing here wants a
// repository repacked, so no repository is given the chance. gc.auto is the
// same switch for a git older than maintenance, whose commands run gc --auto
// themselves.
const gitConfig = "[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"

func TestMain(m *testing.M) {
	// Started as the go test binary a deadline finds running
	// (TestMergeLocalTestsDeadlineNamesWhatRuns), this binary says it started
	// and waits to be killed. It is a Go program, so SIGQUIT has the runtime
	// dump its goroutines even though the run's background start left the
	// signal ignored, as a real test binary would; a shell script cannot
	// trap a signal ignored on its entry. The wait is no test's time (the
	// deadline ends it within seconds), and its fuse is bounded, so a kill
	// that never comes leaves nothing for long.
	if started := os.Getenv(hangEnv); started != "" {
		if err := os.WriteFile(started, nil, 0o644); err != nil {
			os.Exit(1)
		}
		<-time.After(5 * time.Minute)
		os.Exit(0)
	}
	// The suite's own parallelism, before the flags are parsed: a -parallel
	// on the command line replaces it, and m.Run does not parse again, so a
	// Set after Parse would throw the caller's limit away. Each test has a
	// yard, a repository and a server of its own, and most of its time is
	// waiting for the processes it starts: ten per available processor keep
	// every processor's waits overlapped, where one per processor left the
	// suite over its budget with the slots idle in those waits (ten measured
	// at the plateau: more bought nothing, the processors themselves being
	// the limit then); six at least, so a small machine still overlaps the
	// waits. GOMAXPROCS accounts for CPU quotas that NumCPU does not. The
	// budget is judged on the run alone under the race lock, where this
	// package has no company; in the full run its company is the leg's own
	// other packages, not another whole suite, since one race leg holds the
	// machine-wide lock at a time. A top-level test that only hosts parallel
	// subtests (a table of cases, a yard each) says t.Parallel itself, and so
	// does one added to this package. A test that does not is run to its end,
	// subtests included, before the test runner resumes any test paused in
	// t.Parallel: the package then spent half of a quiet run on a few
	// processes, with every other test waiting (yardr-jfxj).
	flag.Set("test.parallel", strconv.Itoa(max(6, 10*runtime.GOMAXPROCS(0))))
	// go test -short omits this end-to-end suite: it builds the tree's
	// binary and drives it. The landing, the quiet run and CI pass no
	// -short, so they still run it (docs/testing.md, A short run). The
	// return is before the build below, which is most of a short run's cost.
	// testing.Short panics until the flags are parsed, and m.Run is what
	// parses them, after that build.
	flag.Parse()
	if testing.Short() {
		os.Exit(0)
	}
	// Nothing from a yardr (or git hook) running these tests may leak into
	// the yardr, git and script they start, which inherit this environment.
	// What stays is how the stores are opened (storetest set it): the
	// yardr of each test is a real one, and its commits need not wait for
	// the disk either. And the factor the gate gives a race leg, which sizes
	// every fuse here (testload.Scale): stripped with the rest it never
	// reached one, and a landing on a loaded machine ran out of the idle
	// box's 60 s (yardr-qx42). The gate's own tests and a builder's proof
	// also pin the machine with the load-average and core pins below.
	noSync := os.Getenv(store.NoSyncEnv)
	testLoad := config.Getenv(testload.Env)
	loadavg, loadavgSet := os.LookupEnv(config.Key(testload.LoadavgEnv))
	cores, coresSet := os.LookupEnv(config.Key(testload.CoresEnv))
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "YARDR_") || strings.HasPrefix(k, "GIT_") {
			os.Unsetenv(k)
		}
	}
	os.Setenv(store.NoSyncEnv, noSync)
	os.Setenv("YARDR_"+testload.Env, testLoad)
	if loadavgSet {
		os.Setenv(config.Key(testload.LoadavgEnv), loadavg)
	}
	if coresSet {
		os.Setenv(config.Key(testload.CoresEnv), cores)
	}
	// This suite makes thousands of git calls, and on macOS each is two execs,
	// the system's shim and the git it runs: the real git first on PATH, for
	// these tests and the scripts they start (testload.PreferRealGit).
	testload.PreferRealGit()
	// Every server and daemon these tests start stops by itself when this
	// binary is gone, however it ended: a kill runs no cleanup. That holds for
	// the ones a script starts too, since the exec runner hands this
	// environment on, which a variable of each test's y.env would not.
	storetest.NameTestBinary()
	// With the home gone from the environment, a yardr started without a
	// test's own would take the default one, which on a machine that works
	// with yardr is the operator's yard, its server answering (yardr-j4vm).
	// So the home is one with no yard in it; each test's yard sets its own
	// over it (newYard).
	nowhere, err := os.MkdirTemp("", "ynone")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv(config.Key("HOME"), filepath.Join(nowhere, "y")); err != nil {
		panic(err)
	}
	// Git's identity and configuration are the same for every test, and
	// the exec runner hands its process's environment on to the scripts: set
	// here once, not by each test, the tests can run side by side.
	for _, kv := range gitEnv {
		k, v, _ := strings.Cut(kv, "=")
		os.Setenv(k, v)
	}
	// The configuration is a file, so that it reaches the scripts: the exec
	// runner drops GIT_CONFIG_COUNT and its kin from their environment, and
	// keeps GIT_CONFIG_GLOBAL. It lives in the directory that goes with the run.
	gitconfig := filepath.Join(nowhere, "gitconfig")
	if err := os.WriteFile(gitconfig, []byte(gitConfig), 0o644); err != nil {
		panic(err)
	}
	os.Setenv("GIT_CONFIG_GLOBAL", gitconfig)
	// A child this binary's tests start reuses the yardr its parent built:
	// building it again costs a dozen seconds under load, for the same
	// binary. The variable names no YARDR_ variable, which TestMain strips.
	var bindir string
	if reuse := os.Getenv("ASSEMBLY_TEST_BIN"); reuse != "" {
		if st, err := os.Stat(reuse); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			yardrBin = reuse
		}
	}
	if yardrBin == "" {
		dir, err := os.MkdirTemp("", "yrbin")
		if err != nil {
			panic(err)
		}
		bindir = dir
		yardrBin = filepath.Join(dir, "yardr")
		build := exec.Command("go", "build", "-o", yardrBin, "yardr.dev/yardr")
		build.Stdout, build.Stderr = os.Stderr, os.Stderr
		if err := build.Run(); err != nil {
			panic("building yardr: " + err.Error())
		}
		// Run it once before any test times a script that starts it: the first
		// run of a file written a moment ago waits behind the machine's other
		// first runs on macOS (yardr-c3nm). version needs no home.
		_ = exec.Command(yardrBin, "version").Run()
	}
	body, err := mktempRecorderScript()
	if err != nil {
		panic(err)
	}
	mktempRecorderBody = body
	code := m.Run()
	if bindir != "" {
		os.RemoveAll(bindir)
	}
	os.RemoveAll(nowhere)
	removeTemplates()
	scripttest.Remove()
	os.Exit(code)
}

// The factor the gate gives a race leg and the pins for a machine verdict are
// variables of the environment this binary is started in, which TestMain
// strips of every YARDR_ variable. A plain run has none, so only a child
// started with them shows that they reach testload.Scale and Loaded
// (yardr-qx42).
func TestMainKeepsTheGatesLoadFactorAndPins(t *testing.T) {
	const modeEnv = "ASSEMBLY_TEST_LOAD_FACTOR"
	if os.Getenv(modeEnv) != "" {
		// At least, not exactly: Scale also reads the machine's own load
		// and takes the larger of the two, so on a loaded box it may give
		// more than the gate's factor.
		if got := testload.Scale(time.Second); got < 3*time.Second {
			t.Fatalf("Scale(1s) = %s with YARDR_TEST_LOAD=3.0 in the environment, want at least 3s", got)
		}
		return
	}
	const pinsModeEnv = "ASSEMBLY_TEST_PINS"
	if os.Getenv(pinsModeEnv) != "" {
		if testload.Loaded() {
			t.Fatal("Loaded() = true with YARDR_TEST_LOAD=1 and YARDR_TEST_LOADAVG=0.1 YARDR_TEST_CORES=10, want false")
		}
		return
	}
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainKeepsTheGatesLoadFactorAndPins$")
	cmd.Env = append(os.Environ(), modeEnv+"=1", "YARDR_"+testload.Env+"=3.0", "ASSEMBLY_TEST_BIN="+yardrBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the gate's factor did not reach the child's fuses: %v\n%s", err, out)
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestMainKeepsTheGatesLoadFactorAndPins$")
	cmd.Env = append(os.Environ(), pinsModeEnv+"=1", "YARDR_"+testload.Env+"=1",
		"YARDR_"+testload.LoadavgEnv+"=0.1", "YARDR_"+testload.CoresEnv+"=10",
		"ASSEMBLY_TEST_BIN="+yardrBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the machine pins did not reach the child's Loaded verdict: %v\n%s", err, out)
	}
}

// A template is copied the instant its build returns, and a build ends with a
// commit, or with a push to the bare repository a train template keeps as its
// origin. Git ends both by running `git maintenance run --auto`, which
// detaches and may hold the repository's objects/maintenance.lock for a moment
// after the command has returned, so a copy could list the lock and find it
// gone (yardr-03av). gitConfig has git start none. The race itself is the
// scheduler's, so this pins its cause, which git's trace2 events show whatever
// the timing: the commit and the push start no maintenance process.
func TestMainKeepsGitFromStartingMaintenance(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repo, origin := filepath.Join(dir, "repo"), filepath.Join(dir, "origin.git")
	watcherGit(t, dir, "init", "-q", "-b", "main", repo)
	watcherGit(t, dir, "init", "-q", "--bare", origin)
	watcherGit(t, repo, "remote", "add", "origin", origin)
	for _, step := range []struct {
		cmd  string
		args []string
	}{
		{"commit", []string{"commit", "-q", "--allow-empty", "-m", "base"}},
		{"push", []string{"push", "-q", "origin", "main"}},
	} {
		trace := filepath.Join(dir, step.cmd+".trace")
		cmd := exec.Command("git", step.args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_TRACE2_EVENT="+trace)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", step.cmd, err, out)
		}
		b, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		// The git commands the run started, as the start events of its trace
		// name them: the second word of each argv.
		var ran []string
		for _, line := range strings.Split(string(b), "\n") {
			var ev struct {
				Event string   `json:"event"`
				Argv  []string `json:"argv"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil || len(ev.Argv) < 2 ||
				(ev.Event != "start" && ev.Event != "child_start") {
				continue
			}
			ran = append(ran, ev.Argv[1])
		}
		// A trace that does not show the command itself shows nothing of what
		// it started either, and the check below would pass for the wrong reason.
		if !slices.Contains(ran, step.cmd) {
			t.Fatalf("git %s: its trace2 events hold no start of it, only %q", step.cmd, ran)
		}
		if slices.Contains(ran, "maintenance") {
			t.Errorf("git %s started git maintenance: its daemon can hold objects/maintenance.lock after the command returns", step.cmd)
		}
	}
}

const flow = `approved -> merged | new | merge
merge -> approved
new -> approved
merged terminal
`

// yard is one isolated yardr with depot r over a fresh repository whose base
// main is checked out in the depot, and bead r-1 in approved on yard/r-1, one
// commit ahead of main, in its worktree.
type yard struct {
	t              *testing.T
	home, repo, wt string
	env            []string
	push           string // YARDR_PUSH for the run
	opts           string // more assignments for the script's cmd, e.g. YARDR_PR=1
	envFile        string // the group's env_file, when a test's script reads its credentials from one
	bin            string // the script's YARDR_BIN, when not yardrBin itself
	path           string // a directory of stand-ins, on the script's PATH behind the recorder (a PATH= in opts would replace it)
	hooks          bool   // the script's git keeps the yard's hooks the runner points it at (noGitHooks)
	log            string // what the last run wrote to its group's log

	runs []string // the log of each run, for a failed test (showRuns)
}

// serveYard serves the home's store on its socket in this process, the
// same handler and wire a yardr server runs, and closes it when the test
// ends. The scripts still drive the built yardr, which connects over the
// socket as it would to a server; what this skips is a server process per
// test, with its start, boot and stop, which is the fixture's slowest
// work under load. The reports a script makes pass through the yard's
// reportWatch on the way (stop_test.go).
func serveYard(t *testing.T, home string) {
	t.Helper()
	cfg := &config.Config{Home: home}
	st := storetest.Open(t, cfg.DBPath())
	// This test owns the home, so a socket file left behind is stale.
	_ = os.Remove(cfg.Socket())
	ln, err := net.Listen("unix", cfg.Socket())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cfg.Socket(), 0o600); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	watch := &reportWatch{}
	reportWatches.Store(home, watch)
	t.Cleanup(func() { reportWatches.Delete(home) })
	srv := &http.Server{Handler: watch.handler(rpc.Handler(st, nil)), ConnContext: rpc.ConnContext}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

func newYard(t *testing.T) *yard { return newYardInner(t, false) }

// newYardServer is newYard with a real yardr server process, for the tests
// whose subject is the server itself: its stop/start lifecycle, and the
// upgrade health check's reading of its build.
func newYardServer(t *testing.T) *yard { return newYardInner(t, true) }

func newYardInner(t *testing.T, realServer bool) *yard {
	t.Helper()
	if !realServer {
		// The served yard is the template's, copied (fixture_test.go).
		return borrowYard(t)
	}
	// A test with a yard shares nothing with another's (TestMain), so it
	// runs beside them from here on.
	t.Parallel()
	home, err := os.MkdirTemp("", "yr")
	if err != nil {
		t.Fatal(err)
	}
	if realServer {
		t.Cleanup(func() {
			// Stop by pid (the pidfile), then remove the state.
			if err := server.Stop(&config.Config{Home: home}); err != nil {
				t.Log(err)
			}
			os.RemoveAll(home)
		})
	} else {
		t.Cleanup(func() { os.RemoveAll(home) })
	}
	y := &yard{t: t, home: home, repo: filepath.Join(t.TempDir(), "repo"),
		wt: filepath.Join(home, "worktrees", "r", "r-1")}
	// os.Environ names this binary to the servers a command starts
	// (TestMain), so a run killed by its timeout leaves none behind.
	y.env = append(os.Environ(), "YARDR_HOME="+home, "YARDR_ACTOR=test")

	y.git(".", "init", "-q", "-b", "main", y.repo)
	y.commit(y.repo, "a.txt", "one\n")
	// The yard's store API is served in this process; the setup goes over
	// rpc, the same store.API the CLI uses, with the same actor.
	// newYardCLI keeps the real CLI path end to end for one test.
	if realServer {
		y.yardr("server", "start")
	} else {
		serveYard(t, home)
	}
	y.initStore()
	// The tests are red when the tree has a file RED.
	y.putDepot("r", y.repo, "main", "test ! -e RED")
	y.putFlow("f", flow)
	y.pointFlow("r", "", "f")
	y.createBead("work", "r-1", "r", "", "approved")
	y.git(y.repo, "branch", "yard/r-1")
	y.git(y.repo, "worktree", "add", "-q", y.wt, "yard/r-1")
	return y
}

// newYardCLI is newYard through the real CLI end to end, for the one test
// that keeps that path: TestMergeLocalClean.
func newYardCLI(t *testing.T) *yard {
	t.Helper()
	t.Parallel()
	home, err := os.MkdirTemp("", "yr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	y := &yard{t: t, home: home, repo: filepath.Join(t.TempDir(), "repo"),
		wt: filepath.Join(home, "worktrees", "r", "r-1")}
	y.env = append(os.Environ(), "YARDR_HOME="+home, "YARDR_ACTOR=test")
	serveYard(t, home)

	// A fresh home has no yard; without a terminal yardr refuses to work
	// in it until it is initialized.
	y.yardr("init", "--harness", "claude", "--dir", home, "--operator", "test")
	// Disk keeping is off: whether a keeping acts depends on the
	// machine's free space, and this landing is the same on any machine.
	y.yardr("settings", "set", "disk_keep_gb", "0")
	y.git(".", "init", "-q", "-b", "main", y.repo)
	y.commit(y.repo, "a.txt", "one\n")
	// The tests are red when the tree has a file RED.
	y.yardr("depot", "add", "r", y.repo, "--base", "main", "--test", "test ! -e RED")
	y.yardrIn(flow, "flow", "set", "f", "-f", "-")
	y.yardr("depot", "flow", "r", "f")
	y.yardr("bead", "create", "work", "--id", "r-1", "-d", "r", "-s", "approved")
	y.git(y.repo, "branch", "yard/r-1")
	y.git(y.repo, "worktree", "add", "-q", y.wt, "yard/r-1")
	return y
}

// initStore is `yardr init --harness claude --dir <home> --operator test`
// through the store API: the settings and the yardmaster crew, in init's
// order. The role file is not installed: nothing here reads it (the daemon
// never runs in this package), and the crew's prompt and unattended args
// go with it.
func (y *yard) initStore() {
	y.t.Helper()
	ctx := context.Background()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if err := st.SetSetting(ctx, store.OperatorSetting, "test", "test"); err != nil {
		y.t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.YardmasterSetting, "yardmaster", "test"); err != nil {
		y.t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr",
		Config: map[string]any{"kind": "claude", "greet": "test"}, Dir: y.home,
		On: []string{store.KindAttention}, MaxAge: "6h", HandoffGrace: "15m"}, "test"); err != nil {
		y.t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.DefaultKindSetting, "claude", "test"); err != nil {
		y.t.Fatal(err)
	}
	// Disk keeping is off unless a test turns it on: whether a keeping
	// acts depends on the machine's free space, and these tests land the
	// same on any machine.
	if err := st.SetSetting(ctx, store.DiskKeepGBSetting, "0", "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) putDepot(name, path, base, test string) {
	y.t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		y.t.Fatal(err)
	}
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if err := st.PutDepot(context.Background(), store.Depot{Name: name, Path: abs, Kind: store.DepotGit, Base: base, Test: test}, "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) putFlow(name, text string) {
	y.t.Helper()
	f, err := store.ParseFlow(text)
	if err != nil {
		y.t.Fatal(err)
	}
	f.Name = name
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if _, err := st.PutFlow(context.Background(), *f, "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) putFlowFile(name, path string) {
	y.t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		y.t.Fatal(err)
	}
	y.putFlow(name, string(raw))
}

func (y *yard) pointFlow(depot, typ, flow string) {
	y.t.Helper()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if err := st.SetFlowPointer(context.Background(), depot, typ, flow, "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) createBead(title, id, depot, typ, stage string) {
	y.t.Helper()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if _, err := st.CreateBead(context.Background(), store.NewBead{Title: title, ID: id,
		Depot: depot, Type: typ, Stage: stage, Priority: store.DefaultPriority}, "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) addParent(train, child string) {
	y.t.Helper()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if err := st.AddDep(context.Background(), train, child, store.DepParent, "", "", "test"); err != nil {
		y.t.Fatal(err)
	}
}

func (y *yard) run(dir, name string, stdin string, args ...string) string {
	y.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, y.env
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		y.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (y *yard) git(dir string, args ...string) string { return y.run(dir, "git", "", args...) }
func (y *yard) yardr(args ...string) string           { return y.run(y.home, yardrBin, "", args...) }
func (y *yard) yardrIn(stdin string, args ...string) string {
	return y.run(y.home, yardrBin, stdin, args...)
}

func (y *yard) commit(dir, file, content string) string {
	y.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
		y.t.Fatal(err)
	}
	y.git(dir, "add", file)
	y.git(dir, "commit", "-q", "-m", file)
	return y.git(dir, "rev-parse", "HEAD")
}

// assembly runs merge-local through the exec runner, as group assembly
// would, and waits for it to exit.
func (y *yard) assembly() { y.exec("merge-local", "assembly", "r-1") }

// noGitHooks is what a script's command starts with unless its yard keeps the
// hooks (yard.hooks): the runner points a session's git at the yard's hooks with
// core.hooksPath in GIT_CONFIG_COUNT, _KEY_0 and _VALUE_0 (and clears
// GIT_CONFIG_PARAMETERS), and every ref update, checkout and index change of the
// script's git then starts a shell and a cat, which are about thirty-five
// firings and a third of a second of cpu in a landing, a tenth of this
// package's, in repositories that have no hook of their own. Nothing here
// asserts on them (the suite passes the same without), so a script runs without
// the setting, and the cases that run a whole flow or write a commit message
// (yard.hooks) keep it; what the hooks do is internal/runner's tests'.
const noGitHooks = "env -u GIT_CONFIG_COUNT -u GIT_CONFIG_KEY_0 -u GIT_CONFIG_VALUE_0 -u GIT_CONFIG_PARAMETERS "

// exec runs script (in this directory) for bead id through the exec
// runner, as the group would whose cmd it is, and waits for it to exit.
func (y *yard) exec(script, group, id string) {
	y.t.Helper()
	script, err := filepath.Abs(script)
	if err != nil {
		y.t.Fatal(err)
	}
	// Reading the script makes it an input of the test cache: go test does
	// not see files a test only executes, and would keep a stale pass.
	if _, err := os.ReadFile(script); err != nil {
		y.t.Fatal(err)
	}
	logPath := filepath.Join(y.home, group+".log")
	launch := script
	if !y.hooks {
		launch = noGitHooks + script
	}
	cmd := launch
	// What the script makes is noted by a mktemp that stands first on its PATH
	// (stop_test.go): the yard's watch looks at it when the script reports, and
	// it is looked at once more when the script is gone.
	bin := filepath.Join(y.t.TempDir(), "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		y.t.Fatal(err)
	}
	made := recordMktemp(y.t, bin)
	watch, _ := reportWatches.Load(y.home)
	if w, ok := watch.(*reportWatch); ok {
		w.arm(made)
	}
	if y.push != "" {
		cmd = "YARDR_PUSH=" + y.push + " " + launch
	}
	if y.opts != "" {
		cmd = y.opts + " " + cmd
	}
	// The recording mktemp is first on the script's PATH, and this test's fake
	// gh after it, if it has one: the script finds the fake gh by its command
	// line, as the environment is every test's.
	path := bin
	if y.path != "" {
		path += ":" + y.path
	}
	if state, ok := fakeGhs.Load(y.t); ok {
		stateDir := state.(string)
		path += ":" + filepath.Join(stateDir, "bin")
		cmd = "FAKE_GH=" + shellQuote(stateDir) + " " + cmd
	}
	cmd = "PATH=" + shellQuote(path) + ":$PATH " + cmd
	// The runner hands its own environment on: git's identity (TestMain).
	// YARDR_HOME and YARDR_BIN come from the runner itself.
	e := &runner.Exec{Home: y.home, Bin: yardrBin}
	if y.bin != "" {
		e.Bin = y.bin
	}
	ctx := context.Background()
	// The train and base as the dispatcher passes them, read the way bead
	// show --json shows them.
	b, fam := y.beadOf(id), y.familyOf(id)
	// The depot as the store has it: its test command is the script's
	// YARDR_TEST.
	depot, err := rpc.NewClient((&config.Config{Home: y.home}).Socket()).GetDepot(ctx, "r")
	if err != nil {
		y.t.Fatal(err)
	}
	h, err := e.Start(ctx, dispatch.Job{
		Bead:     store.Bead{ID: id, Stage: b.Stage, Type: b.Type},
		Group:    store.Group{Name: group, Config: y.groupConfig(cmd, logPath)},
		Depot:    depot,
		Session:  y.claimFor(ctx, group, id),
		Train:    fam.Train,
		Base:     fam.Base,
		Children: fam.Children,
	})
	if err != nil {
		y.t.Fatal(err)
	}
	// A script is waited on as a process is (dispatch's WaitFuse is the same two
	// minutes): the fuse is against a hang, and a green run spends none of it.
	// Every assembly and PR script is run through here, and where everything is
	// slow one that is still working outlasts a minute, so a shorter fuse
	// measures the load and not the script (yardr-f2np).
	within := testload.Scale(2 * time.Minute)
	for deadline := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if alive, _ := e.Alive(ctx, h); !alive {
			break
		}
		if time.Now().After(deadline) {
			_ = e.Stop(ctx, h)
			// The run's log is the only record of where the script
			// stuck; without it the next flake keeps nothing again.
			out, _ := os.ReadFile(logPath)
			y.log = string(out)
			y.t.Fatal(didNotFinish(script, group, within, y.log))
		}
	}
	out, _ := os.ReadFile(logPath)
	y.log = string(out)
	// The log is for a test that fails, and comes after its failure (showRuns).
	if len(y.runs) == 0 {
		y.t.Cleanup(y.showRuns)
	}
	y.runs = append(y.runs, group+" log:\n"+y.log)
	_ = os.Remove(logPath)
	// The daemon stops a script as soon as it has reported, so what the script
	// made has to be gone by then, and not only when it exits (yardr-s41x).
	if w, ok := watch.(*reportWatch); ok {
		for _, l := range w.disarm() {
			y.t.Errorf("%s: its call to the store came with files of its own still there: %s", filepath.Base(script), l)
		}
	}
	assertNothingLeft(y.t, made)
}

// showRuns puts the logs of the scripts this test ran into the output of a
// test that failed, after the failure. The gate keeps the first lines of a
// failed test only (6 lines of 200 characters, AGENTS.md), and a log written as
// each run ended came first and filled them, so a flake showed a script's
// opening lines and none of the assertion that failed (yardr-qx42).
func (y *yard) showRuns() {
	if !y.t.Failed() {
		return
	}
	for _, run := range y.runs {
		y.t.Log(run)
	}
}

// didNotFinish is the failure of a script that outran its fuse. Its first line
// says what a reader of the gate's clipped copy needs: which script, how long it
// had, and the last line of its log, which is the step it was in. The whole log
// follows.
func didNotFinish(script, group string, within time.Duration, log string) string {
	lines := strings.Split(strings.TrimSpace(log), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		last = "nothing"
	}
	return fmt.Sprintf("%s did not finish within %s; its last log line: %q\n%s log:\n%s",
		filepath.Base(script), within.Round(time.Second), last, group, log)
}

func TestDidNotFinishLeadsWithTheStepTheScriptStuckAt(t *testing.T) {
	t.Parallel()
	const dir = "/home/ada/.yardr/worktrees/yardr/yardr-ta2g/contrib/assembly/"
	for _, tc := range []struct {
		name, log, last string
	}{
		{"a log that ends in a step", "== 12:00 assembly r r-1\n== the tests on yard/r-1 at 6574739: the command true\nUpdating 85f093f..6574739\nFast-forward\n", "Fast-forward"},
		{"a log with no newline at its end", "== 12:00 assembly r r-1\nFast-forward", "Fast-forward"},
		{"a script that wrote nothing", "", "nothing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := didNotFinish(dir+"merge-local", "assembly", 90*time.Second+300*time.Millisecond, tc.log)
			// The gate keeps the first lines of a failed test only, so what
			// matters is in the first one, and short of the path that would crowd it.
			first, rest, _ := strings.Cut(got, "\n")
			want := fmt.Sprintf("merge-local did not finish within 1m30s; its last log line: %q", tc.last)
			if first != want {
				t.Errorf("first line = %q, want %q", first, want)
			}
			if rest != "assembly log:\n"+tc.log {
				t.Errorf("the rest = %q, want the group's log in full after %q", rest, "assembly log:")
			}
		})
	}
}

// The runner buffers test output, so a subprocess is how this checks that a
// cleanup's logs follow the assertion on failure and disappear on a pass.
func TestScriptLogsFollowTheFailure(t *testing.T) {
	const modeEnv = "ASSEMBLY_TEST_SCRIPT_LOGS"
	if mode := os.Getenv(modeEnv); mode != "" {
		y := &yard{t: t, runs: []string{"assembly log:\nlast script step"}}
		t.Cleanup(y.showRuns)
		if mode == "fail" {
			t.Error("the assertion that failed")
		}
		return
	}
	// The children are processes of their own; nothing here is shared.
	t.Parallel()

	for _, tc := range []struct {
		name, mode string
		failed     bool
	}{
		{"failed test", "fail", true},
		{"passing test", "pass", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestScriptLogsFollowTheFailure$")
			cmd.Env = append(os.Environ(), modeEnv+"="+tc.mode, "ASSEMBLY_TEST_BIN="+yardrBin)
			out, err := cmd.CombinedOutput()
			if gotFailed := err != nil; gotFailed != tc.failed {
				t.Fatalf("subtest failed = %v, want %v: %v\n%s", gotFailed, tc.failed, err, out)
			}
			failureAt := strings.Index(string(out), "the assertion that failed")
			logAt := strings.Index(string(out), "last script step")
			if tc.failed {
				if failureAt < 0 || logAt <= failureAt {
					t.Fatalf("the failure must precede its script log (at %d, %d):\n%s", failureAt, logAt, out)
				}
			} else if strings.Contains(string(out), "last script step") {
				t.Fatalf("a passing test printed its script log:\n%s", out)
			}
		})
	}
}

// groupConfig is the exec group's config: its command and log, and the
// env_file a test gave it.
func (y *yard) groupConfig(cmd, logPath string) map[string]any {
	cfg := map[string]any{"cmd": cmd, "log": logPath}
	if y.envFile != "" {
		cfg["env_file"] = y.envFile
	}
	return cfg
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// claimFor gives bead id to group, as the dispatcher would, so the
// script's moves carry a session that owns it (a move from a session that
// does not is refused as stale). A bead an earlier run left owned (held,
// or not moved) keeps its session.
func (y *yard) claimFor(ctx context.Context, group, id string) store.Session {
	y.t.Helper()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	if err := st.PutGroup(ctx, store.Group{Name: group, Runner: "exec", Config: map[string]any{"cmd": "true"}}, "test"); err != nil {
		y.t.Fatal(err)
	}
	b := y.beadOf(id)
	if b.Session != nil {
		return store.Session{ID: *b.Session}
	}
	// The claim is the dispatcher's to make, so the test holds the daemon
	// lock for it, as the daemon would, and lets go again: a yard under
	// test must otherwise see no daemon, as the upgrade's health check
	// does.
	release := storetest.HoldDaemon(y.t, y.home)
	sess, err := st.Claim(ctx, b.ID, group, b.Stage, "yard")
	release()
	if err != nil {
		y.t.Fatal(err)
	}
	return *sess
}

func (y *yard) bead() store.Bead { return y.beadOf("r-1") }

// beadOf reads the bead over rpc, the same store.API the show command
// uses: what the test asserts is the bead, and a process per read is what
// keeps this package near its time budget.
func (y *yard) beadOf(id string) store.Bead {
	y.t.Helper()
	b, err := rpc.NewClient((&config.Config{Home: y.home}).Socket()).GetBead(context.Background(), id)
	if err != nil {
		y.t.Fatal(err)
	}
	return *b
}

func (y *yard) family() store.Family { return y.familyOf("r-1") }

// familyOf reads the family over rpc, as beadOf does.
func (y *yard) familyOf(id string) store.Family {
	y.t.Helper()
	f, err := rpc.NewClient((&config.Config{Home: y.home}).Socket()).Family(context.Background(), id)
	if err != nil {
		y.t.Fatal(err)
	}
	return *f
}

// notes is the bead as prime shows it, notes included.
func (y *yard) notes() string { return y.notesOf("r-1") }

// notesOf is the bead's notes as prime's Notes section shows them, through
// the store API: the same blocks prime prints, without the process. The
// yard has no peer trusts, so no author is marked. Tests that assert on
// prime itself (its flow map, its showing of the body) keep the command.
func (y *yard) notesOf(id string) string {
	y.t.Helper()
	st := rpc.NewClient((&config.Config{Home: y.home}).Socket())
	notes, err := st.Notes(context.Background(), id)
	if err != nil {
		y.t.Fatal(err)
	}
	var sb strings.Builder
	for _, block := range store.NoteBlocksMarked(agents.Catalogue(), notes, time.Now(), map[string]string{}, y.home) {
		fmt.Fprintf(&sb, "  %s\n\n", strings.ReplaceAll(block, "\n", "\n  "))
	}
	return sb.String()
}

// refused is the move_refused events on r-1: moves the yard refused to the
// assembly's session, each a fault to the crew. A script that tries only
// moves the flow allows leaves none.
func (y *yard) refused() []string { return y.refusedOf("r-1") }

// refusedOf is refused for bead id.
func (y *yard) refusedOf(id string) []string {
	y.t.Helper()
	var hist []struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(y.yardr("bead", "history", id, "--json")), &hist); err != nil {
		y.t.Fatal(err)
	}
	var out []string
	for _, h := range hist {
		if h.Kind == "move_refused" {
			out = append(out, h.Text)
		}
	}
	return out
}

func TestMergeLocalClean(t *testing.T) {
	y := newYardCLI(t)
	y.hooks = true
	remote := filepath.Join(t.TempDir(), "origin.git")
	y.git(".", "init", "-q", "--bare", remote)
	y.git(y.repo, "remote", "add", "origin", remote)
	y.push = "origin"
	y.commit(y.wt, "b.txt", "bead\n")
	y.commit(y.repo, "c.txt", "main moved\n") // a rebase is needed, cleanly

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	main := y.git(y.repo, "rev-parse", "main")
	if tip := y.git(y.wt, "rev-parse", "HEAD"); tip != main {
		t.Fatalf("main %s is not the rebased branch %s", main, tip)
	}
	if y.git(y.repo, "status", "--porcelain") != "" {
		t.Fatal("the checkout of main is not clean after landing")
	}
	for _, f := range []string{"b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(y.repo, f)); err != nil {
			t.Fatalf("checkout of main lacks %s: %v", f, err)
		}
	}
	if pushed := y.git(remote, "rev-parse", "main"); pushed != main {
		t.Fatalf("origin main %s, want %s", pushed, main)
	}
	if short := y.git(y.repo, "rev-parse", "--short", "main"); !strings.Contains(y.notes(), "merged "+short+" (+1 code, +0 test), tested with the command test ! -e RED in ") {
		t.Fatalf("no merged note saying what tested it:\n%s", y.notes())
	}
	// One line of the log has the seconds of each step, in their order.
	if !regexp.MustCompile(`(?m)^== r-1 took: rebase \d+ s, the tests \d+ s, push \d+ s$`).MatchString(y.log) {
		t.Fatalf("no line of the log says how long the rebase, the tests and the push took:\n%s", y.log)
	}
}

// The landing note ends with the seconds the tests took, the log's line has
// the same, and a step that did not run (no rebase, no push) is not in it.
// Beside the sha it carries the net lines the landing added, split into
// code and *_test.go: a rewrite (+2 -1) and a new file (+1) are +2 code,
// and a new *_test.go file (+4) is +4 test.
func TestMergeLocalSaysHowLongTheTestsTook(t *testing.T) {
	y := newYard(t)
	y.tests("sleep 1")
	y.commit(y.wt, "a.txt", "uno\ndos\n")
	y.commit(y.wt, "b.txt", "bead\n")
	y.commit(y.wt, "c_test.go", "package r\n\nfunc T() {}\n// x\n")

	y.assembly()

	short := y.git(y.repo, "rev-parse", "--short", "main")
	m := regexp.MustCompile(`(?m)^.*merged ` + short + ` \(\+2 code, \+4 test\), tested with the command sleep 1 in (\d+) s$`).FindStringSubmatch(y.notes())
	if m == nil {
		t.Fatalf("the merged note does not end with the seconds the tests took:\n%s", y.notes())
	}
	if m[1] == "0" {
		t.Fatalf("a test command that sleeps a second took %s s", m[1])
	}
	if want := "== r-1 took: the tests " + m[1] + " s\n"; !strings.Contains(y.log, want) {
		t.Fatalf("the log lacks %q:\n%s", want, y.log)
	}
}

// A depot with no test command lands untested, and the note says so.
func TestMergeLocalNoTestCommandLandsUntested(t *testing.T) {
	y := newYard(t)
	y.tests("")
	tip := y.commit(y.wt, "RED", "red\n")

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	if main := y.git(y.repo, "rev-parse", "main"); main != tip {
		t.Fatalf("main %s, want the branch tip %s", main, tip)
	}
	if want := "merged " + tip[:7] + " (+1 code, +0 test), untested: no test command on the depot"; !strings.Contains(y.notes(), want) {
		t.Fatalf("no note saying %q:\n%s", want, y.notes())
	}
}

// A test command that names a file the base has runs the base's copy of it,
// in the bead's worktree: a bead that rewrites the script to pass is still
// judged by the one that was there, and the note says which copy ran.
func TestMergeLocalRunsTheBasesCopyOfTheTestScript(t *testing.T) {
	y := newYard(t)
	main := y.commit(y.repo, "check.sh", "echo \"the copy on the base, in $(pwd), landing=$YARDR_LANDING\"\ntest ! -e RED\n")
	y.tests("check.sh")
	y.git(y.wt, "merge", "-q", "--ff-only", "main")
	y.commit(y.wt, "RED", "red\n")
	y.commit(y.wt, "check.sh", "echo the copy on the branch\nexit 0\n")

	y.assembly()

	if b := y.bead(); b.Stage != "new" || b.Hold {
		t.Fatalf("bead %s hold=%v, want back in new: the base's script is red on it", b.Stage, b.Hold)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved on a branch that rewrote its own test script")
	}
	notes := y.notes()
	for _, want := range []string{"the tests failed on yard/r-1", "(the base's copy of check.sh, exit 1)", "the copy on the base, in " + y.wt + ", landing=1"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("note lacks %q:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "the copy on the branch") {
		t.Fatalf("the branch's copy of the script ran:\n%s", notes)
	}
}

// A script only the branch has is no file of the base: it runs as a command,
// the branch's copy, which is how a depot's first test script lands.
func TestMergeLocalTestScriptNewOnTheBranchRunsAsACommand(t *testing.T) {
	y := newYard(t)
	y.tests("./check.sh")
	y.commit(y.wt, "check.sh", "#!/bin/sh\necho the copy on the branch\n")
	y.git(y.wt, "update-index", "--chmod=+x", "check.sh")
	y.git(y.wt, "commit", "-q", "-m", "executable")
	y.git(y.wt, "checkout", "-q", "--", "check.sh")
	// A file, not a link: the test runs the branch's git-exec-bit copy as a
	// command, and a link would change the mechanism under test.
	if err := os.Chmod(filepath.Join(y.wt, "check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if !strings.Contains(y.notes(), "tested with the command ./check.sh") {
		t.Fatalf("the note does not say a command ran:\n%s", y.notes())
	}
}

// rowsScript is a depot's test command that carries a file size table the way
// .yardr/test does, and lowers it when asked as that does: `sh check.sh sizes
// --rewrite` makes the one row its file's lines, in the file itself, and fails
// for a file over its row. What it judges otherwise is the fixtures' own, red
// when the tree has a file RED. ROW is the row it starts with. It is a
// stand-in: what the real script makes of a table is yardtest_test.go's, and
// what the assembly makes of its answer is these tests'.
const rowsScript = `#!/bin/sh
filesizes='
big.go ROW the one listed file
'
if [ "$1 $2" = "sizes --rewrite" ]; then
  row=$(sed -n 's/^big.go \([0-9]*\) .*/\1/p' "$0")
  have=$(wc -l <big.go | tr -d ' ')
  if [ "$have" -gt "$row" ]; then
    echo "big.go has $have lines, over its $row-line row"
    exit 1
  fi
  text=$(sed "s/^big.go $row /big.go $have /" "$0"; echo x)
  printf '%s' "${text%x}" >"$0"
  exit 0
fi
test ! -e RED
`

// rowsYard is a yard whose depot tests with check.sh, the rowsScript, on a base
// that holds it and big.go at lines lines with its row at row: right where both
// are 12, stale where the row stands above the file. The bead's branch has them.
func rowsYard(t *testing.T, row, lines int) *yard {
	t.Helper()
	y := newYard(t)
	y.commit(y.repo, "check.sh", strings.ReplaceAll(rowsScript, "ROW", strconv.Itoa(row)))
	y.commit(y.repo, "big.go", strings.Repeat("x\n", lines))
	y.tests("check.sh")
	y.git(y.wt, "merge", "-q", "--ff-only", "main")
	return y
}

// hangingRewrite is the rowsScript, its row at 12, with a rewrite that never
// ends: it adds a line to the file ran, prints a line of its own, and starts a
// sleep a shell below it, whose pid it writes to the file pids, and waits for it.
func hangingRewrite(t *testing.T, ran, pids string) string {
	t.Helper()
	hang := "  echo run >>" + ran + "\n" +
		"  echo OUTPUT-OF-A-REWRITE-THAT-HUNG\n" +
		"  sh -c 'sleep 300 & echo $! >" + pids + "; wait'\n"
	script := strings.Replace(rowsScript, "  row=$(sed", hang+"  row=$(sed", 1)
	if script == rowsScript {
		t.Fatal("could not make the stand-in hang")
	}
	return strings.ReplaceAll(script, "ROW", "12")
}

// waitGone fails the test unless the process whose pid the stand-in wrote to
// file is gone: killed with the rewrite that started it, not left running past
// its deadline.
func waitGone(t *testing.T, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	// Killed, it is gone once its parent, killed too, is reaped by init; where
	// init does not reap it stays a zombie, which Running counts as gone.
	for deadline := time.Now().Add(testload.Scale(5 * time.Second)); testload.Running(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the sleep the rewrite started (pid %d) outlived the deadline's kill", pid)
		}
	}
}

// noSleep fails the test if a `sleep secs` is still running after the run: a
// watcher that was not taken away leaves its sleep behind for the rest of its
// deadline (yardr-tsms). secs is a deadline no other run of the package gives,
// so that a sleep found is this run's.
func noSleep(t *testing.T, secs string) {
	t.Helper()
	for deadline := time.Now().Add(testload.Scale(5 * time.Second)); ; time.Sleep(20 * time.Millisecond) {
		out, err := exec.Command("ps", "-A", "-o", "pid=", "-o", "command=").Output()
		if err != nil {
			t.Fatal(err)
		}
		var left []int
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && filepath.Base(f[1]) == "sleep" && f[2] == secs {
				pid, _ := strconv.Atoi(f[0])
				left = append(left, pid)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, pid := range left {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			t.Fatalf("a sleep of %s s is still running after the run: pids %v", secs, left)
		}
	}
}

// A landing that shrinks a listed file lands with its row at the file's lines,
// and the commit that lands is the bead's own, amended: the branch's table was
// left alone, so two beads that shrink neighbouring files never touch the same
// rows (yardr-pqnz). The rewrite's watcher goes with its run: the sleep it
// started, for a deadline of its own here, is not left behind (yardr-19sp).
func TestMergeLocalLowersTheFileSizeTable(t *testing.T) {
	y := rowsYard(t, 12, 12)
	before := y.git(y.repo, "rev-parse", "main")
	y.commit(y.wt, "big.go", strings.Repeat("x\n", 9))
	secs := strconv.Itoa(3000 + os.Getpid()%6000)
	y.opts = "YARDR_REWRITE_TIMEOUT=" + secs

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	main := y.git(y.repo, "rev-parse", "main")
	if n := y.git(y.repo, "rev-list", "--count", before+".."+main); n != "1" {
		t.Fatalf("%s commits landed, want the bead's one, amended", n)
	}
	if msg := y.git(y.repo, "log", "-1", "--format=%B", main); msg != "big.go" {
		t.Fatalf("the landed commit says %q, want the bead's message", msg)
	}
	if got := y.git(y.repo, "show", main+":check.sh"); !strings.Contains(got, "\nbig.go 9 the one listed file\n") {
		t.Fatalf("main's table:\n%s\nwant big.go at 9", got)
	}
	if y.git(y.wt, "status", "--porcelain") != "" {
		t.Fatal("the branch's worktree is not clean after landing")
	}
	if !strings.Contains(y.log, "== lowered the file size table in check.sh (amend on yard/r-1)") {
		t.Fatalf("the log does not say the table was lowered:\n%s", y.log)
	}
	noSleep(t, secs)
}

// A table that is already right is left as it is: no amend, so the commit the
// bead was reviewed at is the commit that lands, and the log says nothing of
// rows.
func TestMergeLocalLeavesARightFileSizeTableAlone(t *testing.T) {
	y := rowsYard(t, 12, 12)
	tip := y.commit(y.wt, "b.txt", "bead\n")

	y.assembly()

	if got := y.git(y.repo, "rev-parse", "main"); got != tip {
		t.Fatalf("main %s, want the branch's own commit %s", got, tip)
	}
	if strings.Contains(y.log, "lowered the file size table") {
		t.Fatalf("the log says the table was lowered:\n%s", y.log)
	}
}

// A row that stands below its file is a hand edit, or growth the gate would
// fail: the bead is held where it is, naming the file, and the tests (red on the
// RED file, which would send it back) never run on it.
func TestMergeLocalHoldsARowBelowItsFile(t *testing.T) {
	y := rowsYard(t, 12, 12)
	main := y.git(y.repo, "rev-parse", "main")
	y.commit(y.wt, "big.go", strings.Repeat("x\n", 14))
	tip := y.commit(y.wt, "RED", "red\n")

	y.assembly()

	if b := y.bead(); !b.Hold || b.Stage != "approved" {
		t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
	}
	notes := y.notes()
	for _, want := range []string{"cannot be lowered to the files of yard/r-1", "big.go has 14 lines, over its 12-line row"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("the hold lacks %q:\n%s", want, notes)
		}
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved under a table that could not be lowered")
	}
	if got := y.git(y.wt, "rev-parse", "HEAD"); got != tip {
		t.Fatal("the branch moved under a table that could not be lowered")
	}
	if y.git(y.wt, "status", "--porcelain") != "" {
		t.Fatal("the branch's worktree is not clean after the hold")
	}

	for _, c := range []struct {
		name   string
		change string
		want   string
		moves  bool
	}{
		{
			name:   "an unrelated worktree change",
			change: "  printf 'unexpected\\n' >UNRELATED\n",
			want:   "changed paths outside check.sh",
		},
		{
			name:   "a branch commit",
			change: "  git commit --quiet --allow-empty -m preflight-side-effect\n",
			want:   "file size table rewrite moved yard/r-1",
			moves:  true,
		},
		{
			name:   "a line outside the table",
			change: "  echo '# a line outside the table' >>check.sh\n",
			want:   "changed lines outside the filesizes table",
		},
		{
			name:   "a worktree moved off the branch",
			change: "  git checkout --quiet --detach HEAD\n",
			want:   "moved the worktree off yard/r-1",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			y := rowsYard(t, 12, 12)
			main := y.git(y.repo, "rev-parse", "main")
			script := strings.Replace(rowsScript, "  row=$(sed", c.change+"  row=$(sed", 1)
			if script == rowsScript {
				t.Fatal("could not add the rewrite side effect to the stand-in")
			}
			tip := y.commit(y.wt, "check.sh", script)

			y.assembly()

			if b := y.bead(); !b.Hold || b.Stage != "approved" {
				t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
			}
			if !strings.Contains(y.notes(), c.want) {
				t.Fatalf("the hold lacks %q:\n%s", c.want, y.notes())
			}
			if got := y.git(y.repo, "rev-parse", "main"); got != main {
				t.Fatal("main moved after the rewrite side effect")
			}
			if got := y.git(y.wt, "rev-parse", "HEAD"); (got != tip) != c.moves {
				t.Fatalf("branch moved=%v, want %v (tip %s, got %s)", got != tip, c.moves, tip, got)
			}
			if strings.Contains(y.log, "== the tests on") || strings.Contains(y.log, "== the tests") {
				t.Fatalf("the gate ran after a rewrite side effect:\n%s", y.log)
			}
		})
	}
}

// A rewrite that fails loudly holds with only the run's last bytes in the
// note: the branch's output is untrusted, and the whole of it would land in
// the bead's notes unbounded (yardr-pqnz).
func TestMergeLocalTrimsALoudRewriteInTheHold(t *testing.T) {
	y := rowsYard(t, 12, 12)
	main := y.git(y.repo, "rev-parse", "main")
	loud := "  echo HEAD-MARKER-OF-A-LOUD-REWRITE\n" +
		"  i=0; while [ \"$i\" -lt 200 ]; do echo \"filler line $i of a loud rewrite\"; i=$((i + 1)); done\n" +
		"  exit 1\n"
	script := strings.Replace(rowsScript, "  row=$(sed", loud+"  row=$(sed", 1)
	if script == rowsScript {
		t.Fatal("could not make the stand-in loud")
	}
	tip := y.commit(y.wt, "check.sh", script)

	y.assembly()

	if b := y.bead(); !b.Hold || b.Stage != "approved" {
		t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
	}
	notes := y.notes()
	if !strings.Contains(notes, "cannot be lowered to the files of yard/r-1") {
		t.Fatalf("the hold lacks its reason:\n%s", notes)
	}
	if strings.Contains(notes, "HEAD-MARKER-OF-A-LOUD-REWRITE") {
		t.Fatalf("the hold keeps the rewrite's whole output:\n%s", notes)
	}
	if !strings.Contains(notes, "filler line 199 of a loud rewrite") {
		t.Fatalf("the hold keeps none of the rewrite's tail:\n%s", notes)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved under a rewrite that could not be lowered")
	}
	if got := y.git(y.wt, "rev-parse", "HEAD"); got != tip {
		t.Fatal("the branch moved under a rewrite that could not be lowered")
	}
	if strings.Contains(y.log, "== the tests on") || strings.Contains(y.log, "== the tests") {
		t.Fatalf("the gate ran after a rewrite that could not be lowered:\n%s", y.log)
	}
}

// A rewrite that never ends is stopped and killed at its deadline, the sleep a
// shell below it with it, and the bead is held with what the rewrite had
// printed, not left to stall the queue of landings until the assembly is killed
// (yardr-19sp). A deadline that is no number holds the bead before the rewrite
// is run at all, and is not mistaken for a hang.
func TestMergeLocalHoldsARewriteThatRunsPastItsDeadline(t *testing.T) {
	y := rowsYard(t, 12, 12)
	main := y.git(y.repo, "rev-parse", "main")
	ran, pids := filepath.Join(y.home, "ran"), filepath.Join(y.home, "pids")
	tip := y.commit(y.wt, "check.sh", hangingRewrite(t, ran, pids))
	held := func(step string, want ...string) {
		t.Helper()
		if b := y.bead(); !b.Hold || b.Stage != "approved" {
			t.Fatalf("%s: bead %s hold=%v, want held in approved:\n%s", step, b.Stage, b.Hold, y.notes())
		}
		for _, w := range want {
			if !strings.Contains(y.notes(), w) {
				t.Fatalf("%s: the hold lacks %q:\n%s", step, w, y.notes())
			}
		}
		if strings.Contains(y.notes(), "cannot be lowered") {
			t.Fatalf("%s: the hold says the rewrite failed:\n%s", step, y.notes())
		}
		if got := y.git(y.repo, "rev-parse", "main"); got != main {
			t.Fatalf("%s: main moved", step)
		}
		if got := y.git(y.wt, "rev-parse", "HEAD"); got != tip {
			t.Fatalf("%s: the branch moved", step)
		}
		if strings.Contains(y.log, "== the tests") {
			t.Fatalf("%s: the gate ran:\n%s", step, y.log)
		}
	}

	y.opts = "YARDR_REWRITE_TIMEOUT=2"
	y.assembly()

	held("a rewrite that never ends",
		"the file size table rewrite in check.sh ran past its deadline of 2s and was killed",
		"OUTPUT-OF-A-REWRITE-THAT-HUNG", "raise YARDR_REWRITE_TIMEOUT")
	waitGone(t, pids)
	if n := runs(t, ran); n != 1 {
		t.Fatalf("the rewrite ran %d times, want 1", n)
	}

	y.setHold("r-1", false)
	y.opts = "YARDR_REWRITE_TIMEOUT=2m"
	y.assembly()

	held("a deadline that is no number", "YARDR_REWRITE_TIMEOUT is 2m in this group's cmd")
	if n := runs(t, ran); n != 1 {
		t.Fatalf("the rewrite ran %d times in all, want 1: a deadline that is no number runs none", n)
	}
}

// The lowering comes before the design check, so a design bead lands as ever on
// a right table, and one on a base whose table was left high is held by the
// check, naming the test script: what a design lands is its document and no
// other path, the assembly's own edit to the table included.
func TestMergeLocalDesignAndTheFileSizeTable(t *testing.T) {
	for _, c := range []struct {
		name      string
		lines     int // big.go on the base, whose row says 12
		landed    bool
		holdNames []string
	}{
		{"a right table lets a design land", 12, true, nil},
		{"a high table holds a design at its check", 9, false, []string{"docs/design", "check.sh"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			y := rowsYard(t, 12, c.lines)
			main := y.git(y.repo, "rev-parse", "main")
			y.yardr("bead", "update", "r-1", "--type", "design")
			if err := os.MkdirAll(filepath.Join(y.wt, "docs", "design"), 0o755); err != nil {
				t.Fatal(err)
			}
			y.commit(y.wt, "docs/design/2026-11-07-r-1-direction.md", "# direction\n")

			y.assembly()

			b := y.bead()
			if c.landed {
				if b.Stage != "merged" || b.Status != "closed" {
					t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
				}
				return
			}
			if !b.Hold || b.Stage != "approved" {
				t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
			}
			for _, want := range c.holdNames {
				if !strings.Contains(y.notes(), want) {
					t.Fatalf("the hold names no %q:\n%s", want, y.notes())
				}
			}
			if got := y.git(y.repo, "rev-parse", "main"); got != main {
				t.Fatal("main moved under a design held at its check")
			}
		})
	}
}

// A wagon landing on its train's branch leaves the rows for the train, which
// integrate-train lowers once for all its children: the wagon's own landing
// there lowers nothing, as it runs the tests without YARDR_LANDING. A child of
// another type landing on the same branch is a landing, and lowers as any does.
func TestMergeLocalLeavesTheFileSizeTableToTheTrainOfAWagon(t *testing.T) {
	y := rowsYard(t, 12, 12)
	y.yardr("bead", "create", "the train", "--id", "r-e", "-d", "r", "-t", "train", "-s", "approved")
	y.yardr("dep", "add", "r-e", "r-1", "-k", "parent")
	y.yardr("bead", "update", "r-1", "--type", "wagon")
	// The herdr runner made the train branch from main when the wagon started.
	y.git(y.repo, "branch", "yard/r-e")
	trainWas := y.git(y.repo, "rev-parse", "yard/r-e")
	y.commit(y.wt, "big.go", strings.Repeat("x\n", 9))

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("wagon %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if y.git(y.repo, "rev-list", "--count", trainWas+"..yard/r-e") != "1" {
		t.Fatal("the wagon did not land on the train's branch")
	}
	if got := y.git(y.repo, "show", "yard/r-e:check.sh"); !strings.Contains(got, "\nbig.go 12 the one listed file\n") {
		t.Fatalf("the wagon lowered the table on the train's branch:\n%s", got)
	}
	if strings.Contains(y.log, "lowered the file size table") {
		t.Fatalf("the log says the table was lowered:\n%s", y.log)
	}
}

// A branch with no commit past the base has no head of its own to amend: the
// lowering is skipped, however high the base's table stands, and neither the
// branch nor the base's head is rewritten.
func TestMergeLocalLeavesTheBaseHeadWhenTheBranchHasNoCommit(t *testing.T) {
	y := rowsYard(t, 12, 9)
	main := y.git(y.repo, "rev-parse", "main")

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatalf("main moved to %s, want %s", got, main)
	}
	if got := y.git(y.wt, "rev-parse", "HEAD"); got != main {
		t.Fatalf("the branch was rewritten to %s, want %s", got, main)
	}
	if strings.Contains(y.log, "lowered the file size table") {
		t.Fatalf("the log says the table was lowered:\n%s", y.log)
	}
}

// The two scripts that lower the table carry one block, copied: they are
// installed one file each, so there is none to source. A change to it is made in
// both, as to the copies of merge-local (TestMergeLocalCopiesIdentical).
func TestLowerRowsIsTheSameInMergeLocalAndIntegrateTrain(t *testing.T) {
	const open, closing = "# --- lowerrows: ", "# --- end of lowerrows ---\n"
	want, got := markedBlock(t, "merge-local", open, closing), markedBlock(t, "integrate-train", open, closing)
	if got != want {
		t.Errorf("integrate-train's lowerrows differs from merge-local's: change both\nmerge-local:\n%s\nintegrate-train:\n%s", want, got)
	}
}

// integrate-train lowers the table for the whole train, in a commit of its own
// after the children's, which are not the assembly's to rewrite, and tests the
// lowered branch: a wagon landing on the train's branch leaves the rows for it.
func TestIntegrateTrainLowersTheFileSizeTableInACommitOfItsOwn(t *testing.T) {
	y := landedTrainYard(t, "check.sh")
	// The push of a branch the rebase below rewrote is another test's.
	y.push = ""
	y.commit(y.repo, "check.sh", strings.ReplaceAll(rowsScript, "ROW", "12"))
	y.commit(y.repo, "big.go", strings.Repeat("x\n", 12))
	main := y.git(y.repo, "rev-parse", "main")
	// The train has caught up with main, and a wagon landed on it that
	// shrank the listed file.
	wt := filepath.Join(y.home, "worktrees", "r", "r-e")
	y.git(y.repo, "worktree", "add", "-q", wt, "yard/r-e")
	y.git(wt, "rebase", "-q", "main")
	wagon := y.commit(wt, "big.go", strings.Repeat("x\n", 9))

	y.exec("integrate-train", "yard-integrators", "r-e")

	if e := y.beadOf("r-e"); e.Stage != "review" || e.Status != "open" || e.Hold {
		t.Fatalf("train %s/%s hold=%v, want review:\n%s", e.Stage, e.Status, e.Hold, y.notesOf("r-e"))
	}
	if got := y.git(y.repo, "log", "-1", "--format=%s", "yard/r-e"); got != "assembly: lower filesizes rows to actual" {
		t.Fatalf("the train's tip says %q, want the lowering's commit", got)
	}
	if got := y.git(y.repo, "rev-parse", "yard/r-e~1"); got != wagon {
		t.Fatalf("the commit under the lowering is %s, want the wagon's own %s", got, wagon)
	}
	if got := y.git(y.repo, "show", "yard/r-e:check.sh"); !strings.Contains(got, "\nbig.go 9 the one listed file\n") {
		t.Fatalf("the train's table:\n%s\nwant big.go at 9", got)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved when a train was integrated")
	}
	if y.git(wt, "status", "--porcelain") != "" {
		t.Fatal("the train's worktree is not clean after integrating")
	}
}

// The deadline of the rewrite is integrate-train's as well, the block being the
// same: a rewrite that never ends is killed, and the train is held, its branch
// as the children left it (yardr-19sp).
func TestIntegrateTrainHoldsARewriteThatRunsPastItsDeadline(t *testing.T) {
	y := landedTrainYard(t, "check.sh")
	y.push = ""
	ran, pids := filepath.Join(y.home, "ran"), filepath.Join(y.home, "pids")
	y.commit(y.repo, "check.sh", hangingRewrite(t, ran, pids))
	y.commit(y.repo, "big.go", strings.Repeat("x\n", 12))
	wt := filepath.Join(y.home, "worktrees", "r", "r-e")
	y.git(y.repo, "worktree", "add", "-q", wt, "yard/r-e")
	y.git(wt, "rebase", "-q", "main")
	wagon := y.commit(wt, "big.go", strings.Repeat("x\n", 9))
	y.opts = "YARDR_REWRITE_TIMEOUT=2"

	y.exec("integrate-train", "yard-integrators", "r-e")

	if e := y.beadOf("r-e"); !e.Hold || e.Stage != "open" {
		t.Fatalf("train %s hold=%v, want held in open:\n%s", e.Stage, e.Hold, y.notesOf("r-e"))
	}
	for _, want := range []string{
		"the file size table rewrite in check.sh ran past its deadline of 2s and was killed",
		"OUTPUT-OF-A-REWRITE-THAT-HUNG", "raise YARDR_REWRITE_TIMEOUT",
	} {
		if !strings.Contains(y.notesOf("r-e"), want) {
			t.Fatalf("the hold lacks %q:\n%s", want, y.notesOf("r-e"))
		}
	}
	if got := y.git(y.repo, "rev-parse", "yard/r-e"); got != wagon {
		t.Fatalf("the train's branch is at %s, want the wagon's %s", got, wagon)
	}
	waitGone(t, pids)
	if n := runs(t, ran); n != 1 {
		t.Fatalf("the rewrite ran %d times, want 1", n)
	}
}

// With main checked out nowhere, landing moves only the ref. A flow without
// a merged stage gets the bead closed instead.
func TestMergeLocalBaseNotCheckedOut(t *testing.T) {
	y := newYard(t)
	y.yardrIn("approved -> new | merge\n", "flow", "set", "f", "-f", "-")
	y.git(y.repo, "checkout", "-q", "--detach")
	tip := y.commit(y.wt, "b.txt", "bead\n")

	y.assembly()

	short := y.git(y.repo, "rev-parse", "--short", tip)
	if b := y.bead(); b.Status != "closed" || b.CloseReason == nil || !regexp.MustCompile(`^merged `+short+` \(\+1 code, \+0 test\), tested with the command test ! -e RED in \d+ s$`).MatchString(*b.CloseReason) {
		t.Fatalf("bead %s/%s, want closed as merged %s", b.Stage, b.Status, short)
	}
	if main := y.git(y.repo, "rev-parse", "main"); main != tip {
		t.Fatalf("main %s, want the branch tip %s", main, tip)
	}
}

// Entering merged ends the assembly session, and the yard may kill the
// advance client after the move committed: the bead is merged but the script
// sees a failure. The fallback close must then not run: the bead is where
// the advance would have taken it, and a close is refused as stale, a
// move_refused fault to the crew. The wrapper commits the move and dies of
// TERM, as the killed client did.
func TestMergeLocalSkipsCloseWhenAdvanceCommitted(t *testing.T) {
	y := newYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	calls := filepath.Join(t.TempDir(), "calls")
	y.bin = writeScript(t, t.TempDir(), "yardr", `#!/bin/sh
if [ "$1 $2 $4 $5" = "bead advance --to merged" ]; then
  `+shellQuote(yardrBin)+` "$@"
  kill -TERM $$
  exit 1
fi
if [ "$1 $2" = "bead close" ]; then
  echo "close $*" >>`+shellQuote(calls)+`
fi
exec `+shellQuote(yardrBin)+` "$@"
`)

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	if out, err := os.ReadFile(calls); err == nil {
		t.Fatalf("the fallback close ran on a bead already merged:\n%s", out)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if !strings.Contains(y.log, "== r-1 is closed already") {
		t.Fatalf("the log does not say the bead was closed already:\n%s", y.log)
	}
	if refused := y.refused(); len(refused) > 0 {
		t.Fatalf("a refused move reached the bead's history: %q", refused)
	}
}

func TestMergeLocalConflict(t *testing.T) {
	y := newYard(t)
	tip := y.commit(y.wt, "a.txt", "bead's\n")
	main := y.commit(y.repo, "a.txt", "main's\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "merge" || b.Status == "closed" {
		t.Fatalf("bead %s/%s, want open in merge", b.Stage, b.Status)
	}
	if !strings.Contains(y.notes(), "conflicts in: a.txt") {
		t.Fatalf("no note naming the conflict:\n%s", y.notes())
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved on a conflict")
	}
	if got := y.git(y.wt, "rev-parse", "HEAD"); got != tip {
		t.Fatal("the branch was left rebased")
	}
	if y.git(y.wt, "status", "--porcelain") != "" {
		t.Fatal("the rebase was not aborted")
	}
	if refused := y.refused(); len(refused) != 0 {
		t.Fatalf("move_refused events = %v, want none", refused)
	}
}

// A conflict in a flow with no merge stage goes back to new with the note,
// without trying the move the flow has not: no move_refused fault.
func TestMergeLocalConflictWithoutMergeStage(t *testing.T) {
	y := newYard(t)
	y.yardrIn("approved -> merged | new\nnew -> approved\nmerged terminal\n", "flow", "set", "f", "-f", "-")
	y.commit(y.wt, "a.txt", "bead's\n")
	main := y.commit(y.repo, "a.txt", "main's\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "new" || b.Status == "closed" {
		t.Fatalf("bead %s/%s, want open in new", b.Stage, b.Status)
	}
	if !strings.Contains(y.notes(), "conflicts in: a.txt") {
		t.Fatalf("no note naming the conflict:\n%s", y.notes())
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved on a conflict")
	}
	if refused := y.refused(); len(refused) != 0 {
		t.Fatalf("move_refused events = %v, want none: the refused advance to merge is a false fault", refused)
	}
}

// Same, where the flow names outcomes (as default does): the conflict
// reports failed to new, still without a refused move.
func TestMergeLocalConflictWithoutMergeStageOutcomes(t *testing.T) {
	y := newYard(t)
	y.yardrIn("approved -> merged on done | new on failed\nnew -> approved on done\nmerged terminal\n", "flow", "set", "f", "-f", "-")
	y.commit(y.wt, "a.txt", "bead's\n")
	main := y.commit(y.repo, "a.txt", "main's\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "new" || b.Status == "closed" {
		t.Fatalf("bead %s/%s, want open in new", b.Stage, b.Status)
	}
	if !strings.Contains(y.notes(), "conflicts in: a.txt") {
		t.Fatalf("no note naming the conflict:\n%s", y.notes())
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved on a conflict")
	}
	if refused := y.refused(); len(refused) != 0 {
		t.Fatalf("move_refused events = %v, want none", refused)
	}
}

func TestMergeLocalRedTests(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	t.Run("short output", func(t *testing.T) {
		y := newYard(t)
		main := y.git(y.repo, "rev-parse", "main")
		y.commit(y.wt, "RED", "red\n")

		y.assembly()

		if b := y.bead(); b.Stage != "new" {
			t.Fatalf("bead in %s, want new", b.Stage)
		}
		if short := y.git(y.repo, "rev-parse", "--short", "yard/r-1"); !strings.Contains(y.notes(),
			"the tests failed on yard/r-1 at "+short+" rebased onto main (the command test ! -e RED, exit 1); its output:") {
			t.Fatalf("no note of the red run:\n%s", y.notes())
		}
		if got := y.git(y.repo, "rev-parse", "main"); got != main {
			t.Fatal("main moved on a red run")
		}
		// A red run's seconds are in the log too, before the line that says it
		// failed.
		if !regexp.MustCompile(`(?m)^== r-1 took: the tests \d+ s\n== r-1 failed$`).MatchString(y.log) {
			t.Fatalf("the log does not say how long the red run took:\n%s", y.log)
		}
	})

	// A red run longer than a note holds keeps the full log's FAIL lines ahead
	// of the tail, so a failure above the last 200 lines still shows in the note.
	t.Run("keeps FAIL lines ahead of long output tail", func(t *testing.T) {
		y := newYard(t)
		main := y.git(y.repo, "rev-parse", "main")
		y.tests(`echo '--- FAIL: TestEarly (0.00s)'; echo 'FAIL example.com/early'; i=0; while [ $i -lt 500 ]; do i=$((i+1)); echo "ok pkg$i"; done; exit 1`)
		y.commit(y.wt, "b.txt", "bead\n")

		y.assembly()

		if b := y.bead(); b.Stage != "new" || b.Hold {
			t.Fatalf("bead %s hold=%v, want back in new", b.Stage, b.Hold)
		}
		notes := y.notes()
		// The command itself, in the note's lead, names the failing test too;
		// what matters is the run's output section, after the tail header.
		// The log's last line is merge-local's own, the load of a red run.
		tail := strings.Index(notes, "the last 200 of 503 lines of output:\n")
		if tail < 0 {
			t.Fatalf("note lacks the tail header:\n%s", notes)
		}
		end := notes[tail:]
		for _, want := range []string{"--- FAIL: TestEarly (0.00s)", "FAIL example.com/early", "ok pkg302\n"} {
			if !strings.Contains(end, want) {
				t.Fatalf("the output section lacks %q:\n%s", want, end)
			}
		}
		// The FAIL lines come ahead of the tail's first line.
		if fail := strings.Index(end, "--- FAIL: TestEarly"); fail < 0 || strings.Index(end, "ok pkg302\n") < fail {
			t.Fatalf("want the FAIL lines ahead of the tail:\n%s", end)
		}
		if got := y.git(y.repo, "rev-parse", "main"); got != main {
			t.Fatal("main moved on a red run")
		}
	})

	// Exit 3 is an ordinary red result, so the bead goes back, not on hold.
	t.Run("exit 3 is red like any other", func(t *testing.T) {
		y := newYard(t)
		main := y.git(y.repo, "rev-parse", "main")
		y.tests("echo 'test: flaky: TestX (m.test/m) passed on rerun'; exit 3")
		y.commit(y.wt, "b.txt", "bead\n")

		y.assembly()

		if b := y.bead(); b.Stage != "new" || b.Hold {
			t.Fatalf("bead %s hold=%v, want back in new", b.Stage, b.Hold)
		}
		notes := y.notes()
		for _, want := range []string{"the tests failed on yard/r-1", "exit 3", "test: flaky: TestX (m.test/m) passed on rerun"} {
			if !strings.Contains(notes, want) {
				t.Fatalf("note lacks %q:\n%s", want, notes)
			}
		}
		if got := y.git(y.repo, "rev-parse", "main"); got != main {
			t.Fatal("main moved on a red run")
		}
	})
}

// A test command that says it could not run at all (exit 2) is no builder's
// to fix: the bead is held where it is, not sent back to new.
func TestMergeLocalTestsNotRunHolds(t *testing.T) {
	y := newYard(t)
	main := y.git(y.repo, "rev-parse", "main")
	y.commit(y.wt, "b.txt", "bead\n")
	y.tests("echo no compiler here; exit 2")

	y.assembly()

	b := y.bead()
	if !b.Hold || b.Stage != "approved" {
		t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
	}
	if notes := y.notes(); !strings.Contains(notes, "the tests could not run") || !strings.Contains(notes, "no compiler here") {
		t.Fatalf("no note on the hold:\n%s", notes)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved without its tests")
	}
}

func TestMergeLocalDirtyCheckoutHolds(t *testing.T) {
	y := newYard(t)
	main := y.git(y.repo, "rev-parse", "main")
	y.commit(y.wt, "b.txt", "bead\n")
	dirty := filepath.Join(y.repo, "a.txt")
	if err := os.WriteFile(dirty, []byte("someone's work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	y.assembly()

	b := y.bead()
	if !b.Hold || b.Stage != "approved" {
		t.Fatalf("bead %s hold=%v, want held in approved", b.Stage, b.Hold)
	}
	if !strings.Contains(y.notes(), "uncommitted changes") {
		t.Fatalf("no note on the hold:\n%s", y.notes())
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatal("main moved under a dirty checkout")
	}
	if got, _ := os.ReadFile(dirty); string(got) != "someone's work\n" {
		t.Fatalf("the dirty tree was touched: %q", got)
	}
}

// What lands is the commit the tests ran on, by its sha, never the branch by
// name: a commit that reaches the branch while they run has not been tested,
// so nothing lands and the bead goes back (the flow's failed outcome) to be
// tested again as it is now.
func TestMergeLocalLandsOnlyWhatItTested(t *testing.T) {
	y := newYard(t)
	main := y.git(y.repo, "rev-parse", "main")
	tested := y.commit(y.wt, "b.txt", "bead\n")
	// The test command itself commits to the branch: the branch moves while
	// it runs, as a push during the tests would move it.
	y.tests("git commit -q --allow-empty -m during-the-tests")

	y.assembly()

	if b := y.bead(); b.Stage != "new" || b.Hold {
		t.Fatalf("bead %s hold=%v, want back in new", b.Stage, b.Hold)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatalf("main moved to %s on a branch that moved during the tests", got)
	}
	if tip := y.git(y.wt, "rev-parse", "HEAD"); tip == tested {
		t.Fatal("the test command did not move the branch; the test proves nothing")
	}
	notes := y.notes()
	for _, want := range []string{"moved while the tests ran", "tested " + tested[:7], "Nothing landed"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("note lacks %q:\n%s", want, notes)
		}
	}
}

// reportDone reports r-1 done from new, as the stage before approved does, so
// that bead done keeps the commit the branch is at as its tip.
func (y *yard) reportDone() {
	y.t.Helper()
	y.yardr("bead", "advance", "r-1", "--to", "new")
	y.yardr("bead", "done", "r-1")
}

// What lands is the commit the last verdict saw: a commit that reaches the
// branch after that bead done, from the done agent or something it left
// running, sends the bead back, naming it, before anything is rebased or
// tested. A later verdict moves the tip with it. A verdict that found no branch
// keeps none, and then any commit over the base goes back the same way. A bead
// with no tip, reported done before one was recorded, lands as it is, and the
// log says so.
func TestMergeLocalLandsOnlyTheReviewedTip(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	commit := func(y *yard) { y.commit(y.wt, "late.txt", "late\n") }
	// The base moves too in the refused cases, so a landing that did not stop
	// before its rebase would show in the branch.
	moved := func(after func(y *yard)) func(y *yard) {
		return func(y *yard) { after(y); y.commit(y.repo, "c.txt", "main moved\n") }
	}
	for _, c := range []struct {
		name  string
		noTip bool // the bead was never reported done
		// noBranch has the branch under another name as the verdict is
		// reported, and back under its own after it unless the landing is to
		// find none.
		noBranch bool
		after    func(y *yard) // what reaches the branch after the verdict
		since    string        // what the note says came after it, "" where it lands
		named    bool          // the note also names the late commit's sha
		stays    bool          // the branch has nothing over main, which stays
		held     string        // why the landing holds the bead instead
	}{
		{name: "as the verdict left it", after: func(*yard) {}},
		{name: "a fix reported done again", after: func(y *yard) { commit(y); y.reportDone() }},
		{name: "a commit after the verdict", after: moved(commit), since: " late.txt", named: true},
		{name: "a rewrite after the verdict", after: moved(func(y *yard) { y.git(y.wt, "commit", "-q", "--amend", "-m", "reworded") }), since: "the branch was rewritten"},
		{name: "no tip", noTip: true, after: commit},
		{name: "commits on a branch the verdict did not find", noBranch: true, after: moved(func(*yard) {}), since: " b.txt", named: true},
		{name: "nothing over the base on a branch the verdict did not find", noBranch: true, stays: true,
			after: moved(func(y *yard) { y.git(y.wt, "reset", "-q", "--hard", "main") })},
		{name: "still no branch", noBranch: true, after: func(*yard) {}, held: "branch yard/r-1 does not exist"},
	} {
		t.Run(c.name, func(t *testing.T) {
			y := newYard(t)
			verdict := y.commit(y.wt, "b.txt", "bead\n")
			kept := verdict
			if c.noBranch {
				y.git(y.wt, "branch", "-m", "elsewhere")
				kept = "none"
			}
			if !c.noTip {
				y.reportDone()
				if got := y.bead().Metadata["tip"]; got != kept {
					t.Fatalf("bead done kept tip %v, want %s", got, kept)
				}
			}
			if c.noBranch && c.held == "" {
				y.git(y.wt, "branch", "-m", "yard/r-1")
			}
			c.after(y)
			head, main := y.git(y.wt, "rev-parse", "HEAD"), y.git(y.repo, "rev-parse", "main")

			y.assembly()

			b := y.bead()
			if c.held != "" {
				if got := y.git(y.repo, "rev-parse", "main"); !b.Hold || got != main || !strings.Contains(y.notes(), c.held) {
					t.Fatalf("bead %s hold=%v, main %s, want held over %q with main at %s:\n%s", b.Stage, b.Hold, got, c.held, main, y.notes())
				}
				return
			}
			if c.since == "" {
				landed := head
				if c.stays {
					landed = main
				}
				if b.Stage != "merged" || y.git(y.repo, "rev-parse", "main") != landed {
					t.Fatalf("bead %s, main %s, want merged at %s:\n%s", b.Stage, y.git(y.repo, "rev-parse", "main"), landed, y.notes())
				}
				if said := strings.Contains(y.log, "== r-1 has no tip recorded by its last bead done: landing yard/r-1 as it is\n"); said != c.noTip {
					t.Fatalf("the log says there is no tip: %v, want %v:\n%s", said, c.noTip, y.log)
				}
				// A tip of none stays none: the rebase of a branch with nothing
				// of its own gives the landing nothing reviewed to record.
				if c.noBranch && b.Metadata["tip"] != "none" {
					t.Fatalf("tip %v after the landing, want none kept", b.Metadata["tip"])
				}
				return
			}
			if b.Stage != "new" || b.Hold {
				t.Fatalf("bead %s hold=%v, want back in new:\n%s", b.Stage, b.Hold, y.log)
			}
			if got := y.git(y.repo, "rev-parse", "main"); got != main {
				t.Fatalf("main moved to %s", got)
			}
			if got := y.git(y.wt, "rev-parse", "HEAD"); got != head {
				t.Fatalf("the branch was rewritten to %s, want %s left as it is", got, head)
			}
			if strings.Contains(y.log, "== the tests on") {
				t.Fatalf("the tests ran on a branch nobody reviewed:\n%s", y.log)
			}
			since := c.since
			if c.named {
				since = head[:7] + since
			}
			first := "assembly: 1 commit(s) on yard/r-1 after the last verdict at " + verdict[:7] + ", not reviewed:"
			if c.noBranch {
				first = "assembly: the last verdict recorded no branch, and yard/r-1 has 1 commit(s) over main now, not reviewed:"
			}
			for _, want := range []string{first, since, "Review again."} {
				if !strings.Contains(y.notes(), want) {
					t.Fatalf("no note saying %q:\n%s", want, y.notes())
				}
			}
		})
	}
}

// What the landing itself makes of the tip is kept as the tip: a landing held
// after its rewrites, and run again once the base has moved again, rebases and
// lands rather than refusing its own work.
func TestMergeLocalRetriesAfterAHold(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	for _, c := range []struct {
		name, opts string
		rows       bool // the landing lowers the file size table, amending the head
	}{
		{name: "rebase"},
		{name: "squash", opts: "YARDR_LAND=squash"},
		{name: "table lowering", rows: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var y *yard
			if c.rows {
				y = rowsYard(t, 12, 12)
				y.commit(y.wt, "big.go", strings.Repeat("x\n", 9))
			} else {
				y = newYard(t)
				y.commit(y.wt, "b.txt", "bead\n")
			}
			y.opts = c.opts
			y.reportDone()
			verdict := y.git(y.wt, "rev-parse", "HEAD")
			y.commit(y.repo, "c.txt", "main moved\n")
			// Someone's work in the base's checkout holds the landing after
			// its rewrites and its tests.
			wip := filepath.Join(y.repo, "wip")
			if err := os.WriteFile(wip, []byte("wip\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			y.assembly()

			head := y.git(y.wt, "rev-parse", "HEAD")
			if b := y.bead(); !b.Hold || head == verdict || b.Metadata["tip"] != head {
				t.Fatalf("hold=%v, tip %v, branch %s, verdict %s, want held with the rewritten head as tip:\n%s", b.Hold, b.Metadata["tip"], head, verdict, y.notes())
			}
			if err := os.Remove(wip); err != nil {
				t.Fatal(err)
			}
			main := y.commit(y.repo, "d.txt", "main moved again\n")
			y.yardr("bead", "unhold", "r-1")

			y.assembly()

			if b := y.bead(); b.Stage != "merged" {
				t.Fatalf("bead %s hold=%v, want merged:\n%s\n%s", b.Stage, b.Hold, y.notes(), y.log)
			}
			if got := y.git(y.repo, "rev-parse", "main"); got == main || got != y.git(y.wt, "rev-parse", "HEAD") {
				t.Fatalf("main %s is not the rebased branch", got)
			}
		})
	}
}

// A commit that reaches the branch after the last verdict is not taken as
// part of a rewrite or the tests. The stand-ins insert one before a rebase or
// while the landing records one of its rewrites.
func TestMergeLocalRefusesACommitMadeBetweenItsSteps(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	for _, c := range []struct {
		name, opts   string
		rows         bool // the landing lowers the file size table, a second rewrite
		nth          int
		beforeRebase bool
		afterRebase  bool
		duringLower  bool
	}{
		{name: "before the lowering", nth: 1},
		{name: "before the squash", opts: "YARDR_LAND=squash", rows: true, nth: 2},
		{name: "before the tests", rows: true, nth: 2},
		{name: "before the rebase", beforeRebase: true},
		{name: "after the rebase", afterRebase: true},
		{name: "after the table rewrite", rows: true, duringLower: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var y *yard
			if c.rows {
				y = rowsYard(t, 12, 12)
				y.commit(y.wt, "big.go", strings.Repeat("x\n", 9))
			} else {
				y = newYard(t)
				y.commit(y.wt, "b.txt", "bead\n")
			}
			y.opts = c.opts
			y.reportDone()
			main := y.commit(y.repo, "c.txt", "main moved\n")
			if c.beforeRebase || c.afterRebase || c.duringLower {
				gitPath, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				gitDir := t.TempDir()
				gitScript := "#!/bin/sh\n"
				if c.duringLower {
					gitScript += "case \" $* \" in\n  *\" add -- \"*)\n    env GIT_REFLOG_ACTION=commit " + shellQuote(gitPath) + " -C " + shellQuote(y.wt) + " commit -q --allow-empty -m between || exit $?\n    " + shellQuote(gitPath) + " \"$@\" || exit $?\n    exit $? ;;\nesac\n"
				} else {
					gitScript += "case \" $* \" in\n  *\" rebase \"*)\n"
					if c.beforeRebase {
						gitScript += "    env GIT_REFLOG_ACTION=commit " + shellQuote(gitPath) + " -C " + shellQuote(y.wt) + " commit -q --allow-empty -m between || exit $?\n"
					}
					gitScript += "    " + shellQuote(gitPath) + " \"$@\" || exit $?\n"
					if c.afterRebase {
						gitScript += "    env GIT_REFLOG_ACTION=commit " + shellQuote(gitPath) + " -C " + shellQuote(y.wt) + " commit -q --allow-empty -m between || exit $?\n"
					}
					gitScript += "    exit $? ;;\nesac\n"
				}
				gitScript += "exec " + shellQuote(gitPath) + " \"$@\"\n"
				writeScript(t, gitDir, "git", gitScript)
				y.path = gitDir
			} else {
				count := filepath.Join(t.TempDir(), "rewrites")
				y.bin = writeScript(t, t.TempDir(), "yardr", `#!/bin/sh
case "$*" in *"--meta tip="*)
  echo >>`+shellQuote(count)+`
  [ $(($(wc -l <`+shellQuote(count)+`))) != `+strconv.Itoa(c.nth)+` ] ||
    git -C `+shellQuote(y.wt)+` commit -q --allow-empty -m between ;;
esac
exec `+shellQuote(yardrBin)+` "$@"
`)
			}

			y.assembly()

			if b := y.bead(); b.Stage != "new" || b.Hold {
				t.Fatalf("bead %s hold=%v, want back in new:\n%s", b.Stage, b.Hold, y.log)
			}
			if got := y.git(y.repo, "rev-parse", "main"); got != main {
				t.Fatalf("main moved to %s", got)
			}
			if notes := y.notes(); !strings.Contains(notes, "after the last verdict at") || !strings.Contains(notes, " between") {
				t.Fatalf("no note naming the commit:\n%s", notes)
			}
		})
	}
}

// A child of a train lands on the train's branch, which is pushed; main does
// not move, here or on the remote.
func TestMergeLocalChildLandsOnItsTrain(t *testing.T) {
	y := newYard(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	y.git(".", "init", "-q", "--bare", remote)
	y.git(y.repo, "remote", "add", "origin", remote)
	y.git(y.repo, "push", "-q", "origin", "main")
	y.push = "origin"
	y.yardr("bead", "create", "the train", "--id", "r-e", "-d", "r", "-t", "train", "-s", "approved")
	y.yardr("dep", "add", "r-e", "r-1", "-k", "parent")
	if f := y.family(); f.Train != "r-e" || f.Base != "yard/r-e" {
		t.Fatalf("bead show --json: %+v, want train r-e and base yard/r-e", f)
	}
	pushedMain := y.git(remote, "rev-parse", "main")
	// The herdr runner made the train branch from main when r-1 started;
	// since then an earlier child landed on it and main moved on.
	y.git(y.repo, "checkout", "-q", "-b", "yard/r-e")
	trainWas := y.commit(y.repo, "e.txt", "earlier child\n")
	y.git(y.repo, "checkout", "-q", "main")
	main := y.commit(y.repo, "c.txt", "main moved\n")
	y.commit(y.wt, "b.txt", "bead\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	train := y.git(y.repo, "rev-parse", "yard/r-e")
	if tip := y.git(y.wt, "rev-parse", "HEAD"); tip != train {
		t.Fatalf("train branch %s is not the landed branch %s", train, tip)
	}
	if y.git(y.repo, "rev-list", "--count", trainWas+"..yard/r-e") != "1" {
		t.Fatal("the child did not land on top of the train branch")
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatalf("main moved to %s, want %s", got, main)
	}
	if _, err := os.Stat(filepath.Join(y.repo, "b.txt")); err == nil {
		t.Fatal("the child's work reached the checkout of main")
	}
	if pushed := y.git(remote, "rev-parse", "yard/r-e"); pushed != train {
		t.Fatalf("origin yard/r-e %s, want %s", pushed, train)
	}
	if pushed := y.git(remote, "rev-parse", "main"); pushed != pushedMain {
		t.Fatalf("origin main moved to %s", pushed)
	}
}

// A yardr started with the environment of these tests and no yard of a
// test's own finds none: not the one of the machine the tests run on,
// whose home TestMain took out of the environment (yardr-j4vm).
func TestAYardrWithoutATestsYardFindsNone(t *testing.T) {
	home := config.Getenv("HOME")
	if home == "" {
		t.Fatal("no home in the environment: a yardr started from here takes the default one, the machine's")
	}
	cmd := exec.Command(yardrBin, "bead", "list")
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "no yard in "+home) {
		t.Fatalf("yardr bead list: %v, want exit 2 and no yard in %s\n%s", err, home, out)
	}
}
