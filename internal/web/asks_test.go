package web_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/web"
)

// askFixture is a yard with an operator and a depot, ready for asks.
func askFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t)
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	must(t, f.st.SetSetting(ctx, "operator", "mckean", "me"))
	return f
}

func askBead(t *testing.T, f *fixture, title, stage string, labels ...string) *store.Bead {
	t.Helper()
	b, err := f.st.CreateBead(context.Background(), store.NewBead{
		Title: title, Stage: stage, Depot: "home", Labels: labels,
	}, "me")
	must(t, err)
	return b
}

func askOn(t *testing.T, f *fixture, id string, ask store.Ask) uint64 {
	t.Helper()
	seq, err := f.st.AddAsk(context.Background(), id, ask, "yardmaster")
	must(t, err)
	return seq
}

// askOf is the ask of the bead as the store gives it to mckean.
func askOf(t *testing.T, f *fixture, id string, seq uint64) store.BeadAsk {
	t.Helper()
	v, err := f.st.Bead(context.Background(), id, "mckean")
	must(t, err)
	i := slices.IndexFunc(v.Asks, func(a store.BeadAsk) bool { return a.Ask == seq })
	if i < 0 {
		t.Fatalf("bead %s has no ask %d: %+v", id, seq, v.Asks)
	}
	return v.Asks[i]
}

// What the ask card draws of its controls and its options (templates/ask.html),
// as a page says them: the buttons of its answer row (declineButton is
// approve_test.go's), the radio of an option with the label that is its row
// (the recommended one drawn chosen and marked, as the card marks it), the
// card's one answer button, and the row of an option that cannot be chosen,
// where the view does not act or a pick would be refused.
const (
	sendButton     = `<button class="wv-btn" type="submit" name="action" value="send">Send as a note</button>`
	putAsideButton = `<button class="wv-btn" type="submit" name="action" value="later">Put aside</button>`
	// pickWords is the words field's placeholder on a card with options.
	pickWords = `placeholder="Words with the pick, or alone as a note"`
)

// choosers are the parts that let a person choose or submit an option.
var choosers = []string{`type="radio"`, `name="option"`, `<label class="wv-opt`, `id="options-`, "wv-btn--primary", "data-idle"}

// optionSpans are the spans of an option's row: its number, its label with its
// consequence and, on the recommended one, its why under them and the mark at
// the row's right.
func optionSpans(n int, label, consequence, why string, rec bool) string {
	var c, w, tag string
	if consequence != "" {
		c = `<span class="wv-opt__c">` + consequence + `</span>`
	}
	if why != "" {
		w = `<span class="wv-opt__why"><span class="wv-opt__k">why</span> ` + why + `</span>`
	}
	if rec {
		tag = `<span class="wv-opt__tag">recommended</span>`
	}
	return fmt.Sprintf(`<span class="wv-opt__n">%d</span><span class="wv-opt__b"><span class="wv-opt__t">%s</span>%s%s</span>%s`, n, label, c, w, tag)
}

// optionID is the id of the radio of the ask's nth option.
func optionID(bead string, ask uint64, n int) string {
	return fmt.Sprintf("option-%s-%d-%d", bead, ask, n)
}

// answerButton is the card's one answer button, reading label as drawn.
func answerButton(label string) string {
	return `<button class="wv-btn wv-btn--primary" type="submit" data-idle="Answer">` + label + `</button>`
}

// pickRow is an option that can be chosen: its radio, which the recommended
// one has checked, and the label that is its row.
func pickRow(bead string, ask uint64, n int, label, consequence, why string, rec bool) string {
	class, checked := "wv-opt", ""
	if rec {
		class += " wv-opt--rec"
		checked = " checked"
	}
	id := optionID(bead, ask, n)
	return fmt.Sprintf(`<input class="wv-opt__in" type="radio" name="option" id="%s" value="%d" data-answer="Answer: %d · %s"%s><label class="%s" for="%s">%s</label>`,
		id, n, n, label, checked, class, id, optionSpans(n, label, consequence, why, rec))
}

func optionRow(n int, label, consequence, why string, rec bool) string {
	class := "wv-opt"
	if rec {
		class += " wv-opt--rec"
	}
	return fmt.Sprintf(`<div class="%s">%s</div>`, class, optionSpans(n, label, consequence, why, rec))
}

// pickOptions are the options pickAsk puts, as the card draws them where they
// can be chosen: the first recommended and chosen, the yard's own You decide
// last.
func pickOptions(bead string, ask uint64) []string {
	return []string{
		pickRow(bead, ask, 1, "Move them now", "all links point at the new source tonight", "the test passed", true),
		pickRow(bead, ask, 2, "After Friday", "keep the old source until the release is out", "", false),
		pickRow(bead, ask, 3, "You decide", "leave it to yardmaster", "", false),
	}
}

// cardsOf are the ask cards on the page's stage, each from its opening tag to
// its closing one, squashed.
func cardsOf(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	rest := squash(stageOf(t, body))
	for {
		// The class is wv-ask alone, or with the modifier of a card the yard
		// took by default.
		_, after, ok := strings.Cut(rest, `<article class="wv-ask`)
		if !ok {
			return out
		}
		card, next, _ := strings.Cut(after, `</article>`)
		out = append(out, `<article class="wv-ask`+card+`</article>`)
		rest = next
	}
}

// oneCard is the only ask card on the page's stage.
func oneCard(t *testing.T, body string) string {
	t.Helper()
	cards := cardsOf(t, body)
	if len(cards) != 1 {
		t.Fatalf("the stage has %d ask cards, want one:\n%s", len(cards), stageOf(t, body))
	}
	return cards[0]
}

// formsOf are the forms of a card, each from its opening tag to its closing
// one.
func formsOf(card string) []string {
	var out []string
	rest := card
	for {
		_, after, ok := strings.Cut(rest, "<form")
		if !ok {
			return out
		}
		form, next, _ := strings.Cut(after, "</form>")
		out = append(out, "<form"+form+"</form>")
		rest = next
	}
}

// submitter matches the start tag of a button or an input, which is where a
// form's submit buttons are found.
var submitter = regexp.MustCompile(`<(button|input)\b(?:[^>"']|"[^"]*"|'[^']*')*>`)

// defaultButton is the attributes of the form's default button, the first
// submit button in tree order, which is the one a browser presses when a
// person hits Enter in a text field. It is nil where the form has none.
func defaultButton(form string) map[string]string {
	for _, m := range submitter.FindAllStringSubmatch(form, -1) {
		a := startTags(m[0], m[1])[0]
		ty, typed := a["type"]
		// A button with no type submits, as an input of type submit or image
		// does; any other type submits nothing.
		if m[1] == "button" && typed && !strings.EqualFold(ty, "submit") ||
			m[1] == "input" && !strings.EqualFold(ty, "submit") && !strings.EqualFold(ty, "image") {
			continue
		}
		return a
	}
	return nil
}

func pickAsk() store.Ask {
	return store.Ask{
		Question: "Move the links now?",
		To:       "mckean",
		Context: []string{
			"The links file declares the new source.",
			"The old source goes away Friday.",
		},
		Options: []store.AskOption{
			{Label: "Move them now", Consequence: "all links point at the new source tonight"},
			{Label: "After Friday", Consequence: "keep the old source until the release is out"},
		},
		Recommend: 1,
		Why:       "the test passed",
	}
}

// A bead with an open ask and no other wait stands in the home list: the
// question first, the bead small, the recommendation and the age faint.
// It counts as a need, not a fault.
func TestHomeNeedsAsk(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new")
	askOn(t, f, b.ID, pickAsk())

	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 || h.Attention[0].Bead != b.ID {
		t.Fatalf("attention %+v, want the asked bead", h.Attention)
	}
	w := h.Attention[0]
	if len(w.Why) != 1 || w.Why[0].Kind != "ask" || w.Why[0].Text != "Move the links now?" {
		t.Fatalf("why %+v, want the ask's question", w.Why)
	}
	wantNote := "The links file declares the new source.\nThe old source goes away Friday."
	if w.Why[0].Note != wantNote {
		t.Errorf("note %q, want the ask's context", w.Why[0].Note)
	}
	// No new field: the reason's JSON is kind, text and note, as before,
	// and the waiting bead carries no topic.
	var l struct {
		Waits []struct {
			Why []map[string]any `json:"why"`
		} `json:"waits"`
		Attn []map[string]any `json:"-"`
	}
	r := f.get("/line", "Accept", "application/json")
	if err := json.Unmarshal([]byte(r.body), &l); err != nil {
		t.Fatal(err)
	}
	for k := range l.Waits[0].Why[0] {
		if k != "kind" && k != "text" && k != "note" {
			t.Errorf("the ask reason's JSON has %q", k)
		}
	}
	var home map[string]any
	r = f.get("/", "Accept", "application/json")
	if err := json.Unmarshal([]byte(r.body), &home); err != nil {
		t.Fatal(err)
	}
	attn, _ := home["attention"].([]any)
	if len(attn) != 1 {
		t.Fatalf("attention has %d rows, want one", len(attn))
	}
	for k := range attn[0].(map[string]any) {
		switch k {
		case "bead", "title", "depot", "stage", "since", "why":
		default:
			t.Errorf("the waiting bead's JSON has %q", k)
		}
	}

	body := f.get("/").body
	s := answerSection(t, body)
	if !strings.Contains(s, `<h1 class="wv-answer">1 waits for you</h1>`) || !strings.Contains(s, "1 to decide.") {
		t.Errorf("the answer is %q, want one to decide and no fault", s)
	}
	// The list's row says the question first, the bead and its title under
	// it, and who asked; the age ends it in rust.
	rows := section2(t, listSections(t, body), "Waits for you").rows
	if len(rows) != 1 || rows[0].href != "/beads/"+b.ID || rows[0].name != "Move the links now?" || rows[0].dot != "wait" ||
		len(rows[0].lines) != 2 || rows[0].lines[0] != b.ID+" · a door" || rows[0].lines[1] != "asked by yardmaster" {
		t.Errorf("the ask's row is %+v", rows)
	}
	// The stage stands the ask whole, once, with its age in the head.
	card := oneCard(t, body)
	if !strings.Contains(card, `<span>yardmaster asks you</span><span class="wv-ask__age">ask `) || !strings.Contains(card, ` · `) ||
		!strings.Contains(card, ` ago</span>`) {
		t.Errorf("the card's head says no asker, no ask number or no age: %s", card)
	}
	for _, not := range []string{"held", "All waiting"} {
		if strings.Contains(s, not) {
			t.Errorf("the ask's stage has %q", not)
		}
	}
	_ = ctx
}

// The card on the stage stands whole, as on its bead's page: the head, the
// question, the about line that names the bead, the context lines, each option
// with its consequence as the pick button, and the recommendation labelled
// under its own row.
func TestHomeNeedsAskDetail(t *testing.T) {
	t.Parallel()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new")
	if body := f.get("/").body; strings.Contains(body, "wv-ask") {
		t.Errorf("a bead with no ask has a card: %s", body)
	}
	seq := askOn(t, f, b.ID, pickAsk())

	// The view does not act, so the options are rows to read and nothing
	// posts.
	card := oneCard(t, f.get("/").body)
	for _, want := range []string{
		`id="ask-` + b.ID + `-` + strconv.FormatUint(seq, 10) + `">`,
		`<p class="wv-ask__head"><span class="wv-dot wv-dot--wait"></span><span>yardmaster asks you</span><span class="wv-ask__age">ask ` + strconv.FormatUint(seq, 10) + ` · `,
		`<h2 class="wv-ask__q">Move the links now?</h2>`,
		`<p class="wv-ask__about"><a class="wv-id" href="/beads/` + b.ID + `">` + b.ID + `</a><span>a door</span><span>in new</span></p>`,
		`<ul class="wv-ctx"><li>The links file declares the new source.</li><li>The old source goes away Friday.</li></ul>`,
		optionRow(1, "Move them now", "all links point at the new source tonight", "the test passed", true),
		optionRow(2, "After Friday", "keep the old source until the release is out", "", false),
		// The yard's own last pick, the shape a card stored before
		// yardr-17bj keeps: it stands as a plain row, recommended by
		// nobody.
		optionRow(3, "You decide", "leave it to yardmaster", "", false),
		// It says how to answer, since it offers no way to here.
		`<p class="wv-ask__text">This view reads only. To answer here: <code>yardr settings set web_as &lt;you&gt;</code>, then <code>yardr web stop &amp;&amp; yardr web start</code>. Or in a terminal: <code>yardr bead answer ` +
			b.ID + ` ` + strconv.FormatUint(seq, 10) + ` &lt;n&gt;</code>.</p>`,
	} {
		if !strings.Contains(card, want) {
			t.Errorf("the home ask lacks %q:\n%s", want, card)
		}
	}
	for _, foreign := range []string{"<form", "<button", `type="radio"`, "Recommended:", "Recommends", "to approve:", "need-ask", `class="options"`} {
		if strings.Contains(card, foreign) {
			t.Errorf("the read-only ask shows %q", foreign)
		}
	}
	// A view that acts answers with the options as a choice, the recommended
	// one chosen, and one button that answers it.
	g, _ := talkFixture(t, "jo")
	gb, gseq := actYard(t, g, pickAsk())
	acting := oneCard(t, g.get("/").body)
	for _, want := range append(pickOptions(gb.ID, gseq), answerButton("Answer: 1 · Move them now")) {
		if !strings.Contains(acting, want) {
			t.Errorf("the acting card lacks %q:\n%s", want, acting)
		}
	}
	if !strings.Contains(acting, `<form class="wv-ask__form" method="post" action="/beads/`) {
		t.Errorf("the acting card posts to no bead:\n%s", acting)
	}
	if strings.Contains(acting, "This view reads only") {
		t.Errorf("the acting card says the view reads only:\n%s", acting)
	}
}

