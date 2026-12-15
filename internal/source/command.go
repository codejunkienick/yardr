package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"yardr.dev/yardr/internal/config"
)

// MaxCommandOutput bounds what a command may print on stdout: an answer,
// not a stream.
const MaxCommandOutput = 64 << 10

// Run runs one command a declaration names and reads its answer: argv,
// without a shell, in dir, under env (nil: the caller's environment), with
// the JSON object in on its stdin (nil: its stdin closed). It has timeout
// (0: Timeout), may print at most MaxCommandOutput, and its process group is
// killed at the deadline only if its leader still runs. A child that holds
// output open may outlive the wait when the leader exits first. The answer is
// one JSON object; read reads it into the caller's own type and goes first, since
// its error says in the caller's words what the answer lacks — nil read
// takes any one object. Whatever else happens — no program, a non-zero
// exit, no answer in time, too much or no such object — is a failure whose
// error ends with the command's stderr and never holds its stdout.
func Run(ctx context.Context, what string, argv []string, in map[string]any, env []string, dir string, timeout time.Duration, read func(out []byte) error) error {
	var stdin []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s: its input is no JSON object: %v", what, err)
		}
		stdin = b
	}
	if timeout <= 0 {
		timeout = Timeout
	}
	out, stderr, err := config.Command{What: what, Argv: argv, Dir: dir, Env: env, Stdin: stdin, Timeout: timeout, Max: MaxCommandOutput}.OutputWithStderr(ctx)
	if err != nil {
		return err
	}
	if read != nil {
		if err := read(out); err != nil {
			return fmt.Errorf("%s: %w%s", what, err, stderr)
		}
	}
	if err := oneObject(what, out); err != nil {
		return fmt.Errorf("%w%s", err, stderr)
	}
	return nil
}

// oneObject refuses an answer that is not one JSON object, saying nothing
// of what was printed: a command that fails may have printed anything.
func oneObject(what string, out []byte) error {
	if len(bytes.TrimSpace(out)) == 0 {
		return fmt.Errorf("%s: it printed nothing: a command's answer is one JSON object", what)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("%s: what it printed is not one JSON object", what)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return fmt.Errorf("%s: it printed more than one JSON object", what)
	} else if err != io.EOF {
		return fmt.Errorf("%s: what it printed is not one JSON object", what)
	}
	if _, ok := v.(map[string]any); !ok {
		return fmt.Errorf("%s: its answer is no JSON object", what)
	}
	return nil
}

// CheckWritten holds the file a command answered as {path, bytes} to what the
// yard told it: it wrote one file directly in dir, a regular file and no link,
// of at most max bytes and exactly the said bytes. Only what the command wrote
// where it was told is read: a path anywhere but directly in dir, or a link
// (which may lead to any file the yard's user can read), is no file of its
// call. what names the command in an error, as Run's does, except in the size
// over max, which is worded as the commands that refuse it themselves word it.
func CheckWritten(what, path, dir string, said, max int64) error {
	if !filepath.IsAbs(path) || filepath.Dir(filepath.Clean(path)) != filepath.Clean(dir) {
		return fmt.Errorf("%s answered a path outside the directory it was given", what)
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s answered no file it wrote", what)
	}
	if st.Size() > max {
		return fmt.Errorf("%d bytes, over the limit of %d", st.Size(), max)
	}
	if st.Size() != said {
		return fmt.Errorf("%s said %d bytes and wrote %d", what, said, st.Size())
	}
	return nil
}

// CommandEnv is the whole environment a command of d runs with: PATH,
// HOME, USER and LOGNAME as the process that asks has them (each empty
// user name the OS's own name for the process's uid instead), the proxy
// and CA variables that process has (egressEnv), the credential's value
// under the name credential.env gives (read by the caller from the env
// file of whoever acts, as a call reads it; "" for none) and
// YARDR_SOURCE_BASE, the declaration's base, so a test can point the
// command at a stand-in. Nothing else of the yard's environment reaches a
// command, and no credential that is the address (credential.url): a call
// goes there and no command needs where.
func (d *Declaration) CommandEnv(credential string) []string {
	return d.CommandEnvOf(Read, credential)
}

// CommandEnvOf is CommandEnv for a call of kind: an update's credential is
// under update_env where the declaration names a second one.
func (d *Declaration) CommandEnvOf(kind, credential string) []string {
	// Ahead of the credential and the base: exec keeps the last of a name
	// given twice, so on a clash the declaration's own wins.
	env := BaseCommandEnv()
	if d.Credential != nil && !d.Credential.URL && credential != "" {
		env = append(env, d.Credential.EnvOf(kind)+"="+credential)
	}
	return append(env, config.Env("SOURCE_BASE", d.Base)...)
}

