# Requirements

## Overview

O OrganizaGenda organiza agendas de prestadoras de servicos e negocios, como barbearias, consultorios e saloes, e conecta esses negocios a organizadoras de agendas autorizadas. A responsavel organiza sua operacao; a organizadora acompanha agendas, clientes finais, historico de atendimentos e indicadores para planejar relacionamento e reativacao.

O MVP inclui acesso autenticado, administracao restrita de contas e vinculos, equipe, servicos, disponibilidade, agendamentos, CRM e comunicacao pelo WhatsApp oficial. Campanhas pontuais, reativacao automatica e lembretes com confirmacao ou cancelamento dependem de consentimento por finalidade e de um canal habilitado com modelos aprovados.

A primeira entrega e web responsiva, com identidade visual branca e verde musgo. Ficam fora do escopo landing page, cadastro publico, login de profissionais ou clientes finais, autoagendamento, pagamentos, prontuarios medicos, campanhas por e-mail, interpretacao de texto livre e entrega de aplicativo mobile.

## Glossary

| Term | Definition |
|------|------------|
| Negocio | Unidade de operacao com dados, profissionais, clientes finais e agenda isolados dos demais negocios. |
| Responsavel | Pessoa autenticada que administra a operacao do proprio negocio. |
| Organizadora | Pessoa autenticada que organiza agendas e relacionamento apenas dos negocios previamente vinculados a ela. |
| Administradora | Pessoa autenticada autorizada a criar contas, negocios e vinculos, sem acesso operacional implicito pelo papel administrativo. |
| Profissional | Pessoa que executa um servico, inclusive a propria responsavel quando presta atendimentos, sem login proprio exigido. |
| Cliente final | Pessoa atendida por um negocio, registrada sem conta de acesso. |
| Atendimento concluido | Agendamento explicitamente marcado como realizado, usado como consumo no historico e no CRM. |
| Campanha pontual | Envio de marketing para um publico selecionado em uma data e horario definidos. |
| Reativacao | Envio automatico de marketing apos um periodo configurado sem atendimento concluido. |
| Lembrete | Mensagem sobre um agendamento especifico, com botoes para confirmar ou cancelar. |
| Consentimento | Autorizacao registrada para uma finalidade especifica de comunicacao pelo WhatsApp. |

## Assumptions

- Responsavel e organizadora autorizada executam as operacoes de agenda e CRM do negocio; a responsavel configura a antecedencia dos lembretes.
- Agendamentos usam os estados agendado, confirmado, concluido, cancelado e nao compareceu; agendado e confirmado ocupam a disponibilidade futura.
- Cada negocio define seu fuso horario para agenda, campanhas e lembretes, sem presumir que todos os negocios usam o fuso do dispositivo.
- O limite de sete dias de campanhas corresponde a uma janela movel de 168 horas por cliente final e negocio, sem compartilhamento desse limite entre negocios distintos.
- Reativacao usa o ultimo atendimento concluido e nao inclui clientes finais sem historico de atendimento concluido; campanhas pontuais podem incluir essas clientes mediante consentimento.
- A antecedencia dos lembretes e o periodo de inatividade para reativacao exigem configuracao explicita, sem valores padrao presumidos.
- Uma mensagem de campanha aceita pelo canal conta para o limite de frequencia, mesmo sem confirmacao posterior de entrega; uma tentativa com resultado desconhecido nao autoriza um novo envio ate sua conciliacao.
- Este documento especifica comportamento de produto, nao uma garantia integral de conformidade legal; restricoes tecnicas e escolhas de tecnologia ficam para a fase de design.

## Requirements

### REQ-1: Acesso autenticado sem cadastro publico

**User Story:** As a registered account holder, I want to sign in directly, so that I can access my authorized workspace.

#### Acceptance Criteria
1.1 WHEN an unauthenticated visitor opens the site root, THEN the OrganizaGenda SHALL display the login screen without an intermediate landing page.
1.2 WHEN valid credentials for an active account are submitted, THEN the OrganizaGenda SHALL open the workspace authorized for that account.
1.3 IF credentials are invalid or the account is inactive, THEN the OrganizaGenda SHALL reject authentication with a visible error that does not disclose whether an account exists.
1.4 IF an unauthenticated visitor requests protected information, THEN the OrganizaGenda SHALL block disclosure of that information.
1.5 THE OrganizaGenda SHALL exclude public account registration from the available access flows.
1.6 WHEN an account holder signs out, THEN the OrganizaGenda SHALL end that session's access to protected information.

