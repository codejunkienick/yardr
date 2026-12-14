package cards_test

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/cards"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestOperatorCardReadsFollowThePaneAuthor(t *testing.T) {
	_, st := storetest.NewOwned(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.AddUser(ctx, "jo", "jo")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
	must(err)
	pid := os.Getpid()
	p, err := peer.Describe(pid)
	must(err)
	must(st.CrewStarted(ctx, "yardmaster", map[string]any{"shell_pid": pid, "shell_start": p.Start}))

	src := cards.Source{Store: st, Device: func(context.Context) bool { return true }}
	if _, err := src.Cards(ctx, "jo", "open", []string{"ask"}, 0, "jo", "jo"); err != nil {
		t.Fatalf("operator's Cards = %v", err)
	}
	if _, err := src.Cards(store.WithCaller(ctx, pid), "jo", "open", []string{"ask"}, 0, "jo", "jo"); err == nil || !strings.Contains(err.Error(), "operator's device") {
		t.Fatalf("Cards from the crew pane = %v, want operator-device refusal", err)
	}
}

// An ask decided between the queue's read and its own stands in the open
// list no more: each card a list holds is in the state the list was asked
// for as the card was read.
func TestCardsKeepTheStateAsked(t *testing.T) {
	ctx := context.Background()
	_, st := storetest.NewOwned(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.AddUser(ctx, "jo", "jo")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Move the links"}, "yardmaster")
	must(err)
	ask := func(q string) uint64 {
		t.Helper()
		seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: q, To: "jo", Context: []string{"the links."},
			Options: []store.AskOption{{Label: "Now", Consequence: "tonight"}, {Label: "Later", Consequence: "Friday"}}}, "yardmaster")
		must(err)
		return seq
	}
	first, second := ask("Move them now?"), ask("Tell the readers?")
	src := cards.Source{Store: st, Allow: func(context.Context, *store.Store, string) error { return nil }}
	// between is made after the queue is read and before any ask is.
	var between func()
	t.Cleanup(cards.SwapUserAsksForTest(func(s *store.Store, ctx context.Context, name, actor string, viewer ...string) (*store.AskQueue, error) {
		q, err := s.UserAsks(ctx, name, actor, viewer...)
		if between != nil {
			between()
		}
		return q, err
	}))
	cardIDs := func(state string) []string {
		t.Helper()
		list, err := src.Cards(ctx, "jo", state, []string{"ask"}, 0, "jo", "jo")
		must(err)
		var out []string
		for _, c := range list {
			if (c.State == "open") != (state == "open") {
				t.Errorf("the %s list holds %s at %s", state, c.ID, c.State)
			}
			out = append(out, c.ID)
		}
		return out
	}
	id := func(seq uint64) string { return "ask:" + b.ID + ":" + strconv.FormatUint(seq, 10) }

	between = func() { must(st.AnswerAskExpected(ctx, b.ID, first, 0, 1, "", "jo", false, 0, nil, 0)) }
	if got := cardIDs("open"); !slices.Equal(got, []string{id(second)}) {
		t.Fatalf("the open cards with the first answered between the reads = %v, want %v", got, []string{id(second)})
	}
	between = nil
	if got := cardIDs("decided"); len(got) != 1 || got[0] != id(first) {
		t.Fatalf("the decided cards = %v, want the first", got)
	}
}
