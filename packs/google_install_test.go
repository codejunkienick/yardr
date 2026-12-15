package packs_test

// These test install-gws, the install each google pack's declarations
// name for gws (needs). It is one copy per pack, held to one text by
// TestGoogleMintCopiesAgree, and the tests run the google-mail one on a
// PATH of its own that holds a stand-in npm and uname and little else, so
// no real npm, brew or gws is reached and a gws on this machine is not
// found.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/scripttest"
)

// fakeNPM is an npm that answers the one command the script runs, install -g
// of @googleworkspace/cli, under --prefix where it is given and into
// NPM_PREFIX where it is not. Like the real one it makes the directories it
// needs and fails with EACCES where it cannot, which is the failure the
// script is there to recover from, and it leaves a gws in the prefix's bin,
// or nothing with NPM_LEAVES=nothing. NPM_FAILS=<code> makes an install
// without --prefix fail with that code whatever the directory. It does not
// answer root -g or prefix -g, which the real one prints with a UUID-shaped
// part of the path as ***: a script that asked would show it in NPM_LOG, where
// each call is appended, as a call the test does not expect.
const fakeNPM = `echo "$*" >> "$NPM_LOG"
[ "$1 $2" = "install -g" ] || { echo "stand-in npm: takes install -g, not $*" >&2; exit 2; }
shift 2
prefix=$NPM_PREFIX
if [ "$1" = --prefix ]; then
  prefix=$2
  shift 2
elif [ -n "${NPM_FAILS:-}" ]; then
  echo "npm error code $NPM_FAILS" >&2
  exit 1
fi
[ "$1" = @googleworkspace/cli ] || { echo "stand-in npm: installs @googleworkspace/cli, not $*" >&2; exit 2; }
mkdir -p "$prefix/lib/node_modules/@googleworkspace/cli" "$prefix/bin" 2>/dev/null || { echo "npm error code EACCES" >&2; exit 243; }
if [ "${NPM_LEAVES:-gws}" != nothing ]; then
  printf '#!/bin/sh\n' > "$prefix/bin/gws"
  chmod 755 "$prefix/bin/gws"
fi
echo "added 1 package"
`

