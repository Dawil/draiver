@cli @drvctl-063
Feature: The control plane accepts investigation targets, <codebase-id>[@n]
  drvctl-063: wherever the CLI takes `<ticket>[@attempt]` it also takes
  `<codebase-id>[@n]`, an investigation (drv-071). A bare codebase ID names its
  latest investigation, as a bare ticket names its latest attempt. The two forms
  cannot collide because the cb- prefix is reserved for codebase IDs (drv-069).

  Scenario: ctl and fork accept an investigation target
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new on the repo path and then on its codebase ID
    Then ctl status takes the codebase ID at 1, and the bare codebase ID names investigation 2
    And ctl logs and ctl stop take the codebase ID at 1
    And ctl start resolves the codebase ID at 1 and then asks for a running ctl up
    And fork prints the plan-mode fork of the investigation's session

  Scenario: The agent-side verbs work on an investigation
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new on the repo path and then on its codebase ID
    Then an agent can log, escalate, read messages and brief on the codebase ID at 1

  Scenario: Ticket targets are unchanged and a bad target names both forms
    Given a data root with a ticket attempt on a git repo
    When I run draiver investigation new on the repo path and then on its codebase ID
    Then the ticket resolves exactly as before, bare and with an attempt
    And unknown and malformed targets are refused naming both target forms
