package limits

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// Snapshot is what `yardr limits --json` answers, beside the yard's head
// from before the read: one entry per provider in use, one per source that
// answers for itself, and unmapped naming the kinds in use that resolve to
// nothing. With a kind or a group named it is what the command answers for
// them: the one entry, by kind, under limits or under sources. It is
// /limits's answer and the Limits call's.
type Snapshot struct {
	Limits   []ProviderLimits `json:"limits"`
	Sources  []SourceLimits   `json:"sources"`
	Unmapped []string         `json:"unmapped"`
	Head     uint64           `json:"head"`
}

// ProviderLimits is what one ask came to, for one provider: who burns it,
// the provider's report and what the yard reads from it, or why nothing is
// known. It is what `yardr limits --json` prints per provider, field for
// field; for a kind or a group named, Kind (and Group) stand in place of
// Provider, Kinds and BurnedBy, as the command prints them.
type ProviderLimits struct {
	Provider string `json:"provider,omitempty"`
	// Kind is the kind asked for, with a kind or a group named.
	Kind string `json:"kind,omitempty"`
	// Group is the group whose login was read, with a group named.
	Group string `json:"group,omitempty"`
	// Kinds are the harness kinds burning the provider, each once.
	Kinds []string `json:"kinds,omitempty"`
	// BurnedBy is who burns it, as doctor names them: "group builders",
	// "crew member yardmaster", "the yard's default".
	BurnedBy []string `json:"burned_by,omitempty"`
	// Limits is the report; nil when nothing is known.
	Limits *Report `json:"limits,omitempty"`
	// Window and ResetsAt are the window an agent burning the provider
	// waits for, when one is used up (Report.UsedUp).
	Window   string     `json:"window,omitempty"`
	ResetsAt *time.Time `json:"resets_at,omitempty"`
	// Unknown is why nothing is known, in a line.
	Unknown string `json:"limits_unknown,omitempty"`
}

// SourceLimits is what one ask came to, for a source that answers for
// itself. It is what `yardr limits --json` prints per source under
// sources, field for field.
type SourceLimits struct {
	Source string `json:"source"`
	// Group is the group whose env the source was asked under, with a
	// group named.
	Group string `json:"group,omitempty"`
	// Limits is the report; nil when nothing is known.
	Limits *Report `json:"limits,omitempty"`
	// Window and ResetsAt are the window that is used up and resets last,
	// when one is (Report.UsedUp).
	Window   string     `json:"window,omitempty"`
	ResetsAt *time.Time `json:"resets_at,omitempty"`
	// Unknown is why nothing is known, in a line.
	Unknown string `json:"limits_unknown,omitempty"`
}

// YardStore is what of the yard's store a Reader reads.
type YardStore interface {
	Store
	Head(ctx context.Context) (uint64, error)
	Groups(ctx context.Context) ([]store.Group, error)
	GetGroup(ctx context.Context, name string) (*store.Group, error)
	Crew(ctx context.Context) ([]store.CrewMember, error)
	Settings(ctx context.Context) (map[string]string, error)
}

// DefaultEvery is how long one ask stands in a Reader: a read asks again
// when the last answer is older. A minute, as signalbox's quota kept
// (QUOTA_EVERY): a provider may be bounded itself in how often it is
// asked, and may renew a stored login as it reads it.
const DefaultEvery = time.Minute

// Reader reads the yard's limits as `yardr limits --json` does, asking
// each target at most once per Every: a provider, a source, or a kind or
// source under a group's login. Reads in between share the last answer,
// and concurrent reads the one run on its way. The zero Reader is not
// usable: NewReader makes one.
type Reader struct {
	// Every is how long one ask stands; set it before the first read.
	Every time.Duration

	mu        sync.Mutex
	providers map[string]*entry[ProviderLimits]
	sources   map[string]*entry[SourceLimits]
}

// NewReader is a Reader whose asks stand DefaultEvery.
func NewReader() *Reader {
	return &Reader{Every: DefaultEvery, providers: map[string]*entry[ProviderLimits]{}, sources: map[string]*entry[SourceLimits]{}}
}

// entry is what the reader knows of one ask: the last answer and when it
// was asked for, and the run on its way, if one is.
type entry[T any] struct {
	asked  time.Time
	answer T
	// run is the run on its way; nil when none is.
	run *run[T]
}

// run is one run of the source's command. done is closed when the answer
// is in, so a read that arrived while it was on its way shares it instead
// of starting a second run.
type run[T any] struct {
	done   chan struct{}
	answer T
}