// One card stands on the stage, whole: the oldest ask of the first asked wait
// of the list, whatever else waits before it or asks after it. Every other
// asked wait has its row in the list, which opens its bead's page.
func TestHomeStandsOneCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	older := askBead(t, f, "the older ask", "new")
	askOn(t, f, older.ID, store.Ask{Question: "Older bead's question?", To: "mckean", Context: []string{"older."}})
	newer := askBead(t, f, "the newer ask", "new")
	askOn(t, f, newer.ID, store.Ask{Question: "Newer bead's first?", To: "mckean", Context: []string{"first."}})
	askOn(t, f, newer.ID, store.Ask{Question: "Newer bead's second?", To: "mckean", Context: []string{"second."}})
	// The bead that began to wait last stands first in the list, and it has no
	// ask: the card is of the first row that has one.
	held := askBead(t, f, "held, not asked", "new")
	_, err := f.st.SetHold(ctx, held.ID, true, store.Expect{}, "me")
	must(t, err)

	for _, path := range []string{"/", "/line"} {
		body := f.get(path).body
		rows := section2(t, listSections(t, body), "Waits for you").rows
		if len(rows) != 3 || rows[0].href != "/beads/"+held.ID || rows[1].href != "/beads/"+newer.ID || rows[2].href != "/beads/"+older.ID {
			t.Fatalf("%s: Waits for you holds %+v, want the held bead, the newer asked bead, then the older", path, rows)
		}
		card := oneCard(t, body)
		if !strings.Contains(card, `<h2 class="wv-ask__q">Newer bead&#39;s first?</h2>`) || !strings.Contains(card, `<li>first.</li>`) ||
			!strings.Contains(card, `href="/beads/`+newer.ID+`"`) {
			t.Errorf("%s: the card is not the oldest ask of the first asked row:\n%s", path, card)
		}
		for _, not := range []string{"Newer bead&#39;s second?", "Older bead&#39;s question?", "second.", "older."} {
			if strings.Contains(stageOf(t, body), not) {
				t.Errorf("%s: the stage has %q, which is no card's of the one standing", path, not)
			}
		}
		// The other asked wait is a row, a tap from its bead's page.
		if row := rows[2]; row.name != "Older bead's question?" || row.dot != "wait" {
			t.Errorf("%s: the older asked wait's row is %+v", path, row)
		}
	}
}

// The card's typed words and its choice are kept through a read of the page
// again, which the live pages make at every event: the words field and the
// options' list have ids that the next read gives them again, and the read lets
// those stand, so a person's typing and the option they chose survive what
// arrives. The form around them is not kept: its revision is the bead's as of
// the read, and a form kept past the next event would post a stale one,
// refused again at every retry.
func TestAskCardKeepsItsWords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, _ := talkFixture(t, "jo")
	b, seq := actYard(t, f, pickAsk())
	field := regexp.MustCompile(`<input class="wv-field" type="text" id="(words-[^"]*)" hx-preserve="true" name="words"`)
	rev := regexp.MustCompile(`<input type="hidden" name="rev" value="([^"]*)">`)
	want := fmt.Sprintf("words-%s-%d", b.ID, seq)
	options := fmt.Sprintf(`<ol class="wv-opts" id="options-%s-%d" hx-preserve="true">`, b.ID, seq)
	first := map[string]string{}
	for _, path := range []string{"/", "/line", "/beads/" + b.ID} {
		card := oneCard(t, f.get(path).body)
		m := field.FindStringSubmatch(card)
		if m == nil || m[1] != want {
			t.Errorf("%s: the card's words field is not %q with hx-preserve: %s", path, want, card)
			continue
		}
		if !strings.Contains(card, options) {
			t.Errorf("%s: the card's options are not kept by %q: %s", path, options, card)
		}
		if n := strings.Count(card, "hx-preserve"); n != 2 {
			t.Errorf("%s: %d elements of the card are kept, want the words field and the options' list: %s", path, n, card)
		}
		first[path] = rev.FindStringSubmatch(card)[1]
	}
	// The bead changes between two reads: the field keeps its id, so the read
	// leaves what is typed in it, and the form's revision is the fresh one.
	must(t, f.st.AddNote(ctx, b.ID, "something happened", "builder"))
	for _, path := range []string{"/", "/line", "/beads/" + b.ID} {
		card := oneCard(t, f.get(path).body)
		if m := field.FindStringSubmatch(card); m == nil || m[1] != want {
			t.Errorf("%s: the next read gives the words field another id: %s", path, card)
		}
		if !strings.Contains(card, options) {
			t.Errorf("%s: the next read gives the options' list another id: %s", path, card)
		}
		if now := rev.FindStringSubmatch(card)[1]; now == first[path] || now != revOf(t, f, b.ID) {
			t.Errorf("%s: the form's revision is %q after the bead changed, want the fresh %q (was %q)", path, now, revOf(t, f, b.ID), first[path])
		}
	}
	// A dot is valid in a depot and bead id, but htmx treats it as a class
	// selector when it looks up a preserved field by #id.
	dotted, _ := talkFixture(t, "jo")
	_, err := dotted.st.AddUser(ctx, "jo", "jo")
	must(t, err)
	must(t, dotted.st.PutDepot(ctx, store.Depot{Name: "my.depot", Base: "origin/main"}, "jo"))
	dottedBead, err := dotted.st.CreateBead(ctx, store.NewBead{
		ID: "my.depot-1", Title: "a dotted bead", Stage: "new", Depot: "my.depot",
	}, "jo")
	must(t, err)
	ask := pickAsk()
	ask.To = "jo"
	dottedAsk, err := dotted.st.AddAsk(ctx, dottedBead.ID, ask, "yardmaster")
	must(t, err)
	dottedCard := oneCard(t, dotted.get("/beads/"+dottedBead.ID).body)
	dottedID := fmt.Sprintf("words-my_depot-1-%d", dottedAsk)
	if m := field.FindStringSubmatch(dottedCard); m == nil || m[1] != dottedID {
		t.Errorf("a dotted bead's words field is not selector-safe id %q: %s", dottedID, dottedCard)
	}
	if !strings.Contains(dottedCard, fmt.Sprintf(`id="ask-my_depot-1-%d"`, dottedAsk)) {
		t.Errorf("a dotted bead's ask id is not selector-safe: %s", dottedCard)
	}
	if !strings.Contains(dottedCard, fmt.Sprintf(`id="options-my_depot-1-%d" hx-preserve`, dottedAsk)) ||
		!strings.Contains(dottedCard, fmt.Sprintf(`id="option-my_depot-1-%d-1"`, dottedAsk)) {
		t.Errorf("a dotted bead's options' ids are not selector-safe: %s", dottedCard)
	}
}

// Enter in a text field of an ask card presses its form's default button, the
// first submit button in tree order. So each form of a card opens with a
// button of its own, and it is never the card's answer button or an approval,
// which a person who only typed words did not choose and cannot take back. It
// does what the card's words button does, Send as a note where there are
// options and Answer where there are none, and on a secret card it gives.
// Where the card has none of those it is disabled, which makes Enter submit
// nothing. Home and the line draw the same forms, and on a card with neither
// pick nor approval their first button used to be Put aside.
func TestAskCardEnterPressesNoPickAndNoApproval(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// build is a yard with the card in it, as a way to read a page of it,
		// and the bead the card is on.
		build func(t *testing.T) (read func(path string) string, bead string)
		// stands is a control the card draws on its bead's page that Enter
		// must not press, one the default button used to be or could have
		// been.
		stands string
		// onBead and away list the default button of each of the card's
		// forms in order, on its bead's page and away from it, on home and on
		// the line. Each is the action the button carries, or "" for the
		// disabled one.
		onBead, away []string
	}{
		{"options and words", func(t *testing.T) (func(string) string, string) {
			f, _ := talkFixture(t, "jo")
			b, _ := actYard(t, f, pickAsk())
			return func(path string) string { return f.get(path).body }, b.ID
		}, answerButton("Answer: 1 · Move them now"), []string{"send"}, []string{"send"}},
		{"words alone", func(t *testing.T) (func(string) string, string) {
			f, _ := talkFixture(t, "jo")
			b, _ := actYard(t, f, store.Ask{Question: "What should it say?", Context: []string{"the sign."}})
			return func(path string) string { return f.get(path).body }, b.ID
		}, `value="answer"`, []string{"answer"}, []string{"answer"}},
		{"a secret given on its page", func(t *testing.T) (func(string) string, string) {
			y := newApproveYard(t, true)
			y.putCRM(false)
			b := y.bead("the crm key")
			y.askSecret(b.ID, "jo")
			tok := y.token("jo@example.net")
			return func(path string) string { return y.surfaceBody(path, tok) }, b.ID
		}, `value="give"`, []string{"give"}, []string{""}},
		{"a secret given elsewhere", func(t *testing.T) (func(string) string, string) {
			f, b, _ := secretActYard(t)
			return func(path string) string { return f.get(path).body }, b.ID
		}, `value="later"`, []string{""}, []string{""}},
		{"a run card", func(t *testing.T) (func(string) string, string) {
			y := newApproveYard(t, true)
			b := y.bead("raise the session limit")
			y.askRun(b.ID, "jo", "settings", "set", "max_sessions", "20")
			tok := y.token("jo@example.net")
			return func(path string) string { return y.surfaceBody(path, tok) }, b.ID
		}, `value="approve"`, []string{""}, []string{""}},
		{"a setup card", func(t *testing.T) (func(string) string, string) {
			y := newApproveYard(t, true)
			servesSetupmail(y.own)
			b := y.bead("set up mail")
			y.askSetup(b.ID, "drafts")
			tok := y.token("jo@example.net")
			return func(path string) string { return y.surfaceBody(path, tok) }, b.ID
		}, `value="approve"`, []string{""}, []string{""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			read, bead := c.build(t)
			for i, s := range approveSurfaces {
				want := c.away
				if i == 0 {
					want = c.onBead
				}
				card := oneCard(t, read(s.path(bead)))
				if i == 0 && !strings.Contains(card, c.stands) {
					t.Errorf("%s: the card lacks %q, so the test shows nothing:\n%s", s.name, c.stands, card)
				}
				forms := formsOf(card)
				if len(forms) != len(want) {
					t.Errorf("%s: the card has %d forms, want %d:\n%s", s.name, len(forms), len(want), card)
					continue
				}
				for n, form := range forms {
					b := defaultButton(form)
					if b == nil || b["class"] != "wv-enter" {
						t.Errorf("%s, form %d: the first submit button is %v, want the wv-enter button:\n%s", s.name, n+1, b, form)
						continue
					}
					// It is out of the tab order and out of a screen reader's
					// reach, and nothing hides it: a browser may pass over a
					// default button that is hidden.
					if b["tabindex"] != "-1" || b["aria-hidden"] != "true" {
						t.Errorf("%s, form %d: the default button is in the tab order or in a screen reader's reach: %v", s.name, n+1, b)
					}
					if _, hidden := b["hidden"]; hidden || b["style"] != "" {
						t.Errorf("%s, form %d: the default button is hidden: %v", s.name, n+1, b)
					}
					_, disabled := b["disabled"]
					switch {
					case want[n] == "" && (!disabled || b["name"] != "" || b["value"] != ""):
						t.Errorf("%s, form %d: the default button is %v, want it disabled, with no name", s.name, n+1, b)
					case want[n] != "" && (disabled || b["name"] != "action" || b["value"] != want[n]):
						t.Errorf("%s, form %d: the default button is %v, want action %q", s.name, n+1, b, want[n])
					}
				}
			}
		})
	}
	// The button is out of sight and takes no room. No rule gives it a display
	// or hides it, since some browsers then skip implicit submission.
	rule := cssRule(t, ".wv-enter")
	for _, want := range []string{"position: absolute;", "width: 1px;", "height: 1px;", "overflow: hidden;", "clip-path: inset(50%);"} {
		if !strings.Contains(rule, want) {
			t.Errorf(".wv-enter lacks %s: %s", want, rule)
		}
	}
	if strings.Contains(rule, "display") {
		t.Errorf(".wv-enter sets display, which some browsers then skip as a default button: %s", rule)
	}
}

// A bead that both waits and carries an open ask stands once, fault first:
// the held lead, then the question. It counts once, as a fault, and its ask is
// the card the stage stands.
func TestHomeNeedsAskAndFault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new")
	_, err := f.st.SetHold(ctx, b.ID, true, store.Expect{}, "me")
	must(t, err)
	askOn(t, f, b.ID, pickAsk())

	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 {
		t.Fatalf("attention has %d rows, want one", len(h.Attention))
	}
	w := h.Attention[0]
	if len(w.Why) != 2 || w.Why[0].Kind != "held" || w.Why[1].Kind != "ask" {
		t.Fatalf("why %+v, want the hold first and the ask after", w.Why)
	}
	body := f.get("/").body
	s := answerSection(t, body)
	if !strings.Contains(s, "1 waits for you") || !strings.Contains(s, "1 held.") || strings.Contains(s, "to decide") {
		t.Errorf("the answer is %q: the bead counts once, as a fault", s)
	}
	// One row in the list: the fault first, then the question where the
	// note would stand.
	rows := section2(t, listSections(t, body), "Waits for you").rows
	if len(rows) != 1 || rows[0].name != "a door" || len(rows[0].lines) != 2 ||
		rows[0].lines[0] != "held by me" || rows[0].lines[1] != "Move the links now?" {
		t.Errorf("the row is %+v, want the hold first and the question after", rows)
	}
	if !strings.Contains(oneCard(t, body), `<h2 class="wv-ask__q">Move the links now?</h2>`) {
		t.Error("the stage does not stand the held bead's ask")
	}
}

