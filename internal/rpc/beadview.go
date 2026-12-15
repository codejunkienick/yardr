package rpc

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/eta"
	"yardr.dev/yardr/internal/store"
)

// bead is Bead as a device is told it: the view the store gives, but for
// what only a device of the operator is told (isOperator, as
// store.DeviceTold tells the operator's words), and in a yard without an
// operator no device is. A run ask is told
// as its asker typed it, and not as the yard wrote it up from its own records:
// what the command changes and takes back, the files it carries, the plan of a
// pack, and what it printed when approved, which name the files and the
// settings it is about (WithoutRunWords). Where the typed words themselves
// carry a value or a path, argv and command are told to the operator alone,
// and the ask reads as its question and the command's help line. The socket,
// the terminal and the
// agents read the whole card and result from the store, as they do the
// operator's words. UserAsks holds the same back from the same devices
// (userAsks), since the user an ask was put to need not be the operator now.
// The yard's own words about a failed fetch or login are held likewise: a
// note by the yard that a peer's branch could not be taken, or that a note
// from another yard met a flow that does not read, reads as what happened,
// that the bead is held, and that why is an operator's to read, and the
// words of a login ask taken back when the login ended read as that the
// login ended and that why is an operator's to read
// (store.HeldYardNote, store.HeldYardWords). Any other note and any other
// words read as they are.
type userBeadView struct {
	*store.BeadView
	ETA  *eta.ETA  `json:"eta,omitempty"`
	Late *eta.Late `json:"late,omitempty"`
}

func (u *UserServer) bead(ctx context.Context, id, viewer string) (*userBeadView, error) {
	if err := u.checkBeadPage(ctx, id); err != nil {
		return nil, err
	}
	v, err := u.st.Bead(ctx, id, viewer)
	if err != nil {
		return nil, err
	}
	if v.Notes, err = u.filterBeadNotes(ctx, v.Notes); err != nil {
		return nil, err
	}
	view := &userBeadView{BeadView: v}
	// Bead's device response kept these fields before estimates moved out
	// of the store. A failed estimate never hid the bead then, so it still
	// leaves this view intact.
	if est, err := u.beadEstimate(ctx, u.st, id, u.now()); err == nil && est != nil {
		view.ETA, view.Late = est.ETA, est.Late
	}
	cards := slices.ContainsFunc(v.Asks, func(a store.BeadAsk) bool {
		return a.Run != nil || len(a.Follows) != 0 || a.DepotPush != nil
	})
	yard := slices.ContainsFunc(v.Notes, func(n store.BeadNote) bool {
		_, ok := store.HeldYardNote(n.Author, n.Text)
		return ok
	}) || slices.ContainsFunc(v.Asks, func(a store.BeadAsk) bool {
		_, ok := store.HeldYardWords(a.By, a.Words)
		return ok
	})
	if !cards && !yard {
		return view, nil
	}
	if u.isOperator(ctx, userOf(ctx)) {
		return view, nil
	}
	for i := range v.Notes {
		if held, ok := store.HeldYardNote(v.Notes[i].Author, v.Notes[i].Text); ok {
			v.Notes[i].Text = held
		}
	}
	for i := range v.Asks {
		MemberAsk(&v.Asks[i])
	}
	return view, nil
}

// MemberAsk cuts an ask to what a reader who is no operator is told: its
// weight without held words, its run card and result, its follow-ons, no
// depot-push card and held yard words.
func MemberAsk(a *store.BeadAsk) {
	a.Weight = WithoutWeightWords(a.Run, a.Follows, a.Weight)
	a.Run, a.Ran = WithoutRunWords(a.Run, a.Ran)
	a.Follows = withoutFollowWords(a.Follows)
	a.DepotPush, a.Ran = withoutDepotPush(a.DepotPush, a.Ran)
	if held, ok := store.HeldYardWords(a.By, a.Words); ok {
		a.Words = held
	}
}

