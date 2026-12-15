package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/cards"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/yardkey"
)

// cardYard is turnYard's two cards for jo, a bead parked in proof for the
// manual group elders (jo), and a preview waiting for approval, served on
// a socket.
type cardYard struct {
	turnYard
	parked string
	sock   string
	c      *Client
}

func newCardYard(t *testing.T) cardYard {
	t.Helper()
	ctx := context.Background()
	y := cardYard{turnYard: newTurnYard(t, "Move the links now?", "Close sketch PR #3?")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(y.st.PutGroup(ctx, store.Group{Name: "elders", Runner: "manual", Limit: 5, Members: []string{"jo"}}, "jo"))
	proofing, err := store.ParseFlow("draft -> proof on done\nproof -> published on done | draft on changes\npublished terminal\n")
	must(err)
	proofing.Name = "proofing"
	_, err = y.st.PutFlow(ctx, *proofing, "jo")
	must(err)
	_, err = y.st.AddRoute(ctx, store.Route{Stage: "proof", Group: "elders"}, "jo")
	must(err)
	b, err := y.st.CreateBead(ctx, store.NewBead{Title: "Publish the notes", Stage: "proof", Metadata: map[string]any{"flow": "proofing"}}, "yardmaster")
	must(err)
	y.parked = b.ID
	_, err = y.st.ProposePreview(ctx, store.NewPreview{App: "site", Command: "npm run dev", Dir: t.TempDir(), Port: 4000}, "jo")
	must(err)
	sock := socket(t)
	serve(t, sock, Handler(y.st, nil).ServeHTTP)
	y.sock, y.c = sock, NewClient(sock)
	return y
}

func ids(list []cards.Card) []string {
	var out []string
	for _, c := range list {
		out = append(out, c.ID)
	}
	return out
}

func actions(c *cards.Card) []string {
	var out []string
	for _, a := range c.Actions {
		out = append(out, a.Action)
	}
	return out
}

func intp(n int) *int { return &n }

// The three calls over a socket client, by position as yardr's own builds
// make them.
func getCards(c *Client, user, state string, kinds []string, limit int) ([]cards.Card, error) {
	return callV[[]cards.Card](c, context.Background(), "Cards", user, state, kinds, limit, "jo", "jo")
}

func getCard(c *Client, id, actor string) (*cards.Card, error) {
	return callV[*cards.Card](c, context.Background(), "GetCard", id, actor, actor)
}

func actCard(c *Client, req cards.CardAction, actor string) (*cards.CardActionResult, error) {
	return callV[*cards.CardActionResult](c, context.Background(), "ActCard", req, actor)
}

// Cards reads jo's asks, parked bead and preview as one list, each card with
// the guard its write names and the actions jo may take; GetCard reads one
// by its ID with its bead's body; a state, family or ID it does not know is
// refused by shape, never echoed.
func TestCardsReadsAsksMovesAndPreviews(t *testing.T) {
	y := newCardYard(t)
	ask0, ask1 := fmt.Sprintf("ask:%s:%d", y.bead, y.asks[0]), fmt.Sprintf("ask:%s:%d", y.bead, y.asks[1])
	// A kept page has a preview row, which is its address and no card.
	ref, err := y.st.PutBlob(context.Background(), []byte("<!DOCTYPE html><p>kept</p>"))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := y.st.PublishPage(context.Background(), store.NewPage{Title: "kept", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := getCard(y.c, "preview:"+store.WatchApp(kept.Bead.ID), "jo"); err == nil {
		t.Errorf("the card of a page's row = %+v, want none", c)
	}
	list, err := getCards(y.c, "jo", "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{ask0, ask1, "move:" + y.parked, "preview:site"}; !slices.Equal(ids(list), want) {
		t.Fatalf("Cards = %v, want %v", ids(list), want)
	}
	a := list[0]
	if a.Kind != "ask" || a.State != "open" || a.Turn != 0 || a.Title != "Move the links now?" || a.Summary != "the links." || len(a.Options) != 3 {
		t.Errorf("ask card = %+v", a)
	}
	if got := actions(&a); !slices.Equal(got, []string{"pick", "defer", "decline", "take_back"}) {
		t.Errorf("ask actions = %v", got)
	}
	if o := a.Actions[0].Options; len(o) != 3 || o[1].Number != 2 || o[1].Label != "After Friday" {
		t.Errorf("pick options = %+v", o)
	}
	m := list[2]
	if m.Kind != "move" || m.Revision == "" || m.Stage != "proof" || m.Group != "elders" || len(m.Actions) != 1 || len(m.Actions[0].Moves) != 2 {
		t.Errorf("move card = %+v", m)
	}
	p := list[3]
	if p.Kind != "preview" || p.State != "open" || p.Revision == "" || p.App == nil || p.Summary != "npm run dev" ||
		!slices.Equal(actions(&p), []string{"approve_preview", "refuse_preview"}) {
		t.Errorf("preview card = %+v", p)
	}

	for _, c := range []struct {
		kinds []string
		state string
		limit int
		want  []string
	}{
		{[]string{"move"}, "", 0, []string{"move:" + y.parked}},
		{[]string{"ask", "preview"}, "open", 1, []string{ask0}},
		{nil, "decided", 0, nil},
	} {
		got, err := getCards(y.c, "jo", c.state, c.kinds, c.limit)
		if err != nil || !slices.Equal(ids(got), c.want) {
			t.Errorf("Cards(%v, %q, %d) = %v, %v; want %v", c.kinds, c.state, c.limit, ids(got), err, c.want)
		}
	}
	// ada's own queue holds no preview: they are the operator's decisions.
	if got, err := getCards(y.c, "ada", "", nil, 0); err != nil || len(got) != 0 {
		t.Errorf("ada's cards = %v, %v; want none", ids(got), err)
	}

	got, err := getCard(y.c, "move:"+y.parked, "jo")
	if err != nil || got.ID != "move:"+y.parked || got.Revision != m.Revision {
		t.Fatalf("GetCard move = %+v, %v", got, err)
	}
	if got, err = getCard(y.c, ask1, "jo"); err != nil || got.Title != "Close sketch PR #3?" || got.Bead != y.bead {
		t.Fatalf("GetCard ask = %+v, %v", got, err)
	}
	if _, err := getCard(y.c, fmt.Sprintf("ask:%s:999", y.bead), "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetCard of no ask = %v, want not found", err)
	}
	for _, bad := range []struct{ call func() error }{
		{func() error { _, err := getCard(y.c, "secret:hunter2", "jo"); return err }},
		{func() error { _, err := getCard(y.c, "ask:hunter2", "jo"); return err }},
		{func() error { _, err := getCards(y.c, "jo", "hunter2", nil, 0); return err }},
		{func() error { _, err := getCards(y.c, "jo", "", []string{"hunter2"}, 0); return err }},
	} {
		if err := bad.call(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("a read of what is no card = %v, want refused without echoing it", err)
		}
	}
}

// An ask that names a default is a card like any ask, with the default and its
// time while the yard will take it (and without them once the yard dropped
// them), and once the yard took it a card of the decided with the answer's mark
// and time, whose pick is Change: offered while the bead is open, where a pick
// drawn at the turn of the open card is stale, and not offered once it is
// closed, since the default stands, so that ActCard refuses it as the card does
// not offer it and the store's refusal is never reached. An ask the yard had not
// taken when its bead closed is a plain card from then on: no default, a Pick
// that the store takes. No other test drives the card of a default.
func TestCardOfAnAskWithADefault(t *testing.T) {
	y := newCardYard(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(y.st.SetSetting(ctx, store.AskDefaultsSetting, "on", "jo"))
	soon := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	later := soon.Add(3 * time.Hour)
	// The bead whose ask is still waiting when the operator switches the setting
	// off, apart from the one that closes, which drops its asks' defaults too.
	other, err := y.st.CreateBead(ctx, store.NewBead{Title: "Another piece of work"}, "yardmaster")
	must(err)
	ask := func(bead, question string, by time.Time) string {
		t.Helper()
		seq, err := y.st.AddAsk(ctx, bead, store.Ask{Question: question, To: "jo", Context: []string{"the flag."},
			Options:    []store.AskOption{{Label: "keep", Consequence: "as the others"}, {Label: "retain", Consequence: "as the docs"}},
			AskDefault: store.AskDefault{Default: []int{2}, By: &by}}, "yardmaster")
		must(err)
		return fmt.Sprintf("ask:%s:%d", bead, seq)
	}
	changed, closed := ask(y.bead, "Name the flag?", soon), ask(y.bead, "Name the release?", soon)
	left := ask(y.bead, "Name the cable?", later.Add(time.Hour))
	waits := ask(other.ID, "Name the tool?", later)
	card := func(id string) *cards.Card {
		t.Helper()
		c, err := getCard(y.c, id, "jo")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	pickLabel := func(c *cards.Card) string {
		for _, a := range c.Actions {
			if a.Action == "pick" {
				return a.Label
			}
		}
		return ""
	}

	// Open, the card says what the yard takes and when, as the other reads do.
	list, err := getCards(y.c, "jo", "open", []string{"ask"}, 0)
	must(err)
	for _, id := range []string{changed, waits} {
		i := slices.IndexFunc(list, func(c cards.Card) bool { return c.ID == id })
		if i < 0 || !slices.Equal(list[i].Default, []int{2}) || list[i].DefaultAt == nil || list[i].State != "open" || pickLabel(&list[i]) != "Pick" {
			t.Errorf("the open card %s = %+v", id, list)
		}
	}
	if c := card(waits); c.DefaultAt == nil || !c.DefaultAt.Equal(later) || c.Decision != nil {
		t.Errorf("the open card names %v by %v with %+v", c.Default, c.DefaultAt, c.Decision)
	}

	// The yard takes the two that are due, and the card is a decided one: the
	// answer is the yard's, with its own time, and the pick is Change.
	if pass, err := y.st.FireTimers(ctx, soon.Add(time.Minute)); err != nil || pass.Fired != 2 {
		t.Fatalf("FireTimers = %+v, %v, want the two asks taken", pass, err)
	}
	c := card(changed)
	if c.State != "answered" || c.Decision == nil || !c.Decision.ByDefault || c.Decision.Option != 2 || c.Decision.AnsweredAt == nil ||
		time.Since(*c.Decision.AnsweredAt) > time.Minute || !slices.Equal(c.Default, []int{2}) || c.DefaultAt == nil || !c.DefaultAt.Equal(soon) {
		t.Fatalf("the card taken by default = %+v with %+v", c, c.Decision)
	}
	if got := actions(c); !slices.Equal(got, []string{"pick"}) || pickLabel(c) != "Change" {
		t.Errorf("the card taken by default offers %v, labelled %q, want Change", got, pickLabel(c))
	}
	decided, err := getCards(y.c, "jo", "decided", []string{"ask"}, 0)
	must(err)
	// Newest decision first: the pass took them in the order they were asked.
	if got := ids(decided); !slices.Equal(got, []string{closed, changed}) {
		t.Errorf("the decided cards are %v, want the two the yard took, newest first", got)
	}
	// A pick drawn at the turn of the open card is stale, and refused as such.
	if _, err := actCard(y.c, cards.CardAction{ID: changed, Action: "pick", Turn: intp(0), Option: 1}, "jo"); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a pick from before the yard took the default = %v, want it stale", err)
	}
	// Change, from the turn the card stands at: the pick is the person's, and the
	// card says so, with no mark of the yard's and no time.
	if _, err := actCard(y.c, cards.CardAction{ID: changed, Action: "pick", Turn: intp(c.Turn), Option: 1}, "jo"); err != nil {
		t.Fatalf("Change = %v", err)
	}
	if c = card(changed); c.Decision == nil || c.Decision.ByDefault || c.Decision.AnsweredAt != nil || c.Decision.Option != 1 || pickLabel(c) != "Pick" {
		t.Errorf("the card after the change = %+v with %+v, labelled %q", c, c.Decision, pickLabel(c))
	}

	// Closed, the bead keeps the default: the card offers no pick, and a pick sent
	// anyway is refused as not offered, with the ask as it was.
	taken := card(closed)
	if c = card(left); !slices.Equal(c.Default, []int{2}) || c.DefaultAt == nil || c.State != "open" {
		t.Fatalf("the card of the ask the yard will take, before the close = %+v", c)
	}
	_, err = y.st.CloseBead(ctx, y.bead, "done", store.Expect{}, "yardmaster")
	must(err)
	c = card(closed)
	if c.State != "answered" || !c.Decision.ByDefault || len(c.Actions) != 0 || c.Turn != taken.Turn {
		t.Errorf("the card taken by default of a closed bead = %+v offering %v", c, actions(c))
	}
	_, err = actCard(y.c, cards.CardAction{ID: closed, Action: "pick", Turn: intp(c.Turn), Option: 1}, "jo")
	if err == nil || strings.Contains(err.Error(), "the default stands") || !strings.Contains(err.Error(), closed) {
		t.Errorf("a pick on the card of a closed bead = %v, want the card's own refusal, before the store's", err)
	}
	if after := card(closed); after.Turn != c.Turn || !after.Decision.ByDefault {
		t.Errorf("the ask after the refused pick = %+v with %+v", after, after.Decision)
	}

	// The ask the yard had not taken is a plain one: the close dropped its
	// default, so its card says none and offers Pick, not Change, and the store
	// takes the pick as a person's.
	if c = card(left); c.State != "open" || c.Default != nil || c.DefaultAt != nil || pickLabel(c) != "Pick" {
		t.Errorf("the card of an ask the yard had not taken, on a closed bead = %+v offering %v", c, actions(c))
	}
	if _, err := actCard(y.c, cards.CardAction{ID: left, Action: "pick", Turn: intp(c.Turn), Option: 1}, "jo"); err != nil {
		t.Errorf("a pick on the card of an ask the yard had not taken, on a closed bead = %v", err)
	}
	if c = card(left); c.State != "answered" || c.Decision == nil || c.Decision.ByDefault || c.Decision.Option != 1 {
		t.Errorf("the card after that pick = %+v with %+v", c, c.Decision)
	}

	// The operator switches the setting off, which drops the default of the ask
	// still waiting on the bead that is open: the card is a plain one.
	if c = card(waits); !slices.Equal(c.Default, []int{2}) || c.DefaultAt == nil || c.State != "open" {
		t.Fatalf("the card of the ask the yard will take, before the switch = %+v", c)
	}
	must(y.st.SetSetting(ctx, store.AskDefaultsSetting, "off", "jo"))
	if c = card(waits); c.State != "open" || c.Default != nil || c.DefaultAt != nil || pickLabel(c) != "Pick" {
		t.Errorf("the card whose default was dropped = %+v", c)
	}
}

// ActCard makes the write each action stands for, from the guard the card
// was read at: a stale turn, held count or revision is a conflict and
// writes nothing, an action the card does not offer is refused, and a
// second write from the same read is a conflict too.
func TestActCardWritesFromTheCardItRead(t *testing.T) {
	y := newCardYard(t)
	ask0, ask1 := fmt.Sprintf("ask:%s:%d", y.bead, y.asks[0]), fmt.Sprintf("ask:%s:%d", y.bead, y.asks[1])
	act := func(req cards.CardAction) (*cards.CardActionResult, error) { return actCard(y.c, req, "jo") }

	if _, err := act(cards.CardAction{ID: ask0, Action: "pick", Turn: intp(1), Option: 1}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a pick from a turn the card is not at = %v, want a conflict", err)
	}
	if _, err := act(cards.CardAction{ID: ask0, Action: "pick", Option: 1}); err == nil || !strings.Contains(err.Error(), "turn: the card's turn is required") {
		t.Fatalf("a pick with no turn = %v, want refused", err)
	}
	if _, err := act(cards.CardAction{ID: ask0, Action: "approve", Turn: intp(0)}); err == nil || !strings.Contains(err.Error(), "does not offer approve") {
		t.Fatalf("an approval of a plain ask = %v, want refused as not offered", err)
	}
	res, err := act(cards.CardAction{ID: ask0, Action: "pick", Turn: intp(0), Option: 2})
	if err != nil || res.State != "answered" || res.Turn != 1 {
		t.Fatalf("the pick = %+v, %v", res, err)
	}
	if got := y.ask(t, y.asks[0]); got.Option != 2 || got.Turn != 1 {
		t.Fatalf("the picked card is %+v", got)
	}
	if _, err := act(cards.CardAction{ID: ask0, Action: "pick", Turn: intp(0), Option: 1}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("the pick again from the same read = %v, want a conflict", err)
	}
	// A card of an ask that takes several says so and marks every recommended
	// option; its pick takes picks, guarded by the turn as one pick is, and the
	// card then says every pick with its label. picks beside option, a pick
	// outside the options, one named twice and picks on another action are
	// refused, and one number as picks is valid.
	t.Run("several picks", func(t *testing.T) {
		seq, err := y.st.AddAsk(context.Background(), y.bead, store.Ask{Question: "Which findings get fixed?", To: "jo",
			Context: []string{"the review found three."}, Several: true, Recommended: []int{1, 3}, Why: "both sit in the changed code",
			Options: []store.AskOption{{Label: "The race", Consequence: "fixed here"}, {Label: "The stale comment", Consequence: "left alone"}, {Label: "The slow test", Consequence: "fixed here"}}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		c, err := getCard(y.c, id, "jo")
		if err != nil || !c.Several || c.Recommend != 1 || !slices.Equal(c.Recommended, []int{1, 3}) || !slices.Equal(actions(c), []string{"pick", "defer", "decline", "take_back"}) {
			t.Fatalf("the several card = %+v, %v", c, err)
		}
		var marked []int
		for _, o := range c.Actions[0].Options {
			if o.Recommended {
				marked = append(marked, o.Number)
			}
		}
		if !slices.Equal(marked, []int{1, 3}) {
			t.Errorf("the pick's recommended options = %v, want [1 3]", marked)
		}
		for name, req := range map[string]cards.CardAction{
			"option beside picks":        {ID: id, Action: "pick", Turn: intp(0), Option: 1, Picks: []int{1, 3}},
			"a pick past the options":    {ID: id, Action: "pick", Turn: intp(0), Picks: []int{1, 9}},
			"a pick named twice":         {ID: id, Action: "pick", Turn: intp(0), Picks: []int{3, 3}},
			"You decide beside another":  {ID: id, Action: "pick", Turn: intp(0), Picks: []int{1, 4}},
			"picks from a turn not held": {ID: id, Action: "pick", Turn: intp(1), Picks: []int{1, 3}},
		} {
			if _, err := act(req); err == nil {
				t.Errorf("%s was taken", name)
			}
		}
		if _, err := act(cards.CardAction{ID: id, Action: "defer", Turn: intp(0), Picks: []int{1, 3}}); err == nil || !strings.Contains(err.Error(), "defer takes no picks") {
			t.Errorf("picks on defer = %v, want refused", err)
		}
		if got := y.ask(t, seq); got.State != "open" || got.Turn != 0 {
			t.Fatalf("a refused pick changed the card: %s at turn %d", got.State, got.Turn)
		}
		res, err := act(cards.CardAction{ID: id, Action: "pick", Turn: intp(0), Picks: []int{3, 1}})
		if err != nil || res.State != "answered" || res.Turn != 1 {
			t.Fatalf("the picks = %+v, %v", res, err)
		}
		c, err = getCard(y.c, id, "jo")
		if err != nil || c.Decision == nil || c.Decision.Option != 1 || !slices.Equal(c.Decision.Picks, []int{1, 3}) ||
			!slices.Equal(c.Decision.PickLabels, []string{"The race", "The slow test"}) {
			t.Fatalf("the answered card's decision = %+v, %v", c.Decision, err)
		}
		// A newer pick of one number, sent as picks, replaces the list.
		if _, err := act(cards.CardAction{ID: id, Action: "pick", Turn: intp(1), Picks: []int{2}}); err != nil {
			t.Fatal(err)
		}
		if c, _ = getCard(y.c, id, "jo"); c.Decision == nil || c.Decision.Option != 2 || c.Decision.Picks != nil {
			t.Fatalf("the card after one number = %+v", c.Decision)
		}
	})
	// An ask with files: the card carries the context files as refs and each
	// option's file on the option, in the card and in the pick's options, with
	// the type the bytes say, so a client draws a picture or a text without
	// fetching it first; an option with none carries none.
	t.Run("files", func(t *testing.T) {
		ctx := context.Background()
		put := func(data string) *store.BlobRef {
			t.Helper()
			ref, err := y.st.PutBlob(ctx, []byte(data))
			if err != nil {
				t.Fatal(err)
			}
			return ref
		}
		before, dark, draft := put("\x89PNG\r\n\x1a\n before"), put("\x89PNG\r\n\x1a\n dark"), put("the first draft")
		seq, err := y.st.AddAsk(ctx, y.bead, store.Ask{Question: "Which one?", To: "jo", Context: []string{"two of them."},
			Files: []store.BlobRef{{Hash: before.Hash, Name: "before.png"}},
			Options: []store.AskOption{
				{Label: "Dark", Consequence: "it keeps the colours", File: &store.BlobRef{Hash: dark.Hash, Name: "dark.png"}},
				{Label: "Draft", Consequence: "words instead", File: &store.BlobRef{Hash: draft.Hash, Name: "draft.txt"}},
				{Label: "Neither", Consequence: "no file"},
			}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		c, err := getCard(y.c, fmt.Sprintf("ask:%s:%d", y.bead, seq), "jo")
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Files) != 1 || c.Files[0].Hash != before.Hash || c.Files[0].Type != "image/png" || c.Files[0].Name != "before.png" || c.Files[0].Bytes != before.Bytes {
			t.Errorf("the card's context files = %+v, want the image as a ref", c.Files)
		}
		if f := c.Options[0].File; f == nil || f.Hash != dark.Hash || f.Kind() != "image" || c.Options[1].File == nil || !c.Options[1].File.IsText() || c.Options[2].File != nil || c.Options[3].File != nil {
			t.Errorf("the card's options carry %+v, want an image, a text and none", c.Options)
		}
		var pick []cards.CardOption
		for _, a := range c.Actions {
			if a.Action == "pick" {
				pick = a.Options
			}
		}
		if len(pick) != 4 || pick[0].File == nil || pick[0].File.Name != "dark.png" || pick[1].File == nil || pick[1].File.Name != "draft.txt" || pick[2].File != nil || pick[3].File != nil {
			t.Errorf("the pick's options carry %+v, want the files of the first two", pick)
		}
		// A client that does not know the fields reads what it always read: the
		// numbered options with their labels and lines, and answers one by its
		// number, the files an extra it never draws.
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		var old struct {
			Options []struct{ Label, Consequence string }
			Actions []struct {
				Action  string
				Options []struct {
					Number             int
					Label, Consequence string
				}
			}
		}
		if err := json.Unmarshal(raw, &old); err != nil || len(old.Options) != 4 || old.Options[0].Label != "Dark" || old.Options[1].Consequence != "words instead" {
			t.Fatalf("a client that ignores the files reads %+v, %v", old, err)
		}
		if got := old.Actions[0]; got.Action != "pick" || len(got.Options) != 4 || got.Options[1].Number != 2 || got.Options[1].Label != "Draft" {
			t.Errorf("the pick as that client reads it = %+v", got)
		}
		res, err := act(cards.CardAction{ID: c.ID, Action: "pick", Turn: intp(0), Option: 2})
		if err != nil || res.State != "answered" {
			t.Errorf("the pick of option 2 by its number = %+v, %v", res, err)
		}
	})
	t.Run("defer between read and take-back", func(t *testing.T) {
		ctx := context.Background()
		src := cards.Source{Store: y.st, Allow: func(ctx context.Context, st *store.Store, name string) error {
			// The card has read the ask when it checks whether to offer defer.
			if name == "DeferAskExpected" {
				if err := y.c.DeferAskExpected(ctx, y.bead, y.asks[1], 0, "jo"); err != nil {
					t.Fatal(err)
				}
			}
			return allowed(ctx, st, name)
		}}
		req := cards.CardAction{ID: ask1, Action: "take_back", Turn: intp(0), Words: "settled"}
		if got, err := src.ActCard(ctx, req, "jo"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("take-back from before defer = %+v, %v; want a conflict", got, err)
		}
		a := y.ask(t, y.asks[1])
		if a.State != store.AskAside.String() || a.Turn != 1 {
			t.Fatalf("the ask after the conflict = %s at turn %d, want aside at turn 1", a.State, a.Turn)
		}
		req.Turn = intp(a.Turn)
		if got, err := act(req); err != nil || got.State != "taken back" || got.Turn != 2 {
			t.Fatalf("take-back at the current turn = %+v, %v", got, err)
		}
	})

	m, err := getCard(y.c, "move:"+y.parked, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := act(cards.CardAction{ID: m.ID, Action: "move", Revision: "stale", Outcome: "done"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a move from another revision = %v, want a conflict", err)
	}
	if res, err = act(cards.CardAction{ID: m.ID, Action: "move", Revision: m.Revision, Outcome: "done"}); err != nil || res.Moved == nil || res.Moved.Stage != "published" {
		t.Fatalf("the move = %+v, %v", res, err)
	}

	p, err := getCard(y.c, "preview:site", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := act(cards.CardAction{ID: p.ID, Action: "refuse_preview", Revision: "stale"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a refusal from another revision = %v, want a conflict", err)
	}
	if res, err = act(cards.CardAction{ID: p.ID, Action: "approve_preview", Revision: p.Revision}); err != nil || res.State != "answered" || res.Preview == nil {
		t.Fatalf("the approval = %+v, %v", res, err)
	}
	if _, err := act(cards.CardAction{ID: p.ID, Action: "refuse_preview", Revision: p.Revision}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a refusal from the read before the approval = %v, want a conflict", err)
	}

	// A field a card action has not refuses the call, without naming it.
	hc := overSocket(y.sock)
	body := fmt.Sprintf(`{"req":{"id":%q,"action":"defer","turn":0,"hunter2":1},"actor":"jo"}`, ask0)
	if got := string(post(t, hc, "ActCard", body)); !strings.Contains(got, "a field a card action has not") || strings.Contains(got, "hunter2") {
		t.Fatalf("ActCard with a stray field = %s", got)
	}
	if got := string(post(t, hc, "ActCard", `{"hunter2":1,"actor":"jo"}`)); !strings.Contains(got, "an argument: ActCard has none") || strings.Contains(got, "hunter2") {
		t.Fatalf("ActCard with a stray argument = %s", got)
	}
}

// An intervening direct defer between ActCard's read and its store write
// makes approve (single-phase and phased) and give_secret return ErrConflict,
// keep the defer intact, and produce no approval, external call, or
// secret-file effect. Retrying at the new turn succeeds.
func TestActCardRefusesStaleTurnOnInterveningDefer(t *testing.T) {
	t.Run("approve", func(t *testing.T) {
		ctx := context.Background()
		y := newCardYard(t)
		key, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := y.st.AddPeer(ctx, store.Peer{Name: "north", Key: store.Public(key), URL: "http://north.test"}, "jo"); err != nil {
			t.Fatal(err)
		}
		if _, err := y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
			t.Fatal(err)
		}
		seq, err := y.st.AddAsk(ctx, y.bead, store.Ask{
			Question: "Raise north's mail limit?",
			To:       "jo",
			Context:  []string{"busy day"},
			Run:      &store.AskRun{Argv: []string{"peer", "allow", "north", "--mail-limit", "300"}},
		}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		src := cards.Source{Store: y.st, Allow: func(ctx context.Context, st *store.Store, name string) error {
			// The card has read the ask at turn 0 when it checks whether to offer defer.
			if name == "DeferAskExpected" {
				if err := y.c.DeferAskExpected(ctx, y.bead, seq, 0, "jo"); err != nil {
					t.Fatal(err)
				}
			}
			return allowed(ctx, st, name)
		}}
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		req := cards.CardAction{ID: id, Action: "approve", Turn: intp(0), Weighed: true}
		if got, err := src.ActCard(ctx, req, "jo"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("approve from before defer = %+v, %v; want ErrConflict", got, err)
		}
		if a := y.ask(t, seq); a.State != store.AskAside.String() || a.Turn != 1 {
			t.Fatalf("ask after conflict = %s at turn %d, want aside at turn 1", a.State, a.Turn)
		}
		p, err := y.st.GetPeer(ctx, "north")
		if err != nil {
			t.Fatal(err)
		}
		if got := p.MailsAnHour(); got != store.PeerMailLimit {
			t.Fatalf("peer mail limit after conflict = %d, want %d", got, store.PeerMailLimit)
		}
		req.Turn = intp(1)
		if got, err := actCard(y.c, req, "jo"); err != nil || got.State != "answered" || got.Turn != 2 {
			t.Fatalf("approve at current turn = %+v, %v", got, err)
		}
		p, err = y.st.GetPeer(ctx, "north")
		if err != nil {
			t.Fatal(err)
		}
		if got := p.MailsAnHour(); got != 300 {
			t.Fatalf("peer mail limit after approval at turn 1 = %d, want 300", got)
		}
	})

	t.Run("approve_phased", func(t *testing.T) {
		ctx := context.Background()
		y := newCardYard(t)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)
		decl := "\nname: notify\nbase: " + srv.URL + `
credential: { env: NOTIFY_TOKEN }
calls:
  ping:
    kind: update
    params:
      room: { type: string, log: true }
    request:
      method: POST
      path: /rooms/{room}/ping
`
		if _, err := y.st.PutSource(ctx, "notify.yaml", decl, "jo"); err != nil {
			t.Fatal(err)
		}
		env := filepath.Join(t.TempDir(), "notify.env")
		if err := os.WriteFile(env, []byte("NOTIFY_TOKEN=tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := y.st.SetSource(ctx, "notify", store.SourceEnvFile, env, "jo"); err != nil {
			t.Fatal(err)
		}
		if _, err := y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
			t.Fatal(err)
		}
		seq, err := y.st.AddAsk(ctx, y.bead, store.Ask{
			Question: "Ping the room?",
			To:       "jo",
			Context:  []string{"check alert"},
			Run:      &store.AskRun{Argv: []string{"call", "notify", "ping", "room=ops"}},
		}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		src := cards.Source{Store: y.st, Allow: func(ctx context.Context, st *store.Store, name string) error {
			if name == "DeferAskExpected" {
				if err := y.c.DeferAskExpected(ctx, y.bead, seq, 0, "jo"); err != nil {
					t.Fatal(err)
				}
			}
			return allowed(ctx, st, name)
		}}
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		req := cards.CardAction{ID: id, Action: "approve", Turn: intp(0), Weighed: true}
		if got, err := src.ActCard(ctx, req, "jo"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("phased approve from before defer = %+v, %v; want ErrConflict", got, err)
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("external source calls on stale phased approve = %d, want 0", got)
		}
		if a := y.ask(t, seq); a.State != store.AskAside.String() || a.Turn != 1 {
			t.Fatalf("phased ask after conflict = %s at turn %d, want aside at turn 1", a.State, a.Turn)
		}
		req.Turn = intp(1)
		if got, err := actCard(y.c, req, "jo"); err != nil || got.State != "answered" || got.Turn != 2 {
			t.Fatalf("phased approve at current turn = %+v, %v", got, err)
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("external source calls after approval at turn 1 = %d, want 1", got)
		}
	})

	t.Run("give_secret", func(t *testing.T) {
		ctx := context.Background()
		y := newCardYard(t)
		if _, err := y.st.PutSource(ctx, "crm.yaml", secretDecl, "jo"); err != nil {
			t.Fatal(err)
		}
		seq, err := y.st.AddAsk(ctx, y.bead, store.Ask{
			Question: "Give crm credential?",
			To:       "jo",
			Context:  []string{"needed for sync"},
			Secret:   &store.AskSecret{Source: "crm"},
		}, "jo")
		if err != nil {
			t.Fatal(err)
		}
		src := cards.Source{Store: y.st, Allow: func(ctx context.Context, st *store.Store, name string) error {
			if name == "DeferAskExpected" {
				if err := y.c.DeferAskExpected(ctx, y.bead, seq, 0, "jo"); err != nil {
					t.Fatal(err)
				}
			}
			return allowed(ctx, st, name)
		}}
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		req := cards.CardAction{
			ID: id, Action: "give_secret", Turn: intp(0),
			Values: map[string]string{"CRM_TOKEN": "tok-123"}, Weighed: true,
		}
		if got, err := src.ActCard(ctx, req, "jo"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("give_secret from before defer = %+v, %v; want ErrConflict", got, err)
		}
		if a := y.ask(t, seq); a.State != store.AskAside.String() || a.Turn != 1 {
			t.Fatalf("secret ask after conflict = %s at turn %d, want aside at turn 1", a.State, a.Turn)
		}
		gotSrc, err := y.st.GetSource(ctx, "crm")
		if err != nil {
			t.Fatal(err)
		}
		if gotSrc.EnvFile != "" || gotSrc.EnvFileUnset != "" {
			t.Fatalf("source credential written on conflict: env_file=%q unset=%q", gotSrc.EnvFile, gotSrc.EnvFileUnset)
		}
		if _, err := y.st.GiveSecret(store.ExpectAskTurn(ctx, 0), y.bead, seq, req.Values, "ada", true); err == nil ||
			errors.Is(err, store.ErrConflict) || strings.Contains(err.Error(), "at turn") {
			t.Fatalf("unauthorized stale secret giving = %v, want policy refusal without turn", err)
		}
		req.Turn = intp(1)
		if got, err := actCard(y.c, req, "jo"); err != nil || got.Keyed == nil || got.State != "answered" || got.Turn != 2 {
			t.Fatalf("give_secret at current turn = %+v, %v", got, err)
		}
		if gotSrc, err := y.st.GetSource(ctx, "crm"); err != nil || gotSrc.EnvFile == "" {
			t.Fatalf("source credential after give_secret at turn 1 = %+v, %v; want env_file set", gotSrc, err)
		}
	})
}

// A slow phased approval on one card does not block ActCard on an unrelated
// card: each card write is guarded by its own store write rather than a
// package-wide mutex.
func TestActCardDoesNotBlockUnrelatedCardsDuringSlowApproval(t *testing.T) {
	ctx := context.Background()
	y := newCardYard(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	decl := "\nname: slow\nbase: " + srv.URL + `
credential: { env: SLOW_TOKEN }
calls:
  ping:
    kind: update
    params:
      room: { type: string, log: true }
    request:
      method: POST
      path: /rooms/{room}/ping
`
	if _, err := y.st.PutSource(ctx, "slow.yaml", decl, "jo"); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), "slow.env")
	if err := os.WriteFile(env, []byte("SLOW_TOKEN=tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.SetSource(ctx, "slow", store.SourceEnvFile, env, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	slowSeq, err := y.st.AddAsk(ctx, y.bead, store.Ask{
		Question: "Ping slow source?",
		To:       "jo",
		Context:  []string{"check alert"},
		Run:      &store.AskRun{Argv: []string{"call", "slow", "ping", "room=ops"}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}

	approveErr := make(chan error, 1)
	go func() {
		_, err := actCard(y.c, cards.CardAction{
			ID: fmt.Sprintf("ask:%s:%d", y.bead, slowSeq), Action: "approve", Turn: intp(0), Weighed: true,
		}, "jo")
		approveErr <- err
	}()
	<-entered

	// An unrelated card completes while the phased approval is still blocked.
	ask0 := fmt.Sprintf("ask:%s:%d", y.bead, y.asks[0])
	if res, err := actCard(y.c, cards.CardAction{ID: ask0, Action: "pick", Turn: intp(0), Option: 1}, "jo"); err != nil || res.State != "answered" {
		close(release)
		t.Fatalf("unrelated pick during slow approval = %+v, %v", res, err)
	}

	close(release)
	if err := <-approveErr; err != nil {
		t.Fatalf("slow approval = %v", err)
	}
}

// From a bead's agent's pane the cards offer, and ActCard makes, only what
// its socket class lets an agent make: taking its own ask back.
func TestActCardHoldsABeadsAgentToTakeBack(t *testing.T) {
	ctx := context.Background()
	y := newCardYard(t)
	me, err := peer.Describe(os.Getpid())
	if err != nil {
		t.Skipf("the OS does not describe this process: %v", err)
	}
	if err := y.st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 3}, "jo"); err != nil {
		t.Fatal(err)
	}
	sess, err := y.st.Claim(ctx, y.bead, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.st.MarkRunning(ctx, sess.ID, map[string]any{"agent": "yardr-one", "shell_pid": os.Getpid(), "shell_start": me.Start}); err != nil {
		t.Fatal(err)
	}
	if kind, err := y.st.CallerOf(store.WithCaller(ctx, os.Getpid())); err != nil || kind != store.CallerBead {
		t.Fatalf("this process is %v, %v: want a bead's pane", kind, err)
	}
	// A socket that knows its peer: every call below is this pane's.
	sock := socket(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(y.st, nil), ConnContext: ConnContext}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	pane := NewClient(sock)
	seq, err := y.st.AddAsk(ctx, y.bead, store.Ask{Question: "Keep the old links?", To: "jo", Context: []string{"the links."}}, "yardr-one")
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
	c, err := getCard(pane, id, "yardr-one")
	if err != nil || !slices.Equal(actions(c), []string{"take_back"}) {
		t.Fatalf("the asker's card from the pane = %v, %v; want take_back alone", actions(c), err)
	}
	if _, err := actCard(pane, cards.CardAction{ID: id, Action: "words", Turn: intp(0), Words: "keep"}, "yardr-one"); err == nil || !strings.Contains(err.Error(), "not for a bead's agent") {
		t.Fatalf("an answer from the pane = %v, want the socket's refusal", err)
	}
	if res, err := actCard(pane, cards.CardAction{ID: id, Action: "take_back", Turn: intp(0), Words: "done here"}, "yardr-one"); err != nil || res.State != "taken back" {
		t.Fatalf("the take-back from the pane = %+v, %v", res, err)
	}
}

// Over the network an operator's device reads its own user's cards, with no
// preview and no approval among them, and makes the writes of Calls through
// ActCard as its user and no one else; any other device is served no card.
func TestCardsOverTheNetwork(t *testing.T) {
	y := newCardYard(t)
	h := NewUserServer(y.st, func(context.Context) string { return "south" }, nil).Handler()
	var reply struct{ Result []cards.Card }
	raw := call(t, h, y.phone, "Cards", `{"user":"jo"}`)
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatalf("Cards over the network = %s: %v", raw, err)
	}
	if got := ids(reply.Result); len(got) != 3 || slices.Contains(got, "preview:site") {
		t.Fatalf("jo's device reads %v, want the asks and the move alone", got)
	}
	// ada is no operator: her device reads her queue with UserAsks, which
	// the listener shapes, and is served no card, her own included.
	if got := call(t, h, y.tabs, "Cards", `{"user":"ada"}`); !strings.Contains(got, "the cards are an operator's device's") {
		t.Fatalf("ada's device reading her cards = %s, want refused", got)
	}
	if got := call(t, h, y.tabs, "Cards", `{"user":"jo"}`); !strings.Contains(got, "this device calls as ada") {
		t.Fatalf("ada's device reading jo's cards = %s, want refused", got)
	}
	if got := call(t, h, y.phone, "GetCard", `{"id":"preview:site"}`); !strings.Contains(got, `"not-found"`) {
		t.Fatalf("jo's device reading the preview card = %s, want not found", got)
	}
	if got := call(t, h, y.phone, "ActCard", `{"req":{"id":"preview:site","action":"approve_preview","revision":"x"}}`); !strings.Contains(got, "make it by its own call") {
		t.Fatalf("jo's device approving a preview through ActCard = %s, want refused", got)
	}
	pick := fmt.Sprintf(`{"req":{"id":"ask:%s:%d","action":"pick","turn":0,"option":1}`, y.bead, y.asks[0])
	if got := call(t, h, y.tabs, "ActCard", pick+`,"actor":"jo"}`); !strings.Contains(got, "this device calls as ada") {
		t.Fatalf("ada's device acting as jo = %s, want refused", got)
	}
	if got := call(t, h, y.phone, "ActCard", pick+`}`); !strings.Contains(got, `"state":"answered"`) {
		t.Fatalf("jo's device picking = %s", got)
	}
}

// A preview's decision names the proposal it was read at, and a mapping
// card's put-aside and take-back take no held count, which only its pick
// and decline name.
func TestActCardTakesTheBridgesRequests(t *testing.T) {
	ctx := context.Background()
	y := newTurnYard(t)
	bead, seq, _ := heldCard(t, y.st)
	for app, port := range map[string]int{"site": 4000, "docs": 4001} {
		if _, err := y.st.ProposePreview(ctx, store.NewPreview{App: app, Command: "npm run dev", Dir: t.TempDir(), Port: port}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	sock := socket(t)
	serve(t, sock, Handler(y.st, nil).ServeHTTP)
	c := NewClient(sock)
	for _, action := range []string{"approve_preview", "refuse_preview"} {
		if _, err := actCard(c, cards.CardAction{ID: "preview:site", Action: action}, "jo"); err == nil || !strings.Contains(err.Error(), "revision is required") {
			t.Fatalf("%s with no revision = %v, want refused", action, err)
		}
	}
	site, err := getCard(c, "preview:site", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if res, err := actCard(c, cards.CardAction{ID: site.ID, Action: "approve_preview", Revision: site.Revision}, "jo"); err != nil || res.State != "answered" {
		t.Fatalf("approving a preview = %+v, %v", res, err)
	}
	if _, err := actCard(c, cards.CardAction{ID: site.ID, Action: "approve_preview", Revision: site.Revision}, "jo"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("approving a decided preview again = %v, want a conflict", err)
	}
	// A forget and a new proposal of the same form is a new card: the
	// decision read before them decides nothing.
	docs, err := getCard(c, "preview:docs", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.RefusePreview(ctx, "docs", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.ForgetPreview(ctx, "docs", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.ProposePreview(ctx, store.NewPreview{App: "docs", Command: "npm run dev", Dir: docs.App.Dir, Port: 4001}, "jo"); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"approve_preview", "refuse_preview"} {
		if _, err := actCard(c, cards.CardAction{ID: docs.ID, Action: action, Revision: docs.Revision}, "jo"); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("%s of the new proposal from the old read = %v, want a conflict", action, err)
		}
	}
	if p, err := y.st.GetPreview(ctx, "docs"); err != nil || p.State != store.PreviewPending {
		t.Fatalf("the new proposal after the stale decisions = %+v, %v; want pending", p, err)
	}

	id := fmt.Sprintf("ask:%s:%d", bead, seq)
	m, err := getCard(c, id, "jo")
	if err != nil || m.Kind != "identity" || m.Held == nil || !slices.Contains(actions(m), "defer") || !slices.Contains(actions(m), "take_back") {
		t.Fatalf("the mapping card = %+v, %v", m, err)
	}
	if _, err := actCard(c, cards.CardAction{ID: id, Action: "decline", Turn: intp(0), Words: "spam"}, "jo"); err == nil || !strings.Contains(err.Error(), "held count is required") {
		t.Fatalf("a decline with no held count = %v, want refused", err)
	}
	if res, err := actCard(c, cards.CardAction{ID: id, Action: "defer", Turn: intp(0)}, "jo"); err != nil || res.State != "put aside" {
		t.Fatalf("putting the mapping card aside = %+v, %v", res, err)
	}
	if res, err := actCard(c, cards.CardAction{ID: id, Action: "take_back", Turn: intp(1), Words: "known"}, "jo"); err != nil || res.State != "taken back" {
		t.Fatalf("taking the mapping card back = %+v, %v", res, err)
	}
}

// A card offers an answer or an approval to whom its write takes it from:
// a run command to the one it was asked of, never to an operator reading
// their queue; a stage card to the stage's members, not to an operator
// outside them, and in a group with no members to anyone.
func TestCardsOfferWhatTheirWritesTake(t *testing.T) {
	ctx := context.Background()
	y := newCardYard(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := y.st.PutSource(ctx, "crm.yaml", secretDecl, "jo")
	must(err)
	_, err = y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
	must(err)
	grant, err := y.st.AddAsk(ctx, y.bead, store.Ask{Question: "Grant it?", To: "ada", Context: []string{"for the sync"},
		Run: &store.AskRun{Argv: []string{"source", "grant", "crm", "read", "--crew", "yardmaster", "--as", "ada"}}}, "yardmaster")
	must(err)
	for _, seq := range []uint64{grant, pairAsk(t, y.st, y.bead, "ada", "watch", "ada")} {
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		if c, err := getCard(y.c, id, "ada"); err != nil || !slices.Contains(actions(c), "approve") {
			t.Errorf("ada's run card %s offers %v, %v; want approve", id, actions(c), err)
		}
		if c, err := getCard(y.c, id, "jo"); err != nil || slices.Contains(actions(c), "approve") {
			t.Errorf("the operator reading ada's run card %s is offered %v, %v; want no approve", id, actions(c), err)
		}
	}

	repo := gitRepo(t, map[string]string{".yardr/flows/default.flow": "new -> review\nreview -> approved on done | new on changes\napproved terminal\n",
		".yardr/flows/default/review.md": "Review it.\n\n## Ask\nkind: choice\nquestion: Ship it?\ncontext:\n- the diff\ndone: It ships.\nchanges: It goes back.\n"})
	must(y.st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotGit, Path: repo, Base: "main"}, "jo"))
	must(y.st.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual"}, "jo"))
	_, err = y.st.AddRoute(ctx, store.Route{Stage: "review", Group: "reviewers"}, "jo")
	must(err)
	stageCard := func(members []string) string {
		t.Helper()
		must(y.st.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "manual", Members: members}, "jo"))
		b, err := y.st.CreateBead(ctx, store.NewBead{Title: "Ship the shed", Depot: "web", Stage: "new"}, "jo")
		must(err)
		_, err = y.st.Advance(ctx, b.ID, "review", store.Expect{}, "jo")
		must(err)
		notes, err := y.st.Notes(ctx, b.ID)
		must(err)
		return fmt.Sprintf("ask:%s:%d", b.ID, notes[len(notes)-1].Seq)
	}
	id := stageCard([]string{"ada"})
	if c, err := getCard(y.c, id, "ada"); err != nil || c.Kind != "stage_ask" || !slices.Equal(actions(c), []string{"pick", "defer", "decline"}) {
		t.Errorf("the member's stage card = %+v, %v", c, err)
	}
	if c, err := getCard(y.c, id, "jo"); err != nil || slices.ContainsFunc(actions(c), func(a string) bool { return a != "take_back" }) {
		t.Errorf("the operator outside the group is offered %v, %v; want take_back at most", actions(c), err)
	}
	id = stageCard(nil)
	if c, err := getCard(y.c, id, "ada"); err != nil || c.To != "jo" || !slices.Contains(actions(c), "pick") {
		t.Fatalf("the open group's fallback card, read by ada = %+v, %v", c, err)
	}
	if res, err := actCard(y.c, cards.CardAction{ID: id, Action: "pick", Turn: intp(0), Option: 1}, "ada"); err != nil || res.State != "answered" {
		t.Fatalf("ada's pick on the fallback card = %+v, %v", res, err)
	}
}

// Two actions on one card at once act one at a time: of simultaneous
// approvals of a preview from one read, one approves and the rest are
// conflicts; a put-aside and an approval of a run card from one turn make
// one of them, and the other is a conflict.
func TestActCardActsOnceFromOneRead(t *testing.T) {
	y := newCardYard(t)
	p, err := getCard(y.c, "preview:site", "jo")
	if err != nil {
		t.Fatal(err)
	}
	race := func(reqs []cards.CardAction, actor string) (ok []string) {
		t.Helper()
		type result struct {
			action string
			err    error
		}
		out := make(chan result, len(reqs))
		for _, req := range reqs {
			go func() {
				_, err := actCard(y.c, req, actor)
				out <- result{req.Action, err}
			}()
		}
		for range reqs {
			r := <-out
			if r.err == nil {
				ok = append(ok, r.action)
			} else if !errors.Is(r.err, store.ErrConflict) {
				t.Fatalf("%s = %v, want done or a conflict", r.action, r.err)
			}
		}
		return ok
	}
	if _, err := y.st.PutCrew(context.Background(), store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	approvals := slices.Repeat([]cards.CardAction{{ID: p.ID, Action: "approve_preview", Revision: p.Revision}}, 8)
	if ok := race(approvals, "jo"); len(ok) != 1 {
		t.Fatalf("eight approvals of one preview from one read made %d, want 1", len(ok))
	}
	for i := range 4 {
		seq := pairAsk(t, y.st, y.bead, "ada", fmt.Sprintf("watch%d", i), "ada")
		id := fmt.Sprintf("ask:%s:%d", y.bead, seq)
		ok := race([]cards.CardAction{{ID: id, Action: "defer", Turn: intp(0)}, {ID: id, Action: "approve", Turn: intp(0), Weighed: true}}, "ada")
		if len(ok) != 1 {
			t.Fatalf("a put-aside and an approval from turn 0 made %v, want one", ok)
		}
		if a := y.ask(t, seq); (ok[0] == "defer") != (a.State == store.AskAside.String()) {
			t.Fatalf("after %s alone the card is %s", ok[0], a.State)
		}
		// The yard has one pairing open at a time.
		if ok[0] == "approve" {
			if _, err := y.st.DevicePairClose(context.Background(), "jo"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A field the action does not take is refused, a zero one too, by name; the
// fields its action takes pass.
func TestActCardRefusesAnotherActionsFields(t *testing.T) {
	y := newCardYard(t)
	ask0 := fmt.Sprintf("ask:%s:%d", y.bead, y.asks[0])
	hc := overSocket(y.sock)
	for _, c := range []struct{ req, field string }{
		{fmt.Sprintf(`{"id":%q,"action":"words","turn":0,"words":"later","option":0}`, ask0), "option"},
		{fmt.Sprintf(`{"id":%q,"action":"defer","turn":0,"held":0}`, ask0), "held"},
		{fmt.Sprintf(`{"id":%q,"action":"defer","turn":0,"revision":""}`, ask0), "revision"},
		{fmt.Sprintf(`{"id":"move:%s","action":"move","revision":"x","outcome":"done","turn":0}`, y.parked), "turn"},
		{`{"id":"preview:site","action":"approve_preview","revision":"x","weighed":false}`, "weighed"},
		{fmt.Sprintf(`{"id":%q,"action":"pick","turn":0,"option":1,"values":{}}`, ask0), "values"},
		{fmt.Sprintf(`{"id":%q,"action":"pick","turn":0,"option":1,"held":0}`, ask0), "held"},
		{fmt.Sprintf(`{"id":%q,"action":"pick","turn":0,"option":1,"held":null}`, ask0), "held"},
		{fmt.Sprintf(`{"id":%q,"action":"decline","turn":0,"words":"later","held":0}`, ask0), "held"},
		{fmt.Sprintf(`{"id":%q,"action":"decline","turn":0,"words":"later","held":null}`, ask0), "held"},
	} {
		got := string(post(t, hc, "ActCard", `{"req":`+c.req+`,"actor":"jo"}`))
		if !strings.Contains(got, "takes no "+c.field) {
			t.Errorf("ActCard %s = %s, want %s refused", c.req, got, c.field)
		}
	}
	for _, req := range []cards.CardAction{
		{ID: ask0, Action: "pick", Turn: intp(0), Option: 1, Held: intp(0)},
		{ID: ask0, Action: "decline", Turn: intp(0), Words: "later", Held: intp(0)},
	} {
		if _, err := actCard(y.c, req, "jo"); err == nil || !strings.Contains(err.Error(), "takes no held") {
			t.Errorf("direct ActCard %+v = %v, want held refused", req, err)
		}
	}
	// A field spelt in another case is no field of a card action.
	if got := string(post(t, hc, "ActCard", fmt.Sprintf(`{"req":{"id":%q,"action":"pick","turn":0,"Option":1},"actor":"jo"}`, ask0))); !strings.Contains(got, "a field a card action has not") {
		t.Errorf("ActCard with Option = %s, want refused", got)
	}
	if a := y.ask(t, y.asks[0]); a.State != store.AskOpen.String() {
		t.Fatalf("after the refused requests the ask is %s", a.State)
	}
	if got := string(post(t, hc, "ActCard", fmt.Sprintf(`{"req":{"id":%q,"action":"pick","turn":0,"option":1,"weighed":false},"actor":"jo"}`, ask0))); !strings.Contains(got, `"state":"answered"`) {
		t.Fatalf("a pick with its own fields = %s", got)
	}
}

// A retried move is refused as stale, as every other retried write is,
// though the move took its card away.
func TestActCardRetriedMoveIsAConflict(t *testing.T) {
	y := newCardYard(t)
	m, err := getCard(y.c, "move:"+y.parked, "jo")
	if err != nil {
		t.Fatal(err)
	}
	req := cards.CardAction{ID: m.ID, Action: "move", Revision: m.Revision, Outcome: "done"}
	if _, err := actCard(y.c, req, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := actCard(y.c, req, "jo"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("the move again = %v, want a conflict", err)
	}
	if _, err := actCard(y.c, cards.CardAction{ID: "move:yd-none", Action: "move", Revision: "x", Outcome: "done"}, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a move of no bead = %v, want not found", err)
	}
}

// An operator reading another user's queue is served each parked bead as
// their own card on it, the one GetCard and ActCard read by its ID, and no
// card where they have no move of the bead.
func TestCardsOfAnotherQueueRoundTrip(t *testing.T) {
	ctx := context.Background()
	y := newCardYard(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	park := func(group string, members ...string) string {
		t.Helper()
		must(y.st.PutGroup(ctx, store.Group{Name: group, Runner: "manual", Limit: 5, Members: members}, "jo"))
		f, err := store.ParseFlow("draft -> " + group + "-edit on done\n" + group + "-edit -> published on done\npublished terminal\n")
		must(err)
		f.Name = group
		_, err = y.st.PutFlow(ctx, *f, "jo")
		must(err)
		_, err = y.st.AddRoute(ctx, store.Route{Stage: group + "-edit", Group: group}, "jo")
		must(err)
		b, err := y.st.CreateBead(ctx, store.NewBead{Title: "Edit for " + group, Stage: group + "-edit", Metadata: map[string]any{"flow": group}}, "yardmaster")
		must(err)
		return b.ID
	}
	adas := park("scribes", "ada")
	shared := park("editors", "ada", "jo")
	if rows, err := y.st.Waiting(ctx, "ada", "jo", "jo"); err != nil || len(rows) != 2 {
		t.Fatalf("ada's parked beads read by jo = %+v, %v; want both", rows, err)
	}
	list, err := getCards(y.c, "ada", "", []string{"move"}, 0)
	if err != nil || !slices.Equal(ids(list), []string{"move:" + shared}) {
		t.Fatalf("ada's move cards read by jo = %v, %v; want %s alone, not %s", ids(list), err, shared, adas)
	}
	got, err := getCard(y.c, list[0].ID, "jo")
	if err != nil {
		t.Fatal(err)
	}
	got.Body = ""
	listed, _ := json.Marshal(list[0])
	read, _ := json.Marshal(got)
	if string(listed) != string(read) {
		t.Fatalf("the listed card\n%s\nis not the one GetCard reads\n%s", listed, read)
	}
	if res, err := actCard(y.c, cards.CardAction{ID: got.ID, Action: "move", Revision: list[0].Revision, Outcome: "done"}, "jo"); err != nil || res.Moved == nil {
		t.Fatalf("jo's move of the listed card = %+v, %v", res, err)
	}
}
