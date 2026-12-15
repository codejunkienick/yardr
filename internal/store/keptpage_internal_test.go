package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// TestErasedPageTombstoneAndClosedPageRetention checks what only package-internal
// code can inspect: the erased_pages bucket holds only {id, at} (no title,
// originator, file or note), Prune removes tombstones under DefaultRetention
// with events, and a closed page ages unerased.
func TestErasedPageTombstoneAndClosedPageRetention(t *testing.T) {
	// Sequential: the package's fake clock.
	ctx := context.Background()
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cur := t0
	was := clock
	clock = func() time.Time { return cur }
	t.Cleanup(func() { clock = was })

	s, err := openStore(t, filepath.Join(t.TempDir(), "yard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	ref, err := s.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>secret</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	erased, err := s.PublishPage(ctx, NewPage{Title: "Secret Title", Files: []BlobFile{{Hash: ref.Hash, Name: "s.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.PublishPage(ctx, NewPage{Title: "Closed Report", Files: []BlobFile{{Hash: ref.Hash, Name: "c.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseBead(ctx, closed.Bead.ID, "done", Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.ErasePage(ctx, erased.Bead.ID, "jo"); err != nil {
		t.Fatal(err)
	}

	// Verify tombstone carries only {id, at}.
	seen := 0
	if err := s.read(func(tx *bolt.Tx) error {
		return tx.Bucket(bErasedPages).ForEach(func(k, v []byte) error {
			seen++
			var raw map[string]any
			if err := json.Unmarshal(v, &raw); err != nil {
				return err
			}
			if len(raw) != 2 || raw["id"] != string(k) || raw["at"] == nil {
				t.Errorf("erased_pages[%s] = %v, want only {id, at}", k, raw)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 2 { // handle and UUID
		t.Fatalf("erased_pages count = %d, want 2", seen)
	}

	// Advance past DefaultRetention.Events and Prune: tombstones go, closed page stays.
	cur = t0.Add(DefaultRetention.Events + time.Hour)
	if _, err := s.Prune(ctx, DefaultRetention, "jo"); err != nil {
		t.Fatal(err)
	}
	left := 0
	if err := s.read(func(tx *bolt.Tx) error {
		return tx.Bucket(bErasedPages).ForEach(func(_, _ []byte) error {
			left++
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("erased_pages after retention prune = %d, want 0", left)
	}
	if b, err := s.GetBead(ctx, closed.Bead.ID); err != nil || b.Status != "closed" {
		t.Errorf("closed page after retention prune = %+v, %v; want closed and unerased", b, err)
	}

	held, err := s.PublishPage(ctx, NewPage{Title: "Held", Files: []BlobFile{{Hash: ref.Hash, Name: "held.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	const sessionID = "held-session"
	if err := s.write(func(w *wtx) error {
		row, err := w.loadBead(held.Bead.ID)
		if err != nil {
			return err
		}
		sess := Session{ID: sessionID, Bead: row.UUID, Group: "builders", Stage: StagePage, State: "running", StartedAt: now()}
		if err := putSession(w.Tx, &sess); err != nil {
			return err
		}
		row.Session = &sess.ID
		return w.mintBead(row, "jo")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ErasePage(ctx, held.Bead.ID, "jo"); err == nil || !strings.Contains(err.Error(), sessionID) {
		t.Errorf("ErasePage while session names page = %v, want session %s refusal", err, sessionID)
	}

	// An unread inbox entry can retain later page events after their age
	// cutoff, so their tombstones must stay until those events are removed.
	retained, err := openStore(t, filepath.Join(t.TempDir(), "retained.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = retained.Close(ctx) })
	if err := retained.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := retained.PutCrew(ctx, CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := retained.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "first"}); err != nil {
		t.Fatal(err)
	}
	if err := retained.Mail(ctx, "yardmaster", "unread", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := retained.CrewStopped(ctx, "yardmaster", "restart"); err != nil {
		t.Fatal(err)
	}
	retainedBlob, err := retained.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>retained</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	page, err := retained.PublishPage(ctx, NewPage{Title: "Retained", Files: []BlobFile{{Hash: retainedBlob.Hash, Name: "retained.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := retained.ErasePage(ctx, page.Bead.ID, "jo"); err != nil {
		t.Fatal(err)
	}
	retentionStart := cur
	cur = retentionStart.Add(150 * time.Minute)
	if err := retained.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "second"}); err != nil {
		t.Fatal(err)
	}
	cur = retentionStart.Add(3 * time.Hour)
	keep := Retention{Events: time.Hour, Inbox: 24 * time.Hour}
	if _, err := retained.Prune(ctx, keep, "jo"); err != nil {
		t.Fatal(err)
	}
	count := func(bucket []byte, prefix string) int {
		t.Helper()
		n := 0
		if err := retained.read(func(tx *bolt.Tx) error {
			n = len(keys(tx, bucket, prefix))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(bErasedPages, ""); n != 2 {
		t.Errorf("tombstones with unread retained events = %d, want handle and UUID", n)
	}
	if n := count(bEventsBy, page.Bead.UUID+"\x00"); n == 0 {
		t.Error("the page events were pruned despite the unread inbox entry")
	}
	head, err := retained.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := retained.AckInbox(ctx, "yardmaster", head); err != nil {
		t.Fatal(err)
	}
	if _, err := retained.Prune(ctx, keep, "jo"); err != nil {
		t.Fatal(err)
	}
	if n := count(bEventsBy, page.Bead.UUID+"\x00"); n != 0 {
		t.Errorf("page events after the inbox was read = %d, want none", n)
	}
	if n := count(bErasedPages, ""); n != 0 {
		t.Errorf("tombstones after their events were pruned = %d, want none", n)
	}
}

func TestMigrateKeptPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "yard.db")
	s, err := openStore(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	ref, err := s.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>v1</body></html>"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Real published page: stage page + page-version note.
	pub, err := s.PublishPage(ctx, NewPage{
		Title: "Quarterly report", For: "ada",
		Files: []BlobFile{{Hash: ref.Hash, Name: "report.html"}},
	}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	// 2. Collision case: work bead of type page in stage page with only a plain note (no files).
	inPageStage, err := s.CreateBead(ctx, NewBead{Title: "Draft pricing page", Type: oldTypePage, Stage: StagePage}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddNote(ctx, inPageStage.ID, "plain note without files", "jo"); err != nil {
		t.Fatal(err)
	}
	// 3. Work bead of type page in stage backlog (even carrying a file note).
	inBacklog, err := s.CreateBead(ctx, NewBead{Title: "Landing page", Type: oldTypePage, Stage: "backlog"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddNote(ctx, inBacklog.ID, "mockup attached", "jo", BlobFile{Hash: ref.Hash, Name: "mock.html"}); err != nil {
		t.Fatal(err)
	}
	// 4. Closed work bead of type page in stage backlog.
	closedWork, err := s.CreateBead(ctx, NewBead{Title: "Shipped page", Type: oldTypePage, Stage: "backlog"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseBead(ctx, closedWork.ID, "done", Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}

	// Rewrite the published page and its created event back to schema 37's "page" type.
	if err := s.db.Update(func(tx *bolt.Tx) error {
		row, err := loadBead(tx, pub.Bead.ID)
		if err != nil {
			return err
		}
		row.Type = oldTypePage
		if err := put(tx, bBeads, row.UUID, row); err != nil {
			return err
		}
		var evs []*Event
		if err := each(tx, bEvents, "", func(_ []byte, e *Event) error {
			if e.Bead != nil && *e.Bead == row.UUID && e.Kind == "created" {
				e.Data["type"] = oldTypePage
				evs = append(evs, e)
			}
			return nil
		}); err != nil {
			return err
		}
		for _, e := range evs {
			if err := put(tx, bEvents, seqKey(e.Seq), e); err != nil {
				return err
			}
		}
		return stampSchema(tx, 37)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}

	// Reopen twice: first triggers migration 038, second confirms idempotence.
	for _, pass := range []string{"upgrade", "reopen"} {
		st, err := openStore(t, path)
		if err != nil {
			t.Fatalf("%s: openStore: %v", pass, err)
		}
		gotPub, err := st.GetBead(ctx, pub.Bead.ID)
		if err != nil || gotPub.Type != TypePage || gotPub.Stage != StagePage {
			t.Fatalf("%s: published page = %+v, %v; want type %q stage %q", pass, gotPub, err, TypePage, StagePage)
		}
		if ok, err := st.KeptPageCanSee(ctx, "ada", pub.Bead.ID); err != nil || !ok {
			t.Errorf("%s: ada KeptPageCanSee = %v, %v; want true", pass, ok, err)
		}
		pages, err := st.Pages(ctx, "ada")
		if err != nil || len(pages) != 1 || pages[0].ID != pub.Bead.ID {
			t.Errorf("%s: ada Pages = %+v, %v; want only [%s]", pass, pages, err, pub.Bead.ID)
		}
		// Logged created event keeps the old type word as written.
		evs, err := st.Events(ctx, pub.Bead.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		sawOldCreated := false
		for _, e := range evs {
			if e.Kind == "created" && e.Data["type"] == oldTypePage {
				sawOldCreated = true
			}
		}
		if !sawOldCreated {
			t.Errorf("%s: published page created event did not keep old type %q: %+v", pass, oldTypePage, evs)
		}

		// Work beads stay type "page" and remain work.
		for _, id := range []string{inPageStage.ID, inBacklog.ID, closedWork.ID} {
			got, err := st.GetBead(ctx, id)
			if err != nil || got.Type != oldTypePage {
				t.Errorf("%s: work bead %s = %+v, %v; want type %q", pass, id, got, err, oldTypePage)
			}
		}
		if work, err := st.ListBeads(ctx, BeadFilter{}); err != nil || len(work) != 2 {
			t.Errorf("%s: default work ListBeads = %+v, %v; want 2 open work beads", pass, work, err)
		}
		if ready, err := st.Ready(ctx); err != nil || len(ready) != 2 {
			t.Errorf("%s: Ready = %+v, %v; want 2 open work beads", pass, ready, err)
		}
		if allPage, err := st.ListBeads(ctx, BeadFilter{Type: oldTypePage, All: true}); err != nil || len(allPage) != 3 {
			t.Errorf("%s: ListBeads(type=page, all) = %+v, %v; want 3", pass, allPage, err)
		}
		if pass == "reopen" {
			// The colliding work bead in stage page can still change its type freely.
			taskType := "task"
			if got, err := st.UpdateBead(ctx, inPageStage.ID, BeadPatch{Type: &taskType}, Expect{}, "jo"); err != nil || got.Type != "task" {
				t.Errorf("UpdateBead colliding work bead page->task = %+v, %v", got, err)
			}
		}
		if err := st.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
