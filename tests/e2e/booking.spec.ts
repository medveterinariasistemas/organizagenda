import { expect, test, type Page } from '@playwright/test'

interface Fixture {
  catalogLogin: string; catalogPassword: string
  catalogBusinessId: string; catalogBusinessName: string
  availabilityProfessionalId: string; availabilityServiceId: string
  publicBookingSlug: string
}
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
const phones: Record<string, string> = { chromium: '(27) 99800-1001', 'tablet-chromium': '(27) 99800-1002', 'mobile-chromium': '(27) 99800-1003' }

test.use({ trace: 'off', screenshot: 'off', video: 'off' })
test.afterEach(async ({ page }) => { await page.goto('about:blank') })
test('public booking link creates a pending request that the team confirms in the agenda', async ({ page }, info) => {
  test.setTimeout(120_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL acceptance fixture')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture?.publicBookingSlug) throw new Error('Missing public booking fixture')
  const sessionRequests: string[] = []
  page.on('request', request => { if (new URL(request.url()).pathname === '/api/v1/me') sessionRequests.push(request.url()) })

  // Cliente final, sem conta.
  await page.goto(`/agendar/${fixture.publicBookingSlug}`)
  await expect(page.getByRole('heading', { name: fixture.catalogBusinessName, exact: true })).toBeVisible()
  await fits(page)
  await page.getByRole('radio', { name: /Corte/ }).click()
  // Só a profissional com expediente aparece.
  await expect(page.getByRole('radio', { name: /Lia Sem expediente/ })).toHaveCount(0)
  await page.getByRole('radio', { name: /Bia Disponível/ }).click()
  await page.getByRole('radiogroup', { name: 'Dias' }).getByRole('radio', { name: /^segunda-feira/ }).nth(1).click()
  const slots = page.getByRole('radiogroup', { name: 'Horários livres' })
  await expect(slots.getByRole('radio').first()).toBeVisible()
  const chosen = (await slots.getByRole('radio').first().textContent())?.trim() ?? ''
  await slots.getByRole('radio').first().click()
  await page.getByRole('button', { name: 'Pedir agendamento', exact: true }).click()
  await expect(page.getByText('Informe seu nome.', { exact: true })).toBeVisible()
  await page.getByLabel('Seu nome', { exact: true }).fill(`Pedido ${info.project.name}`)
  await page.getByLabel('WhatsApp com DDD', { exact: true }).fill(phones[info.project.name] ?? '(27) 99800-1999')
  const created = page.waitForResponse(response => response.url().endsWith(`/api/v1/public/booking/${fixture.publicBookingSlug}/requests`))
  await page.getByRole('button', { name: 'Pedir agendamento', exact: true }).click()
  const response = await created
  expect(response.status()).toBe(201)
  expect(response.request().headers()['x-csrf-token']).toBeUndefined()
  const booking = await response.json() as { id: string; start: string; status: string }
  expect(booking.status).toBe('scheduled')
  await expect(page.getByRole('heading', { name: 'Pedido enviado!', exact: true })).toBeVisible()
  await expect(page.getByText(new RegExp(`às ${chosen}`))).toBeVisible()
  expect(sessionRequests).toEqual([])
  await fits(page)

  // Link inexistente não revela nada.
  await page.goto('/agendar/zzzzzzzzzzzzzz')
  await expect(page.getByRole('heading', { name: 'Agendamento indisponível', exact: true })).toBeVisible()

  // A equipe vê o pedido marcado na agenda e confirma.
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  const overview = page.getByRole('region', { name: 'Visão geral de hoje' })
  await expect(overview.getByText(/pedido aguardando sua confirmação/)).toBeVisible()
  await page.getByRole('link', { name: `${fixture.catalogBusinessName} Fuso: America/Sao_Paulo` }).click()
  const date = await page.evaluate(([start]) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Sao_Paulo' }).format(new Date(start!)), [booking.start])
  await page.getByLabel('Data da agenda').fill(date)
  const block = page.getByRole('button', { name: `Consultar agendamento de Pedido ${info.project.name}` })
  await expect(block).toContainText('Link')
  await block.click()
  const editor = page.getByRole('region', { name: 'Operação de agendamento' })
  await expect(editor.getByText(/Pedido feito pelo link de agendamento/)).toBeVisible()
  await editor.getByLabel('Resultado do atendimento').selectOption('confirmed')
  await editor.getByRole('button', { name: 'Registrar resultado', exact: true }).click()
  await expect(editor.getByText('Resultado registrado.', { exact: true })).toBeVisible()
  const stored = await (await page.request.get(`/api/v1/businesses/${fixture.catalogBusinessId}/appointments/${booking.id}`)).json()
  expect(stored).toMatchObject({ status: 'confirmed', source: 'public', client_name: `Pedido ${info.project.name}` })
})

test('organizer works a lead through the funnel and sees it in her monthly results', async ({ page }, info) => {
  test.setTimeout(120_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL acceptance fixture')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture) throw new Error('Missing organizer fixture')
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Escolha um negócio', exact: true })).toBeVisible()
  await page.goto(`/businesses/${fixture.catalogBusinessId}/prospecting`)
  await expect(page.getByRole('heading', { name: 'Nenhum lead ainda', exact: true })).toBeVisible()

  const name = `Lead ${info.project.name}`
  await page.getByRole('button', { name: 'Novo lead', exact: true }).click()
  const form = page.getByRole('form', { name: 'Cadastrar lead' })
  await form.getByLabel('Nome', { exact: true }).fill(name)
  await form.getByLabel('Telefone (opcional)', { exact: true }).fill(phones[info.project.name]!.replace('99800', '99700'))
  await form.getByLabel('Origem', { exact: true }).selectOption('instagram')
  await form.getByLabel('Próximo passo', { exact: true }).fill('Mandar tabela de preços')
  await form.getByRole('button', { name: 'Cadastrar lead', exact: true }).click()
  await expect(page.getByText('Lead cadastrado.', { exact: true })).toBeVisible()
  const card = page.getByRole('button', { name: new RegExp(`^${name}, Contato, próximo passo: Mandar tabela de preços`) })
  await expect(card).toBeVisible()
  await fits(page)

  await card.click()
  const converted = page.waitForResponse(response => response.url().endsWith('/convert'))
  await page.getByRole('button', { name: 'Converter em cliente e agendar', exact: true }).click()
  const result = await (await converted).json() as { client: { id: string }; client_created: boolean }
  expect(result.client_created).toBe(true)
  await expect(page).toHaveURL(new RegExp(`/businesses/${fixture.catalogBusinessId}/agenda$`))
  await expect(page.getByLabel('Cliente do agendamento', { exact: true })).toHaveValue(result.client.id)
  await page.getByRole('button', { name: 'Fechar agendamento', exact: true }).click()
  await expect(page.getByLabel('Cliente do agendamento', { exact: true })).toHaveCount(0)

  await page.goto(`/businesses/${fixture.catalogBusinessId}/prospecting`)
  const booked = page.getByRole('region', { name: /^Agendou/ })
  await expect(booked.getByRole('button', { name: new RegExp(`^${name}, Agendou`) })).toBeVisible()

  await page.goto(`/businesses/${fixture.catalogBusinessId}/results`)
  await expect(page.getByRole('heading', { name: 'Meu resultado neste negócio', exact: true })).toBeVisible()
  await expect(page.getByText('1 convertido em clientes', { exact: true })).toBeVisible()
  await expect(page.getByText('Mensalidade e comissão ainda não definidas.', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /mensalidade e comissão/ })).toHaveCount(0)
  await fits(page)

  await page.goto('/resultados')
  const totals = page.getByLabel('Totais do mês')
  await expect(totals.getByText('Leads convertidos', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: fixture.catalogBusinessName, exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: `Segundo catálogo ${info.project.name}`, exact: true })).toBeVisible()
  await fits(page)
})

const managePhones: Record<string, string> = { chromium: '(27) 99800-2001', 'tablet-chromium': '(27) 99800-2002', 'mobile-chromium': '(27) 99800-2003' }
test('client reschedules and cancels through her personal link and the team is notified', async ({ page }, info) => {
  test.setTimeout(150_000)
  if (!process.env.E2E_FIXTURES) throw new Error('Use isolated PostgreSQL acceptance fixture')
  const fixture = (JSON.parse(process.env.E2E_FIXTURES) as Record<string, Fixture>)[info.project.name]
  if (!fixture?.publicBookingSlug) throw new Error('Missing public booking fixture')
  const client = `Link ${info.project.name}`

  await page.goto(`/agendar/${fixture.publicBookingSlug}`)
  await page.getByRole('radio', { name: /Corte/ }).click()
  await page.getByRole('radio', { name: /Bia Disponível/ }).click()
  await page.getByRole('radiogroup', { name: 'Dias' }).getByRole('radio', { name: /^segunda-feira/ }).nth(1).click()
  const slots = page.getByRole('radiogroup', { name: 'Horários livres' })
  await slots.getByRole('radio').first().click()
  await page.getByLabel('Seu nome', { exact: true }).fill(client)
  await page.getByLabel('WhatsApp com DDD', { exact: true }).fill(managePhones[info.project.name] ?? '(27) 99800-2999')
  const created = page.waitForResponse(response => response.url().endsWith('/requests'))
  await page.getByRole('button', { name: 'Pedir agendamento', exact: true }).click()
  const booking = await (await created).json() as { start: string; manage_token: string }
  expect(booking.manage_token).toMatch(/^[a-z0-9]{24}$/)

  // Link pessoal: sem sessão, remarca e depois cancela.
  await page.getByRole('link', { name: 'Ver meu agendamento', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/reserva/${booking.manage_token}$`))
  await expect(page.getByText('Aguardando confirmação', { exact: true })).toBeVisible()
  await fits(page)
  await page.getByRole('button', { name: 'Remarcar', exact: true }).click()
  await page.getByRole('radiogroup', { name: 'Dias' }).getByRole('radio', { name: /^segunda-feira/ }).nth(2).click()
  const free = page.getByRole('radiogroup', { name: 'Horários livres' })
  await free.getByRole('radio').first().click()
  const moved = page.waitForResponse(response => response.url().endsWith('/reschedule'))
  await page.getByRole('button', { name: 'Confirmar novo horário', exact: true }).click()
  const movedResponse = await moved
  expect(movedResponse.status()).toBe(200)
  expect(movedResponse.request().headers()['x-csrf-token']).toBeUndefined()
  await expect(page.getByText(/Horário remarcado/)).toBeVisible()
  const rescheduled = await movedResponse.json() as { start: string; status: string; client_action: string }
  expect(rescheduled).toMatchObject({ status: 'scheduled', client_action: 'rescheduled' })
  expect(Date.parse(rescheduled.start) - Date.parse(booking.start)).toBeGreaterThanOrEqual(6 * 86_400_000)
  await fits(page)
  await page.getByRole('button', { name: 'Cancelar agendamento', exact: true }).click()
  await page.getByRole('group', { name: 'Confirmar cancelamento' }).getByRole('button', { name: 'Sim, cancelar', exact: true }).click()
  await expect(page.getByText(/Agendamento cancelado/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Remarcar', exact: true })).toHaveCount(0)

  // A equipe vê o aviso no sininho e abre o agendamento.
  await page.goto('/')
  await page.getByLabel('Login', { exact: true }).fill(fixture.catalogLogin)
  await page.getByLabel('Senha', { exact: true }).fill(fixture.catalogPassword)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  const bell = page.getByRole('button', { name: /^Avisos/ })
  await expect(bell).toBeVisible()
  await bell.click()
  const panel = page.getByRole('dialog', { name: 'Avisos' })
  const notice = panel.getByRole('button', { name: new RegExp(`Cliente cancelou.*${client}`) })
  await expect(notice).toBeVisible()
  await notice.click()
  const editor = page.getByRole('region', { name: 'Operação de agendamento' })
  await expect(editor.getByText('A cliente cancelou pelo link pessoal.', { exact: true })).toBeVisible()
})
