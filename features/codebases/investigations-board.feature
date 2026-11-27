@ui @drvweb-034
Feature: Investigations share the attempts dashboard, filtered by Tickets / Investigations chips
  drvweb-034: an investigation (drv-071) competes for the human's attention with
  tickets, so it sits on the same dashboard columns, marked as an investigation and
  addressed `<codebase-id>@<n>`. Two chips at the top, Tickets and Investigations,
  both on by default, narrow the board to one kind. The choice lives in the URL
  (`?kind=`) like the Code tickets / Ledgers view, and the column counts respect it.

  Scenario: A mixed dashboard shows tickets and investigations side by side
    Given a dashboard with ordinary tickets and two investigations of a codebase
    Then the default dashboard shows both kinds with both chips on
    And each investigation card is marked and addressed codebase-id at n

  Scenario: The Investigations chip alone shows only investigations
    Given a dashboard with ordinary tickets and two investigations of a codebase
    When I switch the Tickets chip off
    Then the dashboard shows only investigations with counts to match

  Scenario: The Tickets chip alone shows only tickets
    Given a dashboard with ordinary tickets and two investigations of a codebase
    When I switch the Investigations chip off
    Then the dashboard shows only tickets with counts to match

  Scenario: An investigation with an open escalation shows in Needs-me
    Given a dashboard with ordinary tickets and two investigations of a codebase
    Then the escalated investigation is in the Stuck column
