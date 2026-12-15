package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// PageRow is one published page as Pages lists it for a boundary viewer, newest first.
type PageRow struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Originator  string    `json:"originator,omitempty"`
	Version     int       `json:"version"`
	PublishedAt time.Time `json:"published_at"`
	Author      string    `json:"author,omitempty"`
	Shared      bool      `json:"shared,omitempty"`
}

// KeptPageNamed classifies handle inside tx as a live page bead, an erased page
// tombstone, or neither (a work bead or an unknown handle).
func KeptPageNamed(tx *bolt.Tx, handle string) (*Bead, bool, error) {
	if handle == "" {
		return nil, false, nil
	}
	var rec erasedPage
	if ok, err := get(tx, bErasedPages, handle, &rec); err != nil || ok {
		return nil, ok, err
	}
	row, err := loadBead(tx, handle)
	if errors.Is(err, ErrNotFound) || err != nil || row.Type != TypePage {
		if errors.Is(err, ErrNotFound) {
			err = nil
		}
		return nil, false, err
	}
	cp := row.Bead
	return &cp, false, nil
}

// keptPageReaderTx enforces the boundary reading legs for a page bead: the
// originator (empty reads as the operator setting), any operator, or any named
// yard user when the page carries page:shared. An empty viewer holds no leg.
func keptPageReaderTx(tx *bolt.Tx, viewer string, b Bead) (bool, error) {
	if viewer == "" || b.Type != TypePage {
		return false, nil
	}
	orig := b.Originator
	if orig == "" {
		var err error
		if orig, err = operatorIn(tx); err != nil {
			return false, err
		}
	}
	if orig != "" && orig == viewer {
		return true, nil
	}
	if ops, err := operatorsIn(tx); err != nil || ops.is(viewer) {
		return err == nil, err
	}
	if slices.Contains(b.Labels, LabelPageShared) {
		_, err := getUser(tx, viewer)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	return false, nil
}

// KeptPageReader reports whether viewer holds a boundary reading leg to bead.
func (s *Store) KeptPageReader(ctx context.Context, viewer string, b Bead) bool {
	var ok bool
	return s.read(func(tx *bolt.Tx) error { var e error; ok, e = keptPageReaderTx(tx, viewer, b); return e }) == nil && ok
}

func keptPageCanSeeTx(tx *bolt.Tx, viewer, handle string) (bool, error) {
	b, erased, err := KeptPageNamed(tx, handle)
	if err != nil || erased || b == nil {
		return err == nil && !erased, err
	}
	return keptPageReaderTx(tx, viewer, *b)
}

// KeptPageCanSee reports whether handle is visible at the boundary to viewer.
func (s *Store) KeptPageCanSee(ctx context.Context, viewer, handle string) (bool, error) {
	var ok bool
	return ok, s.read(func(tx *bolt.Tx) error { var e error; ok, e = keptPageCanSeeTx(tx, viewer, handle); return e })
}

func eventNoteSeq(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case float64:
		return uint64(max(0, n))
	case int:
		return uint64(max(0, n))
	case int64:
		return uint64(max(0, n))
	case json.Number:
		u, _ := n.Int64()
		return uint64(max(0, u))
	}
	return 0
}

