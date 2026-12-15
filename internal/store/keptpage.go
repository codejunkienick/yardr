package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	StagePage       = "page"
	LabelPageShared = "page:shared"
	MetaPageFrom    = "page_from"
	MaxPageVersions = 100
	// ActErasePage stands here because policy.go is at its size ceiling.
	ActErasePage Action = "erase a page"
)

// bErasedPages keeps id/time tombstones so boundaries can filter erased references.
var bErasedPages = []byte("erased_pages")

func init() {
	allBuckets = append(allBuckets, bErasedPages)
	coreRules[ActErasePage] = packable(mayErasePage)
}

type erasedPage struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

// NewPage is the request to PublishPage; FromNote reuses a note's page blob.
type NewPage struct {
	ID, Title, Body, For, FromBead, Note string
	Files                                []BlobFile
	FromNote                             uint64
	FromFileN                            int
}

// PublishedPage is a page with its new version and the files it keeps.
type PublishedPage struct {
	Bead    Bead
	Version int
	Note    Note
	Files   []BlobRef
}

func isPlainNote(kind string) bool { return kind == "" || kind == NoteNote }

// IsPageVersion reports whether n is a page version (a plain note with files).
func IsPageVersion(n Note) bool { return isPlainNote(n.Kind) && len(n.Files) > 0 }

// pageCreateStage gives a page its one stage because pages have no flow.
func pageCreateStage(typ, stage string, f *Flow) string {
	if typ == TypePage && stage == "" {
		return StagePage
	}
	return or(stage, firstStage(f))
}

func pageVersions(tx *bolt.Tx, row *beadRow) ([]Note, error) {
	var out []Note
	return out, each(tx, bNotes, row.UUID+"\x00", func(_ []byte, n *Note) error {
		if IsPageVersion(*n) {
			n.Bead = row.ID
			out = append(out, *n)
		}
		return nil
	})
}

func checkPageCreate(b Bead, stage string) error {
	if b.Type != TypePage {
		return nil
	}
	if stage != StagePage {
		return fmt.Errorf("a page must be in stage %s, not %s", StagePage, stage)
	}
	return checkPageFields("", b.Labels, b.Metadata)
}

func checkPageUpdate(b *beadRow, p BeadPatch) error {
	// A generic type change would bypass the page's version and edge rules.
	if p.Type != nil && *p.Type != b.Type && (b.Type == TypePage || *p.Type == TypePage) {
		return fmt.Errorf("bead %s: a page's type is fixed", b.ID)
	}
	if b.Type != TypePage {
		return nil
	}
	labels := slices.Concat(p.AddLabels, p.RemoveLabel)
	return checkPageFields("page "+b.ID+": ", labels, p.Metadata)
}

func checkPageFields(prefix string, labels []string, meta map[string]any) error {
	if slices.Contains(labels, LabelPageShared) {
		return fmt.Errorf("%slabel %s is written only by SharePage (yardr page share/unshare)", prefix, LabelPageShared)
	}
	if _, ok := meta[MetaPageFrom]; ok {
		return fmt.Errorf("%smetadata %s is written once at creation by PublishPage", prefix, MetaPageFrom)
	}
	return nil
}

func checkDepNotPage(from, to *beadRow) error {
	for _, r := range []*beadRow{from, to} {
		if r.Type == TypePage {
			return fmt.Errorf("page %s takes no edges", r.ID)
		}
	}
	return nil
}

func (w *wtx) addNotedRef(row *beadRow, text, actor, notify string, files []BlobRef, ref string) (*Note, error) {
	prev := w.noteRef
	w.noteRef = ref
	defer func() { w.noteRef = prev }()
	return w.addNotedNotifySession(row, NoteNote, text, actor, notify, files, "")
}

func (w *wtx) checkPageNote(row *beadRow, kind string, files []BlobRef) error {
	if row.Type != TypePage || !isPlainNote(kind) || len(files) == 0 {
		return nil
	}
	if vers, err := pageVersions(w.Tx, row); err != nil {
		return err
	} else if len(vers) >= MaxPageVersions {
		return fmt.Errorf("page %s holds %d versions, the most it may", row.ID, len(vers))
	}
	return nil
}

