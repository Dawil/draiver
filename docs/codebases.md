# Codebases

A **codebase** is a local repo path that attempts target, plus an ID that draiver
stores for it (drv-069). Later tickets attach things to it: a show page
(drvweb-032), a touch-rate metric (drv-070) and investigations (drv-071), which
are addressed `<codebase-id>@<n>` (see [Investigations](#investigations)).

This is not the `type: codebase` belief-ledger *ticket* (drv-037), a ticket
type that drv-075 retired: see [Retired codebase ledgers](#retired-codebase-ledgers).

## Identity is the path

A codebase *is* a local repo path: the same string an attempt records as `repo`
in its `attempt.md`. Remotes and root commits play no part. Paths are compared
after trimming and `filepath.Clean`, so `/src/app/` and `/src/app` are the same
codebase. A relative path such as `.` is kept as recorded.

## IDs

Each codebase has a **stored** ID, of the form `cb-<slug>`:

- The slug is derived from the path's last element when the codebase is
  registered: lowercased, each run of characters other than `a-z0-9` becomes one
  `-`, capped at 40 characters (`/home/u/Garden_Sim` → `cb-garden-sim`). If that
  ID is taken, by another codebase or by an existing ticket directory, the next
  free `cb-<slug>-2`, `cb-<slug>-3` … is used.
- The ID is stored and never re-derived. Renaming it with `draiver codebase
  rename` doesn't change the path, and a later move of the path wouldn't change
  the ID.
- **The `cb-` prefix is reserved.** No ticket id may start with `cb-` (any case):
  `draiver new cb-…` is refused. A codebase ID must match
  `cb-[a-z0-9]+(-[a-z0-9]+)*` and must not equal an existing ticket directory.
  `codebase add --id` and `codebase rename` refuse anything else, and the error
  quotes the rule. That is how `<codebase-id>@<n>` can never be read as
  `<ticket>@<attempt>`.

## Registration

Registration is automatic, idempotent and deterministic:

- `draiver codebase ls`, `show` and `rename` first register every repo path
  recorded by an attempt under the data root, and every key of the config's
  `repos` map. New paths are taken in sorted order, so two data roots with the
  same paths get the same IDs. Codebases that are already registered keep their
  IDs.
- `draiver new` and `draiver attempt new` register their `--repo` if it is new,
  and print `registered codebase cb-… for …`.
- `draiver codebase add <path> [--id cb-…]` registers a path explicitly.
- The web UI's codebase pages (`/codebases`, `/codebases/<id>`) register the
  same paths as `codebase ls` when they load. The attempt page only reads the
  registry: an attempt whose path isn't registered yet links to the list page
  instead of a show page.

## Storage

The registry is `<data-root>/codebases.json` (`{"codebases": [{"id", "path",
"registered"}]}`), written atomically under an flock on `codebases.json.lock`.
It is a file, not a directory, because every subdirectory of the data root is
read as a ticket. It is durable data, so back it up with the root: an ID set
with `rename` exists only there.

Per-repo *settings* (default remote, branch, test rung, …) stay in
`config.Repos`, keyed by the same path.

## CLI

```
draiver codebase ls [--json]                 # ID, attempts, path
draiver codebase show <id|path> [--json]     # id, path, attempts
draiver codebase add <path> [--id cb-…]
draiver codebase rename <id|path> <new-id>
```

`--json` prints `[{"id", "path", "attempts"}]` for `ls` and one object for
`show`. `attempts` counts the attempt directories that record the path.

## Web UI

drvweb-032 gives codebases two pages, reached from the board's **Codebases** link:

- **`/codebases`** has one row per registered codebase: its ID, path, number of
  attempts, number landed in Done, and the date of its latest attempt. The counts
  leave out investigations, as `metrics --codebase` does, so they can differ from
  `codebase ls`.
- **`/codebases/<id>`** hosts the **repo-settings panel**: remote, branch, test
  rung, review env, overlay, and the global `overlay_dir`. A blank field leaves the
  stored value alone and a changed one is written; the panel flashes Saved. The
  form posts to `/codebases/<id>/repo-settings`. The page also lists the codebase's
  attempts, newest first, linking to each attempt page, and has an empty slot for
  touch rate (drv-070). Its **Investigations** section (drvweb-033) lists the
  codebase's investigations, newest first, with framing, state, number of live
  proposals and how many are settled. It offers the `draiver investigation new`
  command to copy: investigations are started by hand only.
- **`/codebases/<id>/investigations/<n>`** (drvweb-033) is one investigation: its
  framing, the metrics snapshot from its creation event (the full
  `metrics-snapshot.json` in a disclosure), a link to its attempt page (transcript,
  log, and the fork command when there is a session), and its proposals. Each
  unsettled proposal has two triage forms:
  - **Accept** takes the ticket ID you type and runs `draiver new <ID>
    --from-proposal <proposal>`. A null proposal ("no intervention recommended")
    needs no ID: Accept agrees that nothing needs doing, as `proposal accept` does.
  - **Reject** takes an optional reason and runs `proposal reject --reason`.

  The web calls the same gateway functions as the CLI (`repo.NewFromProposal`,
  `repo.SettleProposal`), so the checks and events are identical. A refusal (an ID
  that already exists, an invalid ID, a proposal settled meanwhile) re-renders the
  page with the error beside the proposal and writes nothing. An accepted proposal
  links to its ticket and shows that ticket's state, so the chain from
  investigation to ticket to landed is visible.

The attempt page no longer hosts the editor. Its Provenance tab shows the repo
settings read-only and links to the codebase page, and the attempt header links to
the codebase too.

## Investigations

An **investigation** (drv-071) is the inverse of an attempt. An attempt turns a
spec into a diff. An investigation turns a codebase's history (session logs,
escalation resolutions, review feedback and metrics) into **proposals**:
in-repo interventions, each paired with an eval, that would stop the human
repeating themselves. Proposals and the rule for finishing an investigation
(drv-072) are described under [Proposals](#proposals).

An investigation runs, can need the human, produces something and ends, so it
**is** an attempt. It reuses the attempt's log, hash chain, transcript,
worktree, park/escalate, fork and metrics. What's different is kept small:

| | ticket attempt | investigation |
|---|---|---|
| address | `<ticket>@<n>` | `<codebase-id>@<n>` |
| stored at | `<data>/<ticket>/attempts/<n>/` | `<data>/<codebase-id>/attempts/<n>/` |
| type (container `spec.md`) | `ticket` (default) | `investigation` |
| created by | `draiver new`, `draiver attempt new` | `draiver investigation new` only |
| system-prompt append | the ticket handbook (or `append_system_prompt_file`) | the investigation protocol |
| deliverable | a diff, claimed with `review` | proposals (drv-072). The worktree is for throwaway experiments only |
| Done when | a `done` event (landed / closed) | it has at least one proposal and every proposal is settled |
| in `draiver metrics --codebase` | yes | no: it reads the codebase's history rather than changing it, and it snapshots this aggregate |

### Creating one

```
draiver investigation new <codebase-id|path> [--title "question"] [--spec framing.md]
                                             [--tool …] [--model …] [--base …]
```

- The argument is a codebase ID or a repo path. A path that isn't registered yet
  is registered first, as `attempt new --repo` does.
- Investigations are numbered per codebase: `cb-app@1`, then `cb-app@2`, … On disk
  the attempt ids are zero-padded (`0001`), as for tickets. Any target that takes
  `ticket@attempt` maps an all-digit attempt to its padded id, so `cb-app@1` and
  `cb-app@0001` are the same investigation.
- Nothing starts an investigation automatically. It is run headless by `ctl
  start <codebase-id>@<n>` like any attempt, and the human talks to it with
  `draiver fork`.

### Targeting one

Every verb that takes a `<ticket>[@attempt]` target also takes
`<codebase-id>[@n]` (drvctl-063): `ctl enable/disable/start/stop/restart/status/logs`,
`fork`, `brief`, `recall`, `log`, `escalate`, `park`, `messages` and `resolve`.

- The forms can't be confused: only codebase IDs start with `cb-`.
- A bare codebase ID names its latest investigation, as a bare ticket names its
  latest attempt. `--attempt` or `$DRAIVER_ATTEMPT` overrides that in both cases,
  which is how an investigation session's own `draiver log <codebase-id> …` lands
  on its own log.
- A target that names nothing is refused with a message that names both forms. A
  registered codebase with no investigations yet gets the `investigation new`
  command, and `<codebase-id>@<n>` for a missing `n` lists the investigations that
  exist. `x@`, `@1` and `a@b@c` are refused as malformed.
- `ctl start --new-attempt` and `ctl restart --new-attempt` are refused on an
  investigation, as `attempt new` is: a new investigation needs the framing and
  snapshot that only `investigation new` records.

### The creation event

The investigation's genesis `created` event records what it was asked and what it
saw, so its conclusions can be read against them:

- **Framing**: the optional `--title` (also the event's headline,
  `Investigation cb-app@1 started: <title>`) and the contents of `--spec`.
- **Metrics snapshot**: a summary line in the body, with the full report as the
  event's artefact `metrics-snapshot.json`:

  ```
  {"taken", "codebase": {"id", "path"},
   "touch_rate": null, "touch_rate_note",      # drv-070's touch rate, once it exists
   "metrics": <draiver metrics --codebase PATH --stored --json>,
   "metrics_error"}                            # set instead of metrics when it failed
  ```

  The snapshot reads stored metrics only and never computes, so creation is
  cheap. If the report can't be built (the path isn't a git working tree, say),
  the reason is recorded and the investigation is still created.

`draiver recall <codebase-id>@<n> 1` shows the event in full.

### The container

`<data>/<codebase-id>/spec.md` is written by the first `investigation new` on a
codebase, with `type: investigation`. It isn't a unit of work. It only marks
every attempt under it as an investigation. Because the `cb-` prefix is reserved,
no ticket can take that directory. Some refusals keep the container consistent:

- `draiver attempt new <codebase-id>` is refused. Use `investigation new`, which
  records the framing and snapshot.
- `draiver new --type investigation` is refused.
- `draiver codebase rename` is refused for a codebase that has investigations,
  because they are stored and addressed under its ID.

On the board an investigation shows as an ordinary attempt card. Its own page is
under its codebase (drvweb-033, see [Web UI](#web-ui)). `codebase ls` counts its attempts
alongside the codebase's ticket attempts.

### The investigation prompt

When the daemon brings an investigation's session up, it passes the
investigation protocol (`internal/handbook/investigation.md`) as the agent's
`--append-system-prompt`, in place of the ticket handbook. Like the handbook, it
contains no per-investigation data, so it caches as a shared prefix. It covers:

- what an investigation is for;
- how to mine history: `draiver metrics --codebase` (with `--by file|command`),
  `ctl logs`, and escalation, resolution, review and gotcha text;
- why in-repo context (AGENTS.md lines, comments, docs, CLI error messages,
  validation hooks) is preferred over shadow knowledge;
- that each intervention is paired with a targeted eval that should flip from
  failing to passing (drv-074);
- that the deliverable is proposals, not a diff, and that the worktree is for
  throwaway experiments.

### Proposals

An investigation's deliverable is a set of recommended tickets: **proposals**
(drv-072). draiver avoids coupling to Jira, GitHub or Forgejo, so a proposal never
creates a ticket anywhere by itself. It lives on the investigation's own log under a
**provisional title** until a human settles it. Nothing is written outside the data
root and no forge is called.

```
draiver propose "<provisional title>" --body <file|->     # the agent, in its session
draiver propose --none --body <file|->                     # "no intervention recommended, because …"
draiver propose "<title>" --body … --supersedes <proposal> # revise an unsettled proposal
draiver proposal withdraw <proposal> [--reason …]          # retract an unsettled proposal
draiver proposal ls [<codebase-id>[@<n>]] [--json]         # one investigation, a codebase, or all
draiver new <ID> --from-proposal <proposal> [--title …]   # a human: accept + create the ticket
draiver proposal accept <proposal>                         # a human: accept without a ticket
draiver proposal reject <proposal> [--reason …]            # a human
```

- **Body.** Free text: what to change, why (citing the touches, transcripts or
  metrics behind it), and the targeted eval(s) expected to go from failing to
  passing. There are deliberately no intervention categories or types.
- **Which investigation.** `propose` and `withdraw` default to the supervised
  session's own attempt; outside one, pass `--investigation <codebase-id>@<n>`.
  Either must be an investigation.
- **IDs.** A proposal is `<codebase-id>@<n>#<k>`, where `k` is the seq of its
  `proposal` event: draiver-assigned, stable, and readable with `draiver recall
  <codebase-id>@<n> <k>`. Never a forge ID. `#<k>` alone works where the
  investigation is already known.
- **Null proposal.** `--none` records a proposal headed `No intervention
  recommended`, whose body says why. It is settled like any other, so a finished
  investigation that found nothing can be told apart from one that hasn't
  finished. Accepting it agrees nothing needs doing.
- **Accept is a state.** Accepting settles a proposal; nothing else is needed for
  the Done rule. There are two ways to accept, and a proposal is accepted once:
  - `draiver new <ID> --from-proposal <proposal>` (drv-073) accepts an open,
    non-null proposal **and** creates its ticket, in one step (see below).
  - `proposal accept` accepts without a ticket: for a null proposal, or one you
    agree with but won't track as a ticket. Once accepted this way it can't
    become a ticket later; `accept` says so.
- **Settling is human.** `accept` and `reject` refuse an `agent:*` actor, so an
  investigation can't settle its own recommendations. A proposal can be settled,
  withdrawn or superseded once: a settled one refuses another verdict, a
  withdrawal or a revision.
- **Reasons.** A rejection's `--reason` (and a withdrawal's) is recorded in the
  event body and shown by `proposal ls`.

#### From proposal to ticket

```
draiver new <ID> --from-proposal <codebase-id>@<n>#<k> [--title "…"] [--base …] [--tool …] [--model …]
```

`<ID>` is supplied by the human, typically one just made in their own forge.
draiver never invents or creates forge IDs and calls no forge. In one step it:

1. creates the ticket and its first attempt. The spec's title is the provisional
   title unless `--title` overrides it, and its body is the proposal's body. The
   repo is the investigation's codebase (its registered path), so `--repo` and
   `--spec` are refused.
2. records provenance in the spec frontmatter: `proposal: <codebase-id>@<n>#<k>`
   and `investigation: <codebase-id>@<n>`. That lets the codebase page follow the
   chain from investigation to intervention to before/after results.
3. writes one `proposal-accept` event on the investigation's log, with `new_ticket:
   <ID>`. `proposal ls` shows `accepted → <ID>` (`"ticket"` in `--json`).

It is refused, writing nothing, for a proposal that is already settled (accepted,
with or without a ticket, or rejected), withdrawn, superseded or null, and for an
`agent:*` actor. If the acceptance can't be written, the new ticket is removed
again, so accepting and creating can't drift apart.

The events, all on the investigation's hash-chained log (so `draiver audit`
verifies them like any other):

| event | written by | carries |
|---|---|---|
| `proposal` | `propose` | first line: the provisional title; then the body. `outcome: none` for a null proposal; `supersedes: [k]` when it revises one |
| `proposal-accept` | `proposal accept`, `new --from-proposal` | `refs: [k]`; `new_ticket: <ID>` when `new --from-proposal` wrote it |
| `proposal-reject` | `proposal reject` | `refs: [k]`; the reason beneath the headline |
| `proposal-withdraw` | `proposal withdraw` | `refs: [k]`, `supersedes: [k]`; the optional reason |

A superseded or withdrawn proposal leaves the brief's live index (it is retired
with `supersedes`) but stays on the log; `proposal ls` still lists it with its
status.

#### The done rule

An investigation is **Done when it has at least one live proposal and every live
proposal is settled** (accepted or rejected). Withdrawn and superseded proposals
don't count. So:

- no proposals → not Done (an investigation that hasn't reported can't finish);
- some proposals unsettled → not Done;
- every proposal settled, including a single settled null proposal → Done.

This is the derived state (`project.LoadAttempt`), so the board, `status`, `proposal
ls` and the reconciler all see it. An investigation's Done comes only from this
rule: a `done` event on its log is ignored. A new proposal after it is Done
reopens it.

## Retired codebase ledgers

The drv-037 `type: codebase` ledger was a belief store: a ticket whose log held
facts about a repo, surfaced in other tickets' briefs (see
[`belief-store.md`](./belief-store.md)). drv-075 retired it. Codebase knowledge
belongs in the repo (AGENTS.md, comments, docs, CLI errors, hooks), reached
through investigations and their proposals, not in a second store beside it.

- `draiver new X --type codebase` is refused, pointing here.
- The brief no longer lists a repo's ledgers. Per-ticket continuity is
  unchanged: a ticket's own log, supersede, `brief` and `recall` across its
  attempts still carry one session's memory to the next.
- The board has no Ledgers view, and nothing in draiver treats a ledger
  specially. A spec still carrying `type: codebase` loads as an ordinary ticket,
  so its log stays readable.

To carry what existing ledgers hold forward, run:

```
draiver investigation migrate-ledgers [--dry-run]
```

For each `type: codebase` ticket it:

1. collects the ledger's **live** beliefs: the `decision`, `gotcha`, `note` and
   `resolution` facts that nothing supersedes, across every attempt of the
   ledger;
2. creates one investigation on the codebase of the ledger's repo (its first
   attempt's `repo`, registered if new), whose framing lists each belief with
   its provenance (`<ledger>@<attempt> #<seq>`) and asks for each to be promoted
   into the repo or dropped. The investigation is created, **not** started;
3. logs a note tagged `ledger-migrated` on the ledger naming the investigation,
   and archives every attempt of the ledger. Nothing is deleted, so the ledger's
   logs stay auditable (`draiver recall <ledger>@<attempt> --all`).

Running it again does nothing new: a ledger carrying the `ledger-migrated` note
is reported as already migrated.
