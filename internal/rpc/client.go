package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
)

//go:generate go run ./gen

// ReplaceRetry is how long a call keeps retrying while no server answers,
// the default Retry. A server replacing itself refuses the call, stops
// listening, waits up to 15s for calls in flight (server.Run's grace and
// settle), execs the new build and opens the store again, migrating it if
// need be; a call issued meanwhile must outwait all of that, or every
// replace fails the agents' commands, and a client that gives up sooner
// than the server drains would start a second server that cannot take the
// store.
const ReplaceRetry = 30 * time.Second

// Client is store.API over the owner's unix socket.
type Client struct {
	http *http.Client
	// Revision is the build this client runs (version.Current), sent with
	// every call.
	Revision string
	// Session is the session the caller runs in ($YARDR_SESSION), sent
	// with every call, so a call made before its session is on record is
	// refused as its session's. "" outside a session.
	Session string
	// Retry is how long a call keeps retrying while no server listens, as
	// while one execs a new build of itself (default ReplaceRetry).
	Retry time.Duration
}

// SessionHeader carries the caller's session on every call.
const SessionHeader = "X-Yardr-Session"

// FreshWitnessHeader carries the call's fresh sign-in where it has one: the
// user the gateway authenticated and their authentication time in seconds
// since the epoch, apart by one space. The web sets it from the token it
// verified on the request that approves (store.WithFreshWitness); the
// socket's server reads it back onto the call.
const FreshWitnessHeader = "X-Yardr-Fresh-Witness"

// ConnectionHeader carries the name of the connection the call is made
// through, where the caller named one (store.WithConnection), as yardr
// mcp sends its --connection name on every call. The socket's server
// reads it back onto the call, and the store marks the writes made
// under it. It is taken on trust, as a caller's named actor is: whoever
// can open the socket already acts as the user their calls name.
const ConnectionHeader = "X-Yardr-Connection"

// DelegationHeader carries a delegated run's word where the call is one
// (store.WithDelegation): the operator it is for, the seq of the mail it
// cites and the command as typed, as JSON. The store holds it to its own
// records in the write (design yardr-m90n 3.6); a device's call carries
// none (dropDoorHeaders).
const DelegationHeader = "X-Yardr-Delegation"

// DelegatedPackHeader carries the id of the started pack record the call
// writes under (store.WithDelegatedPack). The socket's server reads it
// back onto the call; a device's request carries none (dropDoorHeaders).
const DelegatedPackHeader = "X-Yardr-Delegated-Pack"

var _ store.API = (*Client)(nil)

func NewClient(socket string) *Client {
	return &Client{Revision: version.Current(), Retry: ReplaceRetry, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		// A fresh connection per call: a server draining for a replace
		// closes idle ones, and a POST on a closed one is not retried.
		DisableKeepAlives: true,
	}}}
}

