package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/web"
)

type flowUnavailableStore struct{ store.API }

func (s flowUnavailableStore) NextStages(context.Context, string) (*store.NextStages, error) {
	return nil, errors.New("flow is unavailable")
}

// answerBarrier waits until both form submissions reach the store, so the
// test exercises two requests that passed the handler's read-side check
// before either writes.
type answerBarrier struct {
	store.API
	mu    sync.Mutex
	count int
	ready chan struct{}
}

func (s *answerBarrier) AddAnswerExpected(ctx context.Context, id string, answer store.Answer, actor, revision string) error {
	s.mu.Lock()
	s.count++
	if s.count == 2 {
		close(s.ready)
	}
	ready := s.ready
	s.mu.Unlock()
	<-ready
	return s.API.AddAnswerExpected(ctx, id, answer, actor, revision)
}

// actYard is a yard with the user jo, a depot, and a bead carrying an open
// ask to jo. It answers the bead and the ask's seq.
func actYard(t *testing.T, f *fixture, ask store.Ask) (*store.Bead, uint64) {
	t.Helper()
	ctx := context.Background()
	must(t, func() error { _, err := f.st.AddUser(ctx, "jo", "jo"); return err }())
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	ask.To = "jo"
	seq, err := f.st.AddAsk(ctx, b.ID, ask, "yardmaster")
	must(t, err)
	return b, seq
}

// actYard2 is actYard for one more bead of a yard that has its user and its
// depot already: a bead of the title with the ask, put to jo.
func actYard2(t *testing.T, f *fixture, title string, ask store.Ask) (*store.Bead, uint64) {
	t.Helper()
	ctx := context.Background()
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: title, Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	ask.To = "jo"
	if len(ask.Context) == 0 {
		ask.Context = []string{"A question."}
	}
	seq, err := f.st.AddAsk(ctx, b.ID, ask, "yardmaster")
	must(t, err)
	return b, seq
}

// formPosted is what a browser posts from an ask card's form (answerForm)
// when the person types the words of typed into its fields, ticks the options
// choose names where it is not "" (one number, or a list of them for the
// boxes of an ask that takes several: "1,3"), and presses button: the form's
// hidden inputs, its text fields, the radio or the boxes of the options that
// stand checked and the button's own name and value. The options chosen ride
// along with every button of the form, Put aside and Decline included, so a
// post made from it is the post a real page makes.
func formPosted(t *testing.T, form string, typed url.Values, choose string, button map[string]string) url.Values {
	t.Helper()
	out := url.Values{}
	for _, in := range startTags(form, "input") {
		name := in["name"]
		if _, off := in["disabled"]; off || name == "" {
			continue
		}
		switch strings.ToLower(in["type"]) {
		case "hidden":
			out.Add(name, in["value"])
		case "radio", "checkbox":
			_, checked := in["checked"]
			if choose != "" {
				checked = slices.Contains(strings.Split(choose, ","), in["value"])
			}
			if checked {
				out.Add(name, in["value"])
			}
		case "text", "":
			out.Add(name, typed.Get(name))
		}
	}
	if name := button["name"]; name != "" {
		out.Add(name, button["value"])
	}
	return out
}

// buttonWhere is the attributes of the first button of the form that match.
func buttonWhere(t *testing.T, form string, match func(map[string]string) bool) map[string]string {
	t.Helper()
	for _, a := range startTags(form, "button") {
		if match(a) {
			return a
		}
	}
	t.Fatalf("the form has no such button:\n%s", form)
	return nil
}

// isAnswer matches the card's one answer button, and valued the button that
// posts the action it names.
func isAnswer(a map[string]string) bool { return strings.Contains(a["class"], "wv-btn--primary") }
func valued(action string) func(map[string]string) bool {
	return func(a map[string]string) bool { return a["name"] == "action" && a["value"] == action }
}

// actFlow gives the depot a flow with a decide stage a manual group works,
// so the bead waits for the view's user as `yardr review` walks it.
func actFlow(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	must(t, f.st.PutGroup(ctx, store.Group{Name: "decisions", Runner: "manual", Members: []string{"jo"}}, "jo"))
	fl, err := store.ParseFlow("new -> decide\ndecide -> merged on done | new on changes\nmerged terminal\n")
	must(t, err)
	fl.Name = "code"
	_, err = f.st.PutFlow(ctx, *fl, "jo")
	must(t, err)
	must(t, f.st.SetFlowPointer(ctx, "home", "", "code", "jo"))
	_, err = f.st.AddRoute(ctx, store.Route{Stage: "decide", Group: "decisions"}, "jo")
	must(t, err)
}

// revOf reads the bead's revision for a form.
func revOf(t *testing.T, f *fixture, id string) string {
	t.Helper()
	b, err := f.st.GetBead(context.Background(), id)
	must(t, err)
	return b.Revision
}

const secretActSource = "name: crm\nbase: https://crm.example.com/api\ncredential: { env: CRM_TOKEN }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n"

// secretActYard is a yard with the depot home and the source crm, acting as
// its operator mckean, with a bead carrying an open secret ask to mckean.
// It answers the bead and the ask's seq.
func secretActYard(t *testing.T) (*fixture, *store.Bead, uint64) {
	t.Helper()
	f, _ := talkFixture(t, "mckean")
	ctx := context.Background()
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "mckean"))
	must(t, f.st.SetSetting(ctx, "operator", "mckean", "mckean"))
	_, err := f.st.PutSource(ctx, "crm.yaml", secretActSource, "mckean")
	must(t, err)
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: "the key", Stage: "new", Depot: "home"}, "mckean")
	must(t, err)
	seq, err := f.st.AddAsk(ctx, b.ID, store.Ask{Question: "The API key for the CRM", To: "mckean",
		Context: []string{"Create one in its settings."}, Secret: &store.AskSecret{Source: "crm"}}, "yardmaster")
	must(t, err)
	return f, b, seq
}

