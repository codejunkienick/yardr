package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/yardkey"
)

// stageAskFlow is a lifecycle with a templated manual stage: new leads to
// review, which offers done and changes and may stay for another try;
// approved leads to merged. Review's template is the test's to write.
const stageAskFlow = "new -> review\nreview -> review | approved on done | new on changes\napproved -> merged\nmerged terminal\n"

// stageAskYard is a depot governed by stageAskFlow, with the operator jo,
// users ada and mckean, a manual group reviewers working review, and review.md
// holding text.
func stageAskYard(t *testing.T, reviewFile string) (store.API, context.Context) {
	s, _, ctx := stageAskYardOwned(t, reviewFile)
	return s, ctx
}

func stageAskYardOwned(t *testing.T, reviewFile string) (store.API, *store.Store, context.Context) {
	t.Helper()
	dir := gitRepo(t, map[string]string{
		".yardr/flows/default.flow":      stageAskFlow,
		".yardr/flows/default/review.md": reviewFile,
	})
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	if err := s.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "mckean"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"ada", "mckean"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "jo"); err != nil {
		t.Fatal(err)
	}
	return s, own, ctx
}

const stageAskChoice = `Review the diff.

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
`

// stageAskContext is the context a card of stageAskChoice holds for the bead
// id titled title when no finish note stands: the yard's header, then the
// template's two lines word for word. A finish line, where the bead has one,
// goes between them.
func stageAskContext(id, title string, finish ...string) []string {
	out := []string{"Bead: " + id + " — " + title + " (branch yard/" + id + ")"}
	out = append(out, finish...)
	return append(out,
		"The builder asked for a decision; the question is in their note.",
		"The branch is ready to review either way.")
}

