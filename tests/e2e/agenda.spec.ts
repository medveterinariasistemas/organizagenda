import { expect, test, type Page } from '@playwright/test'

interface Fixture {
  catalogLogin: string; catalogPassword: string
  catalogBusinessId: string; catalogBusinessName: string
  catalogSecondId: string; catalogSecondName: string
  availabilityProfessionalId: string; availabilityReservationId: string; availabilityServiceId: string
}
interface Appointment { id: string; start: string; end: string; version: number; schedule_revision: number; status: string; duration_minutes: number }
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
test.use({ trace: 'off', screenshot: 'off', video: 'off', timezoneId: 'Asia/Tokyo' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('daily agenda uses real dates, professional filters and isolated business data', async ({ page }, info) => {
  test.setTimeout(120_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL acceptance fixture')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture) throw new Error('Missing agenda fixture')
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByRole('link', { name: `${fixture.catalogBusinessName} Fuso: America/Sao_Paulo` }).click()
  await expect(page.locator('.agenda-gutter')).toContainText('08:00')
  await page.getByLabel('Data da agenda').fill('2030-01-07')
  await expect(page.getByText('Cliente reservada', { exact: true })).toBeVisible()
  await expect(page.getByText('Cliente noturna', { exact: true })).toBeVisible()
  await page.getByLabel('Filtrar profissional').selectOption({ label: 'Nina Histórica (inativa)' })
  await expect(page.getByText('Cliente noturna', { exact: true })).toBeVisible()
  await expect(page.getByText('Cliente reservada', { exact: true })).toHaveCount(0)
  await expect(page.getByText('Fuso horário:', { exact: false })).toContainText('America/Sao_Paulo')
  await page.getByLabel('Filtrar profissional').selectOption(fixture.availabilityProfessionalId)
  await expect(page.getByText('Cliente reservada', { exact: true })).toBeVisible()
  await expect(page.getByText('Agendado', { exact: true })).toBeVisible()
  expect(await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone)).toBe('Asia/Tokyo')
  const reservedCard = page.getByRole('button', { name: 'Consultar agendamento de Cliente reservada' })
  await expect(reservedCard).toContainText('Bia Disponível')
  await expect(reservedCard).toContainText('Corte · 30 min')
  await expect(reservedCard).toContainText('10:00')
  await expect(reservedCard).toContainText('10:30')
  await expect(reservedCard).toContainText('UTC-03:00')
  const navigation = page.getByRole('navigation', { name: 'Navegação do negócio' })
  await expect(navigation.locator('[aria-current="page"]')).toHaveCount(1)
  if ((page.viewportSize()?.width ?? 0) >= 1024) {
    const sidebar = await page.locator('.workspace-sidebar').boundingBox()
    const content = await page.locator('.workspace-content').boundingBox()
    if (!sidebar || !content) throw new Error('Desktop workspace must have measurable navigation and content')
    expect(sidebar.x + sidebar.width).toBeLessThanOrEqual(content.x)
  } else {
    await expect(navigation.getByRole('link', { name: 'Agenda', exact: true })).toBeVisible()
    await expect(navigation.getByRole('link', { name: 'Clientes', exact: true })).toBeVisible()
    // A organizadora cuida da equipe, dos serviços e dos horários, e opera o CRM (comunicações incluídas).
    await expect(navigation.getByRole('link', { name: 'Equipe', exact: true })).toBeVisible()
    await expect(navigation.getByRole('link', { name: 'Comunicações', exact: true })).toBeVisible()
    await expect(navigation.getByRole('link', { name: 'Financeiro', exact: true })).toHaveCount(0)
  }
  const agendaControls = [page.getByLabel('Data da agenda'), page.getByLabel('Filtrar profissional'),
    page.getByRole('button', { name: 'Novo agendamento', exact: true })]
  const boxes = []
  for (const control of agendaControls) {
    await control.scrollIntoViewIfNeeded()
    await expect(control).toBeInViewport()
    const box = await control.boundingBox()
    if (!box) throw new Error('Visible agenda control has no measurable box')
    expect(box.height).toBeGreaterThanOrEqual(44)
    expect(await control.evaluate(element => {
      const box = element.getBoundingClientRect()
      return document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) === element
    })).toBe(true)
    boxes.push(await control.evaluate(element => {
      const box = element.getBoundingClientRect()
      return { x: box.x + scrollX, y: box.y + scrollY, width: box.width, height: box.height }
    }))
  }
  for (const [first, a] of boxes.entries()) {
    for (const b of boxes.slice(first + 1)) {
      expect(a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y).toBe(true)
    }
  }
  await fits(page)

  const base = `/api/v1/businesses/${fixture.catalogBusinessId}`
  const me = await (await page.request.get('/api/v1/me')).json()
  const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token as string }
  const serviceResponse = await page.request.post(`${base}/services`, { headers, data: { name: 'Tratamento', duration_minutes: 45 } })
  expect(serviceResponse.status()).toBe(201)
  const alternateService = await serviceResponse.json()
  await page.getByRole('button', { name: 'Novo agendamento', exact: true }).click()
  const editor = page.getByRole('region', { name: 'Operação de agendamento' })
  await expect(editor.getByRole('heading', { name: 'Novo agendamento' })).toBeFocused()
  await editor.getByLabel('Cliente do agendamento').selectOption({ label: 'Cliente reservada' })
  await editor.getByLabel('Profissional do agendamento').selectOption(fixture.availabilityProfessionalId)
  await editor.getByLabel('Serviço do agendamento').selectOption(fixture.availabilityServiceId)
  await editor.getByLabel('Data do agendamento').fill('2030-01-08')
  await expect(editor.getByText('Nenhum horário disponível', { exact: true })).toBeVisible()
  await expect(editor.getByRole('button', { name: 'Salvar agendamento', exact: true })).toBeDisabled()
  await editor.getByLabel('Data do agendamento').fill('2030-01-07')
  await editor.getByLabel('Horário disponível').selectOption('2030-01-07T09:00:00-03:00')
  let release!: () => void
  let arrived!: () => void
  const gate = new Promise<void>(resolve => { release = resolve })
  const reached = new Promise<void>(resolve => { arrived = resolve })
  const attemptedKeys: string[] = []
  await page.route(`${base}/appointments`, async route => {
    if (route.request().method() === 'POST') {
      attemptedKeys.push(route.request().headers()['idempotency-key'] ?? '')
      if (attemptedKeys.length === 1) {
        arrived(); await gate
        // Commit using the real API, but lose only its transport response.
        expect((await route.fetch()).status()).toBe(201)
        await route.abort('connectionfailed')
        return
      }
    }
    await route.continue()
  })
  const createdResponse = page.waitForResponse(response => response.url().endsWith(`${base}/appointments`) && response.request().method() === 'POST')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  await reached
  await expect(editor.getByRole('form', { name: 'Criar reserva' })).toHaveAttribute('aria-busy', 'true')
  await expect(editor.getByText('Agendamento criado.', { exact: true })).toHaveCount(0)
  release()
  await expect(editor.getByText(/Não deu para confirmar se salvou/)).toBeVisible()
  await expect(editor.getByLabel('Horário disponível')).toHaveValue('2030-01-07T09:00:00-03:00')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  const createdHTTP = await createdResponse
  expect(createdHTTP.status()).toBe(201)
  expect(createdHTTP.request().postDataJSON().start).toBe('2030-01-07T09:00:00-03:00')
  expect(createdHTTP.request().headers()['idempotency-key']?.length).toBeGreaterThanOrEqual(16)
  expect(attemptedKeys).toHaveLength(2)
  expect(attemptedKeys[1]).toBe(attemptedKeys[0])
  await page.unroute(`${base}/appointments`)
  let saved: Appointment = await createdHTTP.json()
  expect(createdHTTP.request().postDataJSON()).toEqual({
    client_id: expect.any(String), professional_id: fixture.availabilityProfessionalId,
    service_id: fixture.availabilityServiceId, start: '2030-01-07T09:00:00-03:00',
  })
  expect(Date.parse(saved.end) - Date.parse(saved.start)).toBe(30 * 60_000)
  await expect(editor.getByText('Agendamento criado.', { exact: true })).toBeVisible()
  expect(saved.duration_minutes).toBe(30)
  const appointmentPath = `${base}/appointments/${saved.id}`
  async function outcome(value: string, expectedStatus = 200) {
    await editor.getByLabel('Resultado do atendimento').selectOption(value)
    const response = page.waitForResponse(response => response.url().endsWith(`${appointmentPath}/outcomes`) && response.request().method() === 'POST')
    await editor.getByRole('button', { name: 'Registrar resultado', exact: true }).click()
    // Cancelar pede uma segunda confirmação antes de enviar.
    if (value === 'canceled') await editor.getByRole('button', { name: 'Sim, cancelar agendamento', exact: true }).click()
    const result = await response
    expect(result.status()).toBe(expectedStatus)
    return result.json() as Promise<Appointment>
  }
  // The browser blocks future attendance up front; the server clock still rejects it on its own.
  await expect(editor.getByLabel('Resultado do atendimento').locator('option[value="completed"]')).toBeDisabled()
  const futureAttendance = await page.request.post(`${appointmentPath}/outcomes`, {
    headers: { ...headers, 'Idempotency-Key': `future-${Date.now()}` }, data: { status: 'completed', expected_version: saved.version },
  })
  expect(futureAttendance.status()).toBe(409)
  saved = await outcome('confirmed')
  expect(saved.version).toBe(2)
  expect(saved.schedule_revision).toBe(1)
  await expect(editor.getByText('Resultado registrado.', { exact: true })).toBeVisible()
  const changedCatalog = await page.request.patch(`${base}/services/${fixture.availabilityServiceId}`, {
    headers, data: { duration_minutes: 60, expected_version: 1 },
  })
  expect(changedCatalog.status()).toBe(200)
  const noOpResponse = page.waitForResponse(response => response.url().endsWith(appointmentPath) && response.request().method() === 'PUT')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  saved = await (await noOpResponse).json()
  expect(saved.status).toBe('confirmed')
  expect(saved.schedule_revision).toBe(1)
  expect(saved.duration_minutes).toBe(30)
  await expect(editor.getByText('Agendamento atualizado.', { exact: true })).toBeVisible()
  const availability = await (await page.request.get(`${base}/availability?date=2030-01-07&professional_id=${fixture.availabilityProfessionalId}&service_id=${fixture.availabilityServiceId}&exclude_appointment_id=${saved.id}`)).json()
  expect(availability.duration_minutes).toBe(30)
  await editor.getByLabel('Horário disponível').selectOption('2030-01-07T09:15:00-03:00')
  const clientList = await (await page.request.get(`${base}/clients`)).json()
  const clientId = clientList.items[0].id as string
  const competing = await page.request.put(appointmentPath, {
    headers: { ...headers, 'Idempotency-Key': crypto.randomUUID() },
    data: { client_id: clientId, professional_id: fixture.availabilityProfessionalId, service_id: fixture.availabilityServiceId, start: '2030-01-07T09:00:00-03:00', expected_version: saved.version },
  })
  expect(competing.status()).toBe(200)
  const staleResponse = page.waitForResponse(response => response.url().endsWith(appointmentPath) && response.status() === 409)
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  expect((await (await staleResponse).json()).code).toBe('version_conflict')
  await expect(editor.getByLabel('Horário disponível')).toHaveValue('2030-01-07T09:15:00-03:00')
  await expect(editor.getByRole('button', { name: 'Salvar agendamento', exact: true })).toBeDisabled()
  await editor.getByRole('button', { name: 'Carregar versão atual' }).click()
  await expect(editor.getByText('Versão atual', { exact: true })).toBeVisible()
  await expect(editor.getByRole('button', { name: 'Salvar agendamento', exact: true })).toBeDisabled()
  await editor.getByRole('button', { name: 'Usar versão revisada e manter minha entrada' }).click()
  const editedResponse = page.waitForResponse(response => response.url().endsWith(appointmentPath) && response.request().method() === 'PUT')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  saved = await (await editedResponse).json()
  expect(saved.status).toBe('scheduled')
  expect(saved.schedule_revision).toBe(2)
  expect(saved.duration_minutes).toBe(30)
  await expect(editor.getByText('Agendamento atualizado.', { exact: true })).toBeVisible()
  await editor.getByLabel('Serviço do agendamento').selectOption(alternateService.id)
  await editor.getByLabel('Horário disponível').selectOption('2030-01-07T09:15:00-03:00')
  const serviceEditResponse = page.waitForResponse(response => response.url().endsWith(appointmentPath) && response.request().method() === 'PUT')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  saved = await (await serviceEditResponse).json()
  expect(saved.duration_minutes).toBe(45)
  expect(saved.schedule_revision).toBe(3)
  await expect(editor.getByText('Agendamento atualizado.', { exact: true })).toBeVisible()
  saved = await outcome('canceled')
  expect(saved.status).toBe('canceled')
  await expect(editor.getByText(/Este agendamento já foi encerrado/)).toBeVisible()
  await expect(editor.getByRole('button', { name: 'Salvar agendamento', exact: true })).toHaveCount(0)
  await expect(editor.getByRole('region', { name: 'Auditoria do agendamento' })).toContainText('Agendamento criado')
  await fits(page)
  const history = await (await page.request.get(`${appointmentPath}/history`)).json()
  expect(history.items.length).toBeGreaterThanOrEqual(6)
  expect(history.items.filter((item: { action: string }) => item.action === 'appointment.created')).toHaveLength(1)
  expect(history.items[0].actor_name).toBeTruthy()
  expect((await page.request.get(`/api/v1/businesses/${fixture.catalogSecondId}/appointments/${saved.id}`)).status()).toBe(404)
  await editor.getByRole('button', { name: 'Fechar agendamento', exact: true }).click()

  // Fresh past appointments exercise actual completion and no-show persistence.
  for (const [time, result] of [['09:00', 'completed'], ['11:00', 'no_show']] as const) {
    await page.getByRole('button', { name: 'Novo agendamento', exact: true }).click()
    await editor.getByLabel('Cliente do agendamento').selectOption(clientId)
    await editor.getByLabel('Profissional do agendamento').selectOption(fixture.availabilityProfessionalId)
    await editor.getByLabel('Serviço do agendamento').selectOption(fixture.availabilityServiceId)
    await editor.getByLabel('Data do agendamento').fill('2020-01-06')
    await editor.getByLabel('Horário disponível').selectOption(`2020-01-06T${time}:00-03:00`)
    const pastResponse = page.waitForResponse(response => response.url().endsWith(`${base}/appointments`) && response.request().method() === 'POST')
    await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
    const past: Appointment = await (await pastResponse).json()
    await expect(editor.getByText('Agendamento criado.', { exact: true })).toBeVisible()
    await editor.getByLabel('Resultado do atendimento').selectOption(result)
    const recordedResponse = page.waitForResponse(response => response.url().endsWith(`/appointments/${past.id}/outcomes`))
    await editor.getByRole('button', { name: 'Registrar resultado', exact: true }).click()
    expect((await recordedResponse).status()).toBe(200)
    await expect(editor.getByText(/Este agendamento já foi encerrado/)).toBeVisible()
    expect((await (await page.request.get(`${base}/appointments/${past.id}`)).json()).status).toBe(result)
    await editor.getByRole('button', { name: 'Fechar agendamento', exact: true }).click()
  }
  const consumption = await (await page.request.get(`${base}/clients/${clientId}/history`)).json()
  expect(consumption.items.filter((item: { occurred_at: string }) => item.occurred_at.startsWith('2020-01-06'))).toHaveLength(1)
  await page.getByRole('link', { name: 'Trocar negócio', exact: true }).click()
  await page.getByRole('link', { name: `${fixture.catalogSecondName} Fuso: Europe/Lisbon` }).click()
  await page.getByLabel('Data da agenda').fill('2030-01-07')
  // Negócio ainda sem equipe: a agenda orienta a cadastrar profissionais em vez de uma grade sem coluna.
  await expect(page.getByRole('heading', { name: 'Nenhuma profissional cadastrada', exact: true })).toBeVisible()
  await expect(page.getByText('Cliente reservada', { exact: true })).toHaveCount(0)
  await fits(page)

  // The repeated Lisbon hour is selected by its actual offset, not browser time.
  const secondBase = `/api/v1/businesses/${fixture.catalogSecondId}`
  const dstProfessionalResponse = await page.request.post(`${secondBase}/professionals`, { headers, data: { name: 'Profissional DST' } })
  expect(dstProfessionalResponse.status()).toBe(201)
  const dstProfessional = await dstProfessionalResponse.json()
  expect((await page.request.put(`${secondBase}/professionals/${dstProfessional.id}/working-intervals`, {
    headers, data: { expected_version: dstProfessional.version, intervals: [{ weekday: 0, start_minute: 0, end_minute: 180 }] },
  })).status()).toBe(200)
  const dstService = await (await page.request.post(`${secondBase}/services`, { headers, data: { name: 'Serviço DST', duration_minutes: 30 } })).json()
  const dstClient = await (await page.request.post(`${secondBase}/clients`, { headers, data: { name: 'Cliente DST' } })).json()
  await page.reload()
  await page.getByRole('button', { name: 'Novo agendamento', exact: true }).click()
  await editor.getByLabel('Cliente do agendamento').selectOption(dstClient.id)
  await editor.getByLabel('Profissional do agendamento').selectOption(dstProfessional.id)
  await editor.getByLabel('Serviço do agendamento').selectOption(dstService.id)
  await editor.getByLabel('Data do agendamento').fill('2026-10-25')
  // Hora repetida no fim do horário de verão: as duas ocorrências aparecem com o offset.
  await expect(editor.getByRole('option', { name: '01:30 (UTC+01:00)', exact: true })).toHaveCount(1)
  await expect(editor.getByRole('option', { name: '01:30 (UTC+00:00)', exact: true })).toHaveCount(1)
  await editor.getByLabel('Horário disponível').selectOption('2026-10-25T01:30:00+00:00')
  const dstCreatedResponse = page.waitForResponse(response => response.url().endsWith(`${secondBase}/appointments`) && response.request().method() === 'POST')
  await editor.getByRole('button', { name: 'Salvar agendamento', exact: true }).click()
  const dstHTTP = await dstCreatedResponse
  expect(dstHTTP.status()).toBe(201)
  expect(dstHTTP.request().postDataJSON().start).toBe('2026-10-25T01:30:00+00:00')
  expect(Date.parse((await dstHTTP.json()).start)).toBe(Date.parse('2026-10-25T01:30:00Z'))
  await expect(editor.getByText('Agendamento criado.', { exact: true })).toBeVisible()
  await fits(page)
})
