# 0006. Last-known-good configuration and restart behaviour

**Status:** accepted

## Decision
- After each successful apply, the engine writes the snapshot to `/data/engine/last-good.json` (write to a temporary file, fsync, rename).
- On start, the engine loads that file and serves at once, without waiting for the console.
- The console's synchronisation loop compares the engine's revision hash with the active revision every few seconds and applies it again when they differ (for example after the engine's volume was wiped).
- Publishing is: validate in the console, apply in the engine, then record the revision as applied. A crash between the steps leaves either the old state everywhere or a revision marked pending that the loop applies or reports.
- A restore of a backup is staged while running and applied at the next start of the console, so a failed restore leaves the current data untouched.
- Background jobs that were running when the console stopped are marked failed at the next start.

## Tested by
`TestLastGoodSurvivesRestart`, `TestInvalidConfigIsRejectedAndOldStays`, `TestSwapUnderTraffic`, `TestEngineAndConsoleAreIndependent`, `TestBackupVerifyRestore`, and the container smoke test (engine restarted while the console is stopped).