### REQ-2: Administracao de contas e vinculos

**User Story:** As a system administrator, I want to provision accounts and business assignments, so that only authorized people can enter the application.

#### Acceptance Criteria
2.1 WHEN an administrator submits a valid new business with its name and time zone, THEN the OrganizaGenda SHALL create that business.
2.2 WHEN an administrator submits a valid account with its identity, unique login identifier and assigned role, THEN the OrganizaGenda SHALL create that account.
2.3 WHEN an administrator assigns a responsible person to a business, THEN the OrganizaGenda SHALL associate that account with responsibility for the selected business.
2.4 WHEN an administrator links an organizer to a business, THEN the OrganizaGenda SHALL grant that organizer operational access to that business.
2.5 WHEN an administrator removes an organizer's business link, THEN the OrganizaGenda SHALL deny subsequent access requests by that organizer to that business.
2.6 WHEN an administrator deactivates an account, THEN the OrganizaGenda SHALL deny subsequent protected requests from that account, including existing sessions.
2.7 IF a non-administrator requests account provisioning or assignment changes, THEN the OrganizaGenda SHALL reject the operation.
2.8 IF an account submission contains a duplicate login identifier or missing required information, THEN the OrganizaGenda SHALL reject creation with a visible validation error.

### REQ-3: Isolamento e contexto do negocio

**User Story:** As a business owner, I want business information isolated, so that other businesses cannot access my operation.

#### Acceptance Criteria
3.1 WHEN a responsible person opens a workspace, THEN the OrganizaGenda SHALL restrict operational information to businesses assigned to that person.
3.2 WHEN an organizer opens the business selector, THEN the OrganizaGenda SHALL list only businesses currently linked to that organizer.
3.3 WHEN an authorized account selects a business, THEN the OrganizaGenda SHALL display the active business identity throughout its operational screens.
3.4 IF an account requests records, indicators or communication actions for an unauthorized business, THEN the OrganizaGenda SHALL reject that request without disclosing business information.
3.5 IF an administrator has no operational assignment to a business, THEN the OrganizaGenda SHALL deny operational access based solely on the administrator role.
3.6 IF a submitted operation combines a client, professional, service or appointment from different businesses, THEN the OrganizaGenda SHALL reject that operation.

### REQ-4: Cadastro de profissionais

**User Story:** As a business operator, I want to register service professionals, so that each appointment has an identifiable provider.

#### Acceptance Criteria
4.1 WHEN an authorized operator submits a professional's name, THEN the OrganizaGenda SHALL create a professional record in the active business without creating a login account.
4.2 WHEN an authorized operator edits a professional's name, THEN the OrganizaGenda SHALL update that professional's displayed identification.
4.3 WHEN the responsible person registers herself as a professional, THEN the OrganizaGenda SHALL make her selectable as an appointment provider without requiring another login.
4.4 WHEN an authorized operator deactivates a professional, THEN the OrganizaGenda SHALL exclude that professional from new appointment assignments without erasing existing appointments or history.
4.5 IF a professional submission has no name, THEN the OrganizaGenda SHALL reject it with a visible validation error.

### REQ-5: Servicos e duracao

**User Story:** As a business operator, I want a service catalog with durations, so that available appointment times reflect the work performed.

#### Acceptance Criteria
5.1 WHEN an authorized operator submits a service with a name and a positive duration in whole minutes, THEN the OrganizaGenda SHALL create that service in the active business.
5.2 IF a service duration is missing, zero, negative or not a whole number of minutes, THEN the OrganizaGenda SHALL reject the submission with a visible validation error.
5.3 WHEN an authorized operator edits a service, THEN the OrganizaGenda SHALL apply the updated name and duration to subsequent appointment selections.
5.4 WHEN a service duration changes, THEN the OrganizaGenda SHALL preserve the reserved duration of existing appointments unless each affected appointment is explicitly edited.
5.5 WHEN an authorized operator deactivates a service, THEN the OrganizaGenda SHALL exclude it from new appointments without erasing its recorded consumption history.

### REQ-6: Disponibilidade e bloqueios

**User Story:** As a business operator, I want to define professional availability and exceptions, so that scheduling respects actual working periods.

