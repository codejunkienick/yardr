package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/source"
)

// The acme connector the tests' reader serves: one minted source with a
// read call, an update call and an update that sends a file, and three
// presets over them.
const acmeDecl = `name: acme
base: https://acme.example.com/v1
credential:
  env: ACME_TOKEN
  header: "Authorization: Bearer {credential}"
  mint: [ACME_ACCOUNT]
  mint_command: [acme-mint]
calls:
  search: { kind: read, request: { method: GET, path: /messages } }
  draft: { kind: update, request: { method: POST, path: /drafts } }
  upload:
    kind: update
    params: { script: { type: file, max: 1048576 } }
    request: { method: PUT, path: /scripts, body: { "worker.js": "{script}" } }
`

const acmeMint = "#!/bin/sh\n# mint a token from the account\n"

// acmePack is a fake embedded connector the test moves between asking,
// approving and carrying.
type acmePack struct {
	label, build string
	text         string
	files        map[string]string
	presets      []AskPreset
}

func newAcmePack() *acmePack {
	return &acmePack{label: "embedded in yardr test1", build: "test1", text: acmeDecl,
		files: map[string]string{"acme-mint": acmeMint},
		presets: []AskPreset{
			{Name: "read", Grants: []AskPresetGrant{{Source: "acme", Calls: []string{"read"}}}},
			{Name: "drafts", Grants: []AskPresetGrant{{Source: "acme", Calls: []string{"read", "draft"}}}},
			{Name: "deploy", Grants: []AskPresetGrant{{Source: "acme", Calls: []string{"upload"}}}},
		}}
}

func (f *acmePack) reading() *PackReading {
	d, _ := source.Parse("acme", []byte(f.text))
	src := AskSource{Name: d.Name, Text: f.text}
	for prog, text := range f.files {
		sum := sha256.Sum256([]byte(text))
		src.Files = append(src.Files, AskFile{Program: prog, Text: text, SHA256: hex.EncodeToString(sum[:])})
	}
	return &PackReading{Name: "acme", Kind: "source", Label: f.label, Build: f.build, Sources: []AskSource{src}, Presets: f.presets}
}

func (y *askYard) setAcmePack(f *acmePack) {
	y.Store.SetPackReader(func(ctx context.Context, name string, depot string, mappings Mappings, yard API) (*PackReading, error) {
		if name != "acme" {
			return nil, errFakeNoPack(name)
		}
		return f.reading(), nil
	})
}

// plantAcmeOld puts acmeold in the yard with its mint's copy and the
// account in its file.
func plantAcmeOld(t *testing.T, y *askYard, account string) string {
	t.Helper()
	return plantAcme(t, y, "acmeold", account)
}

// plantAcme puts a source of acme's account in the yard under name, with its
// mint's copy, and the account in its file where one is given.
func plantAcme(t *testing.T, y *askYard, name, account string) string {
	t.Helper()
	text := ""
	if account != "" {
		text = "ACME_ACCOUNT=" + account + "\n"
	}
	return plantAcmeAs(t, y, name, acmeDecl, acmeMint, text)
}

// plantAcmeAs puts a source under name with the declaration decl (named
// acme there), its mint's copy holding mint, and its file holding text where
// any is given.
func plantAcmeAs(t *testing.T, y *askYard, name, decl, mint, text string) string {
	t.Helper()
	if _, err := y.PutSource(y.ctx, name+".yaml", strings.Replace(decl, "name: acme\n", "name: "+name+"\n", 1), "mckean"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(y.Store.home, "sources", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "acme-mint"), []byte(mint), 0o700); err != nil {
		t.Fatal(err)
	}
	file := source.EnvFile(y.Store.home, name)
	if text != "" {
		writeAccount(t, file, text)
	}
	return file
}

