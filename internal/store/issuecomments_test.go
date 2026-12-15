package store_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// commentFlow lets a work stage ask a person with the outcome question, and
// fail into the same stage without telling the issue.
const commentFlow = `
backlog -> new
new     -> review on done | decide on question | decide on failed | backlog
review  -> merged on done | new on changes
decide  -> new | backlog
merged terminal
`

const commentDecideFile = `A bead here waits for a person.

## Ask
kind: moves
question: Where should this report go next?
context:
- The latest note says what could not be answered.
`

// commentSource is a source that takes a comment on an issue: the call a
// crew member needs the grant of for the yard to speak in the source as it.
const commentSource = `name: linear
base: https://linear.example.com
credential:
  env: LINEAR_API_KEY
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
  comment:
    kind: update
    params:
      issue: { type: string, max: 64 }
      body: { type: string, max: 65536 }
      key: { type: string, max: 36 }
    request: { method: POST, path: /graphql }
`

const commentIssue = "https://linear.app/acme/issue/YRD-1"

// commentYard is a yard whose depot asks the people of decide (ada, unless
// others are named), with crew member yardmaster, whom a linear hook acts as,
// and the source linear, which declares the comment call.
func commentYard(t *testing.T, people ...string) (store.API, context.Context) {
	t.Helper()
	return commentYardWith(t, nil, people...)
}

// commentYardWith is commentYard whose group of decide has config too:
// ask_crew_first, say, which has clerk, a crew member, asked before the people.
func commentYardWith(t *testing.T, config map[string]any, people ...string) (store.API, context.Context) {
	t.Helper()
	if len(people) == 0 {
		people = []string{"ada"}
	}
	home := t.TempDir()
	stages := store.HomeStageDir(home, "yard")
	if err := os.MkdirAll(stages, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stages, "decide.md"), []byte(commentDecideFile), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := storetest.NewOwnedIn(t, home)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.PutDepot(ctx, store.Depot{Name: "yard", Base: "origin/main"}, "me"))
	putFlow(t, s, "yard", "", commentFlow)
	must(s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err := s.AddUser(ctx, "ada", "jo")
	must(err)
	_, err = s.PutCrew(ctx, store.CrewMember{Name: "clerk", Runner: "herdr", Config: map[string]any{}}, "me")
	must(err)
	must(s.PutGroup(ctx, store.Group{Name: "decide-people", Runner: "manual", Members: people, Config: config}, "jo"))
	_, err = s.AddRoute(ctx, store.Route{Stage: "decide", Group: "decide-people"}, "jo")
	must(err)
	_, err = s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{}}, "me")
	must(err)
	_, err = s.PutSource(ctx, "linear.yaml", commentSource, "jo")
	must(err)
	must(s.SetIdentity(ctx, "yardmaster", "linear", store.Identity{ID: "u-yardmaster"}, "jo"))
	_, err = s.PutHook(ctx, store.Hook{Name: "linear", Source: "linear", SecretFile: "/s", As: "yardmaster"}, "jo")
	must(err)
	return s, ctx
}

