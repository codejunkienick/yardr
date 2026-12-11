package herdr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// indexSession finds a live session's conversation, allowing second-precision timestamps.
// A crew directory can be shared, so its indexed file must also start with the launch's prompt.
// The index and transcript are read under the pane's HOME (sessionHome),
// which a crew environment may set apart from the daemon's.
func (h *Herdr) indexSession(kind store.Harness, handle map[string]any, dir string, startedAt time.Time, prompt string) (string, error) {
	src := kind.Session
	home := h.sessionHome(handle, kind.Kind, src.Home, src.HomeEnv)
	id, err := indexedSession(*src.Index, home, dir)
	if err != nil {
		return "", err
	}
	owned := func(path string) (bool, error) {
		var start time.Time
		owns := prompt == ""
		if err := eachLine(path, func(line []byte) bool {
			start = src.Index.LineAt(line)
			if prompt != "" {
				owns = src.Index.Prompt.Matches(line, prompt)
				return true
			}
			return !start.IsZero()
		}); err != nil {
			return false, err
		}
		return owns && !start.IsZero() && !start.Before(startedAt.Truncate(time.Second)), nil
	}
	var readErr error
	if id != "" {
		path, err := sessionFile(src.Pattern(home, id))
		if err != nil {
			return "", err
		}
		if path != "" {
			// An indexed transcript that cannot be read must not hide a
			// readable match for a displaced crew; its error stands only
			// when nothing matches.
			if ok, err := owned(path); err != nil {
				if prompt == "" {
					return "", err
				}
				readErr = err
			} else if ok {
				return id, nil
			}
		}
	}
	// The index holds one entry per directory, so a sibling that shares it
	// can have replaced this session's. Only the launch prompt proves a
	// transcript is this session's, so without one nothing is searched.
	if prompt == "" {
		return "", nil
	}
	files, err := filepath.Glob(src.Pattern(home, "*"))
	if err != nil {
		return "", err
	}
	type candidate struct {
		path string
		mod  time.Time
	}
	var found []candidate
	for _, path := range files {
		if info, err := os.Stat(path); err == nil && !info.ModTime().Before(startedAt.Truncate(time.Second)) {
			found = append(found, candidate{path, info.ModTime()})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	for _, c := range found {
		sid, ok := sessionIDIn(src.Glob, home, c.path)
		if !ok {
			continue
		}
		if ok, err := owned(c.path); err != nil {
			// A newer transcript that cannot be read must not hide an
			// older match; its error stands only when nothing matches.
			if readErr == nil {
				readErr = err
			}
			continue
		} else if ok {
			return sid, nil
		}
	}
	return "", readErr
}

// sessionIDIn is what stands where glob has {session} in path, under home:
// a whole segment, or inside one with a prefix or suffix, as in
// s/{session}.jsonl. ok is false when path does not have the glob's shape
// or nothing plain stands there.
func sessionIDIn(glob, home, path string) (string, bool) {
	rel, err := filepath.Rel(home, path)
	if err != nil {
		return "", false
	}
	segs, globs := strings.Split(filepath.ToSlash(rel), "/"), strings.Split(glob, "/")
	if len(segs) != len(globs) {
		return "", false
	}
	for i, g := range globs {
		pre, post, ok := strings.Cut(g, "{session}")
		if !ok {
			continue
		}
		id, found := strings.CutPrefix(segs[i], pre)
		if !found {
			continue
		}
		id, found = strings.CutSuffix(id, post)
		if !found || !plainSessionID(id) || id == "." || id == ".." {
			continue
		}
		return id, true
	}
	return "", false
}

// indexedSession reads the exact directory key; absent records never fall back
// to another directory or the newest transcript.
func indexedSession(index store.SessionIndex, home, dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	path := filepath.Join(home, index.File)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read session index: %w", err)
	}
	defer f.Close()
	invalid := func() (string, error) {
		return "", fmt.Errorf("read session index %s: invalid JSON object", path)
	}
	dec := json.NewDecoder(f)
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return invalid()
	}
	seen := map[string]bool{}
	var matched json.RawMessage
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return invalid()
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return invalid()
		}
		seen[name] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return invalid()
		}
		if name == dir {
			matched = value
		}
	}
	if last, err := dec.Token(); err != nil || last != json.Delim('}') {
		return invalid()
	}
	if _, err := dec.Token(); err != io.EOF {
		return invalid()
	}
	if matched == nil {
		return "", nil
	}
	var value any
	if err := json.Unmarshal(matched, &value); err != nil {
		return invalid()
	}
	id, err := index.IDIn(value)
	if err != nil {
		return "", fmt.Errorf("read session index %s: %w", path, err)
	}
	return id, nil
}