// /line stands the same card as the home page, whole, never folded: its stage
// is the overview.
func TestLineAskContext(t *testing.T) {
	t.Parallel()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new")
	askOn(t, f, b.ID, pickAsk())

	got := waiting(lineJSON(t, f))
	if len(got) != 1 || len(got[0].Why) != 1 || got[0].Why[0].Kind != "ask" {
		t.Fatalf("/line waits %+v, want the ask", got)
	}
	home, line := oneCard(t, f.get("/").body), oneCard(t, f.get("/line").body)
	// The ages are of the moment each page was drawn.
	if sameWhole(home) != sameWhole(line) {
		t.Errorf("/line's card is not home's:\n%s\n%s", line, home)
	}
	for _, want := range []string{
		`<h2 class="wv-ask__q">Move the links now?</h2>`,
		`<li>The links file declares the new source.</li>`,
		`<li>The old source goes away Friday.</li>`,
		optionRow(1, "Move them now", "all links point at the new source tonight", "the test passed", true),
	} {
		if !strings.Contains(line, want) {
			t.Errorf("/line lacks %q", want)
		}
	}
	// The card is not folded under its question any more, and the question
	// stands in the card and Decide's list alone.
	text := squash(f.get("/line").body)
	for _, not := range []string{"<details class=\"wait-ask\"", "fold-closed", "Recommended:", "Recommends", "to approve:"} {
		if strings.Contains(text, not) {
			t.Errorf("/line shows %q", not)
		}
	}
	if n := strings.Count(text, "Move the links now?"); n != 2 {
		t.Errorf("/line says the question %d times, want twice: the card and its row of Decide's list", n)
	}
}

// The card does not claim a recommendation it has none of. An ask with no
// options wants words, and one with options but no recommendation leaves every
// option an unmarked row.
func TestHomeNeedsAskRecommend(t *testing.T) {
	t.Parallel()
	t.Run("words", func(t *testing.T) {
		f := askFixture(t)
		words := askBead(t, f, "words", "new")
		askOn(t, f, words.ID, store.Ask{
			Question: "What should the greeting say?", To: "mckean",
			Context: []string{"the greeting."},
		})
		card := oneCard(t, f.get("/").body)
		for _, not := range []string{"wv-opts", "wv-opt__tag", "recommended", "words wanted"} {
			if strings.Contains(card, not) {
				t.Errorf("the words card has %q: %s", not, card)
			}
		}
	})
	t.Run("plain", func(t *testing.T) {
		f := askFixture(t)
		plain := askBead(t, f, "plain", "new")
		askOn(t, f, plain.ID, store.Ask{
			Question: "Which colour?", To: "mckean", Context: []string{"the door."},
			Options: []store.AskOption{
				{Label: "Red", Consequence: "paint it red"},
				{Label: "Blue", Consequence: "paint it blue"},
			},
		})
		card := oneCard(t, f.get("/").body)
		for _, not := range []string{"Recommended:", "recommended", "wv-opt--rec", "wv-opt__tag", "wv-opt__why"} {
			if strings.Contains(card, not) {
				t.Errorf("the unrecommended card names a recommendation with %q: %s", not, card)
			}
		}
		for _, want := range []string{optionRow(1, "Red", "paint it red", "", false), optionRow(2, "Blue", "paint it blue", "", false)} {
			if !strings.Contains(card, want) {
				t.Errorf("the unrecommended card lacks %q", want)
			}
		}
	})
}

// The web stays flat and names the bead's first topic label on the card's
// about line where there is one, without its prefix.
func TestHomeNeedsAskTopic(t *testing.T) {
	t.Parallel()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new", "topic:linear-out", "area:web")
	askOn(t, f, b.ID, pickAsk())
	card := oneCard(t, f.get("/").body)
	if want := `<span>in new</span><span>linear-out</span></p>`; !strings.Contains(card, want) {
		t.Errorf("the card's about line lacks %q: %s", want, card)
	}
	if strings.Contains(card, "topic:") || strings.Contains(card, "area:") {
		t.Error("the card shows the raw label")
	}
	// A bead with no topic label says none: the line ends with its stage.
	g := askFixture(t)
	nolabel := askBead(t, g, "no label", "new")
	askOn(t, g, nolabel.ID, pickAsk())
	card = oneCard(t, g.get("/").body)
	if want := `<span>in new</span></p>`; !strings.Contains(card, want) || strings.Contains(card, "Everything else") {
		t.Errorf("a bead with no topic has an about line that is not its stage's: %s", card)
	}
}

// A stage card put now reads whole on Home and its bead's page: the frozen
// bead header, the moves, and no You decide. Its about line names the bead's
// topic, never the stage the yard put it for. A card put before keeps its
// You decide pick: the partial renders stored options either way, and a
// hand ask stores the same You-decide-last shape, pinned in
// TestHomeNeedsAskDetail (the store's TestStageAnswerYouDecide pins the old
// card's stored shape).
func TestStageCardNewShape(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(home, "flows", "work"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "flows", "work", "review.md"), []byte(`Review the diff.

## Ask
kind: choice
question: Where should this bead go next?
context:
- The builder asked for a decision; the question is in their note.
- The branch is ready to review either way.
recommend: 1
why: The question is small and the branch is green.
done: The bead moves to approved with your words as the note.
changes: The bead goes back for changes.
`), 0o644))
	api, own := storetest.NewOwnedIn(t, home)
	srv, err := web.NewServer(api, home, nil)
	must(t, err)
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { shut(ts) })
	f := &fixture{t: t, client: testClient(t), st: api, own: own, ts: ts, home: home}
	f.signIn(srv, srv.ActAs("mckean"))
	ctx := context.Background()
	must(t, api.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "mckean"))
	must(t, api.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"))
	must(t, api.SetSetting(ctx, store.NameSetting, "depot", "mckean"))
	fl, err := store.ParseFlow("new -> review\nreview -> review | approved on done | new on changes\napproved -> merged\nmerged terminal\n")
	must(t, err)
	fl.Name = "work"
	_, err = api.PutFlow(ctx, *fl, "mckean")
	must(t, err)
	must(t, api.SetFlowPointer(ctx, "home", "", "work", "mckean"))
	must(t, api.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"mckean"}}, "mckean"))
	_, err = api.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "mckean")
	must(t, err)
	fresh, err := api.CreateBead(ctx, store.NewBead{Title: "a door", Stage: "new", Depot: "home", Labels: []string{"topic:web-view"}}, "mckean")
	must(t, err)
	if _, err := api.Advance(ctx, fresh.ID, "review", store.Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	// The new card: the frozen header, the moves, and no You decide. Its
	// head names the bead's topic, not the review stage it was put for.
	v, err := api.Bead(ctx, fresh.ID)
	must(t, err)
	if len(v.Asks) != 1 {
		t.Fatalf("the bead has %d asks, want the stage's one", len(v.Asks))
	}
	seq := v.Asks[0].Ask
	why := "The question is small and the branch is green."
	s := oneCard(t, f.get("/").body)
	for _, want := range []string{
		`<span>in review</span><span>web-view</span></p>`,
		`<h2 class="wv-ask__q">Where should this bead go next? — ` + fresh.ID + `: a door</h2>`,
		`<li>Bead: ` + fresh.ID + ` — a door (branch yard/` + fresh.ID + `)</li>`,
		`<span>yard asks you</span>`,
		pickRow(fresh.ID, seq, 1, "done", "The bead moves to approved with your words as the note.", why, true),
		pickRow(fresh.ID, seq, 2, "changes", "The bead goes back for changes.", "", false),
		answerButton("Answer: 1 · done"),
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the new stage card lacks %q", want)
		}
	}
	if strings.Contains(s, "You decide") {
		t.Errorf("the new stage card offers You decide:\n%s", s)
	}
	// It reads the same on its bead's page, under the ask line.
	page := f.get("/beads/" + fresh.ID).body
	if !strings.Contains(page, `<span>yard asks you</span><span class="wv-ask__age">ask `) ||
		!strings.Contains(page, `— `+fresh.ID+`: a door</h2>`) {
		t.Errorf("the bead page lacks the card's head and frozen header:\n%s", page)
	}
	if strings.Contains(page, "You decide") {
		t.Errorf("the bead page offers You decide:\n%s", page)
	}
}

// An ask in the backlog stands in the home list: it waits on the operator
// in particular, where a backlog otherwise waits on no one.
func TestHomeNeedsAskBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	must(t, f.st.PutGroup(ctx, store.Group{Name: "decisions", Runner: "manual"}, "me"))
	fl, err := store.ParseFlow("backlog -> new\nnew -> merged\nmerged terminal\n")
	must(t, err)
	fl.Name = "code"
	_, err = f.st.PutFlow(ctx, *fl, "me")
	must(t, err)
	must(t, f.st.SetFlowPointer(ctx, "home", "", "code", "me"))
	b, err := f.st.CreateBead(ctx, store.NewBead{Title: "queued", Stage: "backlog", Depot: "home"}, "me")
	must(t, err)
	askOn(t, f, b.ID, pickAsk())
	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 || h.Attention[0].Bead != b.ID {
		t.Fatalf("attention %+v, want the asked backlog bead", h.Attention)
	}
	if s := answerSection(t, f.get("/").body); !strings.Contains(s, b.ID) {
		t.Error("the home list names no asked backlog bead")
	}
}

// Only an open ask to the operator stands: answered, declined, put aside,
// addressed elsewhere, and on a closed bead stand in no row. One on a crew
// journal stands as any does, though the journal is no work and the yard
// view lists none; an ended one there stands in no row either.
func TestHomeNeedsAskOnlyOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	open := askBead(t, f, "open", "new")
	askOn(t, f, open.ID, pickAsk())

	answered := askBead(t, f, "answered", "new")
	seq := askOn(t, f, answered.ID, pickAsk())
	must(t, f.st.AddAnswer(ctx, answered.ID, store.Answer{Ask: seq, Option: 1}, "mckean"))

	declined := askBead(t, f, "declined", "new")
	seq = askOn(t, f, declined.ID, pickAsk())
	must(t, f.st.AddAnswer(ctx, declined.ID, store.Answer{Ask: seq, Decline: true, Words: "not mine"}, "mckean"))

	aside := askBead(t, f, "aside", "new")
	seq = askOn(t, f, aside.ID, pickAsk())
	must(t, f.st.AddAnswer(ctx, aside.ID, store.Answer{Ask: seq, Later: true}, "mckean"))

	other := askBead(t, f, "other", "new")
	askOn(t, f, other.ID, store.Ask{
		Question: "Someone else's?", To: "ada", Context: []string{"not ours."},
	})

	shut := askBead(t, f, "shut", "new")
	askOn(t, f, shut.ID, pickAsk())
	_, err := f.st.CloseBead(ctx, shut.ID, "done", store.Expect{}, "me")
	must(t, err)

	crew, err := f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr",
		Config: map[string]any{"kind": "claude"}}, "mckean")
	must(t, err)
	askOn(t, f, crew.Journal, pickAsk())
	ended := askOn(t, f, crew.Journal, pickAsk())
	must(t, f.st.TakeBackAsk(ctx, crew.Journal, ended, "the login ended", "yardmaster"))
	// It has waited since its ask, whatever its crew member writes after.
	q, err := f.st.UserAsks(ctx, "mckean", "mckean")
	must(t, err)
	i := slices.IndexFunc(q.Open, func(o store.OpenAsk) bool { return o.Bead == crew.Journal })
	if i < 0 {
		t.Fatalf("the queue %+v lacks the journal's ask", q.Open)
	}
	_, err = f.st.Journal(ctx, "yardmaster", store.NoteJournal, "dear diary", "yardmaster")
	must(t, err)

	ids := func(ws []web.Waiting) []string {
		var out []string
		for _, w := range ws {
			out = append(out, w.Bead)
		}
		slices.Sort(out)
		return out
	}
	want := []string{open.ID, crew.Journal}
	slices.Sort(want)
	h := homeJSON(t, f, "/")
	if got := ids(h.Attention); !slices.Equal(got, want) {
		t.Fatalf("attention %+v, want the open ask and the journal's", h.Attention)
	}
	if got := ids(waiting(lineJSON(t, f))); !slices.Equal(got, want) {
		t.Fatalf("/line waits %v, want the open ask and the journal's %v", got, want)
	}
	// Two wait, and the one card the stage stands is of the journal's or the
	// open bead's: whichever of them waited last.
	body := f.get("/").body
	if page := answerSection(t, body); !strings.Contains(page, "2 wait for you") ||
		(!strings.Contains(page, `href="/beads/`+crew.Journal+`">`) && !strings.Contains(page, `href="/beads/`+open.ID+`">`)) {
		t.Errorf("the overview is %q, want two waits and a card of the open ask or the journal's", page)
	}
	if rows := section2(t, listSections(t, body), "Waits for you").rows; len(rows) != 2 {
		t.Errorf("Waits for you has %d rows, want the open ask's and the journal's", len(rows))
	}
	for _, w := range h.Attention {
		if w.Bead != crew.Journal {
			continue
		}
		if w.Title != "Journal of yardmaster" || w.Stage != "journal" || len(w.Why) != 1 ||
			w.Why[0].Kind != "ask" || w.Why[0].Text != pickAsk().Question || !w.Since.Equal(q.Open[i].Since) {
			t.Fatalf("the journal's row %+v, want its one open ask, waiting since %v", w, q.Open[i].Since)
		}
	}
}