// asked takes a bead that tracks issues from new to decide as outcome says,
// after the question its session wrote, and says what the bead was left with.
func asked(t *testing.T, s store.API, id, outcome string, issues ...string) []store.IssueComment {
	t.Helper()
	ctx := context.Background()
	tracked(t, s, id, "task", "new", issues...)
	if err := s.AddNote(ctx, id, "Suggest backlog: the post cannot say who owns it.\nWho should own this report?", "yardr-"+id+"-new"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Done(ctx, id, outcome, "", store.Expect{}, "yardr-"+id+"-new"); err != nil {
		t.Fatal(err)
	}
	return commentsOf(t, s)
}

func commentsOf(t *testing.T, s store.API) []store.IssueComment {
	t.Helper()
	cs, err := s.IssueComments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// commentBody is what the comment of the question asked puts on the issue of
// bead id says: the card's question, which names the stage that asked, the
// lines under it, each option with what it does, the answer first, and where
// to answer. The session that asked is the one asked() names.
func commentBody(id string) string {
	return strings.Join([]string{
		"**new asks a question before the bead goes on — " + id + ": " + id + "**",
		"",
		"- Asked at new by yardr-" + id + "-new.",
		"- Suggest backlog: the post cannot say who owns it.",
		"- Who should own this report?",
		"- The latest note says what could not be answered.",
		"",
		"The options:",
		"",
		"1. **new**: Answer: the bead goes back to new, which goes on with your words as the answer.",
		"2. **backlog**: The bead goes back to backlog, with your words as the note. It comes through new again.",
		"",
		"Answer on the yard's card for " + id + ": `yardr review` at the yard, or in footplate. A reply on this issue does not answer it.",
	}, "\n")
}

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// A question asked of a bead's person is kept to be put on the issue the bead
// tracks: the words the card has, each option with what it does, and where to
// answer, under a key chosen once and kept through every try.
func TestAskPutQueuesAComment(t *testing.T) {
	t.Parallel()
	s, ctx := commentYard(t)
	got := asked(t, s, "yard-1", "question", commentIssue)
	if len(got) != 1 {
		t.Fatalf("comments %+v, want one", got)
	}
	c := got[0]
	if c.Hook != "linear" || c.As != "yardmaster" || c.Bead != "yard-1" || c.Stage != "decide" ||
		c.Source != "linear" || c.URL != commentIssue || !uuidV4.MatchString(c.Key) {
		t.Fatalf("comment %+v", c)
	}
	if want := commentBody("yard-1"); c.Body != want {
		t.Fatalf("body:\n%s\nwant:\n%s", c.Body, want)
	}
	// The card is the person's own and is put as ever.
	if cards := stageAsks(t, s, "yard-1"); len(cards) != 1 || cards[0].Ask.To != "ada" || cards[0].State != store.AskOpen {
		t.Fatalf("asks %+v, want the card for ada", cards)
	}

	// A try that failed leaves the comment as it was but for the count: the
	// same key goes to the source again, which finds what the first left.
	if err := s.IssueCommentFailed(ctx, c.ID, "the source is down", c.At.Add(60e9)); err != nil {
		t.Fatal(err)
	}
	again := commentsOf(t, s)
	if len(again) != 1 || again[0].Key != c.Key || again[0].Body != c.Body || again[0].Attempts != 1 ||
		again[0].Error != "the source is down" || again[0].RetryAt == nil {
		t.Fatalf("after a failed try: %+v", again)
	}
}

// Only a question put to a person on an issue they can be told on is
// commented: a bead that failed into the stage, one moved there by hand, one
// that tracks nothing, an issue whose source has no hook acting as a member
// and a link that only relates say nothing to the issue. Each is asked as it
// ever was.
func TestAskPutQueuesNoCommentWhere(t *testing.T) {
	t.Parallel()
	s, ctx := commentYard(t)
	if got := asked(t, s, "yard-1", "failed", commentIssue); len(got) != 0 {
		t.Fatalf("a failed outcome: %+v", got)
	}
	failedCard := func(id string, quote ...string) {
		t.Helper()
		cards := stageAsks(t, s, id)
		want := append([]string{"Bead: " + id + " — " + id + " (branch yard/" + id + ")", "Failed at new by yardr-" + id + "-new."}, quote...)
		want = append(want, "The latest note says what could not be answered.")
		if len(cards) != 1 || !slices.Equal(cards[0].Ask.Context, want) {
			t.Fatalf("failed entry %s: cards %+v, want context %q", id, cards, want)
		}
		if want := "new failed before the bead went on — " + id + ": " + id; cards[0].Ask.Question != want {
			t.Fatalf("failed entry %s: question %q, want %q", id, cards[0].Ask.Question, want)
		}
	}
	failedCard("yard-1", "Suggest backlog: the post cannot say who owns it.", "Who should own this report?")
	for _, c := range []struct {
		id    string
		notes []store.Note
		quote []string
	}{
		{"yard-6", []store.Note{
			{Author: "builder", Text: "First attempt."},
			{Author: "reviewer", Text: "The service did not start.\nCheck its credentials."},
		}, []string{"The service did not start.", "Check its credentials."}},
		{"yard-7", nil, nil},
	} {
		tracked(t, s, c.id, "task", "new", commentIssue+c.id)
		for _, n := range c.notes {
			if err := s.AddNote(ctx, c.id, n.Text, n.Author); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Done(ctx, c.id, "failed", "", store.Expect{}, "yardr-"+c.id+"-new"); err != nil {
			t.Fatal(err)
		}
		failedCard(c.id, c.quote...)
		if got := commentsOf(t, s); len(got) != 0 {
			t.Fatalf("a failed outcome on %s: %+v", c.id, got)
		}
	}
	tracked(t, s, "yard-2", "task", "new", commentIssue+"2")
	if _, err := s.Advance(ctx, "yard-2", "decide", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if got := commentsOf(t, s); len(got) != 0 {
		t.Fatalf("a move by hand: %+v", got)
	}
	if got := asked(t, s, "yard-3", "question"); len(got) != 0 {
		t.Fatalf("a bead that tracks nothing: %+v", got)
	}
	if got := asked(t, s, "yard-4", "question", "https://github.com/acme/webapp/issues/7"); len(got) != 0 {
		t.Fatalf("an issue of a source with no hook: %+v", got)
	}
	tracked(t, s, "yard-5", "task", "new")
	if _, err := s.AddLink(ctx, "yard-5", relates(commentIssue+"3"), "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddNote(ctx, "yard-5", "Who?", "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Done(ctx, "yard-5", "question", "", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if got := commentsOf(t, s); len(got) != 0 {
		t.Fatalf("a link that relates: %+v", got)
	}
	for _, id := range []string{"yard-1", "yard-2", "yard-3", "yard-4", "yard-5"} {
		if cards := stageAsks(t, s, id); len(cards) != 1 || cards[0].Ask.To != "ada" || cards[0].State != store.AskOpen {
			t.Fatalf("asks of %s: %+v, want the card for ada", id, cards)
		}
	}

}

// Without a person of decide to give a card to, it goes to the operator, who
// is a person too, and the issue is told as well.
func TestAskPutForTheOperatorQueuesAComment(t *testing.T) {
	t.Parallel()
	s, _ := commentYard(t, "bob@elsewhere")
	got := asked(t, s, "yard-1", "question", commentIssue)
	if len(got) != 1 || got[0].Bead != "yard-1" {
		t.Fatalf("comments %+v, want one", got)
	}
	if cards := stageAsks(t, s, "yard-1"); len(cards) != 1 || cards[0].Ask.To != "jo" || !cards[0].Ask.Fallback {
		t.Fatalf("asks %+v, want the card for jo as fallback", cards)
	}
}

// eventOf is the latest event of kind on the bead, which the test says there
// is.
func eventOf(t *testing.T, s store.API, bead, kind string) store.Event {
	t.Helper()
	evs, err := s.Events(context.Background(), bead, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == kind {
			return evs[i]
		}
	}
	t.Fatalf("bead %s has no %s event: %+v", bead, kind, evs)
	return store.Event{}
}

// A comment is posted only by a crew member that holds the grant of the
// source's comment call, and only for the question the bead is still asked:
// the store says so before the source is called, a posted comment is recorded
// with its id on the first line of a note, and each end of one is an event.
func TestIssueCommentEnds(t *testing.T) {
	t.Parallel()
	s, ctx := commentYard(t)
	allowed := func(c store.IssueComment) store.IssueSkip {
		t.Helper()
		skip, err := s.IssueCommentAllowed(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return skip
	}
	one := func(id, outcome, issue string) store.IssueComment {
		t.Helper()
		for _, c := range asked(t, s, id, outcome, issue) {
			if c.Bead == id {
				return c
			}
		}
		t.Fatalf("no comment for %s", id)
		return store.IssueComment{}
	}

	// No grant: nothing is sent in the member's name, and the refusal says
	// what the operator allows it with.
	c1 := one("yard-1", "question", commentIssue)
	if skip := allowed(c1); skip.Reason != store.SkipNoGrant ||
		!strings.Contains(skip.Detail, "may not comment in linear") ||
		!strings.Contains(skip.Detail, "yardr source grant linear comment --crew yardmaster") {
		t.Fatalf("without the grant: %+v", skip)
	}
	if err := s.IssueCommented(ctx, c1.ID, store.PostedComment{ID: "c-1"}); err == nil || !strings.Contains(err.Error(), "may not comment") {
		t.Fatalf("a comment recorded without the grant: %v", err)
	}
	if _, err := s.GrantSource(ctx, "linear", "comment", store.Grantee{Crew: "yardmaster"}, "", "jo"); err != nil {
		t.Fatal(err)
	}
	if skip := allowed(c1); skip.Reason != "" {
		t.Fatalf("with the grant: %+v", skip)
	}

	// It is posted: the comment's id stands on the bead as the first line of a
	// note, and the event names it.
	if err := s.IssueCommented(ctx, c1.ID, store.PostedComment{ID: "6a1d", URL: commentIssue + "#comment-6a1d"}); err != nil {
		t.Fatal(err)
	}
	if e := eventOf(t, s, "yard-1", "thread_comment"); e.Actor != "hook:linear" || e.Data["comment"] != "6a1d" || e.Data["crew"] != "yardmaster" ||
		e.Data["stage"] != "decide" || e.Data["url"] != commentIssue || e.Data["comment_url"] != commentIssue+"#comment-6a1d" {
		t.Fatalf("thread_comment %+v", e)
	}
	notes, err := s.Notes(ctx, "yard-1")
	if err != nil {
		t.Fatal(err)
	}
	last := notes[len(notes)-1]
	if first, _, _ := strings.Cut(last.Text, "\n"); first != "comment 6a1d" || last.Author != "hook:linear" || last.Kind != store.NoteNote {
		t.Fatalf("the note %+v, want one whose first line is the comment's id", last)
	}
	if got := commentsOf(t, s); len(got) != 0 {
		t.Fatalf("a posted comment is kept: %+v", got)
	}

	// The bead moved on before the comment was posted: the question is not the
	// issue's to read any more.
	c2 := one("yard-2", "question", commentIssue+"2")
	if _, err := s.Advance(ctx, "yard-2", "new", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	skip := allowed(c2)
	if skip.Reason != store.SkipStale {
		t.Fatalf("a bead that moved on: %+v", skip)
	}
	if err := s.IssueCommentSkipped(ctx, c2.ID, skip); err != nil {
		t.Fatal(err)
	}
	if e := eventOf(t, s, "yard-2", "thread_comment_skipped"); e.Actor != "hook:linear" || e.Data["reason"] != store.SkipStale || e.Data["detail"] != skip.Detail {
		t.Fatalf("thread_comment_skipped %+v", e)
	}

	// A hook removed meanwhile asks nothing more, whatever it had to do.
	c3 := one("yard-3", "question", commentIssue+"3")
	if err := s.DeleteHook(ctx, "linear", "jo"); err != nil {
		t.Fatal(err)
	}
	if skip := allowed(c3); skip.Reason != store.SkipStale || !strings.Contains(skip.Detail, "hook linear was removed") {
		t.Fatalf("a hook removed: %+v", skip)
	}

	// A crew member gone is no grant either; a reason that is none is refused,
	// and the comment stays to be ended with one.
	if err := s.DeleteCrew(ctx, "yardmaster", "", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.IssueCommentSkipped(ctx, c3.ID, store.IssueSkip{Reason: "tired"}); err == nil {
		t.Fatal("a reason that is none was taken")
	}
	if err := s.IssueCommentSkipped(ctx, c3.ID, store.IssueSkip{Reason: store.SkipFailed, Detail: "gave up"}); err != nil {
		t.Fatal(err)
	}
	if got := commentsOf(t, s); len(got) != 0 {
		t.Fatalf("comments left: %+v", got)
	}
}

// A stage whose group asks a crew member first puts nothing on the issue while
// the crew member holds the ask: it is not the person's question yet. It does
// when the ask falls through to the people, by the crew member's silence past
// the group's wait or by its pass-up, and says what the card does. A stay that
// the outcome question did not begin says nothing, however it falls through.
func TestCrewFirstAskCommentsWhenItFallsThrough(t *testing.T) {
	t.Parallel()
	s, ctx := commentYardWith(t, map[string]any{"ask_crew_first": true, "wait": "1h"}, "clerk", "ada")
	now := time.Now()
	fall := func(id string, at time.Time, want bool) {
		t.Helper()
		if placed, err := s.FallThroughStageAsk(ctx, id, at); err != nil || placed != want {
			t.Fatalf("FallThroughStageAsk(%s, %v) = %v, %v; want %v", id, at, placed, err, want)
		}
	}

	// Silence: the crew member holds the ask, and the issue is told once the
	// wait has passed and the people have it.
	if got := asked(t, s, "yard-1", "question", commentIssue); len(got) != 0 {
		t.Fatalf("a crew member's card: %+v", got)
	}
	if cards := stageAsks(t, s, "yard-1"); len(cards) != 1 || cards[0].Ask.To != "clerk" {
		t.Fatalf("asks %+v, want the card for clerk alone", cards)
	}
	fall("yard-1", now.Add(30*time.Minute), false)
	if got := commentsOf(t, s); len(got) != 0 {
		t.Fatalf("before the wait: %+v", got)
	}
	fall("yard-1", now.Add(61*time.Minute), true)
	got := commentsOf(t, s)
	if len(got) != 1 || got[0].Bead != "yard-1" || got[0].Stage != "decide" || got[0].Body != commentBody("yard-1") || !uuidV4.MatchString(got[0].Key) {
		t.Fatalf("after the wait: %+v, want the comment of the card the people were given", got)
	}
	fall("yard-1", now.Add(3*time.Hour), false)
	if got := commentsOf(t, s); len(got) != 1 {
		t.Fatalf("after a second fall-through: %+v", got)
	}

	// Pass-up: the crew member takes its ask back with its words, and the
	// people have the card, and the issue the comment, at once.
	asked(t, s, "yard-2", "question", commentIssue+"2")
	crew := asksTo(stageAsks(t, s, "yard-2"), "clerk")
	if len(crew) != 1 {
		t.Fatalf("asks of yard-2: %+v", stageAsks(t, s, "yard-2"))
	}
	if err := s.TakeBackAsk(ctx, "yard-2", crew[0].Note.Seq, "a person should decide this", "clerk"); err != nil {
		t.Fatal(err)
	}
	if got := commentsOf(t, s); len(got) != 1 {
		t.Fatalf("after the pass-up, before the people have it: %+v", got)
	}
	fall("yard-2", now, true)
	got = commentsOf(t, s)
	if len(got) != 2 || got[1].Bead != "yard-2" || got[1].Body != commentBody("yard-2") {
		t.Fatalf("after the pass-up: %+v", got)
	}

	// A bead moved there by hand was asked no question: the people are asked
	// when the crew member is silent, and the issue is told nothing.
	tracked(t, s, "yard-3", "task", "new", commentIssue+"3")
	if _, err := s.Advance(ctx, "yard-3", "decide", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	fall("yard-3", now.Add(2*time.Hour), true)
	if got := commentsOf(t, s); len(got) != 2 {
		t.Fatalf("after a stay no question began: %+v", got)
	}

	// A failed entry carries the session's note through to the people, but
	// remains silent on the issue when the crew member passes it on.
	asked(t, s, "yard-4", "failed", commentIssue+"4")
	fall("yard-4", now.Add(2*time.Hour), true)
	if got := commentsOf(t, s); len(got) != 2 {
		t.Fatalf("after a failed entry falls through: %+v", got)
	}
	cards := asksTo(stageAsks(t, s, "yard-4"), "ada")
	if len(cards) != 1 || !slices.Contains(cards[0].Ask.Context, "Suggest backlog: the post cannot say who owns it.") {
		t.Fatalf("failed entry after fall-through: %+v, want the session's note", cards)
	}
}
