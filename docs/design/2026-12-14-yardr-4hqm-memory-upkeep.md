# A memory that replaces another closes it, and old memories come up to be confirmed or closed

Design yardr-4hqm, proposed 2026-12-14. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- A *crew member* is an always-on agent of a yard. It works on no one bead.
- A *memory* is a bead of type `memory`, a rule or a fact a member keeps for later sessions. Its *scope* says who reads it, one member (`crew:<name>`) or everyone (`all`).
- A member's *prime* is the text each of its sessions reads first (`yardr prime --crew <name>`).
- A *write* is anything that gives a bead a new `updated_at`, such as making it, changing it or putting a note on it.
- A *dep edge* is a typed record that joins two beads.

Read at yardr main 02cc5d3df.

## 1. The question

The bead asks for this: *a crew member's memories stay true without anyone remembering to tidy them: what is replaced is closed when its replacement is written, and what has stood long unread is shown to its owner to confirm or close.* The trouble is behaviour like this. A member holds two live memories that disagree, the newer one's title says it replaces the older, nothing closed the older one, and a later session reads both. Five things need an answer: how one memory replaces another and who may do it, what makes a memory old, where old ones come up, what a member types to keep or close one, and whether memories that share rare words should be shown side by side.

## 2. What exists today

**Making one.** `yardr remember` (`rememberCmd`, `internal/cli/crew.go:1269`) calls `Store.Remember` (`internal/store/crew.go:1388`). That makes a bead with the label `scope:<s>` and the metadata `scope`, plus `expires_at` with `--expires`. The scope defaults to the member that runs the command, else `all`.

**Listing.** `Store.Recall` (`internal/store/recall.go:142`) lists the open memories of one scope and of `all`. A closed memory leaves `yardr recall` and the prime, and `yardr bead show` still reads it.

**The prime.** It lists the titles of a member's 20 most recently written memories (`PrimeMemories`, `internal/store/crew.go:33`), newest first by `updated_at`, then says how many more `yardr recall` finds (`internal/cli/crew.go:1502-1515`). The store picks them in `primeMemories` (`internal/store/prime.go:307`), which serves both a member's prime and the operator's `Prime` call.

**Ending.** A member closes a spent memory by hand with `yardr bead close <mem> --reason "replaced by <mem>"`. The prime's "How you work" teaches that line (`internal/cli/crew.go:1569`) and `internal/cli/memory_test.go` pins it. The dispatcher closes an expired memory as `expired` (`ExpireMemories`, `internal/store/crew.go:1414`). The operator can remove one for good with `yardr bead rm`, which refuses while a dep edge joins it (`internal/store/removebead.go:162`). A memory is corrected in place with `yardr bead update <mem> -b -` (`docs/crew.md`).

**Who may close.** A bead's agent may close only its own bead (`checkCloseOwn`, `internal/store/caller.go:384`), so a builder or a reviewer can close no memory. The refusal tells it to put a note on the memory instead. A crew member or a person may close any memory, whoever wrote it.

**Changing metadata.** `Store.UpdateBead` (`internal/store/beads.go:1326`) writes metadata keys and, like every write, moves `updated_at`.

**Reads.** Nothing records which memories were listed or read, as the comment on `primeMemories` says.

**Edges.** A dep edge's kind is a free name (`AddDep`, `internal/store/graph.go:94`), except `folded`, which only a fold makes. A fold's edges run from the new bead to the old ones (`internal/store/graph.go:27-32`).

**Nearby decisions.** GitHub issue 59 asked for pinned and dated memories and was declined in December 2026. There are no pins and no review dates, and a spent memory is closed. yardr-zrtf, landed at the commit above, ranks `recall` by how well an entry matches.

**Room.** `internal/store` is at its ceiling of 105,725 lines (`docs/contracts/core.md`). `internal/store/crew.go`, `internal/store/beads.go`, `internal/cli/crew.go` and `internal/cli/beads.go` stand at their file ceilings (`sh .yardr/test sizes`).

### What a ten-week-old yard holds

Read from one yard on 14 December 2026, without changing anything.

