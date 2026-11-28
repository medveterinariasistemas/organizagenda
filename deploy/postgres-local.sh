#!/bin/sh
# Native Podman fallback when a Compose provider is not installed.
set -eu
cd "$(dirname "$0")"
if [ ! -f .env ]; then
    echo "Run python3 deploy/create-local-secrets.py first." >&2
    exit 1
fi
. ./.env
case "$COMPOSE_PROJECT_NAME" in
    organizagenda_*) ;;
    *) echo "Refusing a non-project resource name." >&2; exit 1 ;;
esac
image='docker.io/library/postgres:18.3-bookworm@sha256:80630f83606d8db77d30b3851b16a9f78be2d0d4dda6f7b82a1fdca5ebe3acba'
name="${COMPOSE_PROJECT_NAME}_postgres"
if podman container exists "$name"; then
    echo "Project container already exists: $name" >&2
    exit 1
fi
volume="${COMPOSE_PROJECT_NAME}_postgres_data"
if podman volume exists "$volume"; then
    owner="$(podman volume inspect --format '{{ index .Labels "io.organizagenda.scope" }}' "$volume")"
    if [ "$owner" != "$COMPOSE_PROJECT_NAME" ]; then
        echo "Refusing to reuse a volume without the project ownership label." >&2
        exit 1
    fi
else
    podman volume create --label "io.organizagenda.scope=$COMPOSE_PROJECT_NAME" "$volume" >/dev/null
fi
podman network create --label "io.organizagenda.scope=$COMPOSE_PROJECT_NAME" "${COMPOSE_PROJECT_NAME}_database" >/dev/null
podman create --name "$name" --label "io.organizagenda.scope=$COMPOSE_PROJECT_NAME" \
    --network "${COMPOSE_PROJECT_NAME}_database" \
    --publish "127.0.0.1:${POSTGRES_PORT}:5432" \
    --env POSTGRES_DB=organizagenda --env POSTGRES_USER=postgres \
    --env POSTGRES_PASSWORD_FILE=/run/secrets/postgres_password \
    --env 'POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256 --auth-local=trust' \
    --volume "${COMPOSE_PROJECT_NAME}_postgres_data:/var/lib/postgresql" \
    --volume "$PWD/postgres/10-roles.sh:/docker-entrypoint-initdb.d/10-roles.sh:ro" \
    --volume "$PWD/secrets:/run/secrets:ro" \
    --health-cmd 'pg_isready -U postgres -d organizagenda' \
    --health-interval 2s --health-timeout 3s --health-retries 30 "$image" >/dev/null
exec podman start --attach "$name"