const mappingActSource = `name: talk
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

// mappingActYard is a yard with the users mckean and ada, the depot home
// and the identity-hearing source talk, acting as its operator mckean,
// holding a mapping card for a sender no user maps. A mapping ask is the
// yard's own, so the card is written through the owning store, as
// ownedFixture's tests do. It answers the card bead and the ask's seq.
func mappingActYard(t *testing.T) (*fixture, *store.Bead, uint64) {
	t.Helper()
	api, own := storetest.NewOwned(t)
	home := filepath.Join(t.TempDir(), ".depot")
	srv, err := web.NewServer(api, home, nil)
	must(t, err)
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f := &fixture{t: t, client: testClient(t), st: api, ts: ts, home: home}
	f.signIn(srv, srv.ActAs("mckean"))
	ctx := context.Background()
	must(t, func() error { _, err := f.st.AddUser(ctx, "mckean", "mckean"); return err }())
	must(t, func() error { _, err := f.st.AddUser(ctx, "ada", "ada"); return err }())
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "mckean"))
	must(t, f.st.SetSetting(ctx, "operator", "mckean", "mckean"))
	_, err = f.st.PutSource(ctx, "talk.yaml", mappingActSource, "mckean")
	must(t, err)
	created, err := own.ClaimIdentity(ctx, "talk", "U777", "C1", "hi")
	must(t, err)
	if !created {
		t.Fatal("ClaimIdentity offered no card")
	}
	if _, err := own.HoldIdentity(ctx, "talk", "talk", "U777", "C1", map[string]any{"text": "held-body-marker"}, []byte("held-body-marker"), nil); err != nil {
		t.Fatal(err)
	}
	q, err := f.st.UserAsks(ctx, "mckean", "mckean")
	must(t, err)
	for _, o := range q.Open {
		if o.Identity != nil && o.Identity.Sender == "U777" {
			b, err := f.st.GetBead(ctx, o.Bead)
			must(t, err)
			return f, b, o.Ask
		}
	}
	t.Fatal("mckean's queue holds no card for U777")
	return nil, nil, 0
}

// An asked bead's page, with --as, answers with one button that names the
// option chosen, the recommended one at first, and Send as a note for words,
// Put aside and Decline. Without --as it shows no form.
func TestBeadAskButtons(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	r := f.get("/beads/" + b.ID)
	for _, want := range append([]string{
		`<p class="wv-ask__head"><span class="wv-dot wv-dot--wait"></span><span>yardmaster asks you</span><span class="wv-ask__age">ask ` + strconv.FormatUint(seq, 10) + ` · `,
		`<h2 class="wv-ask__q">Move the links now?</h2>`,
		"The links file declares the new source.",
		`<form class="wv-ask__form" method="post" action="/beads/` + b.ID + `" hx-post="/beads/` + b.ID + `" hx-push-url="false">`,
		`<input type="hidden" name="rev" value="`,
		`<input type="hidden" name="ask" value="` + strconv.FormatUint(seq, 10) + `">`,
		// The options are a choice, the recommended one chosen and marked
		// inside its frame, and the yard's own last pick, the shape a card
		// stored before yardr-17bj keeps, a plain one, since the
		// recommendation is another option's. One button answers the
		// chosen one and names it.
		`<div class="wv-ask__row wv-ask__row--opts">`,
		answerButton("Answer: 1 · Move them now"),
		pickWords,
		sendButton,
		putAsideButton,
		declineButton,
	}, pickOptions(b.ID, seq)...) {
		if !strings.Contains(r.body, want) {
			t.Errorf("the page lacks %q:\n%s", want, r.body)
		}
	}
	// The bead's page is the card's about line: the card names no bead. The
	// page is the person's, and a card says who asks, so the cards have no
	// heading and stand directly under the head.
	if strings.Contains(r.body, `class="wv-ask__about"`) {
		t.Errorf("the card on its bead's page names its bead again:\n%s", r.body)
	}
	if strings.Contains(r.body, "asks for") || !strings.Contains(squash(r.body), `</header><article class="wv-ask" id="ask-`+b.ID+`-`+strconv.FormatUint(seq, 10)+`">`) {
		t.Errorf("the card has a heading, or does not stand under the head:\n%s", r.body)
	}
	// The script keeps the answer button's words with the choice, by the
	// hooks the card draws (data-answer on each radio, data-idle on the
	// button), at load, at each change and after each swap.
	js := string(readAsset(t, "yard.js"))
	for _, want := range []string{`button[data-idle]`, `input[name="option"]:checked`, `dataset.answer`, `dataset.idle`, `"change"`, `"htmx:afterSwap", syncAnswers`} {
		if !strings.Contains(js, want) {
			t.Errorf("yard.js does not keep the answer button with the choice: no %s", want)
		}
	}
	// A routine card carries no weight and no decline path, and no option
	// answers by itself: each is a radio, and the one button posts it.
	for _, foreign := range []string{`class="wv-ask__weight"`, "WEIGHTY", "no gate", "Recommends", "Recommended:", `<button class="wv-opt`, `class="wv-rec"`, ">Later<", ">Send<"} {
		if strings.Contains(r.body, foreign) {
			t.Errorf("the routine card shows %q:\n%s", foreign, r.body)
		}
	}
	// yardmaster is no crew member and no user of this yard, so the card
	// carries no Ask about this: there is no conversation to open.
	if strings.Contains(r.body, "Ask about this") {
		t.Errorf("the card links Ask about this at an asker nobody can write to:\n%s", r.body)
	}
	// Enter in the words field presses the form's default button, so a person
	// who types words and hits Enter posts what that button names. That is
	// Send as a note's post: the words as a note, and no option answered,
	// though the recommended one stands chosen and rides along with it.
	words := "Please leave the ask open while I check one more thing."
	form := answerForm(t, r.body)
	enter := defaultButton(form)
	if enter["name"] != "action" || enter["value"] != "send" {
		t.Fatalf("Enter in the words field presses %v, want Send as a note's action", enter)
	}
	pressed := formPosted(t, form, url.Values{"words": {words}}, "", enter)
	if pressed.Get("option") != "1" || pressed.Get("action") != "send" || pressed.Get("words") != words {
		t.Fatalf("Enter posts %v, want the chosen option 1 riding along with send and the words", pressed)
	}
	if sent := f.postForm("/beads/"+b.ID, pressed, "Origin", f.ts.URL); sent.status != http.StatusSeeOther {
		t.Fatalf("sending words as a note: status %d, want 303:\n%s", sent.status, sent.body)
	}
	notes, err := f.st.Notes(context.Background(), b.ID)
	must(t, err)
	if len(notes) == 0 || notes[len(notes)-1].Author != "jo" || notes[len(notes)-1].Text != words {
		t.Fatalf("sent note %+v, want jo's note %q", notes, words)
	}
	// The page still names the question after an answer, in its notes, so the
	// store says whether the ask is open.
	v, err := f.st.Bead(context.Background(), b.ID, "jo")
	must(t, err)
	if len(v.Asks) != 1 || v.Asks[0].State != "open" {
		t.Fatalf("after the words were sent the asks are %+v, want one, open", v.Asks)
	}
	if page := f.get("/beads/" + b.ID).body; !strings.Contains(page, "Move the links now?") {
		t.Fatalf("sending words as a note closed the ask:\n%s", page)
	}
	if empty := f.postForm("/beads/"+b.ID, url.Values{
		"rev":    {revOf(t, f, b.ID)},
		"ask":    {strconv.FormatUint(seq, 10)},
		"words":  {"  \t"},
		"action": {"send"},
	}, "Origin", f.ts.URL); empty.status != http.StatusOK || !strings.Contains(empty.body, "a note needs words") {
		t.Fatalf("empty note response: status %d, want 200 and an explanation:\n%s", empty.status, empty.body)
	}
	// Where the asker is a crew member, it does.
	f4, _ := talkFixture(t, "jo")
	b4, _ := actYard(t, f4, pickAsk())
	must(t, func() error {
		_, err := f4.st.PutCrew(context.Background(), store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
		return err
	}())
	if r := f4.get("/beads/" + b4.ID); !strings.Contains(r.body, `<a class="wv-btn" href="/talk?with=yardmaster">Ask about this</a>`) {
		t.Errorf("the card to a crew member's asker lacks Ask about this:\n%s", r.body)
	}
	// And where the asker is another user, but not where the asker is the
	// viewing user themselves.
	f5, _ := talkFixture(t, "jo")
	ctx5 := context.Background()
	must(t, func() error { _, err := f5.st.AddUser(ctx5, "jo", "jo"); return err }())
	must(t, func() error { _, err := f5.st.AddUser(ctx5, "kay", "jo"); return err }())
	must(t, f5.st.PutDepot(ctx5, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
	b5, err := f5.st.CreateBead(ctx5, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	ask := pickAsk()
	ask.To = "jo"
	if _, err := f5.st.AddAsk(ctx5, b5.ID, ask, "kay"); err != nil {
		t.Fatal(err)
	}
	if r := f5.get("/beads/" + b5.ID); !strings.Contains(r.body, `<a class="wv-btn" href="/talk?with=kay">Ask about this</a>`) {
		t.Errorf("the card to another user's asker lacks Ask about this:\n%s", r.body)
	}
	b6, err := f5.st.CreateBead(ctx5, store.NewBead{Title: "a window", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	if _, err := f5.st.AddAsk(ctx5, b6.ID, ask, "jo"); err != nil {
		t.Fatal(err)
	}
	if r := f5.get("/beads/" + b6.ID); strings.Contains(r.body, "Ask about this") {
		t.Errorf("the card to the viewing user's own asker links Ask about this:\n%s", r.body)
	}
	// A words ask answers with words.
	f2, _ := talkFixture(t, "jo")
	b2, _ := actYard(t, f2, store.Ask{Question: "What should it say?", Context: []string{"the sign."}})
	r = f2.get("/beads/" + b2.ID)
	if !strings.Contains(r.body, `<button class="wv-btn" type="submit" name="action" value="answer">Answer</button>`) {
		t.Errorf("the words ask has no Answer:\n%s", r.body)
	}
	for _, foreign := range []string{`class="wv-ask__weight"`, "WEIGHTY", "no gate"} {
		if strings.Contains(r.body, foreign) {
			t.Errorf("the routine card shows %q:\n%s", foreign, r.body)
		}
	}
	// Without --as the page shows the bead and no form.
	f3 := newFixture(t)
	ctx := context.Background()
	must(t, f3.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	must(t, f3.st.SetSetting(ctx, "operator", "mckean", "me"))
	b3, err := f3.st.CreateBead(ctx, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "me")
	must(t, err)
	if _, err := f3.st.AddAsk(ctx, b3.ID, pickAsk(), "yardmaster"); err != nil {
		t.Fatal(err)
	}
	// pickAsk asks mckean; the bead page without --as shows no asks either way.
	r = f3.get("/beads/" + b3.ID)
	if strings.Contains(r.body, "<form") || strings.Contains(r.body, `class="wv-ask"`) {
		t.Errorf("without --as the bead page answers:\n%s", r.body)
	}
}

// An ask remains available on the bead page even if the flow cannot be
// read: answering it does not depend on the flow.
func TestBeadAskVisibleWithBrokenFlow(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	srv, err := web.NewServer(flowUnavailableStore{API: f.st}, f.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := srv.ActAs("jo")
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f.ts = ts
	f.signIn(srv, token)
	r := f.get("/beads/" + b.ID)
	for _, want := range []string{
		"flow is unavailable",
		"Move the links now?",
		`<input type="hidden" name="ask" value="` + strconv.FormatUint(seq, 10) + `">`,
		pickOptions(b.ID, seq)[0],
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the bead page lacks %q:\n%s", want, r.body)
		}
	}
}

// moveEnter is the default button of the move form where each move has a
// button of its own: disabled, so Enter in the note field sends nothing.
const moveEnter = `<button class="wv-enter" type="submit" disabled tabindex="-1" aria-hidden="true"></button>`

// moveFormOf is the move form of a bead's page, from its opening tag to its
// closing one.
func moveFormOf(t *testing.T, body string) string {
	t.Helper()
	for _, form := range formsOf(body) {
		if strings.HasPrefix(form, `<form class="wv-block"`) {
			return form
		}
	}
	t.Fatalf("the page has no move form:\n%s", body)
	return ""
}

// assertMoveEnter fails the test where the first submit button of the page's
// move form, the one Enter in the note field presses, is not moveEnter's.
func assertMoveEnter(t *testing.T, body string) {
	t.Helper()
	form := moveFormOf(t, body)
	if got, want := defaultButton(form), defaultButton(moveEnter); !maps.Equal(got, want) {
		t.Errorf("the move form's first submit button is %v, want %v:\n%s", got, want, form)
	}
}

// A bead in a stage that waits for the view's user sends on as `yardr
// review` offers it, with a note. Otherwise the page names the outcomes
// as commands, as today.
func TestBeadMoveButtons(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, _ := actYard(t, f, pickAsk())
	actFlow(t, f)
	ctx := context.Background()
	moved, err := f.st.Advance(ctx, b.ID, "decide", store.Expect{}, "jo")
	must(t, err)
	r := f.get("/beads/" + b.ID)
	for _, want := range []string{
		`<h2 class="wv-sh"><span>Send on as jo</span></h2>`,
		`<form class="wv-block" method="post" action="/beads/` + b.ID + `" hx-post="/beads/` + b.ID + `" hx-push-url="false">`,
		`<input type="hidden" name="rev" value="` + moved.Revision + `">`,
		moveEnter,
		`<input class="wv-field" type="text" id="note-` + b.ID + `-decide" hx-preserve="true" name="note" placeholder="Note with the move" aria-label="Note">`,
		`<button class="wv-btn" type="submit" name="outcome" value="done">done: finish as merged (closes the bead)</button>`,
		`<button class="wv-btn" type="submit" name="outcome" value="changes">changes: send back to new (note required)</button>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the page lacks %q:\n%s", want, r.body)
		}
	}
	// The first move here is done, which closes the bead: Enter in the note
	// field must not press it.
	assertMoveEnter(t, r.body)
	// A read of the page again keeps what is typed in the note, by the
	// field's id; the form around it is the page's own, whose revision must
	// come fresh at every read, so it is not kept.
	if forms := startTags(moveFormOf(t, r.body), "form"); len(forms) != 1 || forms[0]["hx-preserve"] != "" || forms[0]["id"] != "" {
		t.Errorf("the move form is kept through a read of the page again: %v", forms)
	}
	// Where the form sends the bead on it replaces the Stage fold's outcomes,
	// and it stands between the asks and the bead's words, under the head.
	// This stage has no file, so with the outcomes gone the Stage fold would
	// hide nothing, and the page draws none.
	if strings.Contains(r.body, "<table") || strings.Contains(r.body, "yardr bead done") || strings.Contains(r.body, `<span class="wv-fold__label">Stage `) {
		t.Errorf("the page names the outcomes beside the form that sends the bead on:\n%s", r.body)
	}
	if head, form := strings.Index(r.body, `</header>`), strings.Index(r.body, `<form class="wv-block"`); head < 0 || form < head || strings.Contains(r.body[head:form], "<section") {
		t.Errorf("the send-on form does not stand directly under the head")
	}
	var got web.BeadPage
	if r := f.get("/beads/"+b.ID, "Accept", "application/json"); json.Unmarshal([]byte(r.body), &got) != nil {
		t.Fatal("the bead page is no JSON")
	} else if len(got.Moves) != 2 || got.Moves[0].Outcome != "done" || got.Moves[1].Outcome != "changes" || !got.Moves[1].NoteRequired {
		t.Errorf("the moves: %+v", got.Moves)
	}
	// An answered question offers its asker as a move on the bead page. The
	// answer is already in Notes, so returning needs no second note.
	f6, _ := talkFixture(t, "jo")
	ctx6 := context.Background()
	b6, _ := actYard(t, f6, pickAsk())
	must(t, f6.st.PutGroup(ctx6, store.Group{Name: "decisions", Runner: "manual", Members: []string{"jo"}}, "jo"))
	question, err := store.ParseFlow("new -> review\nreview -> decide on question\ndecide -> backlog | new\nbacklog -> new")
	must(t, err)
	question.Name = "question"
	_, err = f6.st.PutFlow(ctx6, *question, "jo")
	must(t, err)
	must(t, f6.st.SetFlowPointer(ctx6, "home", "", "question", "jo"))
	_, err = f6.st.AddRoute(ctx6, store.Route{Stage: "decide", Group: "decisions"}, "jo")
	must(t, err)
	if _, err := f6.st.Advance(ctx6, b6.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f6.st.Done(ctx6, b6.ID, "question", "which route?", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	must(t, f6.st.AddNote(ctx6, b6.ID, "use the reviewed route", "jo"))
	r = f6.get("/beads/" + b6.ID)
	if want := `<button class="wv-btn" type="submit" name="to" value="review">Return to review</button>`; !strings.Contains(r.body, want) {
		t.Errorf("the page lacks the asker move %q:\n%s", want, r.body)
	}
	b6, err = f6.st.GetBead(ctx6, b6.ID)
	must(t, err)
	r = f6.postForm("/beads/"+b6.ID, url.Values{"rev": {b6.Revision}, "to": {"review"}}, "Origin", f6.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("return to asker without another note: status %d\n%s", r.status, r.body)
	}
	b6, err = f6.st.GetBead(ctx6, b6.ID)
	must(t, err)
	if b6.Stage != "review" {
		t.Fatalf("the asker move left the bead at %s", b6.Stage)
	}
	notes, err := f6.st.Notes(ctx6, b6.ID)
	must(t, err)
	answerFound := false
	for _, note := range notes {
		if note.Text == "use the reviewed route" {
			answerFound = true
		}
	}
	if !answerFound {
		t.Fatal("the answer disappeared on the asker move")
	}

	// At a round limit the send-on button names where the report really
	// goes: decide, with the rounds used.
	f4, _ := talkFixture(t, "jo")
	ctx4 := context.Background()
	must(t, func() error { _, err := f4.st.AddUser(ctx4, "jo", "jo"); return err }())
	must(t, f4.st.PutDepot(ctx4, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
	must(t, f4.st.PutGroup(ctx4, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"jo"}}, "jo"))
	limited, err := store.ParseFlow("new -> review\nreview -> merged on done | new on changes max 1 then decide\ndecide -> new | review\nmerged terminal\n")
	must(t, err)
	limited.Name = "code"
	_, err = f4.st.PutFlow(ctx4, *limited, "jo")
	must(t, err)
	must(t, f4.st.SetFlowPointer(ctx4, "home", "", "code", "jo"))
	_, err = f4.st.AddRoute(ctx4, store.Route{Stage: "review", Group: "reviewers"}, "jo")
	must(t, err)
	b4, err := f4.st.CreateBead(ctx4, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	if _, err := f4.st.Advance(ctx4, b4.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f4.st.Done(ctx4, b4.ID, "changes", "once more", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f4.st.Advance(ctx4, b4.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	r = f4.get("/beads/" + b4.ID)
	if want := `<button class="wv-btn" type="submit" name="outcome" value="changes">changes: move to decide (the 1 round back to new is used)</button>`; !strings.Contains(r.body, want) {
		t.Errorf("the page lacks %q:\n%s", want, r.body)
	}
	terminal, err := store.ParseFlow("new -> review\nreview -> new on changes max 1 then merged\nmerged terminal\n")
	must(t, err)
	terminal.Name = "ending"
	_, err = f4.st.PutFlow(ctx4, *terminal, "jo")
	must(t, err)
	must(t, f4.st.SetFlowPointer(ctx4, "home", "", "ending", "jo"))
	b5, err := f4.st.CreateBead(ctx4, store.NewBead{Title: "a terminal return", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	if _, err := f4.st.Advance(ctx4, b5.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f4.st.Done(ctx4, b5.ID, "changes", "once more", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f4.st.Advance(ctx4, b5.ID, "review", store.Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	r = f4.get("/beads/"+b5.ID, "Accept", "application/json")
	var terminalPage web.BeadPage
	if err := json.Unmarshal([]byte(r.body), &terminalPage); err != nil {
		t.Fatal("the terminal bead page is no JSON")
	}
	if len(terminalPage.Moves) != 1 || terminalPage.Moves[0].Outcome != "changes" || terminalPage.Moves[0].To != "merged" || !terminalPage.Moves[0].Terminal || terminalPage.Moves[0].NoteRequired || terminalPage.Moves[0].Label != "changes: finish as merged (closes the bead) (the 1 round back to new is used)" {
		t.Errorf("terminal round redirect move = %+v", terminalPage.Moves)
	}
	// A bead that waits for another group offers no move.
	f2, _ := talkFixture(t, "ada")
	ctx2 := context.Background()
	must(t, func() error { _, err := f2.st.AddUser(ctx2, "ada", "ada"); return err }())
	must(t, f2.st.PutDepot(ctx2, store.Depot{Name: "home", Base: "origin/main"}, "ada"))
	b2, err := f2.st.CreateBead(ctx2, store.NewBead{Title: "a door", Stage: "decide", Depot: "home"}, "ada")
	must(t, err)
	actFlow(t, f2)
	// The Stage fold carries the outcomes in its place, with the command that
	// reports each.
	r = f2.get("/beads/" + b2.ID)
	if strings.Contains(r.body, `<form class="wv-block"`) || strings.Contains(r.body, "Send on as") {
		t.Errorf("the bead waits for decisions, and ada may send it:\n%s", r.body)
	}
	if fold := foldOf(t, r.body, b2.ID, "stage"); !strings.Contains(fold, "<code>yardr bead done "+b2.ID+" --outcome changes</code>") || !strings.Contains(fold, `<td class="wv-name">done</td><td>merged</td>`) {
		t.Errorf("the Stage fold of a bead ada may not send lacks its outcomes:\n%s", fold)
	}
	// Without --as the outcomes read as commands.
	f3 := newFixture(t)
	ctx3 := context.Background()
	must(t, f3.st.PutDepot(ctx3, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	b3, err := f3.st.CreateBead(ctx3, store.NewBead{Title: "a door", Stage: "decide", Depot: "home"}, "me")
	must(t, err)
	fl, err := store.ParseFlow("new -> decide\ndecide -> merged on done | new on changes\nmerged terminal\n")
	must(t, err)
	fl.Name = "code"
	_, err = f3.st.PutFlow(ctx3, *fl, "me")
	must(t, err)
	must(t, f3.st.SetFlowPointer(ctx3, "home", "", "code", "me"))
	r = f3.get("/beads/" + b3.ID)
	if !strings.Contains(foldOf(t, r.body, b3.ID, "stage"), "<code>yardr bead done "+b3.ID+" --outcome changes</code>") || strings.Contains(r.body, `<form class="wv-block"`) {
		t.Errorf("without --as the outcomes are not commands:\n%s", r.body)
	}
}

// A pick through the bead's form lands as the view's user; Put aside and
// Decline do too. Each post is the page's own form as a browser makes it, so
// the option chosen rides along with every button, and a button's action is
// what it does: a pick with words records both, and Put aside and Decline do
// not answer the chosen option.
func TestBeadAnswerPost(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, _ := actYard(t, f, pickAsk())
	form := answerForm(t, f.get("/beads/"+b.ID).body)
	// The person ticks the second option, which is not the recommended one,
	// types words with it and presses the card's answer button.
	words := "after Friday works for me"
	post := formPosted(t, form, url.Values{"words": {words}}, "2", buttonWhere(t, form, isAnswer))
	if post.Get("option") != "2" || post.Has("action") {
		t.Fatalf("the answer button posts %v, want the chosen option 2 and no action", post)
	}
	r := f.postForm("/beads/"+b.ID, post, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther || r.header.Get("Location") != "/beads/"+b.ID {
		t.Fatalf("status %d, location %q, want 303 to the bead", r.status, r.header.Get("Location"))
	}
	v, err := f.st.Bead(context.Background(), b.ID)
	must(t, err)
	if len(v.Asks) != 1 || v.Asks[0].State != "answered" || v.Asks[0].Option != 2 || v.Asks[0].Words != words {
		t.Fatalf("the ask: %+v, want the chosen option and the words recorded", v.Asks)
	}
	notes, err := f.st.Notes(context.Background(), b.ID)
	must(t, err)
	if last := notes[len(notes)-1]; last.Author != "jo" {
		t.Errorf("the answer is %s's, want jo's", last.Author)
	}
	// Put aside puts it aside, though the recommended option stands chosen
	// and rides along with it; Decline ends it with the words.
	f2, _ := talkFixture(t, "jo")
	b2, _ := actYard(t, f2, pickAsk())
	form2 := answerForm(t, f2.get("/beads/"+b2.ID).body)
	aside := formPosted(t, form2, nil, "", buttonWhere(t, form2, valued("later")))
	if aside.Get("option") != "1" || aside.Get("action") != "later" {
		t.Fatalf("Put aside posts %v, want the chosen option 1 riding along with later", aside)
	}
	r = f2.postForm("/beads/"+b2.ID, aside, "Origin", f2.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("put aside: status %d", r.status)
	}
	v, _ = f2.st.Bead(context.Background(), b2.ID)
	if v.Asks[0].State != "put aside" || v.Asks[0].Option != 0 {
		t.Errorf("put aside: the ask is %+v, want it put aside and no option answered", v.Asks[0])
	}
	f3, _ := talkFixture(t, "jo")
	b3, _ := actYard(t, f3, pickAsk())
	form3 := answerForm(t, f3.get("/beads/"+b3.ID).body)
	r = f3.postForm("/beads/"+b3.ID, formPosted(t, form3, url.Values{"words": {"not mine"}}, "", buttonWhere(t, form3, valued("decline"))), "Origin", f3.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("decline: status %d", r.status)
	}
	v, _ = f3.st.Bead(context.Background(), b3.ID)
	if v.Asks[0].State != "declined" || v.Asks[0].Words != "not mine" || v.Asks[0].Option != 0 {
		t.Errorf("decline: %+v", v.Asks[0])
	}
	// An ask that recommends none is drawn with none chosen, and its answer
	// button has nothing to answer: the post it would make carries no option,
	// with words or without, and answers nothing. Once an option is ticked the
	// same button posts it, with no script.
	f4, _ := talkFixture(t, "jo")
	plain := pickAsk()
	plain.Recommend, plain.Why = 0, ""
	b4, seq4 := actYard(t, f4, plain)
	form4 := answerForm(t, f4.get("/beads/"+b4.ID).body)
	if strings.Contains(form4, " checked") || !strings.Contains(form4, answerButton("Answer")) {
		t.Fatalf("the card that recommends none draws an option chosen, or its button reads another word:\n%s", form4)
	}
	for _, typed := range []string{"", "after Friday works for me"} {
		none := formPosted(t, form4, url.Values{"words": {typed}}, "", buttonWhere(t, form4, isAnswer))
		if none.Has("option") {
			t.Fatalf("the answer button posts %v with no option chosen", none)
		}
		r = f4.postForm("/beads/"+b4.ID, none, "Origin", f4.ts.URL)
		if r.status != http.StatusOK || !strings.Contains(r.body, "pick an option, answer with words, put it aside, or decline it") {
			t.Fatalf("a post with no option (words %q): status %d, want the page again with why:\n%s", typed, r.status, r.body)
		}
		if v, _ := f4.st.Bead(context.Background(), b4.ID); v.Asks[0].State != "open" {
			t.Fatalf("a post with no option (words %q) left the ask %s, want it open", typed, v.Asks[0].State)
		}
	}
	// Two options ticked on a card that takes one are no post of its form, whose
	// options are one group of radios: the page refuses the list itself, before
	// the yard is asked, and the ask stays open with its turn as it was.
	v, _ = f4.st.Bead(context.Background(), b4.ID)
	turn := v.Asks[0].Turn
	list := formPosted(t, form4, url.Values{"words": {"both"}}, "1,2", buttonWhere(t, form4, isAnswer))
	if !slices.Equal(list["option"], []string{"1", "2"}) {
		t.Fatalf("two options ticked post %v", list)
	}
	want := "ask " + strconv.FormatUint(seq4, 10) + " takes one pick, and 2 options were chosen: only an ask asked with --several takes more"
	if r = f4.postForm("/beads/"+b4.ID, list, "Origin", f4.ts.URL); r.status != http.StatusOK || !strings.Contains(r.body, want) {
		t.Fatalf("two options on a card that takes one: status %d, want the page again with %q:\n%s", r.status, want, r.body)
	}
	if v, _ = f4.st.Bead(context.Background(), b4.ID); v.Asks[0].State != "open" || v.Asks[0].Turn != turn {
		t.Fatalf("two options left the ask %s at turn %d, want it open at turn %d", v.Asks[0].State, v.Asks[0].Turn, turn)
	}
	chosen := formPosted(t, form4, nil, "2", buttonWhere(t, form4, isAnswer))
	if r = f4.postForm("/beads/"+b4.ID, chosen, "Origin", f4.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("the option ticked: status %d:\n%s", r.status, r.body)
	}
	if v, _ := f4.st.Bead(context.Background(), b4.ID); v.Asks[0].State != "answered" || v.Asks[0].Option != 2 {
		t.Errorf("the option ticked: the ask is %+v, want option 2", v.Asks[0])
	}
	t.Run("several picks", testBeadSeveralPost)
}

// severalWhy is the one why severalAsk gives for both of its recommended options.
const severalWhy = "both sit in the changed code"

// severalAsk is a question whose answer is one or more of its three options,
// the first and the third recommended.
func severalAsk() store.Ask {
	return store.Ask{
		Question: "Which of the findings get fixed?",
		To:       "mckean",
		Context:  []string{"The review found three."},
		Options: []store.AskOption{
			{Label: "The race", Consequence: "fixed here, with a test"},
			{Label: "The stale comment", Consequence: "left for its own change"},
			{Label: "The slow test", Consequence: "fixed here"},
		},
		Several: true, Recommended: []int{1, 3}, Why: severalWhy,
	}
}

// severalLabels are the labels of the three options severalAsk puts, as the card
// draws their rows where they can be ticked: the first and the third framed and
// marked recommended, and the ask's one why under the first alone.
func severalLabels(bead string, ask uint64) []string {
	row := func(n int, label, consequence, why string, rec bool) string {
		class := "wv-opt"
		if rec {
			class += " wv-opt--rec"
		}
		return `<label class="` + class + `" for="` + optionID(bead, ask, n) + `"><span class="wv-opt__box" aria-hidden="true"></span>` + optionSpans(n, label, consequence, why, rec) + `</label>`
	}
	return []string{
		row(1, "The race", "fixed here, with a test", severalWhy, true),
		row(2, "The stale comment", "left for its own change", "", false),
		row(3, "The slow test", "fixed here", "", true),
	}
}

// An ask that takes several is drawn with a box for each option instead of a
// radio, each recommended one ticked and framed, the ask's one why under the
// first of them, and one answer button that names the numbers ticked; You
// decide is the one box that goes with no other, which the script keeps and the
// yard refuses. A list posted lands as the view's user with every pick; one box
// ticked is one pick, valid. Put aside and Decline answer nothing though the
// boxes are ticked and ride along with them, since a button's action wins over
// the ticks, and a list the yard refuses leaves the ask open with the page
// drawn again and why.
func testBeadSeveralPost(t *testing.T) {
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, severalAsk())
	page := f.get("/beads/" + b.ID).body
	form := answerForm(t, page)
	id := func(n int) string { return optionID(b.ID, seq, n) }
	box := func(n int, label string, checked, alone bool) string {
		attrs := ""
		if alone {
			attrs += ` data-alone="true"`
		}
		if checked {
			attrs += " checked"
		}
		return `<input class="wv-opt__in" type="checkbox" name="option" id="` + id(n) + `" value="` + strconv.Itoa(n) + `" data-answer="Answer: ` + strconv.Itoa(n) + ` · ` + label + `"` + attrs + `>`
	}
	for _, want := range []string{
		`<p class="wv-ask__text">Pick one or more</p>`,
		box(1, "The race", true, false), box(2, "The stale comment", false, false), box(3, "The slow test", true, false), box(4, "You decide", false, true),
		`<span class="wv-opt__box" aria-hidden="true"></span><span class="wv-opt__n">1</span>`,
		answerButton("Answer: 1, 3"),
	} {
		if !strings.Contains(squash(page), want) {
			t.Errorf("the several card lacks %q:\n%s", want, squash(form))
		}
	}
	if strings.Contains(form, `type="radio"`) {
		t.Errorf("the several card draws a radio:\n%s", form)
	}
	if n := strings.Count(squash(form), `wv-opt__tag">recommended`); n != 2 {
		t.Errorf("the several card marks %d options recommended, want 2", n)
	}
	// The ask has one why for its recommendation, so the card says it once, under
	// the first recommended option; the other one is framed and marked as well.
	if n := strings.Count(squash(form), severalWhy); n != 1 {
		t.Errorf("the several card says its why %d times, want once:\n%s", n, squash(form))
	}
	for _, want := range severalLabels(b.ID, seq) {
		if !strings.Contains(squash(form), want) {
			t.Errorf("the several card lacks the row %q:\n%s", want, squash(form))
		}
	}
	// A card of one choice draws no box and no line of the kind.
	f1, _ := talkFixture(t, "jo")
	b1, _ := actYard(t, f1, pickAsk())
	if one := f1.get("/beads/" + b1.ID).body; strings.Contains(one, "wv-opt__box") || strings.Contains(one, "Pick one or more") || strings.Contains(one, `type="checkbox"`) {
		t.Errorf("a card of one choice draws what a several card does:\n%s", one)
	}
	// The script keeps the button's words with the boxes, and You decide with no other.
	js := string(readAsset(t, "yard.js"))
	for _, want := range []string{`input[type="checkbox"][name="option"]`, `dataset.alone`, `join(", ")`} {
		if !strings.Contains(js, want) {
			t.Errorf("yard.js has no %s for the boxes of a several card", want)
		}
	}

	// Put aside and Decline answer nothing though the two recommended boxes
	// ride along, ticked, with every button.
	ride := formPosted(t, form, nil, "", buttonWhere(t, form, valued("later")))
	if got := ride["option"]; !slices.Equal(got, []string{"1", "3"}) || ride.Get("action") != "later" {
		t.Fatalf("Put aside posts %v, want both ticked boxes riding along with later", ride)
	}
	if r := f.postForm("/beads/"+b.ID, ride, "Origin", f.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("put aside: status %d:\n%s", r.status, r.body)
	}
	if v, _ := f.st.Bead(context.Background(), b.ID); v.Asks[0].State != "put aside" || v.Asks[0].Option != 0 || v.Asks[0].Picks != nil {
		t.Fatalf("put aside answered the ticks: %+v", v.Asks[0])
	}
	f2, _ := talkFixture(t, "jo")
	b2, _ := actYard(t, f2, severalAsk())
	form2 := answerForm(t, f2.get("/beads/"+b2.ID).body)
	dec := formPosted(t, form2, url.Values{"words": {"not mine"}}, "2,3", buttonWhere(t, form2, valued("decline")))
	if !slices.Equal(dec["option"], []string{"2", "3"}) {
		t.Fatalf("Decline posts %v, want the ticked boxes riding along", dec)
	}
	if r := f2.postForm("/beads/"+b2.ID, dec, "Origin", f2.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("decline: status %d:\n%s", r.status, r.body)
	}
	if v, _ := f2.st.Bead(context.Background(), b2.ID); v.Asks[0].State != "declined" || v.Asks[0].Words != "not mine" || v.Asks[0].Option != 0 || v.Asks[0].Picks != nil {
		t.Fatalf("decline answered the ticks: %+v", v.Asks[0])
	}

	// A list through the answer button lands with every pick and the words.
	f3, _ := talkFixture(t, "jo")
	b3, _ := actYard(t, f3, severalAsk())
	form3 := answerForm(t, f3.get("/beads/"+b3.ID).body)
	for _, bad := range []string{"1,4", "4,2"} {
		refused := f3.postForm("/beads/"+b3.ID, formPosted(t, form3, nil, bad, buttonWhere(t, form3, isAnswer)), "Origin", f3.ts.URL)
		if refused.status != http.StatusOK || !strings.Contains(refused.body, "leaves the question to its asker") {
			t.Fatalf("You decide ticked beside another (%s): status %d, want the page again with why:\n%s", bad, refused.status, refused.body)
		}
		if v, _ := f3.st.Bead(context.Background(), b3.ID); v.Asks[0].State != "open" {
			t.Fatalf("a refused list left the ask %s", v.Asks[0].State)
		}
	}
	both := formPosted(t, form3, url.Values{"words": {"both, please"}}, "", buttonWhere(t, form3, isAnswer))
	if !slices.Equal(both["option"], []string{"1", "3"}) || both.Has("action") {
		t.Fatalf("the answer button posts %v, want the two recommended boxes and no action", both)
	}
	if r := f3.postForm("/beads/"+b3.ID, both, "Origin", f3.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("the list: status %d:\n%s", r.status, r.body)
	}
	v, err := f3.st.Bead(context.Background(), b3.ID)
	must(t, err)
	if a := v.Asks[0]; a.State != "answered" || a.Option != 1 || !slices.Equal(a.Picks, []int{1, 3}) || a.Words != "both, please" {
		t.Fatalf("the list: %+v, want Option 1, Picks [1 3] and the words", a)
	}
	if notes, _ := f3.st.Notes(context.Background(), b3.ID); notes[len(notes)-1].Author != "jo" {
		t.Errorf("the answer is %s's, want jo's", notes[len(notes)-1].Author)
	}
	// One box ticked is one pick, valid, stored as an option alone.
	f4, _ := talkFixture(t, "jo")
	b4, _ := actYard(t, f4, severalAsk())
	form4 := answerForm(t, f4.get("/beads/"+b4.ID).body)
	one := formPosted(t, form4, nil, "2", buttonWhere(t, form4, isAnswer))
	if !slices.Equal(one["option"], []string{"2"}) {
		t.Fatalf("one box ticked posts %v", one)
	}
	if r := f4.postForm("/beads/"+b4.ID, one, "Origin", f4.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("one box: status %d:\n%s", r.status, r.body)
	}
	if v, _ = f4.st.Bead(context.Background(), b4.ID); v.Asks[0].Option != 2 || v.Asks[0].Picks != nil || v.Asks[0].State != "answered" {
		t.Fatalf("one box ticked: %+v", v.Asks[0])
	}
}

// A move through the bead's form sends the bead on with the note as the
// view's user.
func TestBeadMovePost(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, _ := actYard(t, f, pickAsk())
	actFlow(t, f)
	ctx := context.Background()
	_, err := f.st.Advance(ctx, b.ID, "decide", store.Expect{}, "jo")
	must(t, err)
	rev := revOf(t, f, b.ID)
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "outcome": {"done"}, "note": {"looks right"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther || r.header.Get("Location") != "/beads/"+b.ID {
		t.Fatalf("status %d, location %q, want 303 to the bead", r.status, r.header.Get("Location"))
	}
	got, err := f.st.GetBead(ctx, b.ID)
	must(t, err)
	if got.Stage != "merged" || got.Status != "closed" {
		t.Errorf("the bead is in %s (%s), want merged (closed)", got.Stage, got.Status)
	}
	notes, err := f.st.Notes(ctx, b.ID)
	must(t, err)
	found := false
	for _, n := range notes {
		if n.Author == "jo" && strings.Contains(n.Text, "looks right") {
			found = true
		}
	}
	if !found {
		t.Error("jo's note is not on the bead")
	}
}

// Two tabs answering the same ask leave one answer and one refusal: the
// second tab's revision is stale, and the page comes back redrawn with
// why. A move from a stale page is refused the same way.
func TestBeadStaleRevision(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	rev := revOf(t, f, b.ID)
	ask := strconv.FormatUint(seq, 10)
	if r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "option": {"1"}}, "Origin", f.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("first tab: status %d", r.status)
	}
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "option": {"2"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "is at revision") || !strings.Contains(r.body, "read it again") {
		t.Errorf("second tab: status %d, want the redrawn page with why:\n%s", r.status, r.body)
	}
	// The stale pick wrote nothing: the ask still carries the first.
	v, err := f.st.Bead(context.Background(), b.ID)
	must(t, err)
	if v.Asks[0].Option != 1 {
		t.Errorf("the ask carries option %d, want the first tab's 1", v.Asks[0].Option)
	}
	// A stale move is refused with the redrawn bead.
	f2, _ := talkFixture(t, "jo")
	b2, _ := actYard(t, f2, pickAsk())
	actFlow(t, f2)
	ctx := context.Background()
	_, err = f2.st.Advance(ctx, b2.ID, "decide", store.Expect{}, "jo")
	must(t, err)
	rev2 := revOf(t, f2, b2.ID)
	must(t, f2.st.AddNote(ctx, b2.ID, "a note from elsewhere", "yardmaster"))
	r = f2.postForm("/beads/"+b2.ID, url.Values{"rev": {rev2}, "outcome": {"done"}, "note": {"stale"}}, "Origin", f2.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "is at revision") {
		t.Errorf("stale move: status %d, want the redrawn page with why:\n%s", r.status, r.body)
	}
	if got, _ := f2.st.GetBead(ctx, b2.ID); got.Stage != "decide" {
		t.Errorf("the stale move sent the bead to %s", got.Stage)
	}
}

// Two tabs can submit the same revision at once. The store compares the
// revision in the write, so one answer lands and the other is redrawn as
// stale instead of overwriting the first pick.
func TestBeadConcurrentAnswers(t *testing.T) {
	t.Parallel()
	base, _ := talkFixture(t, "jo")
	b, seq := actYard(t, base, pickAsk())
	barrier := &answerBarrier{API: base.st, ready: make(chan struct{})}
	srv, err := web.NewServer(barrier, base.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := srv.ActAs("jo")
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f := &fixture{t: t, client: testClient(t), st: base.st, ts: ts, home: base.home}
	f.signIn(srv, token)
	rev := revOf(t, f, b.ID)
	var wg sync.WaitGroup
	responses := make(chan resp, 2)
	for _, option := range []string{"1", "2"} {
		wg.Add(1)
		go func(option string) {
			defer wg.Done()
			form := url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)}, "option": {option}}
			responses <- f.postForm("/beads/"+b.ID, form, "Origin", f.ts.URL)
		}(option)
	}
	wg.Wait()
	close(responses)
	succeeded, refused := 0, 0
	for r := range responses {
		switch {
		case r.status == http.StatusSeeOther:
			succeeded++
		case r.status == http.StatusOK && strings.Contains(r.body, "is at revision"):
			refused++
		default:
			t.Errorf("unexpected response: status %d\n%s", r.status, r.body)
		}
	}
	if succeeded != 1 || refused != 1 {
		t.Fatalf("same-revision submissions: %d succeeded, %d refused; want one of each", succeeded, refused)
	}
	notes, err := f.st.Notes(context.Background(), b.ID)
	must(t, err)
	if len(notes) != 2 || notes[1].Author != "jo" {
		t.Errorf("notes after concurrent answers: %+v; want one answer by jo", notes)
	}
}

// Sending back without a note is refused, as `yardr review` refuses it;
// a forged move, one the page offers no button for, is refused too.
func TestBeadMoveRefused(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, _ := actYard(t, f, pickAsk())
	actFlow(t, f)
	ctx := context.Background()
	_, err := f.st.Advance(ctx, b.ID, "decide", store.Expect{}, "jo")
	must(t, err)
	rev := revOf(t, f, b.ID)
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "outcome": {"changes"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "needs a note") {
		t.Errorf("send back without a note: status %d, want the reason:\n%s", r.status, r.body)
	}
	if got, _ := f.st.GetBead(ctx, b.ID); got.Stage != "decide" {
		t.Errorf("the bead moved to %s without its note", got.Stage)
	}
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "outcome": {"nosuch"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "does not wait") {
		t.Errorf("forged move: status %d, want a refusal:\n%s", r.status, r.body)
	}
}

// A POST from another origin, and any POST without --as, writes nothing.
func TestBeadPostRefused(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	rev := revOf(t, f, b.ID)
	form := url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)}, "option": {"1"}}
	for _, origin := range []string{"", "http://evil.example/"} {
		if r := f.postForm("/beads/"+b.ID, form, "Origin", origin); r.status != http.StatusForbidden {
			t.Errorf("origin %q: status %d, want 403", origin, r.status)
		}
	}
	v, _ := f.st.Bead(context.Background(), b.ID)
	if v.Asks[0].State != "open" {
		t.Error("another origin answered the ask")
	}
	f2 := newFixture(t)
	if r := f2.postForm("/beads/abc", form, "Origin", f2.ts.URL); r.status != http.StatusMethodNotAllowed {
		t.Errorf("without --as: status %d, want 405", r.status)
	}
}

