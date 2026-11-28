import { describe, expect, it } from 'vitest'
import { formatMoney, formatPhone, initials, parseMoney, sinceText, nextLabel, periodPresets } from '../src/format'

describe('display formatting', () => {
  it('formats Brazilian phones and keeps others as E.164', () => {
    expect(formatPhone('+5527998001234')).toBe('(27) 99800-1234')
    expect(formatPhone('+552733334444')).toBe('(27) 3333-4444')
    expect(formatPhone('+351912345678')).toBe('+351912345678')
  })
  it('parses and formats money in cents', () => {
    expect(parseMoney('80')).toBe(8000)
    expect(parseMoney('80,5')).toBe(8050)
    expect(parseMoney('R$ 1.234,56')).toBe(123456)
    expect(parseMoney('80.50')).toBe(8050)
    expect(parseMoney('abc')).toBeNull()
    expect(formatMoney(123456).replace(/\s/g, ' ')).toBe('R$ 1.234,56')
  })
  it('summarizes names and elapsed time', () => {
    expect(initials('Studio Bella Unhas')).toBe('SB')
    expect(initials('Ana')).toBe('A')
    const now = Date.parse('2026-11-24T12:00:00Z')
    expect(sinceText('2026-11-24T08:00:00Z', now)).toBe('hoje')
    expect(sinceText('2026-11-12T12:00:00Z', now)).toBe('há 12 dias')
    expect(sinceText('2026-05-24T12:00:00Z', now)).toBe('há 6 meses')
  })
})

describe('nextLabel', () => {
  const now = new Date('2026-11-24T23:30:00Z') // 20:30 em São Paulo
  it('names today and tomorrow in the business clock and dates the rest', () => {
    expect(nextLabel('2026-11-24T22:00:00-03:00', 'America/Sao_Paulo', now)).toBe('hoje, 22:00')
    expect(nextLabel('2026-11-25T10:00:00-03:00', 'America/Sao_Paulo', now)).toBe('amanhã, 10:00')
    expect(nextLabel('2026-12-02T09:30:00-03:00', 'America/Sao_Paulo', now)).toMatch(/^qua\.? 02\/12, 09:30$/)
  })
})

describe('periodPresets', () => {
  it('builds inclusive ranges for today, last 7 days, this month and last month', () => {
    expect(periodPresets('2026-03-10')).toEqual({
      today: { from: '2026-03-10', to: '2026-03-10' },
      week: { from: '2026-03-04', to: '2026-03-10' },
      month: { from: '2026-03-01', to: '2026-03-31' },
      previous: { from: '2026-02-01', to: '2026-02-28' },
    })
    expect(periodPresets('2026-01-05').previous).toEqual({ from: '2025-12-01', to: '2025-12-31' })
    expect(periodPresets('2028-02-15').month.to).toBe('2028-02-29')
  })
})

describe('WhatsApp confirmation', () => {
  it('writes the time in the business clock with the personal link and the change deadline', async () => {
    const { confirmationMessage, whatsappUrl } = await import('../src/format')
    const message = confirmationMessage({
      clientName: 'Maria Souza', serviceName: 'Manicure', professionalName: 'Carla', businessName: 'Studio Bella',
      start: '2026-12-03T13:00:00Z', timezone: 'America/Sao_Paulo', manageUrl: 'https://app.test/reserva/abc', cutoffHours: 24,
    })
    expect(message).toContain('Olá, Maria!')
    expect(message).toContain('quinta-feira, 03/12 às 10:00')
    expect(message).toContain('(até 24h antes)')
    expect(message).toContain('https://app.test/reserva/abc')
    expect(whatsappUrl('+5527998001234', 'Oi & tchau')).toBe('https://wa.me/5527998001234?text=Oi%20%26%20tchau')
    expect(whatsappUrl(undefined, 'Oi')).toBe('https://wa.me/?text=Oi')
  })
})
