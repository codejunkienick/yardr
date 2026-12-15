# Comparing models on a shared provider window

Design yardr-6ntm, proposed 2026-12-14. A proposal as it was decided on, not a
description of what the code does today; the decision is on the bead.

## 1. The question

On 12 December 2026 mckean switched the group `codex-builders` from the model
`gpt-6.1-sol` to `gpt-6.2-sol` (ask 40167) and asked, in the bead's words,
"whether 6.2 uses the Codex 5h window faster. The yard cannot say. The window is
one number for the login (limits_read: used_percent), and builders (sol) and
reviewers (gpt-6-luna) draw on it at once." The bead asks whether the yard can
attribute a window's movement to sessions, and how honestly, and sets the bar:
"a wrong number is worse than none."

## 2. What exists today

Some terms first. A *window* is a provider's usage limit over a span of time:
Codex on a ChatGPT plan has a 5-hour one and a weekly one, each reported as a
percent used. A *point* is one percent of it. A *session* is one agent working
one bead in one stage. A *claim* is a group taking a bead for one session, which
the yard logs as a `claimed` event. *Cached input* is the part of a request's
prompt that the provider served from its prompt cache, which it charges less
for. OpenAI prices Codex usage on credit-based plans in *credits* per million
tokens, listed on a *rate card*. "6.1" and "6.2" are the two Sol models above,
and "Luna" is `gpt-6-luna`.

- **Counts per session.** A `session_usage` event (`RecordUsage` in
  `internal/store/routing.go`) holds `fresh_input`, `cache_read`, `output` and
  the rest, with `group`, `kind` and `stage`. The daemon has the herdr runner
  read the count from the agent's session file (`internal/dispatch/usage.go`,
  `internal/runner/herdr/usage.go`). It is one total per session, with no model
  and no timing inside it. A crew member's sessions log `crew_usage`, and one of
  those can run for hours.
