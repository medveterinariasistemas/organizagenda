# Environment and operations

See [verification and operational runbooks](RUNBOOKS.md) for CI, release gates,
official-provider smoke, worker pause/reconciliation, retention and isolated
backup/restoration. Those procedures do not imply production approval.
Run `npm run verify:ci -- --engine docker --stage deployment` for automated
HTTPS/restart/backup/restore acceptance using two newly owned projects. For local
Podman add `--tunnel` when needed. Both workers stay paused; existing environments
and their credential files are never selected. See the runbook for evidence and
recovery limitations.

## Container runtime and same-origin HTTPS

The `runtime` Compose profile adds separate API and worker images. The web image
contains the production SPA **and** its Nginx HTTPS reverse proxy: a separate
static-file hop is unnecessary. Only the web HTTPS port is published for the
application, on loopback by default. `/api/` is forwarded unchanged to the
internal API; SPA deep links return the application shell. Missing assets and
dotfiles return 404, and `/health/` is not exposed by the proxy. The frontend
uses relative API URLs, with no build-time credential or alternate API origin.

All base images are pinned by multi-platform registry digest: Go 1.27.3,
Node 26.7.0, Nginx 1.30.0 and PostgreSQL 18.3. Backend builds are static, include
timezone data and CA roots, and run in `scratch` without a shell/compiler.
The web build restores the lockfile and type-checks production sources; the
existing test/typecheck commands must still run separately, including tests.
The root build-context allowlist excludes local credentials, environment files,
dependencies, build output and session artifacts. Never pass secrets as build
arguments, copy them into images, or publish a build-context archive.

### Prepare a new environment

Use the isolated database setup below. New credential generation also writes
private `container_application_database_url` and `container_migration_database_url`
files, using Compose DNS `postgres:5432` rather than the host loopback URL.
Existing generated environments can add those two files without rotating
passwords, modifying the database, or replacing host-side URLs:

```sh
python3 deploy/create-local-secrets.py --runtime-only
```

Both generation modes refuse existing destination files. `--directory PATH`
creates a separate environment for isolated validation; it does not select or
modify a database. `SECRETS_DIR` can point Compose at that environment's private
secret directory; it defaults to `deploy/secrets`. Never point validation at
another project's files, ports, network or data volume.

Provide a valid certificate chain and private key for the public hostname,
outside source control. Compose defaults to private `deploy/secrets/tls.crt`
and `deploy/secrets/tls.key`; `TLS_CERTIFICATE_FILE` and `TLS_KEY_FILE` override
those paths. Keep the parent directory mode 0700 and private files mode 0600.
Missing/invalid TLS material fails startup; there is no HTTP fallback, automatic
certificate issuance, bundled key or fake production certificate.

For **local validation only**, in a new environment with no existing TLS files:

```sh
test ! -e deploy/secrets/tls.key && test ! -e deploy/secrets/tls.crt &&
(umask 077; openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
  -subj '/CN=localhost' \
  -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1' \
  -keyout deploy/secrets/tls.key -out deploy/secrets/tls.crt)
```

Trust that certificate explicitly in the isolated client; do not disable TLS
verification in normal requests or install a development CA globally. Production
needs a certificate trusted by its clients. Renewed files installed by atomic
replacement require recreating the web container to rebind the new files, then
checking the served certificate; a process reload alone can retain old mounts.

### Build, migrate and start

Use Docker Compose v2 or Podman with a Compose provider. Commands below use a
shell function from the repository root; replace `podman compose` with
`docker compose` when appropriate. Explicit profiles also work with
podman-compose 1.5.0, which does not automatically enable a tool's profile when
that service is named.

```sh
compose() {
  podman compose --env-file deploy/.env -f deploy/compose.yaml "$@"
}
compose --profile runtime --profile tools build
compose up -d postgres
compose --profile tools run --rm migrate
compose --profile tools run --rm admin -name 'Administradora' -login 'administradora'
compose --profile runtime up -d api worker web
```

The administration command requires an interactive terminal and reads the
password without echo. No default account/password is created; the first login
requires password change. Bootstrap is initial provisioning only, not a release
step to repeat. The `tools` profile provides separate migration/admin images;
neither runs inside an API/worker replica. Migration failures must stop the
release before starting/updating the application. Repeated migrations serialize
and are no-ops when current; there is no automatic destructive rollback.

Default origin is `https://localhost:8443`. Set `APP_ORIGIN` to the **exact**
public HTTPS origin, including a nonstandard port, when changing `HTTPS_PORT`
or hostname. Production rejects HTTP origins. `HTTPS_BIND_ADDR` defaults to
`127.0.0.1`; publishing another interface is an explicit operator decision after
TLS, firewall and authorization checks. PostgreSQL retains its loopback-only
development publication; API and worker publish no host ports. This is a
single-host bridge-network topology: its database traffic is not encrypted.
Remote/managed production databases require an independently provisioned private
connection file with TLS verification and the existing least-privilege roles.

For release promotion, override `API_IMAGE`, `WORKER_IMAGE`, `WEB_IMAGE`,
`MIGRATE_IMAGE` and `ADMIN_IMAGE` with the exact promoted registry digest
references, then deploy without rebuilding (`up --no-build`). Defaults are
explicitly local build tags, not production release identities. Preserve the
five resolved image identities with release evidence; do not use `latest` or
rebuild mutable tags during rollback. New releases still run the separate
migration image before updating replicas.

### Secrets, privileges and readiness

API, worker and both administration flows accept exactly one of `DATABASE_URL`
or `DATABASE_URL_FILE`; Compose mounts only the application-role URL.
Only the migration tool receives the migrator URL. Neither receives the
PostgreSQL superuser password. Application/provider file secrets must be readable regular files with
no group/other permission bits, at most 64 KiB, and one nonempty line. Values,
DSNs and file contents are never printed on configuration errors.

Official WhatsApp references retain their `WHATSAPP_` names and can use either
the corresponding environment value **or** `<REFERENCE>_FILE`. Supplying both
fails closed, without falling back to one source. To use the provider, add a
private Compose override granting only the required secret mounts and `_FILE`
variables to API/worker/admin. No Meta credentials, business configuration or
provider approval are supplied by these images. Do not mount an entire home,
secret directory or container-engine socket. Keep automation paused until the
official configuration, reconciliation and release gates are satisfied:
`AUTOMATION_ENABLED` defaults to `false` and accepts only `true` or `false`.

