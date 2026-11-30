import { businessDate, businessInstant } from './api/agenda'
/** Exibe telefones E.164 de forma legível. Números brasileiros: (27) 99800-0000. */
export function formatPhone(value: string | undefined | null): string {
  if (!value) return ''
  const digits = value.replace(/\D/g, '')
  if (value.startsWith('+55') && (digits.length === 12 || digits.length === 13)) {
    const area = digits.slice(2, 4)
    const local = digits.slice(4)
    const split = local.length - 4
    return `(${area}) ${local.slice(0, split)}-${local.slice(split)}`
  }
  return value
}

/** Aceita "(27) 99800-1234" e assume +55 quando não há código do país. */
export function publicPhone(input: string) {
  const trimmed = input.trim()
  if (!trimmed) return ''
  if (trimmed.startsWith('+')) return trimmed
  const digits = trimmed.replace(/\D/g, '')
  return digits ? `+55${digits}` : trimmed
}

/** Telefone digitado: brasileiro com DDD (10 ou 11 dígitos) ou internacional com +. */
export function isPhoneInput(input: string) {
  const trimmed = input.trim()
  const digits = trimmed.replace(/\D/g, '')
  if (trimmed.startsWith('+')) return /^\+[1-9][0-9]{7,14}$/.test(trimmed.replace(/[\s().-]/g, ''))
  return /^[\d\s().-]+$/.test(trimmed) && (digits.length === 10 || digits.length === 11)
}

const money = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' })
/** Centavos → "R$ 1.234,56". */
export function formatMoney(cents: number): string {
  return money.format(cents / 100)
}

/** "120" → "R$ 1,20"; aceita "45", "45,9", "45,90", "1.234,50". Retorna null se inválido. */
export function parseMoney(text: string): number | null {
  const raw = text.trim().replace(/^R\$\s?/, '')
  // "1.234,50" (milhar com ponto) ou "80.50" (decimal com ponto, sem vírgula).
  const clean = raw.includes(',') ? raw.replace(/\./g, '').replace(',', '.') : /^\d+\.\d{1,2}$/.test(raw) ? raw : raw.replace(/\./g, '')
  if (!/^\d{1,7}(?:\.\d{1,2})?$/.test(clean)) return null
  return Math.round(Number(clean) * 100)
}

/** Centavos → texto editável "45,90". */
export function moneyInput(cents: number): string {
  return (cents / 100).toFixed(2).replace('.', ',')
}

/** Iniciais de um nome (até duas letras). */
export function initials(name: string) {
  const words = name.trim().split(/\s+/).filter(word => /^[\p{L}\p{N}]/u.test(word) && word.length > 2)
  const letters = (words.length ? words : [name]).slice(0, 2).map(word => Array.from(word)[0] ?? '')
  return letters.join('').toLocaleUpperCase('pt-BR')
}

/** "hoje", "ontem", "há 12 dias", "há 3 meses" — relativo ao instante atual. */
export function sinceText(instant: string, now = Date.now()): string {
  const days = Math.floor((now - Date.parse(instant)) / 86_400_000)
  if (!Number.isFinite(days) || days < 0) return ''
  if (days === 0) return 'hoje'
  if (days === 1) return 'ontem'
  if (days < 60) return `há ${days} dias`
  const months = Math.floor(days / 30)
  if (months < 24) return `há ${months} meses`
  return `há ${Math.floor(days / 365)} anos`
}

/** "15/01/2025" no fuso informado. */
export function dayText(instant: string, timezone: string): string {
  return new Intl.DateTimeFormat('pt-BR', { dateStyle: 'short', timeZone: timezone }).format(new Date(instant))
}

/** "hoje, 10:00", "amanhã, 10:00" ou "qua., 02/12, 10:00" no fuso do negócio. */
export function nextLabel(start: string, timezone: string, now = new Date()) {
  const local = businessInstant(start, timezone)
  const day = local.slice(0, 10)
  const today = businessDate(now, timezone)
  const tomorrow = businessDate(new Date(Date.parse(`${today}T12:00:00Z`) + 86_400_000), 'UTC')
  const clock = local.slice(11, 16)
  if (day === today) return `hoje, ${clock}`
  if (day === tomorrow) return `amanhã, ${clock}`
  const weekday = new Intl.DateTimeFormat('pt-BR', { weekday: 'short', timeZone: 'UTC' }).format(new Date(`${day}T12:00:00Z`))
  return `${weekday} ${day.slice(8, 10)}/${day.slice(5, 7)}, ${clock}`
}


/** Períodos rápidos com o último dia incluído, a partir de "hoje" no fuso do negócio. */
export function periodPresets(today: string) {
  const [year, month] = today.split('-').map(Number) as [number, number]
  const iso = (value: Date) => value.toISOString().slice(0, 10)
  const monthStart = (y: number, m: number) => iso(new Date(Date.UTC(y, m - 1, 1, 12)))
  const monthEnd = (y: number, m: number) => iso(new Date(Date.UTC(y, m, 0, 12)))
  const weekStart = new Date(`${today}T12:00:00Z`); weekStart.setUTCDate(weekStart.getUTCDate() - 6)
  return {
    today: { from: today, to: today },
    week: { from: iso(weekStart), to: today },
    month: { from: monthStart(year, month), to: monthEnd(year, month) },
    previous: { from: monthStart(month === 1 ? year - 1 : year, month === 1 ? 12 : month - 1), to: monthEnd(month === 1 ? year - 1 : year, month === 1 ? 12 : month - 1) },
  }
}

/** "quinta-feira, 03/12 às 10:00" no fuso do negócio. */
export function longStart(start: string, timezone: string) {
  const local = businessInstant(start, timezone)
  const day = local.slice(0, 10)
  const weekday = new Intl.DateTimeFormat('pt-BR', { weekday: 'long', timeZone: 'UTC' }).format(new Date(`${day}T12:00:00Z`))
  return `${weekday}, ${day.slice(8, 10)}/${day.slice(5, 7)} às ${local.slice(11, 16)}`
}

/** Mensagem pronta de confirmação para a equipe enviar pelo WhatsApp. */
export function confirmationMessage(input: {
  clientName: string; serviceName: string; professionalName: string; businessName: string
  start: string; timezone: string; manageUrl: string; cutoffHours: number
}) {
  const first = input.clientName.trim().split(/\s+/)[0] ?? ''
  const limit = input.cutoffHours > 0 ? ` (até ${input.cutoffHours}h antes)` : ''
  return `Olá${first ? `, ${first}` : ''}! Seu horário de ${input.serviceName} com ${input.professionalName} na ${input.businessName} ` +
    `está marcado para ${longStart(input.start, input.timezone)}.\n\nPode confirmar respondendo esta mensagem? ` +
    `Se precisar remarcar ou cancelar${limit}, é por aqui: ${input.manageUrl}`
}

/** Endereço wa.me com a mensagem; sem telefone, o WhatsApp pede para escolher o contato. */
export function whatsappUrl(phone: string | undefined, message: string) {
  const digits = (phone ?? '').replace(/\D/g, '')
  return `https://wa.me/${digits}?text=${encodeURIComponent(message)}`
}