- **The model.** A `claimed` event has `model`, the group's (`Claim` in
  `internal/store/routing.go`). The herdr runner starts a session with the
  bead's own `metadata.model` where it has one (`modelFor` in
  `internal/dispatch/stall.go`, `AgentArgs` in
  `internal/runner/herdr/herdr.go`), so the claim is wrong for such a bead
  (yardr-bmrn). The bead's field can be edited later (`yardr bead update --meta
  model=<name>`), so it cannot say what an earlier session ran. A
  `session_model_mismatch` event names the model an agent reported when it was
  not the one asked for.
- **The window.** A `limits_read` event (`internal/dispatch/limits_read.go`)
  says a window's percent when it has moved into another step of 5 points, or
  when something else a person would see has changed, such as a reset time that
  moved by more than 10 seconds (yardr-8vpd). `yardr limits` shows what the
  source says now, with no history.
- **The report.** `yardr route report` (`internal/cli/routereport.go`) sums
  tokens per group, originator and estimate label. TOKENS and TOKENS/BEAD count
  fresh input, cache writes and output, and leave cache reads out (decided in
  yardr-qbqq, ask 9299). `--by depot` splits its rows. Nothing splits them by
  model.
- **An earlier refusal.** yardr-qbqq (section 3.5) kept tokens and the window
  side by side and did not divide one by the other: a window has no size in
  tokens, and a share would need weights. It left an estimate of the size,
  meaningful only over weeks, to a later bead.
- **Codex's session files** hold a `token_count` line for every request: that
  request's fresh, cached and output tokens, and the window's percent (a whole
  number) and reset time as the server saw them. The yard reads only the last
  running total from them (`usage:` in `harnesses/codex.yaml`) and has Codex
  delete the file 7 days after the session ends (`forget` in the same file).
- **The rate card** prices a model in credits per million fresh, cached and
  output tokens: GPT-6.1 Sol and GPT-6.2 Sol are both 50, 2.5 and 250, and
  GPT-6 Luna is 2.5, 0.25 and 12.5 (OpenAI's [rate
  card](https://help.openai.com/en/articles/20001106-codex-rate-card) and
  [pricing page](https://learn.chatgpt.com/docs/pricing), read 14 December
  2026). The card says it applies to credit-based Business, Enterprise and Edu
  workspaces. This login is a Plus one (`plan` in its `limits_read` events), and
  the pricing page gives Plus limits as ranges of messages per 5-hour window.
  Neither page says that a Plus window counts by these rates, so 3.2 checks them
  against the readings.

## 3. The proposal

Show no window points, and split the route report by model. In short, the card
prices 6.2 and 6.1 alike, and this login's window moved about alike for each
credit either used. Five beads against twenty-one, on different work, cannot yet
show whether 6.2 needs more tokens for the same job. Once a claim records the
right model, the yard can count each model's tokens per bead exactly. It cannot
honestly turn them into points of a window. 3.1 to 3.3 are the evidence, and
3.4 is what to build.

### 3.1 The method tried on the two spans of 12 December

Times are local (UTC+1). The percentages are the `limits_read` events.

| span | 5h window | Codex sessions in it |
|---|---|---|
| 16:28:31 to 16:45:57 | 0% to 15% | the 6.1 builder (`footplate-android-qxaz`), and one test call |
| 16:51:12 to 17:08:00 | 21% to 47% | the 6.2 builder (`footplate-ios-gce4`), two Luna reviewers (`footplate-android-qxaz`, `yardr-pt8j`), and briefly the crew member brakeman |

The tokens below come from no event of the yard's. A `session_usage` event is
one total for a whole session with no time in it, so it cannot be cut where a
span ends, and both the 6.1 builder and the `yardr-pt8j` reviewer ran past one.
The figures add up Codex's own session files, request by request. That works for
Codex only, and only until the files are deleted, 7 days after a session ends.

The first span is one session, so its 15 points are that builder's, bar the test
call (0.5 of 28 credits). The second is the test of the method. The bead's
simplest method shares its 26 points among the sessions by their tokens, and the
result is whatever weight a token is given (brakeman, a crew member, is not in
the table):

| weighting | 6.2 builder | two reviewers |
|---|---:|---:|
| every token alike | 17.4 | 8.6 |
| fresh input and output, cache reads left out (what TOKENS counts) | 13.0 | 13.0 |
| cached at 1/20 of fresh and output at 5 times fresh, models alike | 14.2 | 11.8 |
| each model's rate card | 24.6 | 1.4 |

The builder's share runs from 13 points to 25. Only the last row knows that a
Luna token costs a twentieth to a tenth of a Sol one, which no count of tokens
shows. With brakeman counted too (0.3 credits, against the builder's 51.1 and
the reviewers' 2.9), the card gives the builder 24.5 of the 26 points. The only
other Codex use the machine's files show in that span is automatic review
checks, which the rate card says do not count against a plan's limits.

### 3.2 How far the card follows the window

This is an exploratory fit on one login's readings, not a formula OpenAI states
for a Plus plan. Three 5-hour windows were used heavily on 12 December. Fitting
each window's percent against the credits that every Codex session on the
machine had spent by then, by least squares through zero, gives 1.88, 1.96 and
1.97 credits a point. The card's weights follow the readings to within 0.4 to
1.1 points (root mean square). Counting a cached token like a fresh one misses
by 1.3 to 2.1 points, and leaving cached tokens out by 2.1 to 3.6. So on this
login's Sol windows, cached input weighs about what the card says, a twentieth
of a fresh token. In windows of Luna alone the card's weights, a tenth for a
cached token, also fit best, though by less. Some windows heavy in GPT-6 Astra
fit better with cached input counted like fresh, so the reading does not hold
for every model.

Two things still stop this from giving points.

- **A point is not a fixed number of credits.** In the 13 windows since
  8 December that reached 20%, a point was worth 1.46 to 2.27 credits. Windows
  of Luna alone came to about 1.6, and windows heavy in GPT-6 Astra (250, 25 and
  1250 on the card) to 2.0 to 2.3.
- **The window counts what the yard never sees.** In five windows on 9 and
  10 December, the sessions of a second yard on the same machine and login,
  which this yard's events know nothing of, spent 52% to 87% of the credits.
  Sharing those windows' points among this yard's sessions would have
  overstated them 2 to 8 times. Use from another machine or from the web would
  not even leave a file to find. OpenAI's [page on usage
  limits](https://help.openai.com/en/articles/20001625-understanding-chatgpt-and-codex-usage-limits)
  adds that from December ChatGPT and Codex share one allowance, Instant chat
  aside.

### 3.3 What it says about 6.1 against 6.2

- **Per token they are priced alike.** The card says so, and on this login the
  window moved about alike per credit: 1.88 credits a point in the window that
  was nearly all 6.1, and 1.97 in the one that was nearly all 6.2. With windows
  spread from 1.46 to 2.27, that rules out a large difference, not a small one.
  OpenAI's pricing page estimates slightly more messages in a Plus 5-hour window
  on 6.2 Sol (17 to 180) than on 6.1 Sol (15 to 160).
- **In the two spans, the 6.2 builder did use the window faster**, about 1.7
  times: 24.5 points in 16.8 minutes against 15 in 17.4. It used 2.1 times the
  tokens (88 requests against 59, with longer contexts), on another bead.
- **Per bead the yard cannot say yet.** Since 4 December `codex-builders` has
  claimed 21 beads on 6.1 and 5 on 6.2. Medians per bead:

| | 6.1 (21 beads) | 6.2 (5 beads) |
|---|---:|---:|
| fresh input and output | 146k | 220k |
| cache reads | 4.9M | 13.0M |
| credits | 24 | 51 |

The two sets are not alike: 12 of the 6.1 beads are in the yardr depot and none
of the 6.2 ones are, and the 6.2 beads were rated harder. Among the footplate
beads alone, the medians at difficulty 2 are 38 credits (7 beads) against 51
(3 beads), and at difficulty 3 they are 32 (2) against 70 (2). That is a reason
to keep counting, not a finding.

### 3.4 What to build

Count it per bead, which the yard can do exactly. `yardr route report` already
sums each group's tokens per bead. A split by model needs one thing more, each
session's model, and today's claim records the group's model even where the bead
named its own. yardr-bmrn, already filed, makes the claim record the model the
session is started with, so the split depends on it. After that only the report
changes:

- `--by model` adds a MODEL column and a row for each model a group's sessions
  ran, as `--by depot` adds DEPOT. A session's model is the `reported` one of
  its `session_model_mismatch` event, else its claim's `model`, else `-`. The
  bead's `metadata.model` is not read, since an edit after the claim would
  rename what a session ran.
- `--by` takes both (`--by depot --by model`), because two models' beads can
  differ by depot, as they do here.
- Under `--by model`, a CACHED/BEAD column stands beside TOKENS/BEAD: the median
  cache reads per bead. Cache reads were 57% of the 6.1 builders' credits and
  67% of the 6.2 builders', and TOKENS leaves them out.

The report reads what the log still holds, so it answers for beads already
built. A claim logged before yardr-bmrn says the group's model even where the
bead named its own, which is question 4. A bead two models worked counts in
both rows. Tokens, failures and build times there are each model's own
sessions'; send-backs, review fixes and waits belong to the bead and show in
both.

```
$ yardr route report --by depot --by model --since 7d
GROUP           DEPOT              MODEL        ORIGINATOR  LABEL         BEADS  …  TOKENS/BEAD  CACHED/BEAD  TOKENS  …
codex-builders  footplate-android  gpt-6.1-sol  mckean      difficulty:2  7      …  150k         8M           1.1M    …
codex-builders  footplate-android  gpt-6.2-sol  mckean      difficulty:2  3      …  220k         12M          700k    …
```

The numbers in this sample are made up to show the layout.

## 4. Left out

- **Window points**, whether as a figure per session or group, a closing line
  such as "about 9 points of Codex 5h", or a flag on `yardr limits`. A point is
  worth 1.46 to 2.27 credits, and use the yard does not see can be most of a
  window.
- **Reading each request at count time** and keeping the window readings, which
  only points would need. The files are deleted 7 days after a session ends, so
  this cannot be done afterwards.
- **Splitting CREW by model.** `crew_usage` carries no model, and the question
  is about builders.
- **Cache reads in TOKENS.** The headline stays the new tokens that yardr-qbqq
  chose. The new column stands beside it, and only under `--by model`.
- **Merging a model's names.** A bead may name an alias such as `opus` where its
  group names a full id. The report shows each name as recorded, in rows of its
  own.
- **Other providers' windows.** None was tried. The split counts tokens, so it
  works for every harness the yard counts.

## 5. Open questions

1. **Build the split by model, or drop the bead?**
   (a) Build it: one bead in the report, after yardr-bmrn (a few lines in the
   store, already filed). It compares models per bead from the yard's own events
   as beads close, beside the SENT BACK and MEDIAN BUILD the report already
   shows.
   (b) Drop it: nothing is built, section 3.3 is the answer, and the next model
   switch is compared by hand.
   I would take (a).
2. **Show window points anyway, marked as an estimate?**
   (a) No.
   (b) Yes: each window's movement, shared by credits. It needs a rate table and
   a reading of every request at count time, and use outside the yard stays
   inside the figure: on 9 and 10 December it would have been 2 to 8 times too
   high. Cost: a design of its own and at least two beads.
   I would take (a).
3. **Weigh the report's counts by the rate card too?**
   (a) No: the report shows counts, `--json` has fresh, cached and output tokens
   apart for anyone who wants to weigh them, and 6.1 and 6.2 need no weights,
   being priced alike.
   (b) Yes: a rate per model in `harnesses/codex.yaml`, saying where and when it
   was read, and a CREDITS/BEAD column, which compares Sol with Luna in one
   figure. Cost: one more bead, a few lines in `internal/store` (which is at its
   line ceiling), and a table that ages (GPT-6 Sol charges a cached token a
   tenth of a fresh one, 6.1 Sol a twentieth); a model with no rate shows no
   figure.
   I would take (a).
4. **How should the report count claims made before yardr-bmrn?** Such a claim
   names the group's model even where the bead named its own, and nothing on it
   says so.
   (a) Take the claim's model as it stands. It costs nothing and is wrong only
   for beads that named a model. The events the log holds show one on this yard,
   yardr-5jw0 on 4 December, which named `opus`. Its builder sessions are
   recorded as `claude-opus-5-5`, an Opus as the bead asked. Its first review was
   started with `--model opus`, which Codex refused, so that claim's
   `gpt-6-luna` is wrong, but the session has no count. `--since` leaves older
   claims out.
   (b) Rebuild it from the log. An `updated` event that changes a bead's model
   keeps the old value, so the report can tell what the bead named at each claim.
   It costs more code in a file at its line ceiling, and a second rule for a
   session's model that has to agree with the claim's.
   I would take (a).

## 6. The beads it would become

1. **Split the route report by model** (if question 1 is (a); depends on
   yardr-bmrn).
   *Goal:* `yardr route report --by model` splits each group's rows by the model
   each session ran, with CACHED/BEAD beside TOKENS/BEAD, and
   `--by depot --by model` gives both columns. BY HARNESS, CREW and the best
   lines stay as they are.
   *Where to look:* `internal/cli/routereport.go` (the cell key that `byDepot`
   extends, `summarizeRouteEvents`, `bestBuilders`, the columns, the `--json`
   rows and the help text), the paragraph on `--by depot` in `docs/groups.md`,
   and `TestRouteReportByDepot` in `internal/cli/routereport_test.go`, which the
   new cases extend. The Go file is at its line ceiling (`sh .yardr/test sizes
   internal/cli/routereport.go`), so move the printing or the cell building into
   a new file first. Nothing in the store, the daemon or any event changes here.
   A session's model is, in order, the `reported` of its
   `session_model_mismatch` event, its claim's `model`, then `-`, and never the
   bead's `metadata.model`. The `failed` and `builds` tallies are kept per group
   and bead today, so under the split their keys need the session's model too.
   Claims made before yardr-bmrn follow question 4. Its (a) needs nothing. Its
   (b) takes what the bead named at the claim (the `was.metadata.model` of its
   first later `updated` event that changes it, else its current value) and
   falls back to the claim's model when that is empty.
   *Done when:* a report over two models in one group shows two rows, each with
   its own TOKENS/BEAD, CACHED/BEAD, FAILED and MEDIAN BUILD; a bead claimed
   while it named model A, then edited to name B and claimed again, counts in
   both rows, the first session under A and the later one under B; a bead that
   both models worked counts in both, as a bead two groups worked does; a
   session with a mismatch counts under the reported model; with question 4 (b),
   a claim that says the group's model while the bead named another counts under
   the named one; the best lines read the same as without `--by model`
   (`bestBuilders` sums cells, so a bead with rows under two models, and its
   send-backs and fixes, must count only once); `--by depot --by model` shows
   both columns; `--json` rows carry `model` (empty without `--by model`, as
   `depot` is) and `cached_per_bead`; and without `--by model` the text is as
   before.
2. **Give the report a CREDITS column** (only if question 3 is (b); depends
   on 1).
   *Goal:* a rate per model (credits per million fresh, cached and output
   tokens) in `harnesses/codex.yaml`, with where and when it was read, and
   CREDITS/BEAD beside CACHED/BEAD under `--by model`.
   *Where to look:* `harnesses/codex.yaml`; `Harness` in
   `internal/store/harness.go`, which `internal/agents/harness.go` loads the
   file into; and `internal/cli/routereport.go`. `internal/store` is at its line
   ceiling, so the field needs a raise or room made first
   (`docs/contracts/core.md`, Line ceilings).
   *Done when:* a test reads a rate from the harness file and gets the figure
   worked out by hand for a session's counts, `-` for a model with no rate, and
   the help text says the figure comes from the rate card and when it was read.

If question 2 is (b), it needs a design of its own before any bead.