// A plain form submission — the page's own form posted without script,
// as a browser sends it from a page served under Referrer-Policy
// same-origin, carrying the view's own Origin — is taken. Under
// no-referrer the browser would send Origin null for a navigate-mode
// POST (Fetch, "append a request Origin header") and ownOrigin would
// refuse it; the policy is why this POST carries an origin at all.
func TestBeadPostPlainFormCarriesOwnOrigin(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	rev := revOf(t, f, b.ID)
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)}, "option": {"1"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther || r.header.Get("Location") != "/beads/"+b.ID {
		t.Fatalf("status %d, location %q, want 303 to the bead", r.status, r.header.Get("Location"))
	}
	v, err := f.st.Bead(context.Background(), b.ID)
	must(t, err)
	if len(v.Asks) != 1 || v.Asks[0].State != "answered" || v.Asks[0].Option != 1 {
		t.Fatalf("the ask: %+v", v.Asks)
	}
}

// The overview's card answers where the view acts, on home and on /line alike.
// Without --as it has no answer row.
func TestNeedsAnswerButtons(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	ctx := context.Background()
	must(t, func() error { _, err := f.st.AddUser(ctx, "jo", "jo"); return err }())
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	ask := pickAsk()
	ask.To = "jo"
	seq, err := f.st.AddAsk(ctx, b.ID, ask, "yardmaster")
	must(t, err)
	r := f.get("/")
	for _, want := range []string{
		`<form class="wv-ask__form" method="post" action="/beads/` + b.ID + `">`,
		`<input type="hidden" name="ask" value="` + strconv.FormatUint(seq, 10) + `">`,
		pickOptions(b.ID, seq)[0],
		answerButton("Answer: 1 · Move them now"),
		sendButton,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("home lacks %q:\n%s", want, r.body)
		}
	}
	line := f.get("/line")
	if !strings.Contains(line.body, `<form class="wv-ask__form"`) {
		t.Errorf("/line answers nothing:\n%s", line.body)
	}
	if !strings.Contains(line.body, sendButton) {
		t.Errorf("/line has no Send as a note button:\n%s", line.body)
	}
	// yardmaster is no crew member and no user here, so neither row links
	// Ask about this; where they are one, both rows do.
	for _, c := range []struct{ target, body string }{{"/", r.body}, {"/line", line.body}} {
		if strings.Contains(c.body, "Ask about this") {
			t.Errorf("%s links Ask about this at an asker nobody can write to:\n%s", c.target, c.body)
		}
	}
	must(t, func() error {
		_, err := f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
		return err
	}())
	for _, target := range []string{"/", "/line"} {
		if r := f.get(target); !strings.Contains(r.body, `<a class="wv-btn" href="/talk?with=yardmaster">Ask about this</a>`) {
			t.Errorf("%s lacks Ask about this to the crew asker's conversation:\n%s", target, r.body)
		}
	}
	// The needs answer lands as the view's user.
	rev := revOf(t, f, b.ID)
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)}, "option": {"1"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("needs answer: status %d", r.status)
	}
	v, _ := f.st.Bead(ctx, b.ID)
	if v.Asks[0].State != "answered" {
		t.Error("the needs answer did not land")
	}
	// An ask that takes several stands in the overview as boxes as it does on
	// its bead's page, the recommended ones ticked and named on the one button,
	// and the overview's form answers with every box ticked.
	b3, err := f.st.CreateBead(ctx, store.NewBead{Title: "a window", Stage: "new", Depot: "home"}, "jo")
	must(t, err)
	several := severalAsk()
	several.To = "jo"
	seq3, err := f.st.AddAsk(ctx, b3.ID, several, "yardmaster")
	must(t, err)
	for _, target := range []string{"/", "/line"} {
		body := squash(f.get(target).body)
		for _, want := range append([]string{
			`type="checkbox" name="option" id="` + optionID(b3.ID, seq3, 1) + `" value="1" data-answer="Answer: 1 · The race" checked>`,
			`type="checkbox" name="option" id="` + optionID(b3.ID, seq3, 2) + `" value="2" data-answer="Answer: 2 · The stale comment">`,
			answerButton("Answer: 1, 3"),
		}, severalLabels(b3.ID, seq3)...) {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q for the several card", target, want)
			}
		}
		if n := strings.Count(body, severalWhy); n != 1 {
			t.Errorf("%s says the several card's why %d times, want once", target, n)
		}
	}
	r = f.postForm("/beads/"+b3.ID, url.Values{"rev": {revOf(t, f, b3.ID)}, "ask": {strconv.FormatUint(seq3, 10)}, "option": {"1", "3"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("the several answer from the overview: status %d:\n%s", r.status, r.body)
	}
	if v, _ = f.st.Bead(ctx, b3.ID); v.Asks[0].State != "answered" || !slices.Equal(v.Asks[0].Picks, []int{1, 3}) {
		t.Errorf("the several answer from the overview: %+v", v.Asks[0])
	}
	// Without --as the rows only link.
	f2 := newFixture(t)
	ctx2 := context.Background()
	must(t, f2.st.PutDepot(ctx2, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	must(t, f2.st.SetSetting(ctx2, "operator", "mckean", "me"))
	b2, err := f2.st.CreateBead(ctx2, store.NewBead{Title: "a door", Stage: "new", Depot: "home"}, "me")
	must(t, err)
	if _, err := f2.st.AddAsk(ctx2, b2.ID, pickAsk(), "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if r := f2.get("/"); strings.Contains(r.body, "need-answer") {
		t.Error("without --as home answers")
	}
	if r := f2.get("/line"); strings.Contains(r.body, "need-answer") {
		t.Error("without --as /line answers")
	}
}

// A secret ask is weighty, and the page has no gate to put in front of a
// weighty card, so its card shows the weight first and the decline path
// instead of a giving: no field that does not echo, no Give button. Put aside
// and Decline stay, and the terminal command beside is where the card is
// given.
func TestBeadSecretWeightyCard(t *testing.T) {
	t.Parallel()
	f, b, seq := secretActYard(t)
	r := f.get("/beads/" + b.ID)
	for _, want := range []string{
		`<p class="wv-ask__weight">WEIGHTY · credential: gives a credential or an address to the yard: CRM_TOKEN, for the source crm (https://crm.example.com)</p>`,
		`a secret: CRM_TOKEN, for the source crm (https://crm.example.com)`,
		// What the value reaches, in the lines the terminal's card has.
		`lands in: the source&#39;s env_file, or sources/crm.env in the yard&#39;s home when it has none`,
		`read by: declared calls (yardr call crm ...) and the source&#39;s check, from the file at each call`,
		`not reached: thread commands (yardr reply, thread open, thread state), which read the speaker&#39;s own file; a crew member&#39;s is given with --for-crew`,
		`This card is weighty and this window has no gate. Approve it in footplate, or in a terminal on the yard's machine:`,
		`Give it with <code>yardr bead answer ` + b.ID + ` ` + strconv.FormatUint(seq, 10) + ` --secret</code>`,
		putAsideButton,
		`<button class="wv-btn" type="submit" name="action" value="decline" title="Say no to all options. The asker finds another way.">Decline</button>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the page lacks %q:\n%s", want, r.body)
		}
	}
	// No giving, and no words: a secret ask takes none, so the page
	// offers no field they could be typed into by mistake.
	for _, gone := range []string{`type="password"`, `value="give"`, `name="words"`} {
		if strings.Contains(r.body, gone) {
			t.Errorf("the weighty card offers %q:\n%s", gone, r.body)
		}
	}
	// Put aside still posts: putting the card aside needs no word.
	rev := revOf(t, f, b.ID)
	if r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)}, "action": {"later"}}, "Origin", f.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("later: status %d", r.status)
	}
	v, err := f.st.Bead(context.Background(), b.ID)
	must(t, err)
	if v.Asks[0].State != "put aside" {
		t.Errorf("later: the ask is %s", v.Asks[0].State)
	}
}

// A giving posted straight at the handler is refused: a secret ask is
// weighty, and the page has no gate to put in front of it, so the post
// says nothing of its person's having seen the weight (weighed). The yard
// refuses in its own words, which the redrawn page shows with the card's
// decline path and no giving; nothing is written, the ask stays open, and
// the value is in nothing that comes back.
func TestBeadSecretGiveIsRefusedAsWeighty(t *testing.T) {
	t.Parallel()
	f, b, seq := secretActYard(t)
	ctx := context.Background()
	rev := revOf(t, f, b.ID)
	const value = "the-crm-key"
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)},
		"secret-CRM_TOKEN": {value}, "action": {"give"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "is weighty (credential)") || !strings.Contains(r.body, "approve it where its weight is shown") {
		t.Fatalf("status %d, want the redrawn page with the yard's refusal:\n%s", r.status, r.body)
	}
	if strings.Contains(r.body, value) {
		t.Errorf("the redrawn page holds the value:\n%s", r.body)
	}
	if !strings.Contains(r.body, "This card is weighty and this window has no gate.") {
		t.Errorf("the redrawn page shows no decline path:\n%s", r.body)
	}
	for _, gone := range []string{`type="password"`, `value="give"`} {
		if strings.Contains(r.body, gone) {
			t.Errorf("the redrawn page offers %q:\n%s", gone, r.body)
		}
	}
	src, err := f.st.GetSource(ctx, "crm")
	must(t, err)
	if src.EnvFile != "" {
		t.Errorf("the source's env_file is %q after a refused giving", src.EnvFile)
	}
	notes, err := f.st.Notes(ctx, b.ID)
	must(t, err)
	for _, n := range notes {
		if strings.Contains(n.Text, value) {
			t.Errorf("note %d holds the value: %q", n.Seq, n.Text)
		}
	}
	v, err := f.st.Bead(ctx, b.ID)
	must(t, err)
	if len(v.Asks) != 1 || v.Asks[0].State != "open" || len(v.Asks[0].Given) != 0 {
		t.Fatalf("the ask: %+v, want it open and given nothing", v.Asks)
	}
}

// A login-input ask is a secret ask, so its card shows the weight first
// and the decline path instead of a giving, and a giving posted straight
// at the handler is refused as any secret ask's is: the value is handed
// to no waiting login, and is in no note.
func TestBeadSecretLoginGiveIsRefusedAsWeighty(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "mckean")
	ctx := context.Background()
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "mckean"))
	must(t, f.st.SetSetting(ctx, "operator", "mckean", "mckean"))
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: "the login", Stage: "new", Depot: "home"}, "mckean")
	must(t, err)
	seq, err := f.st.AddAsk(ctx, b.ID, store.Ask{Question: "The code the sign-in page showed", To: "mckean",
		Context: []string{"The login waits for what the sign-in page showed."},
		Secret:  &store.AskSecret{Login: "claude-a1b2c3d4"}}, "yardmaster")
	must(t, err)
	r := f.get("/beads/" + b.ID)
	for _, want := range []string{
		`a secret: INPUT, for the waiting login claude-a1b2c3d4`,
		`<p class="wv-ask__weight">WEIGHTY · credential:`,
		`This card is weighty and this window has no gate.`,
		`Give it with <code>yardr bead answer ` + b.ID + ` ` + strconv.FormatUint(seq, 10) + ` --secret</code>`,
		putAsideButton,
		`<button class="wv-btn" type="submit" name="action" value="decline" title="Say no to all options. The asker finds another way.">Decline</button>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the page lacks %q:\n%s", want, r.body)
		}
	}
	for _, gone := range []string{`type="password"`, `value="give"`} {
		if strings.Contains(r.body, gone) {
			t.Errorf("the weighty card offers %q:\n%s", gone, r.body)
		}
	}
	rev := revOf(t, f, b.ID)
	const value = "the-login-code"
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {strconv.FormatUint(seq, 10)},
		"secret-INPUT": {value}, "action": {"give"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "is weighty (credential)") || strings.Contains(r.body, value) {
		t.Fatalf("status %d, want the redrawn page with the yard's refusal and no value:\n%s", r.status, r.body)
	}
	if !strings.Contains(r.body, "This card is weighty and this window has no gate.") {
		t.Errorf("the redrawn page shows no decline path:\n%s", r.body)
	}
	notes, err := f.st.Notes(ctx, b.ID)
	must(t, err)
	for _, n := range notes {
		if strings.Contains(n.Text, value) {
			t.Errorf("note %d holds the value: %q", n.Seq, n.Text)
		}
	}
	if last := notes[len(notes)-1]; last.Kind == store.NoteAnswer {
		t.Errorf("the last note is %+v, want no answer", last)
	}
}

// A weighty mapping card's picks write a user's identity, which the yard
// refuses without its person's word that the weight was seen, and the
// page has no gate to ask for it: the card shows the weight first and
// the decline path with the terminal command instead of the pick buttons.
// The options still read as a list, and the words stay with Put aside and
// Decline, riding them as the reason.
func TestBeadMappingWeightyCard(t *testing.T) {
	t.Parallel()
	f, b, seq := mappingActYard(t)
	ctx := context.Background()
	ask := strconv.FormatUint(seq, 10)
	r := f.get("/beads/" + b.ID)
	if apiPage := f.get("/beads/"+b.ID, "Accept", "application/json"); strings.Contains(apiPage.body, "held-body-marker") {
		t.Fatalf("the page JSON carries the held body: %s", apiPage.body)
	}
	for _, want := range []string{
		`<p class="wv-ask__weight">WEIGHTY · as-user: lets calls or words count as a person&#39;s: a pick says which user U777 in talk is, and a delivery from them is then heard as that user&#39;s</p>`,
		`A message reached talk from U777 in channel C1. Who is this?`,
		`<h3 class="wv-ask__label">Held messages · 1</h3>`,
		`<pre class="wv-text wv-file">held-body-marker</pre>`,
		`<span class="wv-opt__n">1</span><span class="wv-opt__b"><span class="wv-opt__t">ada</span>`,
		`<span class="wv-opt__n">2</span><span class="wv-opt__b"><span class="wv-opt__t">mckean</span>`,
		`This card is weighty and this window has no gate. Approve it in footplate, or in a terminal on the yard's machine:`,
		`Approve it with <code>yardr bead answer ` + b.ID + ` ` + ask + ` &lt;n&gt;</code>`,
		`hx-preserve="true" name="words"`,
		putAsideButton,
		`<button class="wv-btn" type="submit" name="action" value="decline" title="Say no to all options. The asker finds another way.">Decline</button>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the page lacks %q:\n%s", want, r.body)
		}
	}
	for _, chooser := range choosers {
		if strings.Contains(r.body, chooser) {
			t.Errorf("the weighty card offers %q:\n%s", chooser, r.body)
		}
	}
	// A writing pick posted straight at the handler is still the yard's
	// to refuse: the redrawn page carries the refusal with the decline
	// path and no pick, and the ask stays open.
	rev := revOf(t, f, b.ID)
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "option": {"1"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "is weighty (as-user)") || !strings.Contains(r.body, "approve it where its weight is shown") {
		t.Fatalf("status %d, want the redrawn page with the yard's refusal:\n%s", r.status, r.body)
	}
	if !strings.Contains(r.body, "This card is weighty and this window has no gate.") || strings.Contains(r.body, `name="option"`) {
		t.Errorf("the redrawn page is no decline path:\n%s", r.body)
	}
	v, err := f.st.Bead(ctx, b.ID)
	must(t, err)
	if v.Asks[0].State != "open" {
		t.Fatalf("the ask is %s after a refused pick", v.Asks[0].State)
	}
	// Put aside keeps what the card has: the held message and the options stand
	// under the line that says when the card comes back.
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "action": {"later"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("put aside: status %d", r.status)
	}
	r = f.get("/beads/" + b.ID)
	for _, want := range []string{
		`<p class="wv-ask__later">Put aside until `,
		`<h3 class="wv-ask__label">Held messages · 1</h3>`,
		`<pre class="wv-text wv-file">held-body-marker</pre>`,
		`<span class="wv-opt__n">2</span><span class="wv-opt__b"><span class="wv-opt__t">mckean</span>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the card put aside lacks %q:\n%s", want, r.body)
		}
	}
	rev = revOf(t, f, b.ID)
	// Decline with words still posts, from the card put aside too: the words are
	// why not.
	r = f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "words": {"not now"}, "action": {"decline"}}, "Origin", f.ts.URL)
	if r.status != http.StatusSeeOther {
		t.Fatalf("decline: status %d", r.status)
	}
	v, err = f.st.Bead(ctx, b.ID)
	must(t, err)
	if v.Asks[0].State != "declined" || v.Asks[0].Words != "not now" {
		t.Errorf("the ask is %s with %q, want it declined with the words", v.Asks[0].State, v.Asks[0].Words)
	}
}

