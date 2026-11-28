#!/bin/sh
set -eu

resolvers="$(awk '$1 == "nameserver" { if ($2 ~ /:/) printf "[%s] ", $2; else printf "%s ", $2 }' /etc/resolv.conf)"
if [ -z "$resolvers" ]; then
    echo "Container DNS resolver unavailable; proxy cannot start." >&2
    exit 1
fi
printf 'resolver %s valid=10s;\n' "$resolvers" > /tmp/resolver.conf
exec nginx -g 'daemon off;'
