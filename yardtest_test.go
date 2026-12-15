package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/internal/diskkeep"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/testload"
)

// Depot yardr's test command, as it is in this checkout: what a builder and
// a reviewer run in their worktree, and with YARDR_LANDING=1 what the
// assembly runs on what lands. Its table of files that tests read by path
// is in a shell variable, reads='...'.
const yardTest = ".yardr/test"

// What the first line of a run without YARDR_LANDING ends with when it has
// something to test: such a run is never raced, the detector being the
// landing's (docs/testing.md R4).
const plainWhy = ": testing without -race (race runs at landing only, docs/testing.md R4)"

// The host name scan is a step of every run, beside the redaction marker scan
// (yardr-wrfn): the root package's one test that reads every tracked file, which
// the run asks of go directly, once, and times under its own label. A fake go
// writes the call down as its arguments.
const (
	hostScanStep = "host name scan"
	hostScanCall = "test -count=1 -run ^TestNoFileNamesAMachineHost$ ."
)

// hostScanPasses is the line a fake go has when it answers every go test as the
// run's tests, which the host name scan's call is not: the scan, the first go
// test of every run, is answered as the pass it is, so that it takes no turn of
// what the tests after it are scripted to do (their failures, waits and
// counts). A fake that writes its calls down does so before this line, so the
// scan stays among them.
const hostScanPasses = `case "$*" in *TestNoFileNamesAMachineHost*) exit 0 ;; esac` + "\n"

// noYardHome is the YARDR_HOME a case's script gets: a fixed path under the
// temp dir that no test creates, so a real yardr reached anyway reads no
// yard and fails, and the script's filing only warns.
var noYardHome = filepath.Join(os.TempDir(), "yardr-test-no-yard")

// Every run of the gate's script in a fixture repository makes git calls of
// its own, and the fixtures make theirs, many in all: on macOS each is two
// execs, the system's shim and the git it runs, so the real git goes first on
// PATH, for the tests and the scripts they start (testload.PreferRealGit). A
// run builds its PATH from this one's (pathWith), so it finds that git too.
// Inherited Git settings reach every subprocess, and GIT_EXEC_PATH can make the
// shim report a directory unrelated to the git it runs, so what the pane or
// hook that runs the tests sets for git goes first; a case that wants one
// passes it to its run (runEnv).
//
// What git reads instead of the developer's configuration is a file, in a
// directory that goes with the run. It is the process's setting alone, which
// every run's environment inherits (gitT, scriptEnv, a case's runEnv): a case
// that set GIT_CONFIG_GLOBAL for its git would win over it and start
// maintenance again, so none does.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") {
			os.Unsetenv(name)
		}
	}
	gitDir, err := os.MkdirTemp("", "ygit")
	if err != nil {
		panic(err)
	}
	gitconfig := filepath.Join(gitDir, "gitconfig")
	if err := os.WriteFile(gitconfig, []byte(gitConfig), 0o644); err != nil {
		panic(err)
	}
	os.Setenv("GIT_CONFIG_GLOBAL", gitconfig)
	testload.PreferRealGit()
	code := m.Run()
	os.RemoveAll(gitDir)
	scripttest.Remove()
	os.Exit(code)
}

// gitConfig is what git reads in place of the developer's configuration, and
// it has git start no maintenance of its own. A commit, a push, a fetch and a
// fast-forward merge each end by running `git maintenance run --auto`, which
// by default detaches: it forks a daemon and returns, and the daemon takes the
// repository's objects/maintenance.lock a moment later and drops it a moment
// after that, a moment the scheduler stretches on a loaded box. A fixture is
// copied (copyFixture's cp -R) as soon as its build returns, so a copy that
// lists the lock can find it gone when it opens it (yardr-03av, in
// contrib/assembly's copies). Nothing here wants a repository repacked, so no
// repository is given the chance. gc.auto is the same switch for a git older
// than maintenance, whose commands run gc --auto themselves.
const gitConfig = "[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"

// A fixture is copied as soon as its build returns, and a build ends with a
// commit. Git ends a commit, and a push, by running `git maintenance run
// --auto`, which detaches and may hold the repository's objects/maintenance.lock
// for a moment after the command has returned, so a copy could list the lock and
// find it gone when it opens it (yardr-03av). gitConfig has git start none. The
// race itself is the scheduler's, so this pins its cause, which git's trace2
// events show whatever the timing: a commit and a push, run in the environment
// gitT gives git, start no maintenance process.
func TestMainKeepsGitFromStartingMaintenance(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repo, origin := filepath.Join(dir, "repo"), filepath.Join(dir, "origin.git")
	// A system setting turns maintenance on, so the trace fails if TestMain
	// stops supplying the global file that turns it off.
	systemConfig := filepath.Join(dir, "system.gitconfig")
	if err := os.WriteFile(systemConfig, []byte("[maintenance]\n\tauto = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "-q", "-b", "main", repo)
	gitT(t, dir, "init", "-q", "--bare", "-b", "main", origin)
	gitT(t, repo, "remote", "add", "origin", origin)
	for _, step := range []struct {
		cmd  string
		args []string
	}{
		{"commit", []string{"commit", "-q", "--allow-empty", "-m", "base"}},
		{"push", []string{"push", "-q", "origin", "main"}},
	} {
		trace := filepath.Join(dir, step.cmd+".trace")
		// gitT's environment, and the directory the command's own and not git's
		// -C, so that the subcommand is the second word of the argv a trace2
		// start event holds.
		cmd := exec.Command("git", step.args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"HOME="+dir, "XDG_CONFIG_HOME="+dir,
			"GIT_CONFIG_SYSTEM="+systemConfig, "GIT_TRACE2_EVENT="+trace)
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

type readsRow struct {
	path string
	pkgs []string // empty for a - row: no test reads the path
}

type filesizeRow struct {
	path string
	ceil int
}

// What the tests of the gate share, in the order a case uses it: the
// repository a run is made in (gateRepo, copyFixture, goModTemplate), the
// fakes it runs against (fakeBins, boxEnv), the run (gateCmd, runCmd,
// modGate.box), the wait on it (pollUntil), and what a case asserts of it
// (wantRun, wantGoCalls, wantSteps, wantEmpty, wantQueued). A case that needs
// more than these writes it beside the case.

// writeSizeTree writes every filesizes-listed file at exactly its ceiling,
// as valid Go, so a fixture that runs the whole gate passes the file size
// budget: a sparse fixture would fail it on every row whose file is gone.
// Cases that judge the budget build on it and break one file.
func writeSizeTree(t *testing.T, dir string, sizeRows []filesizeRow) {
	t.Helper()
	for _, row := range sizeRows {
		var b strings.Builder
		b.WriteString("package p\n")
		for i := 1; i < row.ceil; i++ {
			b.WriteString("// pad\n")
		}
		p := filepath.Join(dir, row.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// generatedMarker is the line `go help generate` gives a generated file, as
// the socket client's generator prints it: the gate reads it as the first line.
const generatedMarker = "// Code generated by go generate ./internal/rpc; DO NOT EDIT."

// generatedGo is the text of a generated file of exactly this many lines
// (wc -l): the marker, then padding. The file size budget reads no more of it
// than its first line.
func generatedGo(lines int) string {
	return generatedMarker + "\n" + strings.Repeat("x\n", lines-1)
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// copyFixture is one row's copy of a template fixture the parent built: the
// rows of a matrix share the commit and the files, and each runs the script
// against its own copy, so they run in parallel without each building (and
// committing) the same repository. The root package has little room under
// R1's 60 s (yardr-2t2m, yardr-qach).
func copyFixture(t *testing.T, template string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "row")
	cmd := exec.Command("cp", "-R", template, dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cp -R %s %s: %v\n%s", template, dir, err, out)
	}
	return dir
}

// writeFile writes a text file under dir, making the directories it is in.
func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// The gate's script is executable, as it is in the checkout: the fake perl
	// that stands in for the race lock's runs it as it is given.
	mode := os.FileMode(0o644)
	if name == yardTest {
		mode = 0o755
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// writeFiles writes text files under dir, by name.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		writeFile(t, dir, name, text)
	}
}

// commitBase commits everything in dir as "base" on main, in a repository it
// makes there, and returns the commit. A directory with nothing in it is
// committed too.
func commitBase(t *testing.T, dir string) string {
	t.Helper()
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	return gitT(t, dir, "rev-parse", "HEAD")
}

// gateRepo is the repository a run of the gate is made in: files, and the
// filesizes-listed files at their ceilings, so that a run of the whole gate
// passes the file size budget, committed as the base. It returns the directory
// and the base commit.
func gateRepo(t *testing.T, files map[string]string) (dir, base string) {
	t.Helper()
	dir = t.TempDir()
	writeFiles(t, dir, files)
	_, _, _, sizeRows := yardTestProbe(t)
	writeSizeTree(t, dir, sizeRows)
	return dir, commitBase(t, dir)
}

// goModTemplate is the repository the whole-suite rows run the script
// against: a module with nothing in it, committed, and the base commit and
// short sha every row's copy shares. A row copies it, changes go.mod, and
// runs.
func goModTemplate(t *testing.T) (template, base, short string) {
	t.Helper()
	template, base = gateRepo(t, map[string]string{"go.mod": "module m.test/m\n"})
	return template, base, gitT(t, template, "rev-parse", "--short", "HEAD")
}

// scriptEnv is this test's environment without what the run it is in gave
// the script it is part of: the base and the landing of an agent's session
// or the assembly, the socket client and the GOOS of a landing's steps, the
// GOFLAGS the run's own script set for its go (a case that checks the flags
// the script sets would find them there already), a plan, the race lock the
// run's own race leg holds, the load factor that leg was given
// (YARDR_TEST_LOAD, which a case that checks what the script gives its go
// would find there already), the beads a train's integration says its tests are
// of (YARDR_TEST_BEADS, which a case that checks the beads a flaky log line
// carries would find there already), the quiet run's marks
// (YARDR_R1_STRICT and YARDR_QUIET_RUN), which would otherwise change
// strict-budget judging and enable quiet-run-only tests, the mark a change
// under conformance/ gives the run (YARDR_CONFORMANCE, which a case that
// checks the go the script runs would find there already), and the run's yard
// (YARDR_HOME, YARDR_BEAD, YARDR_DEPOT, YARDR_ACTOR and YARDR_SESSION): a
// case that runs the script files a flake through a stub yardr or through
// none, never through the real CLI into the run's yard. A CI runner's own
// mark (GITHUB_ACTIONS) goes too: with it the race leg runs go's default on a
// load past the cores (legflag), and the cases that give the script such a load
// mean the throttle, so a case that means a runner sets the mark itself. It
// also reads a quiet machine, a load of 1.5 on 10 cores, whatever the machine
// and the run: a loaded one would give a landing's race leg a -p of its own
// (gatepar), and the cases that run a landing assert the go commands it makes.
// It has no floor of free disk space either (YARDR_TEST_FLOOR_GIB=0): the
// script's run would read the machine's disk and a machine under the floor, or
// a CI runner's without room, would refuse every case that runs it, and the
// fake gos would see the go env call that reads it. The case that means the
// floor sets it, against a stubbed df.
// A case sets what it means the script to have, after these, so its own load
// wins: one that runs the script sets YARDR_RACE_HELD, so its race step shares
// the hold instead of taking the machine's lock, except the lock's own test,
// which takes a lock of its own.
func scriptEnv() []string {
	return scriptEnvFrom(os.Environ())
}

// scriptEnvFrom lets a case check the filter with a synthetic run environment.
func scriptEnvFrom(environ []string) []string {
	env := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"YARDR_BASE", "YARDR_LANDING", "YARDR_TEST_PLAN", "YARDR_TEST_RPC", "GOOS", "GOFLAGS", "YARDR_RACE_HELD", "YARDR_R1_STRICT", "YARDR_QUIET_RUN", "YARDR_CONFORMANCE", "YARDR_TEST_LOAD", "YARDR_TEST_BEADS", "YARDR_HOME", "YARDR_BEAD", "YARDR_DEPOT", "YARDR_ACTOR", "YARDR_SESSION", "GITHUB_ACTIONS", "YARDR_TEST_DEADLINE", "YARDR_TEST_DEADLINE_GRACE", "YARDR_TEST_DEADLINE_HIT"}, k)
	})
	return append(env, "YARDR_TEST_LOADAVG=1.5", "YARDR_TEST_CORES=10", "YARDR_TEST_FLOOR_GIB=0", "YARDR_HOME="+noYardHome)
}

// gateScript is the test command as this checkout has it.
func gateScript(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(yardTest)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// scriptFunc is the function name of the gate script b, from its first line to
// the next closing brace at the margin. A script the cut no longer follows fails
// the test, which tells its editor to move the probe with it.
func scriptFunc(t *testing.T, b []byte, name string) string {
	t.Helper()
	head := "\n" + name + "() {"
	_, fn, ok := strings.Cut(string(b), head)
	if ok {
		fn, _, ok = strings.Cut(head+fn, "\n}\n")
	}
	if !ok {
		t.Fatalf("cannot cut %s out of %s: move the probe with the script", name, yardTest)
	}
	return fn + "\n}\n"
}

type ciStep struct {
	Run string `yaml:"run"`
}

type ciJob struct {
	If             string   `yaml:"if"`
	RunsOn         string   `yaml:"runs-on"`
	TimeoutMinutes int      `yaml:"timeout-minutes"`
	Steps          []ciStep `yaml:"steps"`
}

// ciWorkflow is the part of a CI workflow (.github/workflows/ci.yml and
// ci-macos.yml) the cases that hold it to a rule read. It is read as YAML, not
// as lines, so that a comment naming a step or a condition cannot stand for it.
type ciWorkflow struct {
	On          map[string]any `yaml:"on"`
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress any    `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]ciJob `yaml:"jobs"`
}

// ciYML is the CI workflow as this checkout has it, the Linux run; ciMacosYML
// is the workflow of its macOS legs, run on pull requests only so that a runner
// GitHub cannot give leaves main green (ci-macos.yml says why).
func ciYML(t *testing.T) ciWorkflow {
	t.Helper()
	return workflowYML(t, "ci.yml")
}

func ciMacosYML(t *testing.T) ciWorkflow {
	t.Helper()
	return workflowYML(t, "ci-macos.yml")
}

// workflowYML is the workflow file under .github/workflows as this checkout
// has it.
func workflowYML(t *testing.T, file string) ciWorkflow {
	t.Helper()
	b, err := os.ReadFile(".github/workflows/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var ci ciWorkflow
	if err := yaml.Unmarshal(b, &ci); err != nil {
		t.Fatal(err)
	}
	return ci
}

// runsGate says whether a step of the job runs the test command.
func (j ciJob) runsGate() bool {
	return slices.ContainsFunc(j.Steps, func(s ciStep) bool { return strings.Contains(s.Run, "sh "+yardTest) })
}

// ciStaticcheck is the command of the step of CI's scan job that runs
// staticcheck, as the workflow has it: the one command the gate's staticchecked
// step follows. The rows write down the call it makes of a fake go, which is
// the command less its go (call), and the step is timed by the whole command
// (command), so that a version moved in the workflow is followed here and
// TestYardTestBudgets holds the script to it.
func ciStaticcheck(t *testing.T) (command, call string) {
	t.Helper()
	var found []string
	for _, job := range ciYML(t).Jobs {
		for _, step := range job.Steps {
			if cmd := strings.TrimSpace(step.Run); strings.HasPrefix(cmd, "go run honnef.co/go/tools/cmd/staticcheck@") {
				found = append(found, cmd)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("ci.yml has %d steps that go run staticcheck, want the one command the gate follows: %q", len(found), found)
	}
	return found[0], strings.TrimPrefix(found[0], "go ")
}

// gateCmd is the command that runs script, the gate's text and any shell text a
// case puts ahead of it, from a file of the test's own temp dir: sh <file>,
// never the script as the one argument of sh -c. Linux caps one argument at
// MAX_ARG_STRLEN (128 KiB on a 4 KiB-page system) and the gate is past that,
// so a case that ran it as an argument failed there with "argument list too
// long", where macOS, which has no such cap, passed. The file is outside the
// fixture a case runs in, so
// the fixture's git sees nothing new, and it is named and made executable as
// the checkout's is, so $0 is a path the race lock's holder can re-enter the
// script by, not the word sh that sh -c gave it. The caller sets the command's
// directory and environment.
func gateCmd(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, yardTest, script)
	return exec.Command("sh", filepath.Join(dir, yardTest))
}

// needTool skips a case that drives a program the machine lacks, and returns
// where the program is.
func needTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip("no " + name + " in PATH")
	}
	return path
}

// exitCode is the status a command ended with, 0 for none. A command that
// could not be run at all fails the case.
func exitCode(t *testing.T, err error) int {
	t.Helper()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return 0
}

// runCmd runs cmd and returns what it printed, both streams in one, and the
// status it ended with.
func runCmd(t *testing.T, cmd *exec.Cmd) (string, int) {
	t.Helper()
	out, err := cmd.CombinedOutput()
	return string(out), exitCode(t, err)
}

// writeBins writes fake programs into dir. Each is a stand-in, a link to the
// one launcher: the tests that run them run beside forking tests, and Linux
// refuses to start a file a fork beside its writing still holds open
// (ETXTBSY), where it starts the launcher, written once.
func writeBins(t *testing.T, dir string, bins map[string]string) {
	t.Helper()
	for name, text := range bins {
		scripttest.Write(t, filepath.Join(dir, name), text)
	}
}

// fakeBins is the directory of fake programs a run finds first on its PATH:
// bins, a gofmt that finds nothing to format and a shellcheck that finds
// nothing to say unless bins brings its own. The shellcheck is no stand-in
// for the real one's work: a run against fakes would otherwise need the tool
// on the machine and judge a fixture with it, where the gate's own run does
// that over the checkout. The programs write down their calls in it, as FAKE
// names it to them. A directory for the run's TMPDIR is in it, which the run
// is to leave empty.
func fakeBins(t *testing.T, bins map[string]string) (fake, tmp string) {
	t.Helper()
	fake = t.TempDir()
	writeBins(t, fake, map[string]string{"gofmt": "#!/bin/sh\n", "shellcheck": "#!/bin/sh\n"})
	writeBins(t, fake, bins)
	tmp = filepath.Join(fake, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	return fake, tmp
}

// pathWith is a PATH that finds the programs in dir before the machine's.
func pathWith(dir string) string {
	return "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// boxEnv is the environment of a run against fakeBins: scriptEnv, the fakes
// first on PATH, their directory as FAKE and the run's TMPDIR, then the
// case's own variables, which win.
func boxEnv(fake, tmp string, own ...string) []string {
	return append(scriptEnv(), append([]string{pathWith(fake), "FAKE=" + fake, "TMPDIR=" + tmp}, own...)...)
}

// pollUntil polls cond every step until it holds or the fuse runs out. The
// fuse is written for an idle box and is scaled to the machine inside, once,
// so the deadline and the expiry share it (docs/testing.md R2). The condition
// gets that deadline so a site that checked its fuse first can keep doing so
// without scaling it again. On expiry, fail stops what the site started (a
// kill, a wait) and fails with the site's message for the scaled fuse; fail
// may return instead, and then the poll returns too.
func pollUntil(
	t *testing.T,
	fuse, step time.Duration,
	cond func(time.Time) bool,
	fail func(scaled time.Duration),
) {
	t.Helper()
	scaled := testload.Scale(fuse)
	deadline := time.Now().Add(scaled)
	for {
		if cond(deadline) {
			return
		}
		if time.Now().After(deadline) {
			fail(scaled)
			return
		}
		time.Sleep(step)
	}
}

// wantRun fails the case unless a run ended with the status wanted, and then
// unless its output holds each of has.
func wantRun(t *testing.T, out string, code, want int, has ...string) {
	t.Helper()
	if code != want {
		t.Fatalf("exit %d, output %q, want exit %d", code, out, want)
	}
	for _, w := range has {
		if !strings.Contains(out, w) {
			t.Errorf("output %q, want it to contain %q", out, w)
		}
	}
}

// modGate is goModTemplate's repository and the script, for the rows that run
// the whole gate against fakes: a row boxes a copy of the repository.
type modGate struct {
	script      []byte
	repo        string
	base, short string
}

func newModGate(t *testing.T) modGate {
	t.Helper()
	repo, base, short := goModTemplate(t)
	return modGate{gateScript(t), repo, base, short}
}

// gateBox is one row's copy of a modGate repository, with the fakes it runs
// against.
type gateBox struct {
	modGate
	dir  string // the copy
	fake string // the fakes' directory, where they write down their calls
	tmp  string // the run's TMPDIR, which it is to leave empty
}

// box copies the repository for a row, and changes its go.mod as a branch that
// did: a plain run then tests every package, and asks go for no list of them.
// bins are the fake programs of the row (fakeBins).
func (m modGate) box(t *testing.T, bins map[string]string) gateBox {
	t.Helper()
	fake, tmp := fakeBins(t, bins)
	dir := copyFixture(t, m.repo)
	writeFile(t, dir, "go.mod", "module m.test/m\n\ngo 1.21\n")
	return gateBox{m, dir, fake, tmp}
}

// run is the script run in the copy: the template's commit is the base, and
// the race lock is shared with the run this test is in (YARDR_RACE_HELD). The
// row's own variables come last, so a landing's nowhere base wins over the
// commit.
func (b gateBox) run(t *testing.T, env ...string) (string, int) {
	t.Helper()
	return b.runAfter(t, "", env...)
}

// runAfter is run with shell text ahead of the script (gateCmd): a trap, say,
// that changes how the run's own children meet a signal.
func (b gateBox) runAfter(t *testing.T, ahead string, env ...string) (string, int) {
	t.Helper()
	cmd := gateCmd(t, ahead+string(b.script))
	cmd.Dir = b.dir
	cmd.Env = boxEnv(b.fake, b.tmp, append([]string{"YARDR_BASE=" + b.base, "YARDR_RACE_HELD=1"}, env...)...)
	return runCmd(t, cmd)
}

func yardTestRows(t *testing.T) (script string, rows []readsRow) {
	t.Helper()
	b := gateScript(t)
	_, table, ok := strings.Cut(string(b), "\nreads='\n")
	if ok {
		table, _, ok = strings.Cut(table, "\n'\n")
	}
	if !ok {
		t.Fatalf("%s has no reads='...' table", yardTest)
	}
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			t.Fatalf("row %q: want a path and its packages, or -", line)
		}
		row := readsRow{path: f[0]}
		if f[1] != "-" {
			row.pkgs = f[1:]
		}
		rows = append(rows, row)
	}
	return string(b), rows
}

// Every row names a path the repository has and packages that have tests:
// a row left behind by a rename would otherwise select nothing, silently.
// Every filesizes row names a non-test Go file, not a directory: a row for a
// test file fails here, as a grown file or an unlisted file over 1000 lines
// fails the gate. A row whose file is gone does not: the budget warns of it and
// the landing deletes it, so a change that deletes a listed file leaves the
// table alone.
func TestYardTestRowsAreThere(t *testing.T) {
	// It only reads the script and stats the tree it names.
	t.Parallel()
	_, rows := yardTestRows(t)
	for _, row := range rows {
		info, err := os.Stat(row.path)
		if err != nil {
			t.Errorf("row %s: %v", row.path, err)
		} else if info.IsDir() != strings.HasSuffix(row.path, "/") {
			t.Errorf("row %s: a directory's row ends in /, a file's does not", row.path)
		}
		for _, pkg := range row.pkgs {
			if tests, _ := filepath.Glob(filepath.Join(pkg, "*_test.go")); len(tests) == 0 {
				t.Errorf("row %s: %s has no tests", row.path, pkg)
			}
		}
	}
	_, _, _, sizeRows := yardTestProbe(t)
	for _, row := range sizeRows {
		info, err := os.Stat(row.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("filesizes row %s: %v", row.path, err)
		} else if err == nil && info.IsDir() {
			t.Errorf("filesizes row %s: not a file", row.path)
		}
		if strings.HasSuffix(row.path, "_test.go") {
			t.Errorf("filesizes row %s: test files carry no row", row.path)
		}
	}
}

// The base .yardr/test compares with: YARDR_BASE, else origin/main, and its
// first line says which. One it cannot find is "could
// not run" (exit 2), never "nothing changed"; for a landing it is the whole
// suite, as a landing of nothing is. A commit on the branch is a base like
// any other: a reviewer that committed names the commit the last test line
// does (the review stages say so), and the plan holds what its own commits
// changed, and what imports it. If that commit is ahead of HEAD, the merge
// base is HEAD: a plain run compares from there, the branch point, and says
// so loudly, and only a landing falls back to the whole suite. A base with
// no commit in common with HEAD still fails closed.
func TestYardTestSaysItsBase(t *testing.T) {
	t.Parallel()
	needTool(t, "go")
	script, rows := yardTestRows(t)
	// One template fixture, built and committed once: each case copies it
	// and runs against its own copy, so the cases run in parallel, as
	// TestYardTestSelects' rows do. The short sha is the template's, which
	// every copy shares.
	template := t.TempDir()
	// A plain run reads the table's packages before it prints its first line,
	// as a landing does, and a row whose package is gone stops it there: the
	// module has the table's packages, and go has some to list.
	files := map[string]string{"go.mod": "module m.test/m\n\ngo 1.21\n"}
	for _, row := range rows {
		for _, pkg := range row.pkgs {
			files[pkg+"/p.go"] = "package p\n"
		}
	}
	// What a branch changes below: a package nothing imports, one that embeds
	// a file, and the one that imports it.
	files["alone/p.go"] = "package p\n"
	files["emb/p.go"] = "package emb\n\nimport _ \"embed\"\n\n//go:embed a.txt\nvar A string\n"
	files["emb/a.txt"] = "a\n"
	files["top/p.go"] = "package top\n\nimport _ \"m.test/m/emb\"\n"
	writeFiles(t, template, files)
	commitBase(t, template)
	short := gitT(t, template, "rev-parse", "--short", "HEAD")
	gitT(t, template, "branch", "other")
	run := func(t *testing.T, dir string, env ...string) (string, int) {
		t.Helper()
		cmd := gateCmd(t, script)
		cmd.Dir = dir
		cmd.Env = append(append(scriptEnv(), "YARDR_TEST_PLAN=1"), env...)
		return runCmd(t, cmd)
	}
	for _, c := range []struct {
		name string
		env  []string
		want string
		code int
	}{
		{"YARDR_BASE", []string{"YARDR_BASE=other"},
			"test: what changed since other (YARDR_BASE), from " + short, 0},
		{"a landing of nothing", []string{"YARDR_BASE=other", "YARDR_LANDING=1"},
			"test: YARDR_LANDING is set, and nothing changed since other (YARDR_BASE), from " + short + ": the whole suite", 0},
		{"a base that is not there", []string{"YARDR_BASE=nowhere"},
			"test: cannot compare with nowhere (YARDR_BASE): no such commit here, or none in common with HEAD", 2},
		// The fake module has no origin.
		{"origin/main when it is not set", nil,
			"test: cannot compare with origin/main (the default, YARDR_BASE not being set): no such commit here, or none in common with HEAD", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := copyFixture(t, template)
			out, code := run(t, dir, c.env...)
			// A base that is there: the first line, whatever the module's
			// packages then make of the table. One that is not: exit 2,
			// after git's own complaint.
			if first, _, _ := strings.Cut(out, "\n"); c.code == 0 && first != c.want {
				t.Errorf("first line %q, want %q", first, c.want)
			}
			if c.code != 0 && (code != c.code || !strings.Contains(out, c.want+"\n")) {
				t.Errorf("exit %d, output %q, want exit %d and %q", code, out, c.code, c.want)
			}
		})
	}
	// CI's checkout: one commit, no origin/main. After git's own complaint.
	t.Run("a landing with a base that is not there", func(t *testing.T) {
		t.Parallel()
		dir := copyFixture(t, template)
		out, code := run(t, dir, "YARDR_LANDING=1")
		want := "test: YARDR_LANDING is set, and origin/main (the default, YARDR_BASE not being set) is no commit here, or has none in common with HEAD: the whole suite\n" +
			"test: no comparable base: running the socket suites beside the first run\n"
		if code != 0 || !strings.HasSuffix(out, want) {
			t.Errorf("exit %d, output %q, want exit 0 and at its end %q", code, out, want)
		}
	})
	t.Run("a base ahead of HEAD", func(t *testing.T) {
		t.Parallel()
		dir := copyFixture(t, template)
		gitT(t, dir, "checkout", "-q", "other")
		writeFile(t, dir, "alone/p.go", "package p\n\nvar Future int\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "a later test line")
		ahead := gitT(t, dir, "rev-parse", "HEAD")
		gitT(t, dir, "checkout", "-q", "main")
		branchPoint := gitT(t, dir, "merge-base", ahead, "HEAD")
		warn := "test: " + ahead + " (YARDR_BASE) is not an ancestor of HEAD; comparing with the branch point " + branchPoint + " instead\n"

		// A landing with a base ahead of HEAD is the whole suite, as
		// with no base at all.
		out, code := run(t, dir, "YARDR_BASE="+ahead, "YARDR_LANDING=1")
		first, _, _ := strings.Cut(out, "\n")
		want := "test: YARDR_LANDING is set, and " + ahead + " (YARDR_BASE) is not an ancestor of HEAD: the whole suite"
		if code != 0 || first != want {
			t.Errorf("a landing with a base ahead of HEAD: exit %d, first line %q, want exit 0 and %q", code, first, want)
		}

		// A plain run compares from the branch point and says so loudly.
		// On a clean tree that selects nothing; with an uncommitted
		// change, the change alone.
		out, code = run(t, dir, "YARDR_BASE="+ahead)
		want = warn +
			"test: what changed since " + ahead + " (YARDR_BASE), from " + short + "\n" +
			"test: no package changed since " + short + "; no tests to run\n"
		if code != 0 || out != want {
			t.Errorf("a base ahead of HEAD on a clean tree: exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, want)
		}

		writeFile(t, dir, "alone/p.go", "package p\n\nvar Touched int\n")
		out, code = run(t, dir, "YARDR_BASE="+ahead)
		const tested = "test: testing, without -race, what changed, what imports it and what reads it:"
		want = warn +
			"test: what changed since " + ahead + " (YARDR_BASE), from " + short + plainWhy + "\n" +
			tested + " m.test/m/alone\n"
		if code != 0 || out != want {
			t.Errorf("a base ahead of HEAD with an uncommitted change: exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, want)
		}
		writeFile(t, dir, "alone/p.go", "package p\n")
	})
	t.Run("a base with no common history", func(t *testing.T) {
		t.Parallel()
		dir := copyFixture(t, template)
		gitT(t, dir, "checkout", "-q", "--orphan", "lone")
		t.Cleanup(func() {
			gitT(t, dir, "checkout", "-q", "-f", "main")
			gitT(t, dir, "branch", "-q", "-D", "lone")
		})
		writeFile(t, dir, "lone.txt", "lone\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "lone")
		lone := gitT(t, dir, "rev-parse", "HEAD")
		gitT(t, dir, "checkout", "-q", "-f", "main")

		out, code := run(t, dir, "YARDR_BASE="+lone)
		want := "test: cannot compare with " + lone + " (YARDR_BASE): no such commit here, or none in common with HEAD\n"
		if code != 2 || !strings.Contains(out, want) {
			t.Errorf("a base with no common history: exit %d, output %q, want exit 2 and %q", code, out, want)
		}
	})
	// The builder changed a package nothing imports, the reviewer a file that
	// another package embeds. Against the builder's commit the plan holds the
	// reviewer's change alone and the package that imports it. Once main has
	// moved and the branch is rebased, that commit is no ancestor of HEAD: the
	// script compares from where the two meet, the commit the builder started
	// from, so the plan holds the whole branch and what main gained meanwhile,
	// more than the reviewer's commits and never less.
	t.Run("a base on the branch", func(t *testing.T) {
		t.Parallel()
		dir := copyFixture(t, template)
		gitT(t, dir, "checkout", "-q", "-b", "feature")
		t.Cleanup(func() {
			gitT(t, dir, "checkout", "-q", "-f", "main")
			gitT(t, dir, "branch", "-q", "-D", "feature")
		})
		writeFile(t, dir, "alone/p.go", "package p\n\nvar Built int\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "builder")
		built := gitT(t, dir, "rev-parse", "HEAD")
		writeFile(t, dir, "emb/a.txt", "fixed\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "review fix")
		const tested = "test: testing, without -race, what changed, what imports it and what reads it:"
		out, code := run(t, dir, "YARDR_BASE="+built)
		want := "test: what changed since " + built + " (YARDR_BASE), from " + gitT(t, dir, "rev-parse", "--short", built) + plainWhy + "\n" +
			tested + " m.test/m/emb m.test/m/top\n"
		if code != 0 || out != want {
			t.Errorf("a base on the branch: exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, want)
		}
		gitT(t, dir, "checkout", "-q", "main")
		writeFile(t, dir, "docs/web.md", "moved\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "main moves")
		gitT(t, dir, "checkout", "-q", "feature")
		gitT(t, dir, "rebase", "-q", "main")
		var exit *exec.ExitError
		if err := exec.Command("git", "-C", dir, "merge-base", "--is-ancestor", built, "HEAD").Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("the commit tested before the rebase is an ancestor of HEAD after it: %v", err)
		}
		out, code = run(t, dir, "YARDR_BASE="+built)
		want = "test: what changed since " + built + " (YARDR_BASE), from " + short + plainWhy + "\n" +
			"test: docs/web.md changed: read by the tests of .\n" +
			tested + " m.test/m m.test/m/alone m.test/m/emb m.test/m/top\n"
		if code != 0 || out != want {
			t.Errorf("a base the branch was rebased away from: exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, want)
		}
	})
}

// A branch carries the page of the core's Line ceilings and the raise files it
// branched with, and main has moved since: a ceiling it lowered, or lines it
// added to a package, are ones the landing's rebase meets first, and a run that
// judged the tree by the branch's page alone passed. When its base changed the
// page, a raise file or a non-test .go file of a core package after the branch
// point, a run says so, and runs TestCorePackagesKeepUnderTheirCeilings once
// more with, in the directory YARDR_CEILINGS_BASE names, the base's page and
// raise files, the branch point's and the lines the base added to each package;
// the run removes it. It does neither when main moved without those (a test
// file, a subdirectory's file and a package with no row among them), when a
// landing has been rebased onto its base (the branch point is then the base, as
// a reviewer's base on the branch has it), or when the base has no page. A
// landing that was not rebased is held so as a plain run is: both lists of
// steps have it. A caller's YARDR_CEILINGS_BASE reaches no call but that one,
// which has the run's own, and a failure of the test fails the run, the rerun
// of its package holding to the one test. The step holds the tree to the page
// and raise files it carries first, on every run and whatever its base is: a
// package over its ceiling fails the run there, naming the test that would fail
// it later and ahead of every go test, and the rows of the page that have room
// (as numbers: 11 lines are under 1,040), are gone or cannot be read have no
// line.
func TestYardTestHoldsABranchToItsBasesCeilings(t *testing.T) {
	t.Parallel()
	realGo := needTool(t, "go")
	script, rows := yardTestRows(t)
	_, staticCall := ciStaticcheck(t)
	const (
		pagePath = "docs/contracts/core.md"
		// The page as the branch point has it, and as main has it after it
		// lowered a ceiling; the fake go reads neither, and copies what it is
		// handed.
		pageThen = "## Line ceilings\n\n| package | ceiling | measured |\n|---|---:|---|\n| `internal/store` | 107,416 | 107,416 lines at 0d0777d08 |\n"
		pageNow  = "## Line ceilings\n\n| package | ceiling | measured |\n|---|---:|---|\n| `internal/store` | 101,634 | 101,634 lines at 0d0777d08 |\n"
		// A raise file of a bead that has landed on main.
		raisePath = "docs/contracts/raises/yardr-9.md"
		raiseNine = "`internal/store` +40: ask 1\n"
		// The test the step runs, as the fake go sees it: in one word, -run=..., for
		// the rerun to keep.
		ceilingsCall = "test -run=^TestCorePackagesKeepUnderTheirCeilings$ ."
		failing      = "--- FAIL: TestCorePackagesKeepUnderTheirCeilings (0.00s)\n" +
			"    ceilings_test.go:50: the landing base's Line ceilings: internal/store holds 101675 non-test Go lines and the base added +0\n" +
			"FAIL\nFAIL\tm.test/m\t0.012s"
		// The caller's value, which the script drops.
		callers = "YARDR_CEILINGS_BASE=/the/base/of/the/caller"
		// A tree's own page with a package over its ceiling by 3 lines, and after
		// it the rows that are no fault of the tree: a package with room that a
		// comparison of the digits as text would call over, one that is gone and
		// one whose ceiling cannot be read.
		pageOver = "## Line ceilings\n\n| package | ceiling | measured |\n|---|---:|---|\n" +
			"| `internal/crowded` | 5 | 5 lines at 0d0777d08 |\n" +
			"| `internal/roomy` | 1,040 | 11 lines at 0d0777d08 |\n" +
			"| `internal/vanished` | 500 | 400 lines at 0d0777d08 |\n" +
			"| `internal/lots` | lots | 7 lines at 0d0777d08 |\n"
		// What the step says of a package over its ceiling, the raise files of
		// the tree added in: two raise the crowded package and still leave it
		// short, one takes all but 10 lines of the roomy one's, and a line that
		// is no raise line raises nothing.
		overLine  = "test: package internal/crowded holds 8 non-test Go lines, 1 over its ceiling of 7 (docs/contracts/core.md, Line ceilings): TestCorePackagesKeepUnderTheirCeilings fails it"
		roomyLine = "test: package internal/roomy holds 11 non-test Go lines, 1 over its ceiling of 10 (docs/contracts/core.md, Line ceilings): TestCorePackagesKeepUnderTheirCeilings fails it"
	)
	// fixture is a repository whose branch point has the page, whose branch (the
	// checked-out one) has a commit that changes go.mod past it, so that the run
	// is the plain one of a change that asks go for no list of packages, and whose
	// main has a commit of its own that changes and removes what it is given.
	// short is the branch point's.
	type repo struct{ dir, short string }
	// A landing reads the table's packages before it runs anything, as a plain run
	// of a selection does, and a row whose package is gone stops it there: the
	// module has each of them, and go has some to list.
	files := map[string]string{"go.mod": "module m.test/m\n\ngo 1.21\n", pagePath: pageThen, "docs/other.md": "one\n"}
	for _, row := range rows {
		for _, pkg := range row.pkgs {
			files[pkg+"/p.go"] = "package p\n"
		}
	}
	fixture := func(tree, edits map[string]string, removes ...string) repo {
		dir, point := gateRepo(t, tree)
		gitT(t, dir, "checkout", "-q", "-b", "feature")
		writeFile(t, dir, "go.mod", "module m.test/m\n\ngo 1.21\n\n// the branch's work\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "the branch's work")
		gitT(t, dir, "checkout", "-q", "main")
		writeFiles(t, dir, edits)
		for _, name := range removes {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", "main moves")
		gitT(t, dir, "checkout", "-q", "feature")
		return repo{dir, gitT(t, dir, "rev-parse", "--short", point)}
	}
	lowered := fixture(files, map[string]string{pagePath: pageNow})
	// What main moved of no ceiling: docs, and Go that no row counts.
	moved := fixture(files, map[string]string{
		"docs/other.md": "two\n", "internal/store/p_test.go": "package p\n", "internal/store/testdata/x.go": "package x\n",
		"internal/cli/p.go": "package p\n// more\n",
	})
	// Main added two lines to the core package, with a raise file.
	grown := fixture(files, map[string]string{"internal/store/p.go": "package p\n// one\n// two\n", raisePath: raiseNine})
	// A line ending can change the packageLines count without a line appearing
	// in git's numstat delta, so the base and point files themselves set it.
	withoutFinalNewline := maps.Clone(files)
	withoutFinalNewline["internal/store/p.go"] = "package p"
	newline := fixture(withoutFinalNewline, map[string]string{"internal/store/p.go": "package p\n"})
	raised := fixture(files, map[string]string{raisePath: raiseNine})
	removed := fixture(files, nil, pagePath)
	// The same repository with a page of its own that a package of the tree is
	// over, as a branch that added lines to it would have, and a base that moved
	// and left the page.
	overTree := map[string]string{}
	for name, text := range files {
		overTree[name] = text
	}
	overTree[pagePath] = pageOver
	overTree["docs/contracts/raises/yardr-1.md"] = "`internal/crowded` +1: ask 1\n`internal/roomy` -1,030: ask 1\n"
	overTree["docs/contracts/raises/yardr-2.md"] = "`internal/crowded` +1: ask 2\nnot a raise line\n"
	overTree["internal/crowded/p.go"] = "package p\n" + strings.Repeat("// x\n", 7)
	overTree["internal/roomy/p.go"] = "package p\n" + strings.Repeat("// x\n", 10)
	over := fixture(overTree, map[string]string{"docs/other.md": "two\n"})
	// The fake go writes down its calls and, for each, the directory it was
	// given; the test it is asked to run with one has a copy of it in the fake's
	// directory, since the run removes it. It fails that test, as the line
	// FAKE_CEILINGS says, when the case wants it to. go list is the real go's.
	const fakeCeilingsGo = `#!/bin/sh
if [ "$1" = list ]; then exec "$REAL_GO" "$@"; fi
echo "${YARDR_TEST_RPC:+rpc }${GOOS:+$GOOS }$*" >>"$FAKE/calls"
echo "$* base=${YARDR_CEILINGS_BASE-unset}" >>"$FAKE/bases"
case "$*" in *TestCorePackagesKeepUnderTheirCeilings*)
  [ -z "$YARDR_CEILINGS_BASE" ] || [ -d "$FAKE/given" ] || cp -R "$YARDR_CEILINGS_BASE" "$FAKE/given"
  if [ -n "$FAKE_CEILINGS" ]; then
    printf '%s\n' "$FAKE_CEILINGS" >&2
    exit 1
  fi
  ;;
esac
`
	plain := []string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./..."}
	plainHeld := []string{"vet ./...", "build ./...", ceilingsCall, hostScanCall, staticCall, "test ./..."}
	// A landing of go.mod is the whole suite, and the socket suites beside it.
	const socket = "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"
	landing := []string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race ./...", socket}
	landingHeld := []string{"vet ./...", "linux vet ./...", ceilingsCall, hostScanCall, staticCall, "test -race ./...", socket}
	line := func(short string) string {
		return "test: main (YARDR_BASE) changed a Line ceiling or a package it holds since the branch point " + short +
			": holding the branch to what it will meet there\n"
	}
	// What the step gives the test: the files of its directory.
	loweredGiven := map[string]string{"base/core.md": pageNow, "point/core.md": pageThen, "added": ""}
	for _, c := range []struct {
		name    string
		repo    repo
		rebase  bool              // the branch is rebased onto main first, as the assembly does
		env     []string          // beyond the base
		calls   []string          // what go was run as
		given   map[string]string // the files of the directory the test was given, none for no such call
		failure string            // what the test prints when it is to fail, which fails the run
		budget  []string          // the lines the step prints of packages over their ceilings, which fail the run
	}{
		{name: "a plain run whose base lowered the page after the branch point",
			repo: lowered, calls: plainHeld, given: loweredGiven},
		{name: "a plain run whose base added lines to a core package",
			repo: grown, calls: plainHeld,
			given: map[string]string{"base/core.md": pageThen, "base/raises/yardr-9.md": raiseNine, "point/core.md": pageThen, "added": "internal/store 2\n"}},
		{name: "a plain run whose base adds a counted line with a final newline",
			repo: newline, calls: plainHeld,
			given: map[string]string{"base/core.md": pageThen, "point/core.md": pageThen, "added": "internal/store 1\n"}},
		{name: "a plain run whose base added a raise file",
			repo: raised, calls: plainHeld,
			given: map[string]string{"base/core.md": pageThen, "base/raises/yardr-9.md": raiseNine, "point/core.md": pageThen, "added": ""}},
		{name: "a plain run whose base moved and left the page",
			repo: moved, calls: plain},
		{name: "a plain run whose base has no page",
			repo: removed, calls: plain},
		{name: "a landing rebased onto the base",
			repo: lowered, rebase: true, env: []string{"YARDR_LANDING=1"}, calls: landing},
		{name: "a landing that was not rebased",
			repo: lowered, env: []string{"YARDR_LANDING=1"}, calls: landingHeld, given: loweredGiven},
		{name: "a test that fails fails the run, and its rerun holds to it",
			repo: lowered, given: loweredGiven, failure: failing,
			calls: []string{"vet ./...", "build ./...", ceilingsCall, "test -run=^TestCorePackagesKeepUnderTheirCeilings$ m.test/m"}},
		{name: "a plain run of a tree with a package over its ceiling fails ahead of every go test",
			repo: over, calls: []string{"vet ./...", "build ./..."}, budget: []string{overLine, roomyLine}},
		{name: "a landing of a tree with a package over its ceiling fails ahead of every go test",
			repo: over, env: []string{"YARDR_LANDING=1"}, calls: []string{"vet ./...", "linux vet ./..."}, budget: []string{overLine, roomyLine}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := copyFixture(t, c.repo.dir)
			if c.rebase {
				gitT(t, dir, "rebase", "-q", "main")
			}
			fake, tmp := fakeBins(t, map[string]string{"go": fakeCeilingsGo})
			cmd := gateCmd(t, script)
			cmd.Dir = dir
			cmd.Env = boxEnv(fake, tmp, append([]string{"YARDR_BASE=main", "YARDR_RACE_HELD=1", "REAL_GO=" + realGo, callers, "FAKE_CEILINGS=" + c.failure}, c.env...)...)
			out, code := runCmd(t, cmd)
			if fails := c.failure != "" || c.budget != nil; (code != 0) != fails {
				t.Errorf("exit %d, want it to fail: %v, output:\n%s", code, fails, out)
			}
			wantGoCalls(t, fake, c.calls)
			// The budget names the packages over their ceilings, and no other: the
			// rows of the page that have room, are gone or cannot be read have no
			// line.
			var named []string
			for _, l := range splitLines(out) {
				if strings.HasPrefix(l, "test: package ") {
					named = append(named, l)
				}
			}
			if !slices.Equal(named, c.budget) {
				t.Errorf("the output names the packages over their ceilings as %q, want %q, output:\n%s", named, c.budget, out)
			}
			told := c.given != nil
			if got := strings.Contains(out, line(c.repo.short)); got != told {
				t.Errorf("the output has the step's line %q: %v, want %v, output:\n%s", line(c.repo.short), got, told, out)
			}
			if strings.Contains(out, "holding the branch to") != told {
				t.Errorf("the output speaks of holding the branch: %v, want %v, output:\n%s", !told, told, out)
			}
			// Every call has none of the caller's directory, and the one that runs
			// the test has the run's own, which held what the case gives it when
			// the test was run and is gone now.
			bases := splitLines(fakeLog(fake, "bases"))
			if len(bases) == 0 {
				t.Fatalf("go was called with no base recorded, output:\n%s", out)
			}
			for _, call := range bases {
				if !strings.Contains(call, "TestCorePackagesKeepUnderTheirCeilings") {
					if !strings.HasSuffix(call, " base=unset") {
						t.Errorf("go was run as %q, want it with no base", call)
					}
					continue
				}
				_, given, _ := strings.Cut(call, " base=")
				if given == "" || given == "unset" || "YARDR_CEILINGS_BASE="+given == callers {
					t.Errorf("the ceilings test was run as %q, want it with the run's own directory", call)
				} else if _, err := os.Stat(given); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the run's directory %s is left behind: %v", given, err)
				}
			}
			if got := filesUnder(t, filepath.Join(fake, "given")); !maps.Equal(got, c.given) {
				t.Errorf("the test was given:\n%q\nwant:\n%q", got, c.given)
			}
			wantEmpty(t, tmp)
			if c.failure != "" && !strings.Contains(out, "test: FAILED: env YARDR_CEILINGS_BASE=") {
				t.Errorf("the output has no summary of the failed step, output:\n%s", out)
			}
		})
	}
}

// filesUnder is the text of each file under dir, by its path there with slashes,
// none when dir is not there.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	var files map[string]string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == dir {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if files == nil {
			files = map[string]string{}
		}
		files[filepath.ToSlash(rel)] = string(text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// What a plain run selects, in a module that has the table's packages and
// nothing in them, after a line saying what it is compared with: a file a
// test reads by path runs that test's package, a file nobody is known to
// read runs everything, a file the table says no test reads runs nothing.
// YARDR_TEST_PLAN makes the script say so and stop. A landing selects the
// same when nothing compiled changed, the selection plus the six
// black-box suites when code changed, and the whole suite when what
// changed cannot be selected. A plain run tests its selection without -race,
// whatever changed, and says so in its first line and its testing line
// (docs/testing.md R4); a landing tests it without -race only when nothing
// compiled changed (no .go file, no embedded file, no deletion), which its
// first line and testing line both say, and with it otherwise. The rows share
// one template fixture and run against a copy each, so they run in parallel
// without each committing the same repository: the root package has little
// room under R1's 60 s (yardr-2t2m, yardr-qach).
func TestYardTestSelects(t *testing.T) {
	t.Parallel()
	script, rows := yardTestRows(t)
	needTool(t, "go")
	staticStep, staticCall := ciStaticcheck(t)
	const pre = "test: "
	// A file within 50 lines of 1000 where go does not look, a testdata
	// directory, so that it adds no package: the fixture holds one, and every
	// gate run warns of it before formatting, whether it is plain or a landing.
	const nearWarning = "test: warning: testdata/near.go has 960 lines, 40 under its 1000-line ceiling: split it along a concept before it grows past 1000"
	wantNear := func(t *testing.T, rest string) {
		t.Helper()
		if n := strings.Count(rest, nearWarning+"\n"); n != 1 {
			t.Errorf("the output has the warning of testdata/near.go %d times, want once:\n%s", n, rest)
		}
	}
	// In the row tables below, sincePH and shortPH stand for the shared
	// base: the row fills it in before it compares.
	const sincePH = "\x00since\x00"
	const shortPH = "\x00short\x00"
	// selectsFixture is one row's copy of the module the script runs
	// against: its own directory, and the shared base commit with the words
	// the script prints for them.
	type selectsFixture struct {
		dir   string
		base  string
		short string
		since string
		used  bool // a run has changed it, so the next must reset it first
	}
	// newFixture builds the module the rows run the script against, once:
	// the table's packages and nothing in them, the socket suites' shape,
	// and the embedding and rowed-directory cases the rows change. It reads
	// the shared table rows, which no row writes. Each row copies it.
	newFixture := func(t *testing.T) selectsFixture {
		t.Helper()
		files := map[string]string{}
		write := func(name, text string) { files[name] = text }
		write("go.mod", "module m.test/m\n\ngo 1.21\n")
		for _, row := range rows {
			for _, pkg := range row.pkgs {
				write(pkg+"/p.go", "package p\n")
				write(pkg+"/p_test.go", "package p\n")
			}
		}
		// One socket suite imports internal/rpc, as the four do in the
		// repository: touching rpc selects store as an importer, while nothing
		// imports internal/cli.
		write("internal/store/p.go", "package p\n\nimport _ \"m.test/m/internal/rpc\"\n")
		write("internal/rpc/p.go", "package p\n")
		// internal/web stands alone: touching it selects web itself, and the
		// gate runs the socket leg for a selection that holds it.
		write("internal/web/p.go", "package p\n")
		// A package that embeds a file, one that imports it, and one alone.
		write("emb/p.go", "package emb\n\nimport _ \"embed\"\n\n//go:embed a.txt\nvar A string\n")
		write("emb/a.txt", "a\n")
		write("top/p.go", "package top\n\nimport _ \"m.test/m/emb\"\n")
		// One that embeds a glob below its directory, as internal/web does its
		// templates, and one that imports it. A page that leaves the glob is no
		// error for go list, as emb's file would be: the package embeds one page
		// fewer, and only the deleted-file rule can tell.
		write("globemb/p.go", "package globemb\n\nimport \"embed\"\n\n//go:embed pages/*.md\nvar Pages embed.FS\n")
		write("globemb/pages/a.md", "a\n")
		write("globemb/pages/b.md", "b\n")
		write("globtop/p.go", "package globtop\n\nimport _ \"m.test/m/globemb\"\n")
		// One that embeds a glob beside its Go file, as docs does its pages, and
		// one that imports it. The rule has to tell a page that leaves from a
		// neighbour the glob never embedded (notes.txt, yardr-56xw). A name under
		// all: embeds its hidden files too, and one without does not: kept/ and
		// dropped/ each hold one.
		write("mdemb/p.go", "package mdemb\n\nimport \"embed\"\n\n//go:embed *.md all:kept dropped\nvar Pages embed.FS\n")
		write("mdemb/a.md", "a\n")
		write("mdemb/b.md", "b\n")
		write("mdemb/notes.txt", "notes\n")
		write("mdemb/kept/x.txt", "x\n")
		write("mdemb/kept/.hidden", "hidden\n")
		write("mdemb/dropped/y.txt", "y\n")
		write("mdemb/dropped/.hidden", "hidden\n")
		write("mdtop/p.go", "package mdtop\n\nimport _ \"m.test/m/mdemb\"\n")
		// One whose pattern the rule does not read: ? is a glob it leaves alone.
		write("qemb/p.go", "package qemb\n\nimport \"embed\"\n\n//go:embed v?.txt\nvar V embed.FS\n")
		write("qemb/v1.txt", "v\n")
		write("qemb/other.txt", "other\n")
		write("alone/p.go", "package p\n")
		write("testdata/near.go", "package p\n"+strings.Repeat("// pad\n", 959))
		// A package one case's change deletes, while the script still rows
		// it, as base's copy does at a landing.
		write("fakepkg/p.go", "package p\n\nvar Existing int\n")
		write("docs/web.md", "web\n")
		// As packs does: it embeds starter, which the table rows to
		// internal/pack and internal/cli, and one package imports it.
		write("packs/p.go", "package p\n\nimport \"embed\"\n\n//go:embed starter\nvar FS embed.FS\n")
		write("packs/starter/pack.yaml", "pack\n")
		write("packs/starter/roles/reviewer.md", "reviewer\n")
		write("packtop/p.go", "package packtop\n\nimport _ \"m.test/m/packs\"\n")
		dir, base := gateRepo(t, files)
		short := gitT(t, dir, "rev-parse", "--short", "HEAD")
		return selectsFixture{dir: dir, base: base, short: short, since: " since " + base + " (YARDR_BASE), from " + short}
	}
	template := newFixture(t)
	rowFixture := func(t *testing.T) selectsFixture {
		t.Helper()
		fx := template
		fx.dir = copyFixture(t, fx.dir)
		return fx
	}
	// The script's plan for a branch that changed these files, deleted them
	// (a name after "-") or moved them (a name "from -> to", done by git mv,
	// which git reports as a rename unless asked not to): its first line, and
	// the rest.
	planned := func(t *testing.T, fx *selectsFixture, script string, env []string, changed ...string) (first, rest string, err error) {
		t.Helper()
		// A row's copy is at the base as it comes: only a copy a run has
		// already changed pays for the reset back to it (yardr-5372).
		if fx.used {
			gitT(t, fx.dir, "reset", "-q", "--hard", fx.base)
			gitT(t, fx.dir, "clean", "-qfd")
		}
		fx.used = true
		for _, name := range changed {
			text := "changed\n"
			if strings.HasSuffix(name, ".go") {
				text = "package p\n\nvar Changed int\n"
			}
			if name == "go.mod" {
				text = "module m.test/m\n\ngo 1.21\n\n// changed\n"
			}
			if gone, ok := strings.CutPrefix(name, "-"); ok {
				if err := os.Remove(filepath.Join(fx.dir, gone)); err != nil {
					t.Fatal(err)
				}
			} else if from, to, ok := strings.Cut(name, " -> "); ok {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(fx.dir, to)), 0o755); err != nil {
					t.Fatal(err)
				}
				gitT(t, fx.dir, "mv", from, to)
			} else {
				writeFile(t, fx.dir, name, text)
			}
		}
		gitT(t, fx.dir, "add", "-A")
		cmd := gateCmd(t, script)
		cmd.Dir = fx.dir
		cmd.Env = append(append(scriptEnv(), "YARDR_TEST_PLAN=1", "YARDR_BASE="+fx.base), env...)
		b, err := cmd.CombinedOutput()
		first, rest, _ = strings.Cut(strings.TrimSpace(string(b)), "\n")
		return first, rest, err
	}
	// What the first line of a landing that tests without -race ends with.
	// (A plain run's is plainWhy: a plain run is never raced.)
	const unraced = ": testing without -race"
	// A plain run's plan: its first line says what it was compared with and,
	// when there is something to test, that it tests without -race and why.
	plan := func(t *testing.T, fx *selectsFixture, script string, nothing bool, changed ...string) (string, error) {
		t.Helper()
		first, out, err := planned(t, fx, script, nil, changed...)
		want := "test: what changed" + fx.since + plainWhy
		if nothing {
			want = "test: what changed" + fx.since
		}
		if first != want {
			t.Errorf("first line %q, want %q", first, want)
		}
		// Whatever it changed, compiled or not, a plain run is never raced:
		// the race detector is the landing's (docs/testing.md R4).
		if strings.Contains(out, "with -race") {
			t.Errorf("a plain run's plan tests with -race:\n%s", out)
		}
		return out, err
	}
	tested := pre + "testing, with -race, what changed, what imports it and what reads it:"
	testedNoRace := pre + "testing, without -race, what changed, what imports it and what reads it:"
	for _, c := range []struct {
		name    string
		changed []string
		want    []string
	}{
		{"the starter pack", []string{"packs/starter/roles/builder.md"}, []string{
			pre + "packs/starter/roles/builder.md changed: read by the tests of internal/pack internal/cli",
			testedNoRace + " m.test/m/internal/cli m.test/m/internal/pack m.test/m/packs m.test/m/packtop"}},
		{"two files of the starter pack", []string{"packs/starter/roles/builder.md", "packs/starter/pack.yaml"}, []string{
			pre + "packs/starter/pack.yaml and 1 more under packs/starter/ changed: read by the tests of internal/pack internal/cli",
			testedNoRace + " m.test/m/internal/cli m.test/m/internal/pack m.test/m/packs m.test/m/packtop"}},
		{"a deleted embedded file under a rowed directory", []string{"-packs/starter/roles/reviewer.md"}, []string{
			pre + "packs/starter/roles/reviewer.md changed: read by the tests of internal/pack internal/cli",
			testedNoRace + " m.test/m/internal/cli m.test/m/internal/pack m.test/m/packs m.test/m/packtop"}},
		{"a deleted file under no embedded directory", []string{"-docs/web.md"}, []string{
			pre + "docs/web.md changed: read by the tests of .",
			testedNoRace + " m.test/m"}},
		// git's rename detection would list the new path alone, one that
		// nothing embeds. A move is the deletion of the old path and the
		// addition of the new, so the page that left the glob selects its
		// package as a deleted page does.
		{"a file moved out of an embedded glob", []string{"globemb/pages/b.md -> docs/design/b.md"}, []string{
			pre + "docs/design/b.md changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/globemb m.test/m/globtop"}},
		// The glob is beside the package's Go file, as docs' is: there is no
		// directory below the package's in which to look for the page that went.
		{"a deleted page of a glob beside the package's Go file", []string{"-mdemb/a.md"}, []string{
			testedNoRace + " m.test/m/mdemb m.test/m/mdtop"}},
		{"a page moved out of a glob beside the package's Go file", []string{"mdemb/b.md -> docs/design/b.md"}, []string{
			pre + "docs/design/b.md changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/mdemb m.test/m/mdtop"}},
		// A deleted neighbour is no page, so it is no more the package's than
		// a file the package never embedded: nobody is known to read it.
		{"a deleted neighbour the glob does not match", []string{"-mdemb/notes.txt"}, []string{
			pre + "mdemb/notes.txt is read by no known package: testing everything"}},
		// kept/ is embedded with all:, so its hidden file counts as the
		// package's change; dropped/ is not, so its hidden file does not, and
		// it alone is read by no known package.
		{"deleted hidden files under all: and under a plain name", []string{"-mdemb/kept/.hidden", "-mdemb/dropped/.hidden"}, []string{
			pre + "mdemb/dropped/.hidden is read by no known package: testing everything"}},
		// A pattern the rule cannot read leaves a deleted path unaccounted for,
		// so the whole-suite fallback covers it instead of assuming it was embedded.
		{"a deleted file under a pattern the rule cannot read", []string{"-qemb/other.txt"}, []string{
			pre + "qemb/other.txt is read by no known package: testing everything"}},
		// A non-Go file with a row of its own fires that row alone: the
		// internal/ row matches .go files only.
		{"another package's testdata", []string{"internal/hooks/testdata/github/ping.json"}, []string{
			pre + "internal/hooks/testdata/github/ping.json changed: read by the tests of internal/hooks internal/dispatch",
			testedNoRace + " m.test/m/internal/dispatch m.test/m/internal/hooks"}},
		// TestEveryKindIsDecided scans the Go files of internal/ for event
		// writers, and rpc imports only the store: the reads row runs it on
		// any .go change under internal/, here a package nothing imports. A
		// non-Go file under internal/ that no row of its own names matches
		// no row, as before the internal/ row, and tests everything.
		{"a go file under internal/", []string{"internal/dispatch/p.go"}, []string{
			pre + "internal/dispatch/p.go changed: read by the tests of internal/rpc",
			testedNoRace + " m.test/m/internal/dispatch m.test/m/internal/rpc"}},
		{"a testdata file under internal/ with no row of its own", []string{"internal/dispatch/testdata/probe.json"}, []string{
			pre + "internal/dispatch/testdata/probe.json is read by no known package: testing everything"}},
		// The root package's scans read every .go file and every import, and
		// none of these six directories (test helpers and generators) is a
		// dependency of the root package or its tests, so no import selects
		// it. Each row prints a line of its own, so one dropped or pointed
		// elsewhere fails here, though the other five still select the root
		// package.
		{"a test helper or a generator under internal/", []string{
			"internal/previewtest/p.go", "internal/scripttest/p.go", "internal/standin/p.go", "internal/storetest/p.go",
			"internal/rpc/gen/p.go", "internal/rpc/clientgen/p.go"}, []string{
			pre + "internal/previewtest/p.go and 5 more under internal/ changed: read by the tests of internal/rpc",
			pre + "internal/previewtest/p.go changed: read by the tests of .",
			pre + "internal/scripttest/p.go changed: read by the tests of .",
			pre + "internal/standin/p.go changed: read by the tests of .",
			pre + "internal/storetest/p.go changed: read by the tests of .",
			pre + "internal/rpc/gen/p.go changed: read by the tests of .",
			pre + "internal/rpc/clientgen/p.go changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/internal/previewtest m.test/m/internal/rpc m.test/m/internal/rpc/clientgen m.test/m/internal/rpc/gen m.test/m/internal/scripttest m.test/m/internal/standin m.test/m/internal/storetest"}},
		{"a file no row knows", []string{"contrib/x.txt", "docs/web.md"}, []string{
			pre + "contrib/x.txt is read by no known package: testing everything"}},
		{"three files no row knows", []string{"contrib/x.txt", "alone/y.txt", "z"}, []string{
			pre + "alone/y.txt (and 2 more) is read by no known package: testing everything"}},
		// The root package's test follows the README's links into docs/.
		{"docs only", []string{"docs/web.md", "docs/new.md"}, []string{
			pre + "docs/new.md and 1 more under docs/ changed: read by the tests of .",
			testedNoRace + " m.test/m"}},
		// What no test reads (the map for agents, which a design that adds a
		// package updates beside it) adds no package.
		{"docs and the map for agents", []string{"docs/design/2026-10-12-a.md", "AGENTS.md"}, []string{
			pre + "docs/design/2026-10-12-a.md changed: read by the tests of .",
			pre + "AGENTS.md changed: no test reads it",
			testedNoRace + " m.test/m"}},
		{"what no test reads", []string{".github/a.yml", ".github/b.yml"}, []string{
			pre + ".github/a.yml and 1 more under .github/ changed: no test reads it",
			pre + "no package changed since " + shortPH + "; no tests to run"}},
		// AGENTS.md is the map of the repository for agents, and CLAUDE.md
		// imports it: no test reads either. A change to them alone tests
		// nothing, and the change that adds a package, which the depot's rule
		// has update the map, tests that package and no other (not
		// everything, as a file no row knows does).
		{"the map for agents", []string{"AGENTS.md", "CLAUDE.md"}, []string{
			pre + "AGENTS.md changed: no test reads it",
			pre + "CLAUDE.md changed: no test reads it",
			pre + "no package changed since " + shortPH + "; no tests to run"}},
		{"a new package and the map that lists it", []string{"AGENTS.md", "newpkg/p.go"}, []string{
			pre + "AGENTS.md changed: no test reads it",
			testedNoRace + " m.test/m/newpkg"}},
		// A file's row is that file only: .yardr/test is not a prefix of
		// .yardr/tests.md, which no row knows.
		{"the script itself", []string{".yardr/test"}, []string{
			pre + ".yardr/test changed: read by the tests of . internal/dispatch",
			testedNoRace + " m.test/m m.test/m/internal/dispatch"}},
		{"a file its name begins", []string{".yardr/tests.md"}, []string{
			pre + ".yardr/tests.md is read by no known package: testing everything"}},
		// conformance/bdp's test runs the scripts under conformance/ and nothing
		// imports it, so the row alone selects it, for any path there. A script
		// no test read would pass the gate and fail CI's conformance job after the
		// landing.
		{"a script under conformance", []string{"conformance/bdp/probe-core.sh", "conformance/bdp/README.md"}, []string{
			pre + "conformance/bdp/README.md and 1 more under conformance/ changed: read by the tests of conformance/bdp",
			testedNoRace + " m.test/m/conformance/bdp"}},
		{"an embedded file", []string{"emb/a.txt"}, []string{
			testedNoRace + " m.test/m/emb m.test/m/top"}},
		{"a go file", []string{"alone/p.go", "docs/web.md"}, []string{
			pre + "docs/web.md changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/alone"}},
		// A test file is compiled into its package's test binary.
		{"a test file", []string{"alone/p_test.go", "docs/web.md"}, []string{
			pre + "docs/web.md changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/alone"}},
		// go.mod moves every package: no selection, and no go list for one.
		{"go.mod", []string{"go.mod", "docs/web.md"}, []string{
			pre + "go.mod or go.sum changed; testing every package"}},
		{"nothing", nil, []string{
			pre + "no package changed since " + shortPH + "; no tests to run"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := rowFixture(t)
			// A plain run is never raced, and says so in its first line and
			// its testing line, unless it has nothing to test: then it makes
			// no claim about how.
			nothing := slices.ContainsFunc(c.want, func(line string) bool { return strings.HasPrefix(line, pre+"no package changed") })
			out, err := plan(t, &fx, script, nothing, c.changed...)
			want := strings.ReplaceAll(strings.Join(c.want, "\n"), shortPH, fx.short)
			if err != nil || out != want {
				t.Errorf("err %v, output:\n%s\nwant:\n%s", err, out, want)
			}
		})
	}
	// A landing (YARDR_LANDING=1): the first line says what runs, and why.
	// When nothing compiled changed, the rest is a plain run's. A code
	// landing runs the selection plus the six black-box suites and says
	// so, with the socket gate's line (the leg runs only when the plain
	// selection holds store, dispatch, bdp or web), the rows that fired, and
	// the testing line naming every package. What cannot be selected
	// (go.mod, go.sum, a deletion, a file no row knows, nothing at all)
	// is the whole suite, and its rest is the gate's line alone.
	const landing = pre + "YARDR_LANDING is set, and "
	const wholeSuffix = ": the whole suite"
	const selectionSuffix = ": the selection plus the six black-box suites (contrib/assembly, contrib/peer, contrib/deploy, contrib/server-yard, contrib/isolated-yard, contrib/release)"
	const skipSocket = pre + "the plain selection holds neither store, dispatch, bdp nor web: skipping the socket suites"
	const runSocketStore = pre + "the plain selection holds store: running the socket suites beside the first run"
	const runSocketWeb = pre + "the plain selection holds web: running the socket suites beside the first run"
	const runSocketAll = pre + "the plain selection holds store dispatch bdp web: running the socket suites beside the first run"
	for _, c := range []struct {
		name    string
		changed []string
		first   string
		rest    []string
	}{
		{"a landing of one design document", []string{"docs/design/2026-10-12-a.md"},
			landing + "nothing compiled changed" + sincePH + unraced, []string{
				pre + "docs/design/2026-10-12-a.md changed: read by the tests of .",
				testedNoRace + " m.test/m"}},
		{"a landing of the starter pack and what no test reads", []string{"packs/starter/roles/builder.md", ".github/a.yml"},
			landing + "packs/starter/roles/builder.md, which a package embeds, changed" + sincePH + selectionSuffix, []string{
				skipSocket,
				pre + "packs/starter/roles/builder.md changed: read by the tests of internal/pack internal/cli",
				pre + ".github/a.yml changed: no test reads it",
				tested + " m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/cli m.test/m/internal/pack m.test/m/packs m.test/m/packtop"}},
		// A script is not compiled code, so the package that runs it is tested
		// without -race.
		{"a landing of a conformance script", []string{"conformance/bdp/probe-core.sh"},
			landing + "nothing compiled changed" + sincePH + unraced, []string{
				pre + "conformance/bdp/probe-core.sh changed: read by the tests of conformance/bdp",
				testedNoRace + " m.test/m/conformance/bdp"}},
		// Nothing to test, so no claim about how: the first line says only what
		// compiled.
		{"a landing of what no test reads", []string{".github/a.yml"},
			landing + "nothing compiled changed" + sincePH, []string{
				pre + ".github/a.yml changed: no test reads it",
				pre + "no package changed since " + shortPH + "; no tests to run"}},
		{"a landing of a go file", []string{"docs/web.md", "alone/p.go"},
			landing + "alone/p.go changed" + sincePH + selectionSuffix, []string{
				skipSocket,
				pre + "docs/web.md changed: read by the tests of .",
				tested + " m.test/m m.test/m/alone m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard"}},
		{"a landing of a test file", []string{"alone/p_test.go"},
			landing + "alone/p_test.go changed" + sincePH + selectionSuffix, []string{
				skipSocket,
				tested + " m.test/m/alone m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard"}},
		{"a landing of go.mod", []string{"go.mod", "docs/web.md"},
			landing + "go.mod changed" + sincePH + wholeSuffix, []string{runSocketAll}},
		{"a landing of go.sum", []string{"go.sum"},
			landing + "go.sum changed" + sincePH + wholeSuffix, []string{runSocketAll}},
		{"a landing of an embedded file", []string{"docs/web.md", "emb/a.txt"},
			landing + "emb/a.txt, which a package embeds, changed" + sincePH + selectionSuffix, []string{
				skipSocket,
				pre + "docs/web.md changed: read by the tests of .",
				tested + " m.test/m m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/emb m.test/m/top"}},
		{"a landing of a file no row knows", []string{"docs/web.md", "contrib/x.txt"},
			landing + "contrib/x.txt, which is read by no known package, changed" + sincePH + wholeSuffix, []string{runSocketAll}},
		// What embedded a file that is gone cannot be asked any more.
		{"a landing that deletes a file", []string{"-docs/web.md"},
			landing + "docs/web.md was deleted" + sincePH + wholeSuffix, []string{skipSocket}},
		// A move deletes the old path too, and what embedded it cannot be
		// asked any more. It used to read as one new file: nothing compiled.
		{"a landing that moves a file out of an embedded glob", []string{"globemb/pages/b.md -> docs/design/b.md"},
			landing + "globemb/pages/b.md was deleted" + sincePH + wholeSuffix, []string{skipSocket}},
		// The whole suite either way. What tells a page that is known from a file
		// nobody reads is the socket line, which goes by the plain selection: the
		// package and its importer hold none of the four suites, where a file the
		// plain run cannot place selects everything.
		{"a landing that deletes a page of a glob beside the package's Go file", []string{"-mdemb/a.md"},
			landing + "mdemb/a.md was deleted" + sincePH + wholeSuffix, []string{skipSocket}},
		{"a landing that moves a page out of a glob beside the package's Go file", []string{"mdemb/b.md -> docs/design/b.md"},
			landing + "mdemb/b.md was deleted" + sincePH + wholeSuffix, []string{skipSocket}},
		{"a landing of nothing", nil,
			landing + "nothing changed" + sincePH + wholeSuffix, []string{skipSocket}},
		// A Go change runs the selection plus the six while its plain
		// selection excludes the socket suites: the gate skips the leg.
		// A change to internal/rpc selects store as an importer: the
		// gate runs the leg, still on the plain selection alone.
		{"a landing touching internal/cli skips the socket suites", []string{"internal/cli/p.go"},
			landing + "internal/cli/p.go changed" + sincePH + selectionSuffix, []string{
				skipSocket,
				pre + "internal/cli/p.go changed: read by the tests of internal/rpc",
				tested + " m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/cli m.test/m/internal/rpc"}},
		{"a landing touching internal/rpc runs the socket suites", []string{"internal/rpc/p.go"},
			landing + "internal/rpc/p.go changed" + sincePH + selectionSuffix, []string{
				runSocketStore,
				pre + "internal/rpc/p.go changed: read by the tests of internal/rpc",
				tested + " m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/rpc m.test/m/internal/store"}},
		{"a landing touching internal/web runs the socket suites", []string{"internal/web/p.go"},
			landing + "internal/web/p.go changed" + sincePH + selectionSuffix, []string{
				runSocketWeb,
				pre + "internal/web/p.go changed: read by the tests of internal/rpc",
				tested + " m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/rpc m.test/m/internal/web"}},
		{"a landing of an unknown file runs the socket suites", []string{"contrib/x.txt"},
			landing + "contrib/x.txt, which is read by no known package, changed" + sincePH + wholeSuffix, []string{runSocketAll}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := rowFixture(t)
			first, rest, err := planned(t, &fx, script, []string{"YARDR_LANDING=1"}, c.changed...)
			firstWant := strings.ReplaceAll(c.first, sincePH, fx.since)
			want := strings.ReplaceAll(strings.Join(c.rest, "\n"), shortPH, fx.short)
			if err != nil || first != firstWant || rest != want {
				t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s\n%s", err, first, rest, firstWant, want)
			}
			// A landing that changed code, or whose change cannot be selected,
			// is raced; only a landing of nothing compiled tests without -race.
			if (strings.HasSuffix(c.first, selectionSuffix) || strings.HasSuffix(c.first, wholeSuffix)) && strings.Contains(first+"\n"+rest, "without -race") {
				t.Errorf("a landing of code tests without -race:\n%s\n%s", first, rest)
			}
		})
	}
	// Run, not planned, a plain run tests its selection with a go test that
	// has no -race, whatever it changed (docs/testing.md R4), and so does a
	// landing of nothing compiled: without vet for linux or socket suites.
	// The selection is the packages the table's rows name for the changed
	// files, the root package's among them; a file no row knows and go.mod
	// make it every package. A leaf selection takes no race lock, and its
	// home stays empty: a run that raced would make the lock there and
	// queue for it. A selection that covers the whole suite queues on it
	// as class 1, so those rows set YARDR_RACE_HELD, as the landing rows
	// below do: the worker re-enters from the script's path and cannot
	// start from this test's sh -c. The lock's own tests run those legs
	// from a file and pin the queueing. The go it runs is the real
	// one for the list of packages, with this test's home, and writes down
	// every other call. Each run's test line ends with the base it selected
	// from and the number of files the row changed.
	for _, c := range []struct {
		name    string
		env     []string // beyond the plain run's: a landing's mark, or what the caller started the run with
		changed []string
		first   string
		calls   []string
		steps   []string
	}{
		// A script under conformance/ marks the run for conformance/bdp's test. The
		// fake go writes the mark down as a prefix of every call it gets, so the
		// rows below that have none show their run was not marked.
		{"a plain run of the docs and a conformance script runs without -race, marked for conformance/bdp's test", nil, []string{"docs/api.md", "docs/design/2026-10-12-a.md", "conformance/bdp/probe-core.sh"},
			pre + "what changed" + sincePH + plainWhy,
			[]string{"conformance vet ./...", "conformance build ./...", "conformance " + hostScanCall, "conformance " + staticCall, "conformance test m.test/m m.test/m/conformance/bdp m.test/m/internal/rpc"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test m.test/m m.test/m/conformance/bdp m.test/m/internal/rpc"}},
		{"a landing of one design document runs without -race", []string{"YARDR_LANDING=1"}, []string{"docs/design/2026-10-12-a.md"},
			landing + "nothing compiled changed" + sincePH + unraced,
			[]string{"vet ./...", "build ./...", hostScanCall, staticCall, "test m.test/m"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test m.test/m"}},
		// A landing races compiled code; a plain run does not. The mark is the run's
		// to give: one the caller had is dropped, or the script would run in every
		// whole suite.
		{"a plain run of a go file runs without -race, and drops a conformance mark the caller had", []string{"YARDR_CONFORMANCE=1"}, []string{"alone/p.go"},
			pre + "what changed" + sincePH + plainWhy,
			[]string{"vet ./...", "build ./...", hostScanCall, staticCall, "test m.test/m/alone"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test m.test/m/alone"}},
		{"a plain run of a file no row knows tests every package without -race", []string{"YARDR_RACE_HELD=1"}, []string{"contrib/x.txt"},
			pre + "what changed" + sincePH + plainWhy,
			[]string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./..."},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test ./..."}},
		// A whole suite is marked when a path under conformance/ is among what
		// changed, and was not for the file no row knows above.
		{"a plain run of go.mod and a conformance script tests every package without -race, marked for conformance/bdp's test", []string{"YARDR_RACE_HELD=1"}, []string{"go.mod", "conformance/bdp/probe-core.sh"},
			pre + "what changed" + sincePH + plainWhy,
			[]string{"conformance vet ./...", "conformance build ./...", "conformance " + hostScanCall, "conformance " + staticCall, "conformance test ./..."},
			[]string{"gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test ./..."}},
		// Nothing changed: no package to test, and an empty list to count. The
		// count's grep -c . exits 1 for it, which must not end the run under
		// set -e before the test line says 0 files (yardr-js99).
		{"a plain run of nothing changed tests nothing and counts no file", nil, nil,
			pre + "what changed" + sincePH,
			[]string{"vet ./...", "build ./...", hostScanCall, staticCall},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := rowFixture(t)
			realGo := needTool(t, "go")
			fake, _ := fakeBins(t, map[string]string{
				"go": "#!/bin/sh\nif [ \"$1\" = list ]; then HOME=$REAL_HOME exec \"$REAL_GO\" \"$@\"; fi\necho \"${YARDR_CONFORMANCE:+conformance }${GOOS:+$GOOS }$*\" >>\"$FAKE/calls\"\n",
			})
			home := t.TempDir()
			env := append([]string{"YARDR_TEST_PLAN=", "HOME=" + home, "REAL_HOME=" + os.Getenv("HOME"), "FAKE=" + fake, "REAL_GO=" + realGo, pathWith(fake)}, c.env...)
			first, rest, err := planned(t, &fx, script, env, c.changed...)
			firstWant := strings.ReplaceAll(c.first, sincePH, fx.since)
			if err != nil || first != firstWant {
				t.Errorf("err %v, output:\n%s\n%s", err, first, rest)
			}
			wantGoCalls(t, fake, c.calls)
			// Each step is timed, choosing the packages too, after the first
			// line: that one says which run it is.
			wantSteps(t, rest, c.steps)
			wantNear(t, rest)
			// No lock: the home never saw the yard's directory, and the test
			// line says the run waited for nothing.
			if _, err := os.Stat(filepath.Join(home, ".yardr")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the run made the yard's directory in its home, so it took the race lock: %v", err)
			}
			// The line closes with what the run compared with: the fixture's
			// base, and the files this row changed, each counted once.
			wantCompared := fmt.Sprintf(" (base %s, %d files changed)", fx.short, len(c.changed))
			if !regexp.MustCompile(`(?m)^test: sh \.yardr/test @ [0-9a-f]+: pass, [0-9]+ packages ok, 0 failed, [0-9]+ s, waited 0 s` + regexp.QuoteMeta(wantCompared) + `$`).MatchString(rest) {
				t.Errorf("the output has no test line that waited 0 s and ends with %q:\n%s", wantCompared, rest)
			}
		})
	}
	// Run, not planned, a landing over a code change runs the selection
	// plus all six black-box suites (the first line and the go test call
	// both name them), beside the socket leg when the plain selection
	// holds one of its packages: a change the socket suites cannot
	// reach starts no leg, and one over internal/rpc or internal/web
	// starts it. A landing over an unknown file is still the whole
	// suite. The go it runs is the real one for the list of packages
	// and writes down every other call. Each landing's test line ends with the
	// base it selected from and the one file the row changed.
	const selCLI = "m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/cli m.test/m/internal/rpc"
	const selRPC = "m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/rpc m.test/m/internal/store"
	const selWEB = "m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard m.test/m/internal/rpc m.test/m/internal/web"
	for _, c := range []struct {
		name    string
		changed string
		reason  string
		suffix  string
		line    string
		calls   []string
		steps   []string
		load    []string // the machine's load, where a row means one: else the quiet one scriptEnv pins
	}{
		{"a landing over internal/cli starts no socket leg", "internal/cli/p.go", "internal/cli/p.go changed", selectionSuffix, skipSocket,
			[]string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race " + selCLI},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "env GOOS=linux go vet ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test -race " + selCLI}, nil},
		{"a landing over internal/rpc starts the socket leg", "internal/rpc/p.go", "internal/rpc/p.go changed", selectionSuffix, runSocketStore,
			[]string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race " + selRPC, "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "env GOOS=linux go vet ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test -race " + selRPC,
				"env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}, nil},
		// A loaded machine, on the row that starts the socket leg: the selection's
		// race leg takes the cores the load leaves it (gatepar), and the suites
		// beside it stay go's default. The root package has no seconds to spare
		// (yardr-fvkm), so this row replaces one instead of adding one.
		{"a landing over internal/web starts the socket leg, and on a loaded machine runs its race leg with -p=2", "internal/web/p.go", "internal/web/p.go changed", selectionSuffix, runSocketWeb,
			[]string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race -p=2 " + selWEB, "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "env GOOS=linux go vet ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test -race -p=2 " + selWEB,
				"env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"},
			[]string{"YARDR_TEST_LOADAVG=40", "YARDR_TEST_CORES=10"}},
		{"a landing over an unknown file starts the socket leg", "contrib/x.txt", "contrib/x.txt, which is read by no known package, changed", wholeSuffix, runSocketAll,
			[]string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race ./...", "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"},
			[]string{"go list -test ./...", "gofmt -l .", "shellcheck", "go vet ./...", "env GOOS=linux go vet ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test -race ./...",
				"env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := rowFixture(t)
			realGo := needTool(t, "go")
			fake, _ := fakeBins(t, map[string]string{
				"go": "#!/bin/sh\nif [ \"$1\" = list ]; then exec \"$REAL_GO\" \"$@\"; fi\necho \"${YARDR_TEST_RPC:+rpc }${GOOS:+$GOOS }$*\" >>\"$FAKE/calls\"\n",
			})
			first, rest, err := planned(t, &fx, script, append([]string{"YARDR_LANDING=1", "YARDR_TEST_PLAN=", "YARDR_RACE_HELD=1", "FAKE=" + fake, "REAL_GO=" + realGo, pathWith(fake)}, c.load...), c.changed)
			if err != nil || first != landing+c.reason+fx.since+c.suffix {
				t.Errorf("err %v, output:\n%s\n%s", err, first, rest)
			}
			if !strings.Contains(rest, c.line+"\n") {
				t.Errorf("the output has no gate line %q in:\n%s", c.line, rest)
			}
			// One line says the -p, and only where the load made one.
			var wantPar []string
			if c.load != nil {
				wantPar = []string{"test: go test -p=2 (load 40 on 10 cores)"}
			}
			if got := regexp.MustCompile(`(?m)^test: go test -p=.*$`).FindAllString(rest, -1); !slices.Equal(got, wantPar) {
				t.Errorf("the output's -p lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantPar, "\n"))
			}
			wantGoCalls(t, fake, c.calls)
			wantSteps(t, rest, c.steps)
			wantNear(t, rest)
			// A landing's test line ends with what it compared with as a plain
			// run's does: the fixture's base, and the one file the row changed.
			wantCompared := fmt.Sprintf(" (base %s, 1 files changed)", fx.short)
			if !regexp.MustCompile(`(?m)^test: sh \.yardr/test @ [0-9a-f]+: pass, [0-9]+ packages ok, 0 failed, [0-9]+ s, waited [0-9]+ s` + regexp.QuoteMeta(wantCompared) + `$`).MatchString(rest) {
				t.Errorf("the output has no test line ending with %q:\n%s", wantCompared, rest)
			}
		})
	}
	t.Run("the near-ceiling warning is shown when gofmt fails first", func(t *testing.T) {
		t.Parallel()
		fx := rowFixture(t)
		fake, _ := fakeBins(t, map[string]string{
			"gofmt": "#!/bin/sh\necho testdata/near.go\n",
		})
		first, rest, err := planned(t, &fx, script, []string{
			"YARDR_TEST_PLAN=", "YARDR_RACE_HELD=1", "FAKE=" + fake, pathWith(fake),
		}, "docs/web.md")
		if err == nil || !strings.HasPrefix(first, pre+"what changed ") {
			t.Errorf("err %v, first line %q, want a failed gate run after its run description", err, first)
		}
		wantNear(t, rest)
		if !strings.Contains(rest, "gofmt needed on:\ntestdata/near.go") || strings.Contains(rest, "file size budgets") {
			t.Errorf("output did not stop at the gofmt failure:\n%s", rest)
		}
	})
	// A row whose package is gone fails the run, whatever changed. A plain run
	// reads the table in its selection, ahead of its first line as a landing's
	// does, so the complaint is all it says.
	t.Run("a stale row", func(t *testing.T) {
		t.Parallel()
		fx := rowFixture(t)
		stale := strings.Replace(script, "\nreads='\n", "\nreads='\nnowhere/ internal/pack internal/gone\n", 1)
		first, rest, err := planned(t, &fx, stale, nil, "docs/web.md")
		if want := pre + "the row for nowhere/ in " + yardTest + " names internal/gone, which is no package here"; err == nil || first != want || rest != "" {
			t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s", err, first, rest, want)
		}
	})
	// A row for a directory the change deletes is skipped, not stale: the
	// branch removes the row, but a landing runs this script as it is on
	// the base, whose row still names the directory. A row for a
	// directory in neither stays a failure.
	t.Run("a row for a directory the change deletes", func(t *testing.T) {
		t.Parallel()
		fx := rowFixture(t)
		deleted := strings.Replace(script, "\nreads='\n", "\nreads='\nfakepkg/ fakepkg .\n", 1)
		out, err := plan(t, &fx, deleted, false, "-fakepkg/p.go")
		if want := strings.Join([]string{
			pre + "the row for fakepkg/ in " + yardTest + " names fakepkg, which this change deletes: skipping the row",
			pre + "fakepkg/p.go changed: read by the tests of fakepkg .",
			testedNoRace + " m.test/m",
		}, "\n"); err != nil || out != want {
			t.Errorf("err %v, output:\n%s\nwant:\n%s", err, out, want)
		}
		// The landing that failed for yardr-d860: base's copy, over a
		// change that deletes a rowed directory, is the whole suite,
		// not a stale row.
		first, rest, err := planned(t, &fx, deleted, []string{"YARDR_LANDING=1"}, "-fakepkg/p.go")
		if want := landing + "fakepkg/p.go was deleted" + fx.since + wholeSuffix; err != nil || first != want || rest != skipSocket {
			t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s\n%s", err, first, rest, want, skipSocket)
		}
		// A directory move is the deletion of its files and the addition of
		// the new ones, not a rename: git's rename detection used to hide the
		// deletion, which let a landing reach pick() with the base's row
		// still naming fakepkg/ instead of taking the whole-suite path.
		out, err = plan(t, &fx, deleted, false, "fakepkg/p.go -> moved/p.go")
		if want := strings.Join([]string{
			pre + "the row for fakepkg/ in " + yardTest + " names fakepkg, which this change deletes: skipping the row",
			pre + "fakepkg/p.go changed: read by the tests of fakepkg .",
			testedNoRace + " m.test/m m.test/m/moved",
		}, "\n"); err != nil || out != want {
			t.Errorf("err %v, output:\n%s\nwant:\n%s", err, out, want)
		}
		first, rest, err = planned(t, &fx, deleted, []string{"YARDR_LANDING=1"}, "fakepkg/p.go -> moved/p.go")
		if want := landing + "fakepkg/p.go was deleted" + fx.since + wholeSuffix; err != nil || first != want || rest != skipSocket {
			t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s\n%s", err, first, rest, want, skipSocket)
		}
		stale := strings.Replace(deleted, "\nreads='\n", "\nreads='\nnowhere/ nowhere\n", 1)
		first, rest, err = planned(t, &fx, stale, nil, "-fakepkg/p.go")
		if want := pre + "the row for nowhere/ in " + yardTest + " names nowhere, which is no package here"; err == nil || first != want || rest != "" {
			t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s", err, first, rest, want)
		}
	})
	// A clone reached through a symlink (/tmp for /private/tmp on a Mac) plans
	// as it does by its resolved path (yardr-w6mw). git prints the work tree's
	// physical path, and go list names a package's directory from $PWD when that
	// names the working directory, so a shell that went in through the link
	// starts the script with PWD at the link, and no directory then starts with
	// the root: every row names a package that is no package here. planned's
	// variables come last, so the PWD here is the script's. The link stands for a
	// symlinked parent and adds a path component, so the two spellings differ in
	// length and a cut at the root's length cannot come out right by chance. The
	// landing is the other reader of those directories: it finds the six
	// black-box suites by them.
	t.Run("a clone reached through a symlink", func(t *testing.T) {
		t.Parallel()
		fx := rowFixture(t)
		via := filepath.Join(t.TempDir(), "via")
		if err := os.Symlink(filepath.Dir(fx.dir), via); err != nil {
			t.Fatal(err)
		}
		through := "PWD=" + filepath.Join(via, filepath.Base(fx.dir))
		first, rest, err := planned(t, &fx, script, []string{through}, "alone/p.go", "docs/web.md")
		firstWant := "test: what changed" + fx.since + plainWhy
		want := strings.Join([]string{
			pre + "docs/web.md changed: read by the tests of .",
			testedNoRace + " m.test/m m.test/m/alone",
		}, "\n")
		if err != nil || first != firstWant || rest != want {
			t.Errorf("err %v, output:\n%s\n%s\nwant:\n%s\n%s", err, first, rest, firstWant, want)
		}
		first, rest, err = planned(t, &fx, script, []string{"YARDR_LANDING=1", through}, "alone/p.go", "docs/web.md")
		firstWant = landing + "alone/p.go changed" + fx.since + selectionSuffix
		want = strings.Join([]string{
			skipSocket,
			pre + "docs/web.md changed: read by the tests of .",
			tested + " m.test/m m.test/m/alone m.test/m/contrib/assembly m.test/m/contrib/deploy m.test/m/contrib/isolated-yard m.test/m/contrib/peer m.test/m/contrib/release m.test/m/contrib/server-yard",
		}, "\n")
		if err != nil || first != firstWant || rest != want {
			t.Errorf("a landing: err %v, output:\n%s\n%s\nwant:\n%s\n%s", err, first, rest, firstWant, want)
		}
	})
}

// What go vet said on 7 Oct 2026, when a file of the shared build cache was
// gone under a run.
const cacheLost = "vet: internal/store/sources.go:10:2: could not import yardr.dev/yardr/internal/source (open ../../../../Library/Caches/go-build/43/439f5c1e-d: no such file or directory)"

// fakeLog is what the fakes wrote down in the file of that name in their
// directory, less its last newline: nothing if they wrote none.
func fakeLog(fake, name string) string {
	b, _ := os.ReadFile(filepath.Join(fake, name))
	return strings.TrimSpace(string(b))
}

// splitLines is the lines of a text less its last newline: none for none.
func splitLines(s string) []string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// maxOverlap is the most re-runs a fake go's journal (r1go's FAKE_TRACK) shows
// running at once: it replays the start and end lines in the order the fake
// appended them, which is the order the events happened in.
func maxOverlap(journal string) int {
	running, most := 0, 0
	for _, line := range splitLines(journal) {
		switch {
		case strings.HasPrefix(line, "start "):
			running++
		case strings.HasPrefix(line, "end "):
			running--
		}
		most = max(most, running)
	}
	return most
}

// wantCallsAnyOrder checks the calls a fake go wrote down, sorted, against
// want, which the caller gives sorted: a case about which calls were made, not
// in what order.
func wantCallsAnyOrder(t *testing.T, fake string, want []string) {
	t.Helper()
	got := strings.Split(fakeLog(fake, "calls"), "\n")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("go was run as:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantGoCalls checks the calls the fake go wrote down against want, in order,
// but for the landing's socket step: it runs beside go test -race, so which of
// the two go is called for first is not told, and its calls are compared after
// the others, where its output is.
func wantGoCalls(t *testing.T, fake string, want []string) {
	t.Helper()
	var ran, beside []string
	for _, call := range strings.Split(fakeLog(fake, "calls"), "\n") {
		if strings.HasPrefix(call, "rpc ") {
			beside = append(beside, call)
		} else {
			ran = append(ran, call)
		}
	}
	if got, want := strings.Join(append(ran, beside...), "\n"), strings.Join(want, "\n"); got != want {
		t.Errorf("go was run as:\n%s\nwant:\n%s", got, want)
	}
}

// tookLine is the line a run prints of the seconds a step took.
var tookLine = regexp.MustCompile(`(?m)^test: (.*) took \d+ s$`)

// wantSteps checks the steps a run's output says it timed, in the order it ran
// them.
func wantSteps(t *testing.T, out string, want []string) {
	t.Helper()
	var took []string
	for _, m := range tookLine.FindAllStringSubmatch(out, -1) {
		took = append(took, m[1])
	}
	if !slices.Equal(took, want) {
		t.Errorf("the steps the output times:\n%s\nwant:\n%s", strings.Join(took, "\n"), strings.Join(want, "\n"))
	}
}

// wantEmpty fails the case if a run left anything in its TMPDIR.
func wantEmpty(t *testing.T, tmp string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// wantLoads checks the load factor the fake go below saw on each call, from
// the loads it wrote down: the race leg's go, its reruns with it, has the
// factor of the load the case pinned (25.3 on 10 cores is 2.5), and no other
// call has one. A landing must have run a race leg, so that a go never given
// a factor cannot pass for one that needed none.
func wantLoads(t *testing.T, fake string, landing bool) {
	t.Helper()
	loads, _ := os.ReadFile(filepath.Join(fake, "loads"))
	raceCalls := 0
	for _, call := range strings.Split(strings.TrimSpace(string(loads)), "\n") {
		want := "unset"
		if strings.HasPrefix(call, "test -race ") {
			want = "2.5"
			raceCalls++
		}
		if !strings.HasSuffix(call, " load="+want) {
			t.Errorf("go was run as %q, want it with load=%s", call, want)
		}
	}
	if landing && raceCalls == 0 {
		t.Errorf("a landing ran no race leg in the loads:\n%s", loads)
	}
}

// A go that fails one of its steps (its first argument, "staticcheck" for a go
// run, "rpc" for a call that has YARDR_TEST_RPC: a landing runs that one
// beside its other go test, or "hostscan" for the host name scan's go test,
// which is no test step of the run's own: FAKE_STEP=test counts the tests'
// calls alone, and so the scan's, the first go test of every run, strands none
// of the cases that fail those) the first few times with a line of its own,
// printed as it is (printf, since some shells' echo reads the backslashes a
// failing line can have), and writes
// down every call: the arguments, after "rpc" when the call has
// YARDR_TEST_RPC and after the GOOS it was given, and in goflags, a line a
// call, the GOFLAGS it had, and in loads, a line a call, the YARDR_TEST_LOAD
// it had. FAKE_RPC_TIMES and FAKE_RPC_LINE fail the rpc step a case's own
// number of times with a line of its own, beside the FAKE_STEP failure, so a
// landing can flake in one leg and fail really in the other. FAKE_NUL makes
// each failure print a line holding a NUL byte before its line, as a test that
// prints a value with one in it does: an environment variable holds none, so
// FAKE_LINE cannot. go env answers
// with the two directories FAKE_GOCACHE and FAKE_GOTMPDIR name, as the gate
// asks them of the volumes it writes to, and is no step: it is written down
// nowhere. gofmt finds nothing to format.
const fakeGo = `#!/bin/sh
if [ "$1" = env ]; then
  printf '%s\n%s\n' "$FAKE_GOCACHE" "$FAKE_GOTMPDIR"
  exit 0
fi
echo "${YARDR_TEST_RPC:+rpc }${GOOS:+$GOOS }$*" >>"$FAKE/calls"
echo "${YARDR_TEST_RPC:+rpc }${GOOS:+$GOOS }$* load=${YARDR_TEST_LOAD-unset}" >>"$FAKE/loads"
echo "$GOFLAGS" >>"$FAKE/goflags"
step=$1
[ "$step" != run ] || step=staticcheck
case "$*" in *TestNoFileNamesAMachineHost*) step=hostscan ;; esac
[ -z "$YARDR_TEST_RPC" ] || step=rpc
if [ "$step" = "$FAKE_STEP" ]; then
  n=$(cat "$FAKE/n" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE/n"
  if [ "$n" -le "$FAKE_TIMES" ]; then
    [ -z "$FAKE_NUL" ] || printf 'got {Targets:map[group\000builders:1]}\n' >&2
    printf '%s\n' "$FAKE_LINE" >&2
    exit 1
  fi
fi
if [ "$step" = rpc ] && [ -n "$FAKE_RPC_TIMES" ]; then
  n=$(cat "$FAKE/n-rpc" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE/n-rpc"
  if [ "$n" -le "$FAKE_RPC_TIMES" ]; then
    printf '%s\n' "$FAKE_RPC_LINE" >&2
    exit 1
  fi
fi
echo "ran ${YARDR_TEST_RPC:+rpc }$1"
`

// A yardr that writes down every call, answers bead list with
// YARDR_FAKE_LIST and bead show with YARDR_FAKE_SHOW, mints m-filed for bead
// create, keeping the body it was given, and keeps each bead note as a line:
// the bead's id, a space, the text it was given. The gate files a repeat
// flake through it, or notes the open bead that stands for it. The call
// YARDR_FAKE_REFUSE names ("bead list", "bead note", "bead create") fails, as
// with the yard down.
const fakeYardr = `#!/bin/sh
echo "$*" >>"$FAKE/yardr-calls"
if [ -n "$YARDR_FAKE_REFUSE" ] && [ "$1 $2" = "$YARDR_FAKE_REFUSE" ]; then
  echo "the yard is down" >&2
  exit 1
fi
if [ "$1 $2" = "bead list" ]; then
  printf '%s' "$YARDR_FAKE_LIST"
elif [ "$1 $2" = "bead show" ]; then
  printf '%s' "$YARDR_FAKE_SHOW"
elif [ "$1 $2" = "bead create" ]; then
  cat >"$FAKE/yardr-body"
  echo "m-filed"
elif [ "$1 $2" = "bead note" ]; then
  printf '%s %s\n' "$3" "$(cat)" >>"$FAKE/yardr-notes"
  echo "note 1 on $3"
fi
`

// A df that writes down its arguments and prints a volume that is full, as df
// -Pk prints one (a header and the volume's line, in KiB), so that the gate's
// words for the disk read the same on any machine: 130 MiB free of 460 GiB.
// A directory under FAKE_DF_ROOMY is on a roomy volume and one under
// FAKE_DF_MID on a fuller one, as a yard whose directories are on more than one
// volume has them; neither is set unless a case names it.
const fakeDf = `#!/bin/sh
echo "$*" >>"$FAKE/df-calls"
printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n'
if [ -n "$FAKE_DF_ROOMY" ] && [ "${2#"$FAKE_DF_ROOMY"}" != "$2" ]; then
  printf '/dev/disk5s1 976490576 100000000 876490576 11%% /Volumes/Roomy\n'
elif [ -n "$FAKE_DF_MID" ] && [ "${2#"$FAKE_DF_MID"}" != "$2" ]; then
  printf '/dev/disk4s2 976490576 956490576 20000000 98%% /Volumes/Cache\n'
else
  printf '/dev/disk3s5 482344960 482211840 133120 100%% /System/Volumes/Data\n'
fi
`

// The test command runs a go step once more when it failed because a file
// of Go's build cache was gone, and only then: a second failure stands, a
// step that failed of itself is not run again, and a log that reports a
// race is not run again for the cache either. Both runs' output is
// printed, and a step that failed for good is followed by the lines that
// say what failed: a failing test's report a third time, its own lines
// under it the last. The staticcheck step is one of them: a finding fails the
// run before any test, with the finding among those lines, and so does a tool
// that cannot be fetched or run, which is never skipped. A landing runs the
// socket suites beside the tests, whether those are green or not; each of the
// two is run again by the same rule, either makes the run red, and the socket
// step's output follows the whole of the other's. Every go it runs, each
// run of a step included, has -trimpath in its GOFLAGS, after the caller's
// own, so that the Go cache serves one worktree's results to another.
func TestYardTestRunsAgainWhenTheBuildCacheLostAFile(t *testing.T) {
	t.Parallel()
	const notice = "the Go build cache lost a file under us; running again"
	const failing = "--- FAIL: TestX (0.00s)"
	const failingMsg = "--- FAIL: TestX (0.00s)\n    x_test.go:12: x"
	const compileErr = "internal/foo/foo.go:10:2: undefined: x"
	// A finding as staticcheck prints one: the file, the line and column, the
	// message and the check's name.
	const finding = "internal/foo/foo.go:10:6: func unused is unused (U1000)"
	// What go says where it cannot fetch the tool: no network and nothing in
	// the module cache.
	const unfetched = "go: honnef.co/go/tools/cmd/staticcheck@v0.8.2: dial tcp: lookup proxy.golang.org: no such host"
	// What the host name scan's test prints for a hit: the file and the line,
	// and never the word.
	const hostFinding = "main_test.go:1: NOTES.md:3 names a machine's own host name: write a placeholder in its place"
	const raceLost = cacheLost + "\nWARNING: DATA RACE\n--- FAIL: TestX (0.00s)\nFAIL\nFAIL\tm.test/m 0.123s"
	// Thirty failures are more than the summary holds: its which-lines
	// and why-blocks together are capped at 60.
	manyFails := strings.Repeat("--- FAIL: TestMany (0.00s)\n    many_test.go:1: boom\n", 30)
	staticStep, staticCall := ciStaticcheck(t)
	// The landing rows run at a load of 25.3 on 10 cores: the race leg has -p=3.
	// staticcheck runs after the budgets and before the tests, in both.
	// The host name scan runs after the budgets and before staticcheck, in
	// both, and is no test step: FAKE_STEP=test never counts it.
	landing := []string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race -p=3 ./...", "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}
	plain := []string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./..."}
	noBase := []string{"YARDR_LANDING=1", "YARDR_BASE=nowhere", "YARDR_TEST_LOADAVG=25.3", "YARDR_TEST_CORES=10"}
	m := newModGate(t)
	for _, c := range []struct {
		name   string
		step   string // the step that fails,
		times  string // this many times,
		line   string // saying this
		ok     bool
		calls  []string
		lines  int // how often the output has line
		again  bool
		env    []string // variables of the script's environment beyond the base
		summed string   // the line a failed step's summary starts with
	}{
		// Run plainly it tests what changed; for a landing, everything, and
		// the socket suites again.
		{"build once", "build", "1", cacheLost, true,
			[]string{plain[0], plain[1], plain[1], plain[2], plain[3], plain[4]}, 1, true, nil, ""},
		{"test twice", "test", "2", cacheLost, false,
			[]string{plain[0], plain[1], plain[2], plain[3], plain[4], plain[4]}, 3, true, nil, "test: FAILED: go test ./..."},
		// staticcheck is one of the steps a lost file runs again, and a finding
		// of it fails the run before any test, with the finding in the summary
		// as a compile error is.
		{"staticcheck once", "staticcheck", "1", cacheLost, true,
			[]string{plain[0], plain[1], plain[2], plain[3], plain[3], plain[4]}, 1, true, nil, ""},
		{"a staticcheck finding", "staticcheck", "1", finding, false,
			[]string{plain[0], plain[1], plain[2], plain[3]}, 3, false, nil, "test: FAILED: " + staticStep + "\n" + finding},
		// Where the tool cannot be fetched or run, the run fails, with go's own
		// words in the summary, which a note carries whole: skipping would pass
		// what CI fails on.
		{"a staticcheck that cannot run", "staticcheck", "1", unfetched, false,
			[]string{plain[0], plain[1], plain[2], plain[3]}, 2, false, nil, "test: FAILED: " + staticStep + "\n" + unfetched},
		// The host name scan is run once, whatever it prints: its lines go under
		// the run's prefix with the one that says what the step is, and no
		// retry follows, a lost cache file included, since the scan is
		// deterministic and says the same again.
		{"a failing host name scan", "hostscan", "1", hostFinding, false,
			[]string{plain[0], plain[1], plain[2]}, 1, false, nil, ""},
		{"a host name scan that lost a cache file is not run again", "hostscan", "1", cacheLost, false,
			[]string{plain[0], plain[1], plain[2]}, 1, false, nil, ""},
		{"a failing test", "test", "1", failing, false,
			plain, 3, false, nil, "test: FAILED: go test ./...\n" + failing},
		// The summary carries the failure's own lines under its report:
		// a test's message, a build error with no test in it, and never
		// more than 60 lines over both.
		{"a failing test's message", "test", "1", failingMsg, false,
			plain, 2, false, nil, "test: FAILED: go test ./...\n" + failing + "\n" + failingMsg},
		{"a failing build", "build", "1", compileErr, false,
			[]string{plain[0], plain[1]}, 3, false, nil, "test: FAILED: go build ./...\n" + compileErr},
		{"many failures are capped", "test", "1", manyFails, false,
			plain, 1, false, nil, "test: FAILED: go test ./..."},
		// No step fails: the caller's GOFLAGS are among what every go has.
		{"the caller's GOFLAGS stay", "none", "0", "never printed", true,
			plain, 0, false, []string{"GOFLAGS=-mod=mod"}, ""},
		// Landings without a comparable base (CI's shape): the socket
		// suites run whole, ungated, so these cases exercise the leg
		// itself rather than the gate.
		{"landing: vet once", "vet", "1", cacheLost, true,
			[]string{landing[0], landing[0], landing[1], landing[2], landing[3], landing[4], landing[5]}, 1, true, noBase, ""},
		{"landing: a failing host name scan", "hostscan", "1", hostFinding, false,
			[]string{landing[0], landing[1], landing[2]}, 1, false, noBase, ""},
		{"landing: a failing test", "test", "1", failing, false,
			landing, 3, false, noBase, "test: FAILED: go test -race -p=3 ./...\n" + failing},
		// A landing fails on a finding too, before its race leg and the socket
		// suites beside it start.
		{"landing: a staticcheck finding", "staticcheck", "1", finding, false,
			[]string{landing[0], landing[1], landing[2], landing[3]}, 3, false, noBase, "test: FAILED: " + staticStep + "\n" + finding},
		// The race leg run again for the lost file has the load factor too.
		{"landing: the race leg once", "test", "1", cacheLost, true,
			[]string{landing[0], landing[1], landing[2], landing[3], landing[4], landing[4], landing[5]}, 1, true, noBase, ""},
		// A race accuses the branch whatever the cache lost with it: the
		// step is not run again for the cache, and the flaky retry
		// refuses it for the same reason. Only a race leg, and so only a
		// landing's, can report one.
		{"landing: a race with a lost cache file", "test", "1", raceLost, false,
			landing, 1, false, noBase, "test: FAILED: go test -race -p=3 ./...\nWARNING: DATA RACE"},
		{"landing: a failing socket test", "rpc", "1", failing, false,
			landing, 3, false, noBase, "test: FAILED: env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/\n" + failing},
		{"landing: the socket step once", "rpc", "1", cacheLost, true,
			[]string{landing[0], landing[1], landing[2], landing[3], landing[4], landing[5], landing[5]}, 1, true, noBase, ""},
		{"landing: the socket step twice", "rpc", "2", cacheLost, false,
			[]string{landing[0], landing[1], landing[2], landing[3], landing[4], landing[5], landing[5]}, 3, true, noBase, "test: FAILED: env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := m.box(t, map[string]string{"go": fakeGo})
			out, code := b.run(t, append([]string{"FAKE_STEP=" + c.step, "FAKE_TIMES=" + c.times, "FAKE_LINE=" + c.line}, c.env...)...)
			if (code == 0) != c.ok {
				t.Errorf("exit %d, want ok %v", code, c.ok)
			}
			wantGoCalls(t, b.fake, c.calls)
			// A landing runs a race leg, unless it failed before it had one to run.
			raced := slices.ContainsFunc(c.calls, func(call string) bool { return strings.HasPrefix(call, "test -race ") })
			wantLoads(t, b.fake, slices.Contains(c.env, "YARDR_LANDING=1") && raced)
			// Each of those had -trimpath after the caller's own flags: a
			// line a call, so a go that missed it is told from the rest.
			wantFlags := "-trimpath"
			for _, kv := range c.env {
				if v, ok := strings.CutPrefix(kv, "GOFLAGS="); ok {
					wantFlags = v + " " + wantFlags
				}
			}
			for i, got := range strings.Split(fakeLog(b.fake, "goflags"), "\n") {
				if got != wantFlags {
					t.Errorf("go call %d had GOFLAGS %q, want %q", i+1, got, wantFlags)
				}
			}
			// The socket step's output is whole and after the other's: none
			// of it before the line that says how long go test -race took.
			if at := strings.Index(out, "ran rpc test"); at >= 0 {
				if end := strings.Index(out, "test: go test -race -p=3 ./... took"); end < 0 || at < end {
					t.Errorf("the socket step's output is not after the whole of go test -race's")
				}
			}
			if n := strings.Count(out, c.line); n != c.lines {
				t.Errorf("the output has the failing line %d times, want %d", n, c.lines)
			}
			if strings.Contains(out, notice) != c.again {
				t.Errorf("the output says it ran again: %v, want %v", !c.again, c.again)
			}
			// One line a step says how long it took, both runs of it where
			// there were two: gofmt's, shellcheck's, then go's in the order
			// they ran. The sleep budget, the redaction marker scan and the
			// host name scan are timed too, after the build and before
			// staticcheck and the tests, the scan under a label of its own.
			steps := []string{"gofmt -l .", "shellcheck"}
			for _, call := range slices.Compact(slices.Clone(c.calls)) {
				call = "go " + call
				if after, ok := strings.CutPrefix(call, "go linux "); ok {
					call = "env GOOS=linux go " + after
				} else if after, ok := strings.CutPrefix(call, "go rpc "); ok {
					call = "env YARDR_TEST_RPC=1 go " + after
				} else if call == "go "+hostScanCall {
					call = hostScanStep
				}
				steps = append(steps, call)
			}
			for i, step := range steps {
				if step == hostScanStep || step == staticStep || strings.HasPrefix(step, "go test ") {
					steps = slices.Insert(steps, i, "sleep budgets", "file size budgets", "tell sites", "redaction marker scan")
					break
				}
			}
			wantSteps(t, out, steps)
			// A failed scan ends the run with the line that says what it is,
			// and no other run says it.
			if says := strings.Contains(out, "test: a tracked file names a machine's own host name"); says != (c.step == "hostscan") {
				t.Errorf("the output says what the host name scan is: %v, want %v", says, c.step == "hostscan")
			}
			if strings.Contains(out, "test: FAILED") != (c.summed != "") || !strings.Contains(out, c.summed) {
				t.Errorf("the output's summary of a failed step: want %q", c.summed)
			}
			if c.summed != "" {
				// The summary holds at most 60 lines after its header,
				// however many failures the log names.
				rest := out[strings.Index(out, "test: FAILED:")+len("test: FAILED:"):]
				if end := strings.Index(rest, "\ntest: "); end >= 0 {
					rest = rest[:end]
				}
				if n := strings.Count(rest, "\n") - 1; n > 60 {
					t.Errorf("the failed step's summary holds %d lines, want at most 60", n)
				}
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
			// The log the step's output was kept in is gone again.
			wantEmpty(t, b.tmp)
		})
	}
}

// A go test step that fails runs the failed packages (the FAIL lines) once
// more, alone, with the same flags: when they pass, the step passes, and one
// line starting with `test: flaky:` names the tests that failed the first
// time. A package that fails twice fails the step as before, with the failed
// lines. The plain run does the same as a landing. A run whose log reports a
// data race is never run again: the step fails, naming packages whose output
// reported the race. A test the flaky log already names is filed as a
// backlog P3 Flaky bead carrying its lines. A test and its subtests fail
// together and share one bead, so where an open bead already stands for them
// it is noted with the run's log line instead, and a flake that names a
// test with its subtests files or notes once. The run's own line ends its
// head with the beads it tested (the bead of the session that ran the gate,
// else the beads a train's integration gives, YARDR_TEST_BEADS), so a reader
// knows which change the run was of. Where the yardr CLI is not there the
// log line stays the record.
//
// The rerun's output replaces the first run's, so the log line keeps what the
// first run printed for each failed test, behind a separator: the test's
// `--- FAIL:` line and the lines under it (a subtest has a block of its own,
// its parent's holds it), at most 6 lines of 200 bytes (a longer one as
// its first 120 and its last 77 around three dots), joined by a backslash and
// an n, and 20 blocks to a line. With no FAIL line, one block
// keeps a timeout's panic line and running tests, a fatal error's or panic's
// line and the dump's head, else the first output lines, and a timeout names
// its running tests, a fatal error or panic its crashing test, in the head,
// filing as failures do. The printed line stays short. Only the
// part before the separator says which tests flaked: a line without it, as
// the log held before the separator existed, is all of it.
//
// A failure the disk caused is no flake (yardr-4pwj). A failed test whose first
// run's block (its FAIL line and the lines under it) holds "no space left on
// device", or a failed package with no named test whose output holds it, is
// named as the disk's in one line beside the rerun's result, with the df of
// the volume the run keeps its files on, and is left out of the flaky line, the
// log and the filing, even where the log already names it twice: a run with
// nothing else prints no flaky line, and a test that failed for a reason of its
// own in the same run is a flake as before. The failed packages still run
// again; one that hits the disk again fails the step as a package that fails
// twice does, with a line for the disk's state, and writes no flake.
//
// A row is a whole run of the script, 2 to 3 s apiece, and the rows run in
// parallel: the root package has little room under R1's 60 s (yardr-fvkm).
// A case for flakyopen, flakyfile or diskfailed goes in
// TestYardTestKeepsTheFailingLinesOfAFlake, which runs the functions alone.
func TestYardTestRerunsFailedPackagesOnce(t *testing.T) {
	t.Parallel()
	const pkg = "m.test/m"
	const test = "TestX"
	// The log line's separator, and what joins the lines of a block: a
	// backslash and an n, which a raw string spells.
	const sep, eol = " | ", `\n`
	flakyFail := "--- FAIL: " + test + " (0.00s)\nFAIL\nFAIL\t" + pkg + " 0.123s"
	// Reports as go prints them: a parent with two failing subtests and a
	// message of its own after them, noise from the code under test before,
	// between and after the reports, then a second test.
	nestedFail := "2026/10/23 02:02:23 noise before the reports\n" +
		"--- FAIL: TestX (0.50s)\n" +
		"    --- FAIL: TestX/mail (10.20s)\n" +
		"        x_test.go:604: open /tmp/a: no such file or directory\n" +
		"    --- FAIL: TestX/done (10.38s)\n" +
		"        x_test.go:674: open /tmp/b: no such file or directory\n" +
		"    x_test.go:700: the parent's own message\n" +
		"2026/10/23 02:02:24 noise between the reports\n" +
		"--- FAIL: TestY (0.01s)\n" +
		"    y_test.go:5: boom\n" +
		"2026/10/23 02:02:25 noise after the reports\n" +
		"FAIL\nFAIL\t" + pkg + " 0.123s"
	nestedKept := strings.Join([]string{
		"--- FAIL: TestX (0.50s)" + eol + "    --- FAIL: TestX/mail (10.20s)" + eol + "        x_test.go:604: open /tmp/a: no such file or directory" + eol +
			"    --- FAIL: TestX/done (10.38s)" + eol + "        x_test.go:674: open /tmp/b: no such file or directory" + eol + "    x_test.go:700: the parent's own message",
		"--- FAIL: TestX/mail (10.20s)" + eol + "    x_test.go:604: open /tmp/a: no such file or directory",
		"--- FAIL: TestX/done (10.38s)" + eol + "    x_test.go:674: open /tmp/b: no such file or directory",
		"--- FAIL: TestY (0.01s)" + eol + "    y_test.go:5: boom",
	}, sep)
	// What an earlier log line named when it had the same tests: the head of
	// a line, for the seeded sightings of a run that fails nestedFail.
	nestedPatternFail := strings.ReplaceAll(nestedFail, "TestY", "Test[X]")
	nestedPatternKept := strings.ReplaceAll(nestedKept, "TestY", "Test[X]")
	familyHead := "TestX TestX/done TestX/mail Test[X] (" + pkg + ") passed on rerun"
	// A sighting of another test, whose kept lines mention TestX.
	mentions := "TestOther (m.test/m) passed on rerun" + sep + "--- FAIL: TestOther (0.30s)" + eol + "    x_test.go:9: waiting for TestX to start"
	// A timeout, as go prints it: the panic line, the running tests
	// double-tabbed under a tabbed header, a blank line, then the dump.
	// The head names the running tests; the block keeps the panic line
	// and the entries, not the dump.
	timeoutFail := "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestX (10m0s)\n\t\tTestY (9m59s)\n\n" +
		"goroutine 5 [running]:\ntesting.(*M).startAlarm.func1()\n\t/go/src/testing/testing.go:2959 +0x2c4\nFAIL\t" + pkg + " 600.123s"
	timeoutKept := "panic: test timed out after 10m0s" + eol + "\t\tTestX (10m0s)" + eol + "\t\tTestY (9m59s)"
	// A timeout that caught one test: its repeat files for the stuck test.
	timeoutSingleFail := "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestX (10m0s)\n\n" +
		"goroutine 5 [running]:\ntesting.(*M).startAlarm.func1()\n\t/go/src/testing/testing.go:2959 +0x2c4\nFAIL\t" + pkg + " 600.123s"
	timeoutSingleKept := "panic: test timed out after 10m0s" + eol + "\t\tTestX (10m0s)"
	// A fatal error, as go prints it: the dump's first frames are the
	// runtime's own (internal/runtime on this go), then the test's
	// closure, so the head names the test; the block keeps the fatal
	// line and the dump's head.
	fatalFail := "fatal error: concurrent map writes\n\ngoroutine 8 [running]:\ninternal/runtime/maps.fatal({0x1?, 0x0?})\n" +
		"\t/go/src/runtime/panic.go:1195 +0x20\n" + pkg + ".TestX.func1()\n\tx_test.go:16 +0x60\n" +
		"created by " + pkg + ".TestX in goroutine 4\n\tx_test.go:13 +0x48\nFAIL\t" + pkg + " 0.280s"
	fatalKept := "fatal error: concurrent map writes" + eol + "goroutine 8 [running]:" + eol + "internal/runtime/maps.fatal({0x1?, 0x0?})" + eol +
		"\t/go/src/runtime/panic.go:1195 +0x20" + eol + pkg + ".TestX.func1()" + eol + "\tx_test.go:16 +0x60"
	// A fatal error whose first goroutine holds testing and runtime
	// frames only: no test is named, so the head stays package-only,
	// and the block still keeps the dump.
	fatalNoFrameFail := "fatal error: all goroutines are asleep - deadlock!\n\ngoroutine 1 [chan receive]:\nruntime.gopark()\n" +
		"\t/go/src/runtime/proc.go:424 +0x12c\ntesting.tRunner()\n\t/go/src/testing/testing.go:2258 +0x3b8\nFAIL\t" + pkg + " 0.280s"
	fatalNoFrameKept := "fatal error: all goroutines are asleep - deadlock!" + eol + "goroutine 1 [chan receive]:" + eol + "runtime.gopark()" + eol +
		"\t/go/src/runtime/proc.go:424 +0x12c" + eol + "testing.tRunner()" + eol + "\t/go/src/testing/testing.go:2258 +0x3b8"
	// A TestMain that exits after its last word: no test is named
	// anywhere, so the head stays package-only, and the block keeps
	// the first output lines.
	testMainFail := "about to die\nFAIL\t" + pkg + " 0.219s\nFAIL"
	raceFail := "WARNING: DATA RACE\n" + flakyFail
	// What a first run lost to a full disk prints. A test that builds a binary
	// fails before any logic of its own, with the link's words under its FAIL
	// line (the incident of 9 Nov 2026); a package whose test binary cannot be
	// linked names no test; and a test of its own reason may fail beside it.
	const diskText = "no space left on device"
	const diskLinks = "    x_test.go:12: build: exit status 1\n        # m.test/m\n        link: mapping output file failed: " + diskText + "\n"
	diskFail := "--- FAIL: TestX (0.50s)\n" + diskLinks + "FAIL\nFAIL\t" + pkg + " 0.5s"
	diskPkgFail := "# m.test/m.test\nlink: mapping output file failed: " + diskText + "\nFAIL\t" + pkg + " [build failed]"
	diskPkgMixedFail := "# m.test/disk.test\nlink: mapping output file failed: " + diskText + "\nFAIL\tm.test/disk [build failed]\n" +
		"--- FAIL: TestOther (0.01s)\n    y_test.go:5: boom\nFAIL\nFAIL\t" + pkg + " 0.123s"
	diskMixedFail := "--- FAIL: TestDisk (0.50s)\n" + diskLinks + "--- FAIL: TestOther (0.01s)\n    y_test.go:5: boom\nFAIL\nFAIL\t" + pkg + " 0.123s"
	diskState := " (/System/Volumes/Data has 130 MiB free of 460.0 GiB, 100% used)"
	racePkg, ordinaryPkg := pkg+"/race", pkg+"/ordinary"
	raceFailMixed := "WARNING: DATA RACE\n--- FAIL: TestRace (0.00s)\nFAIL\nFAIL\t" + racePkg + " 0.123s\n" +
		"--- FAIL: TestOrdinary (0.00s)\nFAIL\nFAIL\t" + ordinaryPkg + " 0.123s"
	running := "test: running the failed packages again: " + pkg
	norace := "test: not running the failed packages again: DATA RACE in " + pkg
	title := "Flaky: " + test + " (" + pkg + ")"
	listHeader := "ID                 TRAIN  PRI  TYPE    STAGE    STATUS  GROUP           DEPOT         TITLE\n"
	listRow := func(id, title string) string {
		return fmt.Sprintf("%-18s %-6s %-4s %-7s %-8s %-7s %-15s %-13s %s\n", id, "", "P3", "task", "backlog", "open", "-", "yardr", title)
	}
	other := listHeader + listRow("m-1", "Something else")
	staticStep, staticCall := ciStaticcheck(t)
	plainSteps := []string{"gofmt -l .", "shellcheck", "go vet ./...", "go build ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test ./..."}
	landingSteps := []string{"gofmt -l .", "shellcheck", "go vet ./...", "env GOOS=linux go vet ./...", "sleep budgets", "file size budgets", "tell sites", "redaction marker scan", hostScanStep, staticStep, "go test -race -p=3 ./...",
		"env YARDR_TEST_RPC=1 go test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}
	landing := []string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race -p=3 ./...", "test -race -p=3 " + pkg, "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}
	plain := []string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./...", "test " + pkg}
	landingNoRetry := []string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race -p=3 ./...", "rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/"}
	landingFlakeReal := []string{"vet ./...", "linux vet ./...", hostScanCall, staticCall, "test -race -p=3 ./...", "test -race -p=3 " + pkg,
		"rpc test ./internal/store/ ./internal/dispatch/ ./internal/bdp/ ./internal/web/", "rpc test " + pkg}
	// The load is pinned, so what the race leg is given is known: 25.3 on 10
	// cores is a factor of 2.5 and a -p of 3, which the rerun of its failed
	// packages keeps; the socket suites beside the leg stay go's default.
	noBase := []string{"YARDR_LANDING=1", "YARDR_BASE=nowhere", "YARDR_TEST_LOADAVG=25.3", "YARDR_TEST_CORES=10"}
	// One template repository for every row: each copies it, changes go.mod
	// and runs, so no row commits the same module again.
	m := newModGate(t)
	for _, c := range []struct {
		name          string
		testName      string // override the failed test name
		rerunPackages string // override the packages named on the retry line
		glob          bool   // add a path that an accidental test-name glob would match
		times         string // how often the test step fails: once (flaky) or twice
		ok            bool
		flaked        bool   // the step failed although a leg passed on rerun: its flaky line is still printed and logged
		rpcTimes      string // how often the rpc step fails beside the test step: empty for green
		rpcLine       string // the failure the rpc step fails with: the test step's line when empty
		calls         []string
		env           []string // variables of the script's environment beyond the base
		steps         []string
		line          string          // the failure the step fails with: empty for a flake
		racePkgs      string          // packages whose output includes the race warning
		raced         bool            // the failure reports a race, so there is no rerun
		seed          []time.Duration // ages of the flaky log's prior sightings
		beads         string          // the beads field the run's own line carries: none when empty
		load          string          // the load words the run's own line ends with: the pinned load when empty
		yardr         bool            // a stub yardr is on PATH, answering list and show
		list          string          // what the stub's bead list prints
		show          string          // what the stub's bead show prints
		barePath      bool            // PATH holds no yardr at all, as CI's does not
		create        bool            // the run files the flake through the stub
		depot         string          // the --depot the filing names: empty for none
		tests         string          // the tests the flaky line names, space separated: testName when empty
		kept          string          // what the log line keeps behind the separator: the bare FAIL line when line is empty
		noTests       bool            // the failure names no test, so the flaky line names the package and the log line keeps nothing
		seedAs        string          // the text of each seeded sighting after its sha: the short head when empty
		notes         []string        // "<bead> <test>" for each open bead the run notes with its log line, in order: the test whose pass found it
		foreign       string          // one more seeded line, which names the test only behind its separator
		disk          string          // what the first run lost to the disk, as the line that names the disk says it; none when empty
		diskOnly      bool            // nothing else failed: the run passes with no flaky line, no log line and no filing
		rerunDisk     bool            // the rerun hit the disk too, which a second line says
		volumes       bool            // GOCACHE and GOTMPDIR are set, each on a volume of its own beside TMPDIR's: GOTMPDIR's is the full one, GOCACHE's a fuller one than TMPDIR's
		nul           bool            // each failure prints a line holding a NUL byte before its report
	}{
		{name: "plain: passes on rerun", times: "1", ok: true, calls: plain, steps: plainSteps},
		{name: "plain: fails twice", times: "2", ok: false, calls: plain, steps: plainSteps},
		// A repeat files through the stub: without a depot where the
		// session names none, into YARDR_DEPOT where it does, else into
		// its bead's depot. An open bead carrying the title files
		// nothing. Sightings of any age file, at whatever commit: the
		// seeds are at the run's commit.
		{name: "plain: a repeat flake files a bead", times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: test name glob characters stay literal", testName: "TestX*", glob: true, times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: a repeat flake files into YARDR_DEPOT", times: "1", ok: true, calls: plain, steps: plainSteps,
			env: []string{"YARDR_DEPOT=m"}, seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true, depot: "m"},
		// The session's bead ends the run's own line (beads=), and the
		// filing goes into its bead's depot.
		{name: "plain: a repeat flake files into its bead's depot", times: "1", ok: true, calls: plain, steps: plainSteps,
			env: []string{"YARDR_BEAD=x"}, beads: "x", seed: []time.Duration{24 * time.Hour},
			yardr: true, list: other, show: "  depot m\n", create: true, depot: "m"},
		// An open bead for the test is noted with the run's line, not filed
		// again.
		{name: "plain: an open Flaky bead is noted once", times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{24 * time.Hour, 48 * time.Hour}, yardr: true, list: other + listRow("m-2", title), notes: []string{"m-2 " + test}},
		{name: "plain: an old repeat still files", times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{30 * 24 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: without the yardr CLI a repeat only logs", times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{24 * time.Hour}, barePath: true},
		// The rerun's output replaces the first run's, so the log line keeps
		// the failing lines of each failed test behind a separator, and the
		// printed line stays short.
		{name: "plain: a subtest has a block of its own and its parent's holds it", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: nestedFail, tests: "TestX TestX/done TestX/mail TestY", kept: nestedKept},
		// A failure with no `--- FAIL:` line keeps what the log says
		// instead. A timeout names its running tests in the head, and a
		// repeat files for the stuck test with the dump lines carried.
		// A fatal error names its crashing test past the runtime's own
		// frames, or nothing where there is no test frame. A TestMain
		// that exits names no test, and keeps its last lines.
		{name: "plain: a timeout names its running tests", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: timeoutFail, tests: "TestX TestY", kept: timeoutKept},
		{name: "plain: a timeout's repeat files for the stuck test", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: timeoutSingleFail, kept: timeoutSingleKept,
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: a fatal error names its crashing test", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: fatalFail, kept: fatalKept},
		{name: "plain: a fatal error with no test frame keeps the dump under a package-only head", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: fatalNoFrameFail, noTests: true, kept: fatalNoFrameKept},
		{name: "plain: a TestMain that exits keeps its last lines under a package-only head", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: testMainFail, noTests: true, kept: "about to die"},
		// The run's own line ends with the load the gate measured as it
		// wrote the line: a quiet load and a loaded one in the same form,
		// "load unknown" where the readings are no numbers. The filed body
		// and the note carry the line whole, words with it.
		{name: "plain: the flaky log line ends with a quiet load, and the filed body carries it", times: "1", ok: true, calls: plain, steps: plainSteps,
			env: []string{"YARDR_TEST_LOADAVG=0.7", "YARDR_TEST_CORES=8"}, load: "load 0.7 on 8 cores",
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: the flaky log line ends with a load past the cores, and the note carries it", times: "1", ok: true, calls: plain, steps: plainSteps,
			env: []string{"YARDR_TEST_LOADAVG=72.4", "YARDR_TEST_CORES=10"}, load: "load 72.4 on 10 cores",
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other + listRow("m-2", title), notes: []string{"m-2 " + test}},
		{name: "plain: the flaky log line ends with load unknown when the readings are no numbers", times: "1", ok: true, calls: plain, steps: plainSteps,
			env: []string{"YARDR_TEST_LOADAVG=bogus", "YARDR_TEST_CORES=10"}, load: "load unknown",
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true},
		// A test and its subtests fail together and share one bead. A flake
		// that names a test with two subtests, and another test, files one
		// bead for the three, with the lines whole and the kept ones with
		// them, or notes the open one once, and the other test's beside it.
		{name: "plain: a repeat of a test and its subtests files one bead with the kept lines too", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: nestedFail, tests: "TestX TestX/done TestX/mail TestY", kept: nestedKept,
			seed: []time.Duration{24 * time.Hour}, yardr: true, list: other, create: true,
			seedAs:  "TestX TestX/done TestX/mail (m.test/m) passed on rerun" + sep + "--- FAIL: TestX (0.30s)" + eol + "    x_test.go:9: an older boom",
			foreign: mentions},
		{name: "plain: bracket characters in another test name stay literal across families", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: nestedPatternFail, tests: "TestX TestX/done TestX/mail Test[X]", kept: nestedPatternKept,
			seed:  []time.Duration{24 * time.Hour, 48 * time.Hour},
			yardr: true, list: other + listRow("m-2", title) + listRow("m-3", "Flaky: Test[X] ("+pkg+")"),
			seedAs: familyHead, notes: []string{"m-2 TestX", "m-3 Test[X]"}},
		// Only the part before the separator names the tests that flaked: a
		// test that another test's kept lines mention has no sighting of its
		// own, which would file it.
		{name: "plain: a test named only in another's kept lines is no sighting", times: "1", ok: true, calls: plain, steps: plainSteps,
			seed: []time.Duration{24 * time.Hour, 48 * time.Hour}, yardr: true, list: other,
			seedAs: mentions},
		// A failure the disk caused is no flake: it is named as the disk's,
		// beside the rerun's result, and nothing is logged or filed for it,
		// though the log already names the test twice, the way a repeat files.
		// A package that could not be linked names no test, and is the disk's
		// as a whole. A test that failed for its own reason beside the disk's
		// is a flake as before, and the only one filed. A rerun that hits the
		// disk too fails the step, with the disk's state.
		{name: "plain: a test the disk failed is named as the disk's, and logs and files nothing", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: diskFail, disk: "TestX", diskOnly: true,
			seed: []time.Duration{24 * time.Hour, 48 * time.Hour}, yardr: true, list: other},
		{name: "plain: a package that could not link on a full disk is the disk's as a whole", times: "1", ok: true, calls: plain, steps: plainSteps,
			line: diskPkgFail, disk: "package " + pkg, diskOnly: true, yardr: true, list: other},
		{name: "plain: a package link failure is excluded beside a named test failure", testName: "TestOther", rerunPackages: "m.test/disk " + pkg, times: "1", ok: true,
			calls: []string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./...", "test m.test/disk " + pkg}, steps: plainSteps,
			line: diskPkgMixedFail, disk: "package m.test/disk", tests: "TestOther",
			kept: "--- FAIL: TestOther (0.01s)" + eol + "    y_test.go:5: boom",
			seed: []time.Duration{24 * time.Hour, 48 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: a same-named test in another package stays flaky", testName: "TestShared", rerunPackages: "m.test/disk " + pkg, times: "1", ok: true,
			calls: []string{"vet ./...", "build ./...", hostScanCall, staticCall, "test ./...", "test m.test/disk " + pkg}, steps: plainSteps,
			line: "--- FAIL: TestShared (0.00s)\n    disk_test.go:1: no space left on device\nFAIL\nFAIL\tm.test/disk 0.123s\n" +
				"--- FAIL: TestShared (0.00s)\n    other_test.go:1: assertion failed\nFAIL\nFAIL\t" + pkg + " 0.123s",
			disk: "TestShared", tests: "TestShared",
			kept: "--- FAIL: TestShared (0.00s)" + eol + "    other_test.go:1: assertion failed",
			seed: []time.Duration{24 * time.Hour, 48 * time.Hour}, yardr: true, list: other, create: true},
		{name: "plain: a test that failed for its own reason beside the disk's files alone", times: "1", ok: true, calls: plain, steps: plainSteps,
			testName: "TestOther", line: diskMixedFail, disk: "TestDisk",
			kept:   "--- FAIL: TestOther (0.01s)" + eol + "    y_test.go:5: boom",
			seed:   []time.Duration{24 * time.Hour, 48 * time.Hour},
			seedAs: "TestDisk TestOther (" + pkg + ") passed on rerun",
			yardr:  true, list: other, create: true},
		{name: "plain: a rerun that hits the full disk fails the step with the disk's state", times: "2", ok: false, calls: plain, steps: plainSteps,
			line: diskFail, disk: "TestX", rerunDisk: true},
		// A yard's directories may be on more than one volume: go links a
		// test binary in GOTMPDIR, a tmpfs /tmp holds the gate's own files and
		// the build cache is on a third. The state is the fullest volume's,
		// here GOTMPDIR's, not the one the gate's log is on, in the line of the
		// first run and of the rerun.
		{name: "plain: the disk's state is the fullest volume's, not TMPDIR's", times: "2", ok: false, calls: plain, steps: plainSteps,
			line: diskFail, disk: "TestX", rerunDisk: true, volumes: true},
		// A test may print any byte, a NUL among them (yardr-2147). The log is
		// read as text all the same: a grep that takes it for binary answers
		// that it matches, where the gate reads the names of the failed
		// packages (the rerun ran "file" or nothing) and the summary the
		// failing lines.
		{name: "plain: a failed log holding a NUL byte runs its package again", times: "1", ok: true, calls: plain, steps: plainSteps, nul: true},
		{name: "plain: a log holding a NUL byte has its failing lines summarised", times: "2", ok: false, calls: plain, steps: plainSteps, nul: true},
		// Landings without a comparable base (CI's shape): the socket
		// suites run whole, ungated, so these cases exercise the leg
		// itself rather than the gate.
		{name: "landing: fails twice", times: "2", ok: false, calls: landing, env: noBase, steps: landingSteps},
		{name: "landing: passes on rerun", times: "1", ok: true, calls: landing, env: noBase, steps: landingSteps},
		// Only a race leg, and so only a landing's, can report a race.
		{name: "landing: a race fails without a retry", times: "1", ok: false, calls: landingNoRetry, env: noBase, steps: landingSteps,
			line: raceFail, racePkgs: pkg, raced: true},
		{name: "landing: a race names only the racing package", times: "1", ok: false, calls: landingNoRetry, env: noBase, steps: landingSteps,
			line: raceFailMixed, racePkgs: racePkg, raced: true},
		// A repeat flake on a landing notes its bead and the step passes; a
		// flake beside a real failure in the other leg exits 1.
		{name: "landing: a repeat flake notes its bead and the step passes", times: "1", ok: true, calls: landing, env: noBase, steps: landingSteps,
			seed:  []time.Duration{24 * time.Hour, 48 * time.Hour},
			yardr: true, list: other + listRow("m-2", title), notes: []string{"m-2 " + test}},
		{name: "landing: a flake beside a real failure exits 1", times: "1", ok: false, calls: landingFlakeReal, env: noBase, steps: landingSteps,
			rpcTimes: "2", flaked: true,
			seed:  []time.Duration{24 * time.Hour, 48 * time.Hour},
			yardr: true, list: other + listRow("m-2", title), notes: []string{"m-2 " + test}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			testName := test
			if c.testName != "" {
				testName = c.testName
			}
			// The head of the log line, which the printed line repeats: the
			// tests that failed and their package.
			names := testName
			if c.tests != "" {
				names = c.tests
			}
			head := names + " (" + pkg + ") passed on rerun"
			if c.noTests {
				head = pkg + " passed on rerun"
			}
			flaky := "test: flaky: " + head
			caseTitle := "Flaky: " + testName + " (" + pkg + ")"
			// The load words the run's own line ends with: the quiet load
			// the script's environment pins, the loaded one the landing
			// rows pin, or the case's own.
			load := "load 1.5 on 10 cores"
			if slices.Contains(c.env, "YARDR_LANDING=1") {
				load = "load 25.3 on 10 cores"
			}
			if c.load != "" {
				load = c.load
			}
			// The step a failure summary names: a landing's is raced, a plain
			// run's is not.
			failedStep := "go test ./..."
			if slices.Contains(c.env, "YARDR_LANDING=1") {
				failedStep = "go test -race -p=3 ./..."
			}
			bins := map[string]string{"go": fakeGo, "df": fakeDf}
			if c.yardr {
				bins["yardr"] = fakeYardr
			}
			b := m.box(t, bins)
			if c.glob {
				writeFile(t, b.dir, "TestX-match", "")
			}
			common := gitT(t, b.dir, "rev-parse", "--git-common-dir")
			if !filepath.IsAbs(common) {
				common = filepath.Join(b.dir, common)
			}
			flakyLog := filepath.Join(common, "yardr-flaky.log")
			sha := b.short
			// The sha each line of the log carries, in file order: the run's
			// own is the last.
			var lineShas []string
			// Prior sightings, at the short sha the run appends under unless
			// the case names another, so the log's lines all read as the
			// gate's own. Without a text of their own they are the short
			// lines the log held before the separator existed.
			if len(c.seed) > 0 {
				seedText := testName + " (" + pkg + ") passed on rerun"
				if c.seedAs != "" {
					seedText = c.seedAs
				}
				var seeds []string
				if c.foreign != "" {
					seeds = append(seeds, time.Now().Add(-time.Hour).Format("2006-01-02 15:04:05")+" "+sha+" "+c.foreign)
					lineShas = append(lineShas, sha)
				}
				for _, age := range c.seed {
					seeded := time.Now().Add(-age).Format("2006-01-02 15:04:05") + " " + sha + " " + seedText
					seeds = append(seeds, seeded)
					lineShas = append(lineShas, sha)
				}
				if err := os.WriteFile(flakyLog, []byte(strings.Join(seeds, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			lineShas = append(lineShas, sha)
			// The bead and depot of the run this test is in are cleared first:
			// the script files a repeat into them, and the test's own would
			// leak in. The locale is C: the script sorts test names with sort,
			// whose order for a name with brackets differs by locale, and the
			// rows pin the order it lists and notes them in.
			line := c.line
			if line == "" {
				line = "--- FAIL: " + testName + " (0.00s)\nFAIL\nFAIL\t" + pkg + " 0.123s"
			}
			env := []string{"LC_ALL=C", "YARDR_BEAD=", "YARDR_DEPOT=", "FAKE_STEP=test", "FAKE_TIMES=" + c.times, "FAKE_LINE=" + line}
			if c.barePath {
				env = append(env, "PATH="+b.fake+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
			}
			if c.nul {
				env = append(env, "FAKE_NUL=1")
			}
			if c.rpcTimes != "" {
				rpcLine := c.rpcLine
				if rpcLine == "" {
					rpcLine = line
				}
				env = append(env, "FAKE_RPC_TIMES="+c.rpcTimes, "FAKE_RPC_LINE="+rpcLine)
			}
			if c.yardr {
				env = append(env, "YARDR_FAKE_LIST="+c.list, "YARDR_FAKE_SHOW="+c.show)
			}
			if c.volumes {
				cache, gotmp := filepath.Join(b.fake, "cache"), filepath.Join(b.fake, "gotmp")
				for _, dir := range []string{cache, gotmp} {
					if err := os.Mkdir(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				env = append(env, "FAKE_GOCACHE="+cache, "FAKE_GOTMPDIR="+gotmp, "FAKE_DF_MID="+cache, "FAKE_DF_ROOMY="+b.tmp)
			}
			out, code := b.run(t, append(env, c.env...)...)
			wantCode := 0
			if !c.ok {
				wantCode = 1
			}
			if code != wantCode {
				t.Errorf("exit %d, want %d (ok %v)", code, wantCode, c.ok)
			}
			wantGoCalls(t, b.fake, c.calls)
			wantLoads(t, b.fake, slices.Contains(c.env, "YARDR_LANDING=1"))
			// The rerun is said before it: the failed packages, again. A
			// race is said instead: the failed packages, not run again.
			if c.raced {
				if strings.Contains(out, running+"\n") {
					t.Errorf("the output runs a race again")
				}
				raceMessage := strings.Replace(norace, pkg, c.racePkgs, 1)
				if !strings.Contains(out, raceMessage+"\n") {
					t.Errorf("the output has no %q line", raceMessage)
				}
			} else {
				wantRunning := running
				if c.rerunPackages != "" {
					wantRunning = "test: running the failed packages again: " + c.rerunPackages
				}
				if !strings.Contains(out, wantRunning+"\n") {
					t.Errorf("the output has no %q line", wantRunning)
				}
			}
			// The disk is named in a line for the first run's tests and in
			// another where the rerun hit it, each with the fullest volume df
			// reports for the directories the run writes to; a failure that
			// is not the disk's names it nowhere, and asks df nothing.
			wantDf := 0
			for _, d := range []struct {
				say  bool
				want string
			}{
				{c.disk != "", "test: the disk is full, not a flaky test: " + c.disk + ` failed the first run with "` + diskText + `"` + diskState},
				{c.rerunDisk, "test: the disk is full: the rerun failed with \"" + diskText + `"` + diskState},
			} {
				if d.say {
					wantDf++
					if !strings.Contains(out, d.want+"\n") {
						t.Errorf("the output has no %q line", d.want)
					}
				}
			}
			if c.disk == "" && strings.Contains(out, "the disk is full") || !c.rerunDisk && strings.Contains(out, "the disk is full: the rerun") {
				t.Errorf("the output names the disk for a failure that is not its")
			}
			// df is asked once of each directory a run writes to: TMPDIR's
			// alone, with GOCACHE and GOTMPDIR unset, else the three.
			perLine := 1
			if c.volumes {
				perLine = 3
			}
			calls := splitLines(fakeLog(b.fake, "df-calls"))
			if len(calls) != wantDf*perLine {
				t.Errorf("df was asked %q, want %d calls", calls, wantDf*perLine)
			}
			for _, call := range calls {
				if dir, ok := strings.CutPrefix(call, "-Pk "); !ok {
					t.Errorf("df was run as %q, want -Pk and a directory", call)
				} else if info, err := os.Stat(dir); err != nil || !info.IsDir() {
					t.Errorf("df was asked of %q, which is no directory: %v", dir, err)
				}
			}
			var logged []string
			if (c.ok || c.flaked) && !c.diskOnly {
				// One flaky line names the test and its package.
				n := 0
				for _, line := range strings.Split(out, "\n") {
					if strings.HasPrefix(line, "test: flaky:") {
						n++
						if line != flaky {
							t.Errorf("flaky line %q, want %q", line, flaky)
						}
						if strings.HasPrefix(c.disk, "package ") && strings.Contains(line, strings.TrimPrefix(c.disk, "package ")) {
							t.Errorf("flaky line names the disk-failed package %q: %s", c.disk, line)
						}
					}
				}
				if n != 1 {
					t.Errorf("the output has %d flaky lines, want 1", n)
				}
				// One log line per printed flaky line, in the log the repo
				// owns: the date, the short sha, and the names the printed
				// line carries. A failed run's own sighting is logged with
				// the priors.
				logb, err := os.ReadFile(flakyLog)
				if err != nil {
					t.Fatal(err)
				}
				logged = splitLines(string(logb))
				if strings.HasPrefix(c.disk, "package ") && len(logged) > 0 {
					head, _, _ := strings.Cut(logged[len(logged)-1], sep)
					if strings.Contains(head, strings.TrimPrefix(c.disk, "package ")) {
						t.Errorf("flaky log head names the disk-failed package %q: %s", c.disk, head)
					}
				}
				priors := len(c.seed)
				if c.foreign != "" {
					priors++
				}
				if len(logged) != n+priors {
					t.Errorf("the flaky log has %d lines, want one per printed flaky line (%d) plus the %d priors", len(logged), n, priors)
				}
				dated := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} `)
				wants := []string{pkg, testName}
				if c.noTests {
					wants = []string{pkg}
				}
				for i, line := range logged {
					lineWants := wants
					if i < len(lineShas) {
						lineWants = append(slices.Clone(wants), lineShas[i])
					}
					for _, want := range lineWants {
						if !strings.Contains(line, want) {
							t.Errorf("flaky log line %q, want it to carry %q", line, want)
						}
					}
					if !dated.MatchString(line) {
						t.Errorf("flaky log line %q, want it to start with the date", line)
					}
				}
				// The run's own line is the last: the date, the head the
				// printed line repeats, and, behind the separator, what the
				// first run printed for each failed test, and last the load
				// the gate measured as it wrote the line. A failure that
				// names no test keeps none, and its line is the short one
				// with the load after it.
				if len(logged) > 0 {
					kept := c.kept
					if c.line == "" {
						kept = "--- FAIL: " + testName + " (0.00s)"
					}
					want := sha + " " + head
					if c.beads != "" {
						want += " beads=" + c.beads
					}
					if kept != "" {
						want += sep + kept
					}
					want += " " + load
					if last := logged[len(logged)-1]; len(last) < len("2006-01-02 15:04:05 ") || last[len("2006-01-02 15:04:05 "):] != want {
						t.Errorf("the run's flaky log line is %q, want the date and then %q", last, want)
					}
				}
				if !c.ok {
					if !strings.Contains(out, "test: FAILED") {
						t.Errorf("a step that failed beside its flake is not followed by a failure summary")
					}
				} else if strings.Contains(out, "test: FAILED") {
					t.Errorf("a step that passed on rerun is followed by a failure summary")
				}
			} else if c.diskOnly {
				// Nothing flaky: no flaky line, no log line beyond the priors
				// the case wrote, no failure summary.
				if strings.Contains(out, "test: flaky:") || strings.Contains(out, "test: FAILED") {
					t.Errorf("a run whose only failure was the disk's names a flake or a failure:\n%s", out)
				}
				logb, _ := os.ReadFile(flakyLog)
				if got := splitLines(string(logb)); len(got) != len(c.seed) {
					t.Errorf("the flaky log has %d lines, want the %d the case wrote:\n%s", len(got), len(c.seed), logb)
				}
			} else {
				if strings.Contains(out, "test: flaky:") {
					t.Errorf("a step that failed twice names a flake")
				}
				// No flaky line printed, so no log line either.
				if _, err := os.Stat(flakyLog); !os.IsNotExist(err) {
					t.Errorf("a step that failed twice wrote the flaky log")
				}
				if c.raced {
					// The race is the first line the summary shows, before
					// the failed test and package.
					want := "test: FAILED: " + failedStep + "\nWARNING: DATA RACE"
					if !strings.Contains(out, want) || !strings.Contains(out, "FAIL\t"+pkg) {
						t.Errorf("the output's summary of a failed step: want %q and a FAIL line for %s", want, pkg)
					}
				} else {
					want := "test: FAILED: " + failedStep + "\n--- FAIL: " + testName
					if !strings.Contains(out, want) || !strings.Contains(out, "FAIL\t"+pkg) {
						t.Errorf("the output's summary of a failed step: want %q and a FAIL line for %s", want, pkg)
					}
				}
			}
			// A repeat files a backlog P3 carrying the title, into the
			// session's depot or none; a single sighting, an open Flaky
			// bead, and no CLI file nothing. The body carries the test's
			// lines of the log, and the filed line the minted id.
			ycalls := fakeLog(b.fake, "yardr-calls")
			var created string
			var noteCalls []string
			creates, lists, shows := 0, 0, 0
			for _, call := range strings.Split(ycalls, "\n") {
				switch {
				case strings.HasPrefix(call, "bead create "):
					created = call
					creates++
				case call == "bead list":
					lists++
				case strings.HasPrefix(call, "bead show "):
					shows++
				case strings.HasPrefix(call, "bead note "):
					noteCalls = append(noteCalls, call)
				case call != "":
					t.Errorf("the stub was run for %q", call)
				}
			}
			// One bead for a test and its subtests, however many of their
			// names the flake carries.
			wantCreates := 0
			if c.create {
				wantCreates = 1
			}
			if creates != wantCreates {
				t.Errorf("the run filed %d beads, want %d", creates, wantCreates)
			}
			// An open bead that stands for the test is noted with the line
			// the run added to the log, whole, on stdin, and nothing is filed.
			// The stub keeps each note as the bead's id and the text.
			var wantCalls, wantNotes []string
			for _, n := range c.notes {
				id, _, _ := strings.Cut(n, " ")
				wantCalls = append(wantCalls, "bead note "+id+" -")
				if len(logged) > 0 {
					wantNotes = append(wantNotes, id+" "+logged[len(logged)-1])
				}
			}
			if !slices.Equal(noteCalls, wantCalls) {
				t.Errorf("the run noted:\n%s\nwant:\n%s", strings.Join(noteCalls, "\n"), strings.Join(wantCalls, "\n"))
			}
			gotNotes := splitLines(fakeLog(b.fake, "yardr-notes"))
			if !slices.Equal(gotNotes, wantNotes) {
				t.Errorf("the notes written are:\n%s\nwant the run's own log line, whole, on each:\n%s", strings.Join(gotNotes, "\n"), strings.Join(wantNotes, "\n"))
			}
			for _, note := range gotNotes {
				if !strings.HasSuffix(note, " "+load) {
					t.Errorf("the note written is %q, want it to end with the load %q", note, load)
				}
			}
			for _, n := range c.notes {
				id, noted, _ := strings.Cut(n, " ")
				if want := "test: noted " + id + ": Flaky: " + noted + " (" + pkg + ")\n"; !strings.Contains(out, want) {
					t.Errorf("the output has no %q line", strings.TrimSuffix(want, "\n"))
				}
			}
			if len(c.notes) == 0 && strings.Contains(out, "test: noted") {
				t.Errorf("the output notes a bead where none was to be noted")
			}
			if c.create {
				for _, want := range []string{caseTitle, "--stage backlog -p 3 -b -"} {
					if !strings.Contains(created, want) {
						t.Errorf("the create call %q, want it to carry %q", created, want)
					}
				}
				if c.depot != "" {
					if !strings.Contains(created, "--depot "+c.depot) {
						t.Errorf("the create call %q, want it to name --depot %s", created, c.depot)
					}
				} else if strings.Contains(created, "--depot") {
					t.Errorf("the create call %q, want no --depot", created)
				}
				carried := splitLines(fakeLog(b.fake, "yardr-body"))
				if len(carried) != len(c.seed)+1 {
					t.Errorf("the filed body has %d lines, want the %d sightings", len(carried), len(c.seed)+1)
				}
				for _, line := range carried {
					if !strings.Contains(line, " ("+pkg+") passed on rerun") {
						t.Errorf("the filed body line %q, want the test's log line", line)
					}
				}
				// Whole lines, the kept ones with them: the body is what the
				// log says of the test, here every line that names it in its
				// head, not the one that mentions it behind the separator.
				named := slices.DeleteFunc(slices.Clone(logged), func(line string) bool { return c.foreign != "" && strings.HasSuffix(line, c.foreign) })
				if !slices.Equal(carried, named) {
					t.Errorf("the filed body is:\n%s\nwant the flaky log's lines that name the test:\n%s", strings.Join(carried, "\n"), strings.Join(named, "\n"))
				}
				if len(carried) > 0 {
					if last := carried[len(carried)-1]; !strings.HasSuffix(last, " "+load) {
						t.Errorf("the filed body's last line is %q, want it to end with the load %q", last, load)
					}
				}
				if want := "test: filed m-filed: " + caseTitle + "\n"; !strings.Contains(out, want) {
					t.Errorf("the output has no %q line", strings.TrimSuffix(want, "\n"))
				}
			} else if strings.Contains(out, "test: filed") {
				t.Errorf("the output files a bead where none was to be filed")
			}
			if c.yardr {
				// Every pass that files or notes consults the open beads once,
				// a pass a test and its subtests share; only a case whose bead
				// names a depot asks the CLI for it.
				wantLists := len(c.notes)
				if c.create {
					wantLists++
				}
				if lists != wantLists {
					t.Errorf("the run listed beads %d times, want %d", lists, wantLists)
				}
				wantShows := 0
				if c.show != "" {
					wantShows = 1
				}
				if shows != wantShows {
					t.Errorf("the run showed a bead %d times, want %d", shows, wantShows)
				}
			} else if ycalls != "" {
				t.Errorf("the run called yardr %q with none on PATH", ycalls)
			}
			if c.barePath && strings.Contains(out, "test: warning: cannot ") {
				t.Errorf("a run with no CLI warns that it could not file the repeat, want it to log only")
			}
			wantSteps(t, out, c.steps)
			// The test line: a red run fails naming its failed packages.
			if !c.ok {
				lines := strings.Split(strings.TrimSpace(out), "\n")
				last := lines[len(lines)-1]
				if !strings.Contains(last, ": fail, ") || strings.Contains(last, " 0 failed, ") {
					t.Errorf("test line %q, want fail naming its failed packages", last)
				}
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
			wantEmpty(t, b.tmp)
		})
	}
}

// splitflag is the gate's refusal of a go test step whose flag takes its value
// in the next word (yardr-zn74). again runs a failed package again from the
// step's dash words alone, so `-run ^TestX$` would rerun as `-run <pkg>`, which
// matches no test and passes: a test that fails every time would pass on its
// rerun, and be logged and filed as a flake. The probe cuts the function out of
// .yardr/test and runs it on the words of a step: it prints the first word
// again names in its refusal, and nothing for a step it lets through (a value
// joined to its flag, a boolean flag, a step that is no go test). A row of
// TestYardTestRerunsFailedPackagesOnce is a whole run of the script, 2 to 3 s,
// and a shell reaches this rule alone. The other half is the gate's own run,
// which refuses none of the steps it has. One case runs again itself, cut out
// the same way, on a refused step: where the call is, and what the refusal says.
func TestYardTestRefusesASplitFlag(t *testing.T) {
	t.Parallel()
	b := gateScript(t)
	// The script runs under set -e, where again reads splitflag in a command
	// substitution: a status of its own would end the run without the line that
	// says why, so the probe runs under it too, and a row fails on a non-zero one.
	dir := t.TempDir()
	writeFile(t, dir, "splitflag.sh", "set -e\n"+scriptFunc(t, b, "splitflag")+"\"$@\"\n")
	// again's other functions are not in this probe: a refused step stops at its
	// first lines, and a step it let through would fail on the first of them.
	// The || is the caller's, as the script's own are: only an exit ends the
	// probe there, and a return would go on to print. Nor is the script's own
	// mktemp(), which makes its files in TMPDIR on any system. This mktemp is the
	// probe's: it writes down that it was called and makes no file, so the call
	// shows in the file it names whatever TMPDIR holds.
	writeFile(t, dir, "again.sh", "set -e\nmktemp() { echo called >>\"$MKTEMP_CALLS\"; echo \"$MKTEMP_CALLS.file\"; }\n"+
		scriptFunc(t, b, "splitflag")+scriptFunc(t, b, "again")+"again \"$@\" || echo \"again returned $?\"\n")
	for _, c := range []struct {
		name string
		step string // the words of the step, split on spaces
		want string // the word printed; none for a step that is fine
	}{
		{"a race leg with its joined -p", "go test -race -p=4 ./...", ""},
		{"a socket leg, whose env words come before test", "env YARDR_TEST_RPC=1 go test ./internal/store/", ""},
		{"the ceilings step as it landed", "env YARDR_CEILINGS_BASE=base go test -run=^TestCorePackagesKeepUnderTheirCeilings$ .", ""},
		{"a joined -run", "go test -run=^TestX$ .", ""},
		{"a joined -timeout beside a boolean", "go test -timeout=5m -race ./x", ""},
		{"every boolean flag", "go test -race -v -short -failfast -json -cover ./x", ""},
		{"a dash word before test is no go test flag", "env -u GOFLAGS go test ./x", ""},
		{"a step that is no go test", "go vet ./...", ""},
		{"a split -run", "go test -run ^TestX$ .", "-run"},
		{"a split -count after a boolean", "go test -v -count 2 ./x", "-count"},
		{"the first split flag is the one named", "go test -count 2 -run X ./x", "-count"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, code := runCmd(t, exec.Command("sh", append([]string{filepath.Join(dir, "splitflag.sh"), "splitflag"}, strings.Fields(c.step)...)...))
			if code != 0 {
				t.Fatalf("splitflag %s ended with status %d:\n%s", c.step, code, out)
			}
			if got := strings.TrimSuffix(out, "\n"); got != c.want {
				t.Errorf("splitflag %s printed %q, want %q", c.step, got, c.want)
			}
		})
	}
	// A refused step stops the run before its first run, by an exit, with the
	// one line that says how to write the flag, and before again has made a
	// file, which would be one more for the step's own cleanup to miss.
	t.Run("again refuses a step before it runs", func(t *testing.T) {
		calls := filepath.Join(t.TempDir(), "mktemp")
		cmd := exec.Command("sh", filepath.Join(dir, "again.sh"), "go", "test", "-run", "^TestX$", ".")
		cmd.Env = append(os.Environ(), "MKTEMP_CALLS="+calls)
		out, code := runCmd(t, cmd)
		const want = "test: again: -run takes its value in the next word, which a rerun would drop; write it as -run=<value>\n"
		if out != want || code != 1 {
			t.Errorf("again ended with status %d and printed %q, want status 1 and %q", code, out, want)
		}
		if _, err := os.Stat(calls); err == nil {
			t.Errorf("again called mktemp before it refused the step")
		}
	})
}

// TestYardTestMakesItsTempFilesInTMPDIR checks that the script's mktemp()
// makes the gate's files in TMPDIR on any system. The command it wraps does
// that only where it takes TMPDIR when given no template. GNU's does. macOS's
// makes its file in the user's own temp directory, so a fixture that gives a
// run a TMPDIR of its own and checks with wantEmpty that the run left nothing
// in it could not fail there for a leaked file, as it can on Linux. The probe
// cuts the function out of the script and runs it as the script's calls do:
// bare, for a file, and with -d, for a directory. Each must stand directly in
// the TMPDIR it was given. A macOS session's TMPDIR ends in a slash, so one row
// gives it that too.
func TestYardTestMakesItsTempFilesInTMPDIR(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "mktemp.sh", scriptFunc(t, gateScript(t), "mktemp")+"\"$@\"\n")
	for _, c := range []struct {
		name  string
		args  []string // what the call gives mktemp
		slash string   // what follows the TMPDIR it is given
		dir   bool     // whether it makes a directory
	}{
		{"a file", nil, "", false},
		{"a directory", []string{"-d"}, "", true},
		{"a file, under a TMPDIR that ends in a slash", nil, "/", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			cmd := exec.Command("sh", append([]string{filepath.Join(dir, "mktemp.sh"), "mktemp"}, c.args...)...)
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp+c.slash)
			out, code := runCmd(t, cmd)
			if code != 0 {
				t.Fatalf("mktemp %v ended with status %d:\n%s", c.args, code, out)
			}
			made := strings.TrimSuffix(out, "\n")
			if filepath.Dir(made) != tmp {
				t.Errorf("mktemp %v made %s, want it directly in TMPDIR %s", c.args, made, tmp)
			}
			fi, err := os.Stat(made)
			if err != nil {
				t.Fatal(err)
			}
			if fi.IsDir() != c.dir {
				t.Errorf("mktemp %v made %s, a directory: %v, want %v", c.args, made, fi.IsDir(), c.dir)
			}
		})
	}
}

// utf8Locale names a locale of this machine that reads UTF-8, "" where it has
// none under the usual names. A tool takes a multibyte character for one only
// in such a locale: macOS's tr stops at an invalid sequence in one and passes
// it in C. A case that has to meet that stop sets the locale, then, and does
// not take the one the gate was started in, which on a CI runner may be C.
func utf8Locale() string {
	for _, name := range []string{"C.UTF-8", "en_US.UTF-8", "C.utf8", "en_US.utf8"} {
		cmd := exec.Command("locale", "charmap")
		cmd.Env = append(os.Environ(), "LC_ALL="+name)
		if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) == "UTF-8" {
			return name
		}
	}
	return ""
}

// TestYardTestKeepsTheFailingLinesOfAFlake checks what the flaky log line
// keeps of the first run (flakyfails), the tests a failure names without a FAIL
// line (flakystuck), which of its lines name a test (flakylines), the beads it
// says it tested (flakybeads), which open bead stands for a test (flakyopen)
// and what a repeat does with it (flakyfile), through the script's own
// functions, cut out of it and run on output as go prints it and on a listing
// as yardr prints it: a shell and an awk a case, where a gate run costs
// seconds. That the gate writes the log line and reads it back is
// TestYardTestRerunsFailedPackagesOnce's.
// A block is a test's `--- FAIL:` line and the lines indented deeper
// than it, so a subtest has a block of its own and its parent's holds it;
// output between reports ends a block; a panic's line, which go prints
// unindented after the FAIL line, joins the blocks it follows; a block keeps
// 6 lines of 200 bytes, a longer line as its head and its tail, neither cut
// halving a multibyte character, and a line 20 blocks; control characters
// are dropped. With no FAIL line, one
// block keeps a timeout's panic line and running tests, a fatal error's or
// panic's line and the dump's head, else the first output lines; a timeout
// names its running tests, a fatal error or panic its crashing test past the
// runtime's frames. The summary a failed step prints (--human) shows the
// blocks as lines, and where a test failed by name too, a timeout's block
// after them, which the log line leaves out.
// Only the head of a log line, before the separator, names the tests that
// flaked and the beads it tested. The bead that stands for a test is its
// own, else its top-level test's, else any other subtest's of that one, in
// the packages its title names; with one open the repeat notes it with the
// run's line, with none it files, and a yard that refuses a call only warns.
func TestYardTestKeepsTheFailingLinesOfAFlake(t *testing.T) {
	t.Parallel()
	b := gateScript(t)
	// The functions as the script has them, from the separator to the run's
	// test line: a script the cuts no longer follow fails the test, telling
	// its editor to move the probe with it.
	_, fns, ok := strings.Cut(string(b), "\nflaky_sep=")
	if ok {
		fns, _, ok = strings.Cut("flaky_sep="+fns, "\n# summary prints the run's test line")
	}
	for _, fn := range []string{"flakyfails", "flakystuck", "diskfailed", "inlist", "briefly", "diskvolumes", "diskstate", "flakylines", "flakybeads", "flakyopen", "flakyfile"} {
		ok = ok && strings.Contains(fns, "\n"+fn+"() {")
	}
	if !ok {
		t.Fatalf("cannot cut flakyfails, flakystuck, diskfailed, inlist, briefly, diskvolumes, diskstate, flakylines, flakybeads, flakyopen and flakyfile out of %s: move the probe with the script", yardTest)
	}
	dir := t.TempDir()
	writeFile(t, dir, "probe.sh", fns+"\n\"$@\"\n")
	probe := filepath.Join(dir, "probe.sh")
	// The functions run in a UTF-8 locale where the machine has one, whatever
	// the gate was started in: the script pins the locale of its own tools, and
	// only a tool that reads a multibyte character as one breaks on half of it.
	loc := utf8Locale()
	if loc == "" {
		t.Log("no UTF-8 locale on this machine: the cases run in the gate's own")
	}
	// run calls one of the functions on a file, and returns what it printed
	// less its last newline.
	run := func(t *testing.T, in, fn string, args ...string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(file, []byte(in), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", append([]string{probe, fn}, append(args, file)...)...)
		if loc != "" {
			cmd.Env = append(os.Environ(), "LC_ALL="+loc)
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || stderr.Len() > 0 {
			t.Fatalf("%s: %v\n%s", fn, err, stderr.String())
		}
		return strings.TrimSuffix(string(out), "\n")
	}
	// The cases below share the probe, the stub and the tables, all
	// read-only once built; each writes its own temp dir, so they run in
	// parallel.
	const sep, eol = " | ", `\n`
	block := func(lines ...string) string { return strings.Join(lines, eol) }
	// clipped is a line over 200 characters as the cap keeps it: its first 120
	// characters and its last 77 around three dots, 200 in all.
	clipped := func(s string) string { return s[:120] + "..." + s[len(s)-77:] }
	// A report of seven lines, the fifth 300 characters long: six are kept,
	// the fifth as its first 120 characters and its last 77 around three
	// dots (200 in all), and the seventh is dropped.
	long := "    a_test.go:5: " + strings.Repeat("x", 300)
	// A line of exactly 200 characters, which the cap leaves as it is.
	at200 := "    " + strings.Repeat("e", 196)
	// A message with a long directory in the middle, as the test of a mint
	// that did not answer printed it: the 200 characters went to the path,
	// and the end, which says what happened, was cut.
	mint := `    googlemint_test.go:133: the mint gave "" (""), source google-mail: mint_command ` +
		"/var/folders/ab/" + strings.Repeat("c", 30) + "/T/TestCarryGoogleMailSetsItsMint123456789/002/sources/google-mail/google-mint" +
		": no answer within 30s"
	if len(mint) <= 200 {
		t.Fatalf("the mint's line is %d characters long: it must be over the cap", len(mint))
	}
	// The finder's probe: a message of 130 two-byte characters, 147 characters
	// and 277 bytes, so that it is over the cap only because the cap counts
	// bytes. Both cuts fall inside an é, byte 120 being the first of the 52nd
	// and byte 201 the second of the 92nd: the head keeps 51 of them and the
	// tail the last 38, and neither is halved.
	accents := "    a_test.go:7: " + strings.Repeat("é", 130)
	accentsClipped := "    a_test.go:7: " + strings.Repeat("é", 51) + "..." + strings.Repeat("é", 38)
	if utf8.ValidString(clipped(accents)) {
		t.Fatalf("the probe's line cut by bytes is %q: both its cuts must fall inside a character", clipped(accents))
	}
	// The same line at two depths: 200 characters in a child's block, where
	// the indentation of its report comes off, and 204 in its parent's.
	child := "p_test.go:21: " + strings.Repeat("m", 182)
	// Twenty-five tests fail with a line each: twenty blocks are kept.
	var manyIn, manyBlocks []string
	for i := range 25 {
		manyIn = append(manyIn, fmt.Sprintf("--- FAIL: TestT%02d (0.00s)\n    t_test.go:1: boom %02d", i, i))
		if i < 20 {
			manyBlocks = append(manyBlocks, block(fmt.Sprintf("--- FAIL: TestT%02d (0.00s)", i), fmt.Sprintf("    t_test.go:1: boom %02d", i)))
		}
	}
	// A full disk fails tens of tests, more than the 20 blocks a log line
	// keeps: every one is the disk's, and none takes a block from the test that
	// failed for a reason of its own behind them.
	var diskIn, diskNames []string
	for i := range 25 {
		diskIn = append(diskIn, fmt.Sprintf("--- FAIL: TestD%02d (0.00s)\n    d_test.go:1: write: no space left on device", i))
		diskNames = append(diskNames, fmt.Sprintf("TestD%02d", i))
	}
	// A test that failed in one package and a timeout in another, as a run of
	// several prints them, and a timeout that caught seven tests running.
	// failedThenTimeout is a failure and a timeout in the same package,
	// with no FAIL line between them, so the failure's block is still open
	// when the panic line arrives. The table of the log line and the table
	// of the summary below take these logs alike.
	const (
		failedA           = "--- FAIL: TestA (0.00s)\n    a_test.go:10: got 1, want 2\nFAIL\nFAIL\tm.test/a 0.1s\n"
		timeoutB          = "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestB (10m0s)\n\nFAIL\tm.test/b 600.1s\n"
		timeoutSeven      = "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestT00 (10m0s)\n\t\tTestT01 (10m0s)\n\t\tTestT02 (10m0s)\n\t\tTestT03 (10m0s)\n\t\tTestT04 (10m0s)\n\t\tTestT05 (10m0s)\n\t\tTestT06 (10m0s)\n\nFAIL\tm.test/b 600.1s\n"
		failedThenTimeout = "--- FAIL: TestA (0.00s)\n    a_test.go:10: got 1, want 2\npanic: test timed out after 10m0s\n\trunning tests:\n\t\tTestB (10m0s)\n\nFAIL\tm.test/a 600.1s\n"
	)
	for _, c := range []struct {
		name string
		in   string
		want []string // the blocks, in the order the reports print them
	}{
		{"an assertion", "--- FAIL: TestA (0.00s)\n    a_test.go:10: got 1, want 2\nFAIL\nFAIL\tm.test/a 0.1s\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2")}},
		{"a report with no lines under it", "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tm.test/a 0.1s\n",
			[]string{"--- FAIL: TestA (0.00s)"}},
		// go indents a message's later lines by 8 and prints a blank one as
		// the 8 spaces: neither ends the block, nor is kept.
		{"a message of several lines", "--- FAIL: TestA (0.00s)\n    a_test.go:15: first line\n        \n        third line\n    a_test.go:16: stop here\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:15: first line", "        third line", "    a_test.go:16: stop here")}},
		{"output between reports is not kept", "--- FAIL: TestA (0.00s)\n    a_test.go:1: one\n2026/10/23 02:02:23 noise from the code under test\n    a_test.go:2: under no report\n--- FAIL: TestB (0.00s)\n    b_test.go:1: two\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: one"), block("--- FAIL: TestB (0.00s)", "    b_test.go:1: two")}},
		// The parent's message after its subtest is at the subtest's indent:
		// it ends the subtest's block and belongs to the parent's.
		{"a subtest and its parent's later message", "--- FAIL: TestP (0.01s)\n    --- FAIL: TestP/child (0.00s)\n        p_test.go:21: child went wrong\n    p_test.go:26: parent after\nFAIL\n",
			[]string{
				block("--- FAIL: TestP (0.01s)", "    --- FAIL: TestP/child (0.00s)", "        p_test.go:21: child went wrong", "    p_test.go:26: parent after"),
				block("--- FAIL: TestP/child (0.00s)", "    p_test.go:21: child went wrong"),
			}},
		// Each block is shown as the test would print at the top level: the
		// indentation of its FAIL line comes off its lines.
		{"three deep", "--- FAIL: TestQ (0.00s)\n    --- FAIL: TestQ/mid (0.00s)\n        --- FAIL: TestQ/mid/deep (0.00s)\n            q_test.go:24: deep went wrong\nFAIL\n",
			[]string{
				block("--- FAIL: TestQ (0.00s)", "    --- FAIL: TestQ/mid (0.00s)", "        --- FAIL: TestQ/mid/deep (0.00s)", "            q_test.go:24: deep went wrong"),
				block("--- FAIL: TestQ/mid (0.00s)", "    --- FAIL: TestQ/mid/deep (0.00s)", "        q_test.go:24: deep went wrong"),
				block("--- FAIL: TestQ/mid/deep (0.00s)", "    q_test.go:24: deep went wrong"),
			}},
		{"6 lines of 200 characters", "--- FAIL: TestA (0.00s)\n    a_test.go:1: one\n    a_test.go:2: two\n    a_test.go:3: three\n    a_test.go:4: four\n" + long + "\n    a_test.go:6: six\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: one", "    a_test.go:2: two", "    a_test.go:3: three", "    a_test.go:4: four", long[:120]+"..."+strings.Repeat("x", 77))}},
		// A line over 200 characters keeps its head and its tail, and one at
		// or under it is kept as it is, trailing spaces not counted.
		{"a line of exactly 200 characters is kept whole", "--- FAIL: TestA (0.00s)\n" + at200 + "\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", at200)}},
		{"trailing spaces do not count toward 200", "--- FAIL: TestA (0.00s)\n" + at200 + "     \nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", at200)}},
		// 4 + 116 + 4 + 77: the first 120 are the spaces and the h, the last
		// 77 are the t, and the four characters between go.
		{"a line of 201 characters keeps its head and its tail", "--- FAIL: TestA (0.00s)\n    " + strings.Repeat("h", 116) + "MIDL" + strings.Repeat("t", 77) + "\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    "+strings.Repeat("h", 116)+"..."+strings.Repeat("t", 77))}},
		{"a long path in a message keeps what follows it", "--- FAIL: TestCarryGoogleMailSetsItsMint (30.18s)\n" + mint + "\nFAIL\n",
			[]string{block("--- FAIL: TestCarryGoogleMailSetsItsMint (30.18s)",
				mint[:120]+"..."+"etsItsMint123456789/002/sources/google-mail/google-mint: no answer within 30s")}},
		// Each block shows its lines as the test would print them at the top
		// level, so the indentation comes off before the cap: the child's
		// line is whole, and the parent's, 4 characters longer, is cut.
		{"a subtest's line is cut after its indentation comes off", "--- FAIL: TestP (0.01s)\n    --- FAIL: TestP/child (0.00s)\n        " + child + "\nFAIL\n",
			[]string{
				block("--- FAIL: TestP (0.01s)", "    --- FAIL: TestP/child (0.00s)", clipped("        "+child)),
				block("--- FAIL: TestP/child (0.00s)", "    "+child),
			}},
		// A cut backs off to the edge of the character it would halve (the
		// loop after this table pins how far). The block behind the probe is
		// in the record too, as it was not while tr stopped at the half of an é.
		{"a long line of two-byte characters is cut between them", "--- FAIL: TestA (0.00s)\n" + accents + "\n--- FAIL: TestB (0.00s)\n    b_test.go:1: after\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", accentsClipped), block("--- FAIL: TestB (0.00s)", "    b_test.go:1: after")}},
		// The cap is bytes: four spaces and 98 é are exactly 200 of them,
		// however few characters that is.
		{"a line of exactly 200 bytes of two-byte characters is kept whole", "--- FAIL: TestA (0.00s)\n    " + strings.Repeat("é", 98) + "\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    "+strings.Repeat("é", 98))}},
		{"20 blocks", strings.Join(manyIn, "\n") + "\nFAIL\n", manyBlocks},
		// What the disk failed is no test's, and its block is left out of the
		// log line: the text is on any line of the block, not only the six it
		// would keep, and a test that failed for its own reason beside it, or
		// under a parent the disk failed, is kept.
		{"a block the disk failed is left out", "--- FAIL: TestA (0.00s)\n    a_test.go:1: link: no space left on device\n--- FAIL: TestB (0.00s)\n    b_test.go:1: boom\nFAIL\n",
			[]string{block("--- FAIL: TestB (0.00s)", "    b_test.go:1: boom")}},
		{"a block the disk failed on its ninth line is left out", "--- FAIL: TestA (0.00s)\n" + strings.Repeat("    a_test.go:1: filler\n", 8) + "    a_test.go:9: write: no space left on device\nFAIL\n", nil},
		{"the parent of a subtest the disk failed is left out with it", "--- FAIL: TestP (0.01s)\n    --- FAIL: TestP/child (0.00s)\n        p_test.go:21: write: no space left on device\n    p_test.go:26: parent after\nFAIL\n", nil},
		{"a subtest that failed for its own reason is kept beside the disk's", "--- FAIL: TestP (0.01s)\n    --- FAIL: TestP/disk (0.00s)\n        p_test.go:21: write: no space left on device\n    --- FAIL: TestP/own (0.00s)\n        p_test.go:30: boom\nFAIL\n",
			[]string{block("--- FAIL: TestP/own (0.00s)", "    p_test.go:30: boom")}},
		{"the disk's blocks take none of the 20 from a test that failed for its own reason", strings.Join(diskIn, "\n") + "\n--- FAIL: TestZ (0.00s)\n    z_test.go:1: boom\nFAIL\n",
			[]string{block("--- FAIL: TestZ (0.00s)", "    z_test.go:1: boom")}},
		{"the text is the disk's only exact", "--- FAIL: TestA (0.00s)\n    a_test.go:1: No space left on device\n    a_test.go:2: no space left on a device\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: No space left on device", "    a_test.go:2: no space left on a device")}},
		{"output between reports is no block's, whatever it says", "--- FAIL: TestA (0.00s)\n    a_test.go:1: boom\nlink: no space left on device\nFAIL\n", []string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: boom")}},
		// go prints a test's panic after its FAIL line, unindented, then a
		// stack: the panic's line joins every block open at that point.
		{"a panic", "--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/sub (0.00s)\npanic: boom [recovered]\n\tpanic: boom\n\ngoroutine 7 [running]:\ntesting.tRunner.func1.2({0x1, 0x2})\n\ttesting/testing.go:1631 +0x1c4\nFAIL\tm.test/a 0.1s\n",
			[]string{
				block("--- FAIL: TestA (0.00s)", "    --- FAIL: TestA/sub (0.00s)", "panic: boom [recovered]"),
				block("--- FAIL: TestA/sub (0.00s)", "panic: boom [recovered]"),
			}},
		{"backslashes and tabs as printed", "--- FAIL: TestA (0.00s)\n    a_test.go:12: got \"a\\nb\", want \"a\\tb\" in C:\\dir\\c\tend\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:12: got \"a\\nb\", want \"a\\tb\" in C:\\dir\\c\tend")}},
		{"trailing spaces and carriage returns", "--- FAIL: TestA (0.00s)\r\n    a_test.go:1: one  \r\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: one")}},
		// An escape sequence, a bell, a carriage return inside a line and a
		// delete: none is kept, the rest of the line is.
		{"control characters", "--- FAIL: TestA (0.00s)\n    a_test.go:1: red \x1b[31mbold\x1b[0m bell\a cr\rmid del\x7f end\tstop\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: red [31mbold[0m bell crmid del end\tstop")}},
		// The controls dropped are all below 0x80, which no multibyte
		// character has a byte of, so the characters around them stay whole.
		{"control characters beside multibyte ones", "--- FAIL: TestA (0.00s)\n    a_test.go:1: café \x1b[31m…\x1b[0m — bell\a del\x7f end\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: café [31m…[0m — bell del end")}},
		// A byte that is no character, as a test that prints binary leaves in
		// its message: in a UTF-8 locale macOS's tr stops at it and the rest of
		// the record goes, whatever the cuts do, so the tr is told the C locale
		// as well.
		{"a stray byte that is no character does not end the record", "--- FAIL: TestA (0.00s)\n    a_test.go:2: bad \xc3 byte\n--- FAIL: TestB (0.00s)\n    b_test.go:1: after\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:2: bad \xc3 byte"), block("--- FAIL: TestB (0.00s)", "    b_test.go:1: after")}},
		// A FAIL marker inside a message is the message's text, no report.
		{"a marker inside a message", "--- FAIL: TestA (0.00s)\n    a_test.go:3: output was --- FAIL: TestInner (0.00s)\nFAIL\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:3: output was --- FAIL: TestInner (0.00s)")}},
		{"a test failing in two packages", "--- FAIL: TestA (0.00s)\n    a_test.go:1: in one\nFAIL\nFAIL\tm.test/one 0.1s\n--- FAIL: TestA (0.00s)\n    a_test.go:1: in two\nFAIL\nFAIL\tm.test/two 0.1s\n",
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:1: in one"), block("--- FAIL: TestA (0.00s)", "    a_test.go:1: in two")}},
		// A failure with no `--- FAIL:` line keeps one block of what the
		// log says instead: a timeout's panic line and running entries
		// (not the dump behind the blank line), a fatal error's or
		// panic's line and the dump's head, else the first output lines.
		{"a timeout keeps its panic line and running tests", "ok  \tm.test/a\t0.1s\npanic: test timed out after 10m0s\n\trunning tests:\n\t\tTestA (10m0s)\n\t\tTestA/sub (10m0s)\n\ngoroutine 5 [running]:\ntesting.(*M).startAlarm.func1()\n\t/go/src/testing/testing.go:2959 +0x2c4\nFAIL\tm.test/b 600.1s\n",
			[]string{block("panic: test timed out after 10m0s", "\t\tTestA (10m0s)", "\t\tTestA/sub (10m0s)")}},
		{"a timeout keeps the panic line and five entries", timeoutSeven,
			[]string{block("panic: test timed out after 10m0s", "\t\tTestT00 (10m0s)", "\t\tTestT01 (10m0s)", "\t\tTestT02 (10m0s)", "\t\tTestT03 (10m0s)", "\t\tTestT04 (10m0s)")}},
		{"a fatal error keeps its line and the dump head", "=== RUN   TestA\n--- PASS: TestA (0.00s)\nfatal error: concurrent map writes\n\ngoroutine 8 [running]:\ninternal/runtime/maps.fatal({0x1?, 0x0?})\n\t/go/src/runtime/panic.go:1195 +0x20\nm.test/a.TestA.func1()\n\ta_test.go:16 +0x60\ncreated by m.test/a.TestA in goroutine 4\n\ta_test.go:13 +0x48\nFAIL\tm.test/a 0.1s\n",
			[]string{block("fatal error: concurrent map writes", "goroutine 8 [running]:", "internal/runtime/maps.fatal({0x1?, 0x0?})", "\t/go/src/runtime/panic.go:1195 +0x20", "m.test/a.TestA.func1()", "\ta_test.go:16 +0x60")}},
		{"a panic in a code goroutine keeps its line and the dump head", "panic: boom from a code goroutine\n\ngoroutine 5 [running]:\nm.test/a.TestA.func1()\n\ta_test.go:11 +0x38\ncreated by m.test/a.TestA in goroutine 4\n\ta_test.go:9 +0x24\nFAIL\tm.test/a 0.1s\n",
			[]string{block("panic: boom from a code goroutine", "goroutine 5 [running]:", "m.test/a.TestA.func1()", "\ta_test.go:11 +0x38", "created by m.test/a.TestA in goroutine 4", "\ta_test.go:9 +0x24")}},
		// The lines kept with no FAIL line are cut as a block's are.
		{"a fatal error's long line keeps its head and its tail", "fatal error: " + strings.Repeat("z", 300) + "\n\ngoroutine 8 [running]:\nFAIL\tm.test/a 0.1s\n",
			[]string{block(clipped("fatal error: "+strings.Repeat("z", 300)), "goroutine 8 [running]:")}},
		// 13 + 260 bytes: byte 120 is the first of the 54th é and byte 197 the
		// second of the 92nd.
		{"a fatal error's long line of two-byte characters is cut between them", "fatal error: " + strings.Repeat("é", 130) + "\n\ngoroutine 8 [running]:\nFAIL\tm.test/a 0.1s\n",
			[]string{block("fatal error: "+strings.Repeat("é", 53)+"..."+strings.Repeat("é", 38), "goroutine 8 [running]:")}},
		{"a TestMain that exits keeps its last lines", "about to die\nFAIL\tm.test/a 0.1s\nFAIL\n",
			[]string{"about to die"}},
		{"a silent TestMain keeps the exit status", "exit status 3\nFAIL\tm.test/a 0.1s\nFAIL\n",
			[]string{"exit status 3"}},
		// A failure report wins over a timeout behind it; a timeout wins
		// over a fatal error in another package behind it.
		{"a failure report wins over a timeout behind it", failedA + timeoutB,
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2")}},
		{"a failure report wins over a timeout before it", timeoutB + failedA,
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2")}},
		{"a failure report wins over a timeout of seven running tests", failedA + timeoutSeven,
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2")}},
		// In the same package no FAIL line closes the failure's block
		// before the timeout, but the timeout's panic line still stays
		// out of it: only a test's own panic joins its block.
		{"a timeout after a failure in the same package stays out of its block", failedThenTimeout,
			[]string{block("--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2")}},
		{"a timeout wins over a fatal error behind it", "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestA (10m0s)\n\nFAIL\tm.test/a 600.1s\nfatal error: concurrent map writes\n\ngoroutine 8 [running]:\nFAIL\tm.test/b 0.1s\n",
			[]string{block("panic: test timed out after 10m0s", "\t\tTestA (10m0s)")}},
		{"a log of summaries only keeps nothing", "ok  \tm.test/a\t0.1s\nFAIL\nFAIL\tm.test/b 600.1s\n", nil},
		{"an empty log", "", nil},
	} {
		t.Run("keeps: "+c.name, func(t *testing.T) {
			t.Parallel()
			if got, want := run(t, c.in, "flakyfails"), strings.Join(c.want, sep); got != want {
				t.Errorf("flakyfails printed:\n%s\nwant:\n%s", got, want)
			}
		})
	}

	// A four-byte character is the longest a cut can halve. A cut falls inside
	// it after one, two or three of its bytes, which is how far the head backs
	// up and the tail moves on; after none or all four it falls between
	// characters and nothing moves, so the character goes with the middle or
	// stays whole. It is put across the head's cut (n of its bytes among the
	// first 120) and across the tail's (n of its bytes before the last 77), in
	// a line of letters, so that each expected line is letters and the
	// character where it survives. h120 is the first 120 bytes: the four
	// spaces the report indents with, and 116 letters.
	const glyph = "\U0001D11E"
	h120 := "    " + strings.Repeat("h", 116)
	for n := range len(glyph) + 1 {
		wantHead := h120[:120-n]
		if n == len(glyph) {
			wantHead += glyph
		}
		wantTail := strings.Repeat("t", 73+n)
		if n == 0 {
			wantTail = glyph + wantTail
		}
		for _, c := range []struct{ name, in, want string }{
			{"the head's cut", h120[:120-n] + glyph + strings.Repeat("m", 10) + strings.Repeat("t", 77), wantHead + "..." + strings.Repeat("t", 77)},
			{"the tail's cut", h120 + strings.Repeat("m", 10) + glyph + strings.Repeat("t", 73+n), h120 + "..." + wantTail},
		} {
			// In a cut by bytes alone the character is halved after one to
			// three of its bytes and whole after none or four: a row where it
			// is not pins nothing.
			if halved := 0 < n && n < len(glyph); utf8.ValidString(clipped(c.in)) == halved {
				t.Fatalf("%s: a cut by bytes leaves %q: it must be half a character after 1 to 3 bytes and whole after 0 or 4", c.name, clipped(c.in))
			}
			t.Run(fmt.Sprintf("keeps: %s falls after %d of the 4 bytes of a character", c.name, n), func(t *testing.T) {
				t.Parallel()
				if got, want := run(t, "--- FAIL: TestA (0.00s)\n"+c.in+"\nFAIL\n", "flakyfails"), block("--- FAIL: TestA (0.00s)", c.want); got != want {
					t.Errorf("flakyfails printed:\n%s\nwant:\n%s", got, want)
				}
			})
		}
	}

	// The summary failed prints (--human) shows the same blocks as lines, and
	// where a test failed by name and a package timed out too, the timeout's
	// block after them, whichever the log has first: the panic line says that
	// a package timed out, its running tests say what it was in. The block
	// keeps its five entries, and the log line of each such log, pinned above,
	// has the failed tests alone.
	failedALines := []string{"--- FAIL: TestA (0.00s)", "    a_test.go:10: got 1, want 2"}
	timeoutBLines := []string{"panic: test timed out after 10m0s", "\t\tTestB (10m0s)"}
	for _, c := range []struct {
		name string
		in   string
		want []string // the lines of the summary
	}{
		{"a failure alone", failedA, failedALines},
		{"a long line keeps its head and its tail", "--- FAIL: TestA (0.00s)\n    a_test.go:1: " + strings.Repeat("z", 300) + "\nFAIL\n",
			[]string{"--- FAIL: TestA (0.00s)", clipped("    a_test.go:1: " + strings.Repeat("z", 300))}},
		{"a long line of two-byte characters is cut between them", "--- FAIL: TestA (0.00s)\n" + accents + "\nFAIL\n",
			[]string{"--- FAIL: TestA (0.00s)", accentsClipped}},
		{"a block the disk failed is shown, since the summary is of what failed", "--- FAIL: TestA (0.00s)\n    a_test.go:1: link: no space left on device\nFAIL\n",
			[]string{"--- FAIL: TestA (0.00s)", "    a_test.go:1: link: no space left on device"}},
		{"a timeout alone is shown once", timeoutB, timeoutBLines},
		{"a failure and a timeout behind it", failedA + timeoutB, append(slices.Clone(failedALines), timeoutBLines...)},
		{"a timeout and a failure behind it", timeoutB + failedA, append(slices.Clone(failedALines), timeoutBLines...)},
		{"a timeout of seven running tests keeps five behind a failure", failedA + timeoutSeven,
			append(slices.Clone(failedALines), "panic: test timed out after 10m0s", "\t\tTestT00 (10m0s)", "\t\tTestT01 (10m0s)", "\t\tTestT02 (10m0s)", "\t\tTestT03 (10m0s)", "\t\tTestT04 (10m0s)")},
		{"a failure and a timeout in the same package show the panic line once", failedThenTimeout,
			append(slices.Clone(failedALines), timeoutBLines...)},
	} {
		t.Run("human: "+c.name, func(t *testing.T) {
			t.Parallel()
			if got, want := run(t, c.in, "flakyfails", "--human"), strings.Join(c.want, "\n"); got != want {
				t.Errorf("flakyfails --human printed:\n%s\nwant:\n%s", got, want)
			}
		})
	}

	// What the disk failed (diskfailed): tests whose block holds the text, and
	// packages whose failed output holds it without a named test failure. A
	// package link failure stays classified when another package has a named
	// test failure of its own. The text elsewhere in the log is nothing.
	diskLink := "    x_test.go:12: build: exit status 1\n        link: mapping output file failed: no space left on device\n"
	for _, c := range []struct {
		name, in, want string
	}{
		{"a test whose build could not link", "--- FAIL: TestX (0.50s)\n" + diskLink + "FAIL\nFAIL\tm.test/m 0.5s\n", "TestX"},
		{"the text far down a block, past the lines it keeps", "--- FAIL: TestX (0.50s)\n" + strings.Repeat("    x_test.go:1: filler\n", 9) + "    x_test.go:9: no space left on device\nFAIL\n", "TestX"},
		{"a subtest and its parent", "--- FAIL: TestP (0.01s)\n    --- FAIL: TestP/child (0.00s)\n        p_test.go:21: no space left on device\nFAIL\n", "TestP\nTestP/child"},
		{"every test the disk failed, past the 20 blocks a log line keeps", strings.Join(diskIn, "\n") + "\nFAIL\n", strings.Join(diskNames, "\n")},
		{"one test of two", "--- FAIL: TestA (0.00s)\n" + diskLink + "--- FAIL: TestB (0.00s)\n    b_test.go:1: boom\nFAIL\n", "TestA"},
		{"a test that failed for its own reason", "--- FAIL: TestA (0.00s)\n    a_test.go:1: boom\nFAIL\n", ""},
		{"the text between reports, in no block", "--- FAIL: TestA (0.00s)\n    a_test.go:1: boom\nlink: no space left on device\nFAIL\n", ""},
		{"the text of another case", "--- FAIL: TestA (0.00s)\n    a_test.go:1: No space left on device\nFAIL\n", ""},
		{"a package that could not link names no test", "# m.test/m.test\nlink: mapping output file failed: no space left on device\nFAIL\tm.test/m [build failed]\n", "-"},
		{"a package that could not link beside a test that failed for its own reason", "--- FAIL: TestA (0.00s)\n    a_test.go:1: boom\nFAIL\nFAIL\tm.test/a 0.1s\n# m.test/b.test\nlink: no space left on device\nFAIL\tm.test/b [build failed]\n", ""},
		{"a failure with no text", "about to die\nFAIL\tm.test/m 0.2s\n", ""},
		{"an empty log", "", ""},
	} {
		t.Run("disk: "+c.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, c.in, "diskfailed"); got != c.want {
				t.Errorf("diskfailed printed %q, want %q", got, c.want)
			}
		})
	}
	// Package-level disk failures are scoped by go test's package result
	// boundary, so an unrelated named test failure in another package does not
	// hide the package the disk stopped from linking.
	for _, c := range []struct {
		name, in, want string
	}{
		{"a package that could not link", "# m.test/m.test\nlink: mapping output file failed: no space left on device\nFAIL\tm.test/m [build failed]\n", "m.test/m"},
		{"a package link failure beside a named test failure", "--- FAIL: TestA (0.00s)\n    a_test.go:1: boom\nFAIL\nFAIL\tm.test/a 0.1s\n# m.test/b.test\nlink: no space left on device\nFAIL\tm.test/b [build failed]\n", "m.test/b"},
		{"a named disk test is not a package-only failure", "--- FAIL: TestA (0.00s)\n    a_test.go:1: no space left on device\nFAIL\nFAIL\tm.test/a 0.1s\n", ""},
		{"a non-disk package failure", "# m.test/m.test\nlink: permission denied\nFAIL\tm.test/m [build failed]\n", ""},
	} {
		t.Run("disk package: "+c.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, c.in, "diskfailed", "--packages"); got != c.want {
				t.Errorf("diskfailed --packages printed %q, want %q", got, c.want)
			}
		})
	}
	// briefly names at most five of what it is given, and how many more.
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"a\n", "a"},
		{"a\nb\nc\nd\ne\n", "a b c d e"},
		{"a\nb\nc\nd\ne\nf\n", "a b c d e and 1 more"},
		{"a\nb\nc\nd\ne\nf\ng\nh\n", "a b c d e and 3 more"},
	} {
		cmd := exec.Command("sh", probe, "briefly")
		cmd.Stdin = strings.NewReader(c.in)
		if out, err := cmd.Output(); err != nil || strings.TrimSuffix(string(out), "\n") != c.want {
			t.Errorf("briefly of %q printed %q, %v, want %q", c.in, out, err, c.want)
		}
	}
	// inlist says whether a word is a line of a text, the whole line and as it is
	// written: test names and package paths hold characters a pattern would read.
	// It reads the whole text. A grep that stops at its first match leaves the
	// printf that feeds it, where it has more to write, a pipe nobody reads, and
	// with SIGPIPE ignored, as it is for a CI runner's children, the printf says
	// so on stderr (yardr-8x49). The probe ignores SIGPIPE, and the last case's
	// text runs a MiB past its first line, more than a pipe and a grep's read
	// ahead take, so that a grep that stops there fails the case on every
	// machine, and not on a slow one now and then. The text is read from a file,
	// as a MiB overruns an argument on Linux.
	writeFile(t, dir, "inlist.sh", "trap '' PIPE\n"+fns+"\ninlist \"$1\" \"$(cat \"$2\")\"\n")
	for _, c := range []struct {
		name, word, text string
		want             bool
	}{
		{"a word that is a line", "b", "a\nb\nc\n", true},
		{"a word that is part of a line", "a", "ab\nba\n", false},
		{"a word with a space, as a test and its package are listed", "TestA m.test/a", "TestB m.test/a\nTestA m.test/a\n", true},
		{"a dot is no pattern", "a.c", "abc\n", false},
		{"a star is no pattern", "a*", "aaa\n", false},
		{"a dot as written", "a.c", "abc\na.c\n", true},
		{"a word that reads as an option", "-v", "-v\n", true},
		{"no text", "a", "", false},
		{"a word at the head of a text no pipe holds", "a", "a\n" + strings.Repeat("x", 1<<20) + "\n", true},
	} {
		t.Run("inlist: "+c.name, func(t *testing.T) {
			t.Parallel()
			text := filepath.Join(t.TempDir(), "text")
			if err := os.WriteFile(text, []byte(c.text), 0o644); err != nil {
				t.Fatal(err)
			}
			var stderr strings.Builder
			cmd := exec.Command("sh", filepath.Join(dir, "inlist.sh"), c.word, text)
			cmd.Stderr = &stderr
			err := cmd.Run()
			if found := err == nil; found != c.want || stderr.Len() > 0 {
				t.Errorf("inlist %q: found %v (%v), stderr %q, want found %v and nothing on stderr", c.word, found, err, stderr.String(), c.want)
			}
		})
	}
	// diskstate says how full the fullest volume a run writes to is: of the
	// directories diskvolumes reads (GOCACHE's and GOTMPDIR's from go env, and
	// TMPDIR's), the one with the least free, the first where two have as much,
	// from df -Pk (KiB, as Linux and macOS print it alike), in the units a
	// person reads. It says nothing where go env or a df says nothing, since a
	// volume not read could be the one that is full. A go and a df on PATH that
	// print what their environment names stand in for the machine's: df prints
	// the line a case gives the directory it is asked about, by where it is under
	// the case's directory, and fails for a case that gives none.
	stubs := t.TempDir()
	writeFile(t, stubs, "go", "#!/bin/sh\n[ \"$1\" = env ] || exit 2\n[ -z \"$GO_FAIL\" ] || exit 1\nprintf '%s\\n%s\\n' \"$DIR/cache\" \"$GOTMP\"\n")
	writeFile(t, stubs, "df", `#!/bin/sh
case "$2" in
"$DIR"/cache*) line=$DF_CACHE ;;
"$DIR"/gotmp*) line=$DF_GOTMP ;;
*) line=$DF_TMP ;;
esac
[ -n "$line" ] || exit 1
printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n%s\n' "$line"
`)
	for _, name := range []string{"go", "df"} {
		if err := os.Chmod(filepath.Join(stubs, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const (
		fullToTheByte = "/dev/disk3s5 482344960 482344960 0 100% /System/Volumes/Data"
		megabytes     = "/dev/disk3s5 482344960 482211840 133120 100% /System/Volumes/Data"
		gigabytes     = "/dev/sda1 20971520 1048576 19922944 5% /"
		spaced        = "tmpfs 1024 1000 24 98% /mnt/a disk"
		spacedFs      = "map auto_home 1024 1000 24 98% /Volumes/My Disk"
		roomy         = "/dev/sdb1 1048576000 209715200 838860800 20% /mnt/roomy"
		middling      = "/dev/sdc1 1048576000 1027604480 20971520 98% /mnt/middling"
		tight         = "/dev/sdd1 2097152 2096640 512 100% /mnt/tight"
		equalFirst    = "/dev/sde1 100 50 50 50% /mnt/first"
		equalSecond   = "/dev/sde2 100 50 50 50% /mnt/second"
	)
	for _, c := range []struct {
		name            string
		cache, gotmp    string // the df line of each directory's volume: none fails df for it
		tmp             string
		noGotmp, goFail bool // go env says GOTMPDIR is unset, or fails
		want            string
	}{
		{name: "full to the byte", cache: fullToTheByte, gotmp: fullToTheByte, tmp: fullToTheByte, want: " (/System/Volumes/Data has 0 KiB free of 460.0 GiB, 100% used)"},
		{name: "megabytes free", cache: megabytes, gotmp: megabytes, tmp: megabytes, want: " (/System/Volumes/Data has 130 MiB free of 460.0 GiB, 100% used)"},
		{name: "gigabytes free", cache: gigabytes, gotmp: gigabytes, tmp: gigabytes, want: " (/ has 19.0 GiB free of 20.0 GiB, 5% used)"},
		{name: "a mount point with a space", cache: spaced, gotmp: spaced, tmp: spaced, want: " (/mnt/a disk has 24 KiB free of 1 MiB, 98% used)"},
		{name: "a filesystem and a mount point with a space", cache: spacedFs, gotmp: spacedFs, tmp: spacedFs, want: " (/Volumes/My Disk has 24 KiB free of 1 MiB, 98% used)"},
		{name: "the fullest of three is GOTMPDIR's", cache: middling, gotmp: tight, tmp: roomy, want: " (/mnt/tight has 512 KiB free of 2.0 GiB, 100% used)"},
		{name: "the fullest of three is GOCACHE's", cache: tight, gotmp: middling, tmp: roomy, want: " (/mnt/tight has 512 KiB free of 2.0 GiB, 100% used)"},
		{name: "the fullest of three is TMPDIR's", cache: roomy, gotmp: middling, tmp: tight, want: " (/mnt/tight has 512 KiB free of 2.0 GiB, 100% used)"},
		{name: "two as full as each other: the first", cache: equalFirst, gotmp: roomy, tmp: equalSecond, want: " (/mnt/first has 50 KiB free of 100 KiB, 50% used)"},
		{name: "a GOTMPDIR that is unset is no volume", cache: middling, gotmp: tight, tmp: roomy, noGotmp: true, want: " (/mnt/middling has 20.0 GiB free of 1000.0 GiB, 98% used)"},
		{name: "go env fails", cache: tight, gotmp: tight, tmp: tight, goFail: true},
		{name: "df fails for one volume", cache: roomy, tmp: roomy},
		{name: "df fails", noGotmp: true},
	} {
		t.Run("diskstate: "+c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, d := range []string{"cache", "gotmp", "tmp"} {
				if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			gotmp := filepath.Join(dir, "gotmp")
			if c.noGotmp {
				gotmp = ""
			}
			failed := ""
			if c.goFail {
				failed = "1"
			}
			cmd := exec.Command("sh", probe, "diskstate")
			cmd.Env = append(os.Environ(), pathWith(stubs), "DIR="+dir, "GOTMP="+gotmp, "TMPDIR="+filepath.Join(dir, "tmp"),
				"DF_CACHE="+c.cache, "DF_GOTMP="+c.gotmp, "DF_TMP="+c.tmp, "GO_FAIL="+failed)
			if out, err := cmd.Output(); err != nil || string(out) != c.want {
				t.Errorf("diskstate printed %q, %v, want %q", out, err, c.want)
			}
		})
	}

	// The tests a failure names without a `--- FAIL:` line: the running
	// tests of a timeout, else the crashing test of a fatal error or a
	// panic in a code goroutine. The crashing test is the first frame of
	// the first goroutine outside testing and the runtime, with the args,
	// the package path and a closure suffix stripped; a created-by line
	// and a second goroutine name nothing.
	var stuckManyIn, stuckManyWant []string
	for i := range 25 {
		stuckManyIn = append(stuckManyIn, fmt.Sprintf("\t\tTestT%02d (10m0s)", i))
		if i < 20 {
			stuckManyWant = append(stuckManyWant, fmt.Sprintf("TestT%02d", i))
		}
	}
	for _, c := range []struct {
		name string
		in   string
		want []string // the names, in the order the log lists them
	}{
		{"a timeout names its running tests", "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestA (10m0s)\n\t\tTestA/sub (10m0s)\n\nFAIL\tm.test/b 600.1s\n",
			[]string{"TestA", "TestA/sub"}},
		{"a timeout names twenty running tests", "panic: test timed out after 10m0s\n\trunning tests:\n" + strings.Join(stuckManyIn, "\n") + "\n\nFAIL\tm.test/b 600.1s\n",
			stuckManyWant},
		{"a fatal error names the test past the runtime frames", "fatal error: concurrent map writes\n\ngoroutine 8 [running]:\ninternal/runtime/maps.fatal({0x1?, 0x0?})\n\t/go/src/runtime/panic.go:1195 +0x20\nm.test/a.TestA.func1()\n\ta_test.go:16 +0x60\ncreated by m.test/a.TestA in goroutine 4\n\ta_test.go:13 +0x48\nFAIL\tm.test/a 0.1s\n",
			[]string{"TestA"}},
		{"a panic in a code goroutine names the test", "panic: boom\n\ngoroutine 5 [running]:\nm.test/a.TestA()\n\ta_test.go:11 +0x38\nFAIL\tm.test/a 0.1s\n",
			[]string{"TestA"}},
		{"a nested closure panic names its test", "panic: boom\n\ngoroutine 5 [running]:\nm.test/a.TestA.func1.1()\n\ta_test.go:11 +0x38\nFAIL\tm.test/a 0.1s\n",
			[]string{"TestA"}},
		// Elided frames inside the stack, and a testing frame above the
		// crash, are passed over; only the first goroutine is read.
		{"testing frames and elided frames are passed over", "panic: boom\n\ngoroutine 5 [running]:\nruntime.throw({0x1?, 0x0?})\n\t/go/src/runtime/panic.go:1077 +0x5d\ntesting.tRunner()\n\t/go/src/testing/testing.go:2258 +0x3b8\n...additional frames elided...\nm.test/a.TestA.func2()\n\ta_test.go:11 +0x38\n\nFAIL\tm.test/a 0.1s\n",
			[]string{"TestA"}},
		{"a second goroutine names nothing", "fatal error: concurrent map writes\n\ngoroutine 8 [running]:\nruntime.throw({0x1?, 0x0?})\n\t/go/src/runtime/panic.go:1077 +0x5d\ncreated by testing.(*T).Run in goroutine 1\n\t/go/src/testing/testing.go:2280 +0x3b8\n\ngoroutine 1 [chan receive]:\nm.test/a.TestA()\n\ta_test.go:11 +0x38\nFAIL\tm.test/a 0.1s\n",
			nil},
		{"runtime frames alone name nothing", "fatal error: all goroutines are asleep - deadlock!\n\ngoroutine 1 [chan receive]:\nruntime.gopark()\n\t/go/src/runtime/proc.go:424 +0x12c\nFAIL\tm.test/a 0.1s\n",
			nil},
		{"a TestMain that exits names nothing", "about to die\nFAIL\tm.test/a 0.1s\nFAIL\n", nil},
		{"a timeout wins over a fatal error behind it", "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestA (10m0s)\n\nFAIL\tm.test/a 600.1s\nfatal error: concurrent map writes\n\ngoroutine 8 [running]:\nm.test/b.TestB()\n\tb_test.go:16 +0x60\nFAIL\tm.test/b 0.1s\n",
			[]string{"TestA"}},
		{"an empty log", "", nil},
	} {
		t.Run("stuck: "+c.name, func(t *testing.T) {
			t.Parallel()
			if got, want := run(t, c.in, "flakystuck"), strings.Join(c.want, "\n"); got != want {
				t.Errorf("flakystuck printed:\n%s\nwant:\n%s", got, want)
			}
		})
	}

	// The lines of a log that name a test: its name between spaces before
	// the separator. A line without a separator is all head.
	const log = "2026-10-20 10:00:00 abc1234 TestA TestA/sub (m.test/a) passed on rerun\n" +
		"2026-10-20 10:05:00 abc1234 TestAB (m.test/a) passed on rerun\n" +
		"2026-10-20 10:10:00 abc1234 TestC (m.test/c) passed on rerun | --- FAIL: TestC (0.00s)" + eol + "    c_test.go:1: waiting for TestA to start\n" +
		"2026-10-20 10:15:00 abc1234 TestA (m.test/a) passed on rerun | --- FAIL: TestA (0.00s)" + eol + "    a_test.go:2: boom\n" +
		"2026-10-20 10:20:00 abc1234 m.test/z passed on rerun\n" +
		"2026-10-20 10:25:00 abc1234 TestX/a\\b (m.test/x) passed on rerun\n" +
		"2026-10-20 10:30:00 abc1234 TestG* (m.test/g) passed on rerun\n"
	logLines := strings.Split(strings.TrimSuffix(log, "\n"), "\n")
	for _, c := range []struct {
		name, test string
		want       []int // the lines of log, by index
	}{
		{"a name in a head", "TestA", []int{0, 3}},
		{"a subtest in a head", "TestA/sub", []int{0}},
		{"a longer name is another test", "TestAB", []int{1}},
		{"a name only in another test's kept lines", "TestC", []int{2}},
		{"a name with a backslash is data", `TestX/a\b`, []int{5}},
		{"a name with a glob character is data", "TestG*", []int{6}},
		{"a pattern is no name", "Test*", nil},
		{"a name the log lacks", "TestZ", nil},
	} {
		t.Run("names: "+c.name, func(t *testing.T) {
			t.Parallel()
			var want []string
			for _, i := range c.want {
				want = append(want, logLines[i])
			}
			if got := run(t, log, "flakylines", c.test); got != strings.Join(want, "\n") {
				t.Errorf("flakylines %s printed:\n%s\nwant:\n%s", c.test, got, strings.Join(want, "\n"))
			}
		})
	}

	// The beads a run says it tested, for the field its log line ends its head
	// with: its bead, or the ones a train's integration names instead of the
	// train, or none. Only the characters an id and a list of them are made of
	// are kept.
	for _, c := range []struct {
		name string
		env  []string
		want string
	}{
		{"a bead", []string{"YARDR_BEAD=m-1"}, "m-1"},
		{"the beads a train's integration names win over the train", []string{"YARDR_BEAD=m-t", "YARDR_TEST_BEADS=m-1,m-2"}, "m-1,m-2"},
		{"set but empty names none, not the train", []string{"YARDR_BEAD=m-t", "YARDR_TEST_BEADS="}, ""},
		{"no bead", nil, ""},
		{"an empty bead", []string{"YARDR_BEAD="}, ""},
		{"only the characters of an id and a list", []string{"YARDR_BEAD=a_b.c,d-e f\tg;h\n$(i)`j`|k*l"}, "a_b.c,d-efghijkl"},
		{"nothing left once cleaned", []string{"YARDR_BEAD= ;|\n"}, ""},
	} {
		t.Run("beads: "+c.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command("sh", probe, "flakybeads")
			cmd.Env = append(slices.DeleteFunc(scriptEnv(), func(kv string) bool { return strings.HasPrefix(kv, "YARDR_BEAD=") }), c.env...)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || stderr.Len() > 0 {
				t.Fatalf("flakybeads: %v\n%s", err, stderr.String())
			}
			if got := string(out); got != c.want {
				t.Errorf("flakybeads printed %q with %q, want %q", got, c.env, c.want)
			}
		})
	}

	// The open beads as `yardr bead list` prints them: a header, and a line a
	// bead, its title the last column, after a train that is blank for most.
	const pkg = "m.test/m"
	const header = "ID                 TRAIN  PRI  TYPE    STAGE    STATUS  GROUP           DEPOT         TITLE"
	bead := func(id, title string) string {
		return fmt.Sprintf("%-18s %-6s %-4s %-7s %-8s %-7s %-15s %-13s %s", id, "", "P3", "task", "backlog", "open", "-", "yardr", title)
	}
	flaky := func(id, name, pkgs string) string { return bead(id, "Flaky: "+name+" ("+pkgs+")") }
	other := bead("m-1", "Something else")
	listing := func(lines []string) string { return header + "\n" + strings.Join(lines, "\n") + "\n" }

	// The bead that stands for a test, from the listing on stdin: the test's
	// own, else its top-level test's, else any other subtest's of that one,
	// the first of a kind in the order the listing prints them, and only of
	// the packages the test's title names. Names are data, not patterns.
	for _, c := range []struct {
		name, test, pkgs string
		list             []string
		want             string // the id printed: empty for none
	}{
		{"the test's own bead", "TestX", pkg, []string{other, flaky("m-2", "TestX", pkg)}, "m-2"},
		{"a subtest finds its parent's bead", "TestX/a", pkg, []string{other, flaky("m-2", "TestX", pkg)}, "m-2"},
		{"a subtest finds a sibling's bead", "TestX/a", pkg, []string{other, flaky("m-2", "TestX/b", pkg)}, "m-2"},
		{"a parent finds a subtest's bead", "TestX", pkg, []string{other, flaky("m-2", "TestX/b", pkg)}, "m-2"},
		{"a deeper subtest finds a bead of its path", "TestX/a/deep", pkg, []string{flaky("m-2", "TestX/a", pkg)}, "m-2"},
		{"its own bead before its parent's and a sibling's", "TestX/a", pkg,
			[]string{flaky("m-1", "TestX/b", pkg), flaky("m-2", "TestX", pkg), flaky("m-3", "TestX/a", pkg)}, "m-3"},
		{"its parent's bead before a sibling's", "TestX/a", pkg,
			[]string{flaky("m-1", "TestX/b", pkg), flaky("m-2", "TestX", pkg)}, "m-2"},
		{"the parent's before a deeper sibling's", "TestX/a/deep", pkg,
			[]string{flaky("m-1", "TestX/a", pkg), flaky("m-2", "TestX", pkg)}, "m-2"},
		{"the first of a kind in the listing", "TestX/a", pkg,
			[]string{flaky("m-1", "TestX/c", pkg), flaky("m-2", "TestX/b", pkg)}, "m-1"},
		{"another package", "TestX", pkg, []string{flaky("m-2", "TestX", "m.test/other")}, ""},
		{"a title with two packages is the same two", "TestX", "m.test/a m.test/b", []string{flaky("m-2", "TestX", "m.test/a m.test/b")}, "m-2"},
		{"two packages are not one", "TestX", "m.test/a m.test/b", []string{flaky("m-2", "TestX", "m.test/a")}, ""},
		{"one package is not two", "TestX", "m.test/a", []string{flaky("m-2", "TestX", "m.test/a m.test/b")}, ""},
		{"a longer name is another test", "TestX", pkg, []string{flaky("m-2", "TestXY", pkg), flaky("m-3", "TestX2/a", pkg)}, ""},
		{"a shorter name is another test", "TestXY", pkg, []string{flaky("m-2", "TestX", pkg), flaky("m-3", "TestX/a", pkg)}, ""},
		{"a name with a glob character is data", "TestG*", pkg, []string{flaky("m-2", "TestGa", pkg), flaky("m-3", "TestG*", pkg)}, "m-3"},
		{"a pattern is no name", "Test*", pkg, []string{flaky("m-2", "TestA", pkg)}, ""},
		// A sibling's bead is listed first: a name read as an escape sequence
		// finds that one, not its own.
		{"a name with a backslash is data", `TestX/a\b`, pkg, []string{flaky("m-1", "TestX/other", pkg), flaky("m-2", `TestX/a\b`, pkg)}, "m-2"},
		{"a title that is no test's", "TestX", pkg, []string{bead("m-2", "Flaky: the push tests ("+pkg+")")}, ""},
		{"Flaky text elsewhere in a title is no Flaky bead", "TestX", pkg, []string{bead("m-2", "Something Flaky: TestX ("+pkg+")")}, ""},
		{"a Flaky title with a suffix is not exact", "TestX", pkg, []string{flaky("m-2", "TestX", pkg) + " old"}, ""},
		// A title with a line break in it makes a line of the listing that
		// starts anywhere: it is no bead's id when it could be an option.
		{"a first field that is no id", "TestX", pkg, []string{"--help " + "Flaky: TestX (" + pkg + ")", flaky("m-2", "TestX/a", pkg)}, "m-2"},
		{"an id with dots and hyphens", "TestX", pkg, []string{flaky("yardr.dev-q1m7", "TestX", pkg)}, "yardr.dev-q1m7"},
		{"a title whose packages do not follow the name", "TestX", pkg, []string{bead("m-2", "Flaky: TestX see ("+pkg+")")}, ""},
		{"no Flaky bead", "TestX", pkg, []string{other}, ""},
		{"no bead", "TestX", pkg, nil, ""},
	} {
		t.Run("opens: "+c.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command("sh", probe, "flakyopen", c.test, c.pkgs)
			cmd.Stdin = strings.NewReader(listing(c.list))
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || stderr.Len() > 0 {
				t.Fatalf("flakyopen: %v\n%s", err, stderr.String())
			}
			if got := strings.TrimSuffix(string(out), "\n"); got != c.want {
				t.Errorf("flakyopen %s printed %q, want %q for:\n%s", c.test, got, c.want, listing(c.list))
			}
		})
	}

	// What a repeat does with it (flakyfile), against a stub yardr that writes
	// its calls down. The stub is written once, since the first run of a new
	// executable costs a scan of its own. With a bead open that stands for the
	// test, the run's line is noted on it, whole. With none, the bead is filed
	// with the test's lines of the log. A yard that refuses a call is warned
	// of and the step goes on, so the function runs under sh -e, as the step
	// does, and must return 0.
	stub := t.TempDir()
	writeBins(t, stub, map[string]string{"yardr": fakeYardr})
	const line = "2026-10-23 12:00:00 abc1234 TestX TestX/a (m.test/m) passed on rerun | --- FAIL: TestX (0.00s)" + eol + "    x_test.go:3: boom"
	const flakyLog = "2026-10-22 12:00:00 abc1234 TestX (m.test/m) passed on rerun\n" + line + "\n"
	const create = "bead create Flaky: TestX (m.test/m) --stage backlog -p 3 -b -"
	const filed = "test: filed m-filed: Flaky: TestX (m.test/m)\n"
	for _, c := range []struct {
		name, test string
		list       []string
		refuse     string // the call the stub refuses
		depot      string
		calls      []string // what the stub was run as, in order
		note       string   // what it kept as a note: the bead, a space, the text
		body       string   // what it kept as a filing's body
		out, warn  string   // stdout and stderr
	}{
		{name: "an open bead for the test is noted with the run's line", test: "TestX", list: []string{other, flaky("m-2", "TestX", pkg)},
			calls: []string{"bead list", "bead note m-2 -"}, note: "m-2 " + line, out: "test: noted m-2: Flaky: TestX (m.test/m)\n"},
		{name: "a subtest is noted on its parent's bead", test: "TestX/a", list: []string{other, flaky("m-2", "TestX", pkg)},
			calls: []string{"bead list", "bead note m-2 -"}, note: "m-2 " + line, out: "test: noted m-2: Flaky: TestX/a (m.test/m)\n"},
		{name: "a subtest is noted on a sibling's bead", test: "TestX/a", list: []string{other, flaky("m-2", "TestX/b", pkg)},
			calls: []string{"bead list", "bead note m-2 -"}, note: "m-2 " + line, out: "test: noted m-2: Flaky: TestX/a (m.test/m)\n"},
		{name: "with none open the test's lines of the log are filed", test: "TestX", list: []string{other},
			calls: []string{"bead list", create}, body: flakyLog, out: filed},
		{name: "a bead of another package is no bead for the test", test: "TestX", list: []string{other, flaky("m-2", "TestX", "m.test/other")},
			calls: []string{"bead list", create}, body: flakyLog, out: filed},
		{name: "a filing names the depot", test: "TestX", depot: "m", list: []string{other},
			calls: []string{"bead list", "bead create Flaky: TestX (m.test/m) --depot m --stage backlog -p 3 -b -"}, body: flakyLog, out: filed},
		{name: "a refused list warns and files nothing", test: "TestX", list: []string{flaky("m-2", "TestX", pkg)}, refuse: "bead list",
			calls: []string{"bead list"}, warn: "test: warning: cannot list beads to file the repeat flake TestX: the yard is down\n"},
		{name: "a refused note warns and files nothing", test: "TestX", list: []string{flaky("m-2", "TestX", pkg)}, refuse: "bead note",
			calls: []string{"bead list", "bead note m-2 -"}, warn: "test: warning: cannot note the repeat flake TestX on m-2: the yard is down\n"},
		{name: "a refused filing warns", test: "TestX", list: []string{other}, refuse: "bead create",
			calls: []string{"bead list", create}, warn: "test: warning: cannot file the repeat flake TestX: the yard is down\n"},
	} {
		t.Run("repeat: "+c.name, func(t *testing.T) {
			t.Parallel()
			fake := t.TempDir()
			writeFile(t, fake, "flaky.log", flakyLog)
			logf := filepath.Join(fake, "flaky.log")
			cmd := exec.Command("sh", "-e", probe, "flakyfile", c.test, pkg, logf, c.depot, line)
			// Only the stub and the system on PATH: no real yardr to reach.
			cmd.Env = []string{"PATH=" + stub + ":/usr/bin:/bin", "FAKE=" + fake, "YARDR_FAKE_LIST=" + listing(c.list), "YARDR_FAKE_REFUSE=" + c.refuse}
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Errorf("flakyfile returned %v, which fails the step\n%s", err, stderr.String())
			}
			if stdout.String() != c.out || stderr.String() != c.warn {
				t.Errorf("flakyfile printed %q and warned %q, want %q and %q", stdout.String(), stderr.String(), c.out, c.warn)
			}
			read := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(fake, name))
				return string(b)
			}
			if got, want := strings.TrimSpace(read("yardr-calls")), strings.Join(c.calls, "\n"); got != want {
				t.Errorf("yardr was run as:\n%s\nwant:\n%s", got, want)
			}
			if got := strings.TrimSuffix(read("yardr-notes"), "\n"); got != c.note {
				t.Errorf("the note kept is %q, want %q", got, c.note)
			}
			if got := read("yardr-body"); got != c.body {
				t.Errorf("the filing's body is %q, want %q", got, c.body)
			}
		})
	}
}

// The run ends with its own test line (docs/testing.md R4), the line a note
// carries whole: the result, the packages passed and failed, the wall
// seconds, the seconds queued on the race lock, and what it compared with, at
// the short sha: the base it selected from and the number of files changed
// since, or that it had no comparable base, which is a landing's whole suite,
// and a red run says it too. A package that passed on rerun counts as passed;
// a plan and a run that could not start print none. Every row runs the gate
// in its own fixture, so the rows run in parallel.
func TestYardTestPrintsItsTestLine(t *testing.T) {
	t.Parallel()
	const flaky = "test: flaky: TestX (m.test/m/a) passed on rerun"
	line := regexp.MustCompile(`^test: sh \.yardr/test @ ([0-9a-f]+): (pass|fail), ([0-9]+) packages ok, ([0-9]+) failed, ([0-9]+) s, waited ([0-9]+) s( \(.*\))$`)
	// A go whose test step reports a wait the way the race lock would, then
	// fails its first few runs with one package's FAIL lines and passes with
	// two packages' ok lines. With FAKE_NUL it prints a line holding a NUL byte
	// after the wait.
	const testGo = "#!/bin/sh\n" + hostScanPasses + `if [ "$1" = test ]; then
  n=$(cat "$FAKE/n" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE/n"
  [ -z "$FAKE_WAIT" ] || echo "test: waited $FAKE_WAIT s for the race lock"
  [ -z "$FAKE_NUL" ] || printf 'got {Targets:map[group\000builders:1]}\n'
  if [ "$n" -le "$FAKE_FAILS" ]; then
    echo "--- FAIL: TestX (0.00s)"
    echo "FAIL"
    printf 'FAIL\tm.test/m/a 0.123s\n'
    exit 1
  fi
  printf 'ok  \tm.test/m/a\t1.234s\nok  \tm.test/m/b\t0.123s\n'
fi
`
	// The landing's socket leg runs in a background shell. Its package totals
	// must retain the same retry-aware meaning as the foreground leg: a
	// package that fails once and passes on retry is passed, not both passed
	// and failed. This go fails one package of the socket step's first run,
	// and passes it on the retry; each leg has two packages.
	const socketGo = "#!/bin/sh\n" + hostScanPasses + `if [ "$1" = test ] && [ -n "$YARDR_TEST_RPC" ]; then
  n=$(cat "$FAKE/rpc.n" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE/rpc.n"
  if [ "$n" -eq 1 ]; then
    printf 'ok  m.test/m/b\t1.234s\n'
    echo '--- FAIL: TestX (0.00s)'
    echo 'FAIL'
    printf 'FAIL\tm.test/m/a 0.123s\n'
    exit 1
  fi
  printf 'ok  m.test/m/a\t1.234s\n'
elif [ "$1" = test ]; then
  printf 'ok  m.test/m/a\t1.234s\nok  m.test/m/b\t0.123s\n'
fi
`
	m := newModGate(t)
	// What a box's run compared with: its commit as the base, and go.mod, the
	// one file box changes, as the one file changed. A landing that has no
	// base compared with none, and says so where the base and the count stand.
	based := " (base " + m.short + ", 1 files changed)"
	const nobase = " (no comparable base)"
	for _, c := range []struct {
		name  string
		fails string // how often the test step fails: 0 (green), 1 (flaky), 2 (red)
		wait  string // a race-lock wait the step reports, "" for none
		code  int
		res   string // want result
		pok   string // want packages ok
		pfail string // want failed
		pwait string // want waited seconds
		flaky bool
		env   []string // variables of the script's environment beyond the base
		nosum bool     // want no test line at all
		bin   string   // the go to run against: testGo when empty
		cmp   string   // want what the run compared with, the end of the line
	}{
		{"green", "0", "", 0, "pass", "2", "0", "0", false, nil, false, "", based},
		{"a wait is summed", "0", "3", 0, "pass", "2", "0", "3", false, nil, false, "", based},
		// A log that holds a NUL byte is counted as text (yardr-2147): a grep
		// that took it for binary summed no wait.
		{"a wait and the passed packages are counted from a log holding a NUL byte", "0", "3", 0, "pass", "2", "0", "3", false,
			[]string{"FAKE_NUL=1"}, false, "", based},
		{"a pass on rerun counts as passed", "1", "", 0, "pass", "2", "0", "0", true, nil, false, "", based},
		{"red", "2", "", 1, "fail", "0", "1", "0", false, nil, false, "", based},
		{"a plan prints none", "0", "", 0, "", "", "", "", false, []string{"YARDR_TEST_PLAN=1"}, true, "", ""},
		{"exit 2 prints none", "0", "", 2, "", "", "", "", false, []string{"YARDR_BASE=nowhere"}, true, "", ""},
		{"a socket step that passes on retry counts by its final result", "0", "", 0, "pass", "4", "0", "0", true,
			[]string{"YARDR_LANDING=1", "YARDR_BASE=nowhere"}, false, socketGo, nobase},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			bin := testGo
			if c.bin != "" {
				bin = c.bin
			}
			b := m.box(t, map[string]string{"go": bin})
			out, code := b.run(t, append([]string{"FAKE_FAILS=" + c.fails, "FAKE_WAIT=" + c.wait}, c.env...)...)
			if code != c.code {
				t.Errorf("exit %d, want %d", code, c.code)
			}
			if c.nosum {
				if strings.Contains(out, "sh .yardr/test @") {
					t.Errorf("the output has a test line, want none:\n%s", out)
				}
				return
			}
			// The test line closes the run: its last line, at this sha.
			lines := strings.Split(strings.TrimSpace(out), "\n")
			got := line.FindStringSubmatch(lines[len(lines)-1])
			if got == nil {
				t.Fatalf("last line %q, want the test line", lines[len(lines)-1])
			}
			if got[1] != b.short || got[2] != c.res || got[3] != c.pok || got[4] != c.pfail || got[6] != c.pwait || got[7] != c.cmp {
				t.Errorf("test line %q, want @ %s: %s, %s packages ok, %s failed, waited %s s%s",
					lines[len(lines)-1], b.short, c.res, c.pok, c.pfail, c.pwait, c.cmp)
			}
			if strings.Contains(out, flaky) != c.flaky {
				t.Errorf("the output has the flaky line: %v, want %v", !c.flaky, c.flaky)
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
			wantEmpty(t, b.tmp)
		})
	}
}

// A run reads the free space of the volumes it writes to before it selects
// anything, and under the floor on any of them it prints one line and stops
// with exit 2, "could not run", as for a base it cannot find: no test line, no
// step, nothing left in TMPDIR (yardr-bc5s). The volumes are GOCACHE's and
// GOTMPDIR's, as go env gives them, and TMPDIR's, all read before any is
// judged, since the gate's disk line reads the same three. df is a stub that
// answers for the directory it is asked about, so no case reads the machine's
// disk. A GOCACHE that was rotated to and not built in yet does not exist, and
// is read at the nearest directory that does. What cannot be read, a go env
// that fails among it, lets the run go on, and so do a plan and a CI runner;
// sizes runs no step, so it is not stopped either. A run that goes on meets the next thing that can stop it, a base that
// is not there, before any step: the rows need no whole gate against fakes to
// tell a run that went on from one that was stopped.
func TestYardTestRefusesADiskUnderItsFloor(t *testing.T) {
	t.Parallel()
	script := gateScript(t)
	found := regexp.MustCompile(`(?m)^floorgib=([0-9]+)$`).FindSubmatch(script)
	if found == nil {
		t.Fatalf("cannot find floorgib in %s: move the probe with the script", yardTest)
	}
	floor, _ := strconv.Atoi(string(found[1]))
	if floor < 2 {
		t.Fatalf("floorgib is %d: the rows below want room to put a volume under it", floor)
	}
	// What df -P prints for a volume is KiB.
	kib := func(gib int) string { return strconv.Itoa(gib * 1048576) }
	roomy := kib(1024)
	// A go that answers go env GOCACHE GOTMPDIR with the two lines a case gives
	// it, or fails when FAKE_GO_ENV_FAIL says so, and writes down every other
	// call, of which a run that is stopped at the floor makes none.
	const envGo = `#!/bin/sh
if [ "$1" = env ]; then
  [ -z "$FAKE_GO_ENV_FAIL" ] || exit 1
  printf '%s\n%s\n' "$FAKE_GOCACHE" "$FAKE_GOTMPDIR"
  exit 0
fi
echo "$*" >>"$FAKE/calls"
`
	// A df that writes down the directory it was asked about, fails when
	// FAKE_DF_FAIL says so, and prints the table POSIX df does, with the space
	// a case gives that directory's volume: FAKE_KIB_CACHE under $FAKE/cache,
	// FAKE_KIB_GOTMP under $FAKE/gotmp, FAKE_KIB_TMP anywhere else. TMPDIR's
	// volume has FAKE_DF_TMP_PAD more bytes in its mount point where a case
	// gives them. They are made here, since one environment variable of a MiB
	// overruns what Linux allows (128 KiB).
	const stubDf = `#!/bin/sh
echo "$2" >>"$FAKE/df-calls"
[ -z "$FAKE_DF_FAIL" ] || exit 1
pad=
case "$2" in
"$FAKE"/cache*) avail=$FAKE_KIB_CACHE ;;
"$FAKE"/gotmp*) avail=$FAKE_KIB_GOTMP ;;
*) avail=$FAKE_KIB_TMP pad=$FAKE_DF_TMP_PAD ;;
esac
mount=${FAKE_DF_MOUNT:-/System/Volumes/Data}
[ -z "$pad" ] || mount=$mount$(awk -v n="$pad" 'BEGIN { s = "x"; while (length(s) < n) s = s s; printf "%s", substr(s, 1, n) }')
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "${FAKE_DF_FS:-/dev/fake} 482797652 400000000 $avail 96% $mount"
`
	// The directories a row names, under the fake directory: GOCACHE's, the
	// one it is read at when nothing built in it yet, GOTMPDIR's and TMPDIR's.
	const (
		cache   = "cache/go-build-9"
		cacheUp = "cache"
		gotmp   = "gotmp"
		tmp     = "tmp"
	)
	m := newModGate(t)
	for _, c := range []struct {
		name    string
		cache   string   // KiB free on GOCACHE's volume, roomy for ""
		gotmp   string   // on GOTMPDIR's
		tmp     string   // on TMPDIR's
		floor   int      // the floor the case gives, for 0 the script's own
		env     []string // the case's variables beyond the volumes
		unbuilt bool     // GOCACHE is a rotation nothing built in yet
		noGotmp bool     // go env says GOTMPDIR is unset
		noPipe  bool     // the run starts with SIGPIPE ignored, as a CI runner's children have it
		stops   string   // the volume the line names, "" for a run that goes on
		shown   string   // the GiB the line shows
		asked   []string // the directories df was asked about, in order
	}{
		{name: "room on every volume", asked: []string{cache, gotmp, tmp}},
		{name: "exactly the floor", cache: kib(floor), gotmp: kib(floor), tmp: kib(floor), asked: []string{cache, gotmp, tmp}},
		{name: "a KiB under the floor on GOCACHE's volume", cache: strconv.Itoa(floor*1048576 - 1),
			stops: "GOCACHE", shown: strconv.Itoa(floor-1) + ".9", asked: []string{cache, gotmp, tmp}},
		{name: "under the floor on GOTMPDIR's volume", gotmp: kib(floor / 2),
			stops: "GOTMPDIR", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cache, gotmp, tmp}},
		{name: "under the floor on TMPDIR's volume, with no GOTMPDIR", tmp: kib(floor / 2), noGotmp: true,
			stops: "TMPDIR", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cache, tmp}},
		{name: "a rotation nothing built in yet is read where it would be", cache: kib(floor / 2), unbuilt: true,
			stops: "GOCACHE", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cacheUp, gotmp, tmp}},
		{name: "a filesystem and a mount point with a space in their names", cache: kib(floor / 2),
			env:   []string{"FAKE_DF_FS=map auto_home", "FAKE_DF_MOUNT=/Volumes/My Disk"},
			stops: "GOCACHE", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cache, gotmp, tmp}},
		// The volumes go to an awk through a printf. An awk that stops at the
		// first volume under the floor leaves the printf, where it has more to
		// write, a pipe nobody reads, and with SIGPIPE ignored, as it is for a CI
		// runner's children, the printf says so ahead of the refusal. Three short
		// lines make that a race, which a runner lost once (yardr-8x49). A mount
		// point of a MiB, on the volume read last, leaves the printf more to write
		// than a pipe and an awk's read ahead can take, whatever the machine.
		{name: "SIGPIPE ignored, and TMPDIR's volume a MiB behind the first under the floor", cache: kib(floor / 2),
			env: []string{"FAKE_DF_TMP_PAD=1048576"}, noPipe: true,
			stops: "GOCACHE", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cache, gotmp, tmp}},
		{name: "a floor given for the gate's own tests", cache: kib(floor), floor: floor + 10,
			stops: "GOCACHE", shown: strconv.Itoa(floor) + ".0", asked: []string{cache, gotmp, tmp}},
		{name: "under the floor on two volumes names the first", cache: kib(floor / 2), gotmp: kib(0),
			stops: "GOCACHE", shown: strconv.Itoa(floor/2) + ".0", asked: []string{cache, gotmp, tmp}},
		{name: "a go env that fails leaves TMPDIR's volume to read", tmp: kib(floor / 2), env: []string{"FAKE_GO_ENV_FAIL=1"},
			stops: "TMPDIR", shown: strconv.Itoa(floor/2) + ".0", asked: []string{tmp}},
		{name: "a df that fails lets the run go on", env: []string{"FAKE_DF_FAIL=1"}, asked: []string{cache, gotmp, tmp}},
		{name: "a CI runner is not stopped", cache: kib(0), gotmp: kib(0), tmp: kib(0), env: []string{"GITHUB_ACTIONS=true"}},
		{name: "a plan is not stopped", cache: kib(0), gotmp: kib(0), tmp: kib(0), env: []string{"YARDR_TEST_PLAN=1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := m.box(t, map[string]string{"go": envGo, "df": stubDf})
			gocache := filepath.Join(b.fake, cache)
			gotmpdir := filepath.Join(b.fake, gotmp)
			for _, dir := range []string{filepath.Join(b.fake, cacheUp), gotmpdir} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if !c.unbuilt {
				if err := os.Mkdir(gocache, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if c.noGotmp {
				gotmpdir = ""
			}
			free := func(given string) string {
				if given == "" {
					return roomy
				}
				return given
			}
			named := floor
			own := ""
			if c.floor != 0 {
				named = c.floor
				own = strconv.Itoa(c.floor)
			}
			env := append([]string{
				"YARDR_TEST_FLOOR_GIB=" + own, "YARDR_BASE=nowhere",
				"FAKE_GOCACHE=" + gocache, "FAKE_GOTMPDIR=" + gotmpdir,
				"FAKE_KIB_CACHE=" + free(c.cache), "FAKE_KIB_GOTMP=" + free(c.gotmp), "FAKE_KIB_TMP=" + free(c.tmp),
			}, c.env...)
			// A shell that ignores a signal hands that on to what it starts, as
			// a runner's process does: the trap is the test's way to a run that
			// has it, since no Go call sets a child's signals to ignored.
			ahead := ""
			if c.noPipe {
				ahead = "trap '' PIPE\n"
			}
			out, code := b.runAfter(t, ahead, env...)
			if c.stops != "" {
				want := fmt.Sprintf("test: cannot run: %s GiB free on the volume of %s, under the floor of %d GiB: the disk is too full to start, which says nothing of the change\n",
					c.shown, c.stops, named)
				if code != 2 || out != want {
					t.Errorf("exit %d, output %q, want exit 2 and %q", code, out, want)
				}
			} else if code != 2 || !strings.Contains(out, "test: cannot compare with nowhere (YARDR_BASE)") || strings.Contains(out, "cannot run") {
				t.Errorf("exit %d, output %q, want the run to go on to the base it cannot find", code, out)
			}
			if strings.Contains(out, "sh .yardr/test @") {
				t.Errorf("the output has a test line, want none:\n%s", out)
			}
			if calls := fakeLog(b.fake, "calls"); calls != "" {
				t.Errorf("go ran:\n%s", calls)
			}
			var asked []string
			for _, dir := range splitLines(fakeLog(b.fake, "df-calls")) {
				asked = append(asked, strings.TrimPrefix(dir, b.fake+"/"))
			}
			if !slices.Equal(asked, c.asked) {
				t.Errorf("df was asked about %v, want %v", asked, c.asked)
			}
			wantEmpty(t, b.tmp)
		})
	}
	t.Run("sizes is not stopped", func(t *testing.T) {
		t.Parallel()
		b := m.box(t, map[string]string{"go": envGo, "df": stubDf})
		cmd := gateCmd(t, string(script))
		cmd.Args = append(cmd.Args, "sizes")
		cmd.Dir = b.dir
		cmd.Env = boxEnv(b.fake, b.tmp, "YARDR_TEST_FLOOR_GIB=", "FAKE_GOCACHE="+b.fake, "FAKE_KIB_CACHE=0", "FAKE_KIB_GOTMP=0", "FAKE_KIB_TMP=0")
		if out, code := runCmd(t, cmd); code != 0 || strings.Contains(out, "cannot run") {
			t.Errorf("exit %d, output %q, want exit 0 and no refusal", code, out)
		}
		if asked := fakeLog(b.fake, "df-calls"); asked != "" {
			t.Errorf("df was asked about %q, want nothing", asked)
		}
	})
}

// internal/diskkeep takes a rotated GOCACHE directory inside its grace only
// while the disk is under the gate's floor, and holds the number as a constant
// of its own beside the script's: a setting would be one more number for an
// operator to keep equal to it. This holds the two together, so that a floor
// changed in the script is changed there too (yardr-qzj1).
func TestDiskkeepFloorIsTheGatesFloor(t *testing.T) {
	t.Parallel()
	found := regexp.MustCompile(`(?m)^floorgib=([0-9]+)$`).FindSubmatch(gateScript(t))
	if found == nil {
		t.Fatalf("cannot find floorgib in %s: move the probe with the script", yardTest)
	}
	floor, _ := strconv.Atoi(string(found[1]))
	if floor != diskkeep.FloorGB {
		t.Errorf("floorgib is %d in %s and FloorGB is %d in internal/diskkeep: a cache would be taken before its grace under a floor the gate does not refuse at", floor, yardTest, diskkeep.FloorGB)
	}
}

// hangTest links dir/hang.test to perl, and returns the link. Run as
// `hang.test -e 'sleep 30'` it is what the watchdog takes for a go test binary:
// a process that sleeps, whose command as ps lists it starts with a path that
// ends in .test, and that SIGQUIT ends (status 131 in a shell) as it ends any
// program that does not catch it. It is no link to sleep: where the coreutils
// are one program that runs the utility its name says (Ubuntu 26.04's Rust
// coreutils, which ubuntu-latest runs, and busybox), `hang.test 30` is refused
// as no utility and ends at once with status 1, before the deadline it was to
// outlast.
func hangTest(t *testing.T, dir string) string {
	t.Helper()
	link := filepath.Join(dir, "hang.test")
	if err := os.Symlink(needTool(t, "perl"), link); err != nil {
		t.Fatal(err)
	}
	return link
}

// A gate ended by a signal prints no `pass`: its test line agrees with the
// non-zero status it ends with. The run below selects one package and is
// TERM'd in its own process group once its go test step starts: it must exit
// non-zero with no `: pass,` line. Where the shell runs the EXIT trap (bash)
// the line says `fail`; where it runs none on signal death (dash) there is
// no line at all, so a test line is only required to say `fail` when one is
// printed. Cleanup on signal death is the EXIT trap's, which dash skips, so
// unlike its neighbours this test asserts nothing is left behind. Each row
// signals its own process group, so the rows run in parallel.
//
// The deadline row is a run that nothing signals: YARDR_TEST_DEADLINE ends it
// by itself, which CI relies on to keep a log when a step runs past its job's
// limit. Its go test step starts a stand-in for a test binary (hangTest) that
// would sleep 30 s, and the run must end well before that: the binary is sent
// SIGQUIT, as Go answers by printing its goroutines, and the package it left
// failed is not run again, for the run is past its deadline. The stuck row is
// a run that does not end after the deadline, its step a sleep that is no test
// binary: the watchdog stops it when the grace is over, with the status 124
// and the test line `fail`, and leaves no process of the run behind.
func TestYardTestKilledGatePrintsNoPass(t *testing.T) {
	t.Parallel()
	script := gateScript(t)
	_, rows := yardTestRows(t)
	// The selection answers the gate's go list with the changed package
	// and every package the reads table names, so no row fails the run
	// for naming what is no package here.
	seen := map[string]bool{".": true, "a": true}
	dirs := []string{".", "a"}
	for _, row := range rows {
		for _, pkg := range row.pkgs {
			if !seen[pkg] {
				seen[pkg] = true
				dirs = append(dirs, pkg)
			}
		}
	}
	var list strings.Builder
	for _, d := range dirs {
		dir, imp := "$(pwd)/"+d, "m.test/m/"+d
		if d == "." {
			dir, imp = "$(pwd)", "m.test/m"
		}
		fmt.Fprintf(&list, "  printf '%%s\\n' \"%s|%s|||\"\n", imp, dir)
	}
	for _, c := range []struct {
		name        string
		groupSignal bool
		wantCode    int
	}{
		{"TERM", true, -1},
		{"INT", false, 130},
		{"deadline", false, 1},
		{"stuck", false, 124},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// The fake go answers the selection's list. For TERM it holds
			// its test step at a marker; for INT it signals the gate shell
			// and exits so the shell handles INT after the command returns;
			// for the deadline it runs hang.test (hangTest), which sleeps under
			// the name of a test binary, and fails the package it was ended in
			// as go test does, saying how hang.test ended.
			goFake := "#!/bin/sh\n" + hostScanPasses +
				"if [ \"$1\" = list ]; then\n" + list.String() +
				"elif [ \"$1\" = test ]; then\n" +
				"  : >\"$FAKE/started\"\n" +
				"  echo run >>\"$FAKE/test.runs\"\n" +
				"  if [ \"$SIGNAL\" = INT ]; then kill -INT \"$(cat \"$FAKE/gate.pid\")\"\n" +
				"  elif [ \"$SIGNAL\" = deadline ]; then\n" +
				"    \"$FAKE/hang.test\" -e 'sleep 30'; echo $? >\"$FAKE/quit.status\"\n" +
				"    printf 'FAIL\\tm.test/m/a\\t0.1s\\n'; exit 1\n" +
				"  elif [ \"$SIGNAL\" = stuck ]; then\n" +
				"    sleep 30 & echo $! >\"$FAKE/sleep.pid\"; wait $!\n" +
				"  else sleep 30; fi\n" +
				"fi\n"
			fake, tmp := fakeBins(t, map[string]string{"go": goFake})
			if c.name == "deadline" {
				hangTest(t, fake)
			}
			// A branch that changed one package's .go file: a plain run tests
			// that package, and asks go for the list of them.
			dir, base := gateRepo(t, map[string]string{"go.mod": "module m.test/m\n", "a/a.go": "package a\n"})
			writeFile(t, dir, "a/a.go", "package a\n\n// touched\n")
			cmd := gateCmd(t, "echo $$ > \"$FAKE/gate.pid\"\n"+string(script))
			cmd.Dir = dir
			// Its own process group, so the TERM below reaches the script and
			// the go test it holds, and nothing else.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.Env = boxEnv(fake, tmp, "YARDR_BASE="+base, "SIGNAL="+c.name, "YARDR_RACE_HELD=1")
			// The deadline is given in whole seconds, scaled to the machine: a run
			// that reaches its test step later than that is a deadline the
			// run was late for, which the load makes of a short one.
			deadline := int(testload.Scale(3*time.Second) / time.Second)
			if c.name == "deadline" || c.name == "stuck" {
				cmd.Env = append(cmd.Env, "YARDR_TEST_DEADLINE="+strconv.Itoa(deadline))
			}
			if c.name == "stuck" {
				cmd.Env = append(cmd.Env, "YARDR_TEST_DEADLINE_GRACE=2")
			}
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pgid := cmd.Process.Pid
			done := make(chan struct{})
			var runErr error
			go func() {
				runErr = cmd.Wait()
				close(done)
			}()
			// Once the test step starts, signal the gate as a tree kill
			// would, or let the fake go send INT to the waiting shell.
			marker := filepath.Join(fake, "started")
			pollUntil(t, 60*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
				if _, err := os.Stat(marker); err == nil {
					return true
				}
				select {
				case <-done:
					// The run can end between the stat above and this
					// look: the INT fake writes the marker, signals the
					// gate shell and exits at once. Stat once more and
					// fail only when the step truly never started.
					if _, err := os.Stat(marker); err == nil {
						return true
					}
					t.Fatalf("the run exited before its test step, output:\n%s%s", stdout.String(), stderr.String())
				default:
				}
				return false
			}, func(time.Duration) {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
				<-done
				t.Fatalf("the run never started its test step, output:\n%s%s", stdout.String(), stderr.String())
			})
			if c.groupSignal {
				if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
					<-done
					t.Fatalf("TERM the run's process group: %v", err)
				}
			}
			// The fuse is the deadline's own to keep: a run that outlives it
			// outlives the stand-in's 30 s too, and fails below on what it saw.
			pollUntil(t, 60*time.Second, 50*time.Millisecond, func(time.Time) bool {
				select {
				case <-done:
					return true
				default:
					return false
				}
			}, func(scaled time.Duration) {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
				<-done
				t.Fatalf("the run was still going after %v, output:\n%s%s", scaled, stdout.String(), stderr.String())
			})
			out := stdout.String() + stderr.String()
			if runErr == nil {
				t.Errorf("a killed gate exited 0, want non-zero")
			}
			if c.wantCode >= 0 {
				var ee *exec.ExitError
				if !errors.As(runErr, &ee) || ee.ExitCode() != c.wantCode {
					t.Errorf("a killed gate exited %v, want %d", runErr, c.wantCode)
				}
			}
			if strings.Contains(out, ": pass,") {
				t.Errorf("a killed gate printed a pass test line")
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "sh .yardr/test @") && !strings.Contains(line, ": fail,") {
					t.Errorf("a killed gate's test line %q, want fail", line)
				}
			}
			if c.name == "deadline" {
				wantRun(t, out, exitCode(t, runErr), 1,
					"test: deadline: the run has gone on for",
					"past its deadline of "+strconv.Itoa(deadline)+" s",
					"test: deadline: current gate step: go test",
					"test: deadline: still running, as pid, parent, age, MiB and command:",
					"SIGQUIT to pid",
					"test: not running the failed packages again: the deadline has passed",
					": fail,")
				// hang.test ended by SIGQUIT, which a shell reports as 128+3, and
				// the test step ran once.
				if got := fakeLog(fake, "quit.status"); got != "131" {
					t.Errorf("hang.test ended with %q, want 131: SIGQUIT, which a Go test binary answers with its goroutines", got)
				}
				if got := strings.Count(fakeLog(fake, "test.runs"), "run"); got != 1 {
					t.Errorf("the test step ran %d times, want once: a run past its deadline runs no failed package again", got)
				}
			}
			if c.name == "stuck" {
				wantRun(t, out, exitCode(t, runErr), 124,
					"past its deadline of "+strconv.Itoa(deadline)+" s",
					"test: deadline: the run is still going 2 s after its deadline: stopping it",
					": fail,")
				if strings.Contains(out, "SIGQUIT to pid") {
					t.Errorf("a step that is no test binary was sent SIGQUIT")
				}
				pid, err := strconv.Atoi(fakeLog(fake, "sleep.pid"))
				if err != nil {
					t.Fatalf("the stuck step did not record its sleep: %v", err)
				}
				pollUntil(t, 10*time.Second, 20*time.Millisecond, func(time.Time) bool { return !testload.Running(pid) },
					func(time.Duration) { t.Errorf("the step's sleep, pid %d, is still running after the run ended", pid) })
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
		})
	}
	t.Run("deadline process list", testYardTestDeadlineListsTheRunsProcesses)
}

// A run's deadline lists the processes the run started, and asks the go test
// binaries among them for their goroutines: deadlineps and deadlinebinaries are
// cut out of the script and run against a real tree. The tree is a shell that
// starts hang.test (hangTest, a sleep under a test binary's name), a plain
// sleep, and a shell that has a *.test name only as an argument, as the linker
// has the name of the binary it writes: the first is a test binary and the
// others are not.
// A sleep the test starts apart from the tree is no part of it, and neither is
// the shell that asks, nor the ps it runs.
func testYardTestDeadlineListsTheRunsProcesses(t *testing.T) {
	t.Parallel()
	script := gateScript(t)
	hang := hangTest(t, t.TempDir())
	// The run: its shell, and under it the three above. The last has two
	// commands, so that the shell runs a child and keeps its own words.
	run := exec.Command("sh", "-c", `"$0" -e 'sleep 30' & sleep 30 & sh -c 'sleep 30; :' linked.test & wait`, hang)
	run.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	outsider := exec.Command("sleep", "30")
	if err := outsider.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-run.Process.Pid, syscall.SIGKILL)
		_ = outsider.Process.Kill()
		_ = run.Wait()
		_ = outsider.Wait()
	})
	funcs := scriptFunc(t, script, "deadlineps") + scriptFunc(t, script, "deadlinebinaries")
	// The tree takes a moment to stand: ask until all four are there.
	var tree, binaries []string
	pollUntil(t, 20*time.Second, 50*time.Millisecond, func(time.Time) bool {
		out, err := exec.Command("sh", "-c", funcs+"main=$1\ndeadlineps \"$1\" $$\necho ---\ndeadlinebinaries", "sh", strconv.Itoa(run.Process.Pid)).Output()
		if err != nil {
			t.Fatalf("the functions: %v", err)
		}
		listed, bins, _ := strings.Cut(string(out), "---\n")
		tree = strings.Split(strings.TrimSpace(listed), "\n")
		binaries = strings.Fields(bins)
		return len(tree) >= 4
	}, func(time.Duration) {
		t.Fatalf("the run's processes never numbered four: %q", tree)
	})
	var hangPid string
	for _, line := range tree {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			t.Errorf("line %q has %d fields, want pid, parent, age, MiB and command", line, len(f))
			continue
		}
		if f[0] == strconv.Itoa(run.Process.Pid) || f[0] == strconv.Itoa(outsider.Process.Pid) {
			t.Errorf("line %q names the run's own shell or a process outside it", line)
		}
		if f[4] == hang+" -e sleep 30" {
			hangPid = f[0]
		}
	}
	if len(tree) != 4 {
		t.Errorf("the tree has %d processes, want the run's four (hang.test, sleep, a shell, its sleep): %q", len(tree), tree)
	}
	if hangPid == "" {
		t.Fatalf("no line names %s: %q", hang+" -e sleep 30", tree)
	}
	if len(binaries) != 1 || binaries[0] != hangPid {
		t.Errorf("test binaries %q, want only hang.test's pid %s: a *.test argument is no test binary", binaries, hangPid)
	}
}

// The race leg runs under one machine-wide lock: a gate whose race step
// starts while another holds the lock waits for it, holds it for the run,
// then releases it, and says how long it waited. Only a landing has a race
// leg (docs/testing.md R4); the one these tests run has no comparable base,
// as CI's has not, so it picks no packages from the fake go. The test holds
// the lock past the run's linux vet, its last go step before the race leg,
// until the run says it waits, so the wait spans whole seconds however slowly
// the run started under load; its own home stands in for the yard's, so no
// real gate waits on it. Once the race leg starts, the lock is the run's until
// its budget checks end: the test cannot take it during the race run or its
// isolated rerun, and can once the leg has ended. The rerun is the quiet
// run's, which sets YARDR_R1_STRICT, so the run is started as that one is. The
// vets run before the lock is held.
func TestYardTestRaceLegWaitsForTheLock(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	script := gateScript(t)
	_, staticCall := ciStaticcheck(t)
	home, held := holdRaceLock(t)
	fake, tmp := fakeBins(t, map[string]string{
		// The landing's socket step runs beside the race leg and holds no
		// lock: this go ignores it, so the calls are the race leg's.
		// Each go test waits for the test's release before it prints, so
		// the leg cannot pass the observation window before the lock is
		// checked; the bound caps the orphan where the run was killed
		// first, as the plain-lock fake's does.
		"go": `#!/bin/sh
[ -z "$YARDR_TEST_RPC" ] || exit 0
echo "${GOOS:+$GOOS }$*" >>"$FAKE/calls"
` + hostScanPasses + `waitrelease() {
  n=0
  while [ ! -e "$1" ] && [ "$n" -lt 120 ]; do sleep 0.1; n=$((n+1)); done
}
if [ "$1" = test ]; then
  case "$*" in
  *"-count=1"*)
    waitrelease "$FAKE/release2"
    echo 'ok  yardr.dev/yardr/internal/dispatch 12.3s'
    ;;
  *)
    waitrelease "$FAKE/release1"
    echo 'ok  yardr.dev/yardr/internal/dispatch 1m1.2s'
    ;;
  esac
fi
`,
	})
	// A landing with no comparable base tests every package, and asks go for
	// no list of them.
	dir, _ := gateRepo(t, map[string]string{".yardr/test": string(script), "go.mod": "module yardr.dev/yardr\n"})
	// The output goes into a file, as plainLockStart's does, so the test reads
	// it while the run goes: the lock is let go of when the output says the
	// run waits.
	out, err := os.CreateTemp("", "raceleg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		out.Close()
		os.Remove(out.Name())
	})
	cmd := exec.Command("sh", ".yardr/test")
	cmd.Dir = dir
	cmd.Env = boxEnv(fake, tmp, "YARDR_LANDING=1", "YARDR_R1_STRICT=1", "YARDR_BASE=nowhere", "HOME="+home)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// A failed poll must not leave the fake test waiting on its release file
	// or leave the gate unreaped in the package test process.
	t.Cleanup(func() {
		if cmd.ProcessState != nil {
			return
		}
		for _, name := range []string{"release1", "release2"} {
			_ = os.WriteFile(filepath.Join(fake, name), []byte("go\n"), 0o644)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	// The run's staticcheck is its last go step before the race leg: hold the
	// lock until the run says it waits, so the wait is real by construction
	// and spans whole seconds.
	callsPath := filepath.Join(fake, "calls")
	waitFor := func(what string) {
		t.Helper()
		pollUntil(t, 60*time.Second, 100*time.Millisecond, func(_ time.Time) bool {
			calls, _ := os.ReadFile(callsPath)
			return strings.Contains(string(calls), what)
		}, func(time.Duration) {
			cmd.Process.Kill()
			b, _ := os.ReadFile(out.Name())
			t.Fatalf("the run never reached %s, output:\n%s", what, b)
		})
	}
	waitFor(staticCall)
	// Let go of the lock only once the run says it waits, however long the
	// machine takes it to try.
	plainLockWaitStarted(t, cmd, out)
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	// The race leg starts once it has the lock. It keeps it through the
	// package-budget rerun, so the test cannot take it during either run.
	// Each go test waits for its release, so the leg is still in the run
	// the check names when the check runs.
	waitFor("test -race")
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Errorf("took the lock while the race run holds it")
	}
	plainLockSettle(t, filepath.Join(fake, "release1"))
	waitFor("test -race -count=1")
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Errorf("took the lock while the package-budget rerun holds it")
	}
	plainLockSettle(t, filepath.Join(fake, "release2"))
	got, err := plainLockFinish(cmd, out)
	if err != nil {
		t.Fatalf("err %v, output:\n%s", err, got)
	}
	wantQueued(t, "the run", got)
	calls, _ := os.ReadFile(callsPath)
	if got, want := strings.TrimSpace(string(calls)), "vet ./...\nlinux vet ./...\n"+hostScanCall+"\n"+staticCall+"\ntest -race ./...\ntest -race -count=1 yardr.dev/yardr/internal/dispatch"; got != want {
		t.Errorf("go was run as:\n%s\nwant:\n%s", got, want)
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("cannot take the lock after the run ended: %v", err)
	}
	wantEmpty(t, tmp)
}

// holdRaceLock takes the race lock under a home of its own, as a run ahead in
// the queue would, and returns the home and the lock's file, which the case
// lets go of with Flock once the run behind it may have the lock.
func holdRaceLock(t *testing.T) (home string, held *os.File) {
	t.Helper()
	home = t.TempDir()
	lock := filepath.Join(home, ".yardr", "race.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(lock, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("holding the lock: %v", err)
	}
	return home, held
}

// plainLockFixture builds a module the plain-lock tests run the gate
// against: every package the gate's reads table names (pick fails a row
// whose package is gone), four leaf packages nothing imports, and the gate
// script filed as .yardr/test, so a leg that queues re-enters from a path.
// Every package is a leaf, so a change selects the changed set alone. It
// returns the directory, its base commit and its package directories.
func plainLockFixture(t *testing.T, script []byte) (dir, base string, pkgs []string) {
	t.Helper()
	_, rows := yardTestRows(t)
	files := map[string]string{"go.mod": "module m.test/m\n\ngo 1.21\n", ".yardr/test": string(script)}
	seen := map[string]bool{}
	add := func(pkg string) {
		if !seen[pkg] {
			seen[pkg] = true
			pkgs = append(pkgs, pkg)
		}
		files[pkg+"/p.go"] = "package p\n"
	}
	for _, row := range rows {
		for _, pkg := range row.pkgs {
			add(pkg)
		}
	}
	for _, leaf := range []string{"a", "b", "c", "d"} {
		add(leaf)
	}
	// The directories of the filesizes-listed files, which gateRepo writes,
	// join the package list, which stays the suite's whole set: the
	// whole-suite tests change over 70% of it (overPlainLine).
	_, _, _, sizeRows := yardTestProbe(t)
	for _, row := range sizeRows {
		if d := row.path[:strings.LastIndex(row.path, "/")]; !seen[d] {
			seen[d] = true
			pkgs = append(pkgs, d)
		}
	}
	dir, base = gateRepo(t, files)
	return dir, base, pkgs
}

// overPlainLine is how many of the fixture's packages a plain selection
// changes to queue on the race lock: one over the 70% wholeplain takes for
// the whole suite, a margin against the fixture's count being off by one.
// TestYardTestWholePlainThreshold says where the line is exactly; a retune of
// it moves this count too.
func overPlainLine(pkgs []string) int { return len(pkgs)*7/10 + 1 }

// plainLockFake writes the go a plain-lock run drives: the real one for the
// list of packages, and every other call written down, after "conformance"
// when the run has the mark that a change under conformance/ gives it. A go
// test also marks its start and end in ORDER (RUN names the run), waiting for
// RELEASE first, and prints the ok lines OKS names, so two runs' legs order
// themselves in one file.
func plainLockFake(t *testing.T, realGo string) (fake string) {
	t.Helper()
	text := "#!/bin/sh\n" +
		"if [ \"$1\" = list ]; then HOME=$REAL_HOME exec \"$REAL_GO\" \"$@\"; fi\n" +
		"echo \"${YARDR_CONFORMANCE:+conformance }${GOOS:+$GOOS }$*\" >>\"$FAKE/calls\"\n" + hostScanPasses +
		"if [ \"$1\" = test ]; then\n" +
		"  echo \"start-$RUN\" >>\"$ORDER\"\n" +
		"  n=0\n" +
		"  while [ ! -e \"$RELEASE\" ] && [ \"$n\" -lt 600 ]; do sleep 0.1; n=$((n+1)); done\n" +
		"  echo \"end-$RUN\" >>\"$ORDER\"\n" +
		"  for p in $OKS; do echo \"ok  $p  0.1s\"; done\n" +
		"fi\n"
	fake, _ = fakeBins(t, map[string]string{"go": text})
	return fake
}

// plainLockTicket waits for a ticket carrying this bead, and returns its
// name: the queue publishes the wait as data.
func plainLockTicket(t *testing.T, cmd *exec.Cmd, qdir, bead string) string {
	t.Helper()
	var found string
	pollUntil(t, 60*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		for _, ticket := range raceQueue(t, qdir) {
			if ticket.bead == bead {
				found = ticket.name
				return true
			}
		}
		return false
	}, func(fuse time.Duration) {
		cmd.Process.Kill()
		t.Fatalf("no ticket for %s in %s", bead, fuse)
	})
	return found
}

// plainLockWaitStarted waits until a started run prints the marker of its
// wait's start, which it prints when its first attempt at the lock finds the
// lock held. A case that holds the lock for the run, itself or in the run
// ahead of it, lets go of it only then: a clock cannot say so, for the first
// attempt follows the ticket by as long as the run's look at the queue takes
// (a ps for each ticket where the system has no /proc), which a loaded
// machine stretches past any hold. A lock let go of before that attempt is
// taken at once, and the run prints no marker, though it counts the seconds
// since its ticket as waited.
func plainLockWaitStarted(t *testing.T, cmd *exec.Cmd, out *os.File) {
	t.Helper()
	pollUntil(t, 60*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		b, _ := os.ReadFile(out.Name())
		return raceWaitStarted.Match(b)
	}, func(fuse time.Duration) {
		cmd.Process.Kill()
		b, _ := os.ReadFile(out.Name())
		t.Fatalf("no start marker for the race-lock wait in %s:\n%s", fuse, b)
	})
}

// plainLockStart starts the gate in dir against base: under ctx, with a
// home and fake go of its own, and the bead for its ticket. The caller
// applies its changes first. The fake go test marks its start and end in
// order, waiting for release first, and prints the ok lines oks names;
// the caller settles release when the leg may pass.
func plainLockStart(t *testing.T, ctx context.Context, dir, base, home, realGo, bead, order, release, oks string, env []string) (cmd *exec.Cmd, fake string, out *os.File) {
	t.Helper()
	fake = plainLockFake(t, realGo)
	out, err := os.CreateTemp("", "wholeplain")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(out.Name()) })
	cmd = exec.CommandContext(ctx, "sh", ".yardr/test")
	cmd.Dir = dir
	cmd.Env = append(scriptEnv(),
		pathWith(fake),
		"YARDR_BASE="+base, "YARDR_BEAD="+bead,
		"HOME="+home, "REAL_HOME="+os.Getenv("HOME"),
		"FAKE="+fake, "REAL_GO="+realGo,
		"RUN="+bead, "ORDER="+order, "RELEASE="+release, "OKS="+oks)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		out.Close()
		t.Fatal(err)
	}
	return cmd, fake, out
}

// plainLockFinish waits for a started gate and returns its output.
func plainLockFinish(cmd *exec.Cmd, out *os.File) (string, error) {
	err := cmd.Wait()
	out.Close()
	b, _ := os.ReadFile(out.Name())
	return string(b), err
}

// plainLockSettle lets a started run's go test pass: the release its fake
// go waits for.
func plainLockSettle(t *testing.T, release string) {
	t.Helper()
	if err := os.WriteFile(release, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Two whole-suite plain runs serialize on the race lock: the second queues
// behind the first as class 1, waits, then runs. The selection is over
// 70% of the fixture's packages, so the plain step queues; the first run's
// go test waits for the test's release, which comes once the second says it
// waits, so the second's wait is real by construction and spans whole
// seconds. Each run has its own directory, worktree and bead, and the two
// share one lock, as two builders' runs do.
func TestYardTestWholePlainRunsSerialize(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	realGo := needTool(t, "go")
	script := gateScript(t)
	_, staticCall := ciStaticcheck(t)
	home := t.TempDir()
	order := filepath.Join(t.TempDir(), "order")
	release := filepath.Join(t.TempDir(), "release")
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(90*time.Second))
	defer cancel()
	dir1, base1, pkgs := plainLockFixture(t, script)
	// The second run's worktree is a copy of the first's: the same base
	// and files in its own directory, as two builders' runs each have
	// their own. Staging the fixture twice built the same repository
	// twice.
	dir2 := copyFixture(t, dir1)
	base2 := base1
	// Over 70% of the suite's packages, changed in both worktrees: the same
	// step, the same queue. Nothing imports anything, so the selection is
	// the changed set alone.
	need := overPlainLine(pkgs)
	changed := make([]string, 0, need)
	oks := make([]string, 0, need)
	for _, pkg := range pkgs[:need] {
		changed = append(changed, pkg+"/p.go")
		if pkg == "." {
			oks = append(oks, "m.test/m")
		} else {
			oks = append(oks, "m.test/m/"+pkg)
		}
	}
	change := func(dir string) {
		t.Helper()
		for i, name := range changed {
			writeFile(t, dir, name, fmt.Sprintf("package p\n\nvar Changed%d int\n", i))
		}
		gitT(t, dir, "add", "-A")
	}
	change(dir1)
	change(dir2)
	cmd1, fake1, out1 := plainLockStart(t, ctx, dir1, base1, home, realGo, "run1", order, release, strings.Join(oks, " "), nil)
	// The first run's go test marks its start once it holds the lock; the
	// second starts only then, so the two legs cannot interleave by luck.
	waitOrder := func(mark string) {
		t.Helper()
		pollUntil(t, 60*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
			b, _ := os.ReadFile(order)
			return strings.Contains(string(b), mark+"\n")
		}, func(time.Duration) {
			cmd1.Process.Kill()
			b1, _ := os.ReadFile(out1.Name())
			t.Fatalf("the order never holds %s:\n%s", mark, b1)
		})
	}
	waitOrder("start-run1")
	cmd2, fake2, out2 := plainLockStart(t, ctx, dir2, base2, home, realGo, "run2", order, release, strings.Join(oks, " "), nil)
	qdir := filepath.Join(home, ".yardr", "race.queue")
	ticket := plainLockTicket(t, cmd2, qdir, "run2")
	if !strings.HasPrefix(ticket, "1-") {
		t.Errorf("the second run's ticket is %s, want class 1", ticket)
	}
	// Let the first run's leg pass only once the second says it waits,
	// however long the machine takes it to try.
	plainLockWaitStarted(t, cmd2, out2)
	if b, _ := os.ReadFile(order); strings.Contains(string(b), "start-run2\n") {
		t.Errorf("the second run's leg started while the first holds the lock")
	}
	plainLockSettle(t, release)
	b1, err1 := plainLockFinish(cmd1, out1)
	b2, err2 := plainLockFinish(cmd2, out2)
	if err1 != nil {
		t.Errorf("the first run exits with %v:\n%s", err1, b1)
	}
	if err2 != nil {
		t.Errorf("the second run exits with %v:\n%s", err2, b2)
	}
	slices.Sort(oks)
	wantCalls := "vet ./...\nbuild ./...\n" + hostScanCall + "\n" + staticCall + "\ntest " + strings.Join(oks, " ")
	for i, fake := range []string{fake1, fake2} {
		if calls, _ := os.ReadFile(filepath.Join(fake, "calls")); strings.TrimSpace(string(calls)) != wantCalls {
			t.Errorf("run %d's go was run as:\n%s\nwant:\n%s", i+1, calls, wantCalls)
		}
	}
	if b, _ := os.ReadFile(order); string(b) != "start-run1\nend-run1\nstart-run2\nend-run2\n" {
		t.Errorf("the legs ordered %q, want the first's whole leg before the second's", b)
	}
	// The second run queued: its wait-started line and its waited seconds.
	// The first took the free lock and printed neither.
	wantQueued(t, "the second run", b2)
	if raceWaitStarted.MatchString(b1) {
		t.Errorf("the first run queued for a free lock:\n%s", b1)
	}
	if entries, _ := os.ReadDir(qdir); len(entries) != 0 {
		t.Errorf("tickets left behind: %v", entries)
	}
}

// A plain run over go.mod, or over a file no row knows, tests every package,
// and queues for it on the race lock as class 1: held here by the test until
// the run says it waits, the run waits with its ticket out, then runs when
// the lock is free, with the same wait line and waited seconds a landing's
// wait prints. A change under conformance/ among them marks the run for
// conformance/bdp's test, and the leg that queues, which a worker the lock's
// holder starts runs, has the mark as the steps before it do.
func TestYardTestWholePlainPathsQueue(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	realGo := needTool(t, "go")
	script := gateScript(t)
	_, staticCall := ciStaticcheck(t)
	// One template fixture: each case copies it and changes its own copy,
	// so the three do not stage the same repository twice.
	template, base, _ := plainLockFixture(t, script)
	changeGoMod := func(t *testing.T, dir string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), append(b, []byte("\n// changed\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string)
		marked bool // the go calls of the run have the conformance mark
	}{
		{"go.mod", changeGoMod, false},
		{"a file no row knows", func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "contrib/x.txt", "changed\n")
		}, false},
		{"go.mod and a script under conformance/", func(t *testing.T, dir string) {
			t.Helper()
			changeGoMod(t, dir)
			writeFile(t, dir, "conformance/bdp/probe-core.sh", "changed\n")
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home, held := holdRaceLock(t)
			dir := copyFixture(t, template)
			c.change(t, dir)
			gitT(t, dir, "add", "-A")
			// The context is a fuse against a hang, sized to the load: the run
			// is awaited as work, and the gate's own steps before it queues
			// take as long as the machine makes them.
			ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(2*time.Minute))
			defer cancel()
			order := filepath.Join(t.TempDir(), "order")
			release := filepath.Join(t.TempDir(), "release")
			cmd, fake, out := plainLockStart(t, ctx, dir, base, home, realGo, "whole-bead", order, release, "m.test/m/a m.test/m/b", nil)
			plainLockSettle(t, release)
			qdir := filepath.Join(home, ".yardr", "race.queue")
			ticket := plainLockTicket(t, cmd, qdir, "whole-bead")
			if !strings.HasPrefix(ticket, "1-") {
				t.Errorf("the run's ticket is %s, want class 1", ticket)
			}
			if calls, _ := os.ReadFile(filepath.Join(fake, "calls")); strings.Contains(string(calls), "test ./...") {
				t.Errorf("the run's leg started while the lock is held")
			}
			// Let go of the lock only once the run says it waits, however long
			// the machine takes it to try.
			plainLockWaitStarted(t, cmd, out)
			if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			got, err := plainLockFinish(cmd, out)
			if err != nil {
				t.Fatalf("err %v, output:\n%s", err, got)
			}
			wantQueued(t, "the run", got)
			want := "vet ./...\nbuild ./...\n" + hostScanCall + "\n" + staticCall + "\ntest ./..."
			if c.marked {
				want = "conformance vet ./...\nconformance build ./...\nconformance " + hostScanCall + "\nconformance " + staticCall + "\nconformance test ./..."
			}
			if calls, _ := os.ReadFile(filepath.Join(fake, "calls")); strings.TrimSpace(string(calls)) != want {
				t.Errorf("go was run as:\n%s\nwant:\n%s", calls, want)
			}
			if entries, _ := os.ReadDir(qdir); len(entries) != 0 {
				t.Errorf("tickets left behind: %v", entries)
			}
		})
	}
}

// A plain run over one leaf package takes no ticket and finishes in
// seconds: the lock is held here, so a run that queued would wait on it
// instead of passing, and the queue stays empty, the output without a
// wait line.
func TestYardTestLeafPlainRunTakesNoTicket(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	realGo := needTool(t, "go")
	script := gateScript(t)
	_, staticCall := ciStaticcheck(t)
	home, _ := holdRaceLock(t)
	dir, base, _ := plainLockFixture(t, script)
	writeFile(t, dir, "a/p.go", "package p\n\nvar Changed int\n")
	gitT(t, dir, "add", "-A")
	// The context is a fuse, and a kill by it reads as a queue, so it is sized
	// to the load: the gate's own go list and scans take as long as the
	// machine makes them, while a run that queued waits on the held lock for a
	// fuse of any size.
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(2*time.Minute))
	defer cancel()
	order := filepath.Join(t.TempDir(), "order")
	release := filepath.Join(t.TempDir(), "release")
	cmd, fake, out := plainLockStart(t, ctx, dir, base, home, realGo, "leaf-bead", order, release, "m.test/m/a", nil)
	plainLockSettle(t, release)
	got, err := plainLockFinish(cmd, out)
	if err != nil {
		t.Fatalf("a leaf run under a held lock exits with %v, as if it queued:\n%s", err, got)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, ".yardr", "race.queue")); len(entries) != 0 {
		t.Errorf("the run queued tickets: %v", entries)
	}
	if raceWaitStarted.MatchString(got) {
		t.Errorf("the run printed a race-lock wait line:\n%s", got)
	}
	want := "vet ./...\nbuild ./...\n" + hostScanCall + "\n" + staticCall + "\ntest m.test/m/a"
	if calls, _ := os.ReadFile(filepath.Join(fake, "calls")); strings.TrimSpace(string(calls)) != want {
		t.Errorf("go was run as:\n%s\nwant:\n%s", calls, want)
	}
}

// A run nested in another's leg shares its hold instead of waiting on it:
// a whole-suite plain run with YARDR_RACE_HELD set takes no ticket, though
// the lock is held here and the selection queues without it.
func TestYardTestHeldWholePlainRunNeverQueues(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	realGo := needTool(t, "go")
	script := gateScript(t)
	home, _ := holdRaceLock(t)
	dir, base, pkgs := plainLockFixture(t, script)
	changed := pkgs[:overPlainLine(pkgs)]
	for i, pkg := range changed {
		writeFile(t, dir, pkg+"/p.go", fmt.Sprintf("package p\n\nvar Changed%d int\n", i))
	}
	gitT(t, dir, "add", "-A")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	order := filepath.Join(t.TempDir(), "order")
	release := filepath.Join(t.TempDir(), "release")
	cmd, _, out := plainLockStart(t, ctx, dir, base, home, realGo, "held-bead", order, release, "m.test/m/a", []string{"YARDR_RACE_HELD=1"})
	plainLockSettle(t, release)
	got, err := plainLockFinish(cmd, out)
	if err != nil {
		t.Fatalf("a held run under a held lock exits with %v, as if it queued:\n%s", err, got)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, ".yardr", "race.queue")); len(entries) != 0 {
		t.Errorf("the run queued tickets: %v", entries)
	}
	if raceWaitStarted.MatchString(got) {
		t.Errorf("the run printed a race-lock wait line:\n%s", got)
	}
}

// wholeplain is the gate's verdict on a plain selection: the whole suite at
// 70% of the suite's packages or more, counted from pick's lists, the test
// variants folded to their package. The probe cuts it out of .yardr/test,
// failing when the script no longer holds that shape, and the cases feed it
// canned pairs: the boundary both ways, in the suite's own size and in small
// suites where the line rounds, and every variant spelling.
func TestYardTestWholePlainThreshold(t *testing.T) {
	t.Parallel()
	b := gateScript(t)
	_, fn, ok := strings.Cut(string(b), "\nwholeplain() {\n")
	if ok {
		fn, _, ok = strings.Cut("\nwholeplain() {\n"+fn, "\n}\n")
	}
	if !ok || !strings.Contains(fn, "* total") {
		t.Fatalf("cannot cut wholeplain out of %s: move the probe with the script", yardTest)
	}
	probe := filepath.Join(t.TempDir(), "probe.sh")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n"+fn+"\n}\n\"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// pkgsLine is one go list -test line; only the import path counts.
	pkgsLine := func(path string) string { return path + "|/tmp/x|m.test/m/z||\n" }
	// suite is the first n packages of a canned suite, so a selection of it
	// is a prefix of the suite it is picked from.
	suite := func(n int) []string {
		paths := make([]string, n)
		for i := range paths {
			paths[i] = fmt.Sprintf("m.test/m/p%02d", i)
		}
		return paths
	}
	for _, c := range []struct {
		name  string
		pkgs  []string
		run   []string
		whole bool
	}{
		// The suite had 57 packages when the line was set: 70% of that is
		// 39.9, so the line is 40 and not the 39 a rounded-down one gives.
		{"40 of 57 queues", suite(57), suite(40), true},
		{"39 of 57 skips", suite(57), suite(39), false},
		// Those two only bracket the line between 68.4% and 70.2%: exactly
		// 70% queues, and the whole percent under it does not.
		{"exactly 70% queues", suite(10), suite(7), true},
		{"69 of 100 skips", suite(100), suite(69), false},
		// A small suite rounds up the same way: 70% of four is 2.8, of three
		// 2.1, of two 1.4.
		{"three of four queues", suite(4), suite(3), true},
		{"half of four skips", suite(4), suite(2), false},
		{"two of three skips", suite(3), suite(2), false},
		{"one of two skips", suite(2), suite(1), false},
		{"all queues", suite(2), suite(2), true},
		{"none skips", suite(2), nil, false},
		// Both packages are selected, so only the folding makes it all of
		// them: counted by line it is two of five.
		{"test variants fold to their package", []string{"m.test/m/a", "m.test/m/a [m.test/m/a.test]", "m.test/m/a_test [m.test/m/a.test]", "m.test/m/a.test", "m.test/m/b"},
			[]string{"m.test/m/a", "m.test/m/b"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var pkgs, run strings.Builder
			for _, p := range c.pkgs {
				pkgs.WriteString(pkgsLine(p))
			}
			for _, p := range c.run {
				run.WriteString(p + "\n")
			}
			writeFile(t, dir, "pkgs", pkgs.String())
			writeFile(t, dir, "run", run.String())
			cmd := exec.Command("sh", probe, "wholeplain", filepath.Join(dir, "pkgs"), filepath.Join(dir, "run"))
			cmd.Env = scriptEnv()
			out, code := runCmd(t, cmd)
			want := 1
			if c.whole {
				want = 0
			}
			if code != want || len(out) != 0 {
				t.Errorf("exit %d, output %q, want exit %d and no output", code, out, want)
			}
		})
	}
}

// The race lock is a file of the yard's: a gate that makes the yard's home
// and the lock in it makes them as the yard makes its own, the home and the
// ticket queue 0700 and the lock file 0600, whatever the umask.
func TestYardTestRaceLockIsTheYards(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	script := gateScript(t)
	home := t.TempDir()
	fake, tmp := fakeBins(t, map[string]string{"go": "#!/bin/sh\n"})
	// A landing with no comparable base tests every package: only a landing
	// has a race leg.
	dir, _ := gateRepo(t, map[string]string{".yardr/test": string(script), "go.mod": "module m.test/m\n"})
	cmd := exec.Command("sh", "-c", "umask 022; sh .yardr/test")
	cmd.Dir = dir
	cmd.Env = boxEnv(fake, tmp, "YARDR_LANDING=1", "YARDR_BASE=nowhere", "HOME="+home)
	if out, code := runCmd(t, cmd); code != 0 {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Join(home, ".yardr"):               0o700,
		filepath.Join(home, ".yardr", "race.lock"):  0o600,
		filepath.Join(home, ".yardr", "race.queue"): 0o700,
	} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s is %o, want %o", path, got, want)
		}
	}
}

// The race lock dies with the run, whatever the run leaves behind: a run
// under racelocked that backgrounds a long sleep and exits releases the
// lock at once, so a second run gets it at its first attempt (an orphaned
// sleep once held it past the run: yardr-tsms). A run that has to queue says
// so before its first sleep. How long one takes is the machine's and is not
// asserted: it starts a ps for every look at a pid, and those starts took a
// second run 2.5 s beside a race suite (yardr-q9vn) and 1.0 to 3.4 s at load
// 60 to 80, none of them queued. The holder also ends as a shell would: the
// run's exit status, 128+n for a run ended by signal n, and a TERM to the
// holder stops the run with it. The holder speaks the worker protocol, status
// file first and the run re-execed with YARDR_TEST_RACE_LEG; the probe answers
// as a worker that runs no leg, so it pins the holder alone. Its own home
// stands in for the yard's, so no real gate waits on it.
func TestYardTestRaceLockDiesWithTheRun(t *testing.T) {
	// Its driver, home and the processes it kills are its own.
	t.Parallel()
	driver, home := raceLockDriver(t)
	statusFile := filepath.Join(home, "status")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	run := func(ctx context.Context, args ...string) (int, []byte) {
		t.Helper()
		// Into a file, not a pipe: a run that orphans a sleep would hold
		// a pipe open past its own exit, and the wait below with it.
		outFile, err := os.CreateTemp("", "racelocked")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(outFile.Name())
		cmd := exec.CommandContext(ctx, driver, append([]string{statusFile}, args...)...)
		cmd.Env = append(scriptEnv(), "HOME="+home)
		cmd.Stdout, cmd.Stderr = outFile, outFile
		err = cmd.Run()
		outFile.Close()
		out, _ := os.ReadFile(outFile.Name())
		if err == nil {
			return 0, out
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), out
		}
		t.Fatalf("racelocked %v: %v\n%s", args, err, out)
		return 0, nil
	}
	pidOf := func(path string) int {
		t.Helper()
		p, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(p)))
		if err != nil {
			t.Fatalf("%s holds %q, not a pid", path, p)
		}
		return pid
	}
	// A run that backgrounds a long sleep and exits: the sleep outlives
	// it, and the lock must not.
	pidFile := filepath.Join(home, "sleeper")
	t.Cleanup(func() {
		if p, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(p))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	if code, out := run(context.Background(), "sh", "-c", "sleep 300 & echo $! >"+quote(pidFile)); code != 0 {
		t.Fatalf("the run that orphans a sleep exits %d, want 0:\n%s", code, out)
	}
	if pid := pidOf(pidFile); syscall.Kill(pid, 0) != nil {
		t.Fatalf("the backgrounded sleep (pid %d) is already gone: the run below proves nothing", pid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code, out := run(ctx, "true")
	if ctx.Err() != nil {
		t.Fatalf("a second run waits past 30 s for a lock the first left behind:\n%s", out)
	}
	if code != 0 {
		t.Fatalf("a second run exits %d, want 0:\n%s", code, out)
	}
	if raceWaitStarted.Match(out) {
		t.Errorf("a second run had to queue for a lock the first left behind:\n%s", out)
	}
	// The holder reports the run's end as a shell would.
	if code, out := run(context.Background(), "sh", "-c", "exit 3"); code != 3 {
		t.Errorf("a run that exits 3 is reported as %d:\n%s", code, out)
	}
	if code, out := run(context.Background(), "sh", "-c", "kill -TERM $$"); code != 143 {
		t.Errorf("a run ended by TERM is reported as %d, want 143:\n%s", code, out)
	}
	// A TERM to the holder stops the run with it: the run TERMs its
	// parent, the holder, and the holder must stop the worker's whole
	// process group, including a child the run leaves in the background.
	victim := filepath.Join(home, "victim")
	victimChild := filepath.Join(home, "victim-child")
	t.Cleanup(func() {
		for _, path := range []string{victim, victimChild} {
			if p, err := os.ReadFile(path); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(p))); err == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
	})
	code, out = run(context.Background(), "sh", "-c", "echo $$ >"+quote(victim)+"; sleep 30 & echo $! >"+quote(victimChild)+"; kill -TERM $PPID; wait")
	if code != 143 {
		t.Fatalf("a run that TERMs its holder is reported as %d, want 143:\n%s", code, out)
	}
	if pid := pidOf(victim); syscall.Kill(pid, 0) == nil {
		t.Errorf("the run (pid %d) survived the TERM to its holder: it was not forwarded", pid)
	}
	// The child's parent is gone, so the init of the machine adopts it, and
	// where that one does not wait for what it adopts (a container without an
	// init) the killed child stays a zombie that kill -0 still answers for.
	childPID := pidOf(victimChild)
	pollUntil(t, 5*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		return !testload.Running(childPID)
	}, func(time.Duration) {
		t.Errorf("the run's child (pid %d) survived the TERM to its holder", childPID)
	})
}

// The package budget is the quiet run's alone, which sets YARDR_R1_STRICT, and
// its re-run shares the race leg's hold on the lock: a package over budget in
// the run is run again alone, with the leg's flags and -count=1, and judged by
// the re-run, and the leg takes the lock once, for the run, never again for
// the re-run. The perl is a stand-in that logs every hold and runs the rest,
// so the run takes no real lock. Every row runs the gate under its own home
// and lock, so the rows run in parallel.
//
// The rows without the setting are landings, which run nothing again and print
// no R1 line however far over budget the leg ran a package: a landing's race
// leg loads the machine itself, which the re-runs after it would read as load
// and excuse, for minutes of every landing.
//
// The race leg also gives its go the load factor that sizes the waits of the
// contrib suites (YARDR_TEST_LOAD, internal/testload), read when the leg starts
// and named in a line: the machine's load over its cores from 1 to 4. Nothing
// else gets it, the re-run alone included, so that a slow path of the product
// still shows there; a factor the caller had is no one's but the gate's. A
// landing's leg gets the factor and the -p of its load all the same.
//
// The R1 rows run the gate as the quiet run does: over alone on a loaded
// machine is refused the verdict (exit 3, a `test: R1:` line naming both times
// and the load, a `not judged` summary and no FAILED header), on a quiet one it
// fails, and a failed re-run beside a refusal still fails the run.
func TestYardTestBudgetRerunSharesTheRaceHold(t *testing.T) {
	t.Parallel()
	script := gateScript(t)
	_, staticCall := ciStaticcheck(t)
	const (
		underAlone = "test: R1: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 12.3 s alone: under budget, loaded run"
		quietSays  = "machine not loaded, or its load unknown"
	)
	// One template repository for every row: a landing with no comparable
	// base tests every package, and asks go for no list of them: only a
	// landing has a race leg. Each row copies it and runs.
	template, _ := gateRepo(t, map[string]string{".yardr/test": string(script), "go.mod": "module m.test/m\n"})
	for _, c := range []struct {
		name  string
		alone string // the re-run's Go duration: fast passes, over fails
		code  int
		// strict runs the gate as the quiet run does (YARDR_R1_STRICT), which
		// judges the package the leg ran over budget by a re-run; a row
		// without it is a landing, which re-runs nothing. res is the
		// summary's word: pass, fail or not judged.
		strict bool
		want   []string // the verdict lines
		res    string
		// The machine's one-minute load on 10 cores, "" for a quiet 1.5; the
		// YARDR_TEST_LOAD the caller started the script with, "" for none; and
		// the factor the race leg is given with the load its line names.
		avg, given, factor, says, par string
		// A second over-budget package the leg runs, and one whose re-run
		// fails, "" for none: a refusal beside a failure still fails.
		second, fail string
	}{
		{name: "under alone passes", alone: "12.3s", code: 0, strict: true, want: []string{underAlone}, res: "pass",
			factor: "1.0", says: quietSays},
		{name: "over alone on a quiet machine fails naming both", alone: "1m6.6s", code: 1, strict: true,
			want: []string{"test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, 66.6 s alone, over the 60 s budget (docs/testing.md R1)"},
			res:  "fail", factor: "1.0", says: quietSays},
		{name: "sub-second alone passes", alone: "750ms", code: 0, strict: true,
			want: []string{"test: R1: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 0.75 s alone: under budget, loaded run"},
			res:  "pass", factor: "1.0", says: quietSays},
		{name: "microsecond alone passes", alone: "750µs", code: 0, strict: true,
			want: []string{"test: R1: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 0.00075 s alone: under budget, loaded run"},
			res:  "pass", factor: "1.0", says: quietSays},
		{name: "over alone on a loaded machine is not judged", alone: "1m6.6s", code: 3, strict: true,
			want: []string{"test: R1: not judged: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 66.6 s alone: over budget, loaded machine (load 25.3 on 10 cores)"},
			res:  "not judged", avg: "25.3", factor: "2.5", says: "load 25.3 on 10 cores", par: "-p=3"},
		{name: "a failed re-run beside a refusal still fails", alone: "1m6.6s", code: 1, strict: true,
			want: []string{
				"test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, over the 60 s budget (docs/testing.md R1), and its re-run alone failed",
				"test: R1: not judged: yardr.dev/yardr/internal/pack took 61.3 s in the run, 66.6 s alone: over budget, loaded machine (load 72.4 on 10 cores)",
			},
			res: "fail", avg: "72.4", factor: "4.0", says: "load 72.4 on 10 cores", par: "-p=2",
			second: "yardr.dev/yardr/internal/pack", fail: "yardr.dev/yardr/internal/dispatch"},
		// The arithmetic at its edges (the cap, an unreadable load) is the
		// probe's, in TestYardTestBudgets; a row is a whole script run, and
		// the package has no time to spare (docs/testing.md R1), so these
		// two are the landing's wiring: its leg runs a package over budget
		// that a re-run here would fail or refuse (alone is over 60 s), and
		// the factor and the -p still reach the race leg, while a factor the
		// caller had does not reach anything.
		{name: "a loaded landing re-runs nothing and sizes the leg's waits and its -p by its load over its cores", alone: "1m6.6s", code: 0,
			res: "pass", avg: "25.3", factor: "2.5", says: "load 25.3 on 10 cores", par: "-p=3"},
		{name: "a quiet landing re-runs nothing and a factor the caller had is not passed on", alone: "1m6.6s", code: 0,
			res: "pass", given: "7", factor: "1.0", says: quietSays},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := copyFixture(t, template)
			// A go whose race leg runs one package over budget and whose
			// re-run of it reports FAKE_ALONE, writing down every call
			// with YARDR_RACE_HELD, but for the landing's socket step beside
			// the race leg, which holds no lock; a perl that logs every hold
			// and runs the rest, as racelocked calls it. FAKE_SECOND runs a
			// second package over budget beside the first, and FAKE_FAIL
			// fails that package's re-run.
			goFake := `#!/bin/sh
[ -z "$YARDR_TEST_RPC" ] || exit 0
echo "${GOOS:+$GOOS }$* held=${YARDR_RACE_HELD-unset} lock=${FAKE_LOCK_HELD-unset} load=${YARDR_TEST_LOAD-unset}" >>"$FAKE/calls"
` + hostScanPasses + `if [ "$1" = test ]; then
  case "$*" in
  *"-count=1"*)
    if [ -n "$FAKE_FAIL" ]; then
      case "$*" in
      *"$FAKE_FAIL"*) exit 1 ;;
      esac
    fi
    for last; do :; done
    printf 'ok  \t%s\t%s\n' "$last" "$FAKE_ALONE" ;;
  *) printf 'ok  \tyardr.dev/yardr/internal/dispatch\t1m1.2s\n'
     if [ -n "$FAKE_SECOND" ]; then printf 'ok  \t%s\t1m1.3s\n' "$FAKE_SECOND"; fi ;;
  esac
fi
`
			perlFake := `#!/bin/sh
echo "hold $3" >>"$FAKE/locks"
shift 3
FAKE_LOCK_HELD=1
export FAKE_LOCK_HELD
YARDR_RACE_HELD=1
YARDR_TEST_RACE_LEG=1
export YARDR_RACE_HELD YARDR_TEST_RACE_LEG
exec "$@"
`
			fake, tmp := fakeBins(t, map[string]string{"go": goFake, "perl": perlFake})
			home := t.TempDir()
			cmd := exec.Command("sh", ".yardr/test")
			cmd.Dir = dir
			// No YARDR_RACE_HELD: the race leg takes the lock itself, as
			// a top-level run does, and its worker keeps that hold through
			// the package re-measurement. The load is pinned, quiet unless
			// a case sets it, so the over-alone case fails however loaded
			// the test machine is.
			avg := c.avg
			if avg == "" {
				avg = "1.5"
			}
			cmd.Env = boxEnv(fake, tmp,
				"YARDR_LANDING=1", "YARDR_BASE=nowhere",
				"HOME="+home, "FAKE_ALONE="+c.alone,
				"YARDR_TEST_LOADAVG="+avg, "YARDR_TEST_CORES=10")
			if c.given != "" {
				cmd.Env = append(cmd.Env, "YARDR_TEST_LOAD="+c.given)
			}
			if c.strict {
				cmd.Env = append(cmd.Env, "YARDR_R1_STRICT=1")
			}
			if c.second != "" {
				cmd.Env = append(cmd.Env, "FAKE_SECOND="+c.second)
			}
			if c.fail != "" {
				cmd.Env = append(cmd.Env, "FAKE_FAIL="+c.fail)
			}
			out, code := runCmd(t, cmd)
			if code != c.code {
				t.Errorf("exit %d, want exit %d", code, c.code)
			}
			for _, want := range c.want {
				if !strings.Contains(out, want+"\n") {
					t.Errorf("the output has no verdict line %q", want)
				}
			}
			// A run refused the verdict names no failure: no FAILED
			// header stands beside its not-judged lines.
			if c.res == "not judged" && strings.Contains(out, "test: FAILED:") {
				t.Errorf("a run refused the verdict prints a FAILED header:\n%s", out)
			}
			if !strings.Contains(out, ": "+c.res+", ") {
				t.Errorf("the output has no %q summary line", c.res)
			}
			// A landing judges no package's time: no R1 line and no
			// over-budget failure, however far over budget its leg ran one.
			if !c.strict && (strings.Contains(out, "test: R1:") || strings.Contains(out, "over the 60 s budget")) {
				t.Errorf("a landing prints an R1 verdict:\n%s", out)
			}
			// The re-run is the leg's flags and -count=1 on the one
			// package, inside the hold the leg set: the -p of a loaded
			// machine's leg among them, as one word. A landing makes none.
			race := "test -race"
			if c.par != "" {
				race += " " + c.par
			}
			wantCalls := "vet ./... held=unset lock=unset load=unset\n" +
				"linux vet ./... held=unset lock=unset load=unset\n" +
				hostScanCall + " held=unset lock=unset load=unset\n" +
				staticCall + " held=unset lock=unset load=unset\n" +
				race + " ./... held=1 lock=1 load=" + c.factor
			if c.strict {
				wantCalls += "\n" + race + " -count=1 yardr.dev/yardr/internal/dispatch held=1 lock=1 load=unset"
				if c.second != "" {
					wantCalls += "\n" + race + " -count=1 " + c.second + " held=1 lock=1 load=unset"
				}
			}
			if got := fakeLog(fake, "calls"); got != wantCalls {
				t.Errorf("go was run as:\n%s\nwant:\n%s", got, wantCalls)
			}
			// The leg says the factor it was given, once, with the load it read.
			sizing := "test: YARDR_TEST_LOAD=" + c.factor + " for the race leg (" + c.says + ")\n"
			if n := strings.Count(out, sizing); n != 1 {
				t.Errorf("the output has the factor line %q %d times, want once", strings.TrimSpace(sizing), n)
			}
			// One line says the -p, with the load it came from, and only
			// where the load made one.
			var wantPar []string
			if c.par != "" {
				wantPar = []string{"test: go test " + c.par + " (load " + c.avg + " on 10 cores)"}
			}
			if got := regexp.MustCompile(`(?m)^test: go test -p=.*$`).FindAllString(out, -1); !slices.Equal(got, wantPar) {
				t.Errorf("the output's -p lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantPar, "\n"))
			}
			// One hold, for the race leg: the re-run waited on nothing.
			if got, want := fakeLog(fake, "locks"), "hold "+filepath.Join(home, ".yardr", "race.lock"); got != want {
				t.Errorf("the lock was held as:\n%s\nwant:\n%s", got, want)
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
			wantEmpty(t, tmp)
		})
	}
}

// raceTicketName matches a queue ticket: <class>-<seconds><nanoseconds>-<pid>,
// the class 0 for a landing and 1 for any other run.
var raceTicketName = regexp.MustCompile(`^[01]-\d+-\d+$`)

// raceWaitStarted matches the line a run prints when its first attempt at the
// race lock failed, before its first sleep: the one sign that it queued. The
// "waited N s" line is not, for it counts whole seconds on the clock and a
// run that never queued says it beside a loaded machine when its starts cross
// a second.
var raceWaitStarted = regexp.MustCompile(`(?m)^test: race lock wait started at \d+$`)

// comparedEnd closes a run's test line, whatever the run: the base it selected
// from and how many files had changed since, or that it had no comparable base,
// as a landing's whole suite has none. The rows whose fixture knows both say
// them exactly (TestYardTestPrintsItsTestLine and the plain runs of
// TestYardTestSelects); a caller that only needs the line found takes this.
const comparedEnd = ` \((?:base [0-9a-f]+, [0-9]+ files changed|no comparable base)\)`

// wantQueued fails the case unless the output of a run that queued on the race
// lock says so, as who did: the marker of its wait's start, one line of the
// seconds it waited, and a test line whose waited seconds are positive.
func wantQueued(t *testing.T, who, out string) {
	t.Helper()
	if !raceWaitStarted.MatchString(out) {
		t.Errorf("%s has no start marker for its race-lock wait:\n%s", who, out)
	}
	if waits := regexp.MustCompile(`(?m)^test: waited \d+ s for the race lock$`).FindAllString(out, -1); len(waits) != 1 {
		t.Errorf("%s has %d wait lines, want 1:\n%s", who, len(waits), out)
	}
	if !regexp.MustCompile(`(?m)^test: sh \.yardr/test @ [0-9a-f]+: pass, [0-9]+ packages ok, 0 failed, [0-9]+ s, waited [1-9][0-9]* s` + comparedEnd + `$`).MatchString(out) {
		t.Errorf("the summary of %s does not include the race-lock wait:\n%s", who, out)
	}
}

// raceLockDriver cuts racelocked out of .yardr/test into a driver script,
// failing when the script no longer holds that shape, and returns the
// driver with a home for it to lock under. Each test locks under its own
// home, never the yard's.
func raceLockDriver(t *testing.T) (driver, home string) {
	t.Helper()
	needTool(t, "perl")
	b := gateScript(t)
	_, fn, ok := strings.Cut(string(b), "racelocked() {")
	if ok {
		fn, _, ok = strings.Cut("racelocked() {"+fn, "\nagain() {")
	}
	if !ok || !strings.Contains(fn, "race.lock") || !strings.Contains(fn, "flock(") || !strings.Contains(fn, "race.queue") || !strings.Contains(fn, "YARDR_TEST_RACE_LEG") {
		t.Fatalf("cannot cut racelocked out of %s: move the probe with the script", yardTest)
	}
	home = t.TempDir()
	driver = filepath.Join(t.TempDir(), "driver.sh")
	// The worker re-enters this driver with YARDR_TEST_RACE_LEG set. Drop
	// its status path and run the command, as the real script's worker does.
	// A stand-in: the tests that run the driver run beside forking tests,
	// and Linux refuses to start a file a fork beside its writing still
	// holds open (ETXTBSY).
	scripttest.Write(t, driver, "#!/bin/sh\n"+fn+"\nif [ -n \"$YARDR_TEST_RACE_LEG\" ]; then shift; exec \"$@\"; fi\nracelocked \"$@\"\n")
	return driver, home
}

// raceTicket is one ticket queued for the race lock: its file's name and
// the bead its content names.
type raceTicket struct {
	name string
	bead string
}

// raceQueue lists the queue's tickets: the names in qdir matching
// raceTicketName, sorted, each with the bead its content names. A queue
// that is not there holds none, and a ticket gone between the listing and
// the read is already gone.
func raceQueue(t *testing.T, qdir string) []raceTicket {
	t.Helper()
	entries, err := os.ReadDir(qdir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var tickets []raceTicket
	for _, e := range entries {
		if !raceTicketName.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(qdir, e.Name()))
		if err != nil {
			continue
		}
		ticket := raceTicket{name: e.Name()}
		for _, line := range strings.Split(string(b), "\n") {
			if bead, ok := strings.CutPrefix(line, "bead="); ok {
				ticket.bead = bead
			}
		}
		tickets = append(tickets, ticket)
	}
	slices.SortFunc(tickets, func(a, b raceTicket) int { return strings.Compare(a.name, b.name) })
	return tickets
}

// raceStart starts a race-lock process in its own process group: path with
// args in dir, stdin from in (nil for none), output to a temp file, dying
// with ctx (nil for none). The group is killed at cleanup. It returns the
// started command and the output file.
func raceStart(t *testing.T, ctx context.Context, dir, path string, env []string, in *os.File, args ...string) (*exec.Cmd, *os.File) {
	t.Helper()
	out, err := os.CreateTemp("", "raceproc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(out.Name()) })
	var cmd *exec.Cmd
	if ctx == nil {
		cmd = exec.Command(path, args...)
	} else {
		cmd = exec.CommandContext(ctx, path, args...)
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return os.ErrProcessDone
			}
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
	}
	cmd.Dir = dir
	cmd.Env = env
	if in != nil {
		cmd.Stdin = in
	}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		out.Close()
		if in != nil {
			in.Close()
		}
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	return cmd, out
}

// The race lock serves waiters in arrival order, landings first, and says
// so: waiters queued behind a held lock in a known order take it in that
// order, a landing (YARDR_LANDING set and not empty) before the plain runs
// that queued earlier, and two of a class in the order they came, each
// printing its place and the holder. A waiter killed with KILL while
// queued leaves a ticket the next waiter skips and removes, and one killed
// with TERM removes its own ticket and exits 143. A waiter whose ps dies
// without an answer keeps the holder's ticket (yardr-5766). A ticket carries
// the waiter's bead and worktree. Its own home stands in for the yard's, so no
// real gate waits on it.
func TestYardTestRaceLockServesWaitersInOrder(t *testing.T) {
	// Its home, driver, queue and waiters are its own.
	t.Parallel()
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl in PATH")
	}
	driver, home := raceLockDriver(t)
	qdir := filepath.Join(home, ".yardr", "race.queue")
	wt, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	order := filepath.Join(t.TempDir(), "order")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	type raceRun struct {
		cmd *exec.Cmd
		out *os.File
		in  *os.File
	}
	startWith := func(bead string, env []string, args ...string) raceRun {
		t.Helper()
		in, release, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd, out := raceStart(t, ctx, wt, driver,
			append(append(scriptEnv(), "HOME="+home, "YARDR_BEAD="+bead), env...),
			in, append([]string{filepath.Join(home, "worker.status")}, args...)...)
		in.Close()
		return raceRun{cmd, out, release}
	}
	start := func(bead string, args ...string) raceRun { return startWith(bead, nil, args...) }
	finish := func(q raceRun) (int, []byte) {
		t.Helper()
		q.in.Close()
		err := q.cmd.Wait()
		q.out.Close()
		out, _ := os.ReadFile(q.out.Name())
		if ctx.Err() != nil {
			t.Fatalf("a run waits past 60 s:\n%s", out)
		}
		if err == nil {
			return 0, out
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), out
		}
		t.Fatalf("racelocked: %v\n%s", err, out)
		return 0, nil
	}
	tickets := func() []string {
		t.Helper()
		var names []string
		for _, ticket := range raceQueue(t, qdir) {
			names = append(names, ticket.name)
		}
		return names
	}
	// waitTicket waits for a ticket beyond those known. Starting each
	// waiter after the last one's ticket is visible queues them in a
	// known order, whatever the clock's grain.
	waitTicket := func(known []string) []string {
		t.Helper()
		seen := map[string]bool{}
		for _, n := range known {
			seen[n] = true
		}
		var fresh []string
		pollUntil(t, 30*time.Second, 50*time.Millisecond, func(_ time.Time) bool {
			got := tickets()
			for _, n := range got {
				if !seen[n] {
					fresh = got
					return true
				}
			}
			return false
		}, func(time.Duration) {
			t.Fatalf("no new ticket after %v", known)
		})
		return fresh
	}
	// waitPlace waits for a waiter to print its place, which it does once it
	// has looked at the queue. The place counts the tickets there are as it
	// looks, so a waiter is started only after the one before it has printed
	// its own, and the holder is released only after all have.
	waitPlace := func(q raceRun) {
		t.Helper()
		pollUntil(t, 30*time.Second, 20*time.Millisecond, func(_ time.Time) bool {
			b, _ := os.ReadFile(q.out.Name())
			return strings.Contains(string(b), " in line, ")
		}, func(time.Duration) {
			b, _ := os.ReadFile(q.out.Name())
			t.Fatalf("a waiter printed no place in 30 s:\n%s", b)
		})
	}
	killTicket := func(name string, sig syscall.Signal) {
		t.Helper()
		pid, err := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		if err != nil {
			t.Fatalf("ticket %q names no pid", name)
		}
		if err := syscall.Kill(pid, sig); err != nil {
			t.Fatalf("kill %d: %v", pid, err)
		}
	}
	newest := func(names []string) string { return names[len(names)-1] }
	// The holder takes the lock first and waits for the test to release it.
	holder := start("holder-bead", "sh", "-c", "read _ || true")
	known := waitTicket(nil)
	holderFile := filepath.Join(home, ".yardr", "race.holder")
	pollUntil(t, 30*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		b, err := os.ReadFile(holderFile)
		return err == nil && strings.Contains(string(b), "bead=holder-bead\n")
	}, func(time.Duration) {
		_, err := os.ReadFile(holderFile)
		t.Fatalf("the holder never acquired the lock and recorded itself: %v", err)
	})
	// A ps that dies without an answer says nothing of a pid. The TERM that
	// stops a waiter reaches the ps it has in flight beside it, and a waiter
	// that took that silence for the holder's death removed the holder's
	// ticket as it died (yardr-5766). Which of the two the waiter reads first
	// is the scheduler's, and shows only now and then on a loaded macOS
	// runner, so a stand-in stands for the TERM. It answers as the real ps
	// does, except that its first question about the holder ends in TERM, and
	// it logs each question about the holder: the second is asked once the
	// verdict on the first is in. A helper that reads /proc, as Linux has,
	// runs no ps.
	realPS, psErr := exec.LookPath("ps")
	if _, err := os.Stat("/proc/self/stat"); err != nil && psErr == nil {
		holderTicket := known[0]
		fake := t.TempDir()
		writeBins(t, fake, map[string]string{"ps": `#!/bin/sh
case " $* " in
*" $HOLDER_PID "*)
  echo "$$" >>"$FAKE/asked"
  mkdir "$FAKE/killed" 2>/dev/null && kill -TERM $$ ;;
esac
exec "$REAL_PS" "$@"
`})
		unanswered := startWith("ps-bead", []string{
			pathWith(fake), "FAKE=" + fake, "REAL_PS=" + realPS,
			"HOLDER_PID=" + holderTicket[strings.LastIndex(holderTicket, "-")+1:],
		}, "sh", "-c", "echo ps >>"+quote(order))
		known = waitTicket(known)
		psTicket := newest(known)
		pollUntil(t, 30*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
			b, _ := os.ReadFile(filepath.Join(fake, "asked"))
			return strings.Count(string(b), "\n") >= 2
		}, func(time.Duration) {
			b, _ := os.ReadFile(unanswered.out.Name())
			t.Fatalf("the waiter asked ps about the holder fewer than twice in 30 s:\n%s", b)
		})
		if !slices.Contains(tickets(), holderTicket) {
			b, _ := os.ReadFile(unanswered.out.Name())
			t.Fatalf("a ps that died unanswered made the waiter remove the live holder's ticket; queued: %v\n%s", tickets(), b)
		}
		killTicket(psTicket, syscall.SIGTERM)
		if code, out := finish(unanswered); code != 143 {
			t.Errorf("the waiter whose ps died exits %d, want 143:\n%s", code, out)
		}
	}
	// A waiter killed with KILL leaves its ticket behind; the queue
	// must skip it.
	dead := start("dead-bead", "sh", "-c", "echo dead >>"+quote(order))
	known = waitTicket(known)
	killTicket(newest(known), syscall.SIGKILL)
	if code, _ := finish(dead); code != 137 {
		t.Errorf("a waiter killed with KILL exits %d, want 137", code)
	}
	// ticketOf is the ticket a bead's waiter queued under, "" for none.
	ticketOf := func(bead string) string {
		t.Helper()
		for _, n := range tickets() {
			if b, _ := os.ReadFile(filepath.Join(qdir, n)); strings.Contains(string(b), "bead="+bead+"\n") {
				return n
			}
		}
		return ""
	}
	w2 := start("w2-bead", "sh", "-c", "echo w2 >>"+quote(order))
	known = waitTicket(known)
	waitPlace(w2)
	// A YARDR_LANDING that is set and empty is no landing, as the script reads it.
	w3 := startWith("w3-bead", []string{"YARDR_LANDING="}, "sh", "-c", "echo w3 >>"+quote(order))
	known = waitTicket(known)
	waitPlace(w3)
	// A ticket carries the waiter's bead and worktree.
	if n := ticketOf("w2-bead"); n == "" {
		t.Errorf("no ticket carries bead=w2-bead")
	} else if b, _ := os.ReadFile(filepath.Join(qdir, n)); !strings.Contains(string(b), "dir="+wt+"\n") {
		t.Errorf("the w2 ticket names no worktree %q:\n%s", wt, b)
	}
	// A waiter killed with TERM removes its own ticket and exits 143.
	term := start("term-bead", "sh", "-c", "echo term >>"+quote(order))
	known = waitTicket(known)
	termTicket := newest(known)
	killTicket(termTicket, syscall.SIGTERM)
	if code, _ := finish(term); code != 143 {
		t.Errorf("a waiter killed with TERM exits %d, want 143", code)
	}
	// Its handler removes the ticket before the process exits, so it is gone
	// the moment the waiter is, with no later pass to reap it (a TERM that
	// came as the ticket showed once left it, which
	// TestYardTestRaceLockTermAsTheTicketShowsLeavesNoTicket pins). The
	// directory is the oracle, not --race-queue, which skips dead tickets
	// without removing them.
	if slices.Contains(tickets(), termTicket) {
		t.Errorf("the TERM killed waiter's ticket is still queued")
	}
	// Two landings queue after both plain waiters. They take the lock before
	// them, in the order they came, and the holder, a plain run, is not
	// pre-empted: it still holds the lock until the test lets it go. Each
	// counts the holder in its place, as a plain waiter does, though its
	// ticket sorts behind theirs.
	l1 := startWith("l1-bead", []string{"YARDR_LANDING=1"}, "sh", "-c", "echo l1 >>"+quote(order))
	known = waitTicket(known)
	waitPlace(l1)
	l2 := startWith("l2-bead", []string{"YARDR_LANDING=1"}, "sh", "-c", "echo l2 >>"+quote(order))
	waitTicket(known)
	waitPlace(l2)
	// The class is the first part of the ticket's name.
	for bead, class := range map[string]string{"holder-bead": "1-", "w2-bead": "1-", "w3-bead": "1-", "l1-bead": "0-", "l2-bead": "0-"} {
		if n := ticketOf(bead); !strings.HasPrefix(n, class) {
			t.Errorf("the ticket of %s is %q, want one of class %s", bead, n, class)
		}
	}
	if code, out := finish(holder); code != 0 {
		t.Fatalf("the holder exits %d, want 0:\n%s", code, out)
	}
	type waiter struct {
		bead string
		run  raceRun
		want string
	}
	waiters := []waiter{
		{"w2-bead", w2, `(?m)^test: race lock: 2nd in line, held by holder-bead for \d+ s$`},
		{"w3-bead", w3, `(?m)^test: race lock: 3rd in line, held by holder-bead for \d+ s$`},
		{"l1-bead", l1, `(?m)^test: race lock: 2nd in line, held by holder-bead for \d+ s$`},
		{"l2-bead", l2, `(?m)^test: race lock: 3rd in line, held by holder-bead for \d+ s$`},
	}
	for _, w := range waiters {
		code, out := finish(w.run)
		if code != 0 {
			t.Fatalf("%s exits %d, want 0:\n%s", w.bead, code, out)
		}
		// Each printed its place and the holder while it waited.
		if ok, _ := regexp.MatchString(w.want, string(out)); !ok {
			t.Errorf("%s printed no %q:\n%s", w.bead, w.want, out)
		}
		if !strings.Contains(string(out), "test: waited ") {
			t.Errorf("%s printed no waited line:\n%s", w.bead, out)
		}
	}
	// The landings ran first, then the plain runs, each class in arrival
	// order, past the killed tickets.
	if body, _ := os.ReadFile(order); string(body) != "l1\nl2\nw2\nw3\n" {
		t.Errorf("the runs ordered %q, want %q", body, "l1\nl2\nw2\nw3\n")
	}
	// Nothing is left behind: no ticket, live or dead, and no holder.
	if got := tickets(); len(got) != 0 {
		t.Errorf("tickets left behind: %v", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".yardr", "race.holder")); !os.IsNotExist(err) {
		t.Errorf("the holder file is left behind")
	}
	// Pre-seeded dead tickets at the back of the queue are absent after the
	// next acquisition: the acquirer's fullclean reaps them. The first sorts
	// last by a future timestamp; the second is named as an older copy of the
	// script named its tickets, with no class, which sorts after every
	// classed one. So front does not reach either, and a live ticket
	// lingering here would convict the perl instead.
	if err := os.MkdirAll(qdir, 0o700); err != nil {
		t.Fatal(err)
	}
	deadPID := raceDeadPID(t)
	now := time.Now().Unix()
	seedNames := []string{
		fmt.Sprintf("1-%010d%09d-%d", now+3600, 999999999, deadPID),
		fmt.Sprintf("%010d%09d-%d", now+3600, 999999999, deadPID),
	}
	seed := fmt.Sprintf("pid=%d\nstart=0\nbead=dead-seed\ndir=%s\ncreated=%d\n", deadPID, wt, now)
	for _, name := range seedNames {
		if err := os.WriteFile(filepath.Join(qdir, name), []byte(seed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// No holder blocks it: the waiter takes the lock at once, so its
	// ticket may come and go before a poll sees it. Finish it and read
	// the queue it leaves.
	seedWaiter := start("seed-bead", "true")
	if code, out := finish(seedWaiter); code != 0 {
		t.Fatalf("the seed waiter exits %d, want 0:\n%s", code, out)
	}
	for _, name := range seedNames {
		if _, err := os.Stat(filepath.Join(qdir, name)); !os.IsNotExist(err) {
			t.Errorf("the pre-seeded dead ticket %s is still queued after the next acquisition: %v", name, err)
		}
	}
}

// A waiter that gets TERM while its ticket is being made leaves no queue file
// behind: before the rename it is a .tmp file, after it a ticket. A TERM in
// either gap can be handled between the filesystem operation and the next
// assignment, so the probes send the signal at each point instead of waiting
// for chance. Its own home stands in for the yard's, so no real gate waits on
// it.
func TestYardTestRaceLockTermDuringTicketCreationLeavesNoQueueFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		point string
	}{
		{"before rename", "      $mine = $name;\n"},
		{"after rename", "      return $name;\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Each probe locks under its own home: run beside each
			// other, one would read the other's ticket as left behind.
			driver, home := raceLockDriver(t)
			// The driver's text is the body beside its link.
			b, err := os.ReadFile(driver + ".sh")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(b), tc.point) != 1 {
				t.Fatalf("cannot find the %s point in %s: move the probe with the script", tc.name, yardTest)
			}
			probe := filepath.Join(t.TempDir(), "probe.sh")
			patched := strings.Replace(string(b), tc.point, "      kill(\"TERM\", $$);\n"+tc.point, 1)
			// A stand-in: the probe runs beside forking tests, and Linux
			// refuses to start a file a fork beside its writing still
			// holds open (ETXTBSY).
			scripttest.Write(t, probe, patched)
			cmd := exec.Command(probe, filepath.Join(home, "worker.status"), "true")
			cmd.Env = append(scriptEnv(), "HOME="+home)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 143 {
				t.Fatalf("a waiter that TERMs itself %s: %v, want exit 143:\n%s", tc.name, err, out)
			}
			entries, err := os.ReadDir(filepath.Join(home, ".yardr", "race.queue"))
			if err != nil {
				t.Fatalf("no queue: the TERM came before mkticket made one: %v", err)
			}
			for _, e := range entries {
				if raceTicketName.MatchString(e.Name()) || strings.HasPrefix(e.Name(), ".tmp-") {
					t.Errorf("queue file %s remains after the waiter was TERMed %s", e.Name(), tc.name)
				}
			}
		})
	}
}

// A TERM to the shell of a gate queued on the race lock stops it at once:
// the shell waits for the lock pipeline, where its trap runs, instead of
// running the pipeline in the foreground, where the trap waits for the leg
// to end (yardr-k9mv). The gate ends within 2 s of the signal, after it
// names the TERM and lists its process group on stderr, and its ticket is
// gone from the queue while the holder's stays. The signal goes
// to the shell's pid alone, as the one in the evidence did: to the whole
// group the lock helper would get one too and clean up whatever the shell
// does. Where the helper has no /proc, that group's TERM also kills the ps the
// helper has in flight, and the holder's ticket must survive its silence
// (yardr-5766): TestYardTestRaceLockServesWaitersInOrder pins that, with a ps
// that dies on cue. Its own home stands in for the yard's, so no real gate
// waits on it.
func TestYardTestRaceLockTermToQueuedGateStopsItAtOnce(t *testing.T) {
	t.Parallel()
	needTool(t, "perl")
	script := gateScript(t)
	driver, home := raceLockDriver(t)
	qdir := filepath.Join(home, ".yardr", "race.queue")
	// beads are the queued tickets by name, each with the bead its
	// content names.
	beads := func() map[string]string {
		t.Helper()
		got := map[string]string{}
		for _, ticket := range raceQueue(t, qdir) {
			got[ticket.name] = ticket.bead
		}
		return got
	}
	// The holder keeps the lock until the test ends.
	in, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release.Close() })
	holder, holderOut := raceStart(t, nil, t.TempDir(), driver,
		append(scriptEnv(), "HOME="+home, "YARDR_BEAD=holder-bead"),
		in, filepath.Join(home, "holder.status"), "sh", "-c", "read _ || true")
	in.Close()
	holderDone := make(chan error, 1)
	go func() { holderDone <- holder.Wait() }()
	pollUntil(t, 30*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		if len(beads()) == 1 {
			return true
		}
		select {
		case err := <-holderDone:
			out, _ := os.ReadFile(holderOut.Name())
			t.Fatalf("the holder exited %v before it queued:\n%s", err, out)
		default:
		}
		return false
	}, func(time.Duration) {
		out, _ := os.ReadFile(holderOut.Name())
		t.Fatalf("the holder queued nothing in 30 s:\n%s", out)
	})
	// go.mod changed: the whole suite, so the step queues on the race
	// lock (lockplain) without asking go for any list. The gate's own
	// process group, so the TERM below names its shell's pid alone.
	fake, tmp := fakeBins(t, map[string]string{"go": "#!/bin/sh\nexit 0\n"})
	dir, base := gateRepo(t, map[string]string{"go.mod": "module m.test/m\n"})
	writeFile(t, dir, "go.mod", "module m.test/m\n\n// touched\n")
	gate := gateCmd(t, "echo $$ > \"$FAKE/gate.pid\"\n"+string(script))
	gate.Dir = dir
	gate.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	gate.Env = boxEnv(fake, tmp, "YARDR_BASE="+base, "YARDR_BEAD=gate-bead", "HOME="+home)
	var stdout, stderr strings.Builder
	gate.Stdout, gate.Stderr = &stdout, &stderr
	if err := gate.Start(); err != nil {
		t.Fatal(err)
	}
	gatePG := gate.Process.Pid
	gateDone := make(chan error, 1)
	go func() { gateDone <- gate.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(-gatePG, syscall.SIGKILL) })
	// The gate's ticket beside the holder's: its shell is blocked in the
	// lock pipeline, which is the only way that ticket's process runs.
	pollUntil(t, 60*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		if len(beads()) == 2 {
			return true
		}
		select {
		case err := <-gateDone:
			t.Fatalf("the gate exited %v before it queued, output:\n%s%s", err, stdout.String(), stderr.String())
		default:
		}
		return false
	}, func(time.Duration) {
		t.Fatalf("the gate queued nothing in 60 s, output:\n%s%s", stdout.String(), stderr.String())
	})
	pidB, err := os.ReadFile(filepath.Join(fake, "gate.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidB)))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatalf("TERM the gate's shell: %v", err)
	}
	var runErr error
	select {
	case runErr = <-gateDone:
	case <-time.After(10 * time.Second):
		t.Fatalf("the gate is still queued 10 s after TERM, output:\n%s%s", stdout.String(), stderr.String())
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("the gate ended %s after TERM, want within 2 s", elapsed)
	}
	var ee *exec.ExitError
	if !errors.As(runErr, &ee) {
		t.Fatalf("the gate exited %v, want ended by TERM", runErr)
	}
	// onterm re-sends TERM to its group, itself included at the default
	// disposition, so the shell dies of the signal; a shell that reached
	// the exit it then calls reports 143. Either is the trap running.
	st, _ := ee.ProcessState.Sys().(syscall.WaitStatus)
	if ee.ExitCode() != 143 && !(st.Signaled() && st.Signal() == syscall.SIGTERM) {
		t.Errorf("the gate ended %v, want exit 143 or death by TERM", runErr)
	}
	if out := stdout.String() + stderr.String(); strings.Contains(out, ": pass,") {
		t.Errorf("a killed gate printed a pass test line")
	}
	// Before it passes the TERM on, the gate names itself and its group, and
	// lists the group with the shell in it, so that a TERM that ends a whole
	// CI step leaves the processes it could have come from in the log.
	report := fmt.Sprintf("test: TERM received by pid %d, process group %d, which it is passed on to:\n", pid, gatePG)
	if !strings.Contains(stderr.String(), report) {
		t.Errorf("a gate ended by TERM did not report it as %q; stderr:\n%s", report, stderr.String())
	}
	if listed := regexp.MustCompile(fmt.Sprintf(`(?m)^\s*%d\s+\d+\s+%d\s+\S`, pid, gatePG)); !listed.MatchString(stderr.String()) {
		t.Errorf("the TERM report does not list the gate's shell (pid %d) in its group %d; stderr:\n%s", pid, gatePG, stderr.String())
	}
	// The helper's cleanup runs beside the shell's death, so the ticket
	// follows the exit: the holder's is what stays.
	pollUntil(t, 10*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		got := beads()
		gateLeft := false
		for _, bead := range got {
			gateLeft = gateLeft || bead == "gate-bead"
		}
		if gateLeft {
			return false
		}
		if len(got) != 1 {
			t.Errorf("tickets left: %v, want the holder's alone", got)
			return true
		}
		for _, bead := range got {
			if bead != "holder-bead" {
				t.Errorf("the ticket left names %q, want the holder's", bead)
			}
		}
		return true
	}, func(time.Duration) {
		t.Fatalf("the gate's ticket is still queued 10 s after TERM: %v", beads())
	})
}

// raceOwnStart is this process's start time as the queue's perl reads it:
// the lstart ps reports, or the starttime in /proc/<pid>/stat.
func raceOwnStart(t *testing.T, pid int) string {
	t.Helper()
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			t.Fatalf("unexpected /proc stat %q", s)
		}
		if f := strings.Fields(s[i+1:]); len(f) >= 20 {
			return f[19]
		}
		t.Fatalf("unexpected /proc stat %q", s)
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	if start := strings.TrimSpace(string(out)); start != "" {
		return start
	}
	t.Fatalf("ps tells no start time for pid %d", pid)
	return ""
}

// raceDeadPID is a pid with no process behind it: a child already reaped.
func raceDeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// The --race-queue view prints the holder and waiters with their classes,
// beads and ages, in the order they take the lock (a landing first, even when
// it is the newest; a ticket from an older copy of the script, which has no
// class, among the plain runs by the time it came), skipping dead tickets
// without leaving a ticket or lock behind. Synthetic tickets stand in for
// queued runs: a helper process stands in for the holder, the test's own pid
// for live waiters, and a reaped child for a dead waiter. Its own home stands
// in for the yard's, so no real gate waits on it.
func TestYardTestRaceQueueView(t *testing.T) {
	// Its home, tickets and holder process are its own.
	t.Parallel()
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl in PATH")
	}
	driver, home := raceLockDriver(t)
	yard := filepath.Join(home, ".yardr")
	qdir := filepath.Join(yard, "race.queue")
	if err := os.MkdirAll(qdir, 0o700); err != nil {
		t.Fatal(err)
	}
	self := os.Getpid()
	now := time.Now().Unix()
	holderProc := exec.Command("sleep", "30")
	if err := holderProc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = holderProc.Process.Kill()
		_ = holderProc.Wait()
	})
	holderPID := holderProc.Process.Pid
	holderStart := raceOwnStart(t, holderPID)
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// class is the first part of a ticket's name: 0 for a landing, 1 for any
	// other run, none for a ticket an older copy of the script made.
	ticket := func(class string, when int64, pid int, start, bead, dir string) {
		t.Helper()
		name := strconv.FormatInt(when, 10) + "000000000-" + strconv.Itoa(pid)
		if class != "" {
			name = class + "-" + name
		}
		write(qdir, name,
			"pid="+strconv.Itoa(pid)+"\nstart="+start+"\nbead="+bead+"\ndir="+dir+"\ncreated="+strconv.FormatInt(when, 10)+"\n")
	}
	live := raceOwnStart(t, self)
	ticket("1", now-400, raceDeadPID(t), "bogus", "gone-bead", "/wt/gone")
	ticket("1", now-350, holderPID, holderStart, "holder-bead", "/wt/holder")
	ticket("1", now-300, self, live, "old-bead", "/wt/old")
	ticket("", now-200, self, live, "legacy-bead", "/wt/legacy")
	ticket("0", now-30, self, live, "new-bead", "/wt/new")
	// A ticket whose content says nothing is a waiter all the same: its pid is
	// in its name. Its age reads "1 m" from 60 s to 119 s, and the view
	// measures it after the setup above and the script's start, which take tens
	// of seconds on a busy Mac, so it is written 65 s back, near the start of
	// its minute: 55 s of slack, where 100 s left 20. It still sorts last of
	// the plain runs, after legacy's.
	write(qdir, "1-"+strconv.FormatInt(now-65, 10)+"000000000-"+strconv.Itoa(self), "")
	write(yard, "race.holder",
		"pid="+strconv.Itoa(holderPID)+"\nstart="+holderStart+"\nbead=holder-bead\ndir=/wt/holder\nsince="+strconv.FormatInt(now-360, 10)+"\n")
	view := func() string {
		t.Helper()
		cmd := exec.Command(driver, "--show-queue")
		cmd.Env = append(scriptEnv(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("--show-queue: %v\n%s", err, out)
		}
		return string(out)
	}
	// The lock held for real: holder and waiters, the dead skipped.
	lock, err := os.OpenFile(filepath.Join(yard, "race.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	out := view()
	want := []string{
		`^test: race lock: held by holder-bead for 6 m \(/wt/holder\)$`,
		// The age is measured at the view, after the ticket writes, the
		// flock and the script's start, which take seconds on a loaded
		// Mac: 30 s of slack, as the minute rows have.
		`^test: race lock: 1st in line \(landing\): new-bead waiting [3-5]\d s \(/wt/new\)$`,
		`^test: race lock: 2nd in line \(plain\): old-bead waiting 5 m \(/wt/old\)$`,
		`^test: race lock: 3rd in line \(plain\): legacy-bead waiting 3 m \(/wt/legacy\)$`,
		`^test: race lock: 4th in line \(plain\): pid ` + strconv.Itoa(self) + ` waiting 1 m \(\?\)$`,
	}
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != len(want) {
		t.Errorf("the view prints %d lines, want %d:\n%s", len(lines), len(want), out)
	} else {
		for i, w := range want {
			if ok, _ := regexp.MatchString(w, lines[i]); !ok {
				t.Errorf("line %d of the view is %q, want one matching %q", i+1, lines[i], w)
			}
		}
	}
	if strings.Contains(out, "gone-bead") {
		t.Errorf("the view lists the dead ticket:\n%s", out)
	}
	if strings.Contains(out, "holder-bead waiting") {
		t.Errorf("the view lists the holder as a waiter:\n%s", out)
	}
	// The lock free and no holder recorded: free, the waiters still listed.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if err := os.Remove(filepath.Join(yard, "race.holder")); err != nil {
		t.Fatal(err)
	}
	out = view()
	if !strings.Contains(out, "test: race lock: free\n") {
		t.Errorf("the free lock views as:\n%s", out)
	}
	for _, bead := range []string{"old-bead", "new-bead", "legacy-bead"} {
		if !strings.Contains(out, bead) {
			t.Errorf("the view lost %s:\n%s", bead, out)
		}
	}
	// Nothing anywhere: free alone, and the view took nothing.
	if err := os.Remove(filepath.Join(yard, "race.lock")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(qdir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.Remove(filepath.Join(qdir, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if out := view(); out != "test: race lock: free\n" {
		t.Errorf("the empty view prints %q", out)
	}
	if entries, _ := os.ReadDir(qdir); len(entries) != 0 {
		t.Errorf("the view left %d queue entries", len(entries))
	}
	if _, err := os.Stat(filepath.Join(yard, "race.holder")); !os.IsNotExist(err) {
		t.Errorf("the view left a holder file")
	}
	if _, err := os.Stat(filepath.Join(yard, "race.lock")); !os.IsNotExist(err) {
		t.Errorf("the view left a lock file")
	}
	// The script's own flag reaches the view without a base and prints
	// no test line, leaving the home it looked at untouched.
	empty := t.TempDir()
	cmd := exec.Command("sh", yardTest, "--race-queue")
	cmd.Env = append(scriptEnv(), "HOME="+empty)
	outb, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh .yardr/test --race-queue: %v\n%s", err, outb)
	}
	if string(outb) != "test: race lock: free\n" {
		t.Errorf("sh .yardr/test --race-queue prints %q", outb)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("--race-queue made %d entries in the home", len(entries))
	}
}

// holdScript is the gate's absolute path, for runs that start in a directory of
// their own: --hold records that directory as the worktree, and its worker
// re-enters the script by the path it was started with.
func holdScript(t *testing.T) string {
	t.Helper()
	script, err := filepath.Abs(yardTest)
	if err != nil {
		t.Fatal(err)
	}
	return script
}

// raceHeldBySelf makes this process the holder of the race lock under home, as
// a run that holds it shows: the flock on the lock file, the holder's record
// beside it and its ticket in the queue, both naming this process, which is
// live. It returns the queue's directory. The lock is let go when the test ends.
func raceHeldBySelf(t *testing.T, home string) (qdir string) {
	t.Helper()
	yard := filepath.Join(home, ".yardr")
	qdir = filepath.Join(yard, "race.queue")
	if err := os.MkdirAll(qdir, 0o700); err != nil {
		t.Fatal(err)
	}
	self := os.Getpid()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	who := "pid=" + strconv.Itoa(self) + "\nstart=" + raceOwnStart(t, self) + "\nbead=holder-bead\ndir=/wt/holder\n"
	for path, body := range map[string]string{
		filepath.Join(qdir, "1-"+now+"000000000-"+strconv.Itoa(self)): who + "created=" + now + "\n",
		filepath.Join(yard, "race.holder"):                            who + "since=" + now + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := os.OpenFile(filepath.Join(yard, "race.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return qdir
}

// gateTestLine matches the test line a run of the gate ends with: a run of a
// command, which ran no step, prints none, whatever happens to it.
var gateTestLine = regexp.MustCompile(`(?m)^test: sh \.yardr/test @ `)

// sh .yardr/test --hold runs a command under the machine race lock, as one of
// the gate's own steps takes it: the queue shows the hold as the holder, under
// a ticket of the caller's class (a landing's when YARDR_LANDING is set, which
// the entry leaves as it is) that names the bead and the worktree. The command
// has YARDR_RACE_HELD, so a gate it starts shares the hold, and not
// YARDR_TEST_RACE_LEG, which the worker drops before the exec: a script the
// command starts that runs this one, as root's tests do, would see it set and
// re-enter as a race leg with no step to run. The command keeps an open stdin,
// which a job the shell puts in the background starts without, and runs with
// stdin closed if its caller closed it. When it ends the queue is empty, the
// holder's record gone, the lock free and nothing left in the run's TMPDIR. Its
// own home stands in for the yard's, so no real gate waits on it.
func TestYardTestHoldRunsTheCommandUnderTheLock(t *testing.T) {
	// Its home, queue and processes are its own.
	t.Parallel()
	needTool(t, "perl")
	script := holdScript(t)
	for _, c := range []struct {
		name       string
		env        []string // the caller's, as the gate finds them
		class      string   // the first part of the ticket's name
		closeStdin bool
	}{
		{"a plain run", nil, "1", false},
		{"a landing", []string{"YARDR_LANDING=1"}, "0", false},
		{"stdin already closed", nil, "1", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home, tmp, seen := t.TempDir(), t.TempDir(), t.TempDir()
			wt, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// What the command sees, written from inside it: its variables, its
			// stdin, the queue as it stands and the --race-queue view of it.
			inside := `printf 'held=%s leg=%s\n' "${YARDR_RACE_HELD-unset}" "${YARDR_TEST_RACE_LEG-unset}" >"$SEEN/env"
cat >"$SEEN/stdin" 2>/dev/null || :
cp -R "$HOME/.yardr/race.queue" "$SEEN/queue"
sh "$GATE" --race-queue >"$SEEN/view"`
			args := []string{script, "--hold", "sh", "-c", inside}
			var cmd *exec.Cmd
			if c.closeStdin {
				cmd = exec.Command("sh", append([]string{"-c", `exec 0<&-; exec "$@"`, "closed-stdin"}, args...)...)
			} else {
				cmd = exec.Command("sh", args...)
			}
			cmd.Dir = wt
			cmd.Env = append(scriptEnv(), append([]string{"HOME=" + home, "TMPDIR=" + tmp, "YARDR_BEAD=hold-bead", "SEEN=" + seen, "GATE=" + script}, c.env...)...)
			cmd.Stdin = strings.NewReader("trial")
			out, code := runCmd(t, cmd)
			if code != 0 {
				t.Fatalf("exit %d, output:\n%s", code, out)
			}
			if gateTestLine.MatchString(out) {
				t.Errorf("a hold printed a test line, though it ran no step:\n%s", out)
			}
			read := func(name string) string {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(seen, name))
				if err != nil {
					t.Fatalf("the command left no %s: %v\noutput:\n%s", name, err, out)
				}
				return string(b)
			}
			if got := read("env"); got != "held=1 leg=unset\n" {
				t.Errorf("the command saw %q, want the hold's YARDR_RACE_HELD and no YARDR_TEST_RACE_LEG", got)
			}
			wantStdin := "trial"
			if c.closeStdin {
				wantStdin = ""
			}
			if got := read("stdin"); got != wantStdin {
				t.Errorf("the command read %q from its stdin, want %q", got, wantStdin)
			}
			// The hold is the holder, and the only one in line: a ticket of
			// the caller's class with the bead it was run for.
			tickets := raceQueue(t, filepath.Join(seen, "queue"))
			if len(tickets) != 1 || !strings.HasPrefix(tickets[0].name, c.class+"-") || tickets[0].bead != "hold-bead" {
				t.Errorf("the queue under the hold is %+v, want one ticket of class %s for hold-bead", tickets, c.class)
			}
			if want := regexp.MustCompile(`^test: race lock: held by hold-bead for \d+ [a-z]+ \(` + regexp.QuoteMeta(wt) + `\)\n$`); !want.MatchString(read("view")) {
				t.Errorf("--race-queue under the hold prints %q, want the hold as the holder, from %s", read("view"), wt)
			}
			yard := filepath.Join(home, ".yardr")
			if tickets := raceQueue(t, filepath.Join(yard, "race.queue")); len(tickets) != 0 {
				t.Errorf("the queue still holds %+v after the hold", tickets)
			}
			if _, err := os.Stat(filepath.Join(yard, "race.holder")); !os.IsNotExist(err) {
				t.Errorf("the holder's record is still there after the hold: %v", err)
			}
			lock, err := os.Open(filepath.Join(yard, "race.lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Errorf("the lock is still held after the hold: %v", err)
			}
			wantEmpty(t, tmp)
		})
	}
}

// --hold ends with the status of its command as a shell reports it: the
// command's own, 128+n for one ended by signal n, 127 for one that is not there.
// With no command it is exit 2 and the usage line, and nothing is made: no
// ticket, no file. None of them prints a test line, which would pass for the
// record of a run that ran no step; a command that cannot be started is the one
// a leftover exit trap would print it for. Its own home stands in for the
// yard's, so no real gate waits on it.
func TestYardTestHoldKeepsTheCommandsStatus(t *testing.T) {
	// Its home and processes are its own.
	t.Parallel()
	needTool(t, "perl")
	script := holdScript(t)
	const usage = "usage: sh .yardr/test --hold <cmd> [args...]\n"
	for _, c := range []struct {
		name string
		args []string
		code int
		out  string // all it prints, for a run that never reaches the lock
	}{
		{"a command that succeeds", []string{"true"}, 0, ""},
		{"a command that fails", []string{"sh", "-c", "exit 7"}, 7, ""},
		{"a command ended by TERM", []string{"sh", "-c", "kill -TERM $$"}, 143, ""},
		{"a command that is not there", []string{"no-such-command-yardr"}, 127, ""},
		{"no command", nil, 2, usage},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home, tmp := t.TempDir(), t.TempDir()
			cmd := exec.Command("sh", append([]string{script, "--hold"}, c.args...)...)
			cmd.Dir = t.TempDir()
			cmd.Env = append(scriptEnv(), "HOME="+home, "TMPDIR="+tmp, "YARDR_BEAD=hold-bead")
			out, code := runCmd(t, cmd)
			if code != c.code {
				t.Errorf("exit %d, want %d, output:\n%s", code, c.code, out)
			}
			if gateTestLine.MatchString(out) {
				t.Errorf("a hold printed a test line, though it ran no step:\n%s", out)
			}
			if c.out != "" && out != c.out {
				t.Errorf("output %q, want %q", out, c.out)
			}
			if tickets := raceQueue(t, filepath.Join(home, ".yardr", "race.queue")); len(tickets) != 0 {
				t.Errorf("the queue still holds %+v", tickets)
			}
			if c.args == nil {
				if entries, _ := os.ReadDir(home); len(entries) != 0 {
					t.Errorf("a hold with no command made %d entries in the home", len(entries))
				}
			}
			wantEmpty(t, tmp)
		})
	}
}

// A hold nested in another's (YARDR_RACE_HELD: its command has it, and so a
// gate or a hold that command starts) runs its command at once, as a nested leg
// does: it takes no ticket and does not wait on the run that holds the lock,
// which here is held for as long as the test runs, so a hold that queued would
// never return. It prints nothing, having waited on nothing.
func TestYardTestHoldInsideAHoldTakesNoTicket(t *testing.T) {
	// Its home, holder and process are its own.
	t.Parallel()
	needTool(t, "perl")
	script := holdScript(t)
	home, seen := t.TempDir(), t.TempDir()
	qdir := raceHeldBySelf(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(30*time.Second))
	defer cancel()
	cmd, outFile := raceStart(t, ctx, t.TempDir(), "sh",
		append(scriptEnv(), "HOME="+home, "TMPDIR="+t.TempDir(), "YARDR_BEAD=nested-bead", "YARDR_RACE_HELD=1", "SEEN="+seen),
		nil, script, "--hold", "sh", "-c", `echo ran >"$SEEN/ran"`)
	err := cmd.Wait()
	out, _ := os.ReadFile(outFile.Name())
	if ctx.Err() != nil {
		t.Fatalf("a hold inside a hold waits on the run that holds the lock:\n%s", out)
	}
	if err != nil {
		t.Fatalf("a hold inside a hold ends %v, output:\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(seen, "ran")); string(got) != "ran\n" {
		t.Errorf("the command of a hold inside a hold wrote %q, want it to have run:\n%s", got, out)
	}
	if len(out) != 0 {
		t.Errorf("a hold inside a hold printed:\n%s", out)
	}
	if tickets := raceQueue(t, qdir); len(tickets) != 1 || tickets[0].bead != "holder-bead" {
		t.Errorf("the queue is %+v, want the holder's ticket alone", tickets)
	}
}

// A TERM to the shell of a hold queued behind another run stops it at once, as
// it does a gate's (yardr-k9mv): the shell waits for the lock's helper in the
// background, where its trap runs, instead of running it in the foreground,
// where the trap would wait for the command to end. The hold's ticket is gone
// from the queue and the holder's stays, and the run prints no test line, which
// the gate's own exit trap would print for a run that ended this way. The signal
// goes to the shell's pid alone, as the evidence of yardr-k9mv had it. Where the
// shell dies of the signal its status file stays in TMPDIR, as the gate's files
// do, so that is not asked here. Its own home stands in for the yard's, so no
// real gate waits on it.
func TestYardTestHoldTermWhileQueuedStopsItAtOnce(t *testing.T) {
	// Its home, holder and process are its own.
	t.Parallel()
	needTool(t, "perl")
	script := holdScript(t)
	home := t.TempDir()
	qdir := raceHeldBySelf(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(90*time.Second))
	defer cancel()
	cmd, outFile := raceStart(t, ctx, t.TempDir(), "sh",
		append(scriptEnv(), "HOME="+home, "TMPDIR="+t.TempDir(), "YARDR_BEAD=hold-bead"),
		nil, script, "--hold", "true")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	output := func() string {
		b, _ := os.ReadFile(outFile.Name())
		return string(b)
	}
	// The hold's ticket beside the holder's: the shell is past its trap and
	// its helper has started.
	pollUntil(t, 30*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		select {
		case err := <-done:
			t.Fatalf("the hold ended %v before it queued, output:\n%s", err, output())
		default:
		}
		return len(raceQueue(t, qdir)) == 2
	}, func(scaled time.Duration) {
		t.Fatalf("the hold queued nothing in %s, output:\n%s", scaled, output())
	})
	if err := syscall.Kill(cmd.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatalf("TERM the hold's shell: %v", err)
	}
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(testload.Scale(10 * time.Second)):
		t.Fatalf("the hold is still queued 10 s after TERM, output:\n%s", output())
	}
	// onterm re-sends TERM to its group, itself included at the default
	// disposition, so the shell may die of the signal; one that reached the
	// exit it then calls reports 143. Either is the trap running.
	var ee *exec.ExitError
	if !errors.As(runErr, &ee) {
		t.Fatalf("the hold ended %v, want ended by TERM", runErr)
	}
	if st, _ := ee.ProcessState.Sys().(syscall.WaitStatus); ee.ExitCode() != 143 && !(st.Signaled() && st.Signal() == syscall.SIGTERM) {
		t.Errorf("the hold ended %v, want exit 143 or death by TERM", runErr)
	}
	if gateTestLine.MatchString(output()) {
		t.Errorf("a hold ended by TERM printed a test line:\n%s", output())
	}
	// The helper's cleanup runs beside the shell's death, so the ticket
	// follows the exit: the holder's is what stays.
	pollUntil(t, 10*time.Second, 10*time.Millisecond, func(_ time.Time) bool {
		return len(raceQueue(t, qdir)) == 1
	}, func(scaled time.Duration) {
		t.Fatalf("the hold's ticket is still queued %s after TERM: %+v", scaled, raceQueue(t, qdir))
	})
	if tickets := raceQueue(t, qdir); tickets[0].bead != "holder-bead" {
		t.Errorf("the ticket left names %q, want the holder's", tickets[0].bead)
	}
}

// yardTestProbe pulls the budget checks out of .yardr/test: the three
// allow-lists, the three functions that judge them, and what they call
// (took, runlogged, machineload and loadedmachine, and for the file size
// budget sizelines, generatedfiles and filesizeview, which it shares with the
// sizes run),
// sizewaits, which reads the same load for the race leg's wait factor, and
// gatepar and legflag, which turn it into the race leg's -p. The three other
// whole-tree checks come with them, the redaction marker scan, the host name
// scan and the shellcheck step. The probe runs them as the script has them, so a case
// over it fails when the gate would.
// It also returns the allow-listed directories, how many distinct sleep
// sites the table holds, and the filesizes rows. A script the cuts no longer
// follow fails the test, telling its editor to move the probe with it.
func yardTestProbe(t *testing.T) (probe string, overDirs []string, sleepSites int, sizeRows []filesizeRow) {
	t.Helper()
	b, err := os.ReadFile(yardTest)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	cut := func(start, end string) string {
		t.Helper()
		_, rest, ok := strings.Cut(s, start)
		if !ok {
			t.Fatalf("%s has no %q: move the probe with the script", yardTest, start)
		}
		mid, _, ok := strings.Cut(rest, end)
		if !ok {
			t.Fatalf("%s has no %q after %q: move the probe with the script", yardTest, end, start)
		}
		return start + mid + end
	}
	took := cut("\ntook() {", "}\n")
	runlogfn := cut("\nrunlogged() {", "}\n")
	over := cut("\nover60='\n", "\n'\n")
	machinefn := cut("\nmachineload() {\n", "\n}\n")
	loadfn := cut("\nloadedmachine() {\n", "\n}\n")
	sizefn := cut("\nsizewaits() {\n", "\n}\n")
	eitherfn := cut("\nloadedeither() {\n", "\n}\n")
	gatefn := cut("\ngatepar() {\n", "\n}\n")
	legfn := cut("\nlegflag() {\n", "\n}\n")
	pkgfn := cut("\npackagebudget() {\n", "\n}\n")
	long := cut("\nlongsleeps='\n", "\n'\n")
	sleepfn := cut("\nsleepbudget() {\n", "\n}\n")
	sizes := cut("\nfilesizes='\n", "\n'\n")
	filesizefn := cut("\nfilesizebudget() {\n", "\n}\n")
	sizelinefn := cut("\nsizelines() {\n", "\n}\n")
	genfn := cut("\ngeneratedfiles() {\n", "\n}\n")
	viewfn := cut("\nfilesizeview() {\n", "\n}\n")
	warnfn := cut("\nfilesizewarnings() {\n", "\n}\n")
	markfn := cut("\nnomarkers() {\n", "\n}\n")
	hostfn := cut("\nnohostnames() {\n", "\n}\n")
	shellfn := cut("\nshellchecked() {\n", "\n}\n")
	if !strings.Contains(pkgfn, "60 s budget") || !strings.Contains(sleepfn, "500 ms budget") || !strings.Contains(filesizefn, "1000 lines allow-listed") || !strings.Contains(sizelinefn, "wc -l") || !strings.Contains(genfn, "Code generated") || !strings.Contains(viewfn, "no row, fails over") || !strings.Contains(warnfn, "filesizeview warn") || !strings.Contains(markfn, "redaction marker scan") || !strings.Contains(hostfn, hostScanStep) || !strings.Contains(shellfn, "| xargs shellcheck") || !strings.Contains(machinefn, "load $avg on $cores cores") || !strings.Contains(loadfn, "machineload") || !strings.Contains(sizefn, "YARDR_TEST_LOAD=") || !strings.Contains(eitherfn, `echo "$1"`) || !strings.Contains(gatefn, "awk") || !strings.Contains(legfn, "gatepar") {
		t.Fatal("the probe missed the budget functions: move it with .yardr/test")
	}
	for _, line := range strings.Split(over, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "over60='" || line == "'" {
			continue
		}
		if len(f) < 3 {
			t.Fatalf("over60 row %q: want a directory, a bead and why", line)
		}
		overDirs = append(overDirs, f[0])
	}
	keys := map[[2]string]int{}
	for _, line := range strings.Split(long, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "longsleeps='" || line == "'" {
			continue
		}
		if len(f) < 3 {
			t.Fatalf("longsleeps row %q: want a file, milliseconds and why", line)
		}
		if _, err := strconv.Atoi(f[1]); err != nil {
			t.Fatalf("longsleeps row %q: the milliseconds are a number", line)
		}
		keys[[2]string{f[0], f[1]}]++
	}
	for _, line := range strings.Split(sizes, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "filesizes='" || line == "'" {
			continue
		}
		if len(f) < 3 {
			t.Fatalf("filesizes row %q: want a file, lines and why", line)
		}
		n, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatalf("filesizes row %q: the lines are a number", line)
		}
		sizeRows = append(sizeRows, filesizeRow{path: f[0], ceil: n})
	}
	if len(overDirs) == 0 || len(keys) == 0 || len(sizeRows) == 0 {
		t.Fatal("the probe found no allow-list rows: move it with .yardr/test")
	}
	sites := 0
	for _, n := range keys {
		sites += n
	}
	return took + runlogfn + over + machinefn + loadfn + sizefn + eitherfn + gatefn + legfn + pkgfn + long + sleepfn + sizes + sizelinefn + genfn + viewfn + warnfn + filesizefn + markfn + hostfn + shellfn + "\n\"$@\"\n", overDirs, sites, sizeRows
}

// The race lock is released when the race-leg command and its R1 checks end,
// even if a test leaves a background process holding stdout open. The worker
// logs each command to a regular file so an inherited pipe cannot keep tee
// and the lock holder alive after go test exits.
func TestYardTestRaceLegLockDiesWithOrphan(t *testing.T) {
	t.Parallel()
	testYardTestRaceLegLockDiesWithOrphan(t, false)
}

// The deadline case holds the fake test at a marker, then exercises the same
// timeout branch as the orphan test without waiting for the full three minutes.
func TestYardTestRaceLegLockDiesWithOrphanDeadline(t *testing.T) {
	t.Parallel()
	testYardTestRaceLegLockDiesWithOrphan(t, true)
}

func testYardTestRaceLegLockDiesWithOrphan(t *testing.T, forceDeadline bool) {
	t.Helper()
	needTool(t, "perl")
	script := gateScript(t)
	home := t.TempDir()
	fake, tmp := fakeBins(t, map[string]string{
		// The landing's socket step runs beside the race leg and holds no
		// lock: this go ignores it, so only the race leg leaves an orphan.
		"go": `#!/bin/sh
[ -z "$YARDR_TEST_RPC" ] || exit 0
` + hostScanPasses + `if [ "$1" = test ]; then
  if [ "$FORCE_ORPHAN_DEADLINE" = true ]; then
    : >"$FAKE/fixture-ready"
    # Each wait also ends when the test binary is gone: t.Cleanup never
    # runs for a killed binary, so without kill -0 the fixture would poll
    # for a file nobody will write, forever.
    while [ ! -f "$FAKE/allow-barrier" ]; do kill -0 "$YARDR_TEST_PID" 2>/dev/null || exit 0; sleep 0.1; done
    : >"$FAKE/barrier-reached"
    while [ ! -f "$FAKE/release" ]; do kill -0 "$YARDR_TEST_PID" 2>/dev/null || exit 0; sleep 0.1; done
  fi
  sleep 300 &
  echo $! >"$FAKE/sleeper"
  echo 'ok  yardr.dev/yardr/internal/dispatch 12.3s'
  : >"$FAKE/test-done"
fi
`,
	})
	// A landing with no comparable base tests every package: only a landing
	// has a race leg.
	dir, _ := gateRepo(t, map[string]string{".yardr/test": string(script), "go.mod": "module m.test/m\n"})
	// YARDR_TEST_PID is the test binary's own pid: the fake go's waits end
	// when it is gone, since a killed binary runs no cleanup.
	cmd, outFile := raceStart(t, nil, dir, "sh", boxEnv(fake, tmp,
		"YARDR_LANDING=1", "YARDR_BASE=nowhere", "HOME="+home,
		"FORCE_ORPHAN_DEADLINE="+strconv.FormatBool(forceDeadline),
		"YARDR_TEST_PID="+strconv.Itoa(os.Getpid())), nil, ".yardr/test")
	defer outFile.Close()
	proc := cmd.Process
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	pidPath := filepath.Join(fake, "sleeper")
	runFinished := false
	t.Cleanup(func() {
		if !runFinished {
			killProcessTree(proc.Pid)
		}
		if b, err := os.ReadFile(pidPath); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	waitDone := func() error {
		err := <-done
		runFinished = true
		return err
	}
	if forceDeadline {
		// The leg reaches its fake go test only after the gate's own steps,
		// and the fake answers each file within a poll of its own: both are
		// effects the test awaits, and a loaded machine delays them past any
		// number of seconds a test could pick (the root package's own gate
		// runs are part of that load). The fuse is against a hang, sized to
		// the load in pollUntil, and a green run spends none of it. On expiry
		// the leg's output shows where it stood, which tells a leg that
		// starved from a wait that gave up too soon.
		awaitFixture := func(file, what string) {
			t.Helper()
			pollUntil(t, 2*time.Minute, 10*time.Millisecond, func(_ time.Time) bool {
				_, err := os.Stat(filepath.Join(fake, file))
				return err == nil
			}, func(fuse time.Duration) {
				killProcessTree(proc.Pid)
				waitDone()
				outFile.Seek(0, 0)
				b, _ := io.ReadAll(outFile)
				t.Fatalf("%s in %s; output:\n%s", what, fuse, b)
			})
		}
		awaitFixture("fixture-ready", "the race leg never reached the fixture barrier")
		if err := os.WriteFile(filepath.Join(fake, "allow-barrier"), nil, 0o600); err != nil {
			killProcessTree(proc.Pid)
			waitDone()
			t.Fatal(err)
		}
		awaitFixture("barrier-reached", "the fixture never reached its blocking barrier")
	}
	// The bound is a fuse against a hang, not a performance assertion: the
	// loop already polls the effect (docs/testing.md R2).
	deadline := 3 * time.Minute
	if forceDeadline {
		// The barrier dance above already pinned the run blocked at the
		// barrier; the deadline only sits it there before the kill below
		// pins the timeout branch, so half a second stages the same state
		// two seconds did. It stays a scaled fuse, not a timer: on a
		// loaded machine it grows with the load.
		deadline = 500 * time.Millisecond
	}
	reached := false
	pollUntil(t, deadline, 10*time.Millisecond, func(_ time.Time) bool {
		_, err := os.Stat(filepath.Join(fake, "test-done"))
		reached = err == nil
		return reached
	}, func(time.Duration) {
		killProcessTree(proc.Pid)
		err := waitDone()
		if forceDeadline {
			if err == nil {
				t.Fatal("the forced deadline run exited without being killed")
			}
			if _, err := os.Stat(filepath.Join(fake, "test-done")); err == nil {
				t.Fatal("test-done appeared after the forced deadline")
			}
			return
		}
		t.Fatalf("the race leg never reached go test: %v", err)
	})
	if forceDeadline {
		// The poll returns when test-done appears or when the forced
		// deadline expires after the checks above: appearing first fails,
		// expiring passes.
		if reached {
			killProcessTree(proc.Pid)
			waitDone()
			t.Fatalf("test-done appeared before the forced deadline")
		}
		return
	}
	sleeper, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("the fake test did not leave a sleeper pid: %v", err)
	}
	sleeperPID, err := strconv.Atoi(strings.TrimSpace(string(sleeper)))
	if err != nil {
		t.Fatalf("the fake test left invalid sleeper pid %q: %v", sleeper, err)
	}
	if err := syscall.Kill(sleeperPID, 0); err != nil {
		t.Fatalf("the fake test's stdout-holding sleeper (pid %d) is already gone: %v", sleeperPID, err)
	}
	lock, err := os.OpenFile(filepath.Join(home, ".yardr", "race.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	// A fuse, not a measurement: after go test exits the worker still has
	// to finish and release the lock, and a loaded machine can hold it
	// past seconds (docs/testing.md R2).
	pollUntil(t, time.Minute, 10*time.Millisecond, func(deadline time.Time) bool {
		return time.Now().Before(deadline) && syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	}, func(time.Duration) {
		if b, readErr := os.ReadFile(pidPath); readErr == nil {
			if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(b))); parseErr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		select {
		case <-done:
			runFinished = true
		case <-time.After(time.Minute):
			killProcessTree(proc.Pid)
		}
		outFile.Seek(0, 0)
		b, _ := io.ReadAll(outFile)
		t.Fatalf("the race lock stayed held after go test exited; output:\n%s", b)
	})
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		runFinished = true
		if err != nil {
			outFile.Seek(0, 0)
			b, _ := io.ReadAll(outFile)
			t.Fatalf("run failed: %v\n%s", err, b)
		}
	case <-time.After(time.Minute):
		killProcessTree(proc.Pid)
		t.Fatal("race-leg worker did not finish after releasing the lock")
	}
}

// killProcessTree SIGKILLs root and every process descended from it. The
// gate's perl starts its worker in a new process group (setpgid), so
// killing root's group alone leaves the worker, a fake go waiting on its
// barrier, and the sleeper behind. ps names every pid with its parent and
// group; the groups named are the tree's own, so killing them reaches
// nothing else. A process born between the listing and the kill is the
// only miss, and a barrier sleep born then exits on its own within a
// tenth of a second.
func killProcessTree(root int) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,pgid=").Output()
	if err != nil {
		_ = syscall.Kill(-root, syscall.SIGKILL)
		_ = syscall.Kill(root, syscall.SIGKILL)
		return
	}
	children := map[int][]int{}
	pgidOf := map[int]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		pgid, err3 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		children[ppid] = append(children[ppid], pid)
		pgidOf[pid] = pgid
	}
	seen := map[int]bool{root: true}
	stack := []int{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range children[n] {
			if !seen[c] {
				seen[c] = true
				stack = append(stack, c)
			}
		}
	}
	groups := map[int]bool{}
	for pid := range seen {
		if g, ok := pgidOf[pid]; ok && g > 0 {
			groups[g] = true
		}
	}
	for g := range groups {
		_ = syscall.Kill(-g, syscall.SIGKILL)
	}
	for pid := range seen {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// sleepSite is one sleep line for a fixture, built from parts so this file
// holds no over-budget sleep of its own for the gate to judge.
func sleepSite(dur string) string {
	return "time.Sleep" + "(" + dur + ")"
}

// runProbe runs the budget probe in dir with the run's environment filtered
// before the case's variables are added; it returns the exit code and output.
func runProbe(t *testing.T, probePath, dir string, inheritedEnv, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{probePath}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(scriptEnvFrom(inheritedEnv), env...)
	return runCmd(t, cmd)
}

// r1go is a go for the package budget's re-run: it reports the alone
// seconds FAKE_OVER names over budget, every other package fast, and
// fails every re-run when FAKE_FAIL is set. FAKE_TRACK writes down when
// each re-run starts and ends, in the order they happened, and the most
// that were running at once (maxOverlap) is what proves the overlap, since
// a wall clock fails on a loaded machine. FAKE_SLEEP sleeps that long in
// every re-run, long enough for re-runs started together to overlap.
// FAKE_CACHED prints no seconds, as a cached re-run would. It writes
// down every call with YARDR_RACE_HELD.
func r1go(t *testing.T) (fake string, env []string) {
	t.Helper()
	fake = t.TempDir()
	goFake := `#!/bin/sh
echo "$* held=${YARDR_RACE_HELD-unset}" >>"$FAKE/calls"
# The journal keeps no count and takes no lock. A line appended with >> is one
# write at the end of the file, made by the shell itself, so the lines are in the
# order the events happened and no re-run reads or rewrites what another wrote. A
# count the re-runs kept together behind a mkdir lock lost updates where mkdir is
# uutils', Ubuntu 26.04's default: of racing calls to it, several can succeed
# (yardr-fv8y).
[ -z "$FAKE_TRACK" ] || echo "start $$" >>"$FAKE/journal"
[ -n "$FAKE_SLEEP" ] && sleep "$FAKE_SLEEP"
[ -z "$FAKE_TRACK" ] || echo "end $$" >>"$FAKE/journal"
for last in "$@"; do pkg=$last; done
if [ -n "$FAKE_FAIL" ]; then
  echo "--- FAIL: TestX (0.00s)"
  echo "FAIL"
  printf 'FAIL\t%s\t0.123s\n' "$pkg"
  exit 1
fi
if [ -n "$FAKE_CACHED" ]; then
  printf 'ok  \t%s\t(cached)\n' "$pkg"
  exit 0
fi
case " $FAKE_OVER " in
 *" $pkg "*) secs=1m6.6s ;;
 *) secs=12.3s ;;
esac
printf 'ok  \t%s\t%s\n' "$pkg" "$secs"
`
	writeBins(t, fake, map[string]string{"go": goFake})
	return fake, []string{pathWith(fake), "FAKE=" + fake, "YARDR_RACE_HELD=1"}
}

// The budgets .yardr/test enforces (docs/testing.md R1 and R2), through the
// script's own functions: an over-budget package or sleep fails unless the
// allow-list names it, and the allow-list names nothing the tree no longer
// holds. The cases run the probe above, so they fail when the gate would:
// macOS awk takes no newline in -v, and an allow-list passed that way fails
// every run on this machine (yardr-v7v8).
func TestYardTestBudgets(t *testing.T) {
	t.Parallel()
	probe, overDirs, sleepSites, sizeRows := yardTestProbe(t)
	probeDir := t.TempDir()
	writeFile(t, probeDir, "probe.sh", probe)
	probePath := filepath.Join(probeDir, "probe.sh")
	// The cases run in parallel, each in its own directory with its own
	// fake go: the probe, the table rows and the counts are read-only once
	// built. Each takes its own t, as TestYardTestSelects' rows do. The
	// timed one-at-a-time case below stays sequential, so its re-runs run
	// under the pool's contention alone; its only wall time is a floor the
	// load cannot break, and the fake's record proves they never overlap.
	runEnv := func(t *testing.T, dir string, env []string, args ...string) (string, int) {
		t.Helper()
		return runProbe(t, probePath, dir, os.Environ(), env, args...)
	}
	run := func(t *testing.T, dir string, args ...string) (string, int) {
		t.Helper()
		return runEnv(t, dir, nil, args...)
	}
	// probeWith is the probe with more shell after it, which ends by running
	// the arguments: the script's budget functions, and a function of the
	// case's own in place of one of what they call.
	probeWith := func(t *testing.T, more string) string {
		t.Helper()
		head, ok := strings.CutSuffix(probe, "\n\"$@\"\n")
		if !ok {
			t.Fatal("the probe no longer ends by running its arguments: move this case with it")
		}
		dir := t.TempDir()
		writeFile(t, dir, "probe.sh", head+more)
		return filepath.Join(dir, "probe.sh")
	}
	wantNot := func(t *testing.T, out string, texts ...string) {
		t.Helper()
		for _, text := range texts {
			if strings.Contains(out, text) {
				t.Errorf("output %q, want it to lack %q", out, text)
			}
		}
	}

	// The sleep budget, over a directory of Go files.
	for _, c := range []struct {
		name   string
		files  map[string]string
		code   int
		has    []string
		hasNot []string
	}{
		// A sleep in a line comment is not code, and a sleep outside a test
		// file is not judged.
		{"a compliant tree passes the sleep budget", map[string]string{
			"ok_test.go": "package p\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestOk(t *testing.T) {\n\t" +
				sleepSite("500 * time.Millisecond") + "\n\t" + sleepSite("10 * time.Millisecond") + "\n\tdelay := 300 * time.Millisecond\n\t" + sleepSite("delay") + "\n}\n",
			"comment_test.go": "package p\n\n// " + sleepSite("30 * time.Second") + " in a comment is not a sleep.\n",
			"other.go":        "package p\n\nimport \"time\"\n\nfunc wait() { " + sleepSite("30 * time.Second") + " }\n",
		}, 0, nil, []string{"over the 500 ms budget"}},
		{"an over-budget site fails the sleep budget", map[string]string{
			"bad_test.go": "package p\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestBad(t *testing.T) {\n\t" +
				sleepSite("2 * time.Second") + "\n\t" + sleepSite("600 * time.Millisecond") + "\n\t" + sleepSite("time.Second") + "\n\t" + sleepSite("500.4 * time.Millisecond") + "\n}\n",
		}, 1, []string{
			"bad_test.go:9 sleeps 2 * time.Second, over the 500 ms budget (docs/testing.md R2)",
			"bad_test.go:10 sleeps 600 * time.Millisecond, over the 500 ms budget (docs/testing.md R2)",
			"bad_test.go:11 sleeps time.Second, over the 500 ms budget (docs/testing.md R2)",
			"bad_test.go:12 sleeps 500.4 * time.Millisecond, over the 500 ms budget (docs/testing.md R2)",
		}, nil},
		{"a duplicate allowed duration does not cover another site", map[string]string{
			"yardtest_test.go": "package p\n\nimport \"time\"\n\nfunc f() {\n\t" + sleepSite("3 * time.Second") + "\n\t" + sleepSite("3 * time.Second") + "\n}\n",
		}, 1, []string{"yardtest_test.go:7 sleeps 3 * time.Second, over the 500 ms budget"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFiles(t, dir, c.files)
			out, code := run(t, dir, "sleepbudget")
			wantRun(t, out, code, c.code, c.has...)
			wantNot(t, out, c.hasNot...)
		})
	}

	t.Run("the tree's allow-listed sleeps are counted", func(t *testing.T) {
		t.Parallel()
		// On the checkout itself: green, with every row's site still in
		// the tree. A row whose site is gone, or a site no row names,
		// fails here as it fails the gate.
		out, code := run(t, ".", "sleepbudget")
		wantRun(t, out, code, 0, "test: "+strconv.Itoa(sleepSites)+" sleeps over 500 ms allow-listed")
	})

	// warnLine is what the file size budget says of any file with fewer than
	// 50 lines of room under its ceiling, whether the ceiling is a table row or
	// the 1000-line limit. Warnings returns those lines from a gate output.
	warnLine := func(file string, lines, ceiling int) string {
		return fmt.Sprintf("test: warning: %s has %d lines, %d under its %d-line ceiling: split it along a concept before it grows past %d", file, lines, ceiling-lines, ceiling, ceiling)
	}
	warnings := func(out string) []string {
		var got []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "test: warning: ") {
				got = append(got, line)
			}
		}
		return got
	}

	t.Run("a compliant tree passes the file size budget", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeSizeTree(t, dir, sizeRows)
		// Exactly 1000 lines is no row's business, and a test file or a
		// file under .git is not judged. Every listed file stands at its
		// ceiling in this tree, and exact.go stands at the unlisted limit.
		// A generated file has no ceiling at any size: gen.go stands over 1000
		// lines with no row and passes, gen_near.go within 50 of them earns no
		// warning, and neither is counted among the allow-listed files.
		writeFiles(t, dir, map[string]string{
			"exact.go":     strings.Repeat("x\n", 1000),
			"gen.go":       generatedGo(1500),
			"gen_near.go":  generatedGo(960),
			"big_test.go":  strings.Repeat("x\n", 2000),
			".git/huge.go": strings.Repeat("x\n", 2000),
		})
		out, code := run(t, dir, "filesizebudget")
		wantRun(t, out, code, 0, "test: "+strconv.Itoa(len(sizeRows))+" files over 1000 lines allow-listed")
		want := make([]string, 0, len(sizeRows)+1)
		for _, row := range sizeRows {
			want = append(want, warnLine(row.path, row.ceil, row.ceil))
		}
		want = append(want, warnLine("exact.go", 1000, 1000))
		slices.Sort(want)
		if got := warnings(out); !slices.Equal(got, want) {
			t.Errorf("warnings %q, want %q", got, want)
		}
	})

	// The file size budget over the tree at its ceilings with the first
	// listed file, or a file no row lists, changed one way: judged as the
	// gate judges it, and as a landing does, which keeps the base's row where
	// the branch lowers or deletes it.
	grow := func(t *testing.T, dir string, row filesizeRow) {
		writeFile(t, dir, row.path, strings.Repeat("x\n", row.ceil+1))
	}
	shrink := func(t *testing.T, dir string, row filesizeRow) {
		writeFile(t, dir, row.path, strings.Repeat("x\n", row.ceil-1))
	}
	shrinkDigits := func(t *testing.T, dir string, row filesizeRow) {
		// A 3-digit file under a 4-digit ceiling: the digit mismatch is
		// what a string comparison misjudges as over.
		if row.ceil < 1000 {
			t.Fatalf("ceiling %d of %s is no longer 4 digits: move this case with the table", row.ceil, row.path)
		}
		writeFile(t, dir, row.path, strings.Repeat("x\n", 929))
	}
	remove := func(t *testing.T, dir string, row filesizeRow) {
		if err := os.Remove(filepath.Join(dir, row.path)); err != nil {
			t.Fatal(err)
		}
	}
	unlisted := func(t *testing.T, dir string, _ filesizeRow) {
		writeFile(t, dir, "new.go", strings.Repeat("x\n", 1001))
	}
	// A file over 1000 lines that only looks generated is judged as any other:
	// the exemption is the marker as the first line, not a hole. head is the
	// lines the marker's lookalike takes; the padding brings the file to 1001.
	lookalike := func(head string) func(*testing.T, string, filesizeRow) {
		return func(t *testing.T, dir string, _ filesizeRow) {
			writeFile(t, dir, "new.go", head+strings.Repeat("x\n", 1001-strings.Count(head, "\n")))
		}
	}
	overCeiling := func(tail string) func(filesizeRow) string {
		return func(row filesizeRow) string {
			return fmt.Sprintf("test: %s has %d lines, over its %d-line ceiling: %s", row.path, row.ceil+1, row.ceil, tail)
		}
	}
	// A line a plain run warns with and a landing notes, by its lead: "test: warning: "
	// or "test: ".
	underCeiling := func(lead, tail string) func(filesizeRow) string {
		return func(row filesizeRow) string {
			return fmt.Sprintf("%s%s has %d lines, under its %d-line ceiling: %s", lead, row.path, row.ceil-1, row.ceil, tail)
		}
	}
	underDigits := func(lead, tail string) func(filesizeRow) string {
		return func(row filesizeRow) string {
			return fmt.Sprintf("%s%s has 929 lines, under its %d-line ceiling: %s", lead, row.path, row.ceil, tail)
		}
	}
	gone := func(lead, tail string) func(filesizeRow) string {
		return func(row filesizeRow) string {
			return lead + "filesizes row " + row.path + " names a file that is gone: " + tail
		}
	}
	overOnly := func(tail string) func(filesizeRow) string {
		return func(filesizeRow) string {
			return "test: new.go has 1001 lines, over 1000 with no filesizes row: " + tail
		}
	}
	// A file with no row 40 lines short of 1000, alone and beside a listed file
	// grown past its ceiling: the warning is the same whether the step passes
	// or fails, and at landing as in a plain run.
	near := func(t *testing.T, dir string, _ filesizeRow) {
		writeFile(t, dir, "near.go", strings.Repeat("x\n", 960))
	}
	growAndNear := func(t *testing.T, dir string, row filesizeRow) {
		grow(t, dir, row)
		near(t, dir, row)
	}
	nearWarning := func(filesizeRow) string { return warnLine("near.go", 960, 1000) }
	for _, c := range []struct {
		name    string
		edit    func(t *testing.T, dir string, row filesizeRow)
		landing bool
		code    int
		want    func(row filesizeRow) string
	}{
		{"a grown listed file fails the file size budget", grow, false, 1,
			overCeiling("split it along a concept, one concept per file (a second same-stem file such as routing2.go is not a split); the ceiling only falls")},
		{"an unlisted file over 1000 fails the file size budget", unlisted, false, 1,
			overOnly("split it along a concept, one concept per file (a second same-stem file such as routing2.go is not a split)")},
		{"a file with the generated marker below its first line fails the file size budget", lookalike("// header\n" + generatedMarker + "\n"), false, 1,
			overOnly("split it along a concept, one concept per file (a second same-stem file such as routing2.go is not a split)")},
		{"a file whose first line is the generated marker without its period fails the file size budget", lookalike(strings.TrimSuffix(generatedMarker, ".") + "\n"), false, 1,
			overOnly("split it along a concept, one concept per file (a second same-stem file such as routing2.go is not a split)")},
		{"a ceiling left above a shrunk file only warns in the file size budget", shrink, false, 0,
			underCeiling("test: warning: ", "the landing lowers the row")},
		{"a ceiling left above a file shrunk below 1000 lines only warns in the file size budget", shrinkDigits, false, 0,
			underDigits("test: warning: ", "the landing lowers the row")},
		{"a row whose file is gone only warns in the file size budget", remove, false, 0,
			gone("test: warning: ", "the landing deletes the row")},
		{"a shrunk file passes the file size budget at landing", shrink, true, 0,
			underCeiling("test: ", "landing keeps the higher base row (the branch lowers it)")},
		{"a file shrunk below 1000 lines passes the file size budget at landing", shrinkDigits, true, 0,
			underDigits("test: ", "landing keeps the higher base row (the branch lowers it)")},
		{"a row whose file is gone passes the file size budget at landing", remove, true, 0,
			gone("test: ", "landing keeps the base row (the branch deletes it)")},
		{"a grown listed file fails the file size budget at landing", grow, true, 1,
			overCeiling("split it along a concept")},
		{"an unlisted file over 1000 fails the file size budget at landing", unlisted, true, 1,
			overOnly("split it along a concept")},
		{"an unlisted file within 50 lines of 1000 warns and passes the file size budget", near, false, 0, nearWarning},
		{"an unlisted file within 50 lines of 1000 warns while the file size budget fails", growAndNear, false, 1, nearWarning},
		{"an unlisted file within 50 lines of 1000 warns at landing", near, true, 0, nearWarning},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeSizeTree(t, dir, sizeRows)
			row := sizeRows[0]
			c.edit(t, dir, row)
			var env []string
			if c.landing {
				env = []string{"YARDR_LANDING=1"}
			}
			out, code := runEnv(t, dir, env, "filesizebudget")
			wantRun(t, out, code, c.code, c.want(row))
		})
	}

	// The edges of the warning in one tree: 950 lines is not within 50 of 1000
	// and 951 is, 1000 is the last that passes, and 1001 fails with the verdict
	// alone, which names it with both numbers already. The warnings come in
	// path order and before the verdict, including the listed files at ceiling.
	t.Run("the warning covers the files from 951 to 1000 lines, ahead of the verdict", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeSizeTree(t, dir, sizeRows)
		writeFiles(t, dir, map[string]string{
			"d1001.go": strings.Repeat("x\n", 1001),
			"c1000.go": strings.Repeat("x\n", 1000),
			"b951.go":  strings.Repeat("x\n", 951),
			"a950.go":  strings.Repeat("x\n", 950),
		})
		out, code := run(t, dir, "filesizebudget")
		over := "test: d1001.go has 1001 lines, over 1000 with no filesizes row: split it along a concept"
		wantRun(t, out, code, 1, over)
		want := make([]string, 0, len(sizeRows)+2)
		for _, row := range sizeRows {
			want = append(want, warnLine(row.path, row.ceil, row.ceil))
		}
		want = append(want, warnLine("b951.go", 951, 1000), warnLine("c1000.go", 1000, 1000))
		slices.Sort(want)
		if got := warnings(out); !slices.Equal(got, want) {
			t.Errorf("warnings %q, want %q", got, want)
		}
		if strings.Index(out, want[1]) > strings.Index(out, over) {
			t.Errorf("the warnings follow the verdict:\n%s", out)
		}
	})

	t.Run("the tree's listed files are within their ceilings", func(t *testing.T) {
		t.Parallel()
		// On the checkout itself: green. A grown file or an unlisted file
		// over 1000 fails here as it fails the gate; a ceiling above its file,
		// or a row whose file is gone, only warns, the landing settling it, so
		// a change that shrinks or deletes a listed file leaves this green with
		// the table alone. The count is of the rows whose file is there.
		held := 0
		for _, row := range sizeRows {
			if _, err := os.Stat(row.path); err == nil {
				held++
			}
		}
		out, code := run(t, ".", "filesizebudget")
		wantRun(t, out, code, 0, "test: "+strconv.Itoa(held)+" files over 1000 lines allow-listed")
	})

	t.Run("a generated file stands outside the table, whatever a row says of it", func(t *testing.T) {
		t.Parallel()
		// A row for a generated file is dead, and the next case holds the tree's
		// table to none. The budget leaves the file out of the table anyway:
		// over the row's ceiling it fails nothing, warns of nothing and is no
		// gone file, and the row is no allow-listed file the tree holds.
		dir := t.TempDir()
		writeSizeTree(t, dir, sizeRows)
		row := sizeRows[0]
		writeFile(t, dir, row.path, generatedGo(row.ceil+500))
		out, code := run(t, dir, "filesizebudget")
		wantRun(t, out, code, 0, "test: "+strconv.Itoa(len(sizeRows)-1)+" files over 1000 lines allow-listed")
		wantNot(t, out, row.path)
	})

	t.Run("the tree's generated socket client is exempt, and no row names a generated file", func(t *testing.T) {
		t.Parallel()
		// On the checkout itself: the marker its generator prints is the one the
		// gate reads, so a change to either fails here, and not at the next API
		// method that takes the client over 1000 lines. The rows hold no
		// generated file, as none holds a test file: the gate leaves such a
		// file out of the table, and a ceiling only falls, so the landing's
		// rewrite would fail its row at the next regeneration.
		out, code := run(t, ".", "generatedfiles")
		if code != 0 {
			t.Fatalf("generatedfiles exit %d, output:\n%s", code, out)
		}
		generated := splitLines(out)
		if !slices.Contains(generated, "internal/rpc/client_gen.go") {
			t.Errorf("generatedfiles names %q, want internal/rpc/client_gen.go among them: the gate and the generator's marker disagree", generated)
		}
		for _, row := range sizeRows {
			if slices.Contains(generated, row.path) {
				t.Errorf("filesizes row %s: generated files carry no row", row.path)
			}
		}
	})

	// The redaction marker scan, over a repository with files committed and
	// files left untracked. The marker is built from parts, as the step builds
	// it: the literal must not sit in this file, which the step judges too.
	marker := "[" + "REDACTED]"
	for _, c := range []struct {
		name      string
		tracked   map[string]string
		untracked map[string]string
		code      int
		has       []string
		hasNot    []string
	}{
		{"a tracked file carrying the redaction marker fails the marker check",
			map[string]string{"note.md": "sent as a token\nline two carries " + marker + " here\n"}, nil, 1,
			[]string{"test: note.md:2:line two carries " + marker + " here", "test: a tracked file carries the redaction marker"}, nil},
		{"the product's lowercase markers pass the marker check",
			map[string]string{"login.go": "package p\n\n// [redacted] and [credential redacted] stay.\n"}, nil, 0,
			nil, []string{"carries the redaction marker"}},
		{"an untracked file carrying the marker passes the marker check",
			nil, map[string]string{"draft.md": "line one carries " + marker + " but is untracked\n"}, 0,
			nil, []string{"carries the redaction marker"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFiles(t, dir, c.tracked)
			commitBase(t, dir)
			writeFiles(t, dir, c.untracked)
			out, code := run(t, dir, "nomarkers")
			wantRun(t, out, code, c.code, c.has...)
			wantNot(t, out, c.hasNot...)
		})
	}

	t.Run("a failed marker scan fails the check", func(t *testing.T) {
		t.Parallel()
		// A real failure of git grep, not a stand-in for one: git dies on a
		// GIT_DIR that is no repository, as it does where the run is no
		// checkout. That needs no repository and no executable written
		// first, whose first run is slow on a loaded machine. The status is
		// git's, so the test names no number.
		dir := t.TempDir()
		out, code := runEnv(t, dir, []string{"GIT_DIR=" + filepath.Join(dir, "no-repository")}, "nomarkers")
		if want := "test: redaction marker scan failed (git grep exited " + strconv.Itoa(code) + ")"; code == 0 || code == 1 || !strings.Contains(out, want) {
			t.Errorf("exit %d, output %q, want git's failure status (not 0 or 1) and %q", code, out, want)
		}
	})

	// The host name scan, over a stand-in for go that answers its one call. What
	// is pinned here is the step: the call it makes (the root package's one test,
	// anchored, asked of go directly: the probe has no again to run it through),
	// that it is timed, and what a failure prints, the test's lines under the
	// run's prefix and a line that says what the step is. What the test finds in
	// the tree is the root package's own, and a gate run of the checkout holds the
	// step to it.
	for _, c := range []struct {
		name   string
		answer string // what go does after it writes its call down
		code   int
		has    []string
		hasNot []string
	}{
		{"a scan that passes is timed and prints none of the test", "echo 'ok  \tm.test/m\t0.2s'\n", 0,
			[]string{"test: host name scan took "}, []string{"ok  ", "names a machine's own host name"}},
		{"a scan that finds a host name fails the step with the test's lines and what the step is",
			"echo '--- FAIL: TestNoFileNamesAMachineHost (0.16s)'\n" +
				"echo \"    main_test.go:705: NOTES.md:3 names a machine's own host name: write a placeholder in its place\"\nexit 1\n", 1,
			[]string{
				"test: host name scan took ", "test: --- FAIL: TestNoFileNamesAMachineHost (0.16s)",
				"test:     main_test.go:705: NOTES.md:3 names a machine's own host name",
				"test: a tracked file names a machine's own host name, or the scan could not run",
			}, nil},
		{"a go that cannot be run fails the step as well", "exit 127\n", 1,
			[]string{"test: host name scan took ", "or the scan could not run"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fake, _ := fakeBins(t, map[string]string{"go": "#!/bin/sh\necho \"$*\" >>\"$FAKE/calls\"\n" + c.answer})
			out, code := runEnv(t, t.TempDir(), []string{pathWith(fake), "FAKE=" + fake}, "nohostnames")
			wantRun(t, out, code, c.code, c.has...)
			wantNot(t, out, c.hasNot...)
			if got := fakeLog(fake, "calls"); got != hostScanCall {
				t.Errorf("go was run as %q, want %q", got, hostScanCall)
			}
		})
	}

	// The shellcheck step, over a directory of scripts, with the real
	// shellcheck: what it is to catch is the tool's own findings, which a
	// stand-in would only repeat from the case. A script is judged by its
	// shebang wherever it sits under contrib or conformance, so one in a
	// directory made after the step was written is covered; one with another
	// shebang, or none, is not, and shellcheck would fail on either if it
	// were given it (SC1071, SC2148). install.sh is judged as the POSIX sh
	// its shebang says: the step names no dialect of its own. The tool is
	// needed here and nowhere else in this file, so a machine without it
	// skips the cases; its gate run fails with the install line instead.
	const cleanSh = "#!/bin/sh\necho ok\n"
	for _, c := range []struct {
		name   string
		files  map[string]string
		code   int
		has    []string
		hasNot []string
	}{
		{"a clean tree passes the shellcheck step", map[string]string{
			".yardr/test": cleanSh, "install.sh": cleanSh, "contrib/a/run": "#!/usr/bin/env bash\necho ok\n",
		}, 0, []string{"test: shellcheck took "}, []string{"SC", "reported findings"}},
		{"a finding in a script under a new contrib directory fails the shellcheck step", map[string]string{
			".yardr/test": cleanSh, "install.sh": cleanSh, "contrib/new/deep/tool": "#!/usr/bin/env bash\nunused=1\n",
		}, 1, []string{
			"contrib/new/deep/tool line 2", "SC2034",
			"test: shellcheck took ", "test: shellcheck reported findings, which CI's scan job fails on as well",
		}, nil},
		{"a finding in a script under conformance fails the shellcheck step", map[string]string{
			".yardr/test": cleanSh, "install.sh": cleanSh, "conformance/suite/probe.sh": "#!/usr/bin/env bash\nunused=1\n",
		}, 1, []string{
			"conformance/suite/probe.sh line 2", "SC2034",
			"test: shellcheck took ", "test: shellcheck reported findings, which CI's scan job fails on as well",
		}, nil},
		{"a finding in the gate script or the installer fails the shellcheck step", map[string]string{
			".yardr/test": "#!/bin/sh\nunused=1\n", "install.sh": "#!/bin/sh\n[[ -n \"$1\" ]] && echo ok\n",
		}, 1, []string{".yardr/test line 2", "SC2034", "install.sh line 2", "SC3010", "test: shellcheck reported findings"}, nil},
		{"a script with another shebang, and a file with none, are not judged by the shellcheck step", map[string]string{
			".yardr/test": cleanSh, "install.sh": cleanSh,
			"contrib/a/tool.py": "#!/usr/bin/env python3\nprint('ok')\n", "contrib/a/notes": "unused=1\n",
		}, 0, []string{"test: shellcheck took "}, []string{"SC1071", "SC2148", "reported findings"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			needTool(t, "shellcheck")
			dir := t.TempDir()
			writeFiles(t, dir, c.files)
			out, code := run(t, dir, "shellchecked")
			wantRun(t, out, code, c.code, c.has...)
			wantNot(t, out, c.hasNot...)
		})
	}

	// A machine without the tool fails the step and says how to get it:
	// skipping would let a finding through to CI, which is what the step
	// is for. The PATH holds date alone, which the step times itself with: a
	// PATH of the system's directories has the tool where the system's
	// package puts it (the ubuntu image has it in /usr/bin).
	t.Run("a missing shellcheck fails the shellcheck step and says how to install it", func(t *testing.T) {
		t.Parallel()
		bin := t.TempDir()
		if err := os.Symlink(needTool(t, "date"), filepath.Join(bin, "date")); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{".yardr/test": cleanSh, "install.sh": cleanSh})
		out, code := runEnv(t, dir, []string{"PATH=" + bin}, "shellchecked")
		wantRun(t, out, code, 1, "test: shellcheck is not installed, and CI runs it: brew install shellcheck, sudo apt-get install -y shellcheck, or see ")
		wantNot(t, out, "took", "reported findings")
	})

	// The step runs CI's command, so that what CI's scan job fails on after
	// a landing the gate fails on before it. The command is read from the
	// workflow and the script has to hold it as it is: a file set changed in
	// one and not the other fails here, and the gate does not fall behind
	// CI without anyone seeing it.
	t.Run("the shellcheck step runs the command of CI's scan job", func(t *testing.T) {
		t.Parallel()
		workflow, err := os.ReadFile(".github/workflows/ci.yml")
		if err != nil {
			t.Fatal(err)
		}
		var ci []string
		for _, line := range strings.Split(string(workflow), "\n") {
			if strings.Contains(line, "| xargs shellcheck") {
				ci = append(ci, strings.TrimSpace(line))
			}
		}
		if len(ci) != 1 {
			t.Fatalf("ci.yml has %d lines that pipe into shellcheck, want the one command the gate follows: %q", len(ci), ci)
		}
		if !strings.Contains(string(gateScript(t)), ci[0]) {
			t.Errorf("%s does not run CI's command in its shellchecked step: move them together\nCI's command: %s", yardTest, ci[0])
		}
	})

	// The staticcheck step runs CI's command too, at the version CI pins: what
	// the scan job fails on after a landing the gate fails on before it. The
	// step is read from the workflow as YAML (ciStaticcheck), and the script
	// has to hold exactly that command in its staticchecked function and call
	// the function in the plain run and in a landing, so a version moved in one
	// file and not the other, a flag added to one, or a run that judges the
	// tree without it fails here, and the gate does not fall behind CI without
	// anyone seeing it.
	t.Run("the staticcheck step runs the command of CI's scan job, in a plain run and in a landing", func(t *testing.T) {
		t.Parallel()
		command, _ := ciStaticcheck(t)
		if !regexp.MustCompile(`@v\d+\.\d+\.\d+ \./\.\.\.$`).MatchString(command) {
			t.Errorf("CI's staticcheck command %q names no exact version over every package: @latest would run code no review saw", command)
		}
		script := string(gateScript(t))
		fn := func(name string) string {
			t.Helper()
			_, rest, ok := strings.Cut(script, "\n"+name+"() {\n")
			if ok {
				rest, _, ok = strings.Cut(rest, "\n}\n")
			}
			if !ok {
				t.Fatalf("%s has no %s function: move this case with it", yardTest, name)
			}
			return rest
		}
		if got, want := strings.TrimSpace(fn("staticchecked")), "again "+command; got != want {
			t.Errorf("%s runs %q in its staticchecked step: move it with CI's command %q", yardTest, got, command)
		}
		for _, run := range []string{"built", "whole"} {
			if !strings.Contains(fn(run)+"\n", "\n  staticchecked\n") {
				t.Errorf("the %s function of %s does not call staticchecked: a run that judges the tree skips it", run, yardTest)
			}
		}
	})

	// The macOS runner's image ships no shellcheck, as the ubuntu one does,
	// and the gate fails where the tool is missing instead of skipping (the
	// shellchecked step above), so a macOS job that runs the gate installs
	// the tool first. The landing's own run is on a machine that has it, so
	// a job without the step shows red only in CI, after the landing. The
	// workflow is read as YAML, not as lines, so that a comment naming the
	// install cannot stand for the step.
	t.Run("a macOS job of ci-macos.yml installs shellcheck before it runs the gate", func(t *testing.T) {
		t.Parallel()
		gated := 0
		for name, job := range ciMacosYML(t).Jobs {
			if !strings.HasPrefix(job.RunsOn, "macos-") {
				continue
			}
			installed := false
			for _, step := range job.Steps {
				installed = installed || strings.Contains(step.Run, "brew install shellcheck")
				if !strings.Contains(step.Run, "sh "+yardTest) {
					continue
				}
				gated++
				if !installed {
					t.Errorf("ci-macos.yml job %s runs the gate on a macOS runner with no step before it that runs `brew install shellcheck`: the image ships none, and the gate fails where it is missing", name)
				}
			}
		}
		if gated == 0 {
			t.Error("ci-macos.yml has no macOS job that runs the gate: the leg this test holds to installing shellcheck is gone, or this reads none of its jobs")
		}
	})

	// A pull request meets both Mac jobs before review. Main has met the
	// yard's Mac at landing and keeps the Linux backstop; no Mac job there can
	// turn it red for want of a hosted runner. The trigger carries the rule,
	// so a job needs no event condition of its own.
	t.Run("ci-macos.yml runs all its macOS jobs on pull requests only", func(t *testing.T) {
		t.Parallel()
		ci := ciMacosYML(t)
		if _, ok := ci.On["pull_request"]; !ok || len(ci.On) != 1 {
			t.Errorf("ci-macos.yml triggers are %v, want only pull_request: no macOS job should run on a push to main", ci.On)
		}
		gated, others := 0, 0
		for name, job := range ci.Jobs {
			if !strings.HasPrefix(job.RunsOn, "macos-") {
				continue
			}
			if job.If != "" {
				t.Errorf("ci-macos.yml job %s has condition %q, want none: the workflow trigger applies to both jobs", name, job.If)
			}
			if job.runsGate() {
				gated++
				continue
			}
			others++
		}
		if gated == 0 || others == 0 {
			t.Errorf("ci-macos.yml has %d macOS jobs that run the gate and %d that do not: the legs this test holds are gone, or this reads none of its jobs", gated, others)
		}
	})

	// GitHub's hosted macOS runners are sometimes short, and a job no runner
	// takes within 15 minutes is cancelled, which fails the workflow it is a job
	// of with no test failed. ci.yml is the Linux run, the backstop for main, and
	// the yard reads its failure as the tests' own, so the Mac legs are a workflow
	// of their own, ci-macos.yml, which that failure falls on instead. A job of
	// ci.yml on a macOS runner brings the red back, and the legs keep the names
	// that a status check goes by.
	t.Run("ci.yml has no job on a macOS runner, ci-macos.yml has the legs by their names", func(t *testing.T) {
		t.Parallel()
		for name, job := range ciYML(t).Jobs {
			if strings.HasPrefix(job.RunsOn, "macos-") {
				t.Errorf("ci.yml job %s runs on a macOS runner: a Mac GitHub cannot supply would fail the run on main, so the macOS legs are ci-macos.yml's", name)
			}
		}
		var legs []string
		for name, job := range ciMacosYML(t).Jobs {
			if strings.HasPrefix(job.RunsOn, "macos-") {
				legs = append(legs, name)
			}
		}
		slices.Sort(legs)
		if want := []string{"test-macos", "test-macos-plain"}; !slices.Equal(legs, want) {
			t.Errorf("ci-macos.yml has the macOS jobs %q, want %q: a status check is named by its job", legs, want)
		}
	})

	// A job that runs past its timeout-minutes is cancelled, and a cancelled job
	// keeps no log, so the gate's own step ends itself first, saying what it was
	// doing (YARDR_TEST_DEADLINE, the header of .yardr/test). The deadline
	// leaves the job the minute the run is given to end by itself, the seconds
	// to stop it, and the job's own steps after it. ci.yml and release.yml have
	// the same job, and keep to the same number.
	t.Run("the gate's step in ci.yml and release.yml ends itself before its job's limit", func(t *testing.T) {
		t.Parallel()
		set := regexp.MustCompile(`\bYARDR_TEST_DEADLINE=([0-9]+)\b`)
		var deadlines []int
		for _, file := range []string{"ci.yml", "release.yml"} {
			job := workflowYML(t, file).Jobs["test"]
			steps := 0
			for _, step := range job.Steps {
				if !strings.Contains(step.Run, "sh "+yardTest) {
					continue
				}
				steps++
				m := set.FindStringSubmatch(step.Run)
				if m == nil {
					t.Errorf("%s: the test job's step %q sets no YARDR_TEST_DEADLINE: a run past the job's limit leaves no log", file, step.Run)
					continue
				}
				seconds, _ := strconv.Atoi(m[1])
				deadlines = append(deadlines, seconds)
				if limit := job.TimeoutMinutes * 60; seconds+120 > limit {
					t.Errorf("%s: the gate's deadline of %d s leaves under two minutes before the job's %d s: the run is given a minute to end after it", file, seconds, limit)
				}
			}
			if steps != 1 {
				t.Errorf("%s: the test job has %d steps that run the gate, want one", file, steps)
			}
		}
		if len(deadlines) == 2 && deadlines[0] != deadlines[1] {
			t.Errorf("ci.yml's deadline is %d s and release.yml's %d s: the two jobs are kept in step", deadlines[0], deadlines[1])
		}
	})

	// A push to main has a concurrency group of its own, its commit. In a group
	// shared by the ref the next push waited for the run before it, GitHub kept
	// only the newest of the runs that waited and cancelled the rest before a
	// job began, and the badge showed each as failing with no test failed. A
	// pull request keeps its ref, so that a newer push still cancels the run it
	// supersedes. GitHub evaluates the expression and this test does not: it
	// holds the text the workflow's comment explains, so that a change to the
	// expression has to be made here too, and read. The macOS workflow runs on
	// pull requests only, with a group per ref under a prefix of its own, so
	// that the two workflows share none.
	t.Run("ci.yml groups pushes by commit and pull requests by ref, ci-macos.yml by ref only", func(t *testing.T) {
		t.Parallel()
		const group = "${{ github.event_name == 'push' && github.sha || github.ref }}"
		for _, c := range []struct {
			file   string
			ci     ciWorkflow
			want   string
			cancel any
		}{
			{"ci.yml", ciYML(t), "ci-" + group, "${{ github.event_name == 'pull_request' }}"},
			{"ci-macos.yml", ciMacosYML(t), "ci-macos-${{ github.ref }}", true},
		} {
			if got := c.ci.Concurrency.Group; got != c.want {
				t.Errorf("%s concurrency group is %q, want %q: ci.yml names each push by commit and both workflows name a pull request by ref", c.file, got, c.want)
			}
			if got := c.ci.Concurrency.CancelInProgress; got != c.cancel {
				t.Errorf("%s cancel-in-progress is %v, want %v: a newer push cancels a pull request's run, while main's Linux backstop keeps running", c.file, got, c.cancel)
			}
		}
	})

	t.Run("the package budget judges race legs by re-measuring alone", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, dir, "red.txt",
			"ok  \tyardr.dev/yardr/internal/cli\t1m58.3s\n"+
				"ok  \tyardr.dev/yardr\t1m5.5s\n"+
				"ok  \tyardr.dev/yardr/contrib/assembly\t1m40.9s\n"+
				"ok  \tyardr.dev/yardr/contrib/deploy\t1m9.7s\n"+
				"ok  \tyardr.dev/yardr/internal/hooks\t1m5.5s\n"+
				"ok  \tyardr.dev/yardr/internal/server\t1m58.3s\n"+
				"ok  \tyardr.dev/yardr/internal/dispatch\t1m1.2s\n"+
				"ok  \tyardr.dev/yardr/internal/pack\t1m1.5s\n"+
				"ok  \tyardr.dev/yardr/internal/store\t1m0.1s\n"+
				"ok  \tyardr.dev/yardr/internal/web\t1m40.0s\n"+
				"ok  \tyardr.dev/yardr/contrib/isolated-yard\t2m30.0s\n"+
				"ok  \tyardr.dev/yardr/internal/rpc\t60s\n"+
				"ok  \tyardr.dev/yardr/internal/bdp\t(cached)\n"+
				"?   \tyardr.dev/yardr/internal/harnesses\t[no test files]\n"+
				"FAIL\tyardr.dev/yardr/internal/broken\n"+
				"--- FAIL: TestBroken (0.01s)\n"+
				"ok  \texample.com/other\t99.9s\n")
		// Isolated-yard and cli are allow-listed, exactly 60 s
		// complies, and cached, failed and foreign lines are not
		// judged: only root, hooks, server, dispatch, pack,
		// store, web, deploy and assembly are re-run, one at a
		// time, with the leg's flags and -count=1, inside its
		// hold. The module path is the root, whose
		// allow-list row yardr-5372 deleted with its fix, as
		// yardr-yx53 deleted deploy's; yardr-3426 deleted
		// assembly's and yardr-wdjh cli's, and yardr-c6c0 added
		// both back; yardr-4n6h brought assembly under, whose
		// row yardr-czyq deleted, and cli's waits on yardr-2xke;
		// yardr-ab6t deleted cli's first and yardr-bkzy added it
		// back with yardr-wdjh, and yardr-bkzy added assembly's
		// and deploy's with yardr-3426 and yardr-yx53; yardr-3cc4
		// deleted store's and yardr-3gdg web's. The load is
		// pinned quiet, so hooks' over-alone verdict fails
		// however loaded the test machine is.
		fake, env := r1go(t)
		out, code := runEnv(t, dir, append(env,
			"FAKE_OVER=yardr.dev/yardr/internal/hooks",
			"YARDR_TEST_LOADAVG=1.5", "YARDR_TEST_CORES=10"),
			"packagebudget", "red.txt", "go", "test", "-race", "./...")
		if code != 1 {
			t.Fatalf("exit %d, output %q, want exit 1", code, out)
		}
		// Hooks is over alone too: the run fails, naming both times.
		// Root, server, dispatch, pack, store, web, deploy and
		// assembly are under alone: each passes with the R1 line.
		// Isolated-yard and cli carry a row each, so over budget
		// they are not re-run and name no verdict; the calls below
		// pin the set.
		root := "test: R1: yardr.dev/yardr took 65.5 s in the run, 12.3 s alone: under budget, loaded run"
		hooks := "test: yardr.dev/yardr/internal/hooks took 65.5 s with -race, 66.6 s alone, over the 60 s budget (docs/testing.md R1)"
		server := "test: R1: yardr.dev/yardr/internal/server took 118.3 s in the run, 12.3 s alone: under budget, loaded run"
		dispatch := "test: R1: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 12.3 s alone: under budget, loaded run"
		pack := "test: R1: yardr.dev/yardr/internal/pack took 61.5 s in the run, 12.3 s alone: under budget, loaded run"
		store := "test: R1: yardr.dev/yardr/internal/store took 60.1 s in the run, 12.3 s alone: under budget, loaded run"
		web := "test: R1: yardr.dev/yardr/internal/web took 100 s in the run, 12.3 s alone: under budget, loaded run"
		deploy := "test: R1: yardr.dev/yardr/contrib/deploy took 69.7 s in the run, 12.3 s alone: under budget, loaded run"
		assembly := "test: R1: yardr.dev/yardr/contrib/assembly took 100.9 s in the run, 12.3 s alone: under budget, loaded run"
		if !strings.Contains(out, root+"\n") || !strings.Contains(out, hooks+"\n") || !strings.Contains(out, server+"\n") || !strings.Contains(out, dispatch+"\n") || !strings.Contains(out, pack+"\n") || !strings.Contains(out, store+"\n") || !strings.Contains(out, web+"\n") || !strings.Contains(out, deploy+"\n") || !strings.Contains(out, assembly+"\n") {
			t.Fatalf("output %q, want it to name root, hooks, server, dispatch, pack, store, web, deploy and assembly", out)
		}
		if got := strings.Count(out, "over the 60 s budget"); got != 1 {
			t.Errorf("output %q, want 1 budget failure, got %d", out, got)
		}
		// The set of re-runs is pinned, in sorted order: which packages
		// ran again, not in what order (the one-at-a-time case below).
		wantCallsAnyOrder(t, fake, []string{
			"test -race -count=1 yardr.dev/yardr held=1",
			"test -race -count=1 yardr.dev/yardr/contrib/assembly held=1",
			"test -race -count=1 yardr.dev/yardr/contrib/deploy held=1",
			"test -race -count=1 yardr.dev/yardr/internal/dispatch held=1",
			"test -race -count=1 yardr.dev/yardr/internal/hooks held=1",
			"test -race -count=1 yardr.dev/yardr/internal/pack held=1",
			"test -race -count=1 yardr.dev/yardr/internal/server held=1",
			"test -race -count=1 yardr.dev/yardr/internal/store held=1",
			"test -race -count=1 yardr.dev/yardr/internal/web held=1",
		})
	})

	// A leg with one package over budget, re-measured alone by the fake go
	// under the load the case pins. A row that names calls pins the re-run's
	// command.
	const (
		dispatchLeg  = "ok  \tyardr.dev/yardr/internal/dispatch\t1m1.2s\n"
		dispatchSlow = "ok  \tyardr.dev/yardr/internal/dispatch\t61.2s\n"
		dispatchCall = "test -race -count=1 yardr.dev/yardr/internal/dispatch held=1"
		underAlone   = "test: R1: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 12.3 s alone: under budget, loaded run"
		refused72    = "test: R1: not judged: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 66.6 s alone: over budget, loaded machine (load 72.4 on 10 cores)"
		overAlone    = "test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, 66.6 s alone, over the 60 s budget (docs/testing.md R1)"
		reRunFailed  = "test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, over the 60 s budget (docs/testing.md R1), and its re-run alone failed"
		over         = "FAKE_OVER=yardr.dev/yardr/internal/dispatch"
	)
	for _, c := range []struct {
		name   string
		leg    string
		flags  []string // the leg's go test flags after -race
		env    []string
		code   int
		has    []string
		hasNot []string
		calls  []string // the fake go's calls, in order; none are checked when nil
	}{
		{"a package under budget alone passes", dispatchLeg, nil, []string{"FAKE_OVER="}, 0,
			[]string{underAlone + "\n"}, []string{"over the 60 s budget"}, []string{dispatchCall}},
		// A loaded landing's race leg has -p=N (gatepar), and the re-run takes
		// the leg's flags, the dash-words after test: in two words, -p 2 would
		// reach it as -p -count=1, which go refuses.
		{"the alone re-run carries the leg's -p as one word", dispatchLeg, []string{"-p=2"}, []string{"FAKE_OVER="}, 0,
			[]string{underAlone + "\n"}, nil, []string{"test -race -p=2 -count=1 yardr.dev/yardr/internal/dispatch held=1"}},
		{"a package over budget alone on a loaded machine is not judged", dispatchLeg, nil,
			[]string{over, "YARDR_TEST_LOADAVG=72.4", "YARDR_TEST_CORES=10"}, 3,
			[]string{refused72 + "\n"}, []string{"over the 60 s budget"}, []string{dispatchCall}},
		// A CI runner's mark takes only the leg's -p away (legflag): its load is
		// read and judged as any machine's, so a package over budget alone on a
		// loaded runner is refused the verdict, with the line a loaded machine
		// gets.
		{"a package over budget alone on a loaded CI runner is not judged as on any loaded machine", dispatchLeg, nil,
			[]string{over, "YARDR_TEST_LOADAVG=72.4", "YARDR_TEST_CORES=10", "GITHUB_ACTIONS=true"}, 3,
			[]string{refused72 + "\n"}, []string{"over the 60 s budget"}, []string{dispatchCall}},
		{"an unreadable load fails the run", dispatchLeg, nil,
			[]string{over, "YARDR_TEST_LOADAVG=bogus", "YARDR_TEST_CORES=10"}, 1, []string{overAlone + "\n"}, nil, nil},
		{"a load at the core count fails the run", dispatchLeg, nil,
			[]string{over, "YARDR_TEST_LOADAVG=10", "YARDR_TEST_CORES=10"}, 1, []string{overAlone + "\n"}, nil, nil},
		{"a re-run that fails fails the run", dispatchSlow, nil, []string{"FAKE_FAIL=1"}, 1, []string{reRunFailed + "\n"}, nil, nil},
		// A re-run that prints no seconds, cached where the leg's run was
		// over budget, clears nothing: the leg saw an over-budget package
		// the re-run did not clear.
		{"a re-run that prints no seconds fails the run", dispatchSlow, nil, []string{"FAKE_CACHED=1"}, 1, []string{reRunFailed + "\n"}, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "leg.txt", c.leg)
			fake, env := r1go(t)
			args := append(append([]string{"packagebudget", "leg.txt", "go", "test", "-race"}, c.flags...), "./...")
			out, code := runEnv(t, dir, append(env, c.env...), args...)
			wantRun(t, out, code, c.code, c.has...)
			wantNot(t, out, c.hasNot...)
			if c.calls != nil {
				if got, want := fakeLog(fake, "calls"), strings.Join(c.calls, "\n"); got != want {
					t.Errorf("go was run as:\n%s\nwant:\n%s", got, want)
				}
			}
		})
	}

	t.Run("quiet run marks, the conformance mark and the race leg's wait factor do not reach the script", func(t *testing.T) {
		t.Parallel()
		// The gate judges R1 only where YARDR_R1_STRICT is set, which the quiet
		// run does for the tests it runs: a case's script that inherited it would
		// re-run the over-budget packages of a landing. scriptEnv drops it, and
		// the landing rows of TestYardTestBudgetRerunSharesTheRaceHold, which
		// hold that a landing re-runs nothing, run on what it leaves.
		inheritedEnv := append(os.Environ(), "YARDR_R1_STRICT=1", "YARDR_QUIET_RUN=1", "YARDR_CONFORMANCE=1", "YARDR_TEST_LOAD=3.0")
		for _, kv := range scriptEnvFrom(inheritedEnv) {
			k, _, _ := strings.Cut(kv, "=")
			if k == "YARDR_R1_STRICT" || k == "YARDR_QUIET_RUN" || k == "YARDR_CONFORMANCE" || k == "YARDR_TEST_LOAD" {
				t.Fatalf("scriptEnv carries %q from the run", kv)
			}
		}
	})

	t.Run("the run's yard does not reach the script", func(t *testing.T) {
		t.Parallel()
		// A builder's session names its bead, depot and yard; none of
		// those reach a case's script, and the home a real yardr reached
		// anyway would read is a path that cannot be a yard (yardr-vvy2).
		inheritedEnv := append(os.Environ(),
			"YARDR_BEAD=m-1", "YARDR_DEPOT=m", "YARDR_HOME=/home/u/.yardr",
			"YARDR_ACTOR=u", "YARDR_SESSION=s")
		var home string
		n := 0
		for _, kv := range scriptEnvFrom(inheritedEnv) {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "YARDR_BEAD", "YARDR_DEPOT", "YARDR_ACTOR", "YARDR_SESSION":
				t.Fatalf("scriptEnv carries %q from the run", kv)
			case "YARDR_HOME":
				home, n = v, n+1
			}
		}
		if n != 1 {
			t.Fatalf("scriptEnv sets YARDR_HOME %d times, want once", n)
		}
		if home != noYardHome {
			t.Errorf("scriptEnv sets YARDR_HOME=%q, want the unusable %q", home, noYardHome)
		}
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Errorf("YARDR_HOME %q exists, want a path that cannot be a yard", home)
		}
	})

	t.Run("the load is sampled as the re-run starts and as it ends", func(t *testing.T) {
		t.Parallel()
		// The one-minute average lags, so a re-run that sat in a load was
		// judged quiet once the load dipped before the check (yardr-f5f7).
		// The machine is loaded when either end of the re-run was, and the
		// line names the start's load where the start was loaded. The probe
		// here carries a loadedmachine that answers with the load the case
		// sets for the side of the re-run it is asked on: the start's while
		// the fake go has written no call, the end's after. A sample taken
		// on the wrong side reads the wrong load, and the verdict shows it.
		samplingPath := probeWith(t, `
loadedmachine() {
  if [ -s "$FAKE/calls" ]; then sample=$FAKE_LOAD_END; else sample=$FAKE_LOAD_START; fi
  [ -n "$sample" ] || return 1
  echo "$sample"
}
"$@"
`)
		const (
			quiet = ""
			early = "load 26.4 on 10 cores"
			late  = "load 72.4 on 10 cores"
		)
		const overQuiet = "test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, 66.6 s alone, over the 60 s budget (docs/testing.md R1)"
		notJudged := func(load string) string {
			return "test: R1: not judged: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 66.6 s alone: over budget, loaded machine (" + load + ")"
		}
		for _, c := range []struct {
			name       string
			start, end string // the sample as the re-run starts and as it ends
			code       int
			want       string // the verdict line
		}{
			{"loaded at the start only", early, quiet, 3, notJudged(early)},
			{"loaded at the end only", quiet, late, 3, notJudged(late)},
			{"loaded at both names the start's", early, late, 3, notJudged(early)},
			{"quiet at both fails naming both times", quiet, quiet, 1, overQuiet},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeFile(t, dir, "sampled.txt", dispatchLeg)
				fake, env := r1go(t)
				env = append(env, over, "FAKE_LOAD_START="+c.start, "FAKE_LOAD_END="+c.end)
				out, code := runProbe(t, samplingPath, dir, os.Environ(), env,
					"packagebudget", "sampled.txt", "go", "test", "-race", "./...")
				if code != c.code {
					t.Errorf("exit %d, output %q, want exit %d", code, out, c.code)
				}
				if !strings.Contains(out, c.want+"\n") {
					t.Errorf("output %q, want it to hold %q", out, c.want)
				}
				// One alone pass, however the machine was: the re-run is not
				// run again to wait out a load.
				if got := fakeLog(fake, "calls"); got != dispatchCall {
					t.Errorf("go was run as:\n%s\nwant:\n%s", got, dispatchCall)
				}
			})
		}
	})

	t.Run("each re-run is judged by the load around itself", func(t *testing.T) {
		t.Parallel()
		// Three packages over budget and over alone. The re-runs go one after
		// another and the machine is sampled on either side of each, so a line
		// names the load its own re-run sat in. The probe here carries a
		// loadedmachine that answers with the load of the moment, which is
		// told by how many re-runs the fake go has logged: line N+1 of loads
		// after N, quiet where that line is empty. One re-run ends where the
		// next starts, so the loads are four moments: before the first re-run,
		// between the first and the second, between the second and the third,
		// and after the last. A pair taken from the wrong moments judges the
		// wrong line.
		samplingPath := probeWith(t, `
loadedmachine() {
  logged=$(grep -c '' "$FAKE/calls" 2>/dev/null) || :
  sample=$(sed -n "$((${logged:-0} + 1))p" "$FAKE/loads")
  [ -n "$sample" ] || return 1
  echo "$sample"
}
"$@"
`)
		const (
			early = "load 26.4 on 10 cores"
			late  = "load 72.4 on 10 cores"
		)
		// Loaded before the first re-run and after the last, quiet between.
		loads := early + "\n\n\n" + late + "\n"
		leg := "ok  \tyardr.dev/yardr/internal/bdp\t1m1.1s\n" +
			"ok  \tyardr.dev/yardr/internal/dispatch\t1m1.2s\n" +
			"ok  \tyardr.dev/yardr/internal/pack\t1m1.3s\n"
		dir := t.TempDir()
		writeFile(t, dir, "sampled.txt", leg)
		fake, env := r1go(t)
		writeFile(t, fake, "loads", loads)
		env = append(env, "FAKE_OVER=yardr.dev/yardr/internal/bdp yardr.dev/yardr/internal/dispatch yardr.dev/yardr/internal/pack")
		out, code := runProbe(t, samplingPath, dir, os.Environ(), env,
			"packagebudget", "sampled.txt", "go", "test", "-race", "./...")
		// bdp sat from early to quiet and pack from quiet to late, so both are
		// refused the verdict; dispatch sat in quiet and is convicted. A
		// refusal beside a failure still fails the run.
		if code != 1 {
			t.Errorf("exit %d, output %q, want exit 1", code, out)
		}
		for _, want := range []string{
			"test: R1: not judged: yardr.dev/yardr/internal/bdp took 61.1 s in the run, 66.6 s alone: over budget, loaded machine (" + early + ")",
			"test: yardr.dev/yardr/internal/dispatch took 61.2 s with -race, 66.6 s alone, over the 60 s budget (docs/testing.md R1)",
			"test: R1: not judged: yardr.dev/yardr/internal/pack took 61.3 s in the run, 66.6 s alone: over budget, loaded machine (" + late + ")",
		} {
			if !strings.Contains(out, want+"\n") {
				t.Errorf("output %q, want it to hold %q", out, want)
			}
		}
		// Each package re-run once.
		wantCallsAnyOrder(t, fake, []string{
			"test -race -count=1 yardr.dev/yardr/internal/bdp held=1",
			"test -race -count=1 yardr.dev/yardr/internal/dispatch held=1",
			"test -race -count=1 yardr.dev/yardr/internal/pack held=1",
		})
	})

	t.Run("the race leg's wait factor is the load over the cores, from 1 to 4", func(t *testing.T) {
		t.Parallel()
		// sizewaits reads the load as loadedmachine does, so a quiet machine
		// and an unreadable one are both 1, and says what it set under to.
		const quiet = "machine not loaded, or its load unknown"
		for _, c := range []struct {
			name, avg, cores, factor, says string
		}{
			{"a quiet machine", "1.5", "10", "1.0", quiet},
			{"a load at the core count", "10", "10", "1.0", quiet},
			{"a load just past it", "10.4", "10", "1.0", "load 10.4 on 10 cores"},
			{"twice the cores", "20", "10", "2.0", "load 20 on 10 cores"},
			{"a fraction of a core over", "25.3", "10", "2.5", "load 25.3 on 10 cores"},
			{"fewer cores", "6.8", "4", "1.7", "load 6.8 on 4 cores"},
			{"four times the cores", "40", "10", "4.0", "load 40 on 10 cores"},
			{"past four times the cores", "72.4", "10", "4.0", "load 72.4 on 10 cores"},
			{"a load that is no number", "bogus", "10", "1.0", quiet},
			{"cores that are no number", "20", "many", "1.0", quiet},
			{"no cores", "20", "0", "1.0", quiet},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				out, code := runEnv(t, t.TempDir(), []string{"YARDR_TEST_LOADAVG=" + c.avg, "YARDR_TEST_CORES=" + c.cores},
					"eval", `sizewaits; echo "under=$under"`)
				want := "test: YARDR_TEST_LOAD=" + c.factor + " for the race leg (" + c.says + ")\n" +
					"under=env YARDR_TEST_LOAD=" + c.factor + "\n"
				if code != 0 || out != want {
					t.Errorf("exit %d, output %q, want exit 0 and %q", code, out, want)
				}
			})
		}
		// loadedmachine answers only for a machine past its cores, but the
		// factor keeps its own floor: a line under the cores, which a change
		// to that predicate could let through, is 1 and not a shorter wait.
		out, code := runEnv(t, t.TempDir(), nil, "eval",
			`loadedmachine() { echo "load 5 on 10 cores"; }; sizewaits; echo "under=$under"`)
		want := "test: YARDR_TEST_LOAD=1.0 for the race leg (load 5 on 10 cores)\nunder=env YARDR_TEST_LOAD=1.0\n"
		if code != 0 || out != want {
			t.Errorf("a line under the cores: exit %d, output %q, want exit 0 and %q", code, out, want)
		}
	})

	t.Run("gatepar gives the race leg the cores the load leaves it", func(t *testing.T) {
		t.Parallel()
		// The line loadedmachine printed in, the leg's -p out: the cores
		// squared over the load, rounded down, at least 2 and at most the
		// cores. The line is all it reads, so the cases need no machine.
		for _, c := range []struct {
			line string
			want string
		}{
			{"load 40 on 10 cores", "2"},
			{"load 15 on 10 cores", "6"},
			{"load 10.5 on 10 cores", "9"},
			{"load 72.4 on 10 cores", "2"}, // 1.38 rounds down to 1, held at 2
			{"load 5 on 1 cores", "1"},     // 2 would raise go's default of 1
			{"load 4 on 10 cores", "10"},   // a line loadedmachine never prints: all the cores
		} {
			t.Run(c.line, func(t *testing.T) {
				t.Parallel()
				out, code := run(t, t.TempDir(), "gatepar", c.line)
				if code != 0 || out != c.want+"\n" {
					t.Errorf("exit %d, output %q, want exit 0 and %q", code, out, c.want+"\n")
				}
			})
		}
		// No line is where loadedmachine found the machine quiet or its load
		// unknown: no -p, so the leg's command is what it was.
		if out, code := run(t, t.TempDir(), "gatepar", ""); code != 1 || out != "" {
			t.Errorf("an empty line: exit %d, output %q, want exit 1 and no output", code, out)
		}
	})

	t.Run("the leg's -p follows the load, a quiet or unknown one adds none, and a CI runner's is go's default", func(t *testing.T) {
		t.Parallel()
		// legflag sets the flag the race leg's command carries and says so in
		// one line, only where the load made one. The probe here carries a
		// function that shows the flag it set. A CI runner (GITHUB_ACTIONS set)
		// runs nothing but its job, so a load past its cores adds no flag and
		// a line that says why instead. The run these cases are part of may be
		// a runner, so each is given the mark to inherit, which scriptEnv
		// drops: a row means a runner only where it sets the mark itself.
		showingPath := probeWith(t, "\nshowleg() { legflag; echo \"legpar=[$legpar]\"; }\n\"$@\"\n")
		const ci = "GITHUB_ACTIONS=true"
		runner := append(os.Environ(), ci)
		for _, c := range []struct {
			name string
			avg  string   // the machine's one-minute load on 10 cores: quiet where empty, as scriptEnv pins it
			mark []string // GITHUB_ACTIONS as the row sets it: not at all where nil
			want string
		}{
			{"quiet", "", nil, "legpar=[]\n"},
			{"loaded", "40", nil, "test: go test -p=2 (load 40 on 10 cores)\nlegpar=[-p=2]\n"},
			{"unknown", "bogus", nil, "legpar=[]\n"},
			{"quiet on a CI runner", "", []string{ci}, "legpar=[]\n"},
			{"loaded on a CI runner", "40", []string{ci},
				"test: go test default -p on a CI runner (load 40 on 10 cores read, not throttled)\nlegpar=[]\n"},
			{"unknown on a CI runner", "bogus", []string{ci}, "legpar=[]\n"},
			// The mark counts where it holds something: an empty one names no runner.
			{"loaded with the mark empty", "40", []string{"GITHUB_ACTIONS="},
				"test: go test -p=2 (load 40 on 10 cores)\nlegpar=[-p=2]\n"},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				env := slices.Clone(c.mark)
				if c.avg != "" {
					env = append(env, "YARDR_TEST_LOADAVG="+c.avg, "YARDR_TEST_CORES=10")
				}
				out, code := runProbe(t, showingPath, t.TempDir(), runner, env, "showleg")
				if code != 0 || out != c.want {
					t.Errorf("exit %d, output %q, want exit 0 and %q", code, out, c.want)
				}
			})
		}
	})

	t.Run("over-budget packages are re-run one at a time, in sorted order", func(t *testing.T) {
		// Four packages over budget, each re-run sleeping so that re-runs would
		// overlap if they could: the fake's maximum concurrent re-runs proves
		// they do not, not the wall clock, which a loaded machine stretches
		// past any ceiling. The leg lists the packages out of order; the
		// verdicts print in sorted order, each package judged by the load
		// around its own re-run (the load pinned here makes the same pair).
		// The sleeps are short and add up, four of them one after another: a
		// longer one only lengthens this suite (yardr-5372).
		const sleep = 200 * time.Millisecond
		leg := "ok  \tyardr.dev/yardr/internal/store\t1m1.4s\n" +
			"ok  \tyardr.dev/yardr/internal/bdp\t1m1.1s\n" +
			"ok  \tyardr.dev/yardr/internal/pack\t1m1.3s\n" +
			"ok  \tyardr.dev/yardr/internal/dispatch\t1m1.2s\n"
		verdicts := []string{
			"test: R1: yardr.dev/yardr/internal/bdp took 61.1 s in the run, 12.3 s alone: under budget, loaded run",
			"test: R1: not judged: yardr.dev/yardr/internal/dispatch took 61.2 s in the run, 66.6 s alone: over budget, loaded machine (load 72.4 on 10 cores)",
			"test: R1: yardr.dev/yardr/internal/pack took 61.3 s in the run, 12.3 s alone: under budget, loaded run",
			"test: R1: yardr.dev/yardr/internal/store took 61.4 s in the run, 12.3 s alone: under budget, loaded run",
		}
		dir := t.TempDir()
		writeFile(t, dir, "wave.txt", leg)
		fake, env := r1go(t)
		tmp := filepath.Join(t.TempDir(), "tmp with spaces")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		// A mkdir that excludes nothing: the worst of what uutils' does when its
		// calls race, and uutils' is Ubuntu 26.04's default, so CI's runner has
		// it. The fake keeps its record without a lock; one built on mkdir fails
		// this case on every machine, not only where mkdir is uutils'
		// (yardr-fv8y).
		writeBins(t, fake, map[string]string{"mkdir": "#!/bin/sh\nexit 0\n"})
		env = append(env, over, "TMPDIR="+tmp, "YARDR_TEST_LOADAVG=72.4", "YARDR_TEST_CORES=10",
			"FAKE_SLEEP="+strconv.FormatFloat(sleep.Seconds(), 'f', -1, 64), "FAKE_TRACK=1")
		start := time.Now()
		out, code := runEnv(t, dir, env,
			"packagebudget", "wave.txt", "go", "test", "-race", "./...")
		wall := time.Since(start)
		if code != 3 {
			t.Errorf("exit %d, output %q, want exit 3", code, out)
		}
		// The verdicts print in sorted order, whatever order the leg ran in:
		// bdp, dispatch, pack, store.
		last := -1
		for _, want := range verdicts {
			i := strings.Index(out, want+"\n")
			if i < 0 {
				t.Errorf("output %q, want it to hold %q", out, want)
				continue
			}
			if i < last {
				t.Errorf("output %q, want the verdicts in sorted order", out)
				break
			}
			last = i
		}
		// The floor keeps the overlap honest: without it a sleep that never ran
		// would show no overlap either. It is the sleeps of the re-runs one
		// after another, which nothing shortens. The maximum below is what
		// proves they never overlapped; the wall proves nothing more, so there
		// is no ceiling for a loaded machine to miss.
		n := strings.Count(leg, "\n")
		if floor := time.Duration(n) * sleep; wall < floor {
			t.Errorf("the batch took %s, want at least %s, %d re-runs of %s one after another: the sleep did not run", wall, floor, n, sleep)
		}
		// The journal goes with the failure: it says whether the re-runs
		// overlapped, which the maximum alone could not.
		journal := fakeLog(fake, "journal")
		if got := maxOverlap(journal); got != 1 {
			t.Errorf("maximum concurrent re-runs = %d, want 1; the fake's journal, in the order it was written:\n%s", got, journal)
		}
		// Each package re-run once, with the leg's flags, inside its hold.
		wantCallsAnyOrder(t, fake, []string{
			"test -race -count=1 yardr.dev/yardr/internal/bdp held=1",
			"test -race -count=1 yardr.dev/yardr/internal/dispatch held=1",
			"test -race -count=1 yardr.dev/yardr/internal/pack held=1",
			"test -race -count=1 yardr.dev/yardr/internal/store held=1",
		})
	})

	t.Run("a leg with only allow-listed packages over budget runs nothing again", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		// Cli is over budget beside isolated-yard, and the list
		// excuses both: no re-run, no verdict, no output. Every
		// other package is under budget.
		writeFile(t, dir, "green.txt",
			"ok  \tyardr.dev/yardr/internal/cli\t118.3s\n"+
				"ok  \tyardr.dev/yardr/internal/web\t32.4s\n"+
				"ok  \tyardr.dev/yardr/contrib/isolated-yard\t118.3s\n"+
				"ok  \tyardr.dev/yardr/internal/store\t55.0s\n"+
				"ok  \tyardr.dev/yardr\t31.2s\n"+
				"ok  \tyardr.dev/yardr/internal/pack\t21.0s\n")
		fake, env := r1go(t)
		if out, code := runEnv(t, dir, env, "packagebudget", "green.txt", "go", "test", "-race", "./..."); code != 0 || out != "" {
			t.Errorf("exit %d, output %q, want exit 0 and no output", code, out)
		}
		if calls := fakeLog(fake, "calls"); calls != "" {
			t.Errorf("go was run as:\n%s\nwant no re-run", calls)
		}
	})

	t.Run("allow-listed packages are there", func(t *testing.T) {
		t.Parallel()
		for _, dir := range overDirs {
			info, err := os.Stat(dir)
			if err != nil {
				t.Errorf("allow-listed %s: %v", dir, err)
			} else if !info.IsDir() {
				t.Errorf("allow-listed %s: not a directory", dir)
			}
		}
	})
}

// `sh .yardr/test sizes [path...]` reports how much room the Go files have under
// their ceilings, ahead of everything a gate run does: it asks git and go for
// nothing, leaves nothing in the run's TMPDIR, prints no test line, which would
// pass for the record of a run, and exits 0 however the tree stands. One tree
// serves every case, with a line's worth of each kind: a listed file short of
// its ceiling, one over it and one gone, and files with no row at 960, 1000,
// 1001 and 12 lines; a generated file over 1000 lines and one of 12, which a
// report names exempt whatever their size, and a file that carries the marker
// below its first line, which it names as any file with no row; the files a
// report leaves out are in it too (one at 950 lines, a test file, one under
// .git). Without a path the report ends with a line for each row of the Line
// ceilings table of the tree's docs/contracts/core.md, which the same tree
// holds as a made-up page: a package with room, one at its ceiling, one whose
// directory is gone and a row that cannot be read, among the other tables of
// the page, which the report does not read. A ceiling is the row's cell and the
// lines of the raise files beside the page, the number ceilingRows gives the
// same page and files, and a line of them that cannot be read is named. With
// paths it ends with the lines of the rows of the packages they are in, once
// each and in the table's order, and none for a package with no row. A tree
// with no page has none.
func TestYardTestSizes(t *testing.T) {
	t.Parallel()
	_, _, _, sizeRows := yardTestProbe(t)
	script, err := filepath.Abs(yardTest)
	if err != nil {
		t.Fatal(err)
	}
	short, over, gone := sizeRows[0], sizeRows[1], sizeRows[2]
	// tree is every file of the one tree but the page. The packages the page
	// names count as packageLines (ceilings_test.go) does: roomy has 10 lines in
	// a.go and one in b.go, whose last line has no newline to count by wc -l,
	// and neither its test file nor its subdirectory's file is counted.
	tree := func(t *testing.T, dir string) {
		t.Helper()
		writeSizeTree(t, dir, sizeRows)
		writeFile(t, dir, short.path, strings.Repeat("x\n", short.ceil-3))
		writeFile(t, dir, over.path, strings.Repeat("x\n", over.ceil+2))
		if err := os.Remove(filepath.Join(dir, gone.path)); err != nil {
			t.Fatal(err)
		}
		writeFiles(t, dir, map[string]string{
			"near.go":                  strings.Repeat("x\n", 960),
			"exact.go":                 strings.Repeat("x\n", 1000),
			"over.go":                  strings.Repeat("x\n", 1001),
			"small.go":                 strings.Repeat("x\n", 12),
			"edge.go":                  strings.Repeat("x\n", 950),
			"gen.go":                   generatedGo(1004),
			"gen_small.go":             generatedGo(12),
			"fake.go":                  "// header\n" + generatedMarker + "\n" + strings.Repeat("x\n", 999),
			"big_test.go":              strings.Repeat("x\n", 2000),
			".git/huge.go":             strings.Repeat("x\n", 2000),
			"internal/roomy/a.go":      strings.Repeat("x\n", 10),
			"internal/roomy/b.go":      "package p\n// no newline at the end",
			"internal/roomy/a_test.go": strings.Repeat("x\n", 100),
			"internal/roomy/sub/c.go":  strings.Repeat("x\n", 50),
			"internal/crowded/a.go":    strings.Repeat("x\n", 30),
		})
	}
	dir := t.TempDir()
	tree(t, dir)
	page := corePage(corePageList, corePageTypes,
		"| `internal/roomy` | 1,040 | 11 lines at abc1234 |",
		"| `internal/crowded` | 25 | 20 lines at abc1234 |",
		"| `internal/vanished` | 500 | 400 lines at abc1234 |",
		"| `internal/lots` | lots | 7 lines at abc1234 |")
	writeFile(t, dir, "docs/contracts/core.md", page)
	// Two files raise and lower: roomy to 60 and crowded to 30. The files a
	// raise file is not, by its name, raise nothing.
	writeFiles(t, dir, map[string]string{
		"docs/contracts/raises/yardr-1.md": "`internal/roomy` +20: ask 1\n`internal/crowded` +2: ask 1\n",
		"docs/contracts/raises/yardr-2.md": "`internal/crowded` +3: ask 2\r\n\n`internal/roomy` -1,000: ask 2\n",
		"docs/contracts/raises/.draft.md":  "`internal/crowded` +1,000: ask 3\n",
		"docs/contracts/raises/notes.txt":  "`internal/crowded` +1,000: ask 3\n",
	})
	listed := func(path string, lines, ceil int) string {
		return fmt.Sprintf("test: sizes: %s %d/%d (%+d)", path, lines, ceil, ceil-lines)
	}
	noRow := func(path string, lines int) string {
		return fmt.Sprintf("test: sizes: %s %d/1000 (%+d) no row, fails over 1000", path, lines, 1000-lines)
	}
	generated := func(path string, lines int) string {
		return fmt.Sprintf("test: sizes: %s %d lines, generated, exempt", path, lines)
	}
	noFile := func(path string) string { return "test: sizes: " + path + " is no non-test Go file here" }
	shortLine := listed(short.path, short.ceil-3, short.ceil)
	overLine := listed(over.path, over.ceil+2, over.ceil)
	goneLine := fmt.Sprintf("test: sizes: %s gone, its row says %d: the landing deletes the row", gone.path, gone.ceil)
	// The report: a line for each file that has one, in path order, and the
	// rows whose file is gone after them.
	byPath := map[string]string{
		short.path: shortLine,
		over.path:  overLine,
		"near.go":  noRow("near.go", 960),
		"exact.go": noRow("exact.go", 1000),
		"over.go":  noRow("over.go", 1001),
		// The generated files have a line each, small or large; the file that
		// only carries the marker lower down is a file with no row.
		"gen.go":       generated("gen.go", 1004),
		"gen_small.go": generated("gen_small.go", 12),
		"fake.go":      noRow("fake.go", 1001),
	}
	for _, row := range sizeRows[3:] {
		byPath[row.path] = listed(row.path, row.ceil, row.ceil)
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var report []string
	for _, path := range paths {
		report = append(report, byPath[path])
	}
	report = append(report, goneLine)
	// The packages follow the files, a line for each row of the page in its
	// order: the room as a signed number, which is negative over the ceiling,
	// and the ceiling as plain digits, though the page groups its thousands.
	packages := []string{
		"test: sizes: package internal/roomy 11/60 (+49)",
		"test: sizes: package internal/crowded 30/30 (+0)",
		"test: sizes: package internal/vanished gone",
		"test: sizes: package `internal/lots` has a row the report cannot read: TestCorePackagesKeepUnderTheirCeilings says why",
	}
	// The pwd as the shell has it is the directory's own spelling, which a
	// path given in full has to match.
	env := append(scriptEnv(), "PWD="+dir)
	run := func(t *testing.T, dir string, env []string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command("sh", append([]string{script, "sizes"}, args...)...)
		cmd.Dir = dir
		cmd.Env = env
		return runCmd(t, cmd)
	}
	// Every tool a gate step runs is a recorder first on the PATH: a report may
	// run none of them, and it leaves no temporary file.
	record := "#!/bin/sh\necho \"$0 $*\" >>\"$FAKE/calls\"\n"

	t.Run("lists each listed file with its lines, ceiling and room, and the files near 1000, then the core packages", func(t *testing.T) {
		t.Parallel()
		fake, tmp := fakeBins(t, map[string]string{"go": record, "git": record, "gofmt": record})
		out, code := run(t, dir, boxEnv(fake, tmp, "PWD="+dir))
		// Exactly these lines: no step's seconds, no test line of a run.
		want := slices.Concat(report, packages)
		if got := splitLines(out); code != 0 || !slices.Equal(got, want) {
			t.Errorf("exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, strings.Join(want, "\n"))
		}
		if calls := fakeLog(fake, "calls"); calls != "" {
			t.Errorf("the report ran:\n%s", calls)
		}
		wantEmpty(t, tmp)
		// The ceilings the report gives are the ones the test holds the tree to,
		// for the one page and the one raises directory.
		p, err := readCeilingPage(filepath.Join(dir, "docs", "contracts"))
		if err != nil {
			t.Fatal(err)
		}
		ceilings, problems := ceilingRows(p)
		if len(problems) != 1 || !strings.Contains(problems[0], "internal/lots") {
			t.Errorf("the reader's problems are %q, want only the row that cannot be read", problems)
		}
		reported := regexp.MustCompile(`(?m)^test: sizes: package (internal/\S+) \d+/(\d+) `)
		found := reported.FindAllStringSubmatch(out, -1)
		if len(found) != 2 {
			t.Fatalf("the report has %d packages with a ceiling, want 2:\n%s", len(found), out)
		}
		for _, m := range found {
			if want := strconv.Itoa(ceilings[m[1]]); m[2] != want {
				t.Errorf("the report gives %s a ceiling of %s, the reader %s", m[1], m[2], want)
			}
		}
	})

	// A raise line the report cannot read raises nothing, and is named: the
	// package then has the ceiling of its row.
	t.Run("a raise line that cannot be read is named", func(t *testing.T) {
		t.Parallel()
		bad := t.TempDir()
		writeFiles(t, bad, map[string]string{
			"docs/contracts/core.md":           page,
			"docs/contracts/raises/yardr-3.md": "`internal/roomy` +5: ask 1\n`internal/roomy` 5: ask 2\n",
			"internal/roomy/a.go":              strings.Repeat("x\n", 10),
		})
		out, code := run(t, bad, append(scriptEnv(), "PWD="+bad), "internal/roomy/a.go")
		want := []string{
			noRow("internal/roomy/a.go", 10),
			"test: sizes: docs/contracts/raises/yardr-3.md line 2 is not a raise line: TestCorePackagesKeepUnderTheirCeilings says why",
			"test: sizes: package internal/roomy 10/1045 (+1035)",
		}
		if got := splitLines(out); code != 0 || !slices.Equal(got, want) {
			t.Errorf("exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, strings.Join(want, "\n"))
		}
	})

	// The packages are the page's to name: a tree with no page, which is what
	// any other repository's checkout of this script is, has the files alone.
	t.Run("a tree with no docs/contracts/core.md reports its files alone", func(t *testing.T) {
		t.Parallel()
		bare := t.TempDir()
		tree(t, bare)
		out, code := run(t, bare, append(scriptEnv(), "PWD="+bare))
		if got := splitLines(out); code != 0 || !slices.Equal(got, report) {
			t.Errorf("exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, strings.Join(report, "\n"))
		}
		// A path under internal/ has no page to take its package's row from.
		out, code = run(t, bare, append(scriptEnv(), "PWD="+bare), "internal/roomy/a.go")
		if want := noRow("internal/roomy/a.go", 10) + "\n"; code != 0 || out != want {
			t.Errorf("with a path: exit %d, output %q, want exit 0 and %q", code, out, want)
		}
	})

	for _, c := range []struct {
		name string
		arg  string
		want string
	}{
		{"a listed file over its ceiling", over.path, overLine},
		{"a listed file short of its ceiling", short.path, shortLine},
		{"a path as ./ spells it", "./" + over.path, overLine},
		{"a path given in full", dir + "/" + over.path, overLine},
		{"a row whose file is gone", gone.path, goneLine},
		{"a file with no row near 1000", "near.go", noRow("near.go", 960)},
		{"a file with no row, whatever its size", "small.go", noRow("small.go", 12)},
		{"a generated file over 1000 lines", "gen.go", generated("gen.go", 1004)},
		{"a generated file as ./ spells it", "./gen.go", generated("gen.go", 1004)},
		{"a generated file, whatever its size", "gen_small.go", generated("gen_small.go", 12)},
		{"a file with the marker below its first line", "fake.go", noRow("fake.go", 1001)},
		{"a test file", "big_test.go", noFile("big_test.go")},
		{"a name that is no file", "nosuch.go", noFile("nosuch.go")},
	} {
		t.Run("with a path, "+c.name+" alone", func(t *testing.T) {
			t.Parallel()
			out, code := run(t, dir, env, c.arg)
			if code != 0 || out != c.want+"\n" {
				t.Errorf("exit %d, output %q, want exit 0 and %q", code, out, c.want)
			}
		})
	}

	// A path under internal/ also asks for the room of its package: after the
	// files, in the order they are given, a line for each package that has a row,
	// in the table's order and once, however many paths name it. A package with no
	// row has none, as a file outside internal/ has none and a file under a
	// package's directory is of the package it stands in; a row that is gone or
	// cannot be read is told as the full report tells it. The run asks git and go
	// for nothing and leaves nothing in TMPDIR, as the full report does.
	const roomyA, roomyB, crowdedA = "internal/roomy/a.go", "internal/roomy/b.go", "internal/crowded/a.go"
	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{"a file of a package with a row", []string{roomyA},
			[]string{noRow(roomyA, 10), packages[0]}},
		{"files of two packages", []string{roomyA, crowdedA},
			[]string{noRow(roomyA, 10), noRow(crowdedA, 30), packages[0], packages[1]}},
		{"files of two packages, against the table's order", []string{crowdedA, roomyA},
			[]string{noRow(crowdedA, 30), noRow(roomyA, 10), packages[0], packages[1]}},
		{"two files of one package", []string{roomyA, roomyB},
			[]string{noRow(roomyA, 10), noRow(roomyB, 1), packages[0]}},
		{"a file of a package with no row", []string{"internal/roomy/sub/c.go"},
			[]string{noRow("internal/roomy/sub/c.go", 50)}},
		{"a file outside internal/ beside a package's", []string{"small.go", roomyA},
			[]string{noRow("small.go", 12), noRow(roomyA, 10), packages[0]}},
		{"paths of a row that is gone and one that cannot be read", []string{"internal/vanished/x.go", "internal/lots/x.go"},
			[]string{noFile("internal/vanished/x.go"), noFile("internal/lots/x.go"), packages[2], packages[3]}},
		{"paths as ./ spells them and in full", []string{"./" + roomyA, dir + "/" + crowdedA},
			[]string{noRow(roomyA, 10), noRow(crowdedA, 30), packages[0], packages[1]}},
	} {
		t.Run("with paths, "+c.name, func(t *testing.T) {
			t.Parallel()
			fake, tmp := fakeBins(t, map[string]string{"go": record, "git": record, "gofmt": record})
			out, code := run(t, dir, boxEnv(fake, tmp, "PWD="+dir), c.args...)
			if got := splitLines(out); code != 0 || !slices.Equal(got, c.want) {
				t.Errorf("exit %d, output:\n%s\nwant exit 0 and:\n%s", code, out, strings.Join(c.want, "\n"))
			}
			if calls := fakeLog(fake, "calls"); calls != "" {
				t.Errorf("the report ran:\n%s", calls)
			}
			wantEmpty(t, tmp)
		})
	}

	// `sizes --rewrite` is what the landing runs: it lowers the table in the
	// script it runs from to the tree around it, so each case has a tree and a
	// copy of the script of its own. A row becomes its file's lines; a row whose
	// file is gone, or is at most 1000 lines, goes; none is added; a file over its
	// row fails it and changes nothing, however much else it could lower. Like the
	// report it asks git and go for nothing and leaves nothing in the run's TMPDIR.
	script0 := string(gateScript(t))
	for _, c := range []struct {
		name   string
		tree   func(t *testing.T, d string)
		script func(text string) string // edits the copy of the script, none when nil
		code   int
		want   []string       // the lines the run prints
		rows   map[string]int // the table's change: a path to its new ceiling, 0 for a deleted row; none leaves the file as it was
	}{
		{"lowers a row to its file, deletes a gone one and one at most 1000 lines, adds none",
			func(t *testing.T, d string) {
				writeFile(t, d, short.path, strings.Repeat("x\n", short.ceil-3))
				writeFile(t, d, over.path, strings.Repeat("x\n", 929))
				if err := os.Remove(filepath.Join(d, gone.path)); err != nil {
					t.Fatal(err)
				}
				writeFile(t, d, "new.go", strings.Repeat("x\n", 1500))
				// A generated file over 1000 lines is no growth to settle and
				// gets no row either.
				writeFile(t, d, "gen.go", generatedGo(1500))
			}, nil, 0,
			[]string{
				fmt.Sprintf("test: sizes: lowered the row of %s from %d to %d", short.path, short.ceil, short.ceil-3),
				fmt.Sprintf("test: sizes: deleted the row of %s: its 929 lines need none", over.path),
				fmt.Sprintf("test: sizes: deleted the row of %s: the file is gone", gone.path),
			},
			map[string]int{short.path: short.ceil - 3, over.path: 0, gone.path: 0}},
		{"leaves a table that is at its tree alone, its file untouched",
			func(*testing.T, string) {}, nil, 0, nil, nil},
		{"fails on a file over its row, naming it, and changes nothing",
			func(t *testing.T, d string) {
				writeFile(t, d, short.path, strings.Repeat("x\n", short.ceil+1))
				writeFile(t, d, over.path, strings.Repeat("x\n", over.ceil-3))
			}, nil, 1,
			[]string{fmt.Sprintf("test: sizes: %s has %d lines, over its %d-line ceiling: split it along a concept, a row is never raised", short.path, short.ceil+1, short.ceil)},
			nil},
		{"fails on a file over its row even when it is at most 1000 lines",
			func(t *testing.T, d string) {
				writeFile(t, d, short.path, strings.Repeat("x\n", 950))
			},
			func(text string) string {
				return strings.Replace(text, fmt.Sprintf("\n%s %d ", short.path, short.ceil), fmt.Sprintf("\n%s 900 ", short.path), 1)
			}, 1,
			[]string{fmt.Sprintf("test: sizes: %s has 950 lines, over its 900-line ceiling: split it along a concept, a row is never raised", short.path)},
			nil},
		{"fails on a script with no table",
			func(*testing.T, string) {},
			func(text string) string { return strings.Replace(text, "\nfilesizes='\n", "\nfilesizes_='\n", 1) }, 1,
			[]string{"test: sizes: " + yardTest + " is no file with a filesizes table to rewrite"},
			nil},
	} {
		t.Run("--rewrite "+c.name, func(t *testing.T) {
			t.Parallel()
			d := t.TempDir()
			writeSizeTree(t, d, sizeRows)
			c.tree(t, d)
			text := script0
			if c.script != nil {
				text = c.script(text)
			}
			writeFile(t, d, yardTest, text)
			path := filepath.Join(d, yardTest)
			was, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			// The table's rows after the change the case expects: the text of the
			// script with only those rows lowered or gone.
			want := text
			if c.rows != nil {
				head, rest, _ := strings.Cut(text, "\nfilesizes='\n")
				table, tail, _ := strings.Cut(rest, "\n'\n")
				var kept []string
				for _, line := range strings.Split(table, "\n") {
					f := strings.SplitN(line, " ", 3)
					if n, ok := c.rows[f[0]]; !ok {
						kept = append(kept, line)
					} else if n > 0 {
						kept = append(kept, fmt.Sprintf("%s %d %s", f[0], n, f[2]))
					}
				}
				want = head + "\nfilesizes='\n" + strings.Join(kept, "\n") + "\n'\n" + tail
			}
			fake, tmp := fakeBins(t, map[string]string{"go": record, "git": record, "gofmt": record})
			cmd := exec.Command("sh", yardTest, "sizes", "--rewrite")
			cmd.Dir = d
			cmd.Env = boxEnv(fake, tmp, "PWD="+d)
			out, code := runCmd(t, cmd)
			if got := splitLines(out); code != c.code || !slices.Equal(got, c.want) {
				t.Errorf("exit %d, output:\n%s\nwant exit %d and:\n%s", code, out, c.code, strings.Join(c.want, "\n"))
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("the script after the run differs from the one expected: got %d bytes, want %d", len(got), len(want))
			}
			now, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if now.Mode() != was.Mode() {
				t.Errorf("the script's mode is %v, was %v", now.Mode(), was.Mode())
			}
			if c.rows == nil && !now.ModTime().Equal(was.ModTime()) {
				t.Errorf("the script was written though nothing changed in its table")
			}
			if calls := fakeLog(fake, "calls"); calls != "" {
				t.Errorf("the rewrite ran:\n%s", calls)
			}
			wantEmpty(t, tmp)
		})
	}
}
