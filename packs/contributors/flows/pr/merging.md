summary: The yard merges a pull request a maintainer said yes to, at the head the yes recorded.

A pull request whose maintainer picked merge on the card in `approved` waits
here, labelled `merge-ok` and with the head the card showed recorded as
`merge_head`. The line brings no script for this stage: the yard that
imports it routes it to an `exec` group of its own that runs
`contrib/assembly/merge-pr` of the yardr checkout (docs/line.md, "Merging
pull requests"). Until it does, the bead waits here and a maintainer merges
on GitHub.

The label `merge-ok` says the yard may merge the pull request. One that
carries it is merged by the yard, as its GitHub App and in no person's
name, and the bead leaves on the merge. A bead's agent may not write
`merge_head` on any bead, its own included, and the card's pick is a
maintainer's alone.

A pull request that is not a bot's from a branch of the repository itself (a
fork, a person's branch, a bot's fork) is merged at the commit `merge_head`
names and at no other: a head that moved since is held, not merged. A bot's
pull request from the repository itself is merged at the head it has when
the yard looks, which nothing records, since such a bot rebases its branches
all the time and a recorded sha would hold every one. Either way the yard's CI
must have passed on that commit (`ci_head` is it), and the merge is refused by
GitHub if the head moves while it is made. A fork is merged with a merge
commit and its branch is left alone, being its author's; a branch of the
repository's own is rebased on and deleted.

When the yard holds the bead instead of merging (CI that has not passed on
the head, a head that moved, a yes that is missing, a refusal of GitHub or of
the App), the note says why and nothing was merged: a maintainer acts on
GitHub, then unholds the bead, which is looked at again. A pull request pushed
to since its tests ran has no CI on its new head: `yardr bead advance <id>
--to ciwait` has the yard run them again (the bead is held, so `yardr bead
unhold <id>` too), and the bead comes back to `approved` for a fresh yes. A
maintainer may also send the bead back to `approved` by hand, to look again,
or end it by hand with `--to merged` or `--to closed`.

The bead leaves on what comes of the pull request on GitHub, and the merge by
the yard is one of those:

- `unaccepted`: new commits arrived on a pull request that waited in `triage`,
  and the source says so. The bead goes back to `triage` with a card of the
  new head, for a fresh accept: the yes was of another commit.
- `merged`: the pull request is merged, by the yard or on GitHub. The bead
  goes to `merged`.
- `dropped`: it is closed unmerged. The bead goes to `closed`.
