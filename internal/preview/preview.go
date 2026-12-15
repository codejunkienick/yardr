// Package preview is the yard's preview supervisor: it runs approved
// previews as the yard user, keeps them running, captures their logs and
// carries their traffic. It is part of yardr server; the registry it
// reads is the store's previews table, and its yard-side endpoint is
// served over the preview link role beside the yard's own link. The
// edge's origin and the approval card are other beads: this package
// names no preview host.
package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"yardr.dev/yardr/internal/store"
)

// Store is what the supervisor needs of the yard's store. *store.Store
// satisfies it in the server; tests give a throwaway store the same way.
type Store interface {
	Previews(ctx context.Context) ([]store.Preview, error)
	GetPreview(ctx context.Context, app string) (*store.Preview, error)
	UpdatePreview(ctx context.Context, app string, upd store.PreviewUpdate) (*store.Preview, error)
	CheckPreviewTree(ctx context.Context, app string) error
	KeepPageRows(ctx context.Context) error
	GetBead(ctx context.Context, id string) (*store.Bead, error)
	LogPreviewEvent(ctx context.Context, app, kind, detail string) error
	Settings(ctx context.Context) (map[string]string, error)
}

// Defaults: a Supervisor field left at its zero value takes the default
// below, so tests may shorten the clocks without changing the shipped
// figures.
const (
	defaultPoll       = time.Second
	defaultBindWait   = 10 * time.Second
	defaultMemoryTick = 10 * time.Second
	defaultMemoryHold = time.Minute
	defaultStartWait  = 10 * time.Second
)

// crashBackoffs is how long the supervisor waits before restarting a
// crashed preview again: immediately, then 5, 25 and 125 seconds. A fifth
// unclean exit in ten minutes leaves it crashed.
var crashBackoffs = []time.Duration{0, 5 * time.Second, 25 * time.Second, 125 * time.Second}

// crashWindow and crashLimit are the flapping rule: an unclean exit that
// brings the count inside crashWindow to crashLimit leaves the preview
// crashed instead of restarting it.
const (
	crashWindow = 10 * time.Minute
	crashLimit  = 5
)

// TerminateGrace is how long a stop waits after TERM before KILL: kill's
// fuse for the process's exit, and terminateGroup's waits after TERM and
// after KILL (a variable so a test need not wait it out).
var TerminateGrace = 2 * time.Second

// Supervisor keeps a yard's approved previews running.
type Supervisor struct {
	Store Store
	// Home is the yard's home: the preview logs live under it.
	Home string
	Log  *slog.Logger

	// Poll is how often the supervisor reconciles the registry with
	// its processes; BindWait how long a start may take to bind its
	// port; MemoryTick and MemoryHold shape the RSS watcher; MemLimit
	// is the RSS cap in bytes. Zero takes the default beside it.
	Poll, BindWait, MemoryTick, MemoryHold time.Duration
	MemLimit                               int64
	// Backoffs replaces crashBackoffs (tests shorten it).
	Backoffs []time.Duration
	// WatchPoll and WatchSettle shape what a watch's stream reads of its
	// directory (watch.go); zero takes the default beside them.
	WatchPoll, WatchSettle time.Duration
	// pages answers a request on a kept page's row (page.go); nil answers 404.
	pages PageServer
	// EdgeHTTP makes the calls that report previews to the edge (report.go);
	// nil is a client with the system's roots, and a test gives the one that
	// trusts its stand-in edge. ReportRetry is how long a report the edge did
	// not answer waits before it is made again; zero takes the default.
	EdgeHTTP    *http.Client
	ReportRetry time.Duration
	// SocketRefresh is how often a socket's frames may refresh a
	// preview's last-request moment; zero takes a minute (socket.go).
	SocketRefresh time.Duration

	mu       sync.Mutex
	running  map[string]*proc
	inflight map[string]int
	sockets  map[string]int       // app -> sockets open
	touched  map[string]time.Time // app -> last socket refresh written
	over     map[string]time.Time // app -> first moment over the memory cap
	// portProbe is the readiness check waitPort uses; tests set it to observe
	// a request before they release a held app.
	portProbe func(int) (string, portState)
	// life is the context Run was given, kept for the watchers of every
	// start (see lifetime); nil until Run begins.
	life         context.Context
	runReady     chan struct{}
	runReadyOnce sync.Once
	startMu      sync.Mutex // one start at a time
	rebooted     bool
	report       reporting
}

