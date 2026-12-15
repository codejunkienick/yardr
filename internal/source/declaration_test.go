package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// pushover is the file of the design this package was built for
// (yardr-1481), whole.
const pushover = `name: pushover
about: A push to a person's phone through Pushover.
base: https://api.pushover.net/1
credential:
  env: PUSHOVER_TOKEN                 # the application's token: the name, never the value
calls:
  message:
    kind: update
    about: One push to one person
    params:
      user:  { type: string, pattern: "^[A-Za-z0-9]{30}$" }
      title: { type: string, max: 250 }
      text:  { type: string, max: 1024 }
      link:  { type: string, max: 512, optional: true }
    request:
      method: POST
      path: /messages.json
      body: { token: "{credential}", user: "{user}", title: "{title}", message: "{text}", url: "{link}" }
notify:
  call: message
  address: { param: user, env: PUSHOVER_USER }   # the person's own key, read from the user's env_file
  title: title                                   # yardr's value -> the call's parameter
  text: text
  link: link
`

// crm is the worked example of the declaration format (yardr-3e8x).
const crm = `name: crm
about: The customer system. Customers by id; notes on a customer.
base: https://crm.example.com/api/v2
credential:
  env: CRM_TOKEN                                  # the name, never the value
  header: "Authorization: Bearer {credential}"
check: ping                                       # a read call without parameters, for source check
calls:
  ping:     { kind: read, request: { method: GET, path: /me } }
  customer:
    kind: read
    about: Look a customer up by id
    params: { id: { type: string, pattern: "^[0-9]{1,12}$" } }
    request: { method: GET, path: "/customers/{id}" }
    answer: { select: [id, name, plan, owner, open_tickets] }
  note:
    kind: update
    about: Add a note to a customer
    params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 } }
    request: { method: POST, path: "/customers/{id}/notes", body: { text: "{text}" } }
`

func TestParsePushover(t *testing.T) {
	d, err := Parse("pushover.yaml", []byte(pushover))
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "pushover" || d.Base != "https://api.pushover.net/1" || d.Credential == nil || d.Credential.Env != "PUSHOVER_TOKEN" || d.Credential.Header != "" || d.Check != "" {
		t.Fatalf("declaration = %+v", d)
	}
	if n := d.Notify; n == nil || n.Call != "message" || n.Address != "user" || n.AddressEnv != "PUSHOVER_USER" ||
		n.Title != "title" || n.Text != "text" || n.Link != "link" || len(n.Image) != 0 {
		t.Fatalf("notify = %+v", n)
	}
	c, ok := d.Call("message")
	if !ok || len(d.Calls) != 1 || c.Kind != Update || c.Request.Line() != "POST /messages.json" || c.Answer.Max != AnswerMax {
		t.Fatalf("call = %+v", c)
	}
	if len(c.Params) != 4 || c.Params[0].Name != "user" || c.Params[0].Pattern == "" || c.Params[1].Max != 250 || !c.Params[3].Optional || c.Params[2].Optional {
		t.Fatalf("params = %+v", c.Params)
	}
	body, _ := c.Request.Body.(map[string]any)
	if body["token"] != CredentialMark || body["message"] != "{text}" || len(body) != 5 {
		t.Fatalf("body = %v", c.Request.Body)
	}
	t.Run("image command", testParseNotifyImage)
}

// Image is the command that tells with a picture: one of the declaration's
// commands, so its file is copied and shown as every command file is.
// Absent, every message goes through the call.
func testParseNotifyImage(t *testing.T) {
	with := strings.Replace(pushover, "  link: link\n", "  link: link\n  image: [push/notify, image]\n", 1)
	d, err := Parse("pushover.yaml", []byte(with))
	if err != nil {
		t.Fatal(err)
	}
	if n := d.Notify; n == nil || strings.Join(n.Image, " ") != "push/notify image" {
		t.Fatalf("notify = %+v", n)
	}
	var keys []string
	for _, c := range d.Commands() {
		keys = append(keys, c.Key+" "+strings.Join(c.Argv, " "))
	}
	if strings.Join(keys, " ") != "notify.image push/notify image" {
		t.Fatalf("commands = %v", keys)
	}
}

func TestParseCRM(t *testing.T) {
	d, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	if d.Check != "ping" || d.Credential.Header != "Authorization: Bearer {credential}" || len(d.Calls) != 3 || d.Notify != nil {
		t.Fatalf("declaration = %+v", d)
	}
	if c, _ := d.Call("customer"); c.Kind != Read || len(c.Answer.Select) != 5 || c.Request.Path != "/customers/{id}" {
		t.Fatalf("customer = %+v", c)
	}
	if d.Calls[0].Name != "ping" || d.Calls[2].Name != "note" {
		t.Fatalf("calls are not in file order: %+v", d.Calls)
	}
	// answer.errors names the dot paths a refusal keeps, beside select.
	withErrors := strings.Replace(crm, "answer: { select: [id, name, plan, owner, open_tickets] }",
		"answer: { select: [id, name], errors: [error.message, error.status] }", 1)
	if withErrors == crm {
		t.Fatal("the CRM file has no select to extend with errors")
	}
	d, err = Parse("crm.yaml", []byte(withErrors))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Call("customer"); strings.Join(c.Answer.Select, ",") != "id,name" ||
		strings.Join(c.Answer.Errors, ",") != "error.message,error.status" || c.Answer.Max != AnswerMax {
		t.Fatalf("customer with errors = %+v", c.Answer)
	}
}

func TestParseNeeds(t *testing.T) {
	d, err := Parse("crm.yaml", []byte(crm+"needs:\n  - { program: gws, env: GWS_BIN, any: [~/.local/bin/gws, /opt/gws/bin/gws], install: [install-gws] }\n  - { program: acme-cli, install: [/opt/acme/install, --quiet] }\n  - { program: jq }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Needs) != 3 || d.Needs[0].Program != "gws" || d.Needs[0].Env != "GWS_BIN" ||
		strings.Join(d.Needs[0].Install, " ") != "install-gws" ||
		d.Needs[1].Program != "acme-cli" || d.Needs[1].Env != "" ||
		strings.Join(d.Needs[1].Install, " ") != "/opt/acme/install --quiet" {
		t.Fatalf("needs = %+v", d.Needs)
	}
	// The places a program may stand are read in file order, a ~/ one as
	// written (the home is the machine's, read when NeedPath looks), and
	// kept in the JSON a declaration is kept in.
	if want := []string{"~/.local/bin/gws", "/opt/gws/bin/gws"}; !slices.Equal(d.Needs[0].Any, want) || d.Needs[1].Any != nil {
		t.Fatalf("any = %q and %q, want %q and none", d.Needs[0].Any, d.Needs[1].Any, want)
	}
	var kept Need
	if raw, err := json.Marshal(d.Needs[0]); err != nil || json.Unmarshal(raw, &kept) != nil || !slices.Equal(kept.Any, d.Needs[0].Any) {
		t.Fatalf("the need's any is kept as %+v, %v", kept, err)
	}
	// A need may name no install, for a program the machine's package
	// manager has: it is read, carries no command, and is kept without the
	// key, so the declaration's JSON never says an install of null.
	if jq := d.Needs[2]; jq.Program != "jq" || jq.Install != nil {
		t.Fatalf("a need with no install = %+v, want jq alone", jq)
	}
	if raw, err := json.Marshal(d.Needs[2]); err != nil || string(raw) != `{"program":"jq"}` {
		t.Fatalf("the need with no install is kept as %s, %v", raw, err)
	}
	// Each install is one of the declaration's commands, so a relative
	// one is carried as every command file is.
	var keys []string
	for _, c := range d.Commands() {
		keys = append(keys, c.Key)
	}
	if !slices.Contains(keys, "needs.gws") || !slices.Contains(keys, "needs.acme-cli") {
		t.Fatalf("commands = %v, want both needs installs among them", keys)
	}
	if slices.Contains(keys, "needs.jq") {
		t.Fatalf("commands = %v: a need with no install is no command", keys)
	}
	plain, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Needs) != 0 || len(plain.MissingNeeds()) != 0 {
		t.Fatalf("a declaration with no needs reads needs: %+v", plain.Needs)
	}
}

// A file answer is the answer's bytes, not JSON: a read call may name it,
// answered by a request (with errors for a refusal, and with build beside it
// as any request call may) or by a command (run), and it is refused with
// select and on an update, each at the file key with its line.
func TestParseFileAnswer(t *testing.T) {
	const plain = `name: files
base: https://files.example.com
credential: { env: FILES_TOKEN, header: "Authorization: Bearer {credential}" }
calls:
  content:
    kind: read
    params: { id: { type: string } }
    request: { method: GET, path: "/files/{id}/content" }
    answer: { file: true, errors: [error.message] }
`
	d, err := Parse("files.yaml", []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Call("content"); !c.Answer.File || c.Kind != Read || len(c.Answer.Select) != 0 ||
		strings.Join(c.Answer.Errors, ",") != "error.message" || c.Answer.Max != AnswerMax || len(c.Build) != 0 || len(c.Run) != 0 {
		t.Fatalf("file call = %+v", c)
	}
	// The flag survives the JSON a declaration is kept in, as select does.
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var kept Declaration
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if c, _ := kept.Call("content"); !c.Answer.File {
		t.Fatalf("file did not survive storage JSON: %+v", c.Answer)
	}
	built := strings.Replace(plain, "request: { method: GET, path: \"/files/{id}/content\" }",
		"request: { method: GET, path: \"/files/{id}/content\" }\n    build: [files/build]", 1)
	d, err = Parse("files.yaml", []byte(built))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Call("content"); !c.Answer.File || strings.Join(c.Build, " ") != "files/build" || c.Request.Body != nil {
		t.Fatalf("file call with build = %+v", c)
	}
	// A command answers it as well: the file is what the command writes, so
	// the call names no request, and the flag survives storage as before.
	const runFile = `name: files
base: https://files.example.com
calls:
  content:
    kind: read
    params: { id: { type: string } }
    run: [files/get]
    answer: { file: true }
`
	d, err = Parse("files.yaml", []byte(runFile))
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Call("content"); !c.Answer.File || c.Kind != Read || strings.Join(c.Run, " ") != "files/get" || len(c.Answer.Select) != 0 || c.Request.Path != "" {
		t.Fatalf("file call with run = %+v", c)
	}
	raw, err = json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	kept = Declaration{}
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if c, _ := kept.Call("content"); !c.Answer.File || len(c.Run) != 1 {
		t.Fatalf("file call with run did not survive storage JSON: %+v", c)
	}
	for _, tc := range []struct {
		name, text, key, want string
	}{
		{"with select", strings.Replace(plain, "answer: { file: true, errors: [error.message] }", "answer: { file: true, select: [id] }", 1),
			"calls.content.answer.file", "a file call has no select"},
		{"run with select", strings.Replace(runFile, "answer: { file: true }", "answer: { file: true, select: [id] }", 1),
			"calls.content.answer.file", "a file call has no select"},
		{"run on an update", strings.Replace(runFile, "kind: read", "kind: update", 1),
			"calls.content.answer.file", "a file call is a read"},
		{"run beside a request", strings.Replace(runFile, "run: [files/get]", "run: [files/get]\n    request: { method: GET, path: /x }", 1),
			"calls.content.request", "a call names request or run, never both"},
		{"run beside a build", strings.Replace(runFile, "run: [files/get]", "run: [files/get]\n    build: [files/build]", 1),
			"calls.content.build", "a call names build or run, never both"},
		{"on an update", strings.Replace(plain, "kind: read", "kind: update", 1),
			"calls.content.answer.file", "a file call is a read"},
		{"body beside build", strings.Replace(built, `path: "/files/{id}/content" }`, `path: "/files/{id}/content", body: { text: value } }`, 1),
			"calls.content.build", "a call names request.body or build, never both"},
		{"not a boolean", strings.Replace(plain, "file: true", "file: yes", 1),
			"calls.content.answer.file", "want true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Parse("files.yaml", []byte(tc.text))
			var errs Errors
			if !errors.As(err, &errs) || d != nil {
				t.Fatalf("Parse = %+v, %v; want it refused", d, err)
			}
			for _, e := range errs {
				if e.Key == tc.key && strings.Contains(e.Msg, tc.want) && e.Line > 0 && e.File == "files.yaml" {
					return
				}
			}
			t.Fatalf("no error at %s with %q in:\n%v", tc.key, tc.want, err)
		})
	}
}

// A default is a typed value sent when its parameter is left out, and makes
// the parameter optional to callers.
func TestParseParameterDefaults(t *testing.T) {
	const text = `name: defaults
base: https://example.com
calls:
  set:
    kind: update
    params:
      phrase: { type: string, default: "hello", max: 10 }
      count: { type: int, default: 0 }
      notify: { type: bool, default: false }
      role: { type: enum, values: [reader, commenter], default: reader }
    request:
      method: POST
      path: /set
      body: { phrase: "{phrase}", count: "{count}", notify: "{notify}", role: "{role}" }
`
	d, err := Parse("defaults.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.Call("set")
	for i, want := range []string{`"hello"`, "0", "false", `"reader"`} {
		p := c.Params[i]
		if !p.Optional || string(p.Default) != want {
			t.Errorf("parameter %s = %+v, want optional default %s", p.Name, p, want)
		}
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip Declaration
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatal(err)
	}
	got, _ := roundTrip.Call("set")
	if string(got.Params[2].Default) != "false" || !got.Params[2].Optional {
		t.Fatalf("false default did not survive storage JSON: %+v", got.Params[2])
	}
}

func TestParseRefusesInvalidParameterDefaults(t *testing.T) {
	const file = `name: defaults
base: https://example.com
calls:
  set:
    kind: update
    params:
      value: { type: %s, %s }
    request: { method: POST, path: /set, body: { value: "{value}" } }
`
	for _, tc := range []struct{ typ, setting, want string }{
		{"bool", `default: "false"`, "want true or false"},
		{"enum", "values: [reader, commenter], default: writer", "default is one of reader, commenter"},
		{"string", `default: too-long, max: 3`, "default is 8 characters, and at most 3"},
		{"file", `default: 42`, "want a file default, got int 42"},
	} {
		_, err := Parse("defaults.yaml", []byte(fmt.Sprintf(file, tc.typ, tc.setting)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s: err = %v, want %q", tc.typ, tc.setting, err, tc.want)
		}
	}
}

// A file parameter is a path on the machine, bounded in bytes; its body
// goes as an upload, not as JSON, and as the file's own bytes where the
// body is that parameter alone.
func TestParseFileParameter(t *testing.T) {
	const text = `name: docs
base: https://docs.example.com
credential: { env: DOCS_TOKEN, header: "Authorization: Bearer {credential}" }
calls:
  send:
    kind: update
    params:
      chat: { type: string, pattern: "^[0-9]+$" }
      path: { type: file, max: 52428800 }
      caption: { type: string, max: 1024, optional: true }
      cover: { type: file, default: "cover.png" }
    request:
      method: POST
      path: /send
      body: { chat_id: "{chat}", document: "{path}", caption: "{caption}", cover: "{cover}" }
  put:
    kind: update
    params:
      bundle: { type: file, max: 1048576 }
    request: { method: POST, path: /put, body: "{bundle}" }
  putdefault:
    kind: update
    params:
      bundle: { type: file, default: "bundle.bin" }
    request: { method: POST, path: /put, body: "{bundle}" }
`
	d, err := Parse("docs.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.Call("send")
	if !c.hasFileParam() {
		t.Fatal("a body naming a file parameter is not an upload")
	}
	if _, raw := c.rawFile(); raw {
		t.Fatal("a body of several values is the file's raw bytes")
	}
	// A body that is one file parameter and nothing else is that file,
	// whether the parameter must be given or has a default.
	for _, name := range []string{"put", "putdefault"} {
		put, _ := d.Call(name)
		if p, raw := put.rawFile(); !raw || p.Name != "bundle" || !put.hasFileParam() {
			t.Errorf("%s: rawFile = %+v, %v; want the bundle parameter as the raw body", name, p, raw)
		}
	}
	if put, _ := d.Call("put"); put.Params[0].Max != 1048576 || put.Request.Body != "{bundle}" {
		t.Fatalf("put = %+v, want a file of at most 1048576 bytes as the body \"{bundle}\"", put)
	}
	byName := map[string]Param{}
	for _, p := range c.Params {
		byName[p.Name] = p
	}
	if p := byName["path"]; p.Type != "file" || p.Max != 52428800 || p.Optional {
		t.Fatalf("path = %+v, want a required file of at most 52428800 bytes", p)
	}
	if p := byName["caption"]; p.Type != "string" || p.Max != 1024 || !p.Optional {
		t.Fatalf("caption = %+v, want an optional string of at most 1024", p)
	}
	if p := byName["cover"]; p.Type != "file" || !p.Optional || string(p.Default) != `"cover.png"` {
		t.Fatalf("cover = %+v, want an optional file defaulting to cover.png", p)
	}
	n, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	note, _ := n.Call("note")
	if note.hasFileParam() {
		t.Fatal("a body naming no file parameter is an upload")
	}
}

// A file whose service takes the credential in the request path says so
// (credential.in_path: true), and then a path may name {credential} as a
// whole segment or as part of one. A query refuses one either way.
func TestParseCredentialInPath(t *testing.T) {
	text := strings.Replace(crm, "  header: \"Authorization: Bearer {credential}\"\n", "  in_path: true\n", 1)
	text = strings.Replace(text, `path: "/customers/{id}/notes"`, `path: "/t{credential}/notes/{id}"`, 1)
	d, err := Parse("inpath.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Credential == nil || !d.Credential.InPath {
		t.Fatalf("credential = %+v", d.Credential)
	}
	if c, _ := d.Call("note"); c.Request.Path != "/t{credential}/notes/{id}" {
		t.Fatalf("path = %q", c.Request.Path)
	}
}

// webhook is a service whose address is its secret: the credential is the
// URL every call goes to, so the file names no base and a call no path of
// its own (or the path /, which says the same).
const webhook = `name: webhook
about: Any service that takes a POST at a URL.
credential:
  env: WEBHOOK_URL
  url: true
calls:
  send:
    kind: update
    about: POST an object to the URL
    params: { text: { type: string, max: 200 } }
    request: { method: POST, body: { text: "{text}" } }
  ping:
    kind: update
    request: { method: POST, path: / }
  tagged:
    kind: update
    params: { tag: { type: string, max: 20 } }
    request: { method: POST, query: { tag: "{tag}" }, body: { a: 1 } }
`

// A credential that is the address needs no base, and no path: the file
// reads with a call's path left out or written /, which are the same, and
// says where its calls go in words, since the address is a secret and is
// in no file.
func TestParseCredentialURL(t *testing.T) {
	d, err := Parse("webhook.yaml", []byte(webhook))
	if err != nil {
		t.Fatal(err)
	}
	if d.Base != "" || d.Credential == nil || !d.Credential.URL || d.Credential.Env != "WEBHOOK_URL" {
		t.Fatalf("declaration = %+v, credential %+v", d, d.Credential)
	}
	if got := d.Address(); got != "the URL in WEBHOOK_URL" {
		t.Fatalf("address = %q", got)
	}
	// A URL credential alone is the routine pack's giving shape: its Go
	// adapter reads the URL, and there are no calls or unrelated keys.
	const routine = "name: routine\ncredential: { env: ROUTINE_URL, url: true }\n"
	alone, err := Parse("routine.yaml", []byte(routine))
	if err != nil || alone.Credential == nil || !alone.Credential.URL || alone.Base != "" || len(alone.Calls) != 0 {
		t.Fatalf("URL credential alone = %+v, %v", alone, err)
	}
	if _, err := Parse("routine.yaml", []byte(routine+"identity: { fold: lower }\n")); err == nil || !strings.Contains(err.Error(), "calls: missing") {
		t.Fatalf("URL credential with identity was accepted: %v", err)
	}
	for _, name := range []string{"send", "ping", "tagged"} {
		c, ok := d.Call(name)
		if !ok || c.Request.Path != "/" || c.Request.Line() != "POST /" {
			t.Errorf("call %s = %+v: want the path /, left out or written", name, c)
		}
	}
	// What a file names as its base is words in its place, and the flag
	// survives the JSON the declaration is shown in.
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var again Declaration
	if err := json.Unmarshal(raw, &again); err != nil || !again.Credential.URL || again.Address() != d.Address() {
		t.Fatalf("round trip = %+v, %v", again.Credential, err)
	}
	// url: false is a credential like any other, with its base.
	plain, err := Parse("crm.yaml", []byte(strings.Replace(crm, "  env: CRM_TOKEN ", "  url: false\n  env: CRM_TOKEN ", 1)))
	if err != nil || plain.Credential.URL || plain.Address() != "https://crm.example.com/api/v2" {
		t.Fatalf("url: false = %+v, %v", plain, err)
	}
}

// What contradicts a credential that is the address is refused where the
// file is read: a base beside it, a header, a path or a mint to put it
// through, a path of a call beyond /, the credential written into a call's
// request, and a file that names neither a base nor the address.
func TestParseRefusesACredentialThatIsTheAddress(t *testing.T) {
	with := func(old, new string) string {
		if !strings.Contains(webhook, old) {
			t.Fatalf("the webhook file has no %q", old)
		}
		return strings.Replace(webhook, old, new, 1)
	}
	for _, tc := range []struct {
		name, text, key, want string
	}{
		{"a base beside it", with("credential:", "base: https://hooks.example.com\ncredential:"),
			"base", "the credential is the address every call goes to (credential.url: true), so the file names no base beside it"},
		{"region bases beside it", with("credential:", "bases:\n  eu: https://eu.hooks.example.com\ncredential:"),
			"bases", "the credential is the address every call goes to (credential.url: true), so the file names no bases beside it"},
		{"a base_template beside it", with("credential:", "base_template: https://{host}/hooks\ncredential:"),
			"base_template", "the credential is the address every call goes to (credential.url: true), so the file names no base_template beside it"},
		{"a header to send it in", with("  url: true", "  url: true\n  header: \"X-Hook: {credential}\""),
			"credential.header", "the credential is the address every call goes to (url: true), and is not sent in a header"},
		{"a path to put it in", with("  url: true", "  url: true\n  in_path: true"),
			"credential.in_path", "and is not put in a path"},
		{"a mint", with("  url: true", "  url: true\n  mint: [HOOK_ID, HOOK_KEY]"),
			"credential.mint", "and is not minted"},
		{"a second variable for updates", with("  url: true", "  url: true\n  update_env: WEBHOOK_SEND_URL"),
			"credential.update_env", "and is not given a second variable for updates"},
		{"url that is no boolean", with("  url: true", "  url: yes"),
			"credential.url", "want true or false"},
		{"a path beyond /", with("request: { method: POST, path: / }", "request: { method: POST, path: /hooks }"),
			"calls.ping.request.path", `"/hooks": the credential is the address the call goes to (credential.url: true), so the call has no path of its own: leave it out, or write /`},
		{"a path with a parameter", with("request: { method: POST, path: / }", "request: { method: POST, path: \"/{text}\" }"),
			"calls.ping.request.path", "so the call has no path of its own"},
		{"the credential in a query", with(`query: { tag: "{tag}" }`, `query: { tag: "{credential}" }`),
			"calls.tagged.request.query.tag", "{credential} in a query: the credential is the address the call goes to (credential.url: true), and is sent nowhere else"},
		{"the credential in a body", with(`body: { a: 1 }`, `body: { a: "{credential}" }`),
			"calls.tagged.request.body.a", "{credential} in a body: the credential is the address the call goes to (credential.url: true), and is sent nowhere else"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Parse("webhook.yaml", []byte(tc.text))
			var errs Errors
			if !errors.As(err, &errs) || d != nil {
				t.Fatalf("Parse = %+v, %v; want it refused", d, err)
			}
			for _, e := range errs {
				if e.Key == tc.key && strings.Contains(e.Msg, tc.want) && e.Line > 0 {
					return
				}
			}
			t.Fatalf("no error at %s with %q in:\n%v", tc.key, tc.want, err)
		})
	}
	// With url left out the file names its base, as before, and the
	// message says there is another way to be a source's address.
	_, err := Parse("webhook.yaml", []byte(with("  url: true\n", "")))
	if err == nil || !strings.Contains(err.Error(), "base: missing: the address every call's path is under (https://…), or credential.url: true where the credential is the address itself") {
		t.Fatalf("without url or a base: %v", err)
	}
}

// A service in several regions declares each region's base beside its
// own: the source setting base names one of them, "" for the base
// itself, and anything else is refused with the names the file has.
func TestParseBases(t *testing.T) {
	text := strings.Replace(crm, "base: https://crm.example.com/api/v2\n",
		"base: https://crm.example.com/api/v2\nbases:\n  us: https://crm.example.com/api/v2\n  eu: https://eu.crm.example.com/api/v2\n", 1)
	d, err := Parse("crm.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Base != "https://crm.example.com/api/v2" || len(d.Bases) != 2 ||
		d.Bases["us"] != "https://crm.example.com/api/v2" || d.Bases["eu"] != "https://eu.crm.example.com/api/v2" {
		t.Fatalf("bases = %+v under %q", d.Bases, d.Base)
	}
	if names := d.BaseNames(); len(names) != 2 || names[0] != "eu" || names[1] != "us" {
		t.Fatalf("names = %q", names)
	}
	if u, ok := d.BaseURL(""); !ok || u != d.Base {
		t.Fatalf(`BaseURL("") = %q, %v`, u, ok)
	}
	if u, ok := d.BaseURL("eu"); !ok || u != "https://eu.crm.example.com/api/v2" {
		t.Fatalf(`BaseURL("eu") = %q, %v`, u, ok)
	}
	if _, ok := d.BaseURL("xx"); ok {
		t.Fatalf(`BaseURL("xx") is held`)
	}
	if got := d.WithBase(""); got != d {
		t.Fatalf("WithBase(\"\") copies the declaration")
	}
	if got := d.WithBase("xx"); got != d {
		t.Fatalf(`WithBase("xx") is not the declaration itself`)
	}
	at := d.WithBase("eu")
	if at == d || at.Base != "https://eu.crm.example.com/api/v2" || at.Name != d.Name || len(at.Bases) != 2 {
		t.Fatalf("WithBase(eu) = %+v", at)
	}
	if err := d.CheckBase(""); err != nil {
		t.Fatalf(`CheckBase("") = %v`, err)
	}
	if err := d.CheckBase("eu"); err != nil {
		t.Fatalf(`CheckBase("eu") = %v`, err)
	}
	if err := d.CheckBase("xx"); err == nil || !strings.Contains(err.Error(), `(it has: eu, us)`) {
		t.Fatalf(`CheckBase("xx") = %v`, err)
	}
	plain, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.CheckBase("eu"); err == nil || !strings.Contains(err.Error(), "names no bases") {
		t.Fatalf(`CheckBase("eu") without bases = %v`, err)
	}
	t.Run("base template", testBaseTemplate)
	t.Run("path template", testPathTemplate)
}

// A service the operator may run on a machine of their own declares the
// address its host fills beside its base, which stays the default: the
// source setting host fills it, "" is the base itself, and a host is a name
// or an address with an optional port and nothing else. A host that makes an
// address a base may not be is refused in the checks' words, a private-LAN
// one over https is not refused, and a host the checks refuse leaves a call
// no address, never the base's.
func testBaseTemplate(t *testing.T) {
	text := strings.Replace(crm, "base: https://crm.example.com/api/v2\n",
		"base: https://crm.example.com/api/v2\nbase_template: https://{host}/api/v2/\n", 1)
	d, err := Parse("crm.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Base != "https://crm.example.com/api/v2" || d.BaseTemplate != "https://{host}/api/v2" {
		t.Fatalf("base = %q, template = %q", d.Base, d.BaseTemplate)
	}
	if got := d.WithHost(""); got != d {
		t.Fatalf(`WithHost("") copies the declaration`)
	}
	at := d.WithHost("crm.example.net")
	if at == d || at.Base != "https://crm.example.net/api/v2" || at.Name != d.Name || d.Base != "https://crm.example.com/api/v2" {
		t.Fatalf("WithHost(crm.example.net) = %+v, and the declaration is %q", at, d.Base)
	}
	plain, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.WithHost("crm.example.net"); got != plain {
		t.Fatalf("WithHost of a declaration with no template is not the declaration itself")
	}
	if err := plain.CheckHost("crm.example.net"); err == nil || !strings.Contains(err.Error(), "names no base_template") {
		t.Fatalf("CheckHost without a template = %v", err)
	}
	if err := d.CheckHost(""); err != nil {
		t.Fatalf(`CheckHost("") = %v`, err)
	}
	for _, host := range []string{"crm.example.net", "Crm-1.example.net:443", "nas.local", "192.168.1.20:8443", "10.0.0.5", "[fd00::1]:8443", "my_crm:8080"} {
		if err := d.CheckHost(host); err != nil {
			t.Errorf("CheckHost(%q) = %v", host, err)
		}
		if got, want := d.WithHost(host).Base, "https://"+host+"/api/v2"; got != want {
			t.Errorf("WithHost(%q).Base = %q, want %q", host, got, want)
		}
	}
	for host, want := range map[string]string{
		"https://crm.example.net": "a host has no scheme",
		"user@crm.example.net":    "the address it makes has a user or password in it",
		"user:pw@crm.example.net": "the address it makes has a user or password in it",
		"crm.example.net?x=1":     "the address it makes has a query or a fragment",
		"crm.example.net#x":       "the address it makes has a query or a fragment",
		"crm.example.net/..":      "the address it makes has a '..', '//' or '\\' in its path",
		"crm.example.net\\x":      "the address it makes is no address",
		"crm.example.net/x":       "a host is a name or an address with an optional port",
		"crm example":             "the address it makes is no address",
		"crm.example.net:http":    "the address it makes is no address",
		":8443":                   "a host is a name or an address with an optional port",
		"crm.example.net:0":       "the port is a number from 1 to 65535",
		"crm.example.net:99999":   "the port is a number from 1 to 65535",
	} {
		err := d.CheckHost(host)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), fmt.Sprintf("source crm: host=%q: ", host)) {
			t.Errorf("CheckHost(%q) = %v, want %q", host, err, want)
		}
		if got := d.WithHost(host).Base; got != "" {
			t.Errorf("WithHost(%q).Base = %q: a host the checks refuse is no address to send to", host, got)
		}
	}
	// A call of a source set to a host the checks refuse has no address to
	// go to: it is refused before anything is sent, and is never sent to the
	// base the operator did not choose.
	if _, err := Do(context.Background(), d.WithHost("user@crm.example.net"), "ping", nil, "tok", noSecrets); reason(err) != Refused || !strings.Contains(err.Error(), "its base is no address") {
		t.Errorf("a call to a host the checks refuse: %v", err)
	}
}

// A service that scopes its calls by site declares the address that site
// fills beside its base, which stays the default: the site setting fills one
// path segment of it, "" is the base itself, and a site is one segment and
// nothing else. A site that makes an address a base may not be is refused in
// the checks' words, and a site the checks refuse leaves a call no address,
// never the base's. The filled segment is what the declaration remembers
// (FilledSite), and the unfilled declaration remembers none, so a credential
// is keyed to the segment only where an operator typed one.
func testPathTemplate(t *testing.T) {
	text := strings.Replace(crm, "base: https://crm.example.com/api/v2\n",
		"base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/ex/{site}/api/v2/\n", 1)
	d, err := Parse("crm.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Base != "https://crm.example.com/api/v2" || d.PathTemplate != "https://crm.example.com/ex/{site}/api/v2" {
		t.Fatalf("base = %q, template = %q", d.Base, d.PathTemplate)
	}
	if got := d.WithSite(""); got != d {
		t.Fatalf(`WithSite("") copies the declaration`)
	}
	if d.FilledSite() != "" {
		t.Fatalf("an unfilled declaration remembers the site %q", d.FilledSite())
	}
	at := d.WithSite("cloud-1")
	if at == d || at.Base != "https://crm.example.com/ex/cloud-1/api/v2" || at.FilledSite() != "cloud-1" || d.Base != "https://crm.example.com/api/v2" || d.FilledSite() != "" {
		t.Fatalf("WithSite(cloud-1) = %+v, and the declaration is %q", at, d.Base)
	}
	plain, err := Parse("crm.yaml", []byte(crm))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.WithSite("cloud-1"); got != plain {
		t.Fatalf("WithSite of a declaration with no path template is not the declaration itself")
	}
	if err := plain.CheckSite("cloud-1"); err == nil || !strings.Contains(err.Error(), "names no path_template") {
		t.Fatalf("CheckSite without a template = %v", err)
	}
	if err := d.CheckSite(""); err != nil {
		t.Fatalf(`CheckSite("") = %v`, err)
	}
	for _, site := range []string{"cloud-1", "CLOUD_1.example~x", "10.0.0.5", "a"} {
		if err := d.CheckSite(site); err != nil {
			t.Errorf("CheckSite(%q) = %v", site, err)
		}
		if got, want := d.WithSite(site).Base, "https://crm.example.com/ex/"+site+"/api/v2"; got != want {
			t.Errorf("WithSite(%q).Base = %q, want %q", site, got, want)
		}
	}
	for site, want := range map[string]string{
		"cloud-1/extra": "a site is one path segment",
		"cloud-1?x=1":   "the address it makes has a query or a fragment",
		"cloud-1#x":     "the address it makes has a query or a fragment",
		"..":            "the address it makes has a '..', '//' or '\\' in its path",
		".":             "the address it makes has a '..', '//' or '\\' in its path",
		"cloud 1":       "a site is one path segment",
		"%2f":           "the address it makes has a '..', '//' or '\\' in its path",
		"a\\b":          "the address it makes has a '..', '//' or '\\' in its path",
	} {
		err := d.CheckSite(site)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), fmt.Sprintf("source crm: site=%q: ", site)) {
			t.Errorf("CheckSite(%q) = %v, want %q", site, err, want)
		}
		if got := d.WithSite(site).Base; got != "" {
			t.Errorf("WithSite(%q).Base = %q: a site the checks refuse is no address to send to", site, got)
		}
	}
	if _, err := Do(context.Background(), d.WithSite("a/b"), "ping", nil, "tok", noSecrets); reason(err) != Refused || !strings.Contains(err.Error(), "its base is no address") {
		t.Errorf("a call to a site the checks refuse: %v", err)
	}
}

