package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"yardr.dev/yardr/internal/store"
)

// What ends a yardr down that stopped nothing.

// callerWait bounds the question down asks of who is running it: the operator
// may be stopping a yard that misbehaves, so a server that does not answer it
// must not hold them. A variable so a test need not sit it out.
var callerWait = 5 * time.Second

// callerTeller is a store that says who its calls come from, as the yard's
// server reads it off the socket (rpc.Client.CallerKind).
type callerTeller interface {
	CallerKind(context.Context) (store.CallerKind, error)
}

// beforeDown is what down asks of the yard once its store answers and before
// it stops anything: that the caller is no agent (refuseAgentPane), then
// whatever first asks, when there is one.
func beforeDown(ctx context.Context, warn io.Writer, found downFound, first func(downFound) error) error {
	if err := refuseAgentPane(ctx, warn, found.st); err != nil || first == nil {
		return err
	}
	return first(found)
}

// refuseAgentPane refuses a down run from the pane of an agent, of a bead or
// of the crew: it would stop the yard and then hold the daemon's lock, which
// makes the store serve it the daemon's writes, and stopping the yard is the
// operator's. Only an answer that says it is an agent refuses. Where there is
// none (an error, no answer within callerWait) or the server cannot identify
// the peer, as it cannot a person's terminal in another pid namespace, down
// goes on as it did before it asked and says so: the guard is against an
// agent's ordinary mistake, and must never be why the operator cannot stop the
// yard.
func refuseAgentPane(ctx context.Context, warn io.Writer, st store.API) error {
	t, ok := st.(callerTeller)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, callerWait)
	defer cancel()
	kind, err := t.CallerKind(ctx)
	switch {
	case err != nil:
		fmt.Fprintf(warn, "yardr down: the caller was not checked: %v\n", err)
	case kind == store.CallerUnknown:
		fmt.Fprintf(warn, "yardr down: the caller was not checked: the server sees %s\n", kind)
	case kind == store.CallerBead || kind == store.CallerCrew:
		return errAgentPane{kind: kind}
	}
	return nil
}

// errAgentPane ends a down run from an agent's pane.
type errAgentPane struct {
	kind store.CallerKind
	// cmd is the command refused: down, unless another that stops the yard by
	// it says its own.
	cmd string
}

func (e errAgentPane) Error() string {
	return fmt.Sprintf("yardr %s is the operator's: run it in your own terminal (this is %s)", or(e.cmd, "down"), e.kind)
}

// errDownRefused ends a down that stopped no agent because nobody could be
// asked about the agents at work.
type errDownRefused struct {
	busy  int
	yardr string
	// stopped says what was stopped before that (downFound.stoppedSoFar).
	stopped string
	// cmd is the command that stops them with --yes: down, unless another
	// that stops the yard by it says its own.
	cmd string
}

func (e errDownRefused) Error() string {
	return fmt.Sprintf("%s in the middle of something and nobody to ask (no terminal): %s. To stop them all the same: %s %s --yes",
		isAre1(e.busy, "agent"), e.stopped, e.yardr, or(e.cmd, "down"))
}

// isAre1 is "1 agent is", "3 agents are".
func isAre1(n int, one string) string {
	if n == 1 {
		return "1 " + one + " is"
	}
	return fmt.Sprintf("%d %ss are", n, one)
}
