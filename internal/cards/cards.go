// Package cards serves a person's decisions as one card model, for the
// socket's and the listener's Cards, GetCard and ActCard (internal/rpc).
package cards

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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
	"give_secret":     {"turn", "values", "weighed"},
	"move":            {"revision", "outcome", "to", "note"},
	"approve_preview": {"revision"},
	"refuse_preview":  {"revision"},
}

// actionFields are the fields of a card action, as a request names them.
var actionFields = []string{"id", "action", "turn", "held", "revision", "option", "words", "values", "outcome", "to", "note", "weighed"}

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
	ID           string             `json:"id"`
	Action       string             `json:"action"`
	State        string             `json:"state"`
	Turn         int                `json:"turn"`
	CarryPending bool               `json:"carry_pending,omitempty"`
	Approved     *store.AskApproved `json:"approved,omitempty"`
	Keyed        *store.SourceKeyed `json:"keyed,omitempty"`
	Moved        *store.MovedBead   `json:"moved,omitempty"`
	Preview      *store.Preview     `json:"preview,omitempty"`
}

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