Runtime containers have read-only root filesystems, no-new-privileges, PID limits
and all capabilities removed except `DAC_OVERRIDE`. They deliberately run as
container UID 0 to read private host-file bind secrets, whose UID/GID/mode
remapping is not portable across Compose providers. This is **not** a non-root
deployment claim: do not run privileged or on host networking, and preserve the
capability/mount boundaries. The proxy uses only a bounded, noexec/nosuid tmpfs
for DNS configuration and temporary request data. Database persistence is a
separate project-owned volume.

API health probes check internal HTTP readiness. Worker health checks the
application-role database/schema even while paused; it does not prove job-loop
progress, provider readiness or delivery. Use the existing operational snapshots
and durable job/attempt states for those distinctions. Web health verifies the
local HTTPS listener/static shell, not the API; only that internal fixed-target
probe skips trust checking because the deployed certificate can have a public
hostname rather than loopback. Normal application traffic must verify TLS.

The proxy reads its container DNS resolvers and refreshes the API address every
10 seconds, recovering from a changed container IP without restarting web.
Single-replica replacement can briefly return 502/504; it is not zero-downtime
deployment. Proxy upstream retries are disabled. Recheck readiness with GET,
never automatically replay an uncertain mutation or provider submission.
No request path, query, IP, header, body or
cookie is logged by Nginx: its fixed JSON records contain only event, HTTP status
and duration. Raw request-context error logs are disabled for privacy; startup
configuration failures exit explicitly, and HTTP failures remain visible in
status logs/probes and correlated API logs. Engine logs rotate at 10 MiB,
three files per runtime container. The proxy overwrites `X-Real-IP` with the
address it saw, and the API trusts that header only from `TRUSTED_PROXIES`
(the pinned `frontend` network, `FRONTEND_SUBNET`, default `172.30.80.0/24`);
`Forwarded` and `X-Forwarded-For` are never accepted. Login limits count only
wrong passwords: 5 per login and 20 per client IP in 15 minutes. A correct
password refunds its reserved attempt and clears that login's counter, so a
team logging in from the same salon network never locks itself out. If every
request still shows the same address (for example rootless Podman port
forwarding, or another load balancer in front of Nginx), fix the network so
Nginx sees the client address before relying on the per-IP limit.

Validated on an isolated Podman project: all five image builds, repeated
migration, interactive bootstrap, internal readiness, verified HTTPS/deep links,
Secure/HttpOnly/SameSite=Lax cookie, password change, origin/CSRF rejection,
logout, persisted session after API/worker restart, bounded DNS recovery,
paused dispatch and fixed-schema proxy logs. Only scoped temporary containers,
networks and volume were removed afterward; the existing development database
was unchanged. Automated release/restore acceptance remains a later task.

## Logs estruturados e New Relic

API e worker escrevem uma linha JSON por evento no stdout, já no formato que o
New Relic Logs indexa sem regras de parsing:

- `timestamp` (milissegundos desde 1970), `level`, `message` (texto fixo);
- `service.name` (`organizagenda-api` / `organizagenda-worker`, ou `SERVICE_NAME`),
  `deployment.environment` (`APP_ENV`), `service.version` (`APP_VERSION` ou a
  revisão do build) e `host.name`;
- correlação: `request_id`, `job_id`, `route`, `method`, `status`, `duration_ms`;
- todo evento `ERROR` traz `error.class` (vocabulário fixo), e, quando há erro,
  `error.type`, `error.origin` (`server`/`browser`) e, para o banco,
  `db.sqlstate`, `db.constraint`, `db.table`;
- panics: `error.class=panic`, tipo, mensagem só quando é erro do runtime do Go
  e `error.stack` com funções e arquivo:linha, sem valores de argumentos.

**Erros do navegador.** O app envia erros não tratados, telas que quebraram
(`render`) e falhas ao baixar partes do app depois de um deploy (`chunk`) para
`POST /api/v1/client-errors`. O servidor grava `message: "browser error"` com
`error.type`, `error.message`, `error.stack` (arquivo:linha:coluna do bundle),
`browser.kind`, `browser.route` (sem IDs nem links de cliente) e
`browser.release`. O texto é higienizado no navegador e de novo no servidor
(e-mails, telefones, UUIDs, query strings, valores entre aspas e tokens saem).
Só a mesma origem é aceita; há limite de 20 relatórios por IP por minuto e 600
no total, e cada página envia no máximo 10. Fora do build de produção nada é enviado.

**Enviando para o New Relic.** O passo a passo completo está em
[`newrelic/README.md`](newrelic/README.md): `configure.py` grava a chave de
licença em `secrets/newrelic/`, o perfil `newrelic` do compose sobe o agente de
infraestrutura e o Fluent Bit (que envia só os logs da API e do worker), e
`newrelic/terraform/` cria alertas e o painel. `verificar-deploy.py` confere os
erros de cada versão publicada. A aplicação continua sem conexão externa: a
chave fica só nesses dois contêineres.

## Local operational observability

API and worker emit JSON to local stdout only. There is no telemetry exporter,
external collector, public metrics endpoint or new listener. Keep process logs
private, access-controlled and rotated; request/job IDs are correlation metadata,
not business identifiers. Event messages are static. The logger accepts a fixed,
flat schema; caller groups and unknown fields cannot create arbitrary labels.

HTTP events include a server-generated `request_id`, static route pattern
(placeholders, never actual path/query values), bounded method, actual status,
duration and cancellation/panic flags. Worker executions include `job_id` and
known job kind. Transaction cleanup retains the original request/job context.
Database/provider errors are classified without logging their messages, SQL,
details or values; only schema metadata is kept (`db.sqlstate`, `db.constraint`,
`db.table`) plus the Go type of the root error (`error.type`). Phones, client names, message bodies, URLs, credentials,
cookies, authorization headers and submission/reply capabilities are omitted,
not merely partially masked.

At startup, every 30 seconds and on graceful shutdown, each process emits an
`operational snapshot`. Collection is read-only and has a two-second deadline.
`http_requests_total`, `http_failures_total` (5xx or panic), `http_canceled_total`,
`http_panics_total`, `job_runs_total`, `job_errors_total` and
`job_claim_lost_total` are process-lifetime counters; restarting resets them.
A job run finishing does not prove the job or communication is complete.
Cancellation and lost claims are separate from processing errors.

