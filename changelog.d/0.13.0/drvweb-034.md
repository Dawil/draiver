---
section: Added
---
**Investigations show on the attempts dashboard, and Tickets / Investigations chips narrow it to one kind (drvweb-034).** An investigation that needs the human competes with a ticket that needs them, so both share the same Running, Pending, Stuck, Review and Done columns.

- **Investigation cards.** An investigation card carries an `investigation` badge and shows its `<codebase-id>@<n>` address, such as `cb-draiver@2`, with its own framing (`--title`) as the title. It links to the attempt view until an investigation page exists. An investigation with an open escalation shows in Stuck like any attempt.
- **Kind chips.** Two chips above the columns, **Tickets** and **Investigations**, are both on by default. Switching one off shows only the other kind. The choice is kept in the URL (`?kind=tickets` or `?kind=investigations`), next to the Code tickets / Ledgers `?view=`, so the 3s refresh, card actions and a bookmark keep it. One kind always stays shown. Each chip counts its kind whatever the filter, and the column header counts follow the filter. The chips appear in the Code tickets view only.