// A giving with no value, and one to an ask that asks for no secret, are
// refused with the page redrawn, and write nothing.
func TestBeadSecretGiveRefused(t *testing.T) {
	t.Parallel()
	f, b, seq := secretActYard(t)
	ctx := context.Background()
	rev := revOf(t, f, b.ID)
	ask := strconv.FormatUint(seq, 10)
	r := f.postForm("/beads/"+b.ID, url.Values{"rev": {rev}, "ask": {ask}, "action": {"give"}}, "Origin", f.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "CRM_TOKEN was not given") {
		t.Errorf("no value: status %d, want the redrawn page with why:\n%s", r.status, r.body)
	}
	v, err := f.st.Bead(ctx, b.ID)
	must(t, err)
	if v.Asks[0].State != "open" {
		t.Errorf("no value: the ask is %s", v.Asks[0].State)
	}
	f2, _ := talkFixture(t, "jo")
	b2, seq2 := actYard(t, f2, pickAsk())
	rev2 := revOf(t, f2, b2.ID)
	r = f2.postForm("/beads/"+b2.ID, url.Values{"rev": {rev2}, "ask": {strconv.FormatUint(seq2, 10)}, "action": {"give"}}, "Origin", f2.ts.URL)
	if r.status != 200 || !strings.Contains(r.body, "asks for no secret") {
		t.Errorf("no secret: status %d, want a refusal:\n%s", r.status, r.body)
	}
	v, err = f2.st.Bead(ctx, b2.ID)
	must(t, err)
	if v.Asks[0].State != "open" {
		t.Errorf("no secret: the ask is %s", v.Asks[0].State)
	}
}

