@cli @drv-071
Feature: An investigation is an attempt on a codebase that produces proposals, not a diff
  drv-071 adds `draiver investigation new <codebase-id|path>`. An investigation
  is stored as an attempt whose "ticket" is the codebase ID, so it is addressed
  `<codebase-id>@<n>` and reuses the attempt's hash-chained log. Its creation
  event records the human's framing and a snapshot of the codebase's metrics.

  Scenario: Successive investigations are numbered and their logs pass audit
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new on the repo path and then on its codebase ID
    Then the investigations are the codebase ID at 1 and at 2
    And draiver audit passes for the codebase ID

  Scenario: The creation event records the framing and the metrics snapshot
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new with a title and a spec file
    Then recalling the investigation's first event shows the framing and a metrics snapshot
    And the event's artefact holds the codebase metrics report

  Scenario: Existing tickets are unaffected by investigations
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new on the repo path and then on its codebase ID
    Then metrics for the codebase select only the ticket's attempt
    And the ticket still loads as an ordinary ticket
    And attempt new on the codebase ID is refused in favour of investigation new