// Every refusal of a declaration, each with a message that names the
// cause, at the key and the line it is on.
func TestParseRefuses(t *testing.T) {
	// with is the CRM file with one line replaced.
	with := func(old, new string) string {
		if !strings.Contains(crm, old) {
			t.Fatalf("the CRM file has no %q", old)
		}
		return strings.Replace(crm, old, new, 1)
	}
	// withFile is the CRM file with a file parameter f on the note call
	// and its request's tail replaced by tail.
	withFile := func(tail string) string {
		text := with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 } }`,
			`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 }, f: { type: file } }`)
		return strings.Replace(text, `body: { text: "{text}" } }`, tail, 1)
	}
	for _, tc := range []struct {
		name, text, key, want string
	}{
		{"the credential in a path", with(`path: "/customers/{id}" }`, `path: "/customers/{id}/{credential}" }`),
			"calls.customer.request.path", "{credential} in a path: a credential there is in the logs of every server on the way"},
		{"the credential in a query", with(`path: "/customers/{id}" }`, `path: "/customers/{id}", query: { key: "{credential}" } }`),
			"calls.customer.request.query.key", "{credential} in a query"},
		{"the credential in a query of a file with in_path", strings.Replace(with(`path: "/customers/{id}" }`, `path: "/customers/{id}", query: { key: "{credential}" } }`),
			"  header: \"Authorization: Bearer {credential}\"\n", "  header: \"Authorization: Bearer {credential}\"\n  in_path: true\n", 1),
			"calls.customer.request.query.key", "{credential} in a query"},
		{"in_path that is no boolean", with(`  header: "Authorization: Bearer {credential}"`, "  in_path: yes\n  header: \"Authorization: Bearer {credential}\""),
			"credential.in_path", "want true or false"},
		{"the credential as a part of a body's value", with(`body: { text: "{text}" }`, `body: { text: "{text}", auth: "Bearer {credential}" }`),
			"calls.note.request.body.auth", "{credential} is a whole value of a body"},
		{"the credential in a body of a file that names none", strings.Replace(with(`body: { text: "{text}" }`, `body: { text: "{text}", auth: "{credential}" }`),
			"credential:\n  env: CRM_TOKEN                                  # the name, never the value\n  header: \"Authorization: Bearer {credential}\"\n", "", 1),
			"calls.note.request.body.auth", "the file names no credential"},
		{"a parameter in the credential's header", with(`header: "Authorization: Bearer {credential}"`, `header: "Authorization: Bearer {credential} {id}"`),
			"credential.header", "a parameter never reaches a header"},
		{"a credential written into the file", with("env: CRM_TOKEN ", "env: s3cr3t-value "),
			"credential.env", "never the credential"},
		{"plain http to another machine", with("base: https://crm.example.com/api/v2", "base: http://crm.example.com/api/v2"),
			"base", "http:// is for a stand-in on this machine only"},
		{"no http at all", with("base: https://crm.example.com/api/v2", "base: ftp://crm.example.com/api/v2"),
			"base", "ftp:// is not https://"},
		{"a password in the base", with("base: https://crm.example.com/api/v2", "base: https://me:pw@crm.example.com/api/v2"),
			"base", "the credential is named under credential"},
		{"a path that is an address", with(`path: "/customers/{id}" }`, `path: "https://elsewhere.example.com/{id}" }`),
			"calls.customer.request.path", "is an address, not a path"},
		{"a path of another host", with(`path: "/customers/{id}" }`, `path: "//elsewhere.example.com/{id}" }`),
			"calls.customer.request.path", "is an address, not a path"},
		{"a path that leaves the base", with(`path: "/customers/{id}" }`, `path: "/../admin/{id}" }`),
			"calls.customer.request.path", "leaves the source's base"},
		{"a query written into the path", with(`path: "/customers/{id}" }`, `path: "/customers?id={id}" }`),
			"calls.customer.request.path", "a query is under query"},
		{"a parameter that is not declared", with(`path: "/customers/{id}" }`, `path: "/customers/{id}/{other}" }`),
			"calls.customer.request.path", "{other} is no parameter of the call customer"},
		{"a parameter that is not declared, in a body", with(`body: { text: "{text}" }`, `body: { text: "{text}", by: [ "{who}" ] }`),
			"calls.note.request.body.by", "{who} is no parameter of the call note"},
		{"a file in a path", with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" } }`, `params: { id: { type: file } }`),
			"calls.customer.request.path", "{id} is a file: it stands as a value of the body, which is sent as one upload, not in a path"},
		{"a file in a query", withFile(`body: { text: "{text}" }, query: { doc: "{f}" } }`),
			"calls.note.request.query.doc", "{f} is a file: it stands as a value of the body, which is sent as one upload, not in a query"},
		{"a file as a part of a body's value", withFile(`body: { text: "see {f}: {text}" } }`),
			"calls.note.request.body.text", "{f} is a file: it stands alone as a value, which is sent as one upload"},
		{"a file under another key of a body", withFile(`body: { text: "{text}", meta: { doc: "{f}" } } }`),
			"calls.note.request.body.meta.doc", "{f} is a file: it stands as a value of the body's mapping, which is sent as one upload"},
		{"a file in a list of a body", withFile(`body: { text: "{text}", docs: [ "{f}" ] } }`),
			"calls.note.request.body.docs", "{f} is a file: it stands as a value of the body's mapping, which is sent as one upload"},
		// A file alone as the whole body is read (the raw body): what is left
		// of that form to refuse is text around the mark, a list, and a file
		// that may not be given, for which there would be no body to send.
		{"a file with text around it as the whole body", withFile(`body: "see {f}" }`),
			"calls.note.request.body", "{f} is a file: it stands alone as a value, which is sent as one upload, or alone as the whole body, which is sent as it is"},
		{"a file in a list as the whole body", withFile(`body: [ "{f}" ] }`),
			"calls.note.request.body", "{f} is a file: it stands as a value of the body's mapping, which is sent as one upload, or alone as the whole body, which is sent as it is"},
		{"an optional file as the whole body", strings.Replace(withFile(`body: "{f}" }`), "f: { type: file }", "f: { type: file, optional: true }", 1),
			"calls.note.request.body", "{f} is optional, and it is the whole body"},
		{"a secret-file as the whole body", strings.Replace(with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 } }`,
			`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 }, s: { type: secret-file } }`),
			`body: { text: "{text}" }`, `body: "{s}"`, 1),
			"calls.note.request.body", "{s} is a secret-file: it stands as a value of the body's mapping"},
		{"a pattern on a file", with(`text: { type: string, max: 2000 }`, `text: { type: file, pattern: "^[a-z]+$" }`),
			"calls.note.params.text.pattern", "is for a parameter of type string, and this one is file"},
		{"json on a string", with(`text: { type: string, max: 2000 }`, `text: { type: string, max: 2000, json: true }`),
			"calls.note.params.text.json", "is for a parameter of type file, and this one is string"},
		{"a bound on a number", with(`text: { type: string, max: 2000 }`, `text: { type: int, max: 2000 }`),
			"calls.note.params.text.max", "is for a parameter of type string, file or secret-file, and this one is int"},
		{"a secret-file in a path", with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" } }`, `params: { id: { type: secret-file } }`),
			"calls.customer.request.path", "{id} is a secret-file: it stands as a value of the body, not in a path"},
		{"a secret-file as a part of a body's value", strings.Replace(with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 } }`,
			`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 }, s: { type: secret-file } }`),
			`body: { text: "{text}" }`, `body: { text: "see {s}: {text}" }`, 1),
			"calls.note.request.body.text", "{s} is a secret-file: it stands alone as a value"},
		{"a call with a file and a secret-file", strings.Replace(with(`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 } }`,
			`params: { id: { type: string, pattern: "^[0-9]{1,12}$" }, text: { type: string, max: 2000 }, f: { type: file }, s: { type: secret-file } }`),
			`body: { text: "{text}" }`, `body: { text: "{text}", doc: "{f}", key: "{s}" }`, 1),
			"calls.note", "a call names both a file and a secret-file parameter"},
		{"a logged secret-file", with(`text: { type: string, max: 2000 }`, `text: { type: secret-file, log: true }`),
			"calls.note.params.text.log", "a secret-file parameter is never logged"},
		{"a file bound of nothing", with(`text: { type: string, max: 2000 }`, `text: { type: file, max: 0 }`),
			"calls.note.params.text.max", "want a whole number from 1, got int 0"},
		{"a read call that deletes", with("ping:     { kind: read, request: { method: GET, path: /me } }", "ping:     { kind: read, request: { method: DELETE, path: /me } }"),
			"calls.ping.request.method", "DELETE in a call of kind read"},
		{"a name yardr has built in", with("name: crm", "name: token"),
			"name", "token is a source yardr has built in"},
		{"the name of the yards it is linked with", with("name: crm", "name: peer"),
			"name", "peer is a source yardr has built in (peer, token, yardr)"},
		{"a key it does not know", crm + "retries: 3\n",
			"retries", "unknown key"},
		{"an answer key it does not know", with("answer: { select: [id, name, plan, owner, open_tickets] }", "answer: { select: [id], retry: 3 }"),
			"calls.customer.answer.retry", "unknown key (known here: select, errors, max, file)"},
		{"a check that is an update", with("check: ping ", "check: note "),
			"check", "note is an update"},
		{"a check that needs a parameter", with("check: ping ", "check: customer "),
			"check", "customer needs a parameter"},
		{"a pattern that is none", with(`pattern: "^[0-9]{1,12}$" } }`+"\n    request: { method: GET", `pattern: "^[0-9" } }`+"\n    request: { method: GET"),
			"calls.customer.params.id.pattern", "error parsing regexp"},
		{"a call named as every read call", with("  ping:     {", "  read:     {"),
			"calls.read", "stands for every read call"},
		{"a region base over plain http", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbases:\n  eu: http://eu.crm.example.com/api/v2\n"),
			"bases.eu", "http:// is for a stand-in on this machine only"},
		{"a region base that is no address", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbases:\n  eu: eu-west\n"),
			"bases.eu", "is no address"},
		{"a region base named loosely", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbases:\n  EU: https://eu.crm.example.com/api/v2\n"),
			"bases.EU", "use lowercase letters"},
		{"no region base", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbases: {}\n"),
			"bases", "no base: bases names the regions' bases beside base, or is left out"},
		{"a template with no mark", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://crm.internal.example.com/api/v2\n"),
			"base_template", "want {host} once, where the host goes"},
		{"a template with the mark twice", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://{host}/{host}/api/v2\n"),
			"base_template", "want {host} once, where the host goes"},
		{"a template over plain http", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: http://{host}/api/v2\n"),
			"base_template", "{host} stands right after https://, as the whole host"},
		{"a template with the mark in a name", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://api.{host}/api/v2\n"),
			"base_template", "{host} stands right after https://, as the whole host"},
		{"a template with a port by the mark", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://{host}:8443/api/v2\n"),
			"base_template", "{host} is the whole host, so nothing but a / follows it"},
		{"a template with a query", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://{host}/api/v2?x=1\n"),
			"base_template", "the template with a host in it has a query or a fragment"},
		{"a template with dots in its path", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://{host}/../v2\n"),
			"base_template", "the template with a host in it has a '..', '//' or '\\' in its path"},
		{"a template that is no string", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: [https, host]\n"),
			"base_template", "want a string"},
		{"a template and no base", with("base: https://crm.example.com/api/v2\n", "base_template: https://{host}/api/v2\n"),
			"base", "missing: the address every call's path is under"},
		{"a host mark in a path", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\nbase_template: https://crm.example.com/{host}/api/v2\n"),
			"base_template", "{host} stands right after https://, as the whole host"},
		{"a path template with no mark", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/ex/cloud/api/v2\n"),
			"path_template", "want {site} once, where one path segment goes"},
		{"a path template with the mark twice", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/{site}/{site}/api/v2\n"),
			"path_template", "want {site} once, where one path segment goes"},
		{"a path template with the mark as the host", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://{site}/api/v2\n"),
			"path_template", "{site} is one path segment, not the host"},
		{"a path template with the mark in a segment", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/ex-{site}/api/v2\n"),
			"path_template", "{site} stands alone as one path segment"},
		{"a path template with the mark in the host", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://{site}.crm.example.com/api/v2\n"),
			"path_template", "{site} is one path segment, not the host"},
		{"a path template over plain http", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: http://crm.example.com/ex/{site}/api/v2\n"),
			"path_template", "the template with a site in it is plain http to a machine that is not this one"},
		{"a path template with a query", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/ex/{site}/api/v2?x=1\n"),
			"path_template", "the template with a site in it has a query or a fragment"},
		{"a path template with dots in its path", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: https://crm.example.com/{site}/../v2\n"),
			"path_template", "the template with a site in it has a '..', '//' or '\\' in its path"},
		{"a path template that is no string", with("base: https://crm.example.com/api/v2\n", "base: https://crm.example.com/api/v2\npath_template: [https, site]\n"),
			"path_template", "want a string"},
		{"a path template and no base", with("base: https://crm.example.com/api/v2\n", "path_template: https://crm.example.com/ex/{site}/api/v2\n"),
			"base", "missing: the address every call's path is under"},
		{"no calls", "name: x\nbase: https://x.example.com\n", "calls", "missing"},
		{"a need with no program", crm + "needs:\n  - { env: GWS_BIN, install: [install-gws] }\n",
			"needs.0.program", "missing: the program the source needs"},
		{"a need whose env is no variable name", crm + "needs:\n  - { program: gws, env: \"not a name\", install: [install-gws] }\n",
			"needs.0.env", "is no name of a variable"},
		{"a need named twice", crm + "needs:\n  - { program: gws, install: [install-gws] }\n  - { program: gws, install: [other] }\n",
			"needs.1", "program gws is named twice"},
		{"a need with no install named twice", crm + "needs:\n  - { program: jq }\n  - { program: jq }\n",
			"needs.1", "program jq is named twice"},
		{"needs that is no list", crm + "needs: gws\n",
			"needs", "want a list of the programs"},
		{"a need with an empty install", crm + "needs:\n  - { program: gws, install: [] }\n",
			"needs.0.install", "an empty list"},
		{"a need whose program has spaces", crm + "needs:\n  - { program: \"my tool\", install: [install-gws] }\n",
			"needs.0.program", "one word, on one line"},
		{"a need whose program is a path", crm + "needs:\n  - { program: /usr/bin/gws, install: [install-gws] }\n",
			"needs.0.program", "name the program on PATH"},
		{"a need whose any names a bare program", crm + "needs:\n  - { program: gws, any: [gws] }\n",
			"needs.0.any", `"gws" must be an absolute path or one under ~/`},
		{"a need whose any names a relative path", crm + "needs:\n  - { program: gws, any: [.local/bin/gws] }\n",
			"needs.0.any", `".local/bin/gws" must be an absolute path or one under ~/`},
		{"a need whose any names another user's home", crm + "needs:\n  - { program: gws, any: [\"~ada/bin/gws\"] }\n",
			"needs.0.any", "must be an absolute path or one under ~/"},
		{"a need whose any is no list", crm + "needs:\n  - { program: gws, any: /usr/local/bin/gws }\n",
			"needs.0.any", "want a list of absolute paths"},
		{"a need with an empty any", crm + "needs:\n  - { program: gws, any: [] }\n",
			"needs.0.any", "empty: list at least one absolute path"},
		{"a need whose any names a path twice", crm + "needs:\n  - { program: gws, any: [~/.local/bin/gws, ~/.local/bin/gws] }\n",
			"needs.0.any", "~/.local/bin/gws is listed twice"},
		{"a need whose any holds a line break", crm + "needs:\n  - { program: gws, any: [\"/opt/gws\\nbin\"] }\n",
			"needs.0.any", "holds U+000A, which is not printable"},
		{"a need whose any holds a tab", crm + "needs:\n  - { program: gws, any: [\"~/bin\\tgws\"] }\n",
			"needs.0.any", "holds U+0009, which is not printable"},
		{"an empty needs list", crm + "needs: []\n",
			"needs", "no program"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Parse("crm.yaml", []byte(tc.text))
			var errs Errors
			if !errors.As(err, &errs) || d != nil {
				t.Fatalf("Parse = %+v, %v; want it refused", d, err)
			}
			for _, e := range errs {
				if e.Key == tc.key && strings.Contains(e.Msg, tc.want) {
					if e.File != "crm.yaml" || e.Line == 0 {
						t.Fatalf("the error names no file and line: %+v", e)
					}
					return
				}
			}
			t.Fatalf("no error at %s with %q in:\n%v", tc.key, tc.want, err)
		})
	}
}

// An optional parameter is a whole value, which can be left out: not a
// segment of a path, nor a part of a text. One with a default is never left
// out, since the default is sent, so it stands wherever a required one does.
func TestParseRefusesAnOptionalParameterThatCannotBeLeftOut(t *testing.T) {
	const file = `name: x