// stand answers from the last ask of key while it stands, else runs do: one
// run per key at a time, shared by concurrent reads. fresh carries what is
// new every read onto the answer. A run that fails is an entry with no
// report, not an error. ctx ends the wait, not the run: the run is
// detached, so the next reader still gets its answer, and is bounded by
// Timeout however it was asked. A new key first drops every entry whose
// answer no longer stands, so the reader holds only what was asked within
// Every and the runs on their way.
func stand[T any](ctx context.Context, rd *Reader, by map[string]*entry[T], key string, do func(context.Context) T, fresh func(T) T) (T, error) {
	rd.mu.Lock()
	e := by[key]
	if e != nil && e.run == nil && time.Since(e.asked) < rd.Every {
		answer := fresh(e.answer)
		rd.mu.Unlock()
		return answer, nil
	}
	if e != nil && e.run != nil {
		on := e.run
		rd.mu.Unlock()
		select {
		case <-on.done:
			return fresh(on.answer), nil
		case <-ctx.Done():
			var none T
			return none, ctx.Err()
		}
	}
	if e == nil {
		drop(rd.providers, rd.Every)
		drop(rd.sources, rd.Every)
		e = &entry[T]{}
		by[key] = e
	}
	on := &run[T]{done: make(chan struct{})}
	e.run = on
	e.asked = time.Now()
	rd.mu.Unlock()

	answer := do(context.WithoutCancel(ctx))
	rd.mu.Lock()
	e.answer, e.run = answer, nil
	on.answer = answer
	rd.mu.Unlock()
	close(on.done)
	return fresh(answer), nil
}

// drop removes the entries of by whose answer is older than every and that
// have no run on its way. The caller holds the reader's lock.
func drop[T any](by map[string]*entry[T], every time.Duration) {
	for k, e := range by {
		if e.run == nil && time.Since(e.asked) >= every {
			delete(by, k)
		}
	}
}

// sourceKey is the one key a source that answers for itself stands under,
// asked under group's login ("" for the yard's own): a whole read and a read
// naming the source share it.
func sourceKey(source, group string) string { return source + "\x00" + group }

