package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// An ask may name a default and a time (yardr bead ask --default 2 --by 4h):
// unanswered by then, the yard answers it with that option, marked as taken by
// default, and the person may change the pick after, while the bead is open.
// This is what makes a pick lighter than a decision, which waits: the line
// between the two is the yard's to keep and not the asker's taste, since an
// ask with plain options can still be weighty, so the operator decides whether
// the yard takes defaults at all (AskDefaultsSetting, off as shipped).
//
// The clock is FireTimers': the daemon's pass already wakes for the next timer,
// and the next default is another time it wakes for. The index below holds each
// default by its time, so the pass reads only what is due. An ask with a
// default is told to nobody (tellAsk): the person finds it in their queue, and
// the agent that asked goes on with what it takes.

// The settings a yard bounds its defaults with. Both are the operator's alone.
const (
	AskDefaultsSetting   = "ask_defaults"    // on or off: whether the yard takes an ask's default
	AskDefaultMinSetting = "ask_default_min" // the soonest a default may be due

	DefaultAskDefaultMin = time.Hour
)

// askDefaultSlack is what a command may take between reading its clock for a
// --by span and the write that checks it against ask_default_min: --by 1h is
// then no sooner than an hour, as the person typed it.
const askDefaultSlack = 10 * time.Second

var bAskDefaults = []byte("ask_defaults") // <by RFC3339> NUL <bead uuid> NUL <ask seq> -> askDefaultRow

func init() { allBuckets = append(allBuckets, bAskDefaults) }

// AskDefault is what an ask names for the yard to take if nobody answers: the
// option, or on an ask that takes several the options, in card order, and the
// time. Both or neither; Ask embeds it, so the keys stand beside the ask's own.
type AskDefault struct {
	// Default is the option the yard picks at By; with --several, every one.
	Default []int `json:"default,omitempty"`
	// By is when the yard takes it, to the second and in UTC; absent on an ask
	// that names no default.
	By *time.Time `json:"by,omitempty"`
}

// defaulted reports whether the ask names a default for the yard to take.
func (d AskDefault) defaulted() bool { return len(d.Default) > 0 && d.By != nil }

// DefaultAsked is what a client draws of an ask's default: the option the yard
// takes where nobody answers by DefaultAt, every one on an ask that takes
// several, in card order. Both or neither. PicksAsked and OpenAsk embed it, so
// the keys stand beside the row's own. The key is default_at, not by: by is who
// took an ask back on a DecidedAsk and a BeadAsk.
//
// On an ask nobody has answered it is the yard's word that it will take the
// default: absent where the ask names none, and where it names one that the
// yard no longer takes, its row in the index dropped (resolveAsks). A client
// draws such an ask as it draws a plain one, and needs no rule of its own. On
// an ask that was answered it is what the ask named, taken or not.
type DefaultAsked struct {
	Default   []int      `json:"default,omitempty"`
	DefaultAt *time.Time `json:"default_at,omitempty"`
}

// drawn is the default as a client draws it: both fields or none, so that a
// client that has one has the other.
func (d AskDefault) drawn() DefaultAsked {
	if !d.defaulted() {
		return DefaultAsked{}
	}
	return DefaultAsked{Default: d.Default, DefaultAt: d.By}
}

// named reports whether the ask carries either field, for what takes none: an
// ask another yard sends is no ask if it does.
func (d AskDefault) named() bool { return d.Default != nil || d.By != nil }

// askDefaultRow is one row of the index: an ask whose default is due at By.
type askDefaultRow struct {
	Bead string    `json:"bead"` // the bead's uuid
	Ask  uint64    `json:"ask"`
	By   time.Time `json:"by"`
}

// askDefaultKey orders the index by time: RFC3339 in UTC sorts as the clock does.
func askDefaultKey(by time.Time, uuid string, seq uint64) string {
	return join(by.UTC().Format(time.RFC3339), uuid, seqKey(seq))
}

// checkAskDefaults and checkAskDefaultMin are what the two settings accept.
func checkAskDefaults(v string) error {
	if v != "on" && v != "off" {
		return fmt.Errorf("%s %q: on or off", AskDefaultsSetting, v)
	}
	return nil
}

func checkAskDefaultMin(v string) error {
	if _, err := ParseSpan(v); err != nil {
		return fmt.Errorf("%s: %w", AskDefaultMinSetting, err)
	}
	return nil
}

