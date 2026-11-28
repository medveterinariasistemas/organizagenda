import { describe, expect, it } from 'vitest'
import { localInput, zonedInstant } from '../src/api/availability'

describe('business-clock date and time conversion', () => {
  it('adds the real business offset without asking for it', () => {
    expect(zonedInstant('2030-01-07T09:00', 'America/Sao_Paulo')).toBe('2030-01-07T09:00:00-03:00')
    expect(zonedInstant('2030-01-07T09:00', 'America/Manaus')).toBe('2030-01-07T09:00:00-04:00')
    expect(zonedInstant('2030-07-01T09:00', 'Europe/Lisbon')).toBe('2030-07-01T09:00:00+01:00')
  })
  it('uses the first occurrence of a repeated hour and rejects skipped or incomplete times', () => {
    expect(zonedInstant('2030-10-27T01:30', 'Europe/Lisbon')).toBe('2030-10-27T01:30:00+01:00')
    expect(zonedInstant('2030-03-31T01:30', 'Europe/Lisbon')).toBe('')
    expect(zonedInstant('2030-01-07', 'America/Sao_Paulo')).toBe('')
    expect(zonedInstant('', 'America/Sao_Paulo')).toBe('')
  })
  it('shows a saved instant on the business clock', () => {
    expect(localInput('2030-01-07T12:00:00Z', 'America/Sao_Paulo')).toBe('2030-01-07T09:00')
    expect(localInput('invalid', 'America/Sao_Paulo')).toBe('')
  })
})
