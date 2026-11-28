# Painel único para o dia a dia e para conferir cada deploy.
resource "newrelic_one_dashboard" "app" {
  name        = "OrganizaGenda (${var.environment})"
  permissions = "public_read_only"

  page {
    name = "Saúde"

    widget_billboard {
      title  = "Erros 500 (última hora)"
      row    = 1
      column = 1
      width  = 3
      height = 3
      nrql_query {
        query = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'http request finished' AND status >= 500 SINCE 1 hour ago"
      }
      critical = 5
      warning  = 1
    }

    widget_billboard {
      title  = "Erros no navegador (última hora)"
      row    = 1
      column = 4
      width  = 3
      height = 3
      nrql_query {
        query = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'browser error' SINCE 1 hour ago"
      }
      critical = 15
      warning  = 3
    }

    widget_billboard {
      title  = "Requisições por minuto"
      row    = 1
      column = 7
      width  = 3
      height = 3
      nrql_query {
        query = "SELECT rate(count(*), 1 minute) FROM Log WHERE ${local.api} AND message = 'http request finished' SINCE 30 minutes ago"
      }
    }

    widget_billboard {
      title  = "Versão no ar"
      row    = 1
      column = 10
      width  = 3
      height = 3
      nrql_query {
        query = "SELECT latest(service.version) FROM Log WHERE ${local.app} FACET service.name SINCE 1 hour ago"
      }
    }

    widget_line {
      title  = "Respostas por status"
      row    = 4
      column = 1
      width  = 6
      height = 3
      nrql_query {
        query = "SELECT count(*) FROM Log WHERE ${local.api} AND message = 'http request finished' FACET CASES (WHERE status >= 500 AS '5xx', WHERE status >= 400 AND status < 500 AS '4xx', WHERE status < 400 AS '2xx/3xx') TIMESERIES AUTO SINCE 1 day ago"
      }
    }

    widget_line {
      title  = "Tempo de resposta p95 (ms) por rota"
      row    = 4
      column = 7
      width  = 6
      height = 3
      nrql_query {
        query = "SELECT percentile(duration_ms, 95) FROM Log WHERE ${local.api} AND message = 'http request finished' FACET route LIMIT 8 TIMESERIES AUTO SINCE 1 day ago"
      }
    }

    widget_table {
      title  = "Erros do servidor por tipo e rota"
      row    = 7
      column = 1
      width  = 6
      height = 4
      nrql_query {
        query = "SELECT count(*), latest(request_id) AS 'último request_id' FROM Log WHERE ${local.app} AND level = 'ERROR' AND message != 'browser error' FACET message, error.class, error.type, db.constraint, route SINCE 1 day ago LIMIT 50"
      }
    }

    widget_table {
      title  = "Erros no navegador por versão, tela e tipo"
      row    = 7
      column = 7
      width  = 6
      height = 4
      nrql_query {
        query = "SELECT count(*), latest(error.message) AS 'mensagem' FROM Log WHERE ${local.api} AND message = 'browser error' FACET browser.release, browser.route, error.type, browser.kind SINCE 1 day ago LIMIT 50"
      }
    }

    widget_line {
      title  = "Erros por versão publicada"
      row    = 11
      column = 1
      width  = 6
      height = 3
      nrql_query {
        query = "SELECT count(*) FROM Log WHERE ${local.app} AND level = 'ERROR' FACET service.version TIMESERIES AUTO SINCE 7 days ago"
      }
    }

    widget_line {
      title  = "Servidor: CPU, memória e disco (%)"
      row    = 11
      column = 7
      width  = 6
      height = 3
      nrql_query {
        query = "SELECT average(cpuPercent) AS 'CPU', average(memoryUsedPercent) AS 'Memória' FROM SystemSample TIMESERIES AUTO SINCE 1 day ago"
      }
      nrql_query {
        query = "SELECT max(diskUsedPercent) AS 'Disco' FROM StorageSample TIMESERIES AUTO SINCE 1 day ago"
      }
    }
  }
}

output "dashboard_url" {
  value = newrelic_one_dashboard.app.permalink
}
