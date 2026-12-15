# Setting up Shared Drives

The connector wires Shared Drives into the yard as the declared source
`google-drive-shared`: the Shared Drives the account belongs to listed,
the files of one named Shared Drive listed, one file's metadata read,
and a stored file's bytes downloaded into the working directory; nothing
changed. Each call goes out with a short-lived token minted from a gws
login on this machine only (there is no hosted mint, since the relay's
`drive.file` scope does not reach Shared Drives), so no new copy of a
secret is stored anywhere. The login, the account, the mint and calling
as a user are the six google connectors' shared setup, said once in
`yardr docs google`.

1. **The gws login.** It needs the Drive scope,
   `https://www.googleapis.com/auth/drive`, else the calls come back
   403. The shared login instructions in `yardr docs google` start
   from a machine with no gws, and show how to check and add the
   `drive` service while keeping the other applied connectors' scopes.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the account and the preset's grants. Have a crew member
   ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Shared Drives for the yardmaster?
   C: The yardmaster lists Shared Drives and reads their files to work beads.
   R: connector setup google-drive-shared --crew yardmaster --preset read --account new
   ASK
   ```
   The card shows the connector's declaration whole with its mint,
   where the account comes from (step 3) and what the preset grants
   (step 5).
   By hand it is the operator's to type, as one command
   (`yardr connector setup google-drive-shared --crew yardmaster --preset read
   --account new`) or step by step, starting with the connector:
   ```sh
   yardr connector apply google-drive-shared
   # applied connector google-drive-shared to the yard: 1 created, 0 changed, 0 unchanged
   # source google-drive-shared is declared: 4 calls under https://www.googleapis.com (yardr source show google-drive-shared)
   ```
3. **The account.** The yard's Google account for `google-drive-shared` is
   given once, on the first Google connector set up: `--account new`,
   then its secret card (`yardr bead ask <bead> - --secret google-drive-shared`).
   Each later connector takes it from the source that holds it,
   `--account <source>`, as described in `yardr docs google`
   (step 3). By hand, point the source at the shared env file:
   ```sh
   yardr source set google-drive-shared env_file=~/.yardr/sources/google.env
   ```
4. **The mint.** Nothing to type: the connector brings `google-mint`
   beside its declaration, and applying it (step 2) copies it for
   `google-drive-shared`, its sha256 on the card. What it needs and
   refuses, and how a mint of the operator's own replaces it, are in
   `yardr docs google`.
5. **The grants.** A connector of kind source asks none at import, so what
   a crew member may call is named on the setup card as its one preset
   (`--preset read`). As `yardr connector show google-drive-shared` prints
   it:
   1. `read`: every read call — `drives`, `files` and `file` — and it
      covers any read call the source is later given, and `download`, a
      stored file's bytes downloaded, which a read grant does not cover
      since its answer is a file: it is granted by its name; changes
      nothing.

   `files` requires a `driveId` and lists one Shared Drive alone, never
   My Drive. `file` and `download`, however, read any file the account
   can open, by its id, a Shared Drive's or not: Drive gives no way to
   bound a by-id read to one corpus.

   A grantee who comes later gets one preset grant card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the reviewers read Shared Drives
   C: The reviewers list and read Shared Drive files to check a bead's work; the card names each call it covers.
   R: source grant google-drive-shared --preset read --group reviewers
   ASK
   ```
   By hand they are the operator's to type:
   ```sh
   yardr source grant google-drive-shared read --crew <name>
   yardr source grant google-drive-shared download --crew <name>
   ```
   As ada, the same grants with `--as ada`, on cards addressed to
   ada and approved by ada alone: the shared card is in
   `yardr docs google` ("Calling as a user"), one card per grant, with
   `read` and `download` from above. There is no typed way beside these:
   a grant `as` ada is ada's to give.
   `yardr source show google-drive-shared` lists each call with its kind
   and who may make it, plain and `as` each user.
6. **Check it.** The source's check call lists the Shared Drives the
   account belongs to, minted and live:
   ```sh
   yardr source check google-drive-shared
   # google-drive-shared: credential: GOOGLE_ACCOUNT is set in ~/.yardr/sources/google.env, minted, good until 16:59
   # google-drive-shared: check call drives (GET /drive/v3/drives): 200 in 412ms, 14 bytes
   ```
7. **Try it.** As the operator, who may make any call: list the Shared
   Drives the account belongs to, list the files of one drive by its id
   (with optional `q` to narrow them), read one file's metadata, and
   download a stored file's bytes into the working directory:
   ```sh
   yardr call google-drive-shared drives
   yardr call google-drive-shared files driveId=<id>
   yardr call google-drive-shared download id=<id>
   ```
   `file` reads one file's metadata (`yardr call google-drive-shared file
   id=<id>`), including the `driveId` it lives in where it is in a Shared
   Drive. A Google Doc, Sheet or Slides file has no stored bytes to
   download, and Drive refuses `download` on it.

Calling as a user — the yard reading another person's Shared Drives with
their own credential — is the shared setup too: `yardr docs google` has
it.

What is not there, on purpose: any change to a Shared Drive or its files
(no create, upload, copy, rename, move, share, trash or delete);
exporting a Google Doc, Sheet or Slides file; paging past the first page
(`pageToken` is not declared); the hosted mint (`mint_scopes` is not
declared, since the relay's `drive.file` scope does not reach Shared
Drives); and no call the connector does not list. The yard's source
format cannot express what is not listed, and the connector does not
change yardr.
