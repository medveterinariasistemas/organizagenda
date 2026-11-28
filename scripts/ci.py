#!/usr/bin/env python3
"""Verify against a newly owned PostgreSQL project; never discover an existing DB."""

import argparse
from contextlib import contextmanager
import json
import os
import random
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tempfile
import time
from urllib.parse import quote, urlsplit, urlunsplit


ROOT = Path(__file__).resolve().parents[1]


def available_port():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return listener.getsockname()[1]


def test_environment(base, directory):
    env = {
        key: value for key, value in base.items()
        if not key.startswith(("WHATSAPP_", "DATABASE_URL", "MIGRATION_DATABASE_URL",
                               "TEST_DATABASE_", "TEST_MIGRATION_", "MIGRATION_TEST_", "E2E_", "DEPLOYMENT_", "COMPOSE_"))
    }
    config = dict(line.split("=", 1) for line in (directory / ".env").read_text().splitlines())
    project = config["COMPOSE_PROJECT_NAME"]
    if not re.fullmatch(r"organizagenda_[a-f0-9]{12}", project):
        raise RuntimeError("generated CI project identity is invalid")
    secrets = directory / "secrets"
    app = (secrets / "application_database_url").read_text().strip()
    migration = (secrets / "migration_database_url").read_text().strip()
    password = (secrets / "postgres_password").read_text().strip()
    url = urlsplit(app)
    admin = urlunsplit(url._replace(netloc=f"postgres:{quote(password, safe='')}@{url.hostname}:{url.port}"))
    env.update(config)
    env.update({
        "APP_ENV": "test", "AUTOMATION_ENABLED": "false", "SECRETS_DIR": str(secrets),
        "TEST_DATABASE_URL": app, "TEST_MIGRATION_DATABASE_URL": migration,
        "TEST_DATABASE_ADMIN_URL": admin,
        "MIGRATION_DATABASE_URL_FILE": str(secrets / "migration_database_url"),
        "MIGRATION_TEST_DATABASE_URL_FILE": str(secrets / "migration_database_url"),
        "MIGRATION_TEST_APPLICATION_URL_FILE": str(secrets / "application_database_url"),
    })
    for role in ("api", "worker", "web", "migrate", "admin"):
        env[role.upper() + "_IMAGE"] = f"localhost/organizagenda-{role}:{project}"
    return env, project


def run(args, env, *, capture=False, check=True, input=None, stdin_file=None, stdout_file=None):
    process = subprocess.Popen(
        args, cwd=ROOT, env=env, text=True, start_new_session=True,
        stdin=stdin_file if stdin_file is not None else subprocess.PIPE if input is not None else None,
        stdout=stdout_file if stdout_file is not None else subprocess.PIPE if capture else None,
        stderr=subprocess.PIPE if capture else None,
    )
    try:
        stdout, _ = process.communicate(input)
    except KeyboardInterrupt:
        if process.poll() is None:
            os.killpg(process.pid, signal.SIGTERM)
            try:
                process.wait(timeout=20)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.wait()
        raise
    if check and process.returncode:
        raise RuntimeError(f"{Path(args[0]).name} {' '.join(args[1:3])} failed (exit {process.returncode}); no credentials printed")
    return process.returncode, stdout


