package store

import (
	"slices"
	"testing"
)

// A query is read as its words, lowercase and each once; a word under three
// characters is left out unless no word is longer, and the phrase keeps
// every word as typed.
func TestRecallQueryWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		query  string
		words  []string
		phrase string
	}{
		{"Worktree remove cleanup timeout", []string{"worktree", "remove", "cleanup", "timeout"}, "worktree remove cleanup timeout"},
		{"  worktree \t cleanup\n", []string{"worktree", "cleanup"}, "worktree cleanup"},
		{"Cleanup cleanup CLEANUP", []string{"cleanup"}, "cleanup cleanup cleanup"},
		{"ci pipeline", []string{"pipeline"}, "ci pipeline"},
		{"go", []string{"go"}, "go"},
		{"to be", []string{"to", "be"}, "to be"},
		{"部署 ab", []string{"部署", "ab"}, "部署 ab"},
		{"部署計画 ab", []string{"部署計画"}, "部署計画 ab"},
		{"", nil, ""},
		{" \t\n", nil, ""},
	} {
		q := newRecallQuery(tc.query)
		if !slices.Equal(q.words, tc.words) || q.phrase != tc.phrase || q.none() != (len(tc.words) == 0) {
			t.Errorf("newRecallQuery(%q) = %q, phrase %q, none %v; want %q, %q", tc.query, q.words, q.phrase, q.none(), tc.words, tc.phrase)
		}
	}
}

// The entries that answer a query are ranked by how many of its words they
// hold, then by how rare those are and whether a title holds them, then by
// holding the query whole, and of equals by the order given. Once an entry
// holds every word, one that holds only common words is left out.
func TestRankRecall(t *testing.T) {
	t.Parallel()
	type entry struct{ title, body string }
	// among pads the entries with ones that answer nothing, so that a word
	// only a few of them hold is rare: a word more than one entry in four
	// holds is common.
	among := func(total int, entries ...entry) []entry {
		for len(entries) < total {
			entries = append(entries, entry{title: "filler"})
		}
		return entries
	}
	mail := []entry{{"m1", "mail"}, {"m2", "mail"}, {"m3", "mail"}}
	for _, tc := range []struct {
		name, query string
		entries     []entry
		want        []string // the titles listed, best first
		omitted     int
	}{
		{"any case, inside a longer word, a title first", "worktree",
			[]entry{{"a", "nothing"}, {"b", "the WORKTREES"}, {"Worktree", ""}}, []string{"Worktree", "b"}, 0},
		{"more words first", "alpha beta gamma",
			among(12, entry{"a", "gamma"}, entry{"b", "alpha beta"}, entry{"c", "alpha beta gamma"}), []string{"c", "b", "a"}, 0},
		{"a rare word outweighs a common one, and no cut without every word", "morning mail",
			append(slices.Clone(mail), entry{"d", "morning"}), []string{"d", "m1", "m2", "m3"}, 0},
		{"every word leads and the common-only ones are left out", "morning mail",
			among(9, append(slices.Clone(mail), entry{"Morning standup", ""}, entry{"both", "mail in the morning"})...),
			[]string{"both", "Morning standup"}, 3},
		{"a title beats a body", "morning mail",
			[]entry{{"a", "the morning mail"}, {"Morning mail", ""}}, []string{"Morning mail", "a"}, 0},
		{"a rare word in a title beats a common one in a title", "morning mail",
			among(9, append(slices.Clone(mail), entry{"mail x", "morning"}, entry{"morning y", "mail"})...),
			[]string{"morning y", "mail x"}, 3},
		{"side by side as typed", "worktree cleanup",
			[]entry{{"a", "cleanup of the worktree"}, {"b", "worktree cleanup"}}, []string{"b", "a"}, 0},
		{"a short word counts in the phrase alone", "ci pipeline",
			[]entry{{"a", "the pipeline"}, {"b", "ci pipeline"}, {"c", "ci"}}, []string{"b", "a"}, 0},
		{"one word cuts nothing, common as it is", "mail", mail, []string{"m1", "m2", "m3"}, 0},
		{"an entry with every word stays, however common they are", "mail deploy",
			[]entry{{"a", "mail deploy"}, {"b", "mail"}, {"c", "deploy"}}, []string{"a"}, 2},
	} {
		ranked, omitted := rankRecall(newRecallQuery(tc.query), tc.entries, func(e entry) (string, string) { return e.title, e.body })
		var got []string
		for _, e := range ranked {
			got = append(got, e.title)
		}
		if !slices.Equal(got, tc.want) || omitted != tc.omitted {
			t.Errorf("%s: recall %q lists %q and leaves out %d, want %q and %d", tc.name, tc.query, got, omitted, tc.want, tc.omitted)
		}
	}
}
