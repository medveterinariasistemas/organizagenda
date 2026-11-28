# Ganiza MVP: evidencia de aceite

## Decisao de liberacao

**100 de 101 tarefas concluidas. A tarefa6.1 permanece aberta.**
O comportamento local foi verificado, mas este documento **nao autoriza
producao nem envio oficial de WhatsApp**. Os bloqueios externos abaixo sao
obrigatorios, nao substituiveis por fixtures, respostas simuladas ou backup local.
O registro autoritativo e [tasks.md](../.specs/changes/organizagenda-mvp/tasks.md).

Nao foi inicializado repositorio Git, criado commit ou enviado dado privado
para servicos externos. Nenhum envio real para a Meta foi realizado.

## Comandos e resultados

Execucao completa, no diretorio raiz, com um provedor Compose ja disponivel:

```sh
PODMAN_COMPOSE_PROVIDER='<caminho do provedor Compose instalado>' \
  python3 -B scripts/ci.py --engine podman --tunnel
sds validate spec organizagenda-mvp
```

O provedor desta execucao foi instalado somente em ambiente temporario da
sessao apos falha explicita de dependencia; nao em configuracao compartilhada.
O pipeline cria projetos novos, credenciais privadas, portas e volumes proprios.
Nao descobre nem reutiliza banco de desenvolvimento. Todas as suites abaixo
integram esse comando completo:

| Chave | Comando interno efetivamente executado | Resultado |
|---|---|---|
| S | `sh scripts/verify.sh static` | PASS: formatacao, shell,9 testes Python, OpenAPI, vet, builds Go, TypeScript/lint,280 testes web em12 arquivos e build Vite |
| D | `sh scripts/verify.sh database` | PASS: todos os pacotes Go, `-p 2 -race -count=1`, PostgreSQL18 real, migracoes e permissoes |
| B | `sh scripts/verify.sh browser` | PASS:42 casos Chromium em11 suites,360/768/1280px, API e PostgreSQL reais |
| I | Compose build dos perfis `runtime` e `tools` | PASS: imagens API, worker, web, migrate e admin construidas |
| R | Gate `scripts/deployment.py` do comando completo | PASS: HTTPS, migracao repetida, persistencia apos reinicio e restore em projeto separado, sessao/papeis e ownership duravel pausado |
| V | `sds validate spec organizagenda-mvp` | PASS: lane full, rastreabilidade completa dos tres documentos |
| C | Comparacao de inventario entre OpenAPI validado e registros Go | PASS:61 pares metodo/caminho exatos, sem operacoes ausentes ou nao documentadas |

O comando completo terminou com exit0. Projetos descartaveis:
`organizagenda_9e82393067eb` (database/browser/build),
`organizagenda_e11decfe0e9b` (runtime HTTPS) e
`organizagenda_5e949fba0496` (restore separado).
O lifecycle confirmou remocao de containers, volumes, redes, tags de imagens,
credenciais temporarias e tunnels proprios. O banco preexistente
`organizagenda_a200258a9971_postgres` permaneceu running/healthy.
A matriz abaixo contem os128 criterios distintos, sem omissoes ou duplicatas;
os links relativos e a contagem100 concluidas/1 aberta foram verificados.

O inventario C compara operacoes de `/api/v1`, nao as sondas de infraestrutura
`/health`. Os testes de contratos web verificam payloads completos, guardas de
escopo, inteiros/instantes, erros e estados; os testes de API e os navegadores
exercitam esses contratos contra o backend real. Nao se alega geracao automatica
de clientes ou validacao runtime de cada resposta contra JSON Schema.

## Como ler a matriz

Cada criterio aprovado tem uma linha com comportamento e evidencia especifica.
Os arquivos de implementacao e teste indicados no cabecalho de cada grupo sao
os arquivos entregues/alterados daquele comportamento; o teste na linha pertence
a esses caminhos. D/B/S remetem aos comandos e resultados acima.
**PASS local** significa que a verificacao automatizada passou; para comunicacao
nao significa que canal/modelos foram aprovados ou houve entrega oficial.
Os bloqueios P1-P3 continuam aplicaveis a todos os fluxos de comunicacao.

### REQ-1: acesso