`jobs_failed`, `jobs_unknown`, `attempts_unknown`, `attempts_failed`,
`attempts_rejected`, `webhook_unassociated`, `webhook_contradictory` and
`database_lock_waiters` are current database gauges, not sent/delivered totals.
Lock waiters count only connections for this database and application role.
Database gauges are shared across replicas: do not sum repeated snapshots from
API and workers. A failed sample emits `operational snapshot unavailable` with
`database_ready:false` and no database gauges, never fabricated zero values.
These aggregate scans are bounded by timeout; sustained collection timeouts need
capacity/query review, not increasing send concurrency or releasing unknowns.

`/health/live` means the API process responds. `/health/ready` checks PostgreSQL
and minimum runtime schema markers through migration 24; it does not migrate,
disclose database errors or claim that Meta is available. The paused worker
still reports database observations, with `dispatch_enabled:false`; the enabled
worker reports true. Neither flag is official-provider approval or delivery.
Readiness should be consumed internally by deployment probes. A panic before
headers produces a correlated 500; after headers it aborts the connection rather
than appending an unrelated error to a partial success response.

Tests cover sanitized request/database/panic output, concurrent counters,
real blocked PostgreSQL connections, missing-schema readiness, unavailable
samples, worker claim loss and graceful startup/shutdown. Browser acceptance
also checks that synthetic unknown/failed attempt gauges remain distinct.

## Isolated PostgreSQL 18

From the repository root, generate local credentials once:

```sh
python3 deploy/create-local-secrets.py
```

This creates ignored, private `deploy/.env` and `deploy/secrets/` files. Passwords
are cryptographically generated, never printed, and never overwritten. Set
`POSTGRES_PORT` before generation to select another free port (default `55438`).
The random project name isolates the container, network and persistent volume.
No existing database is used. Do not copy secret files into source control.

With a Compose provider installed:

```sh
podman compose --env-file deploy/.env -f deploy/compose.yaml up postgres
```

Without a Compose provider, the equivalent native Podman command is:

```sh
sh deploy/postgres-local.sh
```

Both run attached; use a separate terminal for migrations and development.
PostgreSQL 18 uses a volume at `/var/lib/postgresql`, not the pre-18 data path.
The official `18.3-bookworm` multi-platform image is pinned by registry digest.
Only `127.0.0.1` is published; SSL is disabled strictly for this isolated local
connection. Production requires separately managed credentials and TLS.

On some macOS Podman-machine setups the forwarded loopback socket accepts TCP but
closes PostgreSQL connections. Do not change shared machine/network settings.
For that environment, initially generate configuration with
`POSTGRES_HOST_PORT=55439 python3 deploy/create-local-secrets.py`, then run
`sh deploy/postgres-tunnel.sh` in another terminal. It maintains an attached SSH
tunnel from `127.0.0.1:55439` to the VM's loopback-only published port `55438`.
Connection files then use `POSTGRES_HOST_PORT`; both processes must stay running.
The host key is recorded only in the ignored project secret directory. Neither
the database container nor this tunnel publishes a non-loopback interface.

```sh
cd backend
MIGRATION_DATABASE_URL_FILE=../deploy/secrets/migration_database_url go run ./cmd/migrate
```

Migrations are embedded SQL, ordered by unique numeric prefix. Each invocation
uses the same PostgreSQL session advisory lock across migration tracking and
execution; concurrent commands serialize and repeated runs are no-ops.
The command accepts `-timeout` (default `2m`) and only applies forward migrations.
Run it as a separate deployment step, never automatically in API/worker replicas.

Run focused live checks from the repository root against this isolated instance:

```sh
MIGRATION_TEST_DATABASE_URL_FILE="$PWD/deploy/secrets/migration_database_url" \
  MIGRATION_TEST_APPLICATION_URL_FILE="$PWD/deploy/secrets/application_database_url" \
  go -C backend test -race -count=1 ./cmd/migrate
```

Without those explicit test variables, live database tests skip. They verify
real DML/DDL permissions, extension/version tracking, repeat migrations and lock
timeout/recovery; their transient privilege probe table is removed afterward.

`organizagenda_migrator` owns the database but is not a superuser and cannot
create roles or databases. `organizagenda_app` can connect, use the public schema
and perform DML on future migrator-created tables/sequences; it cannot create
schema objects, temporary tables, extensions, roles or databases, and cannot
access Goose's migration tracking table. Domain migrations must be authored by
the migrator role to inherit default privileges. The bootstrap enables
`btree_gist` without adding domain or audit tables.

To supply the existing API/worker configuration without printing the secret:

```sh
DATABASE_URL="$(cat deploy/secrets/application_database_url)" \
  APP_ORIGIN=http://localhost:5173 go -C backend run ./cmd/api
```

Initialization scripts run only on a new project volume. Never reuse another
project's volume. Inspect only the exact container name in `deploy/.env` plus
`_postgres`; avoid global prune/stop/delete commands. Stopping the attached
process does not delete the persistent project data.

## Assisted official WhatsApp configuration

The authenticated workspace's **WhatsApp** screen reads the locally synchronized
channel identity/status and reviewed templates by purpose. Its refresh button
re-reads local data; it does not call Meta or replace administrative inspect and
configuration. Only current responsible members can edit reminder activation,
utility template and positive integer lead minutes. Organizers can consult; an
administrator has no implicit operational access. The operational business list
includes the current account's `roles` array (multiple roles may coexist); the
administrative business DTO is unchanged. Every command still checks current
server-side authorization.

Missing configuration, blocked snapshots and transport/contract failures are
shown separately. No default reminder lead time is chosen. Existing reminders
can be disabled while the provider/template is unavailable. Commands carry CSRF
and expected version; conflicts or uncertain writes require explicit review
without automatic replay. Saving settings is not submission, acceptance or
delivery. Browser acceptance uses disposable PostgreSQL and actual HTTP access
changes at 360/768/1280px; controlled component snapshots are not live-provider
evidence.

The **Campanhas** workspace schedules point-in-time campaigns after reviewing an
audience (segment or explicit clients, intersected with CRM filters), approved
marketing model, future offset-bearing instant and current eligibility/exclusion
counts. Preview has no send effect and does not reserve frequency. Scheduling and
canceling use CSRF and scoped idempotency keys; cancellation also carries the
current version. Uncertain commands are never replayed automatically; identical
explicit retries retain the original key. Empty audience is distinct from zero
currently eligible clients. Cancellation preserves existing submissions, and
one-off exclusions do not silently become later sends. Completed processing is
not delivery. The isolated browser campaign suite seeds synthetic snapshots,
uses real scheduling/consent/HTTP/database commands, and asserts zero attempts;
it does not constitute official channel provisioning or live-provider evidence.

