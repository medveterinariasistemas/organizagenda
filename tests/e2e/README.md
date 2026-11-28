# Real browser identity, administration and workspace acceptance (tasks 1.16, 4.1–4.11, 5.1–5.26)

CI runs the complete browser set through `npm run verify:ci` on a newly owned
PostgreSQL project, never a discovered development database. See the
[verification runbook](../../deploy/RUNBOOKS.md#verification-pipeline).

Authentication acceptance combines the existing real root/login and complete
identity lifecycle with `authentication.spec.ts`. The latter runs against a
separate fresh fixture so its nine rejected login attempts do not consume the
identity/administration suite's production login budget. At 360/768/1280px,
unknown login, wrong password for an active account and correct password for
an inactive account receive the same visible generic error and HTTP 401 code.
The inactive account's password is activated and then its account deactivated
through the actual services before the browser starts. Password inputs clear,
non-secret login input survives, protected calls remain unauthorized and the
parent verifies zero persisted sessions. Anonymous administrative/operational
deep links redirect to root without operational reads; registration paths offer
only login, public registration commands return 404, and administrative account
creation still requires authentication.

The identity lifecycle also checks logout after visiting operational pages:
browser history, reload and a new tab cannot restore protected information.
Replaying the revoked cookie fails on both identity and client APIs. Cookies
and credentials remain in process memory, with no fabricated auth responses or
changed production rate limits. `E2E_SPEC=authentication.spec.ts npm run test:e2e`
focuses the six negative/anonymous browser cases; `E2E_SPEC=identity.spec.ts`
focuses the three complete lifecycle cases.

Final acceptance strengthens existing suites rather than adding fixture routes.
Baseline login measures actual computed button contrast (at least4.5:1),
white/moss colors,44px targets, visible keyboard focus and unobscured controls.
Agenda additionally measures date/filter/create control nonoverlap in document
coordinates and center hit-testing; the device uses Asia/Tokyo while business
dates use Sao Paulo/Lisbon. Catalog covers a genuine422 command plus a deliberately
interrupted browser POST: draft inputs remain, save reenables, no success is
reported and the server catalog is unchanged. Agenda separately loses a
**committed** response and explicitly retries with the same idempotency key.
Client validation distinguishes browser shape feedback from actual country-code
rejections and the parent verifies no new login accounts. CRM verifies exact
HTTP counts alongside rendered indicators. Campaigns verify exact exclusion
counts, reviewed purpose-specific synthetic models and rejected clinical fields.
History checks all recorded fields and stable logical IDs across repeated
actual refreshes. Genuine duplicate/out-of-order signed receipt processing is
covered separately by PostgreSQL messaging integration; this browser fixture
does not inject provider receipts or prove live delivery.

The visual redesign retains the same real API fixtures and 42 browser cases.
At 360/768/1280px, login additionally checks that the decorative split panel
disappears on compact screens and sits alongside the form on desktop. Agenda
checks the single active navigation item, nonoverlapping desktop sidebar/content,
and keyboard focus plus complete visibility of the last horizontally scrollable
mobile navigation destination. Existing contrast,44px targets,3px focus, form
geometry, no-overflow and business-isolation assertions remain in place.
These checks do not replace visual inspection or change production behavior.
The redesign validation passed all 42 real-browser cases, 283 component tests,
strict lint/type checks and the production build. Desktop/mobile populated
agenda and catalog forms were additionally inspected with browser-only
synthetic fixtures; those visual fixtures never called or mutated the API and
are not evidence of backend acceptance. Real-browser acceptance above uses
actual HTTP/PostgreSQL as before.
Shared component tests also cover decorative SVGs, named keyboard-operable
page actions, navigation groups and calendar-date rendering (including unsupported
year feedback without a render crash).

Run from the repository root with the three explicit URLs for one **isolated
PostgreSQL 18 endpoint**, never a shared development database:

`E2E_SPEC=communications.spec.ts npm run test:e2e` verifies real authorized
history, client/appointment filtering, HTTP cursor pagination, scoped attempt
reads and historical/current appointment revisions at 360/768/1280px. A test-only
fixture seeds five **synthetic** outcomes per business: unknown, channel accepted,
delivered, failed after acceptance and skipped without an attempt. These are
UI/contract fixtures, not evidence of live Meta submissions or delivery.
Production HTTP/PostgreSQL serve every consultation, without fabricated HTTP
responses, workers or Graph calls. Text explicitly separates acceptance and
delivery, uncertainty, original attempt snapshots and current configuration.
The parent confirms all 15 seeded messages and 12 seeded attempts remain
unchanged and verifies disposable database removal. Component tests additionally
exercise malformed/foreign payloads, paging, failure/retry, empty-versus-error,
reconciliation refresh without duplicate entries and cancellation on scope change.

`E2E_SPEC=clients.spec.ts npm run test:e2e` focuses client profile acceptance
using a fresh disposable database at 360/768/1280px. It verifies optional phone,
normalization, immutable consumption snapshots, independent grant/revoke evidence,
stale destination review, returning to an old phone without copied permission,
phone search and business isolation. No WhatsApp sends are configured.

`E2E_SPEC=crm.spec.ts npm run test:e2e` verifies latest visit/no history,
intersected service/inactivity segments (including inactive catalog entries),
all five current-state counts, local inclusive-start/exclusive-end boundaries,
overnight continuation exclusion, completed occurrence versus recording date,
current catalog labels versus immutable history, zeros and business isolation.
The default command runs each suite sequentially with a new database/login budget.

`E2E_SPEC=messaging.spec.ts npm run test:e2e` verifies the actual operational
workspace-role response, absent channel/settings, no default lead time, explicit
invalid-lead feedback, and responsible-only editing at 360/768/1280px. A separate
administrator context adds the organizer role and removes the owner role using
production commands; reloading the same session removes the editor but retains
consultation. Administration alone and unassigned businesses cannot read the
channel. These tests use no fabricated responses and assert no horizontal
overflow or browser exceptions. They do not provision an official channel or
send messages. Component/network tests separately cover controlled active
snapshots, purpose/scope guards, pending/acknowledged writes, first-version zero,
CSRF, offline deactivation, preserved drafts, uncertainty/review and cancellation
on business switch; these are not evidence of live Meta acceptance or delivery.

`E2E_SPEC=campaigns.spec.ts npm run test:e2e` exercises actual client creation and
campaign consent, audience preview, explicit review/confirmation, materialized
selected-client/history intersection and versioned cancellation in the browser
at 360/768/1280px. The test-only database contains **synthetic** active channel
and reviewed marketing-template snapshots. No workers run and no Graph calls
are made: these snapshots are not evidence of official approval or delivery.
Production HTTP handlers and PostgreSQL handle every browser read/command; no
responses are fabricated. The parent verifies three canceled campaigns, three
materialized canceled recipients, exactly one create/cancel audit per campaign
and zero message attempts, then verifies database removal. Component tests also
cover precise preview sums, scope failures, time validation, zero eligibility
versus empty audience, pending acknowledgment, safe explicit idempotent retry,
failed refresh invalidation, cancellation/version/terminal-state review,
paginated selection and business-switch abort.

`E2E_SPEC=reactivation.spec.ts npm run test:e2e` gives each viewport an account
with only the organizer role and synthetic channel/marketing-template snapshots.
All browser requests use actual authentication, authorization, HTTP and database
commands. The test creates a rule with no implicit inactivity default, rejects
zero days, activates it, performs a real competing PUT, checks preserved input
and explicit version review, saves the new draft, and disables the rule.
At 360/768/1280px it checks business isolation, cycle/frequency/no-history
explanations and no horizontal overflow/browser exceptions. The parent verifies
three disabled version-four rules authorized by organizers, nine canceled
unprepared scan jobs, twelve audit effects and zero message attempts, then
confirms disposable database removal. No worker runs or Graph calls occur.
Component tests additionally exercise unavailable-provider deactivation,
integer boundaries, non-default missing configuration, scoped DTOs, pending
acknowledgments, unknown writes, failed background/review reads, retained drafts
and aborted writes on business switch. None of these synthetic snapshots is
proof of official approval, acceptance, delivery or actual inactivity dispatch.

```sh
APP_ENV=test \
TEST_DATABASE_URL='<organizagenda_app URL>' \
TEST_MIGRATION_DATABASE_URL='<organizagenda_migrator URL>' \
TEST_DATABASE_ADMIN_URL='<administrator URL with CREATEDB>' \
npm run test:e2e
```

Ports `127.0.0.1:4179` (built Vite preview) and `127.0.0.1:4189` (actual Go HTTP
API) must be free. Existing servers are never reused. Dependencies and Chromium
must already be installed (`npm run test:e2e:install` if the browser is missing).
`npm run test:e2e:list` lists tests without provisioning a database.

The opt-in Go test `backend/internal/e2eserver/TestBrowserIdentity` owns
`testkit.NewDatabase(t)`, applies embedded migrations with the migrator, and uses
the least-privilege app connection. It seeds accounts/businesses/memberships via
the real services, including bootstrap and mandatory password change. Each
viewport has independent owner/admin logins and businesses. Initial credentials
and new random passwords are passed only in the Playwright child environment;
there are no fixture HTTP endpoints, credential files, fake sessions or traces.

Playwright starts and gracefully shuts down its own preview. The fixture closes
the API, pools and generated database via `t.Cleanup` after Playwright finishes,
including failed assertions. SIGINT/SIGTERM received by the fixture cancels the
child and returns through cleanup; forcible termination cannot guarantee cleanup.
The fixture API readiness check uses the real schema health endpoint.

Six tests cover anonymous root login and the complete password-change,
reauthentication, workspace selection, identity, CSRF logout/revocation and
independent administrative access at 360, 768 and 1280 pixels. Request gates only
delay genuine HTTP requests to inspect distinct pending states; none fabricate
responses. The suite uses nine successful logins total (three per viewport),
below the unchanged production limit of 20 per trusted IP and five per login.

The administration spec exercises actual account/business creation, duplicate
normalized login and invalid-zone failures, both operational roles, versioned
assignment removal/deactivation, reset credentials, mandatory password change,
non-administrator denial and session revocation. Each viewport adds three
successful logins (one administrator, two for its newly created operator); the
combined suite totals 18, still below the unchanged IP limit. No limits are
disabled. Credentials remain ephemeral component state or test-process memory,
never query/mutation caches, browser storage, fixtures on disk or traces.

Provisioning acceptance additionally checks native required-field feedback
without submitting a request, server rejection of whitespace-only name/login
with preserved drafts and no account or credential display, and exactly one
account after a normalized duplicate. The persisted business includes the chosen
IANA zone and does not grant its administrator implicit operational access.
The owner assignment and later organizer role are checked in actual records.
Seven otherwise valid administrative commands from the non-admin operator use
its real session and CSRF token and must return role-based 403 without changing
accounts, businesses or memberships.

The operator opens its workspace before its organizer membership is removed.
The same cookie remains authenticated but both operational read and write return
404; reloading hides the workspace. An explicit administrative reassignment
restores access without another login. Deactivating that still-assigned account
then rejects identity, business and client reads, revoked-cookie replay and a
client write with 401. Reload returns to login without previous account or
workspace data. These checks extend the existing three viewport cases without
adding logins or bypassing the production rate limits.

For a focused administration run with a fresh isolated fixture and login budget,
add `E2E_SPEC=admin.spec.ts` to the explicit environment command above.
`identity.spec.ts`, `foundation.spec.ts`, `catalog.spec.ts`, `availability.spec.ts` and `agenda.spec.ts` are also accepted filters. The Go
parent passes only this allowlisted spec argument and ephemeral credentials in
the Playwright child environment; every invocation removes its generated
database after the browser finishes.

The default `npm run test:e2e` executes eleven sequential fixture subtests:
identity/administration (nine browser tests, 18 successful logins),
authentication (six browser tests, nine rejected logins), then catalog,
availability, agenda, clients, CRM, messaging, campaigns, reactivation and
communications (three browser tests per suite). Each has a fresh isolated
database, API and production rate-limit state, and is fully cleaned up before
the next starts. All 42 browser cases remain in the default regression command;
the real 20-per-IP / five-per-login policies are unchanged.

Catalog fixtures use independent activated **organizer** accounts, not the
identity suite's initial-password owner accounts. Each viewport receives two
assigned businesses and an unassigned business; 26 seeded professionals exercise
cursor pagination beyond the first 25. `E2E_SPEC=catalog.spec.ts` runs only this
fresh fixture. Coverage includes professional/service creation, name/duration
edits, confirmed deactivate/reactivate, current-user name prefilling without
account linking, integer-minute validation, delayed real-command pending states,
real concurrent-version 409 and explicit review, real 422 input rejection,
business isolation, unauthorized-business API rejection and revoked-session
cleanup at 360, 768 and 1280 pixels. Route interception delays or changes outgoing
commands only; it never fabricates API responses. No catalog test creates login
accounts, and duration changes do not modify existing appointment snapshots.

Availability fixtures use independent activated organizers with two assigned
businesses, two professionals, a 30-minute service and one existing scheduled
reservation. The test-only reservation fixture is inserted into the real schema;
all browser reads and commands use production HTTP handlers and PostgreSQL.
`E2E_SPEC=availability.spec.ts` runs this fresh fixture at 360/768/1280px.
Coverage includes complete weekly replacement, end `24:00`, empty weeks, visible
invalid fields, delayed pending commands, identified reservation conflicts with
unchanged saved state, shared professional-version conflicts and explicit review,
offset-to-UTC blocks, independent block create/edit/remove, block-version review,
full-duration free windows and latest starts, empty dates, professional/business
isolation and responsive controls/dialogs. No API responses are fabricated and
no production rate limits are changed.

Agenda fixtures reuse the independent organizer/weekly-hours setup, plus an
inactive professional with an overnight historical continuation. At 360/768/1280px,
`E2E_SPEC=agenda.spec.ts` checks daily chronology, business dates/time zones,
inactive-professional filters, empty days and responsive forms. It creates and
edits real appointments, confirms/cancels/completes/records no-show, verifies
immutable duration snapshots and no-op status/revision preservation, changes
services, forces real competing-version review without losing form input, and
reads persisted audit and consumption history. Future outcomes are rejected by
the actual server clock; terminal appointments expose consultation only.

The agenda transport-failure check forwards the first create to the actual API,
then drops its response. An identical explicit retry retains its idempotency key
and produces one appointment/create audit event. It does not fabricate a response,
session or authentication result. A second assigned business exercises the two
Lisbon DST-hour occurrences with distinct numeric offsets and persists the chosen
occurrence. Cross-business reads and workspace changes verify isolation. Each
fixture still uses the production authentication/rate limits, private in-memory
credentials and generated/disposed PostgreSQL 18 database; no WhatsApp traffic,
fake delivery, shared database changes or additional login budgets are introduced.
