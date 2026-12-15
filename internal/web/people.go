package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// The People page: who is on the yard and where each stands, and, on a hosted
// yard, the form that invites one more (design yardr-efar 3.5 and 3.6). It is
// the operator's alone: a member, and a view that acts as no one, are refused.
// The list is every user joined by name to the row of their mapped address
// (Users and Teammates), in the words the yard gives each row. The form files
// the invite card through InviteTeammate, as the signed-in operator, and lands
// on the card's bead page, where the bead page's own approval, with its fresh
// sign-in, admits no one until it is taken. The card is weighty, so only a view
// that holds the gate (holdsGate) draws the form: any other says where an
// invite is filed. The Crew page's People section is the people to write to and
// stays as it is.

// peopleNotHosted is why a view that is not a hosted yard's files no invite:
// only a hosted yard approves a weighty card on its web.
const peopleNotHosted = "Only a hosted yard files an invite from this page, since only a hosted yard approves its card here. Invite from footplate, and approve the card there or at a terminal."

// People is /people: every user with where they stand, and the invite form.
type People struct {
	// As is the operator the page is drawn for.
	As     string   `json:"as"`
	People []Person `json:"people"`
	// Invite is the form as it stands, nil where the page files no invite:
	// Refused then says why.
	Invite  *Invite `json:"invite,omitempty"`
	Refused string  `json:"refused,omitempty"`
	// Error is why the last POST filed nothing.
	Error string `json:"error,omitempty"`
	// Head is the yard's newest seq from before the page was read.
	Head uint64 `json:"head"`
}

// Person is one row of /people: a user and, where an address of theirs is
// mapped, where they stand at the edge. A user with no address has no state.
type Person struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// Email is the mapped address, "" for a user with none.
	Email string `json:"email,omitempty"`
	// State is invited, accepted, paired or unknown (store.Teammate.State) and
	// Says the same in the words the yard gives the row (store.Teammate.Says).
	State string `json:"state,omitempty"`
	Says  string `json:"says,omitempty"`
	// Mailed is when the edge last mailed them, nil where it knows of no mail.
	Mailed  *time.Time             `json:"mailed,omitempty"`
	Devices []store.TeammateDevice `json:"devices,omitempty"`
}

// Invite is the invite form as it stands: what is typed, and what the card it
// would file says, or why it would refuse.
type Invite struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	// Role is member or operator.
	Role string `json:"role"`
	// CrewTalk is a member's leave to write to the crew on the operator's
	// subscription. An operator's always stands, so it is never set for one.
	CrewTalk bool `json:"crew_talk"`
	// Does are the card's own sentences, asked once both a name and an address
	// are typed, and Refusal is the card's refusal where it would file none.
	Does    []string `json:"does,omitempty"`
	Refusal string   `json:"refusal,omitempty"`
}

// Line is the stage head's line under the title: how many people, how many have
// an address and how many are paired, as footplate's list says them.
func (d People) Line() string {
	mapped, paired := 0, 0
	for _, p := range d.People {
		if p.Email != "" {
			mapped++
		}
		if p.State == store.TeammatePaired {
			paired++
		}
	}
	return fmt.Sprintf("%s, %d with an address, %d paired", countWords(len(d.People), "person", "people"), mapped, paired)
}

// peopleRows are the page's rows: every user, in the order the yard read them,
// joined by name to the first row of their mapped address, as footplate's list
// joins them. A mapped name the users read lacks (a user added between the two
// reads) stands after the rest, so no teammate hides until the page is read
// again.
func peopleRows(users []store.User, mates []store.Teammate) []Person {
	first := map[string]store.Teammate{}
	for _, t := range mates {
		if _, ok := first[t.Name]; !ok {
			first[t.Name] = t
		}
	}
	rows := make([]Person, 0, len(users))
	seen := map[string]bool{}
	for _, u := range users {
		seen[u.Name] = true
		p := Person{Name: u.Name, Role: u.RoleOf()}
		if t, ok := first[u.Name]; ok {
			p.fill(t)
		}
		rows = append(rows, p)
	}
	for _, t := range mates {
		if !seen[t.Name] {
			seen[t.Name] = true
			p := Person{Name: t.Name, Role: cmp.Or(t.Role, store.RoleMember)}
			p.fill(t)
			rows = append(rows, p)
		}
	}
	return rows
}