The **Reativação** screen configures the existing inactivity rule for either
current responsible or organizer members. It requires positive whole days and
a reviewed marketing template, without a default threshold. It explains the
completed-attendance cycle, exclusion of clients without completed attendance,
shared 168-hour campaign window and deferred frequency re-evaluation. Changing
settings never resets an already consumed cycle. Rule PUTs use CSRF and expected
version, **not idempotent replay**: conflicts or uncertain writes require an
explicit current-state read and new confirmation, preserving drafts even when
that review fails. Existing settings can be disabled with a blocked channel or
template. Saving does not imply sending, acceptance or delivery. Isolated
browser acceptance uses synthetic channel snapshots with no workers, checks
organizer authorization, actual concurrent-version conflict and canceled scan
jobs/audits, and verifies zero message attempts.

The administrative command uses **Graph v26.0** directly. It does not create
templates, register phone numbers, send test messages, or enable public onboarding.
First configure the WABA and Cloud API phone number in Meta, approve the templates
there, and supply protected environment variables with names beginning
`WHATSAPP_`. Store only their references in a private local JSON configuration:

```json
{
  "waba_id": "WABA_NUMERIC_ID",
  "phone_number_id": "PHONE_NUMBER_NUMERIC_ID",
  "token_ref": "WHATSAPP_BUSINESS_ACCESS_TOKEN",
  "app_secret_ref": "WHATSAPP_META_APP_SECRET",
  "verify_token_ref": "WHATSAPP_WEBHOOK_VERIFY_TOKEN",
  "enabled": true,
  "expected_version": 0,
  "templates": []
}
```

Replace the symbolic IDs with the actual numeric IDs. Never put access tokens,
app secrets or webhook verification tokens in this file, command arguments, or
source control. Their values must be injected through protected deployment
configuration. API/worker processes need those same referenced values.

From `backend`, with `DATABASE_URL` supplied privately as above:

```sh
go run ./cmd/admin whatsapp-inspect -login ADMIN_LOGIN -business BUSINESS_ID -config /private/channel.json
go run ./cmd/admin whatsapp-configure -login ADMIN_LOGIN -business BUSINESS_ID -config /private/channel.json
```

Both require the current administrator password privately from the terminal.
The existing persistent authentication limits apply. A temporary administrative
session is revoked before exit. Administration does not grant operational access
to that business.

Inspect returns official template metadata, components and a `content_hash`.
Review the **entire static content** to exclude clinical notes, diagnoses and
medical records, then explicitly bind only suitable templates:

```json
{
  "provider_id": "TEMPLATE_NUMERIC_ID",
  "purpose": "campaign",
  "variables": ["client_first_name", "business_name"],
  "reviewed_content_hash": "COPY_THE_64_CHARACTER_HASH_FROM_INSPECT"
}
```

Put each binding in the configuration's `templates` array. The reviewed hash
covers name, language, category, parameter format and supported components.
Provider approval alone is not a content/privacy review. Changed content is
blocked until explicitly reviewed again; unsupported media, headers, links and
button types are not silently accepted.

- Campaign: approved `MARKETING`, text body and optional static footer. The only
  personalization fields are `business_name` and `client_first_name`.
- Reminder: approved `UTILITY`, text body, optional static footer and exactly
  two quick replies, ordered **Confirmar**, **Cancelar**. The only fields are
  `business_name`, `appointment_date`, `appointment_time`.
- Positional variables map in `{{1}}`, `{{2}}` order. Named placeholders must
  exactly match their permitted field names, each bound once. Service names,
  medical fields and arbitrary free-text parameters are never allowed.

Re-run configure with the **current** `expected_version` to synchronize channel
activation, approval, content and purpose. Missing/unapproved/changed templates
remain blocked and appear under `template_issues`; removing a binding disables
it without deleting retained records. Only approved, reviewed models for the
requested purpose appear in operational selection. `synced_at` identifies the
last configuration snapshot; it is not a promise of current deliverability.
The dispatch phase must verify provider readiness again before any submission.

An emergency disable works even while Meta is unavailable:

```sh
go run ./cmd/admin whatsapp-disable -login ADMIN_LOGIN -business BUSINESS_ID -expected-version CURRENT_VERSION
```

Operational read APIs are `GET /api/v1/businesses/{id}/whatsapp-channel` and
`GET /api/v1/businesses/{id}/message-templates?purpose=campaign|reminder`.
They expose no secret values or references. An unconfigured channel is an
explicit `whatsapp_not_configured` conflict, never a simulated active channel.
No live WhatsApp activation, approved production templates or delivery smoke
is established by the controlled-provider integration tests.

Message persistence separates logical intent from delivery attempt. Logical keys
deduplicate campaign/client, completed-attendance reactivation cycle and
appointment/revision. A prepared attempt durably snapshots its destination,
channel/model versions, original cycle and opaque correlation; preparation is
**not** submission, acceptance or delivery. The campaign gate reservation commits
with preparation and does not expire with time or a worker claim. A new worker
must not resend an existing prepared/unknown attempt. Provider recipient identity
is stored separately from the normalized telephone number and becomes immutable
once proven. Do not clear reservations, rewrite cycles or edit acceptance
counters manually to recover an uncertain result; authenticated reconciliation
is required. Dispatch eligibility, network submission and reconciliation are
separate implementation stages.

Consent is stored as append-only events and a current projection **per purpose
and destination version**. Operational APIs are
`GET|POST /api/v1/businesses/{id}/clients/{client_id}/consents` and
`GET /api/v1/businesses/{id}/clients/{client_id}/consent-history`.
Grants and withdrawals require purpose, source, actual authorization/withdrawal
date, explicit destination and both expected versions. A new permission uses
`expected_version: 0`; an existing one uses its current permission version.
Future dates and absent/changed destinations are rejected. The last recorded
operation determines that projection; `occurred_at` preserves the declared date,
while `recorded_at` orders the immutable history.

