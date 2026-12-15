package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// memberStates is the edge's word on where the yard's teammates stand, asked
// at most once in every and shared, a failure too, as limits.Reader shares
// what a provider says: Teammates is read on every event of the yard, and the
// edge is a service across the network. One read asks while the rest wait for
// its answer, which edgelink bounds; the ask belongs to no caller, so one that
// gives up does not spoil it for the next.
type memberStates struct {
	ask   func(context.Context) (map[string]store.Teammate, error)
	every time.Duration
	log   *slog.Logger

	mu   sync.Mutex
	at   time.Time
	rows map[string]store.Teammate
	err  error
}

// memberStatesFor answers for the store (SetMemberStates) where the yard's
// teammates stand at the edge, which the carrier reaches for every member call.
func memberStatesFor(c *config.Config, st *store.Store, log *slog.Logger) store.MemberStates {
	door := &carrier{st: st, home: c.Home}
	return (&memberStates{ask: door.readMemberStates, every: time.Minute, log: log}).read
}

// read is the store's MemberStates: the last answer while it stands, else one ask.
func (m *memberStates) read(context.Context) (map[string]store.Teammate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.at) >= m.every {
		m.rows, m.err = m.ask(context.Background())
		m.at = time.Now()
		if m.err != nil && !errors.Is(m.err, errNoEdge) {
			m.log.Warn("edge: the teammates' states are not read; each reads unknown unless paired", "err", m.err)
		}
	}
	return m.rows, m.err
}