#### Acceptance Criteria
6.1 WHEN an authorized operator defines working intervals for a professional by weekday, THEN the OrganizaGenda SHALL record those intervals in the business time zone.
6.2 WHEN an authorized operator adds a dated unavailability interval, THEN the OrganizaGenda SHALL block new appointments overlapping that interval for the selected professional.
6.3 WHEN an operator requests availability for a service and professional on a date, THEN the OrganizaGenda SHALL display only intervals that fit the full service duration within working periods without appointment or block conflicts.
6.4 IF an interval ends at or before its start, THEN the OrganizaGenda SHALL reject it with a visible validation error.
6.5 IF a proposed availability change or block conflicts with an existing scheduled or confirmed appointment, THEN the OrganizaGenda SHALL reject the change while identifying the conflicting appointments to the authorized operator.

### REQ-7: Consulta e operacao da agenda

**User Story:** As a business operator, I want to view and edit appointments by date, so that I know who will attend and when.

#### Acceptance Criteria
7.1 WHEN an authorized operator selects a date, THEN the OrganizaGenda SHALL display that day's appointments with client, professional, service, start, end and status.
7.2 WHEN an authorized operator filters the agenda by professional, THEN the OrganizaGenda SHALL display only appointments assigned to that professional.
7.3 WHEN an authorized operator submits a valid appointment, THEN the OrganizaGenda SHALL create it with exactly one client, one active professional, one active service, a start time and the selected service duration.
7.4 WHEN an authorized operator changes an appointment's client, professional, service or start time, THEN the OrganizaGenda SHALL save the change only after validating the resulting appointment.
7.5 WHEN an authorized operator cancels a scheduled or confirmed appointment, THEN the OrganizaGenda SHALL mark it canceled while retaining it for consultation.
7.6 WHEN an appointment is canceled, THEN the OrganizaGenda SHALL release its reserved interval without removing independent availability blocks.
7.7 THE OrganizaGenda SHALL display appointment dates and times in the active business time zone.
7.8 WHEN an appointment's client, professional, service or start time changes, THEN the OrganizaGenda SHALL reset its state to scheduled and invalidate previous reminder responses for that appointment version.

### REQ-8: Conflitos e consistencia de agendamentos

**User Story:** As a business operator, I want invalid or conflicting reservations rejected, so that the agenda remains reliable during shared work.

#### Acceptance Criteria
8.1 IF a proposed appointment overlaps a scheduled or confirmed appointment for the same professional, THEN the OrganizaGenda SHALL reject the proposed reservation with a visible conflict message.
8.2 IF an appointment extends outside working intervals or intersects an unavailability block, THEN the OrganizaGenda SHALL reject the reservation.
8.3 WHEN concurrent requests attempt overlapping reservations for the same professional, THEN the OrganizaGenda SHALL accept at most one conflicting reservation.
8.4 WHEN one appointment ends exactly when another begins for the same professional, THEN the OrganizaGenda SHALL treat their intervals as non-overlapping.
8.5 IF an appointment submission omits the client, professional, service or start time, THEN the OrganizaGenda SHALL reject it with field-specific feedback.
8.6 IF an appointment changes after an operator opens it and before that operator submits an edit, THEN the OrganizaGenda SHALL reject the stale edit with an explicit request to review the current appointment.

### REQ-9: Clientes finais

**User Story:** As a business operator, I want client records separate from account access, so that I can organize the people served by the business.

#### Acceptance Criteria
9.1 WHEN an authorized operator submits a client name, THEN the OrganizaGenda SHALL create a client record in the active business without creating a login account.
9.2 WHEN an authorized operator records or updates a client phone number, THEN the OrganizaGenda SHALL validate its country code and number format before saving it.
9.3 IF a client has no valid WhatsApp destination, THEN the OrganizaGenda SHALL exclude that client from WhatsApp sends without blocking manual appointment registration.
9.4 WHEN an authorized operator searches clients by name or phone, THEN the OrganizaGenda SHALL display matching records from the active business only.
9.5 WHEN an authorized operator updates a client's contact destination, THEN the OrganizaGenda SHALL require new consent for that destination before sending messages to it.

### REQ-10: Realizacao e historico de consumo

**User Story:** As a business operator, I want to record appointment outcomes, so that consumption history represents services actually performed.

