locals {
  # Todo log da aplicação passa por aqui: só produção, só os nossos serviços.
  app  = "service.name IN ('organizagenda-api', 'organizagenda-worker') AND deployment.environment = '${var.environment}'"
  api  = "service.name = 'organizagenda-api' AND deployment.environment = '${var.environment}'"

  # Condições por contagem de eventos de log. window = janela somada (segundos).
  counts = {
    api_5xx = {
      name        = "API respondendo com erro 500"
      description = "Requisições com status 5xx. Veja error.type, route e request_id nos logs 'API operation failed'."
      query       = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'http request finished' AND status >= 500"
      window      = 300
      warning     = 1
      critical    = 5
    }
    panic = {
      name        = "Panic no servidor"
      description = "Uma requisição derrubou o handler. error.stack mostra função e linha."
      query       = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'request panic'"
      window      = 60
      warning     = null
      critical    = 1
    }
    server_errors = {
      name        = "Erros internos (API e worker)"
      description = "Qualquer evento ERROR do servidor, fora os relatórios do navegador."
      query       = "SELECT count(*) FROM Log WHERE ${local.app} AND level = 'ERROR' AND message != 'browser error'"
      window      = 600
      warning     = 3
      critical    = 10
    }
    database = {
      name        = "Banco de dados indisponível"
      description = "O snapshot operacional (a cada 30 s) não alcançou o PostgreSQL."
      query       = "SELECT count(*) FROM Log WHERE ${local.app} AND message = 'operational snapshot unavailable'"
      window      = 120
      warning     = null
      critical    = 2
    }
    worker = {
      name        = "Falhas no envio automático (worker)"
      description = "Jobs de mensagens/lembretes falhando. Veja kind e reason."
      query       = "SELECT count(*) FROM Log WHERE ${local.app} AND message = 'automation processing failed'"
      window      = 900
      warning     = 1
      critical    = 5
    }
    chunk = {
      name        = "Telas não carregam depois do deploy"
      description = "Navegadores pedindo arquivos do app que não existem mais (cache/CDN ou deploy incompleto)."
      query       = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'browser error' AND browser.kind = 'chunk'"
      window      = 900
      warning     = 10
      critical    = 30
    }
    login_abuse = {
      name        = "Muitas tentativas de login bloqueadas"
      description = "Respostas 429 no login: tentativa de adivinhar senhas ou rede compartilhando IP."
      query       = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'http request finished' AND route = 'POST /api/v1/sessions' AND status = 429"
      window      = 900
      warning     = 10
      critical    = 50
    }
  }
}

resource "newrelic_alert_policy" "app" {
  name                = "OrganizaGenda (${var.environment})"
  incident_preference = "PER_CONDITION_AND_TARGET"
}

resource "newrelic_nrql_alert_condition" "count" {
  for_each = local.counts

  policy_id                    = newrelic_alert_policy.app.id
  type                         = "static"
  name                         = each.value.name
  description                  = each.value.description
  enabled                      = true
  violation_time_limit_seconds = 86400

  nrql {
    query = each.value.query
  }

  # Eventos raros: o timer fecha a janela mesmo sem chegar log novo; janela vazia vale zero.
  aggregation_method = "event_timer"
  aggregation_timer  = 60
  aggregation_window = each.value.window
  fill_option        = "static"
  fill_value         = 0

  critical {
    operator              = "above_or_equals"
    threshold             = each.value.critical
    threshold_duration    = each.value.window
    threshold_occurrences = "AT_LEAST_ONCE"
  }

  dynamic "warning" {
    for_each = each.value.warning == null ? [] : [each.value.warning]
    content {
      operator              = "above_or_equals"
      threshold             = warning.value
      threshold_duration    = each.value.window
      threshold_occurrences = "AT_LEAST_ONCE"
    }
  }
}

