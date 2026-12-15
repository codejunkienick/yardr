// Package diskkeep keeps the machine's disk free for the builds of gates and
// landings. A keeping (Keep) is run by the assembly before a landing's tests,
// and by the daemon while the disk is short, at most every KeepEvery
// (Looks), since the gates of builders and reviewers start none: under
// disk_keep_gb free on GOCACHE's volume it trims entries unused for 90
// minutes from the live cache, and rotates GOCACHE at a fresh sibling
// directory (so builders that start afterwards use it) only if the trim did
// not bring free space back over the threshold and the last rotation is not
// less than 30 minutes old. It removes a rotated directory
// once it has stood aside for 30 minutes, and clears go-build directories in
// GOTMPDIR older than 3 hours. It logs what it did as a disk_kept event, and
// says it gave up when free space is still under 10 GB afterwards.
//
// GOCACHE is the machine's, one go env file for every yard on it, while the
// record of rotations is one yard's store. So a keeping also records the
// rotated caches no record names, whichever yard left them.
//
// A keeping acts only under disk_keep_gb, so a rotated directory could stand
// long past its grace and fill the disk that builders then meet. The daemon
// therefore also runs the removal alone (Sweep) at the end of each grace,
// whatever the disk holds.
//
// The grace is a guess that a build which started before a rotation is over in
// 30 minutes. Where the process table shows no go process that started before
// the rotation, no build can be writing to the directory, and while the disk is
// under the floor of the gate (FloorGB) a keeping and a sweep take it before the
// grace ends (early.go, goprocs.go). The record stays until the grace ends.
package diskkeep

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"yardr.dev/yardr/internal/store"
)

// Actor is who the disk_kept event is told as: the yard itself, whatever
// ran the keeping.
const Actor = "yard"

// GB is a gigabyte, the unit disk_keep_gb and the gave-up floor are read in.
const GB = 1 << 30

// GaveUpGB is the free space below which a keeping that is over still says
// it gave up: rotation and pruning freed nothing like enough, and a person
// has to look at the disk.
const GaveUpGB = 10

// OldGrace is how long a rotated GOCACHE directory stands aside before it is
// removed: builds that started before the rotation still write to it, and
// files are never taken from under a running build. It is also
// how long after a rotation the next one waits: a rotation inside it frees
// nothing, since the directory it leaves cannot go yet, and the cache it
// starts must be filled from empty.
const OldGrace = 30 * time.Minute

// KeepEvery is how long the daemon leaves after one look for a keeping
// (Looks) before the next, so that a disk which is short is kept again
// and again between landings.
const KeepEvery = 10 * time.Minute

// goCacheMarker is the first line of the README Go writes into every build
// cache it makes: a directory without it is no Go cache, whatever it is
// called, and is never taken as one.
const goCacheMarker = "This directory holds cached build artifacts from the Go build system."

// TmpAge is how old a go-build directory in GOTMPDIR must be before it is
// cleared: a build's own scratch is fresh, and only the stale is taken.
const TmpAge = 3 * time.Hour

