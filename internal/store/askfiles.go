package store

import (
	"fmt"
	"slices"
	"strings"
)

// An ask may carry files: pictures or longer texts to pick between, one on an
// option (AskOption.File), and context for the whole question, a before and an
// after (Ask.Files). The writer names each by the hash PutBlob answered and
// the name it gives it; newAsk reads the rest from the yard (noteFiles), so the
// ask holds each as the ref the yard has for it (hash, type, bytes, name) and a
// client has the kind of a file without asking for the bytes.
//
// The same refs stand on the ask's note, the context files first and then each
// option's in the order written, which is all it takes for the yard to keep and
// serve them as it does a plain note's: Prune keeps a blob a note names,
// /blobs/<hash> serves it and `yardr bead files` lists it. The kinds and the
// limits are a note's: the type the bytes say, the size the yard's
// blob_max_bytes allows at PutBlob, and MaxNoteFiles files at most. A file
// that is neither an image nor plain text is carried and shown as a link.
//
// The files, and so the ask's JSON, stay in the yard that asks: peerAsk
// carries no blobs, so an ask to another yard takes none, a copy sent by reach
// goes without them (withoutFiles), and an ask another yard sends that names
// one is refused (validAsk).

// hasFiles reports whether the ask carries a file, as context or on an option.
func (a Ask) hasFiles() bool {
	return len(a.Files) > 0 || slices.ContainsFunc(a.Options, func(o AskOption) bool { return o.File != nil })
}

// fileRefs are the ask's files as its note carries them: the context files,
// then each option's, in the order written. nil for an ask without any.
func (a Ask) fileRefs() []BlobRef {
	out := slices.Clone(a.Files)
	for _, o := range a.Options {
		if o.File != nil {
			out = append(out, *o.File)
		}
	}
	return out
}

// withoutFiles is the ask as a yard that holds none of its blobs is sent it:
// every option as it was, with its label and consequence alone. The options are
// copied, so the ask itself keeps its files.
func (a Ask) withoutFiles() Ask {
	a.Files = nil
	a.Options = slices.Clone(a.Options)
	for i := range a.Options {
		a.Options[i].File = nil
	}
	return a
}

// askShape checks what newAsk is given of its moves, several picks, default,
// limits and files, in that order: what can be checked before the write. It
// leaves the files as the refs the yard holds.
func (s *Store) askShape(ask *Ask) error {
	if err := askMovesShape(ask); err != nil {
		return err
	}
	if err := askSeveralShape(ask); err != nil {
		return err
	}
	if err := askDefaultShape(ask); err != nil {
		return err
	}
	if err := askLimitsShape(ask); err != nil {
		return err
	}
	return s.askFilesShape(ask)
}

// askFilesShape refuses the files of an ask the yard would not carry, each
// saying why as the refusals of the other kinds do, and puts the refs the yard
// holds in their place: a file the yard does not hold, a name no letter may
// carry and more files than a note takes refuse the ask, and what the writer
// sent of a file beside its hash and name is never kept.
func (s *Store) askFilesShape(ask *Ask) error {
	if !ask.hasFiles() {
		return nil
	}
	switch {
	case ask.Secret != nil:
		return fmt.Errorf("a secret ask takes no --file and no --option-file: its answer is the value, typed where no agent is shown it")
	case ask.Run != nil:
		return fmt.Errorf("a run ask takes no --file and no --option-file: its answer is the operator's approval of the command, or a decline")
	case ask.DepotPush != nil:
		return fmt.Errorf("a depot-push ask takes no --file and no --option-file: its answer is the operator's approval, or a decline")
	case len(ask.Move) > 0:
		return fmt.Errorf("--file and --option-file take no --move: the card of moves at decide quotes the question in words and would lose the files")
	case strings.Contains(ask.To, "@"):
		return fmt.Errorf("--file and --option-file stay in the yard that asks: %s is of another yard, and no file crosses a link with an ask", ask.To)
	}
	n := len(ask.Files)
	for _, o := range ask.Options {
		if o.File != nil {
			n++
		}
	}
	if n > MaxNoteFiles {
		return fmt.Errorf("an ask carries at most %d files, not %d", MaxNoteFiles, n)
	}
	var files []BlobRef
	for i, f := range ask.Files {
		ref, err := s.askFile(f)
		if err != nil {
			return fmt.Errorf("--file %d: %w", i+1, err)
		}
		files = append(files, ref)
	}
	// The writer's options are copied before a ref is put in: the ask came by
	// value, and its options are the caller's.
	options := slices.Clone(ask.Options)
	for i, o := range options {
		if o.File == nil {
			continue
		}
		ref, err := s.askFile(*o.File)
		if err != nil {
			return fmt.Errorf("option %d's file: %w", i+1, err)
		}
		options[i].File = &ref
	}
	ask.Files, ask.Options = files, options
	return nil
}

// askFile is the ref the yard holds for the file f names, as a note's file is
// read (noteFiles): its type and size from the blob, its name from f.
func (s *Store) askFile(f BlobRef) (BlobRef, error) {
	refs, err := s.noteFiles([]BlobFile{{Hash: f.Hash, Name: f.Name}})
	if err != nil {
		return BlobRef{}, err
	}
	return refs[0], nil
}

// fileMark is what ends an option's line where the option has a file: its
// name, or the first 8 of its hash where it has none. The marked line under
// the ask names the files by their paths; this says which option's is which.
func (o AskOption) fileMark() string {
	if o.File == nil {
		return ""
	}
	name := nameWords(o.File.Name)
	if name == "" {
		name = o.File.Hash[:min(8, len(o.File.Hash))]
	}
	return " (file: " + name + ")"
}

// block is the ask as NoteBlocksMarked shows it: its lines, as letters only,
// and where its note carries files the marked line that names them by their
// paths (NoteFilesLine), as a plain note's does. The line is put after the
// letters, so nothing the asker wrote stands for it.
func (r ResolvedAsk) block(cat Catalogue, home string, mark func(string) string) string {
	block := NoteLetters(strings.Join(r.lines(cat, mark), "\n"))
	if line := NoteFilesLine(home, r.Note.Files); line != "" {
		block += "\n  " + line
	}
	return block
}