Phone changes already acquire the shared persistent client dispatch gate.
Eligibility joins the current client destination version; formatting-only edits
preserve it, but a change/removal/return to a previously used number does not.
Old authorization stays in history, never grants a new destination version, and
does not authorize the other purpose. A missing current record is explicitly
`not_granted`, not a default permission. Do not copy previous permission when
editing contact details.

The PostgreSQL `jobs` table is the transactional outbox: enqueue references and
versions in the same transaction as the domain operation/audit. Workers claim
bounded batches using `FOR UPDATE SKIP LOCKED`; each claim has a fresh fencing
token and a bounded lease. Stage/cursor checkpoints survive safe retries.
Exhausted non-submission work becomes failed rather than remaining reclaimable
forever. Cancellation fences unprepared work; prepared work retains its outcome
and records a cancellation request for the domain handler.

A message-dispatch job references its **message intent ID**. Preparation,
campaign reservation and `jobs.AttachAttempt` must commit together. Claim loss
rolls all three back. A prepared attempt has exactly one durable owning job;
its ownership cannot be cleared or transferred to another worker token.
Expired prepared jobs are excluded from claims and retries regardless of age.
`OrphanCandidates` returns reconciliation hints only: a reconciler must acquire
domain/gate/attempt locks in global order and re-read actual state before
classifying an orphan. Neither an expired lease nor a canceled job proves
that a provider did not accept a message.

Scheduled campaign commands are available under
`/api/v1/businesses/{id}/campaigns`: POST `preview`, GET/POST the collection,
GET `{campaign_id}` and POST `{campaign_id}/cancel`. Creation and cancellation
require an idempotency key. The audience must explicitly select `mode: clients`
with nonempty client IDs, or `mode: segment`; both intersect the original CRM
filters. Creation materializes matching IDs, snapshots the reviewed template
and authorizer, and commits the future scanner job with audit/idempotency.
Adding a matching client later does not expand that audience.

Preview counts current exclusions, not promised deliveries. Consent,
destination, rolling 168-hour frequency, unresolved reservations and original
filters must be checked again at dispatch. A campaign with matching clients but
zero currently eligible clients may be scheduled; no matching clients is an
explicit error. Cancellation requires the current campaign version, stops
untouched selections and requests scanner cancellation without rewriting known
or uncertain message outcomes. The campaign job handler and external submission
remain separate implementation stages; these commands alone do not send.

Automatic reactivation uses GET/PUT
`/api/v1/businesses/{id}/reactivation-rule`. Configuration requires explicit
positive integer inactivity days, a campaign template and `expected_version`
(zero only for first creation). Either currently authorized operational role
may configure it; each revision captures that operator as authorizer.
Disabling does not require the channel to be online and cancels outstanding
scanner work. Enabling requires locally eligible channel/template state.

The bounded scanner persists its client-ID cursor with logical message/outbox
records and audit. It uses the CRM's latest completed start and stable
appointment-ID tie break; clients without history are excluded. The cycle key
is the original completed appointment, not the rule or template revision.
An accepted attempt consumes only its original cycle. Updating a rule/template
can refresh idle, never-attempted work but cannot recreate an accepted or
uncertain attempt. A later completed visit can create a new logical cycle.
Frequency-blocked reactivation work is scheduled for the exact accepted+168h
boundary instead of silently rescheduling a one-off campaign.

Each completed scan schedules another pass one minute later; this is an
internal evaluation cadence, not a default inactivity threshold or delivery
promise. All dispatch eligibility still requires revalidation. Scanner and
message-dispatch jobs run through the explicitly enabled continuous worker
described below.

Reminder configuration uses GET/PUT
`/api/v1/businesses/{id}/reminder-settings`. Linked organizers may read it;
only the current owner may change it. Specify positive integer `lead_minutes`,
a reviewed reminder template and expected version (zero only for creation).
No implicit lead time is supplied. Configuration, audit and bounded replan
scanner commit together; disabling is possible while the channel is offline.

Reservation creation/operational revision publishes one `reminder_plan` job
per appointment/revision in the same reservation/audit/idempotency transaction.
Its immutable `reminder_evaluations.evaluated_at` survives queue backoff:
retrying work later does not turn an originally on-time booking into a late
booking. The planner uses the later of original evaluation and current settings
evaluation, locks configuration/professionals/client gates/appointments in
order, then creates the unique logical reminder and future dispatch job.
Source reservation events and configuration scans deduplicate the same message.

Creation or re-evaluation after the configured due instant is explicitly
`reminder_too_late`; reaching appointment start is `appointment_started`;
terminal appointments are `appointment_terminal`. An on-time job processed
after its due instant remains eligible only while the appointment has not
started. Rescheduling cancels old untouched work and evaluates the new
`schedule_revision`; confirmation alone does not change it. Terminal outcomes
immediately suppress never-attempted pending reminders. Known/prepared/uncertain
attempts are preserved for dispatch/reconciliation instead of being rewritten.
Changing settings never duplicates an existing attempt for that revision.
Dispatch and continuous runners use the same planner and current-state gates.

Reminder quick-reply payloads are distinct random 32-byte tokens for Confirmar
(button index 0) and Cancelar (index 1). The preparation transaction persists
only SHA-256 hashes, immutable action/attempt bindings and original appointment
start as expiration. Raw tokens live only in that dispatch preparation's memory;
generic token formatting/JSON is redacted. A persisted pair cannot be rotated
or recovered to authorize another submission. Losing preparation ownership
still requires uncertainty reconciliation, not token regeneration/resending.

Bindings resolve through the immutable attempt to business, channel, original
destination/version, appointment/revision, provider message and verified provider
recipient identity. That identity may differ from the E.164 telephone; absent
provider correlation is not proof of association. Expiration uses the first
authenticated persisted receipt time, strictly before original appointment
start, not eventual processing time or a sender-supplied timestamp. Locked
current appointment/destination/revision/channel/sender revalidation and inbox
processing remain required before any effect; preparing tokens alone never
confirms or cancels an appointment.

Dispatch preparation now runs the common eligibility gate under current
account/membership, channel/template, rule/campaign, ordered professional/client,
appointment and intent locks. It rechecks original materialized audience/CRM
filters, source revision/authorizer, current destination, purpose-specific
consent, current reactivation cycle and the shared rolling campaign window.
One-off exclusions are recorded without rescheduling; temporary reactivation
frequency is explicitly deferred to the exact boundary.

