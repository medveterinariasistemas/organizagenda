import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { ApiError } from '../api/client'
import type { SignupKind } from '../api/growth'
import { errorMessage, useAuth } from '../auth'
import { BrandPitch } from '../brand/Logo'
import { ErrorState } from '../components/feedback'
import { Form, InputField, SubmitButton } from '../components/form'
import { Icon } from '../components/Icon'

/** Fuso do navegador quando é um fuso brasileiro conhecido; senão, horário de Brasília. */
export function defaultTimezone() {
  try {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
    return /^America\/(Sao_Paulo|Bahia|Fortaleza|Recife|Maceio|Belem|Araguaina|Manaus|Cuiaba|Campo_Grande|Porto_Velho|Boa_Vista|Rio_Branco|Noronha|Santarem|Eirunepe)$/.test(zone)
      ? zone : 'America/Sao_Paulo'
  } catch { return 'America/Sao_Paulo' }
}

function signupError(error: unknown) {
  if (error instanceof ApiError && error.problem?.code === 'duplicate_login') return 'Esse login já está em uso. Escolha outro.'
  if (error instanceof ApiError && (error.status === 422 || error.status === 400)) return 'Confira os dados: nome, login (ao menos 3 caracteres, sem espaços) e senha de pelo menos 12 caracteres.'
  return errorMessage(error)
}

const kinds: Array<{ kind: SignupKind; title: string; text: string }> = [
  { kind: 'owner', title: 'Tenho um negócio', text: 'Salão, clínica, estúdio… Organize a agenda da equipe e, se quiser, contrate uma organizadora.' },
  { kind: 'organizer', title: 'Sou organizadora de agendas', text: 'Cuido da agenda e do marketing de outros negócios e quero oferecer meu serviço.' },
]

