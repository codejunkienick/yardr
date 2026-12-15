package rpc

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"

	"yardr.dev/yardr/internal/store"
)

// userBlob serves a blob as the web view serves it to the caller: a note's
// file and a kept hook delivery's to any device, a mail's file to a device of
// its sender or recipient, and a page's file to a leg-holder. A note's file at
// its stable address is userNoteBlob's below. Anything else is 404, except a
// file the caller's own user put within BlobGrace that no mail or note names
// yet (unclaimedPut): a device puts before it sends, so its own upload stays
// readable to it until its mail goes; no other user is served that upload.
func (u *UserServer) userBlob(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	ctx, c := r.Context(), callerOf(r)
	_, noteErr := u.st.NoteBlob(ctx, hash)
	_, hookErr := u.st.DeliveryBlob(ctx, hash)
	_, mailErr := u.st.MailBlob(ctx, c.User, hash)
	_, pageErr := u.pageBlob(ctx, c.User, hash)
	switch {
	case noteErr == nil || hookErr == nil || mailErr == nil || pageErr == nil || u.unclaimedPut(ctx, c.User, hash):
		u.api.blob(w, r)
	case !errors.Is(noteErr, store.ErrNotFound):
		u.blobErr(w, r, noteErr)
	case !errors.Is(hookErr, store.ErrNotFound):
		u.blobErr(w, r, hookErr)
	case !errors.Is(mailErr, store.ErrNotFound):
		u.blobErr(w, r, mailErr)
	case !errors.Is(pageErr, store.ErrNotFound):
		u.blobErr(w, r, pageErr)
	default:
		http.Error(w, noteErr.Error(), http.StatusNotFound)
	}
}

// blobErr answers a blob the yard cannot read for its own file failing: a
// device that is no operator's is told that it failed and not on which file
// (callHeld), as for a call, and the full words are logged for the operator.
// Any other error is answered as it is.
func (u *UserServer) blobErr(w http.ResponseWriter, r *http.Request, err error) {
	var op *store.OperationalError
	if u.withholds(r.Context()) && errors.As(err, &op) {
		u.log.Warn("a file a device asked for could not be read", "err", err)
		http.Error(w, callHeld, http.StatusInternalServerError)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// unclaimedPut reports whether hash is a blob user's device put within
// BlobGrace that no mail or note names yet: one whose mail or note is on
// its way, as pruneBlobs keeps it. BlobPutBy checks the hash before it is
// used as a path. On every route the putter may read its own upload during
// the grace period: it already holds the bytes it put.
func (u *UserServer) unclaimedPut(ctx context.Context, user, hash string) bool {
	by, err := u.st.BlobPutBy(ctx, hash)
	if err != nil || by == "" || by != user {
		return false
	}
	st, err := os.Stat(u.st.BlobPath(hash))
	if err != nil || st.ModTime().Before(u.now().Add(-store.BlobGrace)) {
		return false
	}
	mailed, err := u.st.BlobMailed(ctx, hash)
	return err == nil && !mailed
}

// userNoteBlob serves a note's file at its stable address
// (/user/blobs/note/<seq>/<n>) to any device, as userBlob serves a
// note's file by hash: the note's current bytes for that file number,
// so a link a device keeps shows the page after a replace. A seq or
// number that does not parse, a seq no note has and an n the note has
// no file at answer as a missing blob.
func (u *UserServer) userNoteBlob(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		http.Error(w, "no such blob", http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.Error(w, "no such blob", http.StatusNotFound)
		return
	}
	ref, err := u.st.NoteFileBlob(r.Context(), seq, n)
	if errors.Is(err, store.ErrNotFound) {
		ref, err = u.pageNoteBlob(r.Context(), callerOf(r).User, seq, n)
	}
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		u.blobErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ref.Type)
	w.Header().Set("ETag", `"`+ref.Hash+`"`)
	http.ServeFile(w, r, u.st.BlobPath(ref.Hash))
}