#### Acceptance Criteria
10.1 WHEN an authorized operator marks a scheduled or confirmed appointment as completed after its start, THEN the OrganizaGenda SHALL record its client, professional, service and occurrence date as a completed attendance.
10.2 WHEN an authorized operator marks a scheduled or confirmed appointment as a no-show after its start, THEN the OrganizaGenda SHALL record that outcome without adding completed consumption.
10.3 IF an operator attempts to complete an appointment or record a no-show before its start, THEN the OrganizaGenda SHALL reject that transition.
10.4 WHEN an authorized operator opens a client's history, THEN the OrganizaGenda SHALL display completed attendances in reverse chronological order with their services, dates and professionals.
10.5 THE OrganizaGenda SHALL exclude scheduled, confirmed, canceled and no-show appointments from completed consumption.
10.6 IF an operation attempts to reopen a completed, canceled or no-show appointment through ordinary agenda or WhatsApp actions, THEN the OrganizaGenda SHALL reject that transition.

### REQ-11: CRM e indicadores operacionais

**User Story:** As a schedule organizer, I want client history and operational indicators, so that I can identify return opportunities in authorized businesses.

#### Acceptance Criteria
11.1 WHEN an authorized operator opens a client profile, THEN the OrganizaGenda SHALL display the most recent completed attendance date or an explicit indication that no completed attendance exists.
11.2 WHEN an authorized operator filters clients by consumed service, THEN the OrganizaGenda SHALL return clients with a completed attendance for that service.
11.3 WHEN an authorized operator filters clients by a positive number of days without returning, THEN the OrganizaGenda SHALL return clients whose most recent completed attendance is at least that old.
11.4 WHEN an authorized operator opens indicators for a selected period, THEN the OrganizaGenda SHALL display counts of scheduled, confirmed, completed, canceled and no-show appointments whose start falls in that period.
11.5 WHEN an authorized operator opens service consumption indicators for a period, THEN the OrganizaGenda SHALL display completed attendance counts grouped by service for that period.
11.6 THE OrganizaGenda SHALL identify clients with no completed attendance separately from clients eligible for inactivity-based reactivation.

### REQ-12: Canal oficial e modelos de WhatsApp

**User Story:** As a business operator, I want to see WhatsApp readiness, so that communication uses an authorized business channel.

#### Acceptance Criteria
12.1 WHEN an authorized operator opens WhatsApp settings, THEN the OrganizaGenda SHALL display the active business channel identity and its activation status.
12.2 WHEN an authorized operator selects a message model for a communication purpose, THEN the OrganizaGenda SHALL list only models approved for that business channel and purpose.
12.3 IF the business channel is inactive or the selected model is not approved, THEN the OrganizaGenda SHALL block the affected send with a visible explanation.
12.4 WHEN channel activation or model approval changes, THEN the OrganizaGenda SHALL re-evaluate that condition before subsequent sends.
12.5 THE OrganizaGenda SHALL exclude clinical notes, diagnoses and medical records from campaign content and personalization fields.

### REQ-13: Consentimento por finalidade

**User Story:** As a client represented in the application, I want messaging permissions respected by purpose, so that my contact information is not used beyond my authorization.

#### Acceptance Criteria
13.1 WHEN an authorized operator records WhatsApp consent, THEN the OrganizaGenda SHALL require its client, business, destination, purpose, source and authorization date.
13.2 THE OrganizaGenda SHALL record campaign consent separately from reminder consent.
13.3 IF valid consent for the destination and purpose is absent or revoked, THEN the OrganizaGenda SHALL block the corresponding send.
13.4 WHEN an authorized operator records a withdrawal for a purpose, THEN the OrganizaGenda SHALL revoke that permission for subsequent sends, including previously scheduled sends.
13.5 WHEN an authorized operator opens a client's communication permissions, THEN the OrganizaGenda SHALL display the current permission and recorded authorization or withdrawal history for each purpose.
13.6 WHEN consent is checked for a send, THEN the OrganizaGenda SHALL use only permission belonging to the selected client, business, destination and purpose.

### REQ-14: Campanhas pontuais agendadas

**User Story:** As a business operator, I want to schedule a campaign for a selected audience, so that outreach occurs without manual sending at the scheduled time.