// Read answers what `yardr limits --json` answers, beside the head from
// before the read: with neither kind nor group named, every provider in
// use and every source that answers for itself; with a kind, that kind (or
// the source of its name that answers for itself); with a group, the kind
// the group burns through its provider setting; with a group beside a kind
// or alone, asked with the login entries of the group's env_file, for the
// login it burns. home is the
// yard's home. A kind that nothing answers is said without a run and held
// by no entry. A provider that fails is an entry that says why, not an
// error; a group the yard has not, or one that starts no agents with no
// kind named, is.
func (rd *Reader) Read(ctx context.Context, st YardStore, home, kind, group string) (*Snapshot, error) {
	head, err := st.Head(ctx)
	if err != nil {
		return nil, err
	}
	out := &Snapshot{Limits: []ProviderLimits{}, Sources: []SourceLimits{}, Unmapped: []string{}, Head: head}
	as, err := Answerers(ctx, st, home)
	if err != nil {
		return nil, err
	}
	if kind == "" && group == "" {
		return out, rd.readAll(ctx, st, as, out)
	}
	var env []string
	var g store.Group
	if group != "" {
		if env, g, err = groupEnv(ctx, st, group); err != nil {
			return nil, err
		}
	}
	key := kind + "\x00" + group
	if kind != "" {
		if _, _, listed := Resolve(as, kind, ""); !listed {
			self, ok := SelfAnswerer(as, kind)
			if !ok {
				// Nothing answers for the name: nothing to run, and
				// nothing held for a name a caller made up.
				out.Limits = append(out.Limits, said(ProviderLimits{Kind: kind, Group: group}, nil, &NoSource{Kind: kind}))
				return out, nil
			}
			// No source lists the kind: the name is a source that
			// answers for itself, held as a whole read holds it.
			self.Env = env
			src, err := stand(ctx, rd, rd.sources, sourceKey(self.Source, group), func(ctx context.Context) SourceLimits { return askSource(ctx, self) },
				func(s SourceLimits) SourceLimits { s.Group = group; return s })
			if err != nil {
				return nil, err
			}
			out.Sources = append(out.Sources, src)
			return out, nil
		}
		p, err := stand(ctx, rd, rd.providers, key, func(ctx context.Context) ProviderLimits {
			return kindLimits(ctx, kind, func(ctx context.Context) (*Report, error) { return askKind(ctx, as, kind, env) })
		}, func(p ProviderLimits) ProviderLimits { p.Group = group; return p })
		if err != nil {
			return nil, err
		}
		out.Limits = append(out.Limits, p)
		return out, nil
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	kind = g.Kind(settings[store.DefaultKindSetting])
	if kind == "" {
		if g.Runner != "herdr" {
			return nil, fmt.Errorf("group %s starts no agents, so no subscription burns for it: nothing has windows to read", group)
		}
		kind = agents.DefaultKind
	}
	provider, _ := g.Config["provider"].(string)
	p, err := stand(ctx, rd, rd.providers, key, func(ctx context.Context) ProviderLimits {
		return kindLimits(ctx, kind, func(ctx context.Context) (*Report, error) { return askKindFor(ctx, as, kind, provider, env) })
	}, func(p ProviderLimits) ProviderLimits { p.Group = group; return p })
	if err != nil {
		return nil, err
	}
	out.Limits = append(out.Limits, p)
	return out, nil
}

// Call is the Limits call over st: Read with the store's home, as a function
// of the call's arguments, kind and group.
func (rd *Reader) Call(st *store.Store) func(ctx context.Context, kind, group string) (*Snapshot, error) {
	return func(ctx context.Context, kind, group string) (*Snapshot, error) {
		return rd.Read(ctx, st, st.HomeDir(), kind, group)
	}
}

// readAll fills out with every provider in use and every source that
// answers for itself, as `yardr limits` with no kind named.
func (rd *Reader) readAll(ctx context.Context, st YardStore, as []Answerer, out *Snapshot) error {
	uses, err := usesInUse(ctx, st)
	if err != nil {
		return err
	}
	groups, unmapped := groupUses(as, uses)
	out.Unmapped = append(out.Unmapped, unmapped...)
	for _, g := range groups {
		if !g.answered {
			// As `yardr limits`: no source names the provider, so
			// nothing is known and nothing was asked.
			out.Limits = append(out.Limits, ProviderLimits{Provider: g.name, Kinds: g.kinds, BurnedBy: g.by,
				Unknown: (&NoSource{Provider: g.name}).Error()})
			continue
		}
		// Who burns the provider is fresh every read: only the ask
		// stands.
		p, err := stand(ctx, rd, rd.providers, g.name,
			func(ctx context.Context) ProviderLimits { return askProvider(ctx, g) },
			func(a ProviderLimits) ProviderLimits { a.Kinds, a.BurnedBy = g.kinds, g.by; return a })
		if err != nil {
			return err
		}
		out.Limits = append(out.Limits, p)
	}
	for _, a := range as {
		if !a.Limits.Self() {
			continue
		}
		src, err := stand(ctx, rd, rd.sources, sourceKey(a.Source, ""),
			func(ctx context.Context) SourceLimits { return askSource(ctx, a) },
			func(s SourceLimits) SourceLimits { return s })
		if err != nil {
			return err
		}
		out.Sources = append(out.Sources, src)
	}
	return nil
}

// Count is how many entries a whole Read answers: one per provider the yard
// burns (groupUses) and one per source that answers for itself. It reads the
// sources and what the yard burns and asks none of them, so it runs no
// command.
func Count(ctx context.Context, st YardStore, home string) (int, error) {
	as, err := Answerers(ctx, st, home)
	if err != nil {
		return 0, err
	}
	us, err := usesInUse(ctx, st)
	if err != nil {
		return 0, err
	}
	groups, _ := groupUses(as, us)
	n := len(groups)
	for _, a := range as {
		if a.Limits.Self() {
			n++
		}
	}
	return n, nil
}

// groupEnv is the group's and the login entries of its env_file, nil with
// none: what a read with the group named asks under, for the login it
// burns, as `yardr limits --group` and the daemon read it
// (agents.LoginEntries of the group's kind).
func groupEnv(ctx context.Context, st YardStore, name string) ([]string, store.Group, error) {
	g, err := st.GetGroup(ctx, name)
	if err != nil {
		return nil, store.Group{}, err
	}
	file, _ := g.Config["env_file"].(string)
	if file == "" {
		return nil, *g, nil
	}
	f, err := store.ReadEnvFile(file)
	if err != nil {
		return nil, store.Group{}, fmt.Errorf("group %s: %w", name, err)
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, store.Group{}, err
	}
	kind := g.Kind(settings[store.DefaultKindSetting])
	if kind == "" {
		kind = agents.DefaultKind
	}
	return agents.LoginEntries(kind, f.Env), *g, nil
}

// askKind asks for kind under env through the first source by name whose
// kinds table lists it.
func askKind(ctx context.Context, as []Answerer, kind string, env []string) (*Report, error) {
	for _, a := range as {
		if _, ok := a.Limits.Kinds[kind]; ok {
			a.Env = env
			return a.Ask(ctx, kind)
		}
	}
	return nil, &NoSource{Kind: kind}
}

// askKindFor asks for kind with the provider setting under env: with the
// setting the first source naming the provider is asked for it, without it
// the kind resolves through the kinds table.
func askKindFor(ctx context.Context, as []Answerer, kind, provider string, env []string) (*Report, error) {
	a, name, ok := Resolve(as, kind, provider)
	if !ok {
		if provider != "" {
			return nil, &NoSource{Provider: provider}
		}
		return nil, &NoSource{Kind: kind}
	}
	a.Env = env
	if provider != "" {
		return a.AskName(ctx, name)
	}
	return a.Ask(ctx, kind)
}

// kindLimits asks for kind once through do, and says what it came to.
func kindLimits(ctx context.Context, kind string, do func(context.Context) (*Report, error)) ProviderLimits {
	r, err := do(ctx)
	return said(ProviderLimits{Kind: kind}, r, err)
}

// said is p with the report r, or with why nothing is known.
func said(p ProviderLimits, r *Report, err error) ProviderLimits {
	if err != nil {
		p.Unknown = err.Error()
		return p
	}
	p.Limits = r
	if w := r.UsedUp(); w != nil {
		p.Window, p.ResetsAt = w.Label, w.ResetsAt
	}
	return p
}

// use is one place the yard burns quota: a harness kind with its provider
// setting, and who names it.
type use struct {
	kind, provider, by string
}

// usesInUse are the harness kinds the yard runs on with their provider
// settings: its default_kind and every kind a herdr group or crew member
// names, each with who names it. As `yardr limits` asks them.
func usesInUse(ctx context.Context, st YardStore) ([]use, error) {
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	crew, err := st.Crew(ctx)
	if err != nil {
		return nil, err
	}
	all, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	return uses(all[store.DefaultKindSetting], groups, crew), nil
}

// uses are the harness kinds the yard runs on with their provider
// settings, one per user: the default_kind first, then the herdr crew
// members and groups in the store's order. A config naming no kind runs on
// nothing yardr can name, and is left out.
func uses(def string, groups []store.Group, crew []store.CrewMember) []use {
	var out []use
	if def != "" {
		out = append(out, use{kind: def, by: "the yard's default"})
	}
	for _, r := range crew {
		if r.Runner != "herdr" {
			continue
		}
		kind, _ := r.Config["kind"].(string)
		if kind == "" {
			continue
		}
		provider, _ := r.Config["provider"].(string)
		out = append(out, use{kind: kind, provider: provider, by: "crew member " + r.Name})
	}
	for _, g := range groups {
		if g.Runner != "herdr" {
			continue
		}
		kind, _ := g.Config["kind"].(string)
		if kind == "" {
			continue
		}
		provider, _ := g.Config["provider"].(string)
		out = append(out, use{kind: kind, provider: provider, by: "group " + g.Name})
	}
	return out
}

// providerGroup is one provider the yard burns: the kinds burning it, who
// burns it, and the source it is asked through.
type providerGroup struct {
	name string
	// kinds are the harness kinds burning the provider, each once; by who
	// burns it, in the uses' order.
	kinds, by []string
	answerer  Answerer
	answered  bool
}

// groupUses resolves each use to its provider and groups them: one group
// per distinct provider, answered or not, in first-seen order, asked
// through the first source by name of those resolving to it. Kinds that
// resolve to nothing are unmapped, each once, in first-seen order.
func groupUses(as []Answerer, us []use) ([]providerGroup, []string) {
	var groups []providerGroup
	var unmapped []string
	at := map[string]int{}
	for _, u := range us {
		a, name, ok := Resolve(as, u.kind, u.provider)
		if !ok && u.provider == "" {
			if !slices.Contains(unmapped, u.kind) {
				unmapped = append(unmapped, u.kind)
			}
			continue
		}
		i, seen := at[name]
		if !seen {
			i = len(groups)
			at[name] = i
			groups = append(groups, providerGroup{name: name, answerer: a, answered: ok})
		}
		g := &groups[i]
		if !slices.Contains(g.kinds, u.kind) {
			g.kinds = append(g.kinds, u.kind)
		}
		g.by = append(g.by, u.by)
		if ok && (!g.answered || a.Source < g.answerer.Source) {
			g.answerer, g.answered = a, true
		}
	}
	return groups, unmapped
}

// askProvider asks for the provider once through its source, and says what
// it came to.
func askProvider(ctx context.Context, g providerGroup) ProviderLimits {
	r, err := g.answerer.AskName(ctx, g.name)
	return said(ProviderLimits{Provider: g.name, Kinds: g.kinds, BurnedBy: g.by}, r, err)
}

// askSource asks the source for itself once, and says what it came to.
func askSource(ctx context.Context, a Answerer) SourceLimits {
	out := SourceLimits{Source: a.Source}
	r, err := a.AskSelf(ctx)
	if err != nil {
		out.Unknown = err.Error()
		return out
	}
	out.Limits = r
	if w := r.UsedUp(); w != nil {
		out.Window, out.ResetsAt = w.Label, w.ResetsAt
	}
	return out
}
