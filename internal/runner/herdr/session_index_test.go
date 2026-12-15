package herdr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An indexed session locator pins the conversation a crew session owns:
// its directory key and its launch's first prompt, since several panes
// can share the directory. What herdr reports for the pane never pins one
// unverified. A transcript that started before the launch is an earlier
// session's record, never a match, and an index that names no plain id is
// an error, never a guess. A bead's worktree pins nothing.
func TestHerdrSessionIDIndexed(t *testing.T) {
	ctx := context.Background()
	launch := time.Date(2026, 11, 24, 10, 41, 0, 0, time.UTC)
	prompt := crewSessionReference("7f3a9c1e5b2d4a68") + " You are the yardr crew member \"yardmaster\". Run `yardr prime` and follow it."
	first := func(at time.Time, content string) string {
		return fmt.Sprintf(`{"type":"USER_INPUT","created_at":%q,"content":%q}`+"\n", at.UTC().Format(time.RFC3339Nano), content)
	}
	wrapped := func(prompt string) string { return "<USER_REQUEST>\n" + prompt + "\n</USER_REQUEST>\n<metadata/>" }
	homeAt := func(t *testing.T, home, index string, transcripts map[string]string) {
		t.Helper()
		write := func(path, body string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if index != "" {
			write(filepath.Join(home, "cache", "last_conversations.json"), index)
		}
		for id, body := range transcripts {
			write(filepath.Join(home, "brain", id, ".system_generated", "logs", "transcript.jsonl"), body)
		}
	}
	home := func(t *testing.T, index string, transcripts map[string]string) string {
		t.Helper()
		home := t.TempDir()
		homeAt(t, home, index, transcripts)
		return home
	}
	crew := func(dir string) map[string]any {
		return map[string]any{"kind": "agy", "dir": dir, launchReference: "7f3a9c1e5b2d4a68",
			firstPrompt: prompt, contextStartedAt: launch.Format(time.RFC3339Nano)}
	}
	askCrew := func(t *testing.T, h *Herdr, handle map[string]any) (string, error) {
		t.Helper()
		// The dispatcher's start can lag the launch the transcript saw;
		// the crew branch reads the launch off the handle instead.
		return h.SessionID(ctx, handle, launch.Add(time.Hour))
	}

	own := first(launch.Add(time.Second), wrapped(prompt))
	t.Run("bead worktree pins nothing", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/bead":"own"}`, map[string]string{"own": own})}}
		if id, err := h.SessionID(ctx, map[string]any{"kind": "agy", "worktree": "/work/bead"}, launch); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("earlier record is no match", func(t *testing.T) {
		old := first(launch.Add(-time.Second), wrapped(prompt))
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"old"}`, map[string]string{"old": old})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("no index finds the launch's own conversation only", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, "", map[string]string{"own": own})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
		h = &Herdr{AgentHomes: map[string]string{"agy": home(t, "", nil)}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("no transcript is no session", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"gone"}`, nil)}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("invalid index is an error", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `null`, map[string]string{"own": own})}}
		id, err := askCrew(t, h, crew("/work/crew"))
		if id != "" || err == nil || !strings.Contains(err.Error(), "invalid JSON object") {
			t.Fatalf("session = %q, %v; want an invalid index error", id, err)
		}
	})
	t.Run("hostile id is an error", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"../escape"}`, map[string]string{"own": own})}}
		id, err := askCrew(t, h, crew("/work/crew"))
		if id != "" || err == nil || !strings.Contains(err.Error(), "not a plain session id") || strings.Contains(err.Error(), "escape") {
			t.Fatalf("session = %q, %v; want a plain id error without the file's text", id, err)
		}
	})
	t.Run("bead herdr id wins over the index", func(t *testing.T) {
		h := &Herdr{Bin: fakeHerdrBin(t, `echo '{"result":{"agent":{"agent":"agy","agent_session":{"kind":"id","value":"named"},"agent_status":"idle"}}}'`)}
		id, err := h.SessionID(ctx, map[string]any{"agent": "crew", "kind": "agy", "worktree": "/work/bead"}, launch)
		if id != "named" || err != nil {
			t.Fatalf("session = %q, %v; want named, nil", id, err)
		}
	})
	t.Run("crew verifies its launch prompt", func(t *testing.T) {
		otherPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "a-different-launch", 1)
		other := first(launch.Add(time.Second), wrapped(otherPrompt))
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"other"}`, map[string]string{"other": other})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("another launch's conversation = %q, %v; want \"\", nil", id, err)
		}
		h.AgentHomes["agy"] = home(t, `{"/work/crew":"own"}`, map[string]string{"other": other, "own": own})
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
	})
	t.Run("crew verifies past a reported id", func(t *testing.T) {
		otherPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "a-different-launch", 1)
		other := first(launch.Add(time.Second), wrapped(otherPrompt))
		h := &Herdr{
			AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"other"}`, map[string]string{"other": other})},
			Bin:        fakeHerdrBin(t, `echo '{"result":{"agent":{"agent":"agy","agent_session":{"kind":"id","value":"other"},"agent_status":"idle"}}}'`),
		}
		handle := crew("/work/crew")
		handle["agent"] = "crew"
		if id, err := askCrew(t, h, handle); id != "" || err != nil {
			t.Fatalf("reported conversation of another launch = %q, %v; want \"\", nil", id, err)
		}
		h.AgentHomes["agy"] = home(t, `{"/work/crew":"own"}`, map[string]string{"other": other, "own": own})
		if id, err := askCrew(t, h, handle); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
	})
	t.Run("crew without a reference pins nothing", func(t *testing.T) {
		h := &Herdr{
			AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"own"}`, map[string]string{"own": own})},
			Bin:        fakeHerdrBin(t, `echo '{"result":{"agent":{"agent":"agy","agent_session":{"kind":"id","value":"own"},"agent_status":"idle"}}}'`),
		}
		handle := crew("/work/crew")
		handle["agent"] = "crew"
		delete(handle, launchReference)
		if id, err := askCrew(t, h, handle); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
		handle = crew("/work/crew")
		handle["agent"] = "crew"
		handle[firstPrompt] = "You are the yardr crew member \"yardmaster\"."
		if id, err := askCrew(t, h, handle); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("crew without a launch time is an error", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"own"}`, map[string]string{"own": own})}}
		handle := crew("/work/crew")
		handle[contextStartedAt] = "not a time"
		id, err := askCrew(t, h, handle)
		if id != "" || err == nil || !strings.Contains(err.Error(), "invalid crew launch timestamp") {
			t.Fatalf("session = %q, %v; want an invalid timestamp error", id, err)
		}
	})
	t.Run("crew without a directory pins nothing", func(t *testing.T) {
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"own"}`, map[string]string{"own": own})}}
		handle := crew("")
		delete(handle, "dir")
		if id, err := askCrew(t, h, handle); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("first line that is no prompt pins nothing", func(t *testing.T) {
		generic := first(launch.Add(time.Second), "done")
		generic = strings.Replace(generic, "USER_INPUT", "GENERIC", 1)
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"own"}`, map[string]string{"own": generic})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("crew finds its conversation past a sibling's index entry", func(t *testing.T) {
		siblingPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "b-sibling-launch", 1)
		sibling := first(launch.Add(2*time.Second), wrapped(siblingPrompt))
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"sibling"}`, map[string]string{"sibling": sibling, "own": own})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("overwritten index session = %q, %v; want own, nil", id, err)
		}
		other := crew("/work/crew")
		other[launchReference], other[firstPrompt] = "b-sibling-launch", siblingPrompt
		if id, err := askCrew(t, h, other); id != "sibling" || err != nil {
			t.Fatalf("indexed sibling session = %q, %v; want sibling, nil", id, err)
		}
	})
	t.Run("scan reads past an unreadable newer transcript", func(t *testing.T) {
		root := home(t, "", map[string]string{"own": own, "dark": own})
		dark := filepath.Join(root, "brain", "dark", ".system_generated", "logs", "transcript.jsonl")
		// The unreadable candidate is the newest, so the scan meets it
		// first; the id still resolves from the older readable one.
		if err := os.Chtimes(dark, time.Now(), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dark, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dark, 0o600) })
		h := &Herdr{AgentHomes: map[string]string{"agy": root}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
	})
	t.Run("unreadable scan candidates keep their error", func(t *testing.T) {
		root := home(t, "", map[string]string{"dark": own})
		dark := filepath.Join(root, "brain", "dark", ".system_generated", "logs", "transcript.jsonl")
		if err := os.Chmod(dark, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dark, 0o600) })
		h := &Herdr{AgentHomes: map[string]string{"agy": root}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err == nil {
			t.Fatalf("session = %q, %v; want \"\" and the read error", id, err)
		}
	})
	t.Run("scan reads past an unreadable indexed sibling", func(t *testing.T) {
		siblingPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "b-sibling-launch", 1)
		sibling := first(launch.Add(2*time.Second), wrapped(siblingPrompt))
		root := home(t, `{"/work/crew":"sibling"}`, map[string]string{"sibling": sibling, "own": own})
		dark := filepath.Join(root, "brain", "sibling", ".system_generated", "logs", "transcript.jsonl")
		if err := os.Chmod(dark, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dark, 0o600) })
		h := &Herdr{AgentHomes: map[string]string{"agy": root}}
		// The index names the unreadable sibling; the crew's own readable
		// transcript still binds through the launch-prompt scan.
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
	})
	t.Run("unreadable indexed transcript keeps its error", func(t *testing.T) {
		otherPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "a-different-launch", 1)
		other := first(launch.Add(time.Second), wrapped(otherPrompt))
		root := home(t, `{"/work/crew":"dark"}`, map[string]string{"dark": own, "other": other})
		dark := filepath.Join(root, "brain", "dark", ".system_generated", "logs", "transcript.jsonl")
		if err := os.Chmod(dark, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dark, 0o600) })
		h := &Herdr{AgentHomes: map[string]string{"agy": root}}
		// The scan runs past the unreadable indexed transcript and binds
		// nothing, so the read error stands.
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err == nil {
			t.Fatalf("session = %q, %v; want \"\" and the read error", id, err)
		}
	})
	t.Run("scan never binds an earlier or another launch's conversation", func(t *testing.T) {
		old := first(launch.Add(-time.Second), wrapped(prompt))
		otherPrompt := strings.Replace(prompt, "7f3a9c1e5b2d4a68", "a-different-launch", 1)
		other := first(launch.Add(time.Second), wrapped(otherPrompt))
		h := &Herdr{AgentHomes: map[string]string{"agy": home(t, `{"/work/crew":"other"}`, map[string]string{"old": old, "other": other})}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("session = %q, %v; want \"\", nil", id, err)
		}
	})
	t.Run("scan skips a transcript whose id holds glob characters", func(t *testing.T) {
		// A hostile directory name would bind an id the context reader
		// refuses; the scan skips it for the valid sibling instead.
		hostile := "a*b?c[d"
		root := home(t, "", map[string]string{"own": own, hostile: own})
		dark := filepath.Join(root, "brain", hostile, ".system_generated", "logs", "transcript.jsonl")
		// The hostile candidate is the newest, so the scan meets it first.
		if err := os.Chtimes(dark, time.Now(), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		h := &Herdr{AgentHomes: map[string]string{"agy": root}}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
	})
	t.Run("crew resolves the pane's home", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir()) // the daemon's home holds no index
		pane := t.TempDir()
		homeAt(t, filepath.Join(pane, ".gemini/antigravity-cli"), `{"/work/crew":"own"}`, map[string]string{"own": own})
		h := &Herdr{}
		handle := crew("/work/crew")
		handle[paneHome] = pane
		if id, err := askCrew(t, h, handle); id != "own" || err != nil {
			t.Fatalf("session = %q, %v; want own, nil", id, err)
		}
		if id, err := askCrew(t, h, crew("/work/crew")); id != "" || err != nil {
			t.Fatalf("unrecorded home session = %q, %v; want \"\", nil", id, err)
		}
	})
}

