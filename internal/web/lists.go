package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
)

// The configuration lists of the yard: each answers what its list command
// prints with --json, under the route's own name, and the yard's head from
// before the list was read, as the pages' JSON has it. Each has a page
// under the Config entry, with /config as their hub. docs/web.md ("The
// lists") has the rule they follow.

// Depots is /depots: `yardr depot list --json`.
type Depots struct {
	Depots []store.Depot `json:"depots"`
	Head   uint64        `json:"head"`
}

// Line is the stage head's line under the title: how many depots the table
// lists.
func (d Depots) Line() string { return countWords(len(d.Depots), "depot", "depots") }

// Groups is /groups: `yardr group list --json`, each row with the
// subscription it burns beside the command's fields.
type Groups struct {
	Groups []GroupRow `json:"groups"`
	Head   uint64     `json:"head"`
}

// Line is the stage head's line under the title: how many groups the table
// lists.
func (g Groups) Line() string { return countWords(len(g.Groups), "group", "groups") }

// GroupRow is one group of /groups: the command's row, and the resolved
// provider beside it, as CrewRow carries it.
type GroupRow struct {
	store.Group
	// Provider is the subscription the group burns (providerOf); absent
	// where none is known and for a group of another runner.
	Provider string `json:"provider,omitempty"`
}

// ConfigLine is the group's runner settings on one line, a key and its value
// each, which is all its fold says before it is opened.
func (r GroupRow) ConfigLine() string {
	keys := make([]string, 0, len(r.Config))
	for k := range r.Config {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %v", k, r.Config[k]))
	}
	return strings.Join(parts, " · ")
}

// providerOf is the subscription a herdr group or crew member with cfg
// burns: its provider setting when set, even where no source answers for
// it, else its kind's mapping through the first source by name that lists
// it. "" for any other runner and where neither answers. It reads the
// sources' tables and runs no command.
func providerOf(runner string, cfg map[string]any, as []limits.Answerer) string {
	if runner != "herdr" {
		return ""
	}
	kind, _ := cfg["kind"].(string)
	setting, _ := cfg["provider"].(string)
	// Resolve names the setting where one is set, else the mapping where
	// one answers: exactly what the row carries.
	_, name, _ := limits.Resolve(as, kind, setting)
	return name
}

// Routes is /routes: `yardr route list --json`, in match order.
type Routes struct {
	Routes []store.Route `json:"routes"`
	Head   uint64        `json:"head"`
}

// Line is the stage head's line under the title: how many routes the table
// lists and the rule it is read by.
func (r Routes) Line() string {
	return countWords(len(r.Routes), "route", "routes") + ", in match order: the first that matches takes the bead"
}

// Peers is /peers: `yardr peer list --json`. The page is the operator's
// to read: a peer's URL and key are the yard's to dial with.
type Peers struct {
	Peers []store.Peer `json:"peers"`
	Head  uint64       `json:"head"`
}

// Line is the stage head's line under the title: how many peers the table
// lists.
func (p Peers) Line() string { return countWords(len(p.Peers), "peer", "peers") }

// DepEnd is one end of an edge of /deps: the bead's title, stage and
// status, what the id the edge carries does not say.
type DepEnd struct {
	Title  string `json:"title,omitempty"`
	Stage  string `json:"stage,omitempty"`
	Status string `json:"status,omitempty"`
}

// DepRow is one edge of /deps: the command's row, with each end's bead
// beside it, as GroupRow carries its provider.
type DepRow struct {
	store.Dep
	FromBead DepEnd `json:"from_bead"`
	ToBead   DepEnd `json:"to_bead"`
}

// DepGroup is one blocked bead of /deps: the bead and the edges that
// hold it, the oldest first.
type DepGroup struct {
	Bead Card     `json:"bead"`
	Deps []DepRow `json:"deps"`
}

// Deps is /deps: what waits on what now — the edges with an open end,
// the oldest first, grouped by the blocked bead for the page; with
// ?all=1 every edge of the yard, the ones between closed beads too.
type Deps struct {
	Deps   []DepRow   `json:"deps"`
	Groups []DepGroup `json:"groups"`
	// All is ?all=1, the closed-only edges too, as bead list --all.
	All bool `json:"all"`
	// Total is the yard's edges in all, what ?all=1 lists: the page's
	// toggle shows when there is anything behind it.
	Total int    `json:"total"`
	Head  uint64 `json:"head"`
}