// A bead page with more than six plain moves folds them behind one Move to
// ... control, which posts the pick as a button would; six stay flat
// buttons, and the JSON keeps the full list either way.
func TestBeadMoveFold(t *testing.T) {
	t.Parallel()
	foldYard := func(t *testing.T, stages ...string) (*fixture, *store.Bead) {
		t.Helper()
		f, _ := talkFixture(t, "jo")
		ctx := context.Background()
		must(t, func() error { _, err := f.st.AddUser(ctx, "jo", "jo"); return err }())
		must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "jo"))
		must(t, f.st.PutGroup(ctx, store.Group{Name: "decisions", Runner: "manual", Members: []string{"jo"}}, "jo"))
		for _, s := range append([]string{"backlog"}, stages...) {
			must(t, func() error {
				_, err := f.st.AddRoute(ctx, store.Route{Stage: s, Group: "decisions"}, "jo")
				return err
			}())
		}
		b, err := f.st.CreateBead(ctx, store.NewBead{Title: "a door", Stage: "backlog", Depot: "home"}, "jo")
		must(t, err)
		return f, b
	}
	// Seven plain moves fold behind one control.
	f, b := foldYard(t, "s1", "s2", "s3", "s4", "s5", "s6", "s7")
	r := f.get("/beads/" + b.ID)
	for _, want := range []string{
		`none: it may move to a stage with a matching route`,
		`<select class="wv-field" name="to" aria-label="Stage">`,
		`<option value="s3">Move to s3</option>`,
		`<button class="wv-btn" type="submit">Move to ...</button>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the folded page lacks %q:\n%s", want, r.body)
		}
	}
	if n := strings.Count(r.body, "<option value="); n != 7 {
		t.Errorf("the folded page holds %d options, want 7", n)
	}
	if strings.Contains(r.body, `<button class="wv-btn" type="submit" name="to"`) {
		t.Errorf("the folded page still lists buttons:\n%s", r.body)
	}
	// The one Move to ... button is what Enter in the note field presses, as
	// the person sees: no disabled default button stands before it.
	form := moveFormOf(t, r.body)
	first := defaultButton(form)
	_, disabled := first["disabled"]
	if strings.Contains(form, "wv-enter") || first == nil || disabled {
		t.Errorf("the folded form's first submit button is %v, want the enabled Move to ...:\n%s", first, form)
	}
	var folded web.BeadPage
	if r := f.get("/beads/"+b.ID, "Accept", "application/json"); json.Unmarshal([]byte(r.body), &folded) != nil {
		t.Fatal("the folded page is no JSON")
	} else if len(folded.Moves) != 7 {
		t.Errorf("the folded JSON holds %d moves, want 7", len(folded.Moves))
	}
	// The pick posts as a button press would.
	moved := f.postForm("/beads/"+b.ID, url.Values{"rev": {revOf(t, f, b.ID)}, "to": {"s3"}}, "Origin", f.ts.URL)
	if moved.status != http.StatusSeeOther {
		t.Fatalf("the folded pick: status %d, want 303:\n%s", moved.status, moved.body)
	}
	if b, err := f.st.GetBead(context.Background(), b.ID); err != nil {
		t.Fatal(err)
	} else if b.Stage != "s3" {
		t.Fatalf("the folded pick left the bead at %s", b.Stage)
	}
	// Six stay flat.
	f6, b6 := foldYard(t, "s1", "s2", "s3", "s4", "s5", "s6")
	r6 := f6.get("/beads/" + b6.ID)
	if strings.Contains(r6.body, "<select") {
		t.Errorf("six moves fold:\n%s", r6.body)
	}
	if n := strings.Count(r6.body, `<button class="wv-btn" type="submit" name="to"`); n != 6 {
		t.Errorf("six moves show %d buttons, want 6:\n%s", n, r6.body)
	}
	// Each has a button of its own, so the disabled one stands first.
	assertMoveEnter(t, r6.body)
}
