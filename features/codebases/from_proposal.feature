@cli @drv-073
Feature: An accepted proposal becomes a ticket under a human-supplied ID
  drv-073 adds `draiver new <ID> --from-proposal <proposal>`. The human supplies
  the ID (typically one they just made in their own forge; draiver calls no
  forge). The spec is seeded from the proposal and records where it came from,
  the repo is the investigation's codebase, and the proposal is accepted as that
  ticket in the same step, so accepting and creating can't drift apart.

  Scenario: A proposal becomes a ticket with a seeded spec and provenance
    Given a data root with an investigation on a git repo
    When the agent proposes two interventions
    And a human creates ticket FORGE-17 from the first proposal
    And a human creates ticket FORGE-18 from the second proposal with its own title
    Then ticket FORGE-17 exists with the proposal's title, body and provenance
    And ticket FORGE-18 carries the title the human gave
    And proposal ls shows both proposals accepted as their tickets
    And draiver audit passes for the investigation and both tickets
    And nothing outside the data root was written

  Scenario: A settled proposal cannot become a ticket
    Given a data root with an investigation on a git repo
    When the agent proposes two interventions
    And a human creates ticket FORGE-17 from the first proposal
    And a human rejects the second proposal
    Then creating another ticket from the first proposal is refused
    And creating a ticket from the rejected proposal is refused
    And the agent cannot create a ticket from a proposal

  Scenario: A proposal accepted without a ticket cannot become one later
    Given a data root with an investigation on a git repo
    When the agent proposes two interventions
    And a human accepts the first proposal
    Then creating a ticket from the proposal accepted without one is refused

  Scenario: A null proposal cannot become a ticket
    Given a data root with an investigation on a git repo
    When the agent records a null proposal
    Then creating a ticket from the null proposal is refused
