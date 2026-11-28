#!/usr/bin/env python3
"""Confere no New Relic os erros da versão recém-publicada.

Espera a versão aparecer nos logs, observa por alguns minutos e termina com
código 1 se houver erros 500, panics ou erros do navegador acima do limite.
Use logo depois do deploy (no terminal ou na integração contínua):

    NEW_RELIC_API_KEY=NRAK-... NEW_RELIC_ACCOUNT_ID=1234567 \\
      python3 deploy/newrelic/verificar-deploy.py 2026.11.25 --minutos 10

NEW_RELIC_API_KEY é uma chave de USUÁRIO (NRAK-), só de leitura basta.
"""

import argparse
import json
import os
import re
import sys
import time
import urllib.request

ENDPOINTS = {"US": "https://api.newrelic.com/graphql", "EU": "https://api.eu.newrelic.com/graphql"}


def nrql(endpoint: str, key: str, account: int, query: str) -> list[dict]:
    body = json.dumps({
        "query": "query($account: Int!, $nrql: Nrql!) { actor { account(id: $account) { nrql(query: $nrql) { results } } } }",
        "variables": {"account": account, "nrql": query},
    }).encode()
    request = urllib.request.Request(endpoint, data=body, headers={"API-Key": key, "Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=30) as response:
        payload = json.load(response)
    if payload.get("errors"):
        raise SystemExit(f"New Relic recusou a consulta: {payload['errors'][0].get('message', 'erro desconhecido')}")
    return payload["data"]["actor"]["account"]["nrql"]["results"]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("versao", help="valor de APP_VERSION publicado")
    parser.add_argument("--minutos", type=int, default=10, help="tempo de observação depois que a versão aparece")
    parser.add_argument("--ambiente", default="production")
    parser.add_argument("--regiao", choices=sorted(ENDPOINTS), default=os.environ.get("NEW_RELIC_REGION", "US"))
    parser.add_argument("--max-500", type=int, default=0)
    parser.add_argument("--max-navegador", type=int, default=5)
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9._-]{1,64}", args.versao) or not re.fullmatch(r"[a-z]{1,20}", args.ambiente):
        print("Versão ou ambiente inválido.", file=sys.stderr)
        return 2
    key = os.environ.get("NEW_RELIC_API_KEY", "")
    account = os.environ.get("NEW_RELIC_ACCOUNT_ID", "")
    if not key or not account.isdigit():
        print("Defina NEW_RELIC_API_KEY e NEW_RELIC_ACCOUNT_ID.", file=sys.stderr)
        return 2
    endpoint, account_id = ENDPOINTS[args.regiao], int(account)
    scope = f"deployment.environment = '{args.ambiente}'"

    print(f"Esperando a versão {args.versao} aparecer nos logs…")
    started = None
    for _ in range(40):
        rows = nrql(endpoint, key, account_id,
                    f"SELECT min(timestamp) AS inicio FROM Log WHERE {scope} AND service.name = 'organizagenda-api' "
                    f"AND service.version = '{args.versao}' SINCE 2 hours ago")
        if rows and rows[0].get("inicio"):
            started = int(rows[0]["inicio"])
            break
        time.sleep(15)
    if started is None:
        print("A versão não apareceu em 10 minutos: confira o deploy e o envio de logs.", file=sys.stderr)
        return 1
    wait = started / 1000 + args.minutos * 60 - time.time()
    if wait > 0:
        print(f"Versão no ar. Observando por mais {int(wait // 60) + 1} min…")
        time.sleep(wait)

    since = f"SINCE {started} UNTIL {started + args.minutos * 60_000}"
    server = nrql(endpoint, key, account_id,
                  f"SELECT filter(count(*), WHERE message = 'http request finished' AND status >= 500) AS erros500, "
                  f"filter(count(*), WHERE message = 'request panic') AS panics, "
                  f"filter(count(*), WHERE message = 'http request finished') AS requisicoes "
                  f"FROM Log WHERE {scope} AND service.name = 'organizagenda-api' AND service.version = '{args.versao}' {since}")[0]
    browser = nrql(endpoint, key, account_id,
                   f"SELECT count(*) AS erros FROM Log WHERE {scope} AND message = 'browser error' "
                   f"AND browser.release = '{args.versao}' AND browser.kind != 'chunk' {since}")[0]
    top = nrql(endpoint, key, account_id,
               f"SELECT count(*) FROM Log WHERE {scope} AND message = 'browser error' AND browser.release = '{args.versao}' "
               f"FACET error.type, browser.route {since} LIMIT 5")
    errors500, panics, requests = int(server.get("erros500") or 0), int(server.get("panics") or 0), int(server.get("requisicoes") or 0)
    browser_errors = int(browser.get("erros") or 0)
    print(f"Versão {args.versao}, {args.minutos} min: {requests} requisições, {errors500} erros 500, {panics} panics, "
          f"{browser_errors} erros no navegador.")
    for row in top:
        facet = row.get("facet") or []
        print(f"  navegador: {facet[0] if facet else '?'} em {facet[1] if len(facet) > 1 else '?'} ({row.get('count')}x)")
    failed = errors500 > args.max_500 or panics > 0 or browser_errors > args.max_navegador
    print("REPROVADO: veja o painel do OrganizaGenda no New Relic." if failed else "Aprovado.")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
