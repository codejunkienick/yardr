package diskkeep

import (
	"fmt"
	"os"
	"time"
)

// TrimAge is how long a Go build-cache entry may stand unused before it is
// taken. Go refreshes a used entry only after it is over an hour old; 90
// minutes therefore leaves 30 minutes of idle evidence and avoids entries a
// running build can still need.
const TrimAge = 90 * time.Minute

// trimCache removes idle entries from the live Go build cache. It acts only
// on an actual Go cache and only in Go's two-hex-digit entry directories.
func trimCache(rep *Report, dir string, at time.Time) uint64 {
	if !isGoCache(dir) {
		return 0
	}
	cacheRoot, err := os.OpenRoot(dir)
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("could not open GOCACHE %s: %v", dir, err))
		return 0
	}
	defer cacheRoot.Close()
	cutoff := at.Add(-TrimAge)
	var removed uint64
	for i := 0; i < 256; i++ {
		sub := fmt.Sprintf("%02x", i)
		info, err := cacheRoot.Lstat(sub)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not inspect GOCACHE entries in %s: %v", sub, err))
			continue
		}
		if !info.IsDir() {
			// A symlink in a numbered slot could point outside the cache.
			continue
		}
		subRoot, err := cacheRoot.OpenRoot(sub)
		if err != nil {
			if !os.IsNotExist(err) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("could not open GOCACHE entries in %s: %v", sub, err))
			}
			continue
		}
		openedInfo, err := subRoot.Stat(".")
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not inspect GOCACHE entries in %s: %v", sub, err))
			_ = subRoot.Close()
			continue
		}
		// The path may have changed after Lstat, so use only the directory we checked.
		if !os.SameFile(info, openedInfo) {
			_ = subRoot.Close()
			continue
		}
		listing, err := subRoot.Open(".")
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not read GOCACHE entries in %s: %v", sub, err))
			_ = subRoot.Close()
			continue
		}
		entries, err := listing.ReadDir(-1)
		closeErr := listing.Close()
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not read GOCACHE entries in %s: %v", sub, err))
			_ = subRoot.Close()
			continue
		}
		if closeErr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not close GOCACHE entries in %s: %v", sub, closeErr))
		}
		for _, entry := range entries {
			info, err := subRoot.Lstat(entry.Name())
			if err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("could not inspect GOCACHE entry %s/%s: %v", sub, entry.Name(), err))
				continue
			}
			if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
				continue
			}
			if err := subRoot.Remove(entry.Name()); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("could not trim GOCACHE entry %s/%s: %v", sub, entry.Name(), err))
				continue
			}
			removed += uint64(info.Size())
		}
		if err := subRoot.Close(); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("could not close GOCACHE entries in %s: %v", sub, err))
		}
	}
	return removed
}
