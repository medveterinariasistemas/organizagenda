#!/bin/sh
# Optional workaround for macOS Podman-machine loopback forwarding failures.
set -eu
umask 077
cd "$(dirname "$0")"
. ./.env
if [ "$POSTGRES_HOST_PORT" = "$POSTGRES_PORT" ]; then
    echo "Generate credentials with distinct POSTGRES_HOST_PORT and POSTGRES_PORT for a tunnel." >&2
    exit 1
fi
case "$POSTGRES_HOST_PORT:$POSTGRES_PORT" in
    *[!0-9:]*|:*) echo "Invalid tunnel ports." >&2; exit 1 ;;
esac
identity="$(podman machine inspect --format '{{.SSHConfig.IdentityPath}}')"
port="$(podman machine inspect --format '{{.SSHConfig.Port}}')"
user="$(podman machine inspect --format '{{.SSHConfig.RemoteUsername}}')"
exec ssh -N -T \
    -o ExitOnForwardFailure=yes -o StrictHostKeyChecking=accept-new \
    -o "UserKnownHostsFile=$PWD/secrets/podman_known_hosts" \
    -o ServerAliveInterval=30 -o ServerAliveCountMax=3 \
    -i "$identity" -p "$port" \
    -L "127.0.0.1:$POSTGRES_HOST_PORT:127.0.0.1:$POSTGRES_PORT" "$user@127.0.0.1"
