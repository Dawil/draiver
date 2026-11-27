@cli @metrics @drv-070
Feature: draiver metrics — touch rate: human touches per landed attempt, per codebase
  As an operator who wants to tell an agent something only once
  I want every escalation I resolved and every review I sent back counted as a touch,
  and the touches divided by the attempts that landed, per codebase
  So that a touch-heavy codebase stands out as a candidate for an investigation

  # The world: widget-t, a repo whose main is C0, then C1 tagged touch-change.
  #   drv-920  cut from C0. Escalation resolved by a human, review sent back by a human
  #            decision, reviewed again, Done.                      touches 2 (1+1), landed
  #   drv-921  cut from C0. Two escalations resolved by a human, review sent back, then
  #            abandoned (archived without Done).                    touches 3 (2+1), not landed
  #   drv-922  cut from C1. A context-auto-stop the supervisor resolved itself
  #            (context-auto-restart), then review and Done.         touches 0, landed
  #   drv-923  cut from C1. Escalation resolved by a human, review, Done. touches 1 (1+0), landed
  # Whole codebase: 6 touches over 3 landed = 2.0. Before C1: 5 / 1 = 5.0. After: 1 / 2 = 0.5.
  # No metrics are computed: touches are folded from the log, so --stored has them.

  Background:
    Given a drv-070 touch-rate world on widget-t

  Scenario: The codebase JSON reports the expected touches and touch rate
    When I run draiver "metrics --codebase widget-t --json"
    Then the touch rate is 6 touches over 3 landed, a rate of 2.0
    And each attempt row carries its touches split into escalations resolved and changes requested
    And the touch-rate trend shows each week's sample size beside its rate

  Scenario: An abandoned attempt's touches count in the numerator, not the denominator
    When I run draiver "metrics --codebase widget-t --json"
    Then drv-921's 3 touches are in the numerator although it never landed

  Scenario: --split-at reports the touch rate per cohort
    When I run draiver "metrics --codebase widget-t --split-at touch-change --json"
    Then the before cohort's touch rate is 5.0 over 1 landed and the after cohort's is 0.5 over 2 landed

  Scenario: The human codebase view prints the touch rate and per-row touches
    When I run draiver "metrics --codebase widget-t --split-at touch-change"
    Then the output shows the touch rate per cohort and a TOUCHES column
