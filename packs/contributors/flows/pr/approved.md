summary: A reviewed, tested pull request waits here for a maintainer's yes to merge it at the head shown.

A pull request the reviewer found ready, and whose tests the yard ran green
on its head, waits here. The review is a note on the bead, and posted on the
pull request; it was made by reading. The tests were the yard's CI run in
`ciwait`, of the depot's own test command alone, and the bead has the commit
they passed on as `ci_head`.

Running it beyond that is here, and a person's: a maintainer who wants to see
it work pulls the code and runs it where they choose, by their own judgement
of the author and of what the review says.

A maintainer's yes to merge is the card this stage puts in Decide: it shows
the head the bead tracks, and the pick of merge records that head as
`merge_head`, adds the label `merge-ok`, and sends the bead to `merging`,
where the yard merges it as its GitHub App at that head only (`merging.md`
says how, and what holds). The yes is of the commit the card showed: a pick
after the pull request has another head is refused, and nothing is recorded.
A bead's agent cannot answer the card, and may not write `merge_head` on any
bead, its own included. Without the card, the yes is one command, with the
sha of the head commit looked at on the pull request's page, and a move:

    yardr bead update <id> --add-label merge-ok --meta merge_head=<sha>
    yardr bead advance <id> --to merging

A bead that already carries `merge-ok` when it arrives (the reviewer's yes to
a bot's bump of Go modules, the one pull request it gives the label to) still
gets the card, as any other, unless the yard routes the beads here that carry
the label to its merge group (docs/line.md, "Merging pull requests"), which
then merges it from here at the head it has.

A push takes the yes back for a pull request that waited in `triage`:
the bead goes back there with a fresh card of the new head, for a fresh
accept, review and CI run, and the card here is taken back with the stay.
A pull request that never waited in `triage` hears nothing of a push here:
a bot's bump rebases its branch all the time, and the yard merges it at the
head it has when it looks.

A pull request nobody says yes to waits here, and a maintainer may merge it
on GitHub instead: the bead leaves on the merge. A pull request pushed to
since its tests ran has no CI on its new head: `yardr bead advance <id> --to
ciwait` has the yard run them again, and the bead comes back here. The yard
tests only a head a reviewer read, so for a head none did, `ciwait` holds the
bead instead and its note says how to send it to `review`: it comes back here
after the reviewer and the tests. For a pull request that waited in `triage`
it tests only a head a maintainer accepted too, and a head that was not has
the note say how to record it (`accepted_head`). The yard reports a bead
merged or dropped and nothing else.

The yard posted the reviewer's review on the pull request in `review-post`
(the bead's notes say when), as a comment of its GitHub App, so the
contributor has read it. What else reaches the contributor is the
maintainer's to post, in their own words, approved text only: `yardr reply
--crew yardmaster <seq> - < comment.md`, where `<seq>` is the number the pull
request's delivery starts with in the inbox and comment.md holds the
approved text. Run the command in an environment that sets the credential
variables in the yardmaster's `env_file`; for a GitHub App, the source's
`mint_command` turns its two inputs into the token for the comment. It goes
out under the yard's bot, the App's `<slug>[bot]`. A command without a
credential set in its environment is refused; yardr does not use the shell's
`gh` login. Nothing else posts by itself: no reviewer, no other stage and no
hook puts anything on the pull request, and the yard's own comment is never
an approval or a request for changes.

A write through the yard's GitHub App is not proven everywhere:
check the comment appeared on the pull request.

The bead leaves on the card's pick or on what comes of the pull request on
GitHub. Nothing here pushes to a pull request:
the yard's only push onto one is a fix round's (`fix`, `push`), which
returns for a fresh accept before it comes here:

- `merge`: a maintainer picked merge on the card. The bead goes to `merging`
  with `merge-ok` and the head shown as `merge_head`, and the yard merges it
  there.
- `unaccepted`: new commits arrived on a pull request that waited in `triage`
  while the bead waited here, and the source says so. The bead goes back to
  `triage` with a card of the new head, for a fresh accept: the yes was of
  another commit. A pull request that never waited in `triage` hears nothing
  of a push here.
- `merged`: the pull request is merged. The bead goes to `merged`.
- `dropped`: it is closed unmerged. The bead goes to `closed`.

If the review found changes after the pull request was approved (for example,
the fix builder needs to resolve a conflict with the base), a maintainer may
send it back to `contributor` and pick the accepted, reviewed head for a fix
round:

    yardr bead advance <id> --to contributor
    yardr bead update <id> --add-label fix-ok --meta fix_head=<sha>
    yardr bead advance <id> --to fix

The pick must name the head the reviewer read and, if this bead waited in
`triage`, the head a maintainer accepted; the push stage checks both before it
publishes the fix. A push returns through `triage` for a fresh accept of the
new head. This yes at `approved` was for the earlier head, so it does not carry
forward.

Or by hand: `yardr bead advance <id> --to merged`, or `--to closed`.

## Ask
kind: choice
question: Merge this pull request at the head shown?
accepts: merge
records: merge_head
labels: merge-ok
context:
- The review is posted on the pull request, and the yard's tests passed on ci_head; run it yourself first if you want to, as this stage's text says.
- The yes is of the head shown. A push after this card was put sends the bead back to triage, and a pick of this card is then refused.
- Put aside and Decline leave the bead here; merging on GitHub still ends it, as before.
merge: The bead goes to merging with merge-ok and the head shown as merge_head. The yard merges it as its GitHub App, at that head only.
dropped: The bead closes. The pull request on GitHub is left as it is: close it there to end it.