base: https://x.example.com
calls:
  get:
    kind: read
    params: { id: %s }
    request: { method: GET, path: "%s", query: { q: "%s" }, body: { v: "%s" } }
`
	const (
		optional  = `{ type: string, optional: true }`
		defaulted = `{ type: string, default: "d" }`
	)
	// want is a part of the refusal; empty, that Parse reads the file.
	for _, tc := range []struct{ param, path, query, body, want string }{
		{optional, "/a/{id}", "{id}", "{id}", "a path has no place for a value that is not given"},
		{optional, "/a", "id-{id}", "{id}", "it stands alone as a value"},
		{optional, "/a", "{id}", "id {id}", "it stands alone as a value"},
		{optional, "/a", "{id}", "{id}", ""},
		// A row for each place, so that dropping the default from the rule
		// of any one of them fails its row.
		{defaulted, "/a/{id}", "{id}", "{id}", ""},
		{defaulted, "/a", "id-{id}", "{id}", ""},
		{defaulted, "/a", "{id}", "id {id}", ""},
		// A zero or false default is still a default.
		{`{ type: int, default: 0 }`, "/a/{id}", "id-{id}", "id {id}", ""},
		{`{ type: bool, default: false }`, "/a/{id}", "id-{id}", "id {id}", ""},
	} {
		_, err := Parse("x.yaml", []byte(fmt.Sprintf(file, tc.param, tc.path, tc.query, tc.body)))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%+v: %v", tc, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%+v: err = %v", tc, err)
		}
	}
}

// A file is read to its end: one run names every mistake, in file order.
func TestParseNamesEveryMistake(t *testing.T) {
	text := strings.NewReplacer("name: crm", "name: token", "base: https://crm.example.com/api/v2", "base: http://crm.example.com", "method: POST", "method: POSTED").Replace(crm)
	_, err := Parse("crm.yaml", []byte(text))
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != 3 {
		t.Fatalf("errors = %v", err)
	}
	if errs[0].Line != 1 || errs[1].Line != 3 || errs[2].Line <= errs[1].Line {
		t.Fatalf("not in file order: %v", err)
	}
	if got := errs[0].Error(); !strings.HasPrefix(got, "crm.yaml:1: name: token is a source yardr has built in") {
		t.Fatalf("error text = %q", got)
	}
}

// Plain http is for a stand-in on this machine: the loopback by address or
// by the name every system gives it.
func TestParseTakesHTTPToTheLoopback(t *testing.T) {
	for _, base := range []string{"http://127.0.0.1:8080", "http://[::1]:8080/api", "http://localhost:8080"} {
		if _, err := Parse("x.yaml", []byte(strings.Replace(crm, "https://crm.example.com/api/v2", base, 1))); err != nil {
			t.Errorf("%s: %v", base, err)
		}
	}
	for _, base := range []string{"http://127.0.0.1.example.com", "http://192.168.1.4:8080", "http://localhost.example.com"} {
		if _, err := Parse("x.yaml", []byte(strings.Replace(crm, "https://crm.example.com/api/v2", base, 1))); err == nil {
			t.Errorf("%s was taken", base)
		}
	}
}

// Every refusal of a notify key: what would fail at every send, or at the
// sends that have no link, is refused when the file is read.
func TestParseRefusesNotify(t *testing.T) {
	with := func(old, new string) string {
		if !strings.Contains(pushover, old) {
			t.Fatalf("the Pushover file has no %q", old)
		}
		return strings.Replace(pushover, old, new, 1)
	}
	const address = "  address: { param: user, env: PUSHOVER_USER }   # the person's own key, read from the user's env_file\n"
	for _, tc := range []struct {
		name, text, key, want string
	}{
		{"a call that is not in the file", with("  call: message", "  call: push"),
			"notify.call", "push is no call of this file"},
		{"a read call", with("    kind: update", "    kind: read"),
			"notify.call", "message is a read call: telling a person sends something"},
		{"no call", with("  call: message\n", ""),
			"notify.call", "missing: the call that tells a person"},
		{"a parameter the call does not have", with("  text: text", "  text: body"),
			"notify.text", "body is no parameter of the call message (it takes: user, title, text, link)"},
		{"an address the call does not have", with("param: user, env", "param: to, env"),
			"notify.address.param", "to is no parameter of the call message"},
		{"a parameter that is no text", with("title: { type: string, max: 250 }", "title: { type: int }"),
			"notify.title", "the parameter title is int"},
		{"a required parameter nothing fills", with("  text: text\n", ""),
			"notify", "the call message needs the parameter text, and nothing here fills it"},
		{"one parameter for two values", with("  text: text", "  text: title"),
			"notify.text", "the parameter title is filled by notify.title already"},
		{"a link the call insists on", with("link:  { type: string, max: 512, optional: true }", "link:  { type: string, max: 512 }"),
			"notify.link", "the parameter link is required, and most of what the yard tells has no link"},
		{"no address", with(address, ""),
			"notify.address", "missing"},
		{"an address without the name of its variable", with("param: user, env: PUSHOVER_USER", "param: user"),
			"notify.address.env", "missing: the name of the variable the address is in, in a user's env file"},
		{"an address written into the file", with("env: PUSHOVER_USER", "env: u-9f2k"),
			"notify.address.env", "never the address"},
		{"a key it does not know", with("  link: link\n", "  link: link\n  priority: high\n"),
			"notify.priority", "unknown key"},
		{"an image that is no command", with("  link: link\n", "  link: link\n  image: tell\n"),
			"notify.image", "want a list of strings"},
		{"nothing to say", strings.NewReplacer("title: { type: string, max: 250 }", "title: { type: string, max: 250, optional: true }",
			"text:  { type: string, max: 1024 }", "text:  { type: string, max: 1024, optional: true }",
			"  title: title                                   # yardr's value -> the call's parameter\n", "", "  text: text\n", "").Replace(pushover),
			"notify", "neither title nor text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Parse("pushover.yaml", []byte(tc.text))
			var errs Errors
			if !errors.As(err, &errs) || d != nil {
				t.Fatalf("Parse = %+v, %v; want it refused", d, err)
			}
			for _, e := range errs {
				if e.Key == tc.key && strings.Contains(e.Msg, tc.want) && e.Line > 0 {
					return
				}
			}
			t.Fatalf("no error at %s with %q in:\n%v", tc.key, tc.want, err)
		})
	}
	// A call with no place for a title or a link is told through as it is.
	plain := strings.NewReplacer("      title: { type: string, max: 250 }\n", "", "      link:  { type: string, max: 512, optional: true }\n", "",
		`title: "{title}", `, "", `, url: "{link}"`, "",
		"  title: title                                   # yardr's value -> the call's parameter\n", "", "  link: link\n", "").Replace(pushover)
	d, err := Parse("pushover.yaml", []byte(plain))
	if err != nil || d.Notify.Text != "text" || d.Notify.Title != "" || d.Notify.Link != "" {
		t.Fatalf("a notify with a text alone: %+v, %v", d, err)
	}
}

// A body that is one optional parameter and nothing else has nothing to
// leave it out of: not given, it was sent as null (found reviewing
// yardr-26a0).
func TestParseRefusesABodyThatIsOneOptionalParameter(t *testing.T) {
	const file = `name: x
base: https://x.example.com
calls:
  put:
    kind: update
    params: { v: { type: string%s } }
    request: { method: POST, path: /a, body: "{v}" }
`
	_, err := Parse("x.yaml", []byte(strings.Replace(file, "%s", ", optional: true", 1)))
	if err == nil || !strings.Contains(err.Error(), "x.yaml:7: calls.put.request.body: {v} is optional, and it is the whole body") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Parse("x.yaml", []byte(strings.Replace(file, "%s", "", 1))); err != nil {
		t.Fatalf("a required parameter as the whole body: %v", err)
	}
	// A default is sent when the parameter is not given: the body is there.
	if _, err := Parse("x.yaml", []byte(strings.Replace(file, "%s", `, default: "d"`, 1))); err != nil {
		t.Fatalf("a parameter with a default as the whole body: %v", err)
	}
}

// aiquokka is the file of the design the limits key was built for
// (yardr-m71s), whole: a source that is its limits command and has no call.
const aiquokka = `name: aiquokka
about: Usage limits of the subscriptions the agents' CLIs are logged in to (github.com/McKean/aiquokka).
limits:
  command: [/Users/mckean/go/bin/aiquokka, "{provider}", --json]
  kinds:              # harness kind -> the provider's own name for it
    claude: claude
    codex: codex
    kimi: kimi
    grok: grok
    copilot: copilot
    kiro: kiro
