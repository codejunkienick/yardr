package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

func (a *app) pageViewURL(ctx context.Context, st store.API, id string) string {
	addr := store.DefaultWebAddr
	if cfg, err := a.config(); err == nil && cfg.WebAddr != "" {
		addr = cfg.WebAddr
	} else if all, err := st.Settings(ctx); err == nil && all[store.WebAddrSetting] != "" {
		addr = all[store.WebAddrSetting]
	}
	return strings.TrimRight(webURL(addr), "/") + "/pages/" + id
}

func pageNoteParts(notes []store.Note) (versions, comments []store.Note) {
	for _, n := range notes {
		switch {
		case store.IsPageVersion(n):
			versions = append(versions, n)
		case (n.Kind == "" || n.Kind == store.NoteNote) && len(n.Files) == 0:
			comments = append(comments, n)
		}
	}
	return versions, comments
}

type pagePublishOut struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Version  int             `json:"version"`
	Note     uint64          `json:"note"`
	URL      string          `json:"url"`
	PageFrom string          `json:"page_from,omitempty"`
	Files    []store.BlobRef `json:"files"`
}

func (a *app) pagePublishCmd() *cobra.Command {
	var extraFiles []string
	var pageFrag, title, note, id, forUser string
	var fromNote uint64
	var fileN int
	cmd := &cobra.Command{
		Use:   "publish [<file>] [--file <path>]... [--page <fragment> --title <t>] [--from-note <seq> [--file-n <n>]] [--title <t>] [--note <words>] [--id <id>] [--for <user>]",
		Short: "Publish a page or file, creating a page or adding its next version",
		Long: `Publishes a page (or file) into the yard with kept versions under one stable id.

Without --id, creates a new page bead and writes version 1. With --id, adds the
next version to that page. Note words default to "version <n>".

Give a whole file as the positional argument (with further files via --file),
--page <fragment> --title <t> to dress a fragment in the page's depot frame
(or the yard's frame), or --from-note <seq> [--file-n <n>] to publish a page
already on a note without uploading it again.`,
		Args: func(c *cobra.Command, args []string) error {
			if len(args) > 1 {
				return fmt.Errorf("publish takes at most one file argument; attach further files with --file")
			}
			hasFromNote := c.Flags().Changed("from-note")
			hasPage := c.Flags().Changed("page")
			if hasFromNote {
				if fromNote == 0 {
					return fmt.Errorf("--from-note <seq>: a note's seq starts at 1")
				}
				if len(args) > 0 || len(extraFiles) > 0 || hasPage {
					return fmt.Errorf("--from-note publishes a note's page: give no file argument, --file or --page")
				}
				if c.Flags().Changed("file-n") && fileN < 1 {
					return fmt.Errorf("--file-n counts a note's files from 1, not %d", fileN)
				}
			} else if c.Flags().Changed("file-n") {
				return fmt.Errorf("--file-n names the file --from-note publishes: give --from-note with it")
			}
			if hasPage {
				if len(args) > 0 {
					return fmt.Errorf("give a file argument or --page, not both")
				}
				if !c.Flags().Changed("title") || strings.TrimSpace(title) == "" {
					return fmt.Errorf("--page needs --title: it stands in the page's title block and in its <title>")
				}
			}
			if !hasFromNote && !hasPage && len(args) == 0 && len(extraFiles) == 0 {
				return fmt.Errorf("publish needs a file, --page <fragment>, or --from-note <seq>")
			}
			if c.Flags().Changed("for") && c.Flags().Changed("id") {
				return fmt.Errorf("--for sets the originator of a new page and cannot be given with --id")
			}
			nFiles := len(args) + len(extraFiles)
			if hasPage {
				nFiles++
			}
			if nFiles > store.MaxNoteFiles {
				return fmt.Errorf("a version carries at most %d files, not %d", store.MaxNoteFiles, nFiles)
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			fromBead := a.identity().bead
			depot := ""
			if id != "" {
				b, err := st.GetBead(ctx, id)
				if err != nil {
					return err
				}
				if b.Type != store.TypePage {
					return fmt.Errorf("bead %s is a %s, not a page", b.ID, b.Type)
				}
				if b.Depot != nil {
					depot = *b.Depot
				}
			} else if fromBead != "" {
				switch b, err := st.GetBead(ctx, fromBead); {
				case errors.Is(err, store.ErrNotFound):
				case err != nil:
					return err
				case b.Depot != nil:
					depot = *b.Depot
				}
			}
			var files []store.BlobFile
			if !c.Flags().Changed("from-note") {
				if c.Flags().Changed("page") {
					dressed, err := a.dressPage(ctx, st, depot, pageFrag, title)
					if err != nil {
						return err
					}
					pageRef, err := dressed.put(ctx, st)
					if err != nil {
						return err
					}
					files = append(files, store.BlobFile{Hash: pageRef.Hash, Framed: pageRef.Framed})
				}
				var paths []string
				if len(args) == 1 {
					paths = append(paths, args[0])
				}
				paths = append(paths, extraFiles...)
				if len(paths) > 0 {
					refs, err := putFiles(ctx, st, paths)
					if err != nil {
						return err
					}
					files = append(files, blobFiles(refs)...)
				}
			}
			res, err := st.PublishPage(ctx, store.NewPage{
				ID: id, Title: title, For: forUser, FromBead: fromBead,
				Note: note, Files: files, FromNote: fromNote, FromFileN: fileN,
			}, a.who())
			if err != nil {
				return err
			}
			url := a.pageViewURL(ctx, st, res.Bead.ID)
			pageFrom, _ := res.Bead.Metadata[store.MetaPageFrom].(string)
			out := pagePublishOut{
				ID: res.Bead.ID, Title: res.Bead.Title, Version: res.Version,
				Note: res.Note.Seq, URL: url, PageFrom: pageFrom, Files: res.Files,
			}
			return a.out(c.OutOrStdout(), out, func(w io.Writer) {
				fmt.Fprintf(w, "page %s, version %d: %s\n", out.ID, out.Version, out.URL)
			})
		},
	}
	cmd.Flags().StringArrayVar(&extraFiles, "file", nil, "an additional file for this version (repeatable)")
	cmd.Flags().StringVar(&pageFrag, "page", "", "a fragment of body content to dress in the frame that applies (needs --title; see yardr page show)")
	cmd.Flags().StringVar(&title, "title", "", "the page's title (required with --page)")
	cmd.Flags().StringVar(&note, "note", "", `words for this version (default "version <n>")`)
	cmd.Flags().StringVar(&id, "id", "", "publish a new version of an existing page")
	cmd.Flags().StringVar(&forUser, "for", "", "originator of a new page (default: this bead's originator or actor)")
	cmd.Flags().Uint64Var(&fromNote, "from-note", 0, "reuse the page already on note <seq> without uploading it again")
	cmd.Flags().IntVar(&fileN, "file-n", 0, "with --from-note, the file number counting from 1 (default: the note's only page)")
	return cmd
}

type keptPageRow struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Originator string    `json:"originator,omitempty"`
	Status     string    `json:"status"`
	Shared     bool      `json:"shared"`
	Version    int       `json:"version"`
	Author     string    `json:"author,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
	PageFrom   string    `json:"page_from,omitempty"`
	URL        string    `json:"url"`
}

func (a *app) pageListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List published pages in the yard",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			beads, err := st.ListBeads(ctx, store.BeadFilter{Type: store.TypePage, All: true})
			if err != nil {
				return err
			}
			rows := make([]keptPageRow, 0, len(beads))
			for _, b := range beads {
				notes, err := st.Notes(ctx, b.ID)
				if err != nil {
					return err
				}
				vers, _ := pageNoteParts(notes)
				at := b.CreatedAt
				author := ""
				if b.CreatedBy != nil {
					author = *b.CreatedBy
				}
				if len(vers) > 0 {
					last := vers[len(vers)-1]
					at, author = last.At, last.Author
				}
				pageFrom, _ := b.Metadata[store.MetaPageFrom].(string)
				rows = append(rows, keptPageRow{
					ID: b.ID, Title: b.Title, Originator: b.Originator, Status: b.Status,
					Shared: slices.Contains(b.Labels, store.LabelPageShared), Version: len(vers),
					Author: author, UpdatedAt: at, PageFrom: pageFrom, URL: a.pageViewURL(ctx, st, b.ID),
				})
			}
			slices.SortStableFunc(rows, func(x, y keptPageRow) int {
				if c := y.UpdatedAt.Compare(x.UpdatedAt); c != 0 {
					return c
				}
				return strings.Compare(x.ID, y.ID)
			})
			return a.out(c.OutOrStdout(), rows, func(w io.Writer) {
				if len(rows) == 0 {
					fmt.Fprintln(w, "no pages")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
				for _, r := range rows {
					orig := ""
					if r.Originator != "" {
						orig = "for " + r.Originator
					}
					var flags []string
					if r.Shared {
						flags = append(flags, "shared")
					}
					if r.Status != "open" {
						flags = append(flags, r.Status)
					}
					tail := r.UpdatedAt.Local().Format("2006-01-02 15:04")
					if len(flags) > 0 {
						tail += "  [" + strings.Join(flags, ", ") + "]"
					}
					fmt.Fprintf(tw, "%s\t%s\tv%d\t%s\t%s\n", r.ID, store.OneLine(r.Title), r.Version, orig, tail)
				}
				_ = tw.Flush()
			})
		},
	}
}

type keptPageVersion struct {
	Version int             `json:"version"`
	Seq     uint64          `json:"seq"`
	Author  string          `json:"author"`
	At      time.Time       `json:"at"`
	Note    string          `json:"note"`
	Ref     string          `json:"ref,omitempty"`
	Files   []store.BlobRef `json:"files"`
}

type keptPageComment struct {
	Seq    uint64    `json:"seq"`
	Author string    `json:"author"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
}

