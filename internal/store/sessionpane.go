package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// SessionScreen is what a running session's pane shows: its visible screen,
// with the terminal's styling left in as SGR escapes.
type SessionScreen struct {
	Screen string `json:"screen"`
}

// PaneReader reads a pane's visible screen, styled: the read SessionScreen
// answers with. The process that owns the store registers it
// (SetPaneReader); a store no server owns has none.
type PaneReader interface {
	PaneScreen(ctx context.Context, pane string) (string, error)
}

// SetPaneReader tells the store how its owning process reads a pane's
// screen, as SetPackReader tells it how it reads the packs yardr embeds. A
// store no server owns has none, and refuses a screen read, naming the server.
func (s *Store) SetPaneReader(r PaneReader) { s.paneReader = r }

// SessionScreen answers what the session's pane shows: the visible screen
// of the session session names, with its ANSI styling, read passively — the
// read moves nothing in the pane (docs/groups.md "How a pane is read").
// session is a session id, the herdr agent name of a live session
// (starting or running), or a crew member's name, in that order: an agent
// name is the name the board shows, a crew member's its own session's
// screen. It is the operator's call
// (rpc.OperatorCalls): on the socket the operator's alone, and on the
// listener a device of an operator's. A screen can show what an agent
// printed, a secret among it.
func (s *Store) SessionScreen(ctx context.Context, session string) (*SessionScreen, error) {
	pane, err := s.sessionPane(ctx, session)
	if err != nil {
		return nil, err
	}
	if s.paneReader == nil {
		return nil, fmt.Errorf("session %s: no server has registered a pane reader on this store", session)
	}
	screen, err := s.paneReader.PaneScreen(ctx, pane)
	if err != nil {
		return nil, err
	}
	return &SessionScreen{Screen: screen}, nil
}

// SessionInterrupt is what InterruptSession answers: the interrupt key was
// sent to the session's agent.
type SessionInterrupt struct {
	Sent bool `json:"sent"`
}

// Interrupter soft-stops a working agent through its runner:
// it sends the harness's proven
// interrupt key (Escape) once, never ending the pane or process, and
// reports whether it sent it. The process that owns the store registers
// it (SetInterrupter); a store no server owns has none.
type Interrupter interface {
	InterruptAgent(ctx context.Context, handle map[string]any) (sent bool, err error)
}

// SetInterrupter tells the store how its owning process soft-interrupts an
// agent, as SetPaneReader does for a screen read.
func (s *Store) SetInterrupter(i Interrupter) { s.interrupter = i }

// InterruptSession soft-cancels the turn of the running session session
// names (a session id, a live session's herdr agent name, or a crew
// member's name, as SessionScreen takes it) by sending its harness's
// interrupt key once through the runner. It is refused for a session that
// is not running, has no pane, or whose runner or harness has no proven
// key, and where the agent reads idle, at a dialog or a login screen, or
// is not offering the key: nothing is sent then. It is the operator's call
// (rpc.OperatorCalls).
func (s *Store) InterruptSession(ctx context.Context, session string) (*SessionInterrupt, error) {
	h, what, live, err := s.sessionHandle(ctx, session)
	if err != nil {
		return nil, err
	}
	if !live {
		return nil, fmt.Errorf("%s is not running; only a running agent's turn is interrupted", what)
	}
	if pane, _ := h["pane"].(string); pane == "" {
		return nil, fmt.Errorf("%s has no pane to interrupt", what)
	}
	if s.interrupter == nil {
		return nil, fmt.Errorf("%s: no server has registered an interrupter on this store", what)
	}
	sent, err := s.interrupter.InterruptAgent(ctx, h)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if !sent {
		return nil, fmt.Errorf("%s was sent no interrupt: its agent is not working, is at a dialog or a login screen, or its runner or harness has no proven interrupt key", what)
	}
	return &SessionInterrupt{Sent: true}, nil
}

// NudgeStalled is a key of a session's handle: when a send of yardr's into
// the session stalled, which may have left a person's words in its input.
// While it stands yardr types nothing into the session. It holds the time,
// never the text, and ends with the session.
const NudgeStalled = "nudge_stalled_at"