// askDefaultLimits reads the yard's rule for defaults: whether it takes them,
// and the soonest one may be due. A setting that does not parse counts as unset.
func askDefaultLimits(tx *bolt.Tx) (on bool, soonest time.Duration) {
	soonest = DefaultAskDefaultMin
	var v string
	if ok, _ := get(tx, bSettings, AskDefaultsSetting, &v); ok {
		on = v == "on"
	}
	v = ""
	if ok, _ := get(tx, bSettings, AskDefaultMinSetting, &v); ok {
		if d, err := ParseSpan(v); err == nil {
			soonest = d
		}
	}
	return on, soonest
}

// askDefaultShape checks what newAsk is given of a default before the write,
// each refusal saying why as the refusals of the other kinds do, and puts it as
// it is stored: the options in card order, the time in UTC to the second. What
// needs the yard's records (the setting, the bead, the clock) is tellAsk's.
func askDefaultShape(ask *Ask) error {
	if !ask.named() {
		return nil
	}
	n := len(ask.Options)
	switch {
	case ask.By == nil:
		return fmt.Errorf("--default needs --by: when the yard takes it if nobody has answered")
	case len(ask.Default) == 0:
		return fmt.Errorf("--by needs --default: which option the yard takes")
	case ask.Secret != nil:
		return fmt.Errorf("a secret ask takes no --default: a default never moves a bead, runs a command or gives a secret")
	case ask.Run != nil:
		return fmt.Errorf("a run ask takes no --default: a default never moves a bead, runs a command or gives a secret")
	case ask.DepotPush != nil:
		return fmt.Errorf("a depot-push ask takes no --default: a default never moves a bead, runs a command or gives a secret")
	case len(ask.Move) > 0:
		return fmt.Errorf("--default takes no --move: a default never moves a bead, runs a command or gives a secret")
	case strings.Contains(ask.To, "@"):
		return fmt.Errorf("--default stays in the yard that asks: the yard that asks keeps the clock, and %s is of another yard", ask.To)
	case n == 0:
		return fmt.Errorf("--default needs options: it names the one the yard takes, an --option for each")
	}
	picks := slices.Clone(ask.Default)
	slices.Sort(picks)
	for i, p := range picks {
		switch {
		case p < 1 || p > n:
			return fmt.Errorf("--default %s: the ask has options 1..%d, and %s is never a default: the question is left to its asker by a person alone", numberList(ask.Default), n, YouDecide)
		case i > 0 && p == picks[i-1]:
			return fmt.Errorf("--default %s: an option is named twice", numberList(ask.Default))
		}
	}
	if len(picks) > 1 && !ask.Several {
		return fmt.Errorf("--default %s: an ask takes one pick, so one default: --several makes an ask that takes more", numberList(ask.Default))
	}
	by := ask.By.UTC().Truncate(time.Second)
	ask.Default, ask.By = picks, &by
	return nil
}

// tellAsk tells the person the ask seq on the bead row, which this write put in
// their queue, outside the yard: through the source that tells them
// (queueAskPush) and to their phones (queueFootAsk). An ask with a default is
// told to nobody: the person finds it where they look, and the yard takes the
// default itself. It is held to the yard's rule for defaults here instead, in
// the write that stores it so that a refusal stores nothing, and indexed by its
// time, so that the pass finds it (takeDefaults).
func (w *wtx) tellAsk(ask Ask, row *beadRow, seq uint64) error {
	if !ask.defaulted() {
		if err := w.queueAskPush(ask.To, row.UUID, seq, ""); err != nil {
			return err
		}
		return w.queueFootAsk(ask.To, row.UUID, seq, "")
	}
	on, soonest := askDefaultLimits(w.Tx)
	at, by := now(), *ask.By
	switch {
	case !on:
		return fmt.Errorf("--default and --by are refused: the yard takes no ask's default while %s is off. "+
			"It answers such an ask itself when its time comes and tells nobody of it, so the operator turns that on: yardr settings set %s on, in a terminal or on a settings set run card",
			AskDefaultsSetting, AskDefaultsSetting)
	case row.Status == "closed":
		return fmt.Errorf("bead %s is closed: the yard takes a default only while its bead is open, so this ask's default would never be taken", row.ID)
	case !by.After(at):
		return fmt.Errorf("--by %s is not in the future", Clock(by, at))
	case by.Before(at.Add(soonest - askDefaultSlack)):
		return fmt.Errorf("--by %s is sooner than the yard allows (%s %s)", Clock(by, at), AskDefaultMinSetting, Span(soonest))
	case by.After(at.Add(MaxTimerAhead)):
		return fmt.Errorf("--by %s is more than %s ahead, the furthest a default may be set", Clock(by, at), Span(MaxTimerAhead))
	}
	return put(w.Tx, bAskDefaults, askDefaultKey(by, row.UUID, seq), askDefaultRow{Bead: row.UUID, Ask: seq, By: by})
}

