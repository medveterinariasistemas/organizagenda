# Verification and operational runbooks

These procedures do not authorize a production release or an official WhatsApp
send. Assign an operator and reviewer, record the deployment identity and scope,
and keep all operational evidence private. Never use another project's database,
container, port, volume or credentials. Start with [environment setup](README.md).
The [MVP acceptance report](ACCEPTANCE.md) maps every approved criterion to
implementation, tests, executed gates and outstanding external release evidence.
Passing local gates does not close the final production checkpoint.

## Verification pipeline

Install the exact Go 1.27.3 and Node 26.7.0 toolchains, a Compose-capable container
engine, Python 3 and the locked dependencies:

```sh
npm ci --ignore-scripts --no-audit --no-fund
npm --prefix web ci --no-audit --no-fund
npm run test:e2e:install
npm run verify
npm run verify:ci -- --engine docker
```

On disposable Linux CI runners Chromium also needs its OS dependencies:
`npm run test:e2e:install -- --with-deps`. Local runs must not install system
packages or change a shared engine's configuration automatically.

The GitHub workflow uses a hosted Ubuntu 24.04 runner, SHA-pinned official
actions, read-only repository permission and no persisted checkout credential.
It runs on push, pull request and manual dispatch, not `pull_request_target`.
There are no production secrets, Meta credentials, deployment actions or
artifact uploads. npm and Go caches contain dependency/build caches only;
database snapshots, credentials, browser traces and request bodies are not
uploaded. Redocly telemetry is explicitly disabled.

`npm run verify` runs formatting/shell checks, generator/CI isolation tests,
OpenAPI 3.1 structure/reference/security/operation checks, Go vet and command
builds, frontend lint, all component tests, typechecks and production build.
Frontend lint deliberately uses the existing strict TypeScript/no-unused
checks; it does not claim ESLint coverage or add an incompatible TypeScript
parser. OpenAPI summaries are optional; structural and semantic checks are not
disabled. The identical duplicated idempotency-parameter mapping was removed
when introducing real YAML validation.

`scripts/ci.py` creates a new private child directory under ignored
`deploy/secrets`, generates a random Compose project, chooses free loopback ports,
and refuses existing resources with its generated names. It never loads an
existing database URL or credential file. Production database/provider
environment values and focused browser selectors are discarded. Only its new
application/migrator/admin URLs enter child environments, never arguments or
console output. The migrator CLI runs before the suite.

All Go packages then run with race detection, uncached tests and bounded package
parallelism, including real migration/lock/role-permission checks. The browser
gate runs **every** suite with a fresh database/login budget per suite and real
API/PostgreSQL at all three viewports. It refuses occupied preview/API ports,
does not reuse a running application, and never starts dispatch against Meta.
All five runtime/tool images are built. The pipeline then runs the isolated
HTTPS runtime and separate-project restore acceptance described below. Normal success/failure cleanup
removes only this project's database container, volume, networks, image tags,
temporary credentials and optional tunnel. Base images/build caches are not
globally pruned. A failed gate or failed cleanup returns nonzero.

Business-isolation acceptance in `backend/internal/api/isolation_test.go` covers
all 44 registered business HTTP routes. A source-inventory guard requires the
matrix to change when a route is added or removed. Production HTTP handlers,
real durable sessions and least-privilege PostgreSQL connections exercise both
owners, a linked and then unlinked organizer, an administrator without business
membership and anonymous requests. Authorized controls must succeed (except
organizer reminder writes, which remain owner-only). Completed history and
independently counted indicators prevent empty responses from masking leaks.
Foreign path, query and command IDs are rejected even when the caller can access
both businesses. Hashes of every public table must remain identical across
denied operations, including jobs, idempotency, consent and audit state; row
contents remain in process memory, not logs or artifacts.

With `APP_ENV=test` and all three explicit isolated `TEST_*DATABASE*URL` variables
configured as documented in [the test harness](../tests/e2e/README.md), the focused
command is `go -C backend test -race -count=1 ./internal/api -run '^TestBusinessIsolation'`.
The default database CI stage includes this matrix automatically. Synthetic
channel/template snapshots and queued campaigns in this test are not official
approval or send evidence: no worker runs and no provider attempts are created.
The controlled-network web integration suite separately guards all declared
operational routes and checks cancellation/cache erasure on business switch.

Professional acceptance in `backend/internal/catalog/professionals_test.go` and
`backend/internal/scheduling/catalog_invariants_test.go` uses real PostgreSQL
records, both an independent professional and the responsible person's optional
existing-account association. It checks active selection and actual booking,
renaming for subsequent bookings, and deactivation without changing completed
consumption or existing appointments. Neither creation nor lifecycle commands
create login accounts or sessions. Blank creation/rename commands leave the
catalog unchanged; inactive professionals cannot receive new bookings or new
assignments through appointment edits. Existing web catalog tests additionally
check visible validation/focus and the "use my name" flow without inferred login
creation. With the same explicit isolated database environment, run
`go -C backend test -race -count=1 ./internal/catalog ./internal/scheduling -run 'TestProfessional|TestCatalogAndClientChanges'`
and `npm --prefix web run test:unit -- test/catalog.test.tsx`.

