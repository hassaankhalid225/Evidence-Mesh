# ADR-0014 — Several scheduler processes per store: one scheduler, extra workers, locked appends

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so there is no GATE-LOG entry).
  Implemented: `internal/filelock`, `drift.LedgerFile`, `emctl schedule --worker`.
  Addendum 2026-12-16: incremental verification of locked appends (end of this ADR).
  Addendum 2026-12-16: Windows file locks with `LockFileEx` (end of this ADR).
- **Date:** 2026-12-16
- **Related:** ADR-0002 (job queue; this ADR answers its follow-up "several scheduler processes on
  one store" and decides about "checkpointed campaign steps"), `docs/architecture/SCHEDULER.md`.

## Context
ADR-0002's PostgreSQL queue is safe for many processes, but everything around it lived in files
of the run store that each process read once and wrote back whole. Before deciding, we checked
what actually breaks when two processes share one store. References are to commit `09790da`
(the state before this ADR).

### What broke with two processes on one store
1. **Ledger appends lose entries without a trace (the worst).** `emctl schedule` loads the ledger
   once at start (`cmd/emctl/schedule.go:261`), appends in memory and writes the whole file after
   every run and gap (`schedule.go:313`, `:344`); `emctl demo --store` does the same
   (`cmd/emctl/demo.go:157`, `:179`). There is no file lock. Two writers each save their own copy
   and the last save wins: the other writer's entries disappear, while the file on disk is a
   perfectly valid hash chain, so `ReadJSONL` notices nothing. The lost run's pack stays in
   `runs/`, not in the ledger, so period packs leave it out. Only a published head (P11) or an
   earlier period pack (P10) that already contained the lost entry would catch it. Reproduced
   deterministically in `TestUnlockedWritersLoseEntries`.
2. **Shared temporary file names.** `Ledger.SaveFile` writes `ledger.jsonl.tmp` and renames it
   (`internal/drift/ledger.go:221-225`), without `fsync`; the alert cursor
   (`internal/alert/alert.go:266-270`), the watcher's chains and source state
   (`internal/watch/chain.go:106-110`, `internal/watch/watch.go:364-368`) and the heads file
   (`internal/bundle/heads.go:97-101`) do the same. Two writers overwrite each other's temporary
   file, and one rename then fails or installs the other's content.
3. **A half-written pack is deleted by the next writer.** `runSet` writes each run into
   `runs/.pending-<fixture set>` after `os.RemoveAll` of that name (`demo.go:254-256`). A second
   process running the same fixture set (a re-leased job whose first lease is still running, or
   `emctl demo --store` beside the scheduler) deletes the first one's pack while it is written.
4. **Scheduler state and the in-memory queue are per process.** With the file-backed queue each
   process loads its own copy of jobs and stream state (`internal/scheduler/state.go:46`), so
   both lease and run the same job, and the last `SaveState` (`state.go:30`, called from
   `schedule.go:109`) wins. With the PostgreSQL queue the jobs are safe, but the stream state is
   still one file per schedule (`schedule.go:187`, `:109`): a second process that starts with no
   state puts its streams on a grid starting at its own start time (`scheduler.go:220`), so the
   two processes enqueue different job IDs for the same stream and run it twice per interval;
   counters and the next slot flip between the processes' views on every save. Confirmation
   de-duplication uses the process's own `ActiveConfirm` (`scheduler.go:403`).
5. **Side tasks run in every process.** After every job each process dispatches alerts
   (`schedule.go:115`, cursor `alerts.state.json` read and written without a lock,
   `cmd/emctl/alertscmd.go:262-268`), polls the change watcher (`schedule.go:120`; `Poll` loads,
   extends and saves the hash-chained change log, `watch.go:267`), and writes and emails the
   weekly report (`schedule.go:123`; existence check then write, `weeklycmd.go:157`,
   `weeklymail.go:100`). Two processes send alerts and the weekly email twice, can move the alert
   cursor backwards (at-least-once delivery hides most of it), and lose change-log records.
   `emctl watch link` (`watch/link.go:136`) races with a poll in the same way.
6. **Key creation on a fresh store.** `createRootKey` checks for a key and then writes it
   (`cmd/emctl/keys.go:75`, `internal/evidence/keys.go:48-62`); the development TSA likewise
   (`internal/evidence/localtsa_store.go:25`). Two processes starting on an empty store can both
   create a key: one overwrites the other's private key, and the loser signs with a key that is
   not in the history.
7. **Lease holder names.** Every scheduler uses the worker ID `worker-1`
   (`scheduler.go:45`). Lease tokens still differ per attempt, so leases cannot be confused, but
   the queue cannot say which process held a job.

What does **not** break: readers (`emctl bundle`, `emserver`, `emctl drift`, alerts' and the
weekly report's ledger reads) open the ledger by path and see either the old or the new file,
because every writer replaces it by rename. Lock files placed next to the ledger never reach a
pack: `bundle.Build` copies only `ledger.jsonl` and the run directories the ledger lists, and the
API lists only directories named like run IDs.

## Options
| Option | Correct? | Cost | Gives |
|---|---|---|---|
| (a) One writer per store: an OS lock held by the whole `emctl schedule` process; a second process refuses to start | Yes, for scheduler processes; `emctl demo --store` beside it would still lose entries unless it takes the same lock | Smallest | Nothing beyond one process |
| (b) Ledger append lock with re-read-and-verify before each append; one scheduler process (lock) owns ticking, stream state and side tasks; extra `--worker` processes only lease and run jobs | Yes (below) | Small: one lock package, one ledger wrapper, a `--worker` mode | Parallel collection across tenants, rolling restarts, every ledger writer safe |
| (c) Ledger in PostgreSQL | Yes | Large: a second ledger store, migration, verifier and period-pack changes, and the offline/customer-run mode needs files anyway | Several hosts |

## Decision
**(b)**, with (a)'s lock as the scheduler-process rule.

1. **`internal/filelock`**: exclusive advisory locks with `flock(2)` through `syscall.Flock` from
   the standard library (no new dependency). Locks belong to the open file description, so two
   `Acquire` calls exclude each other even in one process; "the lock is released either by an
   explicit LOCK_UN operation on any of these duplicate file descriptors, or when all such file
   descriptors have been closed", so a crashed process leaves no stale lock
   ([flock(2)](https://man7.org/linux/man-pages/man2/flock.2.html), accessed 2026-12-16). Lock
   files are never deleted. The holder writes `pid N since TIME` into the file, only for error
   messages.
2. **Ledger appends: `drift.LedgerFile`.** Every change takes `<ledger>.lock`, reads the file
   again and verifies it completely (`ReadJSONL`: chain, sequence numbers, replay), checks that
   it still extends the last entry this writer saw (otherwise `ErrLedgerRewritten`: a replaced
   or truncated ledger is refused, not continued), appends, and saves atomically (unique
   temporary file, `fsync`, rename) before unlocking. A gap's "already recorded?" check and its
   append happen under one lock, so two processes reporting the same missed slots record them
   once. `emctl demo --store/--ledger` and `emctl schedule` use it for every run and gap.
3. **One scheduler process per store and schedule**: `emctl schedule` takes
   `<store>/schedule/<name>.lock` with a non-blocking lock and **refuses to start** while another
   process holds it, naming the holder. Only that process ticks, owns the state file and runs
   the side tasks. With the file-backed queue this is the whole answer: its queue is in that
   process's state file.
4. **Extra workers** (`emctl schedule --worker`, PostgreSQL queue only): lease and run jobs, append
   runs and failed-slot gaps through the ledger lock, enqueue the confirmation of a run they ran,
   and nothing else. No tick, no state file, no alerts, watcher or weekly report (those flags are
   refused). Each process gets the lease-holder ID `emctl-<host>-<pid>-<n>`, kept only in the
   queue.
5. **Everything else that two processes could write** takes its own lock: run packs are written
   into a uniquely named `runs/.pending-<set>-<random>` directory; creating the first signing key
   and the development TSA happens under `<keys>/keys.lock`; alert delivery holds
   `alerts.state.json.lock` (busy → skipped and retried); a watcher poll holds `<watch>/watch.lock`
   (busy → `watch.ErrBusy`), recording a link waits for it; the scheduler's weekly report holds
   `<out>/.weekly.lock` (busy → skipped).

### Why this is correct
- **The chain:** appends are serialised by the lock, each extends the head read under the lock,
  and the read verifies the whole chain, so no writer appends to a stale or forged copy. Tests:
  concurrent goroutines, a shared `LedgerFile`, and four operating-system processes appending at
  once keep every entry and a valid chain (`-race`); a rewritten or truncated ledger is refused.
- **Determinism:** a verdict depends only on its own run. Drift status is a function of one
  stream's entries in order (the tracker is keyed by stream), runs of one stream never overlap
  (they share a lock key), and the ledger refuses an entry older than its stream's latest
  (`ErrOutOfOrder`), so the per-stream order is the time-stamp order whatever process appends.
  Only the interleaving of different streams (sequence numbers and hashes) depends on timing,
  exactly as it already did within one process.
- **No job twice:** jobs are leased from PostgreSQL (`FOR UPDATE SKIP LOCKED` plus the partial
  unique index, ADR-0002); there is one grid per stream because only the scheduler process ticks.

### Limits we accept (documented in SCHEDULER.md)
- **Confirmation de-duplication is per process.** If two regular runs of one stream that are
  finished by different processes both raise a suspicion while the first confirmation is still
  pending (only possible when the interval is close to `confirmDelay`), each enqueues one
  confirmation. Still at most one per regular run, and confirmations never trigger more; drift
  status is decided by the ledger either way.
- **Stream counters** in the state file (`runs`, `confirms`, last verdict) count jobs the
  scheduler process ran itself. The ledger is the record of runs.
- **A worker does not take over** when the scheduler process stops: slots are then missed and
  recorded as gaps when it is back. Run the scheduler under a supervisor.
- **Local filesystem only.** On NFS, "clients support flock() locks by emulating them as fcntl(2)
  byte-range locks on the entire file" (flock(2), above); whether that holds for a given NFS or
  SMB server is **UNVERIFIED**. Several hosts sharing one store over a network filesystem are not
  supported.
- **Platforms.** `syscall.Flock` exists for linux, darwin, freebsd, netbsd, openbsd and dragonfly
  (`go doc` for each `GOOS`, Go 1.24.7, 2026-12-16) and is used there. Windows (and solaris, aix)
  has none in the standard library: `filelock` returns `ErrUnsupported` and emctl **refuses**
  every lock-guarded write with a message saying so: `emctl schedule`, `emctl demo` with
  `--store`/`--ledger`, `emctl alerts`, `emctl watch poll|link`, and creating a new key
  directory. Before this ADR these ran on Windows without any protection against a second
  process. `emverify` and read-only commands are unaffected. A Windows lock (`LockFileEx` through
  `syscall.NewLazyDLL`, still standard library) waits for a Windows CI runner to test it.
  **Superseded for Windows** by the addendum "Windows file locks" below: Windows now locks with
  `LockFileEx`; only platforms with neither (solaris, illumos, aix, plan9, wasm) still refuse.
- **Not locked:** `emctl heads` (run it from one cron job; it only reads the ledger) and a manual
  `emctl weekly` beside the scheduler's weekly report.
- **Leftovers:** a process that crashes mid-run leaves a `runs/.pending-*` directory (ignored by
  listings and period packs) and, as before, possibly a pack in `runs/` that the ledger does not
  list.

### Checkpointed campaign steps: deferred
ADR-0002 planned per-step checkpoints (seed → settle → collect → reconcile → sign) so that a
crashed worker resumes. We defer them:
- Every scheduled run today seeds a **fresh simulated tenant**; a retry re-runs the whole fixture
  set in seconds, and nothing is lost but time. Re-running is also the stronger evidence: a pack
  never mixes captures made by two processes or two leases.
- A resumable run needs its partial state (plan, ground truth, captures) in storage every worker
  can reach, and an idempotent, resumable seed against a real tenant. Neither exists before the
  first live connector run (M365 is blocked on the founder's tenant).
- The signed plan is time-stamped before collection; resuming collection under an old plan after
  a long pause raises evidence questions (how long may a plan stay open?) that need a decision
  of their own.
- **Revisit** when live tenants are scheduled and a run takes long enough (seeding throttled by
  the provider) that re-running it after a crash is costly.

## Consequences
- `emctl schedule` refuses a second scheduler on the same store and schedule (two schedules with
  different names still run side by side). With `--queue-dsn-env`, add `--worker` processes to
  run more tenants in parallel.
- `emctl demo --store` can run beside a scheduler on the same store.
- The store gains lock files: `ledger.jsonl.lock`, `alerts.state.json.lock`,
  `schedule/<name>.lock`, `keys/keys.lock`, `watch/watch.lock`, and `.weekly.lock` in the weekly
  report directory. None is part of a pack (tested: the period pack of a store written by three
  concurrent `emctl demo --store` runs verifies and contains no lock file).
- A ledger append re-reads the ledger under the lock but verifies only the bytes added since this
  process last verified it (addendum below). Measured on the development container
  (2026-12-16, `BenchmarkLedgerFileAppend5000`): about **6 ms** per append on a 5,000-entry
  (3.2 MB) ledger, against about 0.49 s when every append replays the whole ledger (the first
  version of this ADR measured 0.34 s on a ledger whose entries were not recorded). The first
  append of a process, and any append after the check below fails, still verifies the whole
  ledger (about 0.48 s at 5,000 entries).

## Addendum (2026-12-16): incremental verification of locked appends
- **Status:** Accepted (delegated, ADR-0000; not a GATE). Implemented in `drift.LedgerFile`.

### Problem
Every append ran `ReadJSONL` over the whole file (hash check and replay of every entry, about
0.34 s of the 0.49 s at 5,000 entries) and then `SaveFile`, which serialised every entry again
(about 0.15 s). Both are JSON work per entry, so the cost grew with the ledger, not with the
append.

### How to know the verified prefix is unchanged
| Check | Sound? | Cost per append |
|---|---|---|
| (1) Size, the head entry's line, modification time and inode | **No.** An in-place rewrite of the same size keeps the inode, and `utimes(2)` restores the mtime (the tests do exactly this). ctime cannot be set from user space, but file timestamps are taken from a coarse clock, so two writes within one tick can share it, and inode numbers are reused once a renamed-over file is freed | O(1) |
| (2) SHA-256 of the file's first *size* bytes, against the digest kept after the last verification | **Yes**, assuming SHA-256 collision resistance, the assumption the hash chain, manifests and signatures already make | O(bytes): 1.8 ms for 3.2 MB here (SHA-NI) |
| (3) Keep the prefix bytes in memory and compare them | Yes, without any assumption | O(bytes), faster, but a second copy of the ledger stays in memory |
| (4) Append in place (`O_APPEND`) instead of writing a new file and renaming it | — | O(new entries) to write, but readers could see a half-written last line, and a crash would leave a torn line that every reader refuses. Gives up the "old or new file, never a partial one" property this ADR relies on |

**Decision: (2), with the atomic rename kept.** A metadata check (1) is not used even as a fast
path: it cannot be sound, and (2) costs about 1.8 ms.

### Design
- After every successful change `LedgerFile` keeps, in memory, the **verified prefix**: the
  replayed ledger (entries and tracker), its length in bytes and the SHA-256 of those bytes.
  Invariant: the bytes are exactly the canonical serialisation of the cached entries
  (`WriteJSONL`), and the cached ledger is what `ReadJSONL` returns for them.
- The next change, under the lock, reads the file. If it is at least as long as the prefix and
  the SHA-256 of its first *size* bytes equals the digest, only the bytes after them are verified:
  `readEntries` (the loop `ReadJSONL` itself runs) continues the cached replay line by line, and
  the new lines must be canonical. **Anything else** (shorter file, different digest, a new line
  that does not verify or is not canonical) drops the cache and runs the full `ReadJSONL` as
  before, which then refuses or accepts the file exactly as it did, with the same error.
- Entries a change appends are serialised canonically and verified by the same continuation
  (hash, chain, replay) against the cached state **before** they are written. The new file is the
  bytes just verified plus the new lines (unique temporary file, `fsync`, rename, as before); the
  hasher continues over the new lines, so the digest costs nothing extra.
- The cached state is never handed out: the update function gets its own copy of the entry slice
  and a deep copy of the tracker (`Tracker.Clone`), and `Update` returns another copy.
- An empty ledger is never cached (`ReadJSONL` takes the policy from the first entry); reading an
  empty file costs nothing anyway.
- The first read by a process is a full verification; it also serialises the ledger once to check
  that the file is canonical (a non-canonical but valid file is not cached; the next save writes
  the canonical form, as `SaveFile` always did).
- **Readers outside `LedgerFile` do not change:** `emverify`, `emctl bundle`, the API, alerts,
  the weekly report and every other reader still run the full `ReadJSONL`. What a verifier checks
  is unchanged.

### Why it is sound
1. `ReadJSONL` checks lines in order, each only against the state the lines before it left. The
   cached prefix ends with a newline, so `ReadJSONL(P‖T)` is `readEntries(ReadJSONL(P), T)`.
2. If the SHA-256 of the file's first *size* bytes equals the digest of P, those bytes are P, so
   the cached state is what a full read of them gives, and extending it with T gives exactly the
   full verification of the file. Errors are reported by the full read the fallback runs.
3. The check that the file still extends the entries this process saw (`ErrLedgerRewritten`) is
   unchanged and runs on that result.
4. The saved file is byte for byte what the previous implementation wrote (canonical
   serialisation of all entries); the property test compares it after every step.
5. One difference, a stricter one: entries that would not replay to themselves are now refused
   before they are saved. Before, they were saved and left a ledger no reader accepts (example
   in `TestLedgerFileRefusesEntriesThatDoNotReplay`: an empty, non-nil configuration fingerprint).
6. The update function and callers can change only copies. What remains outside the guarantee is
   in-process code that breaks `Update`'s documented contract by writing through maps or
   pointers inside existing entries; that is not a change to the file, and any full reader would
   refuse an entry it caused.

### Tests (`internal/drift/ledgerfile_incremental_test.go`)
- Property: two writers, random sequences of appends, multi-entry updates, refused appends
  (backfills, overlapping gaps), failed updates and reads; after every step the cached state and
  the returned ledger equal the full replay by deep equality and the file is canonical; each
  writer verifies the whole file at most once.
- Refused as before: a rewritten ledger and a truncated one (existing test); an earlier entry
  edited in place with the same size, same inode and the mtime restored; a different valid
  history of the same size written in place with the mtime restored (`ErrLedgerRewritten`); an
  edited entry in another writer's tail; a garbage line and an entry with a wrong hash appended by
  someone else. A valid non-canonical tail falls back to the full verification.
- The concurrency tests (goroutines, shared `LedgerFile`, four processes) pass with `-race`.

### Measured
Development container, 2026-12-16: Go 1.24.7, 4 vCPU Intel Xeon with SHA-NI, ext4 mounted
`nobarrier`. `go test -run '^$' -bench LedgerFile ./internal/drift`; entries of about 630 bytes
(three streams, configuration fingerprint, manifest digest, findings).

| Ledger | Before (full verification per append) | After (incremental) |
|---|---|---|
| 1,000 entries (0.64 MB) | — | 2.8 ms |
| 5,000 entries (3.2 MB) | 488 ms (505 ms at commit `88b7fed`, before this change) | 5.7 ms |
| 20,000 entries (12.6 MB) | — | 23 ms |
| First read of 5,000 entries by a process | 342 ms (`LoadFile`) | 478 ms (`OpenLedgerFile`; includes the canonical check) |

The remaining per-append cost grows with the file's **bytes** (read, SHA-256, copy into the new
file, `fsync`), about 1 ms per MB here, no longer with per-entry JSON work. The `fsync` of the
whole file was already there before. How much `fsync` costs on a production disk rather than this
`nobarrier` mount is **UNVERIFIED**. Revisit (option 4 with a recovery rule for a torn last line,
or segment files) only if ledgers reach tens of megabytes.

## Addendum (2026-12-16): Windows file locks with `LockFileEx`
- **Status:** Accepted (delegated, ADR-0000; not a GATE). Implemented in
  `internal/filelock/flock_windows.go`; tested on Windows by the CI job `go-windows`.

### Decision
- `internal/filelock` on Windows takes an exclusive `LockFileEx` lock on the same lock files as
  on Unix, and releases it with `UnlockFileEx` before closing the handle. `Acquire` waits
  (no `LOCKFILE_FAIL_IMMEDIATELY`); `TryAcquire` passes `LOCKFILE_FAIL_IMMEDIATELY` and reports
  `ERROR_LOCK_VIOLATION` as "held by another holder". Every other error is an error.
- Called through `golang.org/x/sys/windows` (v0.41.0, the newest release whose `go.mod` asks for
  no newer Go than 1.24; v0.42.0 and later require Go 1.25, checked on proxy.golang.org on
  2026-12-16) instead of `syscall.NewLazyDLL`: the Go team's maintained bindings, with the
  `Overlapped` type and error constants, rather than hand-written ones. It is linked only into
  Windows builds (on Linux and macOS `go list -deps` of the binaries does not include it), so
  Linux and macOS binaries and their SBOMs do not change.
- Build constraints: `flock_unix.go` for linux, darwin and the four BSDs (where `syscall.Flock`
  exists; not the `unix` tag, which also covers solaris, illumos and aix), `flock_windows.go` for
  windows, `flock_other.go` for everything else (`Supported = false`, `ErrUnsupported`).

### What the documentation says (Microsoft Learn, accessed 2026-12-16)
- `LockFileEx` (https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-lockfileex):
  `LOCKFILE_EXCLUSIVE_LOCK` "requests an exclusive lock"; `LOCKFILE_FAIL_IMMEDIATELY` "returns
  immediately if it is unable to acquire the requested lock. Otherwise, it waits." For a handle
  not opened for asynchronous I/O (Go's `os.OpenFile` does not use `FILE_FLAG_OVERLAPPED`;
  `syscall.Open`, Go 1.24.7 source) "this call waits until the lock is granted or an error
  occurs". "If the locking process opens the file a second time, it cannot access the specified
  region through this second handle until it unlocks the region": like `flock(2)`, two `Acquire`
  calls exclude each other inside one process too. "Locking a region that goes beyond the
  current end-of-file position is not an error."
- Same page, on crashes: "If a process terminates with a portion of a file locked or closes a file
  that has outstanding locks, the locks are unlocked by the operating system. However, the time
  it takes for the operating system to unlock these locks depends upon available system
  resources." No stale lock survives a crash, but the release is not necessarily immediate: a
  restarted scheduler may be refused for a moment ("already the scheduler of this store") and
  should simply be restarted by its supervisor. The cross-process test retries for up to 10 s.
- `UnlockFileEx` (https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-unlockfileex):
  "The region to unlock must correspond exactly to an existing locked region" and "Locks are
  released before the CloseHandle function is finished processing."
- `ERROR_LOCK_VIOLATION` is 33, "The process cannot access the file because another process has
  locked a portion of the file." (https://learn.microsoft.com/en-us/windows/win32/debug/system-error-codes--0-499-).
  That this is the code `LockFileEx` returns with `LOCKFILE_FAIL_IMMEDIATELY` on a held range is
  not stated on the `LockFileEx` page: **UNVERIFIED** from documentation; the `go-windows` job
  tests it (`TryAcquire` must report a lock held by another process, and by another handle in the
  same process, as busy without an error).

### One difference from `flock(2)`: the lock is mandatory for its bytes
"Locking a portion of a file for exclusive access denies all other processes both read and write
access to the specified region of the file" (`LockFileEx` page). Locking the whole lock file
would make the holder note ("pid 123 since …") unreadable, and the messages that name the holder
would lose it. The lock therefore covers **one byte at offset 64 KiB**, beyond the note (at most
80 characters): every holder locks the same byte, so they exclude each other, and the note stays
readable (`TestHolderNoteReadableWhileHeld`). Nothing ever reads or writes that byte.

### Tests on Windows (CI job `go-windows`, `windows-latest`, `GOTOOLCHAIN=local`)
- All of `internal/filelock` (in-process exclusion, 8 goroutines × 20 acquisitions never
  overlapping, a waiting `Acquire`, a lock held by a child process and released by the operating
  system when the child exits without unlocking, the readable holder note), and the whole test
  suites of `internal/drift` (four processes appending to one ledger), `internal/fixture/registry`,
  `internal/watch` and `internal/scheduler`.
- The four tests of `cmd/emctl/multiprocess_test.go` (three `emctl demo --store` at once on one
  fresh store, a refused second scheduler, worker flag checks, a refused second alert
  deliverer). The rest of the emctl CLI suite is not run on Windows: it was never ported and
  asserts Unix file modes.
- Skipped on Windows: one assertion only, the 0600 mode of the fixture registry file (Windows has
  no Unix permission bits; Go uses only the owner-writable bit there, `go doc os.Chmod`). No test
  is skipped. `-race` runs in the Linux job only.
- Before this addendum was merged, the Windows code was only **cross-compiled** (`GOOS=windows go
  vet ./...`, `GOOS=windows go test -c` for every package above, windows/amd64, 386 and arm64
  for `internal/filelock`); its first run on Windows is the `go-windows` job.

### Not covered (UNVERIFIED)
- **Rename over an open ledger.** Locked writers replace files by writing a temporary file and
  renaming it; Go 1.24.7's `os.Rename` on Windows is `MoveFileEx(..., MOVEFILE_REPLACE_EXISTING)`
  and Go opens files without `FILE_SHARE_DELETE` (Go 1.24.7 source). Whether a reader that does
  not take the lock (`emserver`, `emverify`, `emctl heads`) holding the ledger open at that moment
  makes the rename fail is **UNVERIFIED**; if it does, the append fails with an error (the
  ledger on disk stays the old, valid file), and the scheduler records the run as failed. The
  same may apply to antivirus scanners that open new files briefly. Revisit with a bounded retry
  if the Windows job or a Windows user shows it.
- Network shares (SMB): the `LockFileEx` page lists SMB 3.0 as supported, but a store shared by
  several hosts remains unsupported, as on Unix.
