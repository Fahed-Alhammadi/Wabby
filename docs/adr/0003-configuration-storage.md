# 0003. Configuration is stored as typed resources with drafts and revisions

**Status:** accepted

## Context
Users edit websites, pools, profiles and more in a web interface. A half-finished edit must never go live, every change must be reviewable, and going back must always be possible.

## Decision
- SQLite (`wabby.db`) holds one row per object in a generic `resources` table: kind, id, name, version, JSON data. Each kind has a Go type with validation.
- The rows are the **draft**. Every write validates the whole draft (references, duplicate domains, conflicting listeners) and is refused if it would make the draft invalid.
- **Publish** compiles the draft into an engine snapshot, sends it to the engine, and on success stores the complete draft as a numbered **revision**.
- **Rollback** loads a revision back into the draft and publishes it as a new revision. History is never rewritten.
- Each row has a version number. A write must name the version it read; otherwise it is refused (no silent overwrite between two people).
- Things that must act at once are not part of revisions: IP rules, certificates, files and releases.

## Consequences
- One code path for all kinds: list, get, create, change, delete, diff, export, import.
- Schema changes are changes to Go types. New fields need defaults; removed fields need a migration in the load path.
- A revision is a full copy. Small for normal installations; old revisions can be pruned later if needed.
