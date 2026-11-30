# Ganiza no Supabase

O Supabase cuida de duas coisas:

- **Autenticação (Supabase Auth):** login por e-mail e senha, cadastro com confirmação
  de e-mail, "esqueci minha senha" e convites da administração.
- **Banco de dados:** o Postgres do projeto passa a ser o banco do app (agenda, clientes,
  mensagens…). As migrações são as mesmas de sempre.

A API continua sendo a dona das regras: o navegador entra no Supabase e entrega o token
uma única vez em `POST /api/v1/auth/supabase`. A API confere a assinatura do token pelas
chaves públicas do projeto e abre a sessão própria (cookie + CSRF). Papéis, negócios e
permissões continuam nas tabelas do app.

## 1. Autenticação no painel do Supabase

Em **Authentication**:

1. **URL Configuration**
   - *Site URL:* `https://SEU-DOMINIO`
   - *Redirect URLs:* `https://SEU-DOMINIO/entrar` e `https://SEU-DOMINIO/redefinir-senha`
     (para testar localmente, acrescente `https://localhost:8443/entrar` e `https://localhost:8443/redefinir-senha`).
2. **Sign In / Providers → Email:** ligado, com *Confirm email* ligado.
   Mínimo de senha: 12 caracteres.
3. Os e-mails **não** saem pelo Supabase. Veja a seção 2 abaixo: Resend.

## 2. E-mails pelo Resend

O Supabase não manda nenhum e-mail. Em cada evento, ele chama a API do Ganiza (o
"Send Email Hook"), e a API monta o e-mail em português, com a marca do Ganiza, e envia
pelo Resend. Os eventos são:

- confirmação de cadastro;
- convite da administração;
- "esqueci minha senha";
- troca de e-mail;
- códigos de confirmação;
- avisos de segurança, como "sua senha foi alterada".

Os textos ficam em `backend/internal/authmail/templates.go`.

1. **No Resend:**
   - Em **Domains**, verifique o seu domínio (registros DNS SPF/DKIM).
   - Em **API Keys**, crie uma chave só de envio (`re_…`).
2. **No Supabase:**
   - Em **Authentication → Hooks → Send Email hook**, escolha **HTTPS** e use a URL
     `https://SEU-DOMINIO/api/v1/hooks/supabase/email`.
   - Gere o segredo (`v1,whsec_…`) e ative o hook.
3. **Para receber o aviso de "senha alterada":** em **Authentication → Emails**, ligue os
   avisos de segurança (*Security notifications*) que quiser. Eles também passam pelo hook.
4. **No `deploy/.env`:**

   ```
   SUPABASE_EMAIL_HOOK_SECRET=v1,whsec_...
   RESEND_API_KEY=re_...
   EMAIL_FROM=Ganiza <acesso@seudominio.com>
   EMAIL_REPLY_TO=contato@seudominio.com   # opcional
   ```

A API só aceita chamadas assinadas com esse segredo, com até 5 minutos de diferença de
horário. Se o Resend falhar, o Supabase recebe o erro, e a pessoa vê que o e-mail não saiu
em vez de ficar esperando. Os envios aparecem no painel do Resend com a tag `category=auth`.

## 3. Chaves (Project Settings → API Keys)

No arquivo `deploy/.env` do servidor:

```
SUPABASE_URL=https://SEU-PROJETO.supabase.co
SUPABASE_PUBLISHABLE_KEY=sb_publishable_...
SUPABASE_SECRET_KEY=sb_secret_...
```

- A chave **publicável** vai para o navegador (não é segredo).
- A **secreta** fica só no servidor. É usada para os convites e os links de nova senha
  que a administração dispara. Sem ela, a pessoa ainda pode usar "Esqueci minha senha".
- Projetos antigos que assinam tokens com o segredo compartilhado (HS256) precisam também
  de `SUPABASE_JWT_SECRET`. Os projetos novos usam chaves assimétricas e não precisam dele.

Em produção, a API não sobe sem `SUPABASE_URL`. O login por senha local fica só para
desenvolvimento e testes; `ALLOW_PASSWORD_LOGIN=1` libera esse login em produção apenas
para testar o pacote.

## 4. Banco de dados

1. No **SQL Editor**, rode `deploy/supabase/roles.sql`. Antes, troque as duas senhas.
   O script cria (PostgreSQL 17 ou 18; o Supabase usa o 17):
   - `organizagenda_migrator`, dono das tabelas;
   - `organizagenda_app`, para a API e o worker.

   Também instala `btree_gist` e impede que as tabelas do app apareçam na Data API
   (PostgREST).
2. Em **Connect → Session pooler**, copie o host. Use a porta **5432** (modo sessão).
   O modo transação (porta 6543) quebra os comandos preparados do driver.
3. Grave as URLs nos arquivos privados (permissão 600):

```
deploy/secrets/container_migration_database_url
  postgresql://organizagenda_migrator.SEU-PROJETO:SENHA@aws-0-sa-east-1.pooler.supabase.com:5432/postgres?sslmode=require
deploy/secrets/container_application_database_url
  postgresql://organizagenda_app.SEU-PROJETO:SENHA@aws-0-sa-east-1.pooler.supabase.com:5432/postgres?sslmode=require
```

   As mesmas URLs vão em `migration_database_url` e `application_database_url`, que são
   usadas fora dos containers.

   Guarde esses arquivos numa pasta própria (por exemplo `deploy/secrets/supabase/`) e aponte
   `SECRETS_DIR=./secrets/supabase` no `deploy/.env`.

4. Rode as migrações e suba sem o Postgres local:

```sh
podman compose -f deploy/compose.yaml -f deploy/compose.supabase.yaml --profile tools run --rm migrate
podman compose -f deploy/compose.yaml -f deploy/compose.supabase.yaml --profile runtime up -d
```

## 5. Primeira administradora

1. Crie a conta com o e-mail dela como login:

   ```sh
   podman compose -f deploy/compose.yaml -f deploy/compose.supabase.yaml --profile tools run --rm admin -name 'Administradora' -login 'voce@seudominio.com'
   ```

2. No painel do Supabase, em **Authentication → Users → Invite user**, convide o mesmo
   e-mail.
3. Ela abre o convite, cria a senha em `/redefinir-senha` e já entra. A conta é vinculada
   pelo e-mail confirmado.

Depois disso, as próximas contas são criadas na tela **Administração**, com o e-mail.
O convite sai automaticamente. Donas e organizadoras também podem se cadastrar sozinhas
em `/cadastro`: o negócio é criado quando a pessoa confirma o e-mail e entra pela primeira vez.

## 6. Trazendo dados de um banco antigo

1. Exporte só os dados:

   ```sh
   pg_dump --data-only --exclude-table=goose_db_version
   ```

2. Rode as migrações no Supabase.
3. Importe os dados como `organizagenda_migrator`.
4. Atualize os logins que não são e-mail, por exemplo:

   ```sql
   UPDATE accounts SET login = 'carla@exemplo.com' WHERE login = 'carla.dona';
   ```

   Cada pessoa entra pela primeira vez com "Esqueci minha senha", ou recebe um convite
   pela tela **Administração → Redefinir senha**.

## Segurança

- Contas existentes só são vinculadas a um usuário do Supabase quando o e-mail está
  confirmado, e nunca a um segundo usuário com o mesmo e-mail.
- Conta desativada na Administração não entra, mesmo com token válido.
- Trocar a senha pela Administração encerra as sessões abertas no app.
