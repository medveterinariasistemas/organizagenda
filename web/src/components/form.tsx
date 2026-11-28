import { useEffect, useId, useState, type ButtonHTMLAttributes, type FormHTMLAttributes, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react'
import { localInput, zonedInstant, zoneName } from '../api/availability'
import { PendingState } from './feedback'

interface FieldProps {
  label: string
  hint?: string | undefined
  error?: string | undefined
  id?: string | undefined
}

function useField({ id, hint, error }: FieldProps) {
  const generatedId = useId()
  const fieldId = id ?? generatedId
  const describedBy = [hint && `${fieldId}-hint`, error && `${fieldId}-error`].filter(Boolean).join(' ')
  return { fieldId, describedBy: describedBy || undefined }
}

function FieldFrame({
  label, hint, error, id, children,
}: FieldProps & { children: ReactNode }) {
  return (
    <div className="form-field">
      <label htmlFor={id}>{label}</label>
      {hint && <p className="field-hint" id={`${id}-hint`}>{hint}</p>}
      {children}
      {error && <p className="field-error" id={`${id}-error`}>{error}</p>}
    </div>
  )
}

export function InputField({
  label, hint, error, id, ...props
}: FieldProps & Omit<InputHTMLAttributes<HTMLInputElement>, 'id' | 'aria-describedby' | 'aria-invalid'>) {
  const { fieldId, describedBy } = useField({ label, hint, error, id })
  return (
    <FieldFrame label={label} hint={hint} error={error} id={fieldId}>
      <input {...props} id={fieldId} aria-describedby={describedBy} aria-invalid={Boolean(error)} />
    </FieldFrame>
  )
}

export function SelectField({
  label, hint, error, id, children, ...props
}: FieldProps & Omit<SelectHTMLAttributes<HTMLSelectElement>, 'id' | 'aria-describedby' | 'aria-invalid'>) {
  const { fieldId, describedBy } = useField({ label, hint, error, id })
  return (
    <FieldFrame label={label} hint={hint} error={error} id={fieldId}>
      <select {...props} id={fieldId} aria-describedby={describedBy} aria-invalid={Boolean(error)}>{children}</select>
    </FieldFrame>
  )
}

export function TextareaField({
  label, hint, error, id, ...props
}: FieldProps & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'id' | 'aria-describedby' | 'aria-invalid'>) {
  const { fieldId, describedBy } = useField({ label, hint, error, id })
  return (
    <FieldFrame label={label} hint={hint} error={error} id={fieldId}>
      <textarea {...props} id={fieldId} aria-describedby={describedBy} aria-invalid={Boolean(error)} />
    </FieldFrame>
  )
}

export function SubmitButton({
  pending = false, pendingLabel = 'Salvando…', children, disabled, ...props
}: Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'type'> & { pending?: boolean; pendingLabel?: string }) {
  return <button {...props} type="submit" disabled={disabled || pending}>{pending ? pendingLabel : children}</button>
}

export function Form({
  pending = false, pendingLabel, legend, children, onSubmit, ...props
}: FormHTMLAttributes<HTMLFormElement> & { pending?: boolean; pendingLabel?: string; legend: string }) {
  return (
    <form {...props} aria-busy={pending} onSubmit={(event) => {
      event.preventDefault()
      if (!pending) onSubmit?.(event)
    }}>
      <fieldset disabled={pending}>
        <legend>{legend}</legend>
        {children}
      </fieldset>
      {pending && <PendingState {...(pendingLabel ? { label: pendingLabel } : {})} />}
    </form>
  )
}

/**
 * Data e hora no relógio do negócio. O valor exposto é um instante RFC3339 com
 * o offset real do fuso (ou '' enquanto incompleto/inválido), preservando o
 * contrato da API sem pedir que a pessoa digite fuso ou segundos.
 */
export function DateTimeField({
  label, hint, error, id, value, timezone, onValueChange, ...props
}: FieldProps & { value: string; timezone: string; onValueChange: (instant: string) => void } &
  Omit<InputHTMLAttributes<HTMLInputElement>, 'id' | 'aria-describedby' | 'aria-invalid' | 'value' | 'onChange' | 'type'>) {
  const [local, setLocal] = useState(() => localInput(value, timezone))
  useEffect(() => {
    if (zonedInstant(local, timezone) !== value) setLocal(value ? localInput(value, timezone) : '')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value, timezone])
  const zone = `Horário ${zoneName(timezone).replace(/^horário /, '')}.`
  return <InputField {...props} id={id} label={label} type="datetime-local" value={local} error={error}
    hint={hint ? `${hint} ${zone}` : zone}
    onChange={event => { setLocal(event.target.value); onValueChange(zonedInstant(event.target.value, timezone)) }} />
}