// yardTakesKey marks the context of the yard's own write of a default. It is
// set in this process, inside FireTimers, and never from a call.
type yardTakesKey struct{}

// yardTakes is ctx for the yard taking a default: from nobody's pane and with
// no session, so that the answer is the yard's whatever process called the
// pass, and marked as the context says (yardStamp).
func yardTakes(ctx context.Context) context.Context {
	return context.WithValue(WithSession(WithCaller(ctx, 0), ""), yardTakesKey{}, true)
}

func yardTaking(ctx context.Context) bool {
	taking, _ := ctx.Value(yardTakesKey{}).(bool)
	return taking
}

// yardStamp is the answer as it is stored: marked as the yard's default where
// ctx is yardTakes's. answerShape refuses the mark from any caller, so this is
// the only place it is put.
func yardStamp(ctx context.Context, ans Answer) Answer {
	ans.Default = yardTaking(ctx)
	return ans
}

// answerGate is the check an answer by actor to the ask it names meets: whether
// the policy lets actor answer an ask put to to (ActAnswerAsk), and then, on a
// closed bead, the rule that a pick over the yard's default is refused: the
// default stands, as a stage ask's pick on a closed bead is refused. The answer
// that stands decides, and not the default the ask names, which a close drops
// (dropAskDefaults): any other ask of a closed bead takes a pick as a plain ask
// does. The yard's own default meets no policy gate, as a stage card's
// yard-written moves do not, but the write checks the bead stayed open since
// openDefault read it.
func (w *wtx) answerGate(ctx context.Context, row *beadRow, notes []Note, ans Answer, actor string) func(to string) error {
	return func(to string) error {
		if yardTaking(ctx) {
			if row.Status == "closed" {
				return fmt.Errorf("%w: bead %s closed before its default was taken", ErrConflict, row.ID)
			}
			return nil
		}
		if err := w.may(ctx, actor, ActAnswerAsk, Object{Kind: KindAsk, Name: row.ID, Seq: ans.Ask, To: to}); err != nil {
			return err
		}
		if row.Status != "closed" || ans.Option == 0 {
			return nil
		}
		if r, err := findAsk(row.ID, notes, ans.Ask, now()); err == nil {
			if stands, _ := r.standing(); stands.Default {
				return fmt.Errorf("bead %s is closed: the default stands", row.ID)
			}
		}
		return nil
	}
}

// dropAskDefaults drops the index rows of the asks of the bead uuid, or of every
// bead's where uuid is "": in the write that closes the bead, since the yard
// takes a default only while its bead is open (openDefault), and in the write
// that switches ask_defaults off, since it takes none then. A row left would say
// the yard will take an ask that it never will (resolveAsksIn). The asks stay as
// they are, plain from then on.
//
// A client learns of it from a noted event for each bead it dropped rows of,
// written here by the yard: the clients read the queue again on a noted event
// and on nothing else of these writes (closed, setting_changed), and the ask is
// a different wait from then on. It names the lowest ask whose row went and no
// note, since nothing was noted, and is told to no subscription (deliver). A row
// of a bead that is gone (RemoveBead leaves it) has no card to tell of.
func (w *wtx) dropAskDefaults(uuid string) error {
	first := map[string]uint64{} // by bead: the lowest ask whose row went
	var drop []string
	err := each(w.Tx, bAskDefaults, "", func(k []byte, r *askDefaultRow) error {
		if uuid == "" || r.Bead == uuid {
			drop = append(drop, string(k))
			if f, ok := first[r.Bead]; !ok || r.Ask < f {
				first[r.Bead] = r.Ask
			}
		}
		return nil
	})
	for _, k := range drop {
		if err == nil {
			err = w.Bucket(bAskDefaults).Delete([]byte(k))
		}
	}
	if err == nil && len(drop) > 0 && w.store != nil {
		w.store.asksCache.clear()
		w.store.waitsCache.clear()
	}
	for _, bead := range slices.Sorted(maps.Keys(first)) {
		if err == nil && w.Bucket(bBeads).Get([]byte(bead)) != nil {
			err = w.event(bead, "noted", "yard", map[string]any{"ask": first[bead]})
		}
	}
	return err
}

