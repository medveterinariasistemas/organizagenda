#!/bin/sh
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"

case "${1:---help}" in
  go)
    exec go -C backend test -race -count=1 -v ./...
    ;;
  db)
    : "${APP_ENV:?Set APP_ENV=test explicitly}"
    [ "$APP_ENV" = test ] || { echo "APP_ENV must be test" >&2; exit 1; }
    : "${TEST_DATABASE_URL:?Explicit organizagenda_app URL required}"
    : "${TEST_MIGRATION_DATABASE_URL:?Explicit organizagenda_migrator URL required}"
    : "${TEST_DATABASE_ADMIN_URL:?Explicit isolated PostgreSQL 18 administrator URL required}"
    exec go -C backend test -race -count=1 -v ./internal/testkit
    ;;
  --help|-h)
    cat <<'HELP'
Deterministic application checks (run from repository root):
  npm ci && npm --prefix web ci
  npm --prefix web run test:unit
  npm --prefix web run typecheck
  npm --prefix web run build
  npm run test:e2e
  npm run test:go

Real database opt-in (never defaults to a local database):
  APP_ENV=test TEST_DATABASE_URL='<organizagenda_app URL>' \
    TEST_MIGRATION_DATABASE_URL='<organizagenda_migrator URL>' \
    TEST_DATABASE_ADMIN_URL='<isolated PG18 admin URL>' npm run test:db

The admin needs CREATEDB and permission to assign ownership to the migrator.
All URLs must use the SAME isolated PostgreSQL 18 endpoint. Existing project
roles must already be bootstrapped. Credentials are never printed. Tests create
random per-suite databases, apply embedded migrations as migrator, connect as
the least-privilege app role and drop only their generated databases on cleanup.
Database.Begin(t) additionally rolls back application transactions per test.
Missing TEST_DATABASE_URL visibly SKIPS Go integration tests; test:db instead
fails if any opt-in variable is absent. Never use shared/local PostgreSQL 16.

Playwright requires the same explicit database opt-in above. Its Go fixture
creates an isolated database and starts the real API on 127.0.0.1:4189 and a
built preview on 127.0.0.1:4179, refusing existing listeners. Browser checks
cover login, mandatory password change, authorized workspaces, administrator
isolation and logout at 360/768/1280px. Credentials are generated only for
that run, and the fixture removes its database and listeners on exit.
If Chromium is missing, run npm run test:e2e:install, then retry test:e2e.
Fake clock Now/Set/Advance changes injected domain time without sleeps.
HELP
    ;;
  *)
    echo "Usage: sh scripts/test.sh [go|db|--help]" >&2
    exit 2
    ;;
esac
