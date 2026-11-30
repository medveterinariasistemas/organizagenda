#!/usr/bin/env bash
# Publica o Ganiza no servidor próprio (o mesmo host do vorgrym.com), sem Docker:
# a API e o worker em Go rodam como serviços systemd, o site estático é servido
# pelo nginx do host, que também encaminha /api/ para a API.
#
# Fases (cada uma pode ser repetida):
#   build    compila a versão publicada (origin/main): api, worker, migrate e
#            healthcheck para linux/amd64 e o site (vite build); gera um .tar.gz
#   env      monta /opt/ganiza/.env no servidor a partir de deploy/.env e dos
#            arquivos em deploy/secrets/supabase (nada é impresso)
#   stage    envia o pacote para /opt/ganiza-releases/<sha> e instala as
#            unidades systemd (nada é iniciado)
#   migrate  aplica as migrações pendentes no banco (Supabase)
#   start    aponta /opt/ganiza/current para a versão e reinicia api e worker;
#            se a API não ficar saudável, volta para a versão anterior
#   tls      emite o certificado Let's Encrypt de ganiza.com.br e www (webroot)
#   nginx    instala /etc/nginx/conf.d/ganiza.conf e recarrega o nginx
#   status   mostra o que está no ar
#
# Uso: VPS_HOST=207.180.3.103 deploy/deploy-vps.sh <fase>
# Opcionais: VPS_USER (root), SHA (padrão: origin/main), SSH_KEY, DOMAIN,
# API_PORT (8781), WORK (/tmp/ganiza-deploy), ACME_EMAIL.
set -euo pipefail

PHASE="${1:-}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
: "${VPS_HOST:?Defina VPS_HOST (servidor de produção)}"
VPS_USER="${VPS_USER:-root}"
DOMAIN="${DOMAIN:-ganiza.com.br}"
API_PORT="${API_PORT:-8781}"
WORK="${WORK:-/tmp/ganiza-deploy}"
[[ "$VPS_HOST" =~ ^[a-zA-Z0-9.-]+$ && "$VPS_USER" =~ ^[a-zA-Z0-9_-]+$ && "$DOMAIN" =~ ^[a-z0-9.-]+$ && "$API_PORT" =~ ^[0-9]+$ ]] || {
  echo 'VPS_HOST, VPS_USER, DOMAIN ou API_PORT inválido' >&2
  exit 1
}
REMOTE="$VPS_USER@$VPS_HOST"
SSH=(ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=15 -o ServerAliveInterval=15)
[[ -n "${SSH_KEY:-}" ]] && SSH+=(-i "$SSH_KEY" -o IdentitiesOnly=yes)

fail() {
  echo "Erro: $*" >&2
  exit 1
}

release_sha() {
  if [[ -n "${SHA:-}" ]]; then
    echo "$SHA"
    return
  fi
  # FETCH_HEAD: funciona mesmo em clones sem a referência origin/main.
  git -C "$ROOT" fetch -q origin main
  git -C "$ROOT" rev-parse FETCH_HEAD
}

phase_build() {
  local sha
  sha="$(release_sha)"
  echo "Compilando $sha"
  rm -rf "$WORK"
  mkdir -p "$WORK/src" "$WORK/release/bin"
  # Só o que está no commit: alterações locais em andamento nunca vão para produção.
  git -C "$ROOT" archive --format=tar "$sha" | tar -x -C "$WORK/src"
  (
    cd "$WORK/src/backend"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags timetzdata \
      -ldflags='-s -w' -o "$WORK/release/bin/" ./cmd/api ./cmd/worker ./cmd/migrate ./cmd/healthcheck
  )
  (
    cd "$WORK/src/web"
    npm ci --no-audit --no-fund >/dev/null
    VITE_APP_VERSION="${sha:0:12}" npm exec --no -- tsc --noEmit
    VITE_APP_VERSION="${sha:0:12}" npm exec --no -- vite build --outDir "$WORK/release/web" --emptyOutDir
  )
  echo "$sha" >"$WORK/release/REVISION"
  COPYFILE_DISABLE=1 tar -C "$WORK/release" -czf "$WORK/ganiza-$sha.tar.gz" .
  echo "Pacote: $WORK/ganiza-$sha.tar.gz ($(du -h "$WORK/ganiza-$sha.tar.gz" | cut -f1))"
}

