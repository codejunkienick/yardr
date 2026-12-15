package diskkeep

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// KeepDue says a keeping would act: the keeping is on, and free space on the
// live cache's volume is under disk_keep_gb. A volume it cannot read is not due.
func TestKeepDue(t *testing.T) {
	k, _ := newKeeping(t, nil)
	live := filepath.Join(t.TempDir(), "go-build-8")
	for _, tc := range []struct {
		setting string
		free    []uint64
		want    bool
	}{
		{"", []uint64{30*GB - 1}, true},
		{"", []uint64{30 * GB}, false},
		{"50", []uint64{40 * GB}, true},
		{"50", []uint64{50 * GB}, false},
		// Off: the disk is not even read.
		{"0", nil, false},
	} {
		k.free, k.frees = tc.free, 0
		settings := map[string]string{store.DiskKeepGBSetting: tc.setting}
		if got := KeepDue(settings, live); got != tc.want {
			t.Errorf("KeepDue(disk_keep_gb=%q, free %v) = %v, want %v", tc.setting, tc.free, got, tc.want)
		}
		if k.frees != len(tc.free) {
			t.Errorf("KeepDue(disk_keep_gb=%q) read the disk %d times, want %d", tc.setting, k.frees, len(tc.free))
		}
	}
	freeDisk = func(string) (uint64, error) { return 0, errors.New("stale NFS handle") }
	if KeepDue(map[string]string{}, live) {
		t.Error("KeepDue = true on a volume that cannot be read")
	}
}

// A look of the daemon's runs a keeping where the disk is short, takes a yard
// without go for one with nothing to keep, and warns of what it could not do
// once, until a look goes well again.
func TestLook(t *testing.T) {
	// A test process has no keeping of its own to run: with one, a pass of any
	// dispatcher here would act on this machine's GOCACHE.
	if DaemonKeeping != nil {
		t.Fatal("DaemonKeeping is set in a test process")
	}
	k, _ := newKeeping(t, nil)
	live := filepath.Join(t.TempDir(), "go-build-8")
	k.fake.gocache = live
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	var kept int
	var report Report
	keep := func(context.Context, store.API, map[string]string) (*Report, error) {
		kept++
		r := report
		return &r, nil
	}
	var liveErr error
	liveOf := func() (string, error) { return live, liveErr }
	var looks Looks
	look := func(ctx context.Context, free uint64, wantKept, wantWarnings int) {
		t.Helper()
		k.free, k.frees = []uint64{free}, 0
		looks.Look(ctx, log, k.st, liveOf, keep)
		if got := strings.Count(logged.String(), "the disk was not kept"); kept != wantKept || got != wantWarnings {
			t.Fatalf("kept %d times and warned %d, want %d and %d:\n%s", kept, got, wantKept, wantWarnings, logged.String())
		}
	}
	ctx := context.Background()

	// Over the threshold nothing runs; under it the keeping does.
	look(ctx, 30*GB, 0, 0)
	look(ctx, 29*GB, 1, 0)

	// A yard without go has nothing to keep.
	liveErr = fmt.Errorf("go env GOCACHE: %w", &exec.Error{Name: "go", Err: exec.ErrNotFound})
	look(ctx, 29*GB, 1, 0)

	// A failure that stays is told once.
	liveErr = errors.New("go env GOCACHE: exit status 2")
	look(ctx, 29*GB, 1, 1)
	look(ctx, 29*GB, 1, 1)
	liveErr = nil
	look(ctx, 29*GB, 2, 1)

	// What a keeping could not do is a failure too, and after a look that went
	// well it is told again.
	report = Report{Errors: []string{"could not remove /x"}}
	look(ctx, 29*GB, 3, 2)
	look(ctx, 29*GB, 4, 2)
	report = Report{}
	look(ctx, 29*GB, 5, 2)

	// A daemon that is stopping is not warned of what its ending cut short.
	stopping, cancel := context.WithCancel(ctx)
	cancel()
	liveErr = errors.New("go env GOCACHE: signal: killed")
	look(stopping, 29*GB, 5, 2)
	liveErr = nil

	// Given no keeping and no way to tell the live cache, a look asks go and runs
	// DaemonKeeping: with none set, it asks nothing at all.
	t.Cleanup(func() { DaemonKeeping = nil })
	gets := k.fake.gets
	new(Looks).Look(ctx, log, k.st, nil, nil)
	if k.fake.gets != gets {
		t.Errorf("a look with no keeping to run asked go %d times", k.fake.gets-gets)
	}
	DaemonKeeping = keep
	k.free, k.frees = []uint64{29 * GB}, 0
	new(Looks).Look(ctx, log, k.st, nil, nil)
	if k.fake.gets != gets+1 || kept != 6 {
		t.Errorf("a look with its defaults asked go %d times and kept %d, want once and 6 in all", k.fake.gets-gets, kept)
	}
}
