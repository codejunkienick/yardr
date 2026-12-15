package store_test

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// beadTip is the bead's metadata tip, nil where it has none.
func beadTip(t *testing.T, s store.API, id string) any {
	t.Helper()
	b, err := s.GetBead(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return b.Metadata["tip"]
}

// depotPath is where the depot name's checkout is.
func depotPath(t *testing.T, s store.API, name string) string {
	t.Helper()
	d, err := s.GetDepot(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return d.Path
}

// moveTo commits on the bead id's branch in repo, creating the branch where it
// is not there, and returns the commit.
func moveTo(t *testing.T, repo, id string) string {
	t.Helper()
	c := runGit(t, repo, "commit-tree", "-p", "main", "-m", "work on "+id, "main^{tree}")
	runGit(t, repo, "branch", "-f", store.Branch(id), c)
	return c
}

// A done keeps the commit the bead's branch is at as the bead's tip, which
// the assembly holds the landing to (contrib/assembly/merge-local), in the
// move's own write, whoever reports it: each verdict in turn, so the key is
// what the last one saw. A done that finds no branch, or cannot read it,
// keeps none, so that only a bead reported done before tips were kept has no
// key. A depot with no checkout keeps none too, and a directory depot, which
// has no branches, no key.
func TestDoneKeepsTheBranchTip(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t, map[string]string{"README": "x\n"})
	s := storetest.New(t)
	ctx := context.Background()
	f, err := store.ParseFlow("new -> review on done\nreview -> security on done\nsecurity -> approved on done\napproved -> merged\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "pipe"
	if _, err := s.PutFlow(ctx, *f, "me"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []store.Depot{
		{Name: "yard", Path: repo, Base: "main"},
		{Name: "gone", Path: t.TempDir(), Base: "main"}, // no repository there
		{Name: "bare", Base: "main"},                    // no checkout at all
		{Name: "files", Path: t.TempDir(), Kind: store.DepotDir},
	} {
		if err := s.PutDepot(ctx, d, "me"); err != nil {
			t.Fatal(err)
		}
		if err := s.SetFlowPointer(ctx, d.Name, "", "pipe", "me"); err != nil {
			t.Fatal(err)
		}
	}
	for id, depot := range map[string]string{"yd-1": "yard", "yd-2": "yard", "yd-3": "gone", "yd-4": "bare", "yd-5": "files"} {
		if _, err := s.CreateBead(ctx, store.NewBead{ID: id, Title: id, Depot: depot, Stage: "new"}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	done := func(id string, exp store.Expect) {
		t.Helper()
		if _, err := s.Done(ctx, id, "done", "", exp, "me"); err != nil {
			t.Fatalf("done %s: %v", id, err)
		}
	}

	built := moveTo(t, repo, "yd-1")
	done("yd-1", store.Expect{})
	if got := beadTip(t, s, "yd-1"); got != built {
		t.Fatalf("the builder's done kept tip %v, want %s", got, built)
	}
	evs, err := s.Events(ctx, "yd-1", 50)
	if err != nil {
		t.Fatal(err)
	}
	if e := evs[len(evs)-1]; e.Kind != "advanced" || e.Data["tip"] != built {
		t.Fatalf("the done's event = %+v, want advanced with tip %s", e, built)
	}
	// The reviewer commits a fix and names the revision it read, which the
	// tip, written in the same write, does not turn stale.
	reviewed := moveTo(t, repo, "yd-1")
	b, err := s.GetBead(ctx, "yd-1")
	if err != nil {
		t.Fatal(err)
	}
	done("yd-1", store.Expect{Revision: b.Revision})
	if got := beadTip(t, s, "yd-1"); got != reviewed {
		t.Fatalf("the reviewer's done kept tip %v, want %s", got, reviewed)
	}
	// An advance is no verdict, and keeps the tip as it is.
	moveTo(t, repo, "yd-1")
	if _, err := s.Advance(ctx, "yd-1", "approved", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if got := beadTip(t, s, "yd-1"); got != reviewed {
		t.Fatalf("an advance left tip %v, want %s", got, reviewed)
	}

	// The word is the one the assembly reads (contrib/assembly/merge-local).
	for id, want := range map[string]any{"yd-2": "none", "yd-3": "none", "yd-4": nil, "yd-5": nil} {
		done(id, store.Expect{})
		if got := beadTip(t, s, id); got != want {
			t.Errorf("bead %s kept tip %v, want %v", id, got, want)
		}
	}
	if got, err := s.GetBead(ctx, "yd-3"); err != nil || got.Stage != "review" {
		t.Fatalf("bead = %+v, %v, want the done whose branch could not be read to stand", got, err)
	}
}

// A device's or a client's own MoveBead of a done outcome keeps the tip as
// Done does: it is Done's move.
func TestMoveBeadKeepsTheBranchTip(t *testing.T) {
	t.Parallel()
	y := stageMovesYard(t, nil, map[string][]string{"critique": {"ada"}})
	b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "a design", Depot: "web", Stage: "critique"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	built := moveTo(t, y.repo, b.ID)
	if _, err := y.api.MoveBead(y.ctx, b.ID, "done", "", "", waitingRevision(t, y.api, y.ctx, b.ID, "ada"), "ada"); err != nil {
		t.Fatal(err)
	}
	if got := beadTip(t, y.api, b.ID); got != built || y.stage(t, b.ID) != "decide" {
		t.Fatalf("the moved bead is in %s with tip %v, want decide with %s", y.stage(t, b.ID), got, built)
	}
}
