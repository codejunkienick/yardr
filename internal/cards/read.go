package cards

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// userAsks is the queue Cards reads its asks from; a test decides an ask
// between it and the ask's own read through it.
var userAsks = (*store.Store).UserAsks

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
	author, err := s.Store.PaneAuthor(ctx, actor)
	if err != nil {
		return nil, err
	}
	if u, err := s.Store.GetUser(ctx, author); err == nil {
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
		Weight: a.Weight, Options: a.Options, Files: a.Files, Recommend: a.Recommend, Why: a.Why, Several: a.Several, Recommended: a.Recommended, DefaultAsked: a.DefaultAsked, About: a.About,
		Secret: a.Secret, Concealed: a.Concealed, Run: a.Run, Ran: a.Ran, Follows: cardRuns(a.Follows),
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
		c.Decision = &CardDecision{Option: a.Option, Picks: a.Picks, Words: a.Words, By: a.By, ReturnAt: a.ReturnAt,
			PicksBefore: a.PicksBefore, Given: a.Given, Delivered: a.Delivered, ByDefault: a.ByDefault, AnsweredAt: a.AnsweredAt}
		if a.Option >= 1 && a.Option <= len(a.Options) {
			c.Decision.OptionLabel = a.Options[a.Option-1].Label
		}
		for _, n := range a.Picks {
			if n >= 1 && n <= len(a.Options) {
				c.Decision.PickLabels = append(c.Decision.PickLabels, a.Options[n-1].Label)
			}
		}
	}
	c.Actions = r.askActions(c)
	deriveCard(c)
	return c, nil
}

// cardRuns are the follow-ons of a card as the card names them.
func cardRuns(follows []store.FollowAsked) []CardRun {
	var out []CardRun
	for _, f := range follows {
		out = append(out, CardRun{Ask: f.Ask, Option: f.Option, Command: f.Command, Does: f.Does, Weight: f.Weight})
	}
	return out
}

// askKind is the kind of an ask as Bead tells it, with its stored note for
// the two marks Bead does not carry.
func askKind(a store.BeadAsk, stored store.Ask) string {
	switch {
	case a.Identity != nil:
		return cardIdentity
	case a.DepotPush != nil:
		return cardDepotPush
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
			pick := CardActionSpec{Action: "pick", Label: "Pick", Options: cardOptions(c),
				RequiresWeighed: (identity || len(c.Follows) > 0) && weighed, OperatorOnly: identity}
			// A pick on an ask the yard took by default changes it, while the bead is
			// open; once it is closed the default stands, as the store refuses a pick
			// there, so the card offers none.
			taken := c.Decision != nil && c.Decision.ByDefault
			if taken {
				pick.Label = "Change"
			}
			if !taken || !r.closed(c.Bead) {
				out = r.offer(out, pick)
			}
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

// closed reports whether the bead is closed: a bead that cannot be read is not
// said to be, and its card offers what the store then refuses in its own words.
func (r *reader) closed(bead string) bool {
	b, err := r.Store.GetBead(r.ctx, bead)
	return err == nil && b.Status == "closed"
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
		out = append(out, CardOption{Number: i + 1, Label: o.Label, Consequence: o.Consequence, Recommended: c.Recommend == i+1 || slices.Contains(c.Recommended, i+1), File: o.File})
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
	}
	for i := range c.Actions {
		switch c.Actions[i].Action {
		case "approve", "give_secret":
			c.Actions[i].Fields = c.Fields
		}
	}
}