Eligible preparation also fetches the channel/templates from the official
provider again; a stale local approval is not sufficient. Provider reads are
bounded and read-only. Clock-sensitive checks run again after those reads.
Attempt preparation, persistent campaign reservation, immutable job ownership,
reminder reply hashes and mandatory audit commit together. A failure rolls all
of them back. A prepared job cannot be prepared a second time.

The same locked gate supports revalidation of the immutable prepared snapshot,
including changed destination, revoked consent or superseded reactivation
cycle. Preparation is **not submission or delivery**.

The bounded submission stage now reacquires that gate and validates current
provider eligibility, audience, destination, consent and clock boundaries
again. Its private, single-use capability is available only after successful
preparation; even copies cannot issue another POST. The outbound request uses
the immutable reviewed template snapshot, allowlisted variables, opaque
non-personal correlation and, for reminders, the original bound quick replies.
One POST has a maximum ten-second timeout, shortened to the remaining time
before appointment start. Redirects and application-level HTTP retries are
disabled. A final live-claim check precedes the call.

Known acceptance stores the message ID and applies the first campaign counter
and original-cycle effect once. It does not imply delivery. The counter never
regresses and only the accepting attempt's reservation can be released.
`contacts.input` must match the submitted destination before `contacts.wa_id`
is accepted as provider recipient identity; that identity may differ from the
telephone. A missing/mismatched identity records `recipient_identity_unverified`
and never authorizes appointment replies by guessing a phone/identity mapping.

Only recognized, synchronous 4xx rejection responses with no message ID prove
nonacceptance. Rate-limit code `130429` and proven pre-submission failures may
retry, with one-, two-, four- and eight-minute backoff and **five total attempts
per logical message**, including configuration refreshes. Migration 21 retains
the retry deadline independently of jobs, so source/model changes cannot
shorten it. Every new attempt repeats the full gate and has fresh reply tokens.
Scanners may refresh only unequivocally rejected, safe attempts below this
bound; prepared, accepted and uncertain attempts remain protected. Superseded
prepared configuration is excluded before POST; an eligible current automation
gets a separate transactional replan job rather than rewriting the old attempt.

Transport errors, redirects, malformed/oversized responses, unrecognized
responses and server errors remain `unknown`, without automatic resubmission,
even after seven days. Unknown campaign attempts retain their reservation.
Failure to commit after entering submission returns an explicit uncertainty
error and leaves the earlier durable prepared owner/reservation in place for
orphan reconciliation; it never grants another live capability.

These paths are verified with actual PostgreSQL 18 and controlled HTTP provider
fixtures, including continuous-worker routing, authenticated webhook processing
and reconciliation. No real Meta send, production credential verification or
delivery smoke is claimed here.

### Authenticated WhatsApp webhook inbox

The callback URL is `/api/v1/webhooks/whatsapp/{channel_id}`. Use a configured
channel as the Meta application's signature/challenge anchor. This ID is not a
business routing claim: every event resolves its actual registered channel by
`metadata.phone_number_id`, requires the registered WABA ID and independently
verifies the raw-body signature with that channel's app secret. A single
application callback can therefore receive a mixed-business batch only when
all target channels prove the same app signature. Unknown phone IDs, foreign
WABAs and another application's channels reject the entire batch.

GET requires `hub.mode=subscribe`, the configured verification token and a
nonempty challenge of at most 512 characters; it echoes only the challenge as
plain text. POST has no session/CSRF requirement: authentication is the exact
`X-Hub-Signature-256: sha256=<hex>` HMAC-SHA256 of the original request bytes,
compared in constant time **before JSON interpretation**. Do not configure
proxy/body transformations, JSON reserialization or query-string logging on
this route. Public HTTPS and the actual Meta application subscription remain
deployment requirements, not verified by local fixtures.

Subscribe the app to `messages`. Bounds are 1 MiB, 100 entries, 100 changes per
entry and 1000 typed events. Metadata unknown to this consumer is ignored, but
the envelope must be `whatsapp_business_account` with the `messages` change
field. Disabled channels still accept authenticated receipts for earlier
messages. Channel locks and deduplicated event inserts use deterministic order.

Migration 22 stores a request digest plus every event's minimal typed evidence,
immutable first authenticated persisted receipt, deduplication/fingerprint
hashes and its processing job in one required-audit transaction before returning
HTTP 200 `EVENT_RECEIVED`. Failures return a non-200 response so Meta can retry.
Reformatting JSON or concurrent redelivery cannot reset an event's first
receipt, create another job or overwrite contradictory evidence. Conflicting
authenticated identities return 409 and leave the prior evidence untouched.

The durable inbox **does not retain the raw JSON body**, profiles, free text,
raw error details or raw button tokens. It retains only a SHA256 reply-token
hash and correlation/status/sender/context IDs required by later processors.
Unsupported incoming messages retain minimal receipt metadata only; they never
trigger free-text interpretation. HTTP ACK means durable receipt, not
confirmation/cancellation, provider acceptance or delivery. Appointment reply
processing and status reconciliation are separate stages.

### Bound appointment reply processing

The reply processor consumes only the authenticated durable `webhook_event`
job. It never trusts a caller-supplied event/resource or sender timestamp.
For a button it resolves the stored SHA256 token hash and original expiration
using **first authenticated persisted receipt**, then locks the current channel,
ordered professional/client gates and appointment. After waiting for any live
submission it rereads the final provider identity; a pre-lock `prepared`
snapshot cannot wrongly discard a reply whose acceptance transaction commits
while the processor waits.

The original channel/phone, message context, separately proven provider sender,
current destination/version, client and `schedule_revision` must all match.
Absent provider recipient identity, malformed/expired tokens, stale context,
changed destination/revision or inactive business record an explicit
unassociated result without modifying the agenda. A phone number is never
converted into the expected WhatsApp sender identity. Free text and button
display text do not authorize actions.

An authenticated receipt strictly before appointment start can be processed
after start, but the current appointment must still be scheduled/confirmed.
Confirmation changes the normal version without changing `schedule_revision`,
so another valid cancel button still works. Repeated confirmation is ignored;
canceling frees the actual reservation interval; terminal cancellation,
completion or no-show is never reopened. Changing reminder configuration alone
does not invalidate a previously submitted revision's bound reply.

