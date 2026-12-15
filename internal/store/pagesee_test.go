package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestKeptPageBoundaryLegsBlobsAndEvents(t *testing.T) {
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	store.SetClockForTest(func() time.Time { return at })
	t.Cleanup(func() { store.SetClockForTest(time.Now) })
	st := storetest.Open(t, filepath.Join(t.TempDir(), "yard.db"))
	ctx := context.Background()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(func() error { _, err := st.AddUser(ctx, "op", "op"); return err }())
	must(st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	for _, u := range []string{"ada", "bob"} {
		must(func() error { _, err := st.AddUser(ctx, u, "op"); return err }())
	}

	work, err := st.CreateBead(ctx, store.NewBead{Title: "work bead", Type: "task", For: "ada"}, "ada")
	must(err)

	pageBytes := []byte("<!doctype html><title>Private</title><h1>Private</h1>")
	sharedBytes := []byte("<!doctype html><title>Shared</title><h1>Shared</h1>")
	dualBytes := []byte("<!doctype html><title>Dual</title><h1>Dual</h1>")
	pRef, err := st.PutBlob(ctx, pageBytes)
	must(err)
	sRef, err := st.PutBlob(ctx, sharedBytes)
	must(err)
	dRef, err := st.PutBlob(ctx, dualBytes)
	must(err)

	// Attach dualBytes to the ordinary work bead so it keeps the ordinary NoteBlob rule.
	must(st.AddNote(ctx, work.ID, "ordinary note with page", "ada", store.BlobFile{Hash: dRef.Hash, Name: "dual.html"}))

	priv, err := st.PublishPage(ctx, store.NewPage{
		Title: "Ada private", For: "ada", FromBead: work.ID, Note: "v1 private",
		Files: []store.BlobFile{{Hash: pRef.Hash, Name: "priv.html"}, {Hash: dRef.Hash, Name: "dual.html"}},
	}, "ada")
	must(err)

	// Empty originator reads as the operator setting.
	at = at.Add(time.Second)
	opOwned, err := st.CreateBead(ctx, store.NewBead{Title: "Op default", Type: store.TypePage, Stage: store.StagePage}, "op")
	must(err)
	pub2, err := st.PublishPage(ctx, store.NewPage{
		ID: opOwned.ID, Note: "v1 op",
		Files: []store.BlobFile{{Hash: sRef.Hash, Name: "shared.html"}},
	}, "op")
	must(err)

	// Leg checks before sharing.
	for _, tc := range []struct {
		name   string
		viewer string
		bead   store.Bead
		want   bool
	}{
		{"anonymous on private", "", priv.Bead, false},
		{"originator on private", "ada", priv.Bead, true},
		{"operator on private", "op", priv.Bead, true},
		{"other member on private", "bob", priv.Bead, false},
		{"unknown user on private", "ghost", priv.Bead, false},
		{"operator on empty-originator page", "op", pub2.Bead, true},
		{"member on empty-originator page", "ada", pub2.Bead, false},
		{"non-page bead", "op", *work, false},
	} {
		if got := st.KeptPageReader(ctx, tc.viewer, tc.bead); got != tc.want {
			t.Errorf("KeptPageReader(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Share pub2: named yard users gain a leg, anonymous and unknown users do not.
	sharedBead, err := st.SharePage(ctx, pub2.Bead.ID, true, "op")
	must(err)
	if !st.KeptPageReader(ctx, "bob", *sharedBead) || !st.KeptPageReader(ctx, "ada", *sharedBead) {
		t.Error("named yard users should hold a leg to a shared page")
	}
	if st.KeptPageReader(ctx, "", *sharedBead) || st.KeptPageReader(ctx, "ghost", *sharedBead) {
		t.Error("anonymous or unknown user must not hold a leg to a shared page")
	}

	// Pages list: newest first, filtered per viewer.
	if rows, err := st.Pages(ctx, ""); err != nil || len(rows) != 0 {
		t.Errorf("Pages('') = %+v, %v; want empty", rows, err)
	}
	if rows, err := st.Pages(ctx, "bob"); err != nil || len(rows) != 1 || rows[0].ID != pub2.Bead.ID || !rows[0].Shared {
		t.Errorf("Pages(bob) = %+v, %v; want only shared page", rows, err)
	}
	if rows, err := st.Pages(ctx, "ada"); err != nil || len(rows) != 2 || rows[0].ID != pub2.Bead.ID || rows[1].ID != priv.Bead.ID {
		t.Errorf("Pages(ada) = %+v, %v; want [pub2, priv] newest first", rows, err)
	}

	// Bead view carries page_from and notes[].ref.
	bv, err := st.Bead(ctx, priv.Bead.ID)
	must(err)
	if bv.PageFrom != work.ID || len(bv.Notes) != 1 || bv.Notes[0].Ref != work.ID {
		t.Errorf("Bead(priv) = page_from:%q notes:%+v", bv.PageFrom, bv.Notes)
	}

	// Blob gating: NoteBlob & NoteFileBlob skip page-only blobs, keep dual hashes;
	// KeptPageBlob & KeptPageNoteFileBlob gate by leg; Sandbox* answer all notes.
	if _, err := st.NoteBlob(ctx, pRef.Hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("NoteBlob(page-only) = %v, want ErrNotFound", err)
	}
	if _, err := st.NoteBlob(ctx, dRef.Hash); err != nil {
		t.Errorf("NoteBlob(dual hash) = %v, want nil", err)
	}
	if _, err := st.NoteFileBlob(ctx, priv.Note.Seq, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("NoteFileBlob(page note) = %v, want ErrNotFound", err)
	}
	if _, err := st.KeptPageBlob(ctx, "bob", pRef.Hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("KeptPageBlob(bob, priv) = %v, want ErrNotFound", err)
	}
	if _, err := st.KeptPageBlob(ctx, "", pRef.Hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("KeptPageBlob('', priv) = %v, want ErrNotFound", err)
	}
	if ref, err := st.KeptPageBlob(ctx, "ada", pRef.Hash); err != nil || ref.Name != "priv.html" {
		t.Errorf("KeptPageBlob(ada, priv) = %+v, %v; want priv.html", ref, err)
	}
	if ref, err := st.KeptPageNoteFileBlob(ctx, "ada", priv.Note.Seq, 1); err != nil || ref.Hash != pRef.Hash {
		t.Errorf("KeptPageNoteFileBlob(ada) = %+v, %v", ref, err)
	}
	if _, err := st.KeptPageNoteFileBlob(ctx, "bob", priv.Note.Seq, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("KeptPageNoteFileBlob(bob) = %v, want ErrNotFound", err)
	}
	if ref, err := st.SandboxBlob(ctx, pRef.Hash); err != nil || ref.Hash != pRef.Hash {
		t.Errorf("SandboxBlob(priv) = %+v, %v", ref, err)
	}
	if ref, err := st.SandboxNoteFileBlob(ctx, priv.Note.Seq, 1); err != nil || ref.Hash != pRef.Hash {
		t.Errorf("SandboxNoteFileBlob(priv) = %+v, %v", ref, err)
	}

	// Add a comment on priv (creates a comment pointer note on work), then check event filtering.
	must(st.AddNote(ctx, priv.Bead.ID, "looks sharp", "ada"))
	evs, err := st.EventsSince(ctx, 0, 200)
	must(err)
	bobOK, err := st.KeptPageEventsOK(ctx, "bob", evs)
	must(err)
	adaOK, err := st.KeptPageEventsOK(ctx, "ada", evs)
	must(err)
	workNotes, err := st.Notes(ctx, work.ID)
	must(err)
	ptrSeqs := map[uint64]bool{}
	for _, n := range workNotes {
		if n.Ref == priv.Bead.ID {
			ptrSeqs[n.Seq] = true
		}
	}
	if len(ptrSeqs) != 2 {
		t.Fatalf("expected 2 pointer notes (publish + comment) on work, got %+v", workNotes)
	}
	for i, e := range evs {
		if e.Bead != nil && *e.Bead == priv.Bead.ID {
			if bobOK[i] {
				t.Errorf("bob saw private page event %+v", e)
			}
			if !adaOK[i] {
				t.Errorf("ada missed own private page event %+v", e)
			}
		}
		if e.Bead != nil && *e.Bead == work.ID && e.Kind == "noted" {
			if seq, ok := e.Data["note"].(float64); ok && ptrSeqs[uint64(seq)] {
				if bobOK[i] {
					t.Errorf("bob saw pointer note event %+v", e)
				}
				if !adaOK[i] {
					t.Errorf("ada missed pointer note event %+v", e)
				}
			}
		}
	}

	// Erase priv: tombstone blocks all retained page and pointer events even for originator and operator.
	must(st.ErasePage(ctx, priv.Bead.ID, "ada"))
	evsAfter, err := st.EventsSince(ctx, 0, 200)
	must(err)
	for _, viewer := range []string{"", "ada", "bob", "op"} {
		if ok, err := st.KeptPageCanSee(ctx, viewer, priv.Bead.ID); err != nil || ok {
			t.Errorf("KeptPageCanSee(%q, erased) = %v, %v; want false", viewer, ok, err)
		}
		flags, err := st.KeptPageEventsOK(ctx, viewer, evsAfter)
		must(err)
		for i, e := range evsAfter {
			if e.Bead != nil && (*e.Bead == priv.Bead.ID || *e.Bead == priv.Bead.UUID) && flags[i] {
				t.Errorf("viewer %q saw erased page retained event %+v", viewer, e)
			}
			if e.Bead != nil && *e.Bead == work.ID && e.Kind == "noted" {
				if seq, ok := e.Data["note"].(float64); ok && ptrSeqs[uint64(seq)] && flags[i] {
					t.Errorf("viewer %q saw erased page pointer event %+v", viewer, e)
				}
			}
		}
	}
}
