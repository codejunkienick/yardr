package server

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/yardkey"
)

// teammatesToRead maps four teammates, none of them invited through the
// edge: eve, hal and ned have no device, and sam has one.
func teammatesToRead(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	for _, name := range []string{"eve", "hal", "ned", "sam"} {
		if _, err := st.AddUser(ctx, name, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting(ctx, store.WebJWTUsersSetting, "eve@example.net=eve, hal@example.net=hal, ned@example.net=ned, sam@example.net=sam", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDevice(ctx, "sam", "phone", "mckean"); err != nil {
		t.Fatal(err)
	}
}

// standsAs reads the teammates and fails unless each stands as want says, by
// user: the call answers whatever the edge does.
func standsAs(t *testing.T, st *store.Store, step string, want map[string]string) []store.Teammate {
	t.Helper()
	rows, err := st.Teammates(context.Background())
	if err != nil || len(rows) != len(want) {
		t.Fatalf("%s: Teammates = %+v, %v, want %d rows", step, rows, err, len(want))
	}
	for _, row := range rows {
		if row.State != want[row.Name] {
			t.Errorf("%s: %s stands %q, want %q", step, row.Name, row.State, want[row.Name])
		}
	}
	return rows
}

// The teammates stand where the edge says through the server's own way to it,
// signed to the edge and asked of the stand-in: invited and accepted as it
// words them, and paired where a device stands whatever it says. An edge with
// no word of an address, a row it has removed, an edge from before the read,
// one that refuses it and one that does not answer each leave the rest
// unknown, and the call still answers; the failures are logged without an
// address. A yard connected to no edge reads unknown too, and says nothing.
func TestTeammatesStandWhereTheEdgeSaysThroughTheStandIn(t *testing.T) {
	st, _, _, edge, wrapped, c, _ := teammateCarrierYard(t)
	teammatesToRead(t, st)
	var logged bytes.Buffer
	// Asked at every read, each step reads the edge afresh: the minute is
	// the next test's.
	st.SetMemberStates((&memberStates{ask: c.readMemberStates, log: slog.New(slog.NewTextHandler(&logged, nil))}).read)
	mailed := time.Date(2026, 12, 9, 10, 12, 0, 0, time.UTC)
	says := func(rows []standin.EdgeMemberState, refuse int) {
		edge.Behave(func(b *standin.EdgeBehaviour) {
			b.MemberStates, b.MemberRefuse, b.MemberReason = rows, refuse, "no read"
		})
	}
	says([]standin.EdgeMemberState{
		{Email: "eve@example.net", State: "invited", Mailed: mailed},
		{Email: "hal@example.net", State: "active"},
		{Email: "ned@example.net", State: "removed"},
		{Email: "sam@example.net", State: "active"},
	}, 0)
	rows := standsAs(t, st, "the edge's word", map[string]string{"eve": "invited", "hal": "accepted", "ned": "unknown", "sam": "paired"})
	if rows[0].Mailed == nil || !rows[0].Mailed.Equal(mailed) || rows[1].Mailed != nil {
		t.Errorf("mailed = %v for eve and %v for hal, want eve's time and none for hal", rows[0].Mailed, rows[1].Mailed)
	}
	if reads := edge.State().MemberStateReads; reads != 1 {
		t.Errorf("the edge took %d reads of its states, want the one", reads)
	}
	unknown := map[string]string{"eve": "unknown", "hal": "unknown", "ned": "unknown", "sam": "paired"}
	says([]standin.EdgeMemberState{}, 0)
	standsAs(t, st, "an edge that holds none of them", unknown)
	if logged.Len() != 0 {
		t.Errorf("an edge that holds no member logged %q, want nothing", logged.String())
	}
	says(nil, 0)
	standsAs(t, st, "an edge from before the read", unknown)
	says([]standin.EdgeMemberState{}, http.StatusServiceUnavailable)
	standsAs(t, st, "an edge that refuses the read", unknown)
	wrapped.setDown(true)
	standsAs(t, st, "an edge that does not answer", unknown)
	if got := logged.String(); strings.Count(got, "the teammates' states are not read") != 3 || strings.Contains(got, "example.net") {
		t.Errorf("the three failures logged %q, want each once and no address", got)
	}

	// No edge at all is no failure of a read, and leaves no line.
	bare, home, _ := carryYard(t)
	teammatesToRead(t, bare)
	logged.Reset()
	bare.SetMemberStates((&memberStates{ask: testCarrier(bare, home, "boot").readMemberStates, log: slog.New(slog.NewTextHandler(&logged, nil))}).read)
	standsAs(t, bare, "a yard with no edge", unknown)
	if logged.Len() != 0 {
		t.Errorf("a yard with no edge logged %q, want nothing", logged.String())
	}
}

// The edge is asked at most once a minute, whoever reads: readers that arrive
// together share the one ask, the answer stands for the minute whatever the
// edge says since, and an answer that failed stands as well. When it is old
// the next read asks again.
func TestMemberStatesAreAskedOnceAMinute(t *testing.T) {
	st, _, _, edge, _, c, _ := teammateCarrierYard(t)
	teammatesToRead(t, st)
	reader := &memberStates{ask: c.readMemberStates, every: time.Minute, log: quiet}
	st.SetMemberStates(reader.read)
	says := func(state string, refuse int) {
		edge.Behave(func(b *standin.EdgeBehaviour) {
			b.MemberStates = []standin.EdgeMemberState{{Email: "eve@example.net", State: state}}
			b.MemberRefuse, b.MemberReason = refuse, "no read"
		})
	}
	reads := func(want int) {
		t.Helper()
		if got := edge.State().MemberStateReads; got != want {
			t.Errorf("the edge took %d reads of its states, want %d", got, want)
		}
	}
	says("invited", 0)
	var readers sync.WaitGroup
	together := make(chan struct{})
	for range 8 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-together
			if rows, err := st.Teammates(context.Background()); err != nil || len(rows) != 4 || rows[0].State != "invited" {
				t.Errorf("a reader got %+v, %v, want eve invited", rows, err)
			}
		}()
	}
	close(together)
	readers.Wait()
	reads(1)

	says("active", 0)
	standsAs(t, st, "within the minute", map[string]string{"eve": "invited", "hal": "unknown", "ned": "unknown", "sam": "paired"})
	reads(1)
	reader.every = 0
	standsAs(t, st, "past the minute", map[string]string{"eve": "accepted", "hal": "unknown", "ned": "unknown", "sam": "paired"})
	reads(2)

	says("active", http.StatusServiceUnavailable)
	standsAs(t, st, "an edge that refuses", map[string]string{"eve": "unknown", "hal": "unknown", "ned": "unknown", "sam": "paired"})
	reads(3)
	reader.every = time.Minute
	says("active", 0)
	standsAs(t, st, "a refusal standing", map[string]string{"eve": "unknown", "hal": "unknown", "ned": "unknown", "sam": "paired"})
	reads(3)
}

// The server gives the store its way to the edge: a yard connected to an edge
// answers Teammates over its socket with what the edge says of each address.
func TestServerGivesTheStoreTheEdgesWord(t *testing.T) {
	ctx := context.Background()
	c := home(t)
	edge, err := standin.NewEdge()
	if err != nil {
		t.Fatal(err)
	}
	// Plain http, which a yard takes of an edge on its own machine alone.
	srv := httptest.NewServer(edge)
	t.Cleanup(srv.Close)
	mailed := time.Date(2026, 12, 9, 10, 12, 0, 0, time.UTC)
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MemberStates = []standin.EdgeMemberState{{Email: "eve@example.net", State: "invited", Mailed: mailed}}
	})
	st, err := store.Open(c.DBPath(), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUser(ctx, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUser(ctx, "eve", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.WebJWTUsersSetting, "eve@example.net=eve", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := yardkey.Ensure(config.At(c.Home).PeerKey()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.EdgeSetting, store.Edge{URL: srv.URL, Key: edge.PublicKey(), Handle: "jo"}.String(), "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(ctx); err != nil {
		t.Fatal(err)
	}
	start(t, &runner{c: c})
	rows, err := rpc.NewClient(c.Socket()).Teammates(ctx)
	if err != nil || len(rows) != 1 || rows[0].State != "invited" || rows[0].Mailed == nil || !rows[0].Mailed.Equal(mailed) {
		t.Fatalf("Teammates over the socket = %+v, %v, want eve invited, mailed at %v", rows, err, mailed)
	}
}
