---
title: Lazy task text - the all-projects snapshot keeps only what lists need
type: plan
date: 2026-12-09
execution: none
status: done
---

# Lazy task text

Owner request: the Mac app should not be slow or heavy because there is a lot of data. A profile of the engine on 100 projects and 20,198 tasks (docs/scale.md, "Engine profile at this size") showed that 75 MB of the 117 MB still in use after a read was the free text of the tasks (description, design, notes, acceptance, comments), held once per project in memory and once more in the merged snapshot, while the all-projects lists, trees and boards never show any of it.

## What reads the text

| Reader | Needs the text | Scope |
| --- | --- | --- |
| `tasks.list`, `tasks.tree`, `tasks.board`, `workspaces` | no: rows carry `has:description` and a comment count, nothing more | one tracker or all projects |
| `tasks.show` (detail) | yes | one tracker, or a qualified id: `tasks.show PROJECT:id` reads that one project's tracker with the text whole (see the qualified-id change) |
| `search` (task documents) | yes (body) | one tracker (the engine), and the terminal's own all-projects view |
| `tasks.since`, the watcher | yes (a hash per task) | one tracker |

So in the engine's all-projects read nothing uses the text today.

## Alternatives

1. **Slim the snapshot where the engine keeps it (chosen).** `TaskSnapshot.Slim()` returns a copy with the five text fields dropped and two flags kept (`HasDescription`, `CommentCount`), marked `Slimmed`. The engine keeps only slim copies in memory and in its last-read memo. The disk copy stays whole, because the command line and the terminal share it. A detail or a text search built from a slim snapshot refuses (`Detail` says not found, `SearchDocs` returns nothing) instead of answering with empty text.
2. Slim at parse time for every reader. Rejected: the terminal's search and the command line's `tasks show` read the same snapshot and need the text.
3. Keep the text on disk only and load per task on demand. Needs an index and a new endpoint for a detail the product does not offer in All workspaces; it would be built for a feature that does not exist. If All workspaces ever gets a detail, `tasks.show` for a qualified id reads that one project's tracker (or its disk copy) and nothing here has to change.
4. Index search terms at read time without keeping the text. Search over all projects is not an engine feature today; revisit when it is.

## Behaviour

Nothing visible changes: rows, filters (`has:description`, `has:comments`), sorts, counts and the reports are the same bytes (tested by building every report from a whole and a slim snapshot). The first-paint read and the reads of the all-projects scope return slim data; the saved files are unchanged (the two flags are omitted when zero, so no schema bump and no changed hash).

## Size

Live heap after a cold read of 100 projects, 20,198 tasks: 117 MB before, 26 MB after. The peak while reading is dominated by the exports being decoded (eight at once) and is addressed separately by streaming each export into the parser.
