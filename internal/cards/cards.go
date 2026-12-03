// Package cards serves a person's decisions as one card model, for the
// socket's and the listener's Cards, GetCard and ActCard (internal/rpc).
package cards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"yardr.dev/yardr/internal/store"
)

// The cards are an ask of any kind (UserAsks, Bead), a bead parked in a
// manual stage of the person's (Waiting, BeadMoves), and an app preview
// waiting for the operator (Previews). They are a translation over the
// store's own reads and writes and nothing more: each card is built from
// those reads, its actions are what those writes would take from the caller
// (store.May, and the door's own rule, Source.Allow), and ActCard makes the
// one write the action stands for, guarded by what the card was read at.
// The labels and summaries are the client's words, how-and-what that stays
// out of the store and the rpc transport (docs/contracts/core.md).

// Card kinds: what a card is, so a client picks its drawing by the word.
const (
	cardAsk       = "ask"        // a plain question, with options or wanting words
	cardStageAsk  = "stage_ask"  // the card the yard put for a manual stage
	cardRun       = "run"        // a command of the operator's to approve
	cardSetup     = "setup"      // a pack's sources set up as one decision
	cardSecret    = "secret"     // a value to give where no agent sees it
	cardDepotPush = "depot_push" // a depot's push to its origin turned on or off
	cardIdentity  = "identity"   // who an unmapped sender is
	cardPairing   = "pairing"    // the digits that confirm another yard's pairing
	cardMove      = "move"       // a bead parked in a manual stage, to move
	cardPreview   = "preview"    // an app preview waiting for approval
)

// Writes is the call each card action stands for: the write ActCard makes,
// and the call whose rule (Source.Allow) it is held to.
var Writes = map[string]string{
	"pick":            "AnswerAskExpected",
	"words":           "AnswerAskExpected",
	"defer":           "DeferAskExpected",
	"decline":         "DeclineAskExpected",
	"take_back":       "TakeBackAsk",
	"approve":         "ApproveAsk",
	"approve_setup":   "ApproveSetup",
	"give_secret":     "GiveSecret",
	"move":            "MoveBead",
	"approve_preview": "ApprovePreview",
	"refuse_preview":  "RefusePreview",
}

// Card is one decision as a client draws it. The typed blocks are those of
// BeadAsk, WaitingBead and Preview, each absent on a card of another kind.
type Card struct {
	// ID names the card: ask:<bead>:<seq>, move:<bead> or preview:<app>.
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
	// Turn is an ask's turn, Held a mapping card's held count, Revision a
	// parked bead's revision or a preview's proposal: what ActCard names.
	Turn     int    `json:"turn"`
	Held     *int   `json:"held,omitempty"`
	Revision string `json:"revision,omitempty"`

	Bead      string    `json:"bead,omitempty"`
	BeadTitle string    `json:"bead_title,omitempty"`
	Topic     string    `json:"topic,omitempty"`
	Stage     string    `json:"stage,omitempty"`
	Ask       uint64    `json:"ask,omitempty"`
	To        string    `json:"to,omitempty"`
	Asker     string    `json:"asker,omitempty"`
	Since     time.Time `json:"since"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary,omitempty"`
	Context   []string  `json:"context,omitempty"`
	// Body is the bead's body, on a card GetCard read.
	Body string `json:"body,omitempty"`

	Weight  []store.AskWeight `json:"weight,omitempty"`
	Weighty bool              `json:"weighty,omitempty"`
	Strong  bool              `json:"strong,omitempty"`
	Fields  []CardField       `json:"fields,omitempty"`

	Options   []store.AskOption     `json:"options,omitempty"`
	Recommend int                   `json:"recommend,omitempty"`
	Why       string                `json:"why,omitempty"`
	About     []store.AboutBead     `json:"about,omitempty"`
	Secret    *store.SecretAsked    `json:"secret,omitempty"`
	Concealed *bool                 `json:"concealed,omitempty"`
	Run       *store.RunAsked       `json:"run,omitempty"`
	Ran       *store.AskRan         `json:"ran,omitempty"`
	Setup     *store.SetupAsked     `json:"setup,omitempty"`
	DepotPush *store.DepotPushAsked `json:"depot_push,omitempty"`
	Identity  *store.IdentityAsked  `json:"identity,omitempty"`
	Decision  *CardDecision         `json:"decision,omitempty"`

	Moves         []store.Move   `json:"moves,omitempty"`
	Group         string         `json:"group,omitempty"`
	Depot         string         `json:"depot,omitempty"`
	FlowError     string         `json:"flow_error,omitempty"`
	TemplateError string         `json:"template_error,omitempty"`
	App           *store.Preview `json:"app,omitempty"`

	Actions []CardActionSpec `json:"actions"`
}

