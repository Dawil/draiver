---
section: Added
---
**Every `<ticket>[@attempt]` target now also takes an investigation, `<codebase-id>[@n]`, with refusals that name both forms (drvctl-063).** `ctl start/stop/restart/status/logs/enable/disable`, `fork`, `brief`, `recall`, `log`, `escalate`, `park`, `messages` and `resolve` all accept `cb-app@1`. A bare `cb-app` names its latest investigation, as a bare ticket names its latest attempt, and `--attempt`/`$DRAIVER_ATTEMPT` overrides that in both cases.

- **Clearer refusals.** An unknown ticket or codebase is refused with a message that names both target forms. A registered codebase with no investigations points at `draiver investigation new`, and a missing `cb-app@9` lists the investigations that exist. `x@`, `@1` and `a@b@c` are now refused as malformed; before, `x@` quietly meant the latest attempt.
- **`escalate` and `resolve` take an explicit attempt.** `escalate cb-app@1 "…"` and `resolve cb-app@1 3 "…"` now work like `log`. Before, they took only a bare ticket plus `--attempt`.
- **No forked investigations.** `ctl start --new-attempt` and `ctl restart --new-attempt` are refused on an investigation, as `attempt new` already was. A new investigation needs the framing and metrics snapshot that only `investigation new` records.

Ticket targets resolve exactly as before. See "Targeting one" in `docs/codebases.md`.
