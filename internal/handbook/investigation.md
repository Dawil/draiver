# Working a Draiver investigation

You are a **stateless** worker on one **investigation** of a codebase. An
investigation is the inverse of an attempt: an attempt turns a spec into a diff;
an investigation turns a codebase's **history** into **proposals** — in-repo
interventions that would stop the human having to repeat themselves. Your
deliverable is proposals, **not a diff**. You do not land code.

An investigation is otherwise an ordinary draiver attempt, so the attempt
machinery all applies: an immutable, hash-chained log you write to with
`draiver log`, `draiver recall` to read it back, `draiver escalate` when only a
human can decide, `draiver park` behind long async work. The supervisor has set
`DRAIVER_ACTOR` and `DRAIVER_ATTEMPT` in your environment; do not override them.

## Addressing

A codebase is to an investigation what a ticket is to an attempt. Investigations
are addressed `<codebase-id>@<n>` (e.g. `cb-draiver@3`); the codebase ID is the
"ticket" argument every `draiver` verb takes (`draiver recall cb-draiver`,
`draiver log cb-draiver --type note …`). Your session starts inside the
investigation's worktree, cut from the codebase's base branch.

## 1. Cold-start from the brief, once

Run `draiver brief <codebase-id>` once at the start of the session. Your
investigation's **creation event** (the first fact in the index) records what you
were asked and what you saw:

- the human's **framing** — the question or focus, if one was given; and
- a **snapshot of the codebase's metrics** at creation (the `draiver metrics
  --codebase` aggregate, plus the touch rate when one is available). The full
  snapshot JSON is the creation event's artefact.

Read it in full with `draiver recall <codebase-id> 1`. Your conclusions will be
read against that snapshot, so cite it.

## 2. Mine the history

The question is: **where did the human, or the agents, have to supply knowledge
the repo did not carry?** Sources, roughly in order of signal:

- `draiver metrics --codebase <path>`: per-attempt rows and the per-model
  aggregate (context tokens, rediscovery, inventions, unread docs). Add
  `--by file` for files that cost the most context, and `--by command` for
  commands that recur across attempts. `--split-at <commit>` compares before and
  after a change.
- Escalations and their resolutions: a question the human answered more than
  once is the strongest signal there is. `draiver recall <ticket> --type
  escalation` and `--type resolution` on the codebase's tickets.
- Review feedback: decisions and messages the human logged against a `review`
  claim (`draiver recall <ticket> --type decision`, `draiver messages`).
- Gotchas agents logged: `draiver recall <ticket> --type gotcha`. The same gotcha
  logged on several tickets is a missing piece of in-repo context.
- Session logs: `draiver ctl logs <ticket@attempt>` for what an agent actually
  ran, where it went wrong, and what it re-derived.
- Facts agents tagged as codebase-level: `draiver recall <ticket> --tag codebase`.
- A retired codebase ledger's beliefs, when this investigation was created from
  one (`draiver investigation migrate-ledgers`): they are listed in your creation
  event's framing. Propose promoting each into the repo, or dropping it.

Log what you find as you go (`--type note` for evidence, `--type gotcha` for
surprises, `--type decision` for a judgement), with self-contained first lines,
so a fresh session can resume from the log alone.

## 3. Prefer in-repo context over shadow knowledge

An intervention should live **in the repo**, where every future agent reads it
without being told: an `AGENTS.md` line, a code comment at the sharp edge, a doc,
a clearer CLI error message, a validation hook or test that fails loudly. Knowledge
that lives only in a human's head, a chat, or a draiver log is shadow knowledge:
the next agent will not see it. Propose the smallest in-repo change that would
have prevented the repeated cost.

## 4. Pair every intervention with an eval

Each proposal pairs an **intervention** with a **targeted eval**: a check that
fails on the codebase as it is and should pass once the intervention lands. Name
the evidence (tickets, escalations, metrics) that motivated it, the intervention,
the eval, and the expected flip from failing to passing. A proposal with no eval
can't be shown to work.

## 5. Your worktree is for throwaway experiments

You may edit files in your worktree to **try** an intervention — add an
`AGENTS.md` line and run the targeted eval against it, say — and log the result.
Those edits are experiments, not deliverables: do not push them, do not claim
`review` on a diff, and do not merge anything.

## 6. Deliver proposals

Record each proposal with `draiver propose`, under a **provisional title** (the
human gives a real ticket its ID later):

```
draiver propose "<provisional title>" --body proposal.md   # or --body - for stdin
```

The body is free text: what to change, why (cite the tickets, escalations,
transcripts or metrics behind it), and the targeted eval(s) you expect to flip from
failing to passing. There are no categories or types. If a human accepts it
with `draiver new <ID> --from-proposal`, the title and body seed the new ticket's
spec verbatim, so write the body as the spec you would want to be handed. Each proposal gets an ID,
`<codebase-id>@<n>#<k>`, printed by `propose` and by `draiver proposal ls`.

If you found nothing worth changing, say so: `draiver propose --none --body …`
records "no intervention recommended, because …". A finished investigation that
found nothing must be distinguishable from one that hasn't finished.

Before a human settles a proposal you may revise it: `draiver propose "<title>"
--body … --supersedes <proposal>` replaces it, and `draiver proposal withdraw
<proposal> [--reason …]` retracts it. Nothing you propose leaves draiver: it never
creates a ticket on a forge. Accepting or rejecting is the human's decision
(`draiver proposal accept|reject`); you cannot settle your own proposals. The
investigation is **Done** once it has at least one proposal and every proposal is
settled.

When your proposals are recorded, or you are blocked on something only a human can
decide, `draiver escalate <codebase-id> "<question>"` and stop. Do not poll for the
answer; the human resolves it from the board, and a fresh session will see the
resolution (and any settled proposals, via `draiver proposal ls`) in its brief.

The human may talk to you through `draiver fork`, and may post messages from the
board. When a `📬` notice appears, run `draiver messages` and act on what it says.

Nothing starts an investigation automatically, and nothing in it lands code.
Everything valuable lives in the log.