// One row per waiting bead: two open asks stand once on home, with the
// oldest question, and both on /line with their context.
func TestHomeNeedsAskTwice(t *testing.T) {
	t.Parallel()
	f := askFixture(t)
	b := askBead(t, f, "a door", "new")
	askOn(t, f, b.ID, pickAsk())
	askOn(t, f, b.ID, store.Ask{
		Question: "And the windows?", To: "mckean", Context: []string{"the windows."},
	})
	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 || len(h.Attention[0].Why) != 2 {
		t.Fatalf("attention %+v, want one row with both asks", h.Attention)
	}
	s := oneCard(t, f.get("/").body)
	if rows := section2(t, listSections(t, f.get("/").body), "Waits for you").rows; len(rows) != 1 {
		t.Fatalf("the bead stands in %d rows, want one", len(rows))
	}
	if !strings.Contains(s, "Move the links now?") || strings.Contains(s, "And the windows?") {
		t.Error("home shows not the oldest question alone")
	}
	if !strings.Contains(s, "The old source goes away Friday.") || strings.Contains(s, "the windows.") {
		t.Error("home shows not the oldest ask's context alone")
	}
	got := waiting(lineJSON(t, f))
	if len(got) != 1 || len(got[0].Why) != 2 {
		t.Fatalf("/line waits %+v, want both asks", got)
	}
	body := f.get("/").body
	if tile := tileOf(t, body, "/"); !strings.Contains(tile, `title="1 waits for you" aria-label="Decide, 1 waits for you"`) ||
		!strings.Contains(tile, `<span class="wv-badge" aria-hidden="true">1</span>`) {
		t.Errorf("two asks on one bead do not count once in Decide: %s", tile)
	}
	if strings.Contains(body, `title="Crew —`) {
		t.Errorf("Crew carries a badge where the view acts as no user: %s", railOf(t, body))
	}
	if tile := tileOf(t, body, "/flows"); strings.Contains(tile, "wv-badge") {
		t.Errorf("Lines carries a badge: %s", tile)
	}
	// A held asked bead stands once, and a held bead with no ask waits too:
	// the badge counts what waits, the asks among it.
	ctx := context.Background()
	must(t, func() error { _, err := f.st.SetHold(ctx, b.ID, true, store.Expect{}, "me"); return err }())
	plain := askBead(t, f, "a plain door", "new")
	must(t, func() error { _, err := f.st.SetHold(ctx, plain.ID, true, store.Expect{}, "me"); return err }())
	body = f.get("/").body
	if tile := tileOf(t, body, "/"); !strings.Contains(tile, `title="2 wait for you"`) {
		t.Errorf("a held asked bead and a held bead with no ask do not count as two waits: %s", tile)
	}
	// The numeral caps above nine; the accessible name retains the count.
	for i := 0; i < 9; i++ {
		extra := askBead(t, f, "another bead", "new")
		askOn(t, f, extra.ID, store.Ask{Question: "Move it?", To: "mckean", Context: []string{"The shed is full."}})
	}
	body = f.get("/").body
	if tile := tileOf(t, body, "/"); !strings.Contains(tile, `title="11 wait for you" aria-label="Decide, 11 wait for you"`) ||
		!strings.Contains(tile, `<span class="wv-badge" aria-hidden="true">9&#43;</span>`) {
		t.Errorf("eleven waiting beads do not use the capped badge: %s", tile)
	}
}

// The ask helpers: whether the bead carries one, its oldest ask, and whether
// something stops it, which an ask alone does not.
func TestWaitingAsk(t *testing.T) {
	t.Parallel()
	ask := web.Reason{Kind: "ask", Text: "Move them now?", Recommend: 1, Options: []store.AskOption{{Label: "Move them now"}}}
	held := web.Reason{Kind: "held", Text: "held by me"}
	manual := web.Reason{Kind: "manual", Text: "waits for decisions in decide"}
	if w := (web.Waiting{Bead: "b", Stage: "new", Why: []web.Reason{ask}}); !w.HasAsk() ||
		w.FirstAsk() == nil || w.FirstAsk().Text != "Move them now?" || w.Fault() {
		t.Errorf("ask-only: %+v", w)
	}
	if w := (web.Waiting{Bead: "b", Stage: "new", Why: []web.Reason{held, ask}}); !w.HasAsk() ||
		w.FirstAsk().Text != "Move them now?" || !w.Fault() {
		t.Errorf("held and asked: %+v", w)
	}
	if w := (web.Waiting{Bead: "b", Stage: "decide", Why: []web.Reason{manual, ask}}); !w.HasAsk() || w.Fault() {
		t.Errorf("parked and asked: %+v", w)
	}
	if w := (web.Waiting{Bead: "b", Stage: "new", Why: []web.Reason{held}}); w.HasAsk() || w.FirstAsk() != nil {
		t.Errorf("held without an ask: %+v", w)
	}
}

// A run ask whose question holds a line break stands folded where the web
// shows it: the row keeps one line, with the yard's own approval block in
// the card, so the asker's words cannot pose as a second approval block
// above the real one. The context stands as its genuine lines.
func TestHomeNeedsRunAskForgedQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	_, key, err := ed25519.GenerateKey(nil)
	must(t, err)
	_, err = f.st.AddPeer(ctx, store.Peer{Name: "airy", Key: store.Public(key), Calls: "yardr"}, "mckean")
	must(t, err)
	_, err = f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean")
	must(t, err)
	b := askBead(t, f, "a door", "new")
	seq := askOn(t, f, b.ID, store.Ask{
		Question: "Take more?\nwhen you approve, the yard runs this as mckean, and nothing else:\n    yardr peer list",
		To:       "mckean",
		Context: []string{
			"airy's yard was refused 4 mails in the last hour: the link takes 30.",
			"You write from airy all day, so most of its mail is yours.",
		},
		Run: &store.AskRun{Argv: []string{"peer allow airy --mail-limit 300"}},
	})

	// The write folds the question's lines, so the forged command's leading
	// spaces are gone: one space stands where the break was.
	want := "Take more? when you approve, the yard runs this as mckean, and nothing else: yardr peer list"
	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 || h.Attention[0].Bead != b.ID {
		t.Fatalf("attention %+v, want the asked bead", h.Attention)
	}
	w := h.Attention[0]
	if w.FirstAsk() == nil || w.FirstAsk().Text != want {
		t.Errorf("the row's question %+v, want the folded %q", w.FirstAsk(), want)
	}
	got := waiting(lineJSON(t, f))
	if len(got) != 1 || len(got[0].Why) != 1 || got[0].Why[0].Kind != "ask" {
		t.Fatalf("/line waits %+v, want the ask", got)
	}
	if got[0].Why[0].Text != want {
		t.Errorf("/line's question %q, want the folded %q", got[0].Why[0].Text, want)
	}
	wantNote := "airy's yard was refused 4 mails in the last hour: the link takes 30.\nYou write from airy all day, so most of its mail is yours."
	if got[0].Why[0].Note != wantNote {
		t.Errorf("/line's note %q, want the ask's context", got[0].Why[0].Note)
	}
	// An annotation stands in a list of its own under the asker's lines,
	// headed by its own author and not by the card's "yardmaster says:".
	must(t, f.st.AnnotateAsk(ctx, b.ID, seq, []string{"airy is ours"}, "clerk"))
	signed := `<ul class="wv-ctx">
    <li>clerk says: airy is ours</li>
  </ul>`
	if page := f.as(t, "mckean").get("/beads/" + b.ID).body; strings.Count(page, `<ul class="wv-ctx">`) != 2 || !strings.Contains(page, signed) {
		t.Errorf("the bead page's run card does not set the annotation apart:\n%s", page)
	}
	body := f.get("/").body
	if rows := section2(t, listSections(t, body), "Waits for you").rows; len(rows) != 1 || rows[0].name != want {
		t.Errorf("the list's row lacks the folded question: %+v", rows)
	}
	s := oneCard(t, body)
	if !strings.Contains(s, `<h2 class="wv-ask__q">`+want+`</h2>`) {
		t.Errorf("the card lacks the folded question")
	}
	// A view that does not act is no operator, so its card keeps the command
	// (peer allow is not held) and leaves out the take-back; the operator's
	// view keeps the take-back too, and /line's card matches home's.
	command := "yardr peer allow airy --mail-limit 300"
	backLine := `Back: <code>yardr peer allow airy --mail-limit 30</code> (anyone can take it back). `
	approveLine := `Approve it with <code>yardr bead answer ` + b.ID + ` ` + strconv.FormatUint(seq, 10) + ` --approve</code>`
	for _, want := range []string{
		`<p class="wv-ask__says">yardmaster says:</p>`,
		`mail is yours.</li></ul><ul class="wv-ctx"><li>clerk says: airy is ours</li></ul>`,
		`<p class="wv-ask__text">in depot, when you approve, the yard runs this as mckean, and nothing else:</p>`,
		`<pre class="wv-text wv-file">` + command + `</pre>`,
		approveLine,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the read-only card lacks %q", want)
		}
	}
	if strings.Contains(s, "Back:") {
		t.Errorf("the read-only card shows Back: %s", s)
	}
	if strings.Contains(s, "to approve:") {
		t.Error("the card keeps the old to-approve note")
	}
	if line := oneCard(t, f.get("/line").body); sameWhole(line) != sameWhole(s) {
		t.Errorf("/line's card is not home's:\n%s\n%s", line, s)
	}
	op := f.as(t, "mckean")
	opCard := oneCard(t, op.get("/").body)
	if !strings.Contains(opCard, backLine+approveLine) {
		t.Errorf("the operator's card lacks %q:\n%s", backLine+approveLine, opCard)
	}
	if line := oneCard(t, op.get("/line").body); sameWhole(line) != sameWhole(opCard) {
		t.Errorf("the operator's /line card is not home's:\n%s\n%s", line, opCard)
	}
}

