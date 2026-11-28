# Interface web

## Sistema visual

Painel no padrão de SaaS financeiro/operacional (referência: Asaas, AbacatePay),
definido em [styles.css](src/styles.css) por tokens:

- **Tipografia:** Inter Variable, hospedada localmente via `@fontsource-variable/inter`
  (sem Google Fonts). Títulos de página em 24px/600, corpo em 14px.
- **Cor:** neutros frios (`--gray-*`), fundo da área de trabalho `#f5f6f8` e uma única
  cor de marca, azul `--brand-600` (`#2152e5`), usada só em ações primárias, item
  ativo do menu e foco. O token `--color-moss` permanece `#4a5d23` por causa do
  teste de fundação, sem uso visual. O `html` continua branco.
- **Superfícies:** cartões brancos com borda `--gray-200`, raio 12px e sombra mínima;
  controles com raio 8px e 44px de altura; foco visível de 3px.
- **Status de agendamento:** cada status tem uma cor (`--status-*`): agendado (azul),
  confirmado (verde), realizado (cinza-escuro), cancelado (cinza, riscado) e não
  compareceu (vermelho). A cor vale para blocos da agenda, chips do mês, etiquetas,
  indicadores do CRM e a legenda acima da grade.

Estrutura: no desktop, menu lateral fixo de altura total com a marca, o cartão do
negócio ativo (iniciais, nome e vínculo), grupos de navegação e "Trocar negócio";
barra superior com a seção atual e a conta. Abaixo de 1024px, o menu vira uma
faixa horizontal rolável, sem esconder destinos; o painel de marca do login some
abaixo de 801px. Não há biblioteca visual: [Icon](src/components/Icon.tsx) fornece
SVGs decorativos e [PageHeader](src/components/PageHeader.tsx) mantém títulos,
descrições e ações nas telas operacionais. O redesenho não altera autorização,
sessão, contratos, consentimento, idempotência ou envio de WhatsApp.

## Fluxos de produto (novembro/2026)

- **Agenda:** clicar num horário vazio abre "Novo agendamento" com profissional, data e
  hora preenchidos; o editor abre em painel lateral (Esc fecha). Arrastar um agendamento
  ativo para outro horário/coluna **não salva sozinho**: abre a edição com o novo horário
  para revisão e "Salvar agendamento" (mesma idempotência e conflitos de sempre).
  A legenda mostra a cor de cada status; pedidos pelo link têm a marca `Link`.
- **Datas e horas:** campos de data/hora usam o relógio do negócio (`DateTimeField`) e
  enviam à API o instante RFC3339 com o offset real do fuso; ninguém digita fuso.
  Em horas repetidas (fim do horário de verão) vale a primeira ocorrência; horários
  inexistentes ficam inválidos. O período dos indicadores mostra "De/Até" inclusivos e
  envia `to` exclusivo (dia seguinte), sem mudar o contrato.
- **Clientes:** lista com telefone formatado, última visita concluída e filtros rápidos
  (30/60/90+ dias sem voltar, nunca atendidas — usam o segmento do CRM). O perfil tem
  resumo (atendimentos, última e primeira visita, serviço mais feito) e navegação por seções.
- **Avisos:** confirmações de sucesso flutuam no canto e somem sozinhas (sem bloquear
  cliques); orientações e alertas ficam no fluxo da tela. No celular, todos ficam no fluxo.
- **Primeiros passos:** a responsável vê, na agenda, um checklist (equipe, serviços,
  horários, primeira cliente) até concluir ou dispensar (preferência local por negócio).
- **Preço e sinal:** serviços têm preço e percentual de sinal opcionais. Cada agendamento
  guarda o preço e o sinal da reserva (snapshot). O pagamento do sinal é **registro manual**
  (`POST …/appointments/{id}/deposit`): o sistema não recebe nem movimenta dinheiro.
  O CRM mostra faturamento realizado, previsto, perdido com faltas e sinais recebidos.
