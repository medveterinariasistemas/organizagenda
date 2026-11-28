import { expect, test, type Page } from '@playwright/test'

interface Fixture {
  catalogLogin: string; catalogPassword: string; catalogBusinessId: string; catalogBusinessName: string
  catalogSecondId: string; catalogSecondName: string; availabilityServiceId: string
}
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('CRM intersects completed-service and elapsed-day segments and counts local starts by current state', async ({ page }, info) => {
  test.setTimeout(120_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL fixture')
  const f = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]!
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(f.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(f.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await page.getByRole('link', { name: `${f.catalogBusinessName} Fuso: America/Sao_Paulo` }).click()
  const me = await (await page.request.get('/api/v1/me')).json()
  const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token as string }
  const base = `/api/v1/businesses/${f.catalogBusinessId}`
  expect((await page.request.post(`${base}/clients`, { headers, data: { name: 'Eva sem histórico' } })).status()).toBe(201)
  await page.goto(`/businesses/${f.catalogBusinessId}/crm`)
  await expect(page.getByText('Última visita concluída: 15/01/2025, 10:00', { exact: true })).toBeVisible()
  await expect(page.getByText('Sem atendimento concluído — fora da reativação por inatividade', { exact: true })).toBeVisible()
  await fits(page)
  await page.getByRole('button', { name: 'Ver perfil de Cliente reservada' }).click()
  const profile = page.getByRole('region', { name: 'Perfil da cliente' })
  await expect(profile.getByTitle('15/01/2025, 10:00')).toContainText('15/01/2025')
  await expect(profile.getByText('Corte antigo', { exact: true })).toBeVisible()
  await profile.getByRole('button', { name: 'Fechar perfil' }).click()
  await page.getByLabel('Histórico de atendimento').selectOption('none')
  await page.getByRole('button', { name: 'Aplicar segmento' }).click()
  await expect(page.getByRole('button', { name: 'Ver perfil de Eva sem histórico' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Ver perfil de Cliente reservada' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Ver perfil de Eva sem histórico' }).click()
  await expect(profile.getByText('Sem atendimento concluído. Fora da reativação por inatividade.', { exact: true })).toBeVisible()
  await profile.getByRole('button', { name: 'Fechar perfil' }).click()
  await page.getByLabel('Dias sem retornar').fill('0')
  await page.getByRole('button', { name: 'Aplicar segmento' }).click()
  await expect(page.getByText('Informe um número inteiro de dias, a partir de 1.', { exact: true })).toBeVisible()
  await page.getByLabel('Dias sem retornar').fill('30')
  await page.getByRole('button', { name: 'Aplicar segmento' }).click()
  await expect(page.getByText('Nenhuma cliente no segmento', { exact: true })).toBeVisible()
  await page.getByLabel('Histórico de atendimento').selectOption('completed')
  await page.getByLabel('Serviço consumido').selectOption({ label: 'Corte atual (inativo)' })
  await page.getByRole('button', { name: 'Aplicar segmento' }).click()
  await expect(page.getByRole('button', { name: 'Ver perfil de Cliente reservada' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Ver perfil de Eva sem histórico' })).toHaveCount(0)

  const indicators = page.getByRole('region', { name: 'Indicadores operacionais' })
  await page.getByLabel('De', { exact: true }).fill('2025-01-15')
  await page.getByLabel('Até', { exact: true }).fill('2025-01-14')
  await page.getByRole('button', { name: 'Consultar indicadores' }).click()
  await expect(page.getByText('A data final não pode ser antes da inicial.', { exact: true })).toBeVisible()
  // "Até" é inclusivo na tela; a API recebe o limite exclusivo do dia seguinte.
  await page.getByLabel('Até', { exact: true }).fill('2025-01-15')
  const counted = page.waitForResponse(response => response.url().includes(`${base}/indicators?`) &&
    new URL(response.url()).searchParams.get('from') === '2025-01-15' &&
    new URL(response.url()).searchParams.get('to') === '2025-01-16')
  await page.getByRole('button', { name: 'Consultar indicadores' }).click()
  const countResponse = await counted
  expect(countResponse.status()).toBe(200)
  expect(await countResponse.json()).toMatchObject({
    from: '2025-01-15', to: '2025-01-16', timezone: 'America/Sao_Paulo',
    counts: { scheduled: 1, confirmed: 1, completed: 1, canceled: 1, no_show: 1 },
    services: [{ service_id: f.availabilityServiceId, service_name: 'Corte atual', completed: 1 }],
  })
  await expect(indicators.getByText('Período: 15/01/2025 a 15/01/2025')).toBeVisible()
  // The overnight continuation and exact exclusive-end start are excluded;
  // the late local start is included even though its UTC day is the 16th.
  for (const label of ['Agendado', 'Confirmado', 'Realizado', 'Cancelado', 'Não compareceu']) {
    await expect(indicators.locator('.indicator-counts div').filter({ has: page.getByText(label, { exact: true }) }).locator('dd')).toHaveText('1')
  }
  await expect(indicators.getByText('Corte atual', { exact: true })).toBeVisible()
  await expect(indicators.getByText('1 atendimento', { exact: true })).toBeVisible()
  await fits(page)
  await page.getByLabel('De', { exact: true }).fill('2025-01-16')
  await page.getByLabel('Até', { exact: true }).fill('2025-01-16')
  await page.getByRole('button', { name: 'Consultar indicadores' }).click()
  await expect(indicators.getByText('Nenhum atendimento concluído neste período.', { exact: true })).toBeVisible()
  await expect(indicators.locator('.indicator-counts div').filter({ has: page.getByText('Realizado', { exact: true }) }).locator('dd')).toHaveText('0')
  await page.getByRole('link', { name: 'Trocar negócio', exact: true }).click()
  await page.getByRole('link', { name: `${f.catalogSecondName} Fuso: Europe/Lisbon` }).click()
  await page.goto(`/businesses/${f.catalogSecondId}/crm`)
  await expect(page.getByText('Nenhuma cliente no segmento', { exact: true })).toBeVisible()
  await expect(page.getByText('Nenhum atendimento concluído neste período.', { exact: true })).toBeVisible()
  await expect(page.locator('.indicator-counts dd')).toHaveText(['0', '0', '0', '0', '0'])
  await fits(page)
})