// CardField is one input a card's approval takes.
type CardField struct {
	Name      string `json:"name"`
	Concealed bool   `json:"concealed,omitempty"`
	Optional  bool   `json:"optional,omitempty"`
}

// CardOption is one option of a pick, numbered as the write names it.
type CardOption struct {
	Number      int    `json:"number"`
	Label       string `json:"label"`
	Consequence string `json:"consequence"`
	Recommended bool   `json:"recommended,omitempty"`
}

// CardActionSpec is one thing the caller may do with a card.
type CardActionSpec struct {
	Action          string       `json:"action"`
	Label           string       `json:"label"`
	RequiresWeighed bool         `json:"requires_weighed,omitempty"`
	RequiresWords   bool         `json:"requires_words,omitempty"`
	OperatorOnly    bool         `json:"operator_only,omitempty"`
	Fields          []CardField  `json:"fields,omitempty"`
	Options         []CardOption `json:"options,omitempty"`
	Moves           []store.Move `json:"moves,omitempty"`
}

// CardDecision is what was done with an ask that is not open.
type CardDecision struct {
	Option      int        `json:"option,omitempty"`
	OptionLabel string     `json:"option_label,omitempty"`
	Words       string     `json:"words,omitempty"`
	By          string     `json:"by,omitempty"`
	ReturnAt    *time.Time `json:"return_at,omitempty"`
	PicksBefore int        `json:"picks_before,omitempty"`
	Given       []string   `json:"given,omitempty"`
	Delivered   []uint64   `json:"delivered,omitempty"`
}

