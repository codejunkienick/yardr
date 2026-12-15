# Setting up Drive

The connector wires Drive into the yard as the declared source
`google-drive`: files listed, read and shared with one address, a
file copied whole under a new name, renamed or moved to another folder,
folders made, empty Docs and Slides made for the google-docs
connector's sources to fill, a file's comments listed and replied to,
a local file's bytes uploaded into an empty file made for it, a stored
file's bytes downloaded into the working directory, and a Doc, Sheet
or Slides file exported to another format there.
Each call goes out with a short-lived token minted
from a gws login on this machine, so no new copy of a secret is
stored anywhere. The login, the
account, the mint and calling as a user are the five google connectors'
shared setup, said once in `yardr docs google`.

1. **The gws login.** It needs the Drive scope,
   `https://www.googleapis.com/auth/drive`, else the calls come back
   403. The shared login instructions in `yardr docs google` start
   from a machine with no gws, and show how to check and add the
   `drive` service while keeping the other applied connectors' scopes.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the account and a preset's grants. Have a crew member
   ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Drive for the yardmaster?
   C: The yardmaster lists and reads Drive files to work beads.
   R: connector setup google-drive --crew yardmaster --preset read --account new
   ASK
   ```
   The card shows the connector's declarations whole with their mint,
   where the account comes from (step 3) and what the preset grants
   (step 5). Another preset is asked on another card: decline this one
   with why, and the crew member asks again.
   By hand it is the operator's to type, as one command
   (`yardr connector setup google-drive --crew yardmaster --preset read
   --account new`) or step by step, starting with the connector:
   ```sh
   yardr connector apply google-drive
   # applied connector google-drive to the yard: 1 created, 0 changed, 0 unchanged
   # source google-drive is declared: 15 calls under https://www.googleapis.com (yardr source show google-drive)
   ```
3. **The account.** The yard's Google account for `google-drive` is
   given once, on the first Google connector set up: `--account new`,
   then its secret card (`yardr bead ask <bead> - --secret google-drive`). Each
   later connector takes it from the source that holds it,
   `--account <source>`, as described in `yardr docs google`
   (step 3).
4. **The mint.** Nothing to type: the connector brings `google-mint`
   beside its declaration, and applying it (step 2) copies it for
   `google-drive`, its sha256 on the card. What it needs and refuses,
   and how a mint of the operator's own replaces it, are in
   `yardr docs google`.
5. **The grants.** A connector of kind source asks none at import, so what
   a crew member may call is named on the setup card as one preset (`--preset`).
   The connector's presets, as `yardr connector show google-drive` prints them
   numbered:
   1. `read`: every read call — files and comments listed and read —
      and it covers any read call the source is later given, and
      `download` and `export`, files' bytes downloaded and Docs, Sheets
      and Slides files exported, which a read grant does not cover since
      the answer of each is a file: each is granted by its name; changes
      nothing.
   2. `make`: what `read` grants, `folder`, `doc`, `slides`, `blank`,
      `upload` and `reply`: folders made, empty Docs and Slides made
      for the google-docs connector's sources to fill, empty files made
      and filled by an upload, replies in a file's comments; shares
      nothing.
   3. `everything`: what `read` grants, `folder`, `doc`, `slides`,
      `blank`, `upload`, `copy`, `rename`, `move`, `share` and `reply`:
      what `make` grants, copies of a whole file, files renamed and
      moved, and shares of one file with any address.
   An upload replaces the content of any file the grant reaches:
   through the relay (drive.file) only the yard's own files, and with
   a gws login every file in the drive; Drive keeps the earlier
   revisions. `make` and `everything` both grant it.
   A grantee who comes later gets one preset grant card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the reviewers read Drive
   C: The reviewers list and read Drive files to check a bead's work; the card names each call it covers.
   R: source grant google-drive --preset read --group reviewers
   ASK
   ```
   By hand they are the operator's to type:
   ```sh
   yardr source grant google-drive read --crew yardmaster
   yardr source grant google-drive download --crew yardmaster
   yardr source grant google-drive export --crew yardmaster
   yardr source grant google-drive folder --crew yardmaster
   yardr source grant google-drive doc --crew yardmaster
   yardr source grant google-drive slides --crew yardmaster
   yardr source grant google-drive blank --crew yardmaster
   yardr source grant google-drive upload --crew yardmaster
   yardr source grant google-drive copy --crew yardmaster
   yardr source grant google-drive rename --crew yardmaster
   yardr source grant google-drive move --crew yardmaster
   yardr source grant google-drive share --crew yardmaster
   yardr source grant google-drive reply --crew yardmaster
   ```
   A copy clones a whole file, text and formatting, which is more
   than making an empty one, so `copy` is in the `everything` preset
   alone: `make` makes empty files and copies none. To give a crew
   member copies without shares, grant `copy` by name, as above.
   A rename and a move change a file that exists, so `rename` and
   `move` are in the `everything` preset alone too: `make` renames and
   moves none. A rename changes a file's name for everyone who has it.
   A move deletes nothing, but it changes who can see the file where the
   two folders are shared differently: the file takes the sharing of the
   folder it enters, in place of the folder it leaves. Neither reaches a
   file in a Shared Drive.
   Sharing sends yard content to a person outside it, so `share` is
   granted by the `everything` preset alone, which the operator may
   give or withhold: without it a crew member shares nothing. The
   grant alone allows any address. The
   yardmaster's habit, not a mechanism, is to ask on a card before
   each share to a new address, naming the file and the address, and
   to leave `notify` out for quiet sharing, or pass `notify=true` when
   the person expects mail.
   As ada, the same grants with `--as ada`, on cards addressed to
   ada and approved by ada alone: the shared card is in
   `yardr docs google` ("Calling as a user"), one card per grant, with
   `read`, `download`, `export`, `folder`, `doc`, `slides`, `blank`,
   `upload`, `copy`, `rename`, `move`, `share` and `reply` from above.
   There is no typed way beside these: a grant `as` ada is ada's to
   give.
   `yardr source show google-drive` lists each call with its kind
   and who may make it, plain and `as` each user.
