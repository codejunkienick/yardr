package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
)

// yardr down reads the yard through its server before it stops anything: the
// agents it stops are the ones the store has on record. A server whose process
// runs and answers nothing cannot be asked anything, so down stops the daemon
// and it by their pids, which needs no server, and reads the yard through a
// new one. down sends no SIGKILL: a server that does not stop when it is asked
// to is the person's to kill.

// downFound is the yard as down found it.
type downFound struct {
	st store.API
	// serverWas is whether a server ran before this down: one that answered,
	// or one that answered nothing and was stopped. A down that ends before
	// it stops the yard leaves a server running where this is set.
	serverWas bool
	// hung is set where a server answered nothing and was stopped, so down
	// has stopped something even where it ends before it gets to the agents.
	hung bool
	// daemon is the pid of the daemon stopped with that server, 0 when none
	// ran or none had to be.
	daemon int
}

// readForDown is the yard as down reads it. The agents are in the store, so a
// server that was stopped is started to ask it: agents can outlive it, and one
// that runs starts it again. Where the server answers nothing
// (server.ErrNoAnswer) the daemon and then it are stopped, and a new server
// reads the yard; where it does not stop, unread is down's answer.
func (a *app) readForDown(ctx context.Context, warn io.Writer, cfg *config.Config) (found downFound, unread *downReport, err error) {
	found.serverWas = serverRunning(ctx, cfg)
	found.st, err = a.store(ctx)
	if !errors.Is(err, server.ErrNoAnswer) {
		return found, nil, err
	}
	// A daemon that does not stop here is stopped, or said, where a plain
	// down stops it.
	pid, derr := stopDaemon(cfg, stopWait)
	if serr := stopServer(cfg); serr != nil {
		// A pidfile that is gone is a server that ended while down waited:
		// there is nothing to kill.
		if serverPID, perr := server.PID(cfg); perr == nil {
			return found, unreadReport(cfg, pid, derr, serverPID, serr), nil
		}
	}
	found.serverWas, found.hung, found.daemon = true, true, pid
	fmt.Fprintln(warn, "the yard server answered nothing; it was stopped, and the yard is read again")
	if pid != 0 {
		fmt.Fprintf(warn, "the daemon was stopped with it (pid %d): %s up starts it again\n", pid, yardrAt(cfg.Home))
	}
	found.st, err = a.store(ctx)
	return found, nil, err
}

// unreadReport is down's answer where the server answered nothing and did not
// stop: the daemon as it ended, what else runs as it is, and the server with
// what ends it. Only the store knows the agents, so none is listed and none
// is stopped.
func unreadReport(cfg *config.Config, daemonPID int, derr error, serverPID int, serr error) *downReport {
	yardr := yardrAt(cfg.Home)
	daemon := downFound{daemon: daemonPID}.daemonPart(cfg)
	if derr != nil {
		daemon.Error, daemon.Do = derr.Error(), daemonStopDo(yardr)
	}
	srv := yardPart{Part: partServer, Running: true, PID: serverPID,
		Error: serr.Error() + "; the agents were not read",
		Do:    fmt.Sprintf("kill -KILL %d, then: %s down", serverPID, yardr)}
	return &downReport{Home: cfg.Home, Agents: []yardAgent{}, unread: true,
		Parts: append(append([]yardPart{daemon}, others(cfg)...), srv)}
}

// daemonPart is the daemon as down finds it: stopped already, where it was
// stopped with a server that answered nothing.
func (f downFound) daemonPart(cfg *config.Config) yardPart {
	p := yardPart{Part: svcDaemon, Running: config.DaemonRunning(cfg.DaemonLock()), PID: config.DaemonPID(cfg.DaemonLock())}
	if !p.Running && f.daemon != 0 {
		p.Stopped, p.PID = true, f.daemon
	}
	return p
}

// stoppedSoFar is what a down that ends before it stops an agent says it has
// stopped.
func (f downFound) stoppedSoFar() string {
	if f.hung {
		return "no agent was stopped"
	}
	return "nothing was stopped"
}

// daemonStopDo is what to do about a daemon down could not stop.
func daemonStopDo(yardr string) string {
	return fmt.Sprintf("%s daemon stop --wait 2m, then: %s down", yardr, yardr)
}

// others are the long-running parts after the daemon (the first of
// longRunnings) as they are now.
func others(cfg *config.Config) []yardPart {
	var out []yardPart
	for _, k := range longRunnings[1:] {
		p := yardPart{Part: k.Name}
		if run := k.running(cfg); len(run) > 0 {
			p.Running, p.PID = true, run[0].PID
		}
		out = append(out, p)
	}
	return out
}
