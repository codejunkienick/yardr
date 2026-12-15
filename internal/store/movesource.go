package store

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// SourceMove counts what MoveSourceRecords folded from one source into
// another: hooks, identities (of crew, of users, and of the crew members of
// linked yards that senders are mapped to), crew grants, subscriptions and
// thread participation. Links move by MoveLinkSource, which the caller runs
// beside this.
type SourceMove struct {
	Hooks         int `json:"hooks"`
	Identities    int `json:"identities"`
	Grants        int `json:"grants"`
	Subscriptions int `json:"subscriptions"`
	Threads       int `json:"threads"`
}

// Moved reports whether anything was folded.
func (m *SourceMove) Moved() bool {
	return m.Hooks+m.Identities+m.Grants+m.Subscriptions+m.Threads > 0
}

// MoveSourceRecords folds a yard's records under source from into source
// to, in one write: hooks, the identities of crew and users, crew grants
// (open_threads, set_state), subscriptions (crew, users, groups) and thread
// participation. Links are MoveLinkSource's, which the caller runs
// beside this; hook events already logged stay as they are.
//
// Where both names hold the same thing it is kept once: an identity the
// two share must agree, grants merge, identical subscriptions collapse,
// and a thread followed under both keeps the participation it has under
// to. Anything else under from moves to to. With nothing under from,
// nothing is written. Moving a source's records is the operator's to do
// (operatorOnly).
func (s *Store) MoveSourceRecords(ctx context.Context, from, to, actor string) (*SourceMove, error) {
	if err := checkRecordsMove(from, to); err != nil {
		return nil, err
	}
	var out *SourceMove
	err := s.write(func(w *wtx) (err error) {
		out, err = w.moveSourceRecords(ctx, from, to, actor)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// checkRecordsMove refuses the sources a fold of records is not made
// between: an empty name, the same source twice, and a name no source has.
func checkRecordsMove(from, to string) error {
	if from == "" || to == "" {
		return fmt.Errorf("move records from a source to a source, not from %q to %q", from, to)
	}
	if from == to {
		return fmt.Errorf("move records from %s to itself: give two sources", from)
	}
	return checkName("source", to)
}

// moveSourceRecords is MoveSourceRecords inside the transaction, on sources
// checkRecordsMove has passed, so that an approved run ask folds the records
// in the write that records its approval. From a session's or a crew
// member's pane the actor is the pane's (paneAuthor).
func (w *wtx) moveSourceRecords(ctx context.Context, from, to, actor string) (*SourceMove, error) {
	paneActor, paneErr := paneAuthor(w.Tx, callerOf(ctx), actor)
	if paneErr != nil {
		return nil, paneErr
	}
	actor = paneActor
	if err := w.may(ctx, actor, ActMoveSource, Object{Kind: KindSource, Name: from, To: to}); err != nil {
		return nil, err
	}
	// The fold moves what links hold of the source (movePeerIdentities):
	// its writes are told here, at the fold, from the links as they stood
	// before it and as it leaves them (runask_stale.go).
	before := map[string]*Peer{}
	if err := each(w.Tx, bPeers, "", func(_ []byte, p *Peer) error {
		before[p.Name] = clonePeer(p)
		return nil
	}); err != nil {
		return nil, err
	}
	crewBefore, err := w.crewClones()
	if err != nil {
		return nil, err
	}
	m, err := foldRecords(w.Tx, from, to, false)
	if err != nil {
		return nil, err
	}
	if m.peerIdentities > 0 {
		if err := each(w.Tx, bPeers, "", func(_ []byte, p *Peer) error {
			return w.tellPeerStale(p.Name, before[p.Name], p, actor)
		}); err != nil {
			return nil, err
		}
	}
	// The fold's crew grants are told here, from the members as they stood
	// before it but with the identities it leaves them: an identity the
	// fold moves tells no identity card, a crew member's or a user's, and
	// the re-read refuses a card the move made stale.
	if m.Grants > 0 {
		if err := each(w.Tx, bCrew, "", func(_ []byte, r *CrewMember) error {
			crewBefore[r.Name].Identities = r.Identities
			return w.tellCrewStale(r.Name, crewBefore[r.Name], r, actor)
		}); err != nil {
			return nil, err
		}
	}
	return &m.SourceMove, nil
}

// recordsFold is what a fold of the records of one source into another did,
// or, run dry, would do: the counts MoveSourceRecords reports, with the
// identities told apart by whose they are.
type recordsFold struct {
	SourceMove
	crewIdentities, userIdentities, peerIdentities int
}

// foldRecords is the fold MoveSourceRecords makes, in the order it makes it.
// Run dry it changes nothing and counts, and refuses what a fold would
// refuse, so that a card can show the fold by running it.
func foldRecords(tx *bolt.Tx, from, to string, dry bool) (*recordsFold, error) {
	out := &recordsFold{}
	err := foldClash(tx, from, to)
	if err != nil {
		return nil, err
	}
	if out.Hooks, err = moveHookSource(tx, from, to, dry); err != nil {
		return nil, err
	}
	if out.crewIdentities, out.Grants, err = moveCrewIdentitiesAndGrants(tx, from, to, dry); err != nil {
		return nil, err
	}
	if out.userIdentities, err = moveUserIdentities(tx, from, to, dry); err != nil {
		return nil, err
	}
	if out.peerIdentities, err = movePeerIdentities(tx, from, to, dry); err != nil {
		return nil, err
	}
	out.Identities = out.crewIdentities + out.userIdentities + out.peerIdentities
	if out.Subscriptions, err = moveSubscriptions(tx, from, to, dry); err != nil {
		return nil, err
	}
	if out.Threads, err = moveParticipation(tx, from, to, dry); err != nil {
		return nil, err
	}
	return out, nil
}

// foldClash refuses, before anything moves, a fold after which one sender in
// to would name two speakers, where to hears by identity (from "": as it is).
func foldClash(tx *bolt.Tx, from, to string) error {
	if _, d, err := sourceIn(tx, to); err != nil || !d.HearsByIdentity() {
		return nil
	}
	held := map[string]Identity{}                                // What each speaker holds in to after the fold.
	add := func(speaker string, ids map[string]Identity) error { // Always nil, so that each can return it.
		held[speaker] = cmp.Or(ids[from], held[speaker], ids[to])
		return nil
	}
	if err := cmp.Or(
		each(tx, bUsers, "", func(_ []byte, u *User) error { return add("user "+u.Name, u.Identities) }),
		each(tx, bCrew, "", func(_ []byte, r *CrewMember) error { return add("crew member "+r.Name, r.Identities) }),
		each(tx, bPeers, "", func(_ []byte, p *Peer) error {
			for _, i := range p.Identities {
				add(i.Speaker(p.Name), map[string]Identity{i.Source: {ID: i.ID}})
			}
			return nil
		}),
	); err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(held))
	for i, a := range names {
		for _, b := range names[:i] {
			if held[a].overlaps(held[b]) {
				if from == "" {
					return fmt.Errorf("source %s hears by identity, but %s and %s would both name one sender in it: give one another identity, then add the source again", to, b, a)
				}
				return fmt.Errorf("fold of %s into %s: %s and %s would both name one sender in %s: give one another identity, then move again", from, to, b, a, to)
			}
		}
	}
	return nil
}

// moveHookSource points the hooks of from at to.
func moveHookSource(tx *bolt.Tx, from, to string, dry bool) (int, error) {
	var all []Hook
	if err := each(tx, bHooks, "", func(_ []byte, h *Hook) error {
		all = append(all, *h)
		return nil
	}); err != nil {
		return 0, err
	}
	n := 0
	for i := range all {
		h := &all[i]
		if h.Source != from {
			continue
		}
		h.Source = to
		if !dry {
			if err := put(tx, bHooks, h.Name, h); err != nil {
				return 0, err
			}
		}
		n++
	}
	return n, nil
}

// moveCrewIdentitiesAndGrants moves the identities of from to to and
// merges the grants. It returns the identities moved and the crew
// members whose grants changed. An identity under both names must
// agree, else the whole move is refused naming the crew member.
func moveCrewIdentitiesAndGrants(tx *bolt.Tx, from, to string, dry bool) (identities, grants int, err error) {
	var all []CrewMember
	if err := each(tx, bCrew, "", func(_ []byte, r *CrewMember) error {
		all = append(all, *r)
		return nil
	}); err != nil {
		return 0, 0, err
	}
	for i := range all {
		r := &all[i]
		changed := false
		if id, ok := r.Identities[from]; ok {
			if have, both := r.Identities[to]; both {
				if have != id {
					return 0, 0, fmt.Errorf("crew member %s has one %s identity and another %s identity: give it one (yardr crew identity %s --source %s ...), then move again", r.Name, from, to, r.Name, to)
				}
				delete(r.Identities, from)
			} else {
				if r.Identities == nil {
					r.Identities = map[string]Identity{}
				}
				r.Identities[to] = id
				delete(r.Identities, from)
			}
			identities++
			changed = true
		}
		grantsChanged := false
		for _, setting := range []string{OpenThreads, SetState} {
			may := r.sources(setting)
			if !slices.Contains(may, from) {
				continue
			}
			keep := slices.DeleteFunc(may, func(s string) bool { return s == from })
			if !slices.Contains(keep, to) {
				keep = append(keep, to)
			}
			slices.Sort(keep)
			if r.Config == nil {
				r.Config = map[string]any{}
			}
			r.Config[setting] = strings.Join(keep, ",")
			grantsChanged = true
		}
		if grantsChanged {
			grants++
			changed = true
		}
		if !changed {
			continue
		}
		r.Revision = newRevision()
		if !dry {
			if err := put(tx, bCrew, r.Name, r); err != nil {
				return 0, 0, err
			}
		}
	}
	return identities, grants, nil
}

// moveUserIdentities moves the users' identities of from to to, as
// moveCrewIdentitiesAndGrants moves the crew's, and returns how many.
func moveUserIdentities(tx *bolt.Tx, from, to string, dry bool) (int, error) {
	var all []User
	if err := each(tx, bUsers, "", func(_ []byte, u *User) error {
		all = append(all, *u)
		return nil
	}); err != nil {
		return 0, err
	}
	n := 0
	for i := range all {
		u := &all[i]
		id, ok := u.Identities[from]
		if !ok {
			continue
		}
		if have, both := u.Identities[to]; both && have != id {
			return 0, fmt.Errorf("user %s has one %s identity and another %s identity: give them one (yardr user identity %s --source %s ...), then move again", u.Name, from, to, u.Name, to)
		}
		u.Identities[to] = id
		delete(u.Identities, from)
		if !dry {
			if err := put(tx, bUsers, u.Name, u); err != nil {
				return 0, err
			}
		}
		n++
	}
	return n, nil
}

// movePeerIdentities moves the identities the links hold of from to to, as
// moveUserIdentities moves the users', and returns how many. A crew member
// of a peer's yard that has one id under from and another under to is
// refused, naming it; the same id under both is kept once. Left behind they
// would map a sender in a source that no delivery names any more.
func movePeerIdentities(tx *bolt.Tx, from, to string, dry bool) (int, error) {
	var all []Peer
	if err := each(tx, bPeers, "", func(_ []byte, p *Peer) error {
		if slices.ContainsFunc(p.Identities, func(i PeerIdentity) bool { return i.Source == from }) {
			all = append(all, *p)
		}
		return nil
	}); err != nil {
		return 0, err
	}
	n := 0
	for i := range all {
		p := &all[i]
		for j, id := range p.Identities {
			if id.Source != from {
				continue
			}
			if at := slices.IndexFunc(p.Identities, func(have PeerIdentity) bool { return have.Source == to && have.Crew == id.Crew }); at >= 0 && p.Identities[at].ID != id.ID {
				return 0, fmt.Errorf("%s@%s has one %s identity and another %s identity: give it one (yardr peer identity %s %s --source %s ...), then move again", id.Crew, p.Name, from, to, p.Name, id.Crew, to)
			}
			p.Identities[j].Source = to
			n++
		}
		slices.SortFunc(p.Identities, comparePeerIdentity)
		p.Identities = slices.Compact(p.Identities)
		if !dry {
			if err := put(tx, bPeers, p.Name, p); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

// moveSubscriptions points the subscriptions of from at to, keeping one
// copy of what is then identical. It returns the subscriptions that
// pointed at from, whether kept or collapsed.
func moveSubscriptions(tx *bolt.Tx, from, to string, dry bool) (int, error) {
	n := 0
	// moveOne returns the subscriptions with from pointed at to and
	// duplicates dropped, and whether anything changed.
	moveOne := func(subs []Subscription) ([]Subscription, bool) {
		changed := false
		var out []Subscription
		for _, sub := range subs {
			if sub.Source == from {
				sub.Source = to
				n++
				changed = true
			}
			if slices.ContainsFunc(out, sub.same) {
				changed = true
				continue
			}
			out = append(out, sub)
		}
		if len(out) == 0 && len(subs) > 0 {
			return nil, true
		}
		return out, changed
	}
	var crews []CrewMember
	if err := each(tx, bCrew, "", func(_ []byte, r *CrewMember) error {
		crews = append(crews, *r)
		return nil
	}); err != nil {
		return 0, err
	}
	for i := range crews {
		r := &crews[i]
		subs, changed := moveOne(r.Subscriptions)
		if !changed {
			continue
		}
		r.Subscriptions = subs
		r.Revision = newRevision()
		if !dry {
			if err := put(tx, bCrew, r.Name, r); err != nil {
				return 0, err
			}
		}
	}
	var users []User
	if err := each(tx, bUsers, "", func(_ []byte, u *User) error {
		users = append(users, *u)
		return nil
	}); err != nil {
		return 0, err
	}
	for i := range users {
		u := &users[i]
		subs, changed := moveOne(u.Subscriptions)
		if !changed {
			continue
		}
		u.Subscriptions = subs
		if !dry {
			if err := put(tx, bUsers, u.Name, u); err != nil {
				return 0, err
			}
		}
	}
	var groups []Group
	if err := each(tx, bGroups, "", func(_ []byte, g *Group) error {
		groups = append(groups, *g)
		return nil
	}); err != nil {
		return 0, err
	}
	for i := range groups {
		g := &groups[i]
		subs, changed := moveOne(g.Subscriptions)
		if !changed {
			continue
		}
		g.Subscriptions = subs
		if !dry {
			if err := put(tx, bGroups, g.Name, g); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

// moveParticipation re-keys the participations of from under to. A
// thread followed under both keeps the one under to.
func moveParticipation(tx *bolt.Tx, from, to string, dry bool) (int, error) {
	type entry struct {
		key string
		p   Participation
	}
	var all []entry
	if err := each(tx, bThreads, "", func(k []byte, p *Participation) error {
		all = append(all, entry{string(k), *p})
		return nil
	}); err != nil {
		return 0, err
	}
	n := 0
	b := tx.Bucket(bThreads)
	for _, e := range all {
		member, source, thread, ok := splitThreadKey(e.key)
		if !ok || source != from {
			continue
		}
		n++
		if dry {
			continue
		}
		target := threadKey(member, to, thread)
		if b.Get([]byte(target)) != nil {
			if err := b.Delete([]byte(e.key)); err != nil {
				return 0, err
			}
			continue
		}
		e.p.Source = to
		if err := put(tx, bThreads, target, e.p); err != nil {
			return 0, err
		}
		if err := b.Delete([]byte(e.key)); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// splitThreadKey is the crew member, source and thread of a bThreads key.
func splitThreadKey(key string) (member, source, thread string, ok bool) {
	parts := strings.SplitN(key, "\x00", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}
