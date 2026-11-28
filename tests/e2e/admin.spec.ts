import { expect, test, type Page } from '@playwright/test'
import type { Membership } from '../../web/src/api/administration'
import type { Account, Business } from '../../web/src/api/identity'

interface Fixture {
  adminLogin: string
  adminPassword: string
  businessId: string
}

test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => {
  // Clear a potentially open one-time display before Playwright's automatic
  // failure DOM snapshot. Never persist credential-bearing screenshots/traces.
  await page.goto('about:blank')
})

async function login(page: Page, name: string, password: string) {
  await page.getByLabel('Login', { exact: true }).fill(name)
  await page.getByLabel('Senha', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
}

async function confirm(page: Page) {
  await page.getByRole('dialog').getByRole('button', { name: 'Confirmar', exact: true }).click()
}

async function discard(page: Page) {
  await page.getByRole('button', { name: 'Fechar e descartar senha' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByLabel('Senha inicial', { exact: true })).toHaveCount(0)
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}

test('real restricted administration CRUD, version conflicts and ephemeral credentials', async ({ page, browser }, info) => {
  test.setTimeout(90_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use npm run test:e2e with explicit isolated PostgreSQL opt-in')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture) throw new Error('Missing isolated browser fixture')
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  let accountSubmissions = 0
  page.on('request', request => {
    if (new URL(request.url()).pathname === '/api/v1/admin/accounts' && request.method() === 'POST') accountSubmissions++
  })
  const suffix = info.project.name
  const accountLogin = `crud.${suffix}`
  const businessName = `Negócio CRUD ${suffix}`
  await page.goto('/')
  await login(page, fixture.adminLogin, fixture.adminPassword)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Administração')
  await fits(page)
  expect((await (await page.request.get('/api/v1/businesses')).json()).items).toEqual([])
  await page.goto(`/businesses/${fixture.businessId}/agenda`)
  await expect(page.getByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
  await page.getByRole('link', { name: 'Administração', exact: true }).click()

  const accountForm = page.getByRole('form', { name: 'Criar conta', exact: true })
  await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByLabel('Nome da conta', { exact: true })).toBeFocused()
  expect(await page.getByLabel('Nome da conta', { exact: true }).evaluate(input =>
    input instanceof HTMLInputElement && input.validity.valueMissing && input.validationMessage.length > 0)).toBe(true)
  await page.getByLabel('Nome da conta', { exact: true }).fill(`Pessoa CRUD ${suffix}`)
  await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByLabel('Login da conta', { exact: true })).toBeFocused()
  expect(await page.getByLabel('Login da conta', { exact: true }).evaluate(input =>
    input instanceof HTMLInputElement && input.validity.valueMissing && input.validationMessage.length > 0)).toBe(true)
  expect(accountSubmissions).toBe(0)

  for (const draft of [
    { name: '   ', login: accountLogin },
    { name: `Pessoa CRUD ${suffix}`, login: '   ' },
  ]) {
    await page.getByLabel('Nome da conta', { exact: true }).fill(draft.name)
    await page.getByLabel('Login da conta', { exact: true }).fill(draft.login)
    const invalid = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/admin/accounts' &&
      response.request().method() === 'POST')
    await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
    expect((await invalid).status()).toBe(422)
    await expect(page.getByRole('alert')).toContainText('Confira os dados informados')
    await expect(page.getByLabel('Nome da conta', { exact: true })).toHaveValue(draft.name)
    await expect(page.getByLabel('Login da conta', { exact: true })).toHaveValue(draft.login)
    await expect(page.getByText('Conta criada com sucesso.', { exact: true })).toHaveCount(0)
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }
  const rejectedAccounts: { items: Account[] } = await (await page.request.get('/api/v1/admin/accounts?limit=100')).json()
  expect(rejectedAccounts.items.filter(item => item.login === accountLogin)).toHaveLength(0)
  await page.getByLabel('Nome da conta', { exact: true }).fill(`Pessoa CRUD ${suffix}`)
  await page.getByLabel('Login da conta', { exact: true }).fill(`  CRUD.${suffix.toUpperCase()}  `)
  await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveAccessibleName('Senha inicial — exibição única')
  await expect(page.getByRole('dialog').locator('strong')).toHaveText(accountLogin)
  await expect(page.getByLabel('Senha inicial', { exact: true })).not.toBeEmpty()
  await fits(page)
  await discard(page)
  const createdAccount = (await (await page.request.get('/api/v1/admin/accounts?limit=100')).json()).items
    .find((item: { login: string }) => item.login === accountLogin)
  expect(createdAccount.administrator).toBe(false)
  expect(createdAccount.password_change_required).toBe(true)

  // The actual API rejects a duplicate normalized login; inputs remain intact.
  await page.getByLabel('Nome da conta', { exact: true }).fill('Preservar nome')
  await page.getByLabel('Login da conta', { exact: true }).fill(accountLogin.toUpperCase())
  await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Este login já está em uso')
  await expect(page.getByLabel('Nome da conta', { exact: true })).toHaveValue('Preservar nome')
  await expect(page.getByLabel('Login da conta', { exact: true })).toHaveValue(accountLogin.toUpperCase())
  await expect(page.getByRole('dialog')).toHaveCount(0)
  const duplicateAccounts: { items: Account[] } = await (await page.request.get('/api/v1/admin/accounts?limit=100')).json()
  expect(duplicateAccounts.items.filter(item => item.login === accountLogin)).toHaveLength(1)

  // Explicit admin flag creates no implicit business assignment.
  await page.getByLabel('Login da conta', { exact: true }).fill(`extra.${suffix}`)
  await page.getByLabel('Administradora do sistema (sem acesso operacional implícito)').check()
  await accountForm.getByRole('button', { name: 'Criar conta', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveAccessibleName('Senha inicial — exibição única')
  await discard(page)
  const extraAdmin = (await (await page.request.get('/api/v1/admin/accounts?limit=100')).json()).items
    .find((item: { login: string }) => item.login === `extra.${suffix}`)
  expect(extraAdmin.administrator).toBe(true)

  await page.getByRole('button', { name: 'Criar negócio', exact: true }).click()
  await expect(page.getByLabel('Nome do negócio', { exact: true })).toBeFocused()
  expect(await page.getByLabel('Nome do negócio', { exact: true }).evaluate(input =>
    input instanceof HTMLInputElement && input.validity.valueMissing && input.validationMessage.length > 0)).toBe(true)
  await page.getByLabel('Nome do negócio', { exact: true }).fill(businessName)
  await page.getByLabel('Fuso horário IANA', { exact: true }).fill('Local')
  await page.getByRole('button', { name: 'Criar negócio', exact: true }).click()
  await expect(page.getByRole('alert')).toBeVisible()
  await expect(page.getByLabel('Nome do negócio', { exact: true })).toHaveValue(businessName)
  await page.getByLabel('Fuso horário IANA', { exact: true }).fill('America/Sao_Paulo')
  await page.getByRole('button', { name: 'Criar negócio', exact: true }).click()
  await expect(page.getByText('Negócio criado com sucesso.', { exact: true })).toBeVisible()
  const createdBusiness = (await (await page.request.get('/api/v1/admin/businesses?limit=100')).json()).items
    .find((item: { name: string }) => item.name === businessName)
  expect(createdBusiness).toMatchObject({ name: businessName, timezone: 'America/Sao_Paulo', active: true })
  expect((await (await page.request.get('/api/v1/businesses')).json()).items).toEqual([])

  await page.getByLabel('Conta do vínculo', { exact: true }).selectOption(createdAccount.id)
  await page.getByLabel('Negócio do vínculo', { exact: true }).selectOption(createdBusiness.id)
  await page.getByLabel('Papel operacional', { exact: true }).selectOption('owner')
  await page.getByRole('button', { name: 'Conceder vínculo', exact: true }).click()
  await expect(page.getByText('Vínculo concedido com sucesso.', { exact: true })).toBeVisible()
  const ownerMemberships: { items: Membership[] } = await (await page.request.get('/api/v1/admin/memberships?limit=100')).json()
  expect(ownerMemberships.items.filter(item => item.account_id === createdAccount.id &&
    item.business_id === createdBusiness.id && item.active)).toEqual([
    expect.objectContaining({ role: 'owner' }),
  ])
  const remove = page.getByRole('button', { name: `Remover vínculo de ${accountLogin} em ${businessName}`, exact: true })
  await remove.click()
  await confirm(page)
  await expect(remove).toHaveCount(0)
  await page.getByLabel('Papel operacional', { exact: true }).selectOption('organizer')
  await page.getByRole('button', { name: 'Conceder vínculo', exact: true }).click()
  await expect(remove).toBeVisible()
  await fits(page)

  await page.getByRole('button', { name: `Redefinir senha de ${accountLogin}`, exact: true }).click()
  await confirm(page)
  const resetPassword = await page.getByLabel('Senha inicial', { exact: true }).textContent()
  if (!resetPassword) throw new Error('Expected generated reset credential')
  await discard(page)
  expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0)

  // A separate real cookie jar proves non-admin navigation and revocation without
  // signing the administrator in again or consuming another account's budget.
  const operatorContext = await browser.newContext({ baseURL: 'http://127.0.0.1:4179', viewport: page.viewportSize() })
  try {
    const operator = await operatorContext.newPage()
    operator.on('pageerror', error => errors.push(error.message))
    await operator.goto('/')
    await login(operator, accountLogin, resetPassword)
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText('Troque sua senha inicial')
    const nextPassword = `${resetPassword}-personal`
    await operator.getByLabel('Senha atual', { exact: true }).fill(resetPassword)
    await operator.getByLabel('Nova senha', { exact: true }).fill(nextPassword)
    await operator.getByLabel('Confirme a nova senha', { exact: true }).fill(nextPassword)
    await operator.getByRole('button', { name: 'Alterar senha', exact: true }).click()
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
    await login(operator, accountLogin, nextPassword)
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText('Escolha um negócio')
    await expect(operator.getByRole('link', { name: new RegExp(businessName) })).toBeVisible()
    await expect(operator.getByRole('link', { name: 'Administração', exact: true })).toHaveCount(0)
    await operator.goto('/admin')
    await expect(operator.getByRole('heading', { name: 'Acesso não autorizado' })).toBeVisible()
    expect((await operator.request.get('/api/v1/admin/accounts')).status()).toBe(403)
    const operatorIdentity = await (await operator.request.get('/api/v1/me')).json()
    const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': operatorIdentity.csrf_token }
    const memberships: { items: Membership[] } = await (await page.request.get('/api/v1/admin/memberships?limit=100')).json()
    const membership = memberships.items.find(item => item.account_id === createdAccount.id &&
      item.business_id === createdBusiness.id && item.active)
    if (!membership) throw new Error('Expected active organizer membership')
    expect(membership.role).toBe('organizer')

    for (const command of [
      { method: 'POST', path: '/api/v1/admin/accounts',
        data: { name: 'Conta indevida', login: `denied.${suffix}`, administrator: true } },
      { method: 'POST', path: '/api/v1/admin/businesses',
        data: { name: `Negócio indevido ${suffix}`, timezone: 'Europe/Lisbon' } },
      { method: 'POST', path: '/api/v1/admin/memberships',
        data: { account_id: createdAccount.id, business_id: createdBusiness.id, role: 'owner' } },
      { method: 'DELETE', path: `/api/v1/admin/memberships/${membership.id}`,
        data: { expected_version: membership.version } },
      { method: 'PATCH', path: `/api/v1/admin/accounts/${createdAccount.id}`,
        data: { active: false, expected_version: operatorIdentity.account.version } },
      { method: 'POST', path: `/api/v1/admin/accounts/${createdAccount.id}/reset-password`,
        data: { expected_version: operatorIdentity.account.version } },
      { method: 'PATCH', path: `/api/v1/admin/businesses/${createdBusiness.id}`,
        data: { active: false, expected_version: createdBusiness.version } },
    ]) {
      const forbidden = await operator.request.fetch(command.path, { method: command.method, headers, data: command.data })
      expect(forbidden.status()).toBe(403)
      expect((await forbidden.json()).code).toBe('forbidden')
    }
    const unchangedAccounts: { items: Account[] } = await (await page.request.get('/api/v1/admin/accounts?limit=100')).json()
    expect(unchangedAccounts.items.find(item => item.id === createdAccount.id)).toEqual(operatorIdentity.account)
    expect(unchangedAccounts.items.filter(item => item.login === `denied.${suffix}`)).toHaveLength(0)
    const unchangedBusinesses: { items: Business[] } = await (await page.request.get('/api/v1/admin/businesses?limit=100')).json()
    expect(unchangedBusinesses.items.find(item => item.id === createdBusiness.id)).toEqual(createdBusiness)
    expect(unchangedBusinesses.items.filter(item => item.name === `Negócio indevido ${suffix}`)).toHaveLength(0)
    const unchangedMemberships: { items: Membership[] } = await (await page.request.get('/api/v1/admin/memberships?limit=100')).json()
    expect(unchangedMemberships.items.find(item => item.id === membership.id)).toEqual(membership)
    await operator.goto(`/businesses/${createdBusiness.id}/agenda`)
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText(businessName)
    expect((await operator.request.get(`/api/v1/businesses/${createdBusiness.id}/clients`)).status()).toBe(200)
    const cookie = (await operatorContext.cookies()).find(item => item.httpOnly)
    if (!cookie) throw new Error('Expected an authenticated operator cookie')

    await remove.click()
    await confirm(page)
    await expect(remove).toHaveCount(0)
    expect((await operator.request.get('/api/v1/me')).status()).toBe(200)
    expect((await operatorContext.cookies()).some(item => item.name === cookie.name && item.value === cookie.value)).toBe(true)
    expect((await (await operator.request.get('/api/v1/businesses')).json()).items).toEqual([])
    expect((await operator.request.get(`/api/v1/businesses/${createdBusiness.id}/clients`)).status()).toBe(404)
    expect((await operator.request.post(`/api/v1/businesses/${createdBusiness.id}/clients`, {
      headers, data: { name: 'Cliente após remoção' },
    })).status()).toBe(404)
    await operator.reload()
    await expect(operator.getByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
    await expect(operator.getByRole('navigation', { name: 'Navegação do negócio' })).toHaveCount(0)
    await expect(operator.getByRole('heading', { name: businessName, exact: true })).toHaveCount(0)

    await page.getByRole('button', { name: 'Conceder vínculo', exact: true }).click()
    await expect(remove).toBeVisible()
    await operator.reload()
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText(businessName)
    expect((await operator.request.get(`/api/v1/businesses/${createdBusiness.id}/clients`)).status()).toBe(200)
    expect((await operatorContext.cookies()).some(item => item.name === cookie.name && item.value === cookie.value)).toBe(true)

    // Password change incremented account.version. Refresh before choosing a
    // new expected_version, then confirm actual existing-session revocation.
    await page.reload()
    await page.getByRole('button', { name: `Desativar conta ${accountLogin}`, exact: true }).click()
    await expect(page.getByRole('dialog')).toContainText('Não exclui a conta')
    await page.getByRole('dialog').getByRole('button', { name: 'Cancelar', exact: true }).focus()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(page.getByRole('button', { name: `Desativar conta ${accountLogin}`, exact: true })).toBeFocused()
    await page.getByRole('button', { name: `Desativar conta ${accountLogin}`, exact: true }).click()
    await confirm(page)
    await expect(page.getByRole('button', { name: `Desativar conta ${accountLogin}`, exact: true })).toHaveCount(0)
    expect((await operator.request.get('/api/v1/me')).status()).toBe(401)
    for (const path of ['/api/v1/me', '/api/v1/businesses', `/api/v1/businesses/${createdBusiness.id}/clients`]) {
      expect((await operator.request.get(path, { headers: { Cookie: `${cookie.name}=${cookie.value}` } })).status()).toBe(401)
    }
    expect((await operator.request.post(`/api/v1/businesses/${createdBusiness.id}/clients`, {
      headers, data: { name: 'Cliente após desativação' },
    })).status()).toBe(401)
    await operator.reload()
    await expect(operator).toHaveURL('/')
    await expect(operator.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
    await expect(operator.getByRole('heading', { name: businessName, exact: true })).toHaveCount(0)
    await expect(operator.getByText(`Pessoa CRUD ${suffix}`, { exact: true })).toHaveCount(0)
    await expect(operator.getByRole('navigation', { name: 'Navegação do negócio' })).toHaveCount(0)
    await expect(page.getByLabel('Conta do vínculo').getByRole('option', { name: new RegExp(accountLogin) })).toHaveCount(0)
  } finally { await operatorContext.close() }

  // Competing real command changes the version after the list was rendered.
  const me = await (await page.request.get('/api/v1/me')).json()
  const competing = await page.request.patch(`/api/v1/admin/businesses/${createdBusiness.id}`, {
    headers: { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token },
    data: { active: true, expected_version: createdBusiness.version },
  })
  expect(competing.status()).toBe(200)
  const deactivate = page.getByRole('button', { name: `Desativar negócio ${businessName}`, exact: true })
  await deactivate.click()
  await confirm(page)
  await expect(page.getByRole('alert')).toContainText('Os dados mudaram')
  await expect(deactivate).toBeVisible()
  await deactivate.click()
  await confirm(page)
  await expect(deactivate).toHaveCount(0)
  await expect(page.getByLabel('Negócio do vínculo').getByRole('option', { name: businessName, exact: true })).toHaveCount(0)
  await fits(page)
  await page.getByRole('button', { name: 'Sair', exact: true }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Entre na sua conta')
  expect(errors).toEqual([])
})
