import { expect, test, type Page, type Route } from '@playwright/test'

interface Fixture {
  catalogLogin: string
  catalogPassword: string
  catalogName: string
  catalogBusinessId: string
  catalogBusinessName: string
  catalogSecondId: string
  catalogSecondName: string
  otherBusinessId: string
}

test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
async function confirm(page: Page) {
  await page.getByRole('dialog').getByRole('button', { name: 'Confirmar', exact: true }).click()
}
async function changeActive(page: Page, name: string) {
  await page.getByRole('button', { name: `Desativar ${name}`, exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText('Agendamentos existentes e histórico serão preservados')
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Confirmar' })).toBeFocused()
  await fits(page)
  await confirm(page)
  await expect(page.getByText('Cadastro desativado. Histórico preservado.', { exact: true })).toBeVisible()
  await page.getByLabel('Exibir cadastros').selectOption('inactive')
  await page.getByRole('button', { name: `Reativar ${name}`, exact: true }).click()
  await confirm(page)
  await expect(page.getByText('Cadastro reativado com sucesso.', { exact: true })).toBeVisible()
  await page.getByLabel('Exibir cadastros').selectOption('active')
  await expect(page.getByRole('button', { name: `Editar ${name}`, exact: true })).toBeVisible()
}

test('real scoped catalog CRUD, pagination, failures and business/session isolation', async ({ page }, info) => {
  test.setTimeout(90_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use npm run test:e2e with explicit isolated PostgreSQL opt-in')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture?.catalogLogin) throw new Error('Missing independent catalog fixture')
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  const base = `/api/v1/businesses/${fixture.catalogBusinessId}`
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByRole('link', { name: `${fixture.catalogBusinessName} Fuso: America/Sao_Paulo` }).click()
  await page.goto(`/businesses/${fixture.catalogBusinessId}/team`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(fixture.catalogBusinessName)
  await expect(page.getByRole('main')).toBeFocused()
  await expect(page.getByRole('listitem').filter({ hasText: 'Profissional inicial' })).toHaveCount(25)
  const next = page.waitForResponse(response => response.url().includes('/professionals?') && response.url().includes('cursor='))
  await page.getByRole('button', { name: 'Carregar mais cadastros' }).click()
  expect((await next).status()).toBe(200)
  await expect(page.getByRole('listitem').filter({ hasText: 'Profissional inicial' })).toHaveCount(26)
  await expect(page.getByRole('button', { name: 'Carregar mais cadastros' })).toHaveCount(0)
  await fits(page)

  await page.getByRole('button', { name: 'Cadastrar profissional', exact: true }).click()
  await expect(page.getByText('Informe um nome.', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Nome do profissional')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.getByRole('button', { name: 'Usar meu nome' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByLabel('Nome do profissional')).toHaveValue(fixture.catalogName)
  await page.getByRole('button', { name: 'Cadastrar profissional', exact: true }).click()
  await expect(page.getByText('Profissional cadastrado com sucesso.', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: `Editar ${fixture.catalogName}`, exact: true }).click()
  await expect(page.getByLabel('Nome do profissional')).toBeFocused()
  await page.getByLabel('Nome do profissional').fill('Equipe atualizada')
  await page.getByRole('button', { name: 'Salvar alterações' }).click()
  await expect(page.getByText('Cadastro atualizado com sucesso.', { exact: true })).toBeVisible()
  await changeActive(page, 'Equipe atualizada')
  const professionals = (await (await page.request.get(`${base}/professionals?include_inactive=true&limit=100`)).json()).items
  const registered = professionals.find((item: { name: string }) => item.name === 'Equipe atualizada')
  expect(registered.account_id).toBeUndefined()
  expect(registered.active).toBe(true)
  expect(registered.version).toBe(4)
  expect(professionals).toHaveLength(27)

  await page.goto(`/businesses/${fixture.catalogBusinessId}/services`)
  await expect(page.getByRole('heading', { name: 'Nenhum cadastro nesta seleção' })).toBeVisible()
  await expect(page.getByText(/Agendamentos existentes mantêm a duração reservada/)).toBeVisible()
  await page.getByLabel('Nome do serviço').fill('Corte')
  for (const duration of ['', '0', '-1', '1.5', '2147483648']) {
    await page.getByLabel('Duração em minutos').fill(duration)
    await page.getByRole('button', { name: 'Cadastrar serviço', exact: true }).click()
    await expect(page.getByText(/Informe a duração em minutos/)).toBeVisible()
    await expect(page.getByLabel('Duração em minutos')).toBeFocused()
  }
  await page.getByLabel('Duração em minutos').fill('30')

  let release!: () => void
  let arrived!: () => void
  const held = new Promise<void>(resolve => { release = resolve })
  const reached = new Promise<void>(resolve => { arrived = resolve })
  const hold = async (route: Route) => {
    if (route.request().method() === 'POST') { arrived(); await held }
    await route.continue()
  }
  await page.route(`${base}/services`, hold)
  const created = page.waitForResponse(response => response.url().endsWith(`${base}/services`) && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Cadastrar serviço', exact: true }).click()
  await reached
  await expect(page.getByRole('form')).toHaveAttribute('aria-busy', 'true')
  await expect(page.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
  await expect(page.getByText('Serviço cadastrado com sucesso.', { exact: true })).toHaveCount(0)
  release()
  const response = await created
  expect(response.status()).toBe(201)
  const service = await response.json() as { id: string; version: number }
  await page.unroute(`${base}/services`, hold)
  await expect(page.getByText('Serviço cadastrado com sucesso.', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Editar Corte', exact: true }).click()
  await page.getByLabel('Nome do serviço').fill('Corte revisado')
  await page.getByLabel('Duração em minutos').fill('45')
  const me = await (await page.request.get('/api/v1/me')).json()
  const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token as string }
  const competing = await page.request.patch(`${base}/services/${service.id}`, {
    headers, data: { name: 'Alteração concorrente', expected_version: service.version },
  })
  expect(competing.status()).toBe(200)
  const conflict = page.waitForResponse(response => response.request().method() === 'PATCH' && response.status() === 409)
  await page.getByRole('button', { name: 'Salvar alterações' }).click()
  await conflict
  await expect(page.getByRole('alert')).toContainText('não será repetida automaticamente')
  await expect(page.getByLabel('Nome do serviço')).toHaveValue('Corte revisado')
  await expect(page.getByLabel('Duração em minutos')).toHaveValue('45')
  await expect(page.getByRole('button', { name: 'Salvar alterações' })).toBeDisabled()
  await page.getByRole('button', { name: 'Atualizar para revisão' }).click()
  await expect(page.getByText(/Cadastro atualizado para revisão/)).toBeVisible()
  await page.getByRole('button', { name: 'Salvar alterações' }).click()
  await expect(page.getByText('Cadastro atualizado com sucesso.', { exact: true })).toBeVisible()
  await changeActive(page, 'Corte revisado')
  await fits(page)

  // Corrupt only the outgoing command; the rejection is from the genuine API.
  await page.getByLabel('Nome do serviço').fill('Manter rascunho')
  await page.getByLabel('Duração em minutos').fill('20')
  await page.route(`${base}/services`, async route => {
    if (route.request().method() === 'POST') {
      await route.continue({ postData: JSON.stringify({ name: 'Manter rascunho', duration_minutes: 0 }) })
    } else await route.continue()
  })
  const invalid = page.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith(`${base}/services`))
  await page.getByRole('button', { name: 'Cadastrar serviço', exact: true }).click()
  expect((await invalid).status()).toBe(422)
  await expect(page.getByRole('alert')).toContainText('Seus dados foram mantidos')
  await expect(page.getByLabel('Nome do serviço')).toHaveValue('Manter rascunho')
  await expect(page.getByLabel('Duração em minutos')).toHaveValue('20')
  await page.getByLabel('Nome do serviço').fill('Rascunho corrigido')
  await expect(page.getByLabel('Nome do serviço')).toBeFocused()
  await page.unroute(`${base}/services`)

  const beforeFailedSave = await (await page.request.get(`${base}/services?include_inactive=true&limit=100`)).json()
  await page.route(`${base}/services`, async route => {
    if (route.request().method() === 'POST') await route.abort('connectionfailed')
    else await route.continue()
  })
  await page.getByRole('button', { name: 'Cadastrar serviço', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('Não foi possível confirmar o resultado.')
  await expect(page.getByLabel('Nome do serviço')).toHaveValue('Rascunho corrigido')
  await expect(page.getByLabel('Duração em minutos')).toHaveValue('20')
  await expect(page.getByRole('button', { name: 'Cadastrar serviço', exact: true })).toBeEnabled()
  await expect(page.getByText('Serviço cadastrado com sucesso.', { exact: true })).toHaveCount(0)
  expect(await (await page.request.get(`${base}/services?include_inactive=true&limit=100`)).json()).toEqual(beforeFailedSave)
  await page.unroute(`${base}/services`)

  await page.getByRole('link', { name: 'Trocar negócio' }).click()
  await page.getByRole('link', { name: `${fixture.catalogSecondName} Fuso: Europe/Lisbon` }).click()
  await page.goto(`/businesses/${fixture.catalogSecondId}/services`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(fixture.catalogSecondName)
  await expect(page.getByLabel('Nome do serviço')).toHaveValue('')
  await expect(page.getByRole('heading', { name: 'Nenhum cadastro nesta seleção' })).toBeVisible()
  await expect(page.getByText('Corte revisado', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect((await page.request.get(`/api/v1/businesses/${fixture.otherBusinessId}/professionals`)).status()).toBe(404)
  expect((await page.request.post(`/api/v1/businesses/${fixture.otherBusinessId}/services`, {
    headers, data: { name: 'Não autorizado', duration_minutes: 30 },
  })).status()).toBe(404)
  await page.goto(`/businesses/${fixture.otherBusinessId}/team`)
  await expect(page.getByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
  await expect(page.getByLabel('Nome do profissional')).toHaveCount(0)
  await fits(page)

  await page.goto(`/businesses/${fixture.catalogBusinessId}/services`)
  await expect(page.getByRole('button', { name: 'Editar Corte revisado', exact: true })).toBeVisible()
  const revoked = await page.request.delete('/api/v1/sessions/current', { headers })
  expect(revoked.status()).toBe(204)
  await page.getByLabel('Nome do serviço').fill('Sessão encerrada')
  await page.getByLabel('Duração em minutos').fill('15')
  await page.getByRole('button', { name: 'Cadastrar serviço', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Entre na sua conta' })).toBeVisible()
  await expect(page.getByLabel('Nome do serviço')).toHaveCount(0)
  await expect(page.getByText('Corte revisado', { exact: true })).toHaveCount(0)
  await fits(page)
  expect(errors).toEqual([])
})