// Ping reports whether the owner answers.
func (c *Client) Ping(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://yard/ping", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// BlobBytes fetches the bytes of the blob hash over the socket, with the
// type the server set for them: GET /blobs/<hash> beside the generated
// calls, which carry blob metadata and no bytes. Any answer but 200 (an
// unknown or malformed hash among them) is an error saying no more than
// its status, as Ping and Owner speak for the raw routes beside them.
func (c *Client) BlobBytes(ctx context.Context, hash string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://yard/blobs/"+hash, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("yardr server: %s", resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// Owner asks the owner which process it is and which build it runs, from
// the headers it stamps every reply with. pid is 0 and revision "" for what
// a reply does not say.
func (c *Client) Owner(ctx context.Context) (pid int, revision string, err error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://yard/ping", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	resp.Body.Close()
	pid, _ = strconv.Atoi(resp.Header.Get(PIDHeader))
	return pid, resp.Header.Get(version.Header), nil
}

func (c *Client) call(ctx context.Context, method string, out any, args ...any) error {
	if args == nil {
		args = []any{}
	}
	// A file's name is held to what a letter may carry before it is
	// sent: JSON cannot carry what is no UTF-8, and the server would
	// hold the replacement character it arrives as, under another
	// name. The server holds every name to the same rule again.
	for _, arg := range args {
		if files, ok := arg.([]store.BlobFile); ok {
			for _, f := range files {
				if err := store.CheckBlobName(f.Name); err != nil {
					return err
				}
			}
		}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(c.Retry)
	owner, ownerStart, watched := config.TestOwner()
	for {
		err := c.callOnce(ctx, method, out, body)
		var retry retryable
		if !errors.As(err, &retry) {
			return err
		}
		if time.Now().After(deadline) {
			return retry.err
		}
		// A call of a test's yard whose test binary is gone stops at
		// once: no server replaces itself then, so waiting out the
		// deadline only outlives the test (an init --start orphaned by
		// a killed binary). A real yard names no owner, and keeps
		// retrying as ever.
		if watched && !peer.Alive(owner, ownerStart) {
			return retry.err
		}
		select {
		case <-ctx.Done():
			return retry.err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// retryable is a call the server never ran: nothing listened, or it refused
// the call because it is replacing itself.
type retryable struct{ err error }

func (e retryable) Error() string { return e.err.Error() }

func (c *Client) callOnce(ctx context.Context, method string, out any, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://yard/call/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if c.Revision != "" {
		req.Header.Set(version.Header, c.Revision)
	}
	if c.Session != "" {
		req.Header.Set(SessionHeader, c.Session)
	}
	if fw, ok := store.FreshWitnessOf(ctx); ok {
		req.Header.Set(FreshWitnessHeader, fw.User+" "+strconv.FormatInt(fw.AuthTime.Unix(), 10))
	}
	if name := store.ConnectionOf(ctx); name != "" {
		req.Header.Set(ConnectionHeader, name)
	}
	if d, ok := store.DelegationOf(ctx); ok {
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		req.Header.Set(DelegationHeader, base64.StdEncoding.EncodeToString(raw))
	}
	if id, ok := store.DelegatedPackOf(ctx); ok {
		req.Header.Set(DelegatedPackHeader, strconv.FormatUint(id, 10))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		err = fmt.Errorf("yardr server: %w", err)
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
			return retryable{err}
		}
		return unanswered{err}
	}
	defer resp.Body.Close()
	var r struct {
		Result json.RawMessage `json:"result"`
		More   bool            `json:"more"`
		Error  *wireError      `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return unanswered{fmt.Errorf("yardr server reply: %w", err)}
	}
	if r.Error != nil {
		switch r.Error.Code {
		case "not-found":
			return wrapped{r.Error.Message, store.ErrNotFound}
		case "taken":
			return store.ErrTaken
		case "at-limit":
			return wrapped{r.Error.Message, store.ErrAtLimit}
		case "device-taken":
			return wrapped{r.Error.Message, store.ErrDeviceTaken}
		case "conflict":
			return wrapped{r.Error.Message, store.ErrConflict}
		case "ambiguous":
			return wrapped{r.Error.Message, store.ErrAmbiguous}
		case "replacing":
			return retryable{fmt.Errorf("%s", r.Error.Message)}
		}
		if theirs := resp.Header.Get(version.Header); theirs != c.Revision && skewed(r.Error.Message) {
			pid := resp.Header.Get(PIDHeader)
			if pid == "" {
				pid = "unknown"
			}
			return fmt.Errorf("the yardr server (pid %s, built %s) differs from this yardr (%s); run `yardr server stop` (%s)",
				pid, version.Show(theirs), version.Show(c.Revision), r.Error.Message)
		}
		return fmt.Errorf("%s", r.Error.Message)
	}
	if p, ok := out.(*part); ok {
		out, p.more = p.list, r.More
	}
	if out != nil && len(r.Result) > 0 {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// part is what a call that answers a part of a list is decoded into: the
// list from the result, and from beside it whether there is more.
type part struct {
	list any
	more bool
}

// skewed reports whether a server error means the call did not match the
// server's API, which a different build explains.
func skewed(msg string) bool {
	return strings.HasPrefix(msg, "no such method ") || strings.HasPrefix(msg, "want ") ||
		strings.HasPrefix(msg, "argument")
}

// unanswered is a call that was sent and ended without the server's answer:
// the error as it is, and store.ErrNoAnswer. The server may have run it. A
// call nothing listened for is not one: that the server never ran
// (retryable).
type unanswered struct{ err error }

func (e unanswered) Error() string   { return e.err.Error() }
func (e unanswered) Unwrap() []error { return []error{e.err, store.ErrNoAnswer} }

// wrapped keeps the owner's message while matching errors.Is(err, base).
type wrapped struct {
	msg  string
	base error
}

func (e wrapped) Error() string { return e.msg }
func (e wrapped) Unwrap() error { return e.base }

func callV[T any](c *Client, ctx context.Context, method string, args ...any) (T, error) {
	var out T
	err := c.call(ctx, method, &out, args...)
	return out, err
}

// Providers lists the harness kinds and the parts of the yard that use them.
func (c *Client) Providers(ctx context.Context) (*ProvidersBoard, error) {
	return callV[*ProvidersBoard](c, ctx, "Providers")
}

// ProviderStatus is what the store holds of the providers: the limits the
// daemon last told of each, the groups that are paused and the kinds whose
// sign-in was lost.
func (c *Client) ProviderStatus(ctx context.Context) (*ProviderStatusBoard, error) {
	return callV[*ProviderStatusBoard](c, ctx, "ProviderStatus")
}

// SourceStatus is what the store holds of the declared sources: whether a
// call of each can be made and how its service last answered.
func (c *Client) SourceStatus(ctx context.Context) (*SourceStatusBoard, error) {
	return callV[*SourceStatusBoard](c, ctx, "SourceStatus")
}

// CallerKind is who the server takes this client's calls to come from
// (store.CallerOf), as its own checks read it.
func (c *Client) CallerKind(ctx context.Context) (store.CallerKind, error) {
	return callV[store.CallerKind](c, ctx, "CallerKind")
}

// Limits reads the daemon's shared snapshot for `yardr limits --json`.
func (c *Client) Limits(ctx context.Context, kind, group string) (*limits.Snapshot, error) {
	return callV[*limits.Snapshot](c, ctx, "Limits", kind, group)
}

func (c *Client) Conversation(ctx context.Context, a, b string, after uint64, limit int, before uint64) ([]store.Letter, bool, error) {
	var out []store.Letter
	p := part{list: &out}
	err := c.call(ctx, "Conversation", &p, a, b, after, limit, before)
	return out, p.more, err
}

// Subscribe streams events with seq > after. The channel closes if the
// connection drops; resubscribe from the last seq seen.
func (c *Client) Subscribe(ctx context.Context, after uint64) (<-chan store.Event, error) {
	return streamOf[store.Event](c, ctx, "/events?after="+strconv.FormatUint(after, 10))
}

func (c *Client) TailEvents(ctx context.Context) (<-chan store.Event, error) {
	head, err := c.Head(ctx)
	if err != nil {
		return nil, err
	}
	return c.Subscribe(ctx, head)
}

func (c *Client) Wake(ctx context.Context) (<-chan struct{}, error) {
	pings, err := streamOf[bool](c, ctx, "/wake")
	if err != nil {
		return nil, err
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for range pings {
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out, nil
}

func streamOf[T any](c *Client, ctx context.Context, path string) (<-chan T, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://yard"+path, nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("yardr server: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("yardr server: %s", resp.Status)
	}
	out := make(chan T)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			var v T
			if json.Unmarshal(sc.Bytes(), &v) != nil {
				return
			}
			select {
			case out <- v:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// Close is a no-op: the client holds no resources beyond idle connections.
func (c *Client) Close(ctx context.Context) error {
	c.http.CloseIdleConnections()
	return nil
}