type proc struct {
	cmd      *exec.Cmd
	pgid     int
	started  time.Time
	stopping bool
	logsDone <-chan struct{}
	output   *rotateWriter
	done     chan struct{}
}

// New returns a supervisor for the yard at home.
func New(st Store, home string, log *slog.Logger) *Supervisor {
	if log == nil {
		log = slog.Default()
	}
	return &Supervisor{Store: st, Home: home, Log: log, report: newReporting(),
		running: map[string]*proc{}, inflight: map[string]int{}, sockets: map[string]int{},
		touched: map[string]time.Time{}, over: map[string]time.Time{},
		runReady: make(chan struct{})}
}

func (s *Supervisor) poll() time.Duration {
	if s.Poll > 0 {
		return s.Poll
	}
	return defaultPoll
}

func (s *Supervisor) bindWait() time.Duration {
	if s.BindWait > 0 {
		return s.BindWait
	}
	return defaultBindWait
}

func (s *Supervisor) backoffs() []time.Duration {
	if len(s.Backoffs) > 0 {
		return s.Backoffs
	}
	return crashBackoffs
}

// logPath is the preview's captured output file.
func (s *Supervisor) logPath(app string) string {
	return filepath.Join(s.Home, "previews", app+".log")
}

// Run supervises until ctx ends, then stops every preview it runs: a
// preview does not outlive the supervisor that watches it, and a server
// that replaces itself starts its successor's previews from the
// registry as stopped. It also reports the previews to the edge the yard is
// connected to (report.go), and does not return before that is done with
// the store. ctx is also the life of what every start leaves behind, one a
// request made included (lifetime), and once it has ended no start is made.
func (s *Supervisor) Run(ctx context.Context) {
	tick := time.NewTicker(s.poll())
	defer tick.Stop()
	memTick := time.NewTicker(s.memoryTick())
	defer memTick.Stop()
	s.mu.Lock()
	s.life = ctx
	s.mu.Unlock()
	s.runReadyOnce.Do(func() { close(s.runReady) })
	if ctx.Err() != nil {
		return
	}
	var reports sync.WaitGroup
	defer reports.Wait()
	reports.Go(func() { s.keepReported(ctx) })
	s.reconcile(ctx, true)
	for {
		select {
		case <-ctx.Done():
			s.stopAll()
			return
		case <-tick.C:
			s.reconcile(ctx, false)
		case <-memTick.C:
			s.checkMemory(ctx)
		}
	}
}

// RunReady returns a channel closed when Run has retained its context. A
// caller should wait for it before serving requests whose starts need the
// supervisor's lifetime rather than the request's.
func (s *Supervisor) RunReady() <-chan struct{} {
	return s.runReady
}

func (s *Supervisor) memoryTick() time.Duration {
	if s.MemoryTick > 0 {
		return s.MemoryTick
	}
	return defaultMemoryTick
}

// lifetime is the context a start's watchers live by: the guard that the
// preview binds loopback alone, and the handling of its exit. It is Run's, so
// that a preview a request starts is watched as one the supervisor starts: a
// request's own context ends when its handler returns, and watchers that lived
// by it would end with the first answer. Where no Run has begun (a start made
// directly, as a test does) nothing is there to end them but the process they
// watch, so they take the caller's values and none of its cancellation.
func (s *Supervisor) lifetime(caller context.Context) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.life != nil {
		return s.life
	}
	return context.WithoutCancel(caller)
}