// writeAccount writes an account file, making its directory.
func writeAccount(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setupRunAsk(command string) Ask {
	return Ask{Question: "Set up acme for the yardmaster?", To: "mckean",
		Context: []string{"the yardmaster reads acme to work beads"},
		Run:     &AskRun{Argv: strings.Fields(command)}}
}

// A connector setup run ask is filed in the yard's form, held whole from a
// device that is no operator's, approved through ApproveAsk as weighty, and
// recorded to be carried: the setup it names reads back with the account
// taken from the source named and the preset's grants.
func TestConnectorSetupRunAsk(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	y.setAcmePack(newAcmePack())
	file := plantAcmeOld(t, y, "ops@example.com")
	seq := y.ask(t, setupRunAsk("pack setup acme --account acmeold --preset drafts --crew yardmaster"), "yardmaster")
	run := y.asked(t, seq).Ask.Run
	want := []string{"pack", "setup", "acme", "--crew", "yardmaster", "--preset", "drafts", "--account", "acmeold"}
	if !slices.Equal(run.Argv, want) {
		t.Fatalf("the stored argv = %v, want %v", run.Argv, want)
	}
	if !RunArgvHeld(run.Argv) {
		t.Error("a connector setup's words are not held from a device that is no operator's")
	}
	if got := run.Command(); !strings.HasPrefix(got, "yardr connector setup acme ") {
		t.Errorf("the card's command = %q, want it said as a connector setup", got)
	}
	joined := strings.Join(run.Does, "\n")
	for _, says := range []string{"taken from the source acmeold, whose file " + file, "grants the preset drafts to crew yardmaster: read, draft of the source acme"} {
		if !strings.Contains(joined, says) {
			t.Errorf("the card says\n%s\nwant it to say %q", joined, says)
		}
	}
	// It takes an account, grants an update, and brings the mint's
	// program, even where its bytes match a copy that stands.
	if classes := weightClasses(y.asked(t, seq).Ask.Weight); !slices.Equal(classes, []string{WeightCredential, WeightOutside, WeightCode}) {
		t.Errorf("the card weighs %v, want a credential, outside and code", classes)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != CarryPending {
		t.Errorf("the approval printed %q, want it to wait to be carried out", done.Result)
	}
	rec, err := y.CarryOf(y.ctx, y.bead, seq)
	if err != nil || rec == nil || rec.State != CarryApproved || !slices.Equal(rec.Argv, want) {
		t.Fatalf("the carrying record = %+v, %v", rec, err)
	}
	setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if setup.Account != "acmeold" || setup.File != file || !slices.Equal(setup.Sources, []string{"acme"}) ||
		setup.Preset.Name != "drafts" || len(setup.Preset.Grants) != 1 || !slices.Equal(setup.Preset.Grants[0].Calls, []string{"read", "draft"}) {
		t.Fatalf("the setup = %+v", setup)
	}
	if err := y.HoldConnectorSetup(y.ctx, seq, *run); err != nil {
		t.Fatalf("the hold of an unchanged card = %v", err)
	}
	// A crew member is refused the setup a terminal carries out, in the
	// operator-only words.
	if _, err := y.ConnectorSetupOf(y.ctx, run.Argv, "yardmaster"); err == nil {
		t.Error("a crew member read a setup to carry out as their own")
	} else if _, ok := IsOperatorOnly(err); !ok {
		t.Errorf("a crew member's setup = %v, want the operator-only refusal", err)
	}
}

// Each row exercises the setup ask path so refusals and accepted account
// sources follow the same card validation.
func TestConnectorSetupRefusals(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	acme := newAcmePack()
	y.setAcmePack(acme)
	plantAcmeOld(t, y, "ops@example.com")
	plantAcme(t, y, "acmebare", "")
	const open = "  mint: [{ name: ACME_ACCOUNT, secret: false }]"
	openDecl := strings.Replace(acmeDecl, "  mint: [ACME_ACCOUNT]", open, 1)
	otherInputs := strings.Replace(acmeDecl, "  mint: [ACME_ACCOUNT]", "  mint: [{ name: ACME_USER, secret: false }]", 1)
	const otherMint = "#!/bin/sh\n# mint a token, another release\n"
	const account = "ACME_ACCOUNT=ops@example.com\n"
	for _, c := range []struct {
		name, actor, command, want                                     string
		templated                                                      bool
		carried, accountSource, accountDecl, mint, file, setting, says string
	}{
		{name: "operator asks themselves", actor: "mckean", command: "pack setup acme --crew yardmaster --preset read --account acmeold", want: "yardr connector setup acme --crew yardmaster --preset read --account acmeold needs no approval: run it yourself"},
		{name: "no preset", command: "pack setup acme --crew yardmaster --account acmeold", want: "it names no preset"},
		{name: "an unknown preset", command: "pack setup acme --crew yardmaster --preset everything --account acmeold", want: "connector acme has no preset everything: it has read, drafts, deploy"},
		{name: "no account", command: "pack setup acme --crew yardmaster --preset read", want: "it names no account"},
		{name: "a source with no account", command: "pack setup acme --crew yardmaster --preset read --account acmebare", want: "the source acmebare has no account"},
		{name: "a source the yard lacks", command: "pack setup acme --crew yardmaster --preset read --account nowhere", want: "the yard has no source nowhere"},
		{name: "a sign-in not offered", command: "pack setup acme --crew yardmaster --preset read --sign-in yardr --account acmeold", want: "the card offers no sign-in to choose"},
		{name: "nobody to grant", command: "pack setup acme --preset read --account acmeold", want: "it names nobody the grants are for"},
		{name: "a host template", command: "pack setup acme --crew yardmaster --preset read --account acmeold", want: "set it up step by step", templated: true},
		{name: "open inputs, another mint's bytes", carried: openDecl, accountSource: "acmeopen", accountDecl: openDecl, mint: otherMint, file: account, says: "It is fed to acme's mint, acme-mint."},
		{name: "open inputs, a hand-set mint", carried: openDecl, accountSource: "acmehand", accountDecl: openDecl, mint: acmeMint, file: account, setting: "/usr/local/bin/acme-mint", says: "It is fed to acme's mint, acme-mint."},
		{name: "a secret input, another mint's bytes", carried: acmeDecl, accountSource: "acmesecretother", accountDecl: acmeDecl, mint: otherMint, file: account, want: "its credential, its mint inputs or its mint is another"},
		{name: "a secret input, the same mint", carried: acmeDecl, accountSource: "acmesecret", accountDecl: acmeDecl, mint: acmeMint, file: account, says: "It is fed to acme's mint, acme-mint."},
		{name: "open inputs, a file holding a key", carried: openDecl, accountSource: "acmekey", accountDecl: openDecl, mint: otherMint, file: account + "ACME_TOKEN=k\n", want: "holds a key (ACME_TOKEN), which another connector's sources are never pointed at"},
		{name: "other mint inputs", carried: openDecl, accountSource: "acmeinputs", accountDecl: otherInputs, mint: otherMint, file: "ACME_USER=ops@example.com\n", want: "its credential, its mint inputs or its mint is another"},
	} {
		acme.text = acmeDecl
		if c.templated {
			acme.text = strings.Replace(acmeDecl, "credential:", "base_template: https://{host}/v1\ncredential:", 1)
		}
		if c.carried != "" {
			acme.text = c.carried
		}
		command := c.command
		var file string
		if c.accountSource != "" {
			file = plantAcmeAs(t, y, c.accountSource, c.accountDecl, c.mint, c.file)
			if c.setting != "" {
				if _, err := y.SetSource(y.ctx, c.accountSource, SourceMintCommand, c.setting, "mckean"); err != nil {
					t.Fatal(err)
				}
			}
			command = "pack setup acme --crew yardmaster --preset read --account " + c.accountSource
		}
		seq, err := y.AddAsk(y.ctx, y.bead, setupRunAsk(command), or(c.actor, "yardmaster"))
		if c.want != "" {
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: filing = %v, want it to say %q", c.name, err, c.want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: filing = %v, want it to pass", c.name, err)
			continue
		}
		if c.says != "" {
			does := strings.Join(y.asked(t, seq).Ask.Run.Does, "\n")
			want := "taken from the source " + c.accountSource + ", whose file " + file + " holds it: the source acme pointed at that file. " + c.says
			if !strings.Contains(does, want) {
				t.Errorf("%s: the card says\n%s\nwant it to say %q", c.name, does, want)
			}
		}
	}
}

// --account new is refused where the yard holds any part of an account for
// a source the connector carries: the source's file holding a name of it,
// or the source with env_file set. Grants never go live on a credential
// no card showed.
func TestConnectorSetupNewRefusedOverAnAccount(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	y.setAcmePack(newAcmePack())
	const command = "pack setup acme --crew yardmaster --preset read --account new"
	seq := y.ask(t, setupRunAsk(command), "yardmaster")
	if does := strings.Join(y.asked(t, seq).Ask.Run.Does, "\n"); !strings.Contains(does, "none is set. A secret card for the source acme gives it after") {
		t.Errorf("a new account's card says\n%s", does)
	}
	if _, err := y.PutSource(y.ctx, "acme.yaml", acmeDecl, "mckean"); err != nil {
		t.Fatal(err)
	}
	file := source.EnvFile(y.Store.home, "acme")
	writeAccount(t, file, "ACME_ACCOUNT=ops@example.com\n")
	want := "source acme already has an account in " + file + ": set it up with --account keep, or remove it with yardr source rm acme first"
	if _, err := y.AddAsk(y.ctx, y.bead, setupRunAsk(command), "yardmaster"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("new over a file holding the account = %v, want %q", err, want)
	}
	// The card filed before the account stood is approved no more.
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "already has an account") {
		t.Errorf("approving new after an account stood = %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "acme.env")
	if _, err := y.SetSource(y.ctx, "acme", SourceEnvFile, other, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, setupRunAsk(command), "yardmaster"); err == nil || !strings.Contains(err.Error(), "source acme already has an account in "+other) {
		t.Errorf("new over a source with env_file set = %v", err)
	}
}

// A source whose env_file resolves to a user's or a crew member's own file
// is never taken for a connector's account, though the file holds every
// name: a person's credential would go to the grantees.
func TestConnectorSetupRefusesAPersonsOwnFile(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	y.setAcmePack(newAcmePack())
	plantAcmeOld(t, y, "ops@example.com")
	for _, own := range []string{filepath.Join(y.Store.home, "users", "mckean.env"), filepath.Join(y.Store.home, CrewDir, "yardmaster.env")} {
		writeAccount(t, own, "ACME_ACCOUNT=ops@example.com\n")
		if _, err := y.SetSource(y.ctx, "acmeold", SourceEnvFile, own, "mckean"); err != nil {
			t.Fatal(err)
		}
		_, err := y.AddAsk(y.ctx, y.bead, setupRunAsk("pack setup acme --crew yardmaster --preset read --account acmeold"), "yardmaster")
		want := "the source acmeold reads a user's or crew member's own file"
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "a person's credential is never taken for a connector") {
			t.Errorf("an account in %s: filing = %v, want it to say %q", own, err, want)
		}
	}
}

// The account file named is held from the ask to the approval: another
// account in it refuses the approval as stale, and the hold at carry time
// says the same.
func TestConnectorSetupAccountFileHeld(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	y.setAcmePack(newAcmePack())
	file := plantAcmeOld(t, y, "ops@example.com")
	seq := y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read --account acmeold"), "yardmaster")
	if err := os.WriteFile(file, []byte("ACME_ACCOUNT=someone@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const want = "the account file of the source acmeold held the account as carded: it holds another since"
	if err := y.HoldConnectorSetup(y.ctx, seq, *y.asked(t, seq).Ask.Run); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("the hold = %v, want %q", err, want)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("the approval = %v, want %q", err, want)
	}
	if rec, err := y.CarryOf(y.ctx, y.bead, seq); err != nil || rec != nil {
		t.Errorf("a refused approval left a carrying record %+v, %v", rec, err)
	}
}

// A kept account is tried with the connector's check call as the setup is
// about to be carried, after the ask and its approval have been authorized.
func TestConnectorSetupGateTriesTheAccount(t *testing.T) {
	t.Parallel()
	status := http.StatusUnauthorized
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	y, _ := runYard(t)
	acme := newAcmePack()
	acme.text = "name: acme\nbase: " + srv.URL + "\ncredential: { env: ACME_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncheck: search\ncalls:\n  search: { kind: read, request: { method: GET, path: /messages } }\n"
	acme.files = nil
	acme.presets = acme.presets[:1]
	y.setAcmePack(acme)
	if _, err := y.PutSource(y.ctx, "acme.yaml", acme.text, "mckean"); err != nil {
		t.Fatal(err)
	}
	writeAccount(t, source.EnvFile(y.Store.home, "acme"), "ACME_TOKEN=k\n")
	const command = "pack setup acme --crew yardmaster --preset read --account keep"
	seq := y.ask(t, setupRunAsk(command), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err != nil {
		t.Fatalf("approving the setup before the carry check = %v", err)
	}
	run := y.asked(t, seq).Ask.Run
	if _, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err == nil || !strings.Contains(err.Error(), "the check call search") {
		t.Fatalf("carrying with a refused key = %v, want the check's refusal", err)
	}
	status = http.StatusOK
	setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean")
	if err != nil || setup.Account != AccountKeep {
		t.Fatalf("carrying with an accepted key = %+v, %v", setup, err)
	}
	if does := strings.Join(run.Does, "\n"); !strings.Contains(does, "the account ACME_TOKEN: kept as") {
		t.Errorf("a kept account's card says\n%s", does)
	}
	// A preset of reads, with no command to bring, gives the credential
	// only.
	if classes := weightClasses(y.asked(t, seq).Ask.Weight); !slices.Equal(classes, []string{WeightCredential}) {
		t.Errorf("a setup of reads weighs %v, want the credential only", classes)
	}
	// A key of its own is never taken from another source.
	if _, err := y.AddAsk(y.ctx, y.bead, setupRunAsk("pack setup acme --crew yardmaster --preset read --account other"), "yardmaster"); err == nil || !strings.Contains(err.Error(), "never shared with another source") {
		t.Errorf("taking a key of its own from another source = %v", err)
	}
}

// A setup that keeps the account its source holds takes no sign-in unless one
// is named, on a yard connected to an edge where the connector offers a
// choice: the setup reads none and its card says the sign-in stays as it is, so
// each source keeps the mint it has. A sign-in named beside keep is taken as it
// is without keep, and a setup that takes its account from another source still
// takes the first choice. Where no edge is connected nothing is offered, and
// the card of a kept account says nothing of a sign-in.
func TestConnectorSetupKeepTakesNoSignIn(t *testing.T) {
	t.Parallel()
	y, key := runYard(t)
	acme := newAcmePack()
	// The edge mints for a source whose one account input is no secret and
	// whose declaration names the scopes it must see granted.
	acme.text = strings.Replace(acmeDecl, "  mint: [ACME_ACCOUNT]\n",
		"  mint: [{ name: ACME_ACCOUNT, secret: false }]\n  mint_scopes: [https://acme.example.com/auth/mail]\n", 1)
	y.setAcmePack(acme)
	const account = "ACME_ACCOUNT=ops@example.com\n"
	plantAcmeAs(t, y, "acme", acme.text, acmeMint, account)
	plantAcmeAs(t, y, "acmeold", acme.text, acmeMint, account)
	edge := Edge{URL: "https://edge.example.net", Key: key, Handle: "jo", Name: "shed"}
	if err := y.SetSetting(y.ctx, EdgeSetting, edge.String(), "mckean"); err != nil {
		t.Fatal(err)
	}
	const (
		stays = "the sign-in stays as it is (the account is kept); --sign-in yardr or gws changes it."
		yardr = "the sign-in is yardr, of yardr or gws."
		gws   = "the sign-in is gws, of yardr or gws."
	)
	for _, c := range []struct{ name, flags, signIn, line string }{
		{"keep, none named", "--account keep", "", stays},
		{"keep, yardr named", "--account keep --sign-in yardr", source.SignInYardr, yardr},
		{"keep, gws named", "--account keep --sign-in gws", source.SignInGWS, gws},
		{"another source's account, none named", "--account acmeold", source.SignInYardr, yardr},
	} {
		run := y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read "+c.flags), "yardmaster")).Ask.Run
		if does := strings.Join(run.Does, "\n"); !strings.Contains(does, c.line) {
			t.Errorf("%s: the card says\n%s\nwant it to say %q", c.name, does, c.line)
		}
		if setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err != nil || setup.SignIn != c.signIn {
			t.Errorf("%s: the setup = %+v, %v, want the sign-in %q", c.name, setup, err, c.signIn)
		}
	}
	if err := y.SetSetting(y.ctx, EdgeSetting, "", "mckean"); err != nil {
		t.Fatal(err)
	}
	run := y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset drafts --account keep"), "yardmaster")).Ask.Run
	if does := strings.Join(run.Does, "\n"); strings.Contains(does, "the sign-in") {
		t.Errorf("with no edge connected, the card says\n%s\nwant no word of a sign-in", does)
	}
	if setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err != nil || setup.SignIn != "" {
		t.Errorf("with no edge connected, the setup = %+v, %v, want no sign-in", setup, err)
	}

	// On a hosted yard the same connector offers gws first and yardr second
	// when connected to an edge, and gws alone with no edge address; a kept
	// account with no --sign-in still takes none.
	if err := y.SetSetting(y.ctx, HostedSetting, "true", "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetSetting(y.ctx, EdgeSetting, edge.String(), "mckean"); err != nil {
		t.Fatal(err)
	}
	const (
		hostedFollows  = " You sign in to Google in your own browser with a client of your own, and paste back the address your browser could not open into a secret card the yardmaster asks for."
		hostedStays    = "the sign-in stays as it is (the account is kept); --sign-in gws or yardr changes it."
		hostedGWS      = "the sign-in is gws, of gws or yardr." + hostedFollows
		hostedYardr    = "the sign-in is yardr, of gws or yardr."
		hostedGWSAlone = "the sign-in is gws." + hostedFollows
		hostedStaysGWS = "the sign-in stays as it is (the account is kept); --sign-in gws changes it."
	)
	for _, c := range []struct{ name, flags, signIn, line string }{
		{"hosted another source's account, none named", "--account acmeold", source.SignInGWS, hostedGWS},
		{"hosted explicit yardr", "--account acmeold --sign-in yardr", source.SignInYardr, hostedYardr},
		{"hosted keep, none named", "--account keep", "", hostedStays},
		{"hosted keep, gws named", "--account keep --sign-in gws", source.SignInGWS, hostedGWS},
		{"hosted keep, yardr named", "--account keep --sign-in yardr", source.SignInYardr, hostedYardr},
	} {
		run := y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read "+c.flags), "yardmaster")).Ask.Run
		if does := strings.Join(run.Does, "\n"); !strings.Contains(does, c.line) {
			t.Errorf("%s: the card says\n%s\nwant it to say %q", c.name, does, c.line)
		}
		if setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err != nil || setup.SignIn != c.signIn {
			t.Errorf("%s: the setup = %+v, %v, want the sign-in %q", c.name, setup, err, c.signIn)
		}
	}
	// A hosted yard with no edge address still offers gws alone and refuses yardr.
	if err := y.SetSetting(y.ctx, EdgeSetting, "", "mckean"); err != nil {
		t.Fatal(err)
	}
	run = y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read --account acmeold"), "yardmaster")).Ask.Run
	if does := strings.Join(run.Does, "\n"); !strings.Contains(does, hostedGWSAlone) {
		t.Errorf("hosted without edge, the card says\n%s\nwant %q", does, hostedGWSAlone)
	}
	if setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err != nil || setup.SignIn != source.SignInGWS {
		t.Errorf("hosted without edge, the setup = %+v, %v, want gws", setup, err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, setupRunAsk("pack setup acme --crew yardmaster --preset read --sign-in yardr --account acmeold"), "yardmaster"); err == nil || !strings.Contains(err.Error(), "the card offers the sign-in gws: --sign-in takes one of them") {
		t.Errorf("hosted without edge, --sign-in yardr = %v, want single-choice refusal", err)
	}
	// A gws-only connector (no mint_scopes, needs gws, like Gmail) on a hosted
	// yard with an edge offers gws alone, takes it with no --sign-in, keeps the
	// mint with --account keep, and refuses --sign-in yardr.
	if err := y.SetSetting(y.ctx, EdgeSetting, edge.String(), "mckean"); err != nil {
		t.Fatal(err)
	}
	acme.text = strings.Replace(acmeDecl, "  mint: [ACME_ACCOUNT]\n", "  mint: [{ name: ACME_ACCOUNT, secret: false }]\n", 1) + "needs:\n  - { program: gws }\n"
	plantAcmeAs(t, y, "acme", acme.text, acmeMint, account)
	plantAcmeAs(t, y, "acmeold", acme.text, acmeMint, account)
	run = y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read --account acmeold"), "yardmaster")).Ask.Run
	if does := strings.Join(run.Does, "\n"); !strings.Contains(does, hostedGWSAlone) {
		t.Errorf("hosted gws-only, the card says\n%s\nwant %q", does, hostedGWSAlone)
	}
	if setup, err := y.ConnectorSetupOf(y.ctx, run.Argv, "mckean"); err != nil || setup.SignIn != source.SignInGWS {
		t.Errorf("hosted gws-only, the setup = %+v, %v, want gws", setup, err)
	}
	keepRun := y.asked(t, y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset read --account keep"), "yardmaster")).Ask.Run
	if does := strings.Join(keepRun.Does, "\n"); !strings.Contains(does, hostedStaysGWS) {
		t.Errorf("hosted gws-only keep, the card says\n%s\nwant %q", does, hostedStaysGWS)
	}
	if setup, err := y.ConnectorSetupOf(y.ctx, keepRun.Argv, "mckean"); err != nil || setup.SignIn != "" {
		t.Errorf("hosted gws-only keep, the setup = %+v, %v, want no sign-in", setup, err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, setupRunAsk("pack setup acme --crew yardmaster --preset read --sign-in yardr --account acmeold"), "yardmaster"); err == nil || !strings.Contains(err.Error(), "the card offers the sign-in gws: --sign-in takes one of them") {
		t.Errorf("hosted gws-only, --sign-in yardr = %v, want single-choice refusal", err)
	}
}

// A setup whose preset grants an update that sends a file weighs code, as
// it weighs outside for an update.
func TestConnectorSetupGrantingUploadWeighsCode(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	y.setAcmePack(newAcmePack())
	plantAcmeOld(t, y, "ops@example.com")
	seq := y.ask(t, setupRunAsk("pack setup acme --crew yardmaster --preset deploy --account acmeold"), "yardmaster")
	if classes := weightClasses(y.asked(t, seq).Ask.Weight); !slices.Contains(classes, WeightCode) || !slices.Contains(classes, WeightOutside) {
		t.Fatalf("the setup weighs %v, want code and outside", classes)
	}
}

// A note that holds a setup ask from before the run card still reads: the
// setup key is left unread, so it is a plain ask with its answer.
func TestOldSetupAskStillReads(t *testing.T) {
	t.Parallel()
	notes := []Note{
		{Seq: 1, Kind: NoteAsk, Bead: "yardr-1", Author: "yardmaster", Text: `{"question":"Set up acme?","to":"mckean","context":["acme"],` +
			`"options":[{"label":"read","consequence":"reads"},{"label":"You decide","consequence":"the recommended preset"}],` +
			`"setup":{"pack":"acme","to":[{"crew":"yardmaster"}],"account":["ACME_ACCOUNT"],"presets":[{"name":"read","grants":[{"source":"acme","calls":["read"]}]}]}}`},
		{Seq: 2, Kind: NoteAnswer, Bead: "yardr-1", Author: "mckean", Text: `{"ask":1,"option":1,"account":"acmeold","ran":{"argv":["setup","acme"],"result":"done"}}`},
	}
	resolved := ResolveAsks(notes, now())
	if len(resolved) != 1 || resolved[0].AskErr != nil || resolved[0].State != AskAnswered {
		t.Fatalf("the old setup ask resolves to %+v", resolved)
	}
}