// Where npm refuses to write its global directory, gws is installed under
// ~/.local, where google-mint looks, and the install is finished though that
// directory is not on PATH; where npm can write it, the install is the global
// one it always was, whatever the prefix is called. A gws on PATH or in
// ~/.local/bin is there already, and no npm runs.
func TestGoogleInstallGws(t *testing.T) {
	const pkg = "@googleworkspace/cli"
	global := []string{"install -g " + pkg}
	retried := []string{"install -g " + pkg, "install -g --prefix {home}/.local " + pkg}
	for _, tc := range []struct {
		name   string
		system string   // what uname -s says: Linux where empty
		prefix string   // the global prefix: open (the user's), shut (root's) or modules (root's, with lib/node_modules and bin the user's)
		uuid   bool     // the prefix is named like a UUID, which npm prints as ***, in a directory that allows what it does not and the reverse
		fails  string   // npm's code for an install without --prefix that fails whatever the directory
		have   string   // a gws there already: path or home
		npm    string   // none (no npm) or leaves-nothing (an install that leaves no gws); the stand-in as it is where empty
		noHome bool     // HOME is empty
		calls  []string // the npm commands the script runs, in order, with {home} filled in
		lands  string   // where gws is afterwards, the prefix's bin or ~/.local/bin and never both; empty where it is in neither
		says   []string // what the output holds, where the script fails
	}{
		{name: "a prefix the user can write installs there as it always has",
			prefix: "open", calls: global, lands: "{prefix}/bin/gws"},
		{name: "a prefix the user cannot write installs under ~/.local",
			prefix: "shut", calls: retried, lands: "{home}/.local/bin/gws"},
		{name: "the same on macOS where brew is not there",
			system: "Darwin", prefix: "shut", calls: retried, lands: "{home}/.local/bin/gws"},
		{name: "a modules directory the user owns in a prefix they do not installs there",
			prefix: "modules", calls: global, lands: "{prefix}/bin/gws"},
		{name: "a read-only file system is refused the same way",
			prefix: "open", fails: "EROFS", calls: retried, lands: "{home}/.local/bin/gws"},
		{name: "an operation not permitted is refused the same way",
			prefix: "open", fails: "EPERM", calls: retried, lands: "{home}/.local/bin/gws"},
		{name: "a failure that is no refusal to write is npm's and is not tried again",
			prefix: "open", fails: "ENOTFOUND", calls: global, says: []string{"npm error code ENOTFOUND"}},
		{name: "a prefix the user can write, named like a UUID in a directory they cannot, installs there",
			prefix: "open", uuid: true, calls: global, lands: "{prefix}/bin/gws"},
		{name: "a prefix the user cannot write, named like a UUID in a directory they can, installs under ~/.local",
			prefix: "shut", uuid: true, calls: retried, lands: "{home}/.local/bin/gws"},
		{name: "gws on PATH is there already",
			prefix: "open", have: "path"},
		{name: "gws in ~/.local/bin is there already",
			prefix: "open", have: "home", lands: "{home}/.local/bin/gws"},
		{name: "no npm",
			prefix: "open", npm: "none", says: []string{"install-gws: needs npm to install @googleworkspace/cli (or install a release binary from github.com/googleworkspace/cli)"}},
		{name: "an install that leaves no gws fails naming both places",
			prefix: "shut", npm: "leaves-nothing", calls: retried,
			says: []string{"install-gws: gws is still not on PATH or in ~/.local/bin after the install"}},
		{name: "no HOME to install under is refused by name, with what npm said",
			prefix: "shut", noHome: true, calls: global,
			says: []string{"npm error code EACCES", "install-gws: npm cannot write its global directory, and HOME is not set to install under ~/.local instead"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (tc.prefix != "open" || tc.uuid) && os.Geteuid() == 0 {
				t.Skip("root writes into a directory made read-only")
			}
			home := t.TempDir()
			parent := t.TempDir()
			name := "prefix"
			if tc.uuid {
				name = "123e4567-e89b-12d3-a456-426614174000"
			}
			prefix := filepath.Join(parent, name)
			if err := os.Mkdir(prefix, 0o755); err != nil {
				t.Fatal(err)
			}
			switch tc.prefix {
			case "shut":
				readOnly(t, prefix)
			case "modules":
				// What npm's own advice for EACCES leaves: the system's prefix, and
				// the two directories a global install writes the user's.
				for _, dir := range []string{filepath.Join(prefix, "lib", "node_modules"), filepath.Join(prefix, "bin")} {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				readOnly(t, prefix, filepath.Join(prefix, "lib"))
			}
			if tc.uuid && tc.prefix == "open" {
				readOnly(t, parent)
			}

			// The install runs on a PATH of its own: the stand-ins, the two
			// base tools the stand-in npm runs, the prefix's bin, where a
			// system's global bin directory is on PATH, and a gws for the one row
			// that has it there.
			bin, onPath := t.TempDir(), t.TempDir()
			system := tc.system
			if system == "" {
				system = "Linux"
			}
			scripttest.Write(t, filepath.Join(bin, "uname"), "echo "+system+"\n")
			if tc.npm != "none" {
				scripttest.Write(t, filepath.Join(bin, "npm"), fakeNPM)
			}
			for _, tool := range []string{"mkdir", "chmod"} {
				real, err := exec.LookPath(tool)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, filepath.Join(bin, tool)); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.have {
			case "path":
				scripttest.Write(t, filepath.Join(onPath, "gws"), "exit 0\n")
			case "home":
				if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755); err != nil {
					t.Fatal(err)
				}
				scripttest.Write(t, filepath.Join(home, ".local", "bin", "gws"), "exit 0\n")
			}

			log := filepath.Join(t.TempDir(), "npm.log")
			homeVar := "HOME=" + home
			if tc.noHome {
				homeVar = "HOME="
			}
			env := []string{
				"PATH=" + strings.Join([]string{bin, filepath.Join(prefix, "bin"), onPath}, string(os.PathListSeparator)),
				homeVar, "NPM_PREFIX=" + prefix, "NPM_LOG=" + log, "NPM_FAILS=" + tc.fails,
			}
			if tc.npm == "leaves-nothing" {
				env = append(env, "NPM_LEAVES=nothing")
			}
			fill := strings.NewReplacer("{home}", home, "{prefix}", prefix).Replace

			cmd := exec.Command("./google-mail/install-gws")
			cmd.Env = env
			raw, err := cmd.CombinedOutput()
			out := string(raw)
			if len(tc.says) == 0 {
				// Where an install ran, what npm said of it is passed on.
				want := ""
				if len(tc.calls) > 0 {
					want = "added 1 package\n"
				}
				if err != nil || out != want {
					t.Fatalf("install-gws: %v, output %q; want it to succeed and say %q", err, out, want)
				}
			} else {
				if err == nil {
					t.Fatalf("install-gws succeeded, output %q; want it to fail", out)
				}
				for _, says := range tc.says {
					if !strings.Contains(out, says+"\n") {
						t.Errorf("install-gws output %q; want it to say %q", out, says)
					}
				}
			}

			var calls []string
			if raw, err := os.ReadFile(log); err == nil {
				calls = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			}
			var want []string
			for _, c := range tc.calls {
				want = append(want, fill(c))
			}
			if strings.Join(calls, "\n") != strings.Join(want, "\n") {
				t.Errorf("npm was run as %q, want %q", calls, want)
			}
			for _, place := range []string{prefix + "/bin/gws", home + "/.local/bin/gws"} {
				info, err := os.Stat(place)
				if place == fill(tc.lands) {
					if err != nil || info.Mode().Perm()&0o111 == 0 {
						t.Errorf("%s: %v, %v; want a gws to run there", place, info, err)
					}
				} else if err == nil {
					t.Errorf("%s exists: gws is to be at %q alone", place, fill(tc.lands))
				}
			}
		})
	}
}

// readOnly makes dirs read-only, and puts them back as the test ends so
// that the temporary directory above them can be removed.
func readOnly(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
}
