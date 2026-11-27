@ui @drvweb-032
Feature: Codebases have list and show pages in the web UI, and repo settings live there
  drvweb-032 gives codebases (drv-069) a home in the web UI: a Codebases nav entry
  and list page, and a show page per codebase that hosts the repo-settings panel,
  lists the codebase's attempts, and keeps empty slots for touch rate and
  investigations. The attempt page shows the settings read-only and links to its
  codebase.

  Scenario: The list page shows every registered codebase
    Given a board with attempts on the alpha and beta codebases
    Then the board links to the codebases page
    And the codebases page lists alpha and beta with attempt counts, landed counts and latest dates

  Scenario: The show page hosts repo settings, attempts and the empty slots
    Given a board with attempts on the alpha and beta codebases
    Then the alpha codebase page shows the repo-settings editor, its attempts and the empty slots

  Scenario: Saving repo settings on the show page persists them and flashes Saved
    Given a board with attempts on the alpha and beta codebases
    When I save remote, branch, rung, review env, overlay and overlay_dir on the alpha codebase page
    Then the response flashes Saved and the config holds every value, overlay_dir globally
    And the alpha codebase page prefills the saved values

  Scenario: The attempt page shows repo settings read-only and links to its codebase
    Given a board with attempts on the alpha and beta codebases
    Then the alpha attempt page has no repo-settings editor and links to the alpha codebase page