- **Visão geral:** `GET /overview` resume o dia de cada negócio com vínculo ativo
  (no fuso de cada um): atendimentos, a confirmar, pedidos pelo link, clientes sem voltar
  há 60+ dias e próximo atendimento. Aparece acima da lista de negócios.
- **Link público de agendamento:** a responsável ativa em "Link de agendamento"
  (`/agendar/{slug}`; gerar novo endereço invalida o anterior). A cliente escolhe serviço,
  profissional, dia e horário sem login; o pedido vira agendamento `scheduled` com
  `source=public` e a equipe confirma ou cancela. Regras: antecedência mínima de 2 h,
  horizonte de 90 dias, só profissionais ativas com expediente, cliente encontrada pelo
  telefone ou criada sem consentimento de marketing, até 2 pedidos pendentes por telefone
  e limite de pedidos por IP. Auditoria com origem `public`, sem conta.
- **Prospecção (funil):** em *Trabalho › Prospecção*, leads com origem (Instagram,
  WhatsApp, indicação, Google, passou na porta, outro), etapa (Contato → Interessado →
  Agendou, ou Perdido com motivo) e próximo passo com data; atrasados e de hoje ficam em
  destaque. "Converter em cliente e agendar" (`POST …/leads/{id}/convert`) vincula a cliente
  com o mesmo telefone ou cria uma nova, move o lead para Agendou e abre a agenda com ela
  selecionada. Lead convertido não muda mais de etapa (`409 lead_state_conflict`).
- **Resultado da organizadora:** cada agendamento guarda quem o criou e quando
  (`appointments.created_by/created_at`; os antigos foram preenchidos pela auditoria).
  No mês (fuso do negócio), conta para a organizadora: agendamentos que ela criou e os de
  clientes que voltaram em até 30 dias após mensagem de reativação aceita e autorizada por
  ela. Receita gerada = preço dos atribuídos realizados. *Trabalho › Resultados* mostra todas
  as organizadoras para a responsável e só o próprio resultado para a organizadora;
  *Meus resultados* (`GET /my-results`) soma todos os negócios em que ela organiza.
- **Mensalidade e comissão:** definidas pela responsável por organizadora e negócio
  (`PUT …/organizer-terms/{account_id}`; comissão em pontos-base sobre a receita gerada).
  Valor a pagar no mês = mensalidade + comissão, com os termos atuais.
- **Ver o visual sem backend:** `npm run dev:mock` usa a API simulada de `dev-mock/`
  (não entra no build); `?signedout` mostra o login.

## Operação e comportamento

`npm run dev` disponibiliza a aplicação em `http://127.0.0.1:5173`.
A entrada `/` consulta a sessão real e apresenta login, seleção de negócio ou
administração, sem cadastro público. Os negócios autorizados têm agenda,
equipe, serviços, disponibilidade e clientes com busca, edição, consumo concluído
e consentimentos independentes de campanhas e lembretes.

No perfil, o telefone é opcional e exige `+` e código internacional quando
informado. A API valida/normaliza E.164. Trocar, remover ou retornar ao telefone
anterior exige nova autorização por finalidade. Consentimentos exigem origem e
data absoluta não futura com fuso (RFC3339, até seis casas decimais).
Conflitos de versão/destino bloqueiam o envio até revisão explícita, sem repetir
automaticamente uma autorização. Datas de consumo/evidência usam o fuso do negócio.

`CRM e indicadores` mostra a última visita concluída (ou ausência explícita),
segmentos por serviço consumido, histórico e dias inteiros de inatividade.
Os filtros se intersectam; serviços inativos continuam consultáveis. Inatividade
usa dias decorridos de 24 horas desde o início da última visita, inclusive no
limite, e exclui quem não tem consumo. A lista não presume consentimento de envio.
Indicadores usam datas locais `[início, fim)`: contam estado atual de agendamentos
iniciados no período e consumo concluído por serviço (nome atual do catálogo),
não sobreposição, data do clique de conclusão, valores financeiros ou prontuários.

