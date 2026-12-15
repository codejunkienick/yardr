package source

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// RunCall answers the call name of d, which names run in place of a request,
// with the command it names, run from its installed copy under home: a
// service no request reaches has its program carried by the declaration, as a
// build's is, and the yard sends nothing to it. The command is handed the
// typed parameters as {"params": ...}, the credential under the variable the
// call's kind uses and the declaration's base, as BuildBody's is, and prints
// one JSON object of at most MaxCommandOutput bytes within Timeout. That
// object, after the call's select and held to its answer.max as an HTTP
// answer is, is the answer, under a status of 200. What the command reaches
// it reaches itself, with the credential it was handed. A call that answers
// with a file is RunFile's: the command is told where to write it.
//
// A non-zero exit is the command's refusal, a CallError of RunRefused that
// says its last stderr lines; whatever else keeps it from one bounded object
// (no program, no answer in time, too much, no object) is one of RunFailed.
// Neither holds what the command printed on stdout, and the credential's
// literal value is cut from what they say. readSecret is Do's.
func RunCall(ctx context.Context, d *Declaration, name string, params map[string]string, credential, home string, readSecret func(path string) (secret []byte, resolved string, err error)) (*Result, error) {
	r, err := newCallRun(d, name, params, credential, home, readSecret)
	if err != nil {
		return nil, err
	}
	if r.call.Answer.File {
		return nil, r.fail(BadParam, "the call names a file answer, which a command writes where the yard tells it: this makes JSON answers alone")
	}
	start := time.Now()
	out, err := r.output(ctx, home, nil, 0)
	if err != nil {
		return nil, err
	}
	answer := selected(out, r.call.Answer.Select)
	if len(answer) > r.call.Answer.Max {
		return nil, r.fail(TooLarge, "the answer is %d bytes, over the call's bound of %d (answer.max in the declaration raises it, to %d at most): it is refused, not cut, since half a JSON document misleads",
			len(answer), r.call.Answer.Max, MaxCommandOutput)
	}
	return &Result{Status: http.StatusOK, Answer: answer, Bytes: len(out), Took: time.Since(start)}, nil
}

// RunFile answers the file call name of d, which names run and answer.file,
// with the file its command writes, as RunCall answers a JSON call: the same
// command, handed {"params": ...} and the credential, and told two keys more:
// dir, an empty directory made for it, and max_bytes, which is max, the most
// the yard keeps of one file. It has DownloadTimeout, since a file takes
// longer to come than an object. The command writes one file directly in dir
// and prints {"path": ..., "bytes": ...}, as a thread.file command does; the
// file is held to CheckWritten and moved to dest, an absolute path the caller
// names, so dest never stands with a file that was not checked. The Result is
// a 200 whose Bytes are the file's and whose Filename is the base of the path
// the command wrote, which the caller cuts and prefixes before it names a file
// by it.
//
// The directory the command is told is of this function's own making inside
// dest's, and removed whatever comes of the call: a refusal leaves no file,
// neither the one it refused nor the part of one a command left before it
// failed. A refusal reads as RunCall's does (RunRefused for a non-zero exit,
// RunFailed for the rest), holding none of what the command printed on stdout
// and cutting the credential's literal value from what it says. readSecret is
// Do's.
func RunFile(ctx context.Context, d *Declaration, name string, params map[string]string, credential, home, dest string, max int64, readSecret func(path string) (secret []byte, resolved string, err error)) (*Result, error) {
	r, err := newCallRun(d, name, params, credential, home, readSecret)
	if err != nil {
		return nil, err
	}
	switch {
	case !r.call.Answer.File:
		return nil, r.fail(BadParam, "the call names no file answer: its answer is JSON, which RunCall makes")
	case !filepath.IsAbs(dest):
		return nil, r.fail(BadParam, "a file call writes its answer to a file, and the caller named none by an absolute path")
	case max < 1:
		return nil, r.fail(BadParam, "a file's bound is from 1 byte, since the command is told it")
	}
	dir, err := os.MkdirTemp(filepath.Dir(dest), "run-")
	if err != nil {
		return nil, r.fail(RunFailed, "the directory for the answer's file cannot be made")
	}
	defer os.RemoveAll(dir)
	start := time.Now()
	out, err := r.output(ctx, home, map[string]any{"dir": dir, "max_bytes": max}, DownloadTimeout)
	if err != nil {
		return nil, err
	}
	var wrote struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
	}
	if err := json.Unmarshal(out, &wrote); err != nil {
		return nil, r.fail(RunFailed, "%s", r.redact(fmt.Sprintf("%s: its answer is no {path, bytes}: %v", r.what, err)))
	}
	if err := CheckWritten(r.what, wrote.Path, dir, wrote.Bytes, max); err != nil {
		return nil, r.fail(RunFailed, "%s", r.redact(err.Error()))
	}
	if err := os.Rename(wrote.Path, dest); err != nil {
		return nil, r.fail(RunFailed, "the answer's file cannot be written")
	}
	return &Result{Status: http.StatusOK, Bytes: int(wrote.Bytes), Filename: filepath.Base(wrote.Path), Took: time.Since(start)}, nil
}

// callRun is the command of one call that names run, made ready: the call, its
// argv with the program found under home, what names it in an error, and the
// parameters as it is handed them. RunCall and RunFile each read the one
// object it prints as their own answer.
type callRun struct {
	d          *Declaration
	name       string
	credential string
	call       *Call
	argv       []string
	what       string
	params     map[string]any
}