// reconcile brings the processes in line with the registry: approved
// previews start, stopped ones are killed, idle and aged ones stop.
func (s *Supervisor) reconcile(ctx context.Context, first bool) {
	// What is in flight is read before the rows, and the idle checks below
	// judge by this copy, not by the live counts. A request, a socket or a
	// stream writes its last moment to the row before it gives its count back,
	// so a count of zero read here means every moment that left with it is in
	// the rows read next. Read the other way round, a pass could take a row from
	// before that moment and a count from after the release, find a last request
	// older than the idle bound with nothing in flight, and stop a preview that
	// was asked for as the pass began. A request may enter after this copy, so
	// the idle checks also read the live count immediately before stopping.
	s.mu.Lock()
	inflight := maps.Clone(s.inflight)
	s.mu.Unlock()
	all, err := s.Store.Previews(ctx)
	if err != nil {
		s.Log.Warn("preview: the registry is not read", "err", err)
		return
	}
	settings, _ := s.Store.Settings(ctx)
	idle := store.PreviewIdle(settings)
	now := time.Now()
	if first && !s.rebooted {
		s.rebooted = true
		s.keepPageRows(ctx)
		// A box reboot, or a server restart, leaves every app stopped for
		// its person to start. A watch and a page run no code to
		// resurrect, so they stand: an upgrade restarts the server.
		for _, p := range all {
			if p.State == store.PreviewRunning && p.Kind == "" {
				detail := "reboot"
				pid := -1
				if _, err := s.Store.UpdatePreview(ctx, p.App, store.PreviewUpdate{
					State: store.PreviewStopped, StateDetail: &detail, PID: pid}); err != nil {
					s.Log.Warn("preview: reboot stop not recorded", "app", p.App, "err", err)
				}
			}
		}
	}
	for _, p := range all {
		switch p.State {
		case store.PreviewApproved:
			if err := s.Start(ctx, p.App); err != nil {
				s.Log.Debug("preview: not started", "app", p.App, "err", err)
			}
		case store.PreviewRunning:
			if p.Kind == store.PreviewKindWatch {
				s.reapWatch(ctx, p, now, idle, inflight)
				continue
			}
			s.mu.Lock()
			pr := s.running[p.App]
			s.mu.Unlock()
			if pr == nil {
				continue // a page's row, or one the start path or a restart owns
			}
			// Idle time counts from the later of the process's start and the last
			// request. A start writes no request, so the row of a preview that was
			// stopped as idle, or approved again, still holds a last request older than
			// the bound. Counted from that alone, the next pass would stop a process
			// just started, for a person's request or by an earlier pass, before
			// anything could ask it for a page.
			last := pr.started
			if p.LastRequestAt != nil && p.LastRequestAt.After(last) {
				last = *p.LastRequestAt
			}
			switch {
			case now.Sub(pr.started) > store.PreviewAgeLimit:
				s.stop(ctx, p.App, "aged")
			case now.Sub(last) > idle:
				if inflight[p.App] == 0 && !s.hasInFlight(p.App) {
					s.stop(ctx, p.App, "idle")
				}
			}
		case store.PreviewPending, store.PreviewStopped, store.PreviewRefused, store.PreviewCrashed, store.PreviewFailed:
			// A pending row owns no process: one that still runs is that
			// of a row whose approval was taken back while it ran.
			s.mu.Lock()
			pr := s.running[p.App]
			s.mu.Unlock()
			if pr != nil {
				s.kill(p.App)
			}
			if p.State == store.PreviewStopped && p.StateDetail == store.PreviewRestartDetail {
				s.finishRestart(ctx, p.App)
			}
		}
	}
	// The registry is as the processes are now, and the edge is told of it.
	s.wakeReport()
}

