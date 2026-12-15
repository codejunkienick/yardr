// Package rpc carries the store API over a local unix socket, so the one
// process that owns the store file serves every other yard process.
//
//	POST /call/<Method>   body: JSON array of the method's arguments (no ctx),
//	                      or for a call of Calls or OperatorCalls an object of
//	                      them by name
//	                      reply: {"result": ...} or {"error": {code, message}}
//	GET  /events?after=N  NDJSON stream of events with seq > N, then live
//	GET  /blobs/<hash>    the bytes of a blob (store.PutBlob), with their type
//	GET  /wake            a newline after every committed write
//	GET  /ping            liveness
//
// Requests carry the caller's build revision and replies the server's, plus
// its pid, so a server can replace itself for a newer client and a client
// can explain a server it cannot talk to (see internal/version).
package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/blobpart"
	"yardr.dev/yardr/internal/cards"
	"yardr.dev/yardr/internal/eta"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
)

var providersModels = agents.Models

var providersHasModelLister = agents.HasModelLister

// StreamWriteTimeout bounds each write on an event or wake stream. A reader
// that has stopped taking (a watcher paused for good) fills the socket and
// would otherwise hold the handler in Write forever: past a drain's settle,
// so the store would close under calls that are still answered. The same
// as the settle, so a stalled stream is gone by the time the settle gives up.
const StreamWriteTimeout = 10 * time.Second

// PIDHeader carries the server's pid on every reply.
const PIDHeader = "X-Yardr-Pid"

// mailOnBytes is the longest on line a mail takes (Mail's on): a window's
// name and place fit in it, so a longer one is not a line of that kind.
const mailOnBytes = 200

// onBrackets keeps an on line from closing the mark it stands in and opening
// another of the yard's own: "x) (as ada" would read as a trust mark. The
// device's name beside it is held to letters for the same reason.
var onBrackets = strings.NewReplacer("(", "[", ")", "]")

// ConnContext is for the http.Server that serves Handler: it records on
// every connection's context the pid of the process that opened it, so the
// store can check a bead write as the session whose pane it came from (see
// store.Expect). If the OS cannot identify the peer, the call is marked
// unknown and the access table allows it to read but not write.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	if pid, err := peer.PID(c); err == nil {
		return store.WithCaller(ctx, pid)
	}
	return store.WithUnknownCaller(ctx)
}

// WriteReplacing refuses a call without running it because the server is
// about to exec a newer build; the client retries against that build.
func WriteReplacing(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(reply{Error: &wireError{Code: "replacing", Message: "yardr server is replacing itself"}})
}

// streams and lifecycle methods are not callable through /call.
var notCallable = map[string]bool{"Subscribe": true, "TailEvents": true, "Wake": true, "Close": true}

// method is one method of store.API as /call serves it.
type method struct {
	name string
	fn   reflect.Value
}

// Handler serves st with its own limits reader.
func Handler(st *store.Store, log *slog.Logger) http.Handler {
	return HandlerLimits(st, log, nil)
}

// HandlerLimits serves st with a reader the listener can share via SetLimits.
func HandlerLimits(st *store.Store, log *slog.Logger, lim *limits.Reader) http.Handler {
	return handler(st, log, StreamWriteTimeout, lim)
}

// handler also lets tests set the stream write timeout.
func handler(st *store.Store, log *slog.Logger, writeTimeout time.Duration, lim *limits.Reader) http.Handler {
	if log != nil {
		st.SetLogger(log)
	}
	a := newAPI(st, writeTimeout)
	if lim != nil {
		a.readLimits(lim)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("POST /call/{method}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.methods[r.PathValue("method")]; !ok {
			writeJSON(w, noSuchMethod(r.PathValue("method")))
			return
		}
		var body json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, reply{Error: toWire(fmt.Errorf("arguments: %w", err))})
			return
		}
		// Who may make the call is asked before it is made (Access): the
		// store's own check of it, if it has one, comes after.
		ctx, err := callerCtx(r)
		if err != nil {
			writeJSON(w, reply{Error: toWire(err)})
			return
		}
		if err := allowed(ctx, st, r.PathValue("method")); err != nil {
			writeJSON(w, reply{Error: toWire(err)})
			return
		}
		a.call(w, r, r.PathValue("method"), body)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) { a.events(w, r, nil, 0, nil) })
	mux.HandleFunc("GET /blobs/{hash}", a.blob)
	mux.HandleFunc("GET /wake", func(w http.ResponseWriter, r *http.Request) {
		ch, _ := st.Wake(r.Context())
		stream(w, r, writeTimeout, func() (any, bool) {
			_, ok := <-ch
			return true, ok
		})
	})
	return mux
}

