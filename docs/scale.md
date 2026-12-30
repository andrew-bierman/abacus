# Scale: many workspaces

How the all-workspaces view (`abacus workspaces`, `tasks list|summary --all`, `status --all`, the terminal's `A`, the Mac app's All workspaces) behaves with many project trackers, what was measured, and the limits. A workspace here is a project folder with its own Beads tracker.

## Budget and limits

| | |
| --- | --- |
| Workspaces listed in one scan | 2,000 (`core.MaxProjects`); the scan says when it stopped early |
| Directories visited in one scan | 20,000, shared by all roots with shallow folders first; at most 4 levels below a root and 5,000 subfolders of any one folder; `node_modules`, `vendor`, `target`, `dist`, `build`, `Pods`, `.git`, every hidden folder, folders starting with `_` and `*.bak` / `*.backup` are skipped, symlinks are never followed |
| Workspaces read at once | 8 (a tracker-tool process each, about 130 MB resident apiece) |
| Time limit of one command | 2 minutes; what was read by then is kept and the rest is reported as "not read before the time limit" |
| **Budget, warm, 1,000 workspaces** | under 2 seconds for any of the commands above (measured 0.3 to 0.7 s) |
| **Budget, first read, 1,000 workspaces** | about 0.2 to 0.3 CPU-seconds per workspace, so a few minutes of one core: spread over 8 readers, and resumable (see below) |

"Warm" means each workspace's tracker has not changed since abacus last read it. "First read" is the only slow case: the first run, a workspace whose tracker changed, or a new abacus build.

## What makes it fast

