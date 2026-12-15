# Google in the yard

Six connectors wire Google in, grouped by what a person turns on: each
is applied alone, and a yard takes only the Google access it needs.

| connector | wires in | the login's services |
|---|---|---|
| `google-mail` | Gmail read, drafts listed, written and edited, never sent (`google-mail`) | `gmail` |
| `google-drive` | Drive files and folders, shared with one address, copied whole, renamed and moved, the empty Docs and Slides the Docs connector fills, Docs, Sheets and Slides files exported to other formats, comments read and replied to, and files uploaded and downloaded (`google-drive`) | `drive` |
| `google-drive-shared` | Shared Drives listed, one Shared Drive's files listed, read and downloaded; changes nothing; minted by gws login only (`google-drive-shared`) | `drive` |
| `google-docs` | Docs read, appended to, replaced in place, given a picture, and laid out with a table and styled text, Slides read and appended to (`google-docs`, `google-slides`) | `docs,slides` |
| `google-calendar` | Events listed, read, created and edited without invitations, calendars listed (`google-calendar`) | `calendar` |
| `google-sheets` | Spreadsheets' tabs and values read, rows appended after a range's table, and a range's values overwritten (`google-sheets`) | `sheets` |

The `google-chat` connector is not one of them. It hears and answers a Chat
app, which acts as itself with the key of its own service account, so it
shares no gws login with these six, and nothing on this page sets it up
([integrations.md](integrations.md#google-chat-where-it-differs)).

Each connector's own steps are its setup notes (`yardr connector show
google-mail`, `yardr connector show google-drive`, `yardr connector show
google-drive-shared`, `yardr connector show google-docs`, `yardr connector
show google-calendar` and `yardr connector show google-sheets`): the
connector itself (step 2), its grants (step 5), and the operator trying
what they set up (steps 6 and 7). This page has what the six share: the
gws login every call mints from (step 1), the account (step 3), the mint
(step 4), and calling as a user. The steps
use `ada` for a second person, `mckean` for the operator's user name
and `yardmaster` for the crew member; replace each with this yard's
where they differ.

Two identities can call. The yard's own account answers the plain
calls, `yardr call google-mail search …`, made with the credential
the yard holds for each source. A person's own account answers the
calls made as them, `yardr call google-mail search --as ada …`, made
with the credential in their user file. The steps below set the
yard's account up first, then one person's, ada's; the operator's own
is a second person of the same shape, with an address of its own: an
address belongs to one holder, so the yard's address is never also a
person's (step 3).

Everything a crew member asks for — a user added, a connector's whole
setup, a grant plain or `as` — is a card, answered in
footplate or in `yardr chat` (`ctrl+o`). Setting a connector up is one
run card per connector: the apply, the account and the grants together
(`connector setup`), the address given once, then taken. The
sign-in itself (step 1) happens on the yard's machine with gws, or
at the edge's Google connection on a hosted yard. The operator tries
what they set up in the yard's terminal (steps 6 and 7). The mint (step 4)
comes with the connector.

## Step 0. The person is a user

Nothing can be asked of ada or granted as her until she is a user of
the yard: both refuse a name it has not. Have a crew member ask for
it, and approve its card:

```sh
yardr bead ask <bead> - <<'ASK'
Q: Add ada as a user of the yard
C: Ada's Google account is set up next; the yard needs her as a user first.
R: user add ada
ASK
```

The card is the operator's to approve (`yardr bead answer <bead>
<ask> --approve`, or the card's button in footplate). By hand it is
one command:

```sh
yardr user add ada
```

The yard's own account needs no user; the operator needs one only
to be called as (step 3).

## Step 1. The gws login

Sign in with `gws auth login` on the yard's machine, or connect Google
at the edge on a hosted yard. On a hosted yard, open the edge's Google
connection page (`https://<edge>/connectors/google`) and sign in there;
the hosted mint reads that connection. The connector's setup card takes
that sign-in (`--sign-in yardr`) where the yard is connected to an edge.

The six connectors are optional: a yard without Google needs none of
this. The local steps below start from a yard machine with no gws.
Run them as the user whose home the yard's server runs under.

Install gws first, from its install page
([github.com/googleworkspace/cli](https://github.com/googleworkspace/cli)).
gws is a community project: its own README says it is not an officially
supported Google product. Google supports its own Workspace CLI,
[gwscli](https://developers.google.com/workspace/guides/workspace-cli),
which yardr does not use. gws keeps working, and is what the google
connectors' mint and installer run today. gws comes as a release binary
for Linux or macOS, and on macOS from Homebrew too:

```sh
brew install googleworkspace-cli
```

(`npm install -g @googleworkspace/cli` fetches the same release.)
Whatever way gws came by, it answers from PATH. A yard with a google
connector applied names a missing gws itself, in `yardr doctor` and on the
connector's setup card, and `yardr connector install <connector>` installs it, in a
terminal or on a run card the operator approves. That runs the connector's
`install-gws`: `brew install googleworkspace-cli` on macOS where Homebrew is
there, else `npm install -g @googleworkspace/cli`. Where npm refuses to write its
global directory (the system's, on a hosted yard, which the yard's user cannot
write), it installs again under that user's home, with `--prefix ~/.local`, and
gws lands at `~/.local/bin/gws`. Each connector names that place in its
`needs` (`any: [~/.local/bin/gws]`), so doctor, the setup card and the install
card find a gws there even where the PATH of the yard's server lacks that
directory, and `google-mint` looks there too. The gws you run yourself, to sign
in, still has to answer from your shell's PATH. Check that gws answers:

```sh
command -v gws
gws --version
```

Then configure the GCP project and OAuth client once, on the machine
that signs in, for its default gws config. `gws auth setup` needs the gcloud CLI installed and
logged in with `gcloud auth login` (Application Default Credentials from
`gcloud auth application-default login` do not authenticate gcloud's own
commands). It uses gcloud's current project by default; pass
`--project <id>` to choose another:

```sh
gws auth setup
```

Without gcloud it refuses outright. It walks through enabling the Gmail,
Drive, Docs, Slides, Calendar and Sheets APIs the six connectors call, configuring
the OAuth consent screen and client, and writes the client to
`~/.config/gws/client_secret.json`.

The sign-in opens a browser on the machine that runs it and waits
there. On the yard's machine:

```sh
gws auth login -s gmail,drive,docs,slides,calendar,sheets
gws auth status
```

`gws auth status`'s `user` is the account's address, which step 3
sets as `GOOGLE_ACCOUNT`. Its `scopes` must hold the scopes the
connectors call with — `https://www.googleapis.com/auth/gmail.modify`
for mail, `https://www.googleapis.com/auth/drive` for drive,
`https://www.googleapis.com/auth/documents` and
`https://www.googleapis.com/auth/presentations` for docs,
`https://www.googleapis.com/auth/calendar` for calendar, and
`https://www.googleapis.com/auth/spreadsheets` for sheets — else the
calls come back 403. When a connector is added, log in again with every
service the yard wants, so nothing set up is lost. A yard with one
connector logs in with that connector's services alone (the table above);
adding a connector later means logging in again with the services
added. Google's token narrows by this grant, not by call, so the login's scopes are the yard's
whole Google access.

For a second account, keep its own gws login on the yard's machine in
`~/.config/gws-accounts/<account>`, with `<account>` the account's address:

```sh
GOOGLE_WORKSPACE_CLI_CONFIG_DIR="$HOME/.config/gws-accounts/<account>" gws auth login -s gmail,drive,docs,slides,calendar,sheets
```

The mint tries the default login first, then that account's directory.
On a local yard where the person has no shell, the operator runs the login
for an account the yard holds. On a hosted yard, the person uses the edge's
Google connection.

## Step 3. The account

`GOOGLE_ACCOUNT` is bound: each address belongs to one holder across
the whole yard, the yard (on any Google source) or one person, and no
other holder may be given it or call with it. A giving that names an
address another holder has is refused, naming the holder, the source
that holds it and the giving that frees it, and a call made as a
person whose file names another holder's address is refused the same
way, a file edited by hand included. Give each holder an address of
their own.

The yard's own first: one card per connector. The first connector's card
leaves the account to a secret card after it (`--account new`): a crew
member asks for `GOOGLE_ACCOUNT`, the address step 1 showed, and the
operator gives it where the field shows dots, into that connector's first
source's own file (`~/.yardr/sources/google-mail.env`), which the yard
chooses and records, so no `env_file` is set by anyone. Every connector
after takes it from the source that holds it (`--account google-mail`), and
its sources are pointed at that file, which `yardr source show` says: the
address is given once, then taken. Run only the cards for the connectors
the yard uses:

```sh
yardr bead ask <bead> - <<'ASK'
Q: Set up Gmail for the crew?
C: The address step 1 showed is given on the secret card that follows.
R: connector setup google-mail --crew <name> --preset read --account new
ASK
yardr bead ask <bead> - --secret google-mail <<'ASK'
Q: The yard's Google address
C: The address step 1 showed: the address alone, no token.
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Drive for the crew?
C: It takes the address google-mail holds.
R: connector setup google-drive --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Shared Drives for the crew?
C: It takes the address google-mail holds.
R: connector setup google-drive-shared --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Docs and Slides for the crew?
C: It takes the address google-mail holds.
R: connector setup google-docs --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Calendar for the crew?
C: It takes the address google-mail holds.
R: connector setup google-calendar --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Sheets for the crew?
C: It takes the address google-mail holds.
R: connector setup google-sheets --crew <name> --preset read --account google-mail
ASK
```

Each names the grantee and the preset, as `yardr connector show` prints
them, which each connector's own step 5 says; another preset is asked on
another card. A card that takes the account names the source and its file,
and is refused where that file holds no address, or where it is a person's
own file. For google-docs, whose two sources share the one account, both
sources point at the one file.

Each card asks for `GOOGLE_ACCOUNT` and never for `GOOGLE_TOKEN`,
which is minted per call, never given.

By hand the seven sources share one file instead of one per connector. The
address is no secret, so it is typed as usual; the file still goes
0600, as every env file. A new file takes its mode from the
shell's umask, so narrow it first. Each command below is one thing
to type, in a block of its own.

```sh
umask 077
```

```sh
printf 'GOOGLE_ACCOUNT=%s\n' '<the address step 1 showed>' > ~/.yardr/sources/google.env
```

```sh
chmod 600 ~/.yardr/sources/google.env
```

```sh
for s in google-mail google-drive google-drive-shared google-docs google-slides google-calendar google-sheets; do yardr source set $s env_file=~/.yardr/sources/google.env; done
```

Run only the sources of the connectors the yard uses. Either way the
file gains no second name, and a file already holding
`GOOGLE_ACCOUNT` alone needs nothing more given or set again.

A person's is one card however many sources: one line in
`~/.yardr/users/ada.env` serves every applied connector's sources. It is
asked of ada, or of the operator for her, and no `env_file` is set,
since a call `as ada` reads her file by her record. The card names
`google-mail`; with another connector alone applied it names that connector's
source instead:

```sh
yardr bead ask <bead> - --secret google-mail --as ada <<'ASK'
Your Google account for your mail
The address of the login step 1 made for you: the address alone, no token.
The yard reads your Gmail as you once you grant it (step 5).
ASK
```

This is `--as`, not `--for-user`: that asks for the address in a
source that tells people, and this for the credential a call made
as them reads. By hand it is typed unseen:

```sh
yardr source key google-mail --as ada
# ada gave GOOGLE_ACCOUNT · it is set in ~/.yardr/users/ada.env · yardr source check google-mail --as ada
```

The operator called as needs an address of his own: once he is a
user (step 0), the same card with `--as mckean` gives his second
address into `~/.yardr/users/mckean.env`, with its own login under
step 1's directory for that address. The yard's address cannot be
given again as his — it is the yard's already, and the giving is
refused — so calls as him take a second Google account, or are not
set up at all: with only the yard's address, drop the `--as` card
and make the plain calls.

```sh
yardr bead ask <bead> - --secret google-mail --as mckean <<'ASK'
Your Google account, to be called as
Your second address, not the yard's: the address alone, no token.
Kept apart from the yard's own: one address for its calls, one for calls as you.
ASK
```

`yardr source show google-mail` says of each user whether their
names are set (`credential as ada: …`), and `yardr user show ada`
names the sources holding a credential of hers — never a value.

## Step 4. The mint

Nothing to install or set: each Google connector brings `google-mint`,
the command that turns a login into a token per call, beside its
declarations (`credential.mint_command: [google-mint]`). Applying
the connector copies it to `~/.yardr/sources/<source>/google-mint`, mode
0700, for each of its sources, and the apply card names it with its
sha256 on the source's credential and command lines: approving the
card approves those bytes. `yardr source show google-mail` says
which mint runs (`mint: google-mint, the declaration's own …`) and
the copy's sha256.

Each connector carries its own copy, the same bytes in all six: a connector
is applied alone, and a command's program is a file inside its own
connector, so no connector depends on another being applied. A test holds the
six copies to one text.

It needs `gws` and `curl` on PATH (`GWS_BIN` names another gws, and one in
`~/.local/bin` is found with no PATH to it).
There is no per-user mint: one command mints every account,
choosing the login by the account it is given — the default login
where it is for that account, else that account's own login in
`~/.config/gws-accounts/<account>`. A default login whose token has
lapsed names no one, so the account's own login is tried then too. One
lapse stops no other account. It reads either form of gws login: the
login gws encrypted, by `gws auth export --unmasked`, or the plain
`credentials.json` file gws reads, directly from the path
`gws auth status` names. It refuses a login for another account,
naming the login command that makes the right one; it never prints the
refresh token or client secret, nor writes them anywhere. No new copy of
a secret is stored: the token is handed to each call under
`GOOGLE_TOKEN` and kept in memory alone.

Where no login mints, the mint says a person has to sign in, and why.
Each line starts the same way:

```text
google-mint: sign-in needed for <account>: no gws login for <account> in ~/.config/gws-accounts/<account>
google-mint: sign-in needed for <account>: the login in ~/.config/gws has lapsed (<token_error>)
google-mint: sign-in needed for <account>: minting a token was answered 400, if the login has lapsed
```

The first line is for an account with neither login. The second is for
a login whose token gws says no longer works. Its directory is where
that login is, the default one or the account's own, and the words in
parentheses are the `token_error` of its `gws auth status`, cut to 200
printable ASCII characters. Where neither login mints and the default
one has lapsed, the line names the default one. The third is the token
endpoint refusing the refresh, which a lapsed login can get too. It
gives the status code and never the response body. To sign in again,
follow step 1.

Which program runs with a person's login stays the operator's:

- a connector that later brings another `google-mint` is set up again on
  one card that keeps the account (`R: connector setup <connector> --crew
  <name> --preset read --account keep`), which shows the copy's old and new
  sha256 with the diff, and nothing is copied until the operator approves it
  (or types `yardr connector apply` and says yes)
  ([chat.md](chat.md#setting-up-a-connectors-sources)).
- A mint the operator sets by hand wins over the connector's, and
  applying the connector again keeps it:

  ```sh
  yardr source set google-mail mint_command=/Users/me/bin/my-mint
  ```

  `mint_command=` with nothing after it takes it away, and the
  connector's mints again. Setting one is the operator's alone, typed:
  no card and no agent sets it.

## Calling as a user

The yard can call as another person of the yard, with their own
credential: the yardmaster reading ada's mail, not the operator's.
It takes three things, beside the connector and its grants:

1. The person is a user of the yard (step 0), and their Google
   account is signed in (step 1), with the scopes the calls need:
   pasted by card from their own machine, or a login of its own on
   the yard's machine. The mint reads that sign-in for their calls
   and the yard's own for the yard's.
2. Their account's address goes into their env file, not the
   source's: one `--as` card, however many sources (step 3).
3. The grant as them is theirs alone to give, on a card addressed
   to them and approved by them alone — the yardmaster asks, ada
   allows, and the operator cannot allow it for her:
   ```sh
   yardr bead ask <bead> - --to ada <<'ASK'
   Q: Let the yardmaster read your Gmail as you
   C: The yardmaster reads your mail as you when your beads need it.
   C: You approve this yourself; the operator cannot approve it for you.
   R: source grant google-mail read --crew yardmaster --as ada
   ASK
   ```
   `--to ada` is what addresses it to her: without it the card is
   refused. Each update call `as` her is its own card the same way,
   with the call's name from that connector's step 5 — for Gmail,
   `draft_edit` is its own grant apart from `draft`. There is no typed
   way beside these: a grant `as` ada is ada's to give, so the
   operator typing one is refused with the card that asks her. A
   plain grant covers no call as them. Anyone may take a grant
   back, as any grant.

```sh
yardr source check google-mail --as ada   # her credential, tried as a check tries the source's
yardr call google-mail search --as ada q="from:me" maxResults=5
```

How a call as a user is granted, made and counted is the same for
every source: [integrations.md](integrations.md#a-call-by-a-session-or-a-crew-member)
has it.
