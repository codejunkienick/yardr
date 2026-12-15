package preview

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// checkMemory stops a preview whose process-group RSS has stood over
// the cap for the full hold: a watcher, not a hard limit.
func (s *Supervisor) checkMemory(ctx context.Context) {
	limit := s.MemLimit
	if limit <= 0 {
		limit = store.PreviewMemoryLimit
	}
	hold := s.MemoryHold
	if hold <= 0 {
		hold = defaultMemoryHold
	}
	s.mu.Lock()
	type target struct {
		app  string
		pgid int
	}
	var targets []target
	for app, pr := range s.running {
		targets = append(targets, target{app, pr.pgid})
	}
	s.mu.Unlock()
	now := time.Now()
	for _, t := range targets {
		rss, err := processGroupRSS(t.pgid)
		if err != nil || rss <= limit {
			s.mu.Lock()
			delete(s.over, t.app)
			s.mu.Unlock()
			continue
		}
		s.mu.Lock()
		since, seen := s.over[t.app]
		if !seen {
			s.over[t.app] = now
		}
		s.mu.Unlock()
		if seen && now.Sub(since) >= hold {
			s.mu.Lock()
			delete(s.over, t.app)
			s.mu.Unlock()
			s.stop(ctx, t.app, "memory")
		}
	}
}

// processGroupRSS sums the resident set size, in bytes, of every
// process in the group pgid. It reads ps's table: the one portable
// source on the yard's platforms, and the watcher samples it on its
// own tick, so its cost is the tick's, not a request's.
func processGroupRSS(pgid int) (int64, error) {
	out, err := exec.Command("ps", "-axo", "pgid=,rss=").Output()
	if err != nil {
		return 0, fmt.Errorf("preview: the process table is not read: %w", err)
	}
	var total int64
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		g, err1 := strconv.Atoi(f[0])
		rss, err2 := strconv.ParseInt(f[1], 10, 64)
		if err1 == nil && err2 == nil && g == pgid {
			total += rss << 10 // ps reports KiB
		}
	}
	return total, sc.Err()
}
