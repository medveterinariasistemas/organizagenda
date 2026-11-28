# Implementation Tasks

## Overview

Plano de implementacao do MVP conforme [requirements.md](./requirements.md) e [design.md](./design.md), aprovados pela usuaria. Esta fase produz somente tarefas; nenhuma tarefa de implementacao ou teste do aplicativo foi executada durante a decomposicao.

1. **Fundacao e identidade**: ambiente isolado, contratos, autenticacao e autorizacao.
2. **Agenda e CRM**: catalogo, disponibilidade, reservas, resultados e consultas.
3. **WhatsApp e automacoes**: consentimento, campanhas, lembretes, despacho e respostas.
4. **Web e operacao**: telas completas, observabilidade, implantacao e CI.
5. **Acceptance Criteria Testing**: verificacao transversal de todos os criterios.
6. **Final Checkpoint**: evidencias de completude e gates de liberacao.

As dependencias indicadas sao pre-requisitos reais, nao barreiras implicitas entre fases. Na execucao sequencial, seguir a numeracao; eventual paralelismo exige dependencias satisfeitas e ausencia de conflito em arquivos, migracoes e contratos. Testes da fase 5 reutilizam e ampliam suites anteriores, sem duplicar cenarios equivalentes apenas para aumentar contagem.

## Repository Constraints

- Projeto greenfield: existem apenas as duas especificacoes aprovadas, sem manifests, codigo, contratos HTTP, testes, CI ou diretrizes locais encontradas.
- Manter monolito modular Go, PostgreSQL 18, web React/TypeScript e processos API/worker separados, sem introduzir Redis, broker, SSR ou app Flutter.
- Usar SQL parametrizado com negocio validado, FKs compostas e autorizacao atual; nao presumir que RLS ou papel administrativo concedem acesso operacional.
- Manter `version` separado de `schedule_revision`; confirmar nao invalida o botao de cancelar do mesmo lembrete.
- Ordem de locks: conta/vinculos, canal/configuracao, campanha, profissionais ordenadas, gates de clientes ordenados, agendamentos e tentativa. Migracoes de cada tarefa possuem identificadores unicos e ordem explicita.
- Testes Go junto aos pacotes; infraestrutura de testes PostgreSQL em `backend/internal/testsupport/`; componentes junto as funcionalidades web; E2E em `tests/e2e/`. Dependencias de teste sao fixadas nos respectivos manifests e lockfiles.
- Usar PostgreSQL 18 real com `btree_gist` nos testes de concorrencia, nunca SQLite ou mocks da constraint. Cada execucao tem banco/container proprio; nao conectar nem modificar o PostgreSQL local sem configuracao explicita.
- Relogio injetavel, barreiras de concorrencia e servidor HTTP controlado substituem sleeps e envios reais nos testes automatizados. Transporte simulado fica restrito ao ambiente de teste; producao nunca informa entrega ficticia.
- Validacoes futuras: `go test ./...`, `go test -race ./...` e `go vet ./...` em `backend/`; scripts `npm run lint`, `npm run typecheck`, `npm run test:unit` e `npm run build` em `web/`; `npm run test:e2e` na raiz. Criar esses comandos nas tarefas correspondentes antes de utiliza-los.
- Cada tarefa termina com verificacao focada e evidencia; o checkpoint exige os comandos completos. Falta de credenciais da Meta nao autoriza marcar smoke real ou prontidao de producao como aprovados.
- Sem landing page, cadastro publico, login de profissionais/clientes finais, pagamentos, prontuario, e-mail, texto livre automatizado ou aplicativo mobile.

## Discovery Evidence

- Target: `Alteracoes no projeto entre fases`
  - Method: Glob de manifests, diretrizes e especificacoes; listagem da raiz; Glob de `backend/`, `web/`, `contracts/`, `tests/`, `deploy/` e `.github/`.
  - Result: Apenas `requirements.md` e `design.md`; nenhum touchpoint de aplicacao adicional. Diretrizes tambem nao encontradas nos caminhos ancestrais consultados.
  - Plan impact: 1.1 a 1.6 criam a base; tarefas de funcionalidade criam arquivos novos em vez de adaptar codigo inexistente.

- Target: `Versoes e licencas das dependencias propostas`
  - Method: Indices oficiais de Go e Node, metadados npm com engines/peers, manifests do Go module proxy e arquivos LICENSE dos projetos.
  - Result: Candidatos verificados: Go 1.27.3 e Node 26.13.0 LTS; React 19.3.1, Vite 8.3.5, TypeScript 7.0.2, Router 7.18.5 e Query 5.105.0; pgx 5.11.0, phonenumbers 1.8.1 e goose 3.29.0. Go/Node usam licencas permissivas BSD/MIT; TypeScript e Playwright, Apache-2.0; bibliotecas web citadas, pgx, phonenumbers e goose, MIT. Vite exige Node ^20.19 ou >=22.12; Vitest 5.0.5 aceita Node 26; pgx exige Go >=1.25, phonenumbers >=1.23 e goose >=1.26. Peers adicionais do plugin React 6.1.2 sao opcionais; nao adicionar React Compiler sem necessidade.
  - Plan impact: 1.1, 1.2, 1.5 e 1.6 fixam versoes compativeis e registram licencas, revalidando os candidatos ao executar; nao houve instalacao nesta fase. Biblioteca de telefone: `github.com/nyaruka/phonenumbers`; migracoes: goose com SQL, sem CLI de producao executada automaticamente por cada replica.

- Target: `Banco de desenvolvimento e CI`
  - Method: Versoes de postgres/psql/pg_config; leitura do control file instalado; verificacao read-only do Podman e manifesto remoto da imagem oficial.
  - Result: PostgreSQL local 16.14 com `btree_gist` 1.7 instalado, nao PostgreSQL 18; nenhuma validacao em banco foi executada. Podman 6.0.2 responde; imagem oficial `postgres:18` suporta arm64, mas nao esta em cache. Nao existem migracoes, goose instalado ou CI.
  - Plan impact: 1.2 prepara instancia 18 isolada e migracao serializada; 1.6 configura isolamento de testes; 4.13 e 4.14 ligam execucao e CI sem depender do banco local.