#### Acceptance Criteria
14.1 WHEN an authorized operator submits a campaign with an audience, approved campaign model and future send date and time, THEN the OrganizaGenda SHALL schedule that campaign for the active business.
14.2 WHEN an operator reviews a campaign before scheduling it, THEN the OrganizaGenda SHALL display its audience criteria, message model, send time and currently eligible recipient count.
14.3 WHEN a campaign's scheduled time arrives, THEN the OrganizaGenda SHALL send its message only to selected recipients who still satisfy its audience criteria and communication eligibility.
14.4 WHEN an authorized operator cancels a campaign, THEN the OrganizaGenda SHALL stop its messages that have not yet been submitted to the channel.
14.5 IF a campaign submission has no audience, an unapproved model or a send time that is not in the future, THEN the OrganizaGenda SHALL reject scheduling with a visible validation error.

### REQ-15: Reativacao automatica

**User Story:** As a schedule organizer, I want inactivity-based reactivation, so that past clients can be invited to return without repeated manual selection.

#### Acceptance Criteria
15.1 WHEN an authorized operator enables reactivation with a positive whole number of inactivity days and an approved campaign model, THEN the OrganizaGenda SHALL activate that rule for the selected business.
15.2 WHEN an eligible client's last completed attendance reaches the configured inactivity period while reactivation is enabled, THEN the OrganizaGenda SHALL submit that client for automatic reactivation under the campaign eligibility rules.
15.3 IF a client has no completed attendance, THEN the OrganizaGenda SHALL exclude that client from inactivity-based reactivation.
15.4 WHEN a reactivation message is accepted by the channel, THEN the OrganizaGenda SHALL prevent another reactivation for that client and business until a new attendance is completed.
15.5 WHEN a new attendance is completed, THEN the OrganizaGenda SHALL calculate subsequent reactivation eligibility from that attendance.
15.6 WHEN an authorized operator disables reactivation, THEN the OrganizaGenda SHALL stop subsequent automatic reactivation sends for that business.
15.7 IF reactivation eligibility is temporarily blocked by the campaign frequency limit, THEN the OrganizaGenda SHALL keep the client eligible for re-evaluation after that limit expires.

### REQ-16: Frequencia e elegibilidade de campanhas

**User Story:** As a business owner, I want campaign frequency controlled across campaign types, so that clients are not contacted excessively.

#### Acceptance Criteria
16.1 IF a campaign message has been accepted for a client and business within the preceding 168 hours, THEN the OrganizaGenda SHALL block another campaign message for that client and business.
16.2 THE OrganizaGenda SHALL apply the same campaign frequency window jointly to scheduled campaigns and automatic reactivation.
16.3 WHEN multiple campaign sends compete for the same client and business within a restricted window, THEN the OrganizaGenda SHALL submit at most one message to the channel.
16.4 WHEN a campaign send is about to be submitted, THEN the OrganizaGenda SHALL revalidate business authorization, destination, consent, model approval, channel activation, audience eligibility and frequency eligibility.
16.5 IF a campaign attempt has an unknown acceptance result, THEN the OrganizaGenda SHALL block repeat submissions for that client and business until that attempt is reconciled.
16.6 THE OrganizaGenda SHALL exclude appointment reminders from the campaign frequency counter.
16.7 WHEN a scheduled campaign recipient is blocked by frequency or consent restrictions, THEN the OrganizaGenda SHALL record the exclusion reason without silently rescheduling that campaign message.

### REQ-17: Lembretes configuraveis

**User Story:** As a business owner, I want reminders at a configured lead time, so that clients can respond before their appointments.

#### Acceptance Criteria
17.1 WHEN the responsible person enables reminders with a positive whole number of lead-time minutes and an approved reminder model, THEN the OrganizaGenda SHALL apply that configuration to future reminder evaluations for the business.
17.2 WHEN a scheduled or confirmed appointment reaches its configured reminder time before its start, THEN the OrganizaGenda SHALL send one reminder with its business identity, date, time and confirmation and cancellation buttons to its eligible client.
17.3 IF an appointment is created after its configured reminder time, THEN the OrganizaGenda SHALL mark that reminder as skipped rather than send a late reminder.
17.4 IF an appointment is canceled, completed or marked as a no-show before reminder submission, THEN the OrganizaGenda SHALL suppress that reminder.
17.5 WHEN an appointment is rescheduled, THEN the OrganizaGenda SHALL invalidate its previous pending reminder and evaluate one reminder for the new appointment time.
17.6 WHEN reminder delivery is evaluated, THEN the OrganizaGenda SHALL revalidate the current appointment time, state, destination, reminder consent, channel activation and model approval.
17.7 WHEN an authorized operator opens an appointment's communication status, THEN the OrganizaGenda SHALL display whether its reminder is pending, submitted, delivered, failed, skipped or awaiting reconciliation.

