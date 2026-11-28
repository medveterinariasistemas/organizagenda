import type { ReactNode } from 'react'

type Tone = 'light' | 'dark'

/** Símbolo: bloco de marca com três faixas de agenda e um horário confirmado. */
function Mark({ size, tone }: { size: number; tone: Tone }) {
  const tile = tone === 'light' ? '#ffffff' : '#2152e5'
  const ink = tone === 'light' ? '#2152e5' : '#ffffff'
  return <svg className="logo-mark" width={size} height={size} viewBox="0 0 32 32" aria-hidden="true" focusable="false">
    <rect width="32" height="32" rx="8" fill={tile} />
    <rect x="8" y="9" width="11" height="3" rx="1.5" fill={ink} />
    <rect x="8" y="14.5" width="16" height="3" rx="1.5" fill={ink} opacity=".55" />
    <rect x="8" y="20" width="8" height="3" rx="1.5" fill={ink} />
    <circle cx="21.5" cy="21.5" r="2.5" fill={ink} />
  </svg>
}

export function Logo({ tone, mark = 28, labelled = true }: { tone: Tone; mark?: number; labelled?: boolean }) {
  return <span className={`logo logo--${tone}`} {...(labelled ? { role: 'img', 'aria-label': 'Ganiza' } : { 'aria-hidden': true })}>
    <Mark size={mark} tone={tone} />
    <span className="logo-word">Ganiza<span className="logo-word-accent">.</span></span>
  </span>
}

function OfferIcon({ children }: { children: ReactNode }) {
  return <span className="auth-offer-icon"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
    {children}
  </svg></span>
}

export function BrandPitch({ tone }: { tone: Tone }) {
  return <div className={`auth-pitch auth-pitch--${tone}`}>
    <Logo tone={tone} mark={36} />
    <p className="auth-pitch-lead">A agenda e as clientes de quem atende, com a equipe à vista de quem administra.</p>
    <ul className="auth-offers">
      <li>
        <OfferIcon><path d="M8 3v4m8-4v4M3 10h18M5 5h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2" /></OfferIcon>
        <span>A agenda do dia, com cada atendimento.</span>
      </li>
      <li>
        <OfferIcon><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2m20 0v-2a4 4 0 0 0-3-3.87M15 3.13a4 4 0 0 1 0 7.75M13 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0" /></OfferIcon>
        <span>As clientes de quem está na agenda.</span>
      </li>
      <li>
        <OfferIcon><path d="M4 3v18h17M8 16v-5m5 5V7m5 9v-8" /></OfferIcon>
        <span>A gestão das profissionais, para a responsável.</span>
      </li>
    </ul>
  </div>
}