// api is the calls, the stream and the blobs of a store as they are served:
// on the socket (handler), and to a person's device on the yard's listener
// (UserServer), which lets in fewer calls and serves them no other way.
type api struct {
	st           *store.Store
	methods      map[string]method
	writeTimeout time.Duration
	// shapeErr rewrites a user's request error before it is answered, nil
	// to answer it as it is. The listener sets it, to hold the words of
	// the yard's own file failing from a device that is no operator's;
	// the socket answers every error whole.
	shapeErr func(ctx context.Context, name string, err error) error
	// meter counts the served device calls by method and device
	// (callmeter.go); the socket's carry no caller and are not counted.
	meter *callMeter
}

func newAPI(st *store.Store, writeTimeout time.Duration) *api {
	t := reflect.TypeOf((*store.API)(nil)).Elem()
	methods := map[string]method{}
	a := &api{st: st, methods: methods, writeTimeout: writeTimeout}
	v := reflect.ValueOf(st)
	for i := 0; i < t.NumMethod(); i++ {
		name := t.Method(i).Name
		if !notCallable[name] {
			methods[name] = method{name, v.MethodByName(name)}
		}
	}
	// Mail through the API sends a text over one mail's size as numbered
	// mails, as yardr mail does: a client sends the text as it is, and reads
	// the mails back from the stream. One stored mail stays one part: each
	// goes through Mail, which keeps its size check, and each carries the on
	// line. That line is a mark shown behind the sender and nothing is decided
	// by it, so a long one is dropped and the mail goes without it.
	methods["Mail"] = method{"Mail", reflect.ValueOf(
		func(ctx context.Context, to, text, actor string, files []store.BlobFile, on string) error {
			if on = onBrackets.Replace(store.OneLine(on)); len(on) > mailOnBytes {
				on = ""
			}
			return store.MailText(st, store.WithOn(ctx, on), to, text, actor, files...)
		})}
	methods["Arrivals"] = method{"Arrivals", boardCall(st, eta.ArrivalsViaStore)}
	methods["Flows"] = method{"Flows", boardCall(st, eta.FlowsViaStore)}
	src := cards.Source{Store: st, Allow: allowed, Calls: Calls, Device: func(ctx context.Context) bool { return userOf(ctx) != "" }}
	for name, fn := range src.Methods() {
		methods[name] = method{name, reflect.ValueOf(fn)}
	}
	methods["Providers"] = method{"Providers", reflect.ValueOf(
		func(ctx context.Context) (*ProvidersBoard, error) {
			return providersBoard(ctx, st)
		})}
	// What the daemon last told of the providers' limits, read from the store
	// alone: no agent and no limits command, unlike Providers.
	methods["ProviderStatus"] = method{"ProviderStatus", reflect.ValueOf(
		func(ctx context.Context) (*ProviderStatusBoard, error) {
			return providerStatus(ctx, st)
		})}
	// Which sources are declared, whether a call of each can be made and how
	// its service last answered: no call is made and no command is run.
	methods["SourceStatus"] = method{"SourceStatus", reflect.ValueOf(
		func(ctx context.Context) (*SourceStatusBoard, error) {
			return sourceStatus(ctx, st)
		})}
	// Routes carries what each link would do now, judged from the windows the
	// daemon last told (ProviderStatus's): no limits command is run. A
	// provider read under more than one login is judged by the machine's own.
	methods["Routes"] = method{"Routes", reflect.ValueOf(
		func(ctx context.Context) ([]eta.RouteNow, error) {
			rows, err := providerLimits(ctx, st)
			if err != nil {
				return nil, err
			}
			return eta.RoutesNowViaStore(ctx, st, func(source, provider string) ([]limits.Window, string, bool) {
				i := slices.IndexFunc(rows, func(r ProviderLimits) bool {
					return r.Source == source && r.Provider == provider && r.Login == "ambient"
				})
				if i < 0 {
					i = slices.IndexFunc(rows, func(r ProviderLimits) bool { return r.Source == source && r.Provider == provider })
				}
				if i < 0 {
					return nil, "", false
				}
				return rows[i].Windows, rows[i].Unknown, true
			}, time.Now())
		})}
	methods["ProviderStep"] = method{"ProviderStep", reflect.ValueOf(
		func(ctx context.Context, kind, step, actor string, weighed bool) (*providerStepResult, error) {
			providerStepMu.Lock()
			defer providerStepMu.Unlock()
			return providerStep(ctx, st, kind, step, actor, weighed)
		})}
	// Who the store takes the caller to be, the answer allowed reads before
	// every call: yardr down asks it, to refuse an agent's pane before it
	// stops anything, which the calls it goes on to make would not.
	methods["CallerKind"] = method{"CallerKind", reflect.ValueOf(st.CallerOf)}
	// A file in parts, which wait on the yard until it is whole
	// (internal/blobpart). They are the caller's own: the user the listener
	// resolved, and nobody on the socket.
	methods["PutBlobPart"] = method{"PutBlobPart", reflect.ValueOf(
		func(ctx context.Context, hash string, size, offset int64, data []byte) (*blobpart.Answer, error) {
			return blobpart.Put(ctx, st, userOf(ctx), hash, size, offset, data)
		})}
	a.readLimits(limits.NewReader())
	// The meter logs through the store's logger, which both servers set
	// for the store they serve; where the store has none it counts and
	// never logs.
	a.meter = newCallMeter(func() *slog.Logger {
		if st == nil {
			return nil
		}
		return st.Logger()
	})
	return a
}