// Start starts the approved preview app. A row with no approval record
// is refused, whatever asks, and so is one whose depot tree no longer
// reads as it did when the approval was given: its approval is taken
// back and it waits for a new one (store.CheckPreviewTree). A running
// preview is left as it is, so starts asked together for one app run one
// process. At most PreviewRunningLimit run at once, and one start at a time:
// a start past either limit waits for a later pass.
func (s *Supervisor) Start(ctx context.Context, app string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The starts take their turns before any of them decides, not after. One that
	// found nothing running and then waited its turn would spawn a second process
	// for the app, write it over the first's entry in running and, when the
	// registry refused to record it, remove that entry as it killed the process:
	// the first would go on running with no one holding it.
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return s.startLocked(ctx, app)
}

// startLocked is Start for a caller that holds startMu: restart, which decides
// whether to start under the turn it starts in.
func (s *Supervisor) startLocked(ctx context.Context, app string) error {
	s.mu.Lock()
	if s.running[app] != nil {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	p, err := s.Store.GetPreview(ctx, app)
	if err != nil {
		return err
	}
	if p.Approval == nil {
		return fmt.Errorf("preview %s: no approval record; a start with none is refused", app)
	}
	if p.Command != p.Approval.Command || p.Dir != p.Approval.Dir || p.Port != p.Approval.Port {
		detail := "changed since approval"
		_, _ = s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{State: store.PreviewRefused, StateDetail: &detail})
		_ = s.Store.LogPreviewEvent(ctx, app, "preview_refused", detail)
		return fmt.Errorf("preview %s: its command, directory or port changed since approval; the change waits for its own approval", app)
	}
	if p.State == store.PreviewRunning {
		return fmt.Errorf("preview %s is recorded running but has no process in this supervisor", app)
	}
	if p.State != store.PreviewApproved {
		return fmt.Errorf("preview %s is %s; it is not approved to start", app, p.State)
	}
	s.mu.Lock()
	running := len(s.running)
	s.mu.Unlock()
	if running >= store.PreviewRunningLimit {
		return fmt.Errorf("preview %s: %d previews are already running, the most at once", app, store.PreviewRunningLimit)
	}
	// The tree is read last, just before the command is spawned, so the
	// approval is judged on the tree the command will run in.
	if err := s.Store.CheckPreviewTree(ctx, app); err != nil {
		return err
	}
	return s.spawn(ctx, p)
}

// spawn runs p's approved command and records it running. ctx is the
// caller's: it gates the start and the write that records it, so a caller that
// has left is refused. What watches the process once it runs lives by the
// supervisor's context, not the caller's (lifetime).
func (s *Supervisor) spawn(ctx context.Context, p *store.Preview) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	life := s.lifetime(ctx)
	if err := life.Err(); err != nil {
		// Run has returned and stopped everything it ran: a process started
		// now would have watchers that end at once and nothing to stop it.
		return fmt.Errorf("preview %s: the supervisor has stopped, so a process started now would have no one to watch it: %w", p.App, err)
	}
	if addr := listeningAddress(p.Port); addr != "" {
		return s.failStart(ctx, p, "port already in use at "+addr)
	}
	if err := os.MkdirAll(filepath.Join(s.Home, "previews"), 0o700); err != nil {
		return s.failStart(ctx, p, "log directory: "+err.Error())
	}
	out, err := newRotateWriter(s.logPath(p.App))
	if err != nil {
		return s.failStart(ctx, p, "log file: "+err.Error())
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		out.Close()
		return s.failStart(ctx, p, "log pipe: "+err.Error())
	}
	cmd := exec.Command("sh", "-c", p.Approval.Command)
	cmd.Dir = p.Approval.Dir
	cmd.Env = previewEnv(p.App, p.Approval.Port)
	cmd.Stdout, cmd.Stderr = writer, writer
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		writer.Close()
		reader.Close()
		out.Close()
		return s.failStart(ctx, p, err.Error())
	}
	writer.Close()
	logsDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(out, reader)
		reader.Close()
		close(logsDone)
	}()
	pr := &proc{cmd: cmd, started: time.Now(), logsDone: logsDone, output: out, done: make(chan struct{})}
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err == nil {
		pr.pgid = pgid
	} else {
		pr.pgid = cmd.Process.Pid
	}
	s.mu.Lock()
	s.running[p.App] = pr
	s.mu.Unlock()
	// The waiter holds its exit until the registry decides whether this
	// start won a concurrent stop or forget. That keeps a fast clean exit
	// from racing the write that records the process as running.
	recorded := make(chan bool, 1)
	go func() {
		err := cmd.Wait()
		if <-recorded {
			s.onExit(life, p.App, pr, err)
			return
		}
		terminateGroup(pr.pgid)
		<-pr.logsDone
		pr.output.Close()
		close(pr.done)
	}()
	started := pr.started
	detail := ""
	if err := ctx.Err(); err != nil {
		recorded <- false
		s.kill(p.App)
		return err
	}
	if _, err := s.Store.UpdatePreview(ctx, p.App, store.PreviewUpdate{
		ExpectedState: store.PreviewApproved,
		State:         store.PreviewRunning, StateDetail: &detail, PID: cmd.Process.Pid, StartedAt: &started,
	}); err != nil {
		recorded <- false
		s.kill(p.App)
		return fmt.Errorf("preview %s: start not recorded: %w", p.App, err)
	}
	recorded <- true
	_ = s.Store.LogPreviewEvent(life, p.App, "preview_started", strconv.Itoa(cmd.Process.Pid))
	go s.watchBind(life, p.App, p.Approval.Port, pr)
	return nil
}