// WithoutRunWords cuts a run ask's card, and what its approval printed, to what
// a device that is no operator's is told: the command its asker typed
// (argv, command and the help line of the command) and none of what the yard
// wrote about it from its own records. Those sentences say what the command
// changes and what is there now (a setting's stored value, a user's file, a
// hook's secret file), the command that takes it back, the declarations and
// command files it carries and every other text beside argv (a role, a flow,
// a test command, a hook table, an address), the plan of a pack with the paths and the diffs of
// the files it writes and the mappings that shaped it, and what the command printed,
// which names them too: the operator's configuration, and a path with words around it is still the path.
// A pack ask keeps the pack's name and the depot it is for. Where the typed
// words themselves carry a value or a path (store.RunArgvHeld), argv and
// command are cut too, and an approval's argv with them: what the asker typed
// is then the question and the command's help line. A directory pack's label
// is cut too: an apply's argv names it, and a setup's label names the
// directory the connector was applied from. The card and the
// result are copied, not changed, and an ask with no run comes back as it is.
func WithoutRunWords(run *store.RunAsked, ran *store.AskRan) (*store.RunAsked, *store.AskRan) {
	if run == nil {
		return run, ran
	}
	bare := *run
	bare.Does, bare.Back, bare.BackBy, bare.Carried, bare.Files = []string{}, "", "", nil, nil
	held := store.RunHeld(store.AskRun{Argv: run.Argv, General: run.General})
	if held {
		bare.Argv, bare.Command, bare.General = []string{}, "", nil
	}
	if bare.Pack != nil {
		pack := *bare.Pack
		pack.Plan, pack.Mappings, pack.Files, pack.Replace = nil, store.Mappings{}, nil, nil
		pack.Digest, pack.Summary = "", false
		if heldPackDirectory(run.Argv, run.Pack) {
			pack.Label = ""
		}
		bare.Pack = &pack
	}
	if ran != nil {
		told := *ran
		told.Result, told.PendingReason = "", ""
		if held {
			told.Argv = []string{}
		}
		ran = &told
	}
	return &bare, ran
}

// heldPackDirectory reports whether a pack label contains a directory path
// held from devices that are not the operator: an apply names that path in
// argv, and a setup of an applied connector names it in the label. A URL
// holds a slash, so it reads as a directory: it is the repository's public
// address, and stays.
func heldPackDirectory(argv []string, pack *store.AskPack) bool {
	if len(argv) < 3 || argv[0] != "pack" {
		return false
	}
	if argv[1] == "apply" {
		return store.IsPackDir(argv[2]) && !store.IsPackURL(argv[2])
	}
	if argv[1] != "setup" || pack == nil {
		return false
	}
	dir, _, ok := strings.Cut(pack.Label, " at ")
	return ok && filepath.IsAbs(dir)
}

// WithoutWeightWords cuts a card's weight along with its words: where the lead
// or any follow-on holds (store.RunHeld) the weight keeps its classes, for a
// client to draw the card as weighty, and loses the lines that quote those words.
// It reads the card as the store has it, so it goes before WithoutRunWords.
func WithoutWeightWords(run *store.RunAsked, follows []store.FollowAsked, weight []store.AskWeight) []store.AskWeight {
	if run != nil && store.RunHeld(store.AskRun{Argv: run.Argv, General: run.General}) ||
		slices.ContainsFunc(follows, func(f store.FollowAsked) bool {
			return store.RunHeld(store.AskRun{Argv: f.Argv, General: f.General})
		}) {
		return store.WithoutWeightWords(weight)
	}
	return weight
}

// withoutFollowWords cuts a card's follow-ons as WithoutRunWords cuts its lead:
// each keeps its ask and option, loses the yard's sentences, and where its words
// hold (store.RunHeld) loses argv, command and general with its weight's lines.
func withoutFollowWords(follows []store.FollowAsked) []store.FollowAsked {
	if len(follows) == 0 {
		return follows
	}
	out := make([]store.FollowAsked, len(follows))
	for i, f := range follows {
		f.Does = []string{}
		if store.RunHeld(store.AskRun{Argv: f.Argv, General: f.General}) {
			f.Argv, f.Command, f.General = []string{}, "", nil
			f.Weight = store.WithoutWeightWords(f.Weight)
		}
		out[i] = f
	}
	return out
}

// withoutDepotPush cuts a depot-push card to what a device that is no
// operator's is told: nothing of the card, and nothing of what its
// approval printed. It identifies the depot's assembly cmd and the
// source helper to configure, and its approval is the operator's alone
// (ApproveAsk, served to the operator's device alone), so the listener
// serves the card to that device alone. The socket, the terminal and the
// agents read the whole card from the store.
func withoutDepotPush(card *store.DepotPushAsked, ran *store.AskRan) (*store.DepotPushAsked, *store.AskRan) {
	if card == nil {
		return card, ran
	}
	return nil, nil
}