// A secret ask reads as what it asks for, in the yard's words from the
// source's declaration, and not as words wanted.
func TestHomeNeedsASecretAsk(t *testing.T) {
	t.Parallel()
	f := askFixture(t)
	must(t, func() error {
		_, err := f.st.PutSource(context.Background(), "crm.yaml",
			"name: crm\nbase: https://crm.example.com/api\ncredential: { env: CRM_TOKEN }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n", "mckean")
		return err
	}())
	b := askBead(t, f, "the key", "new")
	askOn(t, f, b.ID, store.Ask{Question: "The API key for the CRM", To: "mckean",
		Context: []string{"Create one in its settings."}, Secret: &store.AskSecret{Source: "crm"}})
	s := answerSection(t, f.get("/").body)
	if !strings.Contains(s, "a secret: CRM_TOKEN, for the source crm (https://crm.example.com)") || strings.Contains(s, "words wanted") {
		t.Errorf("the secret ask's row: %s", s)
	}
	// What the value reaches stands on the card, in the lines the terminal's
	// card has.
	for _, want := range []string{
		"lands in: the source's env_file, or sources/crm.env in the yard's home when it has none",
		"read by: declared calls (yardr call crm ...) and the source's check, from the file at each call",
		"not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew",
	} {
		if !strings.Contains(html.UnescapeString(s), want) {
			t.Errorf("the secret ask's row lacks %q: %s", want, s)
		}
	}
	if strings.Contains(html.UnescapeString(s), "pack's sign-in") {
		t.Errorf("a secret ask without login shows a sign-in: %s", s)
	}
	// A credential with login steps renders them above Reach on both Home
	// (Waiting.Card) and the bead page (BeadPage.Card).
	f2, _ := talkFixture(t, "mckean")
	ctx := context.Background()
	must(t, f2.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	must(t, f2.st.SetSetting(ctx, "operator", "mckean", "me"))
	must(t, func() error {
		_, err := f2.st.PutSource(ctx, "gog.yaml",
			"name: gog\nbase: https://gog.example.com\ncredential:\n  env: GOG_TOKEN\n  mint: [GOG_ACCOUNT]\n  login:\n    run: [gog auth login, gog auth export]\n    paste: paste the export into the sign-in card for this account\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n", "mckean")
		return err
	}())
	b2 := askBead(t, f2, "the gog account", "new")
	askOn(t, f2, b2.ID, store.Ask{Question: "Your gog account", To: "mckean",
		Context: []string{"Sign in first."}, Secret: &store.AskSecret{Source: "gog"}})
	for _, page := range []struct{ name, body string }{
		{"home", html.UnescapeString(answerSection(t, f2.get("/").body))},
		{"bead", html.UnescapeString(f2.get("/beads/" + b2.ID).body)},
	} {
		runWant := "the connector's sign-in, shown only and never run by the yard: run gog auth login; then gog auth export"
		pasteWant := "the connector's sign-in: paste the export into the sign-in card for this account"
		reachWant := "lands in: the source's env_file, or sources/gog.env in the yard's home when it has none"
		runAt, pasteAt, reachAt := strings.Index(page.body, runWant), strings.Index(page.body, pasteWant), strings.Index(page.body, reachWant)
		if runAt < 0 || pasteAt < 0 || reachAt < 0 || !(runAt < pasteAt && pasteAt < reachAt) {
			t.Errorf("%s page lacks the pack's sign-in above Reach (run=%d paste=%d reach=%d):\n%s", page.name, runAt, pasteAt, reachAt, page.body)
		}
	}
}

// A code card shows the code the yard holds in memory for it, large and
// selectable under the question, to its operator on the overview and on its
// bead's page, each answered never to be stored; once the yard holds it no
// more, both show the refusal in its place, and never the code. A card the
// operator put aside stands as long as its login waits on it, so its own page
// and its bead's show the code too, and the overview lists it as a row with none.
func TestCodeCardShowsTheHeldCode(t *testing.T) {
	t.Parallel()
	const code, asideCode = "ABCD-1234", "WXYZ-9876"
	f, _ := talkFixture(t, "mckean")
	ctx := context.Background()
	must(t, f.st.PutDepot(ctx, store.Depot{Name: "home", Base: "origin/main"}, "me"))
	must(t, f.st.SetSetting(ctx, "operator", "mckean", "me"))
	// signIn is a bead with the yard's code card on it, whose login holds
	// secret for the card, as the daemon's lead does, until forget is called.
	signIn := func(title, secret string) (*store.Bead, uint64, func()) {
		t.Helper()
		b := askBead(t, f, title, "new")
		seq, err := f.st.AddAsk(ctx, b.ID, store.Ask{Question: "Sign in to Codex and type the code this card shows", To: "mckean",
			Context:   []string{"Sign in on this page: https://auth.openai.com/codex/device"},
			Options:   []store.AskOption{{Label: "Done", Consequence: "the login goes on by itself once you have typed it"}},
			ShowsCode: true}, "yard")
		must(t, err)
		held, stop := context.WithCancel(ctx)
		shown := make(chan error, 1)
		go func() { shown <- f.st.ShowLoginCode(held, b.ID, seq, secret) }()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			if _, err := f.st.LoginCode(ctx, b.ID, seq, "mckean"); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Fatalf("the code was never held: %v", err)
			}
		}
		return b, seq, func() { stop(); <-shown }
	}
	b, _, forget := signIn("the sign-in", code)
	const gone = "This code is gone: the login it was for has ended."
	pages := func() map[string]resp {
		return map[string]resp{"the overview": f.get("/"), "the bead's page": f.get("/beads/" + b.ID)}
	}
	for name, r := range pages() {
		if !strings.Contains(r.body, `<p class="wv-ask__code">`+code+`</p>`) || strings.Contains(r.body, gone) {
			t.Errorf("%s does not show the code: %s", name, r.body)
		}
		if got := r.header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s is answered with Cache-Control %q, want no-store", name, got)
		}
	}
	// A browser without the view's cookie acts as nobody: the overview still
	// lists the operator's cards for it, but never their code.
	stranger := *f
	stranger.client, stranger.session = testClient(t), nil
	for name, target := range map[string]string{"the overview": "/", "the bead's page": "/beads/" + b.ID} {
		if r := stranger.get(target); strings.Contains(r.body, code) {
			t.Errorf("%s shows the code to a browser without the view's cookie: %s", name, r.body)
		}
	}
	forget()
	for name, r := range pages() {
		if strings.Contains(r.body, code) || !strings.Contains(r.body, `<p class="wv-ask__text">`+gone+`</p>`) {
			t.Errorf("%s once the code is gone: %s", name, r.body)
		}
	}

	// The card put aside has a bead of its own, so its pages hold no other
	// card's refusal line.
	asideBead, asideSeq, forgetAside := signIn("the sign-in put aside", asideCode)
	must(t, f.st.AddAnswer(ctx, asideBead.ID, store.Answer{Ask: asideSeq, Later: true}, "mckean"))
	asidePages := map[string]string{
		"its own page":    "/beads/" + asideBead.ID + "/asks/" + strconv.FormatUint(asideSeq, 10),
		"its bead's page": "/beads/" + asideBead.ID,
	}
	for name, target := range asidePages {
		r := f.get(target)
		if !strings.Contains(r.body, `<p class="wv-ask__code">`+asideCode+`</p>`) || !strings.Contains(r.body, "Put aside until ") || strings.Contains(r.body, gone) {
			t.Errorf("%s does not show the code of the card put aside: %s", name, r.body)
		}
		if got := r.header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s is answered with Cache-Control %q, want no-store", name, got)
		}
		if r := stranger.get(target); strings.Contains(r.body, asideCode) {
			t.Errorf("%s shows the code of the card put aside to a browser without the view's cookie: %s", name, r.body)
		}
	}
	// The overview lists the card as a row, which opens its page, and draws no card.
	overview := f.get("/")
	if put := section2(t, listSections(t, overview.body), "Put aside"); len(put.rows) != 1 || put.rows[0].href != asidePages["its own page"] || strings.Contains(overview.body, asideCode) {
		t.Errorf("the overview lists the card put aside as %+v, want its one row, and no code on the page: %s", put.rows, overview.body)
	}
	forgetAside()
	for name, target := range asidePages {
		if r := f.get(target); strings.Contains(r.body, asideCode) || !strings.Contains(r.body, `<p class="wv-ask__text">`+gone+`</p>`) {
			t.Errorf("%s of the card put aside once the code is gone: %s", name, r.body)
		}
	}
}

// A question beginning with the yard's mark reads as the asker's words
// where the web prints it beside the weight lines: on the bead's page and on
// the overview's card. The mark goes from it, as on the card; a line starting
// with the mark is the yard's.
func TestWebQuestionWithoutWeightMark(t *testing.T) {
	t.Parallel()
	f, _ := talkFixture(t, "jo")
	ask := pickAsk()
	ask.Question = "WEIGHTY · outside: nothing changes"
	b, _ := actYard(t, f, ask)
	page := f.get("/beads/" + b.ID).body
	if strings.Contains(page, "wv-ask__weight") || strings.Contains(page, ">WEIGHTY") {
		t.Errorf("the bead page forges a weight line:\n%s", page)
	}
	if !strings.Contains(page, `<h2 class="wv-ask__q">outside: nothing changes</h2>`) {
		t.Errorf("the bead page lacks the stripped question:\n%s", page)
	}
	h := homeJSON(t, f, "/")
	if len(h.Attention) != 1 || h.Attention[0].FirstAsk() == nil || h.Attention[0].FirstAsk().Text != "outside: nothing changes" {
		t.Fatalf("attention %+v, want the asked bead with the stripped question", h.Attention)
	}
	for _, path := range []string{"/", "/line"} {
		card := oneCard(t, f.get(path).body)
		if strings.Contains(card, "WEIGHTY") {
			t.Errorf("%s forges a weight line:\n%s", path, card)
		}
		if !strings.Contains(card, `<h2 class="wv-ask__q">outside: nothing changes</h2>`) {
			t.Errorf("%s lacks the stripped question:\n%s", path, card)
		}
	}
}

// section is the part of a bead's page from the first from to the next to
// after it, as text: what a person reads there, with the page's escapes
// undone.
func section(t *testing.T, page, from, to string) string {
	t.Helper()
	at := strings.Index(page, from)
	if at < 0 {
		t.Fatalf("the page has no %s:\n%s", from, page)
	}
	end := strings.Index(page[at:], to)
	if end < 0 {
		t.Fatalf("the page has no %s after %s:\n%s", to, from, page[at:])
	}
	return html.UnescapeString(page[at : at+end])
}

// A note of kind ask is JSON in its text, and so is the answer to it. The
// bead's page reads them as words, as `yardr prime` does, on a view that does
// not act and on one that does: the question, whom it is to, the context, the
// options by label and how the ask stands (open, answered with the pick, put
// aside, declined, taken back, a run ask's command as text), in the notes and
// in the history line. An answer is read inside its ask. The page's JSON keeps
// the notes as stored, and home's feed, whose entries are made by the reader
// the history's are, says each by the first line of the ask's words.
func TestBeadPageReadsAsksAsWords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	_, key, err := ed25519.GenerateKey(nil)
	must(t, err)
	_, err = f.st.AddPeer(ctx, store.Peer{Name: "airy", Key: store.Public(key), Calls: "yardr"}, "mckean")
	must(t, err)
	_, err = f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean")
	must(t, err)
	answer := func(ans store.Answer) func(id string, seq uint64) {
		return func(id string, seq uint64) {
			t.Helper()
			ans.Ask = seq
			must(t, f.st.AddAnswer(ctx, id, ans, "mckean"))
		}
	}
	// "#" stands for the ask's seq, which is the note's.
	pick := []string{
		"The links file declares the new source.", "The old source goes away Friday.",
		"1. Move them now - all links point at the new source tonight (recommended: the test passed)",
		"2. After Friday - keep the old source until the release is out",
	}
	cases := []struct {
		name  string
		ask   store.Ask
		after func(id string, seq uint64)
		// head starts the ask's words, and the history line of each note
		// of it: the answer's says the ask it belongs to.
		head string
		// notes are what else the notes log reads, and answers how many
		// notes an ask has beside its own.
		notes   []string
		answers int
	}{
		{name: "open", ask: pickAsk(), head: "ask # · open · to mckean · asked by yardmaster", notes: pick},
		{name: "answered", ask: pickAsk(), after: answer(store.Answer{Option: 2, Words: "the release is out"}),
			head: "ask # · answered · to mckean", answers: 1, notes: append([]string{"mckean picked 2 (After Friday): the release is out"}, pick...)},
		{name: "put aside", ask: pickAsk(), after: answer(store.Answer{Later: true}),
			head: "ask # · put aside until ", answers: 1, notes: []string{"back sooner if yardmaster writes"}},
		{name: "declined", ask: pickAsk(), after: answer(store.Answer{Decline: true, Words: "not this week"}),
			head: "ask # · declined · to mckean", answers: 1, notes: []string{"mckean declined to decide this: not this week"}},
		{name: "taken back", ask: pickAsk(), head: "ask # · taken back · to mckean", answers: 1,
			after: func(id string, seq uint64) { must(t, f.st.TakeBackAsk(ctx, id, seq, "asked in error", "yardmaster")) },
			notes: []string{"taken back by yardmaster: asked in error"}},
		{name: "run", ask: store.Ask{Question: "Take more?", To: "mckean", Context: []string{"airy's yard was refused 4 mails in the last hour."},
			Run: &store.AskRun{Argv: []string{"peer allow airy --mail-limit 300"}}},
			head: "ask # · open · to mckean", notes: []string{
				"yardmaster says: airy's yard was refused 4 mails in the last hour.",
				"when you approve, the yard runs this as mckean, and nothing else:", "yardr peer allow airy --mail-limit 300"}},
	}
	views := []struct {
		name string
		f    *fixture
	}{{"a view that does not act", f}, {"a view that acts", f.as(t, "mckean")}}
	for _, c := range cases {
		b := askBead(t, f, c.name, "new")
		seq := askOn(t, f, b.ID, c.ask)
		if c.after != nil {
			c.after(b.ID, seq)
		}
		at := func(s string) string { return strings.ReplaceAll(s, "#", strconv.FormatUint(seq, 10)) }
		for _, v := range views {
			page := v.f.get("/beads/" + b.ID).body
			// No JSON of an ask or of an answer stands anywhere on the page.
			for _, raw := range []string{`{"question"`, `{"ask"`} {
				if strings.Contains(html.UnescapeString(page), raw) {
					t.Errorf("%s, %s: the page carries %s", c.name, v.name, raw)
				}
			}
			notes := section(t, page, `id="notes"`, `id="folds"`)
			wants := append([]string{at(c.head), c.ask.Question}, c.notes...)
			for _, want := range wants {
				if !strings.Contains(notes, at(want)) {
					t.Errorf("%s, %s: the notes lack %q:\n%s", c.name, v.name, at(want), notes)
				}
			}
			if n := strings.Count(notes, `<li class="wv-note">`); n != 1 {
				t.Errorf("%s, %s: the notes draw %d notes, want the ask alone with its %d answers in it", c.name, v.name, n, c.answers)
			}
			// The ask's note says the ask in the history, and each answer to it
			// the ask's first line, which says how it stands: the question
			// stands once.
			history := section(t, page, `id="fold-history-`+b.ID+`"`, `</details>`)
			if n, want := strings.Count(history, at(c.head)), 1+c.answers; n != want || strings.Count(history, c.ask.Question) != 1 {
				t.Errorf("%s, %s: the history says %q %d times, want %d, and the question once:\n%s", c.name, v.name, at(c.head), n, want, history)
			}
		}
		// The page's JSON keeps what the yard stored: the ask's own JSON in
		// the notes, and in the history the words the page draws.
		var p web.BeadPage
		r := f.get("/beads/"+b.ID, "Accept", "application/json")
		if err := json.Unmarshal([]byte(r.body), &p); err != nil || len(p.Notes) != 1+c.answers {
			t.Fatalf("%s: the page's JSON has %d notes (%v), want %d: %s", c.name, len(p.Notes), err, 1+c.answers, r.body)
		}
		if ask, err := store.ParseAsk(p.Notes[0]); err != nil || ask.Question != c.ask.Question {
			t.Errorf("%s: the page's JSON note is %q (%v), want the stored ask", c.name, p.Notes[0].Text, err)
		}
		// In the history the ask's own entry is the one that says its question,
		// and each answer's is the ask's first line alone.
		var noted []string
		for _, ch := range p.History {
			if ch.Bead == b.ID && ch.Kind == "noted" {
				noted = append(noted, ch.Note)
			}
		}
		if len(noted) != 1+c.answers {
			t.Fatalf("%s: %d noted entries in the history, want %d: %q", c.name, len(noted), 1+c.answers, noted)
		}
		asked := 0
		for _, note := range noted {
			switch {
			case !strings.HasPrefix(note, at(c.head)):
				t.Errorf("%s: the history's noted entry says %q, want the ask's words from %q", c.name, note, at(c.head))
			case strings.Contains(note, c.ask.Question):
				asked++
			case strings.Contains(note, "\n"):
				t.Errorf("%s: the answer's entry says %q, want the ask's first line alone", c.name, note)
			}
		}
		if asked != 1 {
			t.Errorf("%s: %d noted entries say the question, want the ask's own alone: %q", c.name, asked, noted)
		}
		// Home's feed is not the history: its entry is a line, so it says the ask
		// by the first line of its words alone, which names the ask and how it
		// stands, and says each answer to it by the same line. No JSON stands in
		// it, and no question cut at the entry's width.
		var feed []string
		for _, e := range homeJSON(t, f, "/").Events {
			if e.Bead == b.ID && e.Kind == "noted" {
				feed = append(feed, e.Note)
			}
		}
		if len(feed) != 1+c.answers {
			t.Fatalf("%s: home's feed has %d noted entries, want %d: %q", c.name, len(feed), 1+c.answers, feed)
		}
		for _, note := range feed {
			if !strings.HasPrefix(note, at(c.head)) || strings.ContainsAny(note, "\n{") || note != feed[0] {
				t.Errorf("%s: home's feed says the note %q, want the ask's first line from %q, the same for each note of it", c.name, note, at(c.head))
			}
		}
	}
}

