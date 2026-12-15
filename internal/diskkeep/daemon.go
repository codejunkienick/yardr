package diskkeep

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// The daemon (internal/dispatch) keeps the disk too, so that one which is short
// between two landings is not left as it is until the second: the gates of
// builders and reviewers start no keeping, and a night of them fills the cache.
// Its looks are here, and it spaces them and runs them off its pass.

// DaemonKeeping is the keeping a look runs where it is given none. The program
// sets it to Keep (cli.Execute). In a test process it stays nil and a look does
// nothing, since the passes of any package's dispatcher would otherwise keep the
// disk of the machine that runs them.
var DaemonKeeping func(context.Context, store.API, map[string]string) (*Report, error)

// Live asks liveOf for the live GOCACHE, or go where liveOf is nil, and says of
// a failure that the cache cannot be told.
func Live(liveOf func() (string, error)) (string, error) {
	if liveOf == nil {
		liveOf = LiveGOCACHE
	}
	live, err := liveOf()
	if err != nil {
		return "", fmt.Errorf("the live GOCACHE cannot be told: %w", err)
	}
	return live, nil
}

// KeepDue reports whether Keep would act on live, the live GOCACHE: the keeping
// is on and free space on its volume is under disk_keep_gb. A volume that cannot
// be read is not due.
func KeepDue(settings map[string]string, live string) bool {
	thresholdGB := uint64(store.DiskKeepGB(settings))
	if thresholdGB == 0 {
		return false
	}
	free, err := freeDisk(existingDir(live))
	return err == nil && free/GB < thresholdGB
}

// Looks are the daemon's looks for a keeping, taken one at a time. The zero
// value is ready.
type Looks struct {
	// failing is whether the last look failed, so that a failure which stays is
	// told once.
	failing bool
}

// Look is one look: where the cache that liveOf tells (go, when liveOf is nil)
// is on a disk under disk_keep_gb it runs keep (DaemonKeeping when nil), which
// logs the disk_kept event itself. It asks nothing more of a yard without go,
// which has nothing to keep, as Keep says. What a keeping could not do is
// warned of on log, as yardr disk keep fails on it, once until a look goes well
// again; a daemon that is stopping is not warned.
func (l *Looks) Look(ctx context.Context, log *slog.Logger, st store.API, liveOf func() (string, error), keep func(context.Context, store.API, map[string]string) (*Report, error)) {
	rep, err := look(ctx, st, liveOf, keep)
	if rep != nil && rep.Acted {
		log.Info("disk kept", "report", strings.Join(rep.Lines(), "; "))
	}
	if err != nil && !l.failing && ctx.Err() == nil {
		log.Warn("the disk was not kept", "err", err)
	}
	l.failing = err != nil
}

// look is the look itself: the report of the keeping it ran, nil where it ran
// none, and what went wrong.
func look(ctx context.Context, st store.API, liveOf func() (string, error), keep func(context.Context, store.API, map[string]string) (*Report, error)) (*Report, error) {
	if keep == nil {
		keep = DaemonKeeping
	}
	if keep == nil {
		return nil, nil
	}
	live, err := Live(liveOf)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	if !KeepDue(settings, live) {
		return nil, nil
	}
	rep, err := keep(ctx, st, settings)
	if err != nil {
		return nil, err
	}
	if len(rep.Errors) > 0 {
		return rep, errors.New(strings.Join(rep.Errors, "; "))
	}
	return rep, nil
}