# Lê uma variável de deploy/.env sem executar o arquivo.
dotenv() {
  grep -E "^$1=" "$ROOT/deploy/.env" 2>/dev/null | head -1 | cut -d= -f2- || true
}

phase_env() {
  local secrets tmp
  secrets="$ROOT/deploy/secrets/supabase"
  [[ -f "$secrets/application_database_url" && -f "$secrets/migration_database_url" ]] ||
    fail "faltam as URLs do banco em $secrets"
  for key in SUPABASE_URL SUPABASE_PUBLISHABLE_KEY SUPABASE_SECRET_KEY RESEND_API_KEY EMAIL_FROM; do
    [[ -n "$(dotenv "$key")" ]] || fail "$key vazio em deploy/.env"
  done
  tmp="$(mktemp)"
  chmod 600 "$tmp"
  {
    echo "APP_ENV=production"
    echo "APP_ORIGIN=https://$DOMAIN"
    echo "HTTP_ADDR=127.0.0.1:$API_PORT"
    echo "TRUSTED_PROXIES=127.0.0.1/32,::1/128"
    echo "DATABASE_URL=$(tr -d '\n' <"$secrets/application_database_url")"
    echo "MIGRATION_DATABASE_URL=$(tr -d '\n' <"$secrets/migration_database_url")"
    for key in SUPABASE_URL SUPABASE_PUBLISHABLE_KEY SUPABASE_SECRET_KEY SUPABASE_EMAIL_HOOK_SECRET \
      RESEND_API_KEY EMAIL_FROM EMAIL_REPLY_TO; do
      echo "$key=$(dotenv "$key")"
    done
    echo "AUTOMATION_ENABLED=${AUTOMATION_ENABLED:-false}"
  } >"$tmp"
  "${SSH[@]}" "$REMOTE" 'install -d -m 755 /opt/ganiza; umask 077; cat >/opt/ganiza/.env.new && mv /opt/ganiza/.env.new /opt/ganiza/.env && chmod 600 /opt/ganiza/.env' <"$tmp"
  rm -f "$tmp"
  echo "Gravado /opt/ganiza/.env no servidor (valores não exibidos)"
}