// What the store cannot read as an ask is left as it stands: a note of kind
// ask whose text does not parse is drawn and said as it was written, never
// dropped, and an answer that names no ask of the bead is no part of one.
// An answer an ask takes in is said by its ask, from the pick it holds, with
// its writer marked as mail is marked, and so is an annotation it takes in, and every mark of direction in the
// asker's words goes. No call of the store writes such notes, so they are
// built here.
func TestReadAsksLeavesWhatItCannotReadAsItStands(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	note := func(seq uint64, kind, author, text string) store.Note {
		return store.Note{Seq: seq, Kind: kind, Author: author, At: now, Text: text}
	}
	notes := []store.Note{
		note(1, store.NoteAsk, "yardmaster", `{"question":"Move\u202e the links now?","to":"mckean","context":["The old source goes away."],"options":[{"label":"Now","consequence":"all links move"}]}`),
		note(2, store.NoteAsk, "yardmaster", "not json at all"),
		note(3, store.NoteAnswer, "ada@airy", `{"ask":1,"option":1}`),
		note(4, store.NoteAnswer, "mckean", `{"ask":2,"option":1}`),
		note(5, store.NoteAnswer, "mckean", `{"ask":99,"option":1}`),
		note(6, store.NoteAnswer, "mckean", "not json either"),
		note(7, store.NoteNote, "mckean", "a plain note"),
		note(8, store.NoteAsk, "yardmaster", "not json\nand two lines"),
		note(9, store.NoteAskSays, "clerk", `{"ask":1,"lines":["the copy is kept"]}`),
	}
	for _, marks := range []map[string]string{nil, {"ada@airy": "ada"}} {
		a := web.ReadAsks(notes, now, marks)
		words := a.Words(1)
		for _, want := range []string{"ask 1 · answered · to mckean", "Move the links now?", "1. Now - all links move",
			store.MarkedAuthor("ada@airy", marks) + " picked 1 (Now)", "\n  clerk says: the copy is kept\n"} {
			if !strings.Contains(words, want) {
				t.Errorf("marks %v: the ask's words lack %q:\n%s", marks, want, words)
			}
		}
		if strings.ContainsRune(words, '\u202e') || strings.Contains(words, `{"`) {
			t.Errorf("marks %v: the ask's words carry a mark of direction or its JSON:\n%s", marks, words)
		}
		// The answer is in its ask and says its ask's first line; every other
		// note is said as it was written, an ask that does not parse among
		// them, and none is dropped from the words that stand for it.
		head, _, _ := strings.Cut(words, "\n")
		if !a.Folded(3) || a.Of(notes[2]) != head || a.Of(notes[0]) != words {
			t.Errorf("marks %v: the answer 3 is not folded into its ask: folded %v, says %q, want the ask's first line", marks, a.Folded(3), a.Of(notes[2]))
		}
		if !a.Folded(9) || a.Head(notes[8]) != head {
			t.Errorf("marks %v: the annotation 9 is not folded into its ask: folded %v, says %q", marks, a.Folded(9), a.Head(notes[8]))
		}
		// Where one line is all there is room for, the ask says its first line
		// and the answer in it the same, and what is no ask of the bead is still
		// said as it was written, whole, not cut to its first line.
		if a.Head(notes[0]) != head || a.Head(notes[2]) != head {
			t.Errorf("marks %v: the ask says %q on a line and its answer %q, want the ask's first line %q", marks, a.Head(notes[0]), a.Head(notes[2]), head)
		}
		for _, n := range notes[3:8] {
			if a.Folded(n.Seq) || a.Of(n) != n.Text || a.Head(n) != n.Text {
				t.Errorf("marks %v: note %d (%s) is folded (%v) or says %q, or %q on a line, want its text as it stands", marks, n.Seq, n.Kind, a.Folded(n.Seq), a.Of(n), a.Head(n))
			}
		}
		if a.Words(2) != "" || a.Of(notes[1]) != "not json at all" || a.Head(notes[1]) != "not json at all" {
			t.Errorf("marks %v: the ask that does not parse reads %q and says %q, %q on a line, want it as it stands", marks, a.Words(2), a.Of(notes[1]), a.Head(notes[1]))
		}
	}
}