Appointment transition, source-job cancellation/reminder invalidation,
inbox result, job completion and webhook-origin audit share one transaction.
Required-audit failure rolls back every effect; the same live claim can recover
after restoration. Domain status writes reuse the same scheduling helper as
manual outcomes rather than a separate webhook-only reservation implementation.
Actual PG18 tests cover receipt boundaries/backlog, duplicate actions,
confirm-then-cancel, interval reuse, sender/context/token mismatch, missing
identity, destination/revision drift, completed attendance, audit rollback and
an observed PostgreSQL gate wait followed by committed identity reread.
Continuous inbox and status/orphan processing use these same domain handlers;
background execution still requires explicit worker activation.

### Monotonic message reconciliation

The status processor consumes authenticated inbox evidence only. An immutable
provider message ID or the original opaque attempt correlation must identify
one attempt in the registered channel; when both are supplied, they must agree.
The original phone/channel and verified recipient must also agree. Unknown
IDs are never associated by telephone alone. Conflicting identity, future
provider timestamps or delivery/failure contradictions record an explicit
`contradictory` inbox result without guessing a retry.

Known `sent`, `delivered`, `read` or `failed` evidence proves that the provider
processed the correlated message. First acceptance atomically sets the original
attempt/cycle effect and monotonically advances the campaign counter once.
Read proves delivery; delayed sent/delivered cannot regress read. Migration 23
separates an accepted **delivery failure** from a synchronous rejection before
acceptance. In particular, an asynchronous failed webhook carrying a rate-limit
error code is never proof that another POST is safe.

Missing recipient proof may be completed by authenticated status for the known
message or original opaque correlation. Later evidence preserves the first
accepted/applied timestamps and never reapplies the counter. Reconciliation
still records historical truth when the original account or business has been
disabled; this does not grant operational access or allow new sends.

Late acceptance after a previously proven rejection records the contradiction,
fences untouched retries and consumes only that attempt's immutable original
cycle. It cannot release another prepared attempt's reservation. Such another
attempt remains conservatively outstanding until its live owner excludes it
before POST or orphan reconciliation classifies it.

Expired prepared owners are reread under the channel/campaign/client-gate,
intent/attempt and job locks. Prepared/submitting/unknown orphan attempts become
`unknown`, retain reservations and never retry because of age. Known outcomes
remain known. A candidate that waited for a live send must reread its committed
state/lease; it cannot overwrite accepted/delivered evidence after commit.
Without verifiable status correlation, uncertainty remains unresolved.

Attempt state, first acceptance effects, logical-message projection, relevant
outbox settlement, inbox result and audit commit together. Real PostgreSQL 18
tests cover monotonic read, asynchronous failure, missing/contradictory identity,
late original-cycle consumption, another prepared owner, expired orphan
preservation, observed live gate waits and required-audit rollback.

### Explicit continuous automation worker

The worker remains paused by default. `AUTOMATION_ENABLED` accepts only `true`
or `false`; missing means false and malformed values stop startup. To enable
processing after operational approval and genuine channel/template/consent
configuration:

```sh
DATABASE_URL="$(cat deploy/secrets/application_database_url)" \
  APP_ORIGIN=http://localhost:5173 \
  AUTOMATION_ENABLED=true go -C backend run ./cmd/worker
```

Supply the same environment-referenced Meta secrets as the API; never put
credentials in arguments, source files or logs. Enabling this flag arms real
official provider submissions for eligible authorized work. Keep it false
until the production retention, recovery and authorized Meta smoke gates are
satisfied; controlled-provider tests do not satisfy those external gates.

Startup requires a ready PostgreSQL database, clock, official Graph adapter and
structured logger. The closed registry includes campaign selection, reactivation
selection, reminder settings/reservation planning, message dispatch and typed
webhook events; orphan reconciliation runs before claims. Unregistered kinds
are not claimed, and unsupported direct execution is an explicit error.

Each process claims one short-lived job at a time using durable fencing tokens.
Selection advances in pages of at most 100, renewing the same live unprepared
claim between pages without incrementing attempts. Thus audiences larger than
500 are not mistaken for five failed attempts. Renewal cannot recover expired,
canceled, foreign or prepared ownership. Campaign scheduled-to-running progress
preserves its captured configuration version. Campaign planning remains running
while pending/prepared messages exist and schedules a one-minute completion
check; finishing that lifecycle never claims delivery or resolves unknown
attempts. Canceled/completed follow-ups stop rather than regenerate recipients.

Dispatch calls preparation followed by submission only with its newly returned
live one-shot capability. There is no token reconstruction from database
snapshots. Inbox routing rereads the actual durable event kind and resource;
statuses use reconciliation and buttons use the shared reservation reply path.
Current authorizer/configuration/revision checks remain inside every relevant
domain handler.

Processing failures log safe reason codes and fence retries in an audited
transaction. Bounded backoff applies only to jobs without a durable prepared
attempt. An attached owner remains reserved for reconciliation; neither queue
renewal, lease expiry nor worker restart grants another POST. Queue/database
failures surface as process errors. SIGTERM cancels processing and closes the
database; interrupted external work remains durably conservative.

Actual PostgreSQL 18 race tests verify all registered handlers, two-client
campaign dispatch/completion, 601-client pagination with one claim attempt,
required-audit rollback/recovery, queued cancellation and follow-up fencing,
original reactivation-cycle consumption, converging reminder planners, actual
outbound button correlation, typed read reconciliation and prepared-owner
protection. An enabled worker subprocess also starts against a disposable real
database and shuts down cleanly after SIGTERM without any Meta sends.

### Scoped communication history

`GET /api/v1/businesses/{id}/messages` lists logical messages, newest
`created_at`/ID first. Optional `client_id`, `campaign_id` and `appointment_id`
filters combine with AND and require that each selected resource belongs to
that business. Lists use the usual `limit` (1–100, default 25) and opaque cursor;
a cursor must identify a message inside the current business/filter scope.
Unknown, repeated, empty or malformed parameters are explicit validation errors.

`GET /api/v1/businesses/{id}/messages/{message_id}/attempts` separately paginates
all immutable attempt snapshots by descending preparation time/ID. A blocked
message with no attempts returns `items: []`, not a fabricated send. Safe retry
history remains attached to one logical message; attempt counts do not duplicate
the entry. Current linked owners and organizers may read both endpoints;
administrators have no implicit access, and revoked authors lose read access.

