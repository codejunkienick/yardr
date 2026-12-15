package store

import (
	"context"
	"errors"
	"strings"
)

// noTip is the tip a done keeps where it read no commit: the key then says
// the yard looked, which an absent key does not, and the assembly lands no
// commit made after it.
const noTip = "none"

// branchTip is the commit bead id's branch is at in its git depot's checkout,
// which every move that reports a done outcome keeps as the bead's metadata
// tip (withTip): the assembly lands no other (contrib/assembly/merge-local),
// so that what runs on after a verdict, an agent finishing its turn or a
// command it left running, cannot add a commit nobody reviewed. It is noTip
// where there is no such branch or it cannot be read, the latter logged, and
// "" for a bead in no git depot's checkout, which keeps none. It runs git, so
// it is read before the move's write.
func (s *Store) branchTip(ctx context.Context, id string) string {
	b, err := s.GetBead(ctx, id)
	if err != nil || b.Depot == nil {
		return "" // a bead that is not there is the move's to refuse
	}
	d, err := s.GetDepot(ctx, *b.Depot)
	if err == nil && (d.IsDir() || d.Path == "") { // git -C "" would read the yard's own directory
		return ""
	}
	var out []byte
	if err == nil {
		out, err = git(ctx, d.Path, "rev-parse", "--verify", "--quiet", "refs/heads/"+Branch(b.ID))
	}
	if log := s.log.Load(); err != nil && !errors.Is(err, errGitNotFound) && log != nil {
		log.Warn("the tip of a bead's branch was not read", "bead", b.ID, "err", err)
	}
	if err != nil {
		return noTip
	}
	return strings.TrimSpace(string(out))
}

// withTip is pick, a done's, keeping tip as the bead's metadata and on the
// move's event, in the move's own write; "" keeps nothing.
func withTip(pick func(f *Flow, b *beadRow, data map[string]any) (string, error), tip string) func(f *Flow, b *beadRow, data map[string]any) (string, error) {
	return func(f *Flow, b *beadRow, data map[string]any) (string, error) {
		to, err := pick(f, b, data)
		if err != nil || tip == "" {
			return to, err
		}
		if b.Metadata == nil {
			b.Metadata = map[string]any{}
		}
		b.Metadata["tip"], data["tip"] = tip, tip
		return to, nil
	}
}