// freeDisk reports the bytes free for an unprivileged process on the volume
// holding path; tests stand a fake in.
var freeDisk = func(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// goEnv runs go env for the names; tests stand a fake in.
var goEnv = func(names ...string) (string, error) {
	out, err := exec.Command("go", append([]string{"env"}, names...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// goEnvSet runs go env -w for one assignment; tests stand a fake in.
var goEnvSet = func(kv string) error {
	return exec.Command("go", "env", "-w", kv).Run()
}

// hasGo reports whether go is on PATH; tests stand a fake in. Without go
// there is no GOCACHE to rotate and no go-tmp to clear, so there is nothing
// to keep.
var hasGo = func() bool {
	_, err := exec.LookPath("go")
	return err == nil
}

// now is the time; tests stand a fake in.
var now = time.Now

// Report is what one keeping did.
type Report struct {
	// Acted is whether the disk was under the threshold and anything was
	// done at all.
	Acted bool `json:"acted"`
	// FreeBefore and FreeAfter are the free bytes on GOCACHE's volume
	// before and after.
	FreeBefore uint64 `json:"free_before"`
	FreeAfter  uint64 `json:"free_after"`
	// Trimmed is the bytes removed from the live GOCACHE entries unused for
	// 90 minutes.
	Trimmed uint64 `json:"trimmed,omitempty"`
	// RotatedFrom and RotatedTo are the GOCACHE the keeping moved away
	// from and the fresh sibling it points at now; both are empty when
	// NotRotated says why it did not.
	RotatedFrom string `json:"rotated_from"`
	RotatedTo   string `json:"rotated_to"`
	// NotRotated says why GOCACHE stayed where it is though the disk was
	// under the threshold: free space reached the threshold after trimming or
	// a rotated cache still stands inside OldGrace. Empty when it was rotated.
	NotRotated string `json:"not_rotated,omitempty"`
	// Adopted is every rotated GOCACHE directory no record named, which the
	// keeping recorded as stood aside from now.
	Adopted []string `json:"adopted,omitempty"`
	// Removed is every directory the keeping took from the disk: rotated
	// GOCACHE directories past their grace, those taken before it (Early),
	// and stale go-tmp.
	Removed []string `json:"removed"`
	// Early is the part of Removed that went before its grace ended: rotated
	// caches no go process could hold, taken while the disk was under the
	// gate's floor. Their records stand until the grace ends.
	Early []string `json:"removed_early,omitempty"`
	// GaveUp is whether free space is still under 10 GB after the keeping.
	GaveUp bool `json:"gave_up"`
	// Errors is what went wrong past the rotation, each a sentence: a
	// directory that could not be removed stays for the next keeping or sweep.
	Errors []string `json:"errors,omitempty"`
}

// Lines says the report in human lines: nothing when nothing was done.
func (r *Report) Lines() []string {
	if r == nil || !r.Acted {
		return nil
	}
	lines := []string{fmt.Sprintf("disk kept: free %s -> %s", gigabytes(r.FreeBefore), gigabytes(r.FreeAfter))}
	if r.Trimmed > 0 {
		lines = append(lines, fmt.Sprintf("trimmed %s of GOCACHE entries unused for 90 minutes", gigabytes(r.Trimmed)))
	}
	if r.NotRotated != "" {
		lines = append(lines, "GOCACHE not rotated: "+r.NotRotated)
	} else {
		lines = append(lines, fmt.Sprintf("rotated GOCACHE %s -> %s", r.RotatedFrom, r.RotatedTo))
	}
	for _, dir := range r.Adopted {
		lines = append(lines, fmt.Sprintf("adopted %s: no record named it, so its %d minutes start now", dir, int(OldGrace.Minutes())))
	}
	for _, dir := range r.Removed {
		if slices.Contains(r.Early, dir) {
			lines = append(lines, "removed "+dir+" inside its grace: the disk is under the gate's floor and no go process started before it was rotated away from")
			continue
		}
		lines = append(lines, "removed "+dir)
	}
	for _, err := range r.Errors {
		lines = append(lines, "disk keep: "+err)
	}
	if r.GaveUp {
		lines = append(lines, fmt.Sprintf("gave up: free space still under %d GB after keeping the disk", GaveUpGB))
	}
	return lines
}

// gigabytes says bytes in gigabytes with one decimal.
func gigabytes(n uint64) string {
	return fmt.Sprintf("%.1f GB", float64(n)/GB)
}

// Keep keeps the disk when it is under the threshold in settings, and
// reports what it did. Over the threshold, with the keeping turned off, or
// without go, it does nothing and reports that, with no event: an idle
// keeping leaves no record.
//
// Under it, Keep trims entries unused for 90 minutes from the live cache and
// rotates only if free space is still under the threshold and no rotation
// stands inside OldGrace. That rotation's directory cannot go yet, so another
// rotation frees nothing and only starts one more cache from empty. A keeping
// that does not rotate still removes what is past its grace and clears go-tmp.
// Where the disk is also under the gate's floor it takes the rotated caches
// inside their grace that no go process can hold (removeIdle), which leaves
// their records and so leaves the hold as it was.
//
// Past the rotation (or the decision to hold it) everything is best effort:
// a directory that cannot be removed, or a free-space reading that fails,
// joins the report's errors and the disk_kept event carries them, so the
// landing goes on to its tests with the disk as it is. Only what fails
// before anything was done is an error.
func Keep(ctx context.Context, st store.API, settings map[string]string) (*Report, error) {
	thresholdGB := uint64(store.DiskKeepGB(settings))
	if thresholdGB == 0 || !hasGo() {
		return &Report{}, nil
	}
	gocache, err := LiveGOCACHE()
	if err != nil {
		return nil, err
	}
	free, err := freeDisk(existingDir(gocache))
	if err != nil {
		return nil, fmt.Errorf("free space on %s: %w", gocache, err)
	}
	// Comparing whole gigabytes avoids overflowing when a valid setting is
	// larger than the largest byte count uint64 can hold.
	if free/GB >= thresholdGB {
		return &Report{FreeBefore: free, FreeAfter: free}, nil
	}
	// Every yard on the machine shares go's GOCACHE setting but not its
	// rotation record, so serialize the decision and the pointer update across
	// yards. Re-read GOCACHE after taking the lock: another keeping may have
	// rotated it while this one waited.
	var lock *os.File
	defer func() {
		if lock != nil {
			_ = lock.Close()
		}
	}()
	for {
		lock, err = lockGOCACHE(gocache)
		if err != nil {
			return nil, fmt.Errorf("lock GOCACHE keeping: %w", err)
		}
		current, err := LiveGOCACHE()
		if err != nil {
			return nil, err
		}
		if filepath.Dir(current) != filepath.Dir(gocache) {
			if err := lock.Close(); err != nil {
				lock = nil
				return nil, fmt.Errorf("close GOCACHE keeping lock: %w", err)
			}
			lock = nil
			gocache = current
			free, err = freeDisk(existingDir(gocache))
			if err != nil {
				return nil, fmt.Errorf("free space on %s: %w", gocache, err)
			}
			if free/GB >= thresholdGB {
				return &Report{FreeBefore: free, FreeAfter: free}, nil
			}
			continue
		}
		gocache = current
		break
	}
	rep := &Report{Acted: true, FreeBefore: free, FreeAfter: free, Removed: []string{}}
	at := now()
	rep.Trimmed = trimCache(rep, gocache, at)
	afterTrim, err := freeDisk(existingDir(gocache))
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not read free space after trimming GOCACHE: %v", err))
	} else {
		rep.FreeAfter = afterTrim
		if afterTrim/GB >= thresholdGB {
			rep.NotRotated = "the trim brought free space over disk_keep_gb"
		}
	}
	olds, err := st.GOCACHEOldDirs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rotated GOCACHE directories: %w", err)
	}
	live := gocache
	strays := strayCaches(rep, olds, gocache)
	if rep.NotRotated != "" {
		// Even without rotating, record strays so a later sweep can remove them.
		rep.Adopted = adopt(ctx, st, rep, strays, at)
	} else if why := holdsRotation(olds, strays, gocache, at); why != "" {
		rep.NotRotated = why
		rep.Adopted = adopt(ctx, st, rep, strays, at)
	} else {
		if err := rotate(ctx, st, rep, gocache); err != nil {
			return nil, err
		}
		live = rep.RotatedTo
	}
	// The old caches already have their grace records; don't keep the lock
	// while removing their files or cleaning Go's scratch directories.
	if err := lock.Close(); err != nil {
		lock = nil
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not close GOCACHE keeping lock: %v", err))
	} else {
		lock = nil
	}
	rep.Removed = append(rep.Removed, removeOld(ctx, st, rep, live, at)...)
	rep.Removed = append(rep.Removed, removeIdle(ctx, st, rep, live, at)...)
	rep.Removed = append(rep.Removed, pruneTmp(rep, at)...)
	conclude(ctx, st, rep, live)
	return rep, nil
}

// Sweep is the removal half of Keep and nothing else, for the daemon to run
// where a rotated directory has stood aside for OldGrace, so none waits for a
// landing's keeping. It records the rotated caches no record names, as Keep
// does, and removes the recorded directories whose grace has ended at at,
// never the live one. It rotates nothing, clears no go-tmp and does not ask
// disk_keep_gb: a directory past its grace has no use whatever the disk holds,
// and what rotates stays a keeping's (Keep). at is the caller's clock, so
// a sweep can be run at any time a test names.
//
// Where the disk is under the gate's floor it also takes the recorded
// directories inside their grace that no go process can hold (removeIdle), as
// Keep does, and the daemon starts a sweep for that when Early says there is
// one, so a builder's gate, which starts no keeping, is not held at the floor by
// a cache nothing uses. The report says them in Early.
//
// It takes no lock on GOCACHE's parent: it moves no pointer and decides no
// rotation, and what it adopts is stamped at first sight, so a sweep and a
// keeping that adopt the same directory differ by seconds of its grace.
//
// It logs the disk_kept event as Keep does, with not_rotated saying so, and
// only when it adopted, removed or failed at something: a sweep that found
// nothing to do leaves no record and reports itself not Acted. What fails
// joins the report's errors, and the directory stays recorded.
func Sweep(ctx context.Context, st store.API, live string, at time.Time) (*Report, error) {
	free, err := freeDisk(existingDir(live))
	if err != nil {
		return nil, fmt.Errorf("free space on %s: %w", live, err)
	}
	olds, err := st.GOCACHEOldDirs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rotated GOCACHE directories: %w", err)
	}
	rep := &Report{FreeBefore: free, FreeAfter: free, Removed: []string{},
		NotRotated: "a removal alone, which rotates nothing"}
	rep.Adopted = adopt(ctx, st, rep, strayCaches(rep, olds, live), at)
	rep.Removed = append(rep.Removed, removeOld(ctx, st, rep, live, at)...)
	rep.Removed = append(rep.Removed, removeIdle(ctx, st, rep, live, at)...)
	if len(rep.Adopted)+len(rep.Removed)+len(rep.Errors) == 0 {
		return &Report{FreeBefore: free, FreeAfter: free}, nil
	}
	rep.Acted = true
	conclude(ctx, st, rep, live)
	return rep, nil
}

// Due is the earliest time a recorded directory has stood aside for OldGrace,
// the time a sweep has something to remove from, and false with none
// recorded. A record of the live cache or of a path that is no rotated
// sibling counts as any other: only the sweep, which knows the live cache,
// can tell what it will leave.
func Due(olds []store.GOCACHEDir) (time.Time, bool) {
	var due time.Time
	for _, old := range olds {
		if end := old.At.Add(OldGrace); due.IsZero() || end.Before(due) {
			due = end
		}
	}
	return due, !due.IsZero()
}

// conclude ends a keeping, whichever way it began: it reads the free space
// after, says whether it gave up, and logs the disk_kept event with what the
// report holds. A keeping that rotated and one that only removed write the
// one shape, which a reader of the log tells apart by not_rotated.
func conclude(ctx context.Context, st store.API, rep *Report, live string) {
	if free, err := freeDisk(existingDir(live)); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not read free space after: %v", err))
	} else {
		rep.FreeAfter = free
	}
	rep.GaveUp = rep.FreeAfter < GaveUpGB*GB
	data := map[string]any{
		"free_before":  rep.FreeBefore,
		"free_after":   rep.FreeAfter,
		"rotated_from": rep.RotatedFrom,
		"rotated_to":   rep.RotatedTo,
		"removed":      rep.Removed,
		"gave_up":      rep.GaveUp,
	}
	if rep.Trimmed > 0 {
		data["trimmed"] = rep.Trimmed
	}
	if len(rep.Early) > 0 {
		data["removed_early"] = rep.Early
	}
	if rep.NotRotated != "" {
		data["not_rotated"] = rep.NotRotated
	}
	if len(rep.Adopted) > 0 {
		data["adopted"] = rep.Adopted
	}
	if len(rep.Errors) > 0 {
		data["errors"] = rep.Errors
	}
	if err := st.LogDispatch(ctx, "", store.DiskKept, Actor, data); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not log the %s event: %v", store.DiskKept, err))
	}
}