| Measure | Value |
|---|---|
| Live memories | 964; one member holds 656, another 302 |
| New memories a day for those two, over 30 days | about 10 and 8 |
| Size of a live memory, median | title 131 bytes, body 415 bytes |
| Live memories named in a later note, mail, journal or handoff | 150 |
| Live memories that another live memory says it replaces or supersedes | 52, and 38 of those claims are in a title |
| Further live memories that another says it narrows, corrects, extends or the like | 17 |
| Memories ever closed | 95; 48 say "replaced" or "superseded", only 13 of them naming the new memory's id; 4 were more than 30 days old when closed |
| Rewrites of a title or body | 44, of which 41 were of a memory still among its scope's newest 20 |

Of the 38 claims in titles, 29 are the links of two running records. Each was written anew instead of in place, and no older entry was closed.

At ten new memories a day, the 20 titles a prime lists cover about two days of writing. Anything older is reached only by someone who searches for it. 420 live memories are more than 30 days old.

## 3. The proposal

Two changes. `yardr remember --replaces` closes what a new memory replaces. A member's prime offers a few of the memories that have gone longest since they were made or kept, to keep or close. The yard closes nothing on its own judgment.

Both use what the yard has: `bead close` and its gate, dep edges, `UpdateBead`, `Recall` and the prime. New are one flag, one edge kind, a `bead keep` command, one block in the prime and a different order for the prime's titles.

### 3.1 Replacing is a flag, not a phrase in the title

```
$ yardr remember - -b - --replaces mem-3kq9 <<'EOF'
Backups run at 03:00, after the nightly rebuild
A midnight run met the rebuild and failed.
EOF
mem-x7fq
closed mem-3kq9: replaced by mem-x7fq
```

The first line of output is the new id, as today. The second goes to stderr. In one call the store makes the memory, closes each memory named with the reason `replaced by mem-x7fq`, and records the edge `mem-x7fq -replaces-> mem-3kq9`, which `yardr dep list` shows. The edge also keeps what a reason in words often loses. Closes today say things like "replaced by the next memory". The flag repeats. Because `bead rm` refuses a memory with an edge, removing either one for good means dropping the edge first.

Nothing is written when a named id is no memory, when the caller may not close it, or when the new memory would not reach everyone the old one did. So it takes the old one's scope or `all`, which is answer (a) to open question 5.3, assumed here. A member writes into its own scope by default, so replacing a memory that every member reads takes `--scope all`.

A named memory that is already closed stays as it was. The new one is still made, the edge is recorded and the command says the old one was closed already, so nobody has to type a body twice.

Reading "replaces mem-..." out of the title looks cheaper, since live titles already say it 38 times. It does not work, because two of the 38 replace only part, as in "replaces the scope in", and closing on those words would drop the rest. Authors also change part of a memory with "narrows" or "corrects the last clause of", so the words do not reliably say what to close. A parser that guessed would be the yard closing memories on its own. A flag is the author saying "close it".

### 3.2 Old means N days since it was made or kept, and the store records no reads

A memory is *due* when more than N days have passed since it was made or last kept (section 3.4). The bead says "long unread". The store does not know what was read, and this design does not make it record that. Recording reads would put a write on `recall`, `bead show` and every prime, and being listed is not being used.

Two other measures fail on the numbers. Counting the sessions since a prime last listed a memory would single out every memory older than about two days, since a prime lists only the newest 20. Calling a memory unused when nothing names it would take in 814 of the 964.

N is open question 5.1.

### 3.3 Due memories come up in the member's own prime

With the recommended answers to open questions 5.1 and 5.2, 30 days and three at a time, a prime shows:

```
## Memories to confirm or close (3 of 358 due)

- mem-3kq9  Backups run at midnight  (71 days)
- mem-a7wz  Rebuild the staging copy by hand after a schema change  (68 days)
- mem-pf2d  Write the release notes before the tag  (66 days)

Read one first: yardr bead show <mem>. Still true: yardr bead keep <mem>. Spent or wrong:
yardr bead close <mem> --reason - with why on stdin. Changed: write the new one with
yardr remember - -b - --replaces <mem>.
```

The block holds the member's own memories and those of scope `all`, the longest due first. A memory for everyone is offered to each member until one of them keeps or closes it. A conversation session with a user shows no block, and nothing is printed when nothing is due. The store picks them in `primeMemories`, beside the newest titles, and the CLI prints them.