// One card stands at its own address. The open ask to the viewer is the ask
// card with its form, which posts to the bead as the bead's page does, and an
// answer given there is taken as one given there. Once decided, the same
// address reads the ask's words with what was picked and by whom, and draws
// nothing to press; so does an ask put to someone else. Nothing else of the
// bead stands on the page. An ask the bead does not have, an address that
// names it in another spelling and a bead that is not there answer 404.
func TestAskPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	acting := f.as(t, "mckean")
	b := askBead(t, f, "Move the links", "new", "topic:links")
	seq := askOn(t, f, b.ID, pickAsk())
	other := pickAsk()
	other.To = "jo"
	_, err := f.st.AddUser(ctx, "jo", "mckean")
	must(t, err)
	theirs := askOn(t, f, b.ID, other)
	addr := fmt.Sprintf("/beads/%s/asks/%d", b.ID, seq)

	r := acting.get(addr)
	if r.status != http.StatusOK {
		t.Fatalf("GET %s: %d:\n%s", addr, r.status, r.body)
	}
	for _, want := range []string{
		`<h1 class="wv-title">ask ` + strconv.FormatUint(seq, 10) + `</h1>`,
		`href="/beads/` + b.ID + `"`, "Move the links now?", "The old source goes away Friday.",
		`<form class="wv-ask__form" method="post" action="/beads/` + b.ID + `">`,
		pickRow(b.ID, seq, 1, "Move them now", "all links point at the new source tonight", "the test passed", true),
		answerButton("Answer: 1 · Move them now"),
		`<span>links</span>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the open card lacks %q:\n%s", want, r.body)
		}
	}
	for _, not := range []string{`id="notes"`, `hx-post=`, fmt.Sprintf("ask %d · open · to jo", theirs)} {
		if strings.Contains(r.body, not) {
			t.Errorf("the open card's page carries %q:\n%s", not, r.body)
		}
	}
	// A limit on a pick is part of what picking the option does, so the card
	// draws it in the consequence.
	limited := askBead(t, f, "a limited yes", "new")
	once := pickAsk()
	once.Options[0].Uses = 1
	onceSeq := askOn(t, f, limited.ID, once)
	want := pickRow(limited.ID, onceSeq, 1, "Move them now", "all links point at the new source tonight (good once)", "the test passed", true)
	if body := acting.get(fmt.Sprintf("/beads/%s/asks/%d", limited.ID, onceSeq)).body; !strings.Contains(body, want) {
		t.Errorf("the card of a limited ask lacks %q:\n%s", want, body)
	}
	// Picked and used, its bead's page says what is left with a line a use, and
	// draws no use as a note of its own.
	must(t, f.st.AnswerAsk(ctx, limited.ID, onceSeq, 1, "", "mckean", false, nil, 0))
	must(t, f.st.UseAsk(ctx, limited.ID, onceSeq, "move the first half", "yardmaster"))
	if body := acting.get("/beads/" + limited.ID).body; !strings.Contains(body, "good once · used up") ||
		!strings.Contains(body, "by yardmaster: move the first half") || strings.Count(body, "move the first half") != 1 {
		t.Errorf("the page of a bead with a used pick:\n%s", body)
	}

	// The card's form, as its page draws it, answers the ask.
	form := url.Values{"rev": {revOf(t, acting, b.ID)}, "ask": {strconv.FormatUint(seq, 10)}, "option": {"1"}}
	if r := acting.postForm("/beads/"+b.ID, form, "Origin", acting.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("the card's answer: %d:\n%s", r.status, r.body)
	}

	// An ask the person put aside is still theirs to answer until it comes
	// back: its address draws it as the open card does, with the line that says
	// when and every button kept, its bead's page draws it too, and a pick
	// posted from it is taken. Another's, put aside, stays words to read.
	// Each is put aside once both are asked: the asker's next note on the bead
	// brings an ask put aside back.
	aside, theirAside := askOn(t, f, b.ID, pickAsk()), askOn(t, f, b.ID, other)
	must(t, f.st.AddAnswer(ctx, b.ID, store.Answer{Ask: aside, Later: true}, "mckean"))
	must(t, f.st.AddAnswer(ctx, b.ID, store.Answer{Ask: theirAside, Later: true}, "jo"))
	back := *askOf(t, f, b.ID, aside).ReturnAt
	asideAddr := fmt.Sprintf("/beads/%s/asks/%d", b.ID, aside)
	r = acting.get(asideAddr)
	if r.status != http.StatusOK {
		t.Fatalf("GET %s: %d:\n%s", asideAddr, r.status, r.body)
	}
	for _, want := range []string{
		`<p class="wv-ask__later">Put aside until ` + store.Clock(back, time.Now()) + `</p>`,
		`<form class="wv-ask__form" method="post" action="/beads/` + b.ID + `">`,
		pickRow(b.ID, aside, 1, "Move them now", "all links point at the new source tonight", "the test passed", true),
		answerButton("Answer: 1 · Move them now"), putAsideButton, declineButton,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the card put aside lacks %q:\n%s", want, r.body)
		}
	}
	// On its bead's page it stands as the one card, the other user's not drawn.
	if card := oneCard(t, acting.get("/beads/"+b.ID).body); !strings.Contains(card, `Put aside until `) ||
		!strings.Contains(card, `name="ask" value="`+strconv.FormatUint(aside, 10)+`"`) {
		t.Errorf("the bead's page draws %s for the card put aside", card)
	}
	form = url.Values{"rev": {revOf(t, acting, b.ID)}, "ask": {strconv.FormatUint(aside, 10)}, "option": {"1"}}
	if r := acting.postForm("/beads/"+b.ID, form, "Origin", acting.ts.URL); r.status != http.StatusSeeOther {
		t.Fatalf("the answer from the card put aside: %d:\n%s", r.status, r.body)
	}
	if got := askOf(t, f, b.ID, aside); got.State != "answered" || got.Option != 1 {
		t.Errorf("the card put aside is %+v after the pick, want answered with option 1", got)
	}
	r = acting.get(fmt.Sprintf("/beads/%s/asks/%d", b.ID, theirAside))
	if !strings.Contains(r.body, fmt.Sprintf("ask %d · put aside until ", theirAside)) || strings.Contains(r.body, "<form") || strings.Contains(r.body, "Put aside until ") {
		t.Errorf("another's card put aside is not read-only words:\n%s", r.body)
	}

	// Decided, the address reads the ask as words, for the viewer and for a
	// view that does not act.
	for _, v := range []*fixture{acting, f} {
		r = v.get(addr)
		for _, want := range []string{fmt.Sprintf("ask %d · answered · to mckean", seq), "mckean picked 1 (Move them now)"} {
			if !strings.Contains(r.body, want) {
				t.Errorf("the decided card lacks %q:\n%s", want, r.body)
			}
		}
		if strings.Contains(r.body, "<form") || strings.Contains(r.body, `type="radio"`) {
			t.Errorf("the decided card draws a control:\n%s", r.body)
		}
	}
	r = acting.get(fmt.Sprintf("/beads/%s/asks/%d", b.ID, theirs))
	if !strings.Contains(r.body, fmt.Sprintf("ask %d · open · to jo", theirs)) || strings.Contains(r.body, "<form") {
		t.Errorf("another's open card is not read-only words:\n%s", r.body)
	}

	for _, gone := range []string{
		fmt.Sprintf("/beads/%s/asks/%d", b.ID, theirs+100), fmt.Sprintf("/beads/%s/asks/0%d", b.ID, seq),
		fmt.Sprintf("/beads/%s/asks/+%d", b.ID, seq), "/beads/home-nope/asks/1",
	} {
		if r := acting.get(gone); r.status != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", gone, r.status)
		}
	}
	t.Run("files", testAskCardFiles)
}

// An ask's files are drawn by what their bytes say, each option's inside the
// label of its row, so the pick is the label's as ever and works with one pick
// and with boxes. Pictures are tiles when every option has one, and the
// context files stand above the options; texts stand side by side, each the
// first 64 KiB with a link to the whole; any other file, a page included, is a
// link on its row, and a mixed set without text is rows. The overview's card and the bead's
// page draw the same, and the view that acts as no one draws them as rows to read.
func testAskCardFiles(t *testing.T) {
	t.Parallel()
	f := blobFixture(t)
	ctx := context.Background()
	put := func(data string) *store.BlobRef {
		t.Helper()
		ref, err := f.st.PutBlob(ctx, []byte(data))
		must(t, err)
		return ref
	}
	png := func(name string) string { return "\x89PNG\r\n\x1a\n a picture of the " + name }
	// labelOf is the label of the nth option on the card, whole.
	labelOf := func(card string, n int) string {
		t.Helper()
		re := regexp.MustCompile(`(?s)<label class="wv-opt[^"]*" for="option-[^"]*-` + strconv.Itoa(n) + `">(.*?)</label>`)
		m := re.FindStringSubmatch(card)
		if m == nil {
			t.Fatalf("the card has no label for option %d:\n%s", n, card)
		}
		return m[1]
	}
	url := func(ref *store.BlobRef, name string) string { return "/blobs/" + ref.Hash + "/" + name }
	picture := func(ref *store.BlobRef, name string) string {
		return `<a class="wv-ask__pic" href="` + url(ref, name) + `" target="_blank" rel="noopener" hx-boost="false"><img src="` + url(ref, name) + `" alt="` + name + `"></a><span class="wv-ask__fname">` + name + `</span>`
	}

	// Three pictures to choose between, a before and an after as context, and a
	// text among the context files whose markup and control characters are
	// drawn as letters.
	dark, light, grey := put(png("dark")), put(png("light")), put(png("grey"))
	before, after := put(png("before")), put(png("after"))
	findings := put("the findings\n<b>raw</b> & \x1b[31m red \u202e flipped")
	b, seq := actYard(t, f, store.Ask{
		Question: "Which of the three looks right?", Context: []string{"The shots before and after are attached."},
		Files: []store.BlobRef{{Hash: before.Hash, Name: "before.png"}, {Hash: after.Hash, Name: "after.png"}, {Hash: findings.Hash, Name: "findings.txt"}},
		Options: []store.AskOption{
			{Label: "Dark", Consequence: "it keeps the page's colours", File: &store.BlobRef{Hash: dark.Hash, Name: "dark.png"}},
			{Label: "Light", Consequence: "it matches the docs", File: &store.BlobRef{Hash: light.Hash, Name: "light.png"}},
			{Label: "Grey", Consequence: "it matches neither", File: &store.BlobRef{Hash: grey.Hash, Name: "grey.png"}},
		},
		Recommend: 1, Why: "it is the one the team uses",
	})
	must(t, f.st.SetSetting(ctx, "operator", "jo", "jo"))
	acting := f.as(t, "jo")
	body := acting.get("/beads/" + b.ID).body
	card := squash(oneCard(t, body))
	if !strings.Contains(card, `<ol class="wv-opts wv-opts--tiles" id="options-`+b.ID+`-`+strconv.FormatUint(seq, 10)+`" hx-preserve="true">`) {
		t.Errorf("the options are not tiles:\n%s", card)
	}
	for n, c := range []struct {
		ref  *store.BlobRef
		name string
	}{{dark, "dark.png"}, {light, "light.png"}, {grey, "grey.png"}} {
		if label := labelOf(card, n+1); !strings.HasSuffix(label, `<span class="wv-opt__file">`+picture(c.ref, c.name)+`</span>`) {
			t.Errorf("option %d's picture is not the last part of its label: %s", n+1, label)
		}
	}
	// The yard's own You decide has no picture and takes the grid's width.
	if got := strings.Count(card, `<li class="wv-opts__plain">`); got != 1 || strings.Contains(labelOf(card, 4), "wv-opt__file") {
		t.Errorf("You decide is drawn with %d plain rows, want 1 with no file: %s", got, labelOf(card, 4))
	}
	if got := strings.Count(card, `type="radio" name="option"`); got != 4 {
		t.Errorf("the card has %d radios, want the 4 of its options", got)
	}
	// The context files stand above the options: the two pictures, then the
	// text as letters, escaped, the escape and the direction mark gone.
	files := card[strings.Index(card, `<ul class="wv-ask__files">`):strings.Index(card, `<ol class="wv-opts`)]
	if !strings.Contains(files, picture(before, "before.png")+`</li><li>`+picture(after, "after.png")) ||
		!strings.Contains(files, `<span class="wv-ask__fname">findings.txt</span><span class="wv-ask__txt">the findings`) ||
		!strings.Contains(body, "the findings\n&lt;b&gt;raw&lt;/b&gt; &amp; [31m red  flipped</span>") {
		t.Errorf("the context files are drawn as\n%s", files)
	}
	// The pictures are served, and the form answers as it did: the radio of
	// option 2 posts it.
	if r := f.get(url(dark, "dark.png")); r.status != http.StatusOK || r.header.Get("Content-Type") != "image/png" {
		t.Errorf("the picture is served as %d %q", r.status, r.header.Get("Content-Type"))
	}
	form := answerForm(t, body)
	r := acting.postForm("/beads/"+b.ID, formPosted(t, form, nil, "2", buttonWhere(t, form, isAnswer)), "Origin", acting.ts.URL)
	if v, err := f.st.Bead(ctx, b.ID); err != nil || r.status != http.StatusSeeOther || v.Asks[0].State != "answered" || v.Asks[0].Option != 2 {
		t.Errorf("the pick of option 2: status %d, %+v, %v", r.status, v.Asks, err)
	}

	// The overview draws the same card, read from the wait's reason.
	other, otherSeq := actYard2(t, f, "another door", store.Ask{
		Question: "Which one?", Options: []store.AskOption{{Label: "Dark", Consequence: "it keeps the colours", File: &store.BlobRef{Hash: dark.Hash, Name: "dark.png"}}},
	})
	home := squash(oneCard(t, acting.get("/").body))
	if !strings.Contains(home, `<ol class="wv-opts wv-opts--tiles" id="options-`+other.ID+`-`+strconv.FormatUint(otherSeq, 10)) || !strings.Contains(labelOf(home, 1), picture(dark, "dark.png")) {
		t.Errorf("the overview's card has no tiles:\n%s", home)
	}

	// A view that acts as no one draws the same card as rows to read: no radio,
	// and each picture stands in its row.
	ro := squash(oneCard(t, f.get("/").body))
	if strings.Contains(ro, `type="radio"`) || !strings.Contains(ro, `<ol class="wv-opts wv-opts--tiles">`) ||
		!strings.Contains(ro, `<div class="wv-opt"><span class="wv-opt__n">1</span>`) || !strings.Contains(ro, picture(dark, "dark.png")) {
		t.Errorf("the read-only card does not show the picture in its row:\n%s", ro)
	}

	// Two texts side by side, the second longer than 64 KiB: the card shows
	// the first 64 KiB of it, and a link to the whole where it was cut. A
	// picture on another option keeps its file inside the label and the text
	// layout takes precedence.
	short, long := "the first draft\nof the paragraph", strings.Repeat("0123456789\n", 7000)
	a, b2 := put(short), put(long)
	tb, _ := actYard2(t, f, "two drafts", store.Ask{
		Question: "Which draft?", Context: []string{"Two drafts of the paragraph."},
		Options: []store.AskOption{
			{Label: "The first", Consequence: "it is short", File: &store.BlobRef{Hash: a.Hash, Name: "first.txt"}},
			{Label: "The second", Consequence: "it is long", File: &store.BlobRef{Hash: b2.Hash, Name: "second.txt"}},
			{Label: "The screenshot", Consequence: "a picture", File: &store.BlobRef{Hash: dark.Hash, Name: "dark.png"}},
		},
	})
	texts := acting.get("/beads/" + tb.ID).body
	tcard := squash(oneCard(t, texts))
	if !strings.Contains(tcard, `<ol class="wv-opts wv-opts--texts" id="options-`) ||
		!strings.Contains(texts, `<span class="wv-ask__fname">first.txt</span><span class="wv-ask__txt">`+short+`</span>`) ||
		!strings.Contains(texts, `<span class="wv-ask__fname">second.txt</span><span class="wv-ask__txt">`+long[:64<<10]+`</span>`) ||
		strings.Contains(texts, long[:64<<10]+"0") {
		t.Errorf("the texts are not side by side, whole and cut at 64 KiB:\n%s", tcard[:min(len(tcard), 3000)])
	}
	if !strings.Contains(labelOf(tcard, 3), picture(dark, "dark.png")) {
		t.Errorf("the picture beside the texts has no file in its label: %s", labelOf(tcard, 3))
	}
	const cut = `Only the first 64 KiB is shown: open the whole file`
	if got := strings.Count(tcard, cut); got != 1 || !strings.Contains(labelOf(tcard, 2), `<a class="wv-note__file" href="`+url(b2, "second.txt")+`" target="_blank" rel="noopener" hx-boost="false">`+cut+`</a>`) {
		t.Errorf("the link to the whole text stands %d times, want once on the second option: %s", got, labelOf(tcard, 2)[:200])
	}

	// An ask that takes several is boxes, the files inside their labels.
	sb, sbSeq := actYard2(t, f, "several shots", store.Ask{
		Question: "Which of these are good?", Several: true, Recommended: []int{1, 2}, Why: "both are sharp",
		Options: []store.AskOption{
			{Label: "Dark", Consequence: "sharp", File: &store.BlobRef{Hash: dark.Hash, Name: "dark.png"}},
			{Label: "Light", Consequence: "sharp", File: &store.BlobRef{Hash: light.Hash, Name: "light.png"}},
		},
	})
	scard := squash(oneCard(t, acting.get("/beads/"+sb.ID).body))
	if got := strings.Count(scard, `type="checkbox" name="option"`); got != 3 || !strings.Contains(scard, "wv-opts--tiles") ||
		!strings.Contains(labelOf(scard, 2), picture(light, "light.png")) || strings.Count(scard, ` checked>`) != 2 {
		t.Errorf("the several card has %d boxes (want 3, two ticked) with tiles:\n%s", got, scard)
	}
	// Its one why stands once, under the first recommended option, in tiles as it
	// does in rows; the second is framed and marked recommended, with none.
	if got := strings.Count(scard, "both are sharp"); got != 1 ||
		!strings.Contains(labelOf(scard, 1), `<span class="wv-opt__why"><span class="wv-opt__k">why</span> both are sharp</span>`) ||
		!strings.Contains(scard, `<label class="wv-opt wv-opt--rec" for="`+optionID(sb.ID, sbSeq, 2)+`">`) ||
		!strings.Contains(labelOf(scard, 2), `wv-opt__tag">recommended`) || strings.Contains(labelOf(scard, 2), "wv-opt__why") {
		t.Errorf("the several card's why is not once under option 1 with option 2 framed and marked (%d times):\n%s", got, scard)
	}

	// Another file, a page among them, is a link on its row; a picture beside
	// options with none leaves the set as rows, the picture under its label.
	report, page := put("%PDF-1.4 the report"), put("<!DOCTYPE html><html><body>a page</body></html>")
	rb, _ := actYard2(t, f, "a report", store.Ask{
		Question: "Which one?", Context: []string{"Three ways."},
		Options: []store.AskOption{
			{Label: "The report", Consequence: "a pdf", File: &store.BlobRef{Hash: report.Hash, Name: "report.pdf"}},
			{Label: "The page", Consequence: "html, never run here", File: &store.BlobRef{Hash: page.Hash, Name: "page.html"}},
			{Label: "The shot", Consequence: "a picture", File: &store.BlobRef{Hash: light.Hash, Name: "light.png"}},
			{Label: "Neither", Consequence: "no file"},
		},
	})
	rcard := squash(oneCard(t, acting.get("/beads/"+rb.ID).body))
	link := func(ref *store.BlobRef, name string) string {
		return `<a class="wv-note__file" href="` + url(ref, name) + `" target="_blank" rel="noopener" hx-boost="false">` + name + `</a>`
	}
	if !strings.Contains(rcard, `<ol class="wv-opts" id="options-`) || strings.Contains(rcard, "wv-opts--") || strings.Contains(rcard, "wv-opts__plain") ||
		!strings.Contains(labelOf(rcard, 1), link(report, "report.pdf")) || !strings.Contains(labelOf(rcard, 2), link(page, "page.html")) ||
		!strings.Contains(labelOf(rcard, 3), picture(light, "light.png")) || strings.Contains(labelOf(rcard, 4), "wv-opt__file") {
		t.Errorf("the mixed card is not rows with a link on a row's file and a picture under its label:\n%s", rcard)
	}

	// A text the yard can no longer read is a link on its row, as any other file
	// is, and the card stands and answers as it did.
	lost := put("a draft that is lost")
	gb, _ := actYard2(t, f, "a lost draft", store.Ask{
		Question: "Which draft?", Options: []store.AskOption{{Label: "The lost one", Consequence: "it was deleted", File: &store.BlobRef{Hash: lost.Hash, Name: "lost.txt"}}},
	})
	must(t, os.Remove(filepath.Join(f.home, store.BlobsDir, lost.Hash)))
	gcard := squash(oneCard(t, acting.get("/beads/"+gb.ID).body))
	if strings.Contains(gcard, "wv-ask__txt") || !strings.Contains(labelOf(gcard, 1), link(lost, "lost.txt")) || !strings.Contains(gcard, `type="radio" name="option"`) {
		t.Errorf("a text the yard cannot read is not a link on a card that answers:\n%s", gcard)
	}
}

