package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// kindDecl is acme's declaration with commands, as a pack of kind source
// carries it.
const kindDecl = `name: acme
about: Acme issues.
base: https://acme.test
credential: { env: ACME_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Acme-Signature, encoding: hex }
    delivery: { header: Acme-Delivery }
  bodies: unique
  normalize: [acme/normalize]
  keys: [team]
thread:
  reply: [acme/thread, reply]
  posted: [acme/thread, posted]
  read: [acme/thread, read]
  place: team
  open: [acme/thread, open]
  opened: [acme/thread, opened]
  state: [acme/thread, state]
  states: [started, review, done]
`

// heardDecl is a source that only hears: no base, so no calls.
const heardDecl = `name: heard
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Heard-Signature, encoding: hex }
    delivery: { header: Heard-Delivery }
  bodies: unique
  normalize: [heard/normalize]
  keys: [sender]
hear:
  field: sender
  by: identity
`

// kindPack is a pack of kind source: acme's declaration and the files its
// commands name.
func kindPack(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"pack.yaml":      "name: acme-pack\nkind: source\nsources:\n  acme:\n    declaration: acme.yaml\n",
		"acme.yaml":      kindDecl,
		"acme/normalize": "#!/bin/sh\necho normalize\n",
		"acme/thread":    "#!/bin/sh\necho thread\n",
	}
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A pack of kind source is checked without --depot, into the yard: the
// plan names each command, its file and the file's sha256, and installs no
// roles or scripts.
func TestPackCheckSourcePackNeedsNoDepot(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	dir := kindPack(t)
	out, err := run(t, a.packCmd(), "check", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"connector acme-pack (" + dir + "), into the yard\n",
		"\ndeclared source acme, from acme.yaml\n",
		"  its calls go to https://acme.test: ping (read)\n",
		"  command hook.normalize: acme/normalize, sha256 ",
		"  command thread.reply: acme/thread, sha256 ",
		"  would be added to the yard's sources\n",
		"  missing  env file     no env_file is set for it",
		// The programs the commands name, each once and in path order, after
		// the digest that pins them.
		"\ndigest sha256:",
		"\nruns 2 programs of the connector as you: acme/normalize, acme/thread\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "its roles and scripts would be copied") {
		t.Errorf("a pack with no roles installs none:\n%s", out)
	}
	t.Run("select paths", func(t *testing.T) {
		orig, err := os.ReadFile(filepath.Join(dir, "acme.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.WriteFile(filepath.Join(dir, "acme.yaml"), orig, 0o644); err != nil {
				t.Fatal(err)
			}
		}()
		// A name that used to be only an exact key still loads, including
		// brackets, a star, ".." and a numeric segment, and the check does
		// not fail on it. One no path walks is warned of under its source,
		// since it is read as that exact key and a typo for a path would
		// select nothing in silence; a name a path walks, "@odata.nextLink"
		// and "errors.404" among them, is not. An empty entry is the one
		// shape that never loaded.
		for _, tc := range []struct {
			path  string
			warns bool
		}{
			{"number", false}, {"head.ref", false}, {"base.repo.html_url", false}, {"@odata.nextLink", false},
			{"errors.404", false}, {"rates.2024", false}, {"head.0.ref", false},
			{"tags[]", true}, {"a..b", true}, {"star*", true},
			{".head", true}, {"head.", true}, {"head..ref", true}, {"head[0].ref", true}, {"head.*", true}, {"head[].ref", true},
		} {
			t.Run(tc.path, func(t *testing.T) {
				raw, _ := json.Marshal([]string{tc.path})
				decl := strings.Replace(kindDecl, "path: /me } }", "path: /me }, answer: { select: "+string(raw)+" } }", 1)
				if err := os.WriteFile(filepath.Join(dir, "acme.yaml"), []byte(decl), 0o644); err != nil {
					t.Fatal(err)
				}
				out, err := run(t, a.packCmd(), "check", dir)
				if err != nil {
					t.Fatalf("select %q loads: %v\n%s", tc.path, err, out)
				}
				warning := "\n  warning: answer.select \"" + tc.path + "\" of call ping is read as that exact key and not walked as a path, since a path has no empty segment, star or bracket. It keeps nothing unless the answer has a key spelled exactly that way\n"
				if got := strings.Contains(out, warning); got != tc.warns {
					t.Errorf("select %q: warned = %v, want %v:\n%s", tc.path, got, tc.warns, out)
				}
				if got := strings.Contains(out, "warning:"); got != tc.warns {
					t.Errorf("select %q: the plan has a warning = %v, want %v:\n%s", tc.path, got, tc.warns, out)
				}
			})
		}
		t.Run("empty", func(t *testing.T) {
			raw, _ := json.Marshal([]string{""})
			decl := strings.Replace(kindDecl, "path: /me } }", "path: /me }, answer: { select: "+string(raw)+" } }", 1)
			if err := os.WriteFile(filepath.Join(dir, "acme.yaml"), []byte(decl), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := run(t, a.packCmd(), "check", dir)
			if err == nil || exitCode(err) != 1 || !strings.Contains(err.Error(), "calls.ping.answer.select:") {
				t.Fatalf("empty select: %v\n%s", err, out)
			}
		})
	})

	// A call a command answers (run) brings its program as any command does:
	// the plan names it with its hash, and the file is one of those that run.
	// It may be the source's check, which loads as a request's does.
	text, err := os.ReadFile(filepath.Join(dir, "acme.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	calls := "calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"
	if !strings.Contains(string(text), calls) {
		t.Fatalf("the declaration has no calls to add one to:\n%s", text)
	}
	if err := os.WriteFile(filepath.Join(dir, "acme.yaml"), []byte(strings.Replace(string(text), calls, "check: find\n"+calls+"  find: { kind: read, run: [acme/find, search] }\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "acme", "find"), []byte("#!/bin/sh\necho find\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.packCmd(), "check", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"  its calls go to https://acme.test: ping (read), find (read)\n",
		"  command call.find.run: acme/find, sha256 ",
		"\nruns 3 programs of the connector as you: acme/find, acme/normalize, acme/thread\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan with a run call lacks %q:\n%s", want, out)
		}
	}
	// A source that only hears has no base and no calls, and its plan says
	// so rather than print an empty address.
	heard := t.TempDir()
	for name, text := range map[string]string{
		"pack.yaml":       "name: heard-pack\nkind: source\nsources:\n  heard:\n    declaration: heard.yaml\n",
		"heard.yaml":      heardDecl,
		"heard/normalize": "#!/bin/sh\necho normalize\n",
	} {
		p := filepath.Join(heard, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err = run(t, a.packCmd(), "check", heard)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	const said = "\ndeclared source heard, from heard.yaml\n  it makes no calls\n"
	if !strings.Contains(out, said) || strings.Contains(out, "its calls go to") {
		t.Errorf("the plan of a source with no base lacks %q:\n%s", said, out)
	}
}

// A pack with no flows, groups or crew is checked without --depot: the plan
// says what its lines would set on the yard's hooks, and each waits for the
// depot, whose flow it is held to once one is named. apply still takes
// --depot for it: an import goes into a depot and is recorded there.
func TestPackCheckYardWidePackNeedsNoDepot(t *testing.T) {
	t.Parallel()
	a := openApp(t, "github")
	out, err := run(t, a.packCmd(), "check", "ci-red")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"line ci-red (embedded in yardr ",
		", kind git, into no depot (--depot <depot> plans the import)\n",
		"\nwhat the events of source github say of a bead, and make\n  the line makes conclusion=failure event=workflow_run head_branch=main -> task:new\n",
		"  would add the makes line \"conclusion=failure event=workflow_run head_branch=main -> task:new\" to hook github\n",
		"the makes line \"conclusion=failure event=workflow_run head_branch=main -> task:new\" waits for the depot: its stage is held to the flow the depot follows\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("pack check lacks %q:\n%s", want, out)
		}
	}
	if out, err := run(t, a.packCmd(), "apply", "ci-red", "--yes"); err == nil || !strings.Contains(err.Error(), `required flag(s) "depot" not set`) {
		t.Errorf("apply without --depot: %v\n%s", err, out)
	}
}

// A pack of kind source refuses --depot, and a pack that names a depot's
// own requires it, saying that the pack is valid and how to name one.
func TestPackCheckHoldsDepotToThePack(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	if out, err := run(t, a.packCmd(), "check", kindPack(t), "--depot", "web"); err == nil ||
		!strings.Contains(err.Error(), "connector acme-pack: it is imported into the yard, not into a depot (drop --depot)") {
		t.Errorf("with --depot: %v\n%s", err, out)
	}
	if out, err := run(t, a.packCmd(), "check", "../../packs/starter"); err == nil ||
		!strings.Contains(err.Error(), "line starter is valid; it has flows, groups or crew") ||
		!strings.Contains(err.Error(), "name one with --depot <depot> (yardr depot list)") {
		t.Errorf("without --depot: %v\n%s", err, out)
	}
	if out, err := run(t, a.packCmd(), "apply", kindPack(t), "--depot", "web", "--yes"); err == nil ||
		!strings.Contains(err.Error(), "imported into the yard, not into a depot") {
		t.Errorf("apply with --depot: %v\n%s", err, out)
	}
}

// A pack of kind source applies into the yard with no depot named: the
// source is added, its commands' files copied, and pack list shows the
// import into the yard.
func TestPackApplySourcePack(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	requireNonInteractive(t)
	dir := kindPack(t)
	out, err := run(t, a.packCmd(), "apply", dir, "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sources := filepath.Join(a.cfg.Home, "sources", "acme")
	for _, want := range []string{
		"applied connector acme-pack to the yard: 1 created, 0 changed, 0 unchanged\n",
		"source acme is declared: 1 call under https://acme.test (yardr source show acme)\n",
		"  its commands' files are under " + sources + ", each mode 0700: acme/thread, acme/normalize\n",
		"next, for source acme: no env_file is set for it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("pack apply lacks %q:\n%s", want, out)
		}
	}
	thread := filepath.Join(sources, "acme", "thread")
	if got, err := os.ReadFile(thread); err != nil || string(got) != "#!/bin/sh\necho thread\n" {
		t.Fatalf("the copy = %q, %v", got, err)
	}
	if out, err := run(t, a.packCmd(), "list"); err != nil || !strings.Contains(out, "connector acme-pack in the yard ") {
		t.Fatalf("pack list: %v\n%s", err, out)
	}
}

// Adding is the operator's: run by anyone else, the import adds no source,
// copies no file, and ends at the record.
func TestPackApplySourcePackByAnotherSessionAddsNoSource(t *testing.T) {
	t.Parallel()
	a := openApp(t)
	a.actor = "web-builder-1"
	dir := kindPack(t)
	const refusal = "adding a source is the operator's (me), and this is web-builder-1"
	out, err := run(t, a.packCmd(), "apply", dir, "--yes")
	if err == nil || !strings.Contains(err.Error(), "only the operator (me) may record the import of acme-pack; this is web-builder-1") {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"  not added: " + refusal + "\n",
		"the source acme was not added: " + refusal + ". The rest of the import does not depend on it\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("pack apply lacks %q:\n%s", want, out)
		}
	}
	if _, err := a.st.GetSource(context.Background(), "acme"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the source was added: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.Home, "sources", "acme")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused source's files were copied: %v", err)
	}
}

// A flow pack's lines for a source the yard has nothing of are said once,
// as optional, in the plan and in the output; the import goes through
// without them, and no step calls the source "missing" or "skipped".
func TestPackApplyShowsAnUnusedSourceOnceAsOptional(t *testing.T) {
	t.Parallel()
	a := openApp(t)
	dir := t.TempDir()
	for name, text := range map[string]string{
		"pack.yaml": "name: flow-pack\n" + `flows:
  default:
    stages:
      new: { group: builders }
      merged: { end: true }
groups:
  builders: { agent: roles/builder.md }
crew:
  mate: { role: roles/mate.md }
sources:
  acme:
    as: mate
    hears:
      task: { new: started, merged: done }
`,
		"roles/builder.md": "build\n",
		"roles/mate.md":    "mate\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := run(t, a.packCmd(), "check", dir, "--depot", "web", "--crew", "mate=boss")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "  optional acme         the yard has no source acme\n") {
		t.Fatalf("the plan has no optional line for the source:\n%s", out)
	}
	if strings.Contains(out, "missing") || strings.Contains(out, "skipped") {
		t.Fatalf("the plan calls the source missing or skipped:\n%s", out)
	}
	requireNonInteractive(t)
	out, err = run(t, a.packCmd(), "apply", dir, "--depot", "web", "--yes", "--crew", "mate=boss", "--bind", "builders=claude")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "  optional acme         the yard has no source acme\n") {
		t.Fatalf("the output has no optional line for the source:\n%s", out)
	}
	if strings.Contains(out, "missing") || strings.Contains(out, "was skipped") {
		t.Fatalf("the output calls the source missing or skipped:\n%s", out)
	}
}