// Self is the page as it was asked for, which it asks for again when
// something happens in the yard.
func (d Deps) Self() string {
	if d.All {
		return "/deps?all=1"
	}
	return "/deps"
}

// Line is the stage head's line under the title: how many edges the page
// lists, the oldest first, which is the order the blocked beads' rows stand
// in too. With ?all=1 the edges between closed beads are among them, so it
// does not say the edges have an open end.
func (d Deps) Line() string {
	if d.All {
		return countWords(len(d.Deps), "edge", "edges") + ", closed ends included, the oldest first"
	}
	return countWords(len(d.Deps), "edge", "edges") + " with an open end, the oldest first"
}

// all reports whether the request asks for the whole list (?all=1), as a
// list command's --all does: the closed beads, the ended sessions.
func all(r *http.Request) bool {
	switch r.URL.Query().Get("all") {
	case "", "0", "false":
		return false
	}
	return true
}

// listedPage answers r with one list that has a page: read reads it, wrap
// puts it and the head from before the read into the route's answer, and
// the page renders that answer, live on the shell's stream. A list the
// store has nothing for is empty, never null. kind is the stage kind the
// page draws itself as (Page.Kind).
func listedPage[T any](s *Server, w http.ResponseWriter, r *http.Request, read func() ([]T, error), wrap func([]T, uint64) any, template, kind, title string) {
	// The head first, as on a page: the stream after it brings whatever
	// changed while the list was read.
	head, err := s.st.Head(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := read()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rows == nil {
		rows = []T{}
	}
	s.respond(w, r, Page{Template: template, Kind: kind, Title: title, Data: wrap(rows, head), head: head, stream: "seq", live: liveStage})
}

func (s *Server) handleDepots(w http.ResponseWriter, r *http.Request) {
	listedPage(s, w, r, func() ([]store.Depot, error) { return s.st.Depots(r.Context()) },
		func(rows []store.Depot, head uint64) any { return Depots{rows, head} }, "depots", "table", "Depots")
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	listedPage(s, w, r, func() ([]GroupRow, error) {
		gs, err := s.st.Groups(r.Context())
		if err != nil {
			return nil, err
		}
		as, err := limits.Answerers(r.Context(), s.st, s.home)
		if err != nil {
			return nil, err
		}
		rows := make([]GroupRow, 0, len(gs))
		for _, g := range gs {
			rows = append(rows, GroupRow{Group: g, Provider: providerOf(g.Runner, g.Config, as)})
		}
		return rows, nil
	}, func(rows []GroupRow, head uint64) any { return Groups{rows, head} }, "groups", "table", "Groups")
}

func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request) {
	listedPage(s, w, r, func() ([]store.Route, error) {
		rs, err := s.st.Routes(r.Context())
		store.SortRoutes(rs)
		return rs, err
	}, func(rows []store.Route, head uint64) any { return Routes{rows, head} }, "routes", "table", "Routes")
}

// Config is /config: the hub of the yard's configuration pages, a sheet of
// the pages Settings' list names, with Peers and Telemetry for the operator,
// and for the operator the yardmaster's delegation switch and the Shell cards
// switch. It is a snapshot, with no live part of its own.
type Config struct {
	Links []ConfigLink `json:"links"`
	// Delegation is the yardmaster's delegation switch as it reads, the name
	// of its step ("off", "mail" or "timed"), drawn with a button for each
	// other step for an operator alone (delegation.go).
	Delegation string `json:"delegation,omitempty"`
	// ShellCards is the Shell cards switch as it reads, drawn for an operator
	// alone, with its control where this window can change it
	// (shellcards.go).
	ShellCards *ShellCards `json:"shell_cards,omitempty"`
	// Error is why a POST did not write, back on the redrawn page.
	Error string `json:"error,omitempty"`
	Head  uint64 `json:"head"`
}

// ConfigLink is one page of the hub: where it is and what it lists.
type ConfigLink struct {
	Title string `json:"title"`
	Path  string `json:"path"`
	Blurb string `json:"blurb"`
}

