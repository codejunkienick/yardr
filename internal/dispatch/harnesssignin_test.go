package dispatch_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// signInYard is a yard with an operator, op, no crew and a stand-in leader,
// where Claude Code and Codex are installed on the machine (their programs
// on PATH, as ProviderStep looks for them) and for the daemon. step calls
// ProviderStep sign_in on the yard's socket as op, and answers its result
// or its refusal.
func signInYard(t *testing.T) (store.API, *dispatch.Dispatcher, *standInLeader, func(kind string) (bead string, ask uint64, refusal string)) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755))
	}
	// Their programs here alone: the machine's own may be on its PATH.
	t.Setenv("PATH", bin)
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	_, err := s.AddUser(ctx, "op", "op")
	must(t, err)
	must(t, s.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	l := &standInLeader{s: s}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{}, PromptSettle: -1, PromptWait: -1,
		LeadLogin: l.lead, HarnessInstalled: func(kind string) bool { return kind == "claude" || kind == "codex" }}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(d) })
	h := rpc.Handler(own, nil)
	step := func(kind string) (string, uint64, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"kind": kind, "step": "sign_in", "actor": "op"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/call/ProviderStep", strings.NewReader(string(body))))
		var reply struct {
			Result *struct {
				Bead string `json:"bead"`
				Ask  uint64 `json:"ask"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &reply))
		if reply.Error != nil {
			return "", 0, reply.Error.Message
		}
		if reply.Result == nil {
			t.Fatalf("ProviderStep sign_in %s answered %s", kind, w.Body)
		}
		return reply.Result.Bead, reply.Result.Ask, ""
	}
	return s, d, l, step
}

// loginSteps are the steps of the login_led events on bead, in order.
func loginSteps(t *testing.T, s store.API, bead string) []string {
	t.Helper()
	evs, err := s.Events(context.Background(), bead, 200)
	must(t, err)
	var out []string
	for _, e := range evs {
		if e.Kind == "login_led" {
			out = append(out, e.Data["step"].(string))
		}
	}
	return out
}

// optionOf is the number of the option of a labelled label, or 0.
func optionOf(a store.ResolvedAsk, label string) int {
	return slices.IndexFunc(a.Ask.Options, func(o store.AskOption) bool { return o.Label == label }) + 1
}

// No crew member runs Codex, so none sits at its login screen to be asked
// for: the operator signs it in from Providers. ProviderStep sign_in files
// the yard's own ask on the providers journal with Codex's ways alone; the
// daemon takes it up, and picking ChatGPT leads Codex's device-code login
// there: the code on a card of its own from the server's memory, then the
// check. A second call while the sign-in is open hands out its ask and files
// nothing. The code is in no note and no event.
func TestProvidersSignsInAKindNothingRuns(t *testing.T) {
	const code = "WXYZ-9876"
	s, d, l, step := signInYard(t)
	ctx := context.Background()
	l.code, l.typed = code, make(chan struct{})

	bead, seq, refusal := step("codex")
	if refusal != "" || bead != "yard-providers" {
		t.Fatalf("ProviderStep sign_in codex = %s %d %q, want an ask on yard-providers", bead, seq, refusal)
	}
	pick := openAsksOn(t, s, bead)
	if len(pick) != 1 || pick[0].Note.Seq != seq || pick[0].Note.Author != "yard" || pick[0].Ask.To != "op" ||
		pick[0].Ask.Question != "How should Codex sign in?" {
		t.Fatalf("the sign-in ask is %+v", pick)
	}
	var labels []string
	for _, o := range pick[0].Ask.Options {
		labels = append(labels, o.Label)
	}
	// The yard adds You decide to every ask: the daemon reads it as the first.
	if labels[0] != "ChatGPT" || labels[len(labels)-2] != "API key" || slices.ContainsFunc(labels, func(l string) bool { return strings.Contains(l, "Claude") }) {
		t.Fatalf("the sign-in ask offers %q, want Codex's ways alone", labels)
	}
	if again, n, _ := step("codex"); again != bead || n != seq {
		t.Fatalf("a second sign_in = %s %d, want the open ask %d", again, n, seq)
	}
	for range 2 {
		must(t, d.Reconcile(ctx))
	}
	if l.count() != 0 || len(openAsksOn(t, s, bead)) != 1 {
		t.Fatalf("before the answer: %d leaders, %d open asks", l.count(), len(openAsksOn(t, s, bead)))
	}

	must(t, s.AnswerAsk(ctx, bead, seq, optionOf(pick[0], "ChatGPT"), "", "op", false, nil, 0))
	passUntil(t, d, "the code card on the providers journal", func() bool {
		a := openAsksOn(t, s, bead)
		return len(a) == 1 && a[0].Ask.ShowsCode
	})
	card := openAsksOn(t, s, bead)[0]
	if card.Ask.Secret != nil || card.Ask.To != "op" || strings.Contains(strings.Join(append(card.Ask.Context, card.Ask.Question), "\n"), code) {
		t.Errorf("the code card is %+v", card.Ask)
	}
	if got := codeShown(t, s, bead, card.Note.Seq); got != code {
		t.Errorf("LoginCode = %q, want %q", got, code)
	}
	if again, n, _ := step("codex"); again != bead || n != card.Note.Seq {
		t.Errorf("sign_in while the code waits = %s %d, want the code card %d", again, n, card.Note.Seq)
	}
	close(l.typed)
	passUntil(t, d, "the check", func() bool {
		a := openAsksOn(t, s, bead)
		return len(a) == 1 && !a[0].Ask.ShowsCode
	})
	must(t, s.AnswerAsk(ctx, bead, openAsksOn(t, s, bead)[0].Note.Seq, 2, "", "op", false, nil, 0))
	passUntil(t, d, "the sign-in told as made", func() bool {
		steps := loginSteps(t, s, bead)
		return len(steps) > 0 && steps[len(steps)-1] == "logged_in"
	})
	if got := loginSteps(t, s, bead); !slices.Equal(got, []string{"asked", "started", "logged_in"}) {
		t.Errorf("login_led steps on the providers journal = %q", got)
	}
	if l.count() != 1 || l.chosen[0] != "ChatGPT" {
		t.Errorf("leaders %d, chose %q", l.count(), l.chosen)
	}
	b, err := s.GetBead(ctx, bead)
	must(t, err)
	if m := b.Metadata[store.JournalLoginAskKey("codex")]; m != nil {
		t.Errorf("the sign-in's mark is left on the journal: %v", m)
	}

	notes, err := s.Notes(ctx, bead)
	must(t, err)
	for _, n := range notes {
		if strings.Contains(n.Text, code) {
			t.Errorf("note %d holds the code", n.Seq)
		}
	}
	evs, err := s.EventsSince(ctx, 0, 10000)
	must(t, err)
	for _, e := range evs {
		if b, _ := json.Marshal(e); strings.Contains(string(b), code) {
			t.Errorf("event %s holds the code: %s", e.Kind, b)
		}
	}
	// Signed in, a new sign_in asks afresh.
	if _, n, _ := step("codex"); n <= seq {
		t.Errorf("sign_in after the login = %d, want a new ask", n)
	}
}

// Picking API key on the sign-in from Providers asks for the key as the
// crew's lead does, with no crew member named: giving it writes the
// operator's key file of the kind, and the sign-in is made with no leader.
func TestProvidersSignsInByAPIKey(t *testing.T) {
	s, d, l, step := signInYard(t)
	ctx := context.Background()
	bead, seq, refusal := step("codex")
	if refusal != "" {
		t.Fatal(refusal)
	}
	passUntil(t, d, "the sign-in taken up", func() bool { return len(openAsksOn(t, s, bead)) == 1 })
	must(t, s.AnswerAsk(ctx, bead, seq, optionOf(openAsksOn(t, s, bead)[0], "API key"), "", "op", false, nil, 0))
	passUntil(t, d, "the key ask", func() bool {
		a := openAsksOn(t, s, bead)
		return len(a) == 1 && a[0].Ask.Secret != nil
	})
	key := openAsksOn(t, s, bead)[0]
	if key.Ask.Secret.Harness != "codex" || key.Ask.Secret.Crew != "" || strings.Join(key.Ask.Secret.Env, ",") != "CODEX_API_KEY" {
		t.Fatalf("the key ask asks for %+v", key.Ask.Secret)
	}
	const value = "sk-codex-k3y"
	keyed, err := s.GiveSecret(ctx, bead, key.Note.Seq, map[string]string{"CODEX_API_KEY": value}, "op", true)
	must(t, err)
	if !strings.HasSuffix(keyed.File, "/"+store.HarnessDir+"/codex/op.env") {
		t.Fatalf("the key went to %s", keyed.File)
	}
	if b, err := os.ReadFile(keyed.File); err != nil || string(b) != "CODEX_API_KEY="+value+"\n" {
		t.Fatalf("the key file holds %q, %v", b, err)
	}
	passUntil(t, d, "the sign-in told as made", func() bool {
		steps := loginSteps(t, s, bead)
		return len(steps) > 0 && steps[len(steps)-1] == "logged_in"
	})
	if l.count() != 0 {
		t.Errorf("a leader ran for a key")
	}
}

// A crew member sits at Claude Code's login screen and the yard leads its
// login already: sign_in of Claude Code hands out that lead's ask, on the
// crew member's journal, and starts no second. A kind not installed, one
// with no way to sign in, or one unknown, is refused, and nothing is filed.
func TestProvidersSignInJoinsTheSeatsLead(t *testing.T) {
	s, d, _, step := signInYard(t)
	ctx := context.Background()
	f := &crewRunner{yard: s, status: map[string]string{}, login: "Select login method:", input: "1. Claude account with subscription"}
	d.Runners["fake"] = f
	_, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "fake", Config: map[string]any{"kind": "claude"}}, "op")
	must(t, err)
	passUntil(t, d, "the yardmaster's login asked", func() bool { return len(openAsks(t, s)) == 1 })
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	bead, seq, refusal := step("claude")
	if refusal != "" || bead != r.Journal || seq != openAsks(t, s)[0].Note.Seq {
		t.Fatalf("sign_in claude while the yardmaster's login is led = %s %d %q, want its ask on %s", bead, seq, refusal, r.Journal)
	}
	if _, err := s.GetBead(ctx, "yard-providers"); err == nil {
		t.Errorf("a second sign-in was asked on the providers journal")
	}

	must(t, os.Remove(filepath.Join(os.Getenv("PATH"), "codex")))
	if _, _, refusal := step("codex"); !strings.Contains(refusal, "Codex is not installed on the yard's machine") {
		t.Errorf("sign_in of a kind not installed = %q", refusal)
	}
	must(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "kimi"), []byte("#!/bin/sh\n"), 0o755))
	if _, _, refusal := step("kimi"); !strings.Contains(refusal, "Kimi has no sign-in the yard can lead") {
		t.Errorf("sign_in of a kind with no way = %q", refusal)
	}
	if _, _, refusal := step("nosuch"); !strings.Contains(refusal, `unknown harness kind "nosuch"`) {
		t.Errorf("sign_in of an unknown kind = %q", refusal)
	}
	if _, err := s.GetBead(ctx, "yard-providers"); err == nil {
		t.Errorf("a refused sign_in made the providers journal")
	}
}

// An agent can set journal metadata, but pointing it at another ask the yard
// wrote must not make that ask a login lead or make ProviderStep return it.
func TestProvidersSignInIgnoresAnUnrelatedYardAskInItsMark(t *testing.T) {
	s, d, l, step := signInYard(t)
	ctx := context.Background()
	journal, err := s.CreateBead(ctx, store.NewBead{ID: "yard-providers", Title: "Provider steps", Type: store.TypeJournal, Stage: "journal"}, "yard")
	must(t, err)
	fake, err := s.AddAsk(ctx, journal.ID, store.Ask{Question: "An unrelated question", To: "op", Context: []string{"This is another provider card."}}, "yard")
	must(t, err)
	mark := map[string]any{"journal": journal.ID, "ask": fake, "step": "pick", "kind": "codex"}
	_, err = s.UpdateBead(ctx, journal.ID, store.BeadPatch{Metadata: map[string]any{store.JournalLoginAskKey("codex"): mark}}, store.Expect{}, "agent")
	must(t, err)

	bead, ask, refusal := step("codex")
	if refusal != "" || bead != journal.ID || ask == fake {
		t.Fatalf("ProviderStep sign_in with a planted mark = %s %d %q, want a new sign-in ask", bead, ask, refusal)
	}
	if got := openAsksOn(t, s, bead); len(got) != 2 || got[1].Ask.Question != "How should Codex sign in?" {
		t.Fatalf("the journal asks are %+v", got)
	}

	_, err = s.UpdateBead(ctx, journal.ID, store.BeadPatch{Metadata: map[string]any{store.JournalLoginAskKey("codex"): mark}}, store.Expect{}, "agent")
	must(t, err)
	must(t, d.Reconcile(ctx))
	if l.count() != 0 {
		t.Fatalf("an unrelated yard ask started %d login leaders", l.count())
	}
	b, err := s.GetBead(ctx, journal.ID)
	must(t, err)
	if b.Metadata[store.JournalLoginAskKey("codex")] != nil {
		t.Errorf("the planted journal mark remains: %v", b.Metadata[store.JournalLoginAskKey("codex")])
	}
}

// An answer stays answered after its sign-in is made: an agent that points
// the journal's mark back at that used pick ask makes the daemon lead no
// second login from it, and ProviderStep hand out no used ask.
func TestProvidersSignInIgnoresAUsedAskInItsMark(t *testing.T) {
	s, d, l, step := signInYard(t)
	ctx := context.Background()
	bead, pick, refusal := step("codex")
	if refusal != "" {
		t.Fatal(refusal)
	}
	passUntil(t, d, "the sign-in taken up", func() bool { return len(openAsksOn(t, s, bead)) == 1 })
	must(t, s.AnswerAsk(ctx, bead, pick, optionOf(openAsksOn(t, s, bead)[0], "API key"), "", "op", false, nil, 0))
	passUntil(t, d, "the key ask", func() bool { return len(openAsksOn(t, s, bead)) == 1 })
	_, err := s.GiveSecret(ctx, bead, openAsksOn(t, s, bead)[0].Note.Seq, map[string]string{"CODEX_API_KEY": "sk-codex-k3y"}, "op", true)
	must(t, err)
	passUntil(t, d, "the sign-in told as made", func() bool {
		steps := loginSteps(t, s, bead)
		return len(steps) > 0 && steps[len(steps)-1] == "logged_in"
	})

	mark := map[string]any{"journal": bead, "ask": pick, "step": "pick", "kind": "codex"}
	_, err = s.UpdateBead(ctx, bead, store.BeadPatch{Metadata: map[string]any{store.JournalLoginAskKey("codex"): mark}}, store.Expect{}, "agent")
	must(t, err)
	for range 2 {
		must(t, d.Reconcile(ctx))
	}
	if a := openAsksOn(t, s, bead); len(a) != 0 || l.count() != 0 {
		t.Fatalf("a used pick in the mark led a login again: %d leaders, open asks %+v", l.count(), a)
	}
	if b, err := s.GetBead(ctx, bead); err != nil || b.Metadata[store.JournalLoginAskKey("codex")] != nil {
		t.Errorf("the planted mark remains: %v, %v", b.Metadata[store.JournalLoginAskKey("codex")], err)
	}
	_, err = s.UpdateBead(ctx, bead, store.BeadPatch{Metadata: map[string]any{store.JournalLoginAskKey("codex"): mark}}, store.Expect{}, "agent")
	must(t, err)
	if _, n, _ := step("codex"); n <= pick {
		t.Errorf("sign_in with a used ask in the mark = %d, want a new ask", n)
	}
}
