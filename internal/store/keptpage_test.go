package store_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func putHTML(t *testing.T, api store.API, ctx context.Context, body string) *store.BlobRef {
	t.Helper()
	ref, err := api.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>"+body+"</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestKeptPageNotReadyNotRoutedAndVersioning(t *testing.T) {
	t.Parallel()
	api := storetest.New(t)
	ctx := context.Background()
	if err := api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 5}, "jo"); err != nil {
		t.Fatal(err)
	}
	anyOrig := store.OriginatorAny
	if _, err := api.AddRoute(ctx, store.Route{Stage: store.StagePage, Group: "builders", Originator: &anyOrig}, "jo"); err != nil {
		t.Fatal(err)
	}

	b1 := putHTML(t, api, ctx, "v1")
	b2 := putHTML(t, api, ctx, "v2")
	pub1, err := api.PublishPage(ctx, store.NewPage{
		Title: "Quarterly report", For: "ada",
		Files: []store.BlobFile{{Hash: b1.Hash, Name: "report.html"}},
	}, "jo")
	if err != nil {
		t.Fatalf("publish v1: %v", err)
	}
	if pub1.Version != 1 || pub1.Bead.Type != store.TypePage || pub1.Bead.Stage != store.StagePage || pub1.Bead.Originator != "ada" {
		t.Fatalf("pub1 = %+v", pub1)
	}
	if pub1.Note.Text != "version 1" {
		t.Errorf("default note = %q, want version 1", pub1.Note.Text)
	}

	// Never ready, never dispatchable, never claimable, absent from default work list.
	if ready, err := api.Ready(ctx); err != nil || len(ready) != 0 {
		t.Errorf("Ready = %+v, %v; want empty", ready, err)
	}
	if disp, err := api.Dispatchable(ctx); err != nil || len(disp) != 0 {
		t.Errorf("Dispatchable = %+v, %v; want empty", disp, err)
	}
	if _, err := api.Claim(ctx, pub1.Bead.ID, "builders", store.StagePage, "yard"); !errors.Is(err, store.ErrTaken) {
		t.Errorf("Claim on page = %v, want ErrTaken", err)
	}
	if work, err := api.ListBeads(ctx, store.BeadFilter{}); err != nil || len(work) != 0 {
		t.Errorf("default ListBeads = %+v, %v; want empty", work, err)
	}
	if pages, err := api.ListBeads(ctx, store.BeadFilter{Type: store.TypePage}); err != nil || len(pages) != 1 {
		t.Errorf("ListBeads(TypePage) = %+v, %v; want 1", pages, err)
	}

	// A fileless note and an ask with files do not mint versions.
	if err := api.AddNote(ctx, pub1.Bead.ID, "looks good", "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddAsk(ctx, pub1.Bead.ID, store.Ask{
		To: "ada", Question: "keep this?", Context: []string{"line 1", "line 2"},
		Files: []store.BlobRef{*b1},
	}, "jo"); err != nil {
		t.Fatal(err)
	}
	pub2, err := api.PublishPage(ctx, store.NewPage{
		ID: pub1.Bead.ID, Note: "with numbers",
		Files: []store.BlobFile{{Hash: b2.Hash, Name: "report.html"}},
	}, "jo")
	if err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	if pub2.Bead.ID != pub1.Bead.ID || pub2.Version != 2 {
		t.Errorf("pub2 = id %s v%d, want %s v2", pub2.Bead.ID, pub2.Version, pub1.Bead.ID)
	}
	notes, err := api.Notes(ctx, pub1.Bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	verCount := 0
	for _, n := range notes {
		if store.IsPageVersion(n) {
			verCount++
		}
	}
	if verCount != 2 {
		t.Errorf("versions = %d, want 2 (notes=%d)", verCount, len(notes))
	}

	// Over-size file or 65th file refuses the whole version.
	if err := api.SetSetting(ctx, store.BlobMaxSetting, "128", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutBlob(ctx, []byte(strings.Repeat("x", 200))); err == nil {
		t.Error("PutBlob over blob_max_bytes succeeded, want refusal")
	}
	tooMany := make([]store.BlobFile, store.MaxNoteFiles+1)
	for i := range tooMany {
		tooMany[i] = store.BlobFile{Hash: b1.Hash, Name: "a.html"}
	}
	if _, err := api.PublishPage(ctx, store.NewPage{ID: pub1.Bead.ID, Files: tooMany}, "jo"); err == nil ||
		!strings.Contains(err.Error(), "at most 64") {
		t.Errorf("65 files publish = %v, want max-files refusal", err)
	}
	if notesAfter, err := api.Notes(ctx, pub1.Bead.ID); err != nil || len(notesAfter) != len(notes) {
		t.Errorf("refused 65-file version changed notes: %d -> %d", len(notes), len(notesAfter))
	}
}

func TestKeptPageVersionCap100(t *testing.T) {
	t.Parallel()
	api := storetest.New(t)
	ctx := context.Background()
	ref := putHTML(t, api, ctx, "cap")
	pub, err := api.PublishPage(ctx, store.NewPage{Title: "Capped", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	for v := 2; v <= store.MaxPageVersions; v++ {
		got, err := api.PublishPage(ctx, store.NewPage{ID: pub.Bead.ID, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
		if err != nil || got.Version != v {
			t.Fatalf("version %d: %+v, %v", v, got, err)
		}
	}
	want := "page " + pub.Bead.ID + " holds 100 versions, the most it may"
	if _, err := api.PublishPage(ctx, store.NewPage{ID: pub.Bead.ID, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo"); err == nil ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("101st PublishPage = %v, want %q", err, want)
	}
	if _, err := api.AddNotedAs(ctx, pub.Bead.ID, "sneak v101", "jo", "", store.BlobFile{Hash: ref.Hash, Name: "p.html"}); err == nil ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("101st AddNotedAs with file = %v, want %q", err, want)
	}
	if err := api.AddNote(ctx, pub.Bead.ID, "sneak v101 via AddNote", "jo", store.BlobFile{Hash: ref.Hash, Name: "p.html"}); err == nil ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("101st AddNote with file = %v, want %q", err, want)
	}
	// A comment (fileless plain note) still stands on a full page.
	if err := api.AddNote(ctx, pub.Bead.ID, "comment on full page", "jo"); err != nil {
		t.Errorf("comment on full page = %v, want nil", err)
	}
}

func TestKeptPageShareAndGenericGuards(t *testing.T) {
	t.Parallel()
	api := storetest.New(t)
	ctx := context.Background()
	ref := putHTML(t, api, ctx, "share")
	plainPage, err := api.CreateBead(ctx, store.NewBead{Title: "empty page", Type: store.TypePage}, "jo")
	if err != nil || plainPage.Stage != store.StagePage {
		t.Fatalf("CreateBead page with no stage = %+v, %v; want stage %q", plainPage, err, store.StagePage)
	}
	if _, err := api.CreateBead(ctx, store.NewBead{Title: "wrong stage", Type: store.TypePage, Stage: "new"}, "jo"); err == nil || !strings.Contains(err.Error(), "must be in stage page") {
		t.Errorf("CreateBead page at stage new = %v, want page-stage refusal", err)
	}

	// Generic CreateBead refuses page:shared and page_from on a page.
	if _, err := api.CreateBead(ctx, store.NewBead{Title: "bad", Type: store.TypePage, Stage: store.StagePage, Labels: []string{store.LabelPageShared}}, "jo"); err == nil {
		t.Error("CreateBead with page:shared succeeded, want refusal")
	}
	if _, err := api.CreateBead(ctx, store.NewBead{Title: "bad", Type: store.TypePage, Stage: store.StagePage, Metadata: map[string]any{store.MetaPageFrom: "yd-1"}}, "jo"); err == nil {
		t.Error("CreateBead with page_from succeeded, want refusal")
	}

	pub, err := api.PublishPage(ctx, store.NewPage{Title: "Shared", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	// Generic UpdateBead refuses page:shared (add or remove) and page_from.
	if _, err := api.UpdateBead(ctx, pub.Bead.ID, store.BeadPatch{AddLabels: []string{store.LabelPageShared}}, store.Expect{}, "jo"); err == nil {
		t.Error("UpdateBead adding page:shared succeeded, want refusal")
	}
	if _, err := api.UpdateBead(ctx, pub.Bead.ID, store.BeadPatch{Metadata: map[string]any{store.MetaPageFrom: "yd-9"}}, store.Expect{}, "jo"); err == nil {
		t.Error("UpdateBead setting page_from succeeded, want refusal")
	}
	work, err := api.CreateBead(ctx, store.NewBead{Title: "work"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	pageType := store.TypePage
	if _, err := api.UpdateBead(ctx, work.ID, store.BeadPatch{Type: &pageType}, store.Expect{}, "jo"); err == nil || !strings.Contains(err.Error(), "page's type is fixed") {
		t.Errorf("UpdateBead changing work into page = %v, want refusal", err)
	}
	workType := "task"
	if _, err := api.UpdateBead(ctx, pub.Bead.ID, store.BeadPatch{Type: &workType}, store.Expect{}, "jo"); err == nil || !strings.Contains(err.Error(), "page's type is fixed") {
		t.Errorf("UpdateBead changing page into work = %v, want refusal", err)
	}

	// SharePage adds and clears the label and records who did.
	shared, err := api.SharePage(ctx, pub.Bead.ID, true, "ada")
	if err != nil || !slices.Contains(shared.Labels, store.LabelPageShared) {
		t.Fatalf("SharePage(true) = %+v, %v", shared, err)
	}
	if _, err := api.UpdateBead(ctx, pub.Bead.ID, store.BeadPatch{RemoveLabel: []string{store.LabelPageShared}}, store.Expect{}, "jo"); err == nil {
		t.Error("UpdateBead removing page:shared succeeded, want refusal")
	}
	unshared, err := api.SharePage(ctx, pub.Bead.ID, false, "sam")
	if err != nil || slices.Contains(unshared.Labels, store.LabelPageShared) {
		t.Fatalf("SharePage(false) = %+v, %v", unshared, err)
	}
	evs, err := api.Events(ctx, pub.Bead.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawShare, sawUnshare bool
	for _, e := range evs {
		if e.Kind == "page_shared" && e.Actor == "ada" {
			sawShare = true
		}
		if e.Kind == "page_unshared" && e.Actor == "sam" {
			sawUnshare = true
		}
	}
	if !sawShare || !sawUnshare {
		t.Errorf("events missing share/unshare attribution: share=%v unshare=%v", sawShare, sawUnshare)
	}
}

func TestKeptPageNoEdges(t *testing.T) {
	t.Parallel()
	api := storetest.New(t)
	ctx := context.Background()
	ref := putHTML(t, api, ctx, "edges")
	work, err := api.CreateBead(ctx, store.NewBead{Title: "work"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := api.PublishPage(ctx, store.NewPage{Title: "Page", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	want := "page " + pub.Bead.ID + " takes no edges"
	if err := api.AddDep(ctx, work.ID, pub.Bead.ID, store.DepBlocks, "", "", "jo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("AddDep work->page = %v, want %q", err, want)
	}
	if err := api.AddDep(ctx, pub.Bead.ID, work.ID, store.DepBlocks, "", "", "jo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("AddDep page->work = %v, want %q", err, want)
	}
	if _, err := api.CreateBead(ctx, store.NewBead{Title: "child", DiscoveredFrom: pub.Bead.ID}, "jo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("CreateBead discovered-from page = %v, want %q", err, want)
	}
	if _, err := api.CreateBead(ctx, store.NewBead{Title: "child", BlockedBy: []string{pub.Bead.ID}}, "jo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("CreateBead blocked-by page = %v, want %q", err, want)
	}
	if _, err := api.FoldBeads(ctx, []string{work.ID, pub.Bead.ID}, store.FoldOptions{Title: "folded", To: "new"}, "jo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("FoldBeads with page = %v, want %q", err, want)
	}
}

func TestKeptPagePublishAndCommentPointers(t *testing.T) {
	t.Parallel()
	api := storetest.New(t)
	ctx := context.Background()
	if err := api.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 5}, "jo"); err != nil {
		t.Fatal(err)
	}
	b1, err := api.CreateBead(ctx, store.NewBead{Title: "first maker"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	b2, err := api.CreateBead(ctx, store.NewBead{Title: "second maker"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	sess1, err := api.Claim(ctx, b1.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	sess2, err := api.Claim(ctx, b2.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	ref := putHTML(t, api, ctx, "hello")

	// Version 1 from b1: sets page_from=b1, version Ref=b1, publish pointer on b1.
	pub1, err := api.PublishPage(ctx, store.NewPage{
		Title: "Secret Title", FromBead: b1.ID,
		Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}},
	}, "builder-1")
	if err != nil {
		t.Fatal(err)
	}
	if pub1.Bead.Metadata[store.MetaPageFrom] != b1.ID {
		t.Errorf("page_from = %v, want %s", pub1.Bead.Metadata[store.MetaPageFrom], b1.ID)
	}
	if pub1.Note.Ref != b1.ID {
		t.Errorf("v1 Note.Ref = %q, want %s", pub1.Note.Ref, b1.ID)
	}
	b1Notes, err := api.Notes(ctx, b1.ID)
	if err != nil || len(b1Notes) != 1 || b1Notes[0].Text != "published version 1 of a page" || b1Notes[0].Ref != pub1.Bead.ID || strings.Contains(b1Notes[0].Text, "Secret Title") {
		t.Fatalf("b1 publish pointer = %+v, %v", b1Notes, err)
	}

	// Comment while v1 is newest wakes b1's live session once with no comment words and no title.
	if err := api.AddNote(ctx, pub1.Bead.ID, "private feedback words", "ada"); err != nil {
		t.Fatal(err)
	}
	b1Notes, _ = api.Notes(ctx, b1.ID)
	if len(b1Notes) != 2 || b1Notes[1].Text != "a comment arrived on a page this bead published" ||
		b1Notes[1].Ref != pub1.Bead.ID || b1Notes[1].Notify != sess1.ID ||
		strings.Contains(b1Notes[1].Text, "private feedback") || strings.Contains(b1Notes[1].Text, "Secret Title") {
		t.Fatalf("b1 comment pointer = %+v", b1Notes)
	}

	// Version 2 from b2: keeps page_from=b1, sets v2 Ref=b2, comment now wakes b2.
	pub2, err := api.PublishPage(ctx, store.NewPage{
		ID: pub1.Bead.ID, FromBead: b2.ID,
		Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}},
	}, "builder-2")
	if err != nil {
		t.Fatal(err)
	}
	if pub2.Bead.Metadata[store.MetaPageFrom] != b1.ID || pub2.Note.Ref != b2.ID {
		t.Fatalf("v2 metadata=%v ref=%q", pub2.Bead.Metadata, pub2.Note.Ref)
	}
	if err := api.AddNote(ctx, pub1.Bead.ID, "feedback on v2", "ada"); err != nil {
		t.Fatal(err)
	}
	b2Notes, _ := api.Notes(ctx, b2.ID)
	if len(b2Notes) != 2 || b2Notes[0].Text != "published version 2 of a page" || b2Notes[0].Ref != pub1.Bead.ID ||
		b2Notes[1].Text != "a comment arrived on a page this bead published" || b2Notes[1].Ref != pub1.Bead.ID || b2Notes[1].Notify != sess2.ID {
		t.Fatalf("b2 notes = %+v", b2Notes)
	}

	// Version 3 from a bare terminal (no bead): comment falls back to page_from (b1).
	if _, err := api.PublishPage(ctx, store.NewPage{
		ID: pub1.Bead.ID, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}},
	}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.EndSession(ctx, sess1.ID, "died", "finished"); err != nil {
		t.Fatal(err)
	}
	// b1 now has no live session: pointer still stands with Notify == "".
	if err := api.AddNote(ctx, pub1.Bead.ID, "feedback on v3", "ada"); err != nil {
		t.Fatal(err)
	}
	b1Notes, _ = api.Notes(ctx, b1.ID)
	if len(b1Notes) != 3 || b1Notes[2].Notify != "" || b1Notes[2].Ref != pub1.Bead.ID {
		t.Fatalf("b1 fallback comment pointer without live session = %+v", b1Notes)
	}

	// Standalone page (no bead, no page_from): comment stands, nothing wakes.
	bare, err := api.PublishPage(ctx, store.NewPage{Title: "Bare", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := api.AddNote(ctx, bare.Bead.ID, "standalone comment", "ada"); err != nil {
		t.Fatalf("comment on standalone page: %v", err)
	}
}

func TestKeptPageEraseAndFromNote(t *testing.T) {
	t.Parallel()
	api, s := storetest.NewOwned(t)
	ctx := context.Background()
	if err := api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bob"} {
		if _, err := api.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := api.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 5}, "jo"); err != nil {
		t.Fatal(err)
	}

	// Publish from a bead with one unique blob and one blob shared with another note.
	maker, err := api.CreateBead(ctx, store.NewBead{Title: "maker"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	uniq := putHTML(t, api, ctx, "only on page")
	shared := putHTML(t, api, ctx, "on note and page")
	noteOnMaker, err := api.AddNotedAs(ctx, maker.ID, "a note with page", "jo", "", store.BlobFile{Hash: shared.Hash, Name: "shared.html"})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := api.PublishPage(ctx, store.NewPage{
		Title: "Ada's page", For: "ada", FromBead: maker.ID,
		Files: []store.BlobFile{{Hash: uniq.Hash, Name: "u.html"}, {Hash: shared.Hash, Name: "shared.html"}},
	}, "jo")
	if err != nil {
		t.Fatal(err)
	}

	// The publish kept the page's preview row, which runs nothing and is
	// not stopped: erasing the page is what takes it down.
	app := store.WatchApp(pub.Bead.ID)
	row, err := api.GetPreview(ctx, app)
	if err != nil || row.Kind != store.PreviewKindPage || row.Bead != pub.Bead.ID || row.State != store.PreviewRunning || row.Port != 0 {
		t.Fatalf("the published page's row = %+v, %v", row, err)
	}
	if _, err := api.PreviewStop(ctx, app, "jo"); err == nil || !strings.Contains(err.Error(), "yardr page delete "+pub.Bead.ID) {
		t.Errorf("stop of a page's row = %v, want a refusal that names page delete", err)
	}

	// Non-originator non-operator (bob) is refused erasure.
	if err := api.ErasePage(ctx, pub.Bead.ID, "bob"); err == nil {
		t.Error("bob erased ada's page, want refusal")
	}
	// Non-page bead is refused erasure.
	if err := api.ErasePage(ctx, maker.ID, "jo"); err == nil {
		t.Error("ErasePage on work bead succeeded, want refusal")
	}

	// Originator (ada) erases her own page.
	if err := api.ErasePage(ctx, pub.Bead.ID, "ada"); err != nil {
		t.Fatalf("ada ErasePage: %v", err)
	}
	if _, err := api.GetBead(ctx, pub.Bead.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetBead after erase = %v, want ErrNotFound", err)
	}
	if row, err := api.GetPreview(ctx, app); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the erased page's row = %+v, %v, want it forgotten", row, err)
	}
	// Pointer note on maker stays as a tombstone.
	makerNotes, err := api.Notes(ctx, maker.ID)
	if err != nil || !slices.ContainsFunc(makerNotes, func(n store.Note) bool { return n.Ref == pub.Bead.ID }) {
		t.Errorf("publish pointer on maker did not stay after erase: %+v, %v", makerNotes, err)
	}

	// Blobs are left to pruneBlobs: uniq goes once past BlobGrace, shared stays.
	old := time.Now().Add(-2 * store.BlobGrace)
	for _, h := range []string{uniq.Hash, shared.Hash} {
		if err := os.Chtimes(s.BlobPath(h), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := api.Prune(ctx, store.Retention{}, "jo"); err != nil || res.Blobs != 1 {
		t.Errorf("Prune blobs = %+v, %v; want 1 reclaimed", res, err)
	}
	if _, err := s.Blob(uniq.Hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("erased-only blob still present: %v", err)
	}
	if _, err := s.Blob(shared.Hash); err != nil {
		t.Errorf("shared blob was reclaimed: %v", err)
	}

	// Operator (jo) can erase another user's page, and a page with empty originator.
	pub2, err := api.PublishPage(ctx, store.NewPage{FromNote: noteOnMaker.Seq, For: "ada"}, "jo")
	if err != nil {
		t.Fatalf("PublishPage --from-note: %v", err)
	}
	if pub2.Files[0].Hash != shared.Hash {
		t.Errorf("--from-note hash = %s, want %s", pub2.Files[0].Hash, shared.Hash)
	}
	// The source note's page is untouched and still replaceable.
	fresh := putHTML(t, api, ctx, "replaced on note")
	if _, err := api.ReplaceNotePage(ctx, maker.ID, noteOnMaker.Seq, 0, store.BlobFile{Hash: fresh.Hash, Name: "shared.html"}, "jo"); err != nil {
		t.Errorf("ReplaceNotePage on source note after --from-note: %v", err)
	}
	if err := api.ErasePage(ctx, pub2.Bead.ID, "jo"); err != nil {
		t.Fatalf("operator ErasePage on ada's page: %v", err)
	}
	// Empty originator reads as operator: non-operator refused, operator succeeds.
	emptyOrig, err := api.PublishPage(ctx, store.NewPage{Title: "Op page", Files: []store.BlobFile{{Hash: shared.Hash, Name: "op.html"}}}, "some-agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := api.ErasePage(ctx, emptyOrig.Bead.ID, "bob"); err == nil {
		t.Error("bob erased operator's page, want refusal")
	}
	if err := api.ErasePage(ctx, emptyOrig.Bead.ID, "jo"); err != nil {
		t.Fatalf("operator ErasePage on operator page: %v", err)
	}
}

func TestDepotFlowTypePageIsWork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		".yardr/flows/default.flow":   "new -> done\ndone terminal\n",
		".yardr/flows/type/page.flow": "backlog -> page\npage -> done\ndone terminal\n",
	})
	api := storetest.New(t)
	ctx := context.Background()
	if err := api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 5}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.AddRoute(ctx, store.Route{Stage: "backlog", Group: "builders"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := api.PutDepot(ctx, store.Depot{Name: "site", Path: dir, Kind: store.DepotDir}, "jo"); err != nil {
		t.Fatal(err)
	}

	// Filing a bead of type "page" lands in the depot's type/page flow first stage.
	b, err := api.CreateBead(ctx, store.NewBead{Title: "Pricing page", Depot: "site", Type: "page"}, "jo")
	if err != nil {
		t.Fatalf("CreateBead type=page: %v", err)
	}
	if b.Type != "page" || b.Stage != "backlog" {
		t.Fatalf("bead = type %q stage %q, want page/backlog", b.Type, b.Stage)
	}
	if name, src := governing(t, api, b.ID); name != "type/page" || src != "repo (directory), type page" {
		t.Fatalf("governing = %s (%s), want type/page", name, src)
	}

	// Counts as work: listed, ready, dispatchable, and absent from Pages.
	if work, err := api.ListBeads(ctx, store.BeadFilter{}); err != nil || len(work) != 1 || work[0].ID != b.ID {
		t.Errorf("default ListBeads = %+v, %v; want [%s]", work, err, b.ID)
	}
	if ready, err := api.Ready(ctx); err != nil || len(ready) != 1 || ready[0].ID != b.ID {
		t.Errorf("Ready = %+v, %v; want [%s]", ready, err, b.ID)
	}
	if disp, err := api.Dispatchable(ctx); err != nil || len(disp) != 1 || disp[0].Bead != b.ID {
		t.Errorf("Dispatchable = %+v, %v; want [%s]", disp, err, b.ID)
	}
	if pages, err := api.Pages(ctx, "jo"); err != nil || len(pages) != 0 {
		t.Errorf("Pages = %+v, %v; want empty", pages, err)
	}

	// Its type can be changed away and back, unlike a published kept-page.
	taskType, pageType := "task", "page"
	if got, err := api.UpdateBead(ctx, b.ID, store.BeadPatch{Type: &taskType}, store.Expect{}, "jo"); err != nil || got.Type != "task" {
		t.Fatalf("UpdateBead page->task = %+v, %v", got, err)
	}
	if got, err := api.UpdateBead(ctx, b.ID, store.BeadPatch{Type: &pageType}, store.Expect{}, "jo"); err != nil || got.Type != "page" {
		t.Fatalf("UpdateBead task->page = %+v, %v", got, err)
	}
}

// The pages that stood before a page had a row get one from the supervisor's
// pass, which goes past a name another preview holds to the rest.
func TestKeepPageRowsGivesStandingPagesTheirRows(t *testing.T) {
	t.Parallel()
	api, s := storetest.NewOwned(t)
	ctx := context.Background()
	ref := putHTML(t, api, ctx, "old")
	file := store.BlobFile{Hash: ref.Hash, Name: "p.html"}
	// A bead and its version alone is what a publish left before.
	var ids []string
	for _, title := range []string{"held", "free"} {
		b, err := api.CreateBead(ctx, store.NewBead{Title: title, Type: store.TypePage, Stage: store.StagePage}, "jo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := api.AddNotedAs(ctx, b.ID, "version 1", "jo", "", file); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	held, free := store.WatchApp(ids[0]), store.WatchApp(ids[1])
	if _, err := api.ProposePreview(ctx, store.NewPreview{App: held, Command: "serve", Dir: t.TempDir(), Port: 8080}, "jo"); err != nil {
		t.Fatal(err)
	}
	for range 2 { // every server start runs the pass again
		if err := s.KeepPageRows(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if row, err := api.GetPreview(ctx, free); err != nil || row.Kind != store.PreviewKindPage || row.Bead != ids[1] {
		t.Errorf("the standing page's row = %+v, %v", row, err)
	}
	if row, err := api.GetPreview(ctx, held); err != nil || row.Kind != "" || row.State != store.PreviewPending {
		t.Errorf("the app preview that holds a page's name = %+v, %v, want it left as it was", row, err)
	}
	// A publish is refused that name, as a watch is.
	if _, err := api.PublishPage(ctx, store.NewPage{ID: ids[0], Files: []store.BlobFile{file}}, "jo"); err == nil || !strings.Contains(err.Error(), "already in the yard") {
		t.Errorf("publish under an app preview's name = %v", err)
	}
}