/** Cadastro self-service: a responsável cria a conta e o negócio; a organizadora cria só a conta. */
export function Signup() {
  const { signup, emailSignup, provider } = useAuth()
  const email = provider === 'supabase'
  const [confirmEmail, setConfirmEmail] = useState('')
  const navigate = useNavigate()
  const [kind, setKind] = useState<SignupKind>('owner')
  const [name, setName] = useState('')
  const [businessName, setBusinessName] = useState('')
  const [login, setLogin] = useState('')
  const [password, setPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [terms, setTerms] = useState(false)
  const [invalid, setInvalid] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const validLogin = email
    ? /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(login.trim())
    : /^[a-z0-9][a-z0-9._@+-]{2,253}$/.test(login.trim().toLowerCase())
  const validPassword = Array.from(password).length >= 12 && new TextEncoder().encode(password).length <= 1024
  const problems = {
    name: !name.trim() ? 'Informe seu nome.' : undefined,
    business: kind === 'owner' && !businessName.trim() ? 'Informe o nome do negócio.' : undefined,
    login: !validLogin ? (email ? 'Informe um e-mail válido.' : 'Use ao menos 3 caracteres: letras, números, ponto, hífen, @ ou +. Pode ser seu e-mail.') : undefined,
    password: !validPassword ? 'Use ao menos 12 caracteres.' : undefined,
    confirmation: confirmation !== password ? 'As senhas não conferem.' : undefined,
    terms: !terms ? 'Aceite os termos para continuar.' : undefined,
  }
  if (confirmEmail) return <div className="auth-layout">
    <aside className="auth-story"><BrandPitch tone="light" /></aside>
    <section className="identity-panel signup-panel" aria-labelledby="confirm-title">
      <h1 id="confirm-title">Confirme seu e-mail</h1>
      <p role="status" className="notice notice--success">Enviamos um link para <strong>{confirmEmail}</strong>. Abra o e-mail e toque em “Confirmar” para entrar no Ganiza{kind === 'owner' ? ' e configurar seu negócio' : ''}.</p>
      <p className="field-hint">Não chegou em alguns minutos? Confira o spam ou cadastre-se de novo com o mesmo e-mail.</p>
      <p className="auth-switch"><Link to="/">Voltar para o login</Link></p>
    </section>
  </div>
  return <div className="auth-layout">
    <aside className="auth-story"><BrandPitch tone="light" /></aside>
    <section className="identity-panel signup-panel" aria-labelledby="signup-title">
      <div className="auth-pitch-compact"><BrandPitch tone="dark" /></div>
      <h1 id="signup-title">Crie sua conta</h1>
      <p>Leva um minuto. Depois, um passo a passo ajuda a deixar tudo pronto.</p>
      {error !== undefined && <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}>
        <p>{signupError(error)}</p>
      </ErrorState>}
      <Form legend="Cadastro" aria-label="Criar conta" noValidate pending={pending} pendingLabel="Criando sua conta…" onSubmit={() => {
        setInvalid(true)
        if (Object.values(problems).some(Boolean)) return
        setPending(true); setError(undefined)
        if (email) {
          void emailSignup({
            kind, name: name.trim(), email: login.trim(), password,
            business_name: kind === 'owner' ? businessName.trim() : '', timezone: defaultTimezone(),
          }).then(result => {
            if (result === 'confirm-email') { setConfirmEmail(login.trim().toLowerCase()); setPending(false) }
            else void navigate('/', { replace: true })
          }).catch((failure: unknown) => { setError(failure); setPending(false) })
          return
        }
        void signup({
          kind, name: name.trim(), login: login.trim().toLowerCase(), password, accept_terms: true,
          business_name: kind === 'owner' ? businessName.trim() : '', timezone: defaultTimezone(),
        }).then(result => {
          void navigate(result.business_id ? `/businesses/${result.business_id}/agenda` : '/convites', { replace: true })
        }).catch((failure: unknown) => { setError(failure); setPending(false) })
      }}>
        <div className="signup-kinds" role="radiogroup" aria-label="Como você vai usar">
          {kinds.map(item => <button key={item.kind} type="button" role="radio" aria-checked={kind === item.kind}
            className="signup-kind" onClick={() => setKind(item.kind)}>
            <span className="signup-kind-check" aria-hidden="true">{kind === item.kind && <Icon name="check" />}</span>
            <strong>{item.title}</strong><span>{item.text}</span>
          </button>)}
        </div>
        <InputField label="Seu nome" autoComplete="name" required value={name} onChange={event => setName(event.target.value)}
          error={invalid ? problems.name : undefined} />
        {kind === 'owner' && <InputField label="Nome do negócio" required value={businessName} onChange={event => setBusinessName(event.target.value)}
          hint="Aparece para as clientes no link de agendamento." error={invalid ? problems.business : undefined} />}
        {email ? <InputField label="E-mail" type="email" autoComplete="email" required value={login} onChange={event => setLogin(event.target.value)}
          hint="Você vai usar para entrar. Enviaremos um link de confirmação." error={invalid ? problems.login : undefined} />
          : <InputField label="Login" autoComplete="username" required value={login} onChange={event => setLogin(event.target.value)}
          hint="Você vai usar para entrar. Pode ser seu e-mail." error={invalid ? problems.login : undefined} />}
        <InputField label="Senha" type="password" autoComplete="new-password" required value={password}
          onChange={event => setPassword(event.target.value)} hint="No mínimo 12 caracteres." error={invalid ? problems.password : undefined} />
        <InputField label="Confirme a senha" type="password" autoComplete="new-password" required value={confirmation}
          onChange={event => setConfirmation(event.target.value)} error={invalid ? problems.confirmation : undefined} />
        <label className="toggle-row">
          <input type="checkbox" checked={terms} onChange={event => setTerms(event.target.checked)} />
          <span>Li e aceito os termos de uso e a política de privacidade.</span>
        </label>
        {invalid && problems.terms && <p className="field-error">{problems.terms}</p>}
        <SubmitButton pending={pending} pendingLabel="Criando…">Criar conta</SubmitButton>
      </Form>
      <p className="auth-switch">Já tem conta? <Link to="/">Entrar</Link></p>
    </section>
  </div>
}