The prime is the right place because the member is the one who knows whether a fact still holds, and it reads its prime at every start anyway. A timer would wake it for a chore that can wait. Another crew member doing the upkeep would judge facts it never saw, at the cost of a session. The block is under 1 KB of a prime that yardr-6gyd cut to about 34 KB, plus the memories to read, about 550 bytes each at the median.

### 3.4 Keeping one is a command of its own

`yardr bead keep <mem>` sets `kept_at` in the memory's metadata, through `UpdateBead`, and the memory is quiet for another N days. It refuses a bead that is not an open memory. It needs no gate beyond the one on `bead update`, since a wrong keep only puts off the next offer. `yardr bead close` ends a memory and `--replaces` changes it. The one thing the yard still closes unasked is a memory whose author gave it an expiry.

A note would have been cheaper, and I rejected it. When `bead close` refuses a bead's agent, it tells the agent to put a note on the memory instead. If a note kept a memory, "this is wrong" would quiet it for N days. `keep` means one thing. `bead rm` is already a command for memories alone, so a second one fits. Rewriting a memory in place does not reset its age either. A member that has just corrected one runs `keep`, and a memory made with `--replaces` starts fresh.

One change follows. Keeping is a write, so ordering the prime's titles by `updated_at` would send every kept memory back to the top. At a few a start, old ones would fill most of the list and push new ones out. The titles are instead ordered by when each memory was made. The cost is that a memory rewritten in place no longer moves up, which would have changed what a prime listed for 3 of the 44 rewrites so far. A correction that should be seen can use `--replaces`. A `keep` that left `updated_at` alone would hold today's order, at the price of a new store call and socket method where `bead update` already writes metadata.

### 3.5 Memories are not paired by their words

Showing two live memories that share rare words side by side would catch few contradictions and would need a record of its own. Call a word rare when at most five memories hold it. Then 28 pairs of one scope share five or more rare words, and 99 share three or more. Of the 53 pairs where one memory says it replaces or supersedes the other, those two sets hold 8 and 17. I read the other 20 of the 28. Five pairs say the same thing twice, four are entries of one running record, one says it narrows the other, one has a fact in passing that the other shows was wrong, and nine share a subject and are both true. So shared words find repeats far more often than contradictions. Each pair shown costs a member two reads and a judgment, and unless the yard records that a pair was judged, it is shown again next time. `--replaces` closes the case that is known when the new memory is written.

A smaller variant puts, under each memory on offer, the newer memory that shares the most rare words with it. For the 53 known pairs the real replacement ranks first in 32 and among the first three in 41. Most memories on offer have no replacement, though, so the hint would usually point at a memory that does not replace it and invite closing one that still holds.

## 4. Left out

- Reading "replaces mem-..." from a title, or warning when a title says it without the flag.
- Recording reads.
- Pins and review dates, declined on GitHub issue 59. The quiet time is one number for every memory, and no memory carries a date of its own to be reviewed on.
- Counting a note or a rewrite as a keep.
- A timer, and an upkeep crew member.
- Pairing memories by shared words.
- Closing anything on the yard's judgment.
- Showing the due list to the operator, in the `Prime` call or the web view.
- Recall's ranking (yardr-zrtf), search by meaning, journals and handoffs.
- A "superseded by" link for BDP, the protocol that `yardr bdp serve` speaks (yardr-9m8r). The `replaces` edge is what it would read.
- A memory made with `yardr bead create -t memory` has no scope in its metadata, so no member's `recall` or prime lists it. Filed as yardr-1n0s.

## 5. Open questions

### 5.1 How old before a memory is offered?

- **30 days.** 420 memories are due today, 358 of them one member's. If that member keeps everything, about 22 a day come due for it, two at each start, and a stale fact can stand for a month.
- **45 days.** 215 due today, about 15 a day, and a stale fact can stand for six weeks.
- **60 days.** 29 due today, about 11 a day, and a stale fact can stand for two months.

I would take 30. Over the last two weeks the two members started 11 and 14 sessions a day on average, so at three a start the first wave clears in under two weeks if each start handles all three. The set grows by about ten a day, though. Unless a good share of offers end in a close, memories will in time come up less often than every 30 days. Nothing else changes, since the block stays the same size and the longest due come first.

