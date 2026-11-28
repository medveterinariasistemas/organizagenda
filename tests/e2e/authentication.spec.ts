import { expect, test } from '@playwright/test'

interface Fixture {
  login: string
  initialPassword: string
  adminLogin: string
  inactiveLogin: string
  inactivePassword: string
  businessId: string
  businessName: string
}

test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => {
  await page.goto('about:blank')
})

function fixtureFor(project: string): Fixture {
  if (!process.env.E2E_FIXTURES) throw new Error('Use npm run test:e2e with explicit isolated PostgreSQL opt-in')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[project]
  if (!fixture?.inactiveLogin || !fixture.inactivePassword) throw new Error('Missing isolated authentication fixture')
  return fixture
}

test('unknown, incorrect and inactive credentials receive the same visible rejection', async ({ page, context }, info) => {
  const fixture = fixtureFor(info.project.name)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')

  const attempts = [
    { login: `${fixture.login}.unknown`, password: fixture.initialPassword },
    { login: fixture.adminLogin, password: fixture.initialPassword },
    { login: fixture.inactiveLogin, password: fixture.inactivePassword },
  ]
  for (const attempt of attempts) {
    await page.getByLabel('Login', { exact: true }).fill(attempt.login)
    await page.getByLabel('Senha', { exact: true }).fill(attempt.password)
    const response = page.waitForResponse(item => new URL(item.url()).pathname === '/api/v1/sessions' &&
      item.request().method() === 'POST')
    await page.getByRole('button', { name: 'Entrar', exact: true }).click()
    const rejected = await response
    expect(rejected.status()).toBe(401)
    const problem = await rejected.json()
    expect(problem.code).toBe('invalid_credentials')
    expect(problem.detail ?? '').toBe('')
    await expect(page.getByRole('alert')).toContainText('Login ou senha inválidos. Confira os dados e tente novamente.')
    await expect(page.getByRole('alert')).toBeFocused()
    await expect(page.getByLabel('Login', { exact: true })).toHaveValue(attempt.login)
    await expect(page.getByLabel('Senha', { exact: true })).toBeEmpty()
    await expect(page.getByRole('button', { name: 'Entrar', exact: true })).toBeEnabled()
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
    await expect(page.getByRole('button', { name: 'Sair', exact: true })).toHaveCount(0)
    expect((await context.cookies()).some(cookie => cookie.httpOnly)).toBe(false)
    expect((await page.request.get('/api/v1/me')).status()).toBe(401)
    expect((await page.request.get('/api/v1/businesses')).status()).toBe(401)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
  expect(errors).toEqual([])
})

test('anonymous deep links disclose no protected information and only offer the self-service signup', async ({ page }, info) => {
  const fixture = fixtureFor(info.project.name)
  const errors: string[] = []
  const operationalReads: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('request', request => {
    const path = new URL(request.url()).pathname
    if (path === '/api/v1/businesses' || path.startsWith('/api/v1/businesses/') ||
      path.startsWith('/api/v1/admin/')) operationalReads.push(path)
  })

  for (const path of ['/admin', `/businesses/${fixture.businessId}/agenda`,
    `/businesses/${fixture.businessId}/clients`, '/register', '/signup']) {
    const identification = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/me')
    await page.goto(path)
    expect((await identification).status()).toBe(401)
    await expect(page).toHaveURL('/')
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
    await expect(page.getByRole('form', { name: 'Entrar na conta' })).toBeVisible()
    await expect(page.getByText(fixture.businessName, { exact: true })).toHaveCount(0)
    await expect(page.getByRole('navigation', { name: 'Navegação do negócio' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: /cadastr|registr/i })).toHaveCount(0)
    await expect(page.getByRole('button', { name: /cadastr|registr/i })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Criar conta grátis', exact: true })).toHaveAttribute('href', '/cadastro')
  }
  expect(operationalReads).toEqual([])
  for (const path of ['/api/v1/me', '/api/v1/businesses', '/api/v1/admin/accounts',
    `/api/v1/businesses/${fixture.businessId}/clients`]) {
    const response = await page.request.get(path)
    expect(response.status()).toBe(401)
    expect((await response.text()).includes(fixture.businessName)).toBe(false)
  }
  for (const path of ['/api/v1/register', '/api/v1/accounts']) {
    expect((await page.request.post(path, { data: {} })).status()).toBe(404)
  }
  expect((await page.request.post('/api/v1/admin/accounts', { data: {} })).status()).toBe(401)
  expect(errors).toEqual([])
})
