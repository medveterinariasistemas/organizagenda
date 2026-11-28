import { expect, test, type Page, type Route } from '@playwright/test'

interface Fixture {
  login: string
  name: string
  initialPassword: string
  nextPassword: string
  adminLogin: string
  adminPassword: string
  adminName: string
  businessId: string
  businessName: string
  otherBusinessId: string
  otherName: string
}

// Hold requests, not responses: every request still reaches the genuine API.
// Deterministic gates expose transient accessibility states without fake auth.
async function gate(page: Page, path: string, method = 'GET') {
  const matches = (url: URL) => url.pathname === path
  let release!: () => void
  const pending = new Promise<void>(resolve => { release = resolve })
  let reached!: () => void
  const arrived = new Promise<void>(resolve => { reached = resolve })
  const continuing: Promise<void>[] = []
  const handler = async (route: Route) => {
    const operation = (async () => {
      if (route.request().method() === method) {
        reached()
        await pending
      }
      await route.continue()
    })()
    continuing.push(operation)
    await operation
  }
  await page.route(matches, handler)
  return { arrived, release: async () => {
    release()
    await Promise.all(continuing)
    await page.unroute(matches, handler)
  } }
}

async function login(page: Page, loginName: string, password: string) {
  await page.getByLabel('Login', { exact: true }).fill(loginName)
  await page.getByLabel('Senha', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}

test('real identity lifecycle, authorized workspace and independent administrator access', async ({ page, context }, info) => {
  test.setTimeout(60_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Run npm run test:e2e with explicit isolated PostgreSQL opt-in')
  const fixtures = JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>
  const fixture = fixtures[info.project.name]
  if (!fixture) throw new Error('Missing isolated browser fixture for project')
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))

  const checking = await gate(page, '/api/v1/me')
  await page.goto('/')
  await checking.arrived
  await expect(page.getByRole('status')).toHaveText('Consultando sessão…')
  await checking.release()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  const creating = await gate(page, '/api/v1/sessions', 'POST')
  await login(page, fixture.login, fixture.initialPassword)
  await creating.arrived
  await expect(page.getByRole('form')).toHaveAttribute('aria-busy', 'true')
  await expect(page.getByRole('status')).toHaveText('Confirmando acesso…')
  await expect(page.getByRole('button', { name: 'Entrando…' })).toBeDisabled()
  await expect(page.getByLabel('Login', { exact: true })).toBeDisabled()
  await creating.release()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Troque sua senha inicial')
  await expect(page.getByRole('main')).toBeFocused()
  await expect(page.getByText(fixture.name, { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Meus negócios' })).toHaveCount(0)
  expect((await page.request.get('/api/v1/businesses')).status()).toBe(403)
  const initialCookie = (await context.cookies()).find(cookie => cookie.httpOnly)
  expect(initialCookie?.sameSite).toBe('Lax')
  expect(initialCookie?.value).toBeTruthy()
  await fits(page)

  await page.getByLabel('Senha atual', { exact: true }).fill(fixture.initialPassword)
  await page.getByLabel('Nova senha', { exact: true }).fill(fixture.nextPassword)
  await page.getByLabel('Confirme a nova senha', { exact: true }).fill(fixture.nextPassword)
  const changing = await gate(page, '/api/v1/me/password', 'POST')
  await page.getByRole('button', { name: 'Alterar senha' }).click()
  await changing.arrived
  await expect(page.getByRole('status')).toHaveText('Aguarde, operação em andamento…')
  await expect(page.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
  await changing.release()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  await expect(page.getByRole('status')).toHaveText('Senha alterada com sucesso. Entre novamente com a nova senha.')
  expect((await page.request.get('/api/v1/me')).status()).toBe(401)
  expect((await context.cookies()).some(cookie => cookie.httpOnly)).toBe(false)
  // Replay the old credential independently of the cleared browser cookie.
  expect((await page.request.get('/api/v1/me', {
    headers: { Cookie: `${initialCookie!.name}=${initialCookie!.value}` },
  })).status()).toBe(401)

  const selecting = await gate(page, '/api/v1/businesses')
  await login(page, fixture.login, fixture.nextPassword)
  await selecting.arrived
  await expect(page.getByRole('status')).toHaveText('Consultando negócios autorizados…')
  await selecting.release()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Escolha um negócio')
  await expect(page.getByText(fixture.name, { exact: true })).toBeVisible()
  const assigned = page.getByRole('link', { name: new RegExp(fixture.businessName) })
  await expect(assigned).toBeVisible()
  await expect(page.getByRole('link', { name: new RegExp(fixture.otherName) })).toHaveCount(0)
  await fits(page)
  await assigned.focus()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(`/businesses/${fixture.businessId}/agenda`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(fixture.businessName)
  await expect(page.getByRole('main')).toBeFocused()
  await expect(page.getByText('America/Sao_Paulo', { exact: true })).toBeVisible()
  await fits(page)
  await page.goto(`/businesses/${fixture.otherBusinessId}/agenda`)
  await expect(page.getByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
  await expect(page.getByRole('heading', { name: fixture.otherName, exact: true })).toHaveCount(0)
  await page.goto('/admin')
  await expect(page.getByRole('heading', { name: 'Acesso não autorizado' })).toBeVisible()
  await page.goto(`/businesses/${fixture.businessId}/agenda`)
  await page.getByRole('link', { name: 'Clientes', exact: true }).click()
  await expect(page).toHaveURL(`/businesses/${fixture.businessId}/clients`)
  await page.getByRole('link', { name: 'Agenda', exact: true }).click()
  await expect(page).toHaveURL(`/businesses/${fixture.businessId}/agenda`)

  // A cookie without the actual session CSRF token cannot terminate access.
  expect((await page.request.delete('/api/v1/sessions/current', {
    headers: { Origin: 'http://127.0.0.1:4179' },
  })).status()).toBe(403)
  expect((await page.request.get('/api/v1/me')).status()).toBe(200)
  const oldCookie = (await context.cookies()).find(cookie => cookie.httpOnly)!
  const ending = await gate(page, '/api/v1/sessions/current', 'DELETE')
  const loggedOut = page.waitForResponse(response => response.url().endsWith('/api/v1/sessions/current') &&
    response.request().method() === 'DELETE')
  await page.getByRole('button', { name: 'Sair', exact: true }).click()
  await ending.arrived
  await expect(page.getByRole('status')).toHaveText('Encerrando sessão…')
  await expect(page.getByText(fixture.name, { exact: true })).toHaveCount(0)
  await ending.release()
  const logoutResponse = await loggedOut
  expect(logoutResponse.status()).toBe(204)
  expect(logoutResponse.request().headers()['x-csrf-token']).toBeTruthy()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  await expect(page.getByRole('main')).toBeFocused()
  expect((await page.request.get('/api/v1/me')).status()).toBe(401)
  expect((await page.request.get('/api/v1/businesses')).status()).toBe(401)
  expect((await page.request.get('/api/v1/me', {
    headers: { Cookie: `${oldCookie.name}=${oldCookie.value}` },
  })).status()).toBe(401)
  expect((await page.request.get(`/api/v1/businesses/${fixture.businessId}/clients`, {
    headers: { Cookie: `${oldCookie.name}=${oldCookie.value}` },
  })).status()).toBe(401)
  expect((await context.cookies()).some(cookie => cookie.httpOnly)).toBe(false)
  await page.goBack()
  await expect(page).toHaveURL('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  await expect(page.getByText(fixture.businessName, { exact: true })).toHaveCount(0)
  await expect(page.getByRole('navigation', { name: 'Navegação do negócio' })).toHaveCount(0)
  const rechecking = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/me')
  await page.reload()
  expect((await rechecking).status()).toBe(401)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  const reopened = await context.newPage()
  try {
    await reopened.goto(`/businesses/${fixture.businessId}/clients`)
    await expect(reopened).toHaveURL('/')
    await expect(reopened.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
    await expect(reopened.getByText(fixture.businessName, { exact: true })).toHaveCount(0)
  } finally {
    await reopened.close()
  }
  await page.goto(`/businesses/${fixture.businessId}/agenda`)
  await expect(page).toHaveURL('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')

  await login(page, fixture.adminLogin, fixture.adminPassword)
  await expect(page).toHaveURL('/admin')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Administração')
  await expect(page.getByRole('main')).toBeFocused()
  await expect(page.getByText(fixture.adminName, { exact: true }).first()).toBeVisible()
  await expect(page.getByText('A permissão administrativa não concede acesso operacional aos negócios.')).toBeVisible()
  const businesses = await page.request.get('/api/v1/businesses')
  expect(businesses.status()).toBe(200)
  expect((await businesses.json()).items).toEqual([])
  expect((await page.request.get('/api/v1/admin/accounts')).status()).toBe(200)
  await fits(page)
  await page.goto(`/businesses/${fixture.businessId}/agenda`)
  await expect(page.getByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
  await page.getByRole('button', { name: 'Sair', exact: true }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  expect((await page.request.get('/api/v1/me')).status()).toBe(401)
  expect(errors).toEqual([])
})
