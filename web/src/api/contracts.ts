export type Guard<T> = (value: unknown) => value is T

export interface Problem {
  type: string
  title: string
  status: number
  code: string
  request_id: string
  detail?: string
  field_errors?: Record<string, string>
  conflicts?: Array<{ id: string; start: string; end: string }>
}

export interface Page<T> {
  items: T[]
  next_cursor?: string
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export const isID: Guard<string> = (value): value is string =>
  typeof value === 'string' &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(value)

export const isVersion: Guard<number> = (value): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value > 0

export const isInstant: Guard<string> = (value): value is string => {
  if (typeof value !== 'string') return false
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.\d+)?(?:Z|[+-](\d{2}):(\d{2}))$/.exec(value)
  if (!match) return false
  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  const leapYear = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)
  const monthDays = [31, leapYear ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
  const maxDay = monthDays[month - 1]
  return maxDay !== undefined && day >= 1 && day <= maxDay &&
    Number(match[4]) < 24 && Number(match[5]) < 60 && Number(match[6]) < 60 &&
    (match[7] === undefined || Number(match[7]) < 24) &&
    (match[8] === undefined || Number(match[8]) < 60) &&
    Number.isFinite(Date.parse(value))
}

export const isProblem: Guard<Problem> = (value): value is Problem =>
  isRecord(value) &&
  typeof value.type === 'string' &&
  typeof value.title === 'string' &&
  typeof value.status === 'number' &&
  Number.isInteger(value.status) &&
  value.status >= 400 &&
  value.status <= 599 &&
  typeof value.code === 'string' &&
  typeof value.request_id === 'string' &&
  value.request_id.length > 0 &&
  (value.detail === undefined || typeof value.detail === 'string') &&
  (value.field_errors === undefined || (isRecord(value.field_errors) &&
    Object.values(value.field_errors).every((error) => typeof error === 'string'))) &&
  (value.conflicts === undefined || (Array.isArray(value.conflicts) &&
    value.conflicts.every((conflict: unknown) =>
      isRecord(conflict) && isID(conflict.id) &&
      isInstant(conflict.start) && isInstant(conflict.end) &&
      Date.parse(conflict.start) < Date.parse(conflict.end))))

export function isPage<T>(isItem: Guard<T>): Guard<Page<T>> {
  return (value): value is Page<T> =>
    isRecord(value) &&
    Array.isArray(value.items) &&
    value.items.every((item: unknown) => isItem(item)) &&
    (value.next_cursor === undefined || typeof value.next_cursor === 'string')
}
