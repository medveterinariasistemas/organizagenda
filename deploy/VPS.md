# Publicar no servidor próprio

O Ganiza roda no mesmo host do vorgrym.com (`root@207.180.3.103`), sem Docker:

| O quê | Onde |
|---|---|
| Domínio | `ganiza.com.br` (DNS no registro.br, registros A de `ganiza.com.br` e `www` → 207.180.3.103) |
| nginx | `/etc/nginx/conf.d/ganiza.conf`: site estático de `/opt/ganiza/current/web` e `/api/` → API |
| API | `ganiza-api.service`, `127.0.0.1:8781`, saúde em `/health/ready` |
| Worker | `ganiza-worker.service` (lembretes e tarefas agendadas) |
| Versões | `/opt/ganiza-releases/<sha>/` com `bin/`, `web/`, `REVISION`; `/opt/ganiza/current` aponta para a versão no ar |
| Ambiente | `/opt/ganiza/.env` (600, dono root, grupo ganiza), montado pela fase `env` a partir de `deploy/.env` e `deploy/secrets/supabase/` |
| Certificado | Let's Encrypt em `/etc/letsencrypt/live/ganiza.com.br` (renovação automática do certbot) |
| Banco | Supabase (pooler de sessão, porta 5432); veja [SUPABASE.md](SUPABASE.md) |

O mesmo host roda o vorgrym (`vorgrym2d`, `vorgrym-economy`) e o pixelroyale:
não mexa neles. A memória é curta (3,8 GiB): a API e o worker têm `MemoryMax=256M`.

## Atualizar

Só vai para produção o que está no `origin/main`.

```bash
export VPS_HOST=207.180.3.103
deploy/deploy-vps.sh build     # precisa de Go e Node
deploy/deploy-vps.sh stage
deploy/deploy-vps.sh migrate   # migrações pendentes (se houver)
deploy/deploy-vps.sh start     # reinicia api e worker; volta sozinho se falhar
```

`env` só é necessária quando mudar algo em `deploy/.env` ou nas URLs do banco;
depois dela, rode `start` de novo. Primeira instalação: `env`, `build`,
`stage`, `migrate`, `start`, `tls`, `nginx`.

## Conferir de fora

```bash
curl -sS -o /dev/null -w '%{http_code}\n' https://ganiza.com.br/          # 200
curl -sS https://ganiza.com.br/api/v1/auth/config                         # provider supabase
curl -sS -o /dev/null -w '%{http_code}\n' https://ganiza.com.br/health/ready  # 404 (só interno)
```

No servidor: `journalctl -u ganiza-api -n 100 --no-pager` e
`deploy/deploy-vps.sh status`.

## Voltar uma versão

```bash
SHA=<commit anterior> deploy/deploy-vps.sh start
```

As migrações só andam para frente: voltar o código não desfaz o banco.