// newCallRun readies the command of the call name of d for params and
// credential: the call is there and names a command, a credential the
// declaration names is set and one line, and the parameters are those the call
// declares. Nothing of it runs the command, so a refusal here starts none.
func newCallRun(d *Declaration, name string, params map[string]string, credential, home string, readSecret func(path string) (secret []byte, resolved string, err error)) (*callRun, error) {
	r := &callRun{d: d, name: name, credential: credential}
	c, ok := d.Call(name)
	if !ok {
		return nil, r.fail(NoCall, "the source has no call of that name")
	}
	if len(c.Run) == 0 {
		return nil, r.fail(RunFailed, "the call names no run command")
	}
	if d.Credential != nil {
		switch {
		case credential == "":
			return nil, r.fail(NoCredential, "no credential: the source's env file does not set %s", d.Credential.EnvOf(c.Kind))
		case strings.ContainsFunc(credential, func(ch rune) bool { return ch < ' ' || ch == 0x7f }):
			return nil, r.fail(NoCredential, "the value of %s has a control character in it, a line break perhaps: it is one line", d.Credential.EnvOf(c.Kind))
		}
	}
	vals, err := c.values(params, nil, readSecret)
	if err != nil {
		return nil, r.fail(BadParam, "%v", err)
	}
	r.params = make(map[string]any, len(vals))
	for p, val := range vals {
		r.params[p] = val.typed
	}
	command := Command{Key: "call." + name + ".run", Argv: c.Run}
	r.call, r.argv, r.what = c, slices.Clone(c.Run), command.Key+" of source "+d.Name
	r.argv[0] = command.Program(home, d.Name)
	return r, nil
}

// fail is the CallError of the call that went wrong as reason.
func (r *callRun) fail(reason, format string, args ...any) error {
	return &CallError{Source: r.d.Name, Call: r.name, Reason: reason, msg: fmt.Sprintf(format, args...)}
}

// redact is text with the credential's literal value cut from it, since what
// a command says of a failure may repeat the credential it was handed.
func (r *callRun) redact(text string) string {
	if r.credential != "" {
		text = strings.ReplaceAll(text, r.credential, "[credential redacted]")
	}
	return text
}

// output runs the command, handed the parameters and the keys of extra beside
// them, within timeout (0: Timeout), and answers the one JSON object it
// printed, at most MaxCommandOutput bytes. A non-zero exit is a CallError of
// RunRefused and anything else that keeps it from one object is one of
// RunFailed, as RunCall's words say.
func (r *callRun) output(ctx context.Context, home string, extra map[string]any, timeout time.Duration) ([]byte, error) {
	in := map[string]any{"params": r.params}
	maps.Copy(in, extra)
	out, stderr, refusal, err := runRefusing(ctx, r.what, r.argv, in, r.d.CommandEnvOf(r.call.Kind, r.credential), home, timeout, MaxCommandOutput)
	switch {
	case err != nil:
		return nil, r.fail(RunFailed, "%s", r.redact(err.Error()))
	case refusal != "":
		return nil, r.fail(RunRefused, "%s", r.redact(refusal))
	}
	if err := oneObject(r.what, out); err != nil {
		return nil, r.fail(RunFailed, "%s", r.redact(err.Error()+stderr))
	}
	return out, nil
}

// MakeCall makes the call name of d as a caller's call (yardr call) is made:
// by the command it names (RunCall), by its request with the body its build
// command prints (BuildBody, DoKeyedBody), or by its request alone (DoKeyed).
// key is what an update sends in the header d.Idempotency names, "" for none,
// and credential the value of the variable d names for the call's kind. A
// caller that holds file inputs a card checked (DoKeyedWithInputs) is not
// served here, and neither is a call that answers with a file (RunFile,
// DoFile). home and readSecret are RunCall's.
func MakeCall(ctx context.Context, d *Declaration, name string, params map[string]string, credential, key, home string, readSecret func(path string) (secret []byte, resolved string, err error)) (*Result, error) {
	c, ok := d.Call(name)
	switch {
	case !ok:
		return nil, &CallError{Source: d.Name, Call: name, Reason: NoCall, msg: "the source has no call of that name"}
	case len(c.Run) > 0:
		return RunCall(ctx, d, name, params, credential, home, readSecret)
	case len(c.Build) > 0:
		body, err := BuildBody(ctx, d, name, params, credential, home, readSecret)
		if err != nil {
			return nil, err
		}
		return DoKeyedBody(ctx, d, name, params, credential, key, body, readSecret)
	}
	return DoKeyed(ctx, d, name, params, credential, key, readSecret)
}

// DoCheck makes the check call of d, the one call a declaration names for
// yardr source check, yardr doctor --try and a setup card to try, without
// parameters: as RunCall where it names run, its program's copy found under
// home, and as Do otherwise. Do still refuses a call that names run, so the
// routing is this function's alone, and only for the call the declaration
// names as its check, a read made with the credential the caller read for it.
// readSecret is Do's.
func DoCheck(ctx context.Context, d *Declaration, credential, home string, readSecret func(path string) (secret []byte, resolved string, err error)) (*Result, error) {
	if c, ok := d.Call(d.Check); ok && len(c.Run) > 0 {
		return RunCall(ctx, d, d.Check, nil, credential, home, readSecret)
	}
	return Do(ctx, d, d.Check, nil, credential, readSecret)
}
