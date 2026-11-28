// API simulada SOMENTE para revisão visual (npm run dev:mock).
// Não é carregada por `npm run dev` nem pelo build; não substitui testes nem o backend.
// Adicione ?signedout à URL para ver a tela de login.
const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const B = id(1)
const tz = 'America/Sao_Paulo'
const business = { id: B, name: 'Studio Bella Unhas', timezone: tz, active: true, version: 1, roles: ['owner', 'organizer'] }
const business2 = { id: id(900), name: 'Clínica Dra. Helena Prado', timezone: tz, active: true, version: 1, roles: ['organizer'] }
const business3 = { id: id(901), name: 'Barbearia Dom Corte', timezone: 'America/Manaus', active: true, version: 1, roles: ['owner'] }
const session = { id: id(5), csrf_token: 'mock', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(6), name: 'Antonio Brasil', login: 'antonio', active: true, administrator: true, password_change_required: false, version: 1 } }
const pros = [
  { id: id(20), business_id: B, name: 'Carla Mendes', active: true, version: 1 },
  { id: id(21), business_id: B, name: 'Juliana Rocha', active: true, version: 1 },
  { id: id(22), business_id: B, name: 'Patrícia Lima', active: false, version: 2 },
]
const services = [
  { id: id(30), business_id: B, name: 'Manicure tradicional', duration_minutes: 45, price_cents: 4000, deposit_percent: null, active: true, version: 1 },
  { id: id(31), business_id: B, name: 'Pedicure', duration_minutes: 60, price_cents: 5000, deposit_percent: null, active: true, version: 1 },
  { id: id(32), business_id: B, name: 'Alongamento em gel', duration_minutes: 120, price_cents: 18000, deposit_percent: 30, active: true, version: 1 },
  { id: id(33), business_id: B, name: 'Esmaltação em gel', duration_minutes: 60, price_cents: 7000, deposit_percent: null, active: true, version: 1 },
  { id: id(34), business_id: B, name: 'Spa dos pés', duration_minutes: 90, price_cents: null, deposit_percent: null, active: false, version: 3 },
]
const names = ['Mariana Souza', 'Fernanda Alves', 'Beatriz Castro', 'Larissa Pinto', 'Camila Duarte', 'Renata Moreira', 'Aline Ferreira', 'Gabriela Nunes', 'Tatiane Ribeiro', 'Priscila Gomes', 'Vanessa Teixeira', 'Daniela Cardoso']
const clients = names.map((name, i) => ({ id: id(100 + i), business_id: B, name, version: 1, destination_version: 1,
  last_visit: i % 4 === 2 ? null : new Date(Date.now() - (i * 11 + 3) * 86400000).toISOString().slice(0, 19) + 'Z',
  ...(i % 4 !== 3 ? { phone: `+55279${String(98000000 + i * 1371).slice(0, 8)}` } : {}) }))