// pageCommentPointer lets comments wake a live session on the current or original publisher.
func (w *wtx) pageCommentPointer(row *beadRow, n Note) error {
	if row.Type != TypePage || !isPlainNote(n.Kind) || len(n.Files) > 0 {
		return nil
	}
	vers, err := pageVersions(w.Tx, row)
	if err != nil {
		return err
	}
	targetID, _ := row.Metadata[MetaPageFrom].(string)
	if len(vers) > 0 && vers[len(vers)-1].Ref != "" {
		targetID = vers[len(vers)-1].Ref
	}
	target, err := w.loadBead(targetID)
	if targetID == "" || err != nil || target.UUID == row.UUID || target.Type == TypePage {
		return nil
	}
	notify := ""
	if target.Session != nil {
		notify = *target.Session
	}
	_, err = w.addNotedRef(target, "a comment arrived on a page this bead published", n.Author, notify, nil, row.ID)
	return err
}

func (s *Store) findNote(seq uint64) (*Note, error) {
	var found *Note
	return found, s.read(func(tx *bolt.Tx) error {
		return each(tx, bNotes, "", func(_ []byte, note *Note) error {
			if note.Seq == seq {
				cp := *note
				found = &cp
			}
			return nil
		})
	})
}

func pickPageFile(files []BlobRef, n int, where, verb string) (int, error) {
	at := n
	if at == 0 {
		pages := 0
		for i, f := range files {
			if f.IsPage() {
				pages, at = pages+1, i+1
			}
		}
		if pages == 0 {
			return 0, fmt.Errorf("%s has no page to %s", where, verb)
		} else if pages > 1 {
			return 0, fmt.Errorf("%s has %d pages: say which file with --file-n", where, pages)
		}
	}
	if at < 1 || at > len(files) {
		return 0, fmt.Errorf("%s has no file %d: %w", where, n, ErrNotFound)
	}
	if t := files[at-1]; !t.IsPage() {
		return 0, fmt.Errorf("file %d of %s is %s, not a page", at, where, t.Kind())
	}
	return at, nil
}

