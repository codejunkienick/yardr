package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/yardkey"
)

// runYardCLI is a yard whose operator is the user jo, with the crew member
// yardmaster, the group builders, the source crm, a bead, and the peer airy
// under the key given: two of them with one key hold the same link, for
// what is compared between them.
func runYardCLI(t *testing.T, name, key string) (*cliYard, *store.Bead) {
	t.Helper()
	y := newCLIYard(t, name)
	ctx := context.Background()
	if _, err := y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AddPeer(ctx, store.Peer{Name: "airy", Key: key, Calls: "yardr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.PutGroup(ctx, store.Group{Name: "builders", Runner: "exec", Config: map[string]any{"cmd": "true"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutSource(ctx, "crm.yaml", runCRM, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutSource(ctx, "linear.yaml", runLinear, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutSource(ctx, "pushover.yaml", runPush, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.GetUser(ctx, "jo"); err != nil {
		if _, err := y.st.AddUser(ctx, "jo", "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := y.st.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := y.st.CreateBead(ctx, store.NewBead{Title: "the work"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	return y, b
}

const runCRM = `name: crm
base: https://crm.example.com/v1
credential: { env: CRM_TOKEN, header: "Authorization: Bearer {credential}" }
idempotency: Idempotency-Key
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Crm-Signature, encoding: hex }
    delivery: { header: Crm-Delivery }
  bodies: repeat
  normalize: [normalize]
  keys: [queue]
calls:
  find: { kind: read, request: { method: GET, path: /contacts } }
  note: { kind: update, request: { method: POST, path: /notes, body: { text: hello } } }
`

const runLinear = `name: linear
base: https://api.linear.app
credential: { env: LINEAR_API_KEY }
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Linear-Signature, encoding: hex }
    delivery: { header: Linear-Delivery }
    timestamp: { body: webhookTimestamp, unit: ms, window: 1m }
  bodies: unique
  normalize: [linear/normalize]
  keys: [team, project, label]
calls:
  viewer: { kind: read, request: { method: GET, path: /viewer } }
`

// runTalk hears by identity, for the user identity and peer identity rows:
// fields.sender holds a member id, matched against a user's identity in
// talk.
const runTalk = `name: talk
base: https://talk.example.com
credential: { env: TALK_TOKEN }
calls:
  message:
    kind: update
    params: { text: { type: string } }
    request: { method: POST, path: /send, body: { text: "{text}" } }
hook:
  verify: { scheme: secret, signature: { header: Talk-Secret } }
  bodies: unique
  normalize: [normalize]
  keys: [sender, channel]
hear:
  field: sender
  by: identity
`

// addedStanding is the source the source add row's replacement ask
// replaces: two regions to call.
const addedStanding = `name: added
base: https://added.example.com/v1
bases:
  eu: https://eu.added.example.com/v1
credential: { env: ADDED_TOKEN, header: "Authorization: Bearer {credential}" }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`

// seedAdded declares the source added on the yard, with the settings a
// replacement keeps.
func seedAdded(t *testing.T, y *cliYard) {
	t.Helper()
	ctx := context.Background()
	if _, err := y.st.PutSource(ctx, "added.yaml", addedStanding, "jo"); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{store.SourceEnvFile: "/keys/added.env", store.SourceMintCommand: "added-mint",
		store.SourceCallsPerHour: "7", store.SourceUpdatesPerHour: "3", store.SourceBase: "eu"} {
		if _, err := y.st.SetSource(ctx, "added", key, value, "jo"); err != nil {
			t.Fatal(err)
		}
	}
}

// seedIntake gives the yard what an intake for the peer airy names: the
// depot web, the flow incoming of the store, and a route that sends the
// beads from airy to the group builders in its first stage.
func seedIntake(t *testing.T, y *cliYard) {
	t.Helper()
	ctx := context.Background()
	if err := y.st.PutDepot(ctx, store.Depot{Name: "web", Base: "origin/main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	f, err := store.ParseFlow("arrived -> build | returned on refused\nbuild -> returned on done | returned on failed | gave-up\nreturned terminal\ngave-up terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "incoming"
	if _, err := y.st.PutFlow(ctx, *f, "jo"); err != nil {
		t.Fatal(err)
	}
	label := "from-airy"
	if _, err := y.st.AddRoute(ctx, store.Route{Stage: "arrived", Label: &label, Group: "builders"}, "jo"); err != nil {
		t.Fatal(err)
	}
}

// seedHook puts the hook linear in the yard, as a hook add card makes it:
// for the declared source linear, with a secret file of its own, for the
// hook rm row.
func seedHook(t *testing.T, y *cliYard) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "linear.secret")
	if err := os.WriteFile(file, []byte("signing-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutHook(context.Background(), store.Hook{Name: "linear", Source: "linear", SecretFile: file}, "jo"); err != nil {
		t.Fatal(err)
	}
}

// runPush is a source that tells a user, for the user key row: the
// address a delivery claims is given typed, as the approval writes it.
const runPush = `name: pushover
base: https://api.pushover.net/1
credential: { env: PUSHOVER_TOKEN }
calls:
  message:
    kind: update
    params: { user: { type: string }, text: { type: string } }
    request: { method: POST, path: /messages.json, body: { token: "{credential}", user: "{user}", message: "{text}" } }
notify: { call: message, address: { param: user, env: PUSHOVER_USER }, text: text }
`

// as runs the bead command args as the actor who. An answer comes from a
// terminal where a weighty card is typed back its number (atTerminal): the
// ask's number is what the command reads.
func (y *cliYard) as(t *testing.T, who string, args ...string) (string, error) {
	t.Helper()
	y.a.actor = who
	defer func() { y.a.actor = "jo" }()
	c := y.a.beadCmd()
	if len(args) > 2 && args[0] == "answer" {
		atTerminal(y.a)
		defer func() { y.a.inTerm = nil }()
		c.SetIn(strings.NewReader(typed(args[2])))
	}
	return run(t, c, args...)
}

// airyKey is a key for the peer airy of a test.
func airyKey(t *testing.T) string {
	t.Helper()
	other := newCLIYard(t, "airy")
	other.a.env = testEnv(t, other.home)
	key, _, _ := strings.Cut(strings.TrimSpace(other.must(t, "key")), "\n")
	return key
}

// yardr bead ask --run stores the command in the yard's form and prints
// what an approval would run; prime's view of the bead shows the card; and
// yardr bead answer --approve runs it and prints the command, the yard's
// sentence, who approved and what the command printed.
func TestBeadAskRunAndApprove(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	ask := func(who, command string, more ...string) (string, error) {
		return y.as(t, who, append([]string{"ask", b.ID, "Take more mail from airy?",
			"--context", "airy's yard was refused 4 mails in the last hour: the link takes 30.",
			"--run", command}, more...)...)
	}
	out, err := ask("yardmaster", "yardr peer allow --mail-limit=300 airy")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr peer allow airy --mail-limit 300\n"; out != want {
		t.Fatalf("bead ask --run printed %q, want %q", out, want)
	}
	for _, c := range []struct {
		command string
		more    []string
		want    string
	}{
		{"source add crm.yaml", nil, "no such file"},
		{"peer allow airy --mail-limit 300; true", nil, "is none of their characters"},
		{"peer allow north --mail-limit 300", nil, "peer north: not found"},
		{"peer allow airy --mail-limit 30", nil, "needs no approval: run it yourself"},
		{"peer allow airy --mail-limit 300", []string{"--option", "Yes: it runs"}, "a run ask takes no --option"},
		{"peer allow airy --mail-limit 300", []string{"--to", "jo@airy"}, "no approval crosses a link"},
		{"peer allow airy --mail-limit 300", []string{"--secret", "crm"}, "--run proposes a command and --secret asks for a value: one of the two"},
	} {
		if _, err := ask("yardmaster", c.command, c.more...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--run %q %v = %v, want %q", c.command, c.more, err, c.want)
		}
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  yardmaster says: airy's yard was refused 4 mails in the last hour: the link takes 30.",
		"  when you approve, the yard runs this as jo, and nothing else:",
		"      yardr peer allow airy --mail-limit 300",
		"  what the command does: Set which messages a peer link carries and its mail limit",
		"  the yard says: the link with airy (it calls itself yardr, key " + key[:8] + "…) takes 300 mails and asks an hour from it. It takes 30 now.",
		"  anyone can take it back: yardr peer allow airy --mail-limit 30",
		"  approve with: yardr bead answer " + b.ID + " 1 --approve",
	} {
		if !strings.Contains(shown, want+"\n") {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	// A weighty approval without a terminal is declined before the store is
	// asked: the number on stdin cannot stand in for the gate. At a terminal
	// it takes the number typed back, and any other line leaves the ask open.
	in := strings.NewReader("1\n")
	_, errOut, err := gated(t, y, false, in, b.ID, "1", "--approve")
	wantGate := "ask 1 is weighty (trust), and a command with no terminal to type its number at cannot approve it. " +
		"Approve it in footplate, or in a terminal on the yard's machine: " + yardrAt(y.home) + " bead answer " + b.ID + " 1 --approve"
	if err == nil || err.Error() != wantGate || in.Len() != 2 || errOut != "" {
		t.Fatalf("weighty approval without a terminal = %v, input left %d, stderr %q", err, in.Len(), errOut)
	}
	for what, typed := range map[string]string{
		"another number":   "2\n",
		"words":            "yes\n",
		"nothing":          "\n",
		"the input ending": "",
		"a long line with the right number as its prefix": "1" + strings.Repeat(" ", 64) + "x\n",
	} {
		_, errOut, err = gated(t, y, true, strings.NewReader(typed), b.ID, "1", "--approve")
		if err == nil || err.Error() != "ask 1 is weighty (trust): its number was not typed back, so nothing was done" {
			t.Fatalf("%s: = %v", what, err)
		}
		for _, line := range []string{
			"  WEIGHTY · trust: widens who the yard listens to: the link with airy takes 300 mails and asks an hour from it, 30 now\n",
			"ask 1 is weighty (trust): type 1 to approve it, anything else stops: ",
		} {
			if !strings.Contains(errOut, line) {
				t.Fatalf("%s: the gate printed %q, want %q", what, errOut, line)
			}
		}
		if p, err := y.st.GetPeer(context.Background(), "airy"); err != nil || p.MailsAnHour() == 300 {
			t.Fatalf("%s: the link took the change: %+v, %v", what, p, err)
		}
		if got := askState(context.Background(), y.st, b.ID, 1); got != "open" {
			t.Fatalf("%s: the ask is %q, want it open", what, got)
		}
	}

	if _, err := y.as(t, "yardmaster", "answer", b.ID, "1", "--approve"); err == nil || !strings.Contains(err.Error(), "approving a command is the operator's (jo)") {
		t.Fatalf("the asker's own approval = %v", err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve", "--later"); err == nil || !strings.Contains(err.Error(), "--approve runs the command the ask holds, with --value alone beside it") {
		t.Fatalf("--approve --later = %v", err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--words", "yes"); err == nil || !strings.Contains(err.Error(), "takes an approval, not words: yardr bead answer "+b.ID+" 1 --approve") {
		t.Fatalf("words on a run ask = %v", err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve", "--value", "project"); err == nil || !strings.Contains(err.Error(), `--value "project": want <name>=<value>`) {
		t.Fatalf("--value without a value = %v", err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve", "--value", "project=48291"); err == nil || !strings.Contains(err.Error(), "takes no values: its card asks for none") {
		t.Fatalf("--value on a card that asks for none = %v", err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--value", "project=48291"); err == nil || !strings.Contains(err.Error(), "--value gives the values an approval carries, with --approve") {
		t.Fatalf("--value without --approve = %v", err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	want := "ask 1, asked by yardmaster: yardr peer allow airy --mail-limit 300\n" +
		"the link with airy (it calls itself yardr, key " + key[:8] + "…) takes 300 mails and asks an hour from it. It takes 30 now.\n" +
		"jo approved it, and the yard ran it:\n" +
		"peer airy: takes 300 mails and asks an hour, and 19200 files\n"
	if out != want {
		t.Fatalf("bead answer --approve printed:\n%s\nwant:\n%s", out, want)
	}
	if p, err := y.st.GetPeer(context.Background(), "airy"); err != nil || p.MailsAnHour() != 300 {
		t.Fatalf("the link after the approval = %+v, %v", p, err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err == nil || !strings.Contains(err.Error(), "was approved already") {
		t.Fatalf("a second approval = %v", err)
	}

	// Routine approvals keep working without a terminal or a gate.
	asked, err := y.as(t, "yardmaster", "ask", b.ID, "More sessions?",
		"--context", "the queue is long.", "--run", "settings set max_sessions 20")
	if err != nil {
		t.Fatal(err)
	}
	var routine uint64
	if _, err := fmt.Sscanf(asked, "ask %d on", &routine); err != nil {
		t.Fatalf("bead ask printed %q: %v", asked, err)
	}
	in = strings.NewReader("anything\n")
	out, errOut, err = gated(t, y, false, in, b.ID, fmt.Sprint(routine), "--approve")
	if err != nil || !strings.Contains(out, "jo approved it, and the yard ran it:") {
		t.Fatalf("a routine approval with no terminal = %q, %v", out, err)
	}
	if in.Len() != len("anything\n") || errOut != "" {
		t.Fatalf("a routine approval read its input (%d bytes left) or printed %q", in.Len(), errOut)
	}

	// A GitHub App's bot logs in as <slug>[bot]: the command takes the
	// brackets as typed, the card shows the command as a terminal takes it
	// (in bead ask and in prime), and the approval carries them.
	asked, err = y.as(t, "yardmaster", "ask", b.ID, "Is jo the bot?",
		"--context", "its own comments come back to its inbox.", "--run", "user identity jo --source crm --key yardr[bot]")
	if err != nil {
		t.Fatal(err)
	}
	var bot uint64
	if _, err := fmt.Sscanf(asked, "ask %d on", &bot); err != nil {
		t.Fatalf("bead ask printed %q: %v", asked, err)
	}
	if want := "to approve, yardr user identity jo --source crm --key 'yardr[bot]'\n"; !strings.HasSuffix(asked, want) {
		t.Fatalf("bead ask printed %q, want it to end %q", asked, want)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if want := "      yardr user identity jo --source crm --key 'yardr[bot]'\n"; err != nil || !strings.Contains(shown, want) {
		t.Fatalf("prime shows %q, %v, want it to hold %q", shown, err, want)
	}
	out, _, err = gated(t, y, true, strings.NewReader(fmt.Sprint(bot)+"\n"), b.ID, fmt.Sprint(bot), "--approve")
	if err != nil || !strings.Contains(out, "user jo is yardr[bot] in crm") {
		t.Fatalf("approving the bot's login = %q, %v", out, err)
	}
	if u, err := y.st.GetUser(context.Background(), "jo"); err != nil || u.Identities["crm"] != (store.Identity{Key: "yardr[bot]"}) {
		t.Fatalf("the user = %+v, %v", u, err)
	}

	// The terminal's door sentence precedes the one-time pairing answer,
	// which prints its address and code in the approving sitting.
	asked, err = ask("yardmaster", "user device pair jo tablet --url https://mac.example.net")
	if err != nil {
		t.Fatal(err)
	}
	var pairing uint64
	if _, err := fmt.Sscanf(asked, "ask %d on", &pairing); err != nil {
		t.Fatalf("bead ask printed %q: %v", asked, err)
	}
	out, errOut, err = gated(t, y, true, strings.NewReader(fmt.Sprint(pairing)+"\n"), b.ID, fmt.Sprint(pairing), "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"a pairing approval at this terminal shows its code here alone: no edge carries it, and it is kept nowhere.",
		"Pairing is open for the device tablet of jo, until ",
		"address  https://mac.example.net",
		"code     ",
		"Show the code to the device and to nobody else",
	} {
		if !strings.Contains(out+errOut, want) {
			t.Errorf("the terminal pairing approval lacks %q:\nstdout: %s\nstderr: %s", want, out, errOut)
		}
	}
	beadAnswerApprovesFollowOns(t)
}

// A crew member proposes where a peer's beads go, and who a peer's crew member
// is, as run asks: the card prime shows names the depot, the flow, who works
// the first stage, and what the link has now; the operator's approval makes
// the change and prints what the command prints; and a card about a link is
// refused when it arrives through that peer's own reach.
func TestBeadAskRunPeerIntakeAndIdentity(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	seedIntake(t, y)
	ctx := context.Background()
	if _, err := y.st.PutSource(ctx, "talk.yaml", runTalk, "jo"); err != nil {
		t.Fatal(err)
	}
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Take airy's beads into web?",
		"--context", "airy works the footplate stage for us", "--run", "peer intake airy --depot web --flow incoming --limit 3")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr peer intake airy --depot web --flow incoming --limit 3\n"; out != want {
		t.Fatalf("bead ask --run peer intake printed %q, want %q", out, want)
	}
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Hear airy's mayor in Talk?",
		"--context", "its mayor comments there under an id of its own", "--run", "peer identity airy mayor --source talk --id U1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 2 on " + b.ID + " for jo: to approve, yardr peer identity airy mayor --source talk --id U1\n"; out != want {
		t.Fatalf("bead ask --run peer identity printed %q, want %q", out, want)
	}
	for _, c := range []struct{ command, want string }{
		{"peer intake airy --depot web --none", "needs no approval: run it yourself"},
		{"peer identity airy mayor --source talk --rm", "peer identity with --rm is the operator's to type in a terminal"},
		{"peer add north abc", `"abc" is no invite: want the line yardr peer invite prints (yardr-peer-2,<name>,<key>,<encryption key>[,<url>])`},
	} {
		if _, err := y.as(t, "yardmaster", "ask", b.ID, "May I?", "--context", "why", "--run", c.command); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--run %q = %v, want %q", c.command, err, c.want)
		}
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"      yardr peer intake airy --depot web --flow incoming --limit 3",
		"  what the command does: Say where the beads a peer sends go: the depot and the flow",
		"  the yard says: the link with airy (it calls itself yardr, key " + key[:8] + "…) takes its beads for the depot web as beads of this yard there, pinned to the flow incoming and labelled from-airy: at most 3 of them are open at once.",
		"  the yard says: Its beads arrive in the stage arrived, which the script of the group builders works: it runs on each unseen.",
		"  the yard says: It has no intake for the depot web now.",
		"  anyone can take it back: yardr peer intake airy --depot web --none",
		"      yardr peer identity airy mayor --source talk --id U1",
		"  the yard says: mayor@airy has no id in talk now.",
		"  only the operator can take it back: yardr peer identity airy mayor --source talk --rm",
	} {
		if !strings.Contains(shown, want+"\n") {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"jo approved it, and the yard ran it:\n",
		"peer airy: depot web, flow incoming (default): its beads arrive in the stage arrived, which the script of the group builders works: it runs on each unseen; at most 3 open, 0 now. The link does not take its beads yet: yardr peer allow airy --receive bead\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the intake approval printed %q, which lacks %q", out, want)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, "2", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "mayor@airy is U1 in talk\n") {
		t.Errorf("the identity approval printed %q", out)
	}
	if p, err := y.st.GetPeer(ctx, "airy"); err != nil || len(p.Intakes) != 1 || len(p.Identities) != 1 {
		t.Fatalf("the link after the approvals = %+v, %v", p, err)
	}
}

// A crew member proposes removing a link as a run ask: prime shows the
// card with what goes with it, a crew member running peer rm directly is
// still refused, a link that changed since makes it stale, and the
// operator's approval from this yard unlinks.
func TestBeadAskRunPeerRm(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	seedIntake(t, y)
	ctx := context.Background()
	if _, err := y.st.PutSource(ctx, "talk.yaml", runTalk, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.SetPeerIntake(ctx, "airy", &store.PeerIntake{Depot: "web", Flow: "incoming"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.SetPeerIdentity(ctx, "airy", store.PeerIdentity{Source: "talk", ID: "U1", Crew: "mayor"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AllowPeer(ctx, "airy", store.PeerAllow{Send: []string{store.PeerMail}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.MailPeer(ctx, "scout", "airy", "hello", "jo"); err != nil {
		t.Fatal(err)
	}

	out, err := y.as(t, "yardmaster", "ask", b.ID, "Unlink airy?",
		"--context", "its yard was decommissioned", "--run", "peer rm airy")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr peer rm airy\n"; out != want {
		t.Fatalf("bead ask --run peer rm printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"      yardr peer rm airy",
		"  what the command does: Remove a peer: nothing more is taken from it or sent to it",
		"  the yard says: removes the link with airy (it calls itself yardr, key " + key[:8] + "…): its 1 intake, its 1 identity and 1 message queued for it go.",
		"  only the operator can take it back: yardr peer add airy <invite>",
	} {
		if !strings.Contains(shown, want+"\n") {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}

	// A crew member running peer rm directly is still refused.
	y.a.actor = "yardmaster"
	defer func() { y.a.actor = "jo" }()
	if _, err := run(t, y.a.peerCmd(), "rm", "airy"); err == nil ||
		!strings.Contains(err.Error(), "only the operator (jo) may remove a peer; this is yardmaster") {
		t.Fatalf("peer rm as yardmaster = %v", err)
	}
	if _, err := y.st.GetPeer(ctx, "airy"); err != nil {
		t.Fatalf("the refused removal removed: %v", err)
	}

	// A link that changed since makes it stale; nothing runs.
	if _, err := y.st.SetPeerURL(ctx, "airy", "https://airy.example.com", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "was written when the link with airy was called at another address") {
		t.Fatalf("approving stale = %v", err)
	}
	if _, err := y.st.GetPeer(ctx, "airy"); err != nil {
		t.Fatalf("the refused approval removed: %v", err)
	}

	// Asked again from the link as it stands, the approval unlinks.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Unlink airy?",
		"--context", "its yard was decommissioned", "--run", "peer rm airy"); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "2", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"jo approved it, and the yard ran it:\n",
		"airy: removed\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the approval printed %q, which lacks %q", out, want)
		}
	}
	if _, err := y.st.GetPeer(ctx, "airy"); err == nil {
		t.Fatal("the link is still there after the approval")
	}
}

// A crew member proposes linking a yard as a run ask: prime shows the card
// with the invite's yard, key and URL and its trust weight, a crew member
// running peer add directly is still refused, a peer added under the name
// since makes it stale, and the operator's weighed approval links.
func TestBeadAskRunPeerAdd(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	ctx := context.Background()
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "south.key"))
	if err != nil {
		t.Fatal(err)
	}
	south := store.Public(k)
	local, _, err := yardkey.Ensure(y.a.cfg.PeerKey())
	if err != nil {
		t.Fatal(err)
	}
	selfInvite := store.Invite{Name: "this-yard", Key: store.Public(local)}.String()
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Link this yard?",
		"--context", "the local key is not another yard", "--run", "peer add self "+selfInvite); err == nil ||
		!strings.Contains(err.Error(), "that invite is this yard's own") {
		t.Fatalf("asking to add this yard's invite = %v", err)
	}
	inviteURL := "https://[2001:db8::7]:8790/peer%2Fv1;flow=green"
	invite := store.Invite{Name: "south", Key: south, URL: inviteURL}.String()

	out, err := y.as(t, "yardmaster", "ask", b.ID, "Link south?",
		"--context", "its yard feeds us builds", "--run", "peer add north "+invite)
	if err != nil {
		t.Fatal(err)
	}
	// The invite is one word with brackets in it (the URL's host), so the card
	// shows it in quotes as a terminal takes it.
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr peer add north '" + invite + "'\n"; out != want {
		t.Fatalf("bead ask --run peer add printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"      yardr peer add north '" + invite + "'",
		"  what the command does: Add another yard as a peer, from its invite",
		"  the yard says: links the yard south as the peer north with the key " + south + ", called at " + inviteURL +
			"; its invite carries no encryption key, so this yard sends it nothing sealed: " + store.ReLinkLine("north") + ".",
		"  the yard says: The link carries nothing until yardr peer allow north says what.",
		"  WEIGHTY · trust: widens who the yard listens to: a new peer, north, whose calls and mail then cross as the invite says",
		"  only the operator can take it back: yardr peer rm north",
	} {
		if !strings.Contains(shown, want+"\n") {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}

	// A crew member running peer add directly is still refused.
	y.a.actor = "yardmaster"
	defer func() { y.a.actor = "jo" }()
	if _, err := run(t, y.a.peerCmd(), "add", "north", invite); err == nil ||
		!strings.Contains(err.Error(), "only the operator (jo) may add a peer; this is yardmaster") {
		t.Fatalf("peer add as yardmaster = %v", err)
	}
	if _, err := y.st.GetPeer(ctx, "north"); err == nil {
		t.Fatal("the refused add linked")
	}

	// A peer added under the name since makes it stale; nothing runs.
	if _, err := y.st.AddPeer(ctx, store.Peer{Name: "north", Key: south}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "was written when no peer was added under north: one was added since") {
		t.Fatalf("approving stale = %v", err)
	}

	// Asked again once the name stands free, the approval links.
	if err := y.st.DeletePeer(ctx, "north", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Link south?",
		"--context", "its yard feeds us builds", "--run", "peer add north "+invite); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "2", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"jo approved it, and the yard ran it:\n",
		"peer north added (it calls itself south)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the approval printed %q, which lacks %q", out, want)
		}
	}
	if p, err := y.st.GetPeer(ctx, "north"); err != nil || p.Calls != "south" || p.URL != inviteURL {
		t.Fatalf("the link after the approval = %+v, %v", p, err)
	}
}

// A crew member proposes moving where a peer is called as a run ask: prime
// shows the card with both addresses whole and its trust weight, a crew
// member running peer set directly is still refused, a weighty approval
// with no terminal to type its number at is refused, an address set since
// makes it stale, and the operator's weighed approval moves the address.
func TestBeadAskRunPeerSet(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	ctx := context.Background()
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Move airy?",
		"--context", "its yard moved to another host", "--run", "peer set airy --url https://airy.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr peer set airy --url https://airy.example.com\n"; out != want {
		t.Fatalf("bead ask --run peer set printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"      yardr peer set airy --url https://airy.example.com",
		"  what the command does: Change where this yard calls a peer, or make it one that is never called",
		"  the yard says: the link with airy (it calls itself yardr, key " + key[:8] + "…) will be called at https://airy.example.com. It is never called now: it calls this yard and asks for what waits here.",
		"  the yard says: The link stays what it is: its key, what it carries and what waits for it, which is posted to the new address at its next try. The other yard hears nothing of the move.",
		"  WEIGHTY · trust: widens who the yard listens to: the calls and mail for the peer airy then go to https://airy.example.com",
		`  only the operator can take it back: yardr peer set airy --url ""`,
		"  approve with: yardr bead answer " + b.ID + " 1 --approve",
	} {
		if !strings.Contains(shown, want+"\n") {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}

	// A crew member running peer set directly is still refused.
	y.a.actor = "yardmaster"
	_, err = run(t, y.a.peerCmd(), "set", "airy", "--url", "https://airy.example.com")
	y.a.actor = "jo"
	if err == nil || !strings.Contains(err.Error(), "only the operator (jo) may change where a peer is called; this is yardmaster") {
		t.Fatalf("peer set as yardmaster = %v", err)
	}
	if p, err := y.st.GetPeer(ctx, "airy"); err != nil || p.URL != "" {
		t.Fatalf("the refused change moved the link: %+v, %v", p, err)
	}

	// A weighty approval with no terminal to type its number at is refused,
	// and the ask stays open.
	if _, _, err := gated(t, y, false, strings.NewReader("1\n"), b.ID, "1", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "ask 1 is weighty (trust), and a command with no terminal to type its number at cannot approve it") {
		t.Fatalf("approving with no terminal = %v", err)
	}
	if p, err := y.st.GetPeer(ctx, "airy"); err != nil || p.URL != "" {
		t.Fatalf("the refused approval moved the link: %+v, %v", p, err)
	}

	// An address set since makes it stale; nothing runs.
	if _, err := y.st.SetPeerURL(ctx, "airy", "https://other.example.com", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "was written when the link with airy was called at another address: it was set since") {
		t.Fatalf("approving stale = %v", err)
	}
	if p, err := y.st.GetPeer(ctx, "airy"); err != nil || p.URL != "https://other.example.com" {
		t.Fatalf("the stale approval moved the link: %+v, %v", p, err)
	}

	// Asked again from the link as it stands, the approval moves it.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Move airy?",
		"--context", "its yard moved to another host", "--run", "peer set airy --url https://airy.example.com"); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "2", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"jo approved it, and the yard ran it:\n",
		"peer airy is called at https://airy.example.com now\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the approval printed %q, which lacks %q", out, want)
		}
	}
	if p, err := y.st.GetPeer(ctx, "airy"); err != nil || p.URL != "https://airy.example.com" || p.Key != key {
		t.Fatalf("the link after the approval = %+v, %v", p, err)
	}
}

// groupAddUse is the group add row of the store's list, by its use, and
// groupSetUse and crewSetUse the rows of the strong few.
const (
	groupAddUse = "yardr group add <name> --runner <runner> [--limit <n>] [--set k=v ...]"
	groupSetUse = "yardr group set <name> prompt=<file> | cmd=<command> | preset=<preset> | effort=<level> | model=<model>"
	crewSetUse  = "yardr crew set <name> prompt=<file> | preset=<preset> | kind=<kind> | model=<model> | dir=<dir>"
)

// runCLI are the commands of internal/cli that the rows of the store's
// list stand for, by the word a stored command begins with. Only the words
// the test looks up are here: a row it holds to its card or its help alone,
// or runs through a command it builds itself, has no entry, since nothing
// would read one.
func runCLI(a *app) map[string]*cobra.Command {
	return map[string]*cobra.Command{"peer": a.peerCmd(), "source": a.sourceCmd(), "subscribe": a.subscribeCmd(),
		"user": a.userCmd(), "crew": a.crewCmd(), "settings": a.settingsCmd(), "hook": a.hookCmd()}
}

// The store's list of commands a run ask may name is held to the CLI: each
// manually askable command the yard stores is run through the real command
// of internal/cli in a second yard that began the same, as the operator
// would type it, and the two yards end in the same state. A user key claim
// is created only from a dropped delivery and is checked in the store's
// claim tests; this test checks its help instead of fabricating an address.
func TestRunListIsTheCLIs(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	southKey, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "south.key"))
	if err != nil {
		t.Fatal(err)
	}
	southInvite := store.Invite{Name: "south", Key: store.Public(southKey), URL: "https://south.example.com"}.String()
	addedFile := filepath.Join(t.TempDir(), "added.yaml")
	if err := os.WriteFile(addedFile, []byte("name: added\nbase: https://added.example.com/v1\ncredential: { env: ADDED_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The source add row's second ask replaces the source added, which both
	// yards have with every setting a replacement keeps.
	replacedFile := filepath.Join(t.TempDir(), "replaced.yaml")
	if err := os.WriteFile(replacedFile, []byte(strings.NewReplacer("https://added.example.com/v1", "https://added.example.org/v2",
		"https://eu.added.example.com/v1", "https://eu.added.example.org/v2").Replace(addedStanding)+"  list: { kind: read, request: { method: GET, path: /lists } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	asks := map[string][]string{
		"yardr peer add <name> <invite>": {"peer add north " + southInvite},
		"yardr peer allow <peer> --send <kinds> | --receive <kinds> | --expose <names> | --trust <name>@<peer>=<user> | --reach <name>@<peer>=<user> | --mail-limit <n>": {
			"peer allow airy --mail-limit 300",
			"peer allow airy --send mail --receive mail,ping",
			"peer allow airy --send bead --receive ask,bead,file,thread",
			"peer allow airy --expose ada",
		},
		"yardr peer intake <peer> --depot <depot> --flow <flow> [--limit <n>] [--default]": {
			"peer intake airy --depot web --flow incoming --limit 3 --default",
		},
		"yardr peer identity <peer> <crew> --source <source> --id <id>": {
			"peer identity airy mayor --source talk --id U1",
		},
		"yardr peer rm <name>":                                              {"peer rm airy"},
		"yardr peer set <name> --url <url>":                                 {"peer set airy --url https://airy.example.com"},
		"yardr source set <source> calls_per_hour=<n>|updates_per_hour=<n>": {"source set crm updates_per_hour=3"},
		"yardr source set <source> base=<name>|host=<host>|site=<site>":     {"source set crm base=eu", "source set crm host=crm.example.net", "source set crm site=cloud-1", "source set crm base=", "source set crm host=", "source set crm site="},
		"yardr source grant <source> read|<call>|--preset <preset> --group <group>|--crew <crew member> [--as <user>]": {"source grant crm note --crew yardmaster --group builders"},
		"yardr source add <file>": {"source add " + addedFile, "source add " + replacedFile},
		"yardr source check <source> --user <user>": {
			"source check pushover --user ada",
		},
		store.PackApplyUse:          {"pack apply telegram"},
		store.ConnectorSetupUse:     {"pack setup phone --crew yardmaster --preset read --account new"},
		"yardr pack install <name>": {"pack install telegram"},
		"yardr hook add <name> --source <declared source> [--unknown unknown|allow|ignore] [--as <crew member>] [--map <type>:<stage>=<state>]": {"hook add linear --source linear"},
		"yardr subscribe <user> yardr [--done] [--where <key>=<value>]":                                                                         {"subscribe jo yardr --where label=ui --done --where label=web"},
		"yardr user set <user> tell=<parts>": {"user set jo tell=asks,notifications"},
		"yardr user key <user> <source>":     {"user key jo pushover"},
		"yardr user add <name>":              {"user add eve"},
		"yardr user invite <name> --email <address> [--role operator] [--crew-talk yes|no]": {"user invite eve --email eve@example.net"},
		"yardr user uninvite <name>": {"user uninvite eve"},
		"yardr user login <name>":    {"user login ada"},
		"yardr crew add <name> kind=<kind> model=<model> preset=<preset> dir=<dir>": {
			"crew add porter kind=claude model=opus preset=auto",
		},
		groupAddUse: {
			"group add post --runner exec --limit 2 --set cmd=/srv/bin/post",
			"group add review --runner herdr --set args=--auto",
		},
		"yardr crew set <name> open_threads=<sources> | set_state=<sources> | peers=<peers>": {
			"crew set yardmaster peers=airy",
		},
		groupSetUse: {"group set builders cmd=./deploy.sh", "group set builders effort=max", "group set builders effort=default", "group set builders model=opus"},
		crewSetUse:  {"crew set yardmaster preset=bypass", "crew set yardmaster kind=claude model=opus preset=auto"},
		"yardr user identity <user> --source <source> [--id <id>] [--key <key>]": {
			"user identity ada --source crm --id u1",
		},
		"yardr crew identity <crew> --source <source> [--id <id>] [--key <key>]": {
			"crew identity yardmaster --source crm --id u2",
		},
		"yardr settings set <key> <value>": {"settings set max_sessions 20"},
		"yardr peer rename <old> <new>":    {"peer rename airy north"},
		"yardr up":                         {"up"},
		"yardr depot test <depot>":         {"depot test web"},
		"yardr depot add <name> --clone <url> [--kind git] [--base <branch>] | yardr depot add <name> --kind dir": {"depot add shed --clone file:///repos/shed.git", "depot add notes --kind dir"},
		"yardr flow set <name>": {"flow set code"},
		"yardr flow set-stage <flow> <stage> [--digest <sha256|none>]": {"flow set-stage code review"},
		"yardr flow copy-repo <depot> [<place>]":                       {"flow copy-repo web", "flow copy-repo web type/issue"},
		"yardr call <source> <call> [param=value ...] [--as <user>]":   {"call crm note text=a test note"},
		"yardr hook rm <name>":                                         {"hook rm linear"},
		"yardr source move <from> <to>":                                {"source move crm linear"},
		"yardr user device pair <user> <device> [--url <address>]":     {"user device pair ada tablet --url https://mac.example.net"},
		"yardr user set <user> role=operator|member":                   {"user set ada role=operator"},
		"yardr harness install <kind>":                                 {"harness install codex"},
		"yardr harness logout <kind>":                                  {"harness logout codex"},
		"yardr provider off|on <kind>":                                 {"provider off codex"},
	}
	if len(asks) != len(store.RunCommands()) {
		t.Errorf("this test has asks for %d commands, and the list has %d", len(asks), len(store.RunCommands()))
	}
	help := (&app{}).beadCmd()
	askHelp, _, err := help.Find([]string{"ask"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--run-flow", "F: a line of a flow set's flow", "flow set <name>", "flow set-stage <flow> <stage>"} {
		if !strings.Contains(askHelp.Long, want) {
			t.Errorf("yardr bead ask --help does not name %q", want)
		}
	}
	for _, use := range store.RunCommands() {
		commands, ok := asks[use]
		if !ok {
			t.Errorf("%s is on the store's list and this test runs no ask for it", use)
			continue
		}
		helpUse := strings.ReplaceAll(strings.TrimPrefix(use, "yardr "), "<pack>", "<name>")
		if !strings.Contains(askHelp.Long, helpUse) {
			t.Errorf("yardr bead ask --help does not name %s", helpUse)
		}
		if use == "yardr call <source> <call> [param=value ...] [--as <user>]" {
			// A call is made against its service, which neither yard
			// here has: its approval is exercised against a stand-in
			// in the store's tests (runask_call_test.go), and this
			// test holds its row to the CLI's help, as user key's is.
			continue
		}
		if use == "yardr pack install <name>" {
			// An install runs a program of the pack, which neither
			// yard here may: the telegram pack declares no needs, so
			// its ask is refused, and the row's approval is exercised
			// with fixture programs in the store's tests
			// (runask_packinstall_test.go). This test holds its row
			// to the CLI's help, as the call row's is.
			continue
		}
		if use == "yardr harness install <kind>" {
			// Installing a harness downloads and executes a pinned
			// program on the yard's machine, outside this two-yard
			// CLI fixture. The row's card and weight are exercised
			// with fixtures in the store and CLI fetch tests.
			continue
		}
		if use == "yardr harness logout <kind>" || use == "yardr provider off|on <kind>" {
			// There is no command to type: Providers files these cards
			// (ProviderStep), and their approvals, a harness's own
			// logout among them, are exercised in the store's and the
			// rpc's tests (runask_provider_test.go, providerstep_test.go).
			continue
		}
		if use == "yardr user key <user> <source>" {
			if !strings.Contains(askHelp.Long, "carries no address") || !strings.Contains(askHelp.Long, "is\n      refused") {
				t.Error("yardr bead ask --help does not explain that user key claims come only from dropped deliveries")
			}
			// This row's address-bearing ask is written by ClaimAddress,
			// never by a caller of the generic AddAsk API.
			continue
		}
		for _, command := range commands {
			approved, ab := runYardCLI(t, "approved", key)
			typed, _ := runYardCLI(t, "typed", key)
			if use == "yardr source set <source> base=<name>|host=<host>|site=<site>" {
				// The yard's crm declares no region bases and no
				// template, so both yards declare them first; an
				// empty reset then starts from the value it clears.
				dest := strings.Replace(runCRM, "base: https://crm.example.com/v1\n", "base: https://crm.example.com/v1\nbases:\n  eu: https://eu.crm.example.com/v1\nbase_template: https://{host}/v1\npath_template: https://crm.example.com/ex/{site}/v1\n", 1)
				if dest == runCRM {
					t.Fatal("the test declares no destination")
				}
				for _, y := range []*cliYard{approved, typed} {
					if _, err := y.st.PutSource(context.Background(), "crm.yaml", dest, "jo"); err != nil {
						t.Fatal(err)
					}
					switch command {
					case "source set crm base=":
						if _, err := y.st.SetSource(context.Background(), "crm", store.SourceBase, "eu", "jo"); err != nil {
							t.Fatal(err)
						}
					case "source set crm host=":
						if _, err := y.st.SetSource(context.Background(), "crm", store.SourceHost, "crm.example.net", "jo"); err != nil {
							t.Fatal(err)
						}
					case "source set crm site=":
						if _, err := y.st.SetSource(context.Background(), "crm", store.SourceSite, "cloud-1", "jo"); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if command == "source add "+replacedFile {
				for _, y := range []*cliYard{approved, typed} {
					seedAdded(t, y)
				}
			}
			if use == "yardr peer intake <peer> --depot <depot> --flow <flow> [--limit <n>] [--default]" {
				for _, y := range []*cliYard{approved, typed} {
					seedIntake(t, y)
				}
			}
			if use == "yardr hook rm <name>" {
				for _, y := range []*cliYard{approved, typed} {
					seedHook(t, y)
				}
			}
			if config, ok := map[string]map[string]any{
				"group set builders effort=max":     {"kind": "codex"},
				"group set builders effort=default": {"kind": "codex", "effort": "max"},
				"group set builders model=opus":     {"kind": "codex"},
			}[command]; ok {
				// An effort and a model are a herdr group's: the yard's
				// builders are an exec group, which reads neither. The word
				// default returns one the group sets, so it stands in both
				// yards.
				for _, y := range []*cliYard{approved, typed} {
					if err := y.st.PutGroup(context.Background(), store.Group{Name: "builders", Runner: "herdr", Config: config}, "jo"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if use == "yardr peer identity <peer> <crew> --source <source> --id <id>" {
				for _, y := range []*cliYard{approved, typed} {
					if _, err := y.st.PutSource(context.Background(), "talk.yaml", runTalk, "jo"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if use == store.ConnectorSetupUse {
				ctx := context.Background()
				// A setup is carried out by the server after its approval,
				// as a pack apply is: the row is held to its card and its
				// recorded approval.
				approved.own.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
					return &store.PackReading{Name: name, Kind: "source", Label: "embedded in yardr test",
						Sources: []store.AskSource{{Name: "phone", Text: "name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"}},
						Presets: []store.AskPreset{{Name: "read", Grants: []store.AskPresetGrant{{Source: "phone", Calls: []string{store.GrantRead}}}}}}, nil
				})
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Set it up?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || done.Result != store.CarryPending || !strings.HasPrefix(done.Command, "yardr connector setup phone ") {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == store.PackApplyUse {
				ctx := context.Background()
				// A pack approval is carried out by the server after it
				// (B3), so there is no typed state to compare yet: the
				// row is held to its card and its recorded approval.
				approved.own.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
					return &store.PackReading{Name: name, Kind: "source", Label: "embedded in yardr test",
						Sources: []store.AskSource{{Name: "phone", Text: "name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"}}}, nil
				})
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if description != "Import a connector into the yard: set the yard to what it says" {
					t.Errorf("%s card description %q, want the yard wording for a kind-source pack", use, description)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", false, nil, 0)
				if err != nil || done.Result != "approved, to be carried out" {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == "yardr up" {
				ctx := context.Background()
				// An up approval is carried out by the server after it,
				// as a pack apply's is, so there is no typed state to
				// compare yet: the row is held to its card and its
				// recorded approval.
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				helpCmd, _, err := typed.a.rootCmd().Find([]string{"up"})
				if err != nil {
					t.Fatalf("%s: find help for %q: %v", use, command, err)
				}
				if description != helpCmd.Short {
					t.Errorf("%s card description %q, want the command help's %q", use, description, helpCmd.Short)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", false, nil, 0)
				if err != nil || done.Result != "approved, to be carried out" {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == "yardr user invite <name> --email <address> [--role operator] [--crew-talk yes|no]" || use == "yardr user uninvite <name>" {
				ctx := context.Background()
				// A teammate approval is carried out by the server after
				// it, as a pack apply's is, and there is no CLI verb to
				// type (the row is the only way in), so there is no typed
				// state to compare: the row is held to its card, which
				// has no command help to match, and its recorded approval.
				wantDescription := "Invite a teammate by email"
				if use == "yardr user invite <name> --email <address> [--role operator] [--crew-talk yes|no]" {
					if err := approved.st.SetSetting(ctx, store.EdgeSetting, store.Edge{URL: "https://my.yardr.dev", Key: key, Handle: "jo", Name: "edgeyard"}.String(), "jo"); err != nil {
						t.Fatal(err)
					}
				} else {
					wantDescription = "Remove a teammate from the yard"
					if _, err := approved.st.AddUser(ctx, "eve", "jo"); err != nil {
						t.Fatal(err)
					}
					if err := approved.st.SetSetting(ctx, store.WebJWTUsersSetting, "eve@example.net=eve", "jo"); err != nil {
						t.Fatal(err)
					}
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if description != wantDescription {
					t.Errorf("%s card description %q, want %q", use, description, wantDescription)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || done.Result != "approved, to be carried out" {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == "yardr user login <name>" {
				ctx := context.Background()
				// A user login approval is carried out by the server
				// after it (the setup, then the sign-in detached), so
				// there is no typed state to compare: the row is held
				// to its card and its recorded approval. The card here
				// opens ada's sign-in again: her login group stands on
				// both yards before the ask.
				env := filepath.Join(approved.home, "groups", "ada.env")
				if err := approved.st.PutGroup(ctx, store.Group{Name: "ada-builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "login_for": "ada", "env_file": env}}, "jo"); err != nil {
					t.Fatal(err)
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if want := "Give a user a login of their own, or open their sign-in again"; description != want {
					t.Errorf("%s card description %q, want the command help's %q", use, description, want)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || done.Result != "approved, to be carried out" {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == "yardr user device pair <user> <device> [--url <address>]" {
				ctx := context.Background()
				// Approval opens a pairing and answers its code once, which
				// no typed state compares with: the row is held to its card
				// and to the pairing the approval left open.
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if description != "Enrol a device by a short code, or a QR code, with no token to copy" {
					t.Errorf("%s card description %q, want the command help's", use, description)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || done.Pairing == nil || done.Pairing.Code == "" || strings.Contains(done.Result, done.Pairing.Code) {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				if !approved.own.DevicePairOpened(ctx) {
					t.Fatalf("%s: the approval opened no pairing", use)
				}
				continue
			}
			if use == "yardr source move <from> <to>" {
				ctx := context.Background()
				// There is no command to type: a pack apply folds the records
				// of the sources it brings, and the card is the way in for the
				// fold alone. So the row is held to its card, its recorded
				// approval, and the records the approval left.
				if err := approved.st.SetIdentity(ctx, "yardmaster", "crm", store.Identity{ID: "U1"}, "jo"); err != nil {
					t.Fatal(err)
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if want := "Move the records a yard keeps under one source to another source"; description != want {
					t.Errorf("%s card description %q, want %q", use, description, want)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if want := "moved the records of crm to linear: 0 hooks, 1 identity, 0 grants, 0 subscriptions, 0 threads"; err != nil || done.Result != want {
					t.Fatalf("%s approval = %+v, %v; want %q", use, done, err, want)
				}
				m, err := approved.st.GetCrew(ctx, "yardmaster")
				if err != nil {
					t.Fatal(err)
				}
				if _, left := m.Identities["crm"]; left || m.Identities["linear"].ID != "U1" {
					t.Fatalf("%s: the member holds %+v", use, m.Identities)
				}
				continue
			}
			if use == "yardr depot add <name> --clone <url> [--kind git] [--base <branch>] | yardr depot add <name> --kind dir" {
				ctx := context.Background()
				// A depot add approval is carried out by the server after
				// it, as an up's is, so there is no typed state to compare
				// yet: the row is held to its card and its recorded approval.
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if want := "Register (or update) a depot: an existing clone, --clone a URL, or a directory"; description != want {
					t.Errorf("%s card description %q, want %q", use, description, want)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || done.Result != "approved, to be carried out" {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				continue
			}
			if use == "yardr depot test <depot>" {
				ctx := context.Background()
				// A depot change runs in its own write, and its CLI verb
				// takes the command as a word where the row carries it
				// beside, so there is no typed state to compare: the row is
				// held to its card, its recorded approval, and the depot as
				// the approval left it.
				if err := approved.st.PutDepot(ctx, store.Depot{Name: "web", Path: "/srv/web", Base: "origin/main", Test: "make test"}, "jo"); err != nil {
					t.Fatal(err)
				}
				runAsk := &store.AskRun{Argv: []string{command}}
				runAsk.Test = "go test ./... && go vet ./..."
				wantDescription, wantResult, weighed := "Change a depot's test command", "depot web: test: go test ./... && go vet ./...", true
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: runAsk}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if description != wantDescription {
					t.Errorf("%s card description %q, want %q", use, description, wantDescription)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", weighed, nil, 0)
				if err != nil || done.Result != wantResult {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				d, err := approved.st.GetDepot(ctx, "web")
				if err != nil {
					t.Fatal(err)
				}
				if d.Test != "go test ./... && go vet ./..." || d.Base != "origin/main" || d.Path != "/srv/web" {
					t.Fatalf("%s: the depot holds %+v", use, d)
				}
				continue
			}
			if use == "yardr flow set-stage <flow> <stage> [--digest <sha256|none>]" {
				ctx := context.Background()
				// A stage file card carries its text beside the command, and
				// its terminal twin reads it from a file, so there is no typed
				// Argv to compare word for word: the row is held to the help
				// its card shows, its approval, and the file the approval left,
				// which the terminal command leaves as it does.
				const text = "Review it.\n\nSay what is wrong.\n"
				file := filepath.Join(t.TempDir(), "review.md")
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				f, err := store.ParseFlow("in -> review\nreview -> done\ndone terminal\n")
				if err != nil {
					t.Fatal(err)
				}
				f.Name = "code"
				for _, y := range []*cliYard{approved, typed} {
					if _, err := y.st.PutFlow(ctx, *f, "jo"); err != nil {
						t.Fatal(err)
					}
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}, Flow: text}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				twin, _, err := (&app{}).flowCmd().Find([]string{"set-stage"})
				if err != nil {
					t.Fatal(err)
				}
				if description != twin.Short {
					t.Errorf("%s card description %q, want the terminal command's %q", use, description, twin.Short)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || !strings.HasPrefix(done.Result, "stage file code/review: ") {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				out, err := run(t, typed.a.flowCmd(), "set-stage", "code", "review", "-f", file)
				if err != nil {
					t.Fatalf("%s at a terminal: %v", use, err)
				}
				for who, path := range map[string]string{"the approval": strings.TrimPrefix(done.Result, "stage file code/review: "), "the terminal": stagePathIn(t, out, "code/review")} {
					if got, err := os.ReadFile(path); err != nil || string(got) != text {
						t.Errorf("%s left %q, %v; want %q", who, got, err, text)
					}
				}
				continue
			}
			if use == "yardr flow copy-repo <depot> [<place>]" {
				ctx := context.Background()
				// A flow copy-repo card and its terminal command are one store
				// function, and each yard reads its depot from a directory of
				// its own, so the row is held to the help its card shows, its
				// approval, and the flows and pointers the approval left, which
				// the terminal's command leaves of the same depot as it does.
				files := map[string]string{
					"default.flow":    "in -> review\nreview -> done\ndone terminal\n",
					"default/in.md":   "Say what is wanted.\n",
					"type/wagon.flow": "wait -> ride\nride -> done\ndone terminal\n",
					"type/issue.flow": "open -> work\nwork -> done\ndone terminal\n",
				}
				for _, y := range []*cliYard{approved, typed} {
					if err := y.st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotDir, Path: copyRepoFiles(t, files)}, "jo"); err != nil {
						t.Fatal(err)
					}
				}
				runAsk := &store.AskRun{Argv: []string{command}}
				if strings.HasSuffix(command, "type/issue") {
					runAsk.Flow = "in -> review\nreview -> done\ndone terminal\n"
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: runAsk}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				twin, _, err := (&app{}).flowCmd().Find([]string{"copy-repo"})
				if err != nil {
					t.Fatal(err)
				}
				if description != twin.Short {
					t.Errorf("%s card description %q, want the terminal command's %q", use, description, twin.Short)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || !strings.HasPrefix(done.Result, "depot web: copied ") {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				if _, err := run(t, typed.a.flowCmd(), "copy-repo", "web"); err != nil {
					t.Fatalf("%s at a terminal: %v", use, err)
				}
				var left [2][]store.FlowPointer
				for i, y := range []*cliYard{approved, typed} {
					if left[i], err = y.st.FlowPointers(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(left[0], left[1]) || len(left[0]) != 3 {
					t.Errorf("%s: the approval left the pointers %+v and the terminal %+v", use, left[0], left[1])
				}
				continue
			}
			if use == "yardr flow set <name>" {
				ctx := context.Background()
				// A flow card runs in its own write, and its command at
				// a terminal takes flags and files the row carries beside
				// it, so there is no typed state to compare: the row is
				// held to its card, its recorded approval, and the flow
				// the approval left.
				if err := approved.st.PutDepot(ctx, store.Depot{Name: "web", Path: "/srv/web", Base: "origin/main"}, "jo"); err != nil {
					t.Fatal(err)
				}
				if err := approved.st.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "jo"); err != nil {
					t.Fatal(err)
				}
				runAsk := &store.AskRun{Argv: []string{command}}
				f, err := store.ParseFlow("in -> work\nwork -> done\ndone terminal\n")
				if err != nil {
					t.Fatal(err)
				}
				f.Name = "code"
				if _, err := approved.st.PutFlow(ctx, *f, "jo"); err != nil {
					t.Fatal(err)
				}
				runAsk.Flow = `{"stages":["work","in","done"],"transitions":{"in":["work"],"work":["done"]},"terminal":["done"]}`
				wantDescription, wantResult := "Set (replace) a named flow; depots and types point at it with 'yardr depot flow'", "flow code: 3 stages"
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: runAsk}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if description != wantDescription {
					t.Errorf("%s card description %q, want %q", use, description, wantDescription)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || !strings.Contains(done.Result, wantResult) {
					t.Fatalf("%s approval = %+v, %v; want it to say %q", use, done, err, wantResult)
				}
				f2, err := approved.st.GetFlow(ctx, "code")
				if err != nil || !slices.Equal(f2.Stages, []string{"work", "in", "done"}) {
					t.Fatalf("%s: the flow holds %+v, %v", use, f2, err)
				}
				continue
			}
			if use == "yardr crew add <name> kind=<kind> model=<model> preset=<preset> dir=<dir>" {
				ctx := context.Background()
				// A crew add's typed form names free args and a prompt
				// file where the card names a preset and carries the
				// role text, so there is no typed Argv to run word for
				// word: the row is held to its card, its approval, and
				// the member and role file the approval left.
				const role = "You are the porter.\n\nCarry the bags carefully.\n"
				runAsk := &store.AskRun{Argv: []string{command}, Role: role}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: runAsk}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if want := "Add a new crew member without replacing one"; description != want {
					t.Errorf("%s card description %q, want %q", use, description, want)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil || !strings.Contains(done.Result, "crew member porter added") {
					t.Fatalf("%s approval = %+v, %v", use, done, err)
				}
				m, err := approved.st.GetCrew(ctx, "porter")
				if err != nil {
					t.Fatal(err)
				}
				roleAt := crewRoleFile(t, m.Dir, "porter", role)
				if m.Config["kind"] != "claude" || m.Config["model"] != "opus" || m.Config["prompt"] != roleAt ||
					fmt.Sprint(m.Config["args"]) != "[--permission-mode auto]" {
					t.Fatalf("%s: the member holds %+v", use, m)
				}
				crewRoleHolds(t, roleAt, role)
				continue
			}
			if use == groupAddUse {
				ctx := context.Background()
				// A group add's card adds and never replaces, where the
				// terminal's group add replaces, so the row is held to its
				// card and its approval, and to the group the terminal's
				// group add makes of the words the approval ran: the same
				// group, with the yard's default kind where it names none,
				// and the same words to say so.
				for _, y := range []*cliYard{approved, typed} {
					if err := y.st.SetSetting(ctx, store.DefaultKindSetting, "codex", "jo"); err != nil {
						t.Fatal(err)
					}
				}
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				if want := "Add a new group without replacing one"; description != want {
					t.Errorf("%s card description %q, want %q", use, description, want)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				out, err := run(t, typed.a.groupCmd(), done.Argv[1:]...)
				if err != nil {
					t.Fatalf("yardr %s: %v", strings.Join(done.Argv, " "), err)
				}
				if strings.TrimSpace(out) != done.Result {
					t.Errorf("yardr %s printed %q, and the approval recorded %q", strings.Join(done.Argv, " "), out, done.Result)
				}
				var made [2][]byte
				for i, y := range []*cliYard{approved, typed} {
					g, err := y.st.GetGroup(ctx, done.Argv[2])
					if err != nil {
						t.Fatalf("%s: %v", use, err)
					}
					if made[i], err = json.Marshal(g); err != nil {
						t.Fatal(err)
					}
				}
				if string(made[0]) != string(made[1]) {
					t.Errorf("%s: the approval made %s and the terminal %s", use, made[0], made[1])
				}
				continue
			}
			if use == groupSetUse || use == crewSetUse {
				ctx := context.Background()
				// A prompt rides as a file under a yard's home, whose path is
				// another on the other yard, and a preset as a label that the
				// terminal reads into the kind's flags (presetWords): so the
				// row is held to its card, its approval, the state the
				// terminal's command leaves of the same words and what it
				// prints.
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				// The commands as the root gives them, with their preset=
				// read, but not the root itself: building it names no actor.
				root := &cobra.Command{Use: "yardr"}
				root.AddCommand(typed.a.groupCmd(), typed.a.crewCmd())
				typed.a.delegate(root)
				helpCmd, _, err := root.Find(strings.Fields(command)[:2])
				if err != nil {
					t.Fatalf("%s: find help for %q: %v", use, command, err)
				}
				if description != helpCmd.Short {
					t.Errorf("%s card description %q, want the command help's %q", use, description, helpCmd.Short)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				out, err := run(t, root, strings.Fields(command)...)
				if err != nil {
					t.Fatalf("yardr %s: %v", command, err)
				}
				if strings.TrimSpace(out) != done.Result {
					t.Errorf("yardr %s printed %q, and the approval recorded %q", command, out, done.Result)
				}
				var made [2][]byte
				for i, y := range []*cliYard{approved, typed} {
					var config map[string]any
					if use == groupSetUse {
						g, err := y.st.GetGroup(ctx, "builders")
						if err != nil {
							t.Fatalf("%s: %v", use, err)
						}
						config = g.Config
					} else {
						m, err := y.st.GetCrew(ctx, "yardmaster")
						if err != nil {
							t.Fatalf("%s: %v", use, err)
						}
						config = m.Config
					}
					if made[i], err = json.Marshal(config); err != nil {
						t.Fatal(err)
					}
				}
				if string(made[0]) != string(made[1]) {
					t.Errorf("%s: the approval made %s and the terminal %s", use, made[0], made[1])
				}
				continue
			}
			if use == "yardr source check <source> --user <user>" {
				ctx := context.Background()
				// The approval sends the test message itself, in phases as
				// a hook registration does, so the two yards' stand-in
				// takes one message from the approval and one from the
				// typed command, the same message twice. Either prints
				// what the other printed but for the milliseconds, and
				// neither changes a record of its yard.
				var mu sync.Mutex
				var hits []map[string]any
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					var body map[string]any
					_ = json.Unmarshal(raw, &body)
					mu.Lock()
					hits = append(hits, body)
					mu.Unlock()
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, `{"status":1}`)
				}))
				defer srv.Close()
				standing := func(y *cliYard) {
					t.Helper()
					if _, err := y.st.PutSource(ctx, "pushover.yaml", strings.Replace(runPush, "https://api.pushover.net/1", srv.URL, 1), "jo"); err != nil {
						t.Fatal(err)
					}
					if _, err := y.st.SetSource(ctx, "pushover", "env_file", envFile(t, "PUSHOVER_TOKEN=approval-token\n", 0o600), "jo"); err != nil {
						t.Fatal(err)
					}
					if _, err := y.st.SetUser(ctx, "ada", map[string]string{"env_file": envFile(t, "PUSHOVER_USER=approval-user\n", 0o600)}, "jo"); err != nil {
						t.Fatal(err)
					}
				}
				standing(approved)
				standing(typed)
				seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
					Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				notes, err := approved.st.Notes(ctx, ab.ID)
				if err != nil {
					t.Fatal(err)
				}
				var description string
				for _, asked := range store.ResolveAsks(notes, time.Now()) {
					if asked.Note.Seq == seq && asked.Ask.Run != nil {
						description = asked.Ask.Run.Description
					}
				}
				root := runCLI(typed.a)[strings.Fields(use)[1]]
				helpCmd, _, err := root.Find(strings.Fields(command)[1:])
				if err != nil {
					t.Fatalf("%s: find help for %q: %v", use, command, err)
				}
				if description != helpCmd.Short {
					t.Errorf("%s card description %q, want the command help's %q", use, description, helpCmd.Short)
				}
				done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", false, nil, 0)
				if err != nil {
					t.Fatalf("%s: %v", use, err)
				}
				out, err := run(t, typed.a.sourceCmd(), "check", "pushover", "--user", "ada")
				if err != nil {
					t.Fatalf("yardr source check pushover --user ada: %v", err)
				}
				for _, said := range []string{done.Result, out} {
					if !strings.Contains(said, "pushover: told ada: 200 in ") || !strings.Contains(said, "next: yardr user set ada notify=pushover") {
						t.Errorf("%s printed %q", use, said)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if len(hits) != 2 {
					t.Fatalf("%s: the stand-in took %d messages, want one from the approval and one from the terminal", use, len(hits))
				}
				// The stand-in decodes each body into a map, where a key the body lacks
				// reads as nil, which is not "": the message is compared with the one
				// the check sends, as the other fields are with theirs.
				_, message := store.SourceCheckMessage("pushover", "ada")
				for _, hit := range hits {
					if hit["user"] != "approval-user" || hit["token"] != "approval-token" || hit["message"] != message {
						t.Errorf("%s: the stand-in took %v, want the message %q", use, hit, message)
					}
				}
				if fmt.Sprint(hits[0]) != fmt.Sprint(hits[1]) {
					t.Errorf("%s: the approval sent %v and the terminal %v", use, hits[0], hits[1])
				}
				continue
			}
			ctx := context.Background()
			// Where the two yards' logs stand after the same setup: only
			// what the command logs past this is the row's changes.
			lastSeq := func(y *cliYard) uint64 {
				t.Helper()
				evs, err := y.st.Events(ctx, "", 1)
				if err != nil {
					t.Fatal(err)
				}
				if len(evs) == 0 {
					return 0
				}
				return evs[0].Seq
			}
			markApproved, markTyped := lastSeq(approved), lastSeq(typed)
			// A hook takes its signing secret first: on the approved
			// yard it is given on its card, and at a terminal it stands
			// in the file the command names.
			var typedSecret string
			if use == "yardr hook add <name> --source <declared source> [--unknown unknown|allow|ignore] [--as <crew member>] [--map <type>:<stage>=<state>]" {
				secretSeq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "The signing secret for it?", To: "jo",
					Context: []string{"why"}, Secret: &store.AskSecret{Source: "linear", Hook: "linear"}}, "yardmaster")
				if err != nil {
					t.Fatalf("%s: the secret ask: %v", use, err)
				}
				if _, err := approved.st.GiveSecret(ctx, ab.ID, secretSeq,
					map[string]string{"LINEAR_SIGNING_SECRET": "drift-signing-secret"}, "jo", true); err != nil {
					t.Fatalf("%s: giving the secret: %v", use, err)
				}
				typedSecret = filepath.Join(t.TempDir(), "linear.secret")
				if err := os.WriteFile(typedSecret, []byte("drift-signing-secret"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runAsk := &store.AskRun{Argv: []string{command}}
			if carried, err := sourceAddCarried(command); err != nil {
				t.Fatal(err)
			} else {
				runAsk.Carried = carried
			}
			seq, err := approved.st.AddAsk(ctx, ab.ID, store.Ask{Question: "Run it?", To: "jo", Context: []string{"why"},
				Run: runAsk}, "yardmaster")
			if err != nil {
				t.Fatalf("%s: %v", use, err)
			}
			root := runCLI(typed.a)[strings.Fields(use)[1]]
			helpCmd, _, err := root.Find(strings.Fields(command)[1:])
			if err != nil {
				t.Fatalf("%s: find help for %q: %v", use, command, err)
			}
			notes, err := approved.st.Notes(ctx, ab.ID)
			if err != nil {
				t.Fatal(err)
			}
			var description string
			for _, asked := range store.ResolveAsks(notes, time.Now()) {
				if asked.Note.Seq == seq && asked.Ask.Run != nil {
					description = asked.Ask.Run.Description
					break
				}
			}
			if description != helpCmd.Short {
				t.Errorf("%s card description %q, want the command help's %q", use, description, helpCmd.Short)
			}
			// Every row of the list is approved here, the weighty ones among
			// them, as a person who has seen the weight would approve it.
			done, err := approved.st.ApproveAsk(ctx, ab.ID, seq, "jo", true, nil, 0)
			if err != nil {
				t.Fatalf("%s: %v", use, err)
			}
			cmd := runCLI(typed.a)[done.Argv[0]]
			if cmd == nil {
				t.Fatalf("%s: this test has no command of internal/cli for %q", use, done.Argv[0])
			}
			typedArgs := done.Argv[1:]
			if typedSecret != "" {
				typedArgs = append(slices.Clone(typedArgs), "--secret-file", typedSecret)
			}
			out, err := run(t, cmd, typedArgs...)
			if err != nil {
				t.Fatalf("yardr %s: %v", strings.Join(done.Argv, " "), err)
			}
			// What the command prints is on its own line under its name, a
			// line for each thing it changed.
			for _, line := range strings.Split(done.Result, "\n") {
				if _, said, _ := strings.Cut(line, ": "); !strings.Contains(out, said) {
					t.Errorf("yardr %s printed %q, and the approval recorded %q", strings.Join(done.Argv, " "), out, done.Result)
				}
			}
			state := func(y *cliYard, mark uint64) string {
				t.Helper()
				peers, err := y.st.Peers(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for i := range peers {
					peers[i].AddedAt, peers[i].Since = time.Time{}, 0
					// Until is the log position of the peer_renamed event,
					// and the ask's own writes push it further along its own
					// log: both logs are right, so only that it names an
					// event is compared.
					for j := range peers[i].Was {
						if peers[i].Was[j].Until == 0 {
							t.Errorf("peer %s: was %s names no event", peers[i].Name, peers[i].Was[j].Name)
						}
						peers[i].Was[j].Until, peers[i].Was[j].At = 0, time.Time{}
					}
				}
				sources, err := y.st.Sources(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for i := range sources {
					sources[i].AddedAt = time.Time{}
				}
				grants, err := y.st.SourceGrants(ctx, "")
				if err != nil {
					t.Fatal(err)
				}
				for i := range grants {
					grants[i].At = time.Time{}
					// As the events' approved: an approval names its
					// card, and each call keeps when it was given.
					for call, given := range grants[i].Given {
						grants[i].Given[call] = store.GrantGiven{By: given.By}
					}
				}
				jo, err := y.st.GetUser(ctx, "jo")
				if err != nil {
					t.Fatal(err)
				}
				users := map[string]any{}
				for _, name := range []string{"eve", "ada"} {
					u, err := y.st.GetUser(ctx, name)
					if err != nil {
						users[name] = "gone"
						continue
					}
					users[name] = map[string]any{"name": u.Name, "subscriptions": u.Subscriptions, "tell": u.Tell, "notify": u.Notify, "role": u.RoleOf()}
				}
				crew, err := y.st.GetCrew(ctx, "yardmaster")
				if err != nil {
					t.Fatal(err)
				}
				settings, err := y.st.Settings(ctx)
				if err != nil {
					t.Fatal(err)
				}
				hooks, err := y.st.Hooks(ctx)
				if err != nil {
					t.Fatal(err)
				}
				devices := map[string][]string{}
				for _, user := range []string{"ada", "jo"} {
					ds, err := y.st.Devices(ctx, user)
					if err != nil {
						// A user the row removed has none to list.
						devices[user] = []string{"gone"}
						continue
					}
					for _, d := range ds {
						devices[user] = append(devices[user], d.Name)
					}
				}
				var groupNames []string
				gs, err := y.st.Groups(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, g := range gs {
					groupNames = append(groupNames, g.Name)
				}
				var hookRows []map[string]any
				for _, h := range hooks {
					hookRows = append(hookRows, map[string]any{"name": h.Name, "source": h.Source, "file": filepath.Base(h.SecretFile)})
				}
				var changes []map[string]any
				for _, kind := range []string{"peer_added", "peer_allowed", "source_set", "source_granted", "subscribed", "user_set",
					"peer_renamed", "peer_removed", "user_added", "crew_defined", "setting_changed", "source_added", "hook_added", "identity_set", "identity_removed", "sender_unignored", "peer_intake", "peer_identity_set", "peer_url_set", "hook_removed"} {
					evs, err := y.st.EventsOfKind(ctx, kind, 10)
					if err != nil {
						t.Fatal(err)
					}
					for _, e := range evs {
						if e.Seq <= mark {
							continue
						}
						// The one difference: the approval names its ask.
						delete(e.Data, "approved")
						// Each yard's env file is in its own home.
						if file, ok := e.Data["env_file"].(string); ok {
							e.Data["env_file"] = filepath.Base(file)
						}
						changes = append(changes, map[string]any{"kind": e.Kind, "actor": e.Actor, "data": e.Data})
					}
				}
				wantChanges := strings.Count(done.Result, "\n") + 1
				if len(changes) != wantChanges {
					t.Errorf("%s: %d changes were logged for %q", use, len(changes), done.Result)
				}
				text, err := json.Marshal(map[string]any{"peers": peers, "sources": sources, "grants": grants, "hooks": hookRows, "devices": devices,
					"subscriptions": jo.Subscriptions, "tell": jo.Tell, "changes": changes, "users": users, "groups": groupNames,
					"crew":     map[string]any{"name": crew.Name, "runner": crew.Runner, "journal": crew.Journal, "config": crew.Config, "identities": crew.Identities},
					"settings": settings})
				if err != nil {
					t.Fatal(err)
				}
				return string(text)
			}
			if a, b := state(approved, markApproved), state(typed, markTyped); a != b {
				t.Errorf("%s: approved, the yard holds\n%s\nand typed at a terminal\n%s", use, a, b)
			}
		}
	}
}

// A hook is set up from the terminal as two asks on one bead, the
// secret first: bead ask --secret-hook, bead ask --run "hook add ...",
// bead answer --secret, bead answer --approve. The secret stands in
// the hook's file alone.
func TestBeadAskHookSetup(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "hooks", key)
	ctx := context.Background()
	const secret = "cli-hook-signing-secret"
	out, err := y.as(t, "yardmaster", "ask", b.ID, "The signing secret for Linear", "--secret-hook", "linear", "--source", "linear",
		"--context", "it is shown once where the webhook is made")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: a secret, the signing secret for the hook linear (POST /hooks/linear)\n"; out != want {
		t.Fatalf("the secret ask printed %q, want %q", out, want)
	}
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Set up the Linear webhook?",
		"--context", "the signing secret is asked for above; give it first", "--run", "hook add linear --source linear")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 2 on " + b.ID + " for jo: to approve, yardr hook add linear --source linear\n"; out != want {
		t.Fatalf("the hook ask printed %q, want %q", out, want)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "2", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "give its signing secret") {
		t.Fatalf("approving before the giving = %v", err)
	}
	out, err = answerFrom(t, y.a, "LINEAR_SIGNING_SECRET="+secret+"\n", b.ID, "1", "--secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "jo gave LINEAR_SIGNING_SECRET · it is set in ") || strings.Contains(out, secret) {
		t.Fatalf("the giving printed %q", out)
	}
	// It says what the value reaches: the yard checks each delivery with it,
	// and no env_file, call or thread command reads it.
	if want := "\nread by: the yard, to check each delivery to POST /hooks/linear\nreplaces: what the file holds; where the hook stands already, deliveries signed with the old secret are refused from then on\nnot reached: any env_file, call or thread command\n"; !strings.HasSuffix(out, want) {
		t.Fatalf("the giving printed %q, want it to end with %q", out, want)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "2", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "jo approved it, and the yard ran it") ||
		!strings.Contains(out, "hook linear saved: POST /hooks/linear (linear)") || strings.Contains(out, secret) {
		t.Fatalf("the approval printed %q", out)
	}
	hook, err := y.st.GetHook(ctx, "linear")
	if err != nil {
		t.Fatal(err)
	}
	if hook.Source != "linear" || filepath.Base(hook.SecretFile) != "linear.secret" {
		t.Fatalf("the hook = %+v", hook)
	}
	if st, err := os.Stat(hook.SecretFile); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the secret file: %v, %v", st, err)
	}
	if raw, err := os.ReadFile(hook.SecretFile); err != nil || string(raw) != secret {
		t.Fatalf("the secret file holds %q, %v", raw, err)
	}
	notes, err := y.st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		if strings.Contains(n.Text, secret) {
			t.Fatalf("note %d holds the secret", n.Seq)
		}
	}
	for _, args := range [][]string{
		{"ask", b.ID, "No source", "--secret-hook", "linear", "--context", "x"},
		{"ask", b.ID, "No hook name", "--secret-hook", "", "--source", "linear", "--context", "x"},
		{"ask", b.ID, "Map without shape", "--context", "x", "--run", "hook add linear --source linear --map action=open"},
	} {
		if _, err := y.as(t, "yardmaster", args...); err == nil {
			t.Errorf("bead %v was taken", args)
		}
	}
}

// A hook add ask carries its says and makes lines beside --run, as flags
// or as S: and M: lines on stdin: the card shows the table the ask
// proposes. Lines of no shape, and lines beside any other command, are
// refused with nothing stored.
func TestBeadAskHookTable(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "hooktable", key)
	ctx := context.Background()
	if err := y.st.PutDepot(ctx, store.Depot{Name: "web", Base: "origin/main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	f, err := store.ParseFlow("new -> review on done | new on failed\nreview -> merged on done | new on changes\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "web"
	if _, err := y.st.PutFlow(ctx, *f, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.SetFlowPointer(ctx, "web", "", "web", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.SetIdentity(ctx, "yardmaster", "linear", store.Identity{ID: "u-yardmaster"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Carry the table?",
		"--context", "the hook should say and make",
		"--run", "hook add linear --source linear --as yardmaster --map task:new=started",
		"--run-says", "action=opened event=issues -> done",
		"--run-makes", "action=opened event=issues -> task:new"); err != nil {
		t.Fatal(err)
	}
	askStdin := func(stdin string, args ...string) (string, error) {
		t.Helper()
		y.a.actor = "yardmaster"
		defer func() { y.a.actor = "jo" }()
		c := y.a.beadCmd()
		c.SetIn(strings.NewReader(stdin))
		return run(t, c, append([]string{"ask"}, args...)...)
	}
	if _, err := askStdin("Q: Carry the table again?\nC: the hook should say and make\nR: hook add linear --source linear --as yardmaster --map task:new=started\nS: action=opened event=issues -> done\nM: action=opened event=issues -> task:new\n", b.ID, "-"); err != nil {
		t.Fatalf("the ask on stdin: %v", err)
	}
	notes, err := y.st.Notes(ctx, b.ID)
	if err != nil || len(notes) != 2 {
		t.Fatalf("notes = %d, %v", len(notes), err)
	}
	for _, n := range notes {
		ask, err := store.ParseAsk(n)
		if err != nil || ask.Run == nil || ask.Run.HookTable == nil {
			t.Fatalf("note %d holds %+v, %v", n.Seq, ask.Run, err)
		}
		if !slices.Equal(ask.Run.HookTable.Says, []string{"action=opened event=issues -> done"}) ||
			!slices.Equal(ask.Run.HookTable.Makes, []string{"action=opened event=issues -> task:new"}) {
			t.Fatalf("note %d carries %+v", n.Seq, ask.Run.HookTable)
		}
		does := strings.Join(ask.Run.Does, "\n")
		for _, want := range []string{
			"it acts as the crew member yardmaster (now it acts as none).",
			"+action=opened event=issues -> done",
			"+action=opened event=issues -> task:new",
			"+task:new=started",
		} {
			if !strings.Contains(does, want) {
				t.Errorf("note %d says:\n%s\nwant %q", n.Seq, does, want)
			}
		}
	}
	for _, args := range [][]string{
		{"ask", b.ID, "Shapeless", "--context", "x", "--run", "hook add linear --source linear", "--run-says", "nonsense"},
		{"ask", b.ID, "Beside another command", "--context", "x", "--run", "settings set max_sessions 20", "--run-says", "action=opened event=issues -> done"},
		{"ask", b.ID, "Alone", "--context", "x", "--run-makes", "action=opened event=issues -> task:new"},
	} {
		if _, err := y.as(t, "yardmaster", args...); err == nil {
			t.Errorf("bead %v was taken", args)
		}
	}
	if notes, err := y.st.Notes(ctx, b.ID); err != nil || len(notes) != 2 {
		t.Fatalf("a refused ask left %d notes, %v", len(notes), err)
	}
}

func TestReadHookKeysDigitLeadingName(t *testing.T) {
	t.Parallel()
	const key, value = "_3JIRA_SIGNING_SECRET", "digit-leading-hook-secret"
	got, err := readHookKeys(&store.AskSecret{Hook: "3jira", Env: []string{key}}, strings.NewReader(key+"="+value+"\n"), nil)
	if err != nil || got[key] != value {
		t.Fatalf("readHookKeys = %v, %v", got, err)
	}
}

// bead ask --run "source add <file>" reads the declaration and its
// command files once and carries them on the ask; a commands-free
// approval adds the source, and one naming commands is recorded to be
// carried out.
func TestBeadAskRunSourceAdd(t *testing.T) {
	t.Parallel()
	t.Run("nested select", func(t *testing.T) {
		y, b := runYardCLI(t, "mac", airyKey(t))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"number":7,"head":{"ref":"main","sha":"abc","other":true},"base":{"repo":{"html_url":"https://repo.example.com","private":true}}}`)
		}))
		defer srv.Close()
		text := "name: nested\nbase: " + srv.URL + "\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me }, answer: { select: [number, head.ref, head.sha, base.repo.html_url, head.missing] } }\n"
		file := filepath.Join(t.TempDir(), "nested.yaml")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add the nested source?", "--context", "read selected fields", "--run", "source add "+file); err != nil {
			t.Fatal(err)
		}
		shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
		if err != nil || !strings.Contains(shown, "as flat keys (exact top-level keys win over traversal)") || !strings.Contains(shown, "base.repo.html_url") {
			t.Fatalf("the card must describe the selected paths: %v\n%s", err, shown)
		}
		// Approval must use the declaration shown, even after the file changes.
		if err := os.WriteFile(file, []byte(strings.Replace(text, "number, head.ref, head.sha, base.repo.html_url, head.missing", "head", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if src, err := y.st.GetSource(ctx, "nested"); err != nil || src.Text != text {
			t.Fatalf("approval changed the proposed selection: %+v, %v", src, err)
		}
		res, err := y.st.CallSource(ctx, store.SourceCall{Source: "nested", Call: "ping", Actor: "jo"})
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"base.repo.html_url":"https://repo.example.com","head.ref":"main","head.sha":"abc","number":7}`; string(res.Answer) != want {
			t.Fatalf("approved selection = %s, want %s", res.Answer, want)
		}
	})
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	dir := t.TempDir()
	phone := filepath.Join(dir, "phone.yaml")
	if err := os.WriteFile(phone, []byte("name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Add the phone source?",
		"--context", "the yard has no source that tells a user", "--run", "source add "+phone)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr source add " + phone + "\n"; out != want {
		t.Fatalf("bead ask --run source add printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"the yard says: source phone: its calls go to https://phone.example.com/v1",
		"the declaration of source phone, whole as carried:",
		"the operator can take it back: yardr source rm phone",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "source phone saved: 1 call under https://phone.example.com/v1") {
		t.Fatalf("the approval printed:\n%s", out)
	}
	if _, err := y.st.GetSource(context.Background(), "phone"); err != nil {
		t.Fatal(err)
	}

	wired := filepath.Join(dir, "wired.yaml")
	thread := filepath.Join(dir, "wired-thread")
	if err := os.WriteFile(thread, []byte("#!/bin/sh\n# thread\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	decl := "name: wired\nbase: https://wired.example.com/v1\ncredential: { env: WIRED_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\nthread:\n  reply: [wired-thread, reply]\n"
	// The program stands beside the declaration as a bare name.
	decl = strings.Replace(decl, "[wired-thread, reply]", "[wired-thread, reply]", 1)
	if err := os.WriteFile(wired, []byte(decl), 0o600); err != nil {
		t.Fatal(err)
	}
	// Beside wired.yaml the program is read as wired-thread.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add the wired source?",
		"--context", "it speaks in threads", "--run", "source add "+wired); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "3", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "approved, to be carried out") {
		t.Fatalf("the approval of one naming commands printed:\n%s", out)
	}
	if _, err := y.st.GetSource(context.Background(), "wired"); err != nil {
		t.Fatal(err)
	}

	// A source the yard has is replaced on a card that shows what changes,
	// strong in every form: with no terminal it is declined, at one the
	// source takes the new declaration and keeps what it had.
	ctx := context.Background()
	if _, err := y.st.SetSource(ctx, "phone", store.SourceEnvFile, "/keys/phone.env", "jo"); err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(string(mustRead(t, phone)), "https://phone.example.com/v1", "https://phone.example.org/v2", 1)
	if err := os.WriteFile(phone, []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Move the phone source?",
		"--context", "its host moved", "--run", "source add "+phone)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 5 on " + b.ID + " for jo: to approve, yardr source add " + phone + "\n"; out != want {
		t.Fatalf("bead ask --run source add for a replacement printed %q, want %q", out, want)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"WEIGHTY · code: brings a program the yard will run: the declaration of phone replaces the one that stands",
		"the yard says: it replaces one source and copies no command files",
		`the yard says: source phone base: "https://phone.example.com/v1" -> "https://phone.example.org/v2".`,
		"the declaration of source phone, whole as carried:",
		"only the operator can take it back: yardr bead ask <bead>",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	noTerm := y.a.beadCmd()
	noTerm.SetIn(strings.NewReader("5\n"))
	if _, err := run(t, noTerm, "answer", b.ID, "5", "--approve"); err == nil || !strings.Contains(err.Error(), "is weighty (code)") {
		t.Fatalf("approving a replacement with no terminal = %v", err)
	}
	if src, err := y.st.GetSource(ctx, "phone"); err != nil || strings.Contains(src.Text, "phone.example.org") {
		t.Fatalf("the refused approval replaced the source: %+v, %v", src, err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "5", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "source phone saved: 1 call under https://phone.example.org/v2") {
		t.Fatalf("the approval of a replacement printed:\n%s", out)
	}
	if src, err := y.st.GetSource(ctx, "phone"); err != nil || src.Text != moved || src.EnvFile != "/keys/phone.env" {
		t.Fatalf("the source after the approval = %+v, %v", src, err)
	}
	// A name yardr carries a source under is proposed as a file is: the ask
	// carries what yardr holds of it, its command file too, and the card
	// shows that declaration and file whole.
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Add the aiquokka limits source?",
		"--context", "Routes can then gate builders on token use.", "--run", "source add aiquokka")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 7 on " + b.ID + " for jo: to approve, yardr source add aiquokka\n"; out != want {
		t.Fatalf("bead ask --run source add of a name yardr carries printed %q, want %q", out, want)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"its limits command [aiquokka, {provider}, --no-refresh, --json] says what the subscription of agy as agy, claude as claude, codex as codex, copilot as copilot, grok as grok, kimi as kimi, muse as muse still carries.",
		"command file aiquokka: [aiquokka, {provider}, --no-refresh, --json] (limits.command",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, "7", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "approved, to be carried out") {
		t.Fatalf("the approval of aiquokka's source printed:\n%s", out)
	}
	carried, _, _ := source.Known(source.Aiquokka)
	if src, err := y.st.GetSource(ctx, "aiquokka"); err != nil || src.Text != string(carried) {
		t.Fatalf("the source the approval stored = %+v, %v; want the declaration yardr carries", src, err)
	}

	// Only the card gains the road: the crew member's own command is
	// refused as it was.
	y.a.actor = "yardmaster"
	defer func() { y.a.actor = "jo" }()
	if _, err := run(t, y.a.sourceCmd(), "add", phone); err == nil || !strings.Contains(err.Error(), "adding a source is the operator's (jo)") {
		t.Fatalf("source add of a replacement as yardmaster = %v", err)
	}
}

// bead ask --run "depot test <depot>" carries --run-test beside the ask,
// since --run quotes nothing; prime shows the card with the depot, the
// command now and the proposed one whole, and the weighed approval sets
// exactly that. A change between ask and approval makes it stale, and a
// crew member's depot add --test stays refused.
func TestBeadAskRunDepotTest(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	ctx := context.Background()
	if err := y.st.PutDepot(ctx, store.Depot{Name: "web", Path: "/srv/web", Base: "origin/main", Test: "make test"}, "jo"); err != nil {
		t.Fatal(err)
	}
	const proposed = `go test ./... && go vet ./... | tee 'out.log'`
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Change the test command?",
		"--context", "the depot learned to vet itself", "--run", "depot test web", "--run-test", proposed)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr depot test web\n"; out != want {
		t.Fatalf("bead ask --run depot test printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"the yard says: the test command of the depot web becomes " + proposed + " (now: make test).",
		"only the operator can take it back: yardr bead ask <bead>",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	// With no terminal the weighty approval is declined, not approved.
	noTerm := y.a.beadCmd()
	noTerm.SetIn(strings.NewReader("1\n"))
	if _, err := run(t, noTerm, "answer", b.ID, "1", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "is weighty (code)") {
		t.Fatalf("approving with no terminal = %v", err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "depot web: test: "+proposed) {
		t.Fatalf("the approval printed:\n%s", out)
	}
	if out, err := run(t, y.a.depotCmd(), "show", "web"); err != nil || !strings.Contains(out, "test:  "+proposed+"\n") {
		t.Fatalf("depot show = %q, %v", out, err)
	}

	// A change between ask and approval makes it stale; nothing runs.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Change it again?",
		"--context", "why", "--run", "depot test web", "--run-test", "just test"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.PutDepot(ctx, store.Depot{Name: "web", Path: "/srv/web", Base: "origin/main", Test: "make test"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "3", "--approve"); err == nil ||
		!strings.Contains(err.Error(), "was written when the test command of the depot web was another") {
		t.Fatalf("approving stale = %v", err)
	}
	if d, err := y.st.GetDepot(ctx, "web"); err != nil || d.Test != "make test" {
		t.Fatalf("the refused approval set %+v, %v", d, err)
	}

	// A depot add rides --run with its test beside it too: prime shows
	// the name, the fetch, the base and the test whole, and the weighed
	// approval records a carrying out the server clones from.
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Add the shed depot?",
		"--context", "the team has no shell", "--run", "depot add shed --clone file:///repos/shed.git", "--run-test", "sh .yardr/test")
	if err != nil {
		t.Fatal(err)
	}
	addSeq := strings.Fields(out)[1]
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"adds the depot shed (git): it clones file:///repos/shed.git",
		"its test command will be sh .yardr/test, whole.",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, addSeq, "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "approved, to be carried out") {
		t.Fatalf("the depot add approval printed:\n%s", out)
	}
	if _, err := y.st.GetDepot(ctx, "shed"); err == nil {
		t.Fatal("the approval recorded the depot itself: the clone is the server's carrying out")
	}

	// --run-test goes with --run "depot test <depot>", and that ask
	// carries its command in it.
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no --run", []string{"ask", b.ID, "x", "--context", "why", "--run-test", "make test"}, "--run-test is the command"},
		{"another --run", []string{"ask", b.ID, "x", "--context", "why", "--run", "peer allow airy --mail-limit 300", "--run-test", "make test"}, "--run-test is the command"},
		{"no --run-test", []string{"ask", b.ID, "x", "--context", "why", "--run", "depot test web"}, "carries its command beside the ask"},
	} {
		if _, err := y.as(t, "yardmaster", c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s = %v, want %q", c.name, err, c.want)
		}
	}

	// A crew member's depot add --test is still refused, as today.
	dir := t.TempDir()
	if err := y.st.PutDepot(ctx, store.Depot{Name: "docs", Path: dir, Kind: store.DepotDir, Test: "make test"}, "jo"); err != nil {
		t.Fatal(err)
	}
	y.a.actor = "yardmaster"
	defer func() { y.a.actor = "jo" }()
	if _, err := run(t, y.a.depotCmd(), "add", "docs", dir, "--kind", "dir", "--test", "other"); err == nil ||
		!strings.Contains(err.Error(), "only the operator (jo) may change a depot's test command; this is yardmaster") {
		t.Fatalf("depot add --test as yardmaster = %v", err)
	}
	// And a new depot in a terminal is the operator's too, by card or
	// not at all for a crew member.
	if _, err := run(t, y.a.depotCmd(), "add", "fresh", dir, "--kind", "dir"); err == nil ||
		!strings.Contains(err.Error(), "only the operator (jo) may add a depot; this is yardmaster") {
		t.Fatalf("depot add of a new depot as yardmaster = %v", err)
	}
}

func TestSourceAddCarriedReadBounds(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	commaPath := filepath.Join(dir, "bad,name.yaml")
	if err := os.WriteFile(commaPath, []byte("name: skipped\nbase: https://skipped.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if carried, err := sourceAddCarried("source add " + commaPath); err != nil || carried != nil {
		t.Fatalf("an invalid run command carried %v, %v", carried, err)
	}
	// A bracket is no reason to leave the file unread: the store takes it in
	// a word, and a path is read as it was typed.
	bracketPath := filepath.Join(dir, "added[1].yaml")
	if err := os.WriteFile(bracketPath, []byte("name: bracketed\nbase: https://bracketed.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if carried, err := sourceAddCarried("source add " + bracketPath); err != nil || len(carried) != 1 || carried[0].Name != "bracketed" {
		t.Fatalf("a path with brackets carried %v, %v", carried, err)
	}

	decl := filepath.Join(dir, "large.yaml")
	if err := os.WriteFile(decl, []byte(strings.Repeat("a", store.MaxRunSourceDeclaration+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceAddCarried("source add " + decl); err == nil || !strings.Contains(err.Error(), "8192 bytes") || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("an oversized declaration read = %v", err)
	}

	decl = filepath.Join(dir, "command.yaml")
	program := filepath.Join(dir, "script")
	if err := os.WriteFile(decl, []byte("name: large\nlimits:\n  command: [script, \"{provider}\"]\n  kinds: { kimi: kimi }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte(strings.Repeat("a", store.MaxRunSourceCommandFile+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceAddCarried("source add " + decl); err == nil || !strings.Contains(err.Error(), "8192 bytes") || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("an oversized command file read = %v", err)
	}
}

// A pack apply of a relative directory is sent absolute, against the
// directory the ask is typed in; anything else stands as typed.
func TestPackApplyAbsDir(t *testing.T) {
	t.Parallel()
	abs := func(rel string) string {
		t.Helper()
		out, err := filepath.Abs(rel)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, c := range []struct{ in, want string }{
		{"pack apply ./rel --depot web", "pack apply " + abs("./rel") + " --depot web"},
		{"pack apply packs/team --sha256 " + strings.Repeat("d", 64), "pack apply " + abs("packs/team") + " --sha256 " + strings.Repeat("d", 64)},
		{"yardr pack apply ../up", "yardr pack apply " + abs("../up")},
		{"pack apply .", "pack apply " + abs(".")},
		{"pack apply /abs/team --depot web", "pack apply /abs/team --depot web"},
		{"pack apply team", "pack apply team"},
		{"pack apply https://example.com/packs/team/", "pack apply https://example.com/packs/team/"},
		{"pack apply", "pack apply"},
		{"source add x/y.yaml", "source add x/y.yaml"},
		{"pack apply a,b", "pack apply a,b"},
	} {
		if got, err := packApplyAbsDir(c.in); err != nil || got != c.want {
			t.Errorf("packApplyAbsDir(%q) = %q, %v, want %q", c.in, got, err, c.want)
		}
	}
	// A leading line or connector word (after an optional yardr) becomes pack
	// before packApplyAbsDir runs, for both --run and --run-word.
	for _, c := range []struct{ in, want string }{
		{"yardr line apply starter --depot x", "yardr pack apply starter --depot x"},
		{"line apply ./rel --depot web", "pack apply " + abs("./rel") + " --depot web"},
		{"yardr connector apply ../up", "yardr pack apply " + abs("../up")},
		{"connector install linear", "pack install linear"},
		{"yardr linear apply x", "yardr linear apply x"},
		{"depot add line", "depot add line"},
	} {
		got, err := askRunCarried(c.in, nil, "", false, "", false, nil, nil, "", false, nil)
		if err != nil || len(got.Argv) != 1 || got.Argv[0] != c.want {
			t.Errorf("askRunCarried(%q) = %+v, %v, want %q", c.in, got, err, c.want)
		}
	}
	for _, c := range []struct{ in, want []string }{
		{[]string{"line", "apply", "starter", "--depot", "x"}, []string{"pack", "apply", "starter", "--depot", "x"}},
		{[]string{"yardr", "line", "apply", "starter", "--depot", "x"}, []string{"yardr", "pack", "apply", "starter", "--depot", "x"}},
		{[]string{"connector", "install", "linear"}, []string{"pack", "install", "linear"}},
		{[]string{"yardr", "connector", "list"}, []string{"yardr", "pack", "list"}},
		{[]string{"depot", "add", "line"}, []string{"depot", "add", "line"}},
	} {
		got, err := askRunCarried("", c.in, "", false, "", false, nil, nil, "", false, nil)
		if err != nil || !slices.Equal(got.General, c.want) {
			t.Errorf("askRunCarried words %v = %+v, %v, want %v", c.in, got, err, c.want)
		}
	}
}

// yardr bead ask --run "pack apply <name>" sends argv alone: the card is
// the server's own pack, shown by prime, and the approval is recorded
// to be carried out.
func TestBeadAskRunPackApply(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "mac", key)
	y.own.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		return &store.PackReading{Name: name, Kind: "source", Label: "embedded in yardr test",
			Sources: []store.AskSource{{Name: "phone", Text: "name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"}}}, nil
	})
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Add the phone source from its pack?",
		"--context", "the yard has no source that tells a user", "--run", "pack apply telegram")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr connector apply telegram\n"; out != want {
		t.Fatalf("bead ask --run pack apply printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"the yard says: connector telegram (embedded in yardr test), into the yard: it adds 1 source",
		"the yard says: source phone: its calls go to https://phone.example.com/v1",
		"the declaration of source phone, whole as carried:",
		"the operator can take it back: yardr source rm phone",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "approved, to be carried out") {
		t.Fatalf("the approval printed:\n%s", out)
	}
	if _, err := y.st.GetSource(context.Background(), "phone"); err == nil {
		t.Fatalf("a pack approval applied the pack in its write")
	}
	// A flag a card holds no word for is refused before anything is stored,
	// --yes over a plan that names no edited file is refused with the
	// words to propose without it, and a source pack's depot points to
	// its setup card.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply telegram --prune"); err == nil || !strings.Contains(err.Error(), "applying with --prune") {
		t.Fatalf("a refused flag: %v", err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply telegram --yes"); err == nil || !strings.Contains(err.Error(), "applying with --yes") {
		t.Fatalf("a --yes flag on a card: %v", err)
	}
	if err := y.st.PutDepot(context.Background(), store.Depot{Name: "web", Path: t.TempDir()}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply telegram --depot web"); err == nil || !strings.Contains(err.Error(), "the run ask connector setup telegram") {
		t.Fatalf("a source pack to a depot: %v", err)
	}
	// A directory inside a depot's main checkout is a card, shown by
	// prime with the digest the card pins.
	checkout := t.TempDir()
	dir := filepath.Join(checkout, "packs", "team")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := y.st.PutDepot(context.Background(), store.Depot{Name: "site", Path: checkout}, "jo"); err != nil {
		t.Fatal(err)
	}
	const teamDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	y.own.SetDirectoryPackReader(func(ctx context.Context, dir string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		return &store.PackReading{Name: "team", Kind: "git", Depot: depot, Mappings: mappings,
			Label: "directory " + dir + " in yardr test", Build: "test", Digest: teamDigest,
			Plan: &store.AskPlan{Objects: []store.AskPlanObject{{Kind: "file", Name: "roles/a.md", Action: "create",
				FileNewSHA: strings.Repeat("b", 64), Text: "role\n", Diff: "+role\n"}}}}, nil
	})
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Apply the team pack?", "--context", "why", "--run", "pack apply "+dir+" --depot site")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "to approve, yardr line apply "+dir+" --depot site") {
		t.Fatalf("bead ask --run pack apply <dir> printed %q", out)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"line team (directory " + resolved + " in yardr test), of kind git, into depot site",
		"digest sha256:" + teamDigest,
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	// A pack of the packs repository, named by its URL and pinned, is a
	// card, shown by prime with the URL whole and the digest the card
	// pins. Another host is refused at the ask, before any card.
	const repoOrigin = "https://repo.example.com/yardr-packs/main/"
	const repoURL = repoOrigin + "phone/"
	const repoDigest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	y.own.SetPackFetcher(func(ctx context.Context, from, digest string) (store.PackReader, error) {
		if from != repoURL {
			return nil, fmt.Errorf("%s is not in the packs repository (%s): a card applies a pack of that repository alone, written as %s<name>/", from, repoOrigin, repoOrigin)
		}
		if digest != repoDigest {
			return nil, fmt.Errorf("pack phone is not the one pinned: the pin is sha256:%s, the pack read has sha256:%s; nothing was changed", digest, repoDigest)
		}
		return func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
			return &store.PackReading{Name: "phone", Kind: "source", Label: from, Build: "test", Digest: digest,
				Sources: []store.AskSource{{Name: "phone", Text: "name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"}}}, nil
		}, nil
	})
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Apply the phone pack?", "--context", "why", "--run", "pack apply "+repoURL+" --sha256 "+repoDigest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "to approve, yardr connector apply "+repoURL+" --sha256 "+repoDigest) {
		t.Fatalf("bead ask --run pack apply <url> printed %q", out)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"connector phone (" + repoURL + "), digest sha256:" + repoDigest + ", into the yard",
		"source phone: its calls go to https://phone.example.com/v1",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply https://evil.example.com/phone/ --sha256 "+repoDigest); err == nil || !strings.Contains(err.Error(), "is not in the packs repository") {
		t.Fatalf("another host: %v", err)
	}
	// Outside every checkout, an unpinned URL, and relative: the
	// relative word reaches the yard absolute, against where the ask is
	// typed, and is refused by its place there.
	outside := filepath.Join(t.TempDir(), "team")
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply "+outside); err == nil || !strings.Contains(err.Error(), "not inside a registered depot's main checkout") {
		t.Fatalf("a directory outside every checkout: %v", err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply https://example.com/packs/team/"); err == nil || !strings.Contains(err.Error(), "a URL is applied pinned: name its digest") {
		t.Fatalf("a URL: %v", err)
	}
	relAbs, err := filepath.Abs(filepath.Join("rel", "team"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Apply it?", "--context", "why", "--run", "pack apply rel/team"); err == nil || !strings.Contains(err.Error(), relAbs+": "+relAbs+" is not inside") {
		t.Fatalf("a relative directory: %v", err)
	}
	// Proposing with line or connector words stores pack words and shows the
	// noun of what the pack is, and the same words as --run-word are refused as
	// having their own card.
	if err := y.st.PutDepot(context.Background(), store.Depot{Name: "x", Path: t.TempDir()}, "jo"); err != nil {
		t.Fatal(err)
	}
	y.own.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		if name == "telegram" {
			return &store.PackReading{Name: name, Kind: "source", Label: "embedded in yardr test", Build: "test",
				Sources: []store.AskSource{{Name: "phone", Text: "name: phone\nbase: https://phone.example.com/v1\ncredential: { env: PHONE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"}}}, nil
		}
		return &store.PackReading{Name: name, Kind: "git", Depot: depot, Mappings: mappings,
			Label: "embedded in yardr test", Build: "test",
			Plan: &store.AskPlan{Objects: []store.AskPlanObject{{Kind: "file", Name: "roles/a.md", Action: "create",
				FileNewSHA: strings.Repeat("b", 64), Text: "role\n", Diff: "+role\n"}}}}, nil
	})
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Apply starter line?", "--context", "why", "--run", "yardr line apply starter --depot x")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "to approve, yardr line apply starter --depot x\n") {
		t.Fatalf("bead ask --run 'yardr line apply ...' printed %q", out)
	}
	q, err := y.st.UserAsks(context.Background(), "jo", "jo")
	if err != nil {
		t.Fatal(err)
	}
	last := q.Open[len(q.Open)-1]
	if last.Run == nil || last.Run.Command != "yardr line apply starter --depot x" {
		t.Fatalf("stored card command = %+v, want yardr line apply starter --depot x", last.Run)
	}
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Apply telegram connector?", "--context", "why", "--run", "yardr connector apply telegram")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "to approve, yardr connector apply telegram\n") {
		t.Fatalf("bead ask --run 'yardr connector apply ...' printed %q", out)
	}
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{"line", "apply", "starter", "--depot", "x"}, "applying a line or connector changes many things at once"},
		{[]string{"yardr", "line", "apply", "starter", "--depot", "x"}, "applying a line or connector changes many things at once"},
		{[]string{"connector", "apply", "telegram"}, "applying a line or connector changes many things at once"},
		{[]string{"connector", "install", "telegram"}, "has its own card"},
		{[]string{"yardr", "line", "install", "telegram"}, "has its own card"},
	} {
		args := []string{"ask", b.ID, "Run it?", "--context", "why"}
		for _, w := range c.words {
			args = append(args, "--run-word", w)
		}
		if _, err := y.as(t, "yardmaster", args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--run-word %v: got %v, want %q", c.words, err, c.want)
		}
	}
	// A general card for a line's tool install normalizes to pack install so
	// the server's tool-install detector and generalCommandNamed see pack.
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Install ffmpeg?", "--context", "why",
		"--run-word", "line", "--run-word", "install", "--run-word", "design",
		"--run-word", "--tool", "--run-word", "ffmpeg", "--run-word", "--", "--run-word", "echo", "--run-word", "hi")
	if err != nil {
		t.Fatalf("general card with line install --tool: %v", err)
	}
	if !strings.Contains(out, "to approve, yardr pack install design --tool ffmpeg -- echo hi\n") {
		t.Fatalf("general card printed %q", out)
	}
}
