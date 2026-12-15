package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

func TestKeptPageCLILifecycleAndJSON(t *testing.T) {
	a, s := pageYard(t)
	t.Chdir(t.TempDir())
	ctx := context.Background()
	if _, err := a.st.AddUser(ctx, "ada", "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.SetSetting(ctx, store.WebAddrSetting, "127.0.0.1:9123", "me"); err != nil {
		t.Fatal(err)
	}
	a.installFrame(t, "webbrand", brandFrame("Classes: .web"), "web")

	dir := t.TempDir()
	htmlFile := filepath.Join(dir, "report.html")
	if err := os.WriteFile(htmlFile, []byte("<!DOCTYPE html><html><body><h1>V1</h1></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	fragFile := filepath.Join(dir, "frag.html")
	if err := os.WriteFile(fragFile, []byte("<p>dressed fragment</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	extraFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(extraFile, []byte("plain attachment"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Publish version 1 from a bead session in depot web.
	maker, err := a.st.CreateBead(ctx, store.NewBead{Title: "maker work", Depot: "web"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	a.env["YARDR_BEAD"] = maker.ID
	out, err := run(t, a.pageCmd(), "publish", htmlFile, "--file", extraFile, "--title", "Sept report", "--note", "first draft", "--for", "ada")
	if err != nil {
		t.Fatalf("page publish v1: %v\n%s", err, out)
	}
	if !strings.Contains(out, ", version 1: http://127.0.0.1:9123/pages/") {
		t.Fatalf("unexpected publish output: %s", out)
	}
	id := strings.TrimSuffix(strings.Fields(out)[1], ",")
	// The publish gave the page a preview row, listed by its kind with no
	// commit or port.
	row := regexp.MustCompile(`(?m)^` + store.WatchApp(id) + `\s+running\s+-\s+-\s+-\s+page\s+-$`)
	if list, err := run(t, a.previewCmd(), "list"); err != nil || !row.MatchString(list) {
		t.Errorf("preview list after a publish = %v\n%s", err, list)
	}

	// Publish version 2 with --page --title (dressed in depot web's frame) and --json.
	a.json = true
	jout, err := run(t, a.pageCmd(), "publish", "--id", id, "--page", fragFile, "--title", "Sept report v2", "--note", "dressed")
	a.json = false
	if err != nil {
		t.Fatalf("page publish --page v2: %v\n%s", err, jout)
	}
	var pubOut pagePublishOut
	if err := json.Unmarshal([]byte(jout), &pubOut); err != nil || pubOut.ID != id || pubOut.Version != 2 || len(pubOut.Files) != 1 || pubOut.Files[0].Framed == nil {
		t.Fatalf("publish --json = %+v, %v (raw=%s)", pubOut, err, jout)
	}
	if pubOut.Files[0].Framed.Title != "Sept report v2" || pubOut.Files[0].Framed.Pack != "webbrand" {
		t.Errorf("framed record = %+v, want title+webbrand", pubOut.Files[0].Framed)
	}

	// bead note --replace on a page version refuses.
	if _, err := run(t, a.beadCmd(), "note", id, "--replace", json.Number(strings.TrimSpace(strconvFormatUint(pubOut.Note))).String(), "--file", htmlFile); err == nil ||
		!strings.Contains(err.Error(), "a page's version is kept") {
		t.Errorf("bead note --replace on page = %v, want version-kept refusal", err)
	}

	// Comment on the page, then verify page show <id> (human and JSON) and page list (human and JSON).
	if _, err := run(t, a.beadCmd(), "note", id, "great numbers"); err != nil {
		t.Fatalf("comment via bead note: %v", err)
	}
	showOut, err := run(t, a.pageCmd(), "show", id)
	if err != nil {
		t.Fatalf("page show <id>: %v\n%s", err, showOut)
	}
	for _, want := range []string{id, "Sept report", "depot: web", "page_from: " + maker.ID, "http://127.0.0.1:9123/pages/" + id, "yardr web start", "v1", "v2", "great numbers"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("page show <id> missing %q:\n%s", want, showOut)
		}
	}
	a.json = true
	showJSONOut, err := run(t, a.pageCmd(), "show", id)
	a.json = false
	if err != nil {
		t.Fatalf("page show <id> --json: %v", err)
	}
	var shown keptPageShow
	if err := json.Unmarshal([]byte(showJSONOut), &shown); err != nil || shown.ID != id || shown.Version != 2 || shown.PageFrom != maker.ID || len(shown.Comments) != 1 {
		t.Fatalf("page show --json = %+v, %v", shown, err)
	}

	// page show with no id still prints the frame as before.
	frameOut, err := run(t, a.pageCmd(), "show")
	if err != nil || !strings.Contains(frameOut, "frame for depot web") {
		t.Fatalf("page show (no id) = %v\n%s", err, frameOut)
	}

	// page list human & JSON.
	listOut, err := run(t, a.pageCmd(), "list")
	if err != nil || !strings.Contains(listOut, id) || !strings.Contains(listOut, "v2") {
		t.Fatalf("page list = %v\n%s", err, listOut)
	}
	a.json = true
	listJSON, err := run(t, a.pageCmd(), "list")
	a.json = false
	var rows []keptPageRow
	if err != nil || json.Unmarshal([]byte(listJSON), &rows) != nil || len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("page list --json = %s, %v", listJSON, err)
	}
	unsafeTitle := "Sept report\x1b\nforged heading"
	if _, err := a.st.UpdateBead(ctx, id, store.BeadPatch{Title: &unsafeTitle}, store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.AddNote(ctx, id, "visible\x1b[31m text\nforged heading", "ada"); err != nil {
		t.Fatal(err)
	}
	safeShow, err := run(t, a.pageCmd(), "show", id)
	if err != nil || strings.ContainsRune(safeShow, '\x1b') || !strings.Contains(safeShow, "Sept report forged heading") || !strings.Contains(safeShow, "\n    forged heading") {
		t.Errorf("page show output is not terminal-safe: %v\n%s", err, safeShow)
	}
	safeList, err := run(t, a.pageCmd(), "list")
	if err != nil || strings.ContainsRune(safeList, '\x1b') || !strings.Contains(safeList, "Sept report forged heading") {
		t.Errorf("page list output is not terminal-safe: %v\n%s", err, safeList)
	}

	// share & unshare human & JSON.
	shareOut, err := run(t, a.pageCmd(), "share", id)
	if err != nil || !strings.Contains(shareOut, "shared with the yard's users") {
		t.Fatalf("page share = %v\n%s", err, shareOut)
	}
	a.json = true
	unshareJSON, err := run(t, a.pageCmd(), "unshare", id)
	a.json = false
	var shMap map[string]any
	if err != nil || json.Unmarshal([]byte(unshareJSON), &shMap) != nil || shMap["shared"] != false {
		t.Fatalf("page unshare --json = %s, %v", unshareJSON, err)
	}

	// publish --from-note reuses a note's page hash and leaves the note's --replace intact.
	a.env["YARDR_BEAD"] = ""
	if _, err := run(t, a.beadCmd(), "note", maker.ID, "note with html", "--file", htmlFile, "--file", extraFile); err != nil {
		t.Fatalf("bead note --file: %v", err)
	}
	makerNotes, _ := a.st.Notes(ctx, maker.ID)
	var srcNote store.Note
	for _, n := range makerNotes {
		if len(n.Files) == 2 {
			srcNote = n
		}
	}
	a.json = true
	fromNoteJSON, err := run(t, a.pageCmd(), "publish", "--from-note", strconvFormatUint(srcNote.Seq))
	a.json = false
	if err != nil {
		t.Fatalf("publish --from-note: %v\n%s", err, fromNoteJSON)
	}
	var fnOut pagePublishOut
	if err := json.Unmarshal([]byte(fromNoteJSON), &fnOut); err != nil || fnOut.Files[0].Hash != srcNote.Files[0].Hash {
		t.Fatalf("publish --from-note --json = %+v, %v", fnOut, err)
	}
	// Refuses non-page file via --file-n.
	if _, err := run(t, a.pageCmd(), "publish", "--from-note", strconvFormatUint(srcNote.Seq), "--file-n", "2"); err == nil || !strings.Contains(err.Error(), "not a page") {
		t.Errorf("publish --from-note non-page = %v, want refusal", err)
	}
	// Source note still replaceable.
	htmlFile2 := filepath.Join(dir, "report2.html")
	if err := os.WriteFile(htmlFile2, []byte("<!DOCTYPE html><html><body><h1>Replaced</h1></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.beadCmd(), "note", maker.ID, "--replace", strconvFormatUint(srcNote.Seq), "--file", htmlFile2); err != nil {
		t.Errorf("bead note --replace on source note after --from-note: %v", err)
	}

	// delete human & JSON.
	a.json = true
	delJSON, err := run(t, a.pageCmd(), "delete", id)
	a.json = false
	var delMap map[string]any
	if err != nil || json.Unmarshal([]byte(delJSON), &delMap) != nil || delMap["erased"] != true {
		t.Fatalf("page delete --json = %s, %v", delJSON, err)
	}
	if _, err := run(t, a.pageCmd(), "delete", fnOut.ID); err != nil {
		t.Fatalf("page delete: %v", err)
	}
	if list, err := run(t, a.previewCmd(), "list"); err != nil || row.MatchString(list) {
		t.Errorf("preview list after the page is deleted = %v\n%s", err, list)
	}
	// Confirm blobs still exist until pruned.
	if _, err := s.Blob(fnOut.Files[0].Hash); err != nil {
		t.Errorf("blob vanished before prune: %v", err)
	}

	// Verify 101st version refusal through both `page publish` and `bead note --file`,
	// while a fileless comment still stands on a full page.
	ref, err := a.st.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>cap</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	full, err := a.st.PublishPage(ctx, store.NewPage{Title: "Full", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "me")
	if err != nil {
		t.Fatal(err)
	}
	for v := 2; v <= store.MaxPageVersions; v++ {
		if _, err := a.st.PublishPage(ctx, store.NewPage{ID: full.Bead.ID, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "me"); err != nil {
			t.Fatalf("v%d: %v", v, err)
		}
	}
	wantCap := "page " + full.Bead.ID + " holds 100 versions, the most it may"
	if _, err := run(t, a.pageCmd(), "publish", "--id", full.Bead.ID, htmlFile); err == nil || !strings.Contains(err.Error(), wantCap) {
		t.Errorf("101st page publish = %v, want %q", err, wantCap)
	}
	if _, err := run(t, a.beadCmd(), "note", full.Bead.ID, "extra file", "--file", htmlFile); err == nil || !strings.Contains(err.Error(), wantCap) {
		t.Errorf("101st bead note --file = %v, want %q", err, wantCap)
	}
	if _, err := run(t, a.beadCmd(), "note", full.Bead.ID, "comment still works"); err != nil {
		t.Errorf("comment on full page via CLI = %v", err)
	}

	// Help says both forms of yardr page show.
	helpOut, err := run(t, a.pageCmd(), "--help")
	if err != nil || !strings.Contains(helpOut, "yardr page show") || !strings.Contains(helpOut, "frame") || !strings.Contains(helpOut, "<id>") {
		t.Errorf("page --help missing show forms:\n%s (%v)", helpOut, err)
	}
}

func strconvFormatUint(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
