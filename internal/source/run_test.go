package source

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const runTestDeclaration = `name: mail
base: http://127.0.0.1:1143
credential:
  env: MAIL_PASSWORD
calls:
  search:
    kind: read
    about: Find messages in a folder
    params:
      folder: { type: string, max: 100 }
      limit: { type: int, default: 10 }
      unread: { type: bool, optional: true }
    run: [mail/imap, search]
    answer: { select: [messages] }
  ping: { kind: read, request: { method: GET, path: /ping } }
`

// runDeclaration is the declaration of runTestDeclaration, parsed, and the
// program of its search call written under a home of its own as the yard
// installs one: the body is a script for sh.
func runDeclaration(t *testing.T, text string) (d *Declaration, home string, write func(body string)) {
	t.Helper()
	d, err := Parse("mail.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	home = t.TempDir()
	program := filepath.Join(home, "sources", "mail", "mail", "imap")
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	return d, home, func(body string) {
		t.Helper()
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// The line that shows a run call stands on the cards the operator reads,
// and its words are the declaration's text: a word that holds a space or a
// break is quoted, so the line stays one line.
func TestRunCallLineQuotesItsWords(t *testing.T) {
	text := strings.Replace(runTestDeclaration, "run: [mail/imap, search]", `run: [mail/imap, "all mail", "a\nb"]`, 1)
	d, err := Parse("mail.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	c, ok := d.Call("search")
	if !ok {
		t.Fatal("the search call is gone")
	}
	if got := c.Line(); got != `runs mail/imap "all mail" "a\nb"` {
		t.Fatalf("line = %q", got)
	}
}

func TestRunCallHandsTypedParamsAndCredentialAndAnswersWithTheObject(t *testing.T) {
	d, home, write := runDeclaration(t, runTestDeclaration)
	printed := `{"messages":[{"id":1,"from":"ada"}],"private":"not selected"}`
	write(`cat > run-stdin; env > run-environment; printf '%s' "$1" > run-argument; printf '%s' '` + printed + `'`)
	t.Setenv("YARDR_SESSION", "not-for-a-run")
	t.Setenv("MAIL_PASSWORD", "not-this-one")
	res, err := RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX", "limit": "5"}, "mail-password", home, noSecrets)
	if err != nil {
		t.Fatal(err)
	}
	// The answer is a 200 with the object after the call's select, and its
	// size is what the command printed.
	if res.Status != http.StatusOK || !res.OK() || string(res.Answer) != `{"messages":[{"id":1,"from":"ada"}]}` || res.Bytes != len(printed) || res.Took <= 0 {
		t.Fatalf("result = %+v", res)
	}
	in, _ := os.ReadFile(filepath.Join(home, "run-stdin"))
	if string(in) != `{"params":{"folder":"INBOX","limit":5}}` {
		t.Fatalf("stdin = %s", in)
	}
	if arg, _ := os.ReadFile(filepath.Join(home, "run-argument")); string(arg) != "search" {
		t.Fatalf("argument = %q", arg)
	}
	env, _ := os.ReadFile(filepath.Join(home, "run-environment"))
	for _, want := range []string{"MAIL_PASSWORD=mail-password", "YARDR_SOURCE_BASE=http://127.0.0.1:1143"} {
		if !strings.Contains(string(env), want+"\n") {
			t.Errorf("environment lacks %q:\n%s", want, env)
		}
	}
	for _, unwanted := range []string{"YARDR_SESSION=", "not-this-one"} {
		if strings.Contains(string(env), unwanted) {
			t.Errorf("environment contains %q:\n%s", unwanted, env)
		}
	}
	// What the declaration says of the answer holds for a command's: left
	// whole where it names no select, refused where it is over the bound.
	whole := strings.Replace(runTestDeclaration, "    answer: { select: [messages] }\n", "", 1)
	d, home, write = runDeclaration(t, whole)
	write(`printf '%s' '` + printed + `'`)
	if res, err = RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "mail-password", home, noSecrets); err != nil || string(res.Answer) != printed {
		t.Fatalf("a call that selects nothing = %+v, %v", res, err)
	}
	bound := strings.Replace(whole, "    run: [mail/imap, search]\n", "    run: [mail/imap, search]\n    answer: { max: 20 }\n", 1)
	d, home, write = runDeclaration(t, bound)
	write(`printf '%s' '` + printed + `'`)
	_, err = RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "mail-password", home, noSecrets)
	if reason(err) != TooLarge || !strings.Contains(err.Error(), fmt.Sprintf("the answer is %d bytes, over the call's bound of 20", len(printed))) || strings.Contains(err.Error(), "ada") {
		t.Fatalf("an answer over its bound = %v", err)
	}
}

// MakeCall answers a call the way its declaration says: by the command of a
// call that runs one, by the request of a call that has only that, sending the
// key in the header the declaration names, and not at all for a name the source
// has not.
func TestMakeCallAnswersAsTheCallDeclares(t *testing.T) {
	var key, auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key.Store(r.Header.Get("Idempotency-Key"))
		auth.Store(r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"pong":true}`)
	}))
	t.Cleanup(srv.Close)
	text := strings.NewReplacer("base: http://127.0.0.1:1143", "base: "+srv.URL,
		"credential:\n  env: MAIL_PASSWORD\n", "credential:\n  env: MAIL_PASSWORD\n  header: \"Authorization: Bearer {credential}\"\nidempotency: Idempotency-Key\n",
		"ping: { kind: read,", "ping: { kind: update,").Replace(runTestDeclaration)
	d, home, write := runDeclaration(t, text)
	write(`printf '%s' '{"messages":[]}'`)
	ctx := context.Background()
	res, err := MakeCall(ctx, d, "search", map[string]string{"folder": "INBOX"}, "mail-password", "key-1", home, noSecrets)
	if err != nil || string(res.Answer) != `{"messages":[]}` || key.Load() != nil {
		t.Fatalf("a call that runs a command = %+v, %v (key %v)", res, err, key.Load())
	}
	res, err = MakeCall(ctx, d, "ping", nil, "mail-password", "key-2", home, noSecrets)
	if err != nil || !res.OK() || string(res.Answer) != `{"pong":true}` || key.Load() != "key-2" || auth.Load() != "Bearer mail-password" {
		t.Fatalf("a call that has a request = %+v, %v (key %v, credential %v)", res, err, key.Load(), auth.Load())
	}
	if _, err = MakeCall(ctx, d, "nothing", nil, "mail-password", "", home, noSecrets); reason(err) != NoCall {
		t.Fatalf("a call the source has not = %v", err)
	}
}

func TestRunCallRefusalIsOnlyTheCommandsWords(t *testing.T) {
	d, home, write := runDeclaration(t, runTestDeclaration)
	write(`printf '%s' 'stdout-must-not-leak'; echo 'no folder INBOX2; try one of: INBOX, Sent' >&2; exit 1`)
	_, err := RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX2"}, "mail-password", home, noSecrets)
	if reason(err) != RunRefused || err.Error() != "source mail, call search: no folder INBOX2; try one of: INBOX, Sent" {
		t.Fatalf("refusal = %v", err)
	}
	if strings.Contains(err.Error(), "stdout-must-not-leak") || strings.Contains(err.Error(), "exit status") {
		t.Fatalf("refusal = %v", err)
	}
	// A command that says nothing is told by the exit itself, and one that
	// echoes the credential does not give it away, refusing or breaking.
	for name, tc := range map[string]struct {
		body    string
		reason  string
		mention string
	}{
		"a silent refusal":    {`exit 3`, RunRefused, "exit status 3"},
		"a refusal that echo": {`echo "login failed with $MAIL_PASSWORD" >&2; exit 1`, RunRefused, "login failed with [credential redacted]"},
		"a failure that echo": {`echo "login failed with $MAIL_PASSWORD" >&2; printf 'not JSON'`, RunFailed, "login failed with [credential redacted]"},
	} {
		t.Run(name, func(t *testing.T) {
			write(tc.body)
			_, err := RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "mail-password", home, noSecrets)
			if reason(err) != tc.reason || !strings.Contains(err.Error(), tc.mention) || strings.Contains(err.Error(), "mail-password") {
				t.Fatalf("RunCall = %v; want %s with %q and without the credential", err, tc.reason, tc.mention)
			}
		})
	}
}

func TestRunCallBreakage(t *testing.T) {
	d, home, write := runDeclaration(t, runTestDeclaration)
	call := func() error {
		t.Helper()
		_, err := RunCall(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "mail-password", home, noSecrets)
		return err
	}
	for name, tc := range map[string]struct {
		body string
		want string
	}{
		"nothing":       {`exit 0`, "it printed nothing"},
		"no JSON":       {`printf '%s' 'stdout-must-not-leak'`, "what it printed is not one JSON object"},
		"trailing data": {`printf '{} trailing'`, "what it printed is not one JSON object"},
		"two objects":   {`printf '{} {}'`, "it printed more than one JSON object"},
		"a list":        {`printf '%s' '[{"messages":[]}]'`, "its answer is no JSON object"},
		"a string":      {`printf '"stdout-must-not-leak"'`, "its answer is no JSON object"},
		"a number":      {`printf '2'`, "its answer is no JSON object"},
		"too much":      {`head -c 65537 /dev/zero | tr '\0' ' '; printf '{}'`, "printed more than 65536 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			write(tc.body)
			err := call()
			if reason(err) != RunFailed || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RunCall = %v; want %s containing %q", err, RunFailed, tc.want)
			}
			if strings.Contains(err.Error(), "stdout-must-not-leak") {
				t.Fatalf("the error holds stdout: %v", err)
			}
		})
	}

	// The most a command may print is what it prints exactly.
	write(`head -c 65500 /dev/zero | tr '\0' ' '; printf '{}'`)
	if err := call(); err != nil {
		t.Fatalf("an answer inside the bound: %v", err)
	}

	if err := os.Remove(filepath.Join(home, "sources", "mail", "mail", "imap")); err != nil {
		t.Fatal(err)
	}
	if err := call(); reason(err) != RunFailed {
		t.Fatalf("a missing program = %v", err)
	}

	write(`exec sleep 300`)
	was := Timeout
	Timeout = 50 * time.Millisecond
	t.Cleanup(func() { Timeout = was })
	if err := call(); reason(err) != RunFailed || !strings.Contains(err.Error(), "no answer within 50ms") {
		t.Fatalf("a slow command = %v", err)
	}
}

// A run call is held to what every call is before its command runs: it has
// to be there and name a command, the credential has to be set and one line,
// and the parameters have to be those it declares. None of them starts the
// command.
func TestRunCallHoldsTheCallsRulesBeforeItRuns(t *testing.T) {
	d, home, write := runDeclaration(t, runTestDeclaration)
	ran := filepath.Join(home, "ran")
	write(`: > ran; printf '{}'`)
	folder := map[string]string{"folder": "INBOX"}
	for name, tc := range map[string]struct {
		call       string
		params     map[string]string
		credential string
		reason     string
		want       string
	}{
		"no such call":               {"nosuch", folder, "pw", NoCall, "the source has no call of that name"},
		"a call of a request":        {"ping", nil, "pw", RunFailed, "the call names no run command"},
		"no credential":              {"search", folder, "", NoCredential, "no credential: the source's env file does not set MAIL_PASSWORD"},
		"a credential of lines":      {"search", folder, "pw\nword", NoCredential, "has a control character in it"},
		"a parameter missing":        {"search", nil, "pw", BadParam, "parameter folder is missing"},
		"a parameter unknown":        {"search", map[string]string{"folder": "INBOX", "nosuch": "x"}, "pw", BadParam, `"nosuch" is no parameter of the call`},
		"a parameter that is no int": {"search", map[string]string{"folder": "INBOX", "limit": "many"}, "pw", BadParam, "parameter limit is no whole number"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := RunCall(context.Background(), d, tc.call, tc.params, tc.credential, home, noSecrets)
			if reason(err) != tc.reason || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "many") {
				t.Fatalf("RunCall = %v; want %s containing %q", err, tc.reason, tc.want)
			}
			if _, statErr := os.Stat(ran); statErr == nil {
				t.Fatal("the command ran")
			}
		})
	}
}

// A request is made by Do, and no request is made of a call that names a
// command: nothing is sent to the base, and the refusal says why.
func TestDoRefusesARunCall(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	d, err := Parse("mail.yaml", []byte(strings.Replace(runTestDeclaration, "http://127.0.0.1:1143", srv.URL, 1)))
	if err != nil {
		t.Fatal(err)
	}
	for _, do := range []func() (*Result, error){
		func() (*Result, error) {
			return Do(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "pw", noSecrets)
		},
		func() (*Result, error) {
			return DoKeyed(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "pw", "key", noSecrets)
		},
		func() (*Result, error) {
			return DoKeyedBody(context.Background(), d, "search", map[string]string{"folder": "INBOX"}, "pw", "key", []byte(`{}`), noSecrets)
		},
	} {
		res, err := do()
		if res != nil || reason(err) != RunFailed || !strings.Contains(err.Error(), "the call names run, and a command answers it") {
			t.Fatalf("Do = %+v, %v", res, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests were made of a call that sends none", n)
	}
}

// The check call is made as the call it is: one that names run is answered
// by its command, from the copy of its program under home, handed no
// parameter but the defaults and the credential; one that names a request
// is sent to the base and runs nothing. Do still refuses the run call
// (TestDoRefusesARunCall), so this is the one way a check reaches a command.
func TestDoCheckRunsARunCheckAndSendsARequestOtherwise(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"pong":true}`)
	}))
	t.Cleanup(srv.Close)
	text := strings.Replace(runTestDeclaration, "http://127.0.0.1:1143", srv.URL, 1)
	runCheck := strings.Replace(text, "calls:\n", "check: search\ncalls:\n", 1)
	runCheck = strings.Replace(runCheck, "folder: { type: string, max: 100 }", "folder: { type: string, max: 100, optional: true }", 1)
	d, home, write := runDeclaration(t, runCheck)
	write(`cat > run-stdin; env > run-environment; printf '{"messages":[],"private":"not selected"}'`)
	res, err := DoCheck(context.Background(), d, "mail-password", home, noSecrets)
	if err != nil || res.Status != http.StatusOK || string(res.Answer) != `{"messages":[]}` {
		t.Fatalf("DoCheck of a run check = %+v, %v", res, err)
	}
	if in, _ := os.ReadFile(filepath.Join(home, "run-stdin")); string(in) != `{"params":{"limit":10}}` {
		t.Fatalf("the command was handed %s", in)
	}
	if env, _ := os.ReadFile(filepath.Join(home, "run-environment")); !strings.Contains(string(env), "MAIL_PASSWORD=mail-password\n") {
		t.Fatalf("the command's environment:\n%s", env)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests were made of a check that names run", n)
	}

	// A check that is a request is sent, and its program is not run.
	if err := os.Remove(filepath.Join(home, "run-stdin")); err != nil {
		t.Fatal(err)
	}
	d, err = Parse("mail.yaml", []byte(strings.Replace(text, "calls:\n", "check: ping\ncalls:\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	res, err = DoCheck(context.Background(), d, "mail-password", home, noSecrets)
	if err != nil || res.Status != http.StatusOK || string(res.Answer) != `{"pong":true}` || hits.Load() != 1 {
		t.Fatalf("DoCheck of a request check = %+v, %v (%d requests)", res, err, hits.Load())
	}
	if _, err := os.Stat(filepath.Join(home, "run-stdin")); err == nil {
		t.Fatal("the command ran for a check that names a request")
	}
}

// A command is handed no credential that is the address (credential.url):
// the call goes nowhere a command could go for it, and nothing it says is
// the address either.
func TestRunCallIsHandedNoCredentialThatIsTheAddress(t *testing.T) {
	d, err := Parse("hook.yaml", []byte("name: hook\ncredential: { env: HOOK_URL, url: true }\ncalls:\n  look: { kind: read, run: [hook/look] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	program := filepath.Join(home, "sources", "hook", "hook", "look")
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	script := func(body string) {
		t.Helper()
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	address := "https://hooks.example.com/hooks/" + hookSecret
	script(`env > run-environment; printf '{"looked":true}'`)
	res, err := RunCall(context.Background(), d, "look", nil, address, home, noSecrets)
	if err != nil || string(res.Answer) != `{"looked":true}` {
		t.Fatalf("RunCall = %+v, %v", res, err)
	}
	env, _ := os.ReadFile(filepath.Join(home, "run-environment"))
	for _, unwanted := range []string{"HOOK_URL", hookSecret, "hooks.example.com"} {
		if strings.Contains(string(env), unwanted) {
			t.Errorf("environment contains %q:\n%s", unwanted, env)
		}
	}
	script(`echo "no good" >&2; exit 1`)
	if _, err = RunCall(context.Background(), d, "look", nil, address, home, noSecrets); reason(err) != RunRefused || addressLeak(err, address) != "" {
		t.Fatalf("refusal = %v", err)
	}
}

// runFileTestDeclaration is a mailbox whose attachment call answers with a
// file its command writes, beside a call that answers in JSON: a separate
// declaration, since runTestDeclaration is the one the tests of commands'
// files and keys count calls of.
const runFileTestDeclaration = `name: mail
base: http://127.0.0.1:1143
credential:
  env: MAIL_PASSWORD
calls:
  attachment:
    kind: read
    about: Save one attachment as a file
    params:
      id: { type: string, max: 100 }
    run: [mail/imap, attachment]
    answer: { file: true }
  search:
    kind: read
    params:
      folder: { type: string, max: 100 }
    run: [mail/imap, search]
`

// takeDir is the start of a stand-in command of a file call: it keeps its
// stdin as run-stdin and sets dir to the directory it was told to write in.
const takeDir = `cat > run-stdin; dir=$(sed -n 's/^{"dir":"\([^"]*\)".*/\1/p' run-stdin)`

// A file call is answered with the file its command wrote where it was told:
// handed the parameters, the bound and a directory beside dest, and not held
// to Timeout, which is a JSON answer's. The file ends at dest, named by the
// base of the path the command answered, and nothing else is left beside it.
func TestRunFileAnswersWithTheFileTheCommandWrote(t *testing.T) {
	d, home, write := runDeclaration(t, runFileTestDeclaration)
	// The command takes longer than Timeout, which its file does not have.
	was := Timeout
	Timeout = 50 * time.Millisecond
	t.Cleanup(func() { Timeout = was })
	write(takeDir + `; env > run-environment; sleep 0.2; printf 'attachment bytes' > "$dir/Plan.pdf"; printf '{"path":"%s/Plan.pdf","bytes":16}' "$dir"`)
	t.Setenv("YARDR_SESSION", "not-for-a-run")
	staging := t.TempDir()
	dest := filepath.Join(staging, "file")
	res, err := RunFile(context.Background(), d, "attachment", map[string]string{"id": "a1"}, "mail-password", home, dest, 1<<20, noSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK || !res.OK() || res.Bytes != 16 || res.Filename != "Plan.pdf" || len(res.Answer) != 0 || res.Took < 200*time.Millisecond {
		t.Fatalf("result = %+v", res)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "attachment bytes" {
		t.Fatalf("the file = %q, %v", data, err)
	}
	if left, err := os.ReadDir(staging); err != nil || len(left) != 1 || left[0].Name() != "file" {
		t.Fatalf("beside the file: %v, %v", left, err)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "run-stdin"))
	var keys map[string]json.RawMessage
	var in struct {
		Dir      string            `json:"dir"`
		MaxBytes int64             `json:"max_bytes"`
		Params   map[string]string `json:"params"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, []string{"dir", "max_bytes", "params"}) || in.MaxBytes != 1<<20 || in.Params["id"] != "a1" || len(in.Params) != 1 {
		t.Fatalf("the command was handed %s", raw)
	}
	// Its directory is the yard's own for this call, beside dest, and gone.
	if filepath.Dir(in.Dir) != staging {
		t.Fatalf("the command was told to write in %s, not beside %s", in.Dir, dest)
	}
	if _, err := os.Stat(in.Dir); err == nil {
		t.Fatal("the command's directory stands after the call")
	}
	env, _ := os.ReadFile(filepath.Join(home, "run-environment"))
	if !strings.Contains(string(env), "MAIL_PASSWORD=mail-password\n") || strings.Contains(string(env), "YARDR_SESSION=") {
		t.Fatalf("the command's environment:\n%s", env)
	}
}

// What a command answers that is not the file it was told to write is refused
// in the words of the rule (CheckWritten) or of the call (RunCall's), with
// nothing kept: no file at dest and none beside it, whether the command
// wrote it and was refused for it or left it before it failed. A file it
// named outside its directory is not the yard's to remove, and is left, as
// is what a link led to.
func TestRunFileRefusesWhatIsNotTheFileItWasToWrite(t *testing.T) {
	d, home, write := runDeclaration(t, runFileTestDeclaration)
	outside := filepath.Join(t.TempDir(), "outside.bin")
	target := filepath.Join(t.TempDir(), "target.bin")
	for _, f := range []string{outside, target} {
		if err := os.WriteFile(f, []byte("0123456789"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const max = 50
	for name, tc := range map[string]struct {
		body, reason, want string
	}{
		"a path outside its directory":       {takeDir + `; printf '{"path":"` + outside + `","bytes":10}'`, RunFailed, "answered a path outside the directory it was given"},
		"a path that is not absolute":        {takeDir + `; printf x > "$dir/f"; printf '{"path":"f","bytes":1}'`, RunFailed, "answered a path outside the directory it was given"},
		"a path below its directory":         {takeDir + `; mkdir "$dir/sub"; printf x > "$dir/sub/f"; printf '{"path":"%s/sub/f","bytes":1}' "$dir"`, RunFailed, "answered a path outside the directory it was given"},
		"a path that names nothing":          {takeDir + `; printf '{"path":"%s/f","bytes":1}' "$dir"`, RunFailed, "answered no file it wrote"},
		"a directory":                        {takeDir + `; mkdir "$dir/d"; printf '{"path":"%s/d","bytes":0}' "$dir"`, RunFailed, "answered no file it wrote"},
		"a link":                             {takeDir + `; ln -s ` + target + ` "$dir/link"; printf '{"path":"%s/link","bytes":10}' "$dir"`, RunFailed, "answered no file it wrote"},
		"a file over the bound":              {takeDir + `; head -c 100 /dev/zero > "$dir/f"; printf '{"path":"%s/f","bytes":100}' "$dir"`, RunFailed, "100 bytes, over the limit of 50"},
		"a size it said wrongly":             {takeDir + `; printf abcde > "$dir/f"; printf '{"path":"%s/f","bytes":7}' "$dir"`, RunFailed, "said 7 bytes and wrote 5"},
		"a refusal after a part was written": {takeDir + `; printf partial > "$dir/f"; echo "no attachment a1 for $MAIL_PASSWORD" >&2; exit 1`, RunRefused, "no attachment a1 for [credential redacted]"},
		"an answer that is no object":        {takeDir + `; printf x > "$dir/f"; printf '[1]'`, RunFailed, "its answer is no JSON object"},
		"an answer that is no path":          {takeDir + `; printf x > "$dir/f"; printf '{"path":5}'`, RunFailed, "its answer is no {path, bytes}"},
	} {
		t.Run(name, func(t *testing.T) {
			write(tc.body)
			staging := t.TempDir()
			dest := filepath.Join(staging, "file")
			res, err := RunFile(context.Background(), d, "attachment", map[string]string{"id": "a1"}, "mail-password", home, dest, max, noSecrets)
			if res != nil || reason(err) != tc.reason || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "mail-password") {
				t.Fatalf("RunFile = %+v, %v; want %s containing %q and without the credential", res, err, tc.reason, tc.want)
			}
			if left, err := os.ReadDir(staging); err != nil || len(left) != 0 {
				t.Fatalf("the refusal left %v beside dest (%v)", left, err)
			}
			for _, f := range []string{outside, target} {
				if data, err := os.ReadFile(f); err != nil || string(data) != "0123456789" {
					t.Fatalf("%s was changed: %q, %v", f, data, err)
				}
			}
		})
	}
	t.Run("a checked file cannot be moved", func(t *testing.T) {
		write(takeDir + `; printf 'attachment bytes' > "$dir/Plan.pdf"; printf '{"path":"%s/Plan.pdf","bytes":16}' "$dir"`)
		staging := t.TempDir()
		dest := filepath.Join(staging, "file")
		if err := os.Mkdir(dest, 0o700); err != nil {
			t.Fatal(err)
		}
		res, err := RunFile(context.Background(), d, "attachment", map[string]string{"id": "a1"}, "mail-password", home, dest, 1<<20, noSecrets)
		if res != nil || reason(err) != RunFailed || !strings.Contains(err.Error(), "the answer's file cannot be written") {
			t.Fatalf("RunFile = %+v, %v; want run_failed when its checked file cannot be moved", res, err)
		}
		if left, err := os.ReadDir(dest); err != nil || len(left) != 0 {
			t.Fatalf("the refusal left %v in the destination (%v)", left, err)
		}
	})
}

// A file call is held to what every call is before its command runs, and to
// what only a file's is: it has to answer with a file, be told an absolute
// place for it and a bound of at least a byte. None of them starts the
// command, and RunCall, which makes a JSON answer, does not start it for a
// call that answers with a file either: it has no directory to give it.
func TestRunFileHoldsTheCallsRulesBeforeItRuns(t *testing.T) {
	d, home, write := runDeclaration(t, runFileTestDeclaration)
	ran := filepath.Join(home, "ran")
	write(`: > ran; printf '{}'`)
	dest := filepath.Join(t.TempDir(), "file")
	id, folder := map[string]string{"id": "a1"}, map[string]string{"folder": "INBOX"}
	for name, tc := range map[string]struct {
		call       string
		params     map[string]string
		credential string
		dest       string
		max        int64
		reason     string
		want       string
	}{
		"no such call":                {"nosuch", id, "pw", dest, 50, NoCall, "the source has no call of that name"},
		"a call that answers in JSON": {"search", folder, "pw", dest, 50, BadParam, "the call names no file answer: its answer is JSON, which RunCall makes"},
		"no credential":               {"attachment", id, "", dest, 50, NoCredential, "no credential: the source's env file does not set MAIL_PASSWORD"},
		"a parameter missing":         {"attachment", nil, "pw", dest, 50, BadParam, "parameter id is missing"},
		"no place for it":             {"attachment", id, "pw", "", 50, BadParam, "named none by an absolute path"},
		"a place that is relative":    {"attachment", id, "pw", "file", 50, BadParam, "named none by an absolute path"},
		"its parent cannot be made":   {"attachment", id, "pw", filepath.Join(t.TempDir(), "missing", "file"), 50, RunFailed, "the directory for the answer's file cannot be made"},
		"no bound":                    {"attachment", id, "pw", dest, 0, BadParam, "a file's bound is from 1 byte"},
		"a bound below none":          {"attachment", id, "pw", dest, -1, BadParam, "a file's bound is from 1 byte"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := RunFile(context.Background(), d, tc.call, tc.params, tc.credential, home, tc.dest, tc.max, noSecrets)
			if res != nil || reason(err) != tc.reason || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RunFile = %+v, %v; want %s containing %q", res, err, tc.reason, tc.want)
			}
			if _, statErr := os.Stat(ran); statErr == nil {
				t.Fatal("the command ran")
			}
		})
	}
	for name, answer := range map[string]func() (*Result, error){
		"RunCall": func() (*Result, error) {
			return RunCall(context.Background(), d, "attachment", id, "pw", home, noSecrets)
		},
		"MakeCall": func() (*Result, error) {
			return MakeCall(context.Background(), d, "attachment", id, "pw", "", home, noSecrets)
		},
	} {
		res, err := answer()
		if res != nil || reason(err) != BadParam || !strings.Contains(err.Error(), "the call names a file answer") {
			t.Fatalf("%s of a file call = %+v, %v", name, res, err)
		}
	}
	if _, statErr := os.Stat(ran); statErr == nil {
		t.Fatal("the command ran for a call that answers with a file, with no directory to write it in")
	}
}