// standing is the answer the ask's state comes from, with when its note was
// written: the zero Answer and time for an ask that has none.
func (r ResolvedAsk) standing() (Answer, time.Time) {
	if r.Current == nil {
		return Answer{}, time.Time{}
	}
	return r.Current.Answer, r.Current.Note.At
}

// awaitsDefault reports whether the yard may yet take the default of r: it names
// one and nobody has answered it, open or put aside, since the aside does not
// hold work.
func (r ResolvedAsk) awaitsDefault() bool {
	return r.AskErr == nil && r.Ask.defaulted() && (r.State == AskOpen || r.State == AskAside)
}

// resolveAsks reads the notes of the bead ref and its asks as at, drawn as resolveAsksIn does.
func (s *Store) resolveAsks(ctx context.Context, ref string, at time.Time) (notes []Note, asks []ResolvedAsk, err error) {
	err = s.read(func(tx *bolt.Tx) error {
		row, err := loadBead(tx, ref)
		if err != nil {
			return err
		}
		if notes, err = beadNotes(tx, row.UUID); err != nil {
			return err
		}
		asks = resolveAsksIn(tx, row.UUID, notes, at)
		return nil
	})
	return notes, asks, err
}

// resolveAsksIn is ResolveAsks of the notes of the bead uuid, the asks as the
// store's reads draw them. An ask that is waiting on its default is no wait
// while the yard will take it, and the yard will take it while its row in the
// index stands: the row is dropped when ask_defaults goes off and when its bead
// closes (dropAskDefaults), which leaves the ask a plain wait again, and is left
// where the daemon was down past the time, so the ask stays quiet until the yard
// takes it.
// An ask whose row is gone is drawn as a plain ask: it names no default, so
// that `default` and `default_at`, the "no answer by" line and whether it
// waits all follow this one check. The row is read in tx, the transaction that
// read the notes, so the two agree. An ask that was answered, declined or
// taken back keeps the default it names.
func resolveAsksIn(tx *bolt.Tx, uuid string, notes []Note, at time.Time) []ResolvedAsk {
	asks := ResolveAsks(notes, at)
	for i, r := range asks {
		if r.awaitsDefault() && tx.Bucket(bAskDefaults).Get([]byte(askDefaultKey(*r.Ask.By, uuid, r.Note.Seq))) == nil {
			asks[i].Ask.AskDefault = AskDefault{}
		}
	}
	return asks
}

// BeadReader is what DrawnAsks reads a bead with: the socket's Bead, which API
// has.
type BeadReader interface {
	Bead(ctx context.Context, id string, viewer ...string) (*BeadView, error)
}

// DrawnAsks resolves the asks among the notes of the bead id as the store's
// reads draw them (resolveAsks), for a client that reads the notes itself:
// ResolveAsks reads nothing else, and cannot tell that the yard no longer takes
// an ask's default. A bead with an ask waiting on one is read with Bead, whose
// ask carries `default` only while the yard takes it, so that the ask the yard
// does not take is a plain one here too. Where the bead cannot be read the asks
// stand as the notes name them.
func DrawnAsks(ctx context.Context, st BeadReader, id string, notes []Note, at time.Time) []ResolvedAsk {
	asks := ResolveAsks(notes, at)
	var view *BeadView
	for i, r := range asks {
		if !r.awaitsDefault() {
			continue
		}
		if view == nil {
			v, err := st.Bead(ctx, id)
			if err != nil {
				return asks
			}
			view = v
		}
		if j := slices.IndexFunc(view.Asks, func(a BeadAsk) bool { return a.Ask == r.Note.Seq }); j >= 0 && len(view.Asks[j].Default) == 0 {
			asks[i].Ask.AskDefault = AskDefault{}
		}
	}
	return asks
}

// optionLines are the options as the views number them, and under them, for an
// ask that has not been answered, when the yard takes its default.
func (r ResolvedAsk) optionLines() []string {
	out := r.Ask.optionLines()
	if r.awaitsDefault() {
		out = append(out, fmt.Sprintf("  no answer by %s: takes %s", Clock(*r.Ask.By, r.now), r.Ask.pickWords(r.Ask.Default)))
	}
	return out
}

// askDefaultDue is a row of the index with its key, which the pass deletes by.
type askDefaultDue struct {
	key string
	askDefaultRow
}

