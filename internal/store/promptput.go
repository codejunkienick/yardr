package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// PutPrompt saves the prompt of the herdr group group, or of the crew member
// crew (exactly one is named), as the approval of a group set or crew set
// prompt card saves it, from the operator's paired device and with no card:
// the text is written to a yard file named by its digest (yardPromptPath) and
// the group or member is pointed at it. depot names the depot the group's
// prompt is read for, as the Line reads it, and is ignored for crew.
//
// expectDigest holds the save to the prompt as it was read: the Digest of the
// Line's read, so a prompt that moved since is refused, naming both. A prompt
// a card cannot carry is refused with the Line's Why, and one found in a
// depot's repository is changed there. A group's relative prompt found in the
// yard's home is written in place over that file (putHomePrompt), so every
// depot without its own file reads the new text and a depot with its own
// keeps reading it.
//
// The text it replaces stays on disk, since a digest-named file is never
// rewritten, and the answer names it (PriorPath, PriorDigest) for the client
// to restore by one more save. A prompt is weighty code, as the card is: a
// call without weighed is refused before anything is read. No event carries
// the text, only paths and digests.
func (s *Store) PutPrompt(ctx context.Context, depot, group, crew, text, expectDigest, actor string, weighed bool) (*LinePrompt, error) {
	if err := weighedWriteRefusal("saving a prompt", weighed); err != nil {
		return nil, err
	}
	if (group == "") == (crew == "") {
		return nil, errors.New("saving a prompt: name a group or a crew member, one of the two")
	}
	kind, name := "group", group
	if crew != "" {
		kind, name = "crew", crew
	}
	subject := strings.Replace(kind, "crew", "crew member", 1) + " " + name
	if err := promptTextRefusal(subject, text, promptWords{otherwise: fmt.Sprintf("set it on the yard's machine, with yardr %s set %s prompt=<file>", kind, name)}); err != nil {
		return nil, err
	}
	var out *LinePrompt
	err := s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		var g Group
		var m CrewMember
		var d *Depot
		cfg, load := &g.Config, func() (bool, error) { return get(w.Tx, bGroups, group, &g) }
		if crew != "" {
			cfg, load = &m.Config, func() (bool, error) { return get(w.Tx, bCrew, crew, &m) }
		} else if depot != "" {
			d = new(Depot)
			if ok, err := get(w.Tx, bDepots, depot, d); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("depot %s: %w", depot, ErrNotFound)
			}
		}
		if ok, err := load(); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("%s: %w", subject, ErrNotFound)
		}
		read := func(p string) *LinePrompt {
			if group != "" {
				return s.groupPrompt(ctx, d, p)
			}
			return s.crewPrompt(ctx, m, p)
		}
		p, _ := (*cfg)["prompt"].(string)
		lp := read(p)
		switch {
		case p == "" || lp.Error != "":
			return fmt.Errorf("%s: its prompt %q cannot be read to be replaced: %s", subject, p, or(lp.Error, "it sets none"))
		case lp.Source == PromptDepot:
			return fmt.Errorf("%s: its prompt is %s of depot %s: a depot's own role file is changed in the repository", subject, lp.Found, depot)
		case !lp.Carriable:
			return fmt.Errorf("%s: its prompt %s is not saved from a device: %s", subject, p, lp.Why)
		case lp.Digest != expectDigest && lp.Text != text:
			return fmt.Errorf("%s: its prompt %s holds sha256 %s, not the %s it was read as: it changed since it was read", subject, lp.Found, lp.Digest, expectDigest)
		}
		if !filepath.IsAbs(p) {
			prior, priorDigest, err := w.putHomePrompt(ctx, group, subject, lp.Found, text, expectDigest, actor)
			out = read(p)
			out.PriorPath, out.PriorDigest = prior, priorDigest
			return err
		}
		path, err := w.yardPromptPath(subject, name, text)
		if err != nil {
			return err
		}
		if group != "" {
			_, err = w.setGroup(ctx, group, GroupEdit{Set: map[string]any{"prompt": path}}, actor, nil)
		} else {
			m.Config = maps.Clone(m.Config)
			m.Config["prompt"] = path
			_, err = w.putCrew(ctx, m, actor, nil)
		}
		if err == nil {
			err = w.writePrompt(subject, path, text)
		}
		out = read(path)
		if path != lp.Found {
			out.PriorPath, out.PriorDigest = lp.Found, lp.Digest
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// putHomePrompt writes text in place over found, the file in the yard's home a
// group's relative prompt is read from, so the group's config stays the
// relative path. The file is opened without following a symlink and must be a
// regular file holding what expect names (stageDigest), as promptStands judges
// one. Its text is kept first in a yard file named by its digest, which it
// answers with that digest; a file that already holds text (a batch running
// the write twice) is not written again and answers no prior.
func (w *wtx) putHomePrompt(ctx context.Context, group, subject, found, text, expect, actor string) (prior, priorDigest string, err error) {
	if err := w.may(ctx, actor, ActChangeGroup, Object{Kind: KindGroup, Name: group, Does: "change prompt on group " + group, Ask: Alone}); err != nil {
		return "", "", err
	}
	var info fs.FileInfo
	var old []byte
	f, err := os.OpenFile(found, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err == nil {
		if info, err = f.Stat(); err == nil && !info.Mode().IsRegular() {
			err = errors.New("it is not a regular file")
		} else if err == nil {
			old, err = io.ReadAll(io.LimitReader(f, MaxRunCrewRole+1))
		}
		f.Close()
	}
	if err != nil {
		return "", "", fmt.Errorf("%s: %s cannot be written in place: %s", subject, found, OneLine(err.Error()))
	}
	data := map[string]any{"group": group, "prompt": found, "digest": stageDigest([]byte(text))}
	if string(old) != text {
		if priorDigest = stageDigest(old); priorDigest != expect {
			return "", "", fmt.Errorf("%s: its prompt %s holds sha256 %s, not the %s it was read as: it changed since it was read", subject, found, priorDigest, expect)
		}
		if prior, err = w.yardPromptPath(subject, group, string(old)); err == nil {
			err = w.writePrompt(subject, prior, string(old))
		}
		if err == nil {
			if err = renameOver(filepath.Dir(found), found, text, info.Mode().Perm()); err != nil {
				err = fmt.Errorf("%s: write %s: %w", subject, found, err)
			}
		}
		if err != nil {
			return "", "", err
		}
		data["prev_digest"] = priorDigest
	}
	return prior, priorDigest, w.event("", "group_set", actor, data)
}
