package store

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// followAsk is a run ask of command for mckean that follows lead, at option.
func followAsk(lead uint64, option int, command string) Ask {
	a := listAsk("mckean", command)
	a.Run.Follows = &AskFollows{Lead: lead, Option: option}
	return a
}

// answeredAs is the state of each of seqs on the bead, in order.
func (y *askYard) answeredAs(t *testing.T, seqs ...uint64) []AskState {
	t.Helper()
	var out []AskState
	for _, s := range seqs {
		out = append(out, y.asked(t, s).State)
	}
	return out
}

// A follow-on of a card no row fits carries its words as general, as the
// run's, so the member's cut holds them as the card's own are held; a
// row's follow-on carries none.
func TestFollowsAskedCarriesGeneralWords(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	words := []string{"bead", "list", "all"}
	gen := y.ask(t, Ask{Question: "May I?", To: "mckean", Context: []string{"it is needed for the work"},
		Run: &AskRun{General: words, Follows: &AskFollows{Lead: lead}}}, "yardmaster")
	row := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	q, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != lead {
		t.Fatalf("the queue = %+v, %v, want the lead alone", q, err)
	}
	byAsk := map[uint64]FollowAsked{}
	for _, f := range q.Open[0].Follows {
		byAsk[f.Ask] = f
	}
	if got := byAsk[gen].General; !slices.Equal(got, words) {
		t.Errorf("the general follow-on's general = %q, want %q", got, words)
	}
	if got := byAsk[row].General; got != nil {
		t.Errorf("the row follow-on's general = %q, want none", got)
	}
}

