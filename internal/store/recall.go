package store

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

// RecallHits is how many journal entries a recall returns, the first as they
// rank: a word that many entries hold would otherwise fill the answer. The
// rest are counted (JournalRecall.Omitted), not returned.
const RecallHits = 20

// recallShortWord is the length, in characters, under which a word of a
// query is left out: "to" and "of" are in nearly every entry and say
// nothing of which one is meant.
const recallShortWord = 3

// recallTitle is how many times what a word weighs in a body it weighs in a
// title, which says what an entry is about.
const recallTitle = 2

// recallCommon makes a word common when more than one entry in this many
// holds it.
const recallCommon = 4

// recallQuery is a query as a recall reads it: the words to look for, and
// the query whole as one phrase.
type recallQuery struct {
	words  []string // each once, lowercase
	phrase string   // every word as typed, in order, lowercase, one space between
}

// newRecallQuery reads query as the words on its white space, lowercase.
// A word shorter than recallShortWord is dropped, unless that leaves none
// to look for.
func newRecallQuery(query string) recallQuery {
	fields := strings.Fields(strings.ToLower(query))
	q := recallQuery{phrase: strings.Join(fields, " ")}
	var all []string
	for _, w := range fields {
		if slices.Contains(all, w) {
			continue
		}
		all = append(all, w)
		if utf8.RuneCountInString(w) >= recallShortWord {
			q.words = append(q.words, w)
		}
	}
	if len(q.words) == 0 {
		q.words = all
	}
	return q
}

// none reports a query with no word in it: there is nothing to look for.
func (q recallQuery) none() bool { return len(q.words) == 0 }

// recallEntry is an entry that holds a word of a query, as it is ranked.
type recallEntry[T any] struct {
	entry  T
	title  string  // lowercase
	words  []int   // the query's words it holds, by index
	phrase int     // 1 when it holds the query whole
	weight float64 // what the words it holds weigh together
}

// rankRecall returns the entries that answer q, best first, and how many it
// left out. An entry holds a word as part of a longer one too, in any case.
// text gives an entry's title, empty where it has none, and its body; entries
// that rank alike keep the order they came in.
//
// Entries with more of the words come first, so those with every word lead.
// Of two with as many, the heavier comes first: a word few of the entries
// hold weighs more than one many hold, and more again in a title. Then the
// one that holds the query whole. When some entry holds every word, one that
// lacks a word and holds only common ones is left out.
func rankRecall[T any](q recallQuery, entries []T, text func(T) (title, body string)) ([]T, int) {
	holders := make([]int, len(q.words)) // how many entries hold each word
	var found []recallEntry[T]
	every := false
	for _, e := range entries {
		title, body := text(e)
		all := strings.ToLower(title + "\n" + body)
		f := recallEntry[T]{entry: e, title: strings.ToLower(title)}
		for i, w := range q.words {
			if strings.Contains(all, w) {
				f.words = append(f.words, i)
				holders[i]++
			}
		}
		if len(f.words) == 0 {
			continue
		}
		every = every || len(f.words) == len(q.words)
		if strings.Contains(all, q.phrase) {
			f.phrase = 1
		}
		found = append(found, f)
	}
	kept := found[:0]
	for _, f := range found {
		common := true
		for _, i := range f.words {
			weight := math.Log(float64(len(entries)+1) / float64(holders[i]))
			if strings.Contains(f.title, q.words[i]) {
				weight *= recallTitle
			}
			f.weight += weight
			common = common && holders[i]*recallCommon > len(entries)
		}
		if !every || len(f.words) == len(q.words) || !common {
			kept = append(kept, f)
		}
	}
	slices.SortStableFunc(kept, func(a, b recallEntry[T]) int {
		return cmp.Or(cmp.Compare(len(b.words), len(a.words)), cmp.Compare(b.weight, a.weight), cmp.Compare(b.phrase, a.phrase))
	})
	out := make([]T, len(kept))
	for i, f := range kept {
		out[i] = f.entry
	}
	return out, len(found) - len(kept)
}

// MemoryRecall is what Recall found: the memories to list, best first, and
// how many more hold a word of the query and were left out (rankRecall).
type MemoryRecall struct {
	Memories []MemoryInfo `json:"memories"`
	Omitted  int          `json:"omitted"`
}

// Recall lists live memories visible in scope (its own and "all") that
// answer query (see recallQuery), titles only, ranked by rankRecall. With no
// words in query it lists them all, in the order they are listed in.
func (s *Store) Recall(ctx context.Context, scope, query string) (*MemoryRecall, error) {
	q := newRecallQuery(query)
	beads, err := s.beadsWhere(true, time.Time{}, 0, func(_ *bolt.Tx, b *Bead) bool {
		if b.Type != TypeMemory || !b.open() {
			return false
		}
		sc, _ := b.Metadata["scope"].(string)
		return scope == "" || sc == "all" || sc == scope
	})
	if err != nil {
		return nil, err
	}
	out := &MemoryRecall{Memories: []MemoryInfo{}}
	if !q.none() {
		beads, out.Omitted = rankRecall(q, beads, func(b Bead) (string, string) { return b.Title, b.Body })
	}
	for _, b := range beads {
		mi := MemoryInfo{ID: b.ID, Title: b.Title, Expires: expiry(&b), UpdatedAt: b.UpdatedAt}
		mi.Scope, _ = b.Metadata["scope"].(string)
		out.Memories = append(out.Memories, mi)
	}
	return out, nil
}

// JournalHit is one entry of a crew member's journal that a recall found.
type JournalHit struct {
	Crew string `json:"crew"`
	Note Note   `json:"note"`
}

// JournalRecall is what RecallJournal found: the first RecallHits entries as
// they rank, and counts of the others that hold a word of the query.
type JournalRecall struct {
	Hits    []JournalHit `json:"hits"`
	Omitted int          `json:"omitted"` // ranked after the RecallHits
	Cut     int          `json:"cut"`     // left out by rankRecall
}

// RecallJournal lists the entries of crew journals that answer query (see
// recallQuery), ranked by rankRecall and of equals the newest first: the
// journal read back, which the prime's titles and `crew show`'s last lines
// are not. An entry has no title. Only the first RecallHits are returned; the
// rest are counted. With no words in query there is nothing to find. scope
// keeps one crew member's journal ("crew:<name>"); "" and "all" search
// every crew member's.
func (s *Store) RecallJournal(ctx context.Context, scope, query string) (*JournalRecall, error) {
	out := &JournalRecall{Hits: []JournalHit{}}
	q := newRecallQuery(query)
	if q.none() {
		return out, nil
	}
	crew, err := s.Crew(ctx)
	if err != nil {
		return nil, err
	}
	var all []JournalHit
	for _, r := range crew {
		if scope != "" && scope != "all" && scope != "crew:"+r.Name {
			continue
		}
		notes, err := s.Notes(ctx, r.Journal)
		if err != nil {
			return nil, err
		}
		for _, n := range notes {
			all = append(all, JournalHit{Crew: r.Name, Note: n})
		}
	}
	// Newest first among equals, by the notes' store-wide order.
	slices.SortFunc(all, func(a, b JournalHit) int { return cmp.Compare(b.Note.Seq, a.Note.Seq) })
	hits, cut := rankRecall(q, all, func(h JournalHit) (string, string) { return "", h.Note.Text })
	out.Hits = append(out.Hits, hits[:min(len(hits), RecallHits)]...)
	out.Omitted, out.Cut = len(hits)-len(out.Hits), cut
	return out, nil
}