// failStart leaves a proposal failed when the supervisor cannot start it,
// instead of retrying a permanent error on every reconciliation pass.
func (s *Supervisor) failStart(ctx context.Context, p *store.Preview, detail string) error {
	_, err := s.Store.UpdatePreview(ctx, p.App, store.PreviewUpdate{
		ExpectedState: store.PreviewApproved,
		State:         store.PreviewFailed,
		StateDetail:   &detail,
	})
	if err == nil {
		_ = s.Store.LogPreviewEvent(ctx, p.App, "preview_failed", detail)
	}
	return fmt.Errorf("preview %s: %s", p.App, detail)
}

// onExit records a preview's exit: a clean exit has stopped, an unclean
// one restarts under the crash rule.
func (s *Supervisor) onExit(ctx context.Context, app string, pr *proc, err error) {
	// The command may have left a background child in its process group.
	// Its inherited log pipe must close before this exit can be recorded.
	terminateGroup(pr.pgid)
	<-pr.logsDone
	pr.output.Close()
	s.mu.Lock()
	if s.running[app] == pr {
		delete(s.running, app)
	}
	stopping := pr.stopping
	s.mu.Unlock()
	close(pr.done)
	if stopping || ctx.Err() != nil {
		return
	}
	p, gerr := s.Store.GetPreview(ctx, app)
	if gerr != nil || p.State != store.PreviewRunning {
		return // stopped, refused or forgotten while it ran
	}
	pid := -1
	if err == nil {
		detail := "exited"
		if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
			ExpectedState: store.PreviewRunning,
			State:         store.PreviewStopped, StateDetail: &detail, PID: pid,
		}); err == nil {
			_ = s.Store.LogPreviewEvent(ctx, app, "preview_stopped", detail)
		}
		return
	}
	now := time.Now()
	exits := append(pruneExits(p.Exits, now), now)
	if len(exits) >= crashLimit {
		detail := err.Error()
		if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
			ExpectedState: store.PreviewRunning,
			State:         store.PreviewCrashed, StateDetail: &detail, PID: pid, Exits: exits,
		}); err == nil {
			_ = s.Store.LogPreviewEvent(ctx, app, "preview_crashed", detail)
		}
		return
	}
	restarts := p.RestartCount + 1
	detail := ""
	if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
		ExpectedState: store.PreviewRunning,
		StateDetail:   &detail, PID: pid, Restarts: &restarts, Exits: exits,
	}); err != nil {
		return
	}
	_ = s.Store.LogPreviewEvent(ctx, app, "preview_exited", err.Error())
	backoffs := s.backoffs()
	delay := backoffs[min(restarts-1, len(backoffs)-1)]
	go func() {
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
			s.restart(ctx, app)
		}
	}()
}

func terminateGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if waitGroupGone(pgid, TerminateGrace) {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	waitGroupGone(pgid, TerminateGrace)
}

func waitGroupGone(pgid int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// restart changes a crash's running row back to approved, and starts it, only
// if no stop or forget won while its backoff was elapsing and no start has been
// made since the crash: a person's restart on the card, or a request, may have
// started the app again, and the row then says running as that process made it.
// Flipped to approved it would leave the process under a row that does not say
// it runs, never stopped as idle and its exit never recorded. The starts' lock
// is held across the check, the flip and the start, as Start holds it across its
// own decision, so that no start is recorded between them.
func (s *Supervisor) restart(ctx context.Context, app string) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.Running(app) {
		return
	}
	cur, err := s.Store.GetPreview(ctx, app)
	if err != nil || cur.State != store.PreviewRunning || cur.Approval == nil {
		return
	}
	detail := ""
	if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
		ExpectedState: store.PreviewRunning,
		State:         store.PreviewApproved,
		StateDetail:   &detail,
	}); err != nil {
		return
	}
	if err := s.startLocked(ctx, app); err != nil {
		s.Log.Debug("preview: crash restart not started", "app", app, "err", err)
	}
}

func pruneExits(exits []time.Time, now time.Time) []time.Time {
	out := exits[:0]
	for _, at := range exits {
		if now.Sub(at) < crashWindow {
			out = append(out, at)
		}
	}
	return out
}

// watchBind checks, within BindWait of a start, that the preview holds
// its approved port on loopback alone. A wider bind is stopped and
// refused; no bind at all is failed. Bound is latched only by a dial
// that connects (probeLoopback's portBound): a look that proves neither
// bound nor free, a timeout above all, polls on without latching, so
// the no-listen verdict still lands at the deadline. Under timeouts so
// total that a bound app never proves it, the verdict fails it wrongly
// instead of watching for ever: fail-closed and on the row. Reading a
// timeout as answered stays with the spawn guard alone, through
// loopbackHost, which must not start onto a taken port.
func (s *Supervisor) watchBind(ctx context.Context, app string, port int, pr *proc) {
	deadline := time.Now().Add(s.bindWait())
	nextWideCheck := time.Time{}
	bound := false
	for {
		now := time.Now()
		if nextWideCheck.IsZero() || !now.Before(nextWideCheck) {
			if wide := nonLoopbackBind(port, bound); wide != "" {
				s.refuseBind(ctx, app, wide)
				return
			}
			nextWideCheck = now.Add(250 * time.Millisecond)
		}
		if !bound {
			if _, state := probeLoopback(port); state == portBound {
				bound = true
			}
		}
		s.mu.Lock()
		gone := s.running[app] != pr
		s.mu.Unlock()
		if gone || ctx.Err() != nil {
			return
		}
		if !bound && now.After(deadline) {
			detail := "no listen"
			s.kill(app)
			if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
				ExpectedState: store.PreviewRunning,
				State:         store.PreviewFailed, StateDetail: &detail, PID: -1,
			}); err == nil {
				_ = s.Store.LogPreviewEvent(ctx, app, "preview_failed", detail)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (s *Supervisor) refuseBind(ctx context.Context, app, addr string) {
	detail := "bound " + addr
	s.kill(app)
	if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
		ExpectedState: store.PreviewRunning,
		State:         store.PreviewRefused, StateDetail: &detail, PID: -1,
	}); err == nil {
		_ = s.Store.LogPreviewEvent(ctx, app, "preview_refused", detail)
	}
}

// dialLoopback dials addr on TCP with the timeout of the supervisor's own look
// at a port. It is a variable so a test can force a dial outcome, a timeout
// above all, instead of staging one.
var dialLoopback = func(addr string) (net.Conn, error) {
	return net.DialTimeout("tcp", addr, 200*time.Millisecond)
}

