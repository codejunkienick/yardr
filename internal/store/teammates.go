// The yard's teammates as one call reads them and one call files the
// removal of: the standing web_jwt_users mapping joined to its users and
// devices (Teammates), and the run ask that removes one
// (UninviteTeammate). Both are the operator's calls
// (rpc.OperatorCalls): on the socket a read from the yard's machine and a
// filing any asker may make, as AskNew is, and on the listener a device
// of an operator's.
package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// TeammateDevice is one device of a teammate's row: its name and when it
// last made a call, sealed or plain, nil for never. Where the call came from
// is no device's business, so LastFrom is not told.
type TeammateDevice struct {
	Name     string     `json:"name"`
	LastUsed *time.Time `json:"last_used,omitempty"`
}

// Teammate is one row of Teammates: one address of the standing
// web_jwt_users mapping with its user and devices. A user with two mapped
// addresses stands in two rows. It is built explicitly, and never from a
// User whole: the user's EnvFile, cursors, subscriptions and push record
// are no device's business, an operator's included.
type Teammate struct {
	Name      string           `json:"name"`
	Role      string           `json:"role"`
	Email     string           `json:"email"`
	InvitedBy string           `json:"invited_by"`
	InvitedAt time.Time        `json:"invited_at"`
	Devices   []TeammateDevice `json:"devices"`
	State     string           `json:"state"`
	Mailed    *time.Time       `json:"mailed,omitempty"`
	Says      string           `json:"says"`
}

// The states of a teammate (Teammate.State).
const (
	TeammateInvited  = "invited"
	TeammateAccepted = "accepted"
	TeammatePaired   = "paired"
	TeammateUnknown  = "unknown"
)

// MemberStates answers the edge's word on the yard's addresses, by address, or
// why it has none: a Teammate's State and Mailed, as the owning process gives it.
type MemberStates func(ctx context.Context) (map[string]Teammate, error)

// SetMemberStates tells the store how its owning process asks the edge.
func (s *Store) SetMemberStates(m MemberStates) { s.memberStates = m }

// teammateState is the one word of where a teammate stands, for every client:
// paired where a device of theirs stands, else the edge's word, else unknown.
func teammateState(devices []TeammateDevice, edge Teammate) string {
	if len(devices) > 0 {
		return TeammatePaired
	}
	return or(edge.State, TeammateUnknown)
}

// teammateSays words a teammate's state once for every client: an invited
// address the edge mailed nothing at may have an account there already, and
// paired, invited (mailed), unknown and any newer state read as themselves.
func teammateSays(state string, mailed *time.Time) string {
	switch {
	case state == TeammateInvited && mailed == nil:
		return "invited, no mail sent: they may have an account already"
	case state == TeammateAccepted:
		return "accepted, no device yet"
	case state == "":
		return TeammateUnknown
	}
	return state
}

// Teammates lists the yard's teammates: one row per address of the
// standing web_jwt_users mapping, joined to its user and devices, in
// address order. Each says where it stands: paired with a device, else as
// the edge says (invited or accepted, and when it last mailed them), else
// unknown. A mapped name with no user record is omitted and logged without
// its address: invite and removal write the two together, so an orphan
// mapping is yard damage, and the mapping is set by hand too.
func (s *Store) Teammates(ctx context.Context) ([]Teammate, error) {
	var edge map[string]Teammate
	if ask := s.memberStates; ask != nil {
		edge, _ = ask(ctx) // before the read, since it may wait on the net; no answer is no word
	}
	out := []Teammate{}
	var orphans []string
	err := s.read(func(tx *bolt.Tx) error {
		w := &wtx{Tx: tx, store: s}
		mapping, _, err := w.webJWTUsers()
		if err != nil {
			return fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
		}
		for _, email := range slices.Sorted(maps.Keys(mapping)) {
			u, err := getUser(tx, mapping[email])
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					orphans = append(orphans, mapping[email])
					continue
				}
				return err
			}
			devices := []TeammateDevice{}
			if err := each(tx, bDevices, u.Name+"\x00", func(_ []byte, d *deviceRecord) error {
				devices = append(devices, TeammateDevice{Name: d.Name, LastUsed: d.LastUsed})
				return nil
			}); err != nil {
				return err
			}
			state := teammateState(devices, edge[email])
			out = append(out, Teammate{
				Name:      u.Name,
				Role:      u.RoleOf(),
				Email:     email,
				InvitedBy: u.CreatedBy,
				InvitedAt: u.CreatedAt,
				Devices:   devices,
				State:     state,
				Mailed:    edge[email].Mailed,
				Says:      teammateSays(state, edge[email].Mailed),
			})
		}
		return nil
	})
	if log := s.log.Load(); err == nil && log != nil {
		slices.Sort(orphans)
		for _, name := range slices.Compact(orphans) {
			log.Warn("teammate mapping has no user record", "user", name)
		}
	}
	return out, err
}