`WhatsApp` consulta a identidade verificada, o número, o bloqueio e a data do
último snapshot do canal, além dos modelos revisados separados por finalidade.
A consulta não sincroniza com a Meta nem garante disponibilidade atual: o envio
revalida canal e modelo. Ausência de configuração é distinta de falha de rede ou
contrato. Credenciais e conteúdo de modelos continuam no provisionamento restrito.

A responsável pode ativar/desativar lembretes, escolher um modelo de utilidade
revisado e definir minutos inteiros positivos, sem antecedência padrão. Uma
configuração existente pode ser desativada mesmo com canal/modelo bloqueado.
A organizadora tem consulta somente. Os papéis atuais vêm exclusivamente da
lista operacional de negócios; múltiplos papéis são preservados e cada comando
continua reautorizado no servidor. A versão salva controla conflitos. Falha de
transporte ou conflito exige consulta para revisão explícita, preservando campos,
sem repetição automática. Salvar nunca é apresentado como envio ou entrega.

`Comunicações` consulta o histórico paginado, com filtros intersectados de cliente,
campanha e agendamento. Campanhas e perfis oferecem atalhos com o filtro preenchido;
agendamentos também mostram seus lembretes, incluindo revisões históricas distintas
da revisão atual. Nenhum registro não significa envio, sucesso ou falha: o
planejamento é assíncrono.

Cada comunicação mostra negócio/cliente, finalidade, destino/modelo e respectivas
versões/fontes, autorizadora, configuração, preparação de tentativa, trabalho,
próxima avaliação, exclusões e motivos. Antes de uma tentativa, destino e modelo
são identificados como dados atuais/da campanha, não como evidência de submissão.
As tentativas mostram seus snapshots e instantes de submissão, aceite, entrega,
leitura e falha separadamente. Aceite não é entrega, falha posterior pode coexistir
com aceite, e resultado desconhecido aguarda conciliação. Identidade não verificada
e evidência contraditória têm alertas textuais. Atualizações são consultas explícitas,
sem botão de reenvio ou mutações de mensagens. Falhas de leitura não viram listas
vazias ou resultados apresentados como atuais.

`Campanhas` permite escolher um segmento ou clientes específicas, combinados
com histórico, serviço consumido e dias inteiros de inatividade. A seleção de
clientes permanece entre páginas e buscas. Escolha um modelo de marketing
revisado e um instante futuro com fuso explícito (RFC3339); a revisão mostra
o horário no fuso do negócio, o público, o modelo e a contagem elegível atual,
incluindo motivos de exclusão. Alterar critérios ou falhar uma nova consulta
invalida a prévia anterior. Público vazio não pode ser confirmado; nenhuma
elegível agora não equivale a público vazio, pois consentimento e frequência
podem mudar antes do envio. A prévia não reserva frequência nem garante entrega.

O agendamento exige confirmação separada e usa chave de idempotência em memória.
Em resultado incerto, campos ficam preservados/bloqueados; somente uma repetição
explícita do mesmo comando usa a chave original. Cancelamento exige confirmação,
versão atual e revisão após conflito; conserva envios já submetidos e resultados.
Exclusões de campanha pontual não são reagendadas automaticamente. Estado
“processamento concluído” nunca é apresentado como entrega.

`Reativação` permite à responsável ou organizadora com vínculo ativo escolher
dias inteiros positivos e um modelo revisado de marketing, e ativar/desativar
a regra. Não há prazo padrão. A inatividade usa dias decorridos de 24 horas
desde o início da última visita concluída; clientes sem consumo concluído ficam
de fora. O primeiro aceite consome o ciclo dessa visita. Só uma nova conclusão
inicia outro ciclo — trocar modelo, prazo ou reativar a regra não reinicia
ciclos já consumidos. A janela de 168 horas é compartilhada com campanhas
pontuais; bloqueios temporários de frequência permitem nova avaliação após o
limite, sem garantir envio ou entrega.

