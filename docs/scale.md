# Scale: many workspaces

How the all-workspaces view (`abacus workspaces`, `tasks list|summary --all`, `status --all`, the terminal's `A`, the Mac app's All workspaces) behaves with many project trackers, what was measured, and the limits. A workspace here is a project folder with its own Beads tracker.

## Budget and limits

| | |
| --- | --- |
| Workspaces listed in one scan | 2,000 (`core.MaxProjects`); the scan says when it stopped early |
| Directories visited in one scan | 20,000; at most 4 levels below a root; `node_modules`, `vendor`, `target`, `dist`, `build`, `Pods`, `.git` and every hidden folder are skipped, symlinks are never followed |
| Workspaces read at once | 8 (a tracker-tool process each, about 130 MB resident apiece) |
| Time limit of one command | 2 minutes; what was read by then is kept and the rest is reported as "not read before the time limit" |
| **Budget, warm, 1,000 workspaces** | under 2 seconds for any of the commands above (measured 0.3 to 0.7 s) |
| **Budget, first read, 1,000 workspaces** | about 0.2 to 0.3 CPU-seconds per workspace, so a few minutes of one core: spread over 8 readers, and resumable (see below) |

"Warm" means each workspace's tracker has not changed since abacus last read it. "First read" is the only slow case: the first run, a workspace whose tracker changed, or a new abacus build.

## What makes it fast

- **A fingerprint per workspace.** Abacus reads each workspace once and keeps the result under the tracker's change fingerprint (a stat and a 150-byte read of the store's manifest, no process). A refresh reads a workspace again only when its fingerprint moved.
- **The terminal and the Mac app keep it in memory**, so a refresh is the fingerprint pass only. **A command that runs once and exits** keeps it on disk in `state/workspace-cache/` (see [where abacus writes](where-abacus-writes.md#the-all-workspaces-cache)), so the second `abacus workspaces` is warm too. Turn the disk copy off with `ABACUS_SNAPSHOT_CACHE=0`.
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

## Doctor and status

`abacus doctor` and `abacus status` read every tracker found when none is selected. They use the same pool of 8 readers, the same change check and the same on-disk snapshots as `tasks --all`, plus a limit of 30 seconds for any one tracker: a tracker that hangs or fails is one warning for that project and never holds up the others or the rest of the report. Finding the trackers is cached for 30 seconds inside one process. A linked git worktree that holds no data of its own reads its main checkout's tracker, so it is listed once, as the main checkout, instead of once per worktree.

Measured on the owner's machine (`~/Code`, 152 tracker folders, 17,600 tasks, macOS, embedded and server-mode stores mixed, load average 30 to 80 on 12 cores, so wall times are pessimistic), `doctor --json` run from the home folder with an empty snapshot folder for the cold run:

| | Before (0.20.0 logic, one read per folder, no snapshots) | After |
| --- | --- | --- |
| Trackers read | 152 | 91 (61 were linked worktrees of one repository) |
| Cold | 22 s | 6.5 s |
| Warm (second run) | 22 s | 5.3 s |

What is left warm is the trackers that cannot be fingerprinted (server mode, or an embedded store with no data folder under the tracker): they are exported on every run. Their export is about 1 to 2 seconds each at that load.

## Reproduce

```sh
# in an isolated HOME (bd init writes under it); needs bd on PATH
scripts/gen-scale-trackers.sh ~/.cache/abacus-scale/n1000 1000 1     # templates built once, then cloned (copy-on-write)
scripts/measure-scale.sh bin/abacus ~/.cache/abacus-scale/n1000/tree -- workspaces
MEASURE_HOME=~/.cache/abacus-scale/mh scripts/measure-scale.sh bin/abacus ~/.cache/abacus-scale/n1000/tree -- tasks summary --all   # repeat for warm
ABACUS_SCALE_TREE=~/.cache/abacus-scale/n1000/tree go test -run TestRealGlobalSourceScale -v -timeout 30m ./internal/bd
go test -bench Scale -run XXX ./internal/core ./internal/tui
```

The regression tests (`internal/core/scale_test.go`, `internal/tui/tasks_scale_test.go`) run in CI at 200 to 300 workspaces: a scan finds every tracker and no decoy, reads never exceed the reader limit, a refresh with nothing changed reads nothing (in memory and from disk), a changed fingerprint, another build or a damaged file is a re-read, a cut-short read keeps what it read and a rerun reads only the rest.

## Not covered

- Measured on macOS with the embedded Beads store. A tracker in server mode has no fingerprint and is read on every refresh (at most every 30 seconds in the terminal); a tree of those is as slow as the first read each time.
- One idle-machine first read of 1,000 workspaces was not measured (the machine was never idle during this work). From the CPU time it should take about a minute with 8 readers; treat that as an estimate.
- Leases, Queues, Board and Agents are not per workspace and do not grow with the number of workspaces.
