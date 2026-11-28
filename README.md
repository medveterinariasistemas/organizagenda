# Ganiza

Organizador de agendas que liga dois lados:

- **Donas de negócio** (salões, manicures, clínicas, estúdios…), com a equipe, a agenda
  e as clientes.
- **Organizadoras de agenda**, que cuidam dos horários, das confirmações e da prospecção
  de clientes para esses negócios.

## O que tem

- Agenda por profissional, com serviços, disponibilidade, folgas, intervalos e
  agendamentos recorrentes.
- Link público de agendamento, com sinal via PIX. A cliente recebe um link pessoal para
  remarcar ou cancelar.
- Lista de espera: um horário que vaga é oferecido a quem estava esperando, e quem
  confirmar primeiro fica com ele.
- WhatsApp oficial: confirmação automática e lembrete, cada um com o seu liga/desliga,
  além de campanhas e reativação.
- Clientes, CRM, prospecção de leads e resultados da organizadora.
- Convite e contratação da organizadora, com mensalidade e comissão combinadas.
- Financeiro: receita por dia e por mês, sinais recebidos e exportação para planilha.
- Cadastro self-service, com login por e-mail via **Supabase Auth**. Os e-mails de acesso
  (confirmação, convite, nova senha) saem pelo **Resend**, em português.

## Estrutura

| Pasta | O quê |
|---|---|
| `backend/` | API e worker em Go, com PostgreSQL e migrações em `backend/migrations` |
| `web/` | App em React + TypeScript (Vite) |
| `contracts/openapi.yaml` | Contrato da API |
| `tests/e2e/` | Testes no navegador (Playwright) |
| `deploy/` | Containers, Nginx, New Relic e Supabase (`deploy/SUPABASE.md`) |

## Rodando localmente

```sh
# Banco de desenvolvimento e migrações: veja deploy/README.md
cd web && npm ci && npm run dev          # app em http://127.0.0.1:5173
cd backend && go run ./cmd/api           # API em 127.0.0.1:8080 (DATABASE_URL, APP_ORIGIN)
```

Sem `SUPABASE_URL`, a API usa o login por senha local, o que serve para desenvolvimento
e testes. Para usar o Supabase, siga `deploy/SUPABASE.md`.

## Verificação

```sh
bash scripts/verify.sh static        # tipos, lint, testes do app e build
cd backend && go test -race ./...    # backend (precisa de PostgreSQL de teste)
```
