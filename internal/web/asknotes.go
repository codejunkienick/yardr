package web

import (
	"encoding/json"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// askNotes are the notes of one bead that hold an ask, or an answer to one,
// read as words. A note of either kind is JSON in its text, which no person
// reads: the page, the history and the feed word it as `yardr prime` does, from
// the store's own reading of the notes (store.ResolveAsks), so they never say
// a question differently and the web holds no parser of its own.
type askNotes struct {
	// words is each ask note's words by its seq: the question, whom it is
	// to, the context, the options and how the ask stands (open, answered
	// with the pick, put aside, declined or taken back; a run ask's command
	// as text). A note that holds no ask is not among them.
	words map[uint64]string
	// asks is the seq of the ask each answer note belongs to, by the answer's
	// seq. An answer is read inside its ask, where `yardr prime` reads it, so
	// the pick is not drawn twice. An answer that names no ask of the bead is
	// not among them.
	asks map[uint64]uint64
}

// readAsks reads the asks of a bead, which store.ResolveAsks or store.DrawnAsks
// resolved from its notes, oldest first: a put-aside ask is read as put aside
// until it comes back. marks is whom the links trust (store.TrustedAs), nil for
// none, which marks every answer from another yard as foreign. For a viewer who
// is no operator, each ask is cut through the device cut (memberAsk) before
// anything is rendered.
//
// A note of kind ask that no longer parses is left out, so it is drawn as it
// stands: the page does not drop a note.
func readAsks(asks []store.ResolvedAsk, marks map[string]string, operator bool) askNotes {
	out := askNotes{words: map[uint64]string{}, asks: map[uint64]uint64{}}
	for _, r := range asks {
		if r.AskErr != nil {
			continue
		}
		if !operator {
			r = memberAsk(r)
		}
		// Letters only, as every note's words are drawn: the asker's words
		// carry no mark of direction or control character to the page.
		out.words[r.Note.Seq] = store.NoteLetters(strings.Join(r.LinesMarked(agents.Catalogue(), marks), "\n"))
		for _, a := range slices.Concat(r.Answers, r.Uses) {
			out.asks[a.Note.Seq] = r.Note.Seq
		}
	}
	return out
}

// memberAsk cuts a resolved ask to what a viewer who is no operator is told,
// through the device cut (rpc.MemberAsk, rpc.WithoutRunWords): its weight
// without held words, its run card and every approval's result, no depot-push
// card, and held yard words on a take-back.
func memberAsk(r store.ResolvedAsk) store.ResolvedAsk {
	if r.AskErr != nil {
		return r
	}
	var runAsked *store.RunAsked
	if r.Ask.Run != nil {
		runAsked = &store.RunAsked{
			Argv:        r.Ask.Run.Argv,
			General:     r.Ask.Run.General,
			Command:     r.Ask.Run.Command(),
			Description: r.Ask.Run.Description,
			Does:        r.Ask.Run.Does,
			Back:        r.Ask.Run.Back,
			BackBy:      r.Ask.Run.BackBy,
			Carried:     r.Ask.Run.Carried,
			Pack:        r.Ask.Run.Pack,
			Ask:         r.Ask.Run.Ask,
		}
	}
	var depotPush *store.DepotPushAsked
	if r.Ask.DepotPush != nil {
		depotPush = &store.DepotPushAsked{Depot: r.Ask.DepotPush.Depot, Off: r.Ask.DepotPush.Off}
	}
	ba := store.BeadAsk{Weight: r.Ask.Weight, Run: runAsked, DepotPush: depotPush}
	if r.Current != nil {
		ba.Ran = r.Current.Answer.Ran
		if r.State == store.AskTakenBack {
			ba.By, ba.Words = r.Current.Note.Author, r.Current.Answer.Words
		}
	}
	rpc.MemberAsk(&ba)
	r.Ask.Weight = ba.Weight
	if r.Ask.Run != nil && ba.Run != nil {
		r.Ask.Run = &store.AskRun{
			Argv:        ba.Run.Argv,
			Follows:     r.Ask.Run.Follows,
			General:     ba.Run.General,
			Description: ba.Run.Description,
			Does:        ba.Run.Does,
			Back:        ba.Run.Back,
			BackBy:      ba.Run.BackBy,
			Carried:     ba.Run.Carried,
			Pack:        ba.Run.Pack,
			Ask:         ba.Run.Ask,
		}
	}
	if r.Ask.DepotPush != nil && ba.DepotPush == nil {
		r.Ask.DepotPush = nil
	}
	if len(r.Answers) > 0 {
		answers := slices.Clone(r.Answers)
		for i := range answers {
			ans := &answers[i]
			if ans.Answer.Ran != nil {
				if depotPush != nil {
					ans.Answer.Ran = nil
				} else {
					_, ans.Answer.Ran = rpc.WithoutRunWords(runAsked, ans.Answer.Ran)
				}
			}
			if ans.Answer.TakeBack {
				if held, ok := store.HeldYardWords(ans.Note.Author, ans.Answer.Words); ok {
					ans.Answer.Words = held
				}
			}
			if r.Current != nil && ans.Note.Seq == r.Current.Note.Seq {
				r.Current = ans
			}
		}
		r.Answers = answers
	}
	return r
}

// memberNotes rewrites the JSON text of ask and answer notes in notes to what
// a viewer who is no operator is told (memberAsk), so a bead page's JSON holds
// back the same words its HTML does.
func memberNotes(notes []store.Note, asks []store.ResolvedAsk) {
	bySeq := make(map[uint64]string, len(asks)*2)
	for _, r := range asks {
		if r.AskErr != nil {
			continue
		}
		cut := memberAsk(r)
		if data, err := json.Marshal(cut.Ask); err == nil {
			bySeq[cut.Note.Seq] = store.NoteLetters(string(data))
		}
		for _, ans := range slices.Concat(cut.Answers, cut.Uses) {
			if data, err := json.Marshal(ans.Answer); err == nil {
				bySeq[ans.Note.Seq] = store.NoteLetters(string(data))
			}
		}
	}
	for i := range notes {
		if text, ok := bySeq[notes[i].Seq]; ok {
			notes[i].Text = text
		}
	}
}

// Words is the words of the ask note seq, "" for a note that is no ask, or
// holds one that does not parse.
func (a askNotes) Words(seq uint64) string { return a.words[seq] }

// Folded reports whether the note seq is an answer drawn inside its ask.
func (a askNotes) Folded(seq uint64) bool {
	_, ok := a.asks[seq]
	return ok
}

// of is what the note n says where a line has room for its words alone: an
// ask's own words, an answer's the first line of its ask's, which names the
// ask and says how it stands (the pick itself is read under the ask, where the
// answer is folded), and any other note's text as it was written.
func (a askNotes) of(n store.Note) string {
	if w, ok := a.words[n.Seq]; ok {
		return w
	}
	if ask, ok := a.asks[n.Seq]; ok {
		return firstLine(a.words[ask])
	}
	return n.Text
}

// head is what the note n says where one line is all there is room for: an
// ask's first line, which names it and says how it stands and so reads alone
// where its question, cut at the width of an entry, would not; the same line
// for an answer to it; and any other note's text as it was written, as of says
// it, so what is no ask is not cut to its first line.
func (a askNotes) head(n store.Note) string {
	if w, ok := a.words[n.Seq]; ok {
		return firstLine(w)
	}
	return a.of(n)
}

// firstLine is the words up to their first line break.
func firstLine(words string) string {
	head, _, _ := strings.Cut(words, "\n")
	return head
}