`

func TestParseLimits(t *testing.T) {
	d, err := Parse("aiquokka.yaml", []byte(aiquokka))
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "aiquokka" || d.Base != "" || len(d.Calls) != 0 || d.Credential != nil || d.Notify != nil || d.Limits == nil {
		t.Fatalf("declaration = %+v", d)
	}
	if got := strings.Join(d.Limits.KindNames(), " "); got != "claude codex copilot grok kimi kiro" {
		t.Fatalf("kinds = %q", got)
	}
	argv, ok := d.Limits.Argv("kimi")
	if !ok || strings.Join(argv, " ") != "/Users/mckean/go/bin/aiquokka kimi --json" {
		t.Fatalf("Argv(kimi) = %q, %v", argv, ok)
	}
	if _, ok := d.Limits.Argv("gemini"); ok {
		t.Fatal("Argv of a kind the file does not list")
	}
	if argv = d.Limits.ArgvName("zai"); strings.Join(argv, " ") != "/Users/mckean/go/bin/aiquokka zai --json" {
		t.Fatalf("ArgvName(zai) = %q", argv)
	}
	// The provider's name is its own: it need not be the kind's.
	other := strings.Replace(aiquokka, "kimi: kimi", "kimi: moonshot-ai", 1)
	other = strings.Replace(other, `"{provider}", --json`, `"--provider={provider}", "--as={provider}.json"`, 1)
	if d, err = Parse("f", []byte(other)); err != nil {
		t.Fatal(err)
	}
	if argv, _ = d.Limits.Argv("kimi"); strings.Join(argv, " ") != "/Users/mckean/go/bin/aiquokka --provider=moonshot-ai --as=moonshot-ai.json" {
		t.Fatalf("Argv = %q", argv)
	}
	// With calls it is a source as before, which says limits too.
	both := pushover + "limits:\n  command: [aiquokka, \"{provider}\"]\n  kinds: { kimi: kimi }\n"
	if d, err = Parse("f", []byte(both)); err != nil || d.Limits == nil || len(d.Calls) != 1 || d.Notify == nil {
		t.Fatalf("calls and limits = %+v, %v", d, err)
	}
	// With no kinds it answers for itself: its command takes no
	// {provider} and is asked by the source's name.
	self := "name: machine\nlimits:\n  command: [machine/limits, --target, load=80]\n"
	if d, err = Parse("f", []byte(self)); err != nil || d.Limits == nil || !d.Limits.Self() || len(d.Limits.Kinds) != 0 {
		t.Fatalf("a limits key with no kinds = %+v, %v", d, err)
	} else if got := strings.Join(d.Limits.Command, " "); got != "machine/limits --target load=80" {
		t.Fatalf("command = %q", got)
	}
}

func TestParseLimitsRefusals(t *testing.T) {
	limits := func(body string) string { return "name: q\nlimits:\n" + body }
	cmd := "  command: [q, \"{provider}\"]\n"
	kinds := "  kinds: { kimi: kimi }\n"
	for name, tc := range map[string]struct{ text, want string }{
		"a command that is a string":      {limits("  command: q {provider} --json\n" + kinds), `f:3: limits.command: want a list of strings ([program, "{provider}", --json]), got "q {provider} --json"`},
		"a number among the words":        {limits("  command: [q, \"{provider}\", 5]\n" + kinds), "f:3: limits.command: want a string, got int 5"},
		"an empty command":                {limits("  command: []\n" + kinds), "limits.command: an empty list"},
		"no place for the provider":       {limits("  command: [q, --json]\n" + kinds), "f:3: limits.command: no {provider} among the arguments"},
		"the provider as the program":     {limits("  command: [\"/bin/{provider}\", \"{provider}\"]\n" + kinds), "limits.command: {provider} in the program"},
		"a kind herdr does not start":     {limits(cmd + "  kinds: { kimi: kimi, chatgpt: codex }\n"), "f:4: limits.kinds.chatgpt: chatgpt is no harness kind herdr starts (it starts: pi, claude,"},
		"a provider's name like a flag":   {limits(cmd + "  kinds: { kimi: --all }\n"), `limits.kinds.kimi: "--all" is no name of a provider`},
		"a provider's name that is a map": {limits(cmd + "  kinds: { kimi: { name: kimi } }\n"), "limits.kinds.kimi: want a string, got a mapping"},
		"a mark with no kinds":            {limits(cmd), "limits.kinds: missing: the harness kinds the source answers for"},
		"kinds that are empty":            {limits(cmd + "  kinds: {}\n"), "limits.kinds: no kind"},
		"no command":                      {limits(kinds), "limits.command: missing: the program that says the limits"},
		"a program that leaves the file":  {limits("  command: [../q, \"{provider}\"]\n" + kinds), `limits.command: the program "../q" has a '.' or '..' segment`},
		"a key it does not have":          {limits(cmd + kinds + "  timeout: 5\n"), "limits.timeout: unknown key (known here: command, kinds)"},
		"a base and no calls":             {"name: q\nbase: https://q.example.com\n" + limits(cmd + kinds)[len("name: q\n"):], "f:2: base: is for the calls of a source, and this file declares none"},
		"region bases and no calls":       {"name: q\nbases:\n  eu: https://eu.q.example.com\n" + limits(cmd + kinds)[len("name: q\n"):], "f:2: bases: is for the calls of a source, and this file declares none"},
		"a base_template and no calls":    {"name: q\nbase_template: https://{host}/v1\n" + limits(cmd + kinds)[len("name: q\n"):], "f:2: base_template: is for the calls of a source, and this file declares none"},
		"a path_template and no calls":    {"name: q\npath_template: https://q.example.com/ex/{site}/v1\n" + limits(cmd + kinds)[len("name: q\n"):], "f:2: path_template: is for the calls of a source, and this file declares none"},
		"a credential and no calls":       {"name: q\ncredential: { env: Q }\n" + limits(cmd + kinds)[len("name: q\n"):], "f:2: credential: is for the calls of a source"},
		"neither calls nor limits":        {"name: q\n", "calls: missing: a source is the calls it declares, or its limits command"},
		"calls, limits and no base":       {strings.Replace(pushover, "base: https://api.pushover.net/1\n", "", 1) + "limits:\n" + cmd + kinds, "base: missing: the address every call's path is under"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	// One mistake is one line: a file that is its limits alone is not told
	// of a base it has no use for.
	_, err := Parse("f", []byte(limits("  command: [q]\n"+kinds)))
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != 1 {
		t.Fatalf("errors = %v, want one", err)
	}
}

// A parameter marked log: true is one whose value the record of a call
// keeps; unmarked is not, and the key takes true or false alone.
func TestParseLoggedParameter(t *testing.T) {
	marked := strings.Replace(crm, `id: { type: string, pattern: "^[0-9]{1,12}$" }`, `id: { type: string, pattern: "^[0-9]{1,12}$", log: true }`, 1)
	if marked == crm {
		t.Fatal("the file has no id parameter to mark")
	}
	d, err := Parse("crm.yaml", []byte(marked))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.Call("customer")
	if p, _ := c.param("id"); p == nil || !p.Log {
		t.Fatalf("id = %+v", p)
	}
	if n, _ := d.Call("note"); n.Params[0].Log || n.Params[1].Log {
		t.Fatalf("an unmarked parameter is logged: %+v", n.Params)
	}
	_, err = Parse("crm.yaml", []byte(strings.Replace(marked, "log: true", "log: yes", 1)))
	if err == nil || !strings.Contains(err.Error(), "calls.customer.params.id.log: want true or false") {
		t.Fatalf("log: yes = %v", err)
	}
}

// keyed is crm with a second credential for its updates and the header its
// service takes an update's key in.
var keyed = strings.NewReplacer(
	"  env: CRM_TOKEN ", "  env: CRM_TOKEN\n  update_env: CRM_WRITE_TOKEN ",
	"check: ping ", "idempotency: Idempotency-Key\ncheck: ping ",
).Replace(crm)

// A file names a second variable for its updates and the header an update's
// key goes in. What is refused is what would say two credentials where
// there is one, send the key over another header, or send it with nothing.
func TestParseUpdateCredentialAndKey(t *testing.T) {
	d, err := Parse("crm.yaml", []byte(keyed))
	if err != nil {
		t.Fatal(err)
	}
	c := d.Credential
	if c.EnvOf(Read) != "CRM_TOKEN" || c.EnvOf(Update) != "CRM_WRITE_TOKEN" || strings.Join(c.Envs(), ",") != "CRM_TOKEN,CRM_WRITE_TOKEN" || d.Idempotency != "Idempotency-Key" {
		t.Fatalf("credential = %+v, idempotency %q", c, d.Idempotency)
	}
	one, err := Parse("crm.yaml", []byte(crm))
	if err != nil || one.Credential.EnvOf(Update) != "CRM_TOKEN" || len(one.Credential.Envs()) != 1 || one.Idempotency != "" {
		t.Fatalf("a file with one credential = %+v, %v", one, err)
	}
	readsOnly := keyed[:strings.Index(keyed, "  note:")]
	for name, tc := range map[string]struct{ text, want string }{
		"the same variable twice":   {strings.Replace(keyed, "CRM_WRITE_TOKEN", "CRM_TOKEN", 1), "credential.update_env: CRM_TOKEN is env already"},
		"a value for a name":        {strings.Replace(keyed, "CRM_WRITE_TOKEN", `"s3cr3t value"`, 1), `credential.update_env: "s3cr3t value" is no name of a variable`},
		"the credential's header":   {strings.Replace(keyed, "Idempotency-Key", "authorization", 1), "idempotency: authorization is the header the credential is sent in"},
		"a header yardr sets":       {strings.Replace(keyed, "Idempotency-Key", "Content-Type", 1), "idempotency: Content-Type is a header every call is sent with already"},
		"no name of a header":       {strings.Replace(keyed, "Idempotency-Key", `"Key: {id}"`, 1), `idempotency: "Key: {id}" is no name of a header`},
		"a file without an update":  {readsOnly, "idempotency: the file has no update call"},
		"a file that is its limits": {"name: q\nidempotency: Idempotency-Key\nlimits:\n  command: [q, \"{provider}\"]\n  kinds: { claude: claude }\n", "idempotency: is for the calls of a source"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// minted is crm with a credential that may be minted: the two names that
// together select it beside the variable the minted token is handed under.
var minted = strings.Replace(crm,
	"  env: CRM_TOKEN                                  # the name, never the value\n",
	"  env: CRM_TOKEN                                  # the name, never the value\n  mint: [CRM_APP_ID, CRM_APP_KEY]\n", 1)

// A file names the variables that together select a minted credential:
// names only, beside env, which the minted token is handed under. What is
// refused is no name, a name twice, and one the credential already goes by.
func TestParseCredentialMint(t *testing.T) {
	d, err := Parse("crm.yaml", []byte(minted))
	if err != nil {
		t.Fatal(err)
	}
	c := d.Credential
	if !c.Minted() || strings.Join(c.Mint, ",") != "CRM_APP_ID,CRM_APP_KEY" || c.Env != "CRM_TOKEN" {
		t.Fatalf("credential = %+v", c)
	}
	if got := c.Names(); got != "CRM_APP_ID and CRM_APP_KEY, or CRM_TOKEN" {
		t.Fatalf("names = %q", got)
	}
	one, err := Parse("crm.yaml", []byte(crm))
	if err != nil || one.Credential.Minted() || one.Credential.Names() != "CRM_TOKEN" {
		t.Fatalf("a file with one credential = %+v, %v", one.Credential, err)
	}
	two, err := Parse("crm.yaml", []byte(keyed))
	if err != nil || two.Credential.Names() != "CRM_TOKEN and CRM_WRITE_TOKEN" {
		t.Fatalf("a file with two = %+v, %v", two.Credential, err)
	}
	if ((*Credential)(nil)).Minted() {
		t.Fatal("a file with no credential mints")
	}
	for name, tc := range map[string]struct{ text, want string }{
		"no name":            {strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: []", 1), "credential.mint: missing: the names of the variables"},
		"no list":            {strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: CRM_APP_ID", 1), "credential.mint: want a list ([a, b])"},
		"a value for a name": {strings.Replace(minted, "CRM_APP_KEY]", `"s3cr3t value"]`, 1), `credential.mint: "s3cr3t value" is no name of a variable`},
		"a name twice":       {strings.Replace(minted, "CRM_APP_KEY", "CRM_APP_ID", 1), "credential.mint: CRM_APP_ID is listed twice"},
		"env again":          {strings.Replace(minted, "CRM_APP_KEY", "CRM_TOKEN", 1), "credential.mint: CRM_TOKEN is env already"},
		"update_env again":   {strings.Replace(keyed, "  update_env: CRM_WRITE_TOKEN ", "  update_env: CRM_WRITE_TOKEN\n  mint: [CRM_APP_ID, CRM_WRITE_TOKEN] ", 1), "credential.mint: CRM_WRITE_TOKEN is update_env already"},
		"env still required": {strings.Replace(minted, "  env: CRM_TOKEN                                  # the name, never the value\n", "", 1), "credential.env: missing: the name of the variable the credential is in"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// A mint input the file marks with secret false is no secret: an account's
// address, asked in the clear. A secret ask for such names alone is
// unconcealed; a mixed or secret one is concealed, and a static token
// always is.
func TestParseCredentialMintSecretFalse(t *testing.T) {
	text := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - CRM_APP_ID\n    - { name: CRM_APP_KEY, secret: false }", 1)
	d, err := Parse("crm.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	c := d.Credential
	if strings.Join(c.Mint, ",") != "CRM_APP_ID,CRM_APP_KEY" || strings.Join(c.NotSecret, ",") != "CRM_APP_KEY" {
		t.Fatalf("credential = %+v", c)
	}
	for _, tc := range []struct {
		names []string
		want  bool
	}{
		{[]string{"CRM_APP_KEY"}, false},
		{[]string{"CRM_APP_ID"}, true},
		{[]string{"CRM_APP_ID", "CRM_APP_KEY"}, true},
		{[]string{"CRM_TOKEN"}, true},
		{nil, true},
	} {
		if got := c.Concealed(tc.names); got != tc.want {
			t.Errorf("Concealed(%q) = %v, want %v", tc.names, got, tc.want)
		}
	}
	if !((*Credential)(nil)).Concealed([]string{"CRM_APP_KEY"}) {
		t.Fatal("a file with no credential unconceals")
	}
	// The block form the google packs use reads the same.
	blocked := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - name: CRM_APP_KEY\n      secret: false", 1)
	blocked = strings.Replace(blocked, "mint:\n    - name: CRM_APP_KEY", "mint:\n    - CRM_APP_ID\n    - name: CRM_APP_KEY", 1)
	bd, err := Parse("crm.yaml", []byte(blocked))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(bd.Credential.Mint, ",") != "CRM_APP_ID,CRM_APP_KEY" || strings.Join(bd.Credential.NotSecret, ",") != "CRM_APP_KEY" {
		t.Fatalf("the block form reads as %+v", bd.Credential)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"no name": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: [{ secret: false }]", 1),
			"credential.mint: missing: the name the mint's input is under",
		},
		"secret no boolean": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: [{ name: CRM_APP_KEY, secret: sometimes }]", 1),
			"want true or false",
		},
		"unknown key": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: [{ name: CRM_APP_KEY, secret: false, extra: 1 }]", 1),
			"unknown key (known here: name, secret, bound)",
		},
		"bound no boolean": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: [{ name: CRM_APP_KEY, bound: sometimes }]", 1),
			"want true or false",
		},
		"a name twice across forms": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", "mint: [CRM_APP_ID, { name: CRM_APP_ID, secret: false }]", 1),
			"credential.mint: CRM_APP_ID is listed twice",
		},
		"a value for a name": {
			strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]", `mint: [{ name: "s3cr3t value", secret: false }]`, 1),
			`credential.mint: "s3cr3t value" is no name of a variable`,
		},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	// Bound beside secret: the input belongs to one holder. The flow and
	// block forms read the same, and bound false binds nothing.
	boundFlow := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - CRM_APP_ID\n    - { name: CRM_APP_KEY, secret: false, bound: true }", 1)
	fd, err := Parse("crm.yaml", []byte(boundFlow))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(fd.Credential.Bound, ",") != "CRM_APP_KEY" || strings.Join(fd.Credential.NotSecret, ",") != "CRM_APP_KEY" {
		t.Fatalf("bound flow form reads as %+v", fd.Credential)
	}
	boundBlock := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - CRM_APP_ID\n    - name: CRM_APP_KEY\n      secret: false\n      bound: true", 1)
	kd, err := Parse("crm.yaml", []byte(boundBlock))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(kd.Credential.Bound, ",") != "CRM_APP_KEY" {
		t.Fatalf("bound block form reads as %+v", kd.Credential)
	}
	unbound := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint: [{ name: CRM_APP_KEY, secret: false, bound: false }]", 1)
	ud, err := Parse("crm.yaml", []byte(unbound))
	if err != nil {
		t.Fatal(err)
	}
	if len(ud.Credential.Bound) != 0 || len(d.Credential.Bound) != 0 {
		t.Fatalf("bound false or absent binds: %+v, %+v", ud.Credential, d.Credential)
	}
}

// A credential names the scopes the hosted mint must see granted under
// mint_scopes, beside mint and mint_command: whole scope strings, in
// file order, matched exactly. What is refused is no list, no scope, a
// blank or spaced scope and one twice; a file without the key declares
// none, and the hosted account is its one no-secret mint input alone.
func TestParseCredentialMintScopes(t *testing.T) {
	scoped := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint: [CRM_APP_ID, CRM_APP_KEY]\n  mint_scopes: [https://crm.example.com/read, https://crm.example.com/write]", 1)
	d, err := Parse("crm.yaml", []byte(scoped))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://crm.example.com/read", "https://crm.example.com/write"}
	if !slices.Equal(d.Credential.MintScopes, want) {
		t.Fatalf("mint_scopes = %q, want %q", d.Credential.MintScopes, want)
	}
	blocked := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint: [CRM_APP_ID, CRM_APP_KEY]\n  mint_scopes:\n    - https://crm.example.com/read\n    - https://crm.example.com/write", 1)
	bd, err := Parse("crm.yaml", []byte(blocked))
	if err != nil || !slices.Equal(bd.Credential.MintScopes, want) {
		t.Fatalf("the block form reads as %q, %v", bd.Credential.MintScopes, err)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var again Declaration
	if err := json.Unmarshal(raw, &again); err != nil || !slices.Equal(again.Credential.MintScopes, want) {
		t.Fatalf("round trip = %+v, %v", again.Credential, err)
	}
	plain, err := Parse("crm.yaml", []byte(minted))
	if err != nil || len(plain.Credential.MintScopes) != 0 {
		t.Fatalf("a file without mint_scopes = %+v, %v", plain.Credential, err)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"no list":   {strings.Replace(scoped, "mint_scopes: [https://crm.example.com/read, https://crm.example.com/write]", "mint_scopes: https://crm.example.com/read", 1), "credential.mint_scopes: want a list of scope strings"},
		"no scope":  {strings.Replace(scoped, "mint_scopes: [https://crm.example.com/read, https://crm.example.com/write]", "mint_scopes: []", 1), "credential.mint_scopes: no scope"},
		"blank":     {strings.Replace(scoped, "https://crm.example.com/write", `" "`, 1), "credential.mint_scopes: scope \" \" holds a space"},
		"spaced":    {strings.Replace(scoped, "https://crm.example.com/write", `"two words"`, 1), "credential.mint_scopes: scope \"two words\" holds a space"},
		"twice":     {strings.Replace(scoped, "https://crm.example.com/write", "https://crm.example.com/read", 1), "credential.mint_scopes: scope https://crm.example.com/read is listed twice"},
		"no string": {strings.Replace(scoped, "https://crm.example.com/write", "7", 1), "credential.mint_scopes: want a string"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	// The hosted account input is the one mint input marked no secret.
	account := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - CRM_APP_ID\n    - { name: CRM_APP_KEY, secret: false }", 1)
	ad, err := Parse("crm.yaml", []byte(account))
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := ad.Credential.HostedAccountInput(); !ok || name != "CRM_APP_KEY" {
		t.Fatalf("the hosted account input = %q, %v", name, ok)
	}
	if _, ok := plain.Credential.HostedAccountInput(); ok {
		t.Error("a file with no no-secret input names a hosted account")
	}
	two := strings.Replace(minted, "mint: [CRM_APP_ID, CRM_APP_KEY]",
		"mint:\n    - { name: CRM_APP_ID, secret: false }\n    - { name: CRM_APP_KEY, secret: false }", 1)
	td, err := Parse("crm.yaml", []byte(two))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := td.Credential.HostedAccountInput(); ok {
		t.Error("a file with two no-secret inputs names a hosted account")
	}
	if _, ok := (*Credential)(nil).HostedAccountInput(); ok {
		t.Error("a file with no credential names a hosted account")
	}
}

// A credential may word its own sign-in: the shell lines that make the
// login, in order, and what to paste where. What is refused is a key
// the map does not know, either half missing, no line at all, a line
// that is not one line, and steps beside a credential that is its
// address. A file without them keeps a nil Login.
func TestParseCredentialLogin(t *testing.T) {
	withLogin := strings.Replace(crm, `  header: "Authorization: Bearer {credential}"`,
		"  header: \"Authorization: Bearer {credential}\"\n  login:\n    run: [crm auth login, crm auth export]\n    paste: paste the export into the sign-in card for this account", 1)
	d, err := Parse("crm.yaml", []byte(withLogin))
	if err != nil {
		t.Fatal(err)
	}
	if d.Credential.Login == nil || strings.Join(d.Credential.Login.Run, ",") != "crm auth login,crm auth export" ||
		d.Credential.Login.Paste != "paste the export into the sign-in card for this account" {
		t.Fatalf("login = %+v", d.Credential.Login)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var again Declaration
	if err := json.Unmarshal(raw, &again); err != nil || again.Credential.Login == nil ||
		again.Credential.Login.Paste != d.Credential.Login.Paste {
		t.Fatalf("round trip = %+v, %v", again.Credential, err)
	}
	plain, err := Parse("crm.yaml", []byte(crm))
	if err != nil || plain.Credential.Login != nil {
		t.Fatalf("a file without login = %+v, %v", plain.Credential, err)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"unknown login key":                   {strings.Replace(withLogin, "    paste:", "    past:", 1), "credential.login.past: unknown key (known here: run, paste)"},
		"unknown credential key beside login": {strings.Replace(withLogin, "  login:", "  logn:", 1), "credential.logn: unknown key"},
		"no run":                              {strings.Replace(withLogin, "    run: [crm auth login, crm auth export]\n", "", 1), "credential.login.run: missing: the shell lines"},
		"no paste":                            {strings.Replace(withLogin, "    paste: paste the export into the sign-in card for this account\n", "", 1), "credential.login.paste: missing: what to paste where"},
		"empty run":                           {strings.Replace(withLogin, "run: [crm auth login, crm auth export]", "run: []", 1), "credential.login.run: want a list of one or more"},
		"run no list":                         {strings.Replace(withLogin, "run: [crm auth login, crm auth export]", "run: crm auth login", 1), "credential.login.run: want a list of one or more"},
		"paste two lines": {strings.Replace(withLogin, "paste the export into the sign-in card for this account",
			`"paste the export\ninto the card"`, 1), "credential.login.paste: what to paste is one non-blank line"},
		"run line two lines": {strings.Replace(withLogin, "crm auth login", `"crm auth\nlogin"`, 1), "credential.login.run: a sign-in line is one non-blank line"},
		"blank paste":        {strings.Replace(withLogin, "paste the export into the sign-in card for this account", `"   "`, 1), "credential.login.paste: what to paste is one non-blank line"},
		"blank run line":     {strings.Replace(withLogin, "crm auth login", `"   "`, 1), "credential.login.run: a sign-in line is one non-blank line"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	urlLogin := "name: hook\ncredential:\n  env: HOOK_URL\n  url: true\n  login: { run: [hook login], paste: paste it }\ncalls:\n  send: { kind: update, request: { method: POST } }\n"
	if _, err := Parse("f", []byte(urlLogin)); err == nil || !strings.Contains(err.Error(), "is not given sign-in steps") {
		t.Errorf("login beside url: err = %v", err)
	}
}

// linearish is the declaration of the sketch (yardr-embp), with the name a
// built-in source holds replaced: a command per thing the yard does in a
// thread, the word its place is called, the states it has a status for, and
// its issues as a bead's link.
const linearish = `name: lin
about: Linear issues and comments.
base: https://api.linear.app
credential:
  env: LINEAR_API_KEY
