@ui @drvweb-033
Feature: The web UI shows a codebase's investigations and triages their proposals
  drvweb-033 fills the codebase page's investigations slot and adds an
  investigation page: its framing, the metrics snapshot it was created from, a
  link to its attempt view, and its proposals. A human triages each unsettled
  proposal there. Accepting a proposal under a ticket ID runs `draiver new <ID>
  --from-proposal`, rejecting runs `draiver proposal reject`, and a null proposal
  ("no intervention recommended") is settled the same way. An accepted proposal
  links to its ticket.

  Scenario: The codebase page lists its investigations
    Given a board over a codebase with two investigations
    Then the codebase page lists both investigations with their state, proposal counts and settled counts
    And the codebase page offers the command that starts an investigation

  Scenario: The investigation page shows its framing, snapshot, attempt link and proposals
    Given a board over a codebase with two investigations
    Then the first investigation page shows its framing, metrics snapshot, attempt link and both proposals

  Scenario: Accepting a proposal creates its ticket and settles the proposal
    Given a board over a codebase with two investigations
    When I accept the first proposal as ticket W33-1 on the investigation page
    Then ticket W33-1 exists, created from the first proposal
    And the investigation page shows the first proposal accepted with a link to ticket W33-1

  Scenario: Rejecting a proposal records the reason
    Given a board over a codebase with two investigations
    When I reject the second proposal with a reason on the investigation page
    Then the investigation page shows the second proposal rejected with the reason

  Scenario: Settling a null proposal finishes the investigation
    Given a board over a codebase with two investigations
    When I accept the null proposal on the second investigation page
    Then the second investigation is Done
    And the codebase page shows the second investigation Done with its proposal settled

  Scenario: Accepting under an ID that already exists fails visibly and settles nothing
    Given a board over a codebase with two investigations
    And a ticket W33-TAKEN already exists
    When I accept the first proposal as ticket W33-TAKEN on the investigation page
    Then the accept is refused on the page because W33-TAKEN already exists
    And the first proposal is still open and W33-TAKEN is unchanged