The logical status `submitted` means acceptance, not delivery. Attempt
`acceptance_known` and `delivery_confirmed` expose these independent facts.
An accepted delivery failure remains `failed` with its acceptance time; a safe
preacceptance rejection remains `rejected` with its bounded retry deadline.
Unknown results carry `awaiting_reconciliation`, and unverified recipient
identity or contradictory authenticated evidence produce explicit safe warnings
without erasing known positive proof. History never authorizes a manual resend.

After an attempt, destination and template come from its immutable snapshot,
even if the client's phone or current template changes. Before any attempt,
`destination_source: current_client` explicitly identifies the current phone,
not proof that it was used; `template_source` distinguishes the campaign's
captured template from current automation configuration. Pending work may have
no attempt time. `campaign_status` exposes cancellation before an untouched
dispatch records its exclusion; `job_status`, `job_reason` and `next_run_at`
show processing/retry exhaustion separately from the known message outcome.

Existing client consent/consent-history endpoints still expose both purposes
and previous destinations. Existing campaign preview, channel/template and
reactivation/reminder settings endpoints remain the source of current
eligibility/configuration; history does not silently infer new consent.
No history payload includes provider recipient identifiers, opaque correlations,
reply capabilities or hashes, secret references, raw provider errors or content.

Migration 24 adds scoped history and contradictory-evidence lookup indexes only;
it changes no evidence, attempt or job state. Real PostgreSQL/HTTP tests verify
pagination, all three resource filters, immutable phone/template snapshots,
empty exclusions, safe retry evidence, authenticated read/delivery/failure and
contradiction warnings, active organizer access, business isolation and immediate
read revocation. These reads perform no provider calls.

The official-channel integration suite additionally changes live provider
readiness between durable preparation and submission for both marketing and
utility purposes: offline phone, revoked approval, altered content/category/
language and missing template all produce explicit pre-POST rejections with
zero new POSTs. Actual outgoing requests must use `/v26.0/{phone}/messages`,
bearer-only authentication and the typed JSON contract. Assertions cover the
reviewed positional marketing fields, named localized reminder fields and
ordered live button payloads; a clinical binding is blocked. Missing provider
credentials remain a proven preflight failure with bounded safe backoff,
without exposing references, secrets or reply capabilities in history/logs.
These are controlled-provider tests, not authorized real-Meta acceptance.

Dispatch/mutation integration tests also observe real PostgreSQL lock waits
while an actual controlled POST is paused. Consent withdrawal, phone changes
and removal of the author's membership cannot commit over a live submission.
Once the already-started call is accepted and its locks release, each mutation
commits and the next already-scheduled message is excluded with zero new
attempts/POSTs. If the mutation commits before submission instead, the old
prepared capability is rejected with the relevant reason and cannot be reused.
Campaign and reminder withdrawals remain independent in both directions.
The complete controlled-provider/real-database fixture passes repeated race
runs; no timing-only sleep is treated as proof of serialization.

Frequency acceptance tests use actual controlled-provider acceptances in both
directions between scheduled campaigns and reactivation. At 168 hours minus
one microsecond, reactivation defers to the exact boundary and one-off campaigns
are permanently excluded; at exactly 168 hours, eligible new work submits once.
Preview counts follow the same boundary without sending. Distinct concurrent
jobs share one durable reservation and produce exactly one POST and accepted
attempt. The exact scheduled instant, plus cancellation, audience changes and
reactivation disabling after preparation, are also checked at the submission
boundary. Existing scanner tests cover materialized audiences, no-history
exclusion, inactivity thresholds and consumption of the original attendance
cycle across configuration changes.

Restart tests discard worker pools and open independent application connections
against the same disposable database. They cover preparation before any POST,
loss of the exact isolated worker PostgreSQL session during a controlled POST,
mandatory-audit rollback after the provider's acceptance response, and committed
acceptance. A fresh runner cannot reconstruct the live submission capability;
expired prepared work becomes unknown and stays reserved even after eight days,
while committed acceptance stays known. For requests actually observed by the
controlled provider, a subsequent signed webhook resolves the original attempt
without another POST or duplicate history. These are deterministic transaction
failure/restart simulations, not a claim of distributed exactly-once delivery
or a real Meta smoke test.

Reminder submission tests use real scheduling commands to cancel, complete or
mark no-show after preparation, and verify zero POSTs and preserved terminal
state/revision. Actual phone changes invalidate reminder authorization without
changing the reservation. Actual rescheduling rejects the old prepared revision,
plans a new outbox job, and submits exactly one new reminder with fresh reply
tokens. A later lead-time configuration scan cannot duplicate that accepted
revision. Planner/reply tests separately verify configurable lead time, late
booking exclusion, and confirmation followed by cancellation using the same
reminder without invalidating tokens on a simple appointment version change.

Invalid-webhook integration tests reject a live token paired with another real
accepted reminder's context, even when both share the same verified WhatsApp
recipient identity. That identity may differ from E.164; only the exact bound
message authorizes a reply. Signed foreign-channel tokens expose no appointment,
and text messages containing valid button fields remain ignored without storing
their text or raw capabilities. A status combining one accepted message ID with
another attempt's live correlation updates neither delivery history. Denying
inbox INSERT rolls back receipt/event/job together and exact provider redelivery
recovers after permission restoration. Existing tests also cover signatures,
batch bounds, expiry, duplicate receipt and out-of-order status evidence.

Attendance/reactivation races use independent PostgreSQL connections and real
scheduling commands. One test pauses completion at its final mandatory audit
INSERT, observes submission waiting for that completion's gate, then commits:
the old prepared cycle is rejected with zero POSTs. The inverse pauses a real
controlled POST and observes completion waiting; original acceptance commits
before the new attendance, consuming only the original cycle. A signed late
first acceptance for an older rejected attempt preserves a newer cycle's live
reservation. Subsequent old/repeated statuses after the newer actual acceptance
cannot regress the shared counter, consume a different cycle or trigger a POST.

Authenticated reply boundary tests receive at start minus one microsecond,
exactly at start and start plus one microsecond, then redeliver/process after
backlog. Exact redelivery preserves the first receipt and one durable job,
including after processing; only the early case changes the appointment once.
Completed, canceled and no-show outcomes committed during backlog remain terminal.
Actual client reassignment and phone updates use independent connections paused
at mandatory audit; replies demonstrably wait for their locks and re-read the
committed client/destination before rejecting obsolete effects. A client changed
between optimistic read and locking may require safe same-job re-evaluation,
never a stale appointment mutation.
