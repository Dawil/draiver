---
section: Added
---
**The web UI has an investigation page, where you accept or reject proposals (drvweb-033).** The codebase page's Investigations section now lists the codebase's investigations, with their framing, state, number of proposals and how many are settled. It also offers the `draiver investigation new` command to copy, because investigations are only started by hand.

- **Investigation page.** `/codebases/<id>/investigations/<n>` shows the investigation's framing, the metrics snapshot it was created from, a link to its attempt page (transcript, log, fork command), and its proposals.
- **Triage.** On each unsettled proposal, **Accept** takes a ticket ID and runs `draiver new <ID> --from-proposal <proposal>`. **Reject** takes an optional reason and runs `draiver proposal reject`. A null proposal ("no intervention recommended") is accepted without an ID, so the investigation can finish. If the ID already exists, or the accept is refused for any other reason, the error is shown beside the proposal and nothing is written.
- **Links.** An accepted proposal links to its ticket and shows that ticket's state.
- **Shared code.** The checks and writes behind `new --from-proposal` and `proposal accept|reject|withdraw` moved from `cmd/` into the `internal/repo` gateway, so the CLI and the web UI run the same code.