// loopbackHost returns the approved loopback address the preview answers
// on. Both loopback addresses are valid — 127.0.0.1 first, then ::1 —
// though an app only needs one.
//
// A dial that fails without proving nothing listens reads as answered. A
// timeout proves nothing either way: a stalled process runs past the deadline
// after the handshake has finished, and Go reports the expired deadline all the
// same. Only a refusal and the errors of no route to the address read as free;
// any other outcome keeps the port held, so the spawn gate refuses the start
// instead of starting onto a taken port.
func loopbackHost(port int) string {
	for _, host := range []string{"127.0.0.1", "::1"} {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		c, err := dialLoopback(addr)
		if err == nil {
			c.Close()
			return host
		}
		if dialProvesFree(err) {
			continue
		}
		return host
	}
	return ""
}

// dialProvesFree reports whether a failed dial of a loopback address proves
// nothing listens on the port: a refusal, no route to the address, or no such
// address family (a dial of ::1 where IPv6 does not exist). It matches by code,
// which holds on macOS and Linux alike; message text does not. Anything else, a
// timeout first, proves nothing, so it reads as answered.
func dialProvesFree(err error) bool {
	if os.IsTimeout(err) {
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.EAFNOSUPPORT)
}

func listeningAddress(port int) string {
	if host := loopbackHost(port); host != "" {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return nonLoopbackBind(port, true)
}

// nonLoopbackBind returns an address other than 127.0.0.1 or ::1 that
// answers on the preview port. Dialling the machine's interface addresses
// catches wildcard and interface-specific binds, including link-local IPv6.
// A tunnel's addresses are bound instead (scanTargets), only with tunnels set:
// the bind holds the port for an instant, so it waits for the app's own.
func nonLoopbackBind(port int, tunnels bool) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var dials, binds []string
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		d, b := scanTargets(iface, addrs, port)
		dials, binds = append(dials, d...), append(binds, b...)
	}
	if wide := firstAnswering(dials, func(target string) bool {
		c, err := net.DialTimeout("tcp", target, 50*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
		return true
	}); wide != "" || !tunnels {
		return wide
	}
	for _, target := range binds {
		if bindTaken(target) {
			return target
		}
	}
	return ""
}

// scanTargets lists the addresses of one interface to look at for the port:
// those to dial, and those of a point-to-point interface to bind. A VPN or
// proxy tunnel accepts a connection to any port on its addresses, so a dial
// there always answers; a bind there fails only where a listener holds the
// address, by a wildcard bind or its own.
func scanTargets(iface net.Interface, addrs []net.Addr, port int) (dials, binds []string) {
	if iface.Flags&net.FlagUp == 0 {
		return nil, nil
	}
	var targets []string
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.IsMulticast() || ip.IsLoopback() {
			continue
		}
		host := ip.String()
		if ip.To4() == nil && ip.IsLinkLocalUnicast() {
			host += "%" + iface.Name
		}
		targets = append(targets, net.JoinHostPort(host, strconv.Itoa(port)))
	}
	if iface.Flags&net.FlagPointToPoint != 0 {
		return nil, targets
	}
	return targets, nil
}