A regra usa CSRF e versão esperada, com zero na primeira configuração. Esse
comando **não** tem repetição automática nem recuperação por chave de idempotência:
conflito, erro de transporte/contrato ou falha interna exige uma consulta explícita
da versão atual antes de uma nova confirmação. Campos são preservados, inclusive
se a consulta de revisão falhar. Uma leitura em segundo plano com erro conserva
o formulário e bloqueia a gravação até revisão. É possível desativar uma regra
existente com canal/modelo bloqueado, conservando seus identificadores. Desativar
impede novos envios, mas não desfaz submissões nem apaga resultados existentes.

O proxy de desenvolvimento encaminha `/api` e `/health` para
`http://127.0.0.1:8080`. Defina `API_PROXY_TARGET` para outro endereço local
(por exemplo, `http://127.0.0.1:53642`). Configure `APP_ORIGIN` na API com a origem
exata do navegador. O proxy preserva `Origin`; não desabilite a proteção CSRF.
Em produção, publique web e API na mesma origem com TLS.

A sessão opaca permanece exclusivamente no cookie HttpOnly. A identidade pública
da sessão e o token CSRF permanecem em memória, sem localStorage/sessionStorage.
Os contratos de identidade têm guards em `src/api/identity.ts`. Operações
protegidas devem usar `useAuth().protectedCall`, consumir o AbortSignal da query
e usar `businessQueryKey` com o ID público da sessão e o negócio autorizado.
Logout e invalidação cancelam requisições e removem todo o cache. A troca de
negócio cancela/remove os dados operacionais e resultados de mutações, preservando
somente a lista de negócios autorizados da sessão atual para navegação.
A autorização continua sendo validada pelo servidor em cada requisição.

A matriz de integração de identidade cobre as dez rotas operacionais declaradas
para administradora sem vínculo, responsável sem acesso e organizadora
desvinculada, sem iniciar consultas operacionais. Uma verificação de inventário
detecta alterações nas rotas. Para responsável e organizadora, a troca de negócio
aborta consultas em 19 famílias de chaves de catálogo, clientes, agenda,
disponibilidade, CRM e comunicações, remove dados/resultados de mutações e
descarta respostas tardias, preservando somente a seleção autorizada da sessão.
Esses cenários usam o roteador e cache reais com rede controlada; a matriz HTTP
com PostgreSQL valida separadamente os vínculos atuais e os IDs cruzados.

Verificações locais: `npm run typecheck`, `npm run test:unit`, `npm run build`.
Os testes de componentes simulam somente a rede; não constituem prova de
autenticação ponta a ponta. Os seletores acessíveis principais são
`Entrar na conta`, campos `Login`/`Senha`, botão `Entrar`, `Trocar senha inicial`,
`Escolha um negócio`, `Administração`, `Trocar negócio` e `Sair`.

A integração dos formulários monta a aplicação com roteamento e cache reais,
mantendo respostas HTTP controladas nos testes de identidade, catálogo, clientes,
disponibilidade e agenda. A cobertura inclui responsável e organizadora,
administração sem vínculo operacional, erros associados aos campos, preservação
de rascunhos, bloqueio de submissões duplicadas e ausência de atualização otimista
antes da confirmação. Trocar de negócio aborta a edição de cliente, remove o
cache anterior e descarta respostas tardias. Esses testes não substituem a
reautorização no backend nem a aceitação no navegador com PostgreSQL real.

Para CRM e comunicações, a integração também distingue visita concluída de
consentimento, falha de consulta de público vazio/contagens zero e configuração
salva ou processamento encerrado de entrega. Lembretes, campanhas e reativação
têm cenários de resultado desconhecido, rejeição, aceite e falha posterior ao
aceite. Respostas sem evidência consistente são rejeitadas; falha ao atualizar
tentativas oculta os detalhes antigos até uma consulta bem-sucedida. Evidências
independentes de aceite, entrega e falha posterior são preservadas, com alerta
quando contraditórias. Esses testes não fazem chamadas à Meta nem envios reais.