// sessionIDIn reads what stands where the glob has {session}: a whole
// segment, or inside one with a prefix or suffix, as the harness check
// allows. Nothing plain there, or another shape, names no id.
func TestSessionIDIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		glob, path, want string
		ok               bool
	}{
		{"brain/{session}/.system_generated/logs/transcript.jsonl", "/h/brain/abc/.system_generated/logs/transcript.jsonl", "abc", true},
		{"s/{session}.jsonl", "/h/s/abc.jsonl", "abc", true},
		{"s/x-{session}.jsonl", "/h/s/x-abc.jsonl", "abc", true},
		{"s/{session}-x.jsonl", "/h/s/abc-x.jsonl", "abc", true},
		{"{session}", "/h/abc", "abc", true},
		{"s/{session}.jsonl", "/h/s/.jsonl", "", false},
		{"s/x-{session}", "/h/s/x-", "", false},
		{"s/x{session}y", "/h/s/x..y", "", false},
		{"s/{session}.jsonl", "/h/s/..jsonl", "", false},
		{"{session}", "/h/..", "", false},
		{"s/{session}.jsonl", "/h/s/a*b.jsonl", "", false},
		{"s/{session}.jsonl", "/h/s/a?b.jsonl", "", false},
		{"s/{session}.jsonl", "/h/s/a[b.jsonl", "", false},
		{"{session}", "/h/a*b?c[d", "", false},
		{"{session}", "/h/a\\b", "", false},
		{"s/{session}.jsonl", "/h/s/abc.txt", "", false},
		{"s/x-{session}.jsonl", "/h/s/y-abc.jsonl", "", false},
		{"s/{session}.jsonl", "/h/s/deep/abc.jsonl", "", false},
		{"s/{session}.jsonl", "/elsewhere/s/abc.jsonl", "", false},
		{"s/other.jsonl", "/h/s/other.jsonl", "", false},
	} {
		if got, ok := sessionIDIn(tc.glob, "/h", tc.path); got != tc.want || ok != tc.ok {
			t.Errorf("sessionIDIn(%q, %q) = %q, %v; want %q, %v", tc.glob, tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

// A recorded pane HOME is the prefix of a session-file glob: absolute and
// without pattern characters, else no home at all.
func TestCleanPaneHome(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"/home/jo", "/home/jo"},
		{"/home/jo/", "/home/jo"},
		{"", ""},
		{"relative", ""},
		{"/home/*", ""},
		{"/home/?.bak", ""},
		{"/home/[ab]", ""},
		{"/home/a\\b", ""},
	} {
		if got := cleanPaneHome(tc.in); got != tc.want {
			t.Errorf("cleanPaneHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