// bindTaken reports whether binding addr fails because a listener holds it.
// SO_REUSEADDR is cleared first: with it, macOS lets a specific address be
// bound beside a wildcard listener on the same port.
func bindTaken(addr string) bool {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 0) })
		return errors.Join(err, serr)
	}}
	l, err := lc.Listen(context.Background(), "tcp", addr)
	if err == nil {
		l.Close()
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

// firstAnswering dials every target at once and returns the first of them, in
// the order given, that answers, or "" where none does. An address that does not
// answer may not refuse either and then costs the whole dial timeout, and a
// machine has many addresses: dialled in turn, those timeouts would add up to a
// wait in every start. The first in order is returned, not the first to answer,
// so that the same listeners give the same address on every call: the refusal
// records it.
func firstAnswering(targets []string, answers func(target string) bool) string {
	answered := make([]bool, len(targets))
	var dials sync.WaitGroup
	for i, target := range targets {
		dials.Go(func() { answered[i] = answers(target) })
	}
	dials.Wait()
	for i, target := range targets {
		if answered[i] {
			return target
		}
	}
	return ""
}

// finishRestart completes a restart the person asked for on the card:
// the process is stopped above, so the approved form is approved again
// and starts on the next pass, on the tree the ask found unchanged. The
// row is read again first, so a stop or forget that won while the
// process stopped stands instead of the restart.
func (s *Supervisor) finishRestart(ctx context.Context, app string) {
	cur, err := s.Store.GetPreview(ctx, app)
	if err != nil || cur.State != store.PreviewStopped || cur.StateDetail != store.PreviewRestartDetail {
		return
	}
	detail := ""
	if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
		ExpectedState: store.PreviewStopped,
		State:         store.PreviewApproved, StateDetail: &detail,
	}); err != nil {
		s.Log.Debug("preview: restart not started", "app", app, "err", err)
	}
}

// stop stops the preview app for the named reason ("idle", "aged",
// "memory", "stopped"): its process group is killed and the row is
// left stopped with the reason, its approval intact.
func (s *Supervisor) stop(ctx context.Context, app, reason string) {
	s.kill(app)
	if _, err := s.Store.UpdatePreview(ctx, app, store.PreviewUpdate{
		ExpectedState: store.PreviewRunning,
		State:         store.PreviewStopped, StateDetail: &reason, PID: -1,
	}); err == nil {
		_ = s.Store.LogPreviewEvent(ctx, app, "preview_stopped", reason)
	}
}

func (s *Supervisor) kill(app string) {
	s.mu.Lock()
	pr := s.running[app]
	if pr != nil {
		pr.stopping = true
		delete(s.running, app)
	}
	s.mu.Unlock()
	if pr == nil {
		return
	}
	if pr.pgid > 0 {
		_ = syscall.Kill(-pr.pgid, syscall.SIGTERM)
	}
	select {
	case <-pr.done:
	case <-time.After(TerminateGrace):
		if pr.pgid > 0 {
			_ = syscall.Kill(-pr.pgid, syscall.SIGKILL)
		}
		<-pr.done
	}
}

func (s *Supervisor) stopAll() {
	s.mu.Lock()
	apps := make([]string, 0, len(s.running))
	for app := range s.running {
		apps = append(apps, app)
	}
	s.mu.Unlock()
	for _, app := range apps {
		s.kill(app)
	}
}

// previewEnv is the environment a preview starts with: the yard's
// ordinary environment less what a listener does not need — the
// yard's own sockets and session, the agent runtime's, and any
// credential carried in a name — plus the three names an app may read
// its port by. Files remain readable; this is hygiene, not a wall,
// and is described as such.
func previewEnv(app string, port int) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "YARDR_"), strings.HasPrefix(k, "HERDR_"):
		case k == "PORT", k == "PREVIEW_APP", k == "PREVIEW_PORT":
		case strings.Contains(k, "TOKEN") || strings.Contains(k, "SECRET") || strings.HasSuffix(k, "_KEY"),
			strings.Contains(k, "PASSWORD") || strings.Contains(k, "PASSWD") || strings.Contains(k, "CREDENTIAL"),
			// A socket for another process (the ssh agent's above all)
			// would let a long-lived listener act as the yard's user
			// elsewhere for as long as it runs.
			strings.HasSuffix(k, "_SOCK") || strings.HasSuffix(k, "_SOCKET"):
		default:
			out = append(out, kv)
		}
	}
	p := strconv.Itoa(port)
	return append(out, "PREVIEW_APP="+app, "PREVIEW_PORT="+p, "PORT="+p)
}

// Running reports whether the supervisor is running the preview app.
func (s *Supervisor) Running(app string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[app] != nil
}