// LiveGOCACHE is the GOCACHE go answers with now: the cache builders use, and
// the one a removal never takes. It is one clean absolute path or an error,
// because the answer decides which recorded directories are rotated siblings
// of it, and a garbled one (a warning in front of the path, a relative path)
// would make every record look foreign, which removeOld answers by dropping it
// from the record unremoved.
func LiveGOCACHE() (string, error) {
	gocache, err := goEnv("GOCACHE")
	if err != nil {
		return "", fmt.Errorf("go env GOCACHE: %w", err)
	}
	if gocache == "" {
		return "", fmt.Errorf("go env GOCACHE: empty")
	}
	if !filepath.IsAbs(gocache) || filepath.Clean(gocache) != gocache {
		return "", fmt.Errorf("go env GOCACHE: %q is not one clean absolute path", gocache)
	}
	return gocache, nil
}

// lockGOCACHE serializes keepings that use the same cache parent, even when
// they run from different yards with different stores. The lock is a sibling
// of GOCACHE, outside the numbered cache directories; closing it releases
// the lock before the keeping removes anything.
func lockGOCACHE(gocache string) (*os.File, error) {
	path := filepath.Join(filepath.Dir(gocache), ".yardr-diskkeep.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("set permissions on %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// holdsRotation says why GOCACHE is not rotated now, or is "" where it may
// be. It is not while a rotation stands inside OldGrace: the newest recorded
// one, or one nothing recorded, which a rotated cache no record names
// betrays and which, for all that is known, was just now. GOCACHE is the
// machine's and the record one yard's, so a rotation by another yard on the
// machine is seen no other way.
func holdsRotation(olds []store.GOCACHEDir, strays []string, live string, at time.Time) string {
	if len(strays) > 0 {
		return "a rotated cache no record names stands beside it, so GOCACHE may have been rotated just now"
	}
	last := lastRotation(olds, live, at)
	if last.IsZero() || at.Sub(last) >= OldGrace {
		return ""
	}
	return fmt.Sprintf("the last rotation was %s ago, inside the %d minutes a rotated cache stands aside", at.Sub(last).Truncate(time.Second), int(OldGrace.Minutes()))
}

// lastRotation is the time of the newest record of a rotation away from a
// sibling of live, or the zero time where there is none. A record of live
// itself, of a path that is no rotated sibling of it, or dated after at says
// nothing of when a rotation happened: the first is a pointer moved back, the
// second a claim any caller of the socket could make, the third a clock set
// back or a hand's record, and a time ahead would hold the rotation until the
// clock caught up.
func lastRotation(olds []store.GOCACHEDir, live string, at time.Time) time.Time {
	var last time.Time
	for _, old := range olds {
		if old.Dir == live || !rotatedSibling(old.Dir, live) || old.At.After(at) {
			continue
		}
		if old.At.After(last) {
			last = old.At
		}
	}
	return last
}

// rotate points GOCACHE at the next fresh sibling of gocache and records
// gocache as stood aside from now.
func rotate(ctx context.Context, st store.API, rep *Report, gocache string) error {
	next, err := freshSibling(gocache)
	if err != nil {
		return err
	}
	if err := goEnvSet("GOCACHE=" + next); err != nil {
		return fmt.Errorf("go env -w GOCACHE=%s: %w", next, err)
	}
	// The rotation took only if go now answers with the new directory: a
	// GOCACHE from the environment wins over the file `go env -w` wrote,
	// and recording the old one as stood aside would lose it. Another
	// keeping on the machine that rotated in between answers otherwise too;
	// the directory this one left is then found by the next keeping.
	if cur, err := goEnv("GOCACHE"); err != nil {
		return fmt.Errorf("go env GOCACHE: %w", err)
	} else if cur != next {
		return fmt.Errorf("GOCACHE is %s after go env -w GOCACHE=%s: the environment overrides the go env file, or another keeping rotated it just now", cur, next)
	}
	rep.RotatedFrom, rep.RotatedTo = gocache, next
	if err := st.RecordGOCACHEOld(ctx, gocache, now()); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not record %s as rotated away from: %v", gocache, err))
	}
	return nil
}

// strayCaches lists the rotated caches beside live that no record names. A
// rotation leaves one when it was not recorded here: another yard on the
// machine rotates the same GOCACHE and records into its own store, and a
// keeping killed between its rotation and its record records nothing. With
// no record nothing would ever remove it. Only a numbered sibling of live
// with a lower number is taken, a real directory holding the README Go
// writes into every cache it makes: rotations count upward, so a higher
// number is the live cache of whoever rotated last, and what is no Go cache
// is never ours to remove.
func strayCaches(rep *Report, olds []store.GOCACHEDir, live string) []string {
	stem, n, numbered := splitNumber(filepath.Base(live))
	if !numbered {
		// Never rotated to, so nothing was rotated away from before it.
		return nil
	}
	parent := filepath.Dir(live)
	entries, err := os.ReadDir(parent)
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not read %s: %v", parent, err))
		return nil
	}
	known := make(map[string]bool, len(olds))
	for _, old := range olds {
		known[old.Dir] = true
	}
	var strays []string
	for _, e := range entries {
		have, m, ok := splitNumber(e.Name())
		dir := filepath.Join(parent, e.Name())
		if !e.IsDir() || !ok || have != stem || m >= n || known[dir] || !isGoCache(dir) {
			continue
		}
		strays = append(strays, dir)
	}
	return strays
}

