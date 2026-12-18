# Running a test step by step (`emctl seed`, `collect`, `reconcile`, `run`)

_Status: v1 · 2026-12-18 · simulated provider only · PRD F-CLI-01, FR-CLI-01, F-SEED-07_

`emctl demo` runs the whole test in one go: pre-register the plan → seed → sign the seed record → collect → reconcile → sign the
pack → verify. The commands on this page run the same test **one step at a time**, so you can look
at what each step did before the next one starts. They write the same evidence packs as `emctl
demo`, and `emverify` checks them the same way.

| Command | What it does | What it writes |
|---|---|---|
| `emctl seed` | For every fixture set: signs and time-stamps the **pre-registration** (the test definition and plan version, before any write to the tenant; ADR-0026), seeds the set into the simulated tenant, records the ground truth, then signs and time-stamps the **seed record** (`plan.json`). | `run-state.json`, `work/<set>/ground-truth.json`, `<set>/preregistration.json`, `preregistration.dsse.json`, `preregistration.tsr`, `plan.json`, `plan.dsse.json`, `plan.tsr` |
| `emctl collect` | Reads every seeded item back (seed verification), then collects every set through its signed plan's recipe (and second path, if any). | `work/<set>/collected.json`, raw responses in `work/captures/` |
| `emctl reconcile` | Reconciles each collection against its ground truth, re-reads missed items (stability re-read), **seals and signs the pack**, verifies it, and records it in the store / ledger. | the rest of each `<set>/` pack (or `<store>/runs/<runId>`), `summary.json` |
| `emctl run` | `seed`, then `collect`, then `reconcile`, through the same run directory. Same flags as `seed`. | everything above |
| `emctl fixtures expand FILE` | Prints one fixture set's expansion as canonical JSON: every item's expected final state with its marker, the seeding steps, `sourceHash` and `expectedHash`. Seeds nothing. | stdout, or `--out FILE` |

```
make build
bin/emctl seed      --out .em/run --drift page-off-by-one     # seed + signed plans
cat .em/run/work/sim-mail-core/ground-truth.json | head        # inspect what was planted
bin/emctl collect   --out .em/run                              # seed read-back + collection
bin/emctl reconcile --out .em/run                              # reconcile + signed pack + verify
bin/emverify --key .em/run/keys/root-key.pub.pem --tsa-root .em/run/dev-tsa-root.pem .em/run/sim-mail-core
```

## 1. The run directory

`--out` (default `.em/run`) is the run directory. It must not exist yet, or be empty.

```
run-state.json            which steps are done, and every setting the later steps reuse
keys/, dev-tsa-root.pem   publisher key and development TSA root, as `emctl demo` writes them
tenant/                   the simulated tenant (unless --tenant names another directory, §3)
work/captures/            every raw response: seeding, seed read-back, collection, stability re-read
work/<set>/ground-truth.json   what seed planted (canonical JSON; the signed plan pins its hash)
work/<set>/collected.json      what collect read (collection, seed read-back, collection window)
<set>/                    the evidence pack: the plan after seed, the rest after reconcile
summary.json              after reconcile, the same file `emctl demo` writes
```

Settings are given once, to `seed` (or `run`): `--fixtures`, `--drift`, `--key` / `--kms-key`,
`--tsa-url`, `--store` or `--ledger`, `--path-b`, `--requirement-profile`, `--tenant`,
`--namespace` / `--rotate`, `--keep-namespaces`. `collect` and `reconcile` take only `--out` and
read the rest from `run-state.json`.

- `--drift PROFILE` is the simulated provider's behaviour **after seeding**: seeding always runs
  against a correctly behaving tenant, and `collect` switches the tenant to the profile, as
  `emctl demo --drift` does. It is chosen at `seed`, because the plan is signed there and
  registers the listing caps documented for that behaviour (PRD FR-ENG-04).
- With `--store DIR`, the fixture sets are registered in the store's registry at `seed`, the
  key is `<store>/keys`, the pack is built in a `<store>/runs/.pending-<set>-…` directory, and
  `reconcile` renames it to `<store>/runs/<runId>` and appends the run to `<store>/ledger.jsonl`,
  exactly as `emctl demo --store` does. Period packs (`emctl bundle`) include these runs.

## 2. Order, reruns and failures

**Order.** Each step refuses to run before the one it needs:

| You run | Before | You get |
|---|---|---|
| `collect` or `reconcile` | `seed` | `… is not a seeded run directory (no run-state.json): run emctl seed --out DIR first` |
| `reconcile` | `collect` | `… has not been collected yet: run emctl collect --out DIR first` |
| `collect` | a set's signed plan is missing | `… no committed plan in …` |
| `collect` | a signed plan was edited, or the key changed | `… is not the payload its signature covers (edited after it was committed?)` / `… does not verify with signing key …` |

**Reruns are refused, not repeated (decision).** A run directory holds one run. A second `seed`,
`collect`, `reconcile` or `run` on the same directory is refused with `… already ran at …` and
changes nothing. The reason is the pre-registered plan: collecting or reconciling again and
keeping the result one prefers would be choosing results after seeing them, which signing the
plan before collection exists to rule out. To test again, start a new run directory. Every run
that is sealed stays recorded (store, ledger); none is replaced.

**Failures.** A step that fails leaves the run directory as it was, so it can be retried:

- `seed` saves the tenant and `run-state.json` only at the end. A failed seed leaves a directory
  without `run-state.json`, which a later `seed` refuses (`… is not a run directory …`): remove it
  or use a new `--out`.