Podman is also supported:

```sh
npm run verify:ci -- --engine podman
```

For the documented macOS Podman loopback forwarding issue, add `--tunnel`.
This owns a separate loopback SSH tunnel and private host-key file; it does not
reuse or modify the development tunnel or machine settings. A Compose provider
must already be installed. `--stage database` or `--stage browser` runs a focused
gate on another newly owned database project, not the current development DB.
`--stage deployment` runs only the runtime/restore gate, including its five image
builds, on two additional owned projects:

```sh
npm run verify:ci -- --engine docker --stage deployment
# macOS Podman, with an already installed Compose provider:
npm run verify:ci -- --engine podman --tunnel --stage deployment
```

The deployment gate uses newly generated private credentials and a test-only
self-signed certificate trusted only by its in-memory HTTPS client. It applies
the migration image twice and verifies the reviewed version inventory is not
duplicated. It checks internal API/worker readiness, unpublished API/worker ports,
secure session-cookie attributes, initial password change, explicit membership,
origin protection, SPA deep links and API/worker restart durability.

Synthetic accounts and an uncertain dispatch fixture are seeded only with the
driver's explicit `DEPLOYMENT_TEST_RUN=1` opt-in against its newly owned source.
The fixture does not simulate or authorize a real provider request. Source
web/API/worker are stopped before hashing every public table and creating a
private PostgreSQL 18 custom archive. A distinct recovery Compose project has
new role passwords, a separate volume/network, a new restore database and no
source connection files. Restore is single-transaction, exit-on-error and
preserves app grants without granting DDL. Running the migration image on the
restored DB must be a no-op; every restored table fingerprint must match before
starting the recovery runtime.

Both workers remain `AUTOMATION_ENABLED=false`, without provider credentials.
Pending jobs stay unclaimed and unknown attempt/job ownership remains unchanged
through restart and restore. The recovered API must recognize the restored
session and business records; logout is tested only on recovery. Critical durable
rows and the frozen source are checked again. The archive/checksum and credentials
are temporary, private and never uploaded. This is a synthetic recovery rehearsal,
not production data-loss/RPO/RTO certification, permission to replay uncertainty,
or an official WhatsApp smoke. A new reviewed migration changes the gate's explicit
release-version expectation; do not silently infer success from any schema present.

`sh scripts/verify.sh database|browser` instead requires all explicit test opt-in
variables, with no silent database skips; see [test commands](../scripts/test.sh).

Cancellation forwards a signal to the owned command group and attempts scoped
cleanup. SIGKILL, host failure or loss of the container engine cannot guarantee
cleanup: inspect the printed random project identity and its labels before
removing any leftovers. Do not use global stop/prune commands. The hosted runner
is disposable; persistent self-hosted CI needs a separately reviewed orphan
cleanup policy. The workflow can be validated locally with `actionlint`; a local
run is not evidence that GitHub has executed it.

## Release and bootstrap checklist

1. Record approved requirements, release digest for all five images, database
   version, migration range, operator, reviewer and rollback image identities.
2. Verify backups and an isolated restore rehearsal. Confirm retention and
   recovery objectives have named owners and explicit approval.
3. Keep every worker paused, provide HTTPS material and least-privilege
   file-secret mounts, and verify exact `APP_ORIGIN` and exposure/firewall scope.
4. Apply the separate forward-only migration image. Any failure blocks release.
   Never run migrations inside replicas or use a destructive down migration.