// boardCall keeps the positional viewer optional for the socket's board reads.
func boardCall[T any](st store.API, read func(context.Context, store.API, string, time.Time) (*T, error)) reflect.Value {
	return reflect.ValueOf(func(ctx context.Context, viewer ...string) (*T, error) {
		if len(viewer) == 0 {
			return read(ctx, st, "", time.Now())
		}
		return read(ctx, st, viewer[0], time.Now())
	})
}

func (a *api) readLimits(lim *limits.Reader) {
	a.methods["Limits"] = method{"Limits", reflect.ValueOf(lim.Call(a.st))}
}

// SetLimits shares the socket's reader with the listener before it starts.
func (u *UserServer) SetLimits(lim *limits.Reader) { u.api.readLimits(lim) }

func providersBoard(ctx context.Context, st *store.Store) (*ProvidersBoard, error) {
	board := &ProvidersBoard{Kinds: []ProviderKind{}, Providers: []ProviderName{}}
	if st == nil {
		return board, nil
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	def := settings[store.DefaultKindSetting]
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	crew, err := st.Crew(ctx)
	if err != nil {
		return nil, err
	}
	routes, err := st.Routes(ctx)
	if err != nil {
		return nil, err
	}
	// Nothing is asked of a source here, only its table read, so no home.
	as, err := limits.Answerers(ctx, st, "")
	if err != nil {
		return nil, err
	}
	board.Providers = providerNames(as)
	for _, h := range agents.Harnesses {
		row := ProviderKind{
			Kind: h.Kind, Label: h.Label, Provider: h.Provider,
			Installed: providerInstalled(h.Kind), Fetch: providerFetch(h),
			Ways:   append([]string{}, agents.LoginWays(h)...),
			Groups: []ProviderUse{}, Crew: []ProviderUse{}, Models: []string{},
		}
		board.Kinds = append(board.Kinds, row)
	}
	for _, g := range groups {
		if g.Runner != "herdr" {
			continue
		}
		kind := g.Kind(def)
		for i := range board.Kinds {
			row := &board.Kinds[i]
			if row.Kind == kind {
				row.InUse = true
				routed := slices.ContainsFunc(routes, func(r store.Route) bool { return r.Names(g.Name) })
				row.Groups = append(row.Groups, ProviderUse{Name: g.Name, Model: providerModel(g.Config), Provider: providerBurned(as, kind, g.Config), Routed: routed})
				break
			}
		}
	}
	for _, r := range crew {
		if r.Runner != "herdr" {
			continue
		}
		kind := r.Kind
		if kind == "" {
			kind = def
		}
		for i := range board.Kinds {
			row := &board.Kinds[i]
			if row.Kind == kind {
				row.InUse = true
				row.Crew = append(row.Crew, ProviderUse{Name: r.Name, Model: r.Model, Provider: providerBurned(as, kind, r.Config)})
				break
			}
		}
	}
	signedIn, err := providerSignedIns(ctx, st, board.Kinds)
	if err != nil {
		return nil, err
	}
	for i := range board.Kinds {
		board.Kinds[i].SignedIn = signedIn[board.Kinds[i].Kind]
	}
	type modelResult struct {
		index  int
		models []string
		err    error
	}
	results := make(chan modelResult)
	var wg sync.WaitGroup
	for i := range board.Kinds {
		row := &board.Kinds[i]
		if !row.InUse {
			row.ModelsUnknown = "not in use"
			continue
		}
		h, _ := agents.Lookup(row.Kind)
		if !providersHasModelLister(row.Kind) {
			row.ModelsUnknown = "no model lister"
			continue
		}
		wg.Add(1)
		go func(index int, harness store.Harness) {
			defer wg.Done()
			models, err := providersModels(harness, ctx)
			results <- modelResult{index: index, models: models, err: err}
		}(i, h)
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	for result := range results {
		row := &board.Kinds[result.index]
		if result.models != nil {
			row.Models = result.models
		}
		if result.err != nil {
			row.ModelsUnknown = result.err.Error()
		}
	}
	return board, nil
}

func providerModel(config map[string]any) string {
	model, _ := config["model"].(string)
	return model
}

// providerBurned is the provider an agent of kind with config burns, as the
// groups and crew pages name it: its provider setting, even where no source
// answers for it, else its kind's mapping in a source's limits table.
func providerBurned(as []limits.Answerer, kind string, config map[string]any) string {
	setting, _ := config["provider"].(string)
	_, name, _ := limits.Resolve(as, kind, setting)
	return name
}

// providerNames is each word a source's limits table maps a kind to, by name,
// with the maker of the first such kind that has one, the sources read by name
// as Resolve reads them and each one's kinds by name. A word none of whose
// kinds has a maker has no entry, nor has a provider setting no source maps.
func providerNames(as []limits.Answerer) []ProviderName {
	label := map[string]string{}
	for _, a := range as {
		for _, kind := range a.Limits.KindNames() {
			word := a.Limits.Kinds[kind]
			if h, _ := agents.Lookup(kind); h.Provider != "" && label[word] == "" {
				label[word] = h.Provider
			}
		}
	}
	names := []ProviderName{}
	for _, word := range slices.Sorted(maps.Keys(label)) {
		names = append(names, ProviderName{Name: word, Label: label[word]})
	}
	return names
}

// call makes the call name with the arguments body, an array of them or an
// object of them by name, and answers it.
func (a *api) call(w http.ResponseWriter, r *http.Request, name string, body json.RawMessage) {
	m, ok := a.methods[name]
	if !ok {
		writeJSON(w, noSuchMethod(name))
		return
	}
	ctx, err := callerCtx(r)
	if err != nil {
		writeJSON(w, reply{Error: toWire(err)})
		return
	}
	// A call a device made is counted by method and device; the
	// socket's requests carry no caller and are not counted.
	if c := callerOf(r); c != nil && a.meter != nil {
		a.meter.count(name, c.SaidBy, r.RemoteAddr == linkRemoteAddr)
	}
	result, more, err := invoke(ctx, m, body)
	if err != nil {
		if a.shapeErr != nil {
			err = a.shapeErr(ctx, m.name, err)
		}
		writeJSON(w, reply{Error: toWire(err)})
		return
	}
	writeJSON(w, reply{Result: result, More: more})
}

// callerCtx is the request's context with the session the call says it is
// of, as the store reads a caller (store.WithSession), the fresh
// sign-in it carries where it has one (store.WithFreshWitness), and the
// connection name it carries where it has one (store.WithConnection). A witness
// header that names no user and time refuses the call: only the web sets
// it, and a malformed one is no statement to approve under.
func callerCtx(r *http.Request) (context.Context, error) {
	ctx := r.Context()
	if id := r.Header.Get(SessionHeader); id != "" {
		ctx = store.WithSession(ctx, id)
	}
	if name := r.Header.Get(ConnectionHeader); name != "" {
		ctx = store.WithConnection(ctx, name)
	}
	if raw := r.Header.Get(DelegationHeader); raw != "" {
		var d store.DelegatedCall
		js, err := base64.StdEncoding.DecodeString(raw)
		if err == nil {
			err = json.Unmarshal(js, &d)
		}
		if err != nil {
			return nil, fmt.Errorf("the call's delegation is no delegated run's word: %w", err)
		}
		ctx = store.WithDelegation(ctx, d)
	}
	if raw := r.Header.Get(DelegatedPackHeader); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("the call's delegated apply record names no id")
		}
		ctx = store.WithDelegatedPack(ctx, id)
	}
	if raw := r.Header.Get(FreshWitnessHeader); raw != "" {
		fw, err := parseFreshWitness(raw)
		if err != nil {
			return nil, err
		}
		ctx = store.WithFreshWitness(ctx, fw.User, fw.AuthTime)
	}
	return ctx, nil
}

