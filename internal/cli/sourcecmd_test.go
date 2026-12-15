package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestSourceParamLineDefault(t *testing.T) {
	t.Parallel()
	got := paramLine(source.Param{Name: "notify", Type: "bool", Optional: true, Default: json.RawMessage("false")})
	if got != "notify  bool  default false" {
		t.Fatalf("paramLine = %q, want the typed default", got)
	}
}

// A file parameter's bound is in bytes, not characters.
func TestSourceParamLineFileMax(t *testing.T) {
	t.Parallel()
	got := paramLine(source.Param{Name: "path", Type: "file", Max: 52428800})
	if got != "path  file  at most 52428800 bytes" {
		t.Fatalf("paramLine = %q", got)
	}
}

func TestSourceOutputUsesCommandWriter(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	if _, err := run(t, a.sourceCmd(), "add", "testdata/pushover.yaml"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "show", args: []string{"show", "pushover"}, want: "pushover  https://api.pushover.net/1"},
		{name: "list", args: []string{"list"}, want: "pushover"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := run(t, a.sourceCmd(), tc.args...)
			if err != nil {
				t.Fatalf("%s: %v\n%s", tc.name, err, got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%s wrote %q, want it to contain %q", tc.name, got, tc.want)
			}
		})
	}
}

// testdata/pushover.yaml is the file of the design (yardr-1481), whole. It
// is added, shown, listed and removed, and nothing is sent: it names no
// check call.
func TestSourceAddShowRemove(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo", env: map[string]string{"YARDR_HOME": t.TempDir()}}
	hookOnly := filepath.Join(t.TempDir(), "mail.yaml")
	if err := os.WriteFile(hookOnly, []byte(`name: mail
hook:
  verify: { scheme: secret, signature: { header: Mail-Secret } }
  bodies: unique
  normalize: [normalize]
  keys: [sender]
hear:
  field: sender
  by: identity
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(hookOnly), "normalize"), []byte("#!/bin/sh\ncat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", hookOnly); err != nil {
		t.Fatalf("source add for hook-only identity hearing: %v", err)
	}
	if out, err := run(t, a.sourceCmd(), "show", "mail"); err != nil ||
		!strings.Contains(out, "hear: keeps a delivery whose sender is some user's identity in mail") {
		t.Fatalf("source show for hook-only identity hearing: %q %v", out, err)
	}
	out, err := run(t, a.sourceCmd(), "add", "testdata/pushover.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"source pushover saved: 1 call under https://api.pushover.net/1",
		"notify: the call message tells a user, at the PUSHOVER_USER of their env_file (yardr user set <name> notify=pushover)",
		"next: yardr source key pushover gives PUSHOVER_TOKEN, or yardr source set pushover env_file=<file> names a file the operator keeps themselves",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("add printed no %q:\n%s", want, out)
		}
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"pushover  https://api.pushover.net/1",
		"A push to a person's phone through Pushover.",
		"credential: PUSHOVER_TOKEN is not set up: yardr source key pushover gives PUSHOVER_TOKEN, or yardr source set pushover env_file=<file> names a file the operator keeps themselves; an agent asks from its pane: yardr bead ask <bead> - --secret pushover, with the question and where to get it on stdin",
		"check: the file names no call for it",
		"call message  update  POST /messages.json  One push to one person",
		"user  string  matching ^[A-Za-z0-9]{30}$",
		"link  string  at most 512 characters  optional",
		"notify: the call message tells a user, at the PUSHOVER_USER of their env_file",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("show printed no %q:\n%s", want, out)
		}
	}
	// A call that names the error paths a refusal keeps says so beside
	// its answers line. Its select holds a path and a name no path walks,
	// "head.*": the add saves the source and warns of that one, in its text
	// and in the changes --json carries, and not of the path.
	errDecl := "name: err\nbase: https://err.example.com\ncalls:\n" +
		"  get: { kind: read, request: { method: GET, path: /v1/get }, answer: { select: [id, name, head.ref, \"head.*\"], errors: [error.message, error.status] } }\n"
	errFile := filepath.Join(t.TempDir(), "err.yaml")
	if err := os.WriteFile(errFile, []byte(errDecl), 0o644); err != nil {
		t.Fatal(err)
	}
	const warned = `answer.select "head.*" of call get is read as that exact key and not walked as a path, since a path has no empty segment, star or bracket. It keeps nothing unless the answer has a key spelled exactly that way`
	if out, err = run(t, a.sourceCmd(), "add", errFile); err != nil ||
		!strings.Contains(out, "\n  warning: "+warned+"\n") || strings.Count(out, "warning:") != 1 {
		t.Fatalf("add of a select no path walks = %q, %v", out, err)
	}
	a.json = true
	out, err = run(t, a.sourceCmd(), "add", errFile)
	a.json = false
	var added struct {
		Changes []string `json:"changes"`
	}
	if err != nil || json.Unmarshal([]byte(out), &added) != nil || !strings.Contains(strings.Join(added.Changes, "\n"), "warning: "+warned) {
		t.Fatalf("add --json of a select no path walks = %q, %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "show", "err"); err != nil ||
		!strings.Contains(out, "    answers id, name, head.ref, head.*\n") || !strings.Contains(out, "    refusals keep error.message, error.status\n") {
		t.Fatalf("show of a call with errors = %q, %v", out, err)
	}
	if _, err := run(t, a.sourceCmd(), "rm", "err"); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "list"); err != nil || !strings.Contains(out, "message (update)") || !strings.Contains(out, "PUSHOVER_TOKEN in no env_file yet") {
		t.Fatalf("list: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "check", "pushover"); err == nil || !strings.Contains(err.Error(), "PUSHOVER_TOKEN is not set up") {
		t.Fatalf("check without an env_file: %q %v", out, err)
	}
	env := envFile(t, "PUSHOVER_TOKEN=tok-of-the-yard\n", 0o600)
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "env_file="+env); err != nil || !strings.Contains(out, "source pushover: PUSHOVER_TOKEN is set in "+env) {
		t.Fatalf("set: %q %v", out, err)
	}
	decl, err := os.ReadFile("testdata/pushover.yaml")
	if err != nil {
		t.Fatal(err)
	}
	withBases := strings.Replace(string(decl), "base: https://api.pushover.net/1\n",
		"base: https://api.pushover.net/1\nbases:\n  us: https://api.pushover.net/1\n  eu: https://eu.api.pushover.net/1\n", 1)
	if withBases == string(decl) {
		t.Fatal("the test adds no region bases")
	}
	baseFile := filepath.Join(t.TempDir(), "pushover.yaml")
	if err := os.WriteFile(baseFile, []byte(withBases), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", baseFile); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "base=xx"); err == nil || !strings.Contains(err.Error(), "(it has: eu, us)") {
		t.Fatalf("set base=xx: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "set", "pushover", "base=eu")
	if err != nil || !strings.Contains(out, "source pushover: calls go to https://eu.api.pushover.net/1 (base eu)") {
		t.Fatalf("set base=eu: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://eu.api.pushover.net/1 (base eu)") || !strings.Contains(out, "bases: eu https://eu.api.pushover.net/1, us https://api.pushover.net/1") {
		t.Fatalf("show with region base: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "list"); err != nil || !strings.Contains(out, "https://eu.api.pushover.net/1 (base eu)") {
		t.Fatalf("list with region base: %q %v", out, err)
	}
	if _, err := st.PutSource(context.Background(), "pushover.yaml", string(decl), "jo"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://api.pushover.net/1\n") || strings.Contains(out, "(base eu)") {
		t.Fatalf("show after the declaration drops eu: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "base="); err != nil || !strings.Contains(out, "source pushover: calls go to https://api.pushover.net/1\n") {
		t.Fatalf("clear region base: %q %v", out, err)
	}
	// A declaration that names a template lets the operator type the host
	// of a server of their own: its calls go there, the two settings
	// replace each other, and one that no longer names a template sends the
	// calls to its base again.
	hosted := strings.Replace(string(decl), "base: https://api.pushover.net/1\n", "base: https://api.pushover.net/1\nbase_template: https://{host}/api/1\n", 1)
	if hosted == string(decl) {
		t.Fatal("the test adds no template")
	}
	hostFile := filepath.Join(t.TempDir(), "pushover.yaml")
	if err := os.WriteFile(hostFile, []byte(hosted), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", hostFile); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "show", "pushover"); err != nil ||
		!strings.Contains(out, "host: none set; yardr source set pushover host=<host> sends the calls to https://<host>/api/1 for a server of your own") {
		t.Fatalf("show with a template and no host: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "host=user@evil.example"); err == nil || !strings.Contains(err.Error(), "the address it makes has a user or password in it") {
		t.Fatalf("set host=user@evil.example: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "set", "pushover", "host=192.168.1.20:8443")
	if err != nil || !strings.Contains(out, "source pushover: calls go to https://192.168.1.20:8443/api/1 (host 192.168.1.20:8443)") {
		t.Fatalf("set host: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://192.168.1.20:8443/api/1 (host 192.168.1.20:8443)") ||
		!strings.Contains(out, "host: 192.168.1.20:8443, which fills https://<host>/api/1") {
		t.Fatalf("show with a host: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "list"); err != nil || !strings.Contains(out, "https://192.168.1.20:8443/api/1 (host 192.168.1.20:8443)") {
		t.Fatalf("list with a host: %q %v", out, err)
	}
	if _, err := st.PutSource(context.Background(), "pushover.yaml", string(decl), "jo"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://api.pushover.net/1\n") || strings.Contains(out, "(host") {
		t.Fatalf("show after the declaration drops its template: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "host="); err != nil || !strings.Contains(out, "source pushover: calls go to https://api.pushover.net/1\n") {
		t.Fatalf("clear host: %q %v", out, err)
	}
	// A declaration that names a path template lets the operator type the
	// site its calls are scoped to: its calls go to the filled segment, the
	// three settings replace each other, and one that no longer names a
	// path template sends the calls to its base again.
	sited := strings.Replace(string(decl), "base: https://api.pushover.net/1\n", "base: https://api.pushover.net/1\npath_template: https://api.pushover.net/ex/{site}/1\n", 1)
	if sited == string(decl) {
		t.Fatal("the test adds no path template")
	}
	siteFile := filepath.Join(t.TempDir(), "pushover.yaml")
	if err := os.WriteFile(siteFile, []byte(sited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", siteFile); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "show", "pushover"); err != nil ||
		!strings.Contains(out, "site: none set; yardr source set pushover site=<site> sends the calls to https://api.pushover.net/ex/<site>/1 for a site of your own") {
		t.Fatalf("show with a path template and no site: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "site=cloud-1/extra"); err == nil || !strings.Contains(err.Error(), "a site is one path segment") {
		t.Fatalf("set site=cloud-1/extra: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "set", "pushover", "site=cloud-1")
	if err != nil || !strings.Contains(out, "source pushover: calls go to https://api.pushover.net/ex/cloud-1/1 (site cloud-1)") {
		t.Fatalf("set site: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://api.pushover.net/ex/cloud-1/1 (site cloud-1)") ||
		!strings.Contains(out, "site: cloud-1, which fills https://api.pushover.net/ex/<site>/1") {
		t.Fatalf("show with a site: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "list"); err != nil || !strings.Contains(out, "https://api.pushover.net/ex/cloud-1/1 (site cloud-1)") {
		t.Fatalf("list with a site: %q %v", out, err)
	}
	if _, err := st.PutSource(context.Background(), "pushover.yaml", string(decl), "jo"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "show", "pushover")
	if err != nil || !strings.Contains(out, "pushover  https://api.pushover.net/1\n") || strings.Contains(out, "(site") {
		t.Fatalf("show after the declaration drops its path template: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "site="); err != nil || !strings.Contains(out, "source pushover: calls go to https://api.pushover.net/1\n") {
		t.Fatalf("clear site: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "check", "pushover")
	if err != nil || !strings.Contains(out, "names no check call") || !strings.Contains(out, "nothing was sent") || strings.Contains(out, "tok-of-the-yard") {
		t.Fatalf("check of a source without a check call: %q %v", out, err)
	}
	// The file again, changed: the source keeps its env_file, and what
	// changed of its calls is said.
	text, _ := os.ReadFile("testdata/pushover.yaml")
	changed := filepath.Join(t.TempDir(), "pushover.yaml")
	if err := os.WriteFile(changed, []byte(strings.Replace(string(text), "path: /messages.json", "path: /messages2.json", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "add", changed); err != nil || !strings.Contains(out, "changed call message (update): POST /messages2.json, was (update) POST /messages.json") || strings.Contains(out, "next:") {
		t.Fatalf("add again: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "set", "pushover", "env_file="); err != nil || !strings.Contains(out, "no env_file") {
		t.Fatalf("set to nothing: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "rm", "pushover"); err != nil || !strings.Contains(out, "pushover: removed") {
		t.Fatalf("rm: %q %v", out, err)
	}
	if _, err = run(t, a.sourceCmd(), "show", "pushover"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("show after rm: %v", err)
	}
}

// A source whose credential is the address (credential.url) has no base to
// print, and the commands say where its calls go in words instead: the
// variable the address is in, never the address, which no file holds. A
// replacement that gives it a base, or takes the base away, says what
// the calls went to before.
func TestSourceAddShowListOfACredentialThatIsTheAddress(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	const address = `name: hook
about: A webhook.
credential:
  env: HOOK_URL
  url: true
calls:
  send: { kind: update, params: { text: { type: string, max: 100 } }, request: { method: POST, body: { text: "{text}" } } }
`
	const based = `name: hook
about: A webhook.
base: https://hooks.example.com/x
credential:
  env: HOOK_URL
  header: "X-Hook: {credential}"
calls:
  send: { kind: update, params: { text: { type: string, max: 100 } }, request: { method: POST, path: /send, body: { text: "{text}" } } }
`
	write := func(text string) string {
		f := filepath.Join(t.TempDir(), "hook.yaml")
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	out, err := run(t, a.sourceCmd(), "add", write(address))
	if err != nil || !strings.Contains(out, "source hook saved: 1 call under the URL in HOOK_URL") ||
		!strings.Contains(out, "next: yardr source key hook gives HOOK_URL") {
		t.Fatalf("add: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "show", "hook")
	if err != nil || !strings.Contains(out, "hook  the URL in HOOK_URL\n") || !strings.Contains(out, "call send  update  POST /\n") ||
		!strings.Contains(out, "credential: HOOK_URL is not set up") {
		t.Fatalf("show: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "list")
	if err != nil || !strings.Contains(out, "the URL in HOOK_URL") || !strings.Contains(out, "send (update)") {
		t.Fatalf("list: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "add", write(based))
	if err != nil || !strings.Contains(out, "source hook saved: 1 call under https://hooks.example.com/x") || !strings.Contains(out, "base was the URL in HOOK_URL") {
		t.Fatalf("add with a base: %q %v", out, err)
	}
	out, err = run(t, a.sourceCmd(), "add", write(address))
	if err != nil || !strings.Contains(out, "base was https://hooks.example.com/x") {
		t.Fatalf("add without one: %q %v", out, err)
	}
}

// source show of a source no call of which is granted, whose key a crew
// member holds, says the file is not set and nothing needs it — not the
// command that sets it. Only its check call wants the source's own file.
func TestSourceShowEnvFileACrewMemberHolds(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	if _, err := run(t, a.sourceCmd(), "add", "testdata/pushover.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(context.Background(), store.CrewMember{Name: "boss", Runner: "herdr",
		Config: map[string]any{"kind": "claude", "env_file": envFile(t, "PUSHOVER_TOKEN=tok-of-boss\n", 0o600)}}, "jo"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "show", "pushover")
	if err != nil {
		t.Fatal(err)
	}
	if want := "  credential: none set: nobody is granted a call of pushover, and crew member boss holds PUSHOVER_TOKEN\n"; !strings.Contains(out, want) {
		t.Fatalf("show lacks %q:\n%s", want, out)
	}
	if strings.Contains(out, "tok-of-boss") {
		t.Fatalf("show prints a secret:\n%s", out)
	}
}

func TestSourceShowKeepsEnvFileNeedForNotifiedUser(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	if _, err := run(t, a.sourceCmd(), "add", "testdata/pushover.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(context.Background(), store.CrewMember{Name: "boss", Runner: "herdr",
		Config: map[string]any{"kind": "claude", "env_file": envFile(t, "PUSHOVER_TOKEN=tok-of-boss\n", 0o600)}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUser(context.Background(), "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetUser(context.Background(), "ada", map[string]string{store.UserNotify: "pushover", store.UserEnvFile: "/home/ada/ada.env"}, "ada"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "show", "pushover")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  credential: PUSHOVER_TOKEN is not set up: yardr source key pushover gives PUSHOVER_TOKEN") {
		t.Fatalf("show hid the source credential needed for user notifications:\n%s", out)
	}
}

// source show of a source that hears every told user says so: the hear
// line names the envelope field and the address, and that anything else is
// dropped after verification.
func TestSourceShowHearEveryToldUser(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	text, _ := os.ReadFile("testdata/pushover.yaml")
	file := filepath.Join(t.TempDir(), "pushover.yaml")
	heard := string(text) + "hook:\n" +
		"  verify:\n    scheme: secret\n    signature: { header: P-Secret }\n" +
		"  bodies: unique\n  normalize: [/bin/true]\n  keys: [chat]\n" +
		"hear:\n  field: chat\n  address: { env: PUSHOVER_USER }\n"
	if err := os.WriteFile(file, []byte(heard), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "show", "pushover")
	if err != nil {
		t.Fatal(err)
	}
	if want := "  hear: keeps a delivery whose chat is the PUSHOVER_USER of a user's env_file; anything else is dropped after verification\n"; !strings.Contains(out, want) {
		t.Fatalf("show lacks %q:\n%s", want, out)
	}
}

func envFile(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "source.env")
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f, mode); err != nil { // past the umask
		t.Fatal(err)
	}
	return f
}

// A file that is refused is refused with its line and key, and nothing is
// kept: here the credential in a path.
func TestSourceAddRefuses(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	text, _ := os.ReadFile("testdata/pushover.yaml")
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte(strings.Replace(string(text), "path: /messages.json", `path: "/messages/{credential}.json"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, a.sourceCmd(), "add", bad)
	if err == nil || !strings.Contains(err.Error(), bad+":17: calls.message.request.path: {credential} in a path") {
		t.Fatalf("err = %v", err)
	}
	if all, _ := st.Sources(context.Background()); len(all) != 0 {
		t.Fatalf("a refused file was kept: %+v", all)
	}
}

// unloggedStore is a yard that refuses to log a check, as the socket does for
// the pane of an agent (rpc.Access).
type unloggedStore struct{ store.API }

func (unloggedStore) SourceChecked(context.Context, string, string, int, time.Duration, string, string) error {
	return errors.New("SourceChecked is the operator's alone; this is a bead's agent")
}

const checkedSource = `name: crm
base: BASE/api
credential: { env: CRM_TOKEN, header: "Authorization: Bearer {credential}" }
check: ping
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`

// source check makes the one call the file names against a stand-in on the
// loopback and reports its status. The credential is read from the env_file
// for it and is in nothing the command prints and in no event.
func TestSourceCheck(t *testing.T) {
	t.Parallel()
	const token = "tok-9c41-not-to-be-seen"
	// The stand-in's handler runs on a goroutine of its own. What it did for a
	// request it answered reaches the test by the bytes it sent back, but a
	// service that drops the connection sends none, so what the two share is
	// atomic.
	var hits, status atomic.Int32
	var drop atomic.Bool
	var location, auth atomic.Value
	status.Store(200)
	location.Store("")
	auth.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		if drop.Load() {
			// A service that answers nothing: the connection ends.
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		if loc := location.Load().(string); loc != "" {
			w.Header().Set("Location", loc)
		}
		code := int(status.Load())
		w.WriteHeader(code)
		if r.URL.Path == "/api/me" && code == 200 {
			io.WriteString(w, `{"id":"app-1"}`)
		}
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	if err := os.WriteFile(file, []byte(strings.Replace(checkedSource, "BASE", srv.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}

	// An env_file open to others, and one that does not set the name, are
	// refused when they are set.
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+envFile(t, "CRM_TOKEN="+token+"\n", 0o644)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("an env_file of mode 0644: %v", err)
	}
	other := envFile(t, "OTHER="+token+"\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+other); err == nil || !strings.Contains(err.Error(), "env_file "+other+" does not set CRM_TOKEN") {
		t.Fatalf("an env_file without the name: %v", err)
	}
	if _, err := run(t, a.sourceCmd(), "set", "crm", "token="+token); err == nil || !strings.Contains(err.Error(), "want env_file=<file>") {
		t.Fatalf("a setting a source does not have: %v", err)
	}
	env := envFile(t, "# the yard's\nCRM_TOKEN="+token+"\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+env); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "check", "crm")
	if err != nil || !strings.Contains(out, "crm: check call ping (GET /me): 200 in ") || !strings.Contains(out, "14 bytes") {
		t.Fatalf("check: %q %v", out, err)
	}
	if hits.Load() != 1 || auth.Load() != "Bearer "+token {
		t.Fatalf("the stand-in was called %d times, with Authorization %q", hits.Load(), auth.Load())
	}
	said := out

	status.Store(401)
	_, err = run(t, a.sourceCmd(), "check", "crm")
	if err == nil || !strings.Contains(err.Error(), "the check call ping (GET /me) was answered 401: the service does not take what CRM_TOKEN is set to") {
		t.Fatalf("a 401: %v", err)
	}
	said += err.Error()

	status.Store(302)
	location.Store("http://127.0.0.1:1/elsewhere")
	_, err = run(t, a.sourceCmd(), "check", "crm")
	if err == nil || !strings.Contains(err.Error(), "answered 302, a redirect to 127.0.0.1:1: yardr follows none") {
		t.Fatalf("a redirect: %v", err)
	}
	said += err.Error()
	if hits.Load() != 3 {
		t.Fatalf("the stand-in was called %d times, want 3: one call per check", hits.Load())
	}

	// The file is read at each call: gone, the check says so and sends
	// nothing.
	if err := os.Remove(env); err != nil {
		t.Fatal(err)
	}
	if _, err = run(t, a.sourceCmd(), "check", "crm"); err == nil || !strings.Contains(err.Error(), "source crm: env_file "+env) || hits.Load() != 3 {
		t.Fatalf("with the env_file gone: %v (%d calls)", err, hits.Load())
	}

	// The credential was given for this stand-in's host. A declaration that
	// names another base, as a pack applied again brings back, holds the
	// check: nothing is sent to either host, and the refusal says both and
	// how to go on. With the declaration restored the check goes on, with no
	// credential given again.
	if err := os.WriteFile(env, []byte("CRM_TOKEN="+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var placeholderHits atomic.Int32
	placeholder := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { placeholderHits.Add(1) }))
	defer placeholder.Close()
	moved := filepath.Join(t.TempDir(), "moved.yaml")
	if err := os.WriteFile(moved, []byte(strings.Replace(checkedSource, "BASE", placeholder.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", moved); err != nil {
		t.Fatal(err)
	}
	status.Store(200)
	location.Store("")
	_, err = run(t, a.sourceCmd(), "check", "crm")
	for _, want := range []string{"source crm: its credential was given for " + srv.URL, "the source's calls go to " + placeholder.URL + " now", "yardr source key crm"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("with another base declared: %v; want it to say %q", err, want)
		}
	}
	if hits.Load() != 3 || placeholderHits.Load() != 0 {
		t.Fatalf("with another base declared: %d requests reached the host it was given for (was 3) and %d the other", hits.Load(), placeholderHits.Load())
	}
	said += err.Error()
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, a.sourceCmd(), "check", "crm"); err != nil || !strings.Contains(out, "crm: check call ping (GET /me): 200 in ") || hits.Load() != 4 || auth.Load() != "Bearer "+token {
		t.Fatalf("with the declaration restored: %q %v (%d calls, Authorization %q)", out, err, hits.Load(), auth.Load())
	}

	// A service that never answers: the check was sent, and fails.
	drop.Store(true)
	if _, err = run(t, a.sourceCmd(), "check", "crm"); err == nil || hits.Load() != 5 {
		t.Fatalf("a check that got no answer: %v (%d calls)", err, hits.Load())
	}

	// A yard that will not log the check, as it will not for the pane of an
	// agent, still has it made and its result printed: the command says on
	// stderr that it was not logged, and logs none.
	drop.Store(false)
	var warned strings.Builder
	unlogged := (&app{st: unloggedStore{st}, actor: "jo"}).sourceCmd()
	unlogged.SetErr(&warned)
	if out, err := run(t, unlogged, "check", "crm"); err != nil || !strings.Contains(out, "crm: check call ping (GET /me): 200 in ") || hits.Load() != 6 ||
		warned.String() != "crm: the check was not logged: SourceChecked is the operator's alone; this is a bead's agent\n" {
		t.Fatalf("a check the yard would not log: %q %v (%d calls), stderr %q", out, err, hits.Load(), warned.String())
	}

	evs, err := st.EventsSince(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Each check the service answered, whatever it said, is one source_call
	// event: the source, its check call, the status and who ran it. The
	// checks that sent nothing (the file gone, the credential held back), the
	// redirect that no check follows and the one that got no answer left none.
	var answers []string
	for _, e := range evs {
		if e.Kind == "source_call" {
			answers = append(answers, fmt.Sprintf("%v %v %v by %v", e.Data["source"], e.Data["call"], e.Data["status"], e.Data["by"]))
		}
	}
	if want := "crm ping 200 by jo; crm ping 401 by jo; crm ping 200 by jo"; strings.Join(answers, "; ") != want {
		t.Fatalf("the source_call events of the checks are %q, want %q", strings.Join(answers, "; "), want)
	}
	raw, _ := json.Marshal(evs)
	src, _ := st.GetSource(context.Background(), "crm")
	rec, _ := json.Marshal(src)
	for what, text := range map[string]string{"what the command printed": said, "the events": string(raw), "the source's record": string(rec)} {
		if strings.Contains(text, token) {
			t.Fatalf("%s has the credential in it: %s", what, text)
		}
	}
	if !strings.Contains(string(raw), `"env_file":"`+env+`"`) {
		t.Fatalf("source_set does not say which file: %s", raw)
	}
	t.Run("run check", sourceCheckRun)
}

// A source whose calls are answered by commands: its check is one of them.
const checkedRunSource = `name: mail
base: http://127.0.0.1:1143
credential: { env: MAIL_PASSWORD }
check: whoami
calls:
  whoami:
    kind: read
    run: [mail/probe]
    answer: { select: [account, folders] }
`

// A check call that names run is answered by its command, run from the copy
// of its program under the home with the credential in its environment: the
// status line and the selected fields are a request's, a refusal is an error
// in the program's own words, and the credential, the source's or a user's
// with --as, is in none of what is printed.
func sourceCheckRun(t *testing.T) {
	t.Parallel()
	const password, adaPassword = "pw-71d3-not-to-be-seen", "pw-ada-not-to-be-seen"
	home := newHomeDir(t)
	st := storetest.New(t)
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	a := testApp(t, st, home)
	a.actor = "jo"
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "mail"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The program works in the home, where it leaves what it was handed.
	probe := "#!/bin/sh\ncat > probe-stdin\nenv > probe-environment\n" +
		"if [ -f probe-refuse ]; then echo \"login refused for $MAIL_PASSWORD\" >&2; exit 1; fi\n" +
		"printf '{\"account\":\"ada@example.com\",\"folders\":3,\"private\":\"not selected\"}'\n"
	if err := os.WriteFile(filepath.Join(dir, "mail", "probe"), []byte(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "mail.yaml")
	if err := os.WriteFile(file, []byte(checkedRunSource), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", "mail"))
	if _, err := run(t, a.sourceCmd(), "set", "mail", "env_file="+envFile(t, "MAIL_PASSWORD="+password+"\n", 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.KeyUserCredential(ctx, "ada", "mail", map[string]string{"MAIL_PASSWORD": adaPassword}, "ada"); err != nil {
		t.Fatal(err)
	}
	handed := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	out, err := run(t, a.sourceCmd(), "check", "mail")
	for _, want := range []string{"mail: check call whoami (runs mail/probe): 200 in ", "mail: account: ada@example.com\n", "mail: folders: 3\n",
		"mail: command call.whoami.run (mail/probe): can be run\n"} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("check: %q %v; want it to say %q", out, err, want)
		}
	}
	if strings.Contains(out, "private") || strings.Contains(out, password) {
		t.Fatalf("check printed what it should not:\n%s", out)
	}
	if in := handed("probe-stdin"); in != `{"params":{}}` {
		t.Fatalf("the program was handed %s", in)
	}
	if env := handed("probe-environment"); !strings.Contains(env, "MAIL_PASSWORD="+password+"\n") || !strings.Contains(env, "YARDR_SOURCE_BASE=http://127.0.0.1:1143\n") {
		t.Fatalf("the program's environment:\n%s", env)
	}

	// --json carries the selected answer and says the check was made.
	a.json = true
	out, err = run(t, a.sourceCmd(), "check", "mail")
	a.json = false
	var got map[string]any
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got["sent"] != true || got["call"] != "whoami" || got["status"] != float64(200) ||
		fmt.Sprint(got["answer"]) != "map[account:ada@example.com folders:3]" {
		t.Fatalf("check --json: %q %v", out, err)
	}

	// As a user it is their credential the program is handed.
	out, err = run(t, a.sourceCmd(), "check", "mail", "--as", "ada")
	if err != nil || !strings.Contains(out, "mail: check call whoami (runs mail/probe) as ada: 200 in ") || strings.Contains(out, adaPassword) {
		t.Fatalf("check --as ada: %q %v", out, err)
	}
	if env := handed("probe-environment"); !strings.Contains(env, "MAIL_PASSWORD="+adaPassword+"\n") || strings.Contains(env, password) {
		t.Fatalf("the program's environment as ada:\n%s", env)
	}

	// A program that refuses is a failed check in its own words, the
	// credential cut from them; one that is gone is a failed check too.
	if err := os.WriteFile(filepath.Join(home, "probe-refuse"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "check", "mail")
	if err == nil || !strings.Contains(err.Error(), "source mail, call whoami: login refused for [credential redacted]") || strings.Contains(err.Error()+out, password) {
		t.Fatalf("a refusing program: %q %v", out, err)
	}
	if err := os.Remove(filepath.Join(home, "sources", "mail", "mail", "probe")); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "check", "mail"); err == nil || !strings.Contains(err.Error(), "source mail, call whoami: ") || strings.Contains(err.Error()+out, password) {
		t.Fatalf("a program that is gone: %q %v", out, err)
	}
}

const checkedSelectedSource = `name: crm
base: BASE/api
credential: { env: CRM_TOKEN, header: "Authorization: Bearer {credential}" }
check: ping
calls:
  ping:
    kind: read
    request: { method: GET, path: /me }
    answer: { select: [name, count, flag, obj, list, missing, head.ref, base.repo.html_url, head.missing, "a\x1b[2Jb"] }
`

// source check shows the check call's selected fields, one per
// line under the status line: a string as it is, a number or a boolean
// as its JSON, an object or a list as compact JSON. With --json the same
// selected object is carried under answer. A selected field the answer
// does not carry prints no line, the check still succeeding on its
// status, and a check call with no selection prints exactly what it
// prints without one. A select name holding an escape prints with `?`
// for it. The credential is in neither output.
func TestSourceCheckSelectedAnswer(t *testing.T) {
	t.Parallel()
	const token = "tok-9c41-not-to-be-seen"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"name":"ada","count":3,"flag":true,"obj":{"a":1},"list":[1,"x"],"extra":"dropped","head":{"ref":"main","sha":"abc"},"base":{"repo":{"html_url":"https://repo.example.com","private":true}},"a\u001b[2Jb":"v"}`)
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	if err := os.WriteFile(file, []byte(strings.Replace(checkedSelectedSource, "BASE", srv.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	env := envFile(t, "CRM_TOKEN="+token+"\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+env); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "check", "crm")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"crm: check call ping (GET /me): 200 in ",
		"crm: name: ada\n",
		"crm: count: 3\n",
		"crm: flag: true\n",
		"crm: obj: {\"a\":1}\n",
		"crm: list: [1,\"x\"]\n",
		"crm: head.ref: main\n",
		"crm: base.repo.html_url: https://repo.example.com\n",
		"crm: a?[2Jb: v\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("source check lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{token, "missing", "extra", "dropped", "sha", "private", "\x1b"} {
		if strings.Contains(out, not) {
			t.Errorf("source check shows %q:\n%s", not, out)
		}
	}

	a.json = true
	out, err = run(t, a.sourceCmd(), "check", "crm")
	a.json = false
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got struct {
		Answer map[string]any `json:"answer"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("source check --json is no JSON: %v\n%s", err, out)
	}
	raw, _ := json.Marshal(got.Answer)
	if string(raw) != `{"a\u001b[2Jb":"v","base.repo.html_url":"https://repo.example.com","count":3,"flag":true,"head.ref":"main","list":[1,"x"],"name":"ada","obj":{"a":1}}` {
		t.Errorf("answer = %s", raw)
	}
	if strings.Contains(out, token) {
		t.Errorf("source check --json shows the credential:\n%s", out)
	}
}

// A selected string is printed with nothing a terminal would act on, one
// inside a selected object or list as much as a top-level one, a null stays
// null rather than blank, and --json keeps the answer's numbers as they
// arrived, including one a float would round.
func TestSourceCheckSelectedFieldRendering(t *testing.T) {
	t.Parallel()
	const big = "9007199254740993"
	// JSON need only escape U+0000 to U+001F, so a literal U+009B (CSI) and
	// U+202E are valid inside a nested string or key and would reach the
	// terminal as they are. They are real runes here, where the top-level
	// name's are JSON escapes that the field's own decoding turns into runes.
	const csi, rlo = "\u009b", "\u202e"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"name":"a\u001b[2Jb\nc\u202e","gone":null,"n":`+big+`,"huge":1e999,`+
			`"obj":{"s":"a`+csi+`b`+rlo+`c"},"list":["`+csi+`",{"k`+rlo+`":1}]}`)
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	text := strings.Replace(checkedSource, "BASE", srv.URL, 1)
	text = strings.Replace(text, "path: /me } }", `path: /me }, answer: { select: [name, gone, "n", huge, obj, list] } }`, 1)
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	env := envFile(t, "CRM_TOKEN=tok\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+env); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "check", "crm")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"crm: name: a?[2Jb?c?\n", "crm: gone: null\n", "crm: n: " + big + "\n", "crm: huge: 1e999\n",
		"crm: obj: {\"s\":\"a?b?c\"}\n", "crm: list: [\"?\",{\"k?\":1}]\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("source check lacks %q:\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b"+csi+rlo) {
		t.Fatalf("a selected string reached the terminal as a control:\n%q", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 8 {
		t.Fatalf("source check prints %d lines:\n%s", len(lines), out)
	}

	a.json = true
	out, err = run(t, a.sourceCmd(), "check", "crm")
	a.json = false
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, big) || !strings.Contains(out, "1e999") || !strings.Contains(out, "null") {
		t.Fatalf("source check --json lost the answer:\n%s", out)
	}
	if strings.Contains(out, "9007199254740992") {
		t.Fatalf("source check --json rounded the integer:\n%s", out)
	}
}

// A list answer is selected per element and carried under answer with
// --json, and prints no field line: those lines are for one object.
func TestSourceCheckListAnswerPrintsNoFieldLines(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"head":{"ref":"main"},"extra":1},{"head":{"ref":"dev"}}]`)
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	text := strings.Replace(checkedSource, "BASE", srv.URL, 1)
	text = strings.Replace(text, "path: /me } }", `path: /me }, answer: { select: [head.ref] } }`, 1)
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	env := envFile(t, "CRM_TOKEN=tok\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+env); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "check", "crm")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(out, "head.ref") {
		t.Fatalf("a list answer prints a field line:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "crm: credential: ") ||
		!strings.HasPrefix(lines[1], "crm: check call ping (GET /me): 200 in ") {
		t.Errorf("source check prints %d lines:\n%s", len(lines), out)
	}

	a.json = true
	out, err = run(t, a.sourceCmd(), "check", "crm")
	a.json = false
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got struct {
		Answer []map[string]any `json:"answer"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("source check --json is no JSON: %v\n%s", err, out)
	}
	raw, _ := json.Marshal(got.Answer)
	if string(raw) != `[{"head.ref":"main"},{"head.ref":"dev"}]` {
		t.Fatalf("answer = %s", raw)
	}
}

// A check call with no answer.select prints exactly what it prints
// without one: the credential and the status lines, and no answer under
// either output.
func TestSourceCheckWithoutSelectPrintsAsBefore(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"app-1"}`)
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	if err := os.WriteFile(file, []byte(strings.Replace(checkedSource, "BASE", srv.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}
	env := envFile(t, "CRM_TOKEN=tok\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "crm", "env_file="+env); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "check", "crm")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "crm: credential: ") ||
		!strings.HasPrefix(lines[1], "crm: check call ping (GET /me): 200 in ") {
		t.Errorf("source check prints %d lines:\n%s", len(lines), out)
	}

	a.json = true
	out, err = run(t, a.sourceCmd(), "check", "crm")
	a.json = false
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("source check --json is no JSON: %v\n%s", err, out)
	}
	if _, ok := got["answer"]; ok {
		t.Errorf("source check --json carries an answer with no selection:\n%s", out)
	}
}

const checkedMintedSource = `name: crm
base: BASE/api
credential: { env: CRM_TOKEN, mint: [CRM_APP_ID, CRM_APP_KEY], header: "Authorization: Bearer {credential}" }
check: ping
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`

// source check with a mint mints the token with the source's mint_command
// and makes the check call with it. Without the command it fails naming
// yardr source set. The token is in nothing the command prints and in no
// event.
func TestSourceCheckMinted(t *testing.T) {
	t.Parallel()
	const token = "tok-mint-9c41-not-to-be-seen"
	status, hits, auth := 200, 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		if r.URL.Path == "/api/me" && status == 200 {
			io.WriteString(w, `{"id":"app-1"}`)
		}
	}))
	defer srv.Close()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	file := filepath.Join(t.TempDir(), "crm.yaml")
	if err := os.WriteFile(file, []byte(strings.Replace(checkedMintedSource, "BASE", srv.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "add", file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "next: yardr source key crm gives CRM_APP_ID and CRM_APP_KEY, or CRM_TOKEN, or yardr source set crm env_file=<file> names a file the operator keeps themselves") {
		t.Fatalf("add: %q", out)
	}
	if out, err = run(t, a.sourceCmd(), "list"); err != nil || !strings.Contains(out, "CRM_APP_ID, CRM_APP_KEY in no env_file yet, token minted per call") {
		t.Fatalf("list: %q %v", out, err)
	}

	// The file is set before the command: the names are validated, and
	// the command is the next step.
	dir := t.TempDir()
	mint := filepath.Join(dir, "mint")
	body := "#!/bin/sh\nd=" + dir + "\n" +
		"n=$(($(cat $d/runs 2>/dev/null || echo 0)+1)); echo $n >$d/runs\n" +
		"{ cat; echo; } >>$d/stdin\n" +
		"printf '{\"token\":\"" + token + "\",\"expires_at\":\"2030-01-01T00:00:00Z\"}'\n"
	scripttest.Write(t, mint, body)
	env := envFile(t, "CRM_APP_ID=app-1\nCRM_APP_KEY=keys/app.pem\n", 0o600)
	out, err = run(t, a.sourceCmd(), "set", "crm", "env_file="+env)
	if err != nil || !strings.Contains(out, "source crm: CRM_APP_ID and CRM_APP_KEY are set in "+env+"; no mint_command is set: yardr source set crm mint_command=<program> [args...]") {
		t.Fatalf("set env_file: %q %v", out, err)
	}
	said := out
	if out, err = run(t, a.sourceCmd(), "show", "crm"); err != nil || !strings.Contains(out, "credential: no mint_command is set: yardr source set crm mint_command=") {
		t.Fatalf("show without the command: %q %v", out, err)
	}

	// Without the command the check fails naming the setting.
	if _, err = run(t, a.sourceCmd(), "check", "crm"); err == nil || !strings.Contains(err.Error(), "source crm: no mint_command is set: yardr source set crm mint_command=<program> [args...]") {
		t.Fatalf("check without the command: %v", err)
	} else {
		said += err.Error()
	}

	// A command that is not there, one that is no absolute path, and one
	// for a declaration that names no mint are refused when they are set.
	if _, err := run(t, a.sourceCmd(), "set", "crm", "mint_command="+filepath.Join(dir, "nope")); err == nil || !strings.Contains(err.Error(), "mint_command "+filepath.Join(dir, "nope")) {
		t.Fatalf("a command that is not there: %v", err)
	}
	if _, err := run(t, a.sourceCmd(), "set", "crm", "mint_command=./mint"); err == nil || !strings.Contains(err.Error(), "want an absolute path, or a bare name on PATH") {
		t.Fatalf("a relative command: %v", err)
	}
	plain := filepath.Join(t.TempDir(), "plain.yaml")
	if err := os.WriteFile(plain, []byte(strings.Replace(checkedSource, "BASE", srv.URL, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", plain); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "set", "crm", "mint_command="+mint); err == nil || !strings.Contains(err.Error(), "names no mint (credential.mint)") {
		t.Fatalf("a command for a declaration with no mint: %v", err)
	}
	// The plain declaration replaced the minted one; add it back.
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}

	if out, err = run(t, a.sourceCmd(), "set", "crm", "mint_command="+mint); err != nil || !strings.Contains(out, "source crm: mint command "+mint) {
		t.Fatalf("set mint_command: %q %v", out, err)
	}
	if out, err = run(t, a.sourceCmd(), "show", "crm"); err != nil || !strings.Contains(out, "credential: CRM_APP_ID and CRM_APP_KEY are set in "+env+", minted with "+mint) {
		t.Fatalf("show: %q %v", out, err)
	}

	out, err = run(t, a.sourceCmd(), "check", "crm")
	if err != nil || !strings.Contains(out, "crm: credential: CRM_APP_ID and CRM_APP_KEY are set in "+env+", minted, good until ") ||
		!strings.Contains(out, "crm: check call ping (GET /me): 200 in ") {
		t.Fatalf("check: %q %v", out, err)
	}
	said += out
	if hits != 1 || auth != "Bearer "+token {
		t.Fatalf("the stand-in was called %d times, with Authorization %q", hits, auth)
	}
	// The mint ran once, with the inputs and no scope, and the second
	// check uses the token in hand.
	if raw, _ := os.ReadFile(filepath.Join(dir, "stdin")); string(raw) != "{\"inputs\":{\"CRM_APP_ID\":\"app-1\",\"CRM_APP_KEY\":\"keys/app.pem\"},\"scope\":\"\"}\n" {
		t.Fatalf("the mint's stdin = %q", raw)
	}
	if out, err = run(t, a.sourceCmd(), "check", "crm"); err != nil {
		t.Fatal(err)
	} else {
		said += out
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "runs")); string(raw) != "1\n" {
		t.Fatalf("the mint ran %q times, want once", raw)
	}

	status = 401
	if _, err = run(t, a.sourceCmd(), "check", "crm"); err == nil || !strings.Contains(err.Error(), "was answered 401: the service does not take its credential (minted from CRM_APP_ID and CRM_APP_KEY, or CRM_TOKEN)") {
		t.Fatalf("a 401: %v", err)
	} else {
		said += err.Error()
	}
	// A call refused the minted token names what it was minted from and the
	// file those are set in, and no value.
	if _, err = run(t, a.callCmd(), "crm", "ping"); err == nil || err.Error() != "source crm, call ping: crm refused the credential (401): the token minted from CRM_APP_ID and CRM_APP_KEY, "+
		"as set in the source's env_file "+env+", sent as Authorization: Bearer <credential>; to fix: give its inputs again (yardr source key crm, or yardr bead ask <bead> - --secret crm asks the operator for it), "+
		"or check the application that issued it: the service answered 401" {
		t.Fatalf("a call refused the minted token: %v", err)
	} else {
		said += err.Error()
	}
	status = 200

	if out, err = run(t, a.sourceCmd(), "set", "crm", "mint_command="); err != nil || !strings.Contains(out, "no mint_command") {
		t.Fatalf("set to nothing: %q %v", out, err)
	}
	if _, err = run(t, a.sourceCmd(), "check", "crm"); err == nil || !strings.Contains(err.Error(), "no mint_command is set") {
		t.Fatalf("check after unsetting: %v", err)
	}

	evs, err := st.EventsSince(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(evs)
	src, _ := st.GetSource(context.Background(), "crm")
	rec, _ := json.Marshal(src)
	for what, text := range map[string]string{"what the commands printed": said, "the events": string(raw), "the source's record": string(rec)} {
		if strings.Contains(text, token) {
			t.Fatalf("%s has the token in it: %s", what, text)
		}
	}
	if !strings.Contains(string(raw), `"mint_command":"`+mint+`"`) {
		t.Fatalf("source_set does not say which command: %s", raw)
	}
}

// source list's credential column says what the file holds and what is
// minted, plainly, and counts the users holding their own credential: a
// minted token is never named as in the file, and a user with a file that
// sets nothing for the source is not counted.
func TestSourceListCredentialColumn(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	ctx := context.Background()
	const staticDecl = `name: crm
base: https://crm.example.com/api
credential: { env: CRM_TOKEN, header: "Authorization: Bearer {credential}" }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`
	const mintedDecl = `name: gog
base: https://gog.example.com
credential: { env: GOG_TOKEN, mint: [GOG_ACCOUNT], header: "Authorization: Bearer {credential}" }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`
	for file, text := range map[string]string{"crm.yaml": staticDecl, "gog.yaml": mintedDecl} {
		if _, err := st.PutSource(ctx, file, text, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	crmEnv := envFile(t, "CRM_TOKEN=tok-of-the-yard\n", 0o600)
	gogEnv := envFile(t, "GOG_ACCOUNT=op@gog.example.com\n", 0o600)
	if _, err := st.SetSource(ctx, "crm", "env_file", crmEnv, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetSource(ctx, "gog", "env_file", gogEnv, "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bob", "eve"} {
		if _, err := st.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	adaEnv := envFile(t, "CRM_TOKEN=tok-of-ada\nGOG_ACCOUNT=ada@gog.example.com\n", 0o600)
	bobEnv := envFile(t, "GOG_ACCOUNT=bob@gog.example.com\n", 0o600)
	eveEnv := envFile(t, "OTHER=x\n", 0o600)
	for user, file := range map[string]string{"ada": adaEnv, "bob": bobEnv, "eve": eveEnv} {
		if _, err := st.SetUser(ctx, user, map[string]string{store.UserEnvFile: file}, user); err != nil {
			t.Fatal(err)
		}
	}
	out, err := run(t, a.sourceCmd(), "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"CRM_TOKEN in " + crmEnv + " +1 user",
		"GOG_ACCOUNT in " + gogEnv + ", token minted per call +2 users",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"(minted)", "GOG_TOKEN in"} {
		if strings.Contains(out, not) {
			t.Errorf("list shows %q:\n%s", not, out)
		}
	}
}

// Show prints a link's pull shape and repos pattern, when the source
// declares them.
func TestSourceShowPullAndRepos(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	_, err := st.PutSource(context.Background(), "forge.yaml", "name: forge\nbase: https://forge.test\n"+
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"+
		"link:\n  host: forge.test\n  issue: '^/([^/]+)/([^/]+)/issues/([0-9]+)'\n"+
		"  fixed: \"https://forge.test/{1}/{2}/issues/{3}\"\n  thread: \"{1}/{2}#{3}\"\n"+
		"  pull:\n    issue: '^/([^/]+)/([^/]+)/pull/([0-9]+)'\n"+
		"    fixed: \"https://forge.test/{1}/{2}/pull/{3}\"\n    thread: \"{1}/{2}#{3}\"\n"+
		"  repos: '[^/]+/[^/]+'\n", "jo")
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "show", "forge")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"link: issues of forge.test",
		"pull: https://forge.test/{1}/{2}/pull/{3} (^/([^/]+)/([^/]+)/pull/([0-9]+))",
		"pull thread: {1}/{2}#{3}",
		"repos: [^/]+/[^/]+",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("show printed no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "apart:") {
		t.Fatalf("a source that numbers together shows an apart line:\n%s", out)
	}
	// A source that numbers its issues and pull requests apart says so
	// after the pull thread.
	_, err = st.PutSource(context.Background(), "apart.yaml", "name: apart\nbase: https://forge.test\n"+
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"+
		"link:\n  host: forge.test\n  issue: '^/([^/]+)/([^/]+)/issues/([0-9]+)'\n"+
		"  fixed: \"https://forge.test/{1}/{2}/issues/{3}\"\n  thread: \"{1}/{2}#{3}\"\n"+
		"  pull:\n    issue: '^/([^/]+)/([^/]+)/pull/([0-9]+)'\n"+
		"    fixed: \"https://forge.test/{1}/{2}/pull/{3}\"\n    thread: \"{1}/{2}#{3}\"\n    apart: true\n", "jo")
	if err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "show", "apart")
	if err != nil {
		t.Fatal(err)
	}
	threadAt, apartAt := strings.Index(out, "pull thread: "), strings.Index(out, "    apart: issue 7 and pull request 7 are two threads")
	if threadAt < 0 || apartAt < 0 {
		t.Fatalf("an apart source shows no apart line after the pull thread:\n%s", out)
	}
	threadEnd := strings.IndexByte(out[threadAt:], '\n')
	if threadEnd < 0 || apartAt < threadAt+threadEnd+1 {
		t.Fatalf("the apart line does not follow the pull-thread line:\n%s", out)
	}
	// A source with named bases shows every host the link matches.
	_, err = st.PutSource(context.Background(), "regions.yaml", "name: regions\nbase: https://api.forge.test\n"+
		"bases:\n  us: https://forge.test\n  eu: https://eu.forge.test\n"+
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"+
		"link:\n  host: forge.test\n  issue: '^/([^/]+)/([^/]+)/issues/([0-9]+)'\n"+
		"  fixed: \"https://forge.test/{1}/{2}/issues/{3}\"\n  thread: \"{1}/{2}#{3}\"\n", "jo")
	if err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "show", "regions")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "link: issues of forge.test, eu.forge.test") {
		t.Fatalf("show printed no second host:\n%s", out)
	}
}

// Show prints the events key's run and head types and its look-back
// commands, when the source declares them.
func TestSourceShowEvents(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	_, err := st.PutSource(context.Background(), "forge.yaml", "name: forge\nbase: https://forge.test\n"+
		"credential: { env: FORGE_TOKEN }\n"+
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"+
		"events:\n  runs: [workflow_run, check_suite]\n  head_from: [pull_request]\n"+
		"  pr: [forge/pr]\n  ci: [forge/ci]\n", "jo")
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "show", "forge")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"command events.pr: forge/pr",
		"command events.ci: forge/ci",
		"events.runs: workflow_run, check_suite",
		"events.head_from: pull_request",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("show printed no %q:\n%s", want, out)
		}
	}
}

// Show names a hook's signature from the declaration: what it covers (the
// body, or a quoted template over the delivery id, the timestamp and the
// body),
// how it arrives (encoding, prefix, several at one separator) and the key
// the secret writes. The plain shapes are pinned where a pack or a source
// file is added (TestSourceCommandFiles, the slack and telegram packs);
// these are the knobs a Standard Webhooks signature brings, alone and
// together, with and without their prefixes.
func TestSourceShowHookVerify(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	a := &app{st: st, actor: "jo"}
	decl := func(name, verify string) string {
		return "name: " + name + "\nhook:\n  verify:\n" + verify + "  bodies: unique\n  normalize: [/opt/chat/normalize]\n"
	}
	const standard = `    scheme: hmac-sha256
    signed: "{delivery}.{timestamp}.{body}"
    delivery: { header: webhook-id }
    timestamp: { header: webhook-timestamp, unit: s, window: 5m }
`
	const plain = `    scheme: hmac-sha256
    signed: body
    delivery: { header: X-Delivery }
`
	const controlled = `    scheme: hmac-sha256
    signed: "v0:{timestamp}:{body}\n\u001b[2K"
    timestamp: { header: webhook-timestamp, unit: s, window: 5m }
    delivery: { header: webhook-id }
    signature: { header: webhook-signature, encoding: base64 }
`
	for i, tc := range []struct {
		name, verify, want string
	}{
		{"the body behind a prefix", plain + `    signature: { header: X-Sig-256, encoding: hex, prefix: "sha256=" }
`, `hook.verify: hmac-sha256 over the body, the signature in the header X-Sig-256 as hex past the prefix "sha256="`},
		{"the delivery id, base64, several entries and a key the secret writes", standard + `    signature: { header: webhook-signature, encoding: base64, list: " ", prefix: "v1," }
    key: { prefix: "whsec_", encoding: base64 }
`, `hook.verify: hmac-sha256 over "{delivery}.{timestamp}.{body}", the signature in the header webhook-signature as base64, one or more separated by " ", each past the prefix "v1,", any one of them passing; the HMAC key is what follows the prefix "whsec_" in the secret, read as base64`},
		{"the same with no prefix on either", standard + `    signature: { header: webhook-signature, encoding: base64, list: " " }
    key: { encoding: base64 }
`, `hook.verify: hmac-sha256 over "{delivery}.{timestamp}.{body}", the signature in the header webhook-signature as base64, one or more separated by " ", each with no prefix, any one of them passing; the HMAC key is the whole secret, read as base64`},
		{"a template with terminal controls", controlled, `hook.verify: hmac-sha256 over "v0:{timestamp}:{body}\n\x1b[2K", the signature in the header webhook-signature as base64`},
		{"several entries and no key", plain + `    signature: { header: X-Sig-256, encoding: hex, list: ",", prefix: "sha256=" }
`, `hook.verify: hmac-sha256 over the body, the signature in the header X-Sig-256 as hex, one or more separated by ",", each past the prefix "sha256=", any one of them passing`},
		{"a key written in another encoding than the signature, and one entry", plain + `    signature: { header: X-Sig-256, encoding: hex }
    key: { prefix: "k_", encoding: base64 }
`, `hook.verify: hmac-sha256 over the body, the signature in the header X-Sig-256 as hex; the HMAC key is what follows the prefix "k_" in the secret, read as base64`},
		// The HMAC is named by its hash. One over SHA-256 reads as it always
		// did, whether the declaration says sha256 or nothing.
		{"sha1 behind a prefix", plain + `    algorithm: sha1
    signature: { header: X-Hub-Signature, encoding: hex, prefix: "sha1=" }
`, `hook.verify: hmac-sha1 over the body, the signature in the header X-Hub-Signature as hex past the prefix "sha1="`},
		{"sha512 in base64 with a key the secret writes", plain + `    algorithm: sha512
    signature: { header: X-Sig-512, encoding: base64 }
    key: { prefix: "k_", encoding: base64 }
`, `hook.verify: hmac-sha512 over the body, the signature in the header X-Sig-512 as base64; the HMAC key is what follows the prefix "k_" in the secret, read as base64`},
		{"sha256 said outright", plain + `    algorithm: sha256
    signature: { header: X-Sig-256, encoding: hex, prefix: "sha256=" }
`, `hook.verify: hmac-sha256 over the body, the signature in the header X-Sig-256 as hex past the prefix "sha256="`},
		// A signed token is named by what is checked of it, every value of
		// the declaration quoted.
		{"a signed token", `    scheme: jwt
    token: { header: Authorization, prefix: "Bearer " }
    jwks: https://www.googleapis.com/oauth2/v3/certs
    issuer: [https://accounts.google.com, accounts.google.com]
    audience: "{hook_url}"
    claims: { email: "{secret}", email_verified: true }
    strip: [authorizationEventObject.systemIdToken]
`, `hook.verify: a token in the header Authorization past the prefix "Bearer ", signed RS256 or ES256 by a key published at "https://www.googleapis.com/oauth2/v3/certs" (scheme jwt), naming the issuer "https://accounts.google.com" or "accounts.google.com" and the audience "{hook_url}", within a minute of its times, and the claims "email" "{secret}", "email_verified" true, where {hook_url} is the hook's public address (hook_public_url, a slash, its name) and {secret} is what its secret file holds; the body's fields "authorizationEventObject.systemIdToken" are taken out before it is kept or handed on`},
		// A secret in the body is named by its field, quoted as a signed
		// template is: a dot path may hold any text with something
		// between its dots.
		{"a secret in the body", `    scheme: secret
    signature: { body: token }
`, `hook.verify: secret in the body field "token", the hook's secret itself, compared as it arrives`},
	} {
		name := fmt.Sprintf("hook%d", i)
		if _, err := st.PutSource(context.Background(), name+".yaml", decl(name, tc.verify), "jo"); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		out, err := run(t, a.sourceCmd(), "show", name)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if want := "\n  " + tc.want + "\n"; !strings.Contains(out, want) {
			t.Errorf("%s: show printed no %q:\n%s", tc.name, want, out)
		}
		if strings.ContainsAny(out, "\r\x1b") {
			t.Errorf("%s: source show printed a terminal control character: %q", tc.name, out)
		}
	}

	// An unset signed reads as the body alone, as the receiver and the ask
	// card read it; only a declaration built by hand arrives without one.
	d, err := source.Parse("hook.yaml", []byte(decl("hook", plain+`    signature: { header: X-Sig-256, encoding: hex }
`)))
	if err != nil {
		t.Fatal(err)
	}
	d.Hook.Verify.Signed = ""
	if got, want := verifyLine(d), "hook.verify: hmac-sha256 over the body, the signature in the header X-Sig-256 as hex"; got != want {
		t.Errorf("unset signed: verifyLine = %q, want %q", got, want)
	}
}

// A command of a declaration that is a file beside the declaration's file
// is copied into the yard at add, listed by show with its sha256, said
// runnable by check without being run, and removed with the source; an
// absolute program is the operator's own.
func TestSourceCommandFiles(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	st := storetest.New(t)
	a := testApp(t, st, home)
	a.actor = "jo"
	dir := t.TempDir()
	// own is the operator's own program: there, and not copied.
	own := filepath.Join(dir, "own")
	if err := os.WriteFile(own, []byte("#!/bin/sh\necho '{}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "lin.yaml")
	decl := "name: lin\nbase: https://api.linear.app\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" +
		"  tell:\n    kind: update\n    params:\n      who: { type: string }\n      text: { type: string, max: 1024 }\n" +
		"    request: { method: POST, path: /tell, body: { who: \"{who}\", text: \"{text}\" } }\n" +
		"notify:\n  call: tell\n  address: { param: who, env: LIN_WHO }\n  text: text\n  image: [scripts/image]\n" +
		"thread:\n  reply: [scripts/thread, reply]\n  open: [" + own + ", open]\n  place: team\n  labels: true\n  files: true\n" +
		"link:\n  host: linear.app\n  issue: '^/([^/]+)/issue/([A-Z][A-Z0-9]*-[0-9]+)'\n  fixed: \"https://linear.app/{1}/issue/{2}\"\n  thread: \"{2}\"\n  fold: lower\n" +
		"identity:\n  fold: lower\n" +
		"hook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: Lin-Sig, encoding: hex }\n    delivery: { header: Lin-Delivery }\n  bodies: unique\n  normalize: [scripts/normalize]\n"
	if err := os.WriteFile(file, []byte(decl), 0o644); err != nil {
		t.Fatal(err)
	}

	// A program that is no file beside the declaration keeps it from being
	// added, and nothing is kept.
	if _, err := run(t, a.sourceCmd(), "add", file); err == nil ||
		!strings.Contains(err.Error(), "a command's program scripts/thread is a file beside the declaration's file") {
		t.Fatalf("add without the file: %v", err)
	}
	if all, _ := st.Sources(context.Background()); len(all) != 0 {
		t.Fatalf("a source without its file was kept: %+v", all)
	}
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "thread"), []byte("#!/bin/sh\necho '{}'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "normalize"), []byte("#!/bin/sh\necho '{}'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "image"), []byte("#!/bin/sh\necho '{}'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, a.sourceCmd(), "add", file)
	if err != nil || !strings.Contains(out, "the commands' files are under "+filepath.Join(home, "sources", "lin")+", each mode 0700: scripts/thread, scripts/image, scripts/normalize") {
		t.Fatalf("add: %q %v", out, err)
	}
	copied := filepath.Join(home, "sources", "lin", "scripts", "thread")
	if fi, err := os.Stat(copied); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the copy = %v, %v", fi, err)
	}

	out, err = run(t, a.sourceCmd(), "show", "lin")
	sum := sha256.Sum256([]byte("#!/bin/sh\necho '{}'\n"))
	normalized := filepath.Join(home, "sources", "lin", "scripts", "normalize")
	for _, want := range []string{
		"command thread.reply: scripts/thread reply",
		"file " + copied + " sha256 " + hex.EncodeToString(sum[:]),
		"command thread.open: " + own + " open",
		"the program is the operator's own, not copied",
		"thread.place: team",
		"thread.labels: label:<name> adds one, never removes",
		"thread.files: replies take files",
		"command notify.image: scripts/image",
		"link: issues of linear.app",
		"fold: lower",
		"identity: keys fold lower",
		"command hook.normalize: scripts/normalize",
		"file " + normalized + " sha256 " + hex.EncodeToString(sum[:]),
		"  hook.verify: hmac-sha256 over the body, the signature in the header Lin-Sig as hex\n",
		"hook.bodies: unique",
	} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("show printed no %q: %q %v", want, out, err)
		}
	}

	// check runs none of them: it says of each whether its program can be
	// run, and fails when one cannot.
	out, err = run(t, a.sourceCmd(), "check", "lin")
	for _, want := range []string{
		"lin: command thread.reply (scripts/thread reply): can be run",
		"lin: command notify.image (scripts/image): can be run",
		"lin: command thread.open (" + own + " open): can be run",
		"lin: command hook.normalize (scripts/normalize): can be run",
	} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("check printed no %q: %q %v", want, out, err)
		}
	}
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "check", "lin")
	if err == nil || !strings.Contains(out, "lin: command thread.reply (scripts/thread reply): ") || !strings.Contains(out, "no such file") {
		t.Fatalf("check with a program gone: %q %v", out, err)
	}

	out, err = run(t, a.sourceCmd(), "rm", "lin")
	if err != nil || !strings.Contains(out, "lin: removed") {
		t.Fatalf("rm: %q %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(home, "sources", "lin")); !os.IsNotExist(err) {
		t.Fatalf("the commands' directory stays: %v", err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("the operator's own program was removed: %v", err)
	}
}

// The argument of source add is a file, and where no such file stands the
// name of a source yardr carries: aiquokka is added from a directory with no
// checkout, its command file copied into the yard and running the aiquokka on
// PATH, while a file of that name there is the one added, as ever, and any
// other name fails as it did.
func TestSourceAddAKnownName(t *testing.T) {
	home := t.TempDir()
	st := storetest.New(t)
	a := testApp(t, st, home)
	a.actor = "jo"
	ctx := context.Background()
	t.Chdir(t.TempDir())

	if _, err := run(t, a.sourceCmd(), "add", "nosuch"); err == nil || !strings.Contains(err.Error(), "open nosuch: no such file or directory") {
		t.Fatalf("add of a name yardr carries nothing under: %v", err)
	}
	text, _, _ := source.Known(source.Aiquokka)
	out, err := run(t, a.sourceCmd(), "add", "aiquokka")
	for _, want := range []string{
		"source aiquokka saved: no call, its limits command alone",
		"limits: its command says what the subscription of agy, claude, codex, copilot, grok, kimi, muse still carries",
		"next: yardr source check aiquokka",
		"the commands' files are under " + filepath.Join(home, "sources", "aiquokka") + ", each mode 0700: aiquokka",
	} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("add printed no %q: %q %v", want, out, err)
		}
	}
	if src, err := st.GetSource(ctx, "aiquokka"); err != nil || src.Text != string(text) {
		t.Fatalf("the stored source = %+v, %v; want the declaration yardr carries", src, err)
	}
	// The copy runs the aiquokka that PATH gives it, with the arguments it was asked with.
	copied := filepath.Join(home, "sources", "aiquokka", "aiquokka")
	if fi, err := os.Stat(copied); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the copy = %v, %v", fi, err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "aiquokka"), []byte("#!/bin/sh\necho \"stand-in $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copied, "kimi", "--json")
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if got, err := cmd.Output(); err != nil || string(got) != "stand-in kimi --json\n" {
		t.Fatalf("the copy answered %q, %v", got, err)
	}

	// A file there wins over the name, and the add says so.
	if strings.Contains(out, "stands here") {
		t.Fatalf("the add of the carried source says a file stands there:\n%s", out)
	}
	if err := os.WriteFile("aiquokka", []byte("name: mine\nlimits:\n  command: [/opt/mine/limits]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.sourceCmd(), "add", "aiquokka"); err != nil || !strings.Contains(out, "source mine saved") ||
		!strings.Contains(out, "the file aiquokka stands here, so it was added, not the source yardr carries under that name") {
		t.Fatalf("add with a file by that name: %q %v", out, err)
	}
	if src, err := st.GetSource(ctx, "aiquokka"); err != nil || src.Text != string(text) {
		t.Fatalf("the file by that name replaced the source yardr carries: %+v, %v", src, err)
	}
}

// A built call is shown with its build under it: the argv and the copy's
// file line. Check says of the build whether its program can be run,
// running none.
func TestSourceShowBuiltCall(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	st := storetest.New(t)
	a := testApp(t, st, home)
	a.actor = "jo"
	dir := t.TempDir()
	decl := "name: docs\nbase: https://docs.googleapis.com\ncredential: { env: DOCS_TOKEN }\ncalls:\n" +
		"  write:\n    kind: update\n    params:\n      docId: { type: string, max: 200 }\n" +
		"    request: { method: POST, path: \"/v1/documents/{docId}:batchUpdate\" }\n    build: [docs/build-write]\n"
	file := filepath.Join(dir, "docs.yaml")
	if err := os.WriteFile(file, []byte(decl), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho '{}'\n"
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "build-write"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.sourceCmd(), "add", file); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, a.sourceCmd(), "show", "docs")
	sum := sha256.Sum256([]byte(script))
	copied := filepath.Join(home, "sources", "docs", "docs", "build-write")
	for _, want := range []string{
		"call write  update  POST /v1/documents/{docId}:batchUpdate",
		"build: docs/build-write",
		"file " + copied + " sha256 " + hex.EncodeToString(sum[:]),
	} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("show printed no %q: %q %v", want, out, err)
		}
	}

	// No check call, so nothing is sent: the credential is looked at and
	// the build's program is said to run.
	env := envFile(t, "DOCS_TOKEN=tok-test\n", 0o600)
	if _, err := run(t, a.sourceCmd(), "set", "docs", "env_file="+env); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.sourceCmd(), "check", "docs")
	if want := "docs: command call.write.build (docs/build-write): can be run"; err != nil || !strings.Contains(out, want) {
		t.Fatalf("check printed no %q: %q %v", want, out, err)
	}
}

// The set help's env_file example never types the token as a command's
// word: that line would stay in the shell's history. It reads the token
// blind, as the packs' setup pages do.
func TestSourceSetHelpReadsTokenBlind(t *testing.T) {
	t.Parallel()
	a := &app{st: storetest.New(t), actor: "jo"}
	set, _, err := a.sourceCmd().Find([]string{"set"})
	if err != nil {
		t.Fatal(err)
	}
	want := `IFS= read -rs v && printf 'CRM_TOKEN=%s\n' "$v" > ~/.yardr/sources/crm.env; unset v`
	if !strings.Contains(set.Example, want) {
		t.Errorf("set help reads the token no blind way, want %q in:\n%s", want, set.Example)
	}
	if strings.Contains(set.Example, "'<token>'") {
		t.Errorf("set help types the token as a command's word:\n%s", set.Example)
	}
	if !strings.Contains(set.Example, "umask 077") {
		t.Errorf("set help names no umask 077:\n%s", set.Example)
	}
}
