---
section: Added
---
**The web UI has codebase pages, and repo settings have moved there from the attempt page (drvweb-032).** A **Codebases** link on the board opens `/codebases`, which has one row per registered codebase: its ID, path, number of attempts, number landed in Done, and the date of its latest attempt.

- **Show page.** `/codebases/<id>` hosts the repo-settings panel, with the same fields as before (remote, branch, test rung, review env, overlay and the global `overlay_dir`). A blank field leaves the stored value alone, a changed field is written, and the panel flashes Saved. The page also lists the codebase's attempts, linking to each attempt page, and has empty slots for touch rate (drv-070) and investigations (drvweb-033).
- **Attempt page.** The Provenance tab now shows the repo settings read-only, with a link to the codebase page, and the header links to the codebase too. The `POST /ticket/<id>/<attempt>/repo-settings` route is replaced by `POST /codebases/<id>/repo-settings`.
- **Registration.** The codebase pages register unregistered repo paths when they load, in the same way as `draiver codebase ls`. Both go through one gateway function, so the web never writes `codebases.json` directly. The attempt counts leave out investigations, as `metrics --codebase` does. See `docs/codebases.md`.
