package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installYard is a machine for install tests: a bin directory first
// on PATH, holding no fake-tool until an install puts one there; the
// system's directories stay after it for the shell's own tools.
func installYard(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	return bin
}

func writeProgram(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestNeedPresent(t *testing.T) {
	bin := installYard(t)
	tool := Need{Program: "fake-tool", Env: "FAKE_TOOL_BIN", Install: []string{"install-fake"}}
	if NeedPresent(tool) {
		t.Fatal("fake-tool is present on an empty PATH")
	}
	// The env path names another copy, checked first: executable there
	// is present with nothing on PATH.
	other := filepath.Join(t.TempDir(), "fake-tool")
	writeProgram(t, other, "#!/bin/sh\nexit 0\n")
	t.Setenv("FAKE_TOOL_BIN", other)
	if path, ok := NeedPath(tool); !ok || path != other {
		t.Fatalf("NeedPath = %q, %v; want the env path", path, ok)
	}
	// An env path that is no program falls back to PATH, still missing.
	writeProgram(t, other, "not a program\n")
	if err := os.Chmod(other, 0o600); err != nil {
		t.Fatal(err)
	}
	if NeedPresent(tool) {
		t.Fatal("a non-executable env path counts as present")
	}
	// On PATH it is present whichever way the env names it.
	t.Setenv("FAKE_TOOL_BIN", "")
	writeProgram(t, filepath.Join(bin, "fake-tool"), "#!/bin/sh\nexit 0\n")
	if !NeedPresent(tool) {
		t.Fatal("fake-tool on PATH is not present")
	}
	// Any entries are tried after Env and before Program: both bare names
	// on PATH and absolute executable paths, in order.
	absDir := t.TempDir()
	absNonExec := filepath.Join(absDir, "non-exec")
	writeProgram(t, absNonExec, "not executable\n")
	if err := os.Chmod(absNonExec, 0o600); err != nil {
		t.Fatal(err)
	}
	absExec := filepath.Join(absDir, "Chrome App")
	writeProgram(t, absExec, "#!/bin/sh\nexit 0\n")
	anyTool := Need{Program: "fake-tool", Env: "FAKE_ANY_BIN", Any: []string{"no-such-bin", absNonExec, absExec}}
	if path, ok := NeedPath(anyTool); !ok || path != absExec {
		t.Fatalf("NeedPath(any abs) = %q, %v; want %q", path, ok, absExec)
	}
	// A bare name earlier in Any wins over later entries and Program.
	writeProgram(t, filepath.Join(bin, "alt-tool"), "#!/bin/sh\nexit 0\n")
	anyTool.Any = []string{"alt-tool", absExec}
	if path, ok := NeedPath(anyTool); !ok || path != filepath.Join(bin, "alt-tool") {
		t.Fatalf("NeedPath(any PATH) = %q, %v; want %q", path, ok, filepath.Join(bin, "alt-tool"))
	}
	// Env still wins over Any.
	envExec := filepath.Join(absDir, "from-env")
	writeProgram(t, envExec, "#!/bin/sh\nexit 0\n")
	t.Setenv("FAKE_ANY_BIN", envExec)
	if path, ok := NeedPath(anyTool); !ok || path != envExec {
		t.Fatalf("NeedPath(env over any) = %q, %v; want %q", path, ok, envExec)
	}
	// When neither Env nor Any matches, Program on PATH is tried last.
	t.Setenv("FAKE_ANY_BIN", "")
	anyTool.Any = []string{"no-such-bin", absNonExec}
	if path, ok := NeedPath(anyTool); !ok || path != filepath.Join(bin, "fake-tool") {
		t.Fatalf("NeedPath(fallback Program) = %q, %v; want %q", path, ok, filepath.Join(bin, "fake-tool"))
	}
	// An Any entry under ~/ is read from the user's home, where an install
	// leaves a program that the PATH of the process asking does not reach:
	// nothing on PATH here, the program only in the home.
	home := t.TempDir()
	t.Setenv("HOME", home)
	homeTool := Need{Program: "home-tool", Any: []string{"~/.local/bin/home-tool"}}
	if NeedPresent(homeTool) {
		t.Fatal("a program in no home is present")
	}
	homeExec := filepath.Join(home, ".local", "bin", "home-tool")
	if err := os.MkdirAll(filepath.Dir(homeExec), 0o700); err != nil {
		t.Fatal(err)
	}
	writeProgram(t, homeExec, "not executable\n")
	if err := os.Chmod(homeExec, 0o600); err != nil {
		t.Fatal(err)
	}
	if NeedPresent(homeTool) {
		t.Fatal("a file under ~/ that is no program counts as present")
	}
	if err := os.Chmod(homeExec, 0o700); err != nil {
		t.Fatal(err)
	}
	if path, ok := NeedPath(homeTool); !ok || path != homeExec {
		t.Fatalf("NeedPath(any under ~/) = %q, %v; want %q", path, ok, homeExec)
	}
	// The home is the only place it stands: the same need with no entry for
	// it is missing, and so is the entry with no home to read it from.
	if NeedPresent(Need{Program: "home-tool"}) {
		t.Fatal("home-tool is present with no any, and its directory is on no PATH")
	}
	t.Setenv("HOME", "")
	if NeedPresent(homeTool) {
		t.Fatal("an entry under ~/ is present where there is no home")
	}
}

func TestInstallNeed(t *testing.T) {
	bin := installYard(t)
	d := &Declaration{Name: "fake", Base: "https://fake.example.com", Needs: []Need{
		{Program: "fake-tool", Env: "FAKE_TOOL_BIN", Install: []string{"install-fake"}},
	}}
	if missing := d.MissingNeeds(); len(missing) != 1 {
		t.Fatalf("missing = %+v, want fake-tool", missing)
	}
	// The install stands the program in the first directory of PATH,
	// the bin this test put there.
	install := "#!/bin/sh\nset -eu\nd=${PATH%%:*}\nprintf '#!/bin/sh\\nexit 0\\n' > \"$d/fake-tool\"\nchmod +x \"$d/fake-tool\"\n"
	argv, cleanup, err := InstallArgv(d.Needs[0], []byte(install))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := InstallNeed(context.Background(), d, d.Needs[0], argv); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(bin, "fake-tool")); err != nil {
		t.Fatalf("the install put no fake-tool in %s: %v", bin, err)
	}
	if len(d.MissingNeeds()) != 0 {
		t.Fatalf("missing after install = %+v", d.MissingNeeds())
	}
	// An install that leaves its program under the home, where this PATH
	// does not reach (what install-gws does where npm cannot write its
	// global directory), answers 0 and puts nothing the yard finds, unless
	// the need says it may stand there.
	t.Setenv("HOME", t.TempDir())
	installHome := "#!/bin/sh\nset -eu\nmkdir -p \"$HOME/.local/bin\"\nprintf '#!/bin/sh\\nexit 0\\n' > \"$HOME/.local/bin/home-tool\"\nchmod +x \"$HOME/.local/bin/home-tool\"\n"
	homed := &Declaration{Name: "fake-home", Base: "https://fake.example.com"}
	for _, tc := range []struct {
		name string
		need Need
		want string
	}{
		{"no place named", Need{Program: "home-tool", Install: []string{"install-home"}}, "still not on this machine"},
		{"the home's place named", Need{Program: "home-tool", Any: []string{"~/.local/bin/home-tool"}, Install: []string{"install-home"}}, ""},
	} {
		homeArgv, homeCleanup, err := InstallArgv(tc.need, []byte(installHome))
		if err != nil {
			t.Fatal(err)
		}
		err = InstallNeed(context.Background(), homed, tc.need, homeArgv)
		homeCleanup()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("install into ~/.local/bin, %s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	// RunInstall runs an argv directly under the given env without a shell
	// and returns stderr on failure.
	marker := filepath.Join(t.TempDir(), "run-install-ran")
	if err := RunInstall(context.Background(), "test tool install", []string{"/bin/sh", "-c", "printf '%s' \"$TEST_MARK\" > \"$1\"", "_", marker}, append(d.CommandEnv(""), "TEST_MARK=ok")); err != nil {
		t.Fatalf("RunInstall: %v", err)
	}
	got, err := os.ReadFile(marker)
	if err != nil || string(got) != "ok" {
		t.Fatalf("RunInstall marker = %q, %v; want ok", got, err)
	}
	if err := RunInstall(context.Background(), "failing install", []string{"/bin/sh", "-c", "echo bad-mirror >&2; exit 2"}, d.CommandEnv("")); err == nil || !strings.Contains(err.Error(), "bad-mirror") {
		t.Fatalf("RunInstall failure = %v, want stderr bad-mirror", err)
	}
}

func TestInstallNeedInstallsNothing(t *testing.T) {
	installYard(t)
	d := &Declaration{Name: "fake", Base: "https://fake.example.com", Needs: []Need{
		{Program: "fake-tool", Install: []string{"install-fake"}},
	}}
	argv, cleanup, err := InstallArgv(d.Needs[0], []byte("#!/bin/sh\nexit 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	err = InstallNeed(context.Background(), d, d.Needs[0], argv)
	if err == nil || !strings.Contains(err.Error(), "installed nothing") {
		t.Fatalf("InstallNeed = %v, want an installed-nothing refusal", err)
	}
}

func TestInstallNeedTimeout(t *testing.T) {
	installYard(t)
	old := InstallTimeout
	InstallTimeout = 50 * time.Millisecond
	defer func() { InstallTimeout = old }()
	d := &Declaration{Name: "fake", Base: "https://fake.example.com", Needs: []Need{
		{Program: "fake-tool", Install: []string{"install-fake"}},
	}}
	argv, cleanup, err := InstallArgv(d.Needs[0], []byte("#!/bin/sh\nexec sleep 30\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	start := time.Now()
	err = InstallNeed(context.Background(), d, d.Needs[0], argv)
	if err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("InstallNeed = %v, want a timeout", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the install ran %v against a 50ms timeout", took)
	}
}