// The pages of Settings with the words the hub and Settings' list both say of
// them. Depots and Deps are Lines' rows, so neither stands here.
var (
	groupsLink    = ConfigLink{Title: "Groups", Path: "/groups", Blurb: "who works a stage"}
	routesLink    = ConfigLink{Title: "Routes", Path: "/routes", Blurb: "which group a stage sends its beads to, first match wins"}
	peopleLink    = ConfigLink{Title: "People", Path: "/people", Blurb: "who is on the yard, and who is invited"}
	peersLink     = ConfigLink{Title: "Peers", Path: "/peers", Blurb: "the yards this one is linked with"}
	limitsLink    = ConfigLink{Title: "Limits", Path: "/limits", Blurb: "what the subscriptions the yard burns still carry"}
	telemetryLink = ConfigLink{Title: "Telemetry", Path: "/telemetry", Blurb: "the yard's opt-in telemetry switch"}
)

// settingsLinks are the pages of Settings but Config and Pair device, in the
// order of its list: People, Peers and Telemetry stand for the operator alone,
// so no page stands that its reader is refused.
func settingsLinks(operator bool) []ConfigLink {
	links := []ConfigLink{groupsLink, routesLink}
	if operator {
		links = append(links, peopleLink, peersLink)
	}
	links = append(links, limitsLink)
	if operator {
		links = append(links, telemetryLink)
	}
	return links
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) { s.config(w, r, "") }

// config draws the hub, with why where a POST to it wrote nothing.
func (s *Server) config(w http.ResponseWriter, r *http.Request, why string) {
	head, err := s.st.Head(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	operator := s.isOperator(r.Context())
	out := Config{Head: head, Links: settingsLinks(operator)}
	if operator {
		settings, err := s.st.Settings(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Delegation = delegationSwitch(settings)
		out.ShellCards = s.shellCardsRow(settings)
	}
	out.Error = why
	s.respond(w, r, Page{Template: "config", Kind: "table", Title: "Config", Data: out, head: head})
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	if !s.isOperator(r.Context()) {
		s.respond(w, r, Page{Status: http.StatusForbidden, Template: "error", Title: "Forbidden",
			Data: errorData{Error: "the peers list is the operator's to read"}})
		return
	}
	listedPage(s, w, r, func() ([]store.Peer, error) { return s.st.Peers(r.Context()) },
		func(rows []store.Peer, head uint64) any { return Peers{rows, head} }, "peers", "table", "Peers")
}

func (s *Server) handleDeps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := Deps{All: all(r), Deps: []DepRow{}, Groups: []DepGroup{}}
	var err error
	if d.Head, err = s.st.Head(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	edges, err := s.st.AllDeps(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Total = len(edges)
	beads, err := s.st.ListBeads(ctx, store.BeadFilter{All: true, Viewer: s.acting(ctx)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sessions, err := s.st.Sessions(ctx, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	manual := manualClaims(sessions)
	byID := make(map[string]*store.Bead, len(beads))
	for i := range beads {
		byID[beads[i].ID] = &beads[i]
	}
	end := func(id string) DepEnd {
		b, ok := byID[id]
		if !ok {
			return DepEnd{}
		}
		return DepEnd{Title: b.Title, Stage: b.Stage, Status: b.Status}
	}
	// What waits on what now: an edge with no open end waits on nothing.
	// ?all=1 keeps those too.
	for _, e := range edges {
		from, to := end(e.From), end(e.To)
		if !d.All && from.Status != "open" && to.Status != "open" {
			continue
		}
		d.Deps = append(d.Deps, DepRow{Dep: e, FromBead: from, ToBead: to})
	}
	// Grouped by the blocked bead, the longest waiting first: the edges
	// come oldest first, so the first edge seen for a bead is its oldest.
	at := map[string]int{}
	for _, row := range d.Deps {
		// A parent edge points from the train to its child, but the train
		// is the bead held by that child. Other edge kinds group under To:
		// for discovered-from, that keeps the origin with its discoveries.
		blocked := row.To
		if row.Kind == store.DepParent {
			blocked = row.From
		}
		i, ok := at[blocked]
		if !ok {
			c := Card{ID: blocked}
			if b := byID[blocked]; b != nil {
				c = card(b, manual, nil)
			}
			i, at[blocked] = len(d.Groups), len(d.Groups)
			d.Groups = append(d.Groups, DepGroup{Bead: c})
		}
		d.Groups[i].Deps = append(d.Groups[i].Deps, row)
	}
	s.respond(w, r, Page{Template: "deps", Kind: "list", Title: "Deps", Data: d, head: d.Head, stream: "seq", live: liveStage})
}
