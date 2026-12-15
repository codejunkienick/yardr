package cli

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"yardr.dev/yardr/internal/diskkeep"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// With disk keeping off, yardr disk keep does nothing and says nothing,
// in text and in JSON alike. It consults neither go nor the disk then, so
// this holds on any machine.
func TestDiskKeepOff(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.DiskKeepGBSetting, "0", "me"); err != nil {
		t.Fatal(err)
	}
	a := &app{st: st, actor: "me"}

	out, err := run(t, a.diskCmd(), "keep")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("keep printed %q, want nothing", out)
	}
	a.json = true
	out, err = run(t, a.diskCmd(), "keep")
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Acted bool `json:"acted"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Acted {
		t.Fatalf("keep --json = %s, %v", out, err)
	}
	if evs, err := st.EventsOfKind(ctx, store.DiskKept, 10); err != nil || len(evs) != 0 {
		t.Fatalf("events = %v, %v", evs, err)
	}
}

// Only the program keeps the disk from its daemon: Execute sets
// diskkeep.DaemonKeeping, which is nil in a test process, and without that the
// daemon keeps nothing while every other test passes. This runs alone and puts
// nil back, since a keeping left set would be run by any dispatcher pass of this
// process, on this machine's GOCACHE.
func TestExecuteGivesTheDaemonItsKeeping(t *testing.T) {
	// Execute takes its yard from the process's environment, so this run has a
	// home of its own, with none in it.
	noHome(t)
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { null.Close() })
	stub(t, &os.Stdout, null)
	stub(t, &os.Args, []string{"yardr", "version"})
	stub(t, &diskkeep.DaemonKeeping, nil)
	if code := Execute(); code != 0 {
		t.Fatalf("yardr version: exit %d", code)
	}
	if got := diskkeep.DaemonKeeping; got == nil || reflect.ValueOf(got).Pointer() != reflect.ValueOf(diskkeep.Keep).Pointer() {
		t.Error("Execute left the daemon without diskkeep.Keep to run")
	}
}
