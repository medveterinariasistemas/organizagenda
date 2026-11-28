# Design Document

## Overview

O OrganizaGenda sera um monolito modular em Go com API HTTP versionada, PostgreSQL e web responsiva em React com TypeScript. API e worker compartilham regras de dominio e banco, mas executam em processos separados. A escolha de React para web e uma proposta tecnica desta fase, nao uma decisao previamente expressa pela usuaria; o aplicativo Flutter permanece futuro e consumira a mesma API.

O desenho prioriza isolamento por negocio, consistencia transacional da agenda, consentimento por finalidade e comunicacao oficial rastreavel. Filas persistentes no PostgreSQL evitam introduzir Redis, broker ou microsservicos no MVP. A integracao direta com a WhatsApp Cloud API fica atras de uma interface pequena, sem SDK nao oficial nem automacao de navegador.

Este documento traduz os requisitos aprovados em arquitetura e contratos. Nao inicia implementacao nem decompoe tarefas. Credenciais externas, ativacao do canal, aprovacao de modelos e configuracoes de producao sao dependencias de implantacao, nao resultados simulados.

### Change Type

new-feature

### Design Goals

1. Preservar todos os criterios aprovados sem ampliar o produto para pagamentos, prontuario ou autoagendamento.
2. Impedir conflitos de agenda mesmo com requisicoes simultaneas.
3. Negar acesso fora dos vinculos atuais e evitar referencias cruzadas entre negocios.
4. Separar intencao de envio, aceite do canal e confirmacao de entrega.
5. Escalar horizontalmente API e workers sem depender de memoria local para sessao, fila, limites ou idempotencia.
6. Manter a experiencia web simples e um contrato independente da interface para o Flutter futuro.

### References