### 5.2 How many at each start?

- **One.** The smallest block. At 30 days the member with most memories falls behind at once, since 22 a day come due and it starts about 11 times. Each memory would come up about every two months.
- **Three.** About 1.6 KB of reading a start, up to 33 offers a day for that member.
- **Five.** About 2.7 KB a start, up to 55 a day.

I would take three.

### 5.3 Who may replace whose memory?

- **(a)** Whoever may close it, into the same scope or `all`. A member can tidy another's memory with `--scope`, as it can close it today, and no reader loses the fact.
- **(b)** A member may replace only its own. Anyone else writes the new memory and closes the old one by hand. This is stricter than `bead close` is today.
- **(c)** Anyone, into any scope. A note for one member could then retire a fact every member reads.

I would take (a).

### 5.4 What happens to the claims already standing?

52 live memories are named as replaced and 17 more as partly changed.

- **(a)** Mail each member its pairs to judge, found by searching titles and bodies for "replaces", "narrows" and the like beside a memory id. It closes by hand, with `yardr bead close`, those that are wholly replaced, rewrites those that are partly out of date, and leaves the rest. One chore for each member and no code.
- **(b)** Leave them to the offer. Each is reached only when it comes due, one at a time, without the other memory's claim beside it.

I would take (a).

## 6. The beads it would become

### A. Close what a memory replaces with `yardr remember --replaces`

Size small, difficulty 2. About 60 more lines in `internal/store`, which need a grant. No new socket method, since the field rides in `NewMemory`.

Goal. One `remember` call makes the new memory, closes each memory it names with the reason `replaced by <new>`, and records a `replaces` edge from the new one to each.

Where to look:

- `internal/store/crew.go` holds `NewMemory`, `MemoryInfo`, `Remember` and the expiry code, and is at its file ceiling. Move them to a new `internal/store/memory.go`.
- `newBead` and `closeBead` in `internal/store/beads.go`, `checkCloseOwn` in `internal/store/caller.go`, and the edge kinds in `internal/store/graph.go`.
- `rememberCmd` and the "How you work" line in `internal/cli/crew.go`, a file at its ceiling; `internal/cli/memory_test.go`; `docs/crew.md`.
- An older server drops a field it does not know, as `internal/cli/bead_edit.go` notes for `--blocked-by`. Read each named memory back after the call and say so if it is still open.

Done when:

- A store test shows the new memory, the old one closed with that reason, and the edge, all from one call.
- A missing id, a bead that is no memory, a scope that 5.3 refuses and a bead agent's call each write nothing and say why.
- A memory already closed stays as it was, and the command says so.
- The prime and `docs/crew.md` teach the flag, and `sh .yardr/test` passes.

### B. Offer a crew member its due memories at prime, to keep or close

Size small, difficulty 2. About 25 more lines in `internal/store`, which need a grant. Depends on A, whose flag the text names.

Goal. A member's own prime lists its longest-due memories with the commands to keep, close or replace them, `yardr bead keep` keeps one, and the prime's titles are in the order the memories were made. N and the count are the answers to 5.1 and 5.2.

Where to look:

- `primeMemories` (`internal/store/prime.go`) sorts the titles by `created_at` and picks the due list and its total. `CrewPrimeFor` hands them on in the `Prime` struct (`internal/store/crew.go`).
- `MemoryInfo` gains `created_at` and `kept_at`, set in `internal/store/recall.go`.
- A new file in `internal/cli` that prints the block. The "## Memories" printing moves out of `internal/cli/crew.go` with it.
- `bead keep` beside `newBeadRmCmd` (`internal/cli/bead_move.go`), added to the `AddCommand` line in `internal/cli/beads.go`.
- `internal/store/crew_test.go` expects a rewritten memory first. `internal/rpc/api_test.go` and `docs/api.md` say the `Prime` call lists memories in `updated_at` order.

Done when:

- With memories of mixed ages in a store, a member's prime shows its longest-due ones up to the count, with the number of all due, and none of another member's.
- A kept memory is no longer offered and keeps its place among the titles. A note on a memory does not keep it.
- `bead keep` refuses a bead that is no open memory.
- No block appears when nothing is due, or in a conversation session.
- The docs say it, and `sh .yardr/test` passes.