# Erros do navegador separados por versão publicada: uma versão nova com
# problema abre um incidente próprio logo depois do deploy.
resource "newrelic_nrql_alert_condition" "browser_by_release" {
  policy_id                    = newrelic_alert_policy.app.id
  type                         = "static"
  name                         = "Erros no navegador por versão"
  description                  = "Erros de JavaScript e telas quebradas, por browser.release. Agrupe por error.type e browser.route para achar a causa."
  enabled                      = true
  violation_time_limit_seconds = 86400

  nrql {
    query = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'browser error' AND browser.kind != 'chunk' FACET browser.release"
  }

  aggregation_method = "event_timer"
  aggregation_timer  = 60
  aggregation_window = 900

  critical {
    operator              = "above_or_equals"
    threshold             = 15
    threshold_duration    = 900
    threshold_occurrences = "AT_LEAST_ONCE"
  }

  warning {
    operator              = "above_or_equals"
    threshold             = 3
    threshold_duration    = 900
    threshold_occurrences = "AT_LEAST_ONCE"
  }
}

# Silêncio: API e worker gravam um snapshot a cada 30 s. Sem nenhum por 5 min,
# o processo caiu (ou o envio de logs parou).
resource "newrelic_nrql_alert_condition" "silence" {
  policy_id                    = newrelic_alert_policy.app.id
  type                         = "static"
  name                         = "API ou worker sem sinal"
  description                  = "Nenhum 'operational snapshot' em 5 minutos para o serviço indicado."
  enabled                      = true
  violation_time_limit_seconds = 86400

  nrql {
    query = "SELECT count(*) FROM Log WHERE ${local.app} AND message LIKE 'operational snapshot%' FACET service.name"
  }

  aggregation_method             = "event_flow"
  aggregation_delay              = 120
  aggregation_window             = 60
  expiration_duration            = 300
  open_violation_on_expiration   = true
  close_violations_on_expiration = true

  critical {
    operator              = "below"
    threshold             = 1
    threshold_duration    = 300
    threshold_occurrences = "ALL"
  }
}

# Do agente de infraestrutura: o banco e os logs moram no mesmo disco.
resource "newrelic_nrql_alert_condition" "disk" {
  policy_id                    = newrelic_alert_policy.app.id
  type                         = "static"
  name                         = "Disco do servidor quase cheio"
  description                  = "Uso do disco acima do limite em algum ponto de montagem."
  enabled                      = true
  violation_time_limit_seconds = 86400

  nrql {
    query = "SELECT max(diskUsedPercent) FROM StorageSample FACET entityName, mountPoint"
  }

  aggregation_method = "event_flow"
  aggregation_delay  = 120
  aggregation_window = 300

  critical {
    operator              = "above"
    threshold             = 92
    threshold_duration    = 600
    threshold_occurrences = "ALL"
  }

  warning {
    operator              = "above"
    threshold             = 85
    threshold_duration    = 600
    threshold_occurrences = "ALL"
  }
}

resource "newrelic_notification_destination" "email" {
  name = "OrganizaGenda - e-mail da equipe"
  type = "EMAIL"

  property {
    key   = "email"
    value = join(",", var.alert_emails)
  }
}

resource "newrelic_notification_channel" "email" {
  name           = "OrganizaGenda - alertas por e-mail"
  type           = "EMAIL"
  destination_id = newrelic_notification_destination.email.id
  product        = "IINT"

  property {
    key   = "subject"
    value = "[OrganizaGenda] {{ issueTitle }}"
  }
}

resource "newrelic_workflow" "app" {
  name                  = "OrganizaGenda (${var.environment})"
  muting_rules_handling = "NOTIFY_ALL_ISSUES"

  issues_filter {
    name = "Política do OrganizaGenda"
    type = "FILTER"

    predicate {
      attribute = "labels.policyIds"
      operator  = "EXACTLY_MATCHES"
      values    = [newrelic_alert_policy.app.id]
    }
  }

  destination {
    channel_id = newrelic_notification_channel.email.id
  }
}