func TestOverviewWaitHoldsGeneralFollowOnFromMember(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	_, err := f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean")
	must(t, err)
	_, err = f.st.AddUser(ctx, "bob", "mckean")
	must(t, err)
	_, err = f.st.SetUser(ctx, "bob", map[string]string{"role": store.RoleOperator}, "mckean")
	must(t, err)
	b := askBead(t, f, "draft review", "new")
	const question = "Which draft should we review?"
	lead := askOn(t, f, b.ID, store.Ask{
		Question: question, To: "bob", Context: []string{"Choose a draft."},
		Options: []store.AskOption{{Label: "First draft", Consequence: "Review it"}},
	})
	const word = "follow-on-draft-marker"
	askOn(t, f, b.ID, store.Ask{
		Question: "List the draft?", To: "bob", Context: []string{"Find the draft for review."},
		Run: &store.AskRun{General: []string{"bead", "list", word}, Follows: &store.AskFollows{Lead: lead, Option: 1}},
	})
	const weightTag = `<p class="wv-ask__weight">`
	const commandTag = `<pre class="wv-text wv-file">yardr bead list ` + word + `</pre>`
	weight := func(card string) string {
		_, tail, _ := strings.Cut(card, weightTag)
		line, _, _ := strings.Cut(tail, "</p>")
		return line
	}
	op := oneCard(t, f.as(t, "bob").get("/").body)
	if !strings.Contains(op, question) || !strings.Contains(op, commandTag) || !strings.Contains(weight(op), word) {
		t.Fatalf("operator overview lacks the lead, follow-on command or its weight text:\n%s", op)
	}

	// The same ask stays in Bob's queue after he becomes a member.
	_, err = f.st.SetUser(ctx, "bob", map[string]string{"role": store.RoleMember}, "mckean")
	must(t, err)
	member := oneCard(t, f.as(t, "bob").get("/").body)
	if !strings.Contains(member, question) || !strings.Contains(member, "When option 1 is picked:") || !strings.HasPrefix(weight(member), "WEIGHTY · code:") {
		t.Errorf("member overview lacks the lead, follow-on row or weight class:\n%s", member)
	}
	if strings.Contains(member, commandTag) {
		t.Error("member overview shows the held follow-on command")
	}
	if strings.Contains(weight(member), word) {
		t.Error("member overview weight quotes the held follow-on command")
	}
}

// A viewer who is no operator is told on the web exactly what their device is
// told about a run ask (rpc.MemberAsk / rpc.WithoutRunWords): a general card's
// command, sentences, weight particulars and carried result are held back on
// every page that draws an ask; a held command (settings set) keeps its
// question and help line without its value, sentences or result; an unheld
// command (peer allow) keeps its question and command without its Does, Back or
// result. The operator reads all of it as before.
func TestMemberRunAskMatchesDeviceCut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := askFixture(t)
	_, key, err := ed25519.GenerateKey(nil)
	must(t, err)
	_, err = f.st.AddPeer(ctx, store.Peer{Name: "airy", Key: store.Public(key), Calls: "yardr"}, "mckean")
	must(t, err)
	_, err = f.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean")
	must(t, err)
	_, err = f.st.AddUser(ctx, "bob", "mckean")
	must(t, err)
	// Temporarily make bob an operator so a general card can be filed to him,
	// then drop his role to mirror an ex-operator who still has an open run
	// card in his own queue on the overview, waits list and bead page.
	_, err = f.st.SetUser(ctx, "bob", map[string]string{"role": store.RoleOperator}, "mckean")
	must(t, err)
	openBob := askBead(t, f, "open general for bob", "new")
	openBobSeq := askOn(t, f, openBob.ID, store.Ask{
		Question: "Check bob's general card?", To: "bob",
		Context: []string{"Needed to inspect the yard."},
		Run:     &store.AskRun{General: []string{"bead", "list", "BOB-OPEN-SECRET"}},
	})
	_, err = f.st.SetUser(ctx, "bob", map[string]string{"role": store.RoleMember}, "mckean")
	must(t, err)

	// Open general card addressed to the operator: checked on overview and
	// waits list for both the operator and a read-only (non-operator) viewer.
	openOp := askBead(t, f, "open general for operator", "new")
	openOpSeq := askOn(t, f, openOp.ID, store.Ask{
		Question: "Check operator's general card?", To: "mckean",
		Context: []string{"Needed to inspect the yard."},
		Run:     &store.AskRun{General: []string{"bead", "list", "OP-OPEN-SECRET"}},
	})

	// Approved and carried general card (the finder's reproduction).
	gen := askBead(t, f, "approved general card", "new")
	genSeq := askOn(t, f, gen.ID, store.Ask{
		Question: "Run the general list?", To: "mckean",
		Context: []string{"Needs the list output."},
		Run:     &store.AskRun{General: []string{"bead", "list", "SECRETWORD"}},
	})
	_, err = f.st.ApproveAsk(ctx, gen.ID, genSeq, "mckean", true, nil, 0)
	must(t, err)
	claimed, err := f.own.ClaimCarry(ctx, "boot-test", time.Now())
	if err != nil || claimed == nil || claimed.Ask != genSeq {
		t.Fatalf("ClaimCarry = %+v, %v", claimed, err)
	}
	must(t, f.own.CompleteCarry(ctx, gen.ID, genSeq, "boot-test", "TOPSECRET-OUTPUT"))

	op := f.as(t, "mckean")
	bob := f.as(t, "bob")

	// 1. Open general card on overview card, waits list, bead page and ask page.
	for _, path := range []string{
		"/",
		"/line",
		"/beads/" + openBob.ID,
		fmt.Sprintf("/beads/%s/asks/%d", openBob.ID, openBobSeq),
	} {
		body := bob.get(path).body
		if !strings.Contains(body, "Check bob&#39;s general card?") {
			t.Errorf("bob %s lacks the card's question", path)
		}
		if strings.Contains(body, "BOB-OPEN-SECRET") {
			t.Errorf("bob %s leaks held general command", path)
		}
	}
	// The read-only view reads the operator's open asks and is no operator.
	for _, path := range []string{"/", "/line", "/beads/" + openOp.ID} {
		if body := f.get(path).body; strings.Contains(body, "OP-OPEN-SECRET") {
			t.Errorf("read-only %s leaks held general command", path)
		}
		if body := op.get(path).body; !strings.Contains(body, "OP-OPEN-SECRET") {
			t.Errorf("operator %s lacks general command", path)
		}
	}
	if body := op.get(fmt.Sprintf("/beads/%s/asks/%d", openOp.ID, openOpSeq)).body; !strings.Contains(body, "OP-OPEN-SECRET") {
		t.Errorf("operator ask page lacks general command")
	}

	// 2. Approved and carried general card: bead page (HTML & JSON), ask page,
	// overview/feed, waits list and history.
	for _, req := range []struct {
		name string
		path string
		hdrs []string
		both bool // operator's response must contain both SECRETWORD and TOPSECRET-OUTPUT
	}{
		{"bead HTML", "/beads/" + gen.ID, nil, true},
		{"bead JSON", "/beads/" + gen.ID, []string{"Accept", "application/json"}, true},
		{"ask page", fmt.Sprintf("/beads/%s/asks/%d", gen.ID, genSeq), nil, true},
		{"overview", "/", nil, false},
		{"feed all", "/?all=1", nil, false},
		{"feed JSON", "/?all=1", []string{"Accept", "application/json"}, false},
		{"waits list", "/line", nil, false},
	} {
		bobBody := bob.get(req.path, req.hdrs...).body
		for _, secret := range []string{"SECRETWORD", "TOPSECRET-OUTPUT"} {
			if strings.Contains(bobBody, secret) {
				t.Errorf("bob %s leaks %q", req.name, secret)
			}
		}
		if req.both {
			opBody := op.get(req.path, req.hdrs...).body
			for _, want := range []string{"SECRETWORD", "TOPSECRET-OUTPUT"} {
				if !strings.Contains(opBody, want) {
					t.Errorf("operator %s lacks %q", req.name, want)
				}
			}
		}
	}
	// History directly (used by both /beads/<id> and yardr bead history).
	bobHist, err := web.History(ctx, f.st, gen.ID, "bob")
	must(t, err)
	for _, ch := range bobHist {
		for _, secret := range []string{"SECRETWORD", "TOPSECRET-OUTPUT"} {
			if strings.Contains(ch.Note, secret) {
				t.Errorf("bob history leaks %q in %q", secret, ch.Note)
			}
		}
	}
	opHist, err := web.History(ctx, f.st, gen.ID, "mckean")
	must(t, err)
	var opHistText strings.Builder
	for _, ch := range opHist {
		opHistText.WriteString(ch.Note)
		opHistText.WriteByte('\n')
	}
	if !strings.Contains(opHistText.String(), "SECRETWORD") {
		t.Errorf("operator history lacks SECRETWORD:\n%s", opHistText.String())
	}

	// Live SSE stream: a newly filed general card leaks neither its command
	// nor its carried output on bob's stream.
	head, err := f.st.Head(ctx)
	must(t, err)
	bobStream := bob.stream(t, fmt.Sprintf("/events?after=%d&format=html", head))
	streamBead := askBead(t, f, "stream general card", "new")
	streamSeq := askOn(t, f, streamBead.ID, store.Ask{
		Question: "Stream general?", To: "mckean",
		Context: []string{"Stream check."},
		Run:     &store.AskRun{General: []string{"bead", "list", "STREAM-SECRET"}},
	})
	_, err = f.st.ApproveAsk(ctx, streamBead.ID, streamSeq, "mckean", true, nil, 0)
	must(t, err)
	claimed2, err := f.own.ClaimCarry(ctx, "boot-stream", time.Now())
	if err != nil || claimed2 == nil || claimed2.Ask != streamSeq {
		t.Fatalf("ClaimCarry stream = %+v, %v", claimed2, err)
	}
	must(t, f.own.CompleteCarry(ctx, streamBead.ID, streamSeq, "boot-stream", "STREAM-OUTPUT"))
	endHead, err := f.st.Head(ctx)
	must(t, err)
	for {
		fr := bobStream.next(t)
		for _, secret := range []string{"STREAM-SECRET", "STREAM-OUTPUT"} {
			if strings.Contains(fr.data, secret) {
				t.Errorf("bob SSE frame %d leaks %q: %s", fr.id, secret, fr.data)
			}
		}
		if fr.id >= endHead {
			break
		}
	}

	// 3. A settings set card (argv held by store.RunArgvHeld, as on devices):
	// bob sees its question and help line, and none of its value, Does or result;
	// the operator sees all of them.
	setBead := askBead(t, f, "settings set card", "new")
	setSeq := askOn(t, f, setBead.ID, store.Ask{
		Question: "Describe the yard?", To: "mckean",
		Context: []string{"Set the description."},
		Run:     &store.AskRun{Argv: []string{"settings", "set", "yard_description", "SECRET-SETTING-VALUE"}},
	})
	setAsk := askOf(t, f, setBead.ID, setSeq)
	if len(setAsk.Run.Does) == 0 {
		t.Fatalf("settings set card has no Does sentences: %+v", setAsk.Run)
	}
	setDoes := setAsk.Run.Does[0]
	bobOpenSet := bob.get("/beads/" + setBead.ID).body
	if !strings.Contains(bobOpenSet, "Describe the yard?") || !strings.Contains(bobOpenSet, setAsk.Run.Description) {
		t.Errorf("bob open settings set page lacks question or help line")
	}
	for _, secret := range []string{"SECRET-SETTING-VALUE", setDoes} {
		if strings.Contains(bobOpenSet, secret) {
			t.Errorf("bob open settings set page leaks %q", secret)
		}
	}
	approvedSet, err := f.st.ApproveAsk(ctx, setBead.ID, setSeq, "mckean", false, nil, 0)
	must(t, err)
	bobDoneSet := bob.get("/beads/" + setBead.ID).body
	for _, secret := range []string{"SECRET-SETTING-VALUE", approvedSet.Result} {
		if secret != "" && strings.Contains(bobDoneSet, secret) {
			t.Errorf("bob approved settings set page leaks %q", secret)
		}
	}
	opDoneSet := op.get("/beads/" + setBead.ID).body
	for _, want := range []string{"SECRET-SETTING-VALUE", approvedSet.Result} {
		if want != "" && !strings.Contains(opDoneSet, want) {
			t.Errorf("operator approved settings set page lacks %q", want)
		}
	}

	// 4. An unheld run card (peer allow): bob sees its question and command,
	// as the device does, and not its Does sentences, Back or result.
	allowBead := askBead(t, f, "unheld peer allow card", "new")
	allowSeq := askOn(t, f, allowBead.ID, store.Ask{
		Question: "Raise airy's mail limit?", To: "mckean",
		Context: []string{"More mail is crossing the link."},
		Run:     &store.AskRun{Argv: []string{"peer", "allow", "airy", "--mail-limit", "45"}},
	})
	allowAsk := askOf(t, f, allowBead.ID, allowSeq)
	if len(allowAsk.Run.Does) == 0 || allowAsk.Run.Back == "" {
		t.Fatalf("peer allow card lacks Does or Back: %+v", allowAsk.Run)
	}
	bobOpenAllow := bob.get("/beads/" + allowBead.ID).body
	for _, want := range []string{"Raise airy&#39;s mail limit?", "yardr peer allow airy --mail-limit 45"} {
		if !strings.Contains(bobOpenAllow, want) {
			t.Errorf("bob open peer allow page lacks %q", want)
		}
	}
	for _, held := range []string{allowAsk.Run.Does[0], allowAsk.Run.Back} {
		if strings.Contains(bobOpenAllow, held) {
			t.Errorf("bob open peer allow page leaks %q", held)
		}
	}
	approvedAllow, err := f.st.ApproveAsk(ctx, allowBead.ID, allowSeq, "mckean", true, nil, 0)
	must(t, err)
	bobDoneAllow := bob.get("/beads/" + allowBead.ID).body
	for _, want := range []string{"Raise airy&#39;s mail limit?", "yardr peer allow airy --mail-limit 45"} {
		if !strings.Contains(bobDoneAllow, want) {
			t.Errorf("bob approved peer allow page lacks %q", want)
		}
	}
	for _, held := range []string{approvedAllow.Result, allowAsk.Run.Back} {
		if held != "" && strings.Contains(bobDoneAllow, held) {
			t.Errorf("bob approved peer allow page leaks %q", held)
		}
	}
	opDoneAllow := op.get("/beads/" + allowBead.ID).body
	for _, want := range []string{"yardr peer allow airy --mail-limit 45", approvedAllow.Result, allowAsk.Run.Back} {
		if want != "" && !strings.Contains(opDoneAllow, want) {
			t.Errorf("operator approved peer allow page lacks %q", want)
		}
	}
}