// Filed is what a filing call filed (UninviteTeammate, InviteTeammate,
// DevicePairAskOwn): the bead and the ask on it, or for InviteTeammate's
// preview the card's sentences alone, with nothing filed.
type Filed struct {
	Bead string   `json:"bead,omitempty"`
	Ask  uint64   `json:"ask,omitempty"`
	Does []string `json:"does,omitempty"`
}

// UninviteTeammate files the removal of the teammate user: the run ask
// `user uninvite <user>` on a new bead, addressed to the yard's operator,
// as AskNew files it. The card it makes is the same card a run ask of
// `user uninvite <user>` makes, and approval,
// the edge-first removal and the retry are that card's built path.
//
// It files the ask and no more. The card refuses a user the yard has
// not, and one no mapping names (a plain user, whose removal is user
// rm's), and a refused ask files nothing; a caller files another
// teammate's removal, never their own user's.
func (s *Store) UninviteTeammate(ctx context.Context, user, actor string) (*Filed, error) {
	if user != "" && user == actor {
		return nil, fmt.Errorf("user %s is the caller: file the removal of another teammate, not of the user filing it", user)
	}
	var to string
	err := s.read(func(tx *bolt.Tx) (err error) {
		to, err = operatorTo(tx, actor)
		return err
	})
	if err != nil {
		return nil, err
	}
	made, err := s.AskNew(ctx, NewBead{Priority: DefaultPriority}, Ask{
		Question: fmt.Sprintf("Remove %s as a teammate?", user),
		To:       to,
		Context:  []string{"Approval reports the removal to the edge first, then removes the user and the mapping."},
		Run:      &AskRun{Argv: []string{"user uninvite " + user}},
	}, actor)
	if err != nil {
		return nil, err
	}
	return &Filed{Bead: made.Bead.ID, Ask: made.Ask}, nil
}

// operatorTo is whom a teammate card is addressed to: the operator the
// setting names, else the first operator, else the caller, whose card is
// then refused with its reason.
func operatorTo(tx *bolt.Tx, actor string) (string, error) {
	ops, err := operatorsIn(tx)
	if err != nil {
		return "", err
	}
	setting, err := operatorIn(tx)
	return or(ops.as(setting), actor), err
}

// InviteTeammate files the run ask `user invite <name> --email <email>
// --role <role>` (role "" a member), with --crew-talk yes where crewTalk
// says (left out, it is a member's no and an operator's yes), on a new bead
// addressed to the operator, as UninviteTeammate files a removal; the row's
// parse makes it the card's one stored form. With preview it files nothing
// and answers the card's sentences, or the filing's refusal (a name taken,
// an address mapped, no edge), read as the filing's write reads them. The
// card is read again at filing and at approval: a stale preview admits no one.
func (s *Store) InviteTeammate(ctx context.Context, name, email, role string, crewTalk, preview bool, actor string) (*Filed, error) {
	argv := []string{"user", "invite", name, "--email", email, "--role", or(role, RoleMember)}
	if err := oneWords(argv[2], argv[4], argv[6]); err != nil {
		return nil, err
	}
	if crewTalk {
		argv = append(argv, "--crew-talk", "yes")
	}
	var to string
	var card *AskRun
	err := s.read(func(tx *bolt.Tx) (err error) {
		if to, err = operatorTo(tx, actor); err != nil || !preview {
			return err
		}
		if actor, err = paneAuthor(tx, callerOf(ctx), actor); err == nil {
			card, err = (&wtx{Tx: tx, store: s}).askedRun(ctx, AskRun{Argv: argv}, to, actor)
		}
		return err
	})
	switch {
	case err != nil:
		return nil, err
	case preview:
		return &Filed{Does: card.Does}, nil
	}
	made, err := s.AskNew(ctx, NewBead{Priority: DefaultPriority}, Ask{
		Question: fmt.Sprintf("Invite %s as a teammate?", name),
		To:       to,
		Context:  []string{"Approval adds the user and the mapping, then reports the invite to the edge."},
		Run:      &AskRun{Argv: argv},
	}, actor)
	if err != nil {
		return nil, err
	}
	return &Filed{Bead: made.Bead.ID, Ask: made.Ask}, nil
}

// oneWords refuses a value put in a filed command's words that is not one
// word or reads as a flag: the row's parse joins the words with spaces, so
// a name "sam --role operator" would pass a flag nobody passed as one.
func oneWords(words ...string) error {
	for _, word := range words {
		if f := strings.Fields(word); len(f) != 1 || f[0] != word || strings.HasPrefix(word, "-") {
			return fmt.Errorf("%q is not one word: a name, an address and a role are each one word, with no leading -", word)
		}
	}
	return nil
}
