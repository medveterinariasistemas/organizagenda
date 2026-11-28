import { useState } from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { isProblem } from '../src/api/contracts'
import { EmptyState, ErrorState, PendingState } from '../src/components/feedback'
import { Form, InputField, SelectField, SubmitButton, TextareaField } from '../src/components/form'
import { Icon } from '../src/components/Icon'
import { PageHeader } from '../src/components/PageHeader'

describe('shared visual primitives', () => {
  it('keeps decorative icons out of the accessibility and keyboard trees', () => {
    const { container } = render(<button type="button"><Icon name="calendar" />Agenda</button>)
    expect(screen.getByRole('button', { name: 'Agenda' })).toBeVisible()
    const icon = container.querySelector('svg')
    expect(icon).toHaveAttribute('aria-hidden', 'true')
    expect(icon).toHaveAttribute('focusable', 'false')
    expect(icon).not.toHaveAttribute('tabindex')
    expect(screen.queryByRole('img')).not.toBeInTheDocument()
  })

  it('preserves page heading semantics, descriptions and named actions', async () => {
    const action = vi.fn()
    render(<PageHeader title="Clientes" eyebrow="Relacionamento" description="Organize seus contatos."
      action={<button type="button" onClick={action}><Icon name="plus" />Nova cliente</button>} />)
    expect(screen.getByRole('heading', { level: 2, name: 'Clientes' })).toBeVisible()
    expect(screen.getByText('Organize seus contatos.')).toBeVisible()
    const user = userEvent.setup()
    await user.tab()
    expect(screen.getByRole('button', { name: 'Nova cliente' })).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(action).toHaveBeenCalledTimes(1)
  })
})