@contextmanager
def owned_project(args, base, *, runtime=False):
    run([args.engine, "compose", "version"], base)
    private_root = ROOT / "deploy/secrets"
    private_root.mkdir(mode=0o700, exist_ok=True)
    if private_root.stat().st_mode & 0o077:
        raise RuntimeError("deploy/secrets must have private directory permissions")
    with tempfile.TemporaryDirectory(prefix="ci_", dir=private_root) as temporary:
        directory = Path(temporary)
        port = available_port()
        host_port = available_port() if args.tunnel else port
        while args.tunnel and host_port == port:
            host_port = available_port()
        generated = {**base, "POSTGRES_PORT": str(port), "POSTGRES_HOST_PORT": str(host_port)}
        run(["python3", "deploy/create-local-secrets.py", "--directory", str(directory)], generated)
        env, project = test_environment(base, directory)
        if runtime:
            web_port = available_port()
            https_port = available_port() if args.tunnel else web_port
            while len({port, host_port, web_port, https_port}) < (4 if args.tunnel else 2):
                web_port = available_port()
                https_port = available_port() if args.tunnel else web_port
            env.update({
                "HTTPS_BIND_ADDR": "127.0.0.1", "HTTPS_PORT": str(web_port),
                "APP_ORIGIN": f"https://localhost:{https_port}",
                # O pacote é testado sem um projeto Supabase: libera o login local só aqui.
                "ALLOW_PASSWORD_LOGIN": "1",
                # Sub-rede própria por projeto: a fixa do .env colide com outras redes do runner.
                "FRONTEND_SUBNET": f"10.{random.randint(20, 219)}.{random.randint(1, 250)}.0/24",
                "TLS_CERTIFICATE_FILE": str(directory / "secrets/tls.crt"),
                "TLS_KEY_FILE": str(directory / "secrets/tls.key"),
            })
        compose = [args.engine, "compose", "--project-name", project, "--env-file", str(directory / ".env"),
                   "-f", str(ROOT / "deploy/compose.yaml")]
        container = project + "_postgres"
        resources = [("container", container), ("volume", project + "_postgres_data"),
                     ("network", project + "_database"), ("network", project + "_frontend")]
        images = [env[role.upper() + "_IMAGE"] for role in ("api", "worker", "web", "migrate", "admin")]
        for kind, name in [*resources, *(("image", image) for image in images)]:
            status, _ = run([args.engine, kind, "inspect", name], env, capture=True, check=False)
            if status == 0:
                raise RuntimeError("CI refuses an existing project resource")
        scoped = [args.engine, "ps", "-aq", "--filter", f"label=io.organizagenda.scope={project}"]
        _, existing = run(scoped, env, capture=True)
        if existing.strip():
            raise RuntimeError("CI refuses existing labeled project containers")
        tunnel = None
        try:
            run([*compose, "up", "-d", "postgres"], env)
            deadline = time.monotonic() + 60
            while True:
                status, _ = run([args.engine, "exec", container, "pg_isready", "-U", "postgres",
                                 "-d", "organizagenda"], env, capture=True, check=False)
                if status == 0:
                    break
                if time.monotonic() >= deadline:
                    raise RuntimeError("isolated PostgreSQL readiness timed out")
                time.sleep(1)
            if args.tunnel:
                _, metadata = run(["podman", "machine", "inspect"], env, capture=True)
                ssh = json.loads(metadata)[0]["SSHConfig"]
                forwards = ["-L", f"127.0.0.1:{host_port}:127.0.0.1:{port}"]
                if runtime:
                    forwards += ["-L", f"127.0.0.1:{https_port}:127.0.0.1:{web_port}"]
                tunnel = subprocess.Popen([
                    "ssh", "-N", "-T", "-o", "ExitOnForwardFailure=yes",
                    "-o", "StrictHostKeyChecking=accept-new",
                    "-o", f"UserKnownHostsFile={directory / 'secrets/known_hosts'}",
                    "-i", ssh["IdentityPath"], "-p", str(ssh["Port"]),
                    *forwards,
                    f"{ssh['RemoteUsername']}@127.0.0.1",
                ], env=env)
                deadline = time.monotonic() + 10
                while True:
                    if tunnel.poll() is not None:
                        raise RuntimeError("owned PostgreSQL tunnel stopped")
                    try:
                        with socket.create_connection(("127.0.0.1", host_port), timeout=1):
                            break
                    except OSError:
                        if time.monotonic() >= deadline:
                            raise RuntimeError("owned PostgreSQL tunnel readiness timed out") from None
                        time.sleep(0.1)
            yield env, project, compose, container, directory
        finally:
            if tunnel is not None:
                tunnel.terminate()
                tunnel.wait(timeout=10)
            _, identifiers = run(scoped, env, capture=True)
            containers = []
            for identifier in identifiers.split():
                _, metadata = run([args.engine, "inspect", identifier], env, capture=True)
                info = json.loads(metadata)[0]
                if info["Name"].lstrip("/") != container:
                    service = info["Config"]["Labels"].get("com.docker.compose.service", "")
                    containers.append(({"web": 0, "worker": 1, "api": 2}.get(service, 3), identifier))
            for _, identifier in sorted(containers):
                run([args.engine, "stop", "--time", "25", identifier], env, capture=True)
                run([args.engine, "rm", identifier], env, capture=True)
            # Com os perfis: sem eles o compose não remove a rede "frontend" dos serviços do runtime.
            run([*compose, "--profile", "runtime", "--profile", "tools", "down", "--volumes"], env)
            for image in images:
                status, _ = run([args.engine, "image", "inspect", image], env, capture=True, check=False)
                if status == 0:
                    run([args.engine, "image", "rm", image], env)
            for kind, name in resources:
                status, _ = run([args.engine, kind, "inspect", name], env, capture=True, check=False)
                if status == 0:
                    raise RuntimeError("owned CI resource remains after cleanup")
            _, remaining = run(scoped, env, capture=True)
            if remaining.strip():
                raise RuntimeError("owned project containers remain after cleanup")
            print("Owned database container, volume, networks and credentials cleaned.", flush=True)


def verify(args):
    if args.tunnel and args.engine != "podman":
        raise RuntimeError("--tunnel requires a local Podman machine")
    base = {**os.environ, "REDOCLY_TELEMETRY": "off", "CI": "true"}
    if args.stage == "all":
        run(["sh", "scripts/verify.sh", "static"], base)
    if args.stage != "deployment":
        with owned_project(args, base) as (env, _project, compose, _container, _directory):
            run(["go", "-C", "backend", "run", "./cmd/migrate"], env)
            stages = ("database", "browser") if args.stage == "all" else (args.stage,)
            for stage in stages:
                run(["sh", "scripts/verify.sh", stage], env)
            if args.stage == "all":
                run([*compose, "--profile", "runtime", "--profile", "tools", "build"], env)
            print("Verification passed against the owned isolated PostgreSQL project.", flush=True)
    if args.stage in ("all", "deployment"):
        from deployment import verify_deployment
        verify_deployment(args, base)


def interrupt(_signum, _frame):
    raise KeyboardInterrupt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine", choices=("docker", "podman"), default="docker")
    parser.add_argument("--stage", choices=("all", "database", "browser", "deployment"), default="all")
    parser.add_argument("--tunnel", action="store_true", help="use a dedicated loopback SSH tunnel to a local Podman machine")
    args = parser.parse_args()
    signal.signal(signal.SIGTERM, interrupt)
    try:
        verify(args)
    except (RuntimeError, OSError, ValueError) as error:
        print(f"Verification failed: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Verification interrupted; owned-resource cleanup attempted.", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
