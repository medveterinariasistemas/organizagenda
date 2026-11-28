variable "account_id" {
  description = "ID numérico da conta New Relic."
  type        = number
}

variable "user_api_key" {
  description = "Chave de API de usuário (começa com NRAK-). Passe por TF_VAR_user_api_key, nunca grave em arquivo versionado."
  type        = string
  sensitive   = true
}

variable "region" {
  description = "Região da conta: US ou EU."
  type        = string
  default     = "US"
  validation {
    condition     = contains(["US", "EU"], var.region)
    error_message = "Use US ou EU."
  }
}

variable "alert_emails" {
  description = "E-mails que recebem os alertas."
  type        = list(string)
  validation {
    condition     = length(var.alert_emails) > 0
    error_message = "Informe pelo menos um e-mail."
  }
}

variable "environment" {
  description = "Valor de deployment.environment nos logs (APP_ENV)."
  type        = string
  default     = "production"
}
