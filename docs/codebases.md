# Codebases

A **codebase** is a local repo path that attempts target, plus an ID that draiver
stores for it (drv-069). Later tickets attach things to it: a show page
(drvweb-032), a touch-rate metric (drv-070) and investigations (drv-071), which
are addressed `<codebase-id>@<n>`.

This is not the `type: codebase` belief-ledger *ticket* (drv-037). That is a
ticket type, which drv-075 retires.

## Identity is the path

A codebase *is* a local repo path: the same string an attempt records as `repo`
in its `attempt.md`. Remotes and root commits play no part. Paths are compared
after trimming and `filepath.Clean`, so `/src/app/` and `/src/app` are the same
codebase. A relative path such as `.` is kept as recorded.

## IDs

Each codebase has a **stored** ID, of the form `cb-<slug>`:

- The slug is derived from the path's last element when the codebase is
  registered: lowercased, each run of characters other than `a-z0-9` becomes one
  `-`, capped at 40 characters (`/home/u/Garden_Sim` → `cb-garden-sim`). If that
  ID is taken, by another codebase or by an existing ticket directory, the next
  free `cb-<slug>-2`, `cb-<slug>-3` … is used.
- The ID is stored and never re-derived. Renaming it with `draiver codebase
  rename` doesn't change the path, and a later move of the path wouldn't change
  the ID.
- **The `cb-` prefix is reserved.** No ticket id may start with `cb-` (any case):
  `draiver new cb-…` is refused. A codebase ID must match
  `cb-[a-z0-9]+(-[a-z0-9]+)*` and must not equal an existing ticket directory.
  `codebase add --id` and `codebase rename` refuse anything else, and the error
  quotes the rule. That is how `<codebase-id>@<n>` can never be read as
  `<ticket>@<attempt>`.

## Registration

Registration is automatic, idempotent and deterministic:

- `draiver codebase ls`, `show` and `rename` first register every repo path
  recorded by an attempt under the data root, and every key of the config's
  `repos` map. New paths are taken in sorted order, so two data roots with the
  same paths get the same IDs. Codebases that are already registered keep their
  IDs.
- `draiver new` and `draiver attempt new` register their `--repo` if it is new,
  and print `registered codebase cb-… for …`.
- `draiver codebase add <path> [--id cb-…]` registers a path explicitly.

## Storage

The registry is `<data-root>/codebases.json` (`{"codebases": [{"id", "path",
"registered"}]}`), written atomically under an flock on `codebases.json.lock`.
It is a file, not a directory, because every subdirectory of the data root is
read as a ticket. It is durable data, so back it up with the root: an ID set
with `rename` exists only there.

Per-repo *settings* (default remote, branch, test rung, …) stay in
`config.Repos`, keyed by the same path.

## CLI

```
draiver codebase ls [--json]                 # ID, attempts, path
draiver codebase show <id|path> [--json]     # id, path, attempts
draiver codebase add <path> [--id cb-…]
draiver codebase rename <id|path> <new-id>
```

`--json` prints `[{"id", "path", "attempts"}]` for `ls` and one object for
`show`. `attempts` counts the attempt directories that record the path.