const statuses = ['completed', 'completed', 'confirmed', 'confirmed', 'scheduled', 'scheduled', 'canceled', 'scheduled', 'no_show', 'confirmed']
const today = new Intl.DateTimeFormat('en-CA', { timeZone: tz }).format(new Date())
function appts(date: string) {
  const slots = [[8, 0], [9, 0], [9, 30], [10, 30], [11, 0], [13, 0], [14, 0], [15, 30], [16, 0], [17, 30]]
  const seed = Number(date.slice(-2))
  return slots.map(([h, m], i) => {
    const s = services[(i + seed) % 4]!; const p = pros[i % 2]!; const c = clients[(i + seed) % clients.length]!
    const start = new Date(`${date}T${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:00-03:00`)
    const end = new Date(start.getTime() + s.duration_minutes * 60000)
    const iso = (d: Date) => new Date(d.getTime() - 3 * 3600000).toISOString().slice(0, 19) + '-03:00'
    return { id: id(500 + i + seed * 20), business_id: B, client_id: c.id, professional_id: p.id, service_id: s.id,
      client_name: c.name, professional_name: p.name, service_name: s.name, duration_minutes: s.duration_minutes,
      start: iso(start), end: iso(end), status: date < today ? (i % 5 === 4 ? 'no_show' : 'completed') : (i === 7 ? 'scheduled' : statuses[(i + seed) % statuses.length]), version: 1, schedule_revision: 1,
      price_cents: s.price_cents, deposit_cents: s.deposit_percent ? Math.round(s.price_cents! * s.deposit_percent / 100) : null, deposit_paid_at: null, source: i === 7 ? 'public' : 'staff' }
  }).filter((_, i) => (i + seed) % 3 !== 0 || date === today)
}
function addDays(date: string, n: number) { const d = new Date(`${date}T12:00:00Z`); d.setUTCDate(d.getUTCDate() + n); return d.toISOString().slice(0, 10) }
function period(date: string, view: string) {
  if (view === 'week') { const d = new Date(`${date}T12:00:00Z`); const lead = (d.getUTCDay() + 6) % 7; const from = addDays(date, -lead); return { from, to: addDays(from, 6) } }
  const [y, m] = date.split('-').map(Number); const last = new Date(Date.UTC(y!, m!, 0)).getUTCDate()
  return { from: `${date.slice(0, 7)}-01`, to: `${date.slice(0, 7)}-${String(last).padStart(2, '0')}` }
}
function metrics(created: number, completed: number, canceled: number, reactivations: number, leadsCreated: number, leadsConverted: number,
  revenue: number, expected: number, unpriced: number, due: number, businessRevenue: number) {
  return { created, created_completed: completed, created_canceled: canceled, reactivations, leads_created: leadsCreated, leads_converted: leadsConverted,
    revenue_cents: revenue, expected_cents: expected, unpriced, commission_cents: due - (due > 50000 ? 35000 : 0), fee_due_cents: due, business_revenue_cents: businessRevenue }
}
function lead(n: number, name: string, stage: string, source: string, step: string, on: string | null, extra: Record<string, unknown> = {}) {
  const at = new Date(Date.now() - n * 7200000).toISOString().slice(0, 19) + 'Z'
  return { id: id(300 + n), business_id: B, name, source, stage, next_step: step, next_step_on: on, notes: '', lost_reason: '', client_id: null,
    created_by: id(41), created_by_name: n % 3 ? 'Bruna Oliveira' : 'Antonio Brasil', created_at: at, updated_at: at, converted_at: null, version: 1,
    ...(n % 4 !== 1 ? { phone: `+55279${String(97000000 + n * 2311).slice(0, 8)}` } : {}), ...extra }
}
const leads = [
  lead(1, 'Isabela Martins', 'contact', 'instagram', 'Responder direct com tabela', addDays(today, -1)),
  lead(2, 'Rafaela Costa', 'contact', 'whatsapp', 'Mandar horários de sábado', today),
  lead(3, 'Júlia Barbosa', 'contact', 'referral', 'Ligar depois das 18h', addDays(today, 2)),
  lead(4, 'Natália Freitas', 'contact', 'google', '', null),
  lead(5, 'Letícia Araújo', 'interested', 'instagram', 'Confirmar se quer alongamento', today),
  lead(6, 'Bianca Monteiro', 'interested', 'walk_in', 'Enviar promoção de pé e mão', addDays(today, 3)),
  lead(7, 'Sabrina Lopes', 'booked', 'referral', '', null, { client_id: id(100), converted_at: new Date().toISOString().slice(0, 19) + 'Z' }),
  lead(8, 'Carolina Dias', 'booked', 'instagram', '', null, { client_id: id(101), converted_at: new Date().toISOString().slice(0, 19) + 'Z' }),
  lead(9, 'Elaine Prado', 'lost', 'google', '', null, { lost_reason: 'Achou longe' }),
]
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'mock-req' } })
const notFound = () => new Response(JSON.stringify({ type: 'about:blank', title: 'Não encontrado', status: 404, code: 'not_found', request_id: 'mock-req' }), { status: 404, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'mock-req' } })
let signedIn = !location.search.includes('signedout')
const real = window.fetch.bind(window)
window.fetch = async (input, init = {}) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  if (!url.pathname.startsWith('/api/v1')) return real(input, init)
  await new Promise(r => setTimeout(r, 60))
  const p = url.pathname.replace('/api/v1', ''); const q = url.searchParams; const method = init.method ?? 'GET'
  if (p === '/sessions' && method === 'POST') { signedIn = true; return new Response(null, { status: 204, headers: { 'X-Request-ID': 'mock-req' } }) }
  if (p === '/sessions/current') { signedIn = false; return new Response(null, { status: 204, headers: { 'X-Request-ID': 'mock-req' } }) }
  if (p === '/me') return signedIn ? json(session) : new Response(JSON.stringify({ type: 'about:blank', title: 'x', status: 401, code: 'unauthenticated', request_id: 'mock-req' }), { status: 401, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'mock-req' } })
  if (p === '/businesses') return json({ items: [business, business2, business3] })
  if (p.startsWith('/admin/')) return json({ items: [] })
  if (p === '/overview') return json({ as_of: new Date().toISOString().slice(0, 19) + 'Z', items: [business, business2, business3].map((b, i) => ({ ...b, date: today,
    today: [{ scheduled: 4, confirmed: 3, completed: 2, canceled: 1, no_show: 0 }, { scheduled: 6, confirmed: 1, completed: 0, canceled: 0, no_show: 0 }, { scheduled: 2, confirmed: 5, completed: 3, canceled: 0, no_show: 1 }][i],
    pending_requests: [2, 0, 1][i], unconfirmed: [4, 6, 2][i], inactive_clients: [7, 12, 3][i],
    next: { id: id(600 + i), start: new Date(Date.now() + (i + 1) * 3600000).toISOString().slice(0, 19) + 'Z', client_name: names[i + 2], service_name: services[i]!.name } })) })
  if (p === '/my-results') return json({ month: q.get('month'), items: [
    { ...business, terms: { monthly_fee_cents: 35000, commission_bps: 1000, version: 2 }, metrics: metrics(46, 31, 4, 6, 12, 5, 412000, 98000, 1, 35000 + 41200, 958000) },
    { ...business2, terms: { monthly_fee_cents: 50000, commission_bps: 0, version: 1 }, metrics: metrics(28, 22, 2, 3, 7, 4, 615000, 120000, 0, 50000, 1830000) }],
    totals: metrics(74, 53, 6, 9, 19, 9, 1027000, 218000, 1, 35000 + 41200 + 50000, 2788000) })
  if (p === '/notifications') return json({ pending: 2, invitations: 1, as_of: new Date().toISOString().slice(0, 19) + 'Z', items: [
    { kind: 'request', business_id: B, business_name: business.name, timezone: tz, appointment_id: id(600), client_name: names[2], service_name: services[0]!.name,
      professional_name: pros[0]!.name, start: new Date(Date.now() + 26 * 3600000).toISOString().slice(0, 19) + 'Z', at: new Date(Date.now() - 20 * 60000).toISOString().slice(0, 19) + 'Z' },
    { kind: 'canceled', business_id: B, business_name: business.name, timezone: tz, appointment_id: id(601), client_name: names[3], service_name: services[1]!.name,
      professional_name: pros[1]!.name, start: new Date(Date.now() + 50 * 3600000).toISOString().slice(0, 19) + 'Z', at: new Date(Date.now() - 3 * 3600000).toISOString().slice(0, 19) + 'Z' }] })
  if (p === '/signup' && method === 'POST') { signedIn = true; return json({ account_id: session.account.id, business_id: B }, 201) }
  if (p === '/invitations' && method === 'GET') return json({ items: [
    { id: id(901), direction: 'organizer_offer', business_id: null, business_name: null, owner: { id: session.account.id, name: session.account.name, login: session.account.login },
      organizer: { id: id(41), name: 'Bruna Oliveira', login: 'bruna' }, monthly_fee_cents: 35000, commission_bps: 1000,
      message: 'Cuido das confirmações pelo WhatsApp e da prospecção no Instagram.', status: 'pending', created_at: new Date(Date.now() - 7200000).toISOString().slice(0, 19) + 'Z',
      responded_at: null, version: 1, incoming: true }] })
  if (p.startsWith('/invitations')) { const b = init.body ? JSON.parse(String(init.body)) : {}
    return json({ id: id(902), direction: b.direction ?? 'owner_invite', business_id: B, business_name: business.name, owner: { id: session.account.id, name: session.account.name, login: session.account.login },
      organizer: { id: id(41), name: 'Bruna Oliveira', login: 'bruna' }, monthly_fee_cents: b.monthly_fee_cents ?? 35000, commission_bps: b.commission_bps ?? 1000, message: b.message ?? '',
      status: p.endsWith('/accept') ? 'accepted' : 'pending', created_at: new Date().toISOString().slice(0, 19) + 'Z', responded_at: null, version: 2, incoming: false }, 201) }
  if (p.startsWith('/public/waitlist/')) {
    const start = new Date(Date.now() + 2 * 86400000); start.setUTCHours(17, 0, 0, 0)
    const base = { business_name: business.name, timezone: tz, service_name: services[0]!.name, professional_name: pros[0]!.name, client_first_name: 'Carla',
      start: start.toISOString().slice(0, 19) + 'Z', end: new Date(start.getTime() + 45 * 60000).toISOString().slice(0, 19) + 'Z', state: 'open', manage_token: null }
    return json(p.endsWith('/claim') ? { ...base, state: 'booked', manage_token: 'zyxwvutsrqponmlkjihgfedc' } : base)
  }
  if (p.startsWith('/public/appointments/')) {
    if (p.endsWith('/availability')) return json({ date: q.get('date'), timezone: tz, professional_id: pros[0]!.id, service_id: services[0]!.id, duration_minutes: 45,
      intervals: [{ start: `${q.get('date')}T12:00:00Z`, latest_start: `${q.get('date')}T14:30:00Z`, end: `${q.get('date')}T15:15:00Z` }] })
    const start = new Date(Date.now() + 3 * 86400000); start.setUTCHours(13, 0, 0, 0)
    const base = { business_name: business.name, timezone: tz, service_name: services[0]!.name, professional_name: pros[0]!.name, client_name: names[2],
      start: start.toISOString().slice(0, 19) + 'Z', end: new Date(start.getTime() + 45 * 60000).toISOString().slice(0, 19) + 'Z', status: 'confirmed',
      price_cents: services[0]!.price_cents, deposit_cents: null, cutoff_hours: 24, deadline: new Date(start.getTime() - 86400000).toISOString().slice(0, 19) + 'Z', can_change: true, client_action: null }
    if (p.endsWith('/cancel')) return json({ ...base, status: 'canceled', can_change: false, client_action: 'canceled' })
    if (p.endsWith('/reschedule')) return json({ ...base, start: JSON.parse(String(init.body)).start, status: 'scheduled', client_action: 'rescheduled' })
    return json(base)
  }
  if (p.startsWith('/public/booking/')) {
    if (p.endsWith('/availability')) return json({ date: q.get('date'), timezone: tz, professional_id: q.get('professional_id'), service_id: q.get('service_id'), duration_minutes: 45,
      intervals: [{ start: `${q.get('date')}T12:00:00Z`, latest_start: `${q.get('date')}T14:30:00Z`, end: `${q.get('date')}T15:15:00Z` }, { start: `${q.get('date')}T17:00:00Z`, latest_start: `${q.get('date')}T19:15:00Z`, end: `${q.get('date')}T20:00:00Z` }] })
    if (p.endsWith('/requests')) { const b = JSON.parse(String(init.body)); const sv = services.find(x => x.id === b.service_id)!
      return json({ id: id(999), business_name: business.name, timezone: tz, service_name: sv.name, professional_name: pros.find(x => x.id === b.professional_id)!.name,
        start: b.start, end: new Date(Date.parse(b.start) + sv.duration_minutes * 60000).toISOString().slice(0, 19) + 'Z', status: 'scheduled', price_cents: sv.price_cents, deposit_cents: sv.deposit_percent ? Math.round(sv.price_cents! * sv.deposit_percent / 100) : null }, 201) }
    return json({ name: business.name, timezone: tz, lead_minutes: 120, horizon_days: 90,
      services: services.filter(s => s.active).map(s => ({ id: s.id, name: s.name, duration_minutes: s.duration_minutes, price_cents: s.price_cents, deposit_cents: s.deposit_percent ? Math.round(s.price_cents! * s.deposit_percent / 100) : null })),
      professionals: pros.filter(x => x.active).map(x => ({ id: x.id, name: x.name })) })
  }
  const sub = p.replace(`/businesses/${B}`, '')
  if (sub === '/professionals') return json({ items: pros })
  if (sub === '/services') return json({ items: services })
  if (sub === '/clients') { const needle = (q.get('q') ?? '').toLowerCase(); return json({ items: clients.filter(c => c.name.toLowerCase().includes(needle)) }) }
  const cm = /^\/clients\/([^/]+)(\/.*)?$/.exec(sub)
  if (cm) {
    const c = clients.find(x => x.id === cm[1])!
    if (!cm[2]) return json(c)
    if (cm[2] === '/relationship') return json({ client_id: c.id, timezone: tz, has_completed_attendance: true, last_visit: `${addDays(today, -12)}T13:00:00-03:00`, last_appointment_id: id(777),
      completed_count: 14, first_visit: '2025-03-08T13:00:00-03:00', top_service_name: 'Esmaltação em gel' })
    if (cm[2] === '/consents') return json({ client_id: c.id, destination: c.phone ?? '', destination_version: 1, permissions: [
      { purpose: 'campaign', state: 'not_granted', version: 0, last_event: null }, { purpose: 'reminder', state: 'not_granted', version: 0, last_event: null }] })
    if (cm[2] === '/history') return json({ items: [0, 1, 2].map(i => ({ id: id(800 + i), appointment_id: id(810 + i), client_id: c.id, professional_id: pros[i % 2]!.id, service_id: services[i]!.id,
      client_name: c.name, professional_name: pros[i % 2]!.name, service_name: services[i]!.name, duration_minutes: services[i]!.duration_minutes,
      occurred_at: `${addDays(today, -12 - i * 21)}T13:00:00-03:00`, recorded_at: `${addDays(today, -12 - i * 21)}T14:00:00-03:00` })) })
    return json({ items: [] })
  }
  if (sub === '/appointments') {
    const date = q.get('date')!; const view = q.get('view') ?? 'day'; const prof = q.get('professional_id')
    const filt = (a: ReturnType<typeof appts>) => prof ? a.filter(x => x.professional_id === prof) : a
    if (view === 'day') return json({ date, timezone: tz, items: filt(appts(date)) })
    const { from, to } = period(date, view); const items: ReturnType<typeof appts> = []; const days = []
    for (let d = from; d <= to; d = addDays(d, 1)) { const a = filt(appts(d)); days.push({ date: d, count: a.length }); if (view === 'week') items.push(...a) }
    return json({ date, timezone: tz, view, from, to, days, items: view === 'week' ? items.sort((a, b) => Date.parse(a.start) - Date.parse(b.start) || (a.id < b.id ? -1 : 1)) : [] })
  }
  const am = /^\/appointments\/([^/]+)(\/.*)?$/.exec(sub)
  if (am) { if (am[2]) return json({ items: [] }); return json(appts(today).find(a => a.id === am[1]) ?? appts(today)[0]) }
  const wm = /^\/professionals\/([^/]+)\/working-intervals$/.exec(sub)
  if (wm) return json({ professional_id: wm[1], timezone: tz, version: 1, intervals: [1, 2, 3, 4, 5].flatMap(d => [{ weekday: d, start_minute: 480, end_minute: 720 }, { weekday: d, start_minute: 780, end_minute: 1080 }]).concat([{ weekday: 6, start_minute: 480, end_minute: 720 }]) })
  if (sub === '/blocks') return json({ items: [] })
  if (sub === '/closures') return json({ items: [] })
  if (sub === '/professional-results') return json({ month: q.get('month'), totals: { completed: 70, no_show: 3, revenue_cents: 958000, unpriced: 1, commission_cents: 383200 },
    items: pros.map((x, i) => ({ professional_id: x.id, name: x.name, active: x.active, commission_bps: 4000, version: 1, completed: [40, 30][i] ?? 0, no_show: [2, 1][i] ?? 0,
      revenue_cents: [548000, 410000][i] ?? 0, unpriced: [1, 0][i] ?? 0, commission_cents: [219200, 164000][i] ?? 0 })) })
  if (sub === '/leads') {
    if (method === 'POST') { const b = JSON.parse(String(init.body)); return json(lead(99, b.name, b.stage ?? 'contact', b.source, b.next_step ?? '', b.next_step_on ?? null), 201) }
    const needle = (q.get('q') ?? '').toLowerCase()
    return json({ columns: (['contact', 'interested', 'booked', 'lost'] as const).map(stage => { const items = leads.filter(l => l.stage === stage && l.name.toLowerCase().includes(needle)); return { stage, total: items.length, items } }) })
  }
  const lm = /^\/leads\/([^/]+)(\/convert)?$/.exec(sub)
  if (lm) { const l = leads.find(x => x.id === lm[1])!
    if (lm[2]) return json({ lead: { ...l, stage: 'booked', client_id: clients[0]!.id, converted_at: new Date().toISOString().slice(0, 19) + 'Z', version: l.version + 1 }, client: clients[0], client_created: false })
    return json({ ...l, ...JSON.parse(String(init.body)), version: l.version + 1 }) }
  if (sub === '/organizer-results') return json({ month: q.get('month'), timezone: tz, can_edit_terms: true, generated_at: new Date().toISOString().slice(0, 19) + 'Z', items: [
    { account_id: id(41), account_name: 'Bruna Oliveira', terms: { monthly_fee_cents: 35000, commission_bps: 1000, version: 2 }, metrics: metrics(46, 31, 4, 6, 12, 5, 412000, 98000, 1, 35000 + 41200, 958000) },
    { account_id: id(42), account_name: 'Alice Ramos', terms: { monthly_fee_cents: 0, commission_bps: 0, version: 0 }, metrics: metrics(9, 6, 1, 0, 3, 1, 54000, 22000, 0, 0, 958000) }] })
  if (/^\/organizer-terms\//.test(sub)) { const b = JSON.parse(String(init.body)); return json({ monthly_fee_cents: b.monthly_fee_cents, commission_bps: b.commission_bps, version: b.expected_version + 1 }) }
  if (sub === '/organizers') return json({ items: [{ id: id(41), name: 'Bruna Oliveira', login: 'bruna', monthly_fee_cents: 35000, commission_bps: 1000 }] })
  if (sub === '/waitlist' && method === 'GET') {
    const start = new Date(Date.now() + 2 * 86400000); start.setUTCHours(17, 0, 0, 0)
    return json({ entries: clients.slice(0, 3).map((c, i) => ({ id: id(920 + i), client_id: c.id, client_name: c.name, client_phone: c.phone ?? '', service_id: services[i]!.id, service_name: services[i]!.name,
      professional_id: i ? null : pros[0]!.id, professional_name: i ? null : pros[0]!.name, earliest_date: today, latest_date: addDays(today, 10 + i * 5), note: i === 1 ? 'Só à tarde' : '',
      status: 'waiting', created_at: new Date(Date.now() - (i + 1) * 86400000).toISOString().slice(0, 19) + 'Z', version: 1 })),
      openings: [{ id: id(930), professional_id: pros[0]!.id, professional_name: pros[0]!.name, service_id: services[0]!.id, service_name: services[0]!.name,
        start: start.toISOString().slice(0, 19) + 'Z', end: new Date(start.getTime() + 45 * 60000).toISOString().slice(0, 19) + 'Z', status: 'open', filled_by: null,
        created_at: new Date(Date.now() - 1800000).toISOString().slice(0, 19) + 'Z',
        offers: [{ token: 'abcdefghijklmnopqrstuvwx', entry_id: id(920), client_name: clients[0]!.name, client_phone: clients[0]!.phone ?? '' }] }] })
  }
  if (sub === '/waitlist') return json({ id: id(940), client_id: clients[0]!.id, client_name: clients[0]!.name, client_phone: '', service_id: services[0]!.id, service_name: services[0]!.name,
    professional_id: null, professional_name: null, earliest_date: today, latest_date: addDays(today, 14), note: '', status: 'waiting', created_at: new Date().toISOString().slice(0, 19) + 'Z', version: 1 }, 201)
  if (sub === '/finance') { const month = q.get('month')!; const [y, m] = month.split('-').map(Number) as [number, number]
    const last = new Date(Date.UTC(y, m, 0)).getUTCDate()
    const days = Array.from({ length: last }, (_, i) => { const d = `${month}-${String(i + 1).padStart(2, '0')}`; const w = new Date(`${d}T12:00:00Z`).getUTCDay()
      const done = d < today && w !== 0 ? 3 + ((i * 7) % 5) : 0; const exp = d >= today && w !== 0 ? 2 + (i % 4) : 0
      return { date: d, completed: done, revenue_cents: done * 9500, expected_cents: exp * 9000, deposits_cents: i % 6 === 2 ? 4000 : 0, no_show: i % 9 === 4 ? 1 : 0, canceled: i % 11 === 3 ? 1 : 0 } })
    const sum = (k: 'completed' | 'revenue_cents' | 'expected_cents' | 'deposits_cents' | 'no_show' | 'canceled') => days.reduce((t, d) => t + d[k], 0)
    const totals = { date: '', completed: sum('completed'), revenue_cents: sum('revenue_cents'), expected_cents: sum('expected_cents'), deposits_cents: sum('deposits_cents'), no_show: sum('no_show'), canceled: sum('canceled') }
    return json({ month, timezone: tz, days, totals, ticket_cents: totals.completed ? Math.round(totals.revenue_cents / totals.completed) : 0, unpriced: 2, pending_deposit_cents: 8000,
      months: Array.from({ length: 12 }, (_, i) => { const dt = new Date(Date.UTC(y, m - 12 + i, 15)); return { month: dt.toISOString().slice(0, 7), completed: 60 + i * 3, revenue_cents: 520000 + ((i * 37) % 9) * 45000 } }),
      services: services.slice(0, 4).map((s, i) => ({ id: s.id, name: s.name, completed: [34, 22, 15, 9][i], revenue_cents: [323000, 209000, 142500, 85500][i] })),
      professionals: pros.map((x, i) => ({ id: x.id, name: x.name, completed: [48, 32][i] ?? 0, revenue_cents: [456000, 304000][i] ?? 0 })),
      deposits: clients.slice(0, 4).map((c, i) => ({ appointment_id: id(950 + i), client_name: c.name, service_name: services[i]!.name, start: `${month}-${String(5 + i * 6).padStart(2, '0')}T13:00:00Z`, paid_at: `${month}-${String(3 + i * 6).padStart(2, '0')}T13:00:00Z`, amount_cents: 4000 })) }) }
  if (sub === '/booking-link') return json({ enabled: true, slug: 'stbella7k2m9qx4' })
  if (sub === '/availability') return json({ date: q.get('date'), timezone: tz, professional_id: q.get('professional_id'), service_id: q.get('service_id'), duration_minutes: 45, intervals: [] })
  if (sub === '/client-segments') return json({ timezone: tz, as_of: new Date().toISOString().slice(0, 19) + 'Z', items: clients.slice(0, 8).map((c, i) => ({ ...c, has_completed_attendance: i % 3 !== 2, last_visit: i % 3 !== 2 ? `${addDays(today, -(i * 9 + 4))}T13:00:00-03:00` : null, last_appointment_id: i % 3 !== 2 ? id(700 + i) : null })) })
  if (sub === '/indicators') return json({ from: q.get('from'), to: q.get('to'), timezone: tz, counts: { scheduled: 42, confirmed: 31, completed: 128, canceled: 9, no_show: 4 },
    services: services.slice(0, 4).map((s, i) => ({ service_id: s.id, service_name: s.name, completed: [54, 38, 21, 15][i] })),
    revenue: { expected_cents: 412000, completed_cents: 958000, no_show_cents: 26000, deposits_paid_cents: 54000, unpriced: 3 } })
  if (['/whatsapp-channel', '/reminder-settings', '/reactivation-rule'].includes(sub)) return notFound()
  if (sub === '/message-templates') return json({ items: [] })
  if (sub === '/campaigns' || sub === '/messages') return json({ items: [] })
  console.warn('mock: unhandled', p)
  return notFound()
}
