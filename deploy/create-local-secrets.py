#!/usr/bin/env python3
"""Generate project-local credentials without printing or overwriting secrets."""

import argparse
import os
from pathlib import Path
import re
import secrets


def write_private(path: Path, content: str) -> None:
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as stream:
        stream.write(content + "\n")


def runtime_urls(secret_dir: Path, passwords: dict[str, str]) -> None:
    paths = [secret_dir / f"container_{name}_database_url" for name in ("migration", "application")]
    if any(path.exists() for path in paths):
        raise SystemExit("Container connection files already exist; credentials were not changed.")
    for role, name in (("migrator", "migration"), ("application", "application")):
        value = f"postgresql://organizagenda_{'migrator' if role == 'migrator' else 'app'}:{passwords[role]}@postgres:5432/organizagenda?sslmode=disable"
        write_private(secret_dir / f"container_{name}_database_url", value)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", type=Path, default=Path(__file__).resolve().parent)
    parser.add_argument("--runtime-only", action="store_true", help="add container URLs to an existing local environment")
    args = parser.parse_args()
    root = args.directory.resolve()
    secret_dir = root / "secrets"
    secret_dir.mkdir(mode=0o700, exist_ok=True)
    secret_dir.chmod(0o700)
    config = root / ".env"
    if args.runtime_only:
        passwords = {}
        for role in ("migrator", "application"):
            path = secret_dir / f"{role}_password"
            if not path.is_file() or path.stat().st_mode & 0o077:
                raise SystemExit("Existing password files must be regular and private.")
            value = path.read_text().strip()
            if not re.fullmatch(r"[a-f0-9]{64}", value):
                raise SystemExit("Existing generated password format is invalid.")
            passwords[role] = value
        runtime_urls(secret_dir, passwords)
        print("Created private container connection files; existing credentials were not changed.")
        return
    if config.exists():
        raise SystemExit("Local configuration already exists; credentials were not changed.")
    if any(secret_dir.iterdir()):
        raise SystemExit("Secret directory is not empty; refusing to overwrite credentials.")
    port = os.environ.get("POSTGRES_PORT", "55438")
    host_port = os.environ.get("POSTGRES_HOST_PORT", port)
    for name, value in (("POSTGRES_PORT", port), ("POSTGRES_HOST_PORT", host_port)):
        if not re.fullmatch(r"[0-9]+", value) or not 1024 <= int(value) <= 65535:
            raise SystemExit(f"{name} must be an unprivileged TCP port.")
    project = "organizagenda_" + secrets.token_hex(6)
    passwords = {role: secrets.token_hex(32) for role in ("postgres", "migrator", "application")}
    for role, password in passwords.items():
        write_private(secret_dir / f"{role}_password", password)
    for role, user in (("migrator", "organizagenda_migrator"), ("application", "organizagenda_app")):
        url = f"postgresql://{user}:{passwords[role]}@127.0.0.1:{host_port}/organizagenda?sslmode=disable"
        filename = "migration_database_url" if role == "migrator" else "application_database_url"
        write_private(secret_dir / filename, url)
    runtime_urls(secret_dir, passwords)
    write_private(config, f"COMPOSE_PROJECT_NAME={project}\nPOSTGRES_PORT={port}\nPOSTGRES_HOST_PORT={host_port}")
    print("Created local .env and private secrets/ files. No credentials were printed.")


if __name__ == "__main__":
    main()