// parseFreshWitness is the fresh sign-in the header carries: the user the
// gateway authenticated and their authentication time in seconds since the
// epoch, apart by one space (FreshWitnessHeader). No second counts before
// the epoch: one names no authentication time, which the gate refuses in
// its own words.
func parseFreshWitness(raw string) (store.FreshWitness, error) {
	user, secs, ok := strings.Cut(raw, " ")
	if !ok || user == "" || secs == "" || strings.Contains(secs, " ") {
		return store.FreshWitness{}, fmt.Errorf("the call's fresh witness names no user and time")
	}
	n, err := strconv.ParseInt(secs, 10, 64)
	if err != nil {
		return store.FreshWitness{}, fmt.Errorf("the call's fresh witness names no user and time")
	}
	var at time.Time
	if n > 0 {
		at = time.Unix(n, 0).UTC()
	}
	return store.FreshWitness{User: user, AuthTime: at}, nil
}

func noSuchMethod(name string) reply {
	return reply{Error: &wireError{Code: "error", Message: "no such method " + name}}
}

// events streams the events after ?after=. still, when given, is asked
// every `every` and on an event that takes a way in away (endsAccess),
// before that event is sent: the stream ends when it says no. The socket
// gives none: whoever opened it can open it again. shape, when given, is
// what each event is sent as and whether it is sent at all: the listener
// holds back what a device is not told, and the socket sends every event
// as it is.
func (a *api) events(w http.ResponseWriter, r *http.Request, still func() bool, every time.Duration, shape func(store.Event) (store.Event, bool)) {
	after, err := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
	if err != nil && r.URL.Query().Get("after") != "" {
		http.Error(w, "bad after", http.StatusBadRequest)
		return
	}
	ch, err := a.st.Subscribe(r.Context(), after)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var tick <-chan time.Time
	if still != nil {
		t := time.NewTicker(every)
		defer t.Stop()
		tick = t.C
	}
	stream(w, r, a.writeTimeout, func() (any, bool) {
		for {
			select {
			case e, ok := <-ch:
				if !ok {
					return nil, false
				}
				if still != nil && endsAccess(e) && !still() {
					return nil, false
				}
				if shape != nil {
					var keep bool
					if e, keep = shape(e); !keep {
						continue
					}
				}
				return e, true
			case <-tick:
				if !still() {
					return nil, false
				}
			}
		}
	})
}

