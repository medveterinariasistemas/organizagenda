#!/usr/bin/env python3
"""Grava as credenciais do New Relic em deploy/secrets/newrelic/ (arquivos 0600).

Pede a chave de licença (ingest, termina em NRAL) sem ecoar na tela e nunca a imprime.
Uso: python3 deploy/newrelic/configure.py [--region US|EU] [--name nome-do-servidor]
"""

import argparse
import getpass
import os
from pathlib import Path
import re

ENDPOINTS = {"US": "https://log-api.newrelic.com/log/v1", "EU": "https://log-api.eu.newrelic.com/log/v1"}


def write_private(path: Path, content: str) -> None:
    if path.exists():
        path.unlink()
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as stream:
        stream.write(content)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--region", choices=sorted(ENDPOINTS), default="US")
    parser.add_argument("--name", default="organizagenda-producao", help="nome do servidor no New Relic")
    parser.add_argument("--environment", default="production")
    parser.add_argument("--directory", type=Path, default=Path(__file__).resolve().parent.parent)
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9._-]{1,60}", args.name):
        raise SystemExit("Use só letras, números, ponto, hífen e sublinhado no nome.")
    license_key = os.environ.get("NEW_RELIC_LICENSE_KEY") or getpass.getpass("Chave de licença do New Relic (não aparece na tela): ")
    license_key = license_key.strip()
    if not re.fullmatch(r"[A-Za-z0-9]{32,48}", license_key):
        raise SystemExit("A chave de licença deve ter só letras e números (ex.: ...NRAL). Nada foi gravado.")
    directory = args.directory.resolve() / "secrets" / "newrelic"
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    directory.chmod(0o700)
    write_private(directory / "output.conf", "\n".join([
        "[OUTPUT]",
        "    Name         nrlogs",
        "    Match        docker.*",
        f"    base_uri     {ENDPOINTS[args.region]}",
        f"    license_key  {license_key}",
        "    compress     gzip",
        "    Retry_Limit  10",
        "",
    ]))
    write_private(directory / "newrelic-infra.yml", "\n".join([
        f"license_key: {license_key}",
        f"display_name: {args.name}",
        "enable_process_metrics: false",
        "custom_attributes:",
        f"  environment: {args.environment}",
        "  application: organizagenda",
        "",
    ]))
    print(f"Credenciais gravadas em {directory} (só o seu usuário lê).")


if __name__ == "__main__":
    main()