// CardAction is one write on a card, ActCard's req. Turn (an ask's), Held (a
// mapping card's) and Revision (a move's or a preview's) are what the card
// was read at; a retry of a write that was made is refused by them, as a
// stale read is.
type CardAction struct {
	ID       string            `json:"id"`
	Action   string            `json:"action"`
	Turn     *int              `json:"turn,omitempty"`
	Held     *int              `json:"held,omitempty"`
	Revision string            `json:"revision,omitempty"`
	Option   int               `json:"option,omitempty"`
	Words    string            `json:"words,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
	Account  string            `json:"account,omitempty"`
	Host     string            `json:"host,omitempty"`
	Site     string            `json:"site,omitempty"`
	Outcome  string            `json:"outcome,omitempty"`
	To       string            `json:"to,omitempty"`
	Note     string            `json:"note,omitempty"`
	Weighed  bool              `json:"weighed,omitempty"`

	given []string // the fields the request named, zero values too
}

// takes is what each action takes beside id and action: its guard, then
// what its write takes. A field of another action's is refused by ActCard,
// a zero one too, so no field is sent that the write would silently drop.
var takes = map[string][]string{
	"pick":            {"turn", "held", "option", "weighed"},
	"words":           {"turn", "words", "weighed"},
	"defer":           {"turn"},
	"decline":         {"turn", "held", "words"},
	"take_back":       {"turn", "words"},
	"approve":         {"turn", "values", "weighed"},
	"approve_setup":   {"turn", "option", "values", "account", "host", "site", "weighed"},
	"give_secret":     {"turn", "values", "weighed"},
	"move":            {"revision", "outcome", "to", "note"},
	"approve_preview": {"revision"},
	"refuse_preview":  {"revision"},
}

// actionFields are the fields of a card action, as a request names them.
var actionFields = []string{"id", "action", "turn", "held", "revision", "option", "words", "values", "account", "host", "site", "outcome", "to", "note", "weighed"}

// UnmarshalJSON refuses a field a card action has not, without naming it: a
// misspelt option or turn is otherwise a write that silently means another,
// and the name may be a secret a client put in the wrong place. A field is
// named as it is spelt here, so the fields named are the ones given.
func (a *CardAction) UnmarshalJSON(b []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return fmt.Errorf("req: %w", err)
	}
	var given []string
	for k := range keys {
		if !slices.Contains(actionFields, k) {
			return fmt.Errorf("req: a field a card action has not (it takes %s)", strings.Join(actionFields, ", "))
		}
		given = append(given, k)
	}
	type plain CardAction
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return fmt.Errorf("req: %w", err)
	}
	*a = CardAction(p)
	slices.Sort(given)
	a.given = given
	return nil
}

// CardActionResult is what ActCard did: the card's state and turn read
// after the write, and the write's own answer where it has one.
type CardActionResult struct {
	ID           string                  `json:"id"`
	Action       string                  `json:"action"`
	State        string                  `json:"state"`
	Turn         int                     `json:"turn"`
	CarryPending bool                    `json:"carry_pending,omitempty"`
	Approved     *store.AskApproved      `json:"approved,omitempty"`
	Setup        *store.AskSetupApproved `json:"setup,omitempty"`
	Keyed        *store.SourceKeyed      `json:"keyed,omitempty"`
	Moved        *store.MovedBead        `json:"moved,omitempty"`
	Preview      *store.Preview          `json:"preview,omitempty"`
}

// acting makes ActCard's read of a card and its write one step.
var acting sync.Mutex

// userAsks is the queue Cards reads its asks from; a test decides an ask
// between it and the ask's own read through it.
var userAsks = (*store.Store).UserAsks

// Source is where the cards are read and written, and the door's rule.
type Source struct {
	Store *store.Store
	// Allow refuses a call the socket's caller of ctx may not make (its
	// class, rpc.Access).
	Allow func(ctx context.Context, st *store.Store, method string) error
	// Device reports whether ctx is a call of a device over the network,
	// which is served Calls alone: an approval and a preview's decision are
	// made by their own calls there, and the cards are read by an
	// operator's device alone, whose reads the listener shapes for no one.
	Device func(ctx context.Context) bool
	Calls  map[string][]string
}

// Methods are the three calls by name, as the socket and the listener
// serve them.
func (s Source) Methods() map[string]any {
	return map[string]any{"Cards": s.Cards, "GetCard": s.GetCard, "ActCard": s.ActCard}
}

// reader builds the cards of one call for actor, each bead read once.
type reader struct {
	Source
	ctx           context.Context
	actor, viewer string
	operator      bool
	device        bool
	views         map[string]*store.BeadView
	stored        map[string]map[uint64]store.Ask
	allows        map[string]error
}

func (s Source) reader(ctx context.Context, actor, viewer string) (*reader, error) {
	r := &reader{Source: s, ctx: ctx, actor: actor, viewer: viewer, device: s.Device != nil && s.Device(ctx),
		views: map[string]*store.BeadView{}, stored: map[string]map[uint64]store.Ask{}, allows: map[string]error{}}
	if u, err := s.Store.GetUser(ctx, actor); err == nil {
		r.operator = u.IsOperator()
	}
	if r.device && !r.operator {
		return nil, errors.New("over the network the cards are an operator's device's: read UserAsks, Waiting and Bead")
	}
	return r, nil
}

// allow refuses the call method where the caller may not make it here: on
// the socket by its class, over the network where it is no call of Calls,
// which a device makes by its own name.
func (r *reader) allow(method string) error {
	if err, ok := r.allows[method]; ok {
		return err
	}
	var err error
	if !r.device {
		err = r.Allow(r.ctx, r.Store, method)
	} else if _, ok := r.Calls[method]; !ok {
		err = fmt.Errorf("%s is not made through ActCard over the network: make it by its own call", method)
	}
	r.allows[method] = err
	return err
}

// offer appends a to out where the caller may make the write it stands for.
func (r *reader) offer(out []CardActionSpec, a CardActionSpec) []CardActionSpec {
	if r.allow(Writes[a.Action]) != nil {
		return out
	}
	return append(out, a)
}

// view is the bead as Bead reads it for the viewer, nil for one they may
// not see or that is gone.
func (r *reader) view(bead string) (*store.BeadView, error) {
	if v, ok := r.views[bead]; ok {
		return v, nil
	}
	v, err := r.Store.Bead(r.ctx, bead, r.viewer)
	if errors.Is(err, store.ErrNotFound) {
		v, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.views[bead] = v
	return v, nil
}

// storedAsk is the ask seq of a bead of this yard as its note holds it, for
// the two marks Bead does not carry (a stage card's, a pairing card's).
func (r *reader) storedAsk(bead string, seq uint64) store.Ask {
	if strings.Contains(bead, "@") {
		return store.Ask{}
	}
	asks, ok := r.stored[bead]
	if !ok {
		asks = map[uint64]store.Ask{}
		notes, _ := r.Store.Notes(r.ctx, bead)
		for _, n := range notes {
			if n.Kind == store.NoteAsk {
				if a, err := store.ParseAsk(n); err == nil {
					asks[n.Seq] = a
				}
			}
		}
		r.stored[bead] = asks
	}
	return asks[seq]
}

// Cards reads user's cards: open (the default), decided or all; kinds keeps
// the families named (ask, move, preview; none keeps all); limit cuts the
// list, 0 for none. Open cards come first, the asks in UserAsks' order, then
// the parked beads in Waiting's, then the previews oldest first; the decided
// follow, the asks newest first, then the previews. The gate is UserAsks'
// and Waiting's: only the user reads their queue, an operator any user's.
// Previews are an operator's decisions, and stand in an operator's list.
func (s Source) Cards(ctx context.Context, user, state string, kinds []string, limit int, actor, viewer string) ([]Card, error) {
	if actor == "" {
		actor = user
	}
	open, decided := state == "" || state == "open" || state == "all", state == "decided" || state == "all"
	if !open && !decided {
		return nil, errors.New("state: not open, decided or all")
	}
	fam := map[string]bool{cardAsk: len(kinds) == 0, cardMove: len(kinds) == 0, cardPreview: len(kinds) == 0}
	for i, k := range kinds {
		if _, ok := fam[k]; !ok {
			return nil, fmt.Errorf("kinds[%d]: not ask, move or preview", i)
		}
		fam[k] = true
	}
	if limit < 0 {
		return nil, errors.New("limit: a count of cards, 0 for no limit")
	}
	r, err := s.reader(ctx, actor, viewer)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	q := &store.AskQueue{}
	if fam[cardAsk] || !fam[cardMove] {
		// The queue's gate, read for the previews alone too.
		if q, err = userAsks(s.Store, ctx, user, actor, viewer); err != nil {
			return nil, err
		}
		if !fam[cardAsk] {
			q = &store.AskQueue{}
		}
	}
	var previews []store.Preview
	if u, err := s.Store.GetUser(ctx, user); fam[cardPreview] && err == nil && u.IsOperator() && r.allow("Previews") == nil {
		all, err := s.Store.Previews(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			if p.Kind != store.PreviewKindWatch {
				previews = append(previews, p)
			}
		}
		slices.SortStableFunc(previews, func(a, b store.Preview) int { return a.ProposedAt.Compare(b.ProposedAt) })
	}
	// An ask whose state left the list asked for between the queue's read
	// and its own is left out, as the next read of the queue leaves it.
	ask := func(bead string, seq uint64, open bool) error {
		c, err := r.askCard(bead, seq)
		if c != nil && (c.State == store.AskOpen.String()) == open {
			out = append(out, *c)
		}
		return err
	}
	if open {
		for _, a := range q.Open {
			if err := ask(a.Bead, a.Ask, true); err != nil {
				return nil, err
			}
		}
		if fam[cardMove] {
			rows, err := s.Store.Waiting(ctx, user, actor, viewer)
			if err != nil {
				return nil, err
			}
			for _, w := range rows {
				if actor == user {
					out = append(out, r.moveCard(w))
					continue
				}
				// In another's queue a parked bead stands as the caller's own
				// card on it, the one GetCard and ActCard read by its ID, and
				// not where the caller has none.
				c, err := r.moveOf(w.Bead)
				if err != nil {
					return nil, err
				}
				if c != nil {
					out = append(out, *c)
				}
			}
		}
		for _, p := range previews {
			if p.State == store.PreviewPending {
				out = append(out, r.previewCard(p))
			}
		}
	}
	if decided {
		for _, a := range q.Decided {
			if err := ask(a.Bead, a.Ask, false); err != nil {
				return nil, err
			}
		}
		for _, p := range slices.Backward(previews) {
			if p.State != store.PreviewPending {
				out = append(out, r.previewCard(p))
			}
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// GetCard reads one card by its ID, with its bead's body. A move card is the
// bead's moves for the caller (BeadMoves).
func (s Source) GetCard(ctx context.Context, id, actor, viewer string) (*Card, error) {
	r, err := s.reader(ctx, actor, viewer)
	if err != nil {
		return nil, err
	}
	c, err := r.card(id)
	if err != nil {
		return nil, err
	}
	if c.Bead != "" {
		if v, err := r.view(c.Bead); err == nil && v != nil {
			c.Body = v.Body
		}
	}
	return c, nil
}

// errCardID is the refusal of an ID that names no card, which says the
// shapes and not what was sent.
var errCardID = errors.New("card id: not ask:<bead>:<seq>, move:<bead> or preview:<app>")

// card reads the card id for the caller, not found where it stands no more.
func (r *reader) card(id string) (*Card, error) {
	kind, rest, _ := strings.Cut(id, ":")
	var c *Card
	switch kind {
	case "ask":
		i := strings.LastIndex(rest, ":")
		seq, err := strconv.ParseUint(rest[i+1:], 10, 64)
		if i <= 0 || err != nil {
			return nil, errCardID
		}
		if c, err = r.askCard(rest[:i], seq); err != nil {
			return nil, err
		}
	case "move":
		if rest == "" {
			return nil, errCardID
		}
		var err error
		if c, err = r.moveOf(rest); err != nil {
			return nil, err
		}
	case "preview":
		if rest == "" {
			return nil, errCardID
		}
		if r.allow("Previews") == nil {
			p, err := r.Store.GetPreview(r.ctx, rest)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			if err == nil && p.Kind != store.PreviewKindWatch {
				pc := r.previewCard(*p)
				c = &pc
			}
		}
	default:
		return nil, errCardID
	}
	if c == nil {
		return nil, fmt.Errorf("card %s: %w", id, store.ErrNotFound)
	}
	return c, nil
}

// askCard is the card of the ask seq on bead, nil where the viewer may not
// see the bead or the ask is gone.
func (r *reader) askCard(bead string, seq uint64) (*Card, error) {
	v, err := r.view(bead)
	if err != nil || v == nil {
		return nil, err
	}
	i := slices.IndexFunc(v.Asks, func(a store.BeadAsk) bool { return a.Ask == seq })
	if i < 0 {
		return nil, nil
	}
	a := v.Asks[i]
	c := &Card{
		ID: "ask:" + v.ID + ":" + strconv.FormatUint(seq, 10), Kind: askKind(a, r.storedAsk(v.ID, seq)), State: a.State, Turn: a.Turn,
		Bead: v.ID, BeadTitle: v.Title, Topic: v.Topic, Stage: v.Stage,
		Ask: seq, To: a.To, Asker: a.Asker, Since: a.Since, Title: a.Question, Context: a.Context,
		Weight: a.Weight, Options: a.Options, Recommend: a.Recommend, Why: a.Why, About: a.About,
		Secret: a.Secret, Concealed: a.Concealed, Run: a.Run, Ran: a.Ran, Setup: a.Setup,
		DepotPush: a.DepotPush, Identity: a.Identity,
	}
	if len(c.Options) == 0 {
		c.Options = nil
	}
	if a.Identity != nil {
		held := a.Identity.Held
		c.Held = &held
	}
	if c.Ran != nil && c.Ran.Failed {
		c.State = "failed"
	} else if c.Ran != nil && c.Ran.Result == store.CarryPending {
		c.State = "carrying"
	}
	if a.State != store.AskOpen.String() {
		c.Decision = &CardDecision{Option: a.Option, Words: a.Words, By: a.By, ReturnAt: a.ReturnAt,
			PicksBefore: a.PicksBefore, Given: a.Given, Delivered: a.Delivered}
		if a.Option >= 1 && a.Option <= len(a.Options) {
			c.Decision.OptionLabel = a.Options[a.Option-1].Label
		}
	}
	c.Actions = r.askActions(c)
	deriveCard(c)
	return c, nil
}

// askKind is the kind of an ask as Bead tells it, with its stored note for
// the two marks Bead does not carry.
func askKind(a store.BeadAsk, stored store.Ask) string {
	switch {
	case a.Identity != nil:
		return cardIdentity
	case a.DepotPush != nil:
		return cardDepotPush
	case a.Setup != nil:
		return cardSetup
	case a.Run != nil:
		return cardRun
	case a.Secret != nil:
		return cardSecret
	case stored.Pair != "":
		return cardPairing
	case stored.Stage != "":
		return cardStageAsk
	}
	return cardAsk
}

// askActions is what the caller may do with the ask card c: on an open card
// its answers, on a put-aside one the same less putting it aside again, on an
// answered plain ask with options a newer pick, and taking it back for whom
// the store lets while it stands. A question another yard asked is read
// here and answered by its own calls: it offers nothing.
func (r *reader) askActions(c *Card) []CardActionSpec {
	out := []CardActionSpec{}
	open, aside := c.State == store.AskOpen.String(), c.State == store.AskAside.String()
	answered := c.State == store.AskAnswered.String() && c.Kind == cardAsk && len(c.Options) > 0
	if !open && !aside && !answered || strings.Contains(c.Bead, "@") {
		return out
	}
	obj := store.Object{Kind: store.KindAsk, Name: c.Bead, Seq: c.Ask, To: c.To}
	act, identity := store.ActAnswerAsk, c.Kind == cardIdentity
	if identity {
		act, obj.Does = store.ActAnswerIdentityAsk, "maps a sender"
	}
	weighed := store.Weighty(c.Weight)
	may := r.Store.May(r.ctx, r.actor, act, obj) == nil
	if c.Kind == cardStageAsk {
		may = r.mayAnswerStage(c)
	}
	if may {
		var approve *CardActionSpec
		switch c.Kind {
		case cardRun:
			// Whoever else may approve is the command's row's to say, which
			// a card cannot read: the one asked may, whatever the row
			// (ApproveAsk's ActApproveRun, ActApproveOwn, ActApproveSole).
			if r.Store.May(r.ctx, r.actor, store.ActApproveSole, store.Object{Kind: store.KindAsk, Name: c.Bead, Seq: c.Ask, To: c.To, Whose: c.To}) == nil {
				approve = &CardActionSpec{Action: "approve", Label: "Approve", RequiresWeighed: weighed}
			}
		case cardDepotPush:
			approve = &CardActionSpec{Action: "approve", Label: "Approve", RequiresWeighed: weighed, OperatorOnly: true}
		case cardSetup:
			approve = &CardActionSpec{Action: "approve_setup", Label: "Approve setup", RequiresWeighed: weighed, OperatorOnly: true, Options: cardOptions(c)}
		case cardSecret:
			own := c.Secret != nil && (c.Secret.User != "" && c.Secret.User == c.To || c.Secret.As != "" && c.Secret.As == c.To)
			approve = &CardActionSpec{Action: "give_secret", Label: "Give", RequiresWeighed: weighed, OperatorOnly: !own}
		}
		switch {
		case approve != nil || c.Kind == cardRun:
			if approve != nil && (!approve.OperatorOnly || r.operator) {
				out = r.offer(out, *approve)
			}
		case len(c.Options) > 0:
			out = r.offer(out, CardActionSpec{Action: "pick", Label: "Pick", Options: cardOptions(c),
				RequiresWeighed: identity && weighed, OperatorOnly: identity})
		case !answered:
			out = r.offer(out, CardActionSpec{Action: "words", Label: "Answer", RequiresWords: true})
		}
		if open {
			out = r.offer(out, CardActionSpec{Action: "defer", Label: "Put aside", OperatorOnly: identity})
		}
		if open || aside {
			out = r.offer(out, CardActionSpec{Action: "decline", Label: "Decline", RequiresWords: c.Kind != cardSecret, OperatorOnly: identity})
		}
	}
	if (open || aside) && r.Store.May(r.ctx, r.actor, store.ActTakeBackAsk, store.Object{Kind: store.KindAsk, Name: c.Bead, Seq: c.Ask, Whose: c.Asker}) == nil {
		out = r.offer(out, CardActionSpec{Action: "take_back", Label: "Take back", RequiresWords: true})
	}
	return out
}

// mayAnswerStage is the stage write's rule (store.ActAnswerStageAsk) as a
// card reads it: anyone where the stage's group has no members, a member,
// a name the links trust as one, and the addressee of a card the yard put
// to the operator as fallback. A bead's agent is held off by the door.
func (r *reader) mayAnswerStage(c *Card) bool {
	b, err := r.Store.GetBead(r.ctx, c.Bead)
	if err != nil {
		return false
	}
	name := ""
	if b.Group != nil {
		name = *b.Group
	} else {
		routes, err := r.Store.Routes(r.ctx)
		groups, gerr := r.Store.Groups(r.ctx)
		settings, serr := r.Store.Settings(r.ctx)
		if err != nil || gerr != nil || serr != nil {
			return false
		}
		byName := map[string]store.Group{}
		for _, g := range groups {
			byName[g.Name] = g
		}
		if rt := store.MatchRoute(routes, *b, settings[store.OperatorSetting], byName); rt != nil {
			name = rt.Worker()
		}
	}
	var g *store.Group
	if name != "" {
		if g, err = r.Store.GetGroup(r.ctx, name); err != nil && !errors.Is(err, store.ErrNotFound) {
			return false
		}
	}
	fallback := r.storedAsk(c.Bead, c.Ask).Fallback
	if g == nil || len(g.Members) == 0 || slices.Contains(g.Members, r.actor) || fallback && r.actor == c.To {
		return true
	}
	peers, err := r.Store.Peers(r.ctx)
	as, ok := store.TrustedAs(peers)[r.actor]
	return err == nil && ok && (slices.Contains(g.Members, as) || fallback && as == c.To)
}

// fresh is r with nothing read yet, for a read after a write.
func (r *reader) fresh() *reader {
	n := *r
	n.views, n.stored = map[string]*store.BeadView{}, map[string]map[uint64]store.Ask{}
	return &n
}

// cardOptions are the card's options, numbered as a pick names them.
func cardOptions(c *Card) []CardOption {
	out := make([]CardOption, 0, len(c.Options))
	for i, o := range c.Options {
		out = append(out, CardOption{Number: i + 1, Label: o.Label, Consequence: o.Consequence, Recommended: c.Recommend == i+1})
	}
	return out
}

// moveOf is the caller's card of the bead parked for them, as BeadMoves
// reads it, nil where it is not.
func (r *reader) moveOf(bead string) (*Card, error) {
	w, err := r.Store.BeadMoves(r.ctx, bead, r.actor, r.actor, r.viewer)
	if err != nil || w == nil {
		return nil, err
	}
	c := r.moveCard(*w)
	return &c, nil
}

// moveCard is the card of a parked bead's row in the caller's queue, with
// the moves they make of it.
func (r *reader) moveCard(w store.WaitingBead) Card {
	c := Card{
		ID: "move:" + w.Bead, Kind: cardMove, State: store.AskOpen.String(), Revision: w.Revision,
		Bead: w.Bead, BeadTitle: w.Title, Stage: w.Stage, To: r.actor, Since: w.Since, Title: w.Title,
		Moves: w.Actions, Group: w.Group, Depot: w.Depot, FlowError: w.FlowError, TemplateError: w.TemplateError,
		Actions: []CardActionSpec{},
	}
	if len(c.Moves) == 0 {
		c.Moves = nil
	}
	if len(w.Actions) > 0 {
		c.Actions = r.offer(c.Actions, CardActionSpec{Action: "move", Label: "Move", Moves: w.Actions})
	}
	deriveCard(&c)
	return c
}

// previewCard is the card of an app's preview: open while it waits for
// approval, declined once refused, answered once approved.
func (r *reader) previewCard(p store.Preview) Card {
	state := store.AskAnswered.String()
	switch p.State {
	case store.PreviewPending:
		state = store.AskOpen.String()
	case store.PreviewRefused:
		state = store.AskDeclined.String()
	}
	row := p
	c := Card{
		ID: "preview:" + p.App, Kind: cardPreview, State: state, Revision: store.PreviewRevision(p), Bead: p.Bead, Stage: p.Stage,
		Asker: p.Proposer, Since: p.ProposedAt, Title: p.App, Depot: p.Depot, App: &row, Actions: []CardActionSpec{},
	}
	if state == store.AskOpen.String() && r.Store.May(r.ctx, r.actor, store.ActApprovePreview, store.Object{Kind: store.KindPreview, Name: p.App}) == nil {
		c.Actions = r.offer(c.Actions, CardActionSpec{Action: "approve_preview", Label: "Approve preview", OperatorOnly: true})
		c.Actions = r.offer(c.Actions, CardActionSpec{Action: "refuse_preview", Label: "Refuse preview", OperatorOnly: true})
	}
	deriveCard(&c)
	return c
}

// deriveCard sets what a card says from its blocks: the weight marks, the
// summary line and the inputs, on the card and on the approvals that take
// them.
func deriveCard(c *Card) {
	c.Weighty, c.Strong = store.Weighty(c.Weight), store.StrongWeight(c.Weight)
	switch {
	case c.Run != nil && c.Run.Command != "":
		c.Summary = c.Run.Command
	case c.Run != nil:
		c.Summary = c.Run.Description
	case c.Secret != nil:
		c.Summary = c.Secret.Line
	case c.Setup != nil:
		c.Summary = "set up the pack " + c.Setup.Pack
	case c.DepotPush != nil && c.DepotPush.Off:
		c.Summary = "turn push off for the depot " + c.DepotPush.Depot
	case c.DepotPush != nil:
		c.Summary = "turn push on for the depot " + c.DepotPush.Depot
	case c.Identity != nil:
		c.Summary = "who is " + c.Identity.Sender + " in " + c.Identity.Source
	case c.Kind == cardMove:
		c.Summary = "waits in " + c.Stage + " for " + c.Group
	case c.App != nil:
		c.Summary = c.App.Command
	case len(c.Context) > 0:
		c.Summary = c.Context[0]
	}
	c.Fields = nil
	switch {
	case c.Run != nil:
		for _, n := range c.Run.Ask {
			c.Fields = append(c.Fields, CardField{Name: n})
		}
	case c.Secret != nil:
		hidden := c.Concealed == nil || *c.Concealed
		for _, n := range c.Secret.Env {
			c.Fields = append(c.Fields, CardField{Name: n, Concealed: hidden})
		}
	case c.Setup != nil:
		if c.Setup.HostTemplate != "" {
			c.Fields = append(c.Fields, CardField{Name: "host"})
		}
		if c.Setup.SiteTemplate != "" {
			c.Fields = append(c.Fields, CardField{Name: "site"})
		}
		names, optional := c.Setup.Account, len(c.Setup.Candidates) > 0
		if c.Setup.Given {
			names, optional = c.Setup.Missing, true
		}
		for _, n := range names {
			c.Fields = append(c.Fields, CardField{Name: n, Concealed: true, Optional: optional})
		}
	}
	for i := range c.Actions {
		switch c.Actions[i].Action {
		case "approve", "approve_setup", "give_secret":
			c.Actions[i].Fields = c.Fields
		}
	}
}

// ActCard makes the write req.Action stands for on the card req.ID, as
// actor. The card is read again first: a turn, held count or revision that
// is not the card's now is refused as stale (store.ErrConflict, `conflict`),
// and an action the card does not offer the caller is refused, so nothing
// is made that Cards would not have offered. The guarded answers, put-aside
// and decline are guarded again in their own write (the turn and held
// count), and a move and a preview's decision by their revision; an
// approval, a giving and a take-back are guarded by this read, and their
// write refuses what is no longer open. A field the action does not take is
// refused, so a retry is the request it was, refused by its guard once made. ActCard's read and write are made one at a time
// (acting), so two cards' actions never act from one read; a write by
// another call in between is not held off.
func (s Source) ActCard(ctx context.Context, req CardAction, actor string) (*CardActionResult, error) {
	if actor == "" {
		return nil, errors.New("actor: who acts is required")
	}
	method, ok := Writes[req.Action]
	if !ok {
		return nil, errors.New("action: not one of pick, words, defer, decline, take_back, approve, approve_setup, give_secret, move, approve_preview, refuse_preview")
	}
	for _, f := range req.given {
		if f != "id" && f != "action" && !slices.Contains(takes[req.Action], f) {
			return nil, fmt.Errorf("req: %s takes no %s (it takes id, action, %s)", req.Action, f, strings.Join(takes[req.Action], ", "))
		}
	}
	r, err := s.reader(ctx, actor, actor)
	if err != nil {
		return nil, err
	}
	if err := r.allow(method); err != nil {
		return nil, err
	}
	acting.Lock()
	defer acting.Unlock()
	c, err := r.card(req.ID)
	if errors.Is(err, store.ErrNotFound) && req.Action == "move" && req.Revision != "" {
		// A move takes its card away: a retry of it is refused as stale,
		// as every other write's retry is, where the caller sees the bead.
		if v, verr := r.view(strings.TrimPrefix(req.ID, "move:")); verr == nil && v != nil {
			return nil, fmt.Errorf("card %s stands no more: read it again: %w", req.ID, store.ErrConflict)
		}
	}
	if err != nil {
		return nil, err
	}
	stale := func(what, read, now string) error {
		return fmt.Errorf("card %s: read at %s %s, now at %s: read it again: %w", c.ID, what, read, now, store.ErrConflict)
	}
	turn, held := 0, 0
	switch c.Kind {
	case cardMove, cardPreview:
		if req.Revision == "" {
			return nil, errors.New("revision: the card's revision is required")
		}
		if req.Revision != c.Revision {
			return nil, stale("revision", req.Revision, c.Revision)
		}
	default:
		if req.Turn == nil {
			return nil, errors.New("turn: the card's turn is required")
		}
		if turn = *req.Turn; turn != c.Turn {
			return nil, stale("turn", strconv.Itoa(turn), strconv.Itoa(c.Turn))
		}
		// The held count guards what a mapping card's pick delivers and
		// its decline drops, as their writes do (DeclineAskExpected).
		if c.Held != nil && (req.Action == "pick" || req.Action == "decline") {
			if req.Held == nil {
				return nil, errors.New("held: the card's held count is required")
			}
			if held = *req.Held; held != *c.Held {
				return nil, stale("held", strconv.Itoa(held), strconv.Itoa(*c.Held))
			}
		}
	}
	if c.State != store.AskOpen.String() && !slices.ContainsFunc(c.Actions, func(a CardActionSpec) bool { return a.Action == req.Action }) {
		return nil, fmt.Errorf("card %s is %s now: read it again: %w", c.ID, c.State, store.ErrConflict)
	}
	if !slices.ContainsFunc(c.Actions, func(a CardActionSpec) bool { return a.Action == req.Action }) {
		return nil, fmt.Errorf("card %s does not offer %s to %s", c.ID, req.Action, actor)
	}
	res := &CardActionResult{ID: c.ID, Action: req.Action}
	switch req.Action {
	case "pick", "words":
		err = s.Store.AnswerAskExpected(ctx, c.Bead, c.Ask, turn, req.Option, req.Words, actor, req.Weighed, held)
	case "defer":
		err = s.Store.DeferAskExpected(ctx, c.Bead, c.Ask, turn, actor)
	case "decline":
		err = s.Store.DeclineAskExpected(ctx, c.Bead, c.Ask, turn, req.Words, actor, held)
	case "take_back":
		err = s.Store.TakeBackAsk(ctx, c.Bead, c.Ask, req.Words, actor)
	case "approve":
		res.Approved, err = s.Store.ApproveAsk(ctx, c.Bead, c.Ask, actor, req.Weighed, req.Values)
		res.CarryPending = err == nil && res.Approved.Result == store.CarryPending
	case "approve_setup":
		res.Setup, err = s.Store.ApproveSetup(ctx, c.Bead, c.Ask, req.Option, req.Values, req.Account, actor, req.Weighed, req.Host, req.Site, "")
	case "give_secret":
		res.Keyed, err = s.Store.GiveSecret(ctx, c.Bead, c.Ask, req.Values, actor, req.Weighed)
	case "move":
		res.Moved, err = s.Store.MoveBead(ctx, c.Bead, req.Outcome, req.To, req.Note, req.Revision, actor)
	case "approve_preview":
		res.Preview, err = s.Store.ApprovePreview(store.ExpectPreview(ctx, req.Revision), c.Title, actor)
	case "refuse_preview":
		res.Preview, err = s.Store.RefusePreview(store.ExpectPreview(ctx, req.Revision), c.Title, actor)
	}
	if err != nil {
		return nil, err
	}
	// A card that stands no more after its write (a moved bead) was
	// answered by it.
	res.State = store.AskAnswered.String()
	if after, err := r.fresh().card(c.ID); err == nil {
		res.State, res.Turn = after.State, after.Turn
	}
	return res, nil
}