// endsAccess reports whether e may have taken a caller's way in away: a
// device removed, or a user with theirs. A stream replays the log, so the
// event may be of a device long since added again: it is a reason to ask,
// not the answer.
func endsAccess(e store.Event) bool {
	return e.Kind == "device_removed" || e.Kind == "user_removed"
}

func (a *api) blob(w http.ResponseWriter, r *http.Request) {
	ref, err := a.st.Blob(r.PathValue("hash"))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	} else if err != nil {
		if a.shapeErr != nil {
			err = a.shapeErr(r.Context(), "Blob", err)
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// A blob never changes, so its name is all a cache needs to know.
	w.Header().Set("Content-Type", ref.Type)
	w.Header().Set("ETag", `"`+ref.Hash+`"`)
	http.ServeFile(w, r, a.st.BlobPath(ref.Hash))
}

// stream writes what next yields as NDJSON until next reports false, the
// client goes away, or a write waits longer than writeTimeout on a reader
// that has stopped taking. The deadline is set per write, once next has
// yielded: a stream that is merely quiet is never cut off.
func stream(w http.ResponseWriter, r *http.Request, writeTimeout time.Duration, next func() (any, bool)) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()
	enc := json.NewEncoder(w)
	for r.Context().Err() == nil {
		v, ok := next()
		if !ok {
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if enc.Encode(v) != nil || rc.Flush() != nil {
			return
		}
	}
}

// invoke makes the call m with the arguments body and returns its result.
// A method that answers a list in parts (Conversation) returns, after the
// list, whether there is more of it: that is more, beside the result.
func invoke(ctx context.Context, m method, body json.RawMessage) (result any, more bool, err error) {
	t := m.fn.Type()
	var raw []json.RawMessage
	if len(body) > 0 && body[0] == '{' {
		var err error
		if raw, err = named(m.name, body); err != nil {
			return nil, false, err
		}
	} else if err := json.Unmarshal(body, &raw); err != nil {
		return nil, false, fmt.Errorf("arguments: %w", err)
	}
	// An argument a later build added is one a client of before leaves out
	// (Calls): it is the zero value by position as it is by name, so a
	// yardr left running from before the upgrade still makes the call.
	if _, stable := argNames(m.name); stable {
		for len(raw) < t.NumIn()-1 {
			raw = append(raw, json.RawMessage("null"))
		}
	}
	// A list a later build added to the end of a call (Claim's via) is one
	// a daemon of before leaves out: it is the empty list, so the daemon
	// still claims until it has replaced itself.
	if t.IsVariadic() && len(raw) == t.NumIn()-2 {
		raw = append(raw, json.RawMessage("null"))
	}
	if len(raw) != t.NumIn()-1 {
		return nil, false, fmt.Errorf("want %d arguments, got %d", t.NumIn()-1, len(raw))
	}
	args := []reflect.Value{reflect.ValueOf(ctx)}
	for i, a := range raw {
		argType := t.In(i + 1)
		p := reflect.New(argType)
		decodeErr := json.Unmarshal(a, p.Interface())
		// A named field gives one value even when its store method is
		// variadic; array callers and array-valued fields keep their list
		// form. This lets the public contract name a string viewer while
		// yardr clients still send the variadic slice they generate.
		if decodeErr != nil && len(body) > 0 && body[0] == '{' && t.IsVariadic() && i == len(raw)-1 && argType.Kind() == reflect.Slice {
			elem := reflect.New(argType.Elem())
			if json.Unmarshal(a, elem.Interface()) == nil {
				one := reflect.MakeSlice(argType, 1, 1)
				one.Index(0).Set(elem.Elem())
				p.Elem().Set(one)
				decodeErr = nil
			}
		}
		if decodeErr != nil {
			if names, _ := argNames(m.name); len(body) > 0 && body[0] == '{' {
				return nil, false, fmt.Errorf("argument %q: %w", names[i], decodeErr)
			}
			return nil, false, fmt.Errorf("argument %d: %w", i+1, decodeErr)
		}
		args = append(args, p.Elem())
	}
	// The last argument of a variadic method came as its list.
	call := m.fn.Call
	if t.IsVariadic() {
		call = m.fn.CallSlice
	}
	out := call(args)
	if err, _ := out[len(out)-1].Interface().(error); err != nil {
		return nil, false, err
	}
	switch len(out) {
	case 2:
		return out[0].Interface(), false, nil
	case 3:
		return out[0].Interface(), out[1].Bool(), nil
	}
	return nil, false, nil
}

type reply struct {
	Result any `json:"result,omitempty"`
	// More is beside the result of a call that was asked for a part of a
	// list: there is more of it than the limit let through.
	More  bool       `json:"more,omitempty"`
	Error *wireError `json:"error,omitempty"`
}

type wireError struct {
	Code    string `json:"code"` // not-found, taken, at-limit, device-taken, conflict, ambiguous, replacing, error
	Message string `json:"message"`
}

func toWire(err error) *wireError {
	code := "error"
	switch {
	case errors.Is(err, store.ErrNotFound):
		code = "not-found"
	case errors.Is(err, store.ErrTaken):
		code = "taken"
	case errors.Is(err, store.ErrAtLimit):
		code = "at-limit"
	case errors.Is(err, store.ErrDeviceTaken):
		code = "device-taken"
	case errors.Is(err, store.ErrConflict):
		code = "conflict"
	case errors.Is(err, store.ErrAmbiguous):
		code = "ambiguous"
	}
	return &wireError{Code: code, Message: err.Error()}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// dropDoorHeaders takes from a device's request what only a door of the
// yard's own machine says: a fresh sign-in, which only the web states,
// and a delegated run, which only the yardmaster's command states. The
// device's call is judged as the device's own.
func dropDoorHeaders(r *http.Request) {
	r.Header.Del(FreshWitnessHeader)
	r.Header.Del(DelegationHeader)
	r.Header.Del(DelegatedPackHeader)
}