thread:
  reply:  [linear/thread, reply]      # in  {thread, parent, body, key}      out {id, url}
  posted: [linear/thread, posted]     # in  {thread, key}                    out {id, url} or {}
  read:   [linear/thread, read]       # in  {thread}                         out {messages: [...]}
  place:  team
  open:   [linear/thread, open]       # in  {in, title, body, key}           out {id, title, url}
  opened: [linear/thread, opened]     # in  {in, key}                        out {id, title, url} or {}
  state:  [linear/thread, state]      # in  {thread, state, forward?}        out {status, moved, was?}
  states: [started, review, done]
link:
  host: linear.app
  issue: '^/([^/]+)/issue/([A-Z][A-Z0-9]*-[0-9]+)'
  fixed: "https://linear.app/{1}/issue/{2}"
  thread: "{2}"
calls:
  viewer:
    kind: read
    request: { method: POST, path: /graphql, body: { query: "{ viewer { id name } }" } }
check: viewer
`

func TestParseThreadAndLink(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	th := d.Thread
	if th == nil || d.Link == nil {
		t.Fatalf("declaration = %+v", d)
	}
	if strings.Join(th.Reply, " ") != "linear/thread reply" || strings.Join(th.Posted, " ") != "linear/thread posted" ||
		strings.Join(th.Read, " ") != "linear/thread read" || strings.Join(th.Open, " ") != "linear/thread open" ||
		strings.Join(th.Opened, " ") != "linear/thread opened" || strings.Join(th.State, " ") != "linear/thread state" ||
		th.Place != "team" || strings.Join(th.States, " ") != "started review done" {
		t.Fatalf("thread = %+v", th)
	}
	l := d.Link
	if l.Host != "linear.app" || l.Issue != `^/([^/]+)/issue/([A-Z][A-Z0-9]*-[0-9]+)` ||
		l.Fixed != "https://linear.app/{1}/issue/{2}" || l.Thread != "{2}" || l.re == nil || l.re.NumSubexp() != 2 {
		t.Fatalf("link = %+v", l)
	}
	keys := []string{}
	for _, c := range d.Commands() {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "thread.reply thread.posted thread.read thread.open thread.opened thread.state" {
		t.Fatalf("commands = %v", keys)
	}
	t.Run("files", testParseThreadFiles)
	t.Run("formats", func(t *testing.T) {
		if th.Formats != nil || th.CheckFormat("markdown") == nil {
			t.Fatal("undeclared format accepted")
		}
		with := strings.Replace(linearish, "thread:\n", "thread:\n  formats: [markdown, plain]\n", 1)
		d, err := Parse("lin.yaml", []byte(with))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(d.Thread.Formats, ",") != "markdown,plain" || d.Thread.CheckFormat("markdown") != nil || d.Thread.CheckFormat("html") == nil {
			t.Fatalf("thread formats: %+v", d.Thread)
		}
	})
}

// Labels says the source takes free-form tags: thread.state then takes
// label:<name> beside the states. Absent, the yard sets no label there,
// as before.
func TestParseThreadLabels(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	if d.Thread.Labels {
		t.Fatalf("thread = %+v, want no labels", d.Thread)
	}
	with := strings.Replace(linearish, "  states: [started, review, done]\n", "  states: [started, review, done]\n  labels: true\n", 1)
	d, err = Parse("lin.yaml", []byte(with))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Thread.Labels {
		t.Fatalf("thread = %+v, want labels", d.Thread)
	}
}

// Files says a reply takes files: thread.reply's in gains them. Absent,
// the yard refuses --file there, as before.
func testParseThreadFiles(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	if d.Thread.Files {
		t.Fatalf("thread = %+v, want no files", d.Thread)
	}
	with := strings.Replace(linearish, "  states: [started, review, done]\n", "  states: [started, review, done]\n  files: true\n", 1)
	d, err = Parse("lin.yaml", []byte(with))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Thread.Files {
		t.Fatalf("thread = %+v, want files", d.Thread)
	}
}

// Fixed and ThreadOf expand the link's templates over the groups its
// expression reads from a URL's path: the issue's one fixed form, and the
// id a thread command takes for it. A link read back from the store has no
// compiled expression and answers the same.
func TestLinkFixedAndThread(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(d.Link)
	var back Link
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Link{d.Link, &back} {
		fixed, ok := l.FixedForm("/acme/issue/YRD-12/web-view-shows-links")
		if !ok || fixed != "https://linear.app/acme/issue/YRD-12" {
			t.Fatalf("fixed = %q, %v", fixed, ok)
		}
		thread, ok := l.ThreadOf("/acme/issue/YRD-12")
		if !ok || thread != "YRD-12" {
			t.Fatalf("thread = %q, %v", thread, ok)
		}
		if _, ok := l.FixedForm("/acme/project/12"); ok {
			t.Fatal("a project has a fixed form")
		}
		if _, ok := l.ThreadOf("/acme/project/12"); ok {
			t.Fatal("a project has a thread")
		}
	}
}

// Identity says how a crew member's keys in the source fold, and link's
// fold lowercases the groups before the fixed and thread templates expand:
// one spelling names the issue however it was typed. A link read back from
// the store folds the same.
func TestParseFold(t *testing.T) {
	text := "name: q\nbase: https://q.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" +
		"identity:\n  fold: lower\n" +
		"link:\n  host: q.example.com\n  issue: '^/([^/]+)/([^/]+)/issues/([0-9]+)'\n" +
		"  fixed: \"https://q.example.com/{1}/{2}/issues/{3}\"\n  thread: \"{1}/{2}#{3}\"\n  fold: lower\n"
	d, err := Parse("q.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Identity == nil || d.Identity.Fold != FoldLower {
		t.Fatalf("identity = %+v", d.Identity)
	}
	raw, _ := json.Marshal(d.Link)
	var back Link
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Link{d.Link, &back} {
		fixed, ok := l.FixedForm("/Acme/WebApp/issues/7")
		if !ok || fixed != "https://q.example.com/acme/webapp/issues/7" {
			t.Fatalf("fixed = %q, %v", fixed, ok)
		}
		thread, ok := l.ThreadOf("/Acme/WebApp/issues/7")
		if !ok || thread != "acme/webapp#7" {
			t.Fatalf("thread = %q, %v", thread, ok)
		}
	}
	plain, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Identity != nil || plain.Link.Fold != "" {
		t.Fatalf("a file without fold = %+v, %+v", plain.Identity, plain.Link)
	}
	if fixed, _ := plain.Link.FixedForm("/Acme/issue/YRD-12"); fixed != "https://linear.app/Acme/issue/YRD-12" {
		t.Fatalf("without fold, fixed = %q", fixed)
	}
}

// A link with a pull shape reads pull requests as its second thread shape:
// their fixed form and thread, the other shape's form over the same
// groups, the repository and number back out of a pull request's groups,
// and its URL back from the parts. repos matches a repository's path.
// A link read back from the store answers the same.
func TestParseLinkPullAndRepos(t *testing.T) {
	text := "name: forge\nbase: https://forge.example\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" +
		"link:\n  host: forge.example\n  issue: '^/([^/]+)/([^/]+)/issues/([0-9]+)'\n" +
		"  fixed: \"https://forge.example/{1}/{2}/issues/{3}\"\n  thread: \"{1}/{2}#{3}\"\n  fold: lower\n" +
		"  pull:\n    issue: '^/([^/]+)/([^/]+)/pull/([0-9]+)'\n" +
		"    fixed: \"https://forge.example/{1}/{2}/pull/{3}\"\n    thread: \"{1}/{2}#{3}\"\n" +
		"  repos: '[^/]+/[^/]+'\n"
	d, err := Parse("forge.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Link.Pull == nil || d.Link.Repos != "[^/]+/[^/]+" || d.Link.pullRe == nil || d.Link.pullRe.NumSubexp() != 3 {
		t.Fatalf("link = %+v", d.Link)
	}
	raw, _ := json.Marshal(d.Link)
	var back Link
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Link{d.Link, &back} {
		if fixed, ok := l.PullFixedForm("/Acme/WebApp/pull/7"); !ok || fixed != "https://forge.example/acme/webapp/pull/7" {
			t.Fatalf("pull fixed = %q, %v", fixed, ok)
		}
		if thread, ok := l.PullThreadOf("/Acme/WebApp/pull/7"); !ok || thread != "acme/webapp#7" {
			t.Fatalf("pull thread = %q, %v", thread, ok)
		}
		if alias, ok := l.AliasOf("/acme/webapp/issues/7"); !ok || alias != "https://forge.example/acme/webapp/pull/7" {
			t.Fatalf("alias of the issue = %q, %v", alias, ok)
		}
		if alias, ok := l.AliasOf("/Acme/WebApp/pull/7"); !ok || alias != "https://forge.example/acme/webapp/issues/7" {
			t.Fatalf("alias of the pull request = %q, %v", alias, ok)
		}
		if repo, number, ok := l.PullParts("/Acme/WebApp/pull/7"); !ok || repo != "acme/webapp" || number != "7" {
			t.Fatalf("pull parts = %q, %q, %v", repo, number, ok)
		}
		if url, ok := l.PullURL("acme/webapp", "7"); !ok || url != "https://forge.example/acme/webapp/pull/7" {
			t.Fatalf("pull URL = %q, %v", url, ok)
		}
		if repo, ok := l.RepoOf("acme/webapp"); !ok || repo != "acme/webapp" {
			t.Fatalf("repo = %q, %v", repo, ok)
		}
		if repo, ok := l.RepoOf("Acme/WebApp"); !ok || repo != "acme/webapp" {
			t.Fatalf("a repo in another case = %q, %v", repo, ok)
		}
		for _, path := range []string{"/acme/webapp/discussions/7", "/acme/webapp/issues/7"} {
			if _, ok := l.PullFixedForm(path); ok {
				t.Fatalf("PullFixedForm(%q) is a pull request", path)
			}
			if _, _, ok := l.PullParts(path); ok {
				t.Fatalf("PullParts(%q) has parts", path)
			}
		}
		if _, ok := l.AliasOf("/acme/webapp/discussions/7"); ok {
			t.Fatal("a discussion has an alias")
		}
		if _, ok := l.PullURL("acme/webapp/extra", "7"); ok {
			t.Fatal("a repository the pattern has no groups for has a URL")
		}
		if _, ok := l.PullURL("", "7"); ok {
			t.Fatal("no repository has a URL")
		}
		if _, ok := l.RepoOf("acme/webapp/extra"); ok {
			t.Fatal("a path past the pattern is a repository")
		}
		if _, ok := l.RepoOf("acme"); ok {
			t.Fatal("half a path is a repository")
		}
	}
	// A link that does not say apart stores no key for it, so a standing
	// declaration reads back as it was written.
	if strings.Contains(string(raw), "apart") {
		t.Fatalf("a link without apart is stored as %s", raw)
	}

	// A pull shape that says apart numbers issues and pull requests apart:
	// neither shape names the other, while the pull request's own form,
	// thread, parts and URL read as they do without it, kept through the
	// store as written. false is as good as absent: aliasing as above.
	const pullThread = "    thread: \"{1}/{2}#{3}\"\n"
	withApart := func(line string) *Link {
		t.Helper()
		src := strings.Replace(text, pullThread, pullThread+line, 1)
		if src == text {
			t.Fatal("the declaration has no pull thread to say apart after")
		}
		d, err := Parse("forge.yaml", []byte(src))
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		return d.Link
	}
	apart := withApart("    apart: true\n")
	if !apart.Pull.Apart {
		t.Fatalf("apart: true is read as %+v", apart.Pull)
	}
	raw, _ = json.Marshal(apart)
	if !strings.Contains(string(raw), `"apart":true`) {
		t.Fatalf("a link that says apart is stored as %s", raw)
	}
	var apartBack Link
	if err := json.Unmarshal(raw, &apartBack); err != nil {
		t.Fatal(err)
	}
	if !apartBack.Pull.Apart {
		t.Fatalf("apart is lost through the store: %+v", apartBack.Pull)
	}
	for _, l := range []*Link{apart, &apartBack} {
		for _, path := range []string{"/acme/webapp/issues/7", "/Acme/WebApp/pull/7"} {
			if alias, ok := l.AliasOf(path); ok || alias != "" {
				t.Fatalf("AliasOf(%q) = %q, %v with the shapes apart", path, alias, ok)
			}
		}
		if fixed, ok := l.FixedForm("/Acme/WebApp/issues/7"); !ok || fixed != "https://forge.example/acme/webapp/issues/7" {
			t.Fatalf("issue fixed = %q, %v", fixed, ok)
		}
		if fixed, ok := l.PullFixedForm("/Acme/WebApp/pull/7"); !ok || fixed != "https://forge.example/acme/webapp/pull/7" {
			t.Fatalf("pull fixed = %q, %v", fixed, ok)
		}
		if thread, ok := l.PullThreadOf("/Acme/WebApp/pull/7"); !ok || thread != "acme/webapp#7" {
			t.Fatalf("pull thread = %q, %v", thread, ok)
		}
		if repo, number, ok := l.PullParts("/Acme/WebApp/pull/7"); !ok || repo != "acme/webapp" || number != "7" {
			t.Fatalf("pull parts = %q, %q, %v", repo, number, ok)
		}
		if url, ok := l.PullURL("acme/webapp", "7"); !ok || url != "https://forge.example/acme/webapp/pull/7" {
			t.Fatalf("pull URL = %q, %v", url, ok)
		}
	}
	notApart := withApart("    apart: false\n")
	if notApart.Pull.Apart {
		t.Fatalf("apart: false is read as %+v", notApart.Pull)
	}
	raw, _ = json.Marshal(notApart)
	if strings.Contains(string(raw), "apart") {
		t.Fatalf("a link that says apart: false is stored as %s", raw)
	}
	if alias, ok := notApart.AliasOf("/acme/webapp/issues/7"); !ok || alias != "https://forge.example/acme/webapp/pull/7" {
		t.Fatalf("alias of the issue with apart: false = %q, %v", alias, ok)
	}
	if alias, ok := notApart.AliasOf("/acme/webapp/pull/7"); !ok || alias != "https://forge.example/acme/webapp/issues/7" {
		t.Fatalf("alias of the pull request with apart: false = %q, %v", alias, ok)
	}

	plain, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Link.Pull != nil || plain.Link.Repos != "" {
		t.Fatalf("a file with one shape = %+v", plain.Link)
	}
	if _, ok := plain.Link.PullFixedForm("/acme/issue/YRD-12"); ok {
		t.Fatal("one shape has a pull request")
	}
	if _, ok := plain.Link.AliasOf("/acme/issue/YRD-12"); ok {
		t.Fatal("one shape has an alias")
	}
	if _, ok := plain.Link.PullURL("acme", "YRD-12"); ok {
		t.Fatal("one shape builds a pull request URL")
	}
	if _, ok := plain.Link.RepoOf("acme"); ok {
		t.Fatal("no repos pattern matches a repository")
	}
}

// LinkHosts are the hosts a link matches: link.host first, then the hosts
// of the declaration's named bases, each once. base: is the API endpoint,
// never an issue host, and stays out: github's api.github.com matches
// nothing, and a declaration without bases matches its host alone. A
// declaration without a link matches nothing.
func TestDeclarationLinkHosts(t *testing.T) {
	link := "link:\n  host: HOST\n  issue: '^/issue/([A-Z]+-[0-9]+)'\n  fixed: \"https://HOST/issue/{1}\"\n  thread: \"{1}\"\n"
	decl := func(host, base, bases string) *Declaration {
		t.Helper()
		text := "name: q\nbase: " + base + "\n" + bases +
			"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" +
			strings.ReplaceAll(link, "HOST", host)
		d, err := Parse("q.yaml", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tc := range []struct {
		name  string
		d     *Declaration
		hosts []string
	}{
		{"one region", decl("linear.app", "https://api.linear.app", ""), []string{"linear.app"}},
		{"base is no issue host", decl("github.com", "https://api.github.com", ""), []string{"github.com"}},
		{"two regions", decl("us.posthog.com", "https://us.posthog.com",
			"bases:\n  us: https://us.posthog.com\n  eu: https://eu.posthog.com\n"),
			[]string{"us.posthog.com", "eu.posthog.com"}},
		{"a base on the link's host adds nothing", decl("acme.example.com", "https://acme.example.com",
			"bases:\n  us: https://acme.example.com\n  eu: https://eu.acme.example.com\n"),
			[]string{"acme.example.com", "eu.acme.example.com"}},
	} {
		if hosts := tc.d.LinkHosts(); !slices.Equal(hosts, tc.hosts) {
			t.Errorf("%s: LinkHosts = %q, want %q", tc.name, hosts, tc.hosts)
		}
	}
	plain, err := Parse("q.yaml", []byte("name: q\nbase: https://q.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if hosts := plain.LinkHosts(); hosts != nil {
		t.Errorf("no link matches %q, want nothing", hosts)
	}
	var missing *Declaration
	if hosts := missing.LinkHosts(); hosts != nil {
		t.Errorf("no declaration matches %q, want nothing", hosts)
	}
	// SharedLinkHost is the first host of to that any host of from
	// matches, in to's spelling; "" when the sets share none. One host
	// each is the move's check as it was.
	for _, tc := range []struct {
		from, to []string
		shared   string
		ok       bool
	}{
		{[]string{"linear.app"}, []string{"linear.app"}, "linear.app", true},
		{[]string{"linear.app"}, []string{"Linear.App"}, "Linear.App", true},
		{[]string{"linear.app"}, []string{"github.com"}, "", false},
		{[]string{"us.posthog.com", "eu.posthog.com"}, []string{"eu.posthog.com"}, "eu.posthog.com", true},
		{[]string{"eu.posthog.com"}, []string{"us.posthog.com", "eu.posthog.com"}, "eu.posthog.com", true},
		{[]string{"us.posthog.com", "eu.posthog.com"}, []string{"github.com"}, "", false},
	} {
		if shared, ok := SharedLinkHost(tc.from, tc.to); shared != tc.shared || ok != tc.ok {
			t.Errorf("SharedLinkHost(%q, %q) = %q, %v; want %q, %v", tc.from, tc.to, shared, ok, tc.shared, tc.ok)
		}
	}
}

// What is refused of the thread and link keys is what would fail at every
// run, as limits.command is refused where the same reason holds.
func TestParseThreadLinkRefusals(t *testing.T) {
	src := func(body string) string {
		return "name: q\nbase: https://q.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" + body
	}
	link := "link:\n  host: linear.app\n  issue: '^/([^/]+)/issue/([A-Z]+-[0-9]+)'\n  fixed: \"https://linear.app/{1}/issue/{2}\"\n  thread: \"{2}\"\n"
	for name, tc := range map[string]struct{ text, want string }{
		"a command that is a string":     {src("thread:\n  reply: linear/thread reply\n"), `f:6: thread.reply: want a list of strings ([program, acme/thread, reply]), got "linear/thread reply"`},
		"a number among the words":       {src("thread:\n  reply: [linear/thread, 5]\n"), "thread.reply: want a string, got int 5"},
		"an empty command":               {src("thread:\n  reply: []\n"), "thread.reply: an empty list"},
		"a program that leaves the file": {src("thread:\n  reply: [../thread, reply]\n"), `thread.reply: the program "../thread" has a '.' or '..' segment`},
		"open without place":             {src("thread:\n  open: [linear/thread, open]\n"), "thread.place: missing: what a place to open a thread in is called"},
		"state without states":           {src("thread:\n  state: [linear/thread, state]\n"), "thread.states: missing: the words thread.state takes, of started, review, done"},
		"state with empty states":        {src("thread:\n  state: [linear/thread, state]\n  states: []\n"), "thread.states: missing"},
		"a state the yard has not":       {src("thread:\n  state: [linear/thread, state]\n  states: [started, blocked]\n"), "thread.states: blocked is no state of a thread (started, review, done)"},
		"a place of two words":           {src("thread:\n  open: [linear/thread, open]\n  place: the team\n"), `thread.place: "the team": one word`},
		"a key it does not have":         {src("thread:\n  wait: [linear/thread, wait]\n"), "thread.wait: unknown key (known here: reply, posted, read, file, open, opened, state, place, states, labels, assignee, files, formats)"},
		"formats without reply":          {src("thread:\n  formats: [markdown]\n"), "thread.formats: thread.reply, thread.posted and thread.read are required"},
		"formats of wrong type":          {src("thread:\n  formats: markdown\n"), "thread.formats: want a list"},
		"invalid format name":            {src("thread:\n  formats: ['two words']\n"), "thread.formats: want distinct format names"},
		"duplicate format":               {src("thread:\n  formats: [markdown, markdown]\n"), "thread.formats: want distinct format names (markdown, plain)"},
		"an assignee that is no part":    {src("thread:\n  place: team\n  open: [linear/thread, open]\n  assignee: email\n"), "thread.assignee: \"email\": id or key: which part of a person's identity in the source thread.open takes as assignee"},
		"an assignee with no open":       {src("thread:\n  assignee: id\n"), "thread.assignee: thread.open is missing: the assignee is whom the thread it opens is assigned to"},
		"labels that are no boolean":     {src("thread:\n  state: [linear/thread, state]\n  states: [started, done]\n  labels: sometimes\n"), "thread.labels: want true or false, got \"sometimes\""},
		"an expression that is none":     {src("link:\n  host: linear.app\n  issue: '^/([('\n  fixed: x\n  thread: y\n"), "link.issue: error parsing regexp"},
		"a group the expression has not": {src(strings.Replace(link, `thread: "{2}"`, `thread: "{3}"`, 1)), "link.thread: {3} names a group link.issue has not (it has 2)"},
		"a group that is none":           {src(strings.Replace(link, `thread: "{2}"`, `thread: "{two}"`, 1)), "link.thread: {two} is no group of a template"},
		"a fold that is none":            {src(strings.Replace(link, `thread: "{2}"`, "thread: \"{2}\"\n  fold: upper", 1)), `link.fold: "upper": want lower`},
		"an identity fold that is none":  {src("identity:\n  fold: upper\n"), `identity.fold: "upper": want lower`},
		"an identity with no fold":       {src("identity: {}\n"), "identity.fold: missing: lower"},
		"a key identity does not have":   {src("identity:\n  key: id\n"), "identity.key: unknown key (known here: fold)"},
		"no host":                        {src("link:\n  issue: '^/x'\n  fixed: y\n  thread: z\n"), "link.host: missing: the host the source's issue URLs are on"},
		"a host that is none":            {src(strings.Replace(link, "host: linear.app", "host: https://linear.app", 1)), `link.host: "https://linear.app" is no host`},
		"no issue":                       {src("link:\n  host: linear.app\n  fixed: y\n  thread: z\n"), "link.issue: missing"},
		"no fixed":                       {src("link:\n  host: linear.app\n  issue: '^/x'\n  thread: z\n"), "link.fixed: missing"},
		"no thread":                      {src("link:\n  host: linear.app\n  issue: '^/x'\n  fixed: y\n"), "link.thread: missing"},
		"a pull over other groups":       {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)/([^/]+)'\n    fixed: x\n    thread: y\n"), "link.pull.issue: has 3 groups, want the 2 of link.issue, in the same order"},
		"a pull without repo and number": {src("link:\n  host: linear.app\n  issue: '^/issue/([A-Z]+-[0-9]+)'\n  fixed: \"https://linear.app/issue/{1}\"\n  thread: \"{1}\"\n  pull:\n    issue: '^/pull/([0-9]+)'\n    fixed: \"https://linear.app/pull/{1}\"\n    thread: \"{1}\"\n"), "link.pull.issue: has 1 groups, want at least 2"},
		"a pull pattern that is none":    {src(link + "  pull:\n    issue: '^/([('\n    fixed: x\n    thread: y\n"), "link.pull.issue: error parsing regexp"},
		"a pull group it has not":        {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    fixed: x\n    thread: \"{3}\"\n"), "link.pull.thread: {3} names a group link.pull.issue has not (it has 2)"},
		"a pull with no fixed":           {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    thread: y\n"), "link.pull.fixed: missing: the pull request's one fixed form"},
		"a pull with no thread":          {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    fixed: x\n"), "link.pull.thread: missing: the id a thread command takes for the pull request"},
		"a key pull does not have":       {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    fixed: x\n    thread: y\n    base: main\n"), "link.pull.base: unknown key (known here: issue, fixed, thread, apart)"},
		"an apart that is no boolean":    {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    fixed: x\n    thread: y\n    apart: sometimes\n"), "link.pull.apart: want true or false, got \"sometimes\""},
		"an apart that is a number":      {src(link + "  pull:\n    issue: '^/([^/]+)/pull/([0-9]+)'\n    fixed: x\n    thread: y\n    apart: 1\n"), "link.pull.apart: want true or false, got int 1"},
		"a repos pattern that is none":   {src(link + "  repos: '^/([('\n"), "link.repos: error parsing regexp"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	// One mistake is one line: a state the yard has not is not also told to
	// be missing.
	_, err := Parse("f", []byte(src("thread:\n  state: [linear/thread, state]\n  states: [blocked]\n")))
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != 1 {
		t.Fatalf("errors = %v, want one", err)
	}
}

// hookish is what the sketch (yardr-x0bh) has Linear send in: how the core
// verifies a delivery, how far a body identifies one, the command that
// turns a verified body into the envelope, and the keys its events' fields
// may carry.
const hookish = `name: lin
base: https://api.linear.app
credential:
  env: LINEAR_API_KEY
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Linear-Signature, encoding: hex }
    delivery:  { header: Linear-Delivery }
    timestamp: { body: webhookTimestamp, unit: ms, window: 1m }
  bodies: unique
  normalize: [linear/normalize]
  keys: [team, project, label]
