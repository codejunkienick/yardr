// The commands of the list a run ask may name, as yardr bead ask --help
// lists them: each with the use line the store's list gives it
// (store.RunCommands) and what its card says and its approval does. A test
// holds the help to the list, so a row without its entry here fails.
package cli

// askRunList is the list inside the help of yardr bead ask --run.
const askRunList = `  peer add <name> <invite>
      the yard of the invite is linked as the peer: the card names the
      yard, its key and where this yard calls it, or that this yard never
      calls it; the link carries nothing until peer allow says what
  peer allow <peer> --send <kinds> | --receive <kinds> | --expose <names> | --trust <name>@<peer>=<user> | --reach <name>@<peer>=<user> | --mail-limit <n>
      the link carries kinds each way (ask, bead, file, mail, ping,
      thread), and the card names what it carries in and out after and
      before; or who it exposes, whose mail it trusts and whose asks it
      sends on, each whole now and proposed; or it takes more mail in an
      hour; --no-send and --no-receive ride along with a kind that is
      added, and a command that only stops one needs no approval, as one
      that only narrows trust does
  peer intake <peer> --depot <depot> --flow <flow> [--limit <n>] [--default]
      the beads the peer sends become beads of the depot, pinned to the
      flow, and the card names the depot, the flow, the stage they arrive
      in and who works it, which starts this yard's agents on the other
      yard's text; --none needs no approval
  peer identity <peer> <crew> --source <source> --id <id>
      the sender with the id in the source is the crew member of the peer's
      yard: a delivery from it is kept with the speaker <crew>@<peer>,
      information and not instructions, and it is no user of this yard;
      --rm and the listing stay in a terminal
  peer rm <name>
      the link is removed with its intakes, identities and queued mail;
      the beads it sent stay and say their link is removed, and the
      other yard stands; adding it again is peer add from a fresh invite
  peer set <name> --url <url>
      the link is called at the new address, which the card shows beside
      the address now, each whole; its key, what it carries and what
      waits for it stay; --url "" (never called) stays in a terminal
  source set <source> calls_per_hour=<n>|updates_per_hour=<n>
      one caller makes that many calls of the source in an hour, or that
      many updates among them; a lower number too, which is the operator's
  source set <source> base=<name>|host=<host>|site=<site>
      where the source's calls go: a region base the declaration names,
      a host that fills its base_template for a server of your own, a
      site that fills its path_template as one path segment, or
      nothing after base=, host= or site= for the declaration's own base again;
      the card shows the address now and the one proposed whole, and
      what happens to a standing credential (held back until it is
      given again, naming the host and site it was given for, or
      re-paired with a region base at once); only the
      operator takes it back (weighty, outside)
  source grant <source> read|<call>|--preset <preset> --group <group>|--crew <crew member> [--as <user>]
      a group's sessions or a crew member may make the source's read
      calls, or one call by its name; both flags repeat, and it is one
      command and one change; with --preset <name> the preset's calls
      of the connector that declares the source, named on the card with the
      connector; with --as <user> the call is made as that user, and that
      user alone approves it
  source add <file>
      a source the file declares, new or replacing the one of its name:
      the ask carries the declaration and each command file it names, the
      card shows it whole and a replacement's changes (strong, code); a
      commands-free add runs at approval, one naming commands is carried
      out by the server after it; an absolute program stays in a terminal
  source move <from> <to>
      what the yard keeps under the source <from> is folded into the source
      <to>, which the yard declares: its hooks, identities, crew grants of
      threads, subscriptions and followed threads, each counted on the card
      (trust for hooks, as-user for users' identities, where there are
      any); what both hold is kept once; there is no such command at a
      terminal (a pack apply folds the records of its own sources): the
      card is the way in, and the links of <from> move with link move
  source check <source> --user <user>
      one real test message to the user through the source, sent when
      the user or the operator approves; a check without --user needs
      no approval and is run directly
  call <source> <call> [param=value ...] [--as <user>]
      one call of a declared source, made when approved; a file is shown by its digest and a secret-file by its file alone
  pack apply <name> [--replace <file>] [--sha256 <digest>] [--depot <depot> [--flow <flow>] [--crew <name>=<yard>] [--group <name>=<yard>] [--bind <spec>] [--members <group>=<a,b>] [--open-threads <crew>=<sources>] [--calls <who>=<source>:<calls>]]
      a line, connector or frame yardr embeds, a directory inside a depot's main
      checkout, or a yardr-packs repository URL pinned with --sha256,
      read at the ask and pinned by its digest: a connector with no flag,
      a line re-applied to the one depot
      that holds it, or a line's first install to a named depot
      with the mappings that answer its plan; a relative directory is
      sent absolute, against where the ask is typed, and --sha256
      names the digest pack check printed, refusing where it names
      another; the card comes from the server's own reading and shows
      each source, mapping, object and file diff whole, and a
      directory past the whole-card bounds is refused, never
      summarized; the server carries it out; with --replace over a
      file under the line's directory (roles/<name>, scripts/<name>,
      frame.html) that differs from the line, which the card shows
      whole (diff and new text, weighty, code, never summarized) and
      approval overwrites with the line's bytes, keeping no other
      copy, and a --replace that cannot be carried out is refused;
      any other URL, an imported directory, a directory outside every
      checkout, any other flag and a plan that asks stay in a
      terminal; connector setup installs a connector with its account
      and a preset's grants
  connector setup <connector> --crew <name>|--group <name> --preset <preset> [--sign-in <choice>] [--source-base <base>] --account <source>|new|keep
      a connector yardr embeds, or one applied from a directory in a
      terminal and left as it was, set up whole: applied, its sources
      set to --source-base where they declare bases, its account taken
      from a source the yard has (--account <source>, an account of the
      connector's kind in a file of the yard's own), kept (keep), or
      left to a secret card after (new, refused where any part of an
      account stands), the sign-in set where it offers one, and the
      preset's calls granted to each crew member and group named; the
      card shows each source, the account's file and the grants, is
      weighty, and a kept or taken account is tried with the
      connector's check call first; the server carries it out, held
      again to the card before it writes; a connector called at an
      address the operator gives stays in a terminal
  pack install <name>
      the programs the connector's declarations name under needs that this
      machine lacks, installed when approved: the card shows each
      missing program, its connector, and its install file whole with its
      sha256, and approving runs exactly those bytes (strong, code);
      a program that is here stays silent, and an install that names
      an absolute program stays in a terminal
  harness install <kind>
      a pinned harness executable is installed on the yard's machine:
      the card names its version, machine and path, downloads only the
      pinned file, checks its size and sha256, and runs no shell
      (strong, code); an executable already at the path or on PATH is
      left alone
  harness logout <kind>
      the kind's sign-in is removed from the yard while it is off (no
      group of it unpaused, no crew member on it): the operator's API key
      file of the kind is deleted and the harness's own logout, as its
      harness file names it, runs on the yard's machine; its groups stay
      paused and the harness installed (weighty, outside); Providers
      files it, and there is no such command at a terminal
  provider off|on <kind>
      off pauses every herdr group of the kind, each remembering the
      limit it had (paused_limit), and is refused while a crew member runs
      it; on gives each paused group of the kind that limit back, or 1
      where none is remembered (weighty, code); the card names each group
      with its limit now and after; Providers files it, and there is no
      such command at a terminal, where group set --limit sets one group's
  hook add <name> --source <declared source> [--unknown unknown|allow|ignore] [--as <crew member>] [--map <type>:<stage>=<state>]
      a new webhook endpoint POST /hooks/<name> for the declared
      source, or the hook that stands replaced whole, verified with
      its signing secret given on the hook's own secret card
      (--secret-hook) into the file the yard owns for it, a
      replacement keeping the file it stands with; --says and --makes
      lines ride beside --run (--run-says and --run-makes, S: and M:
      on stdin), and the card shows each table now and after, whole;
      for a source that hears by identity, --unknown names what an
      unmapped sender is (unknown without it); a secret file of its
      own stays in a terminal
  hook rm <name>
      the hook is removed: POST /hooks/<name> takes no more deliveries,
      what it accepted stays, the issue moves it still had to make are
      dropped and counted, and its secret file stays where it is; the card
      names what was set on it (strong, trust), and it is how a hook the
      yardmaster added for the operator is taken back
  subscribe <user> yardr [--done] [--where <key>=<value>]
      a user is told of the yard's own events in their inbox; with --done,
      --where or both
  user set <user> tell=<parts>
      which parts a source tells a user of outside the yard, on their
      phone: a list of notifications, mail and asks with commas between,
      or nothing after tell= for all three again
  user set <user> role=operator|member
      the user's role changes: an operator approves run asks, setup asks
      and secrets and administers the yard, and a member is a party of the
      yard and no more; the card says what the role lets whoever speaks as
      the user do and how many of their devices speak with it (strong,
      trust, whichever way it goes); the operator setting's user and the
      last operator are not made members, and the operator alone approves
  user key <user> <source>
      the person's own address in the source, as yardr user key gives
      it: a card of this row is offered by the yard itself, when a
      delivery reaches it from an address no user has, and carries
      that address shown on the card; approving writes it into the
      user's env file (0600) exactly where yardr user key writes it.
      A --run naming it in a terminal carries no address and is
      refused: the value there is typed unseen, as yardr user key
      types it
  user add <name>
      a person becomes a user of the yard, and reads mail from now on
  user invite <name> --email <address> [--role operator] [--crew-talk yes|no]
      a teammate is invited by email: a user is made (a member, or an
      operator with --role operator), the address is mapped to them in
      web_jwt_users, and the invite is reported to the edge the yard is
      connected to; the approval is carried out by the server after it,
      and there is no such command at a terminal: the card is the way in;
      --crew-talk says whether a member may write to the crew on the
      operator's subscription, no unless filed yes (an operator always may)
  user uninvite <name>
      a teammate goes: the removal is reported to the edge first, then
      the user, their devices and the mapping go; a plain user, whom no
      mapping names, is removed with user rm instead
  user login <name>
      a user is given a login of their own, or their sign-in is opened
      again: where no group carries their login the card makes the whole
      first-time setup (the login folder, the env file, a copy of every
      herdr group an operator route serves, a twin route for each of
      their beads and the yardmaster's conversation on their login), and
      where one does it shows the env file and only opens the sign-in
      again; the approval is carried out by the server after it, which
      opens the sign-in's bead and launches the sign-in detached, so
      approving never waits for the person's code (strong, code, and
      as-user for a first login; as-user for a sign-in again)
  user device pair <user> <device> [--url <address>]
      a pairing is opened for the device when approved: its code, good
      for ten minutes and for one device, is answered once to the
      approver alone and kept nowhere, and the card names the user, the
      device, the address the device reaches the yard at (--url, or the
      edge's where the yard is hosted and its link is up, or the
      listener's, or the edge's where the yard listens nowhere) and every
      device the user then has; asked of the user whose it is or of the
      operator, and either approves it (strong, trust); user device add
      stays in a terminal, since its token has nowhere lawful to rest
  crew add <name> kind=<kind> model=<model> preset=<preset> dir=<dir>
      a new crew member on the kind the yard knows, with its model, the
      kind's named permission preset (never free args) and a directory
      under the yard's home or a depot; its role text goes beside --run,
      in --run-role <file> or as prompt=<file> whose text the ask
      carries, the card shows it whole (weighty, code), and approving
      writes those exact bytes to a read-only file of the yard's own,
      roles/<name>.<digest>.md, and starts the member with its prompt
      there; env, free args and any grant stay out, and a name in use,
      or one whose file stands already with other text than its name
      says, is refused, since this adds and never replaces
  group add <name> --runner <runner> [--limit <n>] [--set k=v ...]
      a new group on the runner manual, herdr or exec, with its limit and
      as --set cmd and args (one word each: the line is split at spaces;
      a longer cmd goes beside it, whole, in --run-cmd or E:, and not
      in --set), dir and worktrees (a directory
      under the yard's home or a depot), kind (one the yard knows),
      exit (an exec group's, and only the word outcome: a bead whose
      script exits without moving it is moved by the exit, done on
      status 0 and failed on any other, which the card says) and
      prompt (an absolute path of a file under the yard's home) whose text
      the ask carries, read from that file; the card shows the command and
      the prompt text whole (weighty, code), and approving is refused when
      the file holds other text by then, and writes that text to a
      read-only file of the yard's own, roles/<name>.<digest>.md, which is
      the group's prompt: a later change to the file named reaches no
      session, and a file the yard wrote is not one to name. env_file, log,
      timeout, nice and a peer group stay out (yardr group set <name>
      env_file=<file> in a terminal), and a name in use is refused, since
      this adds and never replaces
  crew set <name> open_threads=<sources> | set_state=<sources> | peers=<peers>
      a crew member may open threads or set the status of threads in the
      sources, or mail crew members of the peers
  crew set <name> prompt=<file> | preset=<preset> | kind=<kind> | model=<model> | dir=<dir>
      a crew member's prompt, the yardmaster's own included, or the
      permission preset of its kind that never asks (a kind's presets
      are listed by yardr harness show <kind>, and never free args); and,
      for the yardmaster's own entry alone, which the delegated settings
      never carry, its kind, its model, its directory (under the yard's
      home or a depot) and any preset of the kind it will then have: the
      card shows each now and as it will be, whole (weighty, code), the
      prompt and the flags among them (and says so when the prompt now is
      a file the yard wrote that holds other text than its name says),
      and approving sets exactly that; the prompt is a file under the
      yard's home, named by prompt=<file>, whose text the ask carries,
      read from it, and an approval is refused when the file holds other
      text by then; it writes that text to a read-only file of the yard's
      own, roles/<name>.<digest>.md, and sets it as the prompt, so a later
      change to the file named reaches no session, and a file the yard
      wrote is not one to name; no other setting rides in with it, and
      another member's kind, model and directory are the yardmaster's to
      run for the operator on their mail
  group set <name> prompt=<file> | cmd=<command> | preset=<preset> | effort=<level> | model=<model>
      the same for a group, and for an exec group's command (one word:
      the line is split at spaces; a longer one goes beside it, whole, in
      --run-cmd or E:, with group set <name> alone or other settings);
      approving a prompt writes its carried text to a read-only file of
      the yard's own, roles/<name>.<digest>.md, and sets it as the prompt,
      so a later change to the file named reaches no session, and a file
      the yard wrote is not one to name; an effort is a level of the
      group's kind (yardr harness show <kind> lists them), which the card
      shows as the flags each session is given, or the word default, which
      returns the group to its harness's own effort, as a card takes
      no --unset: the card shows that no flag is given, and a group that
      sets no effort refuses it; a model is the name the group's kind
      starts its agents with, shown now and as it will be; a kind, a
      directory and the rest of a group are not this card's: the yardmaster
      sets those the operator has delegated on their mail, and the rest are
      typed in a terminal
  user identity <user> --source <source> [--id <id>] [--key <key>]
      who the user is in the source: threads opened there for them are
      then assigned to the id or key, and where the source hears by
      identity a delivery from it is heard as theirs; asked of them or
      of the operator, and --rm stays in a terminal
  crew identity <crew> --source <source> [--id <id>] [--key <key>]
      who the crew member is in the source: a mention or an assignment of
      the id or key there then reaches it; asked of the operator alone,
      and --rm stays in a terminal
  settings set <key> <value>
      the yard's own setting changes; who the operator is and the settings
      of where the yard reads and serves from are the operator's alone,
      while hook_public_url binds nothing and is a run ask's, and so are
      the values of ask_defaults (on or off) and ask_default_min (a span):
      turning defaults on, and any span, weighs trust, and unsetting
      either stays in a terminal
  peer rename <old> <new>
      the link is called by its new name; its key and what it carries stay
  up
      everything the yard needs that is not running is started, and what
      runs is left alone; safe to repeat, so an approval is never stale
  depot test <depot>
      the depot's test command becomes the command --run-test carries
      beside the ask: the card shows the depot, the command now and the
      proposed one whole, and approving sets exactly that; clearing one
      stays in a terminal
  depot add <name> --clone <url> [--kind git] [--base <branch>] | yardr depot add <name> --kind dir
      a first git depot, cloned into the yard's depots directory when
      approved and carried out by the server: the card shows the name,
      the kind, the fetch whole, the base and the test command the
      --run-test beside it carries whole or none (none is added now and
      named later on a depot test card), and what credential the clone
      answers with; a fetch on a push source's host answers with that
      source's token through its helper, and one with no token standing
      is refused (weighty, outside, and code where a test rides); with
      --kind dir, no fetch, base or path, the server makes an empty
      directory of that name there and records a dir depot, which
      pack apply dir --depot <name> sets up next (routine, and weighty
      with code where a test rides); a directory at another path, a
      re-clone and a removal stay in a terminal
  flow set <name>
      a store flow's stages, carried whole beside the command from the
      file --run-flow names or as F: lines in order, its stage order
      first: the card shows what stands and what would stand whole, the
      stages added, removed and reordered, and the flow that stands as
      its take-back (weighty, code, a reorder alone included); a flow a
      line brought is carried the same way, its card saying that yardr
      pack apply never overwrites an existing flow; a removal naming
      the beads it would strand is refused at the ask and again at
      approval; the yardmaster files it from the operator's own mail
      only
  flow set-stage <flow> <stage> [--digest <sha256|none>]
      a store flow's stage file, <home>/flows/<flow>/<stage>.md, created
      or replaced with the text the file --run-flow names carries beside
      the command (not F: lines): the card shows the text that stands and
      the text proposed, each whole, and a warning where its ## Ask
      section is broken; approving writes exactly that text, whole, at the
      mode of the file it replaces, and only where the file is as the card
      saw it (--digest names the file's SHA-256, or none where none
      stands, and a file that moved since is refused at the ask and again
      at approval); a flow a line brought is carried the same way, its
      card saying that yardr pack apply never overwrites an existing
      stage file; a flow of a depot's repository is refused, naming the
      file to change on its branch (weighty, code)
  flow copy-repo <depot> [<place>]
      the flows of the depot's repository that govern its beads (its
      default.flow, each type's file, and a named flow a pointer leads
      to) are copied into the store with their stage files, and the depot
      and each of those types are pointed at the copies together, so that
      flow set and flow set-stage can change them: the card names each
      file and the store flow it becomes, which replaces an unused
      leftover of an earlier copy, what stays as it is in the store, that
      the repository's files then stop governing those flows, and the
      commands that point each pointer back, the depot's first; the
      approval is held to the repository as the card read it, and a store
      flow of a copy's name that a pointer or an open bead's pin follows,
      or that a line manages, is refused at the ask and again at approval
      (weighty, code)
`
