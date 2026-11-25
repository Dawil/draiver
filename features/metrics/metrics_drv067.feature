@cli @metrics @drv-067
Feature: draiver metrics — context tokens attributed to tool-call classes
  As an operator ranking codebase-accessibility work
  I want to know what share of an attempt's context went to reading code, searching,
  test output or draiver's own protocol commands
  So that "class X was N% of context tokens" can rank the follow-ups, per attempt, in
  aggregate, and before/after a change

  # The world (separate from the drv-054/057 worlds):
  #   widget-e  a repo; main is C0, then C1 (tagged context-change)
  #   drv-920   cut from C0 (before). Its transcript, request by request (prompt tokens):
  #               10000  the floor                          → unattributed 10000
  #               14000  after `draiver brief` (4000 chars)  → draiver 4000
  #               19000  after Read AGENTS.md (1000), Read src/widget.go (3000),
  #                      Grep (1000): one delta, three results → read 4000, search 1000
  #               21000  after `go test ./...` (2000)        → test 2000
  #               22000  after Edit src/widget.go (1000)     → edit 1000
  #               23000  after `draiver test --log` (1000)   → draiver 1000
  #               23500  no tool result in between           → unattributed 500
  #   drv-921   cut from C1 (after): the same, with a 1000-char brief (draiver 2000 of 20500)
  #   drv-922   cut from C1 (after): as drv-921

  Background:
    Given a drv-067 metrics world with mixed tool-call classes on widget-e

  Scenario: Per-attempt context tokens by class add up to the attempt's context growth
    When I run draiver "metrics drv-920 --compute --json"
    Then the row is computed under the current metrics_version
    And drv-920's context tokens and result chars are reported per class
    And drv-920's classes plus unattributed equal its context growth of 23500 tokens

  Scenario: The read class agrees with the per-file attribution
    When I run draiver "metrics drv-920 --compute --json"
    Then drv-920's read context tokens equal the sum of its files' context_tokens
    When I run draiver "metrics --codebase widget-e --compute --json"
    And I note the read context tokens summed over the drv-067 rows
    And I run draiver "metrics --codebase widget-e --stored --by file --json"
    Then the --by file context_tokens sum to the noted read context tokens

  Scenario: draiver commands are a draiver class and the test metrics are unchanged
    When I run draiver "metrics drv-920 --compute --json"
    Then drv-920 attributes its draiver brief and draiver test output to the draiver class
    And drv-920 still counts draiver test as a test run
    When I run draiver "metrics drv-920 --stored"
    Then the attempt view lists context by class with draiver and unattributed

  Scenario: The codebase aggregate reports each class's share of context
    When I run draiver "metrics --codebase widget-e --compute --json"
    Then the aggregate carries the per-class share median, p90 and total for widget-e
    When I run draiver "metrics --codebase widget-e --stored"
    Then the output shows a context share table with the draiver and unattributed classes

  Scenario: --split-at reports the class shares per cohort
    When I run draiver "metrics --codebase widget-e --compute --split-at context-change --json"
    Then the draiver share falls from the before cohort to the after cohort
    When I run draiver "metrics --codebase widget-e --stored --split-at context-change"
    Then the output shows a context share table per cohort