// BaseCommandEnv is what every command the yard runs for someone starts
// from, and all a shell card's line gets: PATH, HOME, USER and LOGNAME as
// the process that asks has them (each empty user name the OS's own name
// for the process's uid instead) and the proxy and CA variables it has
// (egressEnv). Nothing of the yard's own environment, no YARDR_* among it.
func BaseCommandEnv() []string {
	name, login := commandUser()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "USER=" + name, "LOGNAME=" + login}
	return append(env, egressEnv()...)
}

// Command is one command a declaration names: the key that names it
// (limits.command, thread.reply) and the program and its arguments as the
// file has them.
type Command struct {
	Key  string   `json:"key"`
	Argv []string `json:"argv"`
}

// MintCommandKey is the key that names the command a declaration brings
// to mint its credential with (credential.mint_command).
const MintCommandKey = "credential.mint_command"

// Commands are the commands the declaration names: the mint command it
// brings, the limits command, thread's reply, posted, read, file, open,
// opened and state, notify's image, hook.normalize, events' pr and ci,
// the git credential helper, each need's install, and each call's build and run, in that order. The
// mint command is one of them so that it is carried as every command file
// is: copied under <home>/sources/<name>/, hashed on the plan and the
// card, and shown again when a later pack changes it. The git helper is
// one of them for the same carrying, though git runs it and the yard
// never does.
func (d *Declaration) Commands() []Command {
	var out []Command
	if d.Credential != nil && len(d.Credential.MintCommand) > 0 {
		out = append(out, Command{Key: MintCommandKey, Argv: d.Credential.MintCommand})
	}
	if d.Limits != nil && len(d.Limits.Command) > 0 {
		out = append(out, Command{Key: "limits.command", Argv: d.Limits.Command})
	}
	if t := d.Thread; t != nil {
		for _, c := range []Command{
			{Key: "thread.reply", Argv: t.Reply},
			{Key: "thread.posted", Argv: t.Posted},
			{Key: "thread.read", Argv: t.Read},
			{Key: "thread.file", Argv: t.File},
			{Key: "thread.open", Argv: t.Open},
			{Key: "thread.opened", Argv: t.Opened},
			{Key: "thread.state", Argv: t.State},
		} {
			if len(c.Argv) > 0 {
				out = append(out, c)
			}
		}
	}
	if d.Notify != nil && len(d.Notify.Image) > 0 {
		out = append(out, Command{Key: "notify.image", Argv: d.Notify.Image})
	}
	if d.Hook != nil && len(d.Hook.Normalize) > 0 {
		out = append(out, Command{Key: "hook.normalize", Argv: d.Hook.Normalize})
	}
	if e := d.Events; e != nil {
		for _, c := range []Command{
			{Key: "events.pr", Argv: e.PR},
			{Key: "events.ci", Argv: e.CI},
		} {
			if len(c.Argv) > 0 {
				out = append(out, c)
			}
		}
	}
	if d.Git != nil && len(d.Git.Credential) > 0 {
		out = append(out, Command{Key: "git.credential", Argv: d.Git.Credential})
	}
	for _, n := range d.Needs {
		if len(n.Install) > 0 {
			out = append(out, Command{Key: "needs." + n.Program, Argv: n.Install})
		}
	}
	for _, c := range d.Calls {
		out = append(out, c.Commands()...)
	}
	return out
}

// Commands are the commands the call names: its build, and its run, each
// under the key call.<name>.<build or run>. A call's name holds no dot, so
// the word after the last is which it is.
func (c Call) Commands() []Command {
	var out []Command
	if len(c.Build) > 0 {
		out = append(out, Command{Key: "call." + c.Name + ".build", Argv: c.Build})
	}
	if len(c.Run) > 0 {
		out = append(out, Command{Key: "call." + c.Name + ".run", Argv: c.Run})
	}
	return out
}

// Relative reports whether the command's program is a file beside the
// declaration's file: one with no / at its start. An absolute program is
// the operator's own and is not copied.
func (c Command) Relative() bool { return !strings.HasPrefix(c.Argv[0], "/") }