// isGoCache reports whether dir holds the README Go writes into a build
// cache when it makes one.
func isGoCache(dir string) bool {
	readme := filepath.Join(dir, "README")
	info, err := os.Lstat(readme)
	if err != nil || !info.Mode().IsRegular() {
		// Opening a FIFO here would wait for a writer and stop the keeping.
		return false
	}
	f, err := os.Open(readme)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(goCacheMarker))
	n, _ := io.ReadFull(f, buf)
	return string(buf[:n]) == goCacheMarker
}

// adopt records each stray as stood aside from at, and returns the ones it
// recorded. Its grace starts at first sight, which is never sooner than it
// was left, so it is removed no sooner than any rotation's directory is.
func adopt(ctx context.Context, st store.API, rep *Report, strays []string, at time.Time) []string {
	var adopted []string
	for _, dir := range strays {
		if err := st.RecordGOCACHEOld(ctx, dir, at); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not record %s as rotated away from: %v", dir, err))
			continue
		}
		adopted = append(adopted, dir)
	}
	return adopted
}

// removeOld removes the recorded GOCACHE directories whose grace has
// passed, except the live one, and drops each from the record once it is
// gone. A directory that cannot be removed stays recorded for the next
// keeping or sweep. One that is gone already, because removeIdle took it inside
// its grace, only has its record dropped now: the keeping did not take it, so
// it is not in the removed.
func removeOld(ctx context.Context, st store.API, rep *Report, live string, at time.Time) []string {
	olds, err := st.GOCACHEOldDirs(ctx)
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not list rotated GOCACHE directories: %v", err))
		return nil
	}
	var removed []string
	for _, old := range olds {
		if old.Dir == live {
			continue
		}
		// The record is writable by any process on the yard's socket, so a
		// path in it is only a claim: only a rotation's own kind of
		// directory (a numbered sibling of the live cache) is ever removed,
		// whatever time it carries. Anything else is dropped unremoved.
		if !rotatedSibling(old.Dir, live) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s is not a rotated sibling of %s: dropped from the record, not removed", old.Dir, live))
			if err := st.RemoveGOCACHEOld(ctx, old.Dir); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("could not drop %s from the record: %v", old.Dir, err))
			}
			continue
		}
		if at.Sub(old.At) < OldGrace {
			continue
		}
		_, statErr := os.Lstat(old.Dir)
		gone := os.IsNotExist(statErr)
		if !gone {
			if err := os.RemoveAll(old.Dir); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("could not remove %s: %v", old.Dir, err))
				continue
			}
		}
		if err := st.RemoveGOCACHEOld(ctx, old.Dir); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not drop %s from the record: %v", old.Dir, err))
			continue
		}
		if !gone {
			removed = append(removed, old.Dir)
		}
	}
	return removed
}

