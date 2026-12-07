package store

import (
	"runtime"
	"strings"
	"testing"
)

func TestKeyedLocksSerializeOnlyTheSameKey(t *testing.T) {
	t.Parallel()
	var locks keyedLocks
	first := locks.lock("ask one")
	started := make(chan struct{})
	secondHeld := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		close(started)
		unlock := locks.lock("ask one")
		close(secondHeld)
		unlock()
		close(secondDone)
	}()
	<-started
	for {
		locks.mu.Lock()
		refs := locks.locks["ask one"].refs
		locks.mu.Unlock()
		if refs == 2 {
			break
		}
		runtime.Gosched()
	}
	select {
	case <-secondHeld:
		t.Fatal("the second operation entered while the first held the key")
	default:
	}
	other := locks.lock("ask two")
	other()
	first()
	<-secondDone
	locks.mu.Lock()
	remaining := len(locks.locks)
	locks.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("key locks left behind: %d", remaining)
	}
}

// lockAsk resolves every accepted bead spelling (exact handle, lowercase UUID,
// uppercase UUID, and unique handle prefix) to the bead's canonical UUID so
// concurrent callers using different spellings serialize on one key.
func TestLockAskSerializesEveryBeadSpelling(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	b, err := y.GetBead(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	s := y.Store
	// Give the bead a 5-character handle suffix so a 4-character prefix is a
	// distinct accepted spelling alongside the full handle and UUID forms.
	longHandle := b.ID + "z"
	if err := s.write(func(w *wtx) error {
		row, err := w.loadBead(b.UUID)
		if err != nil {
			return err
		}
		if err := w.Bucket(bHandles).Delete([]byte(row.ID)); err != nil {
			return err
		}
		row.ID = longHandle
		if err := put(w.Tx, bBeads, row.UUID, row); err != nil {
			return err
		}
		return w.Bucket(bHandles).Put([]byte(longHandle), []byte(row.UUID))
	}); err != nil {
		t.Fatal(err)
	}

	key := askLockKey(b.UUID, 7)
	spellings := []struct {
		name string
		ref  string
	}{
		{"uuid", b.UUID},
		{"upper-uuid", strings.ToUpper(b.UUID)},
		{"handle", longHandle},
		{"handle-prefix", b.ID},
	}
	for _, tc := range spellings {
		t.Run(tc.name, func(t *testing.T) {
			first := s.lockAsk(longHandle, 7)
			entered := make(chan struct{})
			done := make(chan struct{})
			go func() {
				unlock := s.lockAsk(tc.ref, 7)
				close(entered)
				unlock()
				close(done)
			}()
			for {
				s.askLocks.mu.Lock()
				l := s.askLocks.locks[key]
				refs := 0
				if l != nil {
					refs = l.refs
				}
				s.askLocks.mu.Unlock()
				if refs == 2 {
					break
				}
				runtime.Gosched()
			}
			select {
			case <-entered:
				t.Fatalf("caller using %s (%q) entered while handle held the lock", tc.name, tc.ref)
			default:
			}
			first()
			<-done
		})
	}
}