// argvLine is argv as one line: its words apart, quoting any that holds a
// space or a control, as the store's showCommand quotes a command's words
// on a card, so a declaration's text cannot break the line it is shown on.
func argvLine(argv []string) string {
	words := make([]string, len(argv))
	for i, word := range argv {
		words[i] = word
		if strings.ContainsAny(word, " \t\r\n") || strings.IndexFunc(word, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
		}) >= 0 {
			words[i] = strconv.Quote(word)
		}
	}
	return strings.Join(words, " ")
}

// Program is the command's program as the yard runs it: a relative one from
// the copy yardr source add made under <home>/sources/<name>/.
func (c Command) Program(home, source string) string {
	if !c.Relative() {
		return c.Argv[0]
	}
	return filepath.Join(home, "sources", source, c.Argv[0])
}

// MintArgv is the command a mint of the source runs, one rule for every
// caller: setting, the source's mint_command as the operator set it, split
// on spaces, wherever it is set, since the operator's own wins; else the
// command the declaration brings (credential.mint_command), its program
// the copy under <home>/sources/<name>/; nil where neither is.
func (d *Declaration) MintArgv(home, setting string) []string {
	if argv := strings.Fields(setting); len(argv) > 0 {
		return argv
	}
	if d.Credential == nil || len(d.Credential.MintCommand) == 0 {
		return nil
	}
	c := Command{Key: MintCommandKey, Argv: d.Credential.MintCommand}
	argv := append([]string{c.Program(home, d.Name)}, c.Argv[1:]...)
	return argv
}

// programs are the relative programs of the declaration's commands, each
// once: the files source add copies.
func (d *Declaration) programs() []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range d.Commands() {
		if c.Relative() && !seen[c.Argv[0]] {
			seen[c.Argv[0]] = true
			out = append(out, c.Argv[0])
		}
	}
	return out
}

// HasCommandFiles reports whether any command of the declaration names a
// file beside the declaration's file.
func (d *Declaration) HasCommandFiles() bool { return len(d.programs()) > 0 }

// CheckCommandFiles refuses the declaration when a program of its commands
// is no file beside the declaration's file, which stands in declDir. It is
// what keeps a source whose commands could not run from being added;
// CopyCommandFiles reads the files again when it copies them.
func (d *Declaration) CheckCommandFiles(declDir string) error {
	for _, prog := range d.programs() {
		if _, err := os.ReadFile(filepath.Join(declDir, prog)); err != nil {
			return fmt.Errorf("source %s: a command's program %s is a file beside the declaration's file: %v", d.Name, prog, err)
		}
	}
	return nil
}

// commandCopy is one command file read, before any is written: a copy
// that fails reads nothing and writes nothing.
type commandCopy struct {
	rel  string
	data []byte
}

// CopyCommandFiles copies each file the declaration's commands name by a
// relative program from declDir, the directory the declaration's file
// stands in, into <home>/sources/<name>/, the relative path kept, each copy
// mode 0700 so the yard can run it. The directory is made anew, so no file
// of a declaration this one replaces is kept. A program that is no file
// beside the declaration fails the copy before anything is written.
func (d *Declaration) CopyCommandFiles(declDir, home string) error {
	var copies []commandCopy
	for _, prog := range d.programs() {
		data, err := os.ReadFile(filepath.Join(declDir, prog))
		if err != nil {
			return fmt.Errorf("source %s: a command's program %s is a file beside the declaration's file: %v", d.Name, prog, err)
		}
		copies = append(copies, commandCopy{prog, data})
	}
	return writeCommandFiles(home, d.Name, copies)
}

// CopyCommandFilesFS copies what CopyCommandFiles copies from fsys, which
// the declaration's directory is declDir, a slash path, in: a pack's
// directory, which may be no directory on this machine (one yardr embeds,
// or one on a web server). Otherwise as CopyCommandFiles. It reads fsys as
// it copies and holds the files to no hash, so it is no way to install files
// that were checked: a pack served over HTTP answers each read afresh.
// Whoever hashed the files writes those bytes, with WriteCopies, as
// pack.Apply does.
func (d *Declaration) CopyCommandFilesFS(fsys fs.FS, declDir, home string) error {
	var copies []commandCopy
	for _, prog := range d.programs() {
		data, err := fs.ReadFile(fsys, path.Join(declDir, prog))
		if err != nil {
			return fmt.Errorf("source %s: a command's program %s is a file beside the declaration's file: %v", d.Name, prog, err)
		}
		copies = append(copies, commandCopy{prog, data})
	}
	return writeCommandFiles(home, d.Name, copies)
}