calls:
  viewer:
    kind: read
    request: { method: POST, path: /graphql, body: { query: "{ viewer { id name } }" } }
check: viewer
`

func TestParseHook(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(hookish))
	if err != nil {
		t.Fatal(err)
	}
	h := d.Hook
	if h == nil {
		t.Fatalf("declaration = %+v", d)
	}
	v := h.Verify
	if v.Scheme != "hmac-sha256" || v.Signed != "body" ||
		v.Signature.Header != "Linear-Signature" || v.Signature.Encoding != "hex" || v.Signature.Prefix != "" ||
		v.Delivery.Header != "Linear-Delivery" {
		t.Fatalf("verify = %+v", v)
	}
	if v.Timestamp == nil || v.Timestamp.Body != "webhookTimestamp" || v.Timestamp.Header != "" ||
		v.Timestamp.Unit != "ms" || v.Timestamp.Window != "1m" {
		t.Fatalf("timestamp = %+v", v.Timestamp)
	}
	if h.Bodies != "unique" || strings.Join(h.Normalize, " ") != "linear/normalize" ||
		strings.Join(h.Keys, " ") != "team project label" {
		t.Fatalf("hook = %+v", h)
	}
	keys := []string{}
	for _, c := range d.Commands() {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "hook.normalize" {
		t.Fatalf("commands = %v", keys)
	}
}

// A signature over timestamp and body together is a template over the
// two, with the service's literal text around them; signed: body is the
// body alone said in one word, and a challenge names the handshake a
// verified body is answered with.
func TestParseHookSignedTemplateAndChallenge(t *testing.T) {
	d, err := Parse("slack.yaml", []byte(`name: slackish
hook:
  verify:
    scheme: hmac-sha256
    signed: "v0:{timestamp}:{body}"
    signature: { header: X-Slack-Signature, encoding: hex, prefix: "v0=" }
    delivery:  { body: event_id }
    timestamp: { header: X-Slack-Request-Timestamp, unit: s, window: 5m }
  bodies: repeat
  challenge: { body: type, value: url_verification, answer: challenge }
  normalize: [slack/normalize]
  keys: [channel, team, sender, room]
`))
	if err != nil {
		t.Fatal(err)
	}
	v := d.Hook.Verify
	if v.Signed != "v0:{timestamp}:{body}" || v.Signature.Header != "X-Slack-Signature" ||
		v.Signature.Prefix != "v0=" || v.Delivery.Body != "event_id" ||
		v.Timestamp == nil || v.Timestamp.Header != "X-Slack-Request-Timestamp" ||
		v.Timestamp.Unit != "s" || v.Timestamp.Window != "5m" {
		t.Fatalf("verify = %+v", v)
	}
	if c := d.Hook.Challenge; c == nil || c.Body != "type" || c.Value != "url_verification" || c.Answer != "challenge" {
		t.Fatalf("challenge = %+v", d.Hook.Challenge)
	}
	for _, signed := range []string{"body"} {
		text := "name: q\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: " +
			fmt.Sprintf("%q", signed) + "\n    signature: { header: Q-Sig, encoding: hex }\n    delivery: { header: Q-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"
		d, err := Parse("q.yaml", []byte(text))
		if err != nil {
			t.Fatalf("signed %q: %v", signed, err)
		}
		if d.Hook.Verify.Signed != signed {
			t.Fatalf("signed %q parsed as %q", signed, d.Hook.Verify.Signed)
		}
	}
}

// A signature that covers the delivery id with the timestamp and the body,
// is written in base64 behind a prefix, may stand beside others of the same
// header, and is made with a key the secret writes is all data: the
// shape Standard Webhooks (standardwebhooks.com) signs by. A declaration
// that says none of it has no list and no key.
func TestParseHookStandardWebhooks(t *testing.T) {
	d, err := Parse("sw.yaml", []byte(`name: sw
hook:
  verify:
    scheme: hmac-sha256
    signed: "{delivery}.{timestamp}.{body}"
    signature: { header: webhook-signature, encoding: base64, list: " ", prefix: "v1," }
    key: { prefix: "whsec_", encoding: base64 }
    delivery: { header: webhook-id }
    timestamp: { header: webhook-timestamp, unit: s, window: 5m }
  bodies: repeat
  normalize: [normalize]
`))
	if err != nil {
		t.Fatal(err)
	}
	v := d.Hook.Verify
	if v.Scheme != HookScheme || v.Signed != "{delivery}.{timestamp}.{body}" ||
		v.Signature != (HookSignature{Header: "webhook-signature", Encoding: HookBase64, Prefix: "v1,", List: " "}) ||
		v.Key == nil || *v.Key != (HookKey{Prefix: "whsec_", Encoding: HookBase64}) ||
		v.Delivery != (HookDelivery{Header: "webhook-id"}) ||
		v.Timestamp == nil || *v.Timestamp != (HookTimestamp{Header: "webhook-timestamp", Unit: HookS, Window: "5m"}) {
		t.Fatalf("verify = %+v", v)
	}
	// An explicit "" is no prefix and one signature, as leaving them out is.
	d, err = Parse("sw.yaml", []byte(`name: sw
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Sig, encoding: hex, prefix: "", list: "" }
    key: { prefix: "", encoding: hex }
    delivery: { header: Id }
  bodies: unique
  normalize: [normalize]