- Target: `Contrato Meta do canal`
  - Method: Changelog oficial Graph API, referencia de envio, componentes de template, referencias de webhook de button/status e exemplos oficiais consultados via Context7.
  - Result: Versao selecionada para o adaptador: Graph API `v26.0`, identificada pelo changelog oficial. Resposta de quick reply de template usa `messages[].type=button`, `button.payload`, `from`, `context.id` e `metadata.phone_number_id`; nao confundir com resposta de botao interativo avulso. Status usa `statuses[]`, ID do provedor e, quando enviado, `biz_opaque_callback_data`. `wa_id` nao e presumido igual ao telefone; `read` implica entrega mesmo sem evento `delivered`. Nenhum canal/segredo esta configurado no projeto.
  - Plan impact: 3.1, 3.8, 3.11 a 3.13 e testes 3.16/3.20/3.21 usam esses contratos e fixtures sanitizadas. Correlacao opaca de tentativa refina o adaptador aprovado sem alterar limites arquiteturais; ausencia de evidencia mantem `unknown`. Smoke real e gate de 6.1.
  - Sources: [Changelog](https://developers.facebook.com/docs/graph-api/changelog/), [componentes](https://developers.facebook.com/documentation/business-messaging/whatsapp/templates/components), [button](https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/reference/messages/button), [status](https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/reference/messages/status).

- Target: `Semantica de cancelamento e revogacao`
  - Method: Busca por handlers, SQL, locks, `schedule_revision`, consentimento e idempotencia em arquivos Go, SQL, TS e YAML; comparacao com DES-4, DES-7 e DES-9.
  - Result: Nenhuma implementacao encontrada. A ordem de locks do design e a unica referencia existente; nao ha helper legado para reutilizar.
  - Plan impact: 2.4, 2.8, 2.9, 3.3, 3.9, 3.10 e 3.12 compartilham unidade transacional e ordem de locks; 2.14, 3.17 a 3.20 e 5.19 comprovam concorrencia e crash safety.

- Target: `Superficie de interfaces`
  - Method: Glob de rotas web e OpenAPI e comparacao com contratos do design.
  - Result: Nenhuma interface existente. Superficie aprovada inclui sessao, administracao, negocio, catalogo, clientes, disponibilidade, agenda, historico, CRM, consentimento, campanhas, configuracoes, mensagens e webhook.
  - Plan impact: 1.3 estabelece contrato base; cada tarefa backend amplia OpenAPI junto ao handler; 1.11 e 4.1 a 4.11 entregam as telas correspondentes. Sem mudanca no design aprovado.

- Target: `Ferramentas de verificacao`
  - Method: Consulta de manifests/scripts/suites/CI e versoes de ferramentas locais; verificacao dos comandos `sds validate tasks` e `sds validate spec`.
  - Result: Disponiveis sds, Node 26.7.0, npm 11.19.0, Go 1.26.5 e Podman; nenhuma suite ou comando de projeto existe. Vitest 5.0.5 e Playwright 1.64.1 possuem engines compativeis com o Node LTS candidato.
  - Plan impact: 1.6 cria harnesses; 4.14 cria CI e documenta comandos; testes por fase e fase 5 cobrem as fronteiras aprovadas. Versoes locais nao sao tratadas como lockfiles de producao.

## Phase 1: Fundacao e identidade

- [x] 1.1 Create backend runtime foundation
  - Criar `backend/go.mod`, entradas `cmd/api` e `cmd/worker`, configuracao validada, timeouts, health/readiness e encerramento gracioso; fixar toolchain suportada sem implementar funcionalidades de dominio.
  - _Implements: DES-1_

- [x] 1.2 Create isolated PostgreSQL environment
  - Criar configuracao local de PostgreSQL 18, role de aplicacao sem privilegio de migracao e execucao serializada de goose; habilitar `btree_gist`, fixar imagem por versao/digest e usar recursos nomeados exclusivos do projeto.
  - _Depends: 1.1_
  - _Implements: DES-1, DES-4_

- [x] 1.3 Create HTTP contract foundation
  - Criar `contracts/openapi.yaml`, middleware de request ID, JSON estrito, limites, Problem JSON e codigos estaveis; documentar formatos de ID, datas, versoes e paginacao.
  - _Depends: 1.1_
  - _Implements: DES-12, REQ-20.1, REQ-20.2_

- [x] 1.4 Create transactional audit foundation
  - Criar unidade transacional pgx e migracao da auditoria append-only; adicionar ator/origem, negocio e recurso sem segredos, com rollback se a auditoria obrigatoria falhar.
  - _Depends: 1.2_
  - _Implements: DES-12, REQ-20.3, REQ-20.5_

- [x] 1.5 Create responsive web foundation
  - Criar `web/` com React/TypeScript/Vite, Router, Query e tokens branco/verde musgo; preparar cliente HTTP tipado e componentes de formulario, erro, pendencia e estado vazio.
  - _Depends: 1.3_
  - _Implements: DES-13, REQ-21.1, REQ-21.5_

- [x] 1.6 Create deterministic test harnesses
  - Configurar testes Go com PostgreSQL 18 isolado e relogio injetavel, Vitest/Testing Library para componentes e Playwright em `tests/e2e/`; criar manifests/scripts sem testes de sucesso ficticio.
  - _Depends: 1.1, 1.2, 1.5_
  - _Implements: DES-1, DES-4, DES-9, DES-13_

- [x] 1.7 Create account provisioning core
  - Criar contas, hashes Argon2id e comando `cmd/admin` de primeira administradora; gerar credenciais iniciais restritas, troca obrigatoria inicial e redefinicao administrativa sem senha padrao ou log de segredo.
  - _Depends: 1.4_
  - _Implements: DES-2, REQ-2.2, REQ-2.8_

- [x] 1.8 Add revocable session authentication
  - Implementar login generico, sessao opaca com hash/expiracao/revogacao, cookies seguros, protecao CSRF/origem e limite persistente de tentativas; conta inativa e sessao revogada negam novas requisicoes.
  - _Depends: 1.3, 1.7_
  - _Implements: DES-2, REQ-1.2, REQ-1.3, REQ-1.4, REQ-1.6, REQ-2.6_

- [x] 1.9 Add business membership authorization
  - Criar negocios com fuso IANA, vinculos owner/organizer e guardas por negocio consultadas a cada requisicao; separar privilegio administrativo, validar FKs de escopo e revogar vinculos sem cache de permissoes.
  - _Depends: 1.4, 1.7_
  - _Implements: DES-2, REQ-2.1, REQ-2.3, REQ-2.4, REQ-2.5, REQ-3.1, REQ-3.2, REQ-3.4, REQ-3.5, REQ-3.6_

- [x] 1.10 Wire identity and administration endpoints
  - Ligar sessao/me/logout, troca autenticada de senha, redefinicao administrativa, contas, negocios, vinculos e desativacoes aos handlers e OpenAPI; restringir sessao com troca inicial pendente, revogar sessoes na redefinicao, auditar sem segredos, negar papel indevido e excluir rota de cadastro publico.
  - _Depends: 1.3, 1.8, 1.9_
  - _Implements: DES-2, DES-12, REQ-1.5, REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.6, REQ-2.7, REQ-2.8, REQ-20.5_

- [x] 1.11 Wire authenticated web navigation
  - Entrada direta no login, troca inicial de senha, logout, selecao de negocio e administracao sem vinculo operacional; incluir sessao/negocio nas chaves de cache e limpar dados/requisicoes ao trocar contexto.
  - _Depends: 1.5, 1.10_
  - _Implements: DES-2, DES-13, REQ-1.1, REQ-1.2, REQ-1.5, REQ-1.6, REQ-3.1, REQ-3.2, REQ-3.3_

- [x] 1.12 Add command idempotency records
  - Persistir chave por conta/negocio/operacao com hash do corpo e resultado; repeticao identica recupera o resultado, corpo divergente conflita e falha nao confirma sucesso.
  - _Depends: 1.4, 1.8, 1.9_
  - _Implements: DES-12, REQ-20.1_

- [x] 1.13 Test: reject invalid or revoked sessions
  - Verificar login valido/invalido, erro indistinguivel para conta inativa, CSRF, limites, logout e sessao existente apos desativacao; cobrir troca inicial obrigatoria, restricao de rotas antes dela, redefinicao somente administrativa e revogacao das sessoes anteriores sem vazamento de credenciais.
  - Test type: integration
  - _Depends: 1.6, 1.10_
  - _Implements: REQ-1.2, REQ-1.3, REQ-1.4, REQ-1.6, REQ-2.6_

- [x] 1.14 Test: enforce current business assignments
  - Verificar provisionamento administrativo, login unico, escopo owner/organizer, ausencia de privilegio operacional implicito e negacao apos remocao de vinculo.
  - Test type: integration
  - _Depends: 1.6, 1.10_
  - _Implements: REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.7, REQ-2.8, REQ-3.1, REQ-3.2, REQ-3.4, REQ-3.5_

- [x] 1.15 Test: preserve atomic command outcomes
  - Injetar falha de gravacao/auditoria e concorrencia da chave idempotente; comprovar rollback, erro estruturado e ausencia de sucesso ou evento duplicado.
  - Test type: integration
  - _Depends: 1.6, 1.10, 1.12_
  - _Implements: REQ-20.1, REQ-20.2, REQ-20.3, REQ-20.5_

- [x] 1.16 Test: enter the authorized web workspace
  - Verificar raiz sem landing/cadastro, login e logout reais no ambiente isolado, negocio visivel, foco e pendencia distinta de sucesso.
  - Test type: e2e
  - _Depends: 1.6, 1.11_
  - _Implements: REQ-1.1, REQ-1.2, REQ-1.5, REQ-1.6, REQ-3.3, REQ-21.1, REQ-21.5_

## Phase 2: Agenda e CRM

- [x] 2.1 Add professional records
  - Criar migracao, servico, handlers e contrato para nome, edicao e desativacao por negocio; representar a responsavel como profissional sem criar login adicional.
  - _Depends: 1.4, 1.10_
  - _Implements: DES-3, REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5_

- [x] 2.2 Add service catalog
  - Criar servicos com duracao inteira positiva, atualizacao e desativacao; preservar valores existentes de reservas e consumo quando o catalogo mudar.
  - _Depends: 1.4, 1.10_
  - _Implements: DES-3, REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.4, REQ-5.5_

- [x] 2.3 Add business client records
  - Criar nome, telefone opcional validado por phonenumbers, busca paginada e `destination_version`; mudanca de destino incrementa a versao sem transferir consentimentos.
  - _Depends: 1.4, 1.10_
  - _Implements: DES-5, REQ-9.1, REQ-9.2, REQ-9.4, REQ-9.5_

- [x] 2.4 Create scheduling persistence invariants
  - Criar schema de reservas/disponibilidade, FKs compostas, snapshots, `version`, `schedule_revision`, exclusao GiST parcial `[)` e linhas de gate por negocio/cliente; implementar locks de profissionais, gates das clientes e agendamento nessa ordem. O estado de despacho do gate sera ampliado em 3.2, sem recriar a identidade de sincronizacao.
  - _Depends: 1.4, 2.1, 2.2, 2.3_
  - _Implements: DES-4, REQ-3.6, REQ-8.1, REQ-8.3, REQ-8.4_

- [x] 2.5 Add weekly working intervals
  - Implementar configuracao por profissional/dia no fuso IANA, validacao de intervalos e rejeicao de alteracao conflitante com reservas ativas sob o mesmo lock.
  - _Depends: 2.4_
  - _Implements: DES-4, REQ-6.1, REQ-6.4, REQ-6.5_

- [x] 2.6 Add dated availability blocks
  - Implementar bloqueios absolutos, validacao e conflitos visiveis; impedir corrida entre bloqueio e reserva sem apagar agendamentos existentes.
  - _Depends: 2.4_
  - _Implements: DES-4, REQ-6.2, REQ-6.4, REQ-6.5_

- [x] 2.7 Add available interval queries
  - Consultar intervalos que comportam a duracao integral do servico, descontando reservas e bloqueios; converter limites de dia/fuso e rejeitar horario local invalido ou ambiguo sem offset adequado.
  - _Depends: 2.5, 2.6_
  - _Implements: DES-4, REQ-6.3, REQ-7.7, REQ-8.2_

- [x] 2.8 Add appointment reservation commands
  - Criar/editar uma cliente, profissional, servico e inicio, com snapshot de duracao, idempotencia e expected_version; revalidar no commit, resetar estado e incrementar schedule_revision nas alteracoes operacionais. Bloquear profissionais e clientes antiga/nova em ordem antes da reserva e revalidar IDs lidos previamente.
  - _Depends: 1.12, 2.7_
  - _Implements: DES-4, DES-12, REQ-7.3, REQ-7.4, REQ-7.8, REQ-8.1, REQ-8.2, REQ-8.3, REQ-8.4, REQ-8.5, REQ-8.6_

- [x] 2.9 Add appointment outcome transitions
  - Implementar cancelamento, confirmacao manual, conclusao e falta; consumir uma unica vez, liberar somente a reserva cancelada e bloquear reabertura terminal ou conclusao/falta antes do inicio. Gravar consumo sob o mesmo gate da cliente usado no despacho, apos lock da profissional e antes do agendamento, serializando a ultima visita com reativacao.
  - _Depends: 2.8_
  - _Implements: DES-4, REQ-7.5, REQ-7.6, REQ-10.1, REQ-10.2, REQ-10.3, REQ-10.5, REQ-10.6, REQ-20.3_

- [x] 2.10 Add agenda and history queries
  - Expor dia, filtro de profissional, identificacoes e estados no fuso do negocio; consultar historico de consumo reverso e trilha de alteracoes com origem e versoes.
  - _Depends: 2.9_
  - _Implements: DES-4, DES-5, DES-12, REQ-7.1, REQ-7.2, REQ-7.7, REQ-10.4, REQ-20.4_

- [x] 2.11 Add CRM client segments
  - Consultar ultima visita, segmento por servico e dias sem retorno, separando quem nao tem consumo; definir fronteiras de dias e desempate estavel do ultimo atendimento.
  - _Depends: 2.9_
  - _Implements: DES-5, REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.6_

- [x] 2.12 Add operational indicators
  - Contar estados atuais pelo inicio do agendamento no periodo e consumo concluido por servico, com limite final exclusivo e indices por negocio.
  - _Depends: 2.9_
  - _Implements: DES-5, REQ-11.4, REQ-11.5_

- [x] 2.13 Test: preserve catalog and client invariants
  - Cobrir criacao sem login, responsavel profissional, nomes obrigatorios, duracoes invalidas, desativacao e snapshots; validar telefone/busca e registros de outros negocios.
  - Test type: integration
  - _Depends: 1.6, 2.8_
  - _Implements: REQ-3.6, REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5, REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.4, REQ-5.5, REQ-9.1, REQ-9.2, REQ-9.4_

- [x] 2.14 Test: serialize conflicting schedule changes
  - Usar conexoes PostgreSQL independentes e barreiras: duas reservas conflitantes geram exatamente um commit, intervalos adjacentes passam e conflito de bloqueio/disponibilidade ou versao antiga nao sobrescreve reserva.
  - Test type: integration
  - _Depends: 1.6, 2.8_
  - _Implements: REQ-6.1, REQ-6.2, REQ-6.3, REQ-6.4, REQ-6.5, REQ-7.4, REQ-8.1, REQ-8.2, REQ-8.3, REQ-8.4, REQ-8.5, REQ-8.6_

- [x] 2.15 Test: reflect only completed consumption
  - Verificar cancelamento/falta/conclusao, estados terminais, datas no fuso, consumo unico, ultima visita e totais por periodo/servico; falha de auditoria faz rollback.
  - Test type: integration
  - _Depends: 1.6, 2.10, 2.11, 2.12_
  - _Implements: REQ-7.5, REQ-7.6, REQ-7.7, REQ-10.1, REQ-10.2, REQ-10.3, REQ-10.4, REQ-10.5, REQ-10.6, REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.4, REQ-11.5, REQ-11.6, REQ-20.3, REQ-20.4_

- [x] 2.16 Test: validate appointment time arithmetic
  - Testar helpers puros de duracao inteira positiva, intervalo `[)`, adjacencia, limites de dia/fuso e horarios locais ambiguos/inexistentes, com relogio fixo e sem banco.
  - Test type: unit
  - _Depends: 1.6, 2.7, 2.8_
  - _Implements: REQ-5.2, REQ-6.4, REQ-7.7, REQ-8.4_

## Phase 3: WhatsApp e automacoes

- [x] 3.1 Add official channel adapter
  - Criar canal/modelos por negocio, configuracao assistida pelo comando administrativo, sincronizacao de aprovacao/finalidade e consultas autorizadas; usar Graph v26.0, segredos referenciados e lista permitida de variaveis sem dados clinicos.
  - _Depends: 1.4, 1.10_
  - _Implements: DES-6, REQ-12.1, REQ-12.2, REQ-12.3, REQ-12.4, REQ-12.5_

- [x] 3.2 Create durable message attempt records
  - Criar intencoes e tentativas e ampliar os gates por negocio/cliente de 2.4 com estado de despacho e chaves logicas unicas; persistir preparacao, destino/versoes, ID imutavel do ciclo de reativacao e correlacao opaca antes de efeito externo, sem marcar entrega.
  - _Depends: 1.4, 2.4_
  - _Implements: DES-9, REQ-16.3, REQ-16.5, REQ-19.3, REQ-19.6_

- [x] 3.3 Add purpose-specific consent commands
  - Criar eventos/projecao de consentimento, origem/data/finalidade/destino obrigatorios e historico; integrar alteracao de telefone e revogacao ao gate de cliente na ordem global de locks.
  - _Depends: 1.10, 2.3, 3.2_
  - _Implements: DES-7, REQ-9.5, REQ-13.1, REQ-13.2, REQ-13.3, REQ-13.4, REQ-13.5, REQ-13.6_

- [x] 3.4 Add persistent job execution
  - Criar jobs/outbox, claims curtos com SKIP LOCKED, cursor de lotes, cancelamento e retomada por etapa; nao repetir efeito externo somente porque lease expirou.
  - _Depends: 1.4, 3.2_
  - _Implements: DES-8, DES-9, DES-10, REQ-14.3, REQ-16.5_

- [x] 3.5 Add scheduled campaign commands
  - Criar campanha, preview, publico materializado com filtro original, data futura, idempotencia e cancelamento; publicar trabalho no mesmo commit e preservar resultados ja submetidos.
  - _Depends: 1.12, 2.11, 3.1, 3.3, 3.4_
  - _Implements: DES-8, REQ-14.1, REQ-14.2, REQ-14.3, REQ-14.4, REQ-14.5_

- [x] 3.6 Add reactivation eligibility cycles
  - Criar regra configuravel e scanner paginado por ultimo atendimento concluido; impedir novo ciclo por mera troca de regra/modelo, excluir clientes sem historico e reavaliar apos limite temporario de frequencia.
  - _Depends: 2.11, 3.1, 3.3, 3.4_
  - _Implements: DES-8, REQ-15.1, REQ-15.2, REQ-15.3, REQ-15.4, REQ-15.5, REQ-15.6, REQ-15.7_

- [x] 3.7 Add reminder planning
  - Criar configuracao alteravel apenas pela responsavel e job unico por schedule_revision; ligar reserva/reagendamento/cancelamento a outbox e registrar lembrete tardio/terminal como ignorado.
  - _Depends: 2.9, 3.1, 3.3, 3.4_
  - _Implements: DES-10, REQ-17.1, REQ-17.2, REQ-17.3, REQ-17.4, REQ-17.5, REQ-17.6_

- [x] 3.8 Add bound reminder reply tokens
  - Gerar tokens opacos por acao, guardar hashes e vincular negocio, remetente, destino, mensagem e schedule_revision; montar botoes quick reply do modelo aprovado sem interpretar texto livre.
  - _Depends: 3.1, 3.2, 3.7_
  - _Implements: DES-10, DES-11, REQ-17.2, REQ-18.4, REQ-18.7, REQ-18.8_

- [x] 3.9 Add dispatch eligibility gate
  - Revalidar conta/vinculo, regra/campanha, audiencia, cliente/destino, consentimento, canal/modelo e estado da reserva; reservar duravelmente gate de campanha por tentativa e aplicar janela movel de 168 horas. Recalcular ultima visita/limiar/ciclo sob o gate compartilhado com conclusao e excluir trabalho obsoleto em vez de converte-lo em novo ciclo.
  - _Depends: 3.1, 3.3, 3.5, 3.6, 3.7_
  - _Implements: DES-9, REQ-9.3, REQ-12.3, REQ-12.4, REQ-13.3, REQ-13.4, REQ-13.6, REQ-16.1, REQ-16.2, REQ-16.3, REQ-16.4, REQ-16.5, REQ-16.6, REQ-16.7, REQ-17.6_

- [x] 3.10 Add bounded message submission
  - Executar uma chamada por tentativa sob locks/deadline do design; registrar aceite/ID, rejeicao comprovada ou unknown, atualizar contador/ciclo e enviar correlacao opaca sem dados pessoais quando cabivel. Conservar a correlacao de destinatario retornada pelo provedor para vincular identidade WhatsApp ao destino daquele envio, sem presumir igualdade entre wa_id e telefone.
  - _Depends: 3.8, 3.9_
  - _Implements: DES-9, REQ-15.4, REQ-16.3, REQ-16.5, REQ-16.6, REQ-19.2, REQ-19.3, REQ-19.5, REQ-19.6_

- [x] 3.11 Add authenticated webhook inbox
  - Validar challenge e assinatura HMAC dos bytes brutos, limites e canal; persistir todo o lote e horario de recebimento antes do ACK, deduplicando eventos e enfileirando processamento no mesmo commit.
  - _Depends: 1.3, 3.1, 3.4_
  - _Implements: DES-11, REQ-18.6, REQ-18.7, REQ-19.4_

- [x] 3.12 Add appointment reply processing
  - Correlacionar button.payload/context.id/from/canal com tokens e identidade do destinatario verificada pelo provedor; negar associacao nao comprovada. Bloquear profissional, gate da cliente e agendamento, revalidar destino/schedule_revision e confirmar ou cancelar atomica e idempotentemente, usando primeiro recebimento autenticado persistido como limite temporal, preservando estados terminais e auditando origem.
  - _Depends: 2.9, 3.3, 3.8, 3.10, 3.11_
  - _Implements: DES-11, DES-12, REQ-18.1, REQ-18.2, REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.6, REQ-18.7, REQ-18.8, REQ-18.9, REQ-20.3_

- [x] 3.13 Add message reconciliation
  - Conciliar IDs e correlacao opaca por evidencia autenticada, aceitar read como evidencia de entrega e tolerar eventos duplicados/fora de ordem; manter orfas/incertas bloqueadas e retentar apenas falha comprovadamente sem submissao. Aplicar primeiro aceite atomicamente uma unica vez por tentativa, sem retroceder contador, consumir ciclo diferente do original ou liberar reserva de outra tentativa; eventos posteriores alteram somente o resultado comprovado.
  - _Depends: 3.10, 3.11_
  - _Implements: DES-9, DES-11, REQ-16.5, REQ-19.2, REQ-19.3, REQ-19.4, REQ-19.6_

- [x] 3.14 Wire automation workers
  - Ligar runners de campanha, reativacao, lembrete, inbox e conciliacao a `cmd/worker`; expor execucao somente com politicas completas e configuracao valida, preservando autorizadora e revisao em cada etapa.
  - _Depends: 3.4, 3.5, 3.6, 3.7, 3.10, 3.12, 3.13_
  - _Implements: DES-1, DES-8, DES-9, DES-10, DES-11, REQ-14.3, REQ-14.4, REQ-15.2, REQ-15.6, REQ-16.4, REQ-17.2, REQ-17.4_

- [x] 3.15 Add communication history queries
  - Expor permissao atual/historico, preview/configuracoes e mensagens por cliente/campanha/agendamento com finalidade, destino, modelo, tentativa, estado e motivo; representar unknown e exclusoes sem falso sucesso.
  - _Depends: 3.1, 3.3, 3.12, 3.13_
  - _Implements: DES-7, DES-9, DES-10, REQ-13.5, REQ-17.7, REQ-19.1, REQ-19.3, REQ-19.5, REQ-19.6_

- [x] 3.16 Test: enforce official channel contracts
  - Usar servidor controlado para formatos v26.0, aprovacao/finalidade, canal inativo, mudanca de modelo e lista de variaveis; credenciais nao aparecem em resposta ou log.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-12.1, REQ-12.2, REQ-12.3, REQ-12.4, REQ-12.5_

- [x] 3.17 Test: serialize consent and destination changes
  - Concorrer despacho contra revogacao, mudanca de telefone e remocao de vinculo; verificar zero novos envios apos alteracao confirmada, finalidade independente e impossibilidade de aproveitar autorizacao antiga.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-2.5, REQ-9.3, REQ-9.5, REQ-13.1, REQ-13.2, REQ-13.3, REQ-13.4, REQ-13.5, REQ-13.6, REQ-16.4_

- [x] 3.18 Test: enforce campaign and reactivation frequency
  - Cobrir preview, horario, cancelamento, audiencia revalidada, ciclos, ausencia de historico e exatamente uma chamada concorrente; testar 168 horas antes/no limite e ausencia de reagendamento silencioso da campanha pontual.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-14.1, REQ-14.2, REQ-14.3, REQ-14.4, REQ-14.5, REQ-15.1, REQ-15.2, REQ-15.3, REQ-15.4, REQ-15.5, REQ-15.6, REQ-15.7, REQ-16.1, REQ-16.2, REQ-16.3, REQ-16.6, REQ-16.7_

- [x] 3.19 Test: preserve uncertain attempts across restart
  - Injetar crash antes/depois da chamada, rollback apos aceite e lease expirado; tentativa preparada orfa fica unknown, outro worker nao envia e evidencia posterior concilia sem criar mensagem duplicada.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-16.3, REQ-16.5, REQ-19.2, REQ-19.3, REQ-19.4, REQ-19.6_

- [x] 3.20 Test: preserve reminder appointment semantics
  - Verificar antecedencia configuravel, ignorar criacao tardia, suprimir terminal, reagendar e trocar destino; confirmar e depois cancelar no mesmo lembrete sem invalidar token por simples mudanca de version.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-7.8, REQ-17.1, REQ-17.2, REQ-17.3, REQ-17.4, REQ-17.5, REQ-17.6, REQ-18.1, REQ-18.2, REQ-18.4, REQ-18.5, REQ-18.6, REQ-18.9_

- [x] 3.21 Test: reject invalid webhook effects
  - Cobrir assinatura, lote, falha de inbox, token/remetente/canal divergente, expiracao no inicio, texto livre, duplicatas e status fora de ordem; exercitar identidade WhatsApp diferente do E.164 com correlacao verificada e rejeitar correlacao ausente ou pertencente a outro envio.
  - Test type: integration
  - _Depends: 1.6, 3.11, 3.12, 3.13_
  - _Implements: REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.6, REQ-18.7, REQ-18.8, REQ-18.9, REQ-19.4_

- [x] 3.22 Test: serialize reactivation cycles with completed attendance
  - Concorrer conclusao contra despacho nos dois ordenamentos; trabalho do ciclo antigo nao envia apos conclusao confirmada, e conciliacao tardia de aceite consome somente o ciclo original sem perder o limite de 168 horas. Entregar status antigo/duplicado apos novo aceite ou reserva e comprovar contador monotono, ciclo preservado e nenhuma reserva alheia liberada. Medir chamadas externas e efeitos persistidos sob conexoes independentes.
  - Test type: integration
  - _Depends: 1.6, 2.9, 3.14_
  - _Implements: REQ-15.2, REQ-15.4, REQ-15.5, REQ-16.1, REQ-16.4, REQ-16.5_

- [x] 3.23 Test: preserve authenticated reply arrival boundaries
  - Receber resposta antes, no e depois do inicio e processar com backlog; preservar primeiro recebimento nas reentregas e rejeitar revisao/destino ou estado terminal alterado entre recebimento e processamento. Concorrer troca de cliente/destino com resposta para verificar locks e ausencia de efeito obsoleto.
  - Test type: integration
  - _Depends: 1.6, 3.14_
  - _Implements: REQ-18.1, REQ-18.2, REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.6_

## Phase 4: Web e operacao

- [x] 4.1 Add restricted administration screens
  - Criar contas, negocios/fusos e vinculos, desativar acesso e exibir credencial inicial uma unica vez; negar navegacao administrativa indevida e nao conceder acesso operacional implicito.
  - _Depends: 1.11_
  - _Implements: DES-2, DES-13, REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.6, REQ-2.7, REQ-2.8, REQ-3.5_

- [x] 4.2 Add team and service screens
  - Criar formularios de profissional/servico, edicao e desativacao, com duracao positiva, estados de formulario e consultas sempre no negocio ativo.
  - _Depends: 1.11, 2.1, 2.2_
  - _Implements: DES-3, DES-13, REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5, REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.5_

- [x] 4.3 Add client profile screens
  - Criar busca/cadastro/edicao, historico de consumo e consentimentos separados com origem/data/revogacao; explicar falta de destino ou nova autorizacao apos trocar telefone.
  - _Depends: 1.11, 2.10, 3.3_
  - _Implements: DES-5, DES-7, DES-13, REQ-9.1, REQ-9.2, REQ-9.4, REQ-9.5, REQ-10.4, REQ-13.1, REQ-13.2, REQ-13.4, REQ-13.5_

- [x] 4.4 Add availability configuration screens
  - Editar intervalos semanais e bloqueios por profissional; exibir fuso e conflitos com reservas sem confirmar mudanca rejeitada.
  - _Depends: 2.5, 2.6, 2.7, 4.2_
  - _Implements: DES-4, DES-13, REQ-6.1, REQ-6.2, REQ-6.3, REQ-6.4, REQ-6.5_

- [x] 4.5 Add responsive daily agenda
  - Exibir data/fuso, negocio, filtros e campos do agendamento; usar lista legivel no telefone e grade apropriada em desktop, com estado vazio explicito.
  - _Depends: 1.11, 2.10_
  - _Implements: DES-4, DES-13, REQ-7.1, REQ-7.2, REQ-7.7, REQ-21.2, REQ-21.3, REQ-21.4_

- [x] 4.6 Add appointment editing screens
  - Ligar selecao de cliente/profissional/servico, horarios disponiveis, criacao/edicao/cancelamento/resultados e auditoria; preservar entrada nao secreta e exigir revisao apos versao antiga.
  - _Depends: 2.8, 2.9, 4.5_
  - _Implements: DES-4, DES-12, DES-13, REQ-7.3, REQ-7.4, REQ-7.5, REQ-7.6, REQ-8.5, REQ-8.6, REQ-10.1, REQ-10.2, REQ-20.2, REQ-20.4_

- [x] 4.7 Add CRM and indicator screens
  - Exibir ultima visita/sem historico, segmentos de servico/inatividade e contagens por periodo/estado/servico, com denominacao clara dos dados.
  - _Depends: 2.11, 2.12, 4.3_
  - _Implements: DES-5, DES-13, REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.4, REQ-11.5, REQ-11.6_

- [x] 4.18 Expose current workspace roles
  - Acrescentar `roles` somente na consulta operacional de negocios para a tela distinguir responsavel de organizadora sem inferir pelo historico. Preservar DTO administrativo, paginacao sem duplicatas e reautorizacao obrigatoria dos comandos. Extensao aditiva de contrato, sem migracao ou nova permissao; descoberta ao ligar 4.8 porque o DTO existente omitia o vinculo atual.
  - _Discovered from: 4.8_
  - _Depends: 1.11_
  - _Implements: DES-2, DES-13, REQ-3.3, REQ-17.1_

- [x] 4.8 Add WhatsApp configuration screens
  - Mostrar identidade/ativacao do canal e modelos por finalidade; configurar lembretes somente como responsavel e explicar bloqueios de habilitacao/aprovacao.
  - _Depends: 1.11, 3.1, 3.7, 4.18_
  - _Implements: DES-6, DES-10, DES-13, REQ-12.1, REQ-12.2, REQ-12.3, REQ-17.1_

- [x] 4.9 Add scheduled campaign screens
  - Selecionar publico, modelo e horario futuro; exibir preview de elegibilidade, agendar/cancelar e mostrar exclusoes sem prometer entrega.
  - _Depends: 3.5, 4.8_
  - _Implements: DES-8, DES-13, REQ-14.1, REQ-14.2, REQ-14.4, REQ-14.5, REQ-16.7_

- [x] 4.10 Add reactivation configuration screen
  - Editar dias positivos e modelo, ativar/desativar regra e explicar o ciclo por atendimento, limite de frequencia e clientes sem historico.
  - _Depends: 3.6, 4.8_
  - _Implements: DES-8, DES-13, REQ-15.1, REQ-15.3, REQ-15.4, REQ-15.6, REQ-15.7_

- [x] 4.11 Add communication outcome screens
  - Exibir historico filtrado e lembrete do agendamento com campos completos, exclusoes, falhas e conciliacao; distinguir aceite de entrega com texto, nao apenas cor.
  - _Depends: 3.15, 4.5_
  - _Implements: DES-9, DES-10, DES-13, REQ-17.7, REQ-19.1, REQ-19.2, REQ-19.3, REQ-19.5, REQ-19.6, REQ-21.3_

- [x] 4.12 Add operational observability
  - Ligar request/job IDs, logs sanitizados, health de dependencias e contadores de falha/unknown/contencao; nunca enviar segredos ou dados de cliente a telemetria externa por padrao.
  - _Depends: 1.3, 1.4, 3.14_
  - _Implements: DES-1, DES-9, DES-12, REQ-20.1_

- [x] 4.13 Add deployable runtime topology
  - Criar imagens fixadas de API/worker/web e proxy de mesma origem HTTPS; estender compose, separar migracao da replica e parametrizar segredos sem valores reais no repositorio.
  - _Depends: 1.1, 1.2, 1.5, 1.11, 3.14, 4.12_
  - _Implements: DES-1, DES-2, DES-12, DES-13_

- [x] 4.14 Add verification pipeline and runbooks
  - Criar CI para migracoes, testes, race/vet, lint/typecheck/build, E2E e contrato OpenAPI; documentar setup, bootstrap, smoke oficial, retencao, backup/restauracao, pausa de workers e conciliacao antes de retomar envios.
  - _Depends: 1.6, 4.13, 4.19_
  - _Implements: DES-1, DES-9, DES-12_

- [x] 4.19 Keep HTTP attendance fixture in the future
  - Substituir a data absoluta vencida do fluxo HTTP por uma segunda-feira futura calculada uma unica vez, preservando horarios, conflitos, periodos e a rejeicao de conclusao antes do inicio; nao alterar regras ou relogios de producao.
  - _Discovered from: 4.14_
  - _Depends: 1.6, 2.9_
  - _Implements: DES-4, DES-12, REQ-7.5, REQ-10.1_

- [x] 4.15 Test: render core operational forms
  - Verificar papeis, erros por campo, contexto/caches, catalogo, clientes e agenda; confirmar entradas preservadas e estado pendente sem sucesso otimista.
  - Test type: integration
  - _Depends: 1.6, 4.1, 4.2, 4.3, 4.4, 4.5, 4.6_
  - _Implements: REQ-3.3, REQ-7.1, REQ-8.6, REQ-20.1, REQ-20.2, REQ-21.3, REQ-21.4, REQ-21.5_

- [x] 4.16 Test: display communication and CRM outcomes
  - Montar telas com respostas controladas reais de contrato para segmentos, canal, configuracao, campanhas e mensagens; unknown e rejeicao nunca aparecem como entregue.
  - Test type: integration
  - _Depends: 1.6, 4.7, 4.8, 4.9, 4.10, 4.11_
  - _Implements: REQ-11.1, REQ-12.1, REQ-14.2, REQ-17.7, REQ-19.1, REQ-19.3, REQ-19.6, REQ-21.5_

- [x] 4.17 Test: run the isolated deployment topology
  - Verificar migracao unica, prontidao, proxy/sessao, API e worker reiniciaveis e comandos de CI; validar restauracao de teste com dispatch pausado e sem tocar bancos ou processos de terceiros.
  - Test type: integration
  - _Depends: 1.6, 4.13, 4.14_
  - _Implements: REQ-1.4, REQ-16.5, REQ-20.1_

## Phase 5: Acceptance Criteria Testing

- [x] 5.1 Test: authenticate directly into the workspace
  - Validar raiz/login sem landing/cadastro, credenciais validas, erro generico, bloqueio protegido e logout no navegador.
  - Test type: e2e
  - _Depends: 1.13, 1.16, 4.13_
  - _Implements: REQ-1.1, REQ-1.2, REQ-1.3, REQ-1.4, REQ-1.5, REQ-1.6_

- [x] 5.2 Test: provision and revoke administrative access
  - Criar negocio/fuso, conta e vinculos, rejeitar duplicata/incompleto/papel indevido e provar que desativacao/remocao afeta sessoes existentes.
  - Test type: e2e
  - _Depends: 1.14, 4.1, 4.13_
  - _Implements: REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.6, REQ-2.7, REQ-2.8_

- [x] 5.3 Test: isolate every business surface
  - Usar matriz de todas as rotas/consultas/comandos e dois negocios; verificar owner, organizadora vinculada/desvinculada, administradora sem vinculo e IDs cruzados, incluindo cache apos troca.
  - Test type: integration
  - _Depends: 1.14, 3.14, 3.15, 4.15, 4.16_
  - _Implements: REQ-3.1, REQ-3.2, REQ-3.3, REQ-3.4, REQ-3.5, REQ-3.6_

- [x] 5.4 Test: maintain professional records without accounts
  - Criar/renomear profissional e responsavel prestadora sem login extra; rejeitar nome ausente e preservar historia ao desativar.
  - Test type: integration
  - _Depends: 2.13_
  - _Implements: REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5_

- [x] 5.5 Test: preserve service duration snapshots
  - Cobrir duracoes inteiras positivas e invalidas, edicao para selecoes futuras e reservas/historico intactos apos editar ou desativar catalogo.
  - Test type: integration
  - _Depends: 2.13_
  - _Implements: REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.4, REQ-5.5_

- [x] 5.6 Test: enforce professional availability
  - Verificar intervalos semanais, bloqueios datados, duracao integral, fim invalido e conflito com reserva ativa, inclusive na corrida de alteracao.
  - Test type: integration
  - _Depends: 2.14, 2.16_
  - _Implements: REQ-6.1, REQ-6.2, REQ-6.3, REQ-6.4, REQ-6.5_

- [x] 5.7 Test: view and create dated appointments
  - Validar campos visiveis do dia, filtro de profissional, uma cliente/profissional/servico e inicio/fim no fuso do negocio, distinto do dispositivo.
  - Test type: e2e
  - _Depends: 4.5, 4.6, 4.13_
  - _Implements: REQ-7.1, REQ-7.2, REQ-7.3, REQ-7.7_

- [x] 5.8 Test: edit and cancel reservations consistently
  - Revalidar edicao, preservar cancelado para consulta, liberar somente sua reserva e resetar schedule_revision/estado/respostas ao alterar campos operacionais.
  - Test type: integration
  - _Depends: 2.14, 2.15, 3.20_
  - _Implements: REQ-7.4, REQ-7.5, REQ-7.6, REQ-7.8_

- [x] 5.9 Test: reject concurrent or stale reservations
  - Medir exatamente uma reserva conflitante aceita, adjacencia aceita, indisponibilidade, campos obrigatorios e stale version; nenhuma rejeicao altera o registro anterior.
  - Test type: integration
  - _Depends: 2.14_
  - _Implements: REQ-8.1, REQ-8.2, REQ-8.3, REQ-8.4, REQ-8.5, REQ-8.6_

- [x] 5.10 Test: register and search business clients
  - Cadastrar sem conta, validar codigo/padrao de telefone e buscar nome/telefone apenas no negocio ativo.
  - Test type: e2e
  - _Depends: 4.3, 4.13_
  - _Implements: REQ-9.1, REQ-9.2, REQ-9.4_

- [x] 5.11 Test: require an authorized messaging destination
  - Agendar manualmente cliente sem telefone, verificar ausencia de envio e exigir novo consentimento apos mudar destino, mesmo ao retornar ao numero anterior.
  - Test type: integration
  - _Depends: 3.17, 3.20_
  - _Implements: REQ-9.3, REQ-9.5_

- [x] 5.12 Test: record only actual completed attendance
  - Cobrir conclusao/falta somente apos inicio, historico reverso completo, exclusao de outros estados e impossibilidade de reabertura manual ou por WhatsApp.
  - Test type: integration
  - _Depends: 2.15, 3.20_
  - _Implements: REQ-10.1, REQ-10.2, REQ-10.3, REQ-10.4, REQ-10.5, REQ-10.6_

- [x] 5.13 Test: expose accurate CRM segments and counts
  - Exibir ultima visita ou ausencia de historico, segmentos por servico/inatividade e totais de estado/servico no periodo com fronteiras exatas.
  - Test type: e2e
  - _Depends: 4.7, 4.13_
  - _Implements: REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.4, REQ-11.5, REQ-11.6_

- [x] 5.14 Test: restrict communication to ready official models
  - Verificar canal/identidade e lista por finalidade na web; bloquear canal/modelo inelegivel e mudanca antes do envio; rejeitar campos de campanha com dados clinicos.
  - Test type: e2e
  - _Depends: 3.16, 4.8, 4.13_
  - _Implements: REQ-12.1, REQ-12.2, REQ-12.3, REQ-12.4, REQ-12.5_

- [x] 5.15 Test: enforce purpose-specific permission history
  - Verificar dados obrigatorios, finalidades separadas, revogacao de trabalho ja enfileirado e historia/projecao por negocio/cliente/destino/versao.
  - Test type: integration
  - _Depends: 3.17, 4.3_
  - _Implements: REQ-13.1, REQ-13.2, REQ-13.3, REQ-13.4, REQ-13.5, REQ-13.6_

- [x] 5.16 Test: schedule and cancel targeted campaigns
  - Validar preview completo, data futura, erros de audiencia/modelo, elegibilidade no disparo e cancelamento das destinatarias nao submetidas.
  - Test type: e2e
  - _Depends: 3.18, 4.9, 4.13_
  - _Implements: REQ-14.1, REQ-14.2, REQ-14.3, REQ-14.4, REQ-14.5_

- [x] 5.17 Test: reactivate once per completed-attendance cycle
  - Cobrir regra/dias/modelo, limiar de inatividade, sem historico, aceite unico por ciclo, novo atendimento, desativacao e reavaliacao apos restricao temporaria.
  - Test type: integration
  - _Depends: 2.15, 3.18, 3.22_
  - _Implements: REQ-15.1, REQ-15.2, REQ-15.3, REQ-15.4, REQ-15.5, REQ-15.6, REQ-15.7_

- [x] 5.18 Test: share campaign frequency across send types
  - Verificar janela movel de 168 horas por cliente/negocio, competicao pontual/reativacao, lembrete fora do contador e exclusao pontual sem reagendamento.
  - Test type: integration
  - _Depends: 3.18_
  - _Implements: REQ-16.1, REQ-16.2, REQ-16.3, REQ-16.6, REQ-16.7_

- [x] 5.19 Test: revalidate before every external effect
  - Alterar cada condicao entre selecao e despacho; injetar aceite incerto/crash e comprovar zero repeticao mesmo com lease expirado, sete dias decorridos ou outro worker.
  - Test type: integration
  - _Depends: 3.16, 3.17, 3.19_
  - _Implements: REQ-16.4, REQ-16.5_

- [x] 5.20 Test: plan exactly one valid reminder
  - Validar autorizacao/configuracao, antecedencia, botoes, criacao tardia, estados terminais, reagendamento, gate atual e todos os estados consultaveis do lembrete.
  - Test type: integration
  - _Depends: 3.20, 3.15_
  - _Implements: REQ-17.1, REQ-17.2, REQ-17.3, REQ-17.4, REQ-17.5, REQ-17.6, REQ-17.7_

- [x] 5.21 Test: confirm then cancel through the same reminder
  - Confirmar antes do inicio, repetir confirmacao e cancelar ainda no prazo; repetir eventos sem segunda transicao ou auditoria duplicada.
  - Test type: integration
  - _Depends: 3.20_
  - _Implements: REQ-18.1, REQ-18.2, REQ-18.6, REQ-18.9_

- [x] 5.22 Test: ignore invalid or obsolete reminder replies
  - Rejeitar chegada no/depois do inicio, revisao/destino antigo, estado terminal, token/canal/remetente incorreto e texto livre sem revelar dados ou reabrir reserva.
  - Test type: integration
  - _Depends: 3.20, 3.21, 3.23_
  - _Implements: REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.7, REQ-18.8_

- [x] 5.23 Test: distinguish submission from delivery in history
  - Exibir campos completos, rejeicao, unknown, exclusao e entrega por evidencia; atualizar entrada existente com eventos duplicados/fora de ordem sem nova mensagem.
  - Test type: e2e
  - _Depends: 3.19, 3.21, 4.11, 4.13_
  - _Implements: REQ-19.1, REQ-19.2, REQ-19.3, REQ-19.4, REQ-19.5, REQ-19.6_

- [x] 5.24 Test: retain form input after explicit failures
  - Provocar falha de salvamento e validacao, comprovar ausencia de sucesso e preservar somente entradas nao secretas com erros nos campos correspondentes.
  - Test type: e2e
  - _Depends: 4.13, 4.15, 4.16_
  - _Implements: REQ-20.1, REQ-20.2_

- [x] 5.25 Test: audit shared operational and administrative changes
  - Verificar ator/origem, negocio, recurso, acao e instante de reservas, consentimentos, configuracoes e vinculos; consultar historico autorizado e provar rollback se auditoria falha.
  - Test type: integration
  - _Depends: 1.15, 2.15, 3.12, 3.15_
  - _Implements: REQ-20.3, REQ-20.4, REQ-20.5_

- [x] 5.26 Test: operate the responsive accessible interface
  - Verificar branco/verde musgo, login/data/edicao/busca/status sem sobreposicao em 360/768/1280 pixels, teclado/foco/contraste, rotulos textuais e estados vazio/pendente distintos.
  - Test type: e2e
  - _Depends: 4.13, 4.15, 4.16_
  - _Implements: REQ-21.1, REQ-21.2, REQ-21.3, REQ-21.4, REQ-21.5_

## Phase 6: Final Checkpoint

- [~] 6.1 Verify complete acceptance and release evidence
  - Para cada criterio, registrar comportamento implementado, arquivos alterados, teste que o cobre, comando executado, resultado e qualquer lacuna; executar suites completas, build/typecheck/lint/vet/race, migracoes PostgreSQL 18 e validacao dos tres documentos.
  - Confirmar que todos os DES foram entregues, que nenhum modulo fora do escopo entrou e que os contratos web/backend coincidem com OpenAPI.
  - Verificar gate de producao: HTTPS, segredos, canal habilitado, modelos aprovados, consentimento de numeros de teste e smoke oficial de aceite/entrega/confirmacao/cancelamento; aprovar retencao de dados e demonstrar restauracao com workers pausados e conciliacao antes de despachar.
  - Se credenciais, aprovacao externa ou evidencia de smoke/restauracao estiverem ausentes, registrar o bloqueio e nao declarar prontidao de producao nem marcar este checkpoint como concluido; nao substituir smoke real por fixture.
  - _Depends: 4.17, 5.1, 5.2, 5.3, 5.4, 5.5, 5.6, 5.7, 5.8, 5.9, 5.10, 5.11, 5.12, 5.13, 5.14, 5.15, 5.16, 5.17, 5.18, 5.19, 5.20, 5.21, 5.22, 5.23, 5.24, 5.25, 5.26_
  - _Implements: All requirements_
