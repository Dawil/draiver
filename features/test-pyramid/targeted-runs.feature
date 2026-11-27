@cli @drv-074
Feature: Targeted rung runs pass an opaque selector through to the rung
  An intervention ticket wants to flip one specific eval, and running the whole
  promptfoo suite for every experiment costs too much. `draiver test RUNG --select S`
  exports S verbatim to the rung's run: as $DRAIVER_SELECT. draiver never interprets it,
  and the rung decides what it means. draiver's own evals rung maps it to promptfoo's
  --filter-pattern. The selector is advisory, so a rung that ignores it runs in full.
  A selected run is never a gate result: it records nothing and refuses --log/--detach.

  # The scratch attempt runs this repo's real evals rung command (sh evals/run.sh) over
  # the real run.sh and case files. Only the promptfoo binary is stubbed. The stub
  # records its argv and applies --filter-pattern to the case descriptions, so no agent
  # runs and no money is spent. A real one-case run is logged on the drv-074 ticket.

  Scenario: draiver test evals --only --select runs only that case and records nothing
    Given a drv-074 scratch attempt running draiver's real evals rung over a stub promptfoo
    When I run draiver test evals --only --select "task E3"
    Then promptfoo was asked to filter on exactly "task E3"
    And only the evals case "task E3: main has moved — prepare only the branch's own change" ran
    And the drv-074 lower unit rung did not run
    And the drv-074 attempt has no test-result recorded

  Scenario: Without --select the evals rung runs every case
    Given a drv-074 scratch attempt running draiver's real evals rung over a stub promptfoo
    When I run draiver test evals --only without a selector
    Then promptfoo was given no filter pattern
    And every evals case ran

  Scenario: A rung that ignores the selector still runs in full
    Given a drv-074 scratch attempt whose evals rung ignores the selector
    When I run draiver test evals --only --select "task E3"
    Then the selector-blind rung ran in full and exited zero
    And the drv-074 attempt has no test-result recorded

  Scenario: A selected run refuses to record a gate result
    Given a drv-074 scratch attempt running draiver's real evals rung over a stub promptfoo
    When I run draiver test evals --select "task E3" with --log
    Then the selected run is refused before the evals rung runs
    And the drv-074 attempt has no test-result recorded
