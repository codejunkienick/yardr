package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// tokens is the fields of a usage object that add up to what a session holds.
func (s ContextSource) tokens() []string {
	if len(s.Tokens) > 0 {
		return s.Tokens
	}
	return DefaultContextTokens
}

// UsageIn is the context use one line holds; ReadIn also reads its window.
func (s ContextSource) UsageIn(line []byte) (used int, ok bool) {
	used, _, ok, _, _ = s.ReadIn(line)
	return used, ok
}

// ReadIn reads the context use and window from one session line, or reports
// a reset that invalidates the previous reading. A declared window or model
// field that cannot supply a window gives zero, so no percentage can be read.
// A WindowFile's window is not the line's: ReadIn gives Window, and the
// caller reads the file with WindowBeside.
// A Usage of "." reads the counts from the line itself.
// A reading of 0 is no reading: a request never sends nothing, so all-zero
// usage means the turn errored, not that the session emptied.
func (s ContextSource) ReadIn(line []byte) (used, window int, ok, reset bool, err error) {
	var v map[string]any
	if json.Unmarshal(line, &v) != nil {
		return 0, 0, false, false, nil
	}
	key := s.TypeField
	if key == "" {
		key = "type"
	}
	t, _ := valueAt(v, key).(string)
	if s.ResetType != "" && t == s.ResetType {
		return 0, 0, false, true, nil
	}
	if s.Type != "" && t != s.Type {
		return 0, 0, false, false, nil
	}
	u := v
	if s.Usage != "." {
		for _, k := range strings.Split(s.Usage, ".") {
			if u, _ = u[k].(map[string]any); u == nil {
				return 0, 0, false, false, nil
			}
		}
	}
	for _, k := range s.tokens() {
		if n, is := u[k].(float64); is {
			used, ok = used+int(n), true
		}
	}
	if !ok || used == 0 {
		// No token field, or every one present reads 0: an errored turn
		// carries no use, and the caller keeps its earlier reading. This
		// sits before the window read, as a zero line carries no window.
		return 0, 0, false, false, nil
	}
	window = s.Window
	if s.WindowField != "" && s.WindowFile == "" {
		raw := valueAt(v, s.WindowField)
		if raw == nil {
			return used, 0, true, false, nil
		}
		if window, err = s.windowOf(raw); err != nil {
			return 0, 0, false, false, err
		}
	}
	if s.ModelField != "" {
		raw := valueAt(v, s.ModelField)
		model, is := raw.(string)
		if raw != nil && !is {
			return 0, 0, false, false, fmt.Errorf("context: %s must be a model id", s.ModelField)
		}
		window = s.ModelWindows[model]
	}
	return used, window, true, false, nil
}

// windowOf is the window a WindowField value names, a positive integer.
func (s ContextSource) windowOf(raw any) (int, error) {
	n, is := raw.(float64)
	if !is || n <= 0 || n != math.Trunc(n) || n >= float64(int(^uint(0)>>1)) {
		return 0, fmt.Errorf("context: %s must be a positive integer", s.WindowField)
	}
	return int(n), nil
}

// windowFileMax bounds what WindowBeside reads: the file is a small record
// the harness rewrites, never a log.
const windowFileMax = 1 << 20

// WindowBeside is the window of the session whose file is at path, as
// WindowFile in the same directory names it at WindowField: Grok writes its
// session's window only to signals.json beside updates.jsonl. Window stands
// while the file, or the field in it, is not there yet. With no WindowFile it
// is Window.
func (s ContextSource) WindowBeside(path string) (int, error) {
	if s.WindowFile == "" {
		return s.Window, nil
	}
	f, err := os.Open(filepath.Join(filepath.Dir(path), s.WindowFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s.Window, nil
	}
	if err != nil {
		return 0, fmt.Errorf("context: open %s: %w", s.WindowFile, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, windowFileMax+1))
	if err != nil {
		return 0, fmt.Errorf("context: read %s: %w", s.WindowFile, err)
	}
	var v map[string]any
	if len(b) > windowFileMax {
		return 0, fmt.Errorf("context: %s is over %d bytes", s.WindowFile, windowFileMax)
	}
	if json.Unmarshal(b, &v) != nil || v == nil {
		return 0, fmt.Errorf("context: %s is no JSON object", s.WindowFile)
	}
	raw := valueAt(v, s.WindowField)
	if raw == nil {
		return s.Window, nil
	}
	return s.windowOf(raw)
}

func (c ContextSource) check() error {
	switch {
	case c.Usage == "":
		return fmt.Errorf("context: usage is needed, the path to the use its lines hold")
	case c.ResetType != "" && (c.Type == "" || c.ResetType == c.Type):
		return fmt.Errorf("context: reset_type needs a distinct usage type")
	case slices.Contains(c.Tokens, ""):
		return fmt.Errorf("context: tokens names an empty field")
	case c.Window < 0:
		return fmt.Errorf("context: window must be positive or 0 for the model's window")
	case c.WindowFile != "" && c.WindowField == "":
		return fmt.Errorf("context: window_file needs a window_field to read in it")
	case c.WindowFile != "" && (c.WindowFile != filepath.Base(c.WindowFile) || c.WindowFile == "." || c.WindowFile == ".."):
		return fmt.Errorf("context: window_file must name a file beside the session file")
	case c.Window > 0 && c.WindowField != "" && c.WindowFile == "":
		return fmt.Errorf("context: window and window_field cannot both be set without a window_file")
	case c.WindowField != "" && slices.Contains(strings.Split(c.WindowField, "."), ""):
		return fmt.Errorf("context: window_field names an empty key")
	case (c.ModelField != "") != (len(c.ModelWindows) > 0):
		return fmt.Errorf("context: model_field and model_windows are needed together")
	case c.ModelField != "" && (c.Window != 0 || c.WindowField != ""):
		return fmt.Errorf("context: model_windows cannot be combined with window or window_field")
	case c.ModelField != "" && slices.Contains(strings.Split(c.ModelField, "."), ""):
		return fmt.Errorf("context: model_field names an empty key")
	}
	for id, window := range c.ModelWindows {
		if id == "" || window <= 0 {
			return fmt.Errorf("context: model_windows needs model ids and positive windows")
		}
	}
	return nil
}
