import { expect, test, type Page } from '@playwright/test'

interface Fixture {
  catalogLogin: string
  catalogPassword: string
  catalogBusinessId: string
  catalogBusinessName: string
  catalogSecondId: string
  catalogSecondName: string
  otherBusinessId: string
  availabilityProfessionalId: string
  availabilityOtherId: string
  availabilityServiceId: string
  availabilityReservationId: string
}
test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
const utc = (value: string) => new Date(value).toISOString().replace('.000Z', 'Z')

test('real weekly hours, independent blocks, reservation conflicts, stale review and scoped availability', async ({ page }, info) => {
  test.setTimeout(120_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use npm run test:e2e with explicit isolated PostgreSQL opt-in')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture?.availabilityProfessionalId) throw new Error('Missing independent availability fixture')
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  const base = `/api/v1/businesses/${fixture.catalogBusinessId}`
  const weekPath = `${base}/professionals/${fixture.availabilityProfessionalId}/working-intervals`
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByRole('link', { name: `${fixture.catalogBusinessName} Fuso: America/Sao_Paulo` }).click()
  await page.goto(`/businesses/${fixture.catalogBusinessId}/availability`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(fixture.catalogBusinessName)
  await expect(page.getByRole('main')).toBeFocused()
  await page.getByLabel('Profissional', { exact: true }).selectOption(fixture.availabilityProfessionalId)
  await expect(page.getByLabel('Início Segunda-feira 1')).toHaveValue('09:00')
  await expect(page.getByLabel('Fim Segunda-feira 1')).toHaveValue('18:00')
  await fits(page)

  await page.getByLabel('Fim Segunda-feira 1').fill('09:00')
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  await expect(page.getByLabel('Fim Segunda-feira 1')).toHaveAttribute('aria-invalid', 'true')
  // O foco vai para o campo com problema.
  await expect(page.getByLabel('Fim Segunda-feira 1')).toBeFocused()
  await expect(page.getByRole('alert')).toContainText('Revise os horários de Segunda-feira')
  await page.getByLabel('Fim Segunda-feira 1').fill('24:00')
  let release!: () => void
  let arrived!: () => void
  const gate = new Promise<void>(resolve => { release = resolve })
  const reached = new Promise<void>(resolve => { arrived = resolve })
  await page.route(weekPath, async route => {
    if (route.request().method() === 'PUT') { arrived(); await gate }
    await route.continue()
  })
  const saved = page.waitForResponse(response => response.url().endsWith(weekPath) && response.request().method() === 'PUT')
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  await reached
  await expect(page.getByRole('form', { name: 'Editar semana' })).toHaveAttribute('aria-busy', 'true')
  await expect(page.getByRole('button', { name: 'Salvando…', exact: true })).toBeDisabled()
  await expect(page.getByText('Semana salva com sucesso.', { exact: true })).toHaveCount(0)
  release()
  expect((await saved).status()).toBe(200)
  await page.unroute(weekPath)
  await expect(page.getByText('Semana salva com sucesso.', { exact: true })).toBeVisible()
  let persisted = await (await page.request.get(weekPath)).json()
  expect(persisted.intervals).toEqual([{ weekday: 1, start_minute: 540, end_minute: 1440 }])
  const versionBeforeConflict = persisted.version
  await page.getByLabel('Início Segunda-feira 1').fill('11:00')
  const reservationConflict = page.waitForResponse(response => response.url().endsWith(weekPath) && response.status() === 409)
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  expect((await (await reservationConflict).json()).code).toBe('availability_conflict')
  await expect(page.getByRole('alert')).toContainText(fixture.availabilityReservationId)
  await expect(page.getByRole('alert')).toContainText('07/01/2030, 10:00')
  await expect(page.getByRole('alert')).toContainText('Nenhuma mudança foi salva')
  await expect(page.getByLabel('Início Segunda-feira 1')).toHaveValue('11:00')
  await expect(page.getByText('Semana salva com sucesso.', { exact: true })).toHaveCount(0)
  persisted = await (await page.request.get(weekPath)).json()
  expect(persisted.version).toBe(versionBeforeConflict)
  expect(persisted.intervals[0].start_minute).toBe(540)
  await fits(page)

  const me = await (await page.request.get('/api/v1/me')).json()
  const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token as string }
  const competing = await page.request.patch(`${base}/professionals/${fixture.availabilityProfessionalId}`, {
    headers, data: { name: 'Bia revisada', expected_version: persisted.version },
  })
  expect(competing.status()).toBe(200)
  await page.getByLabel('Início Segunda-feira 1').fill('09:00')
  await page.getByLabel('Fim Segunda-feira 1').fill('23:00')
  const stale = page.waitForResponse(response => response.url().endsWith(weekPath) && response.status() === 409)
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  expect((await (await stale).json()).code).toBe('version_conflict')
  await expect(page.getByRole('button', { name: 'Salvar semana', exact: true })).toBeDisabled()
  await page.getByRole('button', { name: 'Atualizar para revisão' }).click()
  await expect(page.getByText(/Semana atualizada para revisão/)).toBeVisible()
  await expect(page.getByLabel('Fim Segunda-feira 1')).toHaveValue('23:00')
  expect((await (await page.request.get(weekPath)).json()).intervals[0].end_minute).toBe(1440)
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  await expect(page.getByText('Semana salva com sucesso.', { exact: true })).toBeVisible()
  expect((await (await page.request.get(weekPath)).json()).intervals[0].end_minute).toBe(1380)

  await page.getByLabel('Início do bloqueio').fill('2030-01-07T10:00')
  await page.getByLabel('Fim do bloqueio').fill('2030-01-07T10:30')
  const blockConflict = page.waitForResponse(response => response.url().endsWith(`${base}/blocks`) && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Criar bloqueio', exact: true }).click()
  expect((await blockConflict).status()).toBe(409)
  await expect(page.getByRole('alert')).toContainText(fixture.availabilityReservationId)
  await expect(page.getByText('Bloqueio criado com sucesso.', { exact: true })).toHaveCount(0)
  expect((await (await page.request.get(`${base}/blocks?professional_id=${fixture.availabilityProfessionalId}`)).json()).items).toHaveLength(0)
  await page.getByLabel('Início do bloqueio').fill('2030-01-07T11:00')
  await page.getByLabel('Fim do bloqueio').fill('2030-01-07T12:00')
  const firstCreated = page.waitForResponse(response => response.url().endsWith(`${base}/blocks`) && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Criar bloqueio', exact: true }).click()
  expect((await firstCreated).status()).toBe(201)
  const firstBlock = await (await firstCreated).json()
  expect(utc(firstBlock.start)).toBe('2030-01-07T14:00:00Z')
  expect(utc((await (await page.request.get(`${base}/blocks/${firstBlock.id}`)).json()).start)).toBe('2030-01-07T14:00:00Z')
  await expect(page.getByText('Bloqueio criado com sucesso.', { exact: true })).toBeVisible()
  await page.getByLabel('Início do bloqueio').fill('2030-01-07T14:00')
  await page.getByLabel('Fim do bloqueio').fill('2030-01-07T15:00')
  const secondCreated = page.waitForResponse(response => response.url().endsWith(`${base}/blocks`) && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Criar bloqueio', exact: true }).click()
  const secondBlock = await (await secondCreated).json()
  await expect(page.getByRole('button', { name: `Editar bloqueio ${secondBlock.id}` })).toBeVisible()
  await page.getByRole('button', { name: `Editar bloqueio ${firstBlock.id}` }).click()
  await expect(page.getByLabel('Início do bloqueio')).toBeFocused()
  await page.getByLabel('Fim do bloqueio').fill('2030-01-07T12:30')
  const updateOther = await page.request.put(`${base}/blocks/${firstBlock.id}`, {
    headers, data: { expected_version: firstBlock.version, start: firstBlock.start, end: '2030-01-07T15:15:00Z' },
  })
  expect(updateOther.status()).toBe(200)
  const staleBlock = page.waitForResponse(response => response.url().endsWith(`/blocks/${firstBlock.id}`) && response.request().method() === 'PUT')
  await page.getByRole('button', { name: 'Salvar bloqueio', exact: true }).click()
  expect((await staleBlock).status()).toBe(409)
  await expect(page.getByRole('button', { name: 'Salvar bloqueio', exact: true })).toBeDisabled()
  await page.getByRole('button', { name: 'Atualizar para revisão' }).click()
  await expect(page.getByText(/Bloqueio atualizado para revisão/)).toBeVisible()
  await expect(page.getByLabel('Fim do bloqueio')).toHaveValue('2030-01-07T12:30')
  expect(utc((await (await page.request.get(`${base}/blocks/${firstBlock.id}`)).json()).end)).toBe('2030-01-07T15:15:00Z')
  await page.getByRole('button', { name: 'Salvar bloqueio', exact: true }).click()
  await expect(page.getByText('Bloqueio atualizado com sucesso.', { exact: true })).toBeVisible()
  expect(utc((await (await page.request.get(`${base}/blocks/${firstBlock.id}`)).json()).end)).toBe('2030-01-07T15:30:00Z')

  await page.getByLabel('Data da consulta').fill('2030-01-07')
  await page.getByLabel('Serviço da consulta').selectOption(fixture.availabilityServiceId)
  const availability = page.waitForResponse(response => response.url().includes(`${base}/availability?`))
  await page.getByRole('button', { name: 'Consultar disponibilidade' }).click()
  const intervals = await (await availability).json()
  expect(intervals.duration_minutes).toBe(30)
  expect(intervals.intervals.map((item: { start: string; end: string; latest_start: string }) => [utc(item.start), utc(item.end), utc(item.latest_start)])).toEqual([
    ['2030-01-07T12:00:00Z', '2030-01-07T13:00:00Z', '2030-01-07T12:30:00Z'],
    ['2030-01-07T13:30:00Z', '2030-01-07T14:00:00Z', '2030-01-07T13:30:00Z'],
    ['2030-01-07T15:30:00Z', '2030-01-07T17:00:00Z', '2030-01-07T16:30:00Z'],
    ['2030-01-07T18:00:00Z', '2030-01-08T02:00:00Z', '2030-01-08T01:30:00Z'],
  ])
  await expect(page.getByText(/duração integral: 30 minutos/)).toBeVisible()
  await expect(page.getByText(/Último início possível/)).toHaveCount(4)
  await fits(page)
  await page.getByRole('button', { name: `Remover bloqueio ${firstBlock.id}` }).click()
  await expect(page.getByRole('dialog')).toContainText('Reservas e outros bloqueios serão preservados')
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Confirmar remoção' })).toBeFocused()
  await fits(page)
  await page.getByRole('dialog').getByRole('button', { name: 'Confirmar remoção' }).click()
  await expect(page.getByText('Bloqueio removido com sucesso.', { exact: true })).toBeVisible()
  const remaining = await (await page.request.get(`${base}/blocks?professional_id=${fixture.availabilityProfessionalId}`)).json()
  expect(remaining.items.map((item: { id: string }) => item.id)).toEqual([secondBlock.id])
  expect((await page.request.get(`${base}/blocks/${firstBlock.id}`)).status()).toBe(404)
  await page.getByLabel('Data da consulta').fill('2030-01-08')
  await page.getByRole('button', { name: 'Consultar disponibilidade' }).click()
  await expect(page.getByRole('heading', { name: 'Nenhum horário disponível' })).toBeVisible()

  await page.getByLabel('Profissional', { exact: true }).selectOption(fixture.availabilityOtherId)
  await expect(page.getByLabel('Início Segunda-feira 1')).toHaveCount(0)
  await expect(page.getByLabel('Início do bloqueio')).toHaveValue('')
  await expect(page.getByRole('heading', { name: 'Nenhum bloqueio cadastrado' })).toBeVisible()
  await page.getByRole('button', { name: 'Salvar semana', exact: true }).click()
  await expect(page.getByText('Semana salva com sucesso.', { exact: true })).toBeVisible()
  expect((await (await page.request.get(`${base}/professionals/${fixture.availabilityOtherId}/working-intervals`)).json()).intervals).toEqual([])
  expect((await (await page.request.get(weekPath)).json()).intervals[0].end_minute).toBe(1380)
  expect((await page.request.get(`/api/v1/businesses/${fixture.otherBusinessId}/blocks?professional_id=${fixture.availabilityProfessionalId}`)).status()).toBe(404)
  await page.getByRole('link', { name: 'Trocar negócio' }).click()
  await page.getByRole('link', { name: `${fixture.catalogSecondName} Fuso: Europe/Lisbon` }).click()
  await page.goto(`/businesses/${fixture.catalogSecondId}/availability`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(fixture.catalogSecondName)
  await expect(page.getByRole('heading', { name: 'Nenhuma profissional ativa' })).toBeVisible()
  await expect(page.getByLabel('Início do bloqueio')).toHaveCount(0)
  await expect(page.getByText('Bia revisada', { exact: true })).toHaveCount(0)
  await fits(page)
  expect(errors).toEqual([])
})