- **A fingerprint per workspace.** Abacus reads each workspace once and keeps the result under the tracker's change fingerprint (a stat and a 150-byte read of the store's manifest, no process). A refresh reads a workspace again only when its fingerprint moved.
- **The terminal and the Mac app keep it in memory**, so a refresh is the fingerprint pass only. **A command that runs once and exits** keeps it on disk in `state/workspace-cache/` (see [where abacus writes](where-abacus-writes.md#the-all-workspaces-cache)), so the second `abacus workspaces` is warm too. The disk copy is a compact binary file whose free text is stored apart, so `abacus serve` paints its first all-projects list without reading any description or comment. Turn the disk copy off with `ABACUS_SNAPSHOT_CACHE=0`.
- **Partial results instead of a failure.** When the time limit ends a read, the workspaces already read are shown and kept, the others are listed as not read, and the next run (or, in the terminal and the Mac app, the next refresh, which follows at once) carries on where it stopped. A first read of 1,000 workspaces on a busy machine finished in two runs.
- **One line of warnings, not one per workspace.** Unread workspaces are counted in a single note; scan notes (a refused or unreadable folder) are capped at 20 with a count of the rest.
- **Progress.** On a terminal, the command line draws `reading workspaces 120/1000` on stderr for reads of 20 or more workspaces; nothing is written to a pipe or a file.

## What was measured

Tree: 1,000 real Beads trackers (bd 1.3.4) in 40 groups nested one to three folders deep, 5, 25 or 80 tasks each (about 33,000 tasks in all), plus decoys (a tracker under `node_modules`, `vendor`, `target` and a hidden folder, and folders with none). Same tree and seed each time. Machine: Apple M2 Max, 12 cores, macOS, with **other jobs running: the load average was 100 to 360 for most of the runs**, so the wall-clock numbers of the first reads are several times worse than an idle machine would give; CPU seconds are the steadier figure. Each measurement ran in an isolated home with the program started from an empty folder.

Before (abacus 0.18.0 + 197 as of this change, 4 readers, 200-workspace cap, no cache; nothing was kept between runs, so every run was a first read):

| Workspaces | `abacus workspaces` | `tasks summary --all` | Result |
| --- | --- | --- | --- |
| 200 | 115 s | 106 s | complete, close to the 2 minute limit |
| 1,000 | 122 s | 122 s | **only 200 listed** (cap), then the time limit; 22 KB of notes |

After:

| Workspaces | First read | Warm: `workspaces` | Warm: `tasks summary --all` | Warm: `tasks list --all --json` | Warm: `status --all` |
| --- | --- | --- | --- | --- | --- |
| 50 | 27 s wall, 17 CPU-s | 0.3 s | 0.5 s | 0.2 s | 1.0 s |
| 200 | 89 s wall, 63 CPU-s | 1.4 s | 0.7 s | 0.3 s | 1.7 s |
| 1,000 | run 1: 120 s wall (the limit), 105 CPU-s, 722 workspaces; run 2: 77 s wall, 74 CPU-s, the other 278 | 0.3 to 0.6 s | 0.3 s | 0.5 s (10 MB of JSON) | 0.7 s |

Peak memory of abacus at 1,000 workspaces: about 150 MB while reading (plus up to 8 tracker processes, about 130 MB each), 125 to 170 MB warm. Peak open files: about 30. Peak processes started at once: 8 (the limit).

The terminal's load, headless. `TestRealGlobalSourceScale` runs the terminal's all-workspaces source against the real 1,000-tracker tree: the scan takes 0.05 s; one uninterrupted first read of all 1,000 (36,200 tasks) took 4 m 32 s at a machine load near 200, and every refresh after it, with nothing changed, took 0.08 s for the fingerprint pass and 0.08 s for the snapshot. `BenchmarkScaleTUIAllWorkspaces1000` (fake trackers with 25 tasks each, so it measures abacus itself) merges 1,000 workspaces and 25,000 tasks in 0.04 s, and the list and redraw take about 0.6 s. In the terminal a first read is cut into 24 second pieces; each piece shows what it read and the next follows at once.

## Many tasks in one view

How the lists behave with a lot of tasks in them, as opposed to a lot of workspaces. Measured on the owner's machine, read only, through `abacus` as installed: 94 workspaces, 20,198 tasks (6,621 not closed, 5,402 blocked), load average 30 to 55 on 12 cores, so wall times are pessimistic. The terminal and the compute figures are headless benchmarks on invented tasks (`go test -bench Scale20k ./internal/taskview`, `-bench ScaleTUI20k ./internal/tui`).

What dominated: not the work abacus does on the tasks (building the view of 20,000 tasks, filtering, sorting and encoding it is 20 to 70 ms) but reading the workspaces again. A workspace whose tracker changed since the last read is read again, and a fleet that agents write to all day always has some (here the three busiest, 2,700 tasks each, took 1 to 2 s apiece). The engine did that for every request, so a filter keystroke, a sort or a section switch cost a whole fleet read, and the 2 MB reply carried every row.

| Scenario | Before | After |
| --- | --- | --- |
| `abacus tasks list --json --all` (command line, warm) | 6.8 s, 2.7 MB, 475 MB resident | unchanged (a command reads once and exits) |
| Mac engine, `tasks.list` scope all, a change of view (filter, sort, preset), 6,621 rows | 3.0 to 5.1 s each, 1.97 MB | 0.02 to 0.06 s with `max_age_ms`, 0.19 MB with `limit: 500` |
| Mac engine, `tasks.tree` / `tasks.board` after a view change | 2.7 s / 4.4 s | 0.11 s / 0.08 s |
| Mac engine, decode of a 20,000 row list | not measured | 0.25 s in a debug build (`ScaleDecodeTests`, budget 10 s) |
| Terminal, one frame of 20,000 tasks | 179 ms, 667,000 allocations | 18 ms, 181,000 |
| Terminal, cursor move and redraw | 172 ms | 14 ms |
| Terminal, one typed filter character and its redraw (two recomputes in the benchmark) | 368 ms | 184 ms |

What changed:

- **The engine reuses a read when the client says it may.** `tasks.list`, `tasks.tree` and `tasks.board` take `max_age_ms` (at most 60 s). The last whole read of each scope is kept; a request that accepts its age gets it. The default is a fresh read, a write drops what is kept, and the live watcher renews it. The Mac app asks for 10 s on a change of view (filter, sort, preset, tab, workspaces) and reads fresh on every notice, tick and write.
- **`tasks.list` takes `limit` and `offset`.** The sort is the engine's and deterministic, so the windows tile the list; `matched` and `total` count the whole. The Mac app fetches 500 rows and a Show more button asks for the next 500; the footer says how many are shown.
- **The terminal draws the rows on screen.** The cells of every row are still made (the column widths come from all of them) but kept while the rows and the theme are the same, and only the rows in the window are drawn.
- **The Mac app keeps the list when a refresh found nothing new**, so the 30 second tick and a notice that changed nothing visible do not redraw thousands of rows.

What was not changed, and why:

- A workspace that changed is still read whole (`bd export`); there is no per-task delta from the tracker. `tasks.since` is still full for more than 5,000 tasks (the watcher's own bound), and the Mac app does not use it.
- The terminal still sorts all rows on every typed character (about 90 ms at 20,000). The tree view in the terminal and in the Mac app is not windowed.
- `tasks.summary` took 14 s at this size; it is not part of the list and was left alone. The graph analysis is not the cause (0.1 to 0.2 s for an ordinary 20,000 issue graph). For all projects it reads every project through the disk snapshots only, so a server decodes them again on each call; how much of the 14 s that is was not measured.
- Not measured: the Mac app itself at 20,000 tasks (scroll hitches, a keystroke in the filter field, Instruments). Only the engine side and the decode were. The Table is a native table that lays out only the visible rows; the first-page limit is what keeps its row count small.

A task's detail and graph in All workspaces (`tasks.show`, `tasks.graph` with a `PROJECT:id`) are answered
from the project's disk snapshot while its fingerprint matches. On 100 projects of 200 tasks, `abacus serve`:
0.57 to 1.8 s before (one `bd export` each), under 0.1 s after (load average 170 to 200).

With one tracker selected, `abacus serve` reads it again only when it changed: `tasks.show`, `tasks.graph`, `tasks.list`,
`tasks.tree`, `tasks.board`, `tasks.since` and the watcher share one kept read for as long as the store's manifest is the
same (it is let go after 60 seconds without a request). Opening a task of an unchanged 20,000-task tracker costs 21 ms instead of
253 ms plus one `bd export` (`BenchmarkShowUnchanged`, which leaves the export process out; 4 cores).

`search` rests on the same kept read and keeps the documents it made from it, until the read is let go or the clock alone
would change one (a deferral ends, a task turns stale). Searching the tasks of an unchanged 20,000-task tracker again costs
10 ms and 10 KB allocated instead of about 100 ms and 82 MB plus one `bd export` (`BenchmarkSearchUnchanged`, 4 cores).
The first search after a change still pays for the documents, and they are held in memory beside the read.

### Filtering allocation budgets in Go CI

The `Check 20,000-task filtering allocations` step runs both workloads with
`GOMAXPROCS=4` and fixed iteration counts. An operation in the TUI benchmark
includes typing, drawing, backspacing, and drawing again. The Go benchmark
output includes elapsed time, and CI enforces the allocation ceilings.

| Benchmark | Iterations | Hosted repeats (allocs/op) | Ceiling (allocs/op) |
| --- | ---: | --- | ---: |
| `BenchmarkScale20kFilter` | 67 | 143,510 / 143,510 / 143,510 | 143,511 |
| `BenchmarkScaleTUI20kFilterKeystroke` | 7 | 602,209 / 602,212 / 602,211 | 602,225 |

The fixed counts are the medians of three default benchmark runs on
`ubuntu-latest` (Ubuntu 26.04, Go 1.27.0). The task-view benchmark includes
setup allocations in its average, so changing its iteration count changes the
baseline. Each ceiling adds the larger of one allocation per operation or the
observed spread to the highest fixed-count result. The task-view runs matched
exactly, and the TUI runs varied by three.
[Hosted calibration job](https://github.com/andrew-bierman/abacus/actions/runs/48615486181/job/149399084621)

Run from the repository root with the Go version used by CI and a disk-backed
scratch directory.

```sh
mkdir -p "$HOME/.cache/abacus/bench-tmp"
TMPDIR="$HOME/.cache/abacus/bench-tmp" scripts/check-filter-allocs.sh
```

### Engine profile at this size

`abacus serve --stdio` driven through the Mac app's start-up reads (config, setup, the cached and the real `tasks.list` of every project, workspaces, doctor, board, agents, queues, leases and four changes of view) on 100 projects and 20,198 tasks, an empty state folder (cold), CPU and heap profiles of a dev build (a local `runtime/pprof` hook, not shipped). Cold: 8 to 10 s, 4.5 CPU-s, peak heap 220 to 245 MB, 1.6 to 1.7 GB allocated in all. Idle with the three watchers subscribed for 90 s: 5% of one core.

| Where | Share | Note |
| --- | --- | --- |
| Buffering each tracker export (`limitBuf`) | 33% of allocations | measured when the output was grown by doubling; it is now kept in pieces and joined once, about twice its size instead of five times |
| Decoding the exports (`taskview.Parse`) | 25% of allocations, 75 MB of the 117 MB still in use afterwards | the task text itself: descriptions, design, notes and comments |
| Scanning for project folders | 1.2 CPU-s, 8% of allocations | covered by the unreadable-projects work |
| Agents read (process list and session files) | 0.9 CPU-s per read | one read at start-up and one per 30 s while subscribed |
| A saved copy decoded again by the first-paint read | 0.44 CPU-s, 229 MB per call | fixed here: only what memory does not hold is decoded |

The window and sidebar do not wait for any of this; on a real MacBook the app's main thread was idle while the engine worked.

## Doctor and status

`abacus doctor` and `abacus status` read every tracker found when none is selected. They use the same pool of 8 readers, the same change check and the same on-disk snapshots as `tasks --all`, plus a limit of 30 seconds for any one tracker: a tracker that hangs or fails is one warning for that project and never holds up the others or the rest of the report. Finding the trackers is cached for 30 seconds inside one process. A linked git worktree that holds no data of its own reads its main checkout's tracker, so it is listed once, as the main checkout, instead of once per worktree.

Measured on the owner's machine (`~/Code`, 152 tracker folders, 17,600 tasks, macOS, embedded and server-mode stores mixed, load average 30 to 80 on 12 cores, so wall times are pessimistic), `doctor --json` run from the home folder with an empty snapshot folder for the cold run:

| | Before (0.20.0 logic, one read per folder, no snapshots) | After |
| --- | --- | --- |
| Trackers read | 152 | 91 (61 were linked worktrees of one repository) |
| Cold | 22 s | 6.5 s |
| Warm (second run) | 22 s | 5.3 s |

What is left warm is the trackers that cannot be fingerprinted (server mode, or an embedded store with no data folder under the tracker): they are exported on every run. Their export is about 1 to 2 seconds each at that load.

### Command line, 97 trackers (83 unreadable), 20,198 tasks

Measured on the same machine as above under load average 6 to 14, from the home folder, with a dev build (installed 0.20.5 for "before"). "Cold" is the first run after the build (no cache); "warm" is the next run.

| Command | Before | After cold | After warm |
| --- | --- | --- | --- |
| `doctor --json` | 9.8 s (installed 0.20.5; 7.0 to 8.0 s in the profiling runs) | 4.0 s | 1.1 s |
| `status` | 8.5 s | 4.2 s (3.6 s second run) | 2.2 s |
| `tasks list --json --all` | 4.1 s | 7.3 s (writes the large snapshots) | 2.1 s |

Where the time went before (`doctor`, 8 s): finding the trackers 1.2 s (a 4 level directory walk), then 94 `bd export` runs for 6 s (8 at a time; 83 of them failing again on every run because a failure was only remembered inside one process, and 5 trackers with exports over 8 MiB that were never kept), then the Queues probe, the agent scan (16 `git` runs, 0.4 s) and the Queues doctor one after another, about 0.8 s. Now a failure is remembered on disk (10 minutes, or until the folder's metadata or store changes), the scan is reused for 60 seconds, snapshots up to 32 MiB are kept, `doctor` asks each tracker for `bd status` instead of an export, and the five domains run side by side. What is left in `status` is the trackers that cannot be fingerprinted (exported again) and the process scan.

## The Mac app at this size

While the first read of every project runs, the app shows the rows read so far with "Reading projects: N of M" and a determinate bar (the engine's `progress {done, total}`), never a bare spinner. A reopened window shows the last read at once.

`Abacus --perf-bench=/path/report.json [--all-workspaces]` opens the app on its own data, runs a fixed set of view changes through the model (typing a filter, sorting, a preset, the next page, switching screens), writes the milliseconds and the worst stall of the main actor of each step as JSON and quits. The stall is how late a 5 ms heartbeat on the main actor ran during the step; over 16 ms is a dropped frame.

| Step (20,000 tasks, 100 projects) | Budget |
| --- | --- |
| First rows on a reopened window (from the last read) | under 1 s |
| First rows on a first run | under 5 s, with the progress shown |
| Filter keystroke, sort, preset, section switch | under 250 ms |
| Worst main-actor stall in any step | under 100 ms |

These are targets. The benchmark and the budgets are in the tree, but the numbers were **not measured on a Mac with a window yet** (the one test Mac had no usable window session for an unattended run), so nothing above is a measurement.

**Measured** (a Release build on an M-series Mac mini, 100 synthetic projects, 4,330 matching tasks, 500 shown, `--perf-bench` from a cold state, median of 5 runs, milliseconds; the window is behind others, which is how an unattended run has to be). The Tasks list is a native `NSTableView` with one fixed row height and reused cells (`TasksTable.swift`); SwiftUI's `Table` asked AppKit to measure every row again on each change (`noteHeightOfRowsWithIndexesChanged`).

| Step | SwiftUI `Table` | Native table |
| --- | --- | --- |
| Filter keystroke (3rd) | 74 | 19 |
| Sort (reversed) | 88 | 49 |
| Preset "all" | 183 | 62 |
| Show more (next page) | 30 | 14 |
| Section: Board | 175 | 96 |
| Section: Agents | 142 | 70 |
| Section: Tasks (switching back to it) | 363 | 335 |

Switching back to Tasks stays above the 100 ms goal, and the table is no longer the main reason: with the table kept alive between screens it costs about 60 ms of the 335. About 170 ms is the SwiftUI toolbar of the Tasks screen being built again (its menus, the Workspaces menu alone about 55 ms with a 100-project picker), and about 50 ms is the read itself. Taking the toolbar out of the same build brought the step to 107 ms.

### Start-up of the engine

The app sends no read until `abacus serve` has answered `subscribe`, and that used to wait for the watcher to read every project. Measured on 100 synthetic trackers (3,745 tasks, `gen-scale-trackers.sh`), release build, `abacus serve --stdio` driven by a script that does what the app does at launch (no window), medians of three runs each, load average 11 to 45 on 12 cores:

| From engine start to | Before | After |
| --- | --- | --- |
| `subscribe` answered, first launch | 24.1 s | 0.1 s |
| First rows, first launch | 24.1 s | 2.1 s (6 to 8 of 100 projects, with progress; the client asks every 2 s) |
| Every row, first launch | 24.1 s | 23.2 s (not improved: it is 100 tracker exports) |
| First rows, later launch | 0.54 s | 0.14 s |
| Tracker exports on a first launch | 100 (with one tracker selected: 2) | 100 (1) |

A tracker in server mode has no change fingerprint: the watcher still reads in the background and the client refetches once when that baseline is taken, so such a tracker is read more than once at launch. Not measured: the app's window itself.

## Reproduce

```sh
# in an isolated HOME (bd init writes under it); needs bd on PATH
# DEST must not be below a folder that holds .beads (a ~/.beads too): bd would use that tracker, so the script refuses
scripts/gen-scale-trackers.sh ~/.cache/abacus-scale/n1000 1000 1     # templates built once, then cloned (copy-on-write)
scripts/measure-scale.sh bin/abacus ~/.cache/abacus-scale/n1000/tree -- workspaces
MEASURE_HOME=~/.cache/abacus-scale/mh scripts/measure-scale.sh bin/abacus ~/.cache/abacus-scale/n1000/tree -- tasks summary --all   # repeat for warm
ABACUS_SCALE_TREE=~/.cache/abacus-scale/n1000/tree go test -run TestRealGlobalSourceScale -v -timeout 30m ./internal/bd
go test -bench Scale -run XXX ./internal/core ./internal/tui
```

The end-to-end tests (`cmd/abacus/scale_*_e2e_test.go`) run the built binary over up to 300 generated trackers and one of 20,000 tasks, with a stand-in `bd` that logs every read: they check the rows and how many trackers were read (cold, warm, after a change, with a damaged cache, a hung tracker, an interrupted read, several processes at once, and through `abacus serve`), never the time. `go test -short` skips them.

The regression tests (`internal/core/scale_test.go`, `internal/tui/tasks_scale_test.go`) run in CI at 200 to 300 workspaces: a scan finds every tracker and no decoy, reads never exceed the reader limit, a refresh with nothing changed reads nothing (in memory and from disk), a changed fingerprint, another schema or a damaged file is a re-read (another build is not), a cut-short read keeps what it read and a rerun reads only the rest.

## Not covered

- Measured on macOS with the embedded Beads store. A tracker in server mode has no fingerprint and is read on every refresh (at most every 30 seconds in the terminal); a tree of those is as slow as the first read each time.
- One idle-machine first read of 1,000 workspaces was not measured (the machine was never idle during this work). From the CPU time it should take about a minute with 8 readers; treat that as an estimate.
- Leases, Queues, Board and Agents are not per workspace and do not grow with the number of workspaces.