type keptPageShow struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Originator  string            `json:"originator,omitempty"`
	Status      string            `json:"status"`
	Shared      bool              `json:"shared"`
	Depot       string            `json:"depot,omitempty"`
	PageFrom    string            `json:"page_from,omitempty"`
	URL         string            `json:"url"`
	ViewRunning bool              `json:"view_running"`
	Version     int               `json:"version"`
	Versions    []keptPageVersion `json:"versions"`
	Comments    []keptPageComment `json:"comments"`
}

func (a *app) showKeptPage(c *cobra.Command, id string) error {
	ctx := c.Context()
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	b, err := st.GetBead(ctx, id)
	if err != nil {
		return err
	}
	if b.Type != store.TypePage {
		return fmt.Errorf("bead %s is a %s, not a page", b.ID, b.Type)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		return err
	}
	vers, comms := pageNoteParts(notes)
	out := keptPageShow{
		ID: b.ID, Title: b.Title, Originator: b.Originator, Status: b.Status,
		Shared: slices.Contains(b.Labels, store.LabelPageShared),
		URL:    a.pageViewURL(ctx, st, b.ID), Version: len(vers),
		Versions: make([]keptPageVersion, 0, len(vers)),
		Comments: make([]keptPageComment, 0, len(comms)),
	}
	if b.Depot != nil {
		out.Depot = *b.Depot
	}
	out.PageFrom, _ = b.Metadata[store.MetaPageFrom].(string)
	if cfg, err := a.config(); err == nil {
		out.ViewRunning = len(webViews(cfg)) > 0
	}
	for i, v := range vers {
		out.Versions = append(out.Versions, keptPageVersion{
			Version: i + 1, Seq: v.Seq, Author: v.Author, At: v.At, Note: v.Text, Ref: v.Ref, Files: v.Files,
		})
	}
	for _, m := range comms {
		out.Comments = append(out.Comments, keptPageComment{Seq: m.Seq, Author: m.Author, At: m.At, Text: m.Text})
	}
	return a.out(c.OutOrStdout(), out, func(w io.Writer) {
		fmt.Fprintf(w, "%s  %s\n", out.ID, store.OneLine(out.Title))
		if out.Originator != "" {
			fmt.Fprintf(w, "  originator: %s\n", out.Originator)
		}
		vis := "private"
		if out.Shared {
			vis = "shared"
		}
		fmt.Fprintf(w, "  status: %s (%s)\n", out.Status, vis)
		if out.Depot != "" {
			fmt.Fprintf(w, "  depot: %s\n", out.Depot)
		}
		if out.PageFrom != "" {
			fmt.Fprintf(w, "  page_from: %s\n", out.PageFrom)
		}
		fmt.Fprintf(w, "  url: %s\n", out.URL)
		if !out.ViewRunning {
			fmt.Fprintln(w, "  view: not running (yardr web start)")
		}
		fmt.Fprintf(w, "\nVersions (%d):\n", len(out.Versions))
		for _, v := range out.Versions {
			from := ""
			if v.Ref != "" {
				from = "  from " + v.Ref
			}
			head := fmt.Sprintf("  v%d  %s  %s  %s%s", v.Version, v.At.Local().Format("2006-01-02 15:04"), store.OneLine(v.Author), store.OneLine(v.Note), from)
			fmt.Fprintln(w, store.WithFiles(head, a.mailHome(), v.Files))
		}
		if len(out.Comments) > 0 {
			fmt.Fprintf(w, "\nComments (%d):\n", len(out.Comments))
			for _, m := range out.Comments {
				text := strings.ReplaceAll(store.NoteLetters(m.Text), "\n", "\n    ")
				fmt.Fprintf(w, "  #%d  %s  %s\n    %s\n", m.Seq, m.At.Local().Format("2006-01-02 15:04"), store.OneLine(m.Author), text)
			}
		}
	})
}

func (a *app) pageShareCmd(shared bool) *cobra.Command {
	use, short := "unshare <id>", "Make a shared page private again"
	if shared {
		use, short = "share <id>", "Share a page with the yard's users on their devices"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			b, err := st.SharePage(c.Context(), args[0], shared, a.who())
			if err != nil {
				return err
			}
			res := map[string]any{"id": b.ID, "shared": shared}
			if b.Originator != "" {
				res["originator"] = b.Originator
			}
			return a.out(c.OutOrStdout(), res, func(w io.Writer) {
				if shared {
					fmt.Fprintf(w, "page %s: shared with the yard's users on their devices\n", b.ID)
				} else if b.Originator != "" {
					fmt.Fprintf(w, "page %s: private to %s again\n", b.ID, b.Originator)
				} else {
					fmt.Fprintf(w, "page %s: private again\n", b.ID)
				}
			})
		},
	}
}

func (a *app) pageDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Erase a page and all its versions for good",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			if err := st.ErasePage(c.Context(), args[0], a.who()); err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), map[string]any{"id": args[0], "erased": true}, func(w io.Writer) {
				fmt.Fprintf(w, "page %s erased\n", args[0])
			})
		},
	}
}
