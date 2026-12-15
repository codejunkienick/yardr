package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
)

// PagesList is /pages: published pages the acting user holds a boundary leg to,
// newest first. A view with no acting user lists none.
type PagesList struct {
	As    string          `json:"as,omitempty"`
	Pages []store.PageRow `json:"pages"`
	Head  uint64          `json:"head"`
}

func (p PagesList) Line() string {
	return countWords(len(p.Pages), "page", "pages") + ", newest first"
}

func (p PagesList) RowAge(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return age(time.Since(at))
}

// PageVersion is one published version of a page on /pages/<id>.
type PageVersion struct {
	Version int             `json:"version"`
	Seq     uint64          `json:"seq"`
	Author  string          `json:"author"`
	At      time.Time       `json:"at"`
	Note    string          `json:"note"`
	Ref     string          `json:"ref,omitempty"`
	Files   []store.BlobRef `json:"files"`
}

// PageComment is one comment note on /pages/<id>.
type PageComment struct {
	Seq    uint64    `json:"seq"`
	Author string    `json:"author"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
}

// PageViewer is /pages/<id>: the current version's files, the version history,
// comments, and the backlink to the bead that published it.
type PageViewer struct {
	As         string          `json:"as,omitempty"`
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Body       string          `json:"body,omitempty"`
	Originator string          `json:"originator,omitempty"`
	Status     string          `json:"status"`
	Shared     bool            `json:"shared"`
	Depot      string          `json:"depot,omitempty"`
	PageFrom   string          `json:"page_from,omitempty"`
	Version    int             `json:"version"`
	Current    *PageVersion    `json:"current,omitempty"`
	Versions   []PageVersion   `json:"versions"`
	Comments   []PageComment   `json:"comments"`
	Error      string          `json:"error,omitempty"`
	Head       uint64          `json:"head"`
	People     map[string]bool `json:"-"`
	Missing    map[string]bool `json:"-"`
	RunBase    string          `json:"-"`
}

func (p PageViewer) Self() string            { return "/pages/" + url.PathEscape(p.ID) }
func (p PageViewer) CommentID() string       { return domID("page-comment", p.ID) }
func (p PageViewer) Person(name string) bool { return p.People[name] }
func (p PageViewer) IsMissing(h string) bool { return p.Missing[h] }

// VersionsDesc returns the versions newest first for the viewer's version list.
func (p PageViewer) VersionsDesc() []PageVersion {
	out := slices.Clone(p.Versions)
	slices.Reverse(out)
	return out
}

// FileLabel is the display label for a version file: its framed title, file name,
// or kind and short hash.
func (p PageViewer) FileLabel(f store.BlobRef) string {
	if f.Framed != nil && f.Framed.Title != "" {
		return f.Framed.Title
	}
	if f.Name != "" {
		return f.Name
	}
	short := f.Hash
	if len(short) > 8 {
		short = short[:8]
	}
	return f.Kind() + " " + short
}

// FileSize formats a blob's byte count concisely.
func (p PageViewer) FileSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// KeptPageHandler answers a kept page at the address of its own that a yard
// connected to an edge has for it (a preview of kind page, internal/preview,
// which hands it what the edge carries): the current version's page at the
// address itself and version n's at v/<n>/, under the sandbox origin's policy,
// and anything else is 404. The edge lets in the account that owns the yard
// alone and forwards no identity, so no reading leg is asked for here
// (docs/web.md, "Published pages").
func KeptPageHandler(st store.API, home string, log *slog.Logger) preview.PageServer {
	if log == nil {
		log = slog.Default()
	}
	return func(w http.ResponseWriter, r *http.Request, page, rest string) {
		h := w.Header()
		scriptedHeaders(h)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex")
		version, ok := keptPageVersion(rest)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "a kept page is read-only", http.StatusMethodNotAllowed)
			return
		}
		ref, err := keptPageFile(r.Context(), st, page, version)
		var f *os.File
		if err == nil {
			f, err = os.Open(store.BlobPath(home, ref.Hash))
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Error("web: a kept page is not read", "page", page, "err", err)
			http.Error(w, "could not read the page", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		h.Set("Content-Type", ref.Type)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, f)
	}
}

// keptPageVersion reads the path past a page's address as the version it names:
// the current one, 0, for the address itself, n for v/<n>/, and nothing else.
func keptPageVersion(rest string) (int, bool) {
	if rest == "" {
		return 0, true
	}
	number, prefixed := strings.CutPrefix(rest, "v/")
	number, slashed := strings.CutSuffix(number, "/")
	n, err := strconv.Atoi(number)
	return n, prefixed && slashed && err == nil && n > 0 && strconv.Itoa(n) == number
}

// keptPageFile is the page version n of the kept page holds, 0 being the
// current one: the first of the version's files that is a page. Versions are
// numbered as /pages/<id> numbers them.
func keptPageFile(ctx context.Context, st store.API, page string, n int) (store.BlobRef, error) {
	notes, err := st.Notes(ctx, page)
	if err != nil {
		return store.BlobRef{}, err
	}
	versions := slices.DeleteFunc(notes, func(n store.Note) bool { return !store.IsPageVersion(n) })
	slices.SortStableFunc(versions, func(a, b store.Note) int { return cmp.Compare(a.Seq, b.Seq) })
	if n == 0 {
		n = len(versions)
	}
	if n >= 1 && n <= len(versions) {
		if i := slices.IndexFunc(versions[n-1].Files, store.BlobRef.IsPage); i >= 0 {
			return versions[n-1].Files[i], nil
		}
	}
	return store.BlobRef{}, fmt.Errorf("version %d of page %s: %w", n, page, store.ErrNotFound)
}

func (s *Server) blobPresent(ctx context.Context, as, hash string) (*store.BlobRef, error) {
	ref, err := s.st.NoteBlob(ctx, hash)
	if errors.Is(err, store.ErrNotFound) && as != "" {
		ref, err = s.st.KeptPageBlob(ctx, as, hash)
	}
	return ref, err
}

func (s *Server) filterPointerNotes(ctx context.Context, as string, notes []store.Note) ([]store.Note, error) {
	out := make([]store.Note, 0, len(notes))
	cache := map[string]bool{}
	for _, n := range notes {
		if n.Ref != "" {
			ok, seen := cache[n.Ref]
			if !seen {
				var err error
				if ok, err = s.st.KeptPageCanSee(ctx, as, n.Ref); err != nil {
					return nil, err
				}
				cache[n.Ref] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Server) handlePages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	head, err := s.st.Head(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	as := s.acting(ctx)
	rows, err := s.st.Pages(ctx, as)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := PagesList{As: as, Pages: rows, Head: head}
	s.respond(w, r, Page{Template: "pages", Kind: "list", Title: "Pages", Data: d, head: head, stream: "seq", live: liveStage})
}

func (s *Server) pageViewer(ctx context.Context, id, hostport string) (*PageViewer, error) {
	as := s.acting(ctx)
	if as == "" {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	head, err := s.st.Head(ctx)
	if err != nil {
		return nil, err
	}
	if ok, err := s.st.KeptPageCanSee(ctx, as, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	b, err := s.st.GetBead(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Type != store.TypePage {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	notes, err := s.st.Notes(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(notes, func(a, b store.Note) int { return cmp.Compare(a.Seq, b.Seq) })
	users, err := s.st.Users(ctx)
	if err != nil {
		return nil, err
	}
	people := make(map[string]bool, len(users))
	for _, u := range users {
		people[u.Name] = true
	}
	d := &PageViewer{
		As: as, ID: b.ID, Title: b.Title, Body: store.NoteLetters(b.Body),
		Originator: b.Originator, Status: b.Status,
		Shared:   slices.Contains(b.Labels, store.LabelPageShared),
		Versions: []PageVersion{}, Comments: []PageComment{},
		Head: head, People: people, RunBase: s.runBase(ctx, hostport),
	}
	if b.Depot != nil {
		d.Depot = *b.Depot
	}
	d.PageFrom, _ = b.Metadata[store.MetaPageFrom].(string)
	for _, n := range notes {
		switch {
		case store.IsPageVersion(n):
			v := PageVersion{
				Version: len(d.Versions) + 1, Seq: n.Seq, Author: n.Author, At: n.At,
				Note: store.NoteLetters(n.Text), Ref: n.Ref, Files: n.Files,
			}
			for _, f := range n.Files {
				if _, err := s.blobPresent(ctx, as, f.Hash); err != nil {
					if !errors.Is(err, store.ErrNotFound) {
						return nil, err
					}
					if d.Missing == nil {
						d.Missing = map[string]bool{}
					}
					d.Missing[f.Hash] = true
				}
			}
			d.Versions = append(d.Versions, v)
		case (n.Kind == "" || n.Kind == store.NoteNote) && len(n.Files) == 0:
			d.Comments = append(d.Comments, PageComment{
				Seq: n.Seq, Author: n.Author, At: n.At, Text: store.NoteLetters(n.Text),
			})
		}
	}
	d.Version = len(d.Versions)
	if len(d.Versions) > 0 {
		cur := d.Versions[len(d.Versions)-1]
		d.Current = &cur
	}
	return d, nil
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	d, err := s.pageViewer(r.Context(), r.PathValue("id"), r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondPage(w, r, d)
}

func (s *Server) respondPage(w http.ResponseWriter, r *http.Request, d *PageViewer) {
	s.respond(w, r, Page{Template: "page", Kind: "bead", Title: d.Title, Data: d, head: d.Head,
		stream: "seq", live: liveStage, self: d.Self()})
}

func (s *Server) handlePagePost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes comments only from its own pages: the request's origin is "+quoted(origin)+", not this view's",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	as := s.acting(ctx)
	id := r.PathValue("id")
	if as == "" {
		s.fail(w, r, fmt.Errorf("page %s: %w", id, store.ErrNotFound))
		return
	}
	if ok, err := s.st.KeptPageCanSee(ctx, as, id); err != nil {
		s.fail(w, r, err)
		return
	} else if !ok {
		s.fail(w, r, fmt.Errorf("page %s: %w", id, store.ErrNotFound))
		return
	}
	b, err := s.st.GetBead(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Type != store.TypePage {
		s.fail(w, r, fmt.Errorf("page %s: %w", id, store.ErrNotFound))
		return
	}
	comment := strings.TrimSpace(r.PostFormValue("comment"))
	if comment == "" {
		d, err := s.pageViewer(ctx, b.ID, r.Host)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Error = "write a comment before sending"
		s.respondPage(w, r, d)
		return
	}
	if err := s.st.AddNote(ctx, b.ID, comment, as); err != nil {
		d, verr := s.pageViewer(ctx, b.ID, r.Host)
		if verr != nil {
			s.fail(w, r, verr)
			return
		}
		d.Error = err.Error()
		s.respondPage(w, r, d)
		return
	}
	redirect(w, r, "/pages/"+url.PathEscape(b.ID))
}