- [Requisitos aprovados](./requirements.md): REQ-1 a REQ-21.
- [PostgreSQL: ranges e exclusion constraints](https://www.postgresql.org/docs/18/rangetypes.html).
- [PostgreSQL: bloqueios e SKIP LOCKED](https://www.postgresql.org/docs/18/sql-select.html).
- [React: aplicativo com Vite e TypeScript](https://react.dev/learn/build-a-react-app-from-scratch).
- [Meta: exemplos oficiais da WhatsApp Cloud API](https://github.com/fbsamples/whatsapp-api-examples), incluindo validacao de assinatura e mensagens de modelo.
- [Meta: documentacao da Cloud API](https://developers.facebook.com/docs/whatsapp/cloud-api/).

## System Architecture

### DES-1: Plataforma e limites de execucao

Um repositorio contem `backend/`, `web/`, `contracts/` e `deploy/`. O backend usa Go, `net/http`, `pgx` para PostgreSQL e SQL explicito com migracoes versionadas. O frontend usa React, TypeScript, Vite, React Router e TanStack Query; CSS com tokens compartilhados, sem framework visual adicional inicialmente. PostgreSQL 18 e a base proposta; releases suportadas de Go, Node e pacotes serao fixadas nos manifests e lockfiles durante o bootstrap, nunca resolvidas como `latest` em producao.

Um proxy HTTPS entrega os arquivos web e encaminha `/api/v1` para a API, preservando mesma origem para cookies. API e worker possuem imagens e configuracao de processos separadas a partir do mesmo backend. PostgreSQL armazena sessoes, filas e trilhas de auditoria. A API e stateless quanto a dados de negocio e trabalho em andamento; conexoes tem pool limitado, timeouts e encerramento gracioso.

```mermaid
flowchart LR
    Browser[Web React] --> Proxy[HTTPS]
    Future[Flutter futuro] -.-> Proxy
    Proxy --> API[API Go]
    API --> DB[(PostgreSQL)]
    Worker[Worker Go] --> DB
    Worker --> Meta[WhatsApp Cloud API]
    Meta --> Hook[Webhook autenticado]
    Hook --> DB
```

_Implements: REQ-1.1, REQ-3.4, REQ-20.1, REQ-21.2_

### DES-2: Identidade, provisionamento e autorizacao

Contas usam identificador de login unico normalizado, nome, hash Argon2id e indicador ativo. O login nao possui cadastro publico. Credenciais iniciais sao geradas por operacao administrativa, exibidas uma unica vez em fluxo restrito e trocadas no primeiro acesso; nao sao registradas em logs. A primeira administradora e criada por comando local de bootstrap com entrada de segredo protegida e sem senha padrao. Recuperacao inicial e redefinicao administrativa, sem fluxo publico por e-mail no MVP.

O contrato inclui `POST /api/v1/me/password` para troca autenticada e `POST /api/v1/admin/accounts/{id}/reset-password` para redefinicao administrativa. Uma sessao com troca inicial pendente permite somente identificacao, troca de senha e logout, sem acesso operacional ou provisionamento; a troca confirma o hash novo e encerra a restricao atomicamente. Redefinicao administrativa revoga sessoes anteriores e volta a exigir troca inicial, sem recuperacao publica.

No web, sessao opaca aleatoria em cookie `HttpOnly`, `Secure`, `SameSite=Lax`, com hash do token no banco, expiracao e revogacao. Requisicoes mutaveis validam origem e token CSRF. Login tem erro generico e limitacao persistente de tentativas por conta e origem, sem revelar existencia de conta. A identidade de sessao e independente do negocio. O Flutter podera usar transporte de token opaco por `Authorization` com armazenamento seguro, mas esse transporte nao sera entregue nesta fase.

Papeis administrativos e vinculos operacionais sao separados: conta pode ter privilegio administrativo e vinculos `owner` ou `organizer`; ser administradora nao concede acesso a agenda. Cada requisicao protegida consulta sessao, conta ativa e vinculo atual no banco, sem cache de permissoes nem JWT com autorizacao imutavel. Negocio ativo vem da rota, nao de um campo livre confiavel do formulario. Repositorios operacionais sempre recebem `business_id` validado; SQL filtra por negocio, e chaves estrangeiras compostas impedem associacoes cruzadas. IDs nao autorizados retornam resposta indistinguivel de recurso inexistente.

O painel restrito cria negocios com nome e fuso IANA, contas, vinculos e desativacoes. Alteracoes administrativas possuem auditoria transacional. Desativar conta revoga sessoes; remover vinculo bloqueia requisicoes subsequentes e invalida trabalhos ainda nao enviados que dependam daquela autorizacao. Workers nao herdam privilegio administrativo: campanhas usam a identidade de quem as autorizou; automacoes usam a configuracao ativa e sua conta autorizadora.

```mermaid
sequenceDiagram
    participant UI as Web
    participant API as API Go
    participant DB as PostgreSQL
    UI->>API: Sessao e negocio da rota
    API->>DB: Sessao ativa, conta e vinculo atual
    DB-->>API: Permissoes verificadas
    API->>DB: Consulta restrita ao negocio
    DB-->>API: Resultado
    API-->>UI: Dados ou erro sem vazamento
```

_Implements: REQ-1.1, REQ-1.2, REQ-1.3, REQ-1.4, REQ-1.5, REQ-1.6, REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.6, REQ-2.7, REQ-2.8, REQ-3.1, REQ-3.2, REQ-3.3, REQ-3.4, REQ-3.5, REQ-3.6_

### DES-3: Equipe e catalogo de servicos

Profissionais e clientes sao entidades de negocio, nao contas. Um profissional pode referenciar opcionalmente a conta da responsavel para identificacao, sem precisar de nova sessao. Nome e estado ativo sao obrigatorios para profissional e servico; servico exige duracao inteira positiva em minutos. A duracao e o nome selecionados sao copiados para o agendamento como snapshot, preservando reserva e historico apos edicao do catalogo.

Desativacao retira profissional ou servico dos seletores de novos agendamentos, sem apagar referencias antigas. Edicao de nome aparece no cadastro atual; historico conserva a identificacao registrada na realizacao. Um agendamento antigo com recurso inativo permanece consultavel e cancelavel; uma nova atribuicao exige recurso ativo.

```mermaid
flowchart LR
    Operator[Operadora autorizada] --> Catalog[Profissionais e servicos]
    Catalog --> Active[Selecao de registros ativos]
    Active --> Appointment[Agendamento com snapshot]
    Catalog --> Inactive[Desativacao sem exclusao]
    Appointment --> History[Historico preservado]
```

_Implements: REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5, REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.4, REQ-5.5_

### DES-4: Agenda transacional, disponibilidade e resultados

Disponibilidade semanal armazena dia da semana e intervalos locais por profissional; bloqueios possuem inicio e fim absolutos. Instantes sao `timestamptz`, duracoes sao minutos inteiros e o negocio possui fuso IANA. A API recebe instante com offset e fuso do contexto, rejeita horarios locais inexistentes ou ambiguos sem offset valido e converte limites de datas locais para UTC. Intervalos que cruzam meia-noite na configuracao semanal sao divididos por dia; nao se aceita fim menor ou igual ao inicio.

Agendamento possui uma cliente, profissional, servico, snapshot de duracao, inicio, fim, estado e versao. A exclusao GiST com `btree_gist` sobre negocio, profissional e `tstzrange(start_at,end_at,'[)')`, restrita a `scheduled` e `confirmed`, impede sobreposicao inclusive sob concorrencia. Alem dela, qualquer alteracao de disponibilidade, bloqueio, reserva ou resultado bloqueia a linha da profissional na mesma transacao antes de validar intervalos: isso fecha a corrida entre disponibilidade e novas reservas. Trocas de profissional bloqueiam as duas profissionais em ordem de ID. A disponibilidade exibida e informativa; o commit sempre revalida.

Atualizacoes recebem `expected_version`, comparada ao contador `version` de qualquer mudanca no registro; divergencia resulta em conflito sem sobrescrever dados. Um segundo contador, `schedule_revision`, muda somente ao alterar cliente, profissional, servico ou inicio: essa alteracao volta a `scheduled`, invalida lembretes e respostas anteriores, e recalcula a duracao apenas quando o servico e explicitamente selecionado ou alterado. Mudar somente o inicio conserva a duracao reservada. Confirmar incrementa `version`, mas nao `schedule_revision`, para que o botao de cancelar do mesmo lembrete continue valido. Cancelar remove apenas a ocupacao do agendamento, nunca os bloqueios independentes.

`scheduled` pode virar `confirmed`, `canceled`, `completed` ou `no_show`; `confirmed` pode virar os tres resultados terminais. Conclusao e falta exigem inicio estritamente anterior ao instante atual do servidor; respostas WhatsApp exigem recebimento autenticado estritamente anterior ao inicio, conforme DES-11, nao o instante posterior de processamento da inbox. Estados terminais nao reabrem nem recebem edicao operacional. Conclusao registra snapshot de consumo exatamente uma vez; cancelamento e falta nao geram consumo. Historico de consumo e calculo da ultima visita usam o inicio do atendimento concluido, nao o horario em que a operadora clicou em concluir.

Os gates de cliente existem desde a persistencia da agenda. Comandos de reserva, resultado e resposta que afetam elegibilidade, destino ou tokens adquirem, depois das profissionais ordenadas, os gates das clientes envolvidas e so entao o agendamento. Troca de cliente bloqueia a antiga e a nova em ordem de ID. Conclusao grava consumo sob esse gate, serializando a mudanca de ultima visita com despacho de reativacao; leituras previas de profissional/cliente sao revalidadas apos os locks.

```mermaid
flowchart TD
    Request[Comando e versao] --> Lock[Bloquear profissionais]
    Lock --> Validate[Validar estado e disponibilidade]
    Validate --> Constraint[Verificar exclusao de intervalos]
    Constraint --> Save[Salvar agendamento e versao]
    Save --> Related[Auditoria, consumo e lembrete]
    Related --> Commit[Commit unico]
```

_Implements: REQ-6.1, REQ-6.2, REQ-6.3, REQ-6.4, REQ-6.5, REQ-7.1, REQ-7.2, REQ-7.3, REQ-7.4, REQ-7.5, REQ-7.6, REQ-7.7, REQ-7.8, REQ-8.1, REQ-8.2, REQ-8.3, REQ-8.4, REQ-8.5, REQ-8.6, REQ-10.1, REQ-10.2, REQ-10.3, REQ-10.4, REQ-10.5, REQ-10.6_

### DES-5: Clientes, consumo e consultas CRM

Cliente exige nome e aceita telefone opcional em E.164 validado com metadados de numeracao mantidos por biblioteca especializada; numero sintaticamente valido nao significa conta WhatsApp existente. Busca por nome e telefone e paginada e limitada ao negocio. Alterar telefone incrementa `destination_version`, invalida respostas antigas e nao transfere consentimento para o novo destino.

Consumo e um registro unico por agendamento concluido, contendo cliente, profissional, servico e identificacoes historicas. Consultas SQL calculam ultima visita e filtros por servico ou inatividade; clientes sem consumo aparecem em segmento separado, nunca na reativacao por inatividade. Dias de inatividade usam duracao decorrida de dias de 24 horas desde o ultimo inicio concluido; a UI explica a regra e exibe datas no fuso do negocio.

Indicadores agrupam agendamentos pelo estado atual e pelo inicio no periodo escolhido, com limite final exclusivo. Consumo por servico conta apenas concluidos no mesmo criterio temporal. Indices iniciam por negocio e cobrem cliente/data, profissional/inicio, estado/inicio e servico/data; nenhum dashboard combina dados de negocios distintos implicitamente.

```mermaid
flowchart LR
    Completed[Agendamento concluido] --> Consumption[Consumo unico]
    Consumption --> LastVisit[Ultima visita]
    Consumption --> Services[Segmento por servico]
    LastVisit --> Inactivity[Segmento por inatividade]
    Appointments[Agenda por periodo] --> Metrics[Indicadores por estado]
```

_Implements: REQ-9.1, REQ-9.2, REQ-9.3, REQ-9.4, REQ-9.5, REQ-10.4, REQ-10.5, REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.4, REQ-11.5, REQ-11.6_

### DES-6: Adaptador oficial de WhatsApp e modelos

Um adaptador HTTP para a Cloud API conhece envio de modelo, sincronizacao de modelos e normalizacao de respostas/webhooks. Usa versao explicita suportada da Graph API em configuracao, nunca endpoint sem versao. Cada negocio tem canal associado a WABA e `phone_number_id` verificados; identidade do canal e derivada dessa associacao no servidor. Segredos ficam em secret manager ou variaveis protegidas de implantacao, referenciados pelo banco, nunca enviados ao frontend ou gravados em auditoria.

No MVP, provisionamento e conexao do canal sao operacoes administrativas assistidas, fora de um onboarding publico com Embedded Signup. A responsavel e organizadora veem identidade, status e modelos elegiveis no produto. O adaptador verifica a condicao atual do canal e modelo antes de submeter mensagens; falha nessa verificacao bloqueia o envio. Modelos tem finalidade interna `campaign` ou `reminder`, idioma, categoria do provedor, identificador e status de aprovacao. Campanhas usam categoria apropriada de marketing; lembrete usa modelo aprovado com dois botoes de resposta rapida. Categorias e aprovacao sao do provedor, nao garantidas pelo sistema.

Conteudo usa modelos controlados e variaveis em lista permitida; campanhas nao incluem nome de servico clinico, prontuario, diagnostico ou texto livre de dados medicos. Lembretes usam apenas identificacao do negocio, data e horario. A criacao e aprovacao de modelos ocorre no ambiente oficial da Meta, com sincronizacao no OrganizaGenda; nao se inclui editor de modelos ou caixa de entrada de conversas.

```mermaid
flowchart LR
    Settings[Configuracao do negocio] --> Adapter[Adaptador oficial]
    Adapter --> Readiness[Verificar canal e modelo]
    Readiness --> Meta[Cloud API versionada]
    Meta --> Result[Resultado normalizado]
    Result --> History[Historico autorizado]
```

_Implements: REQ-12.1, REQ-12.2, REQ-12.3, REQ-12.4, REQ-12.5_

### DES-7: Consentimento, destino e revogacao

Consentimento e um historico append-only por negocio, cliente, telefone normalizado, versao do destino e finalidade. A projecao atual registra `granted` ou `revoked`, origem, data de autorizacao/revogacao e ator. Registro com origem vazia, finalidade desconhecida ou autorizacao futura e rejeitado. Uma autorizacao de campanha nunca satisfaz lembrete e vice-versa.

Alteracao de destino revoga a elegibilidade da versao anterior e exige novo registro, mesmo que o telefone volte a um valor usado antes. Enfileirar nao congela consentimento: envio consulta o estado atual. Revogacao e alteracao de destino usam o mesmo bloqueio de cliente que o gate de envio; assim, uma revogacao confirmada impede o inicio de envios seguintes, sem prometer recolher mensagens ja submetidas. Historico permanece consultavel apenas por operadoras autorizadas do negocio.

```mermaid
flowchart TD
    Consent[Evento por finalidade e destino] --> Projection[Permissao atual]
    Phone[Alteracao do destino] --> Revoke[Invalidar versao anterior]
    Revoke --> Projection
    Projection --> Gate[Gate antes do envio]
    Gate --> Send[Enviar somente se autorizado]
```

_Implements: REQ-9.5, REQ-13.1, REQ-13.2, REQ-13.3, REQ-13.4, REQ-13.5, REQ-13.6_

### DES-8: Campanhas pontuais e reativacao

Campanha pontual armazena negocio, criadora, modelo/idioma, criterios de audiencia, instante futuro e estado. A audiencia e materializada como IDs das clientes selecionadas no agendamento, acompanhada do filtro original; na hora de enviar, cada destinataria precisa continuar no segmento e passar pelo gate. O preview informa contagem atual, nunca promete entrega. Campanha sem destinatarias ou horario futuro valido e rejeitada. Cancelamento interrompe destinatarias ainda nao submetidas, preservando resultados existentes.

Regra de reativacao possui ativacao, dias inteiros positivos, modelo, autorizadora e revisao de configuracao. Um scanner paginado busca clientes com consumo e inatividade suficiente. A chave logica de reativacao e `(business_id, client_id, last_completed_appointment_id)`; o ultimo atendimento e escolhido por inicio e desempate estavel de ID. Aceite do canal consome esse ciclo; mudar regra ou modelo nao reinicia ciclo ja consumido. Novo atendimento concluido inicia novo ciclo. Restricao temporaria de frequencia reagenda apenas a avaliacao da reativacao, nao uma campanha pontual excluida.

Intencao e tentativa conservam o ID imutavel do atendimento que originou o ciclo. Sob o gate de cliente, o despacho recalcula a ultima visita, o limiar e o ciclo atual: trabalho de ciclo obsoleto e excluido, sem ser convertido no novo ciclo. A conclusao concorrente ou ocorre antes e invalida esse trabalho, ou ocorre depois do despacho e participa da proxima avaliacao. Conciliar aceite tardio consome somente o ciclo da tentativa original e atualiza o limite compartilhado de campanhas; nunca marca como consumido um ciclo criado enquanto a tentativa estava incerta.

Fila e outbox estao no mesmo PostgreSQL: criar campanha/configuracao, registrar intencao e auditoria e transacional. Workers reivindicam lotes curtos com `FOR UPDATE SKIP LOCKED`; etapas de selecao podem ser retomadas por cursor e chaves unicas. Permissao da criadora/autorizadora e configuracao atual sao verificadas no envio, impedindo que um trabalho sobreviva indevidamente a desvinculacao ou desativacao.

```mermaid
flowchart TD
    Campaign[Campanha pontual] --> Audience[Publico selecionado e filtro]
    Rule[Regra de reativacao] --> Cycle[Ciclo do ultimo atendimento]
    Audience --> Queue[Fila persistente]
    Cycle --> Queue
    Queue --> Eligibility[Gate atual de envio]
    Eligibility --> Outcome[Resultado por destinataria]
```

_Implements: REQ-14.1, REQ-14.2, REQ-14.3, REQ-14.4, REQ-14.5, REQ-15.1, REQ-15.2, REQ-15.3, REQ-15.4, REQ-15.5, REQ-15.6, REQ-15.7_

### DES-9: Gate de envio, concorrencia e resultado incerto

Um gate persistente por negocio e cliente serializa campanhas pontuais e reativacao. `last_campaign_accepted_at` bloqueia por 168 horas; uma tentativa de campanha em voo ou incerta tambem bloqueia novas campanhas. Lembretes nao incrementam esse contador, mas usam a mesma serializacao de destino e consentimento e nao repetem uma tentativa propria incerta. Chaves unicas de mensagem logica impedem recriacao por workers concorrentes: campanha/destinataria, ciclo de reativacao ou agendamento/`schedule_revision`.

Antes de qualquer chamada com efeito externo, uma tentativa `prepared` e persistida. Para campanhas, essa preparacao reserva o gate para o ID da tentativa no mesmo commit, sob lock, somente se nao existir outra reserva ou restricao de frequencia. Essa reserva duravel continua bloqueando concorrentes mesmo se a transacao seguinte falhar. Em seguida, a transacao de despacho adquire os bloqueios necessarios, verifica que e a titular da reserva e revalida autorizacao, audiencia, destino, consentimento, canal/modelo e estado da automacao; entao marca `submitting` e executa uma unica chamada HTTP com prazo limitado, mantendo os bloqueios ate registrar seu resultado. Inelegibilidade comprovada antes da chamada libera a reserva e registra exclusao; aceite atualiza o contador e libera a reserva; incerteza conserva a reserva. A transacao de rede e deliberadamente curta e isolada do processamento de lotes; protege a fronteira entre revogacao/cancelamento e inicio da submissao. Nenhum lote inteiro permanece bloqueado durante rede.

A ordem global de bloqueio e conta/vinculos, canal/configuracao, campanha, profissionais em ordem de ID quando houver agenda, gates de clientes em ordem de ID, agendamentos e tentativa. Rotinas de alteracao que tocam os mesmos dados seguem a mesma ordem; leituras previas sao revalidadas apos adquirir locks. Alteracoes de consentimento, destino, configuracao e cancelamento aguardam o despacho que ja iniciou, ou concluem antes dele e o impedem. Respostas de erro do banco, timeout e deadlock nao autorizam repetir uma chamada HTTP ja iniciada.

O banco e a Meta nao compartilham transacao distribuida. Por isso nao se promete exactly-once externo: timeout, queda depois da submissao ou crash entre aceite e commit deixam a tentativa `unknown`. A tentativa preparada permite reconhecer esse intervalo apos reinicio: se seu worker perde o claim, outro worker aguarda o lock existente e classifica a tentativa orfa como incerta, mesmo se a queda ocorreu antes da chamada; nao repete o despacho. Jobs ainda sem tentativa preparada podem ser retomados normalmente. Nao ha reenvio automatico por expiracao de lease. Conciliacao usa `provider_message_id` e webhooks quando disponiveis. Se nao houver correlacao verificavel, o estado continua incerto, com alerta operacional; ausencia de webhook nao prova falha. Uma tentativa incerta nunca e liberada apenas porque passaram sete dias.

Aceite conhecido atualiza o contador e o ciclo, mesmo sem entrega posterior; rejeicao inequivoca antes de aceite registra falha e pode liberar o gate. Retentativas com backoff e limite so ocorrem quando o adaptador comprova que nao houve submissao/aceite, repetindo todas as validacoes. Modelos e destino nao mudam durante a tentativa. Mensagem `delivered` so decorre de evidencia do provedor, nao do HTTP 200 da submissao.

O primeiro aceite comprovado de cada tentativa aplica contador/ciclo atomicamente uma unica vez, inclusive na conciliacao. `last_campaign_accepted_at` nunca retrocede; eventos posteriores de entrega ou duplicatas nao reaplicam esse efeito, nao sobrescrevem ciclo posterior e so podem liberar uma reserva ainda pertencente a propria tentativa. Essa regra tambem cobre status antigo chegando depois de outro envio legitimamente aceito.

```mermaid
sequenceDiagram
    participant Worker
    participant DB as PostgreSQL
    participant Meta as Cloud API
    Worker->>DB: Persistir tentativa preparada
    Worker->>DB: Bloquear gate e revalidar elegibilidade
    Worker->>Meta: Submeter uma vez com deadline
    alt Aceite conhecido
        Meta-->>Worker: ID da mensagem
        Worker->>DB: Aceite, contador e commit
    else Resultado incerto
        Worker->>DB: Marcar unknown e manter bloqueio logico
    end
```

_Implements: REQ-16.1, REQ-16.2, REQ-16.3, REQ-16.4, REQ-16.5, REQ-16.6, REQ-16.7, REQ-19.1, REQ-19.2, REQ-19.3, REQ-19.4, REQ-19.5, REQ-19.6_

### DES-10: Planejamento e envio de lembretes

Configuracao de lembrete pertence ao negocio e so a responsavel altera antecedencia, ativacao e modelo. Antecedencia exige minutos inteiros positivos sem padrao implicito. O instante planejado e `start_at - lead_minutes`; jobs carregam ID e `schedule_revision` do agendamento, nunca uma copia autoritativa de seu estado.

Criar ou alterar reserva e configurar lembretes avalia agendamentos futuros. Se o instante planejado ja passou na criacao ou reavaliacao, o lembrete fica `skipped`, com motivo; nao se envia lembrete tardio de um agendamento criado sem antecedencia. Um job planejado a tempo e processado ao vencer, desde que o atendimento ainda nao tenha iniciado. Nao ha garantia de pontualidade absoluta em indisponibilidade externa; ao atingir o inicio, o job expira sem envio.

Reagendamento invalida pendencias e tokens da versao anterior e cria no maximo uma mensagem logica para a nova versao. Mudanca apenas na configuracao nao duplica lembrete ja submetido para a mesma versao. Cancelado, concluido, falta, telefone alterado sem nova autorizacao ou consentimento revogado impedem envio. Para lembretes em voo, alteracoes concorrentes seguem os bloqueios de DES-9. A UI traduz os estados internos para pendente, enviado ao canal, entregue, falhou, ignorado ou aguardando conciliacao.

```mermaid
flowchart LR
    Appointment[Agendamento e versao] --> Due[Calcular instante do lembrete]
    Config[Antecedencia da responsavel] --> Due
    Due --> Job[Job unico por versao]
    Job --> Check[Validar agenda e consentimento]
    Check --> Template[Modelo com botoes]
    Template --> Gate[Despacho rastreavel]
```

_Implements: REQ-17.1, REQ-17.2, REQ-17.3, REQ-17.4, REQ-17.5, REQ-17.6, REQ-17.7_

### DES-11: Webhooks, botoes e idempotencia de respostas

Endpoint GET verifica o challenge com token de configuracao; POST verifica `X-Hub-Signature-256` com HMAC SHA-256 sobre bytes brutos e comparacao em tempo constante, limite de corpo e rejeicao antes de interpretar eventos nao autenticados. Cada evento do lote e associado ao negocio pelo `phone_number_id` registrado, nunca por um `business_id` do remetente. Eventos validos sao persistidos em inbox antes do ACK; se o banco falhar, retorna falha para permitir nova entrega.

Cada botao de resposta rapida do modelo aprovado leva um token aleatorio opaco vinculado a mensagem, negocio, cliente, destino, identidade WhatsApp esperada, versao do destino, agendamento, `schedule_revision` e acao. O servidor guarda hash do token. A resposta precisa combinar token, identidade do canal, `context.id` da mensagem e identidade do remetente; IDs adivinhaveis nao bastam. `from`/`wa_id` nao sao convertidos presumidamente em telefone E.164: o adaptador conserva a correlacao de destinatario retornada pelo provedor para aquele envio e destino. Sem correlacao verificavel, registra resposta nao associavel sem alterar a agenda. Token deixa de valer para chegadas no inicio do atendimento ou ao alterar os campos operacionais da reserva, mas nao por uma simples confirmacao. Nao ha parsing de texto livre.

Processar resposta bloqueia profissional, gate da cliente e agendamento nessa ordem, revalida destino e revisao e usa horario do servidor no primeiro recebimento autenticado persistido como limite de chegada; timestamp declarado pelo remetente nao amplia a validade. A inbox preserva esse horario nas reentregas, mesmo com backlog. Recebimento anterior ao inicio pode ser processado depois dele, mas ainda precisa passar pelo estado, destino e revisao atuais; uma conclusao ou cancelamento ja confirmado nao e desfeito. Registra resultado unico por evento/ID de mensagem recebida. Confirma repetida preserva `confirmed`; cancelamento valido apos confirmacao cancela; cancelamento terminal ou confirmacao posterior ao cancelamento nao reabre. A transicao e a auditoria sao atomicas. Eventos de status sao deduplicados e conciliados sem regredir `delivered` por chegada fora de ordem; evidencia contraditoria gera alerta, nao um segundo envio.

```mermaid
flowchart TD
    Webhook[Webhook bruto] --> Signature[Validar assinatura]
    Signature --> Inbox[Inbox duravel e deduplicada]
    Inbox --> Route[Resolver canal e mensagem]
    Route --> Status[Conciliar status]
    Route --> Button[Validar token e remetente]
    Button --> Lock[Bloquear e verificar versao]
    Lock --> Transition[Confirmar ou cancelar]
    Transition --> Audit[Auditoria e resultado unico]
```

_Implements: REQ-18.1, REQ-18.2, REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.6, REQ-18.7, REQ-18.8, REQ-18.9, REQ-19.4_

### DES-12: Contratos HTTP, feedback e auditoria

API REST JSON em `/api/v1`, documentada em OpenAPI 3.1, usa IDs opacos, datas RFC 3339 com offset, enums estaveis, paginacao por cursor e filtros limitados. Escopo operacional usa `/businesses/{business_id}/...`; administracao fica em `/admin/...`. Atualizacoes de recursos mutaveis incluem `expected_version`; resposta devolve a versao atual. Comandos de criacao de reserva e campanha usam `Idempotency-Key` por conta/negocio/operacao com hash do corpo: repeticao identica devolve o mesmo resultado; corpo diferente com mesma chave retorna conflito.

Erros usam `application/problem+json` com `type`, `title`, `status`, `code`, `request_id` e `field_errors` quando apropriado, sem SQL, stacktrace, segredo ou dados de outro negocio. O frontend preserva entradas nao secretas, mostra falhas e estados pendentes e nao usa atualizacao otimista para reservas ou comunicacoes. Eventos de auditoria sao append-only e transacionais, com ator ou origem de webhook, negocio, recurso, acao, versoes e instante. Alteracoes administrativas possuem trilha separada consultavel apenas pela administracao.

Auditoria registra metadados e mudancas necessarias, nao senhas, tokens, texto medico ou conteudos completos indiscriminadamente. Logs estruturados usam `request_id` e `job_id`, com telefones mascarados. Falha ao gravar auditoria obrigatoria impede commit da operacao, em vez de produzir alteracao nao rastreavel.

```mermaid
flowchart LR
    Command[Comando HTTP ou webhook] --> Domain[Validacao de dominio]
    Domain --> Transaction[Transacao de negocio]
    Transaction --> Audit[Auditoria append-only]
    Audit --> Result[Resultado e versao]
    Domain --> Problem[Erro estruturado]
    Problem --> UI[Feedback sem falso sucesso]
```

_Implements: REQ-20.1, REQ-20.2, REQ-20.3, REQ-20.4, REQ-20.5, REQ-8.6_

### DES-13: Interface web e contexto visual

Web em portugues brasileiro com rotas de login, selecao de negocio, agenda, clientes, equipe, servicos, CRM, comunicacoes e administracao autorizada. A entrada `/` resolve sessao: visitante ve login, conta operacional acessa seus negocios e administradora sem vinculos ve administracao. Nao existem landing page ou formulario publico de cadastro. Layout mantem negocio ativo e data selecionada visiveis; mudar negocio limpa caches de dados anteriores e cancela requisicoes pendentes. Chaves de cache incluem sessao e negocio, nunca apenas ID do recurso.

Tokens iniciais usam branco `#FFFFFF`, verde musgo `#4A5D23` e superficie neutra clara. Estados possuem rotulo textual, foco visivel e feedback acessivel. Em desktop a agenda pode usar grade por profissional; em telefone usa lista cronologica por data e filtro, evitando comprimir uma grade ilegivel. Formulario de agendamento apresenta cliente, profissional, servico, duracao reservada e intervalo validado. Indicadores e mensagens mostram fuso e periodo relevantes.

Testes visuais cobrem larguras de 360, 768 e 1280 pixels como alvos tecnicos, nao como limites comerciais de dispositivos. Navegacao por teclado, labels de campos, contraste AA de texto e ausencia de sobreposicao nas operacoes principais fazem parte da verificacao. Estados vazio, carregando, falha e salvo sao distintos; entrega de WhatsApp nao e representada apenas por um indicador generico de sucesso.

```mermaid
flowchart TD
    Entry[Entrada do site] --> Session[Resolver sessao]
    Session --> Login[Login]
    Session --> Context[Negocio autorizado]
    Session --> Admin[Administracao restrita]
    Context --> Agenda[Agenda responsiva]
    Context --> CRM[Clientes e CRM]
    Context --> Messages[Comunicacoes e resultados]
```

_Implements: REQ-21.1, REQ-21.2, REQ-21.3, REQ-21.4, REQ-21.5, REQ-3.3, REQ-1.1_

## Data Flow

Reserva, eventos de auditoria, consumo quando aplicavel e intencoes de lembrete sao persistidos no mesmo commit. Campanhas e configuracoes tambem publicam trabalho na fila dentro da transacao. A fila transporta referencias e versoes; workers recarregam estado atual. Status externos chegam por inbox duravel e atualizam a mensagem existente.

```mermaid
flowchart LR
    Web[Operacao web] --> API[Comando validado]
    API --> Commit[Dados e trabalho no mesmo commit]
    Commit --> Queue[Fila PostgreSQL]
    Queue --> Worker[Elegibilidade e despacho]
    Worker --> Meta[Meta]
    Meta --> Inbox[Inbox autenticada]
    Inbox --> State[Mensagem ou agendamento]
    State --> Query[Consulta autorizada na web]
```

## Code Anatomy

### Coverage Declaration

Coverage: Representative

This Code Anatomy is not a completion checklist or an exhaustive inventory. Todos os Discovery Targets precisam ser executados na Fase 3 antes de escrever `tasks.md`, registrando resultados inclusive quando um caminho continuar inexistente.

### Required Touchpoints

| File Path | Status | Evidence | Purpose | Implements |
|-----------|--------|----------|---------|------------|
| `backend/go.mod` | New | Nao existe manifesto Go na inspecao | Dependencias e toolchain Go | DES-1 |
| `backend/cmd/api/`, `backend/cmd/worker/` | New | Nenhum codigo de aplicacao encontrado | Entradas de API e workers | DES-1, DES-9 |
| `backend/cmd/admin/` | New | Bootstrap ainda inexistente | Primeira administradora e operacoes assistidas de canal | DES-2, DES-6 |
| `backend/internal/identity/`, `backend/internal/tenancy/` | New | Sem padroes de autenticacao existentes | Sessoes, contas, vinculos e autorizacao | DES-2 |
| `backend/internal/scheduling/`, `backend/internal/catalog/` | New | Agenda e catalogo inexistentes | Equipe, servicos, disponibilidade, reservas e consumo | DES-3, DES-4 |
| `backend/internal/crm/`, `backend/internal/consent/` | New | Sem CRM ou consentimento existente | Clientes, segmentos e permissoes | DES-5, DES-7 |
| `backend/internal/messaging/`, `backend/internal/whatsapp/` | New | Integracao externa ainda inexistente | Campanhas, lembretes, gate e adaptador | DES-6, DES-8, DES-9, DES-10, DES-11 |
| `backend/internal/audit/`, `backend/internal/httpapi/` | New | Sem infraestrutura de auditoria ou transporte | Historico, contratos, erros e middleware | DES-12 |
| `backend/migrations/`, `backend/internal/postgres/` | New | Nenhum schema ou migracao presente | Migracoes SQL, conexoes e unidade transacional | DES-1, DES-4, DES-9 |
| `contracts/openapi.yaml` | New | Nenhum contrato HTTP presente | Contrato versionado compartilhavel com mobile | DES-12 |
| `web/package.json`, `web/src/` | New | Nenhum manifesto ou codigo web presente | SPA, rotas, formularios e tokens visuais | DES-13 |
| `backend/` testes Go, `web/` testes de componentes, `tests/e2e/` | New | Nenhuma suite existente | Testes de dominio, banco, adaptador e interface | DES-2, DES-4, DES-9, DES-11, DES-13 |
| `deploy/compose.yaml`, configuracao de CI | New | Nenhuma configuracao de execucao presente | Ambiente local e verificacoes automatizadas | DES-1, DES-12 |

### Known Impact Surface

| Path or Area | Evidence | Why It Matters | Related DES |
|--------------|----------|----------------|-------------|
| `requirements.md` nesta mudanca | Lido integralmente; aprovado pela usuaria | Fonte de comportamento, sem alteracao prevista nesta fase | DES-1 a DES-13 |
| Diretrizes locais | Glob nao encontrou AGENTS, STYLEGUIDE, ARCHITECTURE, TESTING ou SECURITY | Nao alegar convencoes preexistentes | DES-1 |
| Estado da integracao Meta | Nao ha credenciais ou canais no projeto | Necessita configuracao legitima antes de teste real | DES-6, DES-11 |
| Aplicativo Flutter futuro | Nenhum `pubspec.yaml` encontrado | Preservar API independente, sem criar app agora | DES-1, DES-12 |

### Discovery Targets

| Target | Method | Purpose | Related Requirements |
|--------|--------|---------|----------------------|
| Alteracoes no projeto entre fases | Glob de manifests, diretrizes, contratos e pastas propostas | Integrar trabalho novo sem sobrescrever arquivos | REQ-1.1, REQ-21.2 |
| Versoes e licencas das dependencias propostas | Consultar releases suportadas e manifests; verificar Go, Node, React, Vite, pgx e biblioteca de telefone | Fixar toolchains compativeis e lockfiles sem dependencias desnecessarias | REQ-9.2, REQ-21.2 |
| Banco de desenvolvimento e CI | Verificar disponibilidade de PostgreSQL 18, `btree_gist` e mecanismo de migracao | Executar concorrencia real, nao simular constraint em memoria | REQ-8.1, REQ-8.3 |
| Contrato Meta do canal | Conferir documentacao oficial da versao Graph selecionada, modelos com quick reply, formato do callback e eventos de status | Fechar contratos de fixtures sem supor idempotencia externa | REQ-12.2, REQ-18.7, REQ-19.4 |
| Semantica de cancelamento e revogacao | Inspecionar handlers, transacoes e SQL quando existirem; listar ordem de locks | Garantir gate comum e ausencia de corrida com despacho | REQ-13.4, REQ-14.4, REQ-17.4 |
| Superficie de interfaces | Listar rotas web e OpenAPI existentes e comparar com anatomia proposta | Cobrir administracao, agenda, CRM, consentimento e resultados | REQ-2.1, REQ-7.1, REQ-11.1, REQ-19.1 |
| Ferramentas de verificacao | Inspecionar manifests, comandos de CI e testes existentes; selecionar suites faltantes | Derivar tarefas de testes e contrato de todas as fronteiras | REQ-3.4, REQ-16.3, REQ-21.2 |

### Out of Scope

| Path or Area | Rationale |
|--------------|-----------|
| App Flutter e suas lojas | Entrega mobile futura |
| Landing page e cadastro publico | Entrada direta no login e provisionamento restrito |
| Login de profissionais e clientes finais | Sao registros sem conta no MVP |
| Pagamentos, prontuario e autoagendamento | Fora dos requisitos aprovados |
| E-mail, inbox de conversas e interpretacao de texto | Canal e comportamento limitados ao escopo WhatsApp aprovado |
| Microservicos, Redis e broker externo | PostgreSQL e processos separados atendem o desenho inicial sem esses componentes |
| Embedded Signup e editor interno de modelos | Provisionamento assistido e modelos aprovados no ambiente oficial |

## Repository Context Evidence

| Source | Evidence | Applied Constraint |
|--------|----------|--------------------|
| Raiz do projeto | Listagem confirmou apenas `.specs/`; nao e repositorio Git inicializado | Arquitetura greenfield, sem presumir codigo ou CI existente |
| `requirements.md` | Leitura dos 21 requisitos e 128 criterios | Cobertura completa na matriz abaixo |
| Diretrizes do projeto | Glob sem AGENTS.md, STYLEGUIDE.md, ARCHITECTURE.md, TESTING.md ou SECURITY.md | Usar convencoes simples propostas, nao inferir padroes inexistentes |
| Manifests | Glob sem go.mod, package.json ou pubspec.yaml | Todos os touchpoints de aplicacao sao New |
| Stewardship architecture | Nenhuma regra em dominio; um resultado business marcado out-of-domain | Nao promover regra de negocio a padrao tecnico existente |
| Stewardship design | Injecao sem contexto arquitetural | Escolhas tecnicas ficam explicitas nesta proposta |
| Memoria business | Regra `rule-1793402641957-x7cpbox`, escopo project:organizei | Preservar isolamento, WhatsApp oficial, consentimentos e limites aprovados |
| Context7 PostgreSQL | Documentacao oficial de ranges, btree_gist e locks consultada | Constraint de sobreposicao e claims transacionais |
| Context7 Meta | Exemplos oficiais de assinatura e mensagens de modelo consultados | Assinatura bruta, modelos aprovados e callback validado |
| Context7 React | Guia oficial de Vite e TypeScript consultado | SPA sem necessidade de SSR ou SEO |
| Ferramentas locais | CLI `sds` e Node disponiveis; `mmdc` nao encontrado | Validar documento com CLI e verificar estrutura dos diagramas sem alegar renderizacao |

## Data Models

### Entidades e integridade

IDs sao UUIDs. Tabelas operacionais possuem `business_id NOT NULL` e chave unica `(business_id, id)` para FKs compostas. A aplicacao usa role de banco sem privilegios de migracao, com SQL parametrizado e escopo obrigatorio. A primeira versao nao adiciona RLS: defesa consiste em autorizacao central, consultas por negocio, FKs compostas e testes adversariais; acesso SQL direto de usuarias nao existe. Se RLS for adotado depois, sera uma decisao separada, nao uma garantia implicita desta fase.

| Entidade | Campos e invariantes principais |
|----------|--------------------------------|
| `accounts`, `sessions` | Login normalizado unico, hash de senha, ativo, privilegio administrativo; token de sessao armazenado como hash, expiracao e revogacao |
| `businesses`, `business_memberships` | Nome, fuso IANA; conta, negocio e papel operacional, unicidade de vinculo por papel |
| `professionals`, `services` | Nome, ativo; vinculo opcional de profissional a conta; duracao positiva inteira no servico |
| `working_intervals`, `unavailability_blocks` | Profissional, dia/horario local ou intervalo absoluto; inicio anterior ao fim |
| `clients` | Nome, telefone opcional E.164, `destination_version` e versao de registro |
| `appointments` | FKs compostas, inicio/fim, snapshots, enum de estado, `version` para concorrencia e `schedule_revision` para lembretes; exclusao parcial de intervalos ativos |
| `attendances` | Agendamento unico, data do atendimento e snapshots de cliente/profissional/servico |
| `consent_events`, `consent_current` | Negocio, cliente, destino/versao, finalidade, decisao, origem, data e ator; projecao atual atualizada no mesmo commit |
| `whatsapp_channels`, `message_templates` | Identidade do canal, referencia de segredo, ativacao, modelo/idioma/categoria/finalidade e status atual |
| `campaigns`, `campaign_recipients` | Autorizadora, audiencia/filtro, data, estado e unicidade campanha/cliente |
| `reactivation_rules`, `reminder_settings` | Autorizadora, ativacao, revisao, antecedencia ou inatividade positiva, modelo |
| `message_intents`, `send_attempts` | Chave logica unica, negocio/cliente/finalidade, destino, versoes, ciclo de reativacao imutavel quando aplicavel, estado, `provider_message_id`, correlacao de destinatario e motivo |
| `client_dispatch_gates` | Negocio/cliente unico, ultimo aceite de campanha, tentativa em voo/incerta e ciclo de reativacao consumido |
| `jobs`, `webhook_inbox` | Disponibilidade, claim, etapa e referencias; evento externo deduplicado, canal, recebimento autenticado e resultado |
| `reply_tokens` | Hash aleatorio, acao, mensagem, remetente esperado, versoes e expiracao pelo inicio do atendimento |
| `audit_events`, `idempotency_records` | Ator/origem, acao, escopo, tempo e recurso; chave de comando, hash de corpo e resultado persistente |

```mermaid
erDiagram
    ACCOUNT ||--o{ MEMBERSHIP : receives
    BUSINESS ||--o{ MEMBERSHIP : grants
    BUSINESS ||--o{ PROFESSIONAL : contains
    BUSINESS ||--o{ CLIENT : contains
    BUSINESS ||--o{ SERVICE : defines
    PROFESSIONAL ||--o{ APPOINTMENT : attends
    CLIENT ||--o{ APPOINTMENT : books
    SERVICE ||--o{ APPOINTMENT : describes
    APPOINTMENT ||--o| ATTENDANCE : completes
    CLIENT ||--o{ CONSENT : authorizes
    CLIENT ||--o{ MESSAGE : receives
    MESSAGE ||--o{ ATTEMPT : submits
```

### Contratos e estados

| Superficie | Contrato principal |
|------------|--------------------|
| Sessao | `POST /api/v1/sessions`, `GET /api/v1/me`, `POST /api/v1/me/password`, `DELETE /api/v1/sessions/current`; nao ha registro publico |
| Administracao | `/api/v1/admin/accounts`, `/businesses`, `/memberships` e `POST /api/v1/admin/accounts/{id}/reset-password`; verificacao administrativa em todos os comandos |
| Operacao | `/api/v1/businesses/{business_id}/professionals`, `/services`, `/clients`, `/availability`, `/blocks`, `/appointments` |
| CRM | `/clients/{id}/history`, `/clients/{id}/consents`, `/segments`, `/indicators` sob rota de negocio |
| Comunicacao | `/campaigns`, `/reactivation-rule`, `/reminder-settings`, `/messages`, `/whatsapp-channel`, `/message-templates` sob rota de negocio |
| Webhook | `GET` e `POST /api/v1/integrations/whatsapp/webhook`, autenticacao propria sem sessao web |
| Erro | Problem JSON com `code` estavel, `request_id`, detalhes seguros e erros de campo |
| Reserva | `scheduled`, `confirmed`, `completed`, `canceled`, `no_show`; estados terminais imutaveis pela operacao comum |
| Mensagem | `pending`, `prepared`, `submitting`, `accepted`, `delivered`, `failed`, `skipped`, `unknown`; aceite nao implica entrega |

Historicos e inbox com dados pessoais exigem acesso restrito, criptografia em transito e em repouso na infraestrutura e politica de retencao definida antes de producao. Backups e restauracao sao operacoes privilegiadas, nao uma exportacao publica do produto.

## Error Handling

| Error Condition | Response | Recovery |
|-----------------|----------|----------|
| Login invalido ou conta inativa | 401 generico | Nova tentativa sujeita a limite, sem enumeracao |
| Sessao ausente/expirada | 401 e retorno ao login | Nova autenticacao |
| Papel insuficiente | 403 sem detalhes operacionais | Revisao de acesso pela administradora |
| Recurso fora do negocio autorizado | 404 sem diferenca de conteudo | Corrigir contexto sem revelar existencia |
| Campo invalido ou data ambigua | 422 com erros por campo | Preservar entradas nao secretas |
| Sobreposicao ou disponibilidade conflitante | 409 com conflito autorizado | Reconsultar horarios |
| Versao desatualizada | 409 `STALE_VERSION` | Recarregar antes de editar |
| Chave idempotente com corpo divergente | 409 | Exigir novo comando deliberado |
| Banco ou auditoria indisponivel | 503 sem sucesso local | Rollback e repeticao idempotente quando segura |
| Canal/modelo/consentimento inelegivel | Exclusao visivel com motivo | Corrigir configuracao ou aguardar elegibilidade, sem simular envio |
| Rejeicao explicita do provedor | `failed` com motivo sanitizado | Retentar apenas quando comprovadamente sem aceite |
| Timeout, crash ou aceite desconhecido | `unknown` e bloqueio de novo despacho | Conciliacao por evidencia, nunca por expiracao automatica |
| Webhook sem assinatura valida | 401, sem processar eventos | Investigar configuracao e tentativa indevida |
| Falha ao persistir inbox | 503, sem ACK de sucesso | Provedor pode repetir evento |
| Resposta antiga ou tardia | Resultado rejeitado registrado, agenda preservada | Nenhuma reabertura ou reagendamento automatico |
| Deadlock antes de efeito externo | Rollback com retentativa limitada | Revalidar versoes e locks |
| Deadlock/falha apos iniciar chamada externa | Estado incerto | Nao repetir chamada, conciliar |

## Impact Analysis

Nao existem funcionalidades legadas a migrar. O impacto principal e estabelecer contratos e rotinas operacionais duraveis para dados pessoais, comunicacao externa e concorrencia.

### Dependencies

| Dependency | Type | Impact |
|------------|------|--------|
| Go, PostgreSQL 18 e btree_gist | Runtime | Banco real necessario para garantias de agenda e locks |
| pgx e Argon2id | Backend | Acesso SQL e hashes de credenciais |
| Biblioteca de telefone com metadados mantidos | Backend | Validacao E.164 sem regex regional improvisada |
| React, TypeScript, Vite, Router e Query | Web | Interface, build, navegacao e cache por negocio |
| Meta Business, WABA, numero habilitado, token e modelos aprovados | Externa | Bloqueadores de habilitacao real, nao de testes com fixtures |
| HTTPS, armazenamento seguro de segredos e backups | Operacao | Protecao de sessao, webhook e recuperacao |

### Risk Assessment

| Risk | Likelihood | Impact | Mitigation |
|------|------------|--------|------------|
| Vazamento entre negocios | Media | Alto | Autorizacao atual, escopo SQL, FKs compostas e testes negativos em todas as rotas |
| Overbooking sob concorrencia | Media | Alto | Exclusion constraint e lock da profissional para disponibilidade |
| Mensagem duplicada apos falha externa | Media | Alto | Tentativa previa duravel, estado incerto e ausencia de retry cego |
| Contencao por transacao com rede | Media | Medio | Uma destinataria por transacao, deadline curto, ordem de locks e metricas |
| Aprovacao do canal/modelo atrasar entrega | Media | Alto | Configuracao assistida e bloqueio explicito de envios |
| Token de resposta antigo alterar reserva nova | Media | Alto | Token opaco, versoes, remetente, limite temporal e deduplicacao |
| Retencao excessiva de dados pessoais | Media | Alto | Minimizar payloads, segredos fora do banco e gate operacional de retencao |

### Testing Requirements

| Test Type | Coverage Goal | Notes |
|-----------|---------------|-------|
| Dominio Go | Estados, duracao, fuso, fronteiras de tempo e segmentos | Relogio injetavel, sem depender de sleeps |
| Integracao PostgreSQL | Locks, constraint, auditoria, idempotencia e isolamento | Conexoes independentes e barreiras sincronizadas; nunca SQLite como substituto |
| Autorizacao | Toda rota operacional e administrativa, conta/vinculo revogado, IDs cruzados | Inclui sessoes existentes e workers autorizados por conta removida |
| Concorrencia de agenda | Reservas simultaneas, disponibilidade contra reserva e versao antiga | Verificar numero exato de commits e intervalos adjacentes aceitos |
| Concorrencia de comunicacao | Duas campanhas, reativacao, revogacao, cancelamento e alteracao de destino | Verificar numero exato de chamadas externas e efeitos persistidos |
| Respostas de lembrete | Confirmar e depois cancelar no mesmo lembrete; reagendar e tentar botoes antigos | Confirmacao nao invalida cancelamento, mas nova `schedule_revision` invalida respostas anteriores |
| Falhas e retomada | Crash antes/depois de envio, commit falho, timeout e evento duplicado | Aceite incerto nunca gera reenvio automatico |
| Contrato WhatsApp | Assinatura bruta, lote de eventos, botoes, remetente errado e status fora de ordem | Fixtures sanitizadas e servidor HTTP local controlado |
| E2E web | Login, administracao, selecao de negocio, reserva, CRM e status | Erros visiveis e cache sem dados do negocio anterior |
| Responsividade e acessibilidade | Fluxos principais em 360, 768 e 1280 pixels | Teclado, foco, labels, contraste e controles sem sobreposicao |
| Contrato OpenAPI | Tipos, codigos e shapes de sucesso/erro | Mesma API independente da interface web |
| Smoke real de canal | Modelo aprovado, aceite, entrega e botoes no ambiente autorizado | Opt-in de numeros de teste; nunca campanhas reais sem autorizacao |

### Rollback Plan

Implantacoes usam migracoes aditivas e compativeis com a versao anterior sempre que houver dados. Falha de release permite voltar imagem de API/web e pausar workers sem apagar fila, tentativas ou inbox. Nao se executa migracao destrutiva de retorno para recuperar aplicacao. Antes de reativar workers apos incidente, tentativas em voo sao conciliadas ou mantidas incertas; rollback de software nao desfaz mensagens ja submetidas. Backup restaurado precisa de conciliacao externa antes de liberar despachos, evitando reenviar mensagens cujo aceite ficou fora do ponto restaurado.

## Traceability Matrix

| Design Element | Requirements |
|----------------|--------------|
| DES-1 | REQ-1.1, REQ-3.4, REQ-20.1, REQ-21.2 |
| DES-2 | REQ-1.1, REQ-1.2, REQ-1.3, REQ-1.4, REQ-1.5, REQ-1.6, REQ-2.1, REQ-2.2, REQ-2.3, REQ-2.4, REQ-2.5, REQ-2.6, REQ-2.7, REQ-2.8, REQ-3.1, REQ-3.2, REQ-3.3, REQ-3.4, REQ-3.5, REQ-3.6 |
| DES-3 | REQ-4.1, REQ-4.2, REQ-4.3, REQ-4.4, REQ-4.5, REQ-5.1, REQ-5.2, REQ-5.3, REQ-5.4, REQ-5.5 |
| DES-4 | REQ-6.1, REQ-6.2, REQ-6.3, REQ-6.4, REQ-6.5, REQ-7.1, REQ-7.2, REQ-7.3, REQ-7.4, REQ-7.5, REQ-7.6, REQ-7.7, REQ-7.8, REQ-8.1, REQ-8.2, REQ-8.3, REQ-8.4, REQ-8.5, REQ-8.6, REQ-10.1, REQ-10.2, REQ-10.3, REQ-10.4, REQ-10.5, REQ-10.6 |
| DES-5 | REQ-9.1, REQ-9.2, REQ-9.3, REQ-9.4, REQ-9.5, REQ-10.4, REQ-10.5, REQ-11.1, REQ-11.2, REQ-11.3, REQ-11.4, REQ-11.5, REQ-11.6 |
| DES-6 | REQ-12.1, REQ-12.2, REQ-12.3, REQ-12.4, REQ-12.5 |
| DES-7 | REQ-9.5, REQ-13.1, REQ-13.2, REQ-13.3, REQ-13.4, REQ-13.5, REQ-13.6 |
| DES-8 | REQ-14.1, REQ-14.2, REQ-14.3, REQ-14.4, REQ-14.5, REQ-15.1, REQ-15.2, REQ-15.3, REQ-15.4, REQ-15.5, REQ-15.6, REQ-15.7 |
| DES-9 | REQ-16.1, REQ-16.2, REQ-16.3, REQ-16.4, REQ-16.5, REQ-16.6, REQ-16.7, REQ-19.1, REQ-19.2, REQ-19.3, REQ-19.4, REQ-19.5, REQ-19.6 |
| DES-10 | REQ-17.1, REQ-17.2, REQ-17.3, REQ-17.4, REQ-17.5, REQ-17.6, REQ-17.7 |
| DES-11 | REQ-18.1, REQ-18.2, REQ-18.3, REQ-18.4, REQ-18.5, REQ-18.6, REQ-18.7, REQ-18.8, REQ-18.9, REQ-19.4 |
| DES-12 | REQ-20.1, REQ-20.2, REQ-20.3, REQ-20.4, REQ-20.5, REQ-8.6 |
| DES-13 | REQ-21.1, REQ-21.2, REQ-21.3, REQ-21.4, REQ-21.5, REQ-3.3, REQ-1.1 |