phase_stage() {
  local sha archive
  sha="$(release_sha)"
  archive="$WORK/ganiza-$sha.tar.gz"
  [[ -f "$archive" ]] || fail "rode a fase build antes ($archive não existe)"
  rsync -e "${SSH[*]}" --partial --timeout=120 "$archive" "$REMOTE:/tmp/ganiza-$sha.tar.gz"
  "${SSH[@]}" "$REMOTE" "SHA='$sha' API_PORT='$API_PORT' bash -s" <<'REMOTE_SCRIPT'
set -euo pipefail
umask 022
id ganiza >/dev/null 2>&1 || useradd --system --home-dir /opt/ganiza --shell /usr/sbin/nologin ganiza
rel="/opt/ganiza-releases/$SHA"
mkdir -p /opt/ganiza-releases /opt/ganiza
chmod 755 /opt/ganiza /opt/ganiza-releases
rm -rf "$rel.tmp"
mkdir -p "$rel.tmp"
tar -xzf "/tmp/ganiza-$SHA.tar.gz" -C "$rel.tmp"
rm -f "/tmp/ganiza-$SHA.tar.gz"
chmod 755 "$rel.tmp"/bin/*
rm -rf "$rel"
mv "$rel.tmp" "$rel"
[[ -f /opt/ganiza/.env ]] || { echo 'Falta /opt/ganiza/.env: rode a fase env' >&2; exit 1; }
chown root:ganiza /opt/ganiza/.env
chmod 640 /opt/ganiza/.env
for unit in api worker; do
  cat >/etc/systemd/system/ganiza-$unit.service <<UNIT
[Unit]
Description=Ganiza $unit
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=ganiza
Group=ganiza
WorkingDirectory=/opt/ganiza
EnvironmentFile=/opt/ganiza/.env
ExecStart=/opt/ganiza/current/bin/$unit
Restart=always
RestartSec=5
MemoryMax=256M
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true

[Install]
WantedBy=multi-user.target
UNIT
done
systemctl daemon-reload
echo "Versão preparada em $rel (nada foi iniciado)"
ls /opt/ganiza-releases
REMOTE_SCRIPT
}

phase_migrate() {
  local sha
  sha="$(release_sha)"
  "${SSH[@]}" "$REMOTE" "SHA='$sha' bash -s" <<'REMOTE_SCRIPT'
set -euo pipefail
rel="/opt/ganiza-releases/$SHA"
[[ -x "$rel/bin/migrate" ]] || { echo "A versão $SHA não foi preparada" >&2; exit 1; }
url="$(grep -E '^MIGRATION_DATABASE_URL=' /opt/ganiza/.env | cut -d= -f2-)"
MIGRATION_DATABASE_URL="$url" runuser -u ganiza -- "$rel/bin/migrate"
REMOTE_SCRIPT
}

phase_start() {
  local sha
  sha="$(release_sha)"
  "${SSH[@]}" "$REMOTE" "SHA='$sha' API_PORT='$API_PORT' bash -s" <<'REMOTE_SCRIPT'
set -euo pipefail
rel="/opt/ganiza-releases/$SHA"
[[ -x "$rel/bin/api" ]] || { echo "A versão $SHA não foi preparada" >&2; exit 1; }
prev="$(readlink /opt/ganiza/current 2>/dev/null || true)"
ln -sfn "$rel" /opt/ganiza/current.new
mv -Tf /opt/ganiza/current.new /opt/ganiza/current
systemctl enable ganiza-api ganiza-worker >/dev/null 2>&1
systemctl restart ganiza-api ganiza-worker
for _ in $(seq 1 30); do
  if curl -fsS -m 3 "http://127.0.0.1:$API_PORT/health/ready" >/dev/null 2>&1; then
    echo "API saudável em 127.0.0.1:$API_PORT ($SHA)"
    sleep 3
    echo "worker: $(systemctl is-active ganiza-worker)"
    exit 0
  fi
  sleep 2
done
echo 'A API não ficou saudável; log recente:' >&2
journalctl -u ganiza-api --no-pager -n 40 >&2
if [[ -n "$prev" ]]; then
  ln -sfn "$prev" /opt/ganiza/current
  systemctl restart ganiza-api ganiza-worker || true
  echo "Voltei para a versão anterior $prev" >&2
fi
exit 1
REMOTE_SCRIPT
}

phase_tls() {
  "${SSH[@]}" "$REMOTE" "DOMAIN='$DOMAIN' ACME_EMAIL='${ACME_EMAIL:-}' bash -s" <<'REMOTE_SCRIPT'
set -euo pipefail
command -v certbot >/dev/null || { apt-get update -qq && apt-get install -y -qq certbot >/dev/null; }
mkdir -p /var/www/letsencrypt
conf=/etc/nginx/conf.d/ganiza.conf
if [[ ! -f /etc/letsencrypt/live/$DOMAIN/fullchain.pem && ! -f "$conf" ]]; then
  # Só HTTP, para o desafio do Let's Encrypt.
  cat >"$conf" <<NGINX
server {
    listen 80;
    server_name $DOMAIN www.$DOMAIN;
    location /.well-known/acme-challenge/ { root /var/www/letsencrypt; }
    location / { return 404; }
}
NGINX
  nginx -t
  systemctl reload nginx
fi
if [[ -n "$ACME_EMAIL" ]]; then account=(--email "$ACME_EMAIL"); else account=(--register-unsafely-without-email); fi
certbot certonly --webroot -w /var/www/letsencrypt -d "$DOMAIN" -d "www.$DOMAIN" \
  --non-interactive --agree-tos --keep-until-expiring "${account[@]}" \
  --deploy-hook 'systemctl reload nginx'
echo "Certificado: /etc/letsencrypt/live/$DOMAIN"
REMOTE_SCRIPT
}

phase_nginx() {
  "${SSH[@]}" "$REMOTE" "DOMAIN='$DOMAIN' API_PORT='$API_PORT' bash -s" <<'REMOTE_SCRIPT'
set -euo pipefail
[[ -f /etc/letsencrypt/live/$DOMAIN/fullchain.pem ]] || { echo 'Sem certificado: rode a fase tls' >&2; exit 1; }
conf=/etc/nginx/conf.d/ganiza.conf
[[ -f "$conf" ]] && cp -p "$conf" "$conf.$(date +%Y%m%d%H%M%S).bak"
cat >"$conf.new" <<NGINX
# Ganiza ($DOMAIN). Gerado por deploy/deploy-vps.sh: edite no repositório.
upstream ganiza_api {
    server 127.0.0.1:$API_PORT;
    keepalive 16;
}

server {
    listen 80;
    server_name $DOMAIN www.$DOMAIN;
    location /.well-known/acme-challenge/ { root /var/www/letsencrypt; }
    location / { return 301 https://$DOMAIN\$request_uri; }
}

server {
    # nginx 1.18 (Ubuntu 22.04): http2 vai no listen.
    listen 443 ssl http2;
    server_name www.$DOMAIN;
    ssl_certificate /etc/letsencrypt/live/$DOMAIN/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$DOMAIN/privkey.pem;
    return 301 https://$DOMAIN\$request_uri;
}

server {
    # nginx 1.18 (Ubuntu 22.04): http2 vai no listen.
    listen 443 ssl http2;
    server_name $DOMAIN;
    ssl_certificate /etc/letsencrypt/live/$DOMAIN/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$DOMAIN/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    root /opt/ganiza/current/web;
    client_max_body_size 1m;
    server_tokens off;
    gzip on;
    gzip_types text/css application/javascript application/json image/svg+xml;
    gzip_min_length 1024;

    add_header Strict-Transport-Security "max-age=31536000" always;
    add_header X-Content-Type-Options nosniff always;
    add_header Referrer-Policy strict-origin-when-cross-origin always;
    add_header X-Frame-Options DENY always;

    location /api/ {
        proxy_pass http://ganiza_api;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For "";
        # Sempre o endereço que o nginx viu: a cliente não consegue forjá-lo.
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header Connection "";
        proxy_connect_timeout 3s;
        proxy_read_timeout 35s;
        proxy_send_timeout 35s;
        proxy_buffering off;
        add_header Cache-Control no-store always;
    }

    location /health/ { return 404; }
    location ~ /\. { return 404; }

    # Arquivos com hash no nome: podem ficar em cache por muito tempo.
    location /assets/ {
        try_files \$uri =404;
        add_header Cache-Control "public, max-age=31536000, immutable";
    }

    location / {
        try_files \$uri /index.html;
        add_header Cache-Control no-cache always;
    }
}
NGINX
mv "$conf.new" "$conf"
if ! nginx -t; then
  latest="$(ls -t "$conf".*.bak 2>/dev/null | head -1 || true)"
  if [[ -n "$latest" ]]; then cp -p "$latest" "$conf"; else rm -f "$conf"; fi
  echo 'Configuração do nginx inválida; restaurei a anterior' >&2
  exit 1
fi
systemctl reload nginx
curl -fsS -m 10 -o /dev/null -w "https://$DOMAIN (borda local): HTTP %{http_code}\n" \
  --resolve "$DOMAIN:443:127.0.0.1" "https://$DOMAIN/"
REMOTE_SCRIPT
}

phase_status() {
  "${SSH[@]}" "$REMOTE" "API_PORT='$API_PORT' bash -s" <<'REMOTE_SCRIPT'
set +e
echo "versão: $(readlink /opt/ganiza/current 2>/dev/null || echo nenhuma)"
echo "api: $(systemctl is-active ganiza-api)  worker: $(systemctl is-active ganiza-worker)"
curl -sS -m 3 -o /dev/null -w "saúde da API: HTTP %{http_code}\n" "http://127.0.0.1:$API_PORT/health/ready"
REMOTE_SCRIPT
}

case "$PHASE" in
  build) phase_build ;;
  env) phase_env ;;
  stage) phase_stage ;;
  migrate) phase_migrate ;;
  start) phase_start ;;
  tls) phase_tls ;;
  nginx) phase_nginx ;;
  status) phase_status ;;
  *)
    sed -n '2,22p' "${BASH_SOURCE[0]}"
    exit 64
    ;;
esac