// stageAsks are the bead's asks oldest first, with their states.
func stageAsks(t *testing.T, s store.API, id string) []store.ResolvedAsk {
	t.Helper()
	notes, err := s.Notes(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return store.ResolveAsks(notes, time.Now())
}

// Entering a templated manual stage puts one ask per user-member, authored
// yard, with the stage, the move per option and the entry frozen.
func TestStageAskEntry(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, stageAskChoice)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me")
	if err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 2 {
		t.Fatalf("asks = %d, want one per member", len(got))
	}
	for i, r := range got {
		if r.Note.Author != "yard" || r.State != store.AskOpen {
			t.Fatalf("ask %d: author %s state %s", i, r.Note.Author, r.State)
		}
		a := r.Ask
		if a.Stage != "review" || a.Entry == 0 {
			t.Fatalf("ask %d: stage %q entry %d", i, a.Stage, a.Entry)
		}
		if len(a.Move) != 2 || a.Move[0] != "done" || a.Move[1] != "changes" {
			t.Fatalf("ask %d: move %q", i, a.Move)
		}
		// The template's two outcomes and nothing the yard adds: You decide
		// recorded words and moved nothing.
		if len(a.Options) != 2 || a.Options[0].Label != "done" || a.Options[1].Label != "changes" {
			t.Fatalf("ask %d: options %+v", i, a.Options)
		}
		// No finish note stands on the bead, so the header is the bead and
		// its branch, and the template's lines follow it word for word.
		if want := "Where should this bead go next? — " + b.ID + ": x"; a.Question != want {
			t.Fatalf("ask %d: question %q, want %q", i, a.Question, want)
		}
		if want := stageAskContext(b.ID, "x"); !slices.Equal(a.Context, want) {
			t.Fatalf("ask %d: context %q, want %q", i, a.Context, want)
		}
		if a.Recommend != 1 || a.Why == "" {
			t.Fatalf("ask %d: recommend %d why %q", i, a.Recommend, a.Why)
		}
	}
	if got[0].Ask.To != "ada" || got[1].Ask.To != "mckean" {
		t.Fatalf("to = %s, %s", got[0].Ask.To, got[1].Ask.To)
	}
	if got[0].Ask.Entry != got[1].Ask.Entry {
		t.Fatalf("entries differ: %d, %d", got[0].Ask.Entry, got[1].Ask.Entry)
	}
	// The entry is the advanced event that entered the bead.
	evs, err := s.Events(ctx, b.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var advanced uint64
	for _, e := range evs {
		if e.Kind == "advanced" {
			if to, _ := e.Data["to"].(string); to == "review" {
				advanced = e.Seq
			}
		}
	}
	if advanced == 0 || got[0].Ask.Entry != advanced {
		t.Fatalf("entry %d, advanced %d", got[0].Ask.Entry, advanced)
	}
	// Caller-sent stage-ask metadata is cleared: asking by hand puts no
	// stage ask and cannot claim fallback authorization. The moves are the
	// writer's own to name beside options (askmoves.go), so a list of them
	// where there are no options is refused, not kept.
	seq, err := s.AddAsk(ctx, b.ID, store.Ask{
		Question: "Plain?", To: "ada", Context: []string{"why"},
		Stage: "review", Entry: 99, Fallback: true,
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	notes, _ := s.Notes(ctx, b.ID)
	for _, n := range notes {
		if n.Seq == seq {
			a, _ := store.ParseAsk(n)
			if a.Stage != "" || len(a.Move) != 0 || a.Entry != 0 || a.Fallback {
				t.Fatalf("caller-sent stage ask kept: %+v", a)
			}
		}
	}
	if _, err := s.AddAsk(ctx, b.ID, store.Ask{
		Question: "Plain?", To: "ada", Context: []string{"why"}, Move: []string{"done"},
	}, "me"); err == nil || !strings.Contains(err.Error(), "the ask has no --option") {
		t.Fatalf("a move with no option to carry it: %v", err)
	}

	// A bead of a dir depot has no branch to name: its card's header is the
	// bead alone, and the template's lines follow it word for word as on a
	// git depot's (the dir depot reads the same flow from its directory).
	docs := t.TempDir()
	writeFiles(t, docs, map[string]string{
		".yardr/flows/default.flow":      stageAskFlow,
		".yardr/flows/default/review.md": stageAskChoice,
	})
	if err := s.PutDepot(ctx, store.Depot{Name: "docs", Path: docs, Kind: store.DepotDir}, "jo"); err != nil {
		t.Fatal(err)
	}
	d, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "docs", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if d, err = s.Advance(ctx, d.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	cards := stageAsks(t, s, d.ID)
	if len(cards) != 2 {
		t.Fatalf("dir depot asks = %d, want one per member", len(cards))
	}
	want := stageAskContext(d.ID, "x")
	want[0] = "Bead: " + d.ID + " — x"
	for i, r := range cards {
		if !slices.Equal(r.Ask.Context, want) {
			t.Fatalf("dir depot ask %d: context %q, want %q", i, r.Ask.Context, want)
		}
	}
}

// The card says what changed: the first line of the bead's finish note, as
// its writer wrote it ("Done. ...", "Final: ..."). A finish note is a plain
// note with a passing test line, a line of its own, whatever the note opens
// with; the builder's is the one by the author who first handed work on, and a
// reviewer's verdict after it does not replace it.
func TestStageAskFinishLine(t *testing.T) {
	t.Parallel()
	const pass = "test: sh .yardr/test @ abc1234: pass, 3 packages ok, 0 failed"
	long := "Done. " + strings.Repeat("a", 700)
	note := func(author, text string) store.Note { return store.Note{Author: author, Text: text} }
	for _, c := range []struct {
		name  string
		notes []store.Note
		want  string // the finish line, "" where none stands
	}{
		{"a Done. note", []store.Note{note("builder", "Done. Added the header.\n"+pass)}, "Done. Added the header."},
		{"a Final: note", []store.Note{note("builder", "Final: f75abf88 names each row.\n\n"+pass+"\nFriction: none")}, "Final: f75abf88 names each row."},
		{"the builder's latest", []store.Note{note("builder", "Done. First try.\n"+pass), note("builder", "Done. Second try.\n"+pass)}, "Done. Second try."},
		{"a reviewer's verdict after it", []store.Note{note("builder", "Done. Added the header.\n"+pass), note("reviewer", "Approved for done-safe. Read the diff.\n"+pass)}, "Done. Added the header."},
		{"a plan note, then the finish note", []store.Note{note("builder", "Plan: files to change.\nBase run: "+pass), note("builder", "Done. Added the header.\n"+pass)}, "Done. Added the header."},
		{"blank lines and a control character", []store.Note{note("builder", "\n\n  Done. Cleared\x1b[2J the screen.\n"+pass)}, "Done. Cleared[2J the screen."},
		{"a long first line is cut", []store.Note{note("builder", long+"\n"+pass)}, long[:600] + "…"},
		{"a journal entry is no finish note", []store.Note{{Kind: store.NoteJournal, Author: "builder", Text: "Done. Added it.\n" + pass}}, ""},
		{"no test line", []store.Note{note("builder", "Done. Added the header.")}, ""},
		{"a failing test line", []store.Note{note("builder", "Done. Added the header.\ntest: sh .yardr/test @ abc1234: fail, 1 packages failed")}, ""},
		{"a test line that is no line of its own", []store.Note{note("builder", "Base run before any change: "+pass)}, ""},
		{"no note at all", nil, ""},
	} {
		if got := store.FinishLine(c.notes); got != c.want {
			t.Errorf("%s: finish line %q, want %q", c.name, got, c.want)
		}
	}
}

// The header reaches the cards through the write that puts them, with the
// finish note the bead carries at that moment: one a note wrote before the
// move, and one that comes with the move itself (done --note). Every member's
// card holds the same header.
func TestStageAskHeaderFinishNote(t *testing.T) {
	t.Parallel()
	const pass = "test: sh .yardr/test @ abc1234: pass, 3 packages ok, 0 failed"
	s, ctx := stageAskYard(t, stageAskChoice)
	for _, c := range []struct {
		name, text string
		withMove   bool // the note comes with the move, as done --note
	}{
		{"a note before the move", "Done. Added the header.\n" + pass, false},
		{"a note with the move", "Final: said with the move.\n" + pass, true},
	} {
		b, err := s.CreateBead(ctx, store.NewBead{Title: "Name the bead", Depot: "web", Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		if c.withMove {
			_, err = s.Done(ctx, b.ID, "done", c.text, store.Expect{}, "builder")
		} else if err = s.AddNote(ctx, b.ID, c.text, "builder"); err == nil {
			_, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me")
		}
		if err != nil {
			t.Fatal(err)
		}
		finish, _, _ := strings.Cut(c.text, "\n")
		got := stageAsks(t, s, b.ID)
		if len(got) != 2 {
			t.Fatalf("%s: asks = %d, want one per member", c.name, len(got))
		}
		for _, r := range got {
			if want := "Where should this bead go next? — " + b.ID + ": Name the bead"; r.Ask.Question != want {
				t.Errorf("%s: %s's question %q, want %q", c.name, r.Ask.To, r.Ask.Question, want)
			}
			if want := stageAskContext(b.ID, "Name the bead", finish); !slices.Equal(r.Ask.Context, want) {
				t.Errorf("%s: %s's context %q, want %q", c.name, r.Ask.To, r.Ask.Context, want)
			}
		}
	}
}

// A bead that enters a templated stage on a question outcome carries the
// sending session's question on its card: the entry event's outcome names
// the question and its actor the note to quote, in place of the builder's
// handover. A bead that enters the same stage by hand quotes the finish
// line. A card of moves says more of a question entry: the stage that asked,
// who asked and that the change is built, and the answer to that stage first
// and recommended; entered by hand, the same bead has the stage's own card.
// The question given with the outcome is the newest note by the asker when
// the card is put, so the card quotes it, whatever notes the session wrote
// before.
func TestStageAskQuestionEntry(t *testing.T) {
	t.Parallel()
	const pass = "test: sh .yardr/test @ abc1234: pass, 3 packages ok, 0 failed"
	dir := gitRepo(t, map[string]string{
		".yardr/flows/default.flow":      "new -> decide on question | review on done\ndecide -> new on back\nreview -> merged\nmerged terminal\n",
		".yardr/flows/default/decide.md": "Decide where it goes.\n\n## Ask\nkind: choice\nquestion: Where should this bead go next?\ncontext:\n- Your call.\nback: The bead goes back to new with your words as the note.\n",
	})
	s, _ := storetest.NewOwned(t)
	ctx := context.Background()
	if err := s.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "deciders", Runner: "manual", Members: []string{"ada"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRoute(ctx, store.Route{Stage: "decide", Group: "deciders"}, "jo"); err != nil {
		t.Fatal(err)
	}
	handover := "Done. No new commits this session.\n" + pass
	question := "Suggest done: the branch is green.\nAccept the two updates, or send it back to new?\nThe second file is only formatting."
	head := func(id string) string { return "Bead: " + id + " — the work (branch yard/" + id + ")" }
	enter := func(outcome string) string {
		t.Helper()
		b, err := s.CreateBead(ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddNote(ctx, b.ID, handover, "builder"); err != nil {
			t.Fatal(err)
		}
		if err := s.AddNote(ctx, b.ID, question, "reviewer"); err != nil {
			t.Fatal(err)
		}
		if outcome == "" {
			_, err = s.Advance(ctx, b.ID, "decide", store.Expect{}, "me")
		} else {
			_, err = s.Done(ctx, b.ID, outcome, "", store.Expect{}, "reviewer")
		}
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	for _, c := range []struct {
		name    string
		outcome string // "" enters by hand
		quote   []string
	}{
		{"a question entry quotes the sending note", "question",
			[]string{"Suggest done: the branch is green.", "Accept the two updates, or send it back to new?", "The second file is only formatting."}},
		{"an entry by hand quotes the finish line", "",
			[]string{"Done. No new commits this session."}},
	} {
		id := enter(c.outcome)
		got := stageAsks(t, s, id)
		if len(got) != 1 || got[0].Ask.Stage != "decide" || got[0].Ask.To != "ada" {
			t.Fatalf("%s: asks = %+v, want ada's decide card", c.name, got)
		}
		want := append(append([]string{head(id)}, c.quote...), "Your call.")
		if !slices.Equal(got[0].Ask.Context, want) {
			t.Errorf("%s: context = %q, want %q", c.name, got[0].Ask.Context, want)
		}
	}

	// The card of moves of a stage with no outcomes, entered from review by a
	// reviewer's question after the builder's finish note. The reviewer's third
	// line is too long for what is left of the quote's cap, so it is absent.
	y := stageMovesYardOf(t, askMovesFlow, map[string]string{"decide": stageMovesFile},
		map[string][]string{"decide": {"ada"}})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reviewed := "Suggest changes: one pick is yours.\nAccept the two updates, or send it back to new?\n" + strings.Repeat("c", 700)
	stageLine := "The bead waits for a person; the options are the moves of this stage."
	for _, c := range []struct {
		name      string
		outcome   string   // "" enters by hand
		question  string   // %s is the bead's id
		context   []string // after the header
		moves     [][3]string
		recommend int
		why       string
	}{
		{"a question entry names the stage that asked and offers the answer first", "question",
			"review asks a question before the bead goes on — %s: the work",
			[]string{"Asked at review by reviewer. The change is built and its tests passed.",
				"Suggest changes: one pick is yours.", "Accept the two updates, or send it back to new?", stageLine},
			[][3]string{
				{"review", "->review", "Answer: the bead goes back to review, which goes on with your words as the answer."},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note. It comes through review again."},
				{"new", "->new", "The bead goes back to new, with your words as the note. It comes through review again."}},
			1, "It answers the question review asked; the bead goes on from there."},
		{"an entry by hand keeps the stage's own card", "",
			"Where should this bead go next? — %s: the work",
			[]string{"Done. No new commits this session.", stageLine},
			[][3]string{
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note."}},
			0, ""},
	} {
		b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
		check(err)
		check(y.api.AddNote(y.ctx, b.ID, handover, "builder"))
		_, err = y.api.Advance(y.ctx, b.ID, "review", store.Expect{}, "me")
		check(err)
		check(y.api.AddNote(y.ctx, b.ID, reviewed, "reviewer"))
		if c.outcome == "" {
			_, err = y.api.Advance(y.ctx, b.ID, "decide", store.Expect{}, "me")
		} else {
			_, err = y.api.Done(y.ctx, b.ID, c.outcome, "", store.Expect{}, "reviewer")
		}
		check(err)
		got := stageAsks(t, y.api, b.ID)
		if len(got) != 1 || got[0].Ask.Stage != "decide" || got[0].Ask.To != "ada" {
			t.Fatalf("%s: asks = %+v, want ada's decide card", c.name, got)
		}
		card := got[0].Ask
		if want := fmt.Sprintf(c.question, b.ID); card.Question != want {
			t.Errorf("%s: question = %q, want %q", c.name, card.Question, want)
		}
		if want := append([]string{head(b.ID)}, c.context...); !slices.Equal(card.Context, want) {
			t.Errorf("%s: context = %q, want %q", c.name, card.Context, want)
		}
		if diff := cardOf(card); !slices.Equal(diff, c.moves) {
			t.Errorf("%s: offers\n%q\nwant\n%q", c.name, diff, c.moves)
		}
		if card.Recommend != c.recommend || card.Why != c.why {
			t.Errorf("%s: recommends %d (%q), want %d (%q)", c.name, card.Recommend, card.Why, c.recommend, c.why)
		}
		// The first option answers the reviewer: the pick sends the bead back.
		if c.outcome != "" {
			check(y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: got[0].Note.Seq, Option: 1, Words: "go ahead"}, "ada"))
			if now := y.stage(t, b.ID); now != "review" {
				t.Errorf("%s: after the pick of the answer the bead is in %s, want review", c.name, now)
			}
		}
	}

	// A reviewer who wrote a question, then a correction of it, and ends with
	// the question outcome and its note: the card quotes that note, and
	// neither of the two before it.
	b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
	check(err)
	check(y.api.AddNote(y.ctx, b.ID, handover, "builder"))
	_, err = y.api.Advance(y.ctx, b.ID, "review", store.Expect{}, "me")
	check(err)
	check(y.api.AddNote(y.ctx, b.ID, "Question before approval: is the second file in scope?\nIt only formats.", "reviewer"))
	check(y.api.AddNote(y.ctx, b.ID, "Correction: the screenshot shows the page before the change.", "reviewer"))
	_, err = y.api.Done(y.ctx, b.ID, "question", question, store.Expect{}, "reviewer")
	check(err)
	got := stageAsks(t, y.api, b.ID)
	if len(got) != 1 || got[0].Ask.Stage != "decide" {
		t.Fatalf("asks = %+v, want the decide card", got)
	}
	want := []string{head(b.ID), "Asked at review by reviewer. The change is built and its tests passed.",
		"Suggest done: the branch is green.", "Accept the two updates, or send it back to new?", "The second file is only formatting.", stageLine}
	if !slices.Equal(got[0].Ask.Context, want) {
		t.Errorf("a question given with its outcome: context = %q, want %q", got[0].Ask.Context, want)
	}
}

// A card put by a question names the group that asked, which a person knows,
// and not the session, which they do not (a question reported by hand has
// only the actor to name). Each option but the answer says what it does to the
// work of the stage that asked: an earlier stage comes through it again, a
// later one skips the stages between, but for decide, where the bead waits.
// The first flow has the shape of signalbox's own, decide before review; in
// the second decide stands between the stage that asked and the one that ends.
func TestStageAskQuestionNamesTheGroupAndWhatTheMovesSkip(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		flow  string
		moves [][3]string
	}{
		{"decide before the stage that asked",
			"backlog -> new | decide\nnew -> review on done | decide on question | backlog\n" +
				"review -> approved on done | new on changes | decide on question\n" +
				"decide -> backlog | new | merged\napproved -> merged\nmerged terminal\n",
			[][3]string{
				{"review", "->review", "Answer: the bead goes back to review, which goes on with your words as the answer."},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note. It comes through review again."},
				{"new", "->new", "The bead goes back to new, with your words as the note. It comes through review again."},
				{"merged", "->merged", "The bead finishes as merged and closes. It skips approved."}}},
		{"decide between the stage that asked and the end",
			"new -> review on done | decide on question\nreview -> decide on question | approved on done\n" +
				"decide -> new | approved | merged\napproved -> merged\nmerged terminal\n",
			[][3]string{
				{"review", "->review", "Answer: the bead goes back to review, which goes on with your words as the answer."},
				{"new", "->new", "The bead goes back to new, with your words as the note. It comes through review again."},
				{"approved", "->approved", "The bead moves to approved."},
				{"merged", "->merged", "The bead finishes as merged and closes. It skips approved."}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := stageMovesYardOf(t, c.flow, map[string]string{"decide": stageMovesFile}, map[string][]string{"decide": {"ada"}})
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(y.own.PutGroup(y.ctx, store.Group{Name: "reviewers", Runner: "manual", Limit: 1}, "jo"))
			b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
			check(err)
			_, err = y.api.Advance(y.ctx, b.ID, "review", store.Expect{}, "me")
			check(err)
			_, err = y.own.Claim(y.ctx, b.ID, "reviewers", "review", "yard")
			check(err)
			session := "yardr-" + b.ID + "-review"
			check(y.api.AddNote(y.ctx, b.ID, "Suggest done: the branch is green.\nIs the second file in scope?", session))
			_, err = y.api.Done(y.ctx, b.ID, "question", "", store.Expect{}, session)
			check(err)
			got := stageAsks(t, y.api, b.ID)
			if len(got) != 1 || got[0].Ask.Stage != "decide" {
				t.Fatalf("asks = %+v, want the decide card", got)
			}
			card := got[0].Ask
			if len(card.Context) < 2 || card.Context[1] != "Asked at review by reviewers." {
				t.Errorf("context = %q, want the group that asked, not the session %s", card.Context, session)
			}
			if diff := cardOf(card); !slices.Equal(diff, c.moves) {
				t.Errorf("offers\n%q\nwant\n%q", diff, c.moves)
			}
		})
	}
}

// A card of moves put by a failed outcome says which stage failed and who
// reported it, before the quote of the failing session's note, and offers the
// way back to that stage first, as trying again, with nothing recommended: the
// yard cannot tell whether the cause is fixed. The way back comes only where
// the stage's own moves list it, and a failure past the limit of its outcome,
// which goes to the outcome's then stage, is named as any other. Where a
// stage's file has a summary: line the option that goes there ends with it,
// whether the flow is a repository's or the yard's own, and one that has none
// adds nothing. A stage whose card is a choice keeps its own question and
// options, so does a card that is a hand question's own, and a bead moved there
// by hand has the stage's own card.
func TestStageAskFailedEntry(t *testing.T) {
	t.Parallel()
	const (
		stageLine = "The bead waits for a person; the options are the moves of this stage."
		summary   = "What has landed on the base is deployed from here, one bead at a time."
		retry     = "Try again: the bead goes back to merged, which runs its step again"
		failedAt  = "Failed at merged by deployers."
	)
	flow := func(decide string) string {
		return "backlog -> new\nnew -> decide | merged\ndecide -> " + decide + "\nmerged -> live on done | decide on failed | decide on question\nlive terminal\n"
	}
	files := map[string]string{
		"decide":  stageMovesFile,
		"merged":  "summary: " + summary + "\n\nThe deploy runs here.\n",
		"backlog": "A bead waits here to be shaped.\n",
		"new":     "summary: A builder works the bead here.\n\nWork it.\n",
	}
	limited := strings.Replace(flow("backlog | new | merged"), "decide on failed", "new on failed max 1 then decide", 1)
	choice := "A bead here waits for a person.\n\n## Ask\nkind: choice\nquestion: What now?\ncontext:\n- Your call.\n" +
		"again: The bead goes back to new.\nreshape: The bead goes back to backlog.\n"
	note := []string{"Await-live timed out.", "The release is not serving yet."}
	failedQuestion := "merged failed before the bead went on — %s: the work"
	for _, c := range []struct {
		name  string
		flow  string
		files map[string]string
		// entry is how the bead comes to decide: failed from merged, failed
		// with the flow and its files in the yard's own, failed with a question
		// of options standing on it, failed a second time where the outcome
		// allows one round back to new, or moved by hand.
		entry    string
		question string   // %s is the bead's id
		context  []string // after the header
		moves    [][3]string
	}{
		{"the way back is listed and the stages have summaries", flow("backlog | new | merged"), files, "failed",
			failedQuestion, append([]string{failedAt}, append(note, stageLine)...),
			[][3]string{
				{"merged", "->merged", retry + ": " + summary},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note: A builder works the bead here."}}},
		{"the stage files of a flow of the yard's own say the same", flow("backlog | new | merged"), files, "stored",
			failedQuestion, append([]string{failedAt}, append(note, stageLine)...),
			[][3]string{
				{"merged", "->merged", retry + ": " + summary},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note: A builder works the bead here."}}},
		{"the failure past the limit of its outcome is named as any other", limited, files, "limited",
			failedQuestion, append([]string{failedAt}, append(note, stageLine)...),
			[][3]string{
				{"merged", "->merged", retry + ": " + summary},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note: A builder works the bead here."}}},
		{"no stage has a summary", flow("backlog | new | merged"), map[string]string{"decide": stageMovesFile}, "failed",
			failedQuestion, append([]string{failedAt}, append(note, stageLine)...),
			[][3]string{
				{"merged", "->merged", retry + "."},
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note."}}},
		{"the way back is not listed", flow("backlog | new"), files, "failed",
			failedQuestion, append([]string{failedAt}, append(note, stageLine)...),
			[][3]string{
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note: A builder works the bead here."}}},
		{"a bead moved by hand has the stage's own card", flow("backlog | new | merged"), files, "hand",
			"Where should this bead go next? — %s: the work", []string{stageLine},
			[][3]string{
				{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
				{"new", "->new", "The bead goes back to new, with your words as the note: A builder works the bead here."},
				{"merged", "->merged", "The bead moves to merged: " + summary}}},
		{"a card that is a hand question's own says what its asker wrote", flow("backlog | new | merged"), files, "asked",
			"Run it again, or reshape it? — %s: the work", []string{"The deploy timed out."},
			[][3]string{
				{"Run it again", "->merged", "the deploy runs again (the bead moves to merged)"},
				{"Reshape it", "->backlog", "it is reshaped (the bead goes back to backlog, with your words as the note)"}}},
		{"a choice card keeps its own question and options", flow("new on again | backlog on reshape"),
			map[string]string{"decide": choice, "merged": files["merged"]}, "failed",
			"What now? — %s: the work", append(slices.Clone(note), "Your call."),
			[][3]string{
				{"again", "again", "The bead goes back to new."},
				{"reshape", "reshape", "The bead goes back to backlog."}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			repoFiles := c.files
			if c.entry == "stored" {
				repoFiles = nil
			}
			y := stageMovesYardOf(t, c.flow, repoFiles, map[string][]string{"decide": {"ada"}})
			if c.entry == "stored" {
				putNamed(t, y.api, "named", c.flow)
				for stage, text := range c.files {
					_, err := y.api.PutStageFile(y.ctx, "named", stage, text, "", "jo", true)
					check(err)
				}
				check(y.api.SetFlowPointer(y.ctx, "web", "", "named", "jo"))
			}
			b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
			check(err)
			// fail is the deploy's failure: the bead is in merged, its group's
			// session notes what went wrong and reports failed.
			fail := func() {
				_, err := y.api.Advance(y.ctx, b.ID, "merged", store.Expect{}, "me")
				check(err)
				_, err = y.own.Claim(y.ctx, b.ID, "deployers", "merged", "yard")
				check(err)
				session := "yardr-" + b.ID + "-merged"
				check(y.api.AddNote(y.ctx, b.ID, strings.Join(note, "\n"), session))
				if c.entry == "asked" {
					_, err = y.api.AddAsk(y.ctx, b.ID, store.Ask{Question: "Run it again, or reshape it?", To: "ada",
						Context: []string{"The deploy timed out."},
						Options: []store.AskOption{{Label: "Run it again", Consequence: "the deploy runs again"}, {Label: "Reshape it", Consequence: "it is reshaped"}},
						Move:    []string{"merged", "backlog"}}, "the-agent")
					check(err)
				}
				_, err = y.api.Done(y.ctx, b.ID, "failed", "", store.Expect{}, session)
				check(err)
			}
			if c.entry == "hand" {
				_, err = y.api.Advance(y.ctx, b.ID, "decide", store.Expect{}, "me")
				check(err)
			} else {
				check(y.own.PutGroup(y.ctx, store.Group{Name: "deployers", Runner: "manual", Limit: 1}, "jo"))
				fail()
				if c.entry == "limited" {
					// The first failure went back to new, the one round the flow
					// allows; this one is past the limit and goes to decide.
					if now := y.stage(t, b.ID); now != "new" {
						t.Fatalf("after the first failure the bead is in %s, want new", now)
					}
					fail()
				}
			}
			// The question a card took over is still on the bead, taken back.
			got := slices.DeleteFunc(stageAsks(t, y.api, b.ID), func(r store.ResolvedAsk) bool { return r.State != store.AskOpen })
			if len(got) != 1 || got[0].Ask.Stage != "decide" || got[0].Ask.To != "ada" {
				t.Fatalf("asks = %+v, want ada's decide card", got)
			}
			card := got[0].Ask
			if want := fmt.Sprintf(c.question, b.ID); card.Question != want {
				t.Errorf("question = %q, want %q", card.Question, want)
			}
			if want := append([]string{"Bead: " + b.ID + " — the work (branch yard/" + b.ID + ")"}, c.context...); !slices.Equal(card.Context, want) {
				t.Errorf("context = %q, want %q", card.Context, want)
			}
			if diff := cardOf(card); !slices.Equal(diff, c.moves) {
				t.Errorf("offers\n%q\nwant\n%q", diff, c.moves)
			}
			if card.Recommend != 0 || card.Why != "" {
				t.Errorf("recommends %d (%q), want nothing", card.Recommend, card.Why)
			}
			// Picking the way back runs the stage's step again: the bead is in it.
			if c.moves[0][0] == "merged" {
				check(y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: got[0].Note.Seq, Option: 1, Words: "try again"}, "ada"))
				if now := y.stage(t, b.ID); now != "merged" {
					t.Errorf("after the pick of the way back the bead is in %s, want merged", now)
				}
			}
		})
	}
}

// Creating a bead directly in a templated stage puts its ask with the
// created event as Entry.
func TestStageAskCreateBeadEntry(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, stageAskChoice)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "review"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 2 || got[0].Ask.Stage != "review" || got[0].Ask.Entry == 0 {
		t.Fatalf("created stage asks = %+v", got)
	}
	// A bead made in the stage has no notes, and its header says so by
	// leaving the finish line out.
	if want := stageAskContext(b.ID, "x"); !slices.Equal(got[0].Ask.Context, want) {
		t.Fatalf("created ask context %q, want %q", got[0].Ask.Context, want)
	}
	evs, err := s.Events(ctx, b.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var created uint64
	for _, e := range evs {
		if e.Kind == "created" {
			created = e.Seq
		}
	}
	if got[0].Ask.Entry != created || got[1].Ask.Entry != created {
		t.Fatalf("ask entries = %d, %d; created = %d", got[0].Ask.Entry, got[1].Ask.Entry, created)
	}
}

// Store-flow stage files live in the yard's home. Both advancing into one
// and creating a bead directly in it put the stage ask.
func TestStageAskStoreFlow(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "flows", "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "flows", "work", "review.md"), []byte(stageAskChoice), 0o644); err != nil {
		t.Fatal(err)
	}
	s := storetest.Open(t, filepath.Join(home, "yard.db"))
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{".yardr/flows/default.flow": stageAskFlow})
	if err := s.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	f, err := store.ParseFlow(stageAskFlow)
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "work"
	if _, err := s.PutFlow(ctx, *f, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFlowPointer(ctx, "web", "", "work", "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"ada"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "jo"); err != nil {
		t.Fatal(err)
	}

	for _, start := range []string{"new", "review"} {
		b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: start}, "me")
		if err != nil {
			t.Fatal(err)
		}
		if start == "new" {
			b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me")
			if err != nil {
				t.Fatal(err)
			}
		}
		got := stageAsks(t, s, b.ID)
		if len(got) != 1 || got[0].Ask.To != "ada" || got[0].Ask.Stage != "review" || got[0].Note.Author != "yard" {
			t.Fatalf("store-flow ask from %s: %+v", start, got)
		}
	}
}

// A hand move out takes the stage's open and put-aside asks back, with the
// move named; answered and declined asks stay as history.
func TestStageAskHandMove(t *testing.T) {
	t.Parallel()
	s, own, ctx := stageAskYardOwned(t, stageAskChoice)
	if _, err := s.AddUser(ctx, "grace", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"ada", "mckean", "jo", "grace"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 4 {
		t.Fatalf("asks = %d", len(got))
	}
	// You decide, on a card put before the yard dropped it: a moving pick
	// would move the bead in its write, and this is the hand move's test.
	if err := own.AgeStageAsk(b.ID, got[0].Note.Seq); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnswer(ctx, b.ID, store.Answer{Ask: got[0].Note.Seq, Option: 3, Words: "go"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnswer(ctx, b.ID, store.Answer{Ask: got[1].Note.Seq, Decline: true, Words: "not mine"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnswer(ctx, b.ID, store.Answer{Ask: got[2].Note.Seq, Later: true}, "jo"); err != nil {
		t.Fatal(err)
	}
	// Grace's stays open.
	if b, err = s.Advance(ctx, b.ID, "approved", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, s, b.ID)
	if len(got) != 4 {
		t.Fatalf("asks after the move = %d", len(got))
	}
	if got[0].State != store.AskAnswered || got[1].State != store.AskDeclined {
		t.Fatalf("states = %s, %s, %s, %s", got[0].State, got[1].State, got[2].State, got[3].State)
	}
	if got[2].State != store.AskTakenBack || got[3].State != store.AskTakenBack {
		t.Fatalf("aside and open were not taken back: %s, %s", got[2].State, got[3].State)
	}
	lines := strings.Join(got[3].Lines(agents.Catalogue()), "\n")
	if !strings.Contains(lines, "taken back by yard: moved to approved by ada") {
		t.Fatalf("take-back reads:\n%s", lines)
	}
}

// Leaving and coming back asks fresh; the old answered ask stays as history
// with its earlier entry.
func TestStageAskReentry(t *testing.T) {
	t.Parallel()
	s, own, ctx := stageAskYardOwned(t, stageAskChoice)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	first := stageAsks(t, s, b.ID)
	// You decide, on a card put before the yard dropped it: a moving pick
	// would move the bead in its write, and this is the re-entry's test.
	if err := own.AgeStageAsk(b.ID, first[0].Note.Seq); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnswer(ctx, b.ID, store.Answer{Ask: first[0].Note.Seq, Option: 3}, "ada"); err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "new", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 4 {
		t.Fatalf("asks = %d, want the old two and a fresh two", len(got))
	}
	if got[0].State != store.AskAnswered || got[1].State != store.AskTakenBack {
		t.Fatalf("old states = %s, %s", got[0].State, got[1].State)
	}
	if got[2].State != store.AskOpen || got[3].State != store.AskOpen {
		t.Fatalf("fresh states = %s, %s", got[2].State, got[3].State)
	}
	if got[2].Ask.Entry == got[0].Ask.Entry {
		t.Fatalf("fresh entry %d equals the old %d", got[2].Ask.Entry, got[0].Ask.Entry)
	}
}

// When no member got an ask, the ask goes to the operator: an empty list,
// and crew only.
func TestStageAskOperatorFallback(t *testing.T) {
	t.Parallel()
	for _, members := range [][]string{nil, {}} {
		s, ctx := stageAskYard(t, stageAskChoice)
		if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: members}, "jo"); err != nil {
			t.Fatal(err)
		}
		b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
		got := stageAsks(t, s, b.ID)
		if len(got) != 1 || got[0].Ask.To != "jo" || got[0].Note.Author != "yard" {
			t.Fatalf("members %v: asks %+v", members, got)
		}
	}
	// Crew only: a crew member has no decisions queue and is skipped.
	s, ctx := stageAskYard(t, stageAskChoice)
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "clerk", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"clerk"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 1 || got[0].Ask.To != "jo" {
		t.Fatalf("crew only: asks %+v", got)
	}
	t.Run("question card fallback", func(t *testing.T) {
		t.Parallel()
		askMovesTakeOverForTheOperator(t)
	})
}

// Where the group sets ask_crew_first and its members name a crew member,
// the ask goes to the first crew member alone; the people wait. Without
// the setting, or with no crew member named, the people are asked as
// before. The crew member answers as a member, as any member does.
func TestStageAskCrewFirst(t *testing.T) {
	t.Parallel()
	enter := func(t *testing.T, members []string, cfg map[string]any, crew ...string) (store.API, context.Context, *store.Bead) {
		t.Helper()
		s, ctx := stageAskYard(t, stageAskChoice)
		for _, name := range crew {
			if _, err := s.PutCrew(ctx, store.CrewMember{Name: name, Runner: "herdr"}, "jo"); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: members, Config: cfg}, "jo"); err != nil {
			t.Fatal(err)
		}
		b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
		return s, ctx, b
	}
	on := map[string]any{"ask_crew_first": true}

	s, ctx, b := enter(t, []string{"clerk", "ada", "mckean"}, on, "clerk")
	got := stageAsks(t, s, b.ID)
	if len(got) != 1 || got[0].Ask.To != "clerk" || got[0].Ask.Stage != "review" ||
		got[0].State != store.AskOpen || got[0].Note.Author != "yard" {
		t.Fatalf("crew-first asks = %+v, want clerk's alone", got)
	}
	// The crew member's pick moves the bead, as a member's does.
	if err := s.AddAnswer(ctx, b.ID, store.Answer{Ask: got[0].Note.Seq, Option: 1}, "clerk"); err != nil {
		t.Fatal(err)
	}
	if b, err := s.GetBead(ctx, b.ID); err != nil || b.Stage != "approved" {
		t.Fatalf("after the crew member's pick: %+v, %v", b, err)
	}

	// The first crew member in members order, of two.
	s, _, b = enter(t, []string{"ada", "boss", "clerk", "mckean"}, on, "clerk", "boss")
	if got = stageAsks(t, s, b.ID); len(got) != 1 || got[0].Ask.To != "boss" {
		t.Fatalf("two crew members: asks = %+v, want boss's alone", got)
	}

	// Unset, and set false: the people are asked, the crew member not.
	for name, cfg := range map[string]map[string]any{"unset": nil, "false": {"ask_crew_first": false}} {
		s, _, b = enter(t, []string{"clerk", "ada", "mckean"}, cfg, "clerk")
		got = stageAsks(t, s, b.ID)
		if len(got) != 2 || got[0].Ask.To != "ada" || got[1].Ask.To != "mckean" {
			t.Fatalf("%s: asks = %+v, want ada's and mckean's", name, got)
		}
	}

	// Set, with no crew member named: the people are asked as before.
	s, _, b = enter(t, []string{"ada", "mckean"}, on, "clerk")
	if got = stageAsks(t, s, b.ID); len(got) != 2 || got[0].Ask.To != "ada" || got[1].Ask.To != "mckean" {
		t.Fatalf("no crew member named: asks = %+v, want ada's and mckean's", got)
	}
}

// A member naming another yard gets one ask addressed across, queued as the
// yard's own traffic; an unreachable link logs one event and falls back to
// the operator.
func TestStageAskRemote(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{
		".yardr/flows/default.flow":      stageAskFlow,
		".yardr/flows/default/review.md": stageAskChoice,
	})
	api, own := storetest.NewOwned(t)
	ctx := context.Background()
	_ = own
	if err := api.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddPeer(ctx, store.Peer{Name: "north", Key: store.Public(k)}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AllowPeer(ctx, "north", store.PeerAllow{Send: []string{"ask"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"mckean@north"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := api.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = api.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, api, b.ID)
	if len(got) != 1 || got[0].Ask.To != "mckean@north" || got[0].Ask.Stage != "review" {
		t.Fatalf("remote put: %+v", got)
	}
	out, err := api.PeerOutbox(ctx, "north", 0)
	if err != nil || len(out) != 1 || out[0].Kind != "ask" {
		t.Fatalf("outbox = %+v, %v", out, err)
	}
	// What crosses the link is the stored card, header and all, with the
	// template's two options and no You decide.
	var sent askBody
	if err := json.Unmarshal(out[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if want := "Where should this bead go next? — " + b.ID + ": x"; sent.Ask.Question != want ||
		!slices.Equal(sent.Ask.Context, stageAskContext(b.ID, "x")) || len(sent.Ask.Options) != 2 {
		t.Fatalf("the card sent across = %+v, want the header, the template's lines and its two options", sent.Ask)
	}
	// Unreachable: no such link. One event names the bead, the stage and
	// the member, and the ask falls back to the operator.
	if err := api.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"x@nobody"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b2, err := api.CreateBead(ctx, store.NewBead{Title: "y", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b2, err = api.Advance(ctx, b2.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, api, b2.ID)
	if len(got) != 1 || got[0].Ask.To != "jo" {
		t.Fatalf("unreachable fallback: %+v", got)
	}
	evs, err := api.Events(ctx, b2.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var unreachable []store.Event
	for _, e := range evs {
		if e.Kind == "ask_unreachable" {
			unreachable = append(unreachable, e)
		}
	}
	if len(unreachable) != 1 || unreachable[0].Actor != "yard" {
		t.Fatalf("unreachable events = %+v", unreachable)
	}
	if unreachable[0].Data["stage"] != "review" || unreachable[0].Data["member"] != "x@nobody" {
		t.Fatalf("unreachable data = %+v", unreachable[0].Data)
	}
	// Unreachable: the link carries no ask out.
	if _, err := api.AllowPeer(ctx, "north", store.PeerAllow{NoSend: []string{"ask"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"mckean@north"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	b3, err := api.CreateBead(ctx, store.NewBead{Title: "z", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b3, err = api.Advance(ctx, b3.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, api, b3.ID)
	if len(got) != 1 || got[0].Ask.To != "jo" {
		t.Fatalf("no-carry fallback: %+v", got)
	}
	// A moves card that takes over a hand question keeps the ask's about-bead
	// handles and sends their titles and stages for the peer's decisions view.
	if _, err := api.AllowPeer(ctx, "north", store.PeerAllow{Send: []string{"ask"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	commitFiles(t, dir, map[string]string{
		".yardr/flows/default.flow":      askMovesFlow,
		".yardr/flows/default/decide.md": stageMovesFile,
	})
	if err := api.PutGroup(ctx, store.Group{Name: "deciders", Runner: "manual", Members: []string{"mckean@north"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddRoute(ctx, store.Route{Stage: "decide", Group: "deciders"}, "jo"); err != nil {
		t.Fatal(err)
	}
	other, err := api.CreateBead(ctx, store.NewBead{Title: "the other work", Depot: "web", Stage: "backlog"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	work, err := api.CreateBead(ctx, store.NewBead{Title: "the work", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddAsk(ctx, work.ID, store.Ask{
		Question: "Which way?", To: "jo", Context: []string{"The decision concerns two beads."},
		Options: []store.AskOption{{Label: "Keep moving", Consequence: "the work continues"}, {Label: "Return", Consequence: "the work goes back"}},
		About:   []string{other.ID}, Move: []string{"new", "backlog"},
	}, "builder"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Done(ctx, work.ID, "question", "", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	out, err = api.PeerOutbox(ctx, "north", 0)
	if err != nil || len(out) != 2 || out[1].Kind != "ask" {
		t.Fatalf("merged question outbox = %+v, %v", out, err)
	}
	if err := json.Unmarshal(out[1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Ask.About) != 1 || sent.Ask.About[0] != other.ID || len(sent.About) != 1 ||
		sent.About[0].ID != other.ID || sent.About[0].Title != "the other work" || sent.About[0].Stage != "backlog" {
		t.Fatalf("merged question about-beads = ask %q, metadata %+v; want the handle and its title and stage", sent.Ask.About, sent.About)
	}
}

// A local member's stage ask follows that user's configured peer reach, and
// taking the ask back on a hand move settles the copy.
func TestStageAskReachCopy(t *testing.T) {
	t.Parallel()
	s, own, ctx := stageAskYardOwned(t, stageAskChoice)
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"ada"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPeer(ctx, store.Peer{Name: "north", Key: store.Public(k)}, "jo"); err != nil {
		t.Fatal(err)
	}
	says := store.Says("v1")
	says.Roster = []store.PeerRosterEntry{{Name: "ada", Kind: store.RosterUser, Mail: true}}
	if err := own.PeerHeard(ctx, "north", store.Public(k), says); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AllowPeer(ctx, "north", store.PeerAllow{
		Send: []string{"ask"}, Trust: map[string]string{"ada": "ada"}, Reach: map[string]string{"ada": "ada"},
	}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "review"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 1 || got[0].Ask.To != "ada" || got[0].Note.Author != "yard" {
		t.Fatalf("local stage asks = %+v", got)
	}
	out, err := s.PeerOutbox(ctx, "north", 0)
	if err != nil || len(out) != 1 || out[0].Kind != "ask" || out[0].Re != "" {
		t.Fatalf("reach outbox = %+v, %v", out, err)
	}
	var sent struct {
		To   string    `json:"to"`
		From string    `json:"from"`
		Ask  store.Ask `json:"ask"`
	}
	if err := json.Unmarshal(out[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.To != "ada" || sent.From != "yard" || sent.Ask.To != "ada@north" || sent.Ask.Stage != "review" || sent.Ask.Entry != got[0].Ask.Entry {
		t.Fatalf("reach ask = %+v", sent)
	}
	if _, err := s.Advance(ctx, b.ID, "approved", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, s, b.ID)
	if len(got) != 1 || got[0].State != store.AskTakenBack {
		t.Fatalf("ask after hand move = %+v", got)
	}
	out, err = s.PeerOutbox(ctx, "north", 0)
	if err != nil || len(out) != 2 || out[1].Re != out[0].ID {
		t.Fatalf("settled reach outbox = %+v, %v", out, err)
	}
	var settled struct {
		Settled string `json:"settled"`
	}
	if err := json.Unmarshal(out[1].Body, &settled); err != nil || settled.Settled != "taken_back" {
		t.Fatalf("reach settle = %+v, %v", settled, err)
	}
}

// A same-stage transition is a fresh stay: the old stage ask is taken back
// and a fresh ask is put with a new entry.
func TestStageAskSameStage(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, stageAskChoice)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	first := stageAsks(t, s, b.ID)
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 4 {
		t.Fatalf("asks = %d", len(got))
	}
	if got[0].State != store.AskTakenBack || got[1].State != store.AskTakenBack {
		t.Fatalf("old states = %s, %s", got[0].State, got[1].State)
	}
	if got[2].State != store.AskOpen || got[2].Ask.Entry == first[0].Ask.Entry {
		t.Fatalf("fresh ask = %+v", got[2].Ask)
	}
	lines := strings.Join(got[0].Lines(agents.Catalogue()), "\n")
	if !strings.Contains(lines, "taken back by yard: moved to review by ada") {
		t.Fatalf("same-stage take-back reads:\n%s", lines)
	}
}

// Close takes back open stage asks with closed as the reason; reopening
// into the templated stage asks fresh.
func TestStageAskCloseReopen(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, stageAskChoice)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	first := stageAsks(t, s, b.ID)
	if b, err = s.CloseBead(ctx, b.ID, "stale", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 2 || got[0].State != store.AskTakenBack {
		t.Fatalf("after close: %+v", got)
	}
	lines := strings.Join(got[0].Lines(agents.Catalogue()), "\n")
	if !strings.Contains(lines, "taken back by yard: closed") {
		t.Fatalf("close take-back reads:\n%s", lines)
	}
	if b, err = s.Reopen(ctx, b.ID, store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, s, b.ID)
	if len(got) != 4 || got[2].State != store.AskOpen || got[2].Ask.Entry == first[0].Ask.Entry {
		t.Fatalf("after reopen: %+v", got)
	}

	// Taking a part out enters its stage just as Reopen does. The fresh ask
	// names the reopened event, before the reason note that Unfold adds.
	other, err := s.CreateBead(ctx, store.NewBead{Title: "other", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if other, err = s.Advance(ctx, other.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	carrier, err := s.FoldBeads(ctx, []string{b.ID, other.ID}, store.FoldOptions{To: "review"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unfold(ctx, carrier.ID, b.ID, "review", "split it out", "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, s, b.ID)
	evs, err := s.Events(ctx, b.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var reopened uint64
	for _, e := range evs {
		if e.Kind == "reopened" {
			reopened = max(reopened, e.Seq)
		}
	}
	open := 0
	for _, r := range got {
		if r.State != store.AskOpen {
			continue
		}
		open++
		if r.Ask.Stage != "review" || r.Ask.Entry != reopened {
			t.Errorf("unfold ask stage %q entry %d, want review entry %d", r.Ask.Stage, r.Ask.Entry, reopened)
		}
	}
	if open != 2 {
		t.Errorf("open asks after unfold = %d, want one for each reviewer; asks: %+v", open, got)
	}
}

// A broken template puts no ask and logs one event naming the stage and the
// error; the bead enters as today.
func TestStageAskBrokenTemplate(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, "Review.\n\n## Ask\nkind: choce\n")
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if b.Stage != "review" {
		t.Fatalf("broken template refused entry: %+v", b)
	}
	notes, err := s.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Fatalf("broken template put notes: %+v", notes)
	}
	evs, err := s.Events(ctx, b.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var bad []store.Event
	for _, e := range evs {
		if e.Kind == "bad_template" {
			bad = append(bad, e)
		}
	}
	if len(bad) != 1 || bad[0].Actor != "yard" || bad[0].Data["stage"] != "review" {
		t.Fatalf("bad_template events = %+v", bad)
	}
	if reason, _ := bad[0].Data["reason"].(string); !strings.Contains(reason, "ask line 4") {
		t.Fatalf("bad_template reason = %q", reason)
	}
}

// NextStages carries the current stay's bad_template reason, where the ask
// would stand: set on a broken entry, empty on a good one, and history
// once a later stay puts its asks.
func TestNextStagesTemplateError(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{
		".yardr/flows/default.flow":      stageAskFlow,
		".yardr/flows/default/review.md": stageAskChoice,
	})
	s := storetest.New(t)
	ctx := context.Background()
	if err := s.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "mckean"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: []string{"ada", "mckean"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if next, err := s.NextStages(ctx, b.ID); err != nil {
		t.Fatal(err)
	} else if next.TemplateError != "" {
		t.Fatalf("good entry template error = %q", next.TemplateError)
	}
	commitFiles(t, dir, map[string]string{".yardr/flows/default/review.md": "Review.\n\n## Ask\nkind: chek\n"})
	if b, err = s.Advance(ctx, b.ID, "new", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if next, err := s.NextStages(ctx, b.ID); err != nil {
		t.Fatal(err)
	} else if next.TemplateError != "" {
		t.Fatalf("outside the stage template error = %q", next.TemplateError)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	next, err := s.NextStages(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next.TemplateError, "ask line 4") {
		t.Fatalf("broken entry template error = %q", next.TemplateError)
	}
	// Fixed and re-entered, the old event is history: a fresh ask stands
	// and no error does.
	commitFiles(t, dir, map[string]string{".yardr/flows/default/review.md": stageAskChoice})
	if b, err = s.Advance(ctx, b.ID, "new", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if next, err := s.NextStages(ctx, b.ID); err != nil {
		t.Fatal(err)
	} else if next.TemplateError != "" {
		t.Fatalf("fixed re-entry template error = %q", next.TemplateError)
	}
	if got := stageAsks(t, s, b.ID); len(got) != 4 {
		t.Fatalf("asks after fixed re-entry = %d, want the old two and a fresh two", len(got))
	}
}

// Input and check templates put their shape: words with the move as the
// single entry, and Done firing the move with the yard's consequence.
func TestStageAskInputCheck(t *testing.T) {
	t.Parallel()
	input := "Decide.\n\n## Ask\nkind: input\nquestion: What was decided?\ncontext:\n- The bead waits in decide.\n"
	// Review's done resolves; input's default move is done.
	s, ctx := stageAskYard(t, input)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, s, b.ID)
	if len(got) != 2 || len(got[0].Ask.Options) != 0 {
		t.Fatalf("input asks = %+v", got)
	}
	if !slices.Equal(got[0].Ask.Move, []string{"done"}) {
		t.Fatalf("input move = %q", got[0].Ask.Move)
	}
	check := "Check it.\n\n## Ask\nkind: check\nquestion: Is it done?\ncontext:\n- The release waits on this.\n"
	s, ctx = stageAskYard(t, check)
	b, err = s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, s, b.ID)
	if len(got) != 2 || len(got[0].Ask.Options) != 1 || got[0].Ask.Options[0].Label != "Done" {
		t.Fatalf("check asks = %+v", got)
	}
	if got[0].Ask.Options[0].Consequence != "the bead leaves review (outcome done)" {
		t.Fatalf("check consequence = %q", got[0].Ask.Options[0].Consequence)
	}
	if !slices.Equal(got[0].Ask.Move, []string{"done"}) {
		t.Fatalf("check move = %q", got[0].Ask.Move)
	}
}

// stageMovesFlow is the shape of the design pack's flow: critique's done
// leads to decide, which the flow leaves by bare edges, to approved, back to
// draft or to backlog, none of them an outcome. Critique's changes may go back
// to draft twice.
const stageMovesFlow = "backlog -> draft\n" +
	"draft -> critique on done | backlog\n" +
	"critique -> decide on done | draft on changes max 2 then decide\n" +
	"decide -> approved | draft | backlog\n" +
	"approved -> merged\n" +
	"merged terminal\n"

// stageMovesFile is a stage file whose ask template offers the stage's moves.
const stageMovesFile = `A bead here waits for a person.

## Ask
kind: moves
question: Where should this bead go next?
context:
- The bead waits for a person; the options are the moves of this stage.
`

// movesYard is a depot on stageMovesFlow, with the repository its flow and
// stage files are read from.
type movesYard struct {
	api  store.API
	own  *store.Store
	repo string
	ctx  context.Context
}

// stageMovesYard is a depot on stageMovesFlow with the operator jo and the
// users ada, bob and hal. Each stage in who is worked by a manual group of
// the members it lists, and the stages in files have the stage file given.
func stageMovesYard(t *testing.T, files map[string]string, who map[string][]string) movesYard {
	t.Helper()
	return stageMovesYardOf(t, stageMovesFlow, files, who)
}

// stageMovesYardOf is stageMovesYard on the flow given.
func stageMovesYardOf(t *testing.T, flow string, files map[string]string, who map[string][]string) movesYard {
	t.Helper()
	repoFiles := map[string]string{".yardr/flows/default.flow": flow}
	for stage, text := range files {
		repoFiles[".yardr/flows/default/"+stage+".md"] = text
	}
	dir := gitRepo(t, repoFiles)
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	if err := s.PutDepot(ctx, store.Depot{Name: "web", Path: dir, Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bob", "hal"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	for stage, members := range who {
		g := stage + "-people"
		if err := s.PutGroup(ctx, store.Group{Name: g, Runner: "manual", Members: members}, "jo"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRoute(ctx, store.Route{Stage: stage, Group: g}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	return movesYard{s, own, dir, ctx}
}

// stage reads where the bead is.
func (y movesYard) stage(t *testing.T, id string) string {
	t.Helper()
	b, err := y.api.GetBead(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return b.Stage
}

// toDecide takes the bead to decide as a design goes when its critic is
// satisfied: into critique, and out of it with done.
func (y movesYard) toDecide(t *testing.T, id string) {
	t.Helper()
	if _, err := y.api.Advance(y.ctx, id, "critique", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.Done(y.ctx, id, "done", "", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
}

// cardOf reads the options of a stage ask as (label, move, consequence): the
// stage's own moves, and no You decide.
func cardOf(a store.Ask) [][3]string {
	var out [][3]string
	for i, o := range a.Options {
		out = append(out, [3]string{o.Label, a.Move[i], o.Consequence})
	}
	return out
}

// A moves template offers the stage's moves as the flow has them, never a
// list the stage file keeps: critique names outcomes, so it offers them, with
// the flow's own limit; decide has bare edges, so it offers the stages, and
// picking one advances there. The design flow's case: from critique's done into
// decide, the card offers approved, draft and backlog.
func TestStageAskMoves(t *testing.T) {
	t.Parallel()
	y := stageMovesYard(t, map[string]string{"critique": stageMovesFile, "decide": stageMovesFile},
		map[string][]string{"critique": {"ada"}, "decide": {"ada"}})
	b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "a design", Depot: "web", Stage: "draft"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.Advance(y.ctx, b.ID, "critique", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, y.api, b.ID)
	if len(got) != 1 || got[0].State != store.AskOpen || got[0].Note.Author != "yard" {
		t.Fatalf("asks in critique = %+v, want the yard's one for ada", got)
	}
	card := got[0].Ask
	if card.Stage != "critique" || card.Entry == 0 || !card.Moves || card.To != "ada" || card.Question != "Where should this bead go next? — "+b.ID+": a design" {
		t.Fatalf("the critique card = %+v", card)
	}
	want := [][3]string{
		{"done", "done", "The bead moves to decide."},
		{"changes", "changes", "The bead goes back to draft, with your words as the note. Round 1 of 2. The flow allows 2 rounds back to draft; after that it goes to decide instead."},
	}
	if diff := cardOf(card); !slices.Equal(diff, want) {
		t.Fatalf("critique offers\n%q\nwant\n%q", diff, want)
	}

	// Picking done is the outcome's move, and the bead's arrival in decide
	// puts the card of its bare edges.
	if err := y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: got[0].Note.Seq, Option: 1}, "ada"); err != nil {
		t.Fatal(err)
	}
	if y.stage(t, b.ID) != "decide" {
		t.Fatalf("after done the bead is in %s, want decide", y.stage(t, b.ID))
	}
	got = stageAsks(t, y.api, b.ID)
	if len(got) != 2 || got[0].State != store.AskAnswered || got[1].State != store.AskOpen {
		t.Fatalf("asks after done = %+v, want critique's answered and decide's open", got)
	}
	card = got[1].Ask
	if card.Stage != "decide" || !card.Moves || card.To != "ada" || card.Entry <= got[0].Ask.Entry {
		t.Fatalf("the decide card = %+v", card)
	}
	want = [][3]string{
		{"approved", "->approved", "The bead moves to approved."},
		{"draft", "->draft", "The bead goes back to draft, with your words as the note."},
		{"backlog", "->backlog", "The bead goes back to backlog, with your words as the note."},
	}
	if diff := cardOf(card); !slices.Equal(diff, want) {
		t.Fatalf("decide offers\n%q\nwant\n%q", diff, want)
	}

	// A later arrival can use the limit's redirect. Its card names where the
	// outcome goes now, not only the edge it used before the limit was spent.
	limited, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "a limited design", Depot: "web", Stage: "draft"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	for round := 1; round <= 3; round++ {
		if _, err := y.api.Advance(y.ctx, limited.ID, "critique", store.Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
		tasks := stageAsks(t, y.api, limited.ID)
		if len(tasks) != round {
			t.Fatalf("round %d has %d stage asks, want %d", round, len(tasks), round)
		}
		if round == 3 {
			consequence := tasks[len(tasks)-1].Ask.Options[1].Consequence
			if consequence != "The bead moves to decide. The 2 rounds back to draft are used." {
				t.Fatalf("the exhausted outcome says %q, want its current move to decide", consequence)
			}
		}
		if err := y.api.AddAnswer(y.ctx, limited.ID, store.Answer{Ask: tasks[len(tasks)-1].Note.Seq, Option: 2}, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if got := y.stage(t, limited.ID); got != "decide" {
		t.Fatalf("after the exhausted changes outcome the bead is in %s, want decide", got)
	}
}

// A card of moves is one per arrival, for the stage's people, and moves the
// bead only on a member's word: the pick of draft sends it back, as a person
// at a terminal would with yardr bead advance, and a second arrival is a
// second card, with none doubled.
func TestStageAskMovesArrivals(t *testing.T) {
	t.Parallel()
	y := stageMovesYard(t, map[string]string{"decide": stageMovesFile}, map[string][]string{"decide": {"ada"}})
	b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "a design", Depot: "web", Stage: "draft"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	open := func() []store.ResolvedAsk {
		t.Helper()
		var out []store.ResolvedAsk
		for _, r := range stageAsks(t, y.api, b.ID) {
			if r.State == store.AskOpen {
				out = append(out, r)
			}
		}
		return out
	}
	y.toDecide(t, b.ID)
	first := open()
	if len(first) != 1 || first[0].Ask.To != "ada" {
		t.Fatalf("after the first arrival: open asks %+v, want one, for ada", first)
	}

	// Someone outside the group moves nothing: the answer is refused whole.
	before := stageAnswerNotes(t, y.api, b.ID)
	if err := y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: first[0].Note.Seq, Option: 2}, "bob"); err == nil ||
		!strings.Contains(err.Error(), "only members of group decide-people may move it out of stage decide") {
		t.Fatalf("draft by someone outside the group: %v", err)
	}
	if after := stageAnswerNotes(t, y.api, b.ID); len(after) != len(before) || y.stage(t, b.ID) != "decide" || len(open()) != 1 {
		t.Fatalf("a refused answer left notes %d (was %d), the bead in %s, %d open asks", len(after), len(before), y.stage(t, b.ID), len(open()))
	}

	// A member's draft sends it back, in the answer's own write: the advance
	// reports no outcome, and the card is decided, no longer standing.
	if err := y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: first[0].Note.Seq, Option: 2, Words: "not there yet"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if y.stage(t, b.ID) != "draft" {
		t.Fatalf("after the pick of draft the bead is in %s", y.stage(t, b.ID))
	}
	if outcome, ok := stageAnswerAdvanced(t, y.api, b.ID, "draft"); !ok || outcome != "" {
		t.Fatalf("advanced into draft: outcome %q, found %v; want a move that reports none", outcome, ok)
	}
	if got := stageAsks(t, y.api, b.ID); len(got) != 1 || got[0].State != store.AskAnswered || len(open()) != 0 {
		t.Fatalf("after the pick: asks %+v, open %d; want the one, answered", got, len(open()))
	}
	// The pick moved the bead, so the card says no more of how to answer it: the
	// yard takes no pick after one that moved it.
	if lines := strings.Join(stageAsks(t, y.api, b.ID)[0].Lines(agents.Catalogue()), "\n"); !strings.Contains(lines, "ada picked 2 (draft): not there yet") ||
		strings.Contains(lines, "answer with") {
		t.Fatalf("the card reads:\n%s\nwant the pick and no way to answer again", lines)
	}

	// Back in decide it is a second arrival, and a second card: the first
	// stays decided, and the one standing is the new one.
	y.toDecide(t, b.ID)
	second := open()
	all := stageAsks(t, y.api, b.ID)
	if len(all) != 2 || len(second) != 1 || second[0].Note.Seq == first[0].Note.Seq ||
		second[0].Ask.Entry <= first[0].Ask.Entry || all[0].State != store.AskAnswered {
		t.Fatalf("after the second arrival: asks %+v, open %+v; want a second card, the first still answered", all, second)
	}
	// The old card takes no pick once the bead has been away.
	if err := y.api.AddAnswer(y.ctx, b.ID, store.Answer{Ask: first[0].Note.Seq, Option: 1}, "ada"); err == nil {
		t.Fatalf("a pick on the first arrival's card was taken in the second stay")
	}
}

// The yard's card of moves is for a bead nobody has asked about, or whose one
// question of options it takes over: where another hand ask stands, whether it
// is open or put aside, no card is put beside it, and one that stands gives way
// to an ask put later, which no other stage ask does. A withdrawn card is not
// put back when the ask is answered: the move is the asker's, as it was.
func TestStageAskMovesYieldToAHandAsk(t *testing.T) {
	t.Parallel()
	y := stageMovesYard(t, map[string]string{"decide": stageMovesFile}, map[string][]string{"decide": {"ada"}})
	ask := store.Ask{
		Question: "Hidden or deleted?", To: "ada", Context: []string{"The reviewer could not tell."},
		Options: []store.AskOption{{Label: "Hidden", Consequence: "the docs say hidden"}, {Label: "Deleted", Consequence: "the docs say deleted"}},
	}
	states := func(id string) []string {
		t.Helper()
		var out []string
		for _, r := range stageAsks(t, y.api, id) {
			out = append(out, r.Ask.Question+": "+r.State.String())
		}
		return out
	}
	newBead := func(title string) string {
		t.Helper()
		b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: title, Depot: "web", Stage: "draft"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}

	// A question that wants words is what the person is asked: no card is put
	// beside it when the bead arrives, and none when it is answered.
	words := store.Ask{Question: "Why hidden?", To: "ada", Context: []string{"The reviewer could not tell."}}
	id := newBead("asked first")
	seq, err := y.api.AddAsk(y.ctx, id, words, "jo")
	if err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Why hidden?: open"}; !slices.Equal(got, want) {
		t.Fatalf("an ask open on arrival: %q, want only %q", got, want)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: seq, Words: "the docs say hidden"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got, want := states(id), []string{"Why hidden?: answered"}; !slices.Equal(got, want) {
		t.Fatalf("the ask answered: %q, want %q: the card is not put back", got, want)
	}

	// An ask put aside still stands, and returns: no card beside it either.
	id = newBead("put aside")
	seq, err = y.api.AddAsk(y.ctx, id, words, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: seq, Later: true}, "ada"); err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Why hidden?: put aside"}; !slices.Equal(got, want) {
		t.Fatalf("an ask put aside on arrival: %q, want only %q", got, want)
	}

	// Two questions stand: the card cannot say which it takes over, so neither
	// is taken and both stand, as they always did.
	id = newBead("asked twice")
	for _, a := range []store.Ask{words, ask} {
		if _, err := y.api.AddAsk(y.ctx, id, a, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Why hidden?: open", "Hidden or deleted?: open"}; !slices.Equal(got, want) {
		t.Fatalf("two asks open on arrival: %q, want only %q", got, want)
	}

	// A question that takes several picks is not taken over: its picks are no
	// one move of the card, so it stands as it is and no card is put beside it.
	id = newBead("asked several")
	several := ask
	several.Several = true
	if _, err := y.api.AddAsk(y.ctx, id, several, "jo"); err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Hidden or deleted?: open"}; !slices.Equal(got, want) {
		t.Fatalf("a question that takes several on arrival: %q, want only %q", got, want)
	}

	// A question with files is not taken over either: the card quotes the
	// question in words and would lose the pictures it is picked by.
	id = newBead("asked with files")
	pic, err := y.api.PutBlob(y.ctx, []byte("\x89PNG\r\n\x1a\n the design"))
	if err != nil {
		t.Fatal(err)
	}
	filed := ask
	filed.Options = []store.AskOption{{Label: "Hidden", Consequence: "the docs say hidden", File: &store.BlobRef{Hash: pic.Hash, Name: "hidden.png"}}, ask.Options[1]}
	if _, err := y.api.AddAsk(y.ctx, id, filed, "jo"); err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Hidden or deleted?: open"}; !slices.Equal(got, want) {
		t.Fatalf("a question with files on arrival: %q, want only %q", got, want)
	}

	// A question with a limit is not taken over: the card's pick would be none
	// of this ask's, and the limit would be lost on it.
	id = newBead("asked with a limit")
	once := ask
	once.Options = []store.AskOption{{Label: "Hidden", Consequence: "the docs say hidden", Uses: 1}, ask.Options[1]}
	if _, err := y.api.AddAsk(y.ctx, id, once, "jo"); err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	if got, want := states(id), []string{"Hidden or deleted?: open"}; !slices.Equal(got, want) {
		t.Fatalf("a question with a limit on arrival: %q, want only %q", got, want)
	}

	// The one question of options that stands on arrival is taken over by the
	// card of moves, which quotes it (askmoves.go) since it named no moves: the
	// question is taken back naming the card, so the person is asked once and
	// nothing stays answerable for whoever works the bead next.
	id = newBead("asked options")
	seq, err = y.api.AddAsk(y.ctx, id, ask, "jo")
	if err != nil {
		t.Fatal(err)
	}
	y.toDecide(t, id)
	taken := stageAsks(t, y.api, id)
	if len(taken) != 2 || taken[0].State != store.AskTakenBack || taken[1].State != store.AskOpen || !taken[1].Ask.Moves {
		t.Fatalf("a question of options on arrival: %+v, want it taken back and the card of moves open", taken)
	}
	if lines := strings.Join(taken[0].Lines(agents.Catalogue()), "\n"); !strings.Contains(lines, fmt.Sprintf("taken back by yard: ask %d is the question now, with its options", taken[1].Note.Seq)) {
		t.Fatalf("the question reads:\n%s", lines)
	}
	wantContext := []string{
		"Bead: " + id + " — asked options (branch yard/" + id + ")",
		"The question: Hidden or deleted?",
		"The reviewer could not tell.",
		"1. Hidden - the docs say hidden",
		"2. Deleted - the docs say deleted",
		"The bead waits for a person; the options are the moves of this stage.",
	}
	if got := taken[1].Ask.Context; !slices.Equal(got, wantContext) {
		t.Fatalf("the card quotes\n%q\nwant\n%q", got, wantContext)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: seq, Option: 1}, "ada"); err == nil ||
		!strings.Contains(err.Error(), "is asked no more") {
		t.Fatalf("a pick on the question the card took over: %v", err)
	}

	// An ask put after the card takes the card back, naming the ask.
	id = newBead("asked after")
	y.toDecide(t, id)
	if got := states(id); len(got) != 1 || !strings.HasSuffix(got[0], ": open") {
		t.Fatalf("on arrival: %q, want the card", got)
	}
	seq, err = y.api.AddAsk(y.ctx, id, ask, "jo")
	if err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, y.api, id)
	if len(got) != 2 || got[0].State != store.AskTakenBack || got[1].Ask.Question != "Hidden or deleted?" || got[1].State != store.AskOpen {
		t.Fatalf("after the ask: %+v, want the card taken back and the ask open", got)
	}
	if lines := strings.Join(got[0].Lines(agents.Catalogue()), "\n"); !strings.Contains(lines, fmt.Sprintf("taken back by yard: ask %d is on the bead now", seq)) {
		t.Fatalf("the card reads:\n%s", lines)
	}

	// A decision made straight into decide with its question (yardr bead ask
	// --new --stage decide) is the same: the bead is made in the stage, which
	// puts its card, and the question comes in the same write and takes it
	// back, leaving the question the one standing.
	made, err := y.api.AskNew(y.ctx, store.NewBead{Title: "Hidden or deleted?", Depot: "web", Stage: "decide"}, ask, "jo")
	if err != nil {
		t.Fatal(err)
	}
	card := "Where should this bead go next? — " + made.Bead.ID + ": Hidden or deleted?"
	if got, want := states(made.Bead.ID), []string{card + ": taken back", "Hidden or deleted?: open"}; !slices.Equal(got, want) {
		t.Fatalf("a question asked into decide: %q, want %q", got, want)
	}

	// Another stage's card is the stage file's own making and stays: only the
	// yard's card of moves gives way. Review's choice card stands beside a
	// hand ask.
	s, ctx := stageAskYard(t, stageAskChoice)
	r, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Advance(ctx, r.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAsk(ctx, r.ID, ask, "jo"); err != nil {
		t.Fatal(err)
	}
	open := 0
	for _, a := range stageAsks(t, s, r.ID) {
		if a.State == store.AskOpen && a.Ask.Stage == "review" {
			open++
		}
	}
	if open != 2 {
		t.Fatalf("review's choice cards open beside a hand ask = %d, want both members'", open)
	}
	t.Run("named moves", func(t *testing.T) {
		t.Parallel()
		askMovesTakeOverTheQuestion(t)
	})
	t.Run("file-time validation", func(t *testing.T) {
		t.Parallel()
		askMovesRefusals(t)
	})
}
