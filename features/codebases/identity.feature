@cli @drv-069
Feature: Every local repo path is a codebase with a stored cb- ID
  drv-069 makes a codebase an entity: a local repo path (the string attempts
  record as `repo`) plus an ID draiver stores in the data root. IDs are
  `cb-<slug>`, and the `cb-` prefix is reserved so a codebase ID can never be
  confused with a ticket id.

  Scenario: Existing attempts' repo paths are listed as codebases without registration
    Given a data root whose attempts record two distinct repo paths
    When I run draiver codebase ls twice
    Then each distinct repo path is listed once with a cb- ID and its attempt count
    And both listings show the same IDs

  Scenario: codebase show accepts an ID or a path
    Given a data root whose attempts record two distinct repo paths
    When I run draiver codebase show by ID and by path
    Then both show the same ID, path and attempt count

  Scenario: An ID that could be confused with a ticket id is refused
    Given a data root whose attempts record two distinct repo paths
    When I try to create a ticket named cb-x and rename a codebase to a ticket-shaped ID
    Then both are refused with a message naming the cb- rule

  Scenario: draiver new on an unknown repo path registers a new codebase
    Given a data root whose attempts record two distinct repo paths
    When I run draiver new on a repo path no attempt records
    Then codebase ls lists the new path as a codebase