// A card with follow-ons is one card: the person's queue shows the lead with
// its follow-ons and the strongest weight of them all, and leaves the
// follow-ons out. Its approval is held to how many the client showed and to
// that weight, and runs the lead and then each follow-on in order, each in a
// write of its own, until one is refused: that one and the ones after it wait
// as cards of their own.
func TestFollowOnsRunAfterTheirLead(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	grant := y.ask(t, followAsk(lead, 0, "source grant crm note --crew yardmaster"), "yardmaster")
	updates := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	last := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=5"), "yardmaster")

	q, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != lead {
		t.Fatalf("the queue = %+v, %v, want the lead alone", q, err)
	}
	open := q.Open[0]
	if len(open.Follows) != 3 || open.Follows[0].Ask != grant || open.Follows[0].Command != "yardr source grant crm note --crew yardmaster" ||
		open.Follows[1].Ask != updates || open.Follows[2].Ask != last {
		t.Fatalf("the lead's follow-ons = %+v", open.Follows)
	}
	if got := weightClasses(open.Weight); !slices.Equal(got, []string{WeightOutside}) {
		t.Fatalf("the card weighs %v, want the grant's outside", got)
	}
	v, err := y.Bead(y.ctx, y.bead)
	if err != nil || len(v.Asks) != 4 || len(v.Asks[0].Follows) != 3 || len(v.Asks[1].Follows) != 0 {
		t.Fatalf("the bead's asks = %+v, %v", v, err)
	}

	// Shown too few, or weighed not, nothing runs and nothing is written.
	want := "this card carries 2 more commands that were not shown here; approve it where they are shown, or update this client"
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 1); err == nil || err.Error() != want {
		t.Fatalf("approving with one shown = %v, want %q", err, want)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 4); !errors.Is(err, ErrConflict) {
		t.Fatalf("approving with more shown than the card carries = %v, want a conflict", err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", false, nil, 3); err == nil || !strings.Contains(err.Error(), "is weighty (outside): approve it where its weight is shown") {
		t.Fatalf("approving the weighty card without the word = %v", err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, grant, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "follows ask "+itoa(lead)+", which still waits") {
		t.Fatalf("approving a follow-on alone = %v", err)
	}
	if answers := answerNotes(t, y); len(answers) != 0 {
		t.Fatalf("a refused approval left answers %+v", answers)
	}

	// The third follow-on is stale at its turn, since the second changed
	// what it says is there now: the run stops there.
	done, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	f := done.Follows
	if f == nil || len(f.Ran) != 2 || f.Ran[0].Ask != grant || f.Ran[1].Ask != updates || !slices.Equal(f.Wait, []uint64{last}) || f.Refused == "" {
		t.Fatalf("the follow-ons did %+v", f)
	}
	if got := y.answeredAs(t, lead, grant, updates, last); !slices.Equal(got, []AskState{AskAnswered, AskAnswered, AskAnswered, AskOpen}) {
		t.Fatalf("the asks are %v after the approval", got)
	}
	if got := y.grants(t); len(got) != 1 {
		t.Fatalf("the grants after the approval = %v", got)
	}
	// The ones that wait are cards of their own now.
	q, err = y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != last || len(q.Open[0].Follows) != 0 {
		t.Fatalf("the queue after the approval = %+v, %v", q.Open, err)
	}

	// Filing cannot change the count between an approval's read and write.
	tracing := listYard(t)
	lead = tracing.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	tracing.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	bead, err := tracing.GetBead(tracing.ctx, tracing.bead)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var gate sync.Once
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	tracing.SetPolicy(storePolicyFunc(func(_ context.Context, _ *bolt.Tx, _ string, act Action, _ Object) error {
		if act == ActSee {
			gate.Do(func() { close(entered); <-release })
		}
		return nil
	}))
	approved := make(chan error, 1)
	go func() {
		_, err := tracing.ApproveAsk(tracing.ctx, tracing.bead, lead, "mckean", true, nil, 1)
		approved <- err
	}()
	<-entered
	filed := make(chan error, 1)
	go func() {
		_, err := tracing.AddAsk(tracing.ctx, tracing.bead, followAsk(lead, 0, "source set crm updates_per_hour=5"), "yardmaster")
		filed <- err
	}()
	key := "follow\x00" + bead.UUID + "\x00" + itoa(lead)
	deadline := time.Now().Add(5 * time.Second)
	locked := false
	for time.Now().Before(deadline) {
		tracing.askLocks.mu.Lock()
		l := tracing.askLocks.locks[key]
		refs := 0
		if l != nil {
			refs = l.refs
		}
		tracing.askLocks.mu.Unlock()
		if refs == 2 {
			locked = true
			break
		}
		runtime.Gosched()
	}
	if !locked {
		t.Fatal("approval and follow-on filing did not contend on the card lock")
	}
	select {
	case err := <-filed:
		t.Fatalf("follow-on filing passed the held approval: %v", err)
	default:
	}
	unblock()
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	if err := <-filed; err == nil {
		t.Fatal("a follow-on was filed after its lead had been approved")
	}

	// The count is not disclosed before the card's read gate.
	hidden := listYard(t)
	hiddenLead := hidden.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	hidden.ask(t, followAsk(hiddenLead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	hidden.SetPolicy(storePolicyFunc(func(_ context.Context, _ *bolt.Tx, _ string, act Action, _ Object) error {
		if act == ActSee {
			return errors.New("hidden")
		}
		return nil
	}))
	if _, err := hidden.ApproveAsk(hidden.ctx, hidden.bead, hiddenLead, "mckean", false, nil, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approving a card the actor cannot read = %v, want not found", err)
	}
}

// A follow-on is refused where it would follow no card: a lead on another
// bead or answered, a follow-on, another person's card, an option of a
// command or a command of a pick, and a sixth on one lead, which says why.
func TestFollowOnRefusals(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	const cmd = "source set crm calls_per_hour=30"
	lead := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	follow := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	pick := y.ask(t, Ask{Question: "Which?", To: "mckean", Context: []string{"one of two"},
		Options: []AskOption{{Label: "this", Consequence: "this"}, {Label: "that", Consequence: "that"}}}, "yardmaster")
	answered := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	y.answer(t, Answer{Ask: answered, Decline: true, Words: "no"}, "mckean")
	toAda := y.ask(t, listAsk("ada", "subscribe ada yardr --done"), "yardmaster")
	for _, c := range []struct {
		ask  Ask
		want string
	}{
		{followAsk(999, 0, cmd), "has no ask 999: a follow-on follows a card on its own bead"},
		{followAsk(answered, 0, cmd), "is declined: a follow-on follows a card that still waits"},
		{followAsk(follow, 0, cmd), "follows ask " + itoa(lead) + " itself"},
		{followAsk(toAda, 0, cmd), "is for ada, and this one for mckean"},
		{followAsk(lead, 1, cmd), "is a command and has no options"},
		{followAsk(pick, 0, cmd), "proposes no command: name the option"},
		{followAsk(pick, 3, cmd), "has no option 3"},
		{followAsk(pick, 4, cmd), "has no option 4"},
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, c.ask, "yardmaster"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("following %+v = %v, want %q", c.ask.Run.Follows, err, c.want)
		}
	}
	for range MaxFollows - 1 {
		y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	}
	_, err := y.AddAsk(y.ctx, y.bead, followAsk(lead, 0, cmd), "yardmaster")
	if err == nil || !strings.Contains(err.Error(), "carries 5 follow-ons already") || !strings.Contains(err.Error(), "read aloud by voice clients") ||
		!strings.Contains(err.Error(), "a plan, which yardr line apply carries") {
		t.Fatalf("a sixth follow-on = %v", err)
	}
	// Each option counts its own five.
	y.ask(t, followAsk(pick, 1, cmd), "yardmaster")
}

// Declining the lead declines its follow-ons in the same write; a pick runs
// the follow-ons of the option picked and takes back the others', and is held
// to how many the client showed as an approval is.
func TestFollowOnsEndWithTheirLead(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	const cmd = "source set crm calls_per_hour=30"
	lead := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	a := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	b := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	if err := y.DeclineAsk(y.ctx, y.bead, lead, "not now", "mckean"); err != nil {
		t.Fatal(err)
	}
	if got := y.answeredAs(t, lead, a, b); !slices.Equal(got, []AskState{AskDeclined, AskDeclined, AskDeclined}) {
		t.Fatalf("after the lead's decline the asks are %v", got)
	}

	pick := y.ask(t, Ask{Question: "Which limit?", To: "mckean", Context: []string{"one of two"},
		Options: []AskOption{{Label: "low", Consequence: "set 20"}, {Label: "high", Consequence: "set 40"}}}, "yardmaster")
	low := y.ask(t, followAsk(pick, 1, "source set crm calls_per_hour=20"), "yardmaster")
	high := y.ask(t, followAsk(pick, 2, "source set crm calls_per_hour=40"), "yardmaster")
	if err := y.AnswerAsk(y.ctx, y.bead, pick, 1, "", "mckean", false, nil, 0); err == nil || !strings.Contains(err.Error(), "this card carries 2 more commands that were not shown here") {
		t.Fatalf("a pick that showed none = %v", err)
	}
	if got := y.answeredAs(t, pick, low, high); !slices.Equal(got, []AskState{AskOpen, AskOpen, AskOpen}) {
		t.Fatalf("a refused pick left the asks %v", got)
	}
	if err := y.AnswerAsk(y.ctx, y.bead, pick, 1, "", "mckean", false, nil, 2); err != nil {
		t.Fatal(err)
	}
	if got := y.answeredAs(t, pick, low, high); !slices.Equal(got, []AskState{AskAnswered, AskAnswered, AskTakenBack}) {
		t.Fatalf("after the pick the asks are %v", got)
	}
	if got := y.source(t).CallLimit(); got != 20 {
		t.Fatalf("calls_per_hour is %d after the pick, want the picked option's 20", got)
	}
}

// shown counts the follow-ons a client showed, so an asker who takes one back
// and files another keeps the count: the card is refused, and nothing runs,
// rather than run a command the person never saw.
func TestFollowOnSwappedAfterItWasShown(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	shown := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	if err := y.TakeBackAsk(y.ctx, y.bead, shown, "swapped", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	swapped := y.ask(t, followAsk(lead, 0, "source set crm calls_per_hour=20"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 1); err == nil || !strings.Contains(err.Error(), "had a command taken off its card") {
		t.Fatalf("the approval of a card whose follow-on was swapped = %v", err)
	}
	if got := y.answeredAs(t, lead, swapped); !slices.Equal(got, []AskState{AskOpen, AskOpen}) {
		t.Fatalf("a refused approval left the asks %v", got)
	}
	if got := y.source(t).CallLimit(); got == 20 || got == 30 {
		t.Fatalf("calls_per_hour is %d: a refused card ran", got)
	}
}