// PublishPage keeps page creation, versioning and publish pointers in one write.
func (s *Store) PublishPage(ctx context.Context, req NewPage, actor string) (*PublishedPage, error) {
	files, dfltTitle := req.Files, ""
	if req.FromNote > 0 {
		if len(files) > 0 {
			return nil, fmt.Errorf("give files or --from-note, not both")
		}
		found, err := s.findNote(req.FromNote)
		if err != nil {
			return nil, err
		} else if found == nil {
			return nil, fmt.Errorf("note %d: %w", req.FromNote, ErrNotFound)
		}
		at, err := pickPageFile(found.Files, req.FromFileN, fmt.Sprintf("note %d", req.FromNote), "publish")
		if err != nil {
			return nil, err
		}
		t := found.Files[at-1]
		dfltTitle = or(t.Name, fmt.Sprintf("page from note %d", req.FromNote))
		if t.Framed != nil && t.Framed.Title != "" {
			dfltTitle = t.Framed.Title
		}
		files = []BlobFile{{Hash: t.Hash, Name: t.Name, Framed: t.Framed}}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("a page version needs at least one file")
	}
	refs, err := s.noteFiles(files)
	if err != nil {
		return nil, err
	}
	var out *PublishedPage
	return out, s.writeVia(ctx, func(w *wtx) error {
		author, paneSess, err := paneAuthorSession(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		fromID := req.FromBead
		if paneSess != nil {
			fromID = paneSess.Bead
		}
		var fromRow, row *beadRow
		if r, err := w.loadBead(fromID); fromID != "" && err == nil && r.Type != TypePage {
			fromRow = r
		}
		if req.ID == "" {
			depot := ""
			if fromRow != nil && fromRow.Depot != nil {
				depot = *fromRow.Depot
			}
			nb := NewBead{Title: or(strings.TrimSpace(req.Title), or(dfltTitle, or(refs[0].Name, "page"))),
				Body: req.Body, Type: TypePage, Stage: StagePage, Depot: depot, For: req.For}
			if req.For == "" && paneSess == nil && fromRow != nil {
				orig := fromRow.Originator
				nb.originator = &orig
			}
			if row, err = w.createBead(ctx, nb, author, &beadReads{}, false); err != nil {
				return err
			}
			if fromRow != nil && fromRow.UUID != row.UUID {
				row.Metadata = map[string]any{MetaPageFrom: fromRow.ID}
			}
		} else if req.For != "" {
			return fmt.Errorf("--for sets the originator of a new page and cannot be given with --id")
		} else if row, err = w.loadBead(req.ID); err != nil {
			return err
		} else if row.Type != TypePage {
			return fmt.Errorf("bead %s is a %s, not a page", row.ID, row.Type)
		} else if row.Status == "closed" {
			return fmt.Errorf("page %s is closed: reopen it to publish a new version", row.ID)
		}
		vers, err := pageVersions(w.Tx, row)
		if err != nil {
			return err
		}
		ver, text, ref := len(vers)+1, req.Note, ""
		if strings.TrimSpace(text) == "" {
			text = fmt.Sprintf("version %d", ver)
		}
		if fromRow != nil && fromRow.UUID != row.UUID {
			ref = fromRow.ID
		}
		note, err := w.addNotedRef(row, text, author, "", refs, ref)
		if err != nil {
			return err
		}
		if ref != "" {
			if _, err := w.addNotedRef(fromRow, fmt.Sprintf("published version %d of a page", ver), author, "", nil, row.ID); err != nil {
				return err
			}
		}
		out = &PublishedPage{Bead: row.Bead, Version: ver, Note: *note, Files: refs}
		return w.keepPageRow(row, true)
	})
}

// keepPageRow keeps the preview row a page's own address is served from, named
// as WatchApp names a watch; a name another row holds is refused a publish only.
func (w *wtx) keepPageRow(row *beadRow, publishing bool) error {
	app, old := WatchApp(row.ID), Preview{}
	if row.Type != TypePage {
		return nil
	} else if ok, err := get(w.Tx, bPreviews, app, &old); err != nil || ok && (!publishing || old.Kind == PreviewKindPage && old.Bead == row.ID) {
		return err
	} else if ok {
		return fmt.Errorf("preview %s: a preview of that name is already in the yard (yardr preview list); forget it first if it should go", app)
	}
	return put(w.Tx, bPreviews, app, Preview{App: app, Kind: PreviewKindPage, Bead: row.ID, State: PreviewRunning, ProposedAt: now()})
}

// KeepPageRows makes the rows of pages published before a page had one, for the
// supervisor's first pass; like CheckPreviewTree it is not on the socket.
func (s *Store) KeepPageRows(context.Context) error {
	return s.write(func(w *wtx) error {
		return each(w.Tx, bBeads, "", func(_ []byte, row *beadRow) error { return w.keepPageRow(row, false) })
	})
}

// SharePage is the only write that makes sharing explicit and attributable.
func (s *Store) SharePage(ctx context.Context, id string, shared bool, actor string) (*Bead, error) {
	var out *Bead
	return out, s.writeVia(ctx, func(w *wtx) error {
		author, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		row, err := w.loadBead(id)
		if err != nil {
			return err
		} else if row.Type != TypePage {
			return fmt.Errorf("bead %s is a %s, not a page", row.ID, row.Type)
		}
		old := *row
		if shared && !slices.Contains(row.Labels, LabelPageShared) {
			row.Labels = append(slices.Clone(row.Labels), LabelPageShared)
		} else if !shared {
			row.Labels = slices.DeleteFunc(slices.Clone(row.Labels), func(l string) bool { return l == LabelPageShared })
		}
		if _, err := w.saveBead(&old, row, author); err != nil {
			return err
		}
		out = &row.Bead
		if shared {
			return w.event(row.UUID, "page_shared", author, nil)
		}
		return w.event(row.UUID, "page_unshared", author, nil)
	})
}

func mayErasePage(ctx context.Context, tx *bolt.Tx, actor string, _ Action, obj Object) error {
	resolved, err := paneAuthor(tx, callerOf(ctx), actor)
	if err != nil {
		return err
	}
	orig := obj.Whose
	if orig == "" {
		if orig, err = operatorIn(tx); err != nil {
			return err
		}
	}
	name := orig
	if ops, err := operatorsIn(tx); err != nil {
		return err
	} else if name == "" && ops.none() {
		name = resolved
	}
	return mayStandFor(ctx, tx, name, resolved, func(ops operators) string {
		if orig != "" && !ops.is(orig) {
			return "erasing page " + obj.Name + " is " + orig + "'s or " + ops.whose()
		}
		return "erasing page " + obj.Name + " is " + ops.whose()
	})
}

func (w *wtx) deleteBeadRecords(row *beadRow) (int, error) {
	noteKeys := keys(w.Tx, bNotes, row.UUID+"\x00")
	for _, b := range [][]byte{bNotes, bAskCopies} {
		for _, k := range keys(w.Tx, b, row.UUID+"\x00") {
			if err := w.Bucket(b).Delete([]byte(k)); err != nil {
				return 0, err
			}
		}
	}
	links, err := beadLinks(w.Tx, row.UUID)
	for i := range links {
		if err == nil {
			err = w.dropLink(&links[i])
		}
	}
	for _, d := range [][2][]byte{{bBeadOpen, []byte(row.UUID)}, {bHandles, []byte(row.ID)}, {bBeads, []byte(row.UUID)}} {
		if err == nil {
			err = w.Bucket(d[0]).Delete(d[1])
		}
	}
	return len(noteKeys), err
}

// ErasePage leaves boundary tombstones after deleting a page and its notes.
func (s *Store) ErasePage(ctx context.Context, id, actor string) error {
	err := s.write(func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		row, err := w.loadBead(id)
		if err != nil {
			return err
		} else if row.Type != TypePage {
			return fmt.Errorf("bead %s is a %s, not a page: only pages may be erased", row.ID, row.Type)
		}
		if err := w.may(ctx, resolved, ActErasePage, Object{Kind: KindBead, Name: row.ID, Whose: row.Originator}); err != nil {
			return err
		}
		if row.Session != nil {
			return fmt.Errorf("page %s is named by session %s", row.ID, *row.Session)
		} else if sk := keys(w.Tx, bSessBead, row.UUID+"\x00"); len(sk) > 0 {
			return fmt.Errorf("page %s is named by session %s", row.ID, sk[0][len(row.UUID)+1+stampLen:])
		}
		if _, err := w.deleteBeadRecords(row); err != nil {
			return err
		}
		at := now()
		for _, key := range dedupe([]string{row.ID, row.UUID}) {
			if err := put(w.Tx, bErasedPages, key, erasedPage{ID: key, At: at}); err != nil {
				return err
			}
		}
		// Its row goes with it, and the edge then drops the page's host.
		app, p := WatchApp(row.ID), Preview{}
		if _, err := get(w.Tx, bPreviews, app, &p); err != nil || p.Kind != PreviewKindPage || p.Bead != row.ID {
			return err
		}
		return w.Bucket(bPreviews).Delete([]byte(app))
	})
	if err == nil {
		s.asksCache.clear()
		s.waitsCache.clear()
	}
	return err
}

func (s *Store) pruneErasedPages(cutoff time.Time) error {
	return s.write(func(w *wtx) error {
		heldAt, expired := map[int64]bool{}, map[int64][]string{}
		if err := each(w.Tx, bErasedPages, "", func(k []byte, rec *erasedPage) error {
			if rec.At.Before(cutoff) {
				at := rec.At.UnixNano()
				expired[at] = append(expired[at], string(k))
				if isUUID(rec.ID) && len(keys(w.Tx, bEventsBy, rec.ID+"\x00")) > 0 {
					heldAt[at] = true
				}
			}
			return nil
		}); err != nil {
			return err
		}
		// Paired IDs share an erase time, so retained page events keep both.
		for at, ids := range expired {
			if heldAt[at] {
				continue
			}
			for _, id := range ids {
				if err := w.Bucket(bErasedPages).Delete([]byte(id)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
