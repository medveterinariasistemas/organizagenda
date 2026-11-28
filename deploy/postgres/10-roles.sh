#!/bin/sh
set -eu

# Cópias feitas pelo entrypoint do compose, legíveis só pelo usuário postgres
# (os segredos montados pelo Docker pertencem ao dono no host, com modo 0600).
MIGRATOR_PASSWORD="$(cat /run/organizagenda-init/migrator_password)"
APPLICATION_PASSWORD="$(cat /run/organizagenda-init/application_password)"
export MIGRATOR_PASSWORD APPLICATION_PASSWORD

psql --no-psqlrc --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv migrator_password MIGRATOR_PASSWORD
\getenv application_password APPLICATION_PASSWORD
SET password_encryption = 'scram-sha-256';
CREATE ROLE organizagenda_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'migrator_password';
CREATE ROLE organizagenda_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'application_password';
ALTER DATABASE organizagenda OWNER TO organizagenda_migrator;
REVOKE ALL ON DATABASE organizagenda FROM PUBLIC;
GRANT CONNECT ON DATABASE organizagenda TO organizagenda_app;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
SQL

unset MIGRATOR_PASSWORD APPLICATION_PASSWORD