describe('accessible form primitives', () => {
  it('associates labels, help and validation errors without colliding generated IDs', async () => {
    const user = userEvent.setup()
    render(<>
      <InputField label="Nome" hint="Nome completo" error="Informe o nome" />
      <InputField label="Telefone" />
      <SelectField label="Serviço" hint="Escolha uma opção">
        <option value="">Selecione</option>
        <option value="cut">Corte</option>
      </SelectField>
      <TextareaField label="Observação" error="Revise o texto" />
    </>)
    const name = screen.getByRole('textbox', { name: 'Nome' })
    expect(name).toHaveAccessibleDescription('Nome completo Informe o nome')
    expect(name).toHaveAttribute('aria-invalid', 'true')
    const phone = screen.getByRole('textbox', { name: 'Telefone' })
    expect(phone.id).not.toBe(name.id)
    expect(phone).toHaveAttribute('aria-invalid', 'false')
    await user.tab()
    expect(name).toHaveFocus()
    await user.keyboard('Ana')
    expect(name).toHaveValue('Ana')
    await user.tab()
    expect(phone).toHaveFocus()
    await user.tab()
    const service = screen.getByRole('combobox', { name: 'Serviço' })
    expect(service).toHaveFocus()
    expect(service).toHaveAccessibleDescription('Escolha uma opção')
    await user.selectOptions(service, 'cut')
    expect(service).toHaveValue('cut')
    await user.tab()
    const notes = screen.getByRole('textbox', { name: 'Observação' })
    expect(notes).toHaveFocus()
    expect(notes).toHaveAccessibleDescription('Revise o texto')
    expect(notes).toHaveAttribute('aria-invalid', 'true')
  })

  it('submits using the keyboard and blocks repeat submissions while pending', async () => {
    const user = userEvent.setup()
    const onSubmit = vi.fn()
    const view = (pending: boolean) => (
      <Form legend="Dados" aria-label="Dados" pending={pending} onSubmit={onSubmit}>
        <InputField label="Nome" />
        <SubmitButton pending={pending}>Salvar</SubmitButton>
      </Form>
    )
    const { rerender } = render(view(false))
    await user.tab()
    await user.keyboard('Ana{Enter}')
    expect(onSubmit).toHaveBeenCalledTimes(1)
    rerender(view(true))
    expect(screen.getByRole('form', { name: 'Dados' })).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('textbox', { name: 'Nome' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
    expect(screen.getByRole('status')).toHaveTextContent('operação em andamento')
    expect(screen.queryByText(/sucesso|salvo/i)).not.toBeInTheDocument()
    fireEvent.submit(screen.getByRole('form', { name: 'Dados' }))
    expect(onSubmit).toHaveBeenCalledTimes(1)
    rerender(view(false))
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Salvar' })).toBeEnabled()
    expect(screen.getByRole('textbox', { name: 'Nome' })).toHaveValue('Ana')
  })

  it('honors explicit IDs, disabled buttons and custom pending labels', () => {
    render(<Form legend="Dados" pending pendingLabel="Enviando solicitação">
      <InputField id="client-name" label="Nome" hint="Como prefere ser chamada" />
      <SubmitButton disabled>Salvar</SubmitButton>
      <SubmitButton pending pendingLabel="Enviando…">Enviar</SubmitButton>
    </Form>)
    expect(screen.getByLabelText('Nome')).toHaveAttribute('id', 'client-name')
    expect(screen.getByLabelText('Nome')).toHaveAccessibleDescription('Como prefere ser chamada')
    expect(screen.getByRole('button', { name: 'Salvar' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Enviando…' })).toBeDisabled()
    expect(screen.getByRole('status')).toHaveTextContent('Enviando solicitação')
  })
})

describe('feedback states', () => {
  it('validates structured conflict and field errors without accepting malformed extensions', () => {
    const conflict = { id: '550e8400-e29b-41d4-a716-446655440000', start: '2026-11-01T13:00:00Z', end: '2026-11-01T13:30:00Z' }
    const problem = {
      type: 'about:blank', title: 'Conflito', status: 409, code: 'availability_conflict',
      request_id: 'test-request', field_errors: { intervals: 'Revise os horários' },
      conflicts: [conflict],
    }
    expect(isProblem(problem)).toBe(true)
    expect(isProblem({ ...problem, conflicts: [{ ...conflict, end: conflict.start }] })).toBe(false)
    expect(isProblem({ ...problem, conflicts: [{ id: 'invalid' }] })).toBe(false)
    expect(isProblem({ ...problem, field_errors: { intervals: 42 } })).toBe(false)
  })
  it('focuses actionable failures and invokes retry without announcing success', async () => {
    const retry = vi.fn()
    const user = userEvent.setup()
    render(<ErrorState focus requestId="sanitized-request" onRetry={retry}>
      <p>Não foi possível salvar. Os dados foram preservados.</p>
    </ErrorState>)
    expect(screen.getByRole('alert')).toHaveFocus()
    expect(screen.getByRole('alert')).toHaveTextContent('sanitized-request')
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    await user.tab()
    await user.keyboard('{Enter}')
    expect(retry).toHaveBeenCalledTimes(1)
  })

  it('does not pull focus back from a field the person is typing in after an error', async () => {
    const user = userEvent.setup()
    function Form() {
      const [name, setName] = useState('')
      const [error, setError] = useState('Primeira falha.')
      return <>
        <ErrorState focus><p>{error}</p></ErrorState>
        <label>Nome<input value={name} onChange={event => setName(event.target.value)} /></label>
        <button type="button" onClick={() => setError('Segunda falha.')}>Falhar de novo</button>
      </>
    }
    render(<Form />)
    expect(screen.getByRole('alert')).toHaveFocus()
    await user.click(screen.getByLabelText('Nome'))
    await user.keyboard('Mariana')
    expect(screen.getByLabelText('Nome')).toHaveFocus()
    expect(screen.getByLabelText('Nome')).toHaveValue('Mariana')
    await user.click(screen.getByRole('button', { name: 'Falhar de novo' }))
    expect(screen.getByRole('alert')).toHaveFocus()
  })

  it('keeps waiting and empty states distinct from errors', () => {
    render(<>
      <PendingState label="Consultando…" />
      <EmptyState title="Nenhum resultado"><p>Altere os filtros.</p></EmptyState>
    </>)
    expect(screen.getByRole('status')).toHaveTextContent('Consultando…')
    expect(screen.getByRole('heading', { name: 'Nenhum resultado' })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
