import { expect, test } from '@playwright/test'

interface Fixture {
  login: string; initialPassword: string; nextPassword: string; businessId: string; businessName: string
  otherBusinessId: string; campaignTemplateId: string
}
test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('campaign review materializes the chosen audience and cancellation preserves committed records without sending', async ({ page }, info) => {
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
  const me = await (await page.request.get('/api/v1/me')).json()
  const headers = { Origin: 'http://127.0.0.1:4179', 'X-CSRF-Token': me.csrf_token as string }
  const base = `/api/v1/businesses/${f.businessId}`
  await page.getByRole('link', { name: 'WhatsApp', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Situação do canal', exact: true })).toContainText('Snapshot sintético de teste')
  await expect(page.getByText('Pronto para enviar', { exact: true })).toBeVisible()
  const models = page.getByRole('region', { name: 'Modelos por finalidade', exact: true })
  await expect(models.getByText('convite_revisado', { exact: true })).toBeVisible()
  await expect(models.getByText('Idioma: pt_BR · Aprovado pelo WhatsApp', { exact: true })).toBeVisible()
  await expect(models.getByRole('heading', { name: 'Para lembretes de horário', exact: true })).toBeVisible()
  await expect(models.getByText('Nenhum modelo aprovado e revisado para esta finalidade. Procure a administração.', { exact: true })).toBeVisible()
  for (const field of ['diagnosis', 'procedure', 'variables']) {
    const invalid = await page.request.post(`${base}/campaigns/preview`, {
      headers, data: { template_id: f.campaignTemplateId, audience: { mode: 'all', history: 'all' }, [field]: 'synthetic-forbidden-field' },
    })
    expect(invalid.status()).toBe(400)
    expect((await invalid.json()).code).toBe('invalid_json')
  }
  const authorizedResponse = await page.request.post(`${base}/clients`, { headers, data: { name: 'Cliente autorizada', phone: '+5511999990001' } })
  expect(authorizedResponse.status()).toBe(201)
  const authorized = await authorizedResponse.json()
  expect((await page.request.post(`${base}/clients`, { headers, data: { name: 'Cliente sem permissão', phone: '+5511999990002' } })).status()).toBe(201)
  expect((await page.request.post(`${base}/clients`, { headers, data: { name: 'Cliente sem telefone' } })).status()).toBe(201)
  expect((await page.request.post(`${base}/clients/${authorized.id}/consents`, { headers, data: {
    purpose: 'campaign', state: 'granted', source: 'Autorização de teste isolado', occurred_at: new Date(Date.now() - 60_000).toISOString(),
    destination: authorized.phone, expected_destination_version: authorized.destination_version, expected_version: 0,
  } })).status()).toBe(201)
  await page.getByRole('link', { name: 'Campanhas', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Campanhas agendadas', exact: true })).toBeVisible()
  await page.getByLabel('Modelo de marketing', { exact: true }).selectOption(f.campaignTemplateId)
  const time = page.getByLabel('Data e hora do envio', { exact: true })
  await time.fill('2020-01-01T10:00')
  await page.getByRole('button', { name: 'Consultar prévia', exact: true }).click()
  await expect(page.getByText('Escolha uma data e hora no futuro.', { exact: true })).toBeVisible()
  // O campo usa o relógio do negócio (America/Sao_Paulo); a API recebe o instante com offset.
  const future = new Intl.DateTimeFormat('sv-SE', { timeZone: 'America/Sao_Paulo', dateStyle: 'short', timeStyle: 'short' })
    .format(new Date(Date.now() + 2 * 3_600_000)).replace(' ', 'T')
  await time.fill(future)
  const previewResponse = page.waitForResponse(response => response.url().endsWith(`${base}/campaigns/preview`) && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Consultar prévia', exact: true }).click()
  const previewHTTP = await previewResponse
  expect(previewHTTP.status()).toBe(200)
  expect(await previewHTTP.json()).toMatchObject({
    matched: 3, eligible: 1,
    exclusions: [{ reason: 'consent_required', count: 1 }, { reason: 'missing_destination', count: 1 }],
  })
  const review = page.getByRole('region', { name: 'Revisar campanha', exact: true })
  await expect(review.getByText(/3 no público · 1 elegível\(is\) agora/)).toBeVisible()
  await expect(review.getByText(/Cliente sem número de WhatsApp/)).toBeVisible()
  await expect(review.getByText(/Sem consentimento atual para campanhas/)).toBeVisible()
  expect((await (await page.request.get(`${base}/campaigns`)).json()).items).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.getByLabel('Tipo de público', { exact: true }).selectOption('clients')
  await expect(review).toHaveCount(0)
  await page.getByRole('button', { name: 'Consultar prévia', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Confirmar agendamento da campanha', exact: true })).toHaveCount(0)
  expect((await (await page.request.get(`${base}/campaigns`)).json()).items).toEqual([])
  await page.getByRole('checkbox', { name: 'Cliente autorizada', exact: true }).check()
  await page.getByLabel('Histórico do público', { exact: true }).selectOption('none')
  await page.getByRole('button', { name: 'Consultar prévia', exact: true }).click()
  await expect(review.getByText(/1 no público · 1 elegível\(is\) agora/)).toBeVisible()
  await page.getByRole('button', { name: 'Confirmar agendamento da campanha', exact: true }).click()
  await expect(page.getByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.', { exact: true })).toBeVisible()
  const records = (await (await page.request.get(`${base}/campaigns`)).json()).items
  expect(records).toHaveLength(1)
  expect(records[0].audience).toEqual({ mode: 'clients', client_ids: [authorized.id], history: 'none' })
  expect(records[0].recipient_count).toBe(1)
  expect(Date.parse(records[0].send_at)).toBe(Date.parse(`${future}:00-03:00`))
  await page.getByRole('button', { name: 'Cancelar campanha convite_revisado', exact: true }).click()
  expect((await (await page.request.get(`${base}/campaigns/${records[0].id}`)).json()).status).toBe('scheduled')
  await page.getByRole('button', { name: 'Confirmar cancelamento', exact: true }).click()
  await expect(page.getByText('Cancelamento salvo. Resultados já submetidos foram preservados; isso não desfaz mensagens.', { exact: true })).toBeVisible()
  const canceled = await (await page.request.get(`${base}/campaigns/${records[0].id}`)).json()
  expect(canceled.status).toBe('canceled')
  expect(canceled.version).toBe(2)
  expect(canceled.recipient_count).toBe(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.goto(`/businesses/${f.otherBusinessId}/campaigns`)
  await expect(page.getByText('Negócio não disponível', { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Campanhas agendadas', exact: true })).toHaveCount(0)
  expect((await page.request.get(`/api/v1/businesses/${f.otherBusinessId}/campaigns`)).status()).toBe(404)
  expect(errors).toEqual([])
})