// ClearNudgeHold lifts the hold on the session session names, a bead
// session's id or a crew member's name (all of its sessions), and says
// whether there was one. The person who calls it has looked at the pane first,
// so it is the operator's call (rpc.Access).
func (s *Store) ClearNudgeHold(ctx context.Context, session string) (lifted bool, err error) {
	lift := func(h map[string]any) { lifted = lifted || h[NudgeStalled] != nil; delete(h, NudgeStalled) }
	if _, err = s.GetSession(ctx, session); err == nil {
		err = s.changeSession(session, func(_ *wtx, st *Session) error { lift(st.Handle); return nil })
		return lifted, err
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	r, err := s.GetCrew(ctx, session)
	if err != nil {
		return false, err
	}
	for _, user := range append([]string{""}, slices.Sorted(maps.Keys(r.Conversations))...) {
		if r.Session(user).Handle[NudgeStalled] == nil {
			continue
		}
		if err = s.changeCrewSession(session, user, func(_ *wtx, _ *CrewMember, st *CrewSession) error { lift(st.Handle); return nil }); err != nil {
			break
		}
	}
	return lifted, err
}

// sessionPane is the pane of the session session names (sessionHandle);
// a session without a pane is refused.
func (s *Store) sessionPane(ctx context.Context, session string) (string, error) {
	h, what, _, err := s.sessionHandle(ctx, session)
	if err != nil {
		return "", err
	}
	if pane, _ := h["pane"].(string); pane != "" {
		return pane, nil
	}
	return "", fmt.Errorf("%s has no pane", what)
}

// sessionHandle is the runner handle of the session session names, with
// how a refusal names it and whether it is live: a session id first, else
// the herdr agent name of one live session, else a crew member's name,
// whose own session's handle it is. The agent name is read through the
// live index, so a finished session's no longer names it. An agent name
// shared by two live sessions is refused and names both; an unmatched name
// is not found.
func (s *Store) sessionHandle(ctx context.Context, session string) (handle map[string]any, what string, live bool, err error) {
	sess, err := s.GetSession(ctx, session)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, "", false, err
	}
	if err == nil {
		return sess.Handle, "session " + session, sess.State == "running" && !sess.Manual(), nil
	}
	type match struct {
		id, agent string
		handle    map[string]any
		running   bool
	}
	var matches []match
	if err := s.read(func(tx *bolt.Tx) error {
		live, err := s.liveSessions(tx, "")
		if err != nil {
			return err
		}
		for _, l := range live {
			if agent, _ := l.Handle["agent"].(string); agent != "" && agent == session {
				matches = append(matches, match{l.ID, session, l.Handle, l.State == "running" && !l.Manual()})
			}
		}
		return nil
	}); err != nil {
		return nil, "", false, err
	}
	crew, err := s.Crew(ctx)
	if err != nil {
		return nil, "", false, err
	}
	// A crew member's line session and each user's conversation session
	// are agents of their own: a bridge names the one it talks to.
	for _, r := range crew {
		for _, user := range append([]string{""}, slices.Sorted(maps.Keys(r.Conversations))...) {
			cs := r.Session(user)
			if agent, _ := cs.Handle["agent"].(string); agent != "" && agent == session && cs.Live() {
				matches = append(matches, match{"crew member " + r.Name, session, cs.Handle, true})
			}
		}
	}
	if len(matches) > 1 {
		ids := make([]string, len(matches))
		for i, m := range matches {
			ids[i] = m.id
		}
		return nil, "", false, fmt.Errorf("agent name %s names live sessions %s", session, strings.Join(ids, ", "))
	}
	if len(matches) == 1 {
		return matches[0].handle, "session " + session, matches[0].running, nil
	}
	r, err := s.GetCrew(ctx, session)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, "", false, fmt.Errorf("session %s: %w", session, ErrNotFound)
		}
		return nil, "", false, err
	}
	// The member's line session, else the one conversation session live;
	// several are refused naming their agents, never guessed at.
	cs := r.Session("")
	if !cs.Live() {
		var agents []string
		var only CrewSession
		for _, user := range slices.Sorted(maps.Keys(r.Conversations)) {
			if c := r.Conversations[user]; c.Live() {
				a, _ := c.Handle["agent"].(string)
				agents = append(agents, a)
				only = c
			}
		}
		switch {
		case len(agents) == 1:
			cs = only
		case len(agents) > 1:
			return nil, "", false, fmt.Errorf("crew member %s has no live line session and live conversation sessions %s; name one", session, strings.Join(agents, ", "))
		}
	}
	return cs.Handle, "crew member " + session, cs.Live(), nil
}