// writeCommandFiles writes the copies under <home>/sources/<name>/, the
// directory made anew, holding syscall.ForkLock for reading from the first
// open to the last close. Linux does not start a file while any process
// holds it open for writing (text file busy), and a fork made beside one of
// these writes carries its descriptor until the child execs: a setup check
// that runs the copy it just wrote would then find the file busy, refused
// in words that tell the person nothing they can act on (yardr-61fd). A fork
// takes ForkLock for writing, so while the copies are written under the read
// hold no fork can begin, and no child is made holding one (the pattern of
// writeLauncher in internal/scripttest). The hold is the writes alone: the
// execs that run the copies stay outside it, since starting a process takes
// the lock for writing too.
func writeCommandFiles(home, name string, copies []commandCopy) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	dest := filepath.Join(home, "sources", name)
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	for _, c := range copies {
		path := filepath.Join(dest, c.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, c.data, CopyMode); err != nil {
			return err
		}
	}
	return nil
}

// RemoveCommandFiles removes what CopyCommandFiles made. A source whose
// declaration named no file has nothing to remove.
func RemoveCommandFiles(home, name string) error {
	return os.RemoveAll(filepath.Join(home, "sources", name))
}

// FileCopy is one command file's bytes to stand as a source's copy under
// <home>/sources/<name>/: the program as a declaration names it, and the
// bytes the yard runs. A run ask that adds a source carries these (design
// yardr-bht9 3.5): the carrying out writes exactly them.
type FileCopy struct {
	Program string
	Data    []byte
}

// CopyMode is the mode of every command copy, the one the card of a run
// ask that adds a source shows and the one every copy is written with, so
// the yard can run it and nobody else can read it.
const CopyMode = 0o700

// WriteCopies writes files as the copies of the source name under home:
// the destination is removed first and every file is written, mode
// CopyMode, as writeCommandFiles writes a terminal add's copies, so a
// partial copy left by a stopped carrying out is repaired whole, never
// resumed into.
func WriteCopies(home, name string, files []FileCopy) error {
	copies := make([]commandCopy, len(files))
	for i, f := range files {
		copies[i] = commandCopy{f.Program, f.Data}
	}
	return writeCommandFiles(home, name, copies)
}

// VerifyCopies holds the copies of the source name under home to want,
// each program with the SHA-256 its bytes must hash to: every one stands,
// hashes so, and stands at CopyMode, the mode the card showed. It answers
// the first copy that does not, naming it.
func VerifyCopies(home, name string, want map[string]string) error {
	for prog, sum := range want {
		path := filepath.Join(home, "sources", name, prog)
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("source %s: the copy of %s does not stand: %v", name, prog, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("source %s: the copy of %s is not a regular file", name, prog)
		}
		if info.Mode().Perm() != CopyMode {
			return fmt.Errorf("source %s: the copy of %s stands at mode %04o, not %04o", name, prog, info.Mode().Perm(), CopyMode)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("source %s: the copy of %s is not read: %v", name, prog, err)
		}
		got := sha256.Sum256(data)
		if hex.EncodeToString(got[:]) != sum {
			return fmt.Errorf("source %s: the copy of %s hashes to %s, not %s", name, prog, hex.EncodeToString(got[:]), sum)
		}
	}
	return nil
}

// CommandFile is the program of one command of the declaration, for
// showing: the program as the file has it, and for one the declaration
// brings (a relative path) the copy the yard runs it from, with the copy's
// sha256 — "" when the copy is not there (added by a build that did not
// copy, or the file went since).
type CommandFile struct {
	Key      string `json:"key"`
	Program  string `json:"program"`
	Declared bool   `json:"declared,omitempty"` // the declaration brings the file
	Path     string `json:"path,omitempty"`     // the copy under <home>/sources/<name>/
	SHA256   string `json:"sha256,omitempty"`
}

// CommandFiles are the programs of the declaration's commands as the yard
// has them, for source show.
func (d *Declaration) CommandFiles(home string) []CommandFile {
	var out []CommandFile
	for _, c := range d.Commands() {
		f := CommandFile{Key: c.Key, Program: c.Argv[0]}
		if c.Relative() {
			f.Declared = true
			f.Path = c.Program(home, d.Name)
			if data, err := os.ReadFile(f.Path); err == nil {
				sum := sha256.Sum256(data)
				f.SHA256 = hex.EncodeToString(sum[:])
			}
		}
		out = append(out, f)
	}
	return out
}
