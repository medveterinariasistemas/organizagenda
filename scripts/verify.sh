#!/bin/sh
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"

case "${1:---help}" in
  static)
    unformatted="$(gofmt -l backend)"
    if [ -n "$unformatted" ]; then
      printf 'Go formatting must be corrected:\n%s\n' "$unformatted" >&2
      exit 1
    fi
    for script in scripts/*.sh deploy/*.sh deploy/postgres/*.sh; do
      # Scripts com shebang de bash (ex.: deploy/deploy-vps.sh) são checados com bash.
      case "$(head -n 1 "$script")" in
        *bash*) bash -n "$script" ;;
        *) sh -n "$script" ;;
      esac
    done
    python3 -B -m unittest discover -s deploy -p 'test_*.py'
    python3 -B -m unittest discover -s scripts -p 'test_*.py'
    npm run lint:contract
    go -C backend vet ./...
    go -C backend build ./cmd/...
    npm --prefix web run lint
    npm --prefix web run test:unit
    npm --prefix web run build
    ;;
  database|browser)
    [ "${APP_ENV:-}" = test ] || { echo "APP_ENV=test required" >&2; exit 1; }
    : "${TEST_DATABASE_URL:?Explicit isolated application URL required}"
    : "${TEST_MIGRATION_DATABASE_URL:?Explicit isolated migrator URL required}"
    : "${TEST_DATABASE_ADMIN_URL:?Explicit isolated database administrator URL required}"
    if [ "$1" = database ]; then
      : "${MIGRATION_TEST_DATABASE_URL_FILE:?Private isolated migration test file required}"
      : "${MIGRATION_TEST_APPLICATION_URL_FILE:?Private isolated application test file required}"
      E2E_TEST_RUN=0 go -C backend test -p 2 -race -count=1 -timeout=10m ./...
    else
      unset E2E_SPEC
      npm run test:e2e
    fi
    ;;
  --help|-h)
    echo "Usage: sh scripts/verify.sh static|database|browser"
    echo "static: formatting, shell/Python tests, OpenAPI, vet/build and frontend lint/tests/build."
    echo "database/browser require explicit test-only PostgreSQL opt-in; no database discovery."
    echo "python3 scripts/ci.py owns an isolated database and runs every gate plus image builds."
    ;;
  *)
    echo "Unknown verification stage" >&2
    exit 2
    ;;
esac