5. Bootstrap the initial administrator only once, interactively, as described in
   [runtime setup](README.md#build-migrate-and-start). Change the initial password
   at first login, then provision businesses, timezones and explicit memberships.
   An administrator does not receive implicit business access.
6. Start API/web with workers still paused. Verify trusted HTTPS, internal
   readiness, login/logout/revocation, workspace isolation and safe process logs.
7. Resume dispatch only after the reconciliation and official-channel gates
   below are satisfied. Green health or CI alone does not authorize dispatch.

Rollback returns API/web to the recorded compatible images and leaves workers
paused. Preserve the database, queue, inbox, attempts and audit records. Software
rollback cannot undo a submitted message, undo consumption or reopen a terminal
appointment. Confirm schema compatibility before starting an older image.

## Pause and controlled resumption

Use the Compose function and exact project from the environment guide. For a
planned pause, change the worker configuration and **recreate**, not just restart,
the worker:

```sh
export AUTOMATION_ENABLED=false
compose --profile runtime up -d --no-deps --force-recreate worker
```

Check `dispatch_enabled:false` for every deployed worker and review its durable
jobs/attempts. For an incident or maintenance freeze, stop all worker replicas:
`compose --profile runtime stop worker`. A forced stop can leave in-flight work
uncertain; it is not proof that no external effect occurred. Every deployment
unit must be paused, not just one local process or one Compose replica.

Before resuming:

- Establish the incident/backup interval and list logical messages, original
  attempts, private correlation and accepted/delivered/unknown evidence through
  authorized histories and protected operational records.
- Preserve `prepared`/`unknown` ownership, campaign reservations, original
  reactivation cycle, schedule revision, consent/destination versions and shared
  168-hour frequency history. Lease expiry, a new process or a software rollback
  is never permission to send again.
- Reconcile only authenticated, matching provider evidence through the existing
  signed inbox/typed reconciliation path. Do not invent a Meta historical-status
  endpoint, copy an acceptance onto another cycle, or substitute a current phone
  for the original destination. An ACK is not delivery or appointment completion.
- Contradictory/unassociated evidence and any unprovable external outcome remain
  explicit and blocked. Never reset counters/gates, delete an attempt, edit SQL
  status fields, fabricate a new reply token or create a replacement campaign to
  make monitoring appear green.
- Require reviewer approval of the remaining uncertainty and the exact recovery
  scope. If safe reconciliation is unavailable, keep dispatch paused and escalate;
  no unsupported manual replay/recovery command is implied by this runbook.

Only after approval set `AUTOMATION_ENABLED=true` and recreate the intended worker
units. Watch safe snapshots and durable effects; stop again on unexpected claims,
unknowns or contention. Never repeat an uncertain mutation automatically.

## Backup and isolated restore

Use PostgreSQL **18** dump/restore utilities from the pinned database image, not
an unrelated host PostgreSQL 16 client. Backups contain personal data, audit
records, sessions and durable communication ownership: restrict access and store
them encrypted on approved private storage. Do not include provider secrets,
plaintext passwords, HTTP captures or raw webhook bodies.

For a planned consistent maintenance point, pause dispatch, drain/identify
in-flight attempts and freeze mutations by stopping web/API when required:
`compose --profile runtime stop web api worker`. Document the webhook outage and
the provider's verified retry limitations; never assume indefinite redelivery.
Online MVCC backups remain database-consistent but cannot include external
acceptances or database commits after the snapshot. Record that recovery gap.

Choose a new absolute backup path in a private directory. In a shell with
`set -eu`, with `BACKUP_FILE` set explicitly:

```sh
set -eu
set -C
umask 077
: "${BACKUP_FILE:?Choose an explicit private backup file}"
test ! -e "$BACKUP_FILE"
if ! compose exec -T postgres pg_dump -U organizagenda_migrator \
    -d organizagenda --format=custom > "$BACKUP_FILE"; then
  echo "Backup failed; quarantine the partial file and do not release it." >&2
  exit 1
fi
compose exec -T postgres pg_restore --list < "$BACKUP_FILE" > /dev/null
openssl dgst -sha256 "$BACKUP_FILE"
```

The container-local administrative connection is restricted to the deployment
operator; no password is supplied in arguments. Record archive checksum,
PostgreSQL/migration/image versions, UTC snapshot interval and protected storage
location. A parsable archive/checksum is **not** a restore rehearsal.

Restore only to a **separate recovery project** with new credentials, no public
traffic, no enabled worker and no automatic deployment hooks. Rebind the Compose
function to that exact recovery project first. Never overwrite the source or a
shared database. In a `set -eu` shell:

```sh
set -eu
RESTORE_DB="organizagenda_restore_$(openssl rand -hex 12)"
compose exec -T postgres createdb -U postgres --template=template0 \
    --owner=organizagenda_migrator "$RESTORE_DB"
compose exec -T postgres psql --no-psqlrc -U postgres -d "$RESTORE_DB" \
    -v ON_ERROR_STOP=1 \
    -c "REVOKE ALL ON DATABASE \"$RESTORE_DB\" FROM PUBLIC"
compose exec -T postgres pg_restore -U organizagenda_migrator \
    --dbname="$RESTORE_DB" --exit-on-error --single-transaction --no-owner \
    < "$BACKUP_FILE"
compose exec -T postgres psql --no-psqlrc -U postgres -d "$RESTORE_DB" \
    -v ON_ERROR_STOP=1 \
    -c "GRANT CONNECT ON DATABASE \"$RESTORE_DB\" TO organizagenda_app"
```

Provision new private application/migrator connection files explicitly naming the
restored database. Do not change the live environment's files. Verify archive
integrity, migration tracking, expected app-role DML/DDL boundaries, schema
readiness and business relationships. Review immutable consumption/audit,
deduplicated inbox, attempts, reservations/cycles, consent/destination versions
and reply-token hashes. Compare protected restore evidence and invariants, not
an invented zero-unknown target or inconsistent counts sampled during an online
backup. Migrate forward separately only if required by the reviewed recovery
release. Do not run mutation acceptance suites against real restored customer
data; those suites provision their own synthetic test databases.

**A restored DB is not permission to dispatch.** Messages accepted after its
snapshot might be absent entirely, and old consent/cycle/frequency state might
now be stale. Determine that gap using protected provider evidence and surviving
external records, then use only supported authenticated reconciliation. If a
missing effect cannot be recovered safely, keep automation disabled. Do not
replay the queue, regenerate missing capabilities, or treat a cleared queue as
proof that no send happened.

Record measured recovery time/data-loss interval, integrity checks, uncertainty,
operator/reviewer signoff and exact recovery images. RPO/RTO values need explicit
operational approval; none are silently chosen here. The automated synthetic
restore gate above validates the test topology; writing these commands alone
does not certify a restore or authorize recovery of real customer data.

## Retention and disposal gate

Before real operation, the accountable business/privacy owner must approve a
retention register, legal basis, access controls, retention duration/trigger,
legal holds, disposal method and verification evidence for each dataset:

| Dataset | Required constraint before any disposal |
|---|---|
| Client/contact, consent and consumption | Preserve only approved business/legal purpose; do not silently copy authorization across phone versions. |
| Attempts, jobs, inbox and frequency/cycle ownership | Keep evidence needed for deduplication, delayed authenticated callbacks, uncertainty, original-cycle reconciliation and the full recovery horizon. |
| Appointment history and append-only audit | No ad hoc deletion/update/truncate; any approved privacy lifecycle requires a separately reviewed implementation. |
| Sessions, idempotency and reply-token hashes | Respect expiry plus replay/recovery obligations; deletion must not reopen an old command or create a new send capability. |
| Process/proxy logs | Private bounded schema, access control, rotation and approved retention; never enable body/header/URL logging as routine diagnosis. |
| Backup/recovery copies | Encrypted private storage, tested readability, access revocation and expiry under the same approved holds and recovery horizon. |

No automatic customer-data purge is introduced. Missing durations, ownership or
restore/reconciliation evidence blocks production approval rather than selecting
arbitrary defaults. Deleting a backup does not erase the live DB; restoring an
old backup must not resurrect revoked consent or already consumed cycles.

## Authorized official WhatsApp smoke

This is a manual, separately authorized release gate, not a CI test. Obtain
explicit permission for the named test business, approved recipient(s), purposes,
message count, templates and execution window before any real Meta request.
Use consenting controlled phones and a clearly synthetic business/test history;
do not involve unrelated contacts, clinical content or patient records.

1. Verify trusted public HTTPS, least-privilege credentials, webhook registration
   and administrator/operator separation. Inspect official identity/templates
   through the existing interactive admin commands. Review complete template
   content/hash and correct marketing/utility purpose; a database fixture is not
   provider approval. Keep the worker paused while configuring.
2. Record current explicit permissions and destination versions for each
   purpose. Plan independent authorized recipients when the shared 168-hour
   campaign/reactivation window would prevent a second smoke. Do not bypass or
   shorten that window or reset an already consumed cycle.
3. Prepare one reviewed campaign, one eligible reactivation cycle with completed
   synthetic past attendance, and one future reminder as authorized. Use normal
   UI/commands and actual availability/thresholds, not manual DB timestamps,
   consent edits or counterfeit provider snapshots.
4. Enable only the intended worker scope. Observe one logical communication and
   original attempt per approved case. Record minimal protected message/provider
   identifiers and timestamps, never tokens, payloads, phone dumps or public
   screenshots. Provider acceptance must remain distinct from delivery; an
   uncertain result stops the smoke and requires reconciliation, not retry.
5. Verify an authenticated signed webhook is persisted before ACK, correlated to
   the original destination/cycle/revision, and reconciled monotonically.
   Duplicate delivery must not cause another attempt or repeated counters.
   Controlled recipient confirmation of receipt complements, not replaces,
   authenticated delivery evidence.
6. For authorized reminder replies, verify the opaque button applies only to its
   bound current appointment/revision/state and cannot reopen a terminal record.
   Stale, contradictory, duplicate or unprovable evidence must remain explicit.
7. Pause dispatch, review exact effects/exclusions and outstanding uncertainty,
   revoke/retain test credentials under the approved policy, and collect
   operator/reviewer signoff. Missing delivery, retention or recovery evidence
   stays pending; synthetic CI results never certify this gate.
