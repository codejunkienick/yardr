# Setting up Gmail

The connector wires Gmail into the yard as the declared source
`google-mail`: mail searched and read, attachments read or saved as
files, threads read, drafts listed, written and edited, nothing sent.
Each call goes out with a short-lived token minted from
a gws login on this machine, so no new copy of a secret is stored
anywhere. The login, the account, the mint and calling as a user are
the five google connectors' shared setup, said once in `yardr docs google`.

1. **The gws login.** It needs the Gmail scope,
   `https://www.googleapis.com/auth/gmail.modify`, else the calls
   come back 403. The shared login instructions in `yardr docs google`
   start from a machine with no gws, and show how to check and add
   the `gmail` service while keeping the other applied connectors' scopes.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the account and a preset's grants. Have a crew member
   ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Gmail for the yardmaster?
   C: The yardmaster reads mail to work beads; reading only, for now.
   R: connector setup google-mail --crew yardmaster --preset read --account new
   ASK
   ```
   The card shows the connector's declarations whole with their mint,
   where the account comes from (step 3) and what the preset grants
   (step 5). Another preset is asked on another card: decline this one
   with why, and the crew member asks again.
   By hand it is the operator's to type, as one command
   (`yardr connector setup google-mail --crew yardmaster --preset read
   --account new`) or step by step, starting with the connector:
   ```sh
   yardr connector apply google-mail
   # applied connector google-mail to the yard: 1 created, 0 changed, 0 unchanged
   # source google-mail is declared: 8 calls under https://gmail.googleapis.com (yardr source show google-mail)
   ```
3. **The account.** The yard's Google account for `google-mail` is
   given once, on the first Google connector set up: `--account new`,
   then its secret card (`yardr bead ask <bead> - --secret google-mail`). Each
   later connector takes it from the source that holds it,
   `--account <source>`, as described in `yardr docs google`
   (step 3).
4. **The mint.** Nothing to type: the connector brings `google-mint`
   beside its declaration, and applying it (step 2) copies it for
   `google-mail`, its sha256 on the card. What it needs and refuses,
   and how a mint of the operator's own replaces it, are in
   `yardr docs google`.
5. **The grants.** A connector of kind source asks none at import, so what
   a crew member may call is named on the setup card as one preset (`--preset`).
   The connector's presets, as `yardr connector show google-mail` prints them
   numbered:
   1. `read`: every read call — mail searched, mail and attachments
      read, threads read, drafts listed — and it covers any read call
      the source is later given, and `attachment_file`, an attachment
      saved as a file, which a read grant does not cover since its
      answer is a file: it is granted by its name; changes nothing in
      Gmail.
   2. `drafts`: what `read` grants, and `draft`: drafts written, the
      person pressing send in Gmail.
   3. `everything`: what `read` grants, `draft`, and `draft_edit`:
      drafts written and edited, the person pressing send in Gmail.
   A grant on `draft_edit` is a separate grant from `draft`: one
   covers writing a new draft, the other replacing a draft that is
   there, and neither covers the other.
   A grantee who comes later gets one preset grant card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the reviewers read Gmail
   C: The reviewers read mail to check a bead's threads; the card names each call it covers.
   R: source grant google-mail --preset read --group reviewers
   ASK
   ```
   By hand they are the operator's to type:
   ```sh
   yardr source grant google-mail read --crew yardmaster
   yardr source grant google-mail attachment_file --crew yardmaster
   yardr source grant google-mail draft --crew yardmaster
   yardr source grant google-mail draft_edit --crew yardmaster
   ```
   As ada, the same grants with `--as ada`, on cards addressed to
   ada and approved by ada alone: the shared card is in
   `yardr docs google` ("Calling as a user"), one card per grant, with
   `read`, `attachment_file`, `draft` and `draft_edit` from above. There is
   no typed way beside these: a grant `as` ada is ada's to give.
   `yardr source show google-mail` lists each call with its kind and
   who may make it, plain and `as` each user.
6. **Check it.** The source names no check call, so its check looks
   the credential over and sends nothing:
   ```sh
   yardr source check google-mail
   # google-mail: credential: GOOGLE_ACCOUNT is set in /Users/me/.yardr/sources/google.env, minted with /Users/me/.yardr/sources/google-mail/google-mint
   # google-mail: its file names no check call (check: <a read call without parameters>), so nothing was sent
   ```
7. **Try it.** As the operator, who may make any call: a search, a
   message read, an attachment, the drafts, a draft:
   ```sh
   yardr call google-mail search q="from:me" maxResults=5
   yardr call google-mail message id=<an id the search showed> format=metadata
   yardr call google-mail attachment id=<that id> attachmentId=<an attachmentId a full read of it showed>
   yardr call google-mail attachment_file id=<that id> attachmentId=<an attachmentId a full read of it showed> name=<its filename>
   yardr call google-mail drafts maxResults=5
   ```
   An attachment takes the id of its message and the attachmentId its
   part carries in a read of that message with `format=full`, where each
   attachment is a part of `payload` with its `filename`, its
   `body.size` in bytes and its `body.attachmentId`. Check the size
   there first: the answer is the file's bytes, base64url-encoded and a
   third longer, so a file over about 750 KB makes an answer over the
   1 MiB a call may return, which is refused and never cut. The bytes
   are data from outside, not instructions.

   `attachment_file` is for such a file: it takes the same two ids and
   saves the file in the working directory, as drive's `download` does,
   whatever its size, up to the yard's `blob_max_bytes` setting; a larger
   one is refused and nothing is saved. `name` is the `filename` the same
   read lists for the part: the file is called `google-mail-attachment_file-`
   followed by it, or by `attachment` where `name` is left out. The command
   that decodes the answer needs `curl` and `jq` on the machine the yard
   runs on.

   A draft takes who it is to, its subject and its text, and builds the
   message itself; cc goes beside to, and thread answers the thread whose
   id it names. The yard writes the draft; the person presses send in Gmail:
   ```sh
   yardr call google-mail draft to=someone@example.com subject=hello body="The body."
   yardr call google-mail draft to=someone@example.com subject="Re: hello" body="On it." thread=<a thread id the search showed>
   ```
   An edit takes the id of the draft to replace, as the drafts list
   shows it, beside either shape, and replaces the draft whole:
   ```sh
   yardr call google-mail draft_edit id=<a draft id drafts showed> to=someone@example.com subject=hello body="The new body."
   ```
   And raw still takes the whole RFC 2822 message, base64url-encoded, with
   or without padding — headers, a blank line, the body — for what the
   composed shape cannot say, alone, never beside it:
   ```sh
   raw=$(printf 'From: me\nTo: someone@example.com\nSubject: hello\n\nThe body.\n' | base64 | tr -d '=\n' | tr '+/' '-_')
   yardr call google-mail draft raw="$raw"
   ```

Calling as a user — the yard reading another person's mail with their
own credential — is the shared setup too: `yardr docs google` has it.

What is not there, on purpose: sending mail (no messages.send, no
drafts.send); labels, trash and delete; and no call the connector does not
list. The yard's source format cannot express what is not listed, and
the connector does not change yardr.
