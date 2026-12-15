package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

type crewStatusEvents struct {
	store.API
	events []store.Event
}

func TestInlineNudgeMailAnswerMark(t *testing.T) {
	t.Parallel()
	page := &store.InboxPage{Total: 1, Events: []store.Event{{
		Seq: 343190, Kind: "mail", Actor: "mckean",
		Data: map[string]any{
			"text": "link?", "answered": float64(343156),
			"answered_preview": "Check this now: footplate-ios-947y's title…",
		},
	}}}
	got, ok := inlineNudgeMail(page)
	want := "yardr: 343190 mail from mckean re 343156 (\"Check this now: footplate-ios-947y's title…\"): link?"
	if !ok || got != want {
		t.Fatalf("inlineNudgeMail = %q, %v; want %q, true", got, ok, want)
	}

	delete(page.Events[0].Data, "answered_preview")
	got, ok = inlineNudgeMail(page)
	want = "yardr: 343190 mail from mckean re 343156: link?"
	if !ok || got != want {
		t.Fatalf("without preview: inlineNudgeMail = %q, %v; want %q, true", got, ok, want)
	}
}

func (s crewStatusEvents) EventsOfKind(_ context.Context, kind string, limit int) ([]store.Event, error) {
	if kind != "crew_status" {
		return nil, nil
	}
	if limit > 0 && len(s.events) > limit {
		return s.events[len(s.events)-limit:], nil
	}
	return s.events, nil
}

func TestBlockedSpellStartFindsTransitionBehindOtherSessions(t *testing.T) {
	at := time.Now().Add(-6 * time.Minute)
	events := make([]store.Event, 101)
	events[0] = store.Event{Seq: 1, At: at, Data: map[string]any{"crew": "yardmaster", "status": "blocked"}}
	for i := 1; i < len(events); i++ {
		events[i] = store.Event{Seq: uint64(i + 1), At: at.Add(time.Duration(i) * time.Second),
			Data: map[string]any{"crew": "another-member", "status": "working"}}
	}
	d := &Dispatcher{Store: crewStatusEvents{events: events}}
	s := &memberSession{member: store.CrewMember{Name: "yardmaster"}}

	seq, gotAt, ok := d.blockedSpellStart(context.Background(), s)
	if !ok || seq != 1 || !gotAt.Equal(at) {
		t.Fatalf("blocked spell start = (%d, %s, %t), want (1, %s, true)", seq, gotAt, ok, at)
	}
}

// What a blocked pane offers a person is read from the pane alone, for any
// harness: the last run of lines numbered 1, 2, 3 in order, and the line above
// it for the question. A list the yard cannot read whole offers nothing,
// since a digit is pressed into the pane on someone's word.
func TestDialogChoices(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, tail, question string
		// choices are "<digit> <text>", in order.
		choices []string
	}{
		{"the pane of a hook's dialog in Claude Code",
			" Bash command\n\n   yardr bead ask yardr-1abc - --to jo\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n\n Esc to cancel",
			"Do you want to proceed?", []string{"1 Yes", "2 No"}},
		{"a Codex approval, whose cursor is ›",
			"  Would you like to run the following command?\n\n  $ git push origin main\n\n› 1. Yes, proceed (y)\n  2. Yes, and don't ask again for commands that start with `git push` (p)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel",
			"$ git push origin main",
			[]string{"1 Yes, proceed (y)", "2 Yes, and don't ask again for commands that start with `git push` (p)", "3 No, and tell Codex what to do differently (esc)"}},
		{"a cursor written >", "Continue?\n> 1. Yes\n  2. No", "Continue?", []string{"1 Yes", "2 No"}},
		{"no mark on any answer", "Which?\n1. left\n2. right", "Which?", []string{"1 left", "2 right"}},
		{"trailing spaces and a carriage return", "Proceed?  \r\n❯ 1. Yes  \r\n  2. No \r", "Proceed?", []string{"1 Yes", "2 No"}},
		{"a list that begins on the screen's first row has no question above it", "1. Yes\n2. No", "", []string{"1 Yes", "2 No"}},
		{"the last list, not an earlier one of the agent's", "Steps:\n1. read\n2. write\n3. test\nAll done. Allow it?\n❯ 1. Yes\n  2. No",
			"All done. Allow it?", []string{"1 Yes", "2 No"}},
		{"nine answers", "Pick\n1. a\n2. b\n3. c\n4. d\n5. e\n6. f\n7. g\n8. h\n9. i", "Pick",
			[]string{"1 a", "2 b", "3 c", "4 d", "5 e", "6 f", "7 g", "8 h", "9 i"}},

		{"a list cut off by the top of the screen", "  2. Yes, and don't ask again\n  3. No, and tell Claude what to do differently\n\n Esc to cancel", "", nil},
		{"digits out of order", "Proceed?\n1. Yes\n3. No", "", nil},
		{"digits repeated", "Proceed?\n1. Yes\n1. No", "", nil},
		{"a list that begins at 2", "Proceed?\n2. Yes\n3. No", "", nil},
		{"a lone 1. is a line of text", "Next steps\n1. rerun the tests", "", nil},
		{"the last run only: an earlier list does not stand in for it", "1. read\n2. write\nAllow it?\n3. Yes\n4. No", "", nil},
		{"a blank line breaks the run", "Proceed?\n1. Yes\n\n2. No", "", nil},
		{"a version number is no answer", "yardr 1.2.3 is out\n1.2.3 changelog", "", nil},
		{"no list", "Allow this command? (y/n)", "", nil},
		{"a text field", "Paste code here if prompted >", "", nil},
		{"an empty pane", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			question, choices := dialogChoices(tc.tail)
			var got []string
			for _, c := range choices {
				got = append(got, c.key+" "+c.text)
			}
			if question != tc.question || strings.Join(got, "\n") != strings.Join(tc.choices, "\n") {
				t.Errorf("dialogChoices = %q, %q; want %q, %q", question, got, tc.question, tc.choices)
			}
			if len(choices) == 0 && question != "" {
				t.Errorf("a question %q with no choices", question)
			}
		})
	}
}