// askDefaultsDue reads the index rows due at at, in order, and when the first
// that is not due is: the pass reads only what it will answer.
func askDefaultsDue(tx *bolt.Tx, at time.Time) (due []askDefaultDue, next *time.Time, err error) {
	c := tx.Bucket(bAskDefaults).Cursor()
	for k, raw := c.First(); k != nil; k, raw = c.Next() {
		d := askDefaultDue{key: string(k)}
		if err := json.Unmarshal(raw, &d.askDefaultRow); err != nil {
			return nil, nil, fmt.Errorf("%s/%q: %w", bAskDefaults, k, err)
		}
		if d.By.After(at) {
			return due, &d.By, nil
		}
		due = append(due, d)
	}
	return due, nil, nil
}

// takeDefaults is the second half of FireTimers: it answers, as the yard, each
// ask whose default is due at at, and drops the rows that answer nothing. It
// says how many it answered and dropped, and when the next row is due. The
// yard takes no default while ask_defaults is off, and one that comes due then
// is dropped, its ask left open: switching it off is the operator's word that
// nothing is decided for a person, and switching it on again resurrects none.
// The switch drops every row itself (dropAskDefaults), so this is for a row that
// stands from before it did. A row that fails stays for the next pass and holds
// up no other: the first failure is answered after the rest are done.
func (s *Store) takeDefaults(ctx context.Context, at time.Time) (taken, dropped int, next *time.Time, err error) {
	var (
		on  bool
		due []askDefaultDue
	)
	err = s.read(func(tx *bolt.Tx) (err error) {
		on, _ = askDefaultLimits(tx)
		due, next, err = askDefaultsDue(tx, at)
		return err
	})
	if err != nil {
		return 0, 0, nil, err
	}
	var failed error
	for _, d := range due {
		took := false
		if on {
			var err error
			if took, err = s.takeDefault(yardTakes(ctx), d.askDefaultRow); err != nil {
				if failed == nil {
					failed = fmt.Errorf("ask %d on bead %s: %w", d.Ask, d.Bead, err)
				}
				continue
			}
		}
		if err := s.write(func(w *wtx) error { return w.Bucket(bAskDefaults).Delete([]byte(d.key)) }); err != nil {
			return 0, 0, nil, err
		}
		if took {
			taken++
		} else {
			dropped++
			// A row dropped writes no event, so no head moves, and the ask it stood
			// for is a plain wait from now (resolveAsksIn): the queue UserAsks and
			// the rows Waiting kept at the head they were read at would still say
			// the yard takes it.
			s.asksCache.clear()
			s.waitsCache.clear()
		}
	}
	return taken, dropped, next, failed
}

// takeDefault answers the ask row names with its default as the yard, and says
// whether it did. It answers nothing for an ask that is not open any more
// (answered, declined or taken back), for a bead that is closed or gone, and
// where a person answered between the read and the write (answerDefault). An
// ask put aside is answered too: the aside does not hold work.
func (s *Store) takeDefault(ctx context.Context, row askDefaultRow) (bool, error) {
	id, open, err := s.openDefault(row)
	if err != nil || open == nil {
		return false, err
	}
	return s.answerDefault(ctx, id, open)
}

// openDefault reads the ask row names and the handle of its bead, nil where the
// yard has nothing to answer: the bead is closed or gone, or the ask is no
// longer open or names no default.
func (s *Store) openDefault(row askDefaultRow) (id string, open *ResolvedAsk, err error) {
	err = s.read(func(tx *bolt.Tx) error {
		var b beadRow
		if ok, err := get(tx, bBeads, row.Bead, &b); err != nil || !ok || b.Status == "closed" {
			return err
		}
		notes, err := beadNotes(tx, b.UUID)
		if err != nil {
			return err
		}
		for _, r := range ResolveAsks(notes, now()) {
			if r.Note.Seq == row.Ask && r.awaitsDefault() {
				id, open = b.ID, &r
			}
		}
		return nil
	})
	return id, open, err
}

// answerDefault records the default of the open ask, as read, as the yard. The
// answer is made under the turn the ask was read at, and a person's answer moves
// it (guard), so where one landed since the write is refused with ErrConflict
// and nothing is recorded: exactly one of the two stands, and neither is
// written over the other or under its name.
func (s *Store) answerDefault(ctx context.Context, id string, open *ResolvedAsk) (bool, error) {
	expect, err := expectTurn(open.Turn())
	if err != nil {
		return false, err
	}
	err = s.addAnswer(ctx, id, Answer{Ask: open.Note.Seq, Picks: slices.Clone(open.Ask.Default)}, "yard", expect, false)
	if errors.Is(err, ErrConflict) {
		return false, nil
	}
	return err == nil, err
}