func pointerEventOK(tx *bolt.Tx, e Event, canSee func(string) (bool, error)) (bool, error) {
	if e.Kind != "noted" && e.Kind != "note_told" && e.Kind != "note_untold" {
		return true, nil
	}
	seq := eventNoteSeq(e.Data["note"])
	if seq == 0 {
		return true, nil
	}
	u, err := resolve(tx, *e.Bead)
	if errors.Is(err, ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var n Note
	if found, err := get(tx, bNotes, join(u, seqKey(seq)), &n); err != nil || !found || n.Ref == "" {
		return err == nil, err
	}
	return canSee(n.Ref)
}

// KeptPageEventsOK reports, for each event, whether viewer may see it at the
// boundary: dropping page events, tombstoned page events, and pointer-note events
// whose Ref names an unreadable or erased page.
func (s *Store) KeptPageEventsOK(ctx context.Context, viewer string, events []Event) ([]bool, error) {
	out := make([]bool, len(events))
	if len(events) == 0 {
		return out, nil
	}
	return out, s.read(func(tx *bolt.Tx) error {
		cache := map[string]bool{}
		canSee := func(handle string) (bool, error) {
			if ok, seen := cache[handle]; seen {
				return ok, nil
			}
			ok, err := keptPageCanSeeTx(tx, viewer, handle)
			if err == nil {
				cache[handle] = ok
			}
			return ok, err
		}
		for i, e := range events {
			if e.Bead == nil || *e.Bead == "" {
				out[i] = true
				continue
			}
			ok, err := canSee(*e.Bead)
			if err == nil && ok {
				ok, err = pointerEventOK(tx, e, canSee)
			}
			if err != nil {
				return err
			}
			out[i] = ok
		}
		return nil
	})
}

func nonPageAllow(tx *bolt.Tx, bead string) (bool, error) {
	b, _, err := KeptPageNamed(tx, bead)
	return b == nil, err
}

func pageAllow(viewer string) func(*bolt.Tx, string) (bool, error) {
	return func(tx *bolt.Tx, bead string) (bool, error) {
		b, _, err := KeptPageNamed(tx, bead)
		if err != nil || b == nil {
			return false, err
		}
		return keptPageReaderTx(tx, viewer, *b)
	}
}

func (s *Store) scanNoteBlob(hash string, allow func(*bolt.Tx, string) (bool, error)) (*BlobRef, error) {
	if !blobHash.MatchString(hash) {
		return nil, fmt.Errorf("file %q: %w", hash, ErrNotFound)
	}
	var name string
	named := false
	if err := s.read(func(tx *bolt.Tx) error {
		seen := map[string]bool{}
		return each(tx, bNotes, "", func(_ []byte, n *Note) error {
			if named {
				return nil
			}
			if allow != nil {
				ok, cached := seen[n.Bead]
				if !cached {
					var err error
					if ok, err = allow(tx, n.Bead); err != nil {
						return err
					}
					seen[n.Bead] = ok
				}
				if !ok {
					return nil
				}
			}
			for _, f := range n.Files {
				if f.Hash == hash {
					name, named = f.Name, true
					return nil
				}
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}
	if !named {
		return nil, fmt.Errorf("file %s: %w", hash, ErrNotFound)
	}
	ref, err := s.Blob(hash)
	if err == nil {
		ref.Name = name
	}
	return ref, err
}

func (s *Store) scanNoteFileBlob(seq uint64, n int, allow func(*bolt.Tx, string) (bool, error)) (*BlobRef, error) {
	var target *BlobRef
	if err := s.read(func(tx *bolt.Tx) error {
		return each(tx, bNotes, "", func(_ []byte, note *Note) error {
			if note.Seq != seq || n < 1 || n > len(note.Files) {
				return nil
			}
			if allow != nil {
				if ok, err := allow(tx, note.Bead); err != nil || !ok {
					return err
				}
			}
			cp := note.Files[n-1]
			target = &cp
			return nil
		})
	}); err != nil {
		return nil, err
	}
	if target == nil {
		return nil, fmt.Errorf("note %d file %d: %w", seq, n, ErrNotFound)
	}
	ref, err := s.Blob(target.Hash)
	if err == nil {
		ref.Name = target.Name
	}
	return ref, err
}

// KeptPageBlob answers a blob that some page note names, only to a leg-holder.
func (s *Store) KeptPageBlob(ctx context.Context, viewer, hash string) (*BlobRef, error) {
	if viewer == "" {
		return nil, fmt.Errorf("file %s: %w", hash, ErrNotFound)
	}
	return s.scanNoteBlob(hash, pageAllow(viewer))
}

// KeptPageNoteFileBlob answers file n of page note seq, only to a leg-holder.
func (s *Store) KeptPageNoteFileBlob(ctx context.Context, viewer string, seq uint64, n int) (*BlobRef, error) {
	if viewer == "" {
		return nil, fmt.Errorf("note %d file %d: %w", seq, n, ErrNotFound)
	}
	return s.scanNoteFileBlob(seq, n, pageAllow(viewer))
}

// Pages lists the published pages viewer holds a boundary leg to, newest first.
func (s *Store) Pages(ctx context.Context, viewer string) ([]PageRow, error) {
	out := []PageRow{}
	if viewer == "" {
		return out, nil
	}
	if err := s.read(func(tx *bolt.Tx) error {
		return each(tx, bBeads, "", func(_ []byte, row *beadRow) error {
			if row.Type != TypePage {
				return nil
			}
			if ok, err := keptPageReaderTx(tx, viewer, row.Bead); err != nil || !ok {
				return err
			}
			vers, err := pageVersions(tx, row)
			if err != nil {
				return err
			}
			at, author := row.CreatedAt, ""
			if row.CreatedBy != nil {
				author = *row.CreatedBy
			}
			if len(vers) > 0 {
				at, author = vers[len(vers)-1].At, vers[len(vers)-1].Author
			}
			out = append(out, PageRow{
				ID: row.ID, Title: row.Title, Originator: row.Originator, Version: len(vers),
				PublishedAt: at, Author: author, Shared: slices.Contains(row.Labels, LabelPageShared),
			})
			return nil
		})
	}); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b PageRow) int {
		return cmp.Or(b.PublishedAt.Compare(a.PublishedAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}