Implementacao: [sessions.go](../backend/internal/identity/sessions.go),
[App.tsx](../web/src/App.tsx), [auth.tsx](../web/src/auth.tsx).
Testes: [sessions_test.go](../backend/internal/identity/sessions_test.go),
[foundation.spec.ts](../tests/e2e/foundation.spec.ts),
[authentication.spec.ts](../tests/e2e/authentication.spec.ts),
[identity.spec.ts](../tests/e2e/identity.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-1.1 | Raiz apresenta login real sem landing; foundation | B/PASS local | Nenhuma local |
| REQ-1.2 | Credenciais ativas abrem contexto autorizado; identity | D+B/PASS local | Nenhuma local |
| REQ-1.3 | Inexistente, senha errada e inativa recebem mesmo401/erro; authentication | D+B/PASS local | Nenhuma local |
| REQ-1.4 | Deep links anonimos nao consultam dados operacionais; authentication | D+B/PASS local | Nenhuma local |
| REQ-1.5 | Ausencia de cadastro publico e comandos404; authentication/foundation | B/PASS local | Nenhuma local |
| REQ-1.6 | Logout revoga cookie, historico/reload/nova aba nao restauram acesso; identity | D+B/PASS local | Nenhuma local |

### REQ-2: administracao

Implementacao: [administration.go](../backend/internal/identity/administration.go),
[business.go](../backend/internal/business/business.go),
[Administration.tsx](../web/src/administration/Administration.tsx).
Testes: [accounts_test.go](../backend/internal/identity/accounts_test.go),
[business_test.go](../backend/internal/business/business_test.go),
[identity.spec.ts](../tests/e2e/identity.spec.ts),
[administration.test.tsx](../web/test/administration.test.tsx).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-2.1 | Criar negocio com nome/fuso IANA; business/identity | D+B/PASS local | Nenhuma local |
| REQ-2.2 | Criar conta com identificador unico e papel; accounts/identity | D+B/PASS local | Nenhuma local |
| REQ-2.3 | Vinculo owner concede responsabilidade; business | D/PASS local | Nenhuma local |
| REQ-2.4 | Vinculo organizer concede operacao do negocio; business/identity | D+B/PASS local | Nenhuma local |
| REQ-2.5 | Remocao do vinculo nega proxima requisicao; business/identity | D+B/PASS local | Nenhuma local |
| REQ-2.6 | Desativacao revoga sessoes existentes; accounts/identity | D+B/PASS local | Nenhuma local |
| REQ-2.7 | Nao administradora nao provisiona nem vincula; business/identity | D+B/PASS local | Nenhuma local |
| REQ-2.8 | Login duplicado/campos ausentes geram validacao visivel; accounts/administration | D+S/PASS local | Nenhuma local |

### REQ-3: isolamento

Implementacao: [api.go](../backend/internal/api/api.go),
[business.go](../backend/internal/business/business.go), [App.tsx](../web/src/App.tsx).
Testes: [isolation_test.go](../backend/internal/api/isolation_test.go),
[auth.test.tsx](../web/test/auth.test.tsx), suites B de todos os negocios.

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-3.1 | Responsavel so opera negocios vinculados; matriz44 rotas | D/PASS local | Nenhuma local |
| REQ-3.2 | Seletor da organizadora lista somente vinculos atuais; business/identity | D+B/PASS local | Nenhuma local |
| REQ-3.3 | Identidade do negocio nas10 telas protegidas; auth e suites operacionais | S+B/PASS local | Nenhuma local |
| REQ-3.4 |44 rotas negam negocio alheio sem mutar nenhuma tabela; isolation | D/PASS local | Nenhuma local |
| REQ-3.5 | Administradora sem vinculo nao recebe acesso operacional; isolation | D/PASS local | Nenhuma local |
| REQ-3.6 | IDs cruzados em rota/query/comando rejeitados; isolation | D/PASS local | Nenhuma local |

### REQ-4: profissionais

Implementacao: [professionals.go](../backend/internal/catalog/professionals.go),
[Catalog.tsx](../web/src/catalog/Catalog.tsx).
Testes: [professionals_test.go](../backend/internal/catalog/professionals_test.go),
[catalog_invariants_test.go](../backend/internal/scheduling/catalog_invariants_test.go),
[catalog.spec.ts](../tests/e2e/catalog.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-4.1 | Criar profissional nao cria conta/sessao; invariants | D/PASS local | Nenhuma local |
| REQ-4.2 | Renomear atualiza identificacao de novas reservas; invariants | D+B/PASS local | Nenhuma local |
| REQ-4.3 | Responsavel associada a conta existente pode atender sem outro login; invariants | D/PASS local | Nenhuma local |
| REQ-4.4 | Inativa some da selecao sem apagar reservas/historico; invariants | D/PASS local | Nenhuma local |
| REQ-4.5 | Nomes ausentes/brancos rejeitados sem alterar catalogo; professionals/catalog | D+B/PASS local | Nenhuma local |

### REQ-5: servicos

Implementacao: [services.go](../backend/internal/catalog/services.go),
[appointments.go](../backend/internal/scheduling/appointments.go), [Catalog.tsx](../web/src/catalog/Catalog.tsx).
Testes: [services_test.go](../backend/internal/catalog/services_test.go),
[catalog_invariants_test.go](../backend/internal/scheduling/catalog_invariants_test.go),
[catalog.test.tsx](../web/test/catalog.test.tsx), [catalog.spec.ts](../tests/e2e/catalog.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-5.1 | Nome/duracao positiva inteira criam servico no negocio; services/catalog | D+B/PASS local | Nenhuma local |
| REQ-5.2 | Ausente/zero/negativa/fracionaria/int32 invalida nao salva; services/catalog | D+S+B/PASS local | Nenhuma local |
| REQ-5.3 | Novo nome e60min usados apenas em reservas posteriores; invariants | D/PASS local | Nenhuma local |
| REQ-5.4 | Reserva anterior conserva30min e snapshots; invariants | D/PASS local | Nenhuma local |
| REQ-5.5 | Servico inativo nao aceita reserva nova, consumo permanece; invariants | D/PASS local | Nenhuma local |

### REQ-6: disponibilidade

Implementacao: [weekly.go](../backend/internal/scheduling/weekly.go),
[blocks.go](../backend/internal/scheduling/blocks.go),
[availability.go](../backend/internal/scheduling/availability.go),
[Availability.tsx](../web/src/availability/Availability.tsx).
Testes: [weekly_test.go](../backend/internal/scheduling/weekly_test.go),
[blocks_test.go](../backend/internal/scheduling/blocks_test.go),
[availability_test.go](../backend/internal/scheduling/availability_test.go),
[weekly_concurrency_test.go](../backend/internal/scheduling/weekly_concurrency_test.go),
[availability.spec.ts](../tests/e2e/availability.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-6.1 | Semana segue fuso do negocio inclusive DST; weekly | D+B/PASS local | Nenhuma local |
| REQ-6.2 | Bloqueio datado impede sobreposicao; blocks | D+B/PASS local | Nenhuma local |
| REQ-6.3 | Primeiro/ultimo horario comportam30/90min sem conflitos; availability | D/PASS local | Nenhuma local |
| REQ-6.4 | Fim igual/anterior rejeitado na criacao/edicao sem mutacao; blocks/weekly | D+B/PASS local | Nenhuma local |
| REQ-6.5 | Conflitos agendados/confirmados identificados e estado preservado apos locks; weekly concurrency/availability | D+B/PASS local | Nenhuma local |

### REQ-7: agenda

Implementacao: [appointments.go](../backend/internal/scheduling/appointments.go),
[outcomes.go](../backend/internal/scheduling/outcomes.go),
[Agenda.tsx](../web/src/agenda/Agenda.tsx),
[AppointmentEditor.tsx](../web/src/agenda/AppointmentEditor.tsx).
Testes: [appointments_test.go](../backend/internal/scheduling/appointments_test.go),
[outcomes_test.go](../backend/internal/scheduling/outcomes_test.go),
[reminder_semantics_test.go](../backend/internal/messaging/reminder_semantics_test.go),
[agenda.spec.ts](../tests/e2e/agenda.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-7.1 | Data exibe cliente/profissional/servico/inicio/fim/status; agenda | B/PASS local | Nenhuma local |
| REQ-7.2 | Filtro de profissional inclui historico inativo; agenda | B/PASS local | Nenhuma local |
| REQ-7.3 | POST exato tem um cliente/profissional/servico/inicio e30min; agenda/appointments | D+B/PASS local | Nenhuma local |
| REQ-7.4 | Edicao valida todos os campos e conserva estado apos erro; appointments/agenda | D+B/PASS local | Nenhuma local |
| REQ-7.5 | Cancelada/version2 permanece consultavel e igual ao retorno; outcomes | D/PASS local | Nenhuma local |
| REQ-7.6 | Cancelamento libera apenas reserva, preserva bloqueios; outcomes/agenda | D+B/PASS local | Nenhuma local |
| REQ-7.7 | Dispositivo Tokyo nao altera Sao Paulo/Lisbon; agenda | B/PASS local | Nenhuma local |
| REQ-7.8 | Edicao volta a scheduled, incrementa revisao/invalida token anterior; reminder semantics/agenda | D+B/PASS local | Nenhuma local |

### REQ-8: consistencia

Mesma implementacao/testes REQ-7, mais
[persistence_test.go](../backend/internal/scheduling/persistence_test.go),
[agenda.test.tsx](../web/test/agenda.test.tsx).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-8.1 | Sobreposicao agendado/confirmado gera conflito visivel; appointments/agenda | D+B/PASS local | Nenhuma local |
| REQ-8.2 | Fora da semana/bloqueio rejeita reserva; appointments | D/PASS local | Nenhuma local |
| REQ-8.3 | Oito transacoes concorrentes persistem exatamente uma reserva; appointments | D/PASS local | Nenhuma local |
| REQ-8.4 | Intervalos adjacentes aceitos; persistence/appointments | D/PASS local | Nenhuma local |
| REQ-8.5 | Campos obrigatorios recebem erros especificos; appointments/agenda | D+S+B/PASS local | Nenhuma local |
| REQ-8.6 | Versao obsoleta exige revisar, conserva reserva completa; appointments/agenda | D+B/PASS local | Nenhuma local |

### REQ-9: clientes

Implementacao: [clients.go](../backend/internal/crm/clients.go),
[consents.go](../backend/internal/messaging/consents.go),
[Clients.tsx](../web/src/clients/Clients.tsx).
Testes: [clients_test.go](../backend/internal/crm/clients_test.go),
[consents_test.go](../backend/internal/messaging/consents_test.go),
[reminder_semantics_test.go](../backend/internal/messaging/reminder_semantics_test.go),
[clients.spec.ts](../tests/e2e/clients.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-9.1 | Criar cliente nao altera contagem de contas; parent do browser clients | D+B/PASS local | Nenhuma local |
| REQ-9.2 | Formato local invalido e pais/numero invalido422 conservam entrada; clients | D+B/PASS local | Nenhuma local |
| REQ-9.3 | Cliente sem telefone recebe reserva manual, lembrete antigo faz zero POST; reminder semantics | D/PASS local | P1 para envio real |
| REQ-9.4 | Busca nome/telefone nao encontra cliente de outro negocio; clients | B/PASS local | Nenhuma local |
| REQ-9.5 | Novo destino e retorno a antigo exigem consentimento novo; consents/clients | D+B/PASS local | P2 |

### REQ-10: atendimento

Implementacao: [outcomes.go](../backend/internal/scheduling/outcomes.go),
[queries.go](../backend/internal/scheduling/queries.go).
Testes: [outcomes_test.go](../backend/internal/scheduling/outcomes_test.go),
[consumption_atomicity_test.go](../backend/internal/scheduling/consumption_atomicity_test.go),
[queries_test.go](../backend/internal/scheduling/queries_test.go),
[clients.spec.ts](../tests/e2e/clients.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-10.1 | Concluir depois do inicio registra snapshot unico com ocorrencia do atendimento; outcomes | D/PASS local | Nenhuma local |
| REQ-10.2 | Nao compareceu depois do inicio nao gera consumo; outcomes | D/PASS local | Nenhuma local |
| REQ-10.3 | Antes e exatamente no inicio nao conclui nem registra falta; outcomes | D/PASS local | Nenhuma local |
| REQ-10.4 | Historico populado em ordem reversa com servico/data/profissional; queries/clients | D+B/PASS local | Nenhuma local |
| REQ-10.5 | Somente completed participa do consumo; outcomes/consumption atomicity | D/PASS local | Nenhuma local |
| REQ-10.6 | Toda transicao comum/WhatsApp preserva estados terminais; outcomes/replies | D/PASS local | Nenhuma local |

### REQ-11: CRM

Implementacao: [segments.go](../backend/internal/crm/segments.go),
[indicators.go](../backend/internal/crm/indicators.go), [CRM.tsx](../web/src/crm/CRM.tsx).
Testes: [segments_test.go](../backend/internal/scheduling/segments_test.go),
[indicators_test.go](../backend/internal/scheduling/indicators_test.go),
[crm.spec.ts](../tests/e2e/crm.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-11.1 | Ultima visita ou sem historico explicitos; segments/crm | D+B/PASS local | Nenhuma local |
| REQ-11.2 | Filtro por servico considera consumo concluido; segments/crm | D+B/PASS local | Nenhuma local |
| REQ-11.3 | Inatividade positiva usa ultima ocorrencia, combinavel com servico; segments/crm | D+B/PASS local | Nenhuma local |
| REQ-11.4 | Cinco estados exatos por inicio no periodo local, inicio inclusivo/fim exclusivo; indicators/crm | D+B/PASS local | Nenhuma local |
| REQ-11.5 | Contagem concluida por servico coincide em HTTP/UI; indicators/crm | D+B/PASS local | Nenhuma local |
| REQ-11.6 | Sem atendimento separado de inatividade; segments/crm | D+B/PASS local | Nenhuma local |

### REQ-12: canal e modelos

Implementacao: [channels.go](../backend/internal/messaging/channels.go),
[templates.go](../backend/internal/messaging/templates.go),
[graph.go](../backend/internal/messaging/graph.go), [WhatsApp.tsx](../web/src/messaging/WhatsApp.tsx).
Testes: [channels_test.go](../backend/internal/messaging/channels_test.go),
[provider_contracts_test.go](../backend/internal/messaging/provider_contracts_test.go),
[campaigns.spec.ts](../tests/e2e/campaigns.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-12.1 | Consulta identidade verificada e estado do canal sintetico; campaigns/messaging | D+B/PASS local | P1 |
| REQ-12.2 | Lista somente modelo revisado por finalidade/idioma/categoria; channels/campaigns | D+B/PASS local | P1 |
| REQ-12.3 | Offline/modelo revogado impede POST com motivo consultavel; channels/submission | D/PASS local | P1 |
| REQ-12.4 | Alteracoes de aprovacao/conteudo/canal reavaliadas no envio; channels/submission | D/PASS local | P1 |
| REQ-12.5 | Campos diagnosis/procedure/variables rejeitados400, bind clinico nao envia; campaigns/provider contracts | D+B/PASS local | Nenhuma local |

### REQ-13: consentimento

Implementacao: [consents.go](../backend/internal/messaging/consents.go),
[Clients.tsx](../web/src/clients/Clients.tsx).
Testes: [consents_test.go](../backend/internal/messaging/consents_test.go),
[submission_test.go](../backend/internal/messaging/submission_test.go),
[clients.spec.ts](../tests/e2e/clients.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-13.1 | Evidencia exige cliente/negocio/destino/finalidade/fonte/data; consents | D/PASS local | P2 |
| REQ-13.2 | Grants independentes campanha/lembrete; consents/clients | D+B/PASS local | P2 |
| REQ-13.3 | Ausente/revogado bloqueia efeito externo; submission | D/PASS local | P2 |
| REQ-13.4 | Retirada invalida inclusive trabalho preparado; submission | D/PASS local | P2 |
| REQ-13.5 | Historico completo/imutavel paginado, estado por finalidade; consents/clients | D+B/PASS local | P2 |
| REQ-13.6 | Permissao nao migra entre cliente/negocio/destino/finalidade; consents/submission | D/PASS local | P2 |

### REQ-14: campanha

Implementacao: [campaigns.go](../backend/internal/messaging/campaigns.go),
[campaign_scanner.go](../backend/internal/messaging/campaign_scanner.go),
[Campaigns.tsx](../web/src/messaging/Campaigns.tsx).
Testes: [campaigns_test.go](../backend/internal/messaging/campaigns_test.go),
[submission_test.go](../backend/internal/messaging/submission_test.go),
[campaigns.spec.ts](../tests/e2e/campaigns.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-14.1 | Publico/modelo/data futura exigem revisao/confirmacao explicita; campaigns | D+B/PASS local | P1-P2 |
| REQ-14.2 | Preview exato3 encontrados/1 elegivel/2 motivos e fuso; campaigns | B/PASS local | P1-P2 |
| REQ-14.3 | Na hora, revalida publico e elegibilidade atuais; campaigns/submission | D/PASS local | P1-P2 |
| REQ-14.4 | Cancelar para nao submetidas, nao desfaz aceite; campaigns/submission | D+B/PASS local | P1-P2 |
| REQ-14.5 | Publico vazio/modelo invalido/data nao futura rejeitados; campaigns | D+S+B/PASS local | Nenhuma local |

### REQ-15: reativacao

Implementacao: [reactivation.go](../backend/internal/messaging/reactivation.go),
[Reactivation.tsx](../web/src/messaging/Reactivation.tsx).
Testes: [reactivation_test.go](../backend/internal/messaging/reactivation_test.go),
[reactivation.spec.ts](../tests/e2e/reactivation.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-15.1 | Dias inteiros positivos/modelo aprovados, sem padrao implicito; reactivation | D+B/PASS local | P1-P2 |
| REQ-15.2 | Limite exato de dias desde atendimento seleciona elegivel; reactivation | D/PASS local | P1-P2 |
| REQ-15.3 | Sem atendimento nao entra no scanner; reactivation | D/PASS local | Nenhuma local |
| REQ-15.4 | Mesmo apos mudanca de configuracao/modelo ciclo antigo tem exatamente um aceite; reactivation | D/PASS local | P1-P2 |
| REQ-15.5 | Novo atendimento inicia ciclo novo com zero aceite herdado; reactivation | D/PASS local | P1-P2 |
| REQ-15.6 | Desativar invalida scanner/efeito futuro; reactivation | D+B/PASS local | Nenhuma local |
| REQ-15.7 | Frequencia adia avaliacao ate168h sem consumir ciclo; reactivation/frequency | D/PASS local | Nenhuma local |

### REQ-16: gate de envio

Implementacao: [dispatch.go](../backend/internal/messaging/dispatch.go),
[submission.go](../backend/internal/messaging/submission.go),
[reconciliation.go](../backend/internal/messaging/reconciliation.go).
Testes: [frequency_test.go](../backend/internal/messaging/frequency_test.go),
[submission_test.go](../backend/internal/messaging/submission_test.go),
[restart_test.go](../backend/internal/messaging/restart_test.go),
[mutation_races_test.go](../backend/internal/messaging/mutation_races_test.go).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-16.1 | Bloqueia168h menos1us, libera igualdade exata; frequency | D/PASS local | P1-P2 |
| REQ-16.2 | Campanha e reativacao compartilham contador cliente/negocio; frequency | D/PASS local | Nenhuma local |
| REQ-16.3 | Concorrencia gera um POST/aceite; clientes distintos de mesmo telefone independentes; frequency | D/PASS local | Nenhuma local |
| REQ-16.4 | Todos os gates relidos entre preparar e POST, inclusive revogacao concorrente; submission/mutation races | D/PASS local | P1-P2 |
| REQ-16.5 | Unknown nao repete apos8dias/lease/reinicio/crash, uma tentativa/POST; submission/restart | D/PASS local | P1 para conciliacao oficial |
| REQ-16.6 | Lembrete nao consome frequencia marketing; frequency | D/PASS local | Nenhuma local |
| REQ-16.7 | Campanha pontual excluida registra motivo e nao reagenda; frequency/campaigns | D/PASS local | Nenhuma local |

### REQ-17: lembretes

Implementacao: [reminders.go](../backend/internal/messaging/reminders.go),
[reminders.go](../backend/internal/scheduling/reminders.go),
[WhatsApp.tsx](../web/src/messaging/WhatsApp.tsx), [Messages.tsx](../web/src/messaging/Messages.tsx).
Testes: [reminders_test.go](../backend/internal/messaging/reminders_test.go),
[reminder_semantics_test.go](../backend/internal/messaging/reminder_semantics_test.go),
[messaging.spec.ts](../tests/e2e/messaging.spec.ts),
[communications.spec.ts](../tests/e2e/communications.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-17.1 | Somente owner configura minutos inteiros positivos/modelo, sem padrao; reminders/messaging | D+B/PASS local | P1-P2 |
| REQ-17.2 | Um lembrete/revisao, identidade/data/hora/botoes conferidos; reminders | D/PASS local | P1-P2 |
| REQ-17.3 | Reserva tardia gera exatamente um skipped, zero tentativas; reminders | D/PASS local | Nenhuma local |
| REQ-17.4 | Estados terminais suprimem preparacao/envio; reminder semantics | D/PASS local | Nenhuma local |
| REQ-17.5 | Replanejar nao duplica; nova revisao invalida anterior; reminders | D/PASS local | Nenhuma local |
| REQ-17.6 | Data/estado/destino/consentimento/canal/modelo relidos no gate; reminder semantics/submission | D/PASS local | P1-P2 |
| REQ-17.7 | Estados consultaveis por reserva/revisao, aceite diferente de entrega; communications | D+B/PASS local | P1 |

### REQ-18: respostas

Implementacao: [webhooks.go](../backend/internal/messaging/webhooks.go),
[reply_tokens.go](../backend/internal/messaging/reply_tokens.go),
[replies.go](../backend/internal/messaging/replies.go).
Testes: [webhooks_test.go](../backend/internal/messaging/webhooks_test.go),
[replies_test.go](../backend/internal/messaging/replies_test.go),
[reply_races_test.go](../backend/internal/messaging/reply_races_test.go).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-18.1 | Confirmacao recebida antes do inicio muda para confirmed; replies | D/PASS local | P1-P2 |
| REQ-18.2 | Mesmo lembrete confirma/depois cancela, libera intervalo; replies | D/PASS local | P1-P2 |
| REQ-18.3 | Chegada exata ou1us depois nao altera versao/revisao/auditoria; replies | D/PASS local | P1 |
| REQ-18.4 | Revisao/destino anterior nao altera reserva atual; replies | D/PASS local | Nenhuma local |
| REQ-18.5 | Concluida/cancelada/falta nao reabrem; replies | D/PASS local | Nenhuma local |
| REQ-18.6 | Redelivery conserva primeiro receipt/job/resultado; replies/webhooks | D/PASS local | P1 |
| REQ-18.7 | Token/canal/remetente/contexto incorretos nao associam/divulgam; replies | D/PASS local | P1 |
| REQ-18.8 | Texto livre nao confirma/cancela/reagenda; replies/webhooks | D/PASS local | Nenhuma local |
| REQ-18.9 | Reconfirmar preserva confirmed, sequencia completa gera so dois audits; replies | D/PASS local | Nenhuma local |

### REQ-19: historico de comunicacao

Implementacao: [history.go](../backend/internal/messaging/history.go),
[reconciliation.go](../backend/internal/messaging/reconciliation.go),
[Messages.tsx](../web/src/messaging/Messages.tsx).
Testes: [history_test.go](../backend/internal/messaging/history_test.go),
[reconciliation_test.go](../backend/internal/messaging/reconciliation_test.go),
[messages.test.tsx](../web/test/messages.test.tsx),
[communications.spec.ts](../tests/e2e/communications.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-19.1 | Campos negocio/cliente/finalidade/destino/modelo/tempo/resultado conferidos; communications | D+B/PASS local | P1 |
| REQ-19.2 | Rejeicao guarda motivo, nunca evidencia entrega; history/submission/messages | D+S/PASS local | P1 |
| REQ-19.3 | Unknown exibe aguardando conciliacao, nao sucesso/falha definitiva; communications | B/PASS local | P1 |
| REQ-19.4 | Receipts assinados duplicados/fora de ordem atualizam mesma mensagem; reconciliation. Refresh UI sem duplicar; messages | D+S/PASS local | P1; browser usa historico sintetico somente leitura |
| REQ-19.5 | Exclusao consultavel sem tentativa; reminders/history/communications | D+B/PASS local | Nenhuma local |
| REQ-19.6 | Aceite sem entrega e entrega comprovada sao distintos; communications | B/PASS local | P1 |

### REQ-20: feedback e auditoria

Implementacao: [store/](../backend/internal/store/),
[AppointmentEditor.tsx](../web/src/agenda/AppointmentEditor.tsx),
[Catalog.tsx](../web/src/catalog/Catalog.tsx), servicos transacionais citados acima.
Testes: [store_test.go](../backend/internal/store/store_test.go),
[business_test.go](../backend/internal/business/business_test.go),
[queries_test.go](../backend/internal/scheduling/queries_test.go),
[consumption_atomicity_test.go](../backend/internal/scheduling/consumption_atomicity_test.go),
[consents_test.go](../backend/internal/messaging/consents_test.go),
[catalog.spec.ts](../tests/e2e/catalog.spec.ts), [agenda.spec.ts](../tests/e2e/agenda.spec.ts).

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-20.1 |422/transport interrompido/resultado perdido nao mostram sucesso; catalog/agenda | B/PASS local | Nenhuma local |
| REQ-20.2 | Erros de campo mantem entrada nao secreta; senha limpa em login; catalog/clients/authentication | B/PASS local | Nenhuma local |
| REQ-20.3 | Ator/origem/negocio/recurso/acao/data completos; falha audit reverte consumo/consentimento/configuracao/resposta | D/PASS local | P3 para retencao |
| REQ-20.4 | Historico paginado autorizado com origem/ator/tempo/versoes; queries/agenda | D+B/PASS local | P3 |
| REQ-20.5 | Seis eventos exatos de vinculo, ator admin; falha audit nao cria membership; business/accounts | D/PASS local | P3 |

### REQ-21: interface

Implementacao: [styles.css](../web/src/styles.css),
[form.tsx](../web/src/components/form.tsx), [feedback.tsx](../web/src/components/feedback.tsx),
[Agenda.tsx](../web/src/agenda/Agenda.tsx).
Testes: [foundation.spec.ts](../tests/e2e/foundation.spec.ts),
[agenda.spec.ts](../tests/e2e/agenda.spec.ts),
[clients.spec.ts](../tests/e2e/clients.spec.ts),
[communications.spec.ts](../tests/e2e/communications.spec.ts), demais suites B/S.

| Criterio | Comportamento e teste | Comando/resultado | Lacuna |
|---|---|---|---|
| REQ-21.1 | Computed styles branco e#4a5d23; botao contraste>=4.5:1; foundation | B/PASS local | Nao e auditoria integral WCAG |
| REQ-21.2 |360/768/1280, teclado/foco3px,44px targets, hit-test e nao sobreposicao login/data/filtro/criar; edicao/busca/status nas suites | S+B/PASS local | Sem teste nativo Flutter neste MVP |
| REQ-21.3 | Negocio/data/status textuais, nao so cores; agenda e suites operacionais | B/PASS local | Nenhuma local |
| REQ-21.4 | Agenda vazia explicita e data selecionada preservada no controle rotulado; agenda | B/PASS local | Nenhuma local |
| REQ-21.5 | Requisicao retida mostra aria-busy/pendente e nenhum sucesso antecipado; agenda/componentes | S+B/PASS local | Nenhuma local |

## Entrega dos desenhos

| Desenho | Superficies entregues e verificadas |
|---|---|
| DES-1 | [backend/](../backend/), [web/](../web/), [contracts/](../contracts/), [deploy/](./); monolito Go, proxy, PostgreSQL, processos API/worker |
| DES-2 | Identidade, bootstrap/troca inicial, sessoes/CSRF, admin e vinculos atuais; REQ1-3 |
| DES-3 | Catalogo sem contas novas, duracao/snapshots; REQ4-5 |
| DES-4 | Agenda, locks/exclusion constraints, disponibilidade/resultados; REQ6-8/10 |
| DES-5 | Clientes, consumo, segmentos e indicadores; REQ9-11 |
| DES-6 | Adaptador oficial, segredos privados, canal/modelos; REQ12; P1 pendente |
| DES-7 | Evidencia por finalidade/destino, revogacao transacional; REQ13; P2/P3 pendentes |
| DES-8 | Campanhas, scanner de reativacao, ciclos; REQ14-15 |
| DES-9 | Outbox/gate, capacidade unica, unknown/conciliacao, frequencia; REQ16/19 |
| DES-10 | Planejamento unico por revisao, revalidacao antes do POST; REQ17 |
| DES-11 | Inbox autenticada, tokens, receipts e idempotencia; REQ18 |
| DES-12 |61 operacoes OpenAPI/Go, guardas web, erros, idempotencia, auditoria; REQ20 |
| DES-13 | Branco/musgo, contexto isolado, responsividade/foco; REQ21 |

Nao entraram landing page, cadastro publico, login de profissionais/clientes,
autoagendamento, pagamentos, prontuario, email, interpretacao de texto livre
ou app Flutter. O contrato HTTP deixa o futuro mobile independente da UI web,
sem afirmar que o aplicativo nativo ja foi entregue.

## Bloqueios obrigatorios de producao

| ID | Evidencia ausente | Responsavel/acao necessaria |
|---|---|---|
| P1 | Canal oficial habilitado, identidade revisada, modelos reais aprovados e smoke real com aceite/entrega/confirmacao/cancelamento | Administradora/proprietaria configura segredos somente por canal privado, habilita conta e modelos, autoriza explicitamente a execucao. Operador/revisor registram IDs/horarios/resultados sem publicar dados pessoais ou tokens. |
| P2 | Numeros de teste reais com consentimento especifico de campanha/lembrete e autorizacao do ensaio | Responsavel registra fonte, data, destino e finalidade antes de qualquer envio. Nao inferir permissao a partir de fixtures ou deste pedido de desenvolvimento. |
| P3 | Politica de retencao aprovada e aceite operacional de recuperacao/RPO/RTO | Responsavel aprova retencao por categoria e recuperacao no ambiente alvo; demonstra restore com workers pausados e conciliacao antes de liberar dispatch. Restore local isolado e evidencia tecnica, nao assinatura de producao. |

Para encerrar6.1: anexar evidencia privada revisada de P1-P3, confirmar HTTPS e
segredos do ambiente real, repetir verificacoes afetadas e somente entao marcar
o checkpoint concluido. Nunca inserir credenciais, numeros pessoais ou payloads
de mensagens neste relatorio, logs publicos ou controle de versao.

## Limites e rastreabilidade da execucao

- O browser de comunicacoes consulta15 mensagens/12 tentativas sinteticas e nao
  processa webhooks durante a navegacao. A reconciliacao assinada real usa
  PostgreSQL nos testes D; a atualizacao visual usa S. Essas camadas nao sao
  apresentadas como um unico ensaio end-to-end do provedor.
- Testes incluem rejeicao deliberada, revogacao de permissoes de audit e
  cancelamento de requests. Logs ERROR desses cenarios nao sao sucesso
  operacional; os asserts de resposta/rollback determinam o resultado.
- Novos ajustes finais foram testes e documentacao, sem alteracao de
  comportamento de producao/contratos/arquitetura. Nao houve necessidade de
  amendment fora do escopo de aceite aprovado.
- A verificacao usa recursos descartaveis proprios. O banco e o tunnel de
  desenvolvimento preexistentes nao fazem parte deste ensaio.

Procedimentos reproduziveis: [RUNBOOKS.md](RUNBOOKS.md),
[README dos browsers](../tests/e2e/README.md) e
[scripts/ci.py](../scripts/ci.py).
