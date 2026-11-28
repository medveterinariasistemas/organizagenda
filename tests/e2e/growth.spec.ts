import { expect, test, type Page } from '@playwright/test'

interface Fixture {
  catalogLogin: string; catalogPassword: string
  catalogBusinessId: string; catalogBusinessName: string
  availabilityProfessionalId: string; availabilityServiceId: string; availabilityReservationId: string
  publicBookingSlug: string
}
const origin = 'http://127.0.0.1:4179'
const phones: Record<string, string> = { chromium: '+5527998002001', 'tablet-chromium': '+5527998002002', 'mobile-chromium': '+5527998002003' }

function fixtureFor(project: string) {
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL acceptance fixture')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[project]
  if (!fixture?.availabilityReservationId) throw new Error('Missing growth fixture')
  return fixture
}
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
async function signIn(page: Page, login: string, password: string) {
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(login)
  await page.getByLabel('Senha', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
}
async function csrf(page: Page) {
  return ((await (await page.request.get('/api/v1/me')).json()) as { csrf_token: string }).csrf_token
}

test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })

test('a canceled slot is offered to the waitlist and the first person to confirm books it', async ({ page, browser }, info) => {
  test.setTimeout(120_000)
  const fixture = fixtureFor(info.project.name)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await signIn(page, fixture.catalogLogin, fixture.catalogPassword)
  await expect(page.getByRole('heading', { name: 'Escolha um negócio', exact: true })).toBeVisible()
  const token = await csrf(page)
  const headers = { 'X-CSRF-Token': token, Origin: origin }
  const base = `/api/v1/businesses/${fixture.catalogBusinessId}`
  const waiting = `Espera ${info.project.name}`
  const client = await page.request.post(`${base}/clients`, { headers, data: { name: waiting, phone: phones[info.project.name] } })
  expect(client.status()).toBe(201)

  // A organizadora anota a cliente na lista de espera (o horário de 07/01/2030 está ocupado).
  await page.goto(`/businesses/${fixture.catalogBusinessId}/waitlist`)
  await expect(page.getByRole('heading', { name: 'Lista de espera', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Ninguém na espera', exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Adicionar à espera', exact: true }).click()
  const form = page.getByRole('form', { name: 'Adicionar à lista de espera' })
  await form.getByLabel('Buscar cliente', { exact: true }).fill(waiting)
  await expect(form.getByLabel('Cliente', { exact: true }).locator('option', { hasText: waiting })).toHaveCount(1)
  await form.getByLabel('Cliente', { exact: true }).selectOption({ label: `${waiting} · ${'(27) 99800-200' + phones[info.project.name]!.slice(-1)}` })
  await form.getByLabel('Serviço', { exact: true }).selectOption({ label: 'Corte' })
  await form.getByLabel('A partir de', { exact: true }).fill('2030-01-01')
  await form.getByLabel('Até', { exact: true }).fill('2030-01-10')
  await form.getByLabel('Observação (opcional)', { exact: true }).fill('Qualquer horário na segunda')
  await form.getByRole('button', { name: 'Adicionar à espera', exact: true }).click()
  await expect(page.getByText('Cliente adicionada à lista de espera.', { exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Esperando (1)', exact: true })).toBeVisible()
  await fits(page)

  // A cliente do horário cancela; a vaga vai para a lista.
  const appointment = await (await page.request.get(`${base}/appointments/${fixture.availabilityReservationId}`)).json() as { version: number }
  const canceled = await page.request.post(`${base}/appointments/${fixture.availabilityReservationId}/outcomes`,
    { headers: { ...headers, 'Idempotency-Key': `cancel-${info.project.name}-${Date.now()}` }, data: { status: 'canceled', expected_version: appointment.version } })
  expect(canceled.status()).toBe(200)
  await page.reload()
  const offer = page.getByRole('link', { name: 'Oferecer no WhatsApp', exact: true })
  await expect(offer).toBeVisible()
  const message = new URL((await offer.getAttribute('href'))!).searchParams.get('text') ?? ''
  const link = /\/vaga\/([a-z0-9]{24})/.exec(message)
  expect(link).not.toBeNull()
  expect(message).toContain('Espera')
  await fits(page)

  // Quem estava esperando abre o link sem conta e fica com o horário.
  const anonymous = await browser.newContext({ baseURL: origin, viewport: page.viewportSize() ?? { width: 360, height: 800 } })
  const visitor = await anonymous.newPage()
  const sessionReads: string[] = []
  visitor.on('request', request => { if (new URL(request.url()).pathname === '/api/v1/me') sessionReads.push(request.url()) })
  await visitor.goto(`/vaga/${link![1]}`)
  await expect(visitor.getByRole('heading', { name: /Abriu uma vaga/ })).toBeVisible()
  const claimed = visitor.waitForResponse(response => response.url().endsWith('/claim'))
  await visitor.getByRole('button', { name: 'Quero este horário', exact: true }).click()
  const response = await claimed
  expect(response.status()).toBe(200)
  expect(response.request().headers()['x-csrf-token']).toBeUndefined()
  await expect(visitor.getByRole('heading', { name: /O horário é seu/ })).toBeVisible()
  await expect(visitor.getByRole('link', { name: 'Ver, remarcar ou cancelar', exact: true })).toBeVisible()
  expect(sessionReads).toEqual([])
  expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  // O mesmo link agora mostra que já está reservado; outra tentativa não cria outro agendamento.
  await visitor.reload()
  await expect(visitor.getByText('Reservado para você', { exact: true })).toBeVisible()
  await anonymous.close()

  await page.reload()
  await expect(page.getByRole('heading', { name: 'Esperando (0)', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Vagas preenchidas pela lista', exact: true })).toBeVisible()
  expect(errors).toEqual([])
})

test('a business owner signs up, sees finance and hires the organizer through an invitation', async ({ page, browser }, info) => {
  // O cadastro tem limite por endereço; um projeto basta para o fluxo completo.
  test.skip(info.project.name !== 'chromium', 'Cadastro completo só no desktop (limite de cadastros por IP).')
  test.setTimeout(150_000)
  const fixture = fixtureFor(info.project.name)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  const login = `dona.${Date.now()}@exemplo.com`
  const password = 'Senha-da-dona-2026!'
  const businessName = `Estúdio Novo ${Date.now() % 100000}`

  await page.goto('/')
  await page.getByRole('link', { name: 'Criar conta grátis', exact: true }).click()
  await expect(page).toHaveURL('/cadastro')
  await page.getByRole('radio', { name: /Tenho um negócio/ }).click()
  await page.getByLabel('Seu nome', { exact: true }).fill('Dona Nova')
  await page.getByLabel('Nome do negócio', { exact: true }).fill(businessName)
  await page.getByLabel('Login', { exact: true }).fill(login)
  await page.getByLabel('Senha', { exact: true }).fill(password)
  await page.getByLabel('Confirme a senha', { exact: true }).fill(password)
  await page.getByRole('checkbox', { name: /aceito os termos/ }).check()
  const created = page.waitForResponse(response => response.url().endsWith('/api/v1/signup'))
  await page.getByRole('button', { name: 'Criar conta', exact: true }).click()
  expect((await created).status()).toBe(201)
  const guide = page.getByRole('region', { name: 'Primeiros passos' })
  await expect(guide).toBeVisible()
  await expect(guide.getByText('0 de 5 concluídos. Complete para começar a agendar.')).toBeVisible()
  await expect(guide.getByRole('link', { name: /Ative o link de agendamento/ })).toBeVisible()
  await expect(page.getByRole('heading', { name: businessName, exact: true })).toBeVisible()

  // Financeiro do mês, vazio, com exportação.
  await page.getByRole('navigation', { name: 'Navegação do negócio' }).getByRole('link', { name: 'Financeiro', exact: true }).click()
  await expect(page.getByText('Receita realizada', { exact: true })).toBeVisible()
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: /Exportar planilha/ }).click()
  expect((await download).suggestedFilename()).toMatch(/^financeiro-\d{4}-\d{2}\.csv$/)

  // A dona convida a organizadora pelo login dela.
  await page.getByRole('link', { name: 'Convites', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Convidar uma organizadora', exact: true })).toBeVisible()
  await page.getByLabel('Login da organizadora', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Mensalidade (R$)', { exact: true }).fill('300')
  await page.getByLabel('Comissão sobre o faturamento (%)', { exact: true }).fill('10')
  await page.getByLabel('Mensagem (opcional)', { exact: true }).fill('Preciso de ajuda com as confirmações.')
  await page.getByRole('button', { name: 'Enviar convite', exact: true }).click()
  await expect(page.getByText(/Convite enviado/)).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Enviados, aguardando resposta', exact: true })).toBeVisible()

  // A organizadora vê o convite, aceita e o negócio aparece para ela.
  const other = await browser.newContext({ baseURL: origin })
  const organizer = await other.newPage()
  await signIn(organizer, fixture.catalogLogin, fixture.catalogPassword)
  await expect(organizer.getByRole('link', { name: 'Convites: 1 aguardando resposta' })).toBeVisible()
  await organizer.getByRole('link', { name: 'Convites: 1 aguardando resposta' }).click()
  const card = organizer.getByRole('article').filter({ hasText: 'Dona Nova convidou você' })
  await expect(card.getByText(/300,00 por mês \+ 10% do faturamento/)).toBeVisible()
  await card.getByRole('button', { name: 'Aceitar', exact: true }).click()
  await expect(organizer.getByText('Combinado! O acesso da organizadora foi liberado.', { exact: true })).toBeVisible()
  await organizer.goto('/')
  await expect(organizer.getByRole('link', { name: new RegExp(`^${businessName}`) })).toBeVisible()
  await other.close()

  // A dona vê a organizadora contratada e as condições.
  await page.reload()
  await expect(page.getByText(/@catalog\..* · R\$\s?300,00 por mês \+ 10% do faturamento/)).toBeVisible()
  expect(errors).toEqual([])
})

test('signup is reachable on every screen size without overflow', async ({ page }) => {
  await page.goto('/cadastro')
  await expect(page.getByRole('heading', { name: 'Crie sua conta', exact: true })).toBeVisible()
  await page.getByRole('radio', { name: /Sou organizadora de agendas/ }).click()
  await expect(page.getByLabel('Nome do negócio', { exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByText('Informe seu nome.', { exact: true })).toBeVisible()
  await fits(page)
})
