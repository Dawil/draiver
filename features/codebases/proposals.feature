@cli @drv-072
Feature: Investigations raise proposals that a human accepts or rejects
  drv-072 adds `draiver propose` (and `propose --none`) for the investigation's
  agent, and `draiver proposal ls|accept|reject|withdraw`. Proposals are events
  on the investigation's own log, addressed `<codebase-id>@<n>#<k>`, and never
  create a ticket anywhere. An investigation is Done when it has at least one
  proposal and every proposal is settled.

  Scenario: Proposals are recorded, settled with a reason, listed and audited
    Given a data root with an investigation on a git repo
    When the agent proposes two interventions
    And a human accepts the first proposal and rejects the second with a reason
    Then proposal ls shows the accepted proposal and the rejection reason
    And draiver audit passes for the investigation
    And nothing outside the data root was written

  Scenario: The investigation is Done only once every proposal is settled
    Given a data root with an investigation on a git repo
    Then the investigation with no proposals is not Done
    When the agent proposes two interventions
    And a human accepts the first proposal
    Then the investigation with an unsettled proposal is not Done
    When a human rejects the second proposal
    Then the investigation is Done

  Scenario: A settled null proposal alone finishes an investigation
    Given a data root with an investigation on a git repo
    When the agent records a null proposal
    Then the investigation with no proposals settled is not Done
    And the agent cannot accept its own proposal
    When a human accepts the null proposal
    Then the investigation is Done

  Scenario: The agent revises and withdraws proposals before they are settled
    Given a data root with an investigation on a git repo
    When the agent proposes two interventions
    And the agent supersedes the first proposal and withdraws the second
    Then proposal ls shows the first superseded and the second withdrawn
    And the investigation with only the revision unsettled is not Done