6. **Check it.** The drive source's check call lists the drive's
   files, minted and live:
   ```sh
   yardr source check google-drive
   # google-drive: credential: GOOGLE_ACCOUNT is set in /Users/me/.yardr/sources/google.env, minted, good until 16:59
   # google-drive: check call files (GET /drive/v3/files): 200 in 412ms, 1834 bytes
   ```
7. **Try it.** As the operator, who may make any call: a folder with
   an empty doc in it, which the google-docs connector's sources then
   fill:
   ```sh
   yardr call google-drive folder name="notes" parent=<a folder id>
   yardr call google-drive doc name="lunch" parent=<the folder's id>
   ```
   Or a copy of a file that is there, formatting and all; a copied Doc
   is one whose text the google-docs source can then replace. `parent`
   puts the copy in a folder; without it the copy inherits any
   discoverable parent of the source file, as Drive's copy method
   specifies:
   ```sh
   yardr call google-drive copy id=<a file id> name="lunch, again"
   ```
   Or a file renamed, and moved from one folder to another. A move
   names the folder the file is in, one of the `parents` that `file`
   tells, and the folder it goes to. Drive refuses a `from` that names no
   file, but it ignores a folder the file is not in, and the file goes to
   `to` all the same, so read `file` first:
   ```sh
   yardr call google-drive rename id=<a file id> name="lunch, final"
   yardr call google-drive file id=<a file id>
   yardr call google-drive move id=<a file id> from=<the folder it is in> to=<the folder it goes to>
   ```
   And a share, which is for real: the address sees the file, quiet by
   default unless `notify=true`:
   ```sh
   yardr call google-drive share fileId=<the file's id> email=<an address> role=reader
   ```
   And a file's comments, listed with their replies: resolved and
   open alike, each told by its own `resolved` flag, since Drive
   has no resolved filter:
   ```sh
   yardr call google-drive comments fileId=<the file's id>
   yardr call google-drive reply fileId=<the file's id> commentId=<a comment's id> content="Done."
   yardr call google-drive reply fileId=<the file's id> commentId=<a comment's id> content="Fixed." action=resolve
   ```
   The last reply closes the thread with it; without `action`
   the reply only answers.
   And a file's bytes, up and down. An upload is two calls: `blank`
   makes an empty file with a name in a folder, and `upload` puts a
   local file of 5 MB at most into it, replacing whatever it held.
   `download` writes a stored file's bytes into the working directory;
   a Google Doc, Sheet or Slides file has none to download, and Drive
   refuses it:
   ```sh
   yardr call google-drive blank name="report.pdf" parent=<a folder id>
   yardr call google-drive upload id=<the new file's id> file=report.pdf
   yardr call google-drive download id=<a file id>
   ```
   An export is what takes a Google Doc, Sheet or Slides file out: it
   writes the file in another format into the working directory, the
   way a download does, and Drive caps an export at 10 MB:
   ```sh
   yardr call google-drive export id=<doc id> mimeType=application/pdf
   ```
   `mimeType` is one of the seven formats the call lists, and Drive
   refuses a pairing its file's type has no export to: `application/pdf`
   takes a Doc, a Sheet or a Slides file; the Office formats a Doc
   (`application/vnd.openxmlformats-officedocument.wordprocessingml.document`),
   a Sheet (`...spreadsheetml.sheet`) or a Slides file
   (`...presentationml.presentation`); `text/csv` a Sheet, its first
   tab alone; `text/plain` a Doc or a Slides file; `text/markdown` a Doc.

Calling as a user — the yard reading another person's drive with
their own credential — is the shared setup too: `yardr docs google`
has it.

What is not there, on purpose: deleting and trash; updating a file in
place but by an upload, a rename or a move; copying folders (a copy is
of one file); multipart and resumable uploads, and so files over 5 MB;
setting an uploaded file's type; exporting to a format the `export`
call does not list; paging past the first page; writer or owner
shares, domain or anyone-with-link shares, and unsharing; new
top-level anchored comments (anchors are fragile), deleting comments
or replies, reopening, and hearing comments as events; and no call the
connector does not list. The yard's source format cannot express what
is not listed, and the connector does not change yardr.
