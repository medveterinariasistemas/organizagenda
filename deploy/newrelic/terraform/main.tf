# Alertas e painel do OrganizaGenda no New Relic, como código.
# Uso: veja deploy/newrelic/README.md (terraform init / plan / apply).

terraform {
  required_version = ">= 1.5"
  required_providers {
    newrelic = {
      source  = "newrelic/newrelic"
      version = "~> 3.80"
    }
  }
}

provider "newrelic" {
  account_id = var.account_id
  api_key    = var.user_api_key # chave de USUÁRIO (NRAK-...), não a de licença
  region     = var.region
}
