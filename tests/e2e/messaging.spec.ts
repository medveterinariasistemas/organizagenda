import { expect, test } from '@playwright/test'

interface Fixture {
  login: string; initialPassword: string; nextPassword: string; businessId: string; businessName: string
  otherBusinessId: string; adminLogin: string; adminPassword: string
}
test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('WhatsApp is operated by the organizer, not the responsible, without assuming a configured official channel', async ({ page, playwright }, info) => {
  test.setTimeout(90_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL fixture')
  const f = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]!
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(f.login)
  await page.getByLabel('Senha', { exact: true }).fill(f.initialPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByLabel('Senha atual', { exact: true }).fill(f.initialPassword)
  await page.getByLabel('Nova senha', { exact: true }).fill(f.nextPassword)
  await page.getByLabel('Confirme a nova senha', { exact: true }).fill(f.nextPassword)
  await page.getByRole('button', { name: 'Alterar senha', exact: true }).click()
  await page.getByLabel('Login', { exact: true }).fill(f.login)
  await page.getByLabel('Senha', { exact: true }).fill(f.nextPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByRole('link', { name: `${f.businessName} Fuso: America/Sao_Paulo` }).click()
  // A responsável não opera o WhatsApp: a área é da organizadora de agendas.
  await expect(page.getByRole('link', { name: 'WhatsApp', exact: true })).toHaveCount(0)
  await page.getByRole('link', { name: 'Com a organizadora', exact: true }).click()
  await expect(page.getByText('CRM, campanhas e WhatsApp ficam com a organizadora', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Convidar uma organizadora' })).toHaveAttribute('href', '/convites')
  expect((await page.request.get(`/api/v1/businesses/${f.businessId}/whatsapp-channel`)).status()).toBe(403)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  const me = await (await page.request.get('/api/v1/me')).json()
  const workspaces = await (await page.request.get('/api/v1/businesses')).json()
  expect(workspaces.items[0].roles).toEqual(['owner'])

  const admin = await playwright.request.newContext({ baseURL: 'http://127.0.0.1:4179' })
  try {
    const origin = { Origin: 'http://127.0.0.1:4179' }
    expect((await admin.post('/api/v1/sessions', { headers: origin, data: { login: f.adminLogin, password: f.adminPassword } })).status()).toBe(204)
    const identity = await (await admin.get('/api/v1/me')).json()
    const headers = { ...origin, 'X-CSRF-Token': identity.csrf_token as string }
    expect((await admin.get(`/api/v1/businesses/${f.businessId}/whatsapp-channel`)).status()).toBe(404)
    const assignments = await (await admin.get('/api/v1/admin/memberships')).json()
    const membership = assignments.items.find((item: { business_id: string; account_id: string }) =>
      item.business_id === f.businessId && item.account_id === me.account.id)
    expect(membership).toBeDefined()
    expect((await admin.post('/api/v1/admin/memberships', { headers, data: { business_id: f.businessId, account_id: me.account.id, role: 'organizer' } })).status()).toBe(201)
    expect((await admin.delete(`/api/v1/admin/memberships/${membership.id}`, { headers, data: { expected_version: membership.version } })).status()).toBe(204)
    await page.reload()
    await page.getByRole('link', { name: 'WhatsApp', exact: true }).click()
    await expect(page.getByText('Canal ainda não configurado', { exact: true })).toBeVisible()
    await expect(page.getByText('Lembretes ainda não configurados.', { exact: true })).toBeVisible()
    await expect(page.getByRole('form', { name: 'Editar lembretes' })).toBeVisible()
    const lead = page.getByLabel('Antecedência em minutos', { exact: true })
    await expect(lead).toBeEmpty()
    await page.getByRole('button', { name: 'Salvar lembretes', exact: true }).click()
    await expect(page.getByText('Informe um número inteiro de minutos, a partir de 1.', { exact: true })).toBeVisible()
    await lead.fill('90')
    await expect(lead).toHaveValue('90')
    expect((await (await page.request.get('/api/v1/businesses')).json()).items[0].roles).toEqual(['organizer'])
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.goto(`/businesses/${f.otherBusinessId}/whatsapp`)
    await expect(page.getByText('Negócio não disponível', { exact: true })).toBeVisible()
    await expect(page.getByRole('region', { name: 'WhatsApp e lembretes', exact: true })).toHaveCount(0)
    expect((await page.request.get(`/api/v1/businesses/${f.otherBusinessId}/whatsapp-channel`)).status()).toBe(404)
    expect(errors).toEqual([])
  } finally {
    await admin.dispose()
  }
})
