import { createClient, type SupabaseClient } from '@supabase/supabase-js'

let client: SupabaseClient | null = null
let key = ''

/**
 * Cliente do Supabase Auth do projeto informado pela API. Fluxo "implicit": os links
 * de confirmação, convite e nova senha voltam com o token no fragmento da URL, que
 * o próprio cliente lê e apaga.
 */
export function supabaseClient(url: string, publishableKey: string): SupabaseClient {
  const wanted = `${url}|${publishableKey}`
  if (!client || key !== wanted) {
    client = createClient(url, publishableKey, {
      auth: { flowType: 'implicit', persistSession: true, autoRefreshToken: true, detectSessionInUrl: true, storageKey: 'ganiza-auth' },
    })
    key = wanted
  }
  return client
}

/** Mensagens do Supabase Auth em português. */
export function supabaseErrorText(error: unknown): string {
  const code = typeof error === 'object' && error && 'code' in error ? String((error as { code: unknown }).code) : ''
  const message = typeof error === 'object' && error && 'message' in error ? String((error as { message: unknown }).message) : ''
  switch (code) {
    case 'invalid_credentials': return 'E-mail ou senha inválidos. Confira os dados e tente novamente.'
    case 'email_not_confirmed': return 'Confirme seu e-mail antes de entrar. Procure a mensagem que enviamos (veja também o spam).'
    case 'user_already_exists':
    case 'email_exists': return 'Já existe uma conta com esse e-mail. Entre ou use "Esqueci minha senha".'
    case 'weak_password': return 'Senha fraca. Use ao menos 12 caracteres, misturando letras e números.'
    case 'same_password': return 'A nova senha precisa ser diferente da anterior.'
    case 'over_email_send_rate_limit':
    case 'over_request_rate_limit': return 'Muitas tentativas em pouco tempo. Aguarde alguns minutos.'
    case 'email_address_invalid': return 'Esse e-mail não é válido.'
    case 'signup_disabled': return 'Novos cadastros estão desativados no momento.'
    case 'otp_expired': return 'O link expirou ou já foi usado. Peça um novo.'
  }
  if (/fetch|network/i.test(message)) return 'Não foi possível falar com o serviço de login. Verifique sua conexão.'
  return 'Não foi possível concluir agora. Tente novamente.'
}