// fill gives the row what its mapped address says.
func (p *Person) fill(t store.Teammate) {
	p.Email, p.State, p.Says, p.Mailed, p.Devices = t.Email, cmp.Or(t.State, store.TeammateUnknown), t.Says, t.Mailed, t.Devices
}

// inviteOf is the invite form as get reads it, for a page of its query or a
// POST of its body: the name and the address trimmed, a role of member unless
// operator is named, and crew-talk a member's alone, as the card has it.
func inviteOf(get func(string) string) Invite {
	in := Invite{Name: strings.TrimSpace(get("name")), Email: strings.TrimSpace(get("email")), Role: store.RoleMember}
	if get("role") == store.RoleOperator {
		in.Role = store.RoleOperator
	}
	in.CrewTalk = in.Role == store.RoleMember && get("crew_talk") == "yes"
	return in
}

// peoplePage reads the page for the acting operator, with the form as draft
// has it where the yard holds the gate: the card's sentences for it, or its
// refusal, once a name and an address are typed.
func (s *Server) peoplePage(ctx context.Context, draft Invite) (People, error) {
	head, err := s.st.Head(ctx)
	if err != nil {
		return People{}, err
	}
	users, err := s.st.Users(ctx)
	if err != nil {
		return People{}, err
	}
	mates, err := s.st.Teammates(ctx)
	if err != nil {
		return People{}, err
	}
	d := People{As: s.acting(ctx), People: peopleRows(users, mates), Head: head}
	if !s.holdsGate(ctx) {
		d.Refused = peopleNotHosted
		return d, nil
	}
	if draft.Name != "" && draft.Email != "" {
		if filed, err := s.st.InviteTeammate(ctx, draft.Name, draft.Email, draft.Role, draft.CrewTalk, true, d.As); err != nil {
			draft.Refusal = err.Error()
		} else {
			draft.Does = filed.Does
		}
	}
	d.Invite = &draft
	return d, nil
}

// drawPeople answers with the page and the form as draft has it, with why
// where a POST filed nothing, as 200 so a form puts it in place. A card the
// form's own preview refuses in the same words says it once, under the form.
func (s *Server) drawPeople(w http.ResponseWriter, r *http.Request, draft Invite, why string) {
	d, err := s.peoplePage(r.Context(), draft)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Invite == nil || d.Invite.Refusal != why {
		d.Error = why
	}
	s.respond(w, r, Page{Template: "people", Kind: "table", Title: "People", Data: d, head: d.Head})
}

// refusePeople answers anyone but an operator.
func (s *Server) refusePeople(w http.ResponseWriter, r *http.Request) {
	s.respond(w, r, Page{Status: http.StatusForbidden, Template: "error", Title: "Forbidden",
		Data: errorData{Error: "the people page is the operator's alone"}})
}

func (s *Server) handlePeople(w http.ResponseWriter, r *http.Request) {
	if !s.isOperator(r.Context()) {
		s.refusePeople(w, r)
		return
	}
	s.drawPeople(w, r, inviteOf(r.URL.Query().Get), "")
}

// handlePeoplePost files the invite the form holds, as the signed-in operator
// and nobody a field names, and lands on the card's bead page, where it is
// approved. A refusal of the card redraws the page with the form as it was
// typed and the card's words. A view that holds no gate files nothing: the page
// says where an invite is filed.
func (s *Server) handlePeoplePost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes an invite only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot invite a person as this view's user",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if !s.isOperator(ctx) {
		s.refusePeople(w, r)
		return
	}
	draft := inviteOf(r.PostFormValue)
	switch {
	case !s.holdsGate(ctx):
		s.drawPeople(w, r, draft, "")
	case draft.Name == "" || draft.Email == "":
		s.drawPeople(w, r, draft, "Name the person and the address to invite them at.")
	default:
		filed, err := s.st.InviteTeammate(ctx, draft.Name, draft.Email, draft.Role, draft.CrewTalk, false, s.acting(ctx))
		if err != nil {
			s.drawPeople(w, r, draft, err.Error())
			return
		}
		redirect(w, r, beadHref(filed.Bead))
	}
}