### REQ-18: Confirmacao e cancelamento pelo WhatsApp

**User Story:** As a scheduled client, I want to respond using reminder buttons, so that I can confirm or cancel without an application account.

#### Acceptance Criteria
18.1 WHEN a valid confirmation button response arrives before the current appointment start for its scheduled appointment, THEN the OrganizaGenda SHALL mark that appointment confirmed.
18.2 WHEN a valid cancellation button response arrives before the current appointment start for its scheduled or confirmed appointment, THEN the OrganizaGenda SHALL cancel that appointment and release its reservation.
18.3 IF a button response arrives at or after the appointment start, THEN the OrganizaGenda SHALL reject the requested change without altering the appointment.
18.4 IF a response belongs to a reminder invalidated by rescheduling or a changed client destination, THEN the OrganizaGenda SHALL reject that response without changing the current appointment.
18.5 IF a response requests a change to an already completed, canceled or no-show appointment, THEN the OrganizaGenda SHALL preserve its current state.
18.6 WHEN a previously processed button response is received again, THEN the OrganizaGenda SHALL preserve the first result without repeating its state change.
18.7 IF a response cannot be associated with the intended appointment, client and business, THEN the OrganizaGenda SHALL reject it without disclosing appointment information.
18.8 THE OrganizaGenda SHALL exclude free-text replies from automatic confirmation, cancellation and rescheduling decisions.
18.9 WHEN a valid repeated confirmation arrives for an already confirmed appointment, THEN the OrganizaGenda SHALL preserve its confirmed state.

### REQ-19: Rastreabilidade e falhas de comunicacao

**User Story:** As a business operator, I want explicit message outcomes, so that I can distinguish successful communication from failures.

#### Acceptance Criteria
19.1 WHEN an authorized operator opens communication history, THEN the OrganizaGenda SHALL display each message's business, client, purpose, destination, model, attempt time and known outcome.
19.2 IF the channel rejects a message submission, THEN the OrganizaGenda SHALL record the failure and its reported reason without marking the message delivered.
19.3 IF submission acceptance is unknown, THEN the OrganizaGenda SHALL display an awaiting-reconciliation outcome rather than success or definite failure.
19.4 WHEN delivery evidence is received for a submitted message, THEN the OrganizaGenda SHALL update its outcome without creating a duplicate message entry.
19.5 WHEN an eligibility rule blocks a send, THEN the OrganizaGenda SHALL record the applicable exclusion reason for authorized consultation.
19.6 THE OrganizaGenda SHALL distinguish channel acceptance from confirmed delivery in its communication history.

### REQ-20: Feedback e rastreabilidade de operacoes

**User Story:** As a business owner, I want clear operation results and a record of shared changes, so that I can trust the work performed in my business.

#### Acceptance Criteria
20.1 IF a requested change cannot be saved, THEN the OrganizaGenda SHALL display an explicit failure without reporting the change as completed.
20.2 WHEN a form submission fails validation, THEN the OrganizaGenda SHALL display the invalid fields while preserving the operator's non-secret input.
20.3 WHEN an account or WhatsApp response changes an appointment, consent or communication configuration, THEN the OrganizaGenda SHALL record the business, action, actor or response origin, occurrence time and affected record.
20.4 WHEN an authorized operator opens an appointment's change history, THEN the OrganizaGenda SHALL display its recorded changes and their origins.
20.5 WHEN an administrator changes an account or business assignment, THEN the OrganizaGenda SHALL record that administrator, change, affected account or business and occurrence time.

### REQ-21: Experiencia web responsiva

**User Story:** As a registered account holder, I want a clear interface on phones and computers, so that I can organize appointments from my available device.

#### Acceptance Criteria
21.1 THE OrganizaGenda SHALL display its primary interface using white and moss green as the primary visual palette.
21.2 WHEN an account holder uses a phone or desktop viewport, THEN the OrganizaGenda SHALL keep login, date selection, appointment editing, client lookup and message status controls visible and operable without overlapping controls.
21.3 THE OrganizaGenda SHALL identify the active business, selected date and appointment status using text rather than color alone.
21.4 WHEN an agenda date has no appointments, THEN the OrganizaGenda SHALL display an explicit empty state with the selected date.
21.5 WHEN the application is awaiting an operation result, THEN the OrganizaGenda SHALL display a pending state distinct from successful completion.