- `collect` saves nothing until every set is collected (the tenant included); a retry collects
  all sets again.
- `reconcile` records each pack in `run-state.json` the moment it is sealed. A retry after a
  later set failed seals only the sets not yet sealed, so no set is sealed or appended to the
  ledger twice.

The verdict exists only inside a sealed, signed pack; no step writes an unsigned verdict file.

## 3. The simulated tenant, namespaces and reset (PRD F-SEED-07)

The steps run in separate processes, so the simulated tenant they share is saved on disk in a
**tenant directory**: `tenant.json` (the simulator's full state), `runs.json` (runs not yet
reconciled, per namespace) and `tenant.lock` (held while a command uses the tenant, so two
commands never interleave on it).

- **Default: one tenant per run** (`<out>/tenant`). Nothing accumulates, as with `emctl demo`
  and `emctl schedule`, which seed a fresh simulated tenant for every run.
- **Shared tenant** (`--tenant DIR` on several runs). This emulates a long-lived test tenant: every
  run seeds into the same tenant, so data would pile up. Two things stop it:

**Rotation scheme.** Every seed goes into a **namespace** (the simulator records it on each
container it creates; it is not part of the API and changes no response):

| `--rotate` | Namespace | Use |
|---|---|---|
| `run` (default) | the run directory's ID, `rd-<16 hex>` | one namespace per run; remove it once the run is reconciled |
| `day` / `week` / `month` | `d-2026-12-18` / `w-2026-w51` / `m-2026-12` (UTC) | runs of one period share a namespace; remove whole periods |
| `--namespace NS` | `NS` (`[a-z0-9][a-z0-9._-]{0,63}`) | your own scheme |

**Reset.** `--keep-namespaces N` on `seed`/`run` removes, after seeding, every namespace except
the newest N (by first use). `emctl tenant reset --tenant DIR (--namespace NS… | --keep N |
--all)` does the same by hand, and `emctl tenant list --tenant DIR [--json]` shows each namespace
with its containers, items and unreconciled runs. Removing a namespace deletes its containers,
every item in them (deleted, moved and reply items included) and every stored file only they
used. The ID sequence and the simulator's clock go on, so new IDs never repeat removed ones.

- A namespace with a run that is **not yet reconciled** is never removed, unless `tenant reset
  --force`; that run then cannot be completed (its containers are gone, so `collect` fails with
  HTTP 404: a collector error, never a verdict).
- **History is kept.** A reset touches only the tenant. Evidence packs (with their raw
  captures), the store and the drift ledger are not changed, and packs whose tenant data was
  removed still verify (test `TestSharedTenantRotationAndReset`).

### 3.1 Live connectors: what a reset would need (not built)

Reset and rotation are built for the simulator only. For the live connectors they are **not
built**; this is what they would need. Nothing here has been tried against a live tenant.

| Provider | Rotation unit | Reset would need | Open points |
|---|---|---|---|
| Microsoft 365 mail | a folder per namespace | `DELETE /users/{id}/mailFolders/{id}`, permission `Mail.ReadWrite` (least privileged; https://learn.microsoft.com/en-us/graph/api/mailfolder-delete?view=graph-rest-1.0, accessed 2026-12-18). | The seeder's declared scopes would grow (a reset identity separate from the read-only collector). The same page notes that items in the recoverable-items deletions folder may not be deletable and links to Exchange deleted-item retention: **UNVERIFIED** whether deleted test folders count against mailbox quota until purged, and how retention or holds on the test tenant interact with it. |
| Gmail | a label per namespace | Moving the namespace's messages to trash (`messages.trash`, already used for seeding). `messages.delete` "Immediately and permanently deletes the specified message. This operation cannot be undone." (`docs/providers/gmail-messages.md` §2, from the Gmail API reference cited there); the connector never uses it, and a reset should not either. | Gmail Help says messages in Trash are deleted after 30 days (https://support.google.com/mail/answer/7401, as cited in `docs/providers/gmail-messages.md` §7); whether trashed messages count against the mailbox until then is **UNVERIFIED**. Removing labels needs `labels.delete`: **UNVERIFIED**, not checked. |
| Slack | a channel per namespace | `chat.delete` with the seeding user's token, scope `chat:write`; "may only delete messages that user themselves can delete in Slack", and a bot token only messages posted by that bot (https://docs.slack.dev/reference/methods/chat.delete, accessed 2026-12-18). | Archiving channels and workspace retention settings: **UNVERIFIED**, not checked. Rate limits for bulk deletion: **UNVERIFIED**. |

In all three, the reset must run under its own identity and must never touch anything outside
the namespaces EvidenceMesh created (ground rule 4: authorised test tenants only). Any ToS
question goes to `docs/legal/OPEN_QUESTIONS.md` before this is built.

## 4. Limits

- Simulator only: `seed` refuses a fixture set for another provider. Live connector runs wait on
  the founder's test tenants (`docs/STATUS.md`).
- A KMS signing key (`--kms-key`) is opened again by `collect` (to check the plan's signature)
  and `reconcile` (to sign the manifest), so AWS credentials must be available to both.
- Rotating the signing key between `seed` and `reconcile` makes `collect`/`reconcile` refuse the
  run (the plan was signed by the earlier key). Finish runs before rotating.
- `emctl schedule` still runs each scheduled run in one process (`runSet`); the steps are for
  operators, not for the scheduler (SCHEDULER.md §7).
