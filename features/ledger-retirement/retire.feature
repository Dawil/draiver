@drv-075
Feature: The belief store is retired, and what the ledgers held is carried into investigations
  drv-075 retires the drv-037 `type: codebase` ledger. Codebase knowledge belongs
  in the repo, reached through investigations and their proposals. The retirement
  is graceful: `draiver investigation migrate-ledgers` turns each ledger's live
  beliefs into the starting input of a new, unstarted investigation on the ledger's
  codebase and archives the ledger, keeping its log. Nothing branches on the ledger
  type any more, while per-ticket continuity (a ticket's own log, supersede, brief
  and recall) is unchanged.

  @cli
  Rule: The migration creates one investigation per ledger and archives the ledger

    Scenario: Each ledger's live beliefs become an investigation's starting input
      Given a data root with two codebase ledgers and an ordinary ticket
      When the drv-075 ledger migration runs
      Then each ledger has one investigation listing its live beliefs and none of its superseded ones
      And each ledger is archived with its log still auditable, and the ordinary ticket is untouched

    Scenario: Running the migration again does nothing new
      Given a data root with two codebase ledgers and an ordinary ticket
      When the drv-075 ledger migration runs
      And the drv-075 ledger migration runs again
      Then the second migration creates no investigation and reports both ledgers as already migrated

  @cli
  Rule: The ledger type can no longer be created

    Scenario: draiver new refuses the codebase type and points at investigations
      Given an empty drv-075 data root
      Then draiver new with type codebase is refused with a pointer to investigations

  @ui
  Rule: The board and its metrics work with no ledger special case

    Scenario: The board has no Ledgers view and a legacy ledger renders as an ordinary card
      Given a drv-075 board over a migrated ledger and a legacy unmigrated ledger
      Then the board shows no Ledgers view, the migrated ledger is off the board and the legacy ledger is an ordinary card with flow metrics

  @cli
  Rule: Per-ticket brief and recall behave as before

    Scenario: An ordinary ticket's brief and recall carry its own facts and no codebase beliefs
      Given an ordinary ticket with a superseded decision on a repo that also has a codebase ledger
      Then the ticket's brief lists its own live facts and no ledger, and recall walks the supersession chain