// pruneTmp removes the go-build directories in GOTMPDIR older than TmpAge.
// Without a GOTMPDIR, or with none there, there is nothing to clear.
func pruneTmp(rep *Report, at time.Time) []string {
	tmp, err := goEnv("GOTMPDIR")
	if err != nil || tmp == "" {
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("go env GOTMPDIR: %v", err))
		}
		return nil
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		if !os.IsNotExist(err) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not read %s: %v", tmp, err))
		}
		return nil
	}
	var removed []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "go-build") || !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || at.Sub(info.ModTime()) < TmpAge {
			continue
		}
		dir := filepath.Join(tmp, e.Name())
		if err := os.RemoveAll(dir); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not remove %s: %v", dir, err))
			continue
		}
		removed = append(removed, dir)
	}
	return removed
}

// existingDir is path where it is a directory, else the nearest directory
// above it that is: a GOCACHE rotated to but not yet built in does not
// exist, and free space is its volume's all the same.
func existingDir(path string) string {
	for {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// freshSibling is the next fresh sibling directory after dir: its numeric
// suffix raised by one (go-build-8 gives go-build-9), or -1 where it has
// none, past any that already exist.
func freshSibling(dir string) (string, error) {
	next := dir
	for range 100 {
		next = nextName(next)
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next, nil
		}
	}
	return "", fmt.Errorf("no fresh sibling directory after %s", dir)
}

// splitNumber splits name at its numeric suffix: go-build-8 gives go-build
// and 8. A name with none gives itself, 0 and false.
func splitNumber(name string) (stem string, n int, numbered bool) {
	if i := strings.LastIndex(name, "-"); i >= 0 {
		if num, err := strconv.Atoi(name[i+1:]); err == nil {
			return name[:i], num, true
		}
	}
	return name, 0, false
}

// nextName raises the numeric suffix of dir's last path element by one.
func nextName(dir string) string {
	if stem, n, ok := splitNumber(filepath.Base(dir)); ok {
		return filepath.Join(filepath.Dir(dir), stem+"-"+strconv.Itoa(n+1))
	}
	return dir + "-1"
}

// rotatedSibling reports whether dir is a directory a rotation of live
// could have stood aside: in live's parent, named as live is with its
// numeric suffix left off, bare or numbered.
func rotatedSibling(dir, live string) bool {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) != filepath.Dir(live) {
		return false
	}
	want, _, _ := splitNumber(filepath.Base(live))
	have, _, numbered := splitNumber(filepath.Base(dir))
	return have == want && (numbered || filepath.Base(dir) == want) && want != ""
}