`))
	if err != nil {
		t.Fatal(err)
	}
	if v := d.Hook.Verify; v.Signature.Prefix != "" || v.Signature.List != "" || v.Key == nil || v.Key.Prefix != "" || v.Key.Encoding != HookHex {
		t.Fatalf("verify = %+v", v)
	}
	d, err = Parse("lin.yaml", []byte(hookish))
	if err != nil {
		t.Fatal(err)
	}
	if v := d.Hook.Verify; v.Signature.List != "" || v.Key != nil {
		t.Fatalf("verify = %+v, want no list and no key", v)
	}
}

// A service that signs with an HMAC over another hash than SHA-256 says so
// in algorithm, beside the prefix and the encoding the signature arrives
// in: sha1 behind "sha1=", in hex, over the body, with the delivery's id in
// the body is the shape of Intercom's X-Hub-Signature. A declaration that
// names no algorithm, or sha256, is SHA-256's, and Hash reads both alike.
func TestParseHookAlgorithm(t *testing.T) {
	for _, tc := range []struct{ algorithm, written, hash string }{
		{"", "", HookSHA256},
		{"sha256", "sha256", HookSHA256},
		{"sha1", "sha1", HookSHA1},
		{"sha512", "sha512", HookSHA512},
	} {
		text := "name: q\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n" +
			"    signature: { header: X-Hub-Signature, encoding: hex, prefix: \"sha1=\" }\n    delivery: { body: id }\n"
		if tc.algorithm != "" {
			text += "    algorithm: " + tc.algorithm + "\n"
		}
		d, err := Parse("q.yaml", []byte(text+"  bodies: repeat\n  normalize: [normalize]\n"))
		if err != nil {
			t.Fatalf("algorithm %q: %v", tc.algorithm, err)
		}
		v := d.Hook.Verify
		if v.Algorithm != tc.written || v.Hash() != tc.hash || v.Scheme != HookScheme ||
			v.Signature != (HookSignature{Header: "X-Hub-Signature", Encoding: HookHex, Prefix: "sha1="}) {
			t.Errorf("algorithm %q: verify = %+v, hash %q, want written %q, hash %q", tc.algorithm, v, v.Hash(), tc.written, tc.hash)
		}
	}
}

// A hook verified by the secret itself in a header or in the body:
// signed, encoding and prefix do not apply, delivery is optional, and
// where the service sends its id of the delivery in the body, the
// declaration names the dot path.
func TestParseHookSecret(t *testing.T) {
	for name, tc := range map[string]struct {
		verify         string
		bodies         string
		scheme         string
		signed         string
		header         string
		sigBody        string
		encoding       string
		deliveryHeader string
		deliveryBody   string
	}{
		"no delivery": {
			"    scheme: secret\n    signature: { header: Q-Secret }\n",
			"unique", "secret", "", "Q-Secret", "", "", "", "",
		},
		"a secret in the body": {
			"    scheme: secret\n    signature: { body: token }\n",
			"unique", "secret", "", "", "token", "", "", "",
		},
		"a secret at a nested body path": {
			"    scheme: secret\n    signature: { body: data.token }\n",
			"unique", "secret", "", "", "data.token", "", "", "",
		},
		"a delivery in a header": {
			"    scheme: secret\n    signature: { header: Q-Secret }\n    delivery: { header: Q-Delivery }\n",
			"repeat", "secret", "", "Q-Secret", "", "", "Q-Delivery", "",
		},
		"a delivery in the body": {
			"    scheme: secret\n    signature: { header: Q-Secret }\n    delivery: { body: update_id }\n",
			"repeat", "secret", "", "Q-Secret", "", "", "", "update_id",
		},
		"a header timestamp": {
			"    scheme: secret\n    signature: { header: Q-Secret }\n    delivery: { header: Q-Delivery }\n    timestamp: { header: Q-Sent, unit: s, window: 5m }\n",
			"repeat", "secret", "", "Q-Secret", "", "", "Q-Delivery", "",
		},
		"a delivery in the body with hmac": {
			"    scheme: hmac-sha256\n    signed: body\n    signature: { header: Q-Sig, encoding: hex }\n    delivery: { body: meta.id }\n",
			"repeat", "hmac-sha256", "body", "Q-Sig", "", "hex", "", "meta.id",
		},
		"an hmac signature sharing its delivery header": {
			"    scheme: hmac-sha256\n    signed: body\n    signature: { header: Q-Sig, encoding: hex }\n    delivery: { header: Q-Sig }\n",
			"repeat", "hmac-sha256", "body", "Q-Sig", "", "hex", "Q-Sig", "",
		},
		"a header secret beside a body delivery of the same name": {
			"    scheme: secret\n    signature: { header: token }\n    delivery: { body: token }\n",
			"repeat", "secret", "", "token", "", "", "", "token",
		},
		"a body secret beside a header delivery of the same name": {
			"    scheme: secret\n    signature: { body: token }\n    delivery: { header: token }\n",
			"repeat", "secret", "", "", "token", "", "token", "",
		},
		"a body secret beside a delivery of another case": {
			"    scheme: secret\n    signature: { body: token }\n    delivery: { body: Token }\n",
			"repeat", "secret", "", "", "token", "", "", "Token",
		},
		"a body secret beside a header timestamp of the same name": {
			"    scheme: secret\n    signature: { body: token }\n    timestamp: { header: token, unit: s, window: 5m }\n",
			"unique", "secret", "", "", "token", "", "", "",
		},
	} {
		d, err := Parse("q.yaml", []byte("name: q\nhook:\n  verify:\n"+tc.verify+
			"  bodies: "+tc.bodies+"\n  normalize: [normalize]\n"))
		if err != nil {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		v := d.Hook.Verify
		if v.Scheme != tc.scheme || v.Signed != tc.signed ||
			v.Signature.Header != tc.header || v.Signature.Body != tc.sigBody ||
			v.Signature.Encoding != tc.encoding || v.Signature.Prefix != "" ||
			v.Delivery.Header != tc.deliveryHeader || v.Delivery.Body != tc.deliveryBody {
			t.Errorf("%s: verify = %+v", name, v)
		}
	}
}

// Bodies scoped per hook: one event's body goes to every hook that asked
// for it, and each hook drops only its own repeats.
func TestParseBodiesPerHook(t *testing.T) {
	text := strings.Replace(hookish, "bodies: unique", "bodies: unique-per-hook", 1)
	d, err := Parse("q.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Hook == nil || d.Hook.Bodies != BodiesUniquePerHook {
		t.Fatalf("hook = %+v", d.Hook)
	}
}

// A hook whose deliveries follow events, not a rhythm, says untimed: the
// quiet check never times its silence. A source that hears a person's
// chat back is untimed without the key, and one that says neither is
// timed.
func TestParseHookUntimed(t *testing.T) {
	base := pushover + "hook:\n" +
		"  verify:\n    scheme: secret\n    signature: { header: P-Secret }\n" +
		"  bodies: unique\n  normalize: [normalize]\n  keys: [chat]\n"
	for name, tc := range map[string]struct {
		text    string
		key     bool // the untimed key, as read
		untimed bool // the declaration, by the key or the chat
	}{
		"untimed":         {base + "  untimed: true\n", true, true},
		"timed, said so":  {base + "  untimed: false\n", false, false},
		"timed, unsaid":   {base, false, false},
		"a chat, unsaid":  {base + "hear:\n  field: chat\n  address: { env: PUSHOVER_USER }\n", false, true},
		"a chat, untimed": {base + "  untimed: true\nhear:\n  field: chat\n  address: { env: PUSHOVER_USER }\n", true, true},
	} {
		d, err := Parse("p.yaml", []byte(tc.text))
		if err != nil {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		if d.Hook == nil || d.Hook.Untimed != tc.key {
			t.Errorf("%s: hook = %+v, want the key %v", name, d.Hook, tc.key)
		}
		if d.Untimed() != tc.untimed {
			t.Errorf("%s: Untimed = %v, want %v", name, d.Untimed(), tc.untimed)
		}
	}
	var none *Declaration
	if none.Untimed() {
		t.Error("no declaration is untimed")
	}
}

// A hook alone is a source: one that sends in and is never called has no
// base and no calls, as one that is its limits command has neither. What
// is for the calls is refused with it. It still hears by identity:
// keeping the deliveries by who speaks needs no call.
func TestParseHookAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		text, want string
		hook       bool // parses, with a hook key
	}{
		"hook alone":                       {"name: q\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: repeat\n  normalize: [normalize]\n", "", true},
		"hook alone with hear by identity": {"name: q\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n  keys: [sender, channel]\nhear:\n  field: sender\n  by: identity\n", "", true},
		"hook and limits alone":            {"name: q\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: repeat\n  normalize: [normalize]\nlimits:\n  command: [q, \"{provider}\"]\n  kinds: { kimi: kimi }\n", "", true},
		"a base and no calls":              {"name: q\nbase: https://q.example.com\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: repeat\n  normalize: [normalize]\n", "base: is for the calls of a source, and this file declares none (it has hook alone)", false},
		"a credential and no calls":        {"name: q\ncredential: { env: Q }\nhook:\n  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: repeat\n  normalize: [normalize]\n", "credential: is for the calls of a source", false},
		"a check and no calls":             {"name: q\ncheck: ping\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n", "check: is for the calls of a source", false},
		"an idempotency and no calls":      {"name: q\nidempotency: Idempotency-Key\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n", "idempotency: is for the calls of a source", false},
		"a notify and no calls":            {"name: q\nnotify: { call: tell }\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n", "notify: is for the calls of a source", false},
		"neither calls, limits nor hook":   {"name: q\n", "calls: missing: a source is the calls it declares, or its limits command, or what it sends in (hook)", false},
	} {
		d, err := Parse("f", []byte(tc.text))
		if tc.hook {
			if err != nil {
				t.Errorf("%s: err = %v", name, err)
			} else if d.Hook == nil {
				t.Errorf("%s: hook = nil", name)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// What is refused of the hook keys is what would fail at every delivery:
// no way to verify one, a command that is no list of strings or has no
// program, a timestamp in two places or none.
func TestParseHookRefusals(t *testing.T) {
	verify := "  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n"
	src := func(body string) string {
		return "name: q\nbase: https://q.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" + body
	}
	hooked := func(body string) string { return src("hook:\n" + body) }
	jwksCredentials := hooked(jwtVerify("jwks", "    jwks: https://reader:top-secret@keys.example.com/certs\n") + "  bodies: unique\n  normalize: [normalize]\n")
	for name, tc := range map[string]struct{ text, want string }{
		"no verify":                            {hooked("  bodies: unique\n  normalize: [normalize]\n"), "hook.verify: missing: how the core verifies a delivery"},
		"no bodies":                            {hooked(verify + "  normalize: [normalize]\n"), "hook.bodies: missing: unique, unique-per-hook, repeat"},
		"no normalize":                         {hooked(verify + "  bodies: unique\n"), "hook.normalize: missing: the command that turns a verified body into the envelope"},
		"a key it does not have":               {hooked(verify + "  bodies: unique\n  normalize: [normalize]\n  secret: s\n"), "hook.secret: unknown key (known here: verify, bodies, challenge, normalize, keys, register, untimed)"},
		"bodies that are neither":              {hooked(verify + "  bodies: sometimes\n  normalize: [normalize]\n"), `hook.bodies: "sometimes": want unique, unique-per-hook, repeat`},
		"a normalize that is a string":         {hooked(verify + "  bodies: unique\n  normalize: normalize\n"), "hook.normalize: want a list of strings"},
		"a normalize with no program":          {hooked(verify + "  bodies: unique\n  normalize: []\n"), "hook.normalize: an empty list"},
		"a normalize that leaves the file":     {hooked(verify + "  bodies: unique\n  normalize: [../normalize]\n"), `hook.normalize: the program "../normalize" has a '.' or '..' segment`},
		"a key that is none":                   {hooked(verify + "  bodies: unique\n  normalize: [normalize]\n  keys: [team, Team]\n"), `hook.keys: "Team": a key is lowercase letters, digits and _`},
		"a key listed twice":                   {hooked(verify + "  bodies: unique\n  normalize: [normalize]\n  keys: [team, team]\n"), "hook.keys: team is listed twice"},
		"the derived speaker key":              {hooked(verify + "  bodies: unique\n  normalize: [normalize]\n  keys: [speaker]\n"), "hook.keys: speaker is derived by the yard for hearing by identity, so it is not a hook key"},
		"an untimed that is neither":           {hooked(verify + "  bodies: unique\n  normalize: [normalize]\n  untimed: sometimes\n"), `hook.untimed: want true or false, got "sometimes"`},
		"no scheme":                            {hooked("  verify:\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.scheme: missing: how a delivery is verified (hmac-sha256, secret, jwt)"},
		"a scheme that is none":                {hooked("  verify:\n    scheme: sha1\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), `"sha1": want hmac-sha256, secret`},
		"no signed":                            {hooked("  verify:\n    scheme: hmac-sha256\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signed: missing: what the signature covers (body)"},
		"a signed that is none":                {hooked("  verify:\n    scheme: hmac-sha256\n    signed: headers\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), `"headers": missing {body}`},
		"no signature":                         {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature: missing"},
		"no delivery":                          {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery: missing"},
		"a signature with no header":           {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.header: missing"},
		"a header that is none":                {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: \"S Sig\", encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), `"S Sig" is no name of a header`},
		"an encoding that is none":             {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: base32 }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), `"base32": a signature arrives hex or base64`},
		"no encoding":                          {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.encoding: missing: how the signature arrives (hex, base64)"},
		"a list that is no string":             {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex, list: [\" \"] }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.list: want a string, got a list"},
		"a secret with a list":                 {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret, list: \" \" }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.list: is for scheme hmac-sha256"},
		"a key with no encoding":               {hooked(verify + "    key: { prefix: \"whsec_\" }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key.encoding: missing: how the secret writes the key (hex, base64)"},
		"a key encoding that is none":          {hooked(verify + "    key: { prefix: \"whsec_\", encoding: base32 }\n  bodies: unique\n  normalize: [normalize]\n"), `"base32": a key is written hex or base64`},
		"a key prefix that is no string":       {hooked(verify + "    key: { prefix: 5, encoding: base64 }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key.prefix: want a string, got int 5"},
		"a verify key it does not have":        {hooked(verify + "    key: { prefix: \"whsec_\", encoding: base64, algorithm: sha1 }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key.algorithm: unknown key (known here: prefix, encoding)"},
		"a key that is no mapping":             {hooked(verify + "    key: base64\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key: want a mapping"},
		"a secret with a key":                  {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    key: { prefix: \"whsec_\", encoding: base64 }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key: is for scheme hmac-sha256"},
		"an algorithm that is none":            {hooked(verify + "    algorithm: md5\n  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.algorithm: "md5": want sha256, sha1, sha512`},
		"an algorithm in upper case":           {hooked(verify + "    algorithm: SHA1\n  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.algorithm: "SHA1": want sha256, sha1, sha512`},
		"an algorithm that is no string":       {hooked(verify + "    algorithm: 256\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.algorithm: want a string, got int 256"},
		"a secret with an algorithm":           {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    algorithm: sha1\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.algorithm: is for scheme hmac-sha256"},
		"a timestamp in both":                  {hooked(verify + "    timestamp: { body: ts, header: S-Ts, unit: ms, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n"), "a timestamp is in the body or in a header, not both"},
		"a timestamp in neither":               {hooked(verify + "    timestamp: { unit: ms, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.timestamp.body: missing: where the timestamp arrives"},
		"a timestamp with no unit":             {hooked(verify + "    timestamp: { body: ts, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.timestamp.unit: missing: ms or s"},
		"a unit that is none":                  {hooked(verify + "    timestamp: { body: ts, unit: ns, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n"), `"ns": want ms or s`},
		"a timestamp with no window":           {hooked(verify + "    timestamp: { body: ts, unit: ms }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.timestamp.window: missing"},
		"a window that is none":                {hooked(verify + "    timestamp: { body: ts, unit: ms, window: a minute }\n  bodies: unique\n  normalize: [normalize]\n"), `"a minute": a window is a positive duration (1m)`},
		"a window that is not positive":        {hooked(verify + "    timestamp: { body: ts, unit: ms, window: 0s }\n  bodies: unique\n  normalize: [normalize]\n"), `"0s": a window is a positive duration (1m)`},
		"a path that is none":                  {hooked(verify + "    timestamp: { body: data..ts, unit: ms, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n"), `"data..ts": a dot path into the body`},
		"a header time left unsigned":          {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.signed: "body" with the timestamp in the header S-Ts: nothing signs a header`},
		"a secret with signed":                 {hooked("  verify:\n    scheme: secret\n    signed: body\n    signature: { header: S-Secret }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signed: is for scheme hmac-sha256"},
		"a secret with encoding":               {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret, encoding: hex }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.encoding: is for scheme hmac-sha256"},
		"a secret with a prefix":               {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret, prefix: \"Token \" }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.prefix: is for scheme hmac-sha256"},
		"a secret with no signature":           {hooked("  verify:\n    scheme: secret\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature: missing: where the secret arrives (header: its name, or body: a dot path into it)"},
		"a secret header that is none":         {hooked("  verify:\n    scheme: secret\n    signature: { header: \"S Secret\" }\n  bodies: unique\n  normalize: [normalize]\n"), `"S Secret" is no name of a header`},
		"a secret in a header and in the body": {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret, body: token }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.header: a secret is in a header or in the body, not both"},
		"a secret in neither":                  {hooked("  verify:\n    scheme: secret\n    signature: {}\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.header: missing: where the secret arrives (header: its name, or body: a dot path into it)"},
		"a secret body that is no path":        {hooked("  verify:\n    scheme: secret\n    signature: { body: data..token }\n  bodies: unique\n  normalize: [normalize]\n"), `"data..token": a dot path into the body (token)`},
		"body secret = delivery":               {hooked("  verify:\n    scheme: secret\n    signature: { body: token }\n    delivery: { body: token }\n  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.delivery.body: the body field "token" holding the secret cannot also name the delivery id`},
		"body secret = timestamp":              {hooked("  verify:\n    scheme: secret\n    signature: { body: token }\n    timestamp: { body: token, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.timestamp.body: the body field "token" holding the secret cannot also be a timestamp`},
		"header secret = delivery":             {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    delivery: { header: S-Secret }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery.header: the header S-Secret holding the secret cannot also name the delivery id"},
		"header secret = timestamp":            {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    timestamp: { header: S-Secret, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.timestamp.header: the header S-Secret holding the secret cannot also be a timestamp"},
		"header secret = delivery, other case": {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    delivery: { header: s-secret }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery.header: the header S-Secret holding the secret cannot also name the delivery id"},
		"secret is challenge body":             {hooked("  verify:\n    scheme: secret\n    signature: { body: token }\n  bodies: unique\n  challenge: { body: token, value: verify, answer: challenge }\n  normalize: [normalize]\n"), "hook.challenge.body: the body field holding the secret cannot name a challenge"},
		"secret is challenge answer":           {hooked("  verify:\n    scheme: secret\n    signature: { body: token }\n  bodies: unique\n  challenge: { body: type, value: verify, answer: token }\n  normalize: [normalize]\n"), "hook.challenge.answer: the body field holding the secret cannot be a challenge answer"},
		"a body secret with hmac":              {hooked("  verify:\n    scheme: hmac-sha256\n    signed: body\n    signature: { header: S-Sig, encoding: hex, body: token }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature.body: is for scheme secret: with hmac-sha256 the signature arrives in a header"},
		"a delivery in both":                   {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    delivery: { header: S-Delivery, body: update_id }\n  bodies: unique\n  normalize: [normalize]\n"), "a delivery id is in a header or in the body, not both"},
		"a delivery in neither":                {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    delivery: {}\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery.header: missing: where the service's id of the delivery arrives"},
		"a delivery path that is none":         {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    delivery: { body: data..id }\n  bodies: unique\n  normalize: [normalize]\n"), `"data..id": a dot path into the body`},
		"bodies that repeat with no delivery":  {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n  bodies: repeat\n  normalize: [normalize]\n"), "hook.bodies: repeat: needs verify.delivery"},
		"a signed template with no body":       {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"v0:{timestamp}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "missing {body}"},
		"a signed template with no time":       {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"v0:{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "missing {timestamp}"},
		"a signed template with body twice":    {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{body}:{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "repeated {body}"},
		"a signed template with time twice":    {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{timestamp}:{timestamp}:{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "repeated {timestamp}"},
		"a signed template with an unknown":    {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"v0:{sig}:{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "unknown placeholder {sig}: a signed template names {body}, {timestamp} and {delivery} alone"},
		"a signed template with no timestamp":  {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"v0:{timestamp}:{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n"), "{timestamp} with no timestamp"},
		"a template with delivery twice":       {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{delivery}.{delivery}.{timestamp}.{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "repeated {delivery}: a signed template names {delivery} at most once"},
		"a template reading a body delivery":   {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{delivery}.{timestamp}.{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { body: id }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "{delivery} with the delivery id in the body: a signed template reads the id from a header"},
		"a signed template with no delivery":   {hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{delivery}.{timestamp}.{body}\"\n    signature: { header: S-Sig, encoding: hex }\n    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery: missing"},
		"a challenge with no body":             {hooked(verify + "  bodies: unique\n  challenge: { value: url_verification, answer: challenge }\n  normalize: [normalize]\n"), "hook.challenge.body: missing"},
		"a challenge with no value":            {hooked(verify + "  bodies: unique\n  challenge: { body: type, answer: challenge }\n  normalize: [normalize]\n"), "hook.challenge.value: missing"},
		"a challenge with no answer":           {hooked(verify + "  bodies: unique\n  challenge: { body: type, value: url_verification }\n  normalize: [normalize]\n"), "hook.challenge.answer: missing"},
		"a challenge body that is no path":     {hooked(verify + "  bodies: unique\n  challenge: { body: data..type, value: url_verification, answer: challenge }\n  normalize: [normalize]\n"), `"data..type": a dot path into the body`},
		"a challenge answer that is no path":   {hooked(verify + "  bodies: unique\n  challenge: { body: type, value: url_verification, answer: data..challenge }\n  normalize: [normalize]\n"), `"data..challenge": a dot path into the body`},
		"a jwt with no token":                  {hooked(jwtVerify("token") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.token: missing: the header the token arrives in"},
		"a jwt with no jwks":                   {hooked(jwtVerify("jwks") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.jwks: missing: the HTTPS address of the signer's keys"},
		"a jwt with no issuer":                 {hooked(jwtVerify("issuer") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.issuer: missing"},
		"a jwt with no audience":               {hooked(jwtVerify("audience") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.audience: missing"},
		"a jwks over plain http":               {hooked(jwtVerify("jwks", "    jwks: http://keys.example.com/certs\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.jwks: the keys are fetched over HTTPS"},
		"a jwks that is no address":            {hooked(jwtVerify("jwks", "    jwks: keys\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.jwks: the keys are fetched over HTTPS"},
		"a jwks URL with credentials":          {jwksCredentials, "hook.verify.jwks: the keys address cannot carry credentials"},
		"an empty issuer list":                 {hooked(jwtVerify("issuer", "    issuer: []\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.issuer: an empty list"},
		"an issuer that is no list":            {hooked(jwtVerify("issuer", "    issuer: https://issuer.example.com\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.issuer: want a list"},
		"an audience with an unknown":          {hooked(jwtVerify("audience", "    audience: \"{hook}\"\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.audience: "{hook}": unknown placeholder {hook}: a value names {hook_url} and {secret} alone`},
		"an audience with a stray brace":       {hooked(jwtVerify("audience", "    audience: \"{hook_url}}\"\n") + "  bodies: unique\n  normalize: [normalize]\n"), "a brace that is no placeholder"},
		"a claim with an unknown":              {hooked(jwtVerify("claims", "    claims: { email: \"{email}\" }\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.claims.email: "{email}": unknown placeholder {email}`},
		"a claim that is a number":             {hooked(jwtVerify("claims", "    claims: { email_verified: 1 }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.claims.email_verified: want text or true or false, got int 1"},
		"a claim that is a list":               {hooked(jwtVerify("claims", "    claims: { email: [a, b] }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.claims.email: want text or true or false, got a list"},
		"a claim that is empty":                {hooked(jwtVerify("claims", "    claims: { email: \"\" }\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.claims.email: want a string, got ""`},
		"a strip that is no path":              {hooked(jwtVerify("strip", "    strip: [a..b]\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.strip: "a..b": a dot path into the body`},
		"a token header that is none":          {hooked(jwtVerify("token", "    token: { header: \"Auth orization\" }\n") + "  bodies: unique\n  normalize: [normalize]\n"), `"Auth orization" is no name of a header`},
		"a token with no header":               {hooked(jwtVerify("token", "    token: { prefix: \"Bearer \" }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.token.header: missing"},
		"a jwt with signed":                    {hooked(jwtVerify("", "    signed: body\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signed: is not for scheme jwt"},
		"a jwt with a signature":               {hooked(jwtVerify("", "    signature: { header: S-Sig }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.signature: is not for scheme jwt"},
		"a jwt with an algorithm":              {hooked(jwtVerify("", "    algorithm: sha1\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.algorithm: is not for scheme jwt"},
		"a jwt with a key":                     {hooked(jwtVerify("", "    key: { encoding: hex }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.key: is not for scheme jwt"},
		"a jwt with a timestamp":               {hooked(jwtVerify("", "    timestamp: { body: ts, unit: s, window: 5m }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.timestamp: is not for scheme jwt"},
		"a jwt that repeats with no delivery":  {hooked(jwtVerify("delivery") + "  bodies: repeat\n  normalize: [normalize]\n"), "hook.bodies: repeat: needs verify.delivery"},
		"a jwt delivery in the token header":   {hooked(jwtVerify("delivery", "    delivery: { header: authorization }\n") + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.delivery.header: the header Authorization holding the token cannot also name the delivery id"},
		"a jwt delivery in a stripped field":   {hooked(jwtVerify("delivery", "    delivery: { body: authorizationEventObject.systemIdToken }\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.delivery.body: the body field "authorizationEventObject.systemIdToken" is stripped`},
		"a jwt delivery under a strip":         {hooked(jwtVerify("strip", "    strip: [chat.messagePayload]\n") + "  bodies: unique\n  normalize: [normalize]\n"), `hook.verify.delivery.body: the body field "chat.messagePayload.message.name" is stripped`},
		"a jwt key under hmac":                 {hooked(strings.Replace(verify, "    delivery:", "    jwks: https://keys.example.com/certs\n    delivery:", 1) + "  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.jwks: is for scheme jwt"},
		"a jwt key under secret":               {hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n    strip: [token]\n  bodies: unique\n  normalize: [normalize]\n"), "hook.verify.strip: is for scheme jwt"},
		"a challenge key it does not have":     {hooked(verify + "  bodies: unique\n  challenge: { body: type, value: url_verification, answer: challenge, echo: challenge }\n  normalize: [normalize]\n"), "hook.challenge.echo: unknown key (known here: body, value, answer)"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
		if name == "a jwks URL with credentials" && err != nil && strings.Contains(err.Error(), "top-secret") {
			t.Errorf("the reader exposed URL credentials: %v", err)
		}
	}
	// One mistake is one line: a scheme that is none is not also told to
	// be missing.
	_, err := Parse("f", []byte(hooked("  verify:\n    scheme: sha1\n    signed: body\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n  bodies: unique\n  normalize: [normalize]\n")))
	var errs Errors
	if !errors.As(err, &errs) || len(errs) != 1 {
		t.Fatalf("errors = %v, want one", err)
	}
	// An algorithm that is none is the one error, and so is one with scheme
	// secret: the second is not also a name to check.
	for name, withAlgorithm := range map[string]string{
		"none":   "  verify:\n    scheme: hmac-sha256\n    signed: body\n    algorithm: md5\n    signature: { header: S-Sig, encoding: hex }\n    delivery: { header: S-Delivery }\n",
		"secret": "  verify:\n    scheme: secret\n    algorithm: md5\n    signature: { header: S-Secret }\n",
	} {
		_, err = Parse("f", []byte(hooked(withAlgorithm+"  bodies: unique\n  normalize: [normalize]\n")))
		if !errors.As(err, &errs) || len(errs) != 1 {
			t.Fatalf("algorithm %s: errors = %v, want one", name, err)
		}
	}
	// Bodies that repeat with no delivery under scheme secret are the one
	// error: no delivery is only refused then.
	_, err = Parse("f", []byte(hooked("  verify:\n    scheme: secret\n    signature: { header: S-Secret }\n  bodies: repeat\n  normalize: [normalize]\n")))
	if !errors.As(err, &errs) || len(errs) != 1 {
		t.Fatalf("errors = %v, want one", err)
	}
	// A {delivery} with no delivery named at all is the missing delivery's
	// one error, and one with the id in a header and in the body is the
	// both-places error: neither is also a template with no header to read.
	for name, delivery := range map[string]string{"none": "", "both": "    delivery: { header: S-Delivery, body: id }\n"} {
		_, err = Parse("f", []byte(hooked("  verify:\n    scheme: hmac-sha256\n    signed: \"{delivery}.{timestamp}.{body}\"\n    signature: { header: S-Sig, encoding: hex }\n"+delivery+"    timestamp: { header: S-Ts, unit: s, window: 5m }\n  bodies: unique\n  normalize: [normalize]\n")))
		if !errors.As(err, &errs) || len(errs) != 1 {
			t.Fatalf("delivery %s: errors = %v, want one", name, err)
		}
	}
	// A timestamp in both places is its own error, and not also the header
	// that signed: body leaves unsigned.
	_, err = Parse("f", []byte(hooked(verify+"    timestamp: { body: ts, header: S-Ts, unit: ms, window: 1m }\n  bodies: unique\n  normalize: [normalize]\n")))
	if !errors.As(err, &errs) || len(errs) != 1 {
		t.Fatalf("errors = %v, want one", err)
	}
}

// The events key: the envelope types that are CI runs and that tell the
// pull request's head, and the commands that read the pull request and
// its CI back. Each stands alone: either list without the commands, and
// either command without the other.
func TestParseEvents(t *testing.T) {
	const file = `name: forge
base: https://forge.test
credential: { env: FORGE_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
events:
  runs: [workflow_run, check_suite]
  head_from: [pull_request, pull_request_review]
  pr: [forge/pr]
  ci: [forge/ci]
`
	d, err := Parse("forge.yaml", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	ev := d.Events
	if ev == nil {
		t.Fatalf("declaration = %+v, want events", d)
	}
	if strings.Join(ev.Runs, " ") != "workflow_run check_suite" ||
		strings.Join(ev.HeadFrom, " ") != "pull_request pull_request_review" ||
		strings.Join(ev.PR, " ") != "forge/pr" || strings.Join(ev.CI, " ") != "forge/ci" {
		t.Fatalf("events = %+v", ev)
	}
	keys := []string{}
	for _, c := range d.Commands() {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "events.pr events.ci" {
		t.Fatalf("commands = %v", keys)
	}

	// The lists without the commands: runs are judged against the head
	// the events told, and the head is never read back.
	d, err = Parse("forge.yaml", []byte(`name: forge
base: https://forge.test
credential: { env: FORGE_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
events:
  runs: [workflow_run]
  head_from: [pull_request]
`))
	if err != nil {
		t.Fatal(err)
	}
	if ev := d.Events; ev == nil || len(ev.PR) > 0 || len(ev.CI) > 0 || len(d.Commands()) > 0 {
		t.Fatalf("events = %+v, commands = %v", ev, d.Commands())
	}
}

func TestParseEventsRefusals(t *testing.T) {
	src := func(body string) string {
		return "name: q\nbase: https://q.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" + body
	}
	evented := func(body string) string { return src("events:\n" + body) }
	for name, tc := range map[string]struct{ text, want string }{
		"a key it does not have":     {evented("  ran: [workflow_run]\n"), "events.ran: unknown key (known here: runs, head_from, pr, ci)"},
		"runs that are a string":     {evented("  runs: workflow_run\n"), "events.runs: want a list ([a, b]), got \"workflow_run\""},
		"a run listed twice":         {evented("  runs: [workflow_run, workflow_run]\n"), "events.runs: workflow_run is listed twice"},
		"head_from that is a string": {evented("  head_from: pull_request\n"), "events.head_from: want a list ([a, b]), got \"pull_request\""},
		"a pr that is a string":      {evented("  pr: forge/pr\n"), "events.pr: want a list of strings ([program, events/pr])"},
		"a pr with no program":       {evented("  pr: []\n"), "events.pr: an empty list"},
		"a pr that leaves the file":  {evented("  pr: [../pr]\n"), `events.pr: the program "../pr" has a '.' or '..' segment`},
		"a ci that is a string":      {evented("  ci: forge/ci\n"), "events.ci: want a list of strings ([program, events/ci])"},
		"a ci with no program":       {evented("  ci: []\n"), "events.ci: an empty list"},
		"events that are no mapping": {src("events: [runs]\n"), "events: want a mapping (key: value), got a list"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestParseGit(t *testing.T) {
	const file = `name: forge
base: https://forge.test
credential: { env: FORGE_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
git:
  credential: [forge/git-credential]
`
	d, err := Parse("forge.yaml", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if d.Git == nil || strings.Join(d.Git.Credential, " ") != "forge/git-credential" {
		t.Fatalf("git = %+v", d.Git)
	}
	keys := []string{}
	for _, c := range d.Commands() {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "git.credential" {
		t.Fatalf("commands = %v", keys)
	}
}

func TestParseGitRefusals(t *testing.T) {
	src := func(body string) string {
		return "name: q\nbase: https://q.example.com\ncredential: { env: Q_TOKEN }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" + body
	}
	gitted := func(body string) string { return src("git:\n" + body) }
	for name, tc := range map[string]struct{ text, want string }{
		"a key it does not have":            {gitted("  helper: [q/git-credential]\n"), "git.helper: unknown key (known here: credential)"},
		"a credential that is a string":     {gitted("  credential: forge/git-credential\n"), "git.credential: want a list of strings ([program, git/credential])"},
		"a credential with no program":      {gitted("  credential: []\n"), "git.credential: an empty list"},
		"a credential that leaves the file": {gitted("  credential: [../git-credential]\n"), `git.credential: the program "../git-credential" has a '.' or '..' segment`},
		"git that is no mapping":            {src("git: [credential]\n"), "git: want a mapping (key: value), got a list"},
		"git beside no credential": {strings.Replace(src("git:\n  credential: [q/git-credential]\n"), "credential: { env: Q_TOKEN }\n", "", 1),
			"git: carries the source's token to git, and the file names no credential"},
		"git beside a credential that is an address": {strings.Replace(src("git:\n  credential: [q/git-credential]\n"), "credential: { env: Q_TOKEN }", "credential: { env: Q_URL, url: true }", 1),
			"git: carries the source's token to git, and the credential is the address every call goes to (credential.url: true), not a token"},
		"git on a file with no calls": {"name: q\nhook:\n  verify: { scheme: secret, signature: { header: X-Secret } }\n  bodies: unique\n  normalize: [q/normalize]\ngit:\n  credential: [q/git-credential]\n",
			"git: carries the source's token to git, and this file declares no credential (it has hook alone)"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// A hear key: the envelope field that must hold a user's address, the
// variable it is under in a user's env file, and from, which narrows whom
// the source hears to the operator. Without from every user whose env
// file sets the address is heard. Subscribe is the filter a claim
// approval subscribes the yard's hearer with beside the claimed address,
// left out where the address alone is the filter.
func TestParseHear(t *testing.T) {
	base := pushover + "hook:\n" +
		"  verify:\n    scheme: secret\n    signature: { header: P-Secret }\n" +
		"  bodies: unique\n  normalize: [normalize]\n  keys: [chat]\n"
	with := func(hear string) string { return base + "hear:\n" + hear }
	d, err := Parse("p.yaml", []byte(with("  field: chat\n  address: { env: PUSHOVER_USER }\n  from: operator\n")))
	if err != nil {
		t.Fatal(err)
	}
	if h := d.Hear; h == nil || h.Field != "chat" || h.Address.Env != "PUSHOVER_USER" || h.From != HearFromOperator {
		t.Fatalf("hear = %+v", d.Hear)
	}
	d, err = Parse("p.yaml", []byte(with("  field: chat\n  address: { env: PUSHOVER_USER }\n")))
	if err != nil {
		t.Fatal(err)
	}
	if h := d.Hear; h == nil || h.Field != "chat" || h.Address.Env != "PUSHOVER_USER" || h.From != "" {
		t.Fatalf("hear = %+v", d.Hear)
	}
	d, err = Parse("p.yaml", []byte(with("  field: chat\n  address: { env: PUSHOVER_USER }\n  subscribe: { type: message }\n")))
	if err != nil {
		t.Fatal(err)
	}
	if h := d.Hear; h == nil || len(h.Subscribe) != 1 || h.Subscribe["type"] != "message" {
		t.Fatalf("hear = %+v", d.Hear)
	}
}

// Hearing by identity: the field holds a speaker's id in the source,
// matched against a user's identity there. It needs no notify key and
// no address, and address and from are refused with it, as is a field
// no hook key names and a by that is no way the yard hears. A hook
// alone hears by identity too: keeping the deliveries by who speaks
// needs no call.
func TestParseHearByIdentity(t *testing.T) {
	hooked := "hook:\n" +
		"  verify:\n    scheme: secret\n    signature: { header: P-Secret }\n" +
		"  bodies: unique\n  normalize: [normalize]\n  keys: [sender, channel]\n"
	base := pushover + hooked
	// Without its notify key the file still parses by identity: hearing
	// by who speaks names no address telling reads.
	unnotified := strings.SplitN(pushover, "notify:\n", 2)[0] + hooked
	// A hook alone, and nothing else: no base, no calls, no notify.
	hookAlone := "name: q\n" + hooked
	for _, text := range []string{
		base + "hear:\n  field: sender\n  by: identity\n",
		unnotified + "hear:\n  field: sender\n  by: identity\n",
		hookAlone + "hear:\n  field: sender\n  by: identity\n",
	} {
		d, err := Parse("p.yaml", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if h := d.Hear; h == nil || h.Field != "sender" || h.By != HearByIdentity || !h.ByIdentity() || !d.HearsByIdentity() {
			t.Fatalf("hear = %+v", d.Hear)
		}
		if _, _, ok := d.ClaimAddress(); ok {
			t.Fatal("a source hearing by identity claims an address")
		}
	}
	for name, tc := range map[string]struct{ text, want string }{
		"by identity with an address": {base + "hear:\n  field: sender\n  by: identity\n  address: { env: PUSHOVER_USER }\n",
			"hear.address: is for hearing by address, and by: identity hears by who a speaker is: leave address out with by: identity"},
		"by identity with a from": {base + "hear:\n  field: sender\n  by: identity\n  from: operator\n",
			"hear.from: is for hearing by address, and by: identity hears by who a speaker is: leave from out with by: identity"},
		"a by that is none": {base + "hear:\n  field: sender\n  by: address\n  address: { env: PUSHOVER_USER }\n",
			`hear.by: "address": want identity`},
		"a field under no key": {base + "hear:\n  field: room\n  by: identity\n",
			"hear.field: room is no key the envelope carries: hook.keys names sender, channel"},
		"no field": {base + "hear:\n  by: identity\n",
			"hear.field: missing: the envelope field that must hold a user's address (chat)"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// What is refused of the hear key is what would fail at every delivery,
// or hear nothing: no field, no address, a field the envelope carries
// under no key the file names, an address that is not the one telling
// reads, a from that is no role, a subscribe that is no filter or names
// the field the claim sets itself, and a hear without the hook that
// receives or the notify that names the address.
func TestParseHearRefusals(t *testing.T) {
	hooked := "hook:\n" +
		"  verify:\n    scheme: secret\n    signature: { header: P-Secret }\n" +
		"  bodies: unique\n  normalize: [normalize]\n  keys: [chat]\n"
	base := pushover + hooked
	with := func(hear string) string { return base + "hear:\n" + hear }
	good := "  field: chat\n  address: { env: PUSHOVER_USER }\n"
	// unnotified is the file without its notify key: pushover ends in it.
	unnotified := strings.SplitN(pushover, "notify:\n", 2)[0] + hooked + "hear:\n" + good
	for name, tc := range map[string]struct{ text, want string }{
		"no field":                        {with("  address: { env: PUSHOVER_USER }\n"), "hear.field: missing: the envelope field that must hold a user's address (chat)"},
		"no address":                      {with("  field: chat\n"), "hear.address: missing: { env: <the name the address is under in a user's env file> }"},
		"an address with no env":          {with("  field: chat\n  address: {}\n"), "hear.address.env: missing: the name of the variable the address is in, in a user's env file"},
		"a key it does not have":          {with(good + "  allow: [chat]\n"), "hear.allow: unknown key (known here: field, by, address, from, subscribe)"},
		"an address key it does not have": {with("  field: chat\n  address: { env: PUSHOVER_USER, file: u.env }\n"), "hear.address.file: unknown key (known here: env)"},
		"a field that is none":            {with("  field: Chat\n  address: { env: PUSHOVER_USER }\n"), `hear.field: "Chat": a field is lowercase letters, digits and _`},
		"a field under no key":            {with("  field: room\n  address: { env: PUSHOVER_USER }\n"), "hear.field: room is no key the envelope carries: hook.keys names chat"},
		"an address that is no variable":  {with("  field: chat\n  address: { env: \"9LIVES\" }\n"), `hear.address.env: "9LIVES" is no name of a variable`},
		"an address telling does not read": {with("  field: chat\n  address: { env: PUSHOVER_ALIAS }\n"),
			"hear.address.env: PUSHOVER_ALIAS is not the address telling reads: notify.address.env names PUSHOVER_USER, and hear reads the same file"},
		"a from that is none": {with(good + "  from: crew\n"), `hear.from: "crew": want operator`},
		"a subscribe that is no mapping": {with(good + "  subscribe: type=message\n"),
			"hear.subscribe: want a mapping (key: value), got \"type=message\""},
		"a subscribe key that is none": {with(good + "  subscribe: { Type: message }\n"),
			`hear.subscribe.Type: "Type": a filter key is lowercase letters, digits and _`},
		"a subscribe with no value": {with(good + "  subscribe: { type: \"\" }\n"),
			`hear.subscribe.type: want a string, got ""`},
		"a subscribe naming the field": {with(good + "  subscribe: { chat: \"123\" }\n"),
			"hear.subscribe.chat: chat is the field the claim sets to the claimed address: subscribe names only the filter beside it"},
		"hear without hook": {pushover + "hear:\n" + good,
			"hear: needs hook: hear keeps the deliveries of a source, and this file has no hook key to receive any"},
		"hear without notify": {unnotified,
			"hear: needs notify: hear keeps the deliveries from an address the notify key names, and this file has no notify key to name one"},
		"hear with hook alone": {"name: q\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n  keys: [chat]\nhear:\n" + good,
			"hear: hearing by address names a notify address, and this file declares none (it has hook alone): hear by identity (by: identity)"},
		"hook alone, by identity, a field under no key": {"name: q\nhook:\n  verify:\n    scheme: secret\n    signature: { header: Q-Secret }\n  bodies: unique\n  normalize: [normalize]\n  keys: [chat]\nhear:\n  field: room\n  by: identity\n",
			"hear.field: room is no key the envelope carries: hook.keys names chat"},
		"hear with limits alone": {"name: q\nlimits:\n  command: [q, \"{provider}\"]\n  kinds: { kimi: kimi }\nhear:\n  field: sender\n  by: identity\n",
			"hear: needs hook: hear keeps the deliveries of a source, and this file has no hook key to receive any"},
	} {
		_, err := Parse("f", []byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	limitsOnlyAddress := "name: q\nlimits:\n  command: [q, \"{provider}\"]\n  kinds: { kimi: kimi }\nhear:\n  field: sender\n  address: { env: SENDER }\n"
	_, err := Parse("f", []byte(limitsOnlyAddress))
	if err == nil || !strings.Contains(err.Error(), "hear: needs hook:") || strings.Contains(err.Error(), "hearing by address names a notify address") {
		t.Fatalf("hear by address on limits alone = %v, want only the needs-hook refusal", err)
	}
}

// thread.assignee says the source's open takes whom the thread is
// assigned to, and by which part of their identity. Absent, its open
// assigns nobody.
func TestParseThreadAssignee(t *testing.T) {
	d, err := Parse("lin.yaml", []byte(linearish))
	if err != nil {
		t.Fatal(err)
	}
	if d.Thread.Assignee != "" {
		t.Fatalf("thread = %+v, want no assignee", d.Thread)
	}
	for _, part := range []string{AssigneeID, AssigneeKey} {
		with := strings.Replace(linearish, "  states: [started, review, done]\n", "  states: [started, review, done]\n  assignee: "+part+"\n", 1)
		if d, err = Parse("lin.yaml", []byte(with)); err != nil {
			t.Fatal(err)
		}
		if d.Thread.Assignee != part {
			t.Fatalf("thread = %+v, want assignee %s", d.Thread, part)
		}
	}
}
