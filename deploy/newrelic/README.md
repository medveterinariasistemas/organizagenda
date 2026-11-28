# New Relic: logs, alertas e painel

Tudo o que precisa para ligar o New Relic de verdade no servidor do OrganizaGenda.
São três peças:

1. **Agente de infraestrutura** (`newrelic-agent`): mede CPU, memória, disco e os
   contêineres do servidor.
2. **Envio de logs** (`newrelic-logs`, Fluent Bit): manda ao New Relic só as linhas
   JSON da API e do worker. Banco, Nginx e o restante ficam de fora.
3. **Alertas e painel como código** (`terraform/`): política, 10 condições, envio
   por e-mail e um painel com saúde, erros por versão e erros do navegador.

## O que você precisa da conta New Relic

| O quê | Onde achar | Para quê |
|---|---|---|
| ID da conta (número) | Menu do usuário → *Administration* → *Access management* → *Accounts* | Terraform e verificação de deploy |
| Chave de licença (*Ingest – License*, termina em `NRAL`) | *API keys* | Agente e envio de logs (fica só no servidor) |
| Chave de usuário (*User*, começa com `NRAK-`) | *API keys* | Criar alertas/painel e verificar deploys (fica no seu computador ou na CI) |
| Região (US ou EU) | URL da conta: `one.newrelic.com` = US, `one.eu.newrelic.com` = EU | Endereços de envio |

## 1. Servidor: agente e envio de logs

No servidor, na pasta do projeto:

```sh
python3 deploy/newrelic/configure.py --region US --name organizagenda-producao
docker compose -f deploy/compose.yaml --profile runtime --profile newrelic up -d
```

`configure.py` pede a chave de licença sem mostrá-la e grava
`deploy/secrets/newrelic/` com permissão só para o seu usuário. Para trocar a chave,
rode de novo e recrie os dois serviços (`up -d --force-recreate newrelic-agent newrelic-logs`).

Em poucos minutos aparecem no New Relic:

- o servidor em *Infrastructure → Hosts* (nome `organizagenda-producao`);
- os logs em *Logs*, consulta `service.name = 'organizagenda-api'`.

Requisitos: Docker com o driver de log `json-file` (o padrão deste compose) e
logs em `/var/lib/docker/containers`. Em Podman, monte o diretório de logs do
Podman no lugar e confira o caminho no `fluent-bit.conf`.

## 2. Alertas e painel (uma vez, do seu computador)

Precisa do [Terraform](https://developer.hashicorp.com/terraform/install) ou do
OpenTofu.

```sh
cd deploy/newrelic/terraform
cp terraform.tfvars.example terraform.tfvars   # preencha conta, região e e-mails
export TF_VAR_user_api_key=NRAK-...            # não grave em arquivo
terraform init
terraform plan     # confira o que será criado
terraform apply
```

O `apply` imprime o link do painel. O estado do Terraform (`terraform.tfstate`)
fica nesta pasta e não deve ir para o Git (já está no `.gitignore`); guarde uma
cópia em local seguro ou configure um backend remoto.

### Alertas criados (política "OrganizaGenda (production)")

| Alerta | Aviso | Crítico |
|---|---|---|
| API respondendo com erro 500 | 1 em 5 min | 5 em 5 min |
| Panic no servidor | — | 1 |
| Erros internos (API e worker) | 3 em 10 min | 10 em 10 min |
| Erros no navegador **por versão** | 3 em 15 min | 15 em 15 min |
| Telas não carregam depois do deploy (arquivos do app sumiram) | 10 em 15 min | 30 em 15 min |
| Banco de dados indisponível | — | 2 falhas em 2 min |
| Falhas no envio automático (worker) | 1 em 15 min | 5 em 15 min |
| Muitas tentativas de login bloqueadas (429) | 10 em 15 min | 50 em 15 min |
| API ou worker sem sinal | — | nenhum snapshot em 5 min |
| Disco do servidor quase cheio | 85% | 92% |

Todos vão por e-mail para `alert_emails`. Os limites estão em `terraform/alerts.tf`;
ajuste e rode `terraform apply` de novo.

## 3. A cada deploy

1. Publique com `APP_VERSION` igual à tag da imagem, e passe o mesmo valor ao
   build do web: `--build-arg APP_VERSION=2026.11.25`. Assim os erros do
   servidor e do navegador ficam marcados com a versão.
2. Rode a verificação (no terminal ou na CI):

   ```sh
   NEW_RELIC_API_KEY=NRAK-... NEW_RELIC_ACCOUNT_ID=1234567 \
     python3 deploy/newrelic/verificar-deploy.py 2026.11.25 --minutos 10
   ```

   Ela espera a versão aparecer, observa 10 minutos e termina com erro se houver
   erro 500, panic ou mais de 5 erros no navegador nessa versão, listando os mais
   comuns por tipo e tela. O alerta "Erros no navegador por versão" também abre
   um incidente separado para cada versão nova com problema.

## O que fazer quando um alerta abrir

- **Erro 500 / erros internos:** no painel, tabela "Erros do servidor por tipo e
  rota". `error.type`, `db.constraint` e `route` apontam o lugar; o
  `request_id` liga ao log completo da requisição.
- **Panic:** o log `request panic` traz `error.stack` com função e linha.
- **Navegador:** tabela "Erros no navegador por versão, tela e tipo". Se começou
  numa versão nova, compare com a anterior e, se preciso, volte a versão.
- **Telas não carregam depois do deploy:** quase sempre cache servindo HTML
  antigo ou arquivos apagados cedo demais; recarregar resolve para a cliente, o
  sistema já mostra o aviso "Há uma versão nova".
- **Sem sinal:** `docker compose ps`; se API/worker estiverem de pé, o problema é
  o envio de logs (`docker compose logs newrelic-logs`).
- **Login bloqueado (429):** se for um ataque, os bloqueios por conta e por IP
  já seguram; se for uma rede inteira com o mesmo IP, confira `TRUSTED_PROXIES`
  e se o Nginx enxerga o IP real.

Nenhum dado de cliente vai ao New Relic: os logs já saem sem nomes, telefones,
mensagens, URLs ou valores (veja "Logs estruturados e New Relic" no README do deploy).
