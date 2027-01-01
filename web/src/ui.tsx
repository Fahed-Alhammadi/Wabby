import { CategoryIcon, gloss } from './CategoryIcon'
import type { Tone as IconTone } from './CategoryIcon'
import { createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ButtonHTMLAttributes, InputHTMLAttributes, KeyboardEvent, ReactNode, TextareaHTMLAttributes } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import {
  AlertTriangle, ArrowDown, ArrowUp, Check, CheckCircle2, ChevronLeft, ChevronRight, CircleDashed, CircleOff, Copy, Eye, Info, Loader2, MoreHorizontal,
  Save, Search, ShieldCheck, Trash2, X, XCircle,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { ApiError } from './api'
import type { FieldError } from './api'
import { cls } from './lib'
import { CountryPicker, Dropdown, TagInput } from './pick'
import type { Option } from './pick'

export { Country, Flag, Segmented } from './pick'
export type { Option } from './pick'

// ---- buttons ----

type Variant = 'primary' | 'secondary' | 'ghost' | 'danger'
const variants: Record<Variant, string> = {
  primary: 'bg-btn text-btn-ink border-transparent hover:brightness-95 active:brightness-90',
  secondary: 'bg-field text-ink border-(--w-field-line) hover:border-accent active:bg-raised',
  ghost: 'bg-transparent text-ink border-transparent hover:bg-raised',
  danger: 'bg-field text-bad border-(--w-field-line) hover:bg-bad/10 hover:border-bad/40',
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; icon?: LucideIcon; busy?: boolean; small?: boolean }

export function Button({ variant = 'secondary', icon: Icon, busy, small, className, children, disabled, type = 'button', ...rest }: ButtonProps) {
  return (
    <button
      type={type}
      data-main={variant === 'primary' || undefined}
      disabled={disabled || busy}
      className={cls(
        'w-btn inline-flex items-center justify-center gap-2 border font-semibold whitespace-nowrap transition-[background-color,border-color,filter] duration-150',
        'disabled:opacity-50 disabled:cursor-not-allowed disabled:shadow-none',
        small ? 'h-8 px-3 text-[13px]' : 'h-(--w-ctl) px-4',
        variants[variant],
        className,
      )}
      {...rest}
    >
      {busy ? <Loader2 size={16} className="animate-spin" aria-hidden /> : Icon ? <Icon size={16} aria-hidden /> : null}
      {children}
    </button>
  )
}

export function IconButton({ icon: Icon, label, className, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { icon: LucideIcon; label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cls(/(^|\s)hidden(\s|$)/.test(className ?? '') ? '' : 'inline-flex', 'h-8 w-8 shrink-0 items-center justify-center rounded-input text-muted transition-colors duration-150 hover:bg-raised hover:text-ink disabled:opacity-40', className)}
      {...rest}
    >
      <Icon size={18} aria-hidden />
    </button>
  )
}

export function LinkButton({ to, icon: Icon, children, variant = 'secondary', small }: { to: string; icon?: LucideIcon; children: ReactNode; variant?: Variant; small?: boolean }) {
  return (
    <Link to={to} data-main={variant === 'primary' || undefined} className={cls('w-btn inline-flex items-center justify-center gap-2 border font-semibold whitespace-nowrap transition-[background-color,border-color,filter] duration-150', small ? 'h-8 px-3 text-[13px]' : 'h-(--w-ctl) px-4', variants[variant])}>
      {Icon ? <Icon size={16} aria-hidden /> : null}
      {children}
    </Link>
  )
}

// ---- layout pieces ----

// A card with a title always carries an icon, so every page reads the same way.
// The type makes the icon required: tsc names any card that leaves it out.
type CardHead = { title: ReactNode; icon: LucideIcon } | { title?: undefined; icon?: undefined }

export function Card({ title, icon: Icon, actions, children, className, pad = true }: CardHead & { actions?: ReactNode; children: ReactNode; className?: string; pad?: boolean }) {
  return (
    <section className={cls('overflow-hidden rounded-card border border-line bg-surface shadow-card', className)}>
      {title ? (
        <header className="flex min-h-13 items-center gap-2.5 px-5 pt-2 max-[359px]:flex-wrap">
          {Icon ? <CategoryIcon icon={Icon} variant="glyph" /> : null}
          <h2 className="text-[14px] font-semibold">{title}</h2>
          <div className="ml-auto flex items-center gap-2">{actions}</div>
        </header>
      ) : null}
      <div className={pad ? (title ? 'px-5 pt-2 pb-5' : 'p-5') : ''}>{children}</div>
    </section>
  )
}

/** The icon of the page that is open, from the menu. The shell fills it in. */
export const PageIconCtx = createContext<{ icon: LucideIcon; tone?: string } | null>(null)

/**
 * Explains something in one line. Of a longer text only the first sentence shows; "More" opens
 * the rest, so a page is not a wall of text and nothing is lost.
 */
export function Hint({ children, id, className }: { children: ReactNode; id?: string; className?: string }) {
  const [open, setOpen] = useState(false)
  const cut = typeof children === 'string' && children.length > 105 ? children.search(/[.:?](?=\s+[A-Z“])/) : -1
  if (cut < 0 || typeof children !== 'string') return <p id={id} className={cls('w-hint', className)}>{children}</p>
  const first = children.slice(0, cut + 1).replace(/:$/, '.')
  return (
    <p id={id} className={cls('w-hint', className)}>
      {open ? children : first}
      {/* Not a <button>: a form that may only be read is a disabled fieldset, and that would switch it off. */}
      <span role="button" tabIndex={0} className="w-hint-more" aria-expanded={open} onClick={() => setOpen(!open)} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') (e.preventDefault(), setOpen(!open)) }}>{open ? 'Less' : 'More'}</span>
    </p>
  )
}

export function PageHeader({ title, description, actions, crumbs, icon }: { title: ReactNode; description?: ReactNode; actions?: ReactNode; crumbs?: { label: string; to?: string }[]; icon?: ReactNode }) {
  const page = useContext(PageIconCtx)
  return (
    <div className="mb-7">
      {crumbs?.length ? (
        <nav aria-label="Breadcrumb" className="mb-3 flex flex-wrap items-center gap-1 text-[13px] text-muted">
          {crumbs.map((c, i) => (
            <span key={i} className="flex items-center gap-1">
              {i > 0 ? <ChevronRight size={14} aria-hidden /> : null}
              {c.to ? <Link to={c.to} className="hover:text-ink hover:underline">{c.label}</Link> : <span>{c.label}</span>}
            </span>
          ))}
        </nav>
      ) : null}
      <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
        {icon ?? (page ? <CategoryIcon icon={page.icon} tone={page.tone as never} variant="page" /> : null)}
        <div className="min-w-0 flex-1 basis-72">
          <h1 className="display">{title}</h1>
          {description ? typeof description === 'string' ? <Hint className="mt-1 max-w-[92ch] !text-[14px] !leading-[21px]">{description}</Hint> : <div className="mt-1 max-w-[76ch] text-muted">{description}</div> : null}
        </div>
        {actions ? <div className="flex max-w-full min-w-0 flex-wrap items-center gap-2 self-center">{actions}</div> : null}
      </div>
    </div>
  )
}

/** Brings the open part into view in a strip that scrolls sideways (narrow screens). */
export function useShowOpen(value: unknown) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const strip = ref.current
    const open = strip?.querySelector<HTMLElement>('[aria-selected=true], [aria-current=page]')
    if (strip && open && strip.scrollWidth > strip.clientWidth) strip.scrollLeft += open.getBoundingClientRect().left - strip.getBoundingClientRect().left - 16
  }, [value])
  return ref
}

export function Tabs<T extends string>({ tabs, value, onChange }: { tabs: { id: T; label: string; count?: number; icon?: LucideIcon }[]; value: T; onChange: (id: T) => void }) {
  const strip = useShowOpen(value)
  return (
    <div ref={strip} role="tablist" className="w-tabs">
      {tabs.map((t) => (
        <button key={t.id} role="tab" type="button" aria-selected={value === t.id} onClick={() => onChange(t.id)} className="w-tab">
          {t.icon ? <t.icon size={16} aria-hidden /> : null}
          {t.label}
          {t.count !== undefined ? <span className="rounded-full bg-raised px-1.5 py-0.5 text-[11.5px] leading-4 tnum">{t.count}</span> : null}
        </button>
      ))}
    </div>
  )
}

/** The parts of one thing (a website, a profile), as a menu beside its content. `meta` says how each part is set now. */
export function SectionNav<T extends string>({ items, value, onChange, label }: { items: { id: T; label: string; icon: LucideIcon; meta?: ReactNode; tone?: IconTone }[]; value: T; onChange: (id: T) => void; label: string }) {
  const strip = useShowOpen(value)
  return (
    <div ref={strip} role="tablist" aria-label={label} className="w-secnav">
      {items.map((t) => (
        <button key={t.id} type="button" role="tab" aria-selected={value === t.id} aria-label={t.label} onClick={() => onChange(t.id)}>
          <CategoryIcon icon={t.icon} tone={t.tone} variant="nav" />
          <span>
            <span className="sec-label">{t.label}</span>
            {t.meta ? <span className="sec-meta">{t.meta}</span> : null}
          </span>
        </button>
      ))}
    </div>
  )
}

/** Appears at the foot of a form while it has changes that are not saved. */
export function SaveBar({ dirty, busy, onSave, onUndo, label = 'Save to draft', text = 'You have unsaved changes', error }: { dirty: boolean; busy?: boolean; onSave: () => void; onUndo?: () => void; label?: string; text?: string; error?: unknown }) {
  return (
    <>
      {error ? <div className="mt-5"><SaveError error={error} /></div> : null}
      {dirty || busy ? (
        <div className="w-savebar-wrap"><div className="w-savebar" role="region" aria-label="Unsaved changes">
          <span className="size-2 rounded-full bg-warn" aria-hidden />
          <span className="min-w-0 flex-1 basis-40 font-medium">{text}</span>
          {onUndo ? <Button variant="ghost" disabled={busy} onClick={onUndo}>Undo changes</Button> : null}
          <Button variant="primary" icon={Save} busy={busy} onClick={onSave}>{label}</Button>
        </div></div>
      ) : null}
    </>
  )
}

/** Settings most people never need, closed until asked for. `hint` says what is inside. */
export function Disclosure({ title, hint, children, open }: { title: string; hint?: ReactNode; children: ReactNode; open?: boolean }) {
  return (
    <details className="w-more" open={open || undefined}>
      <summary>
        <ChevronRight size={16} aria-hidden />
        <span className="shrink-0">{title}</span>
        {hint ? <span className="min-w-0 truncate text-[13px] font-normal text-muted">{hint}</span> : null}
      </summary>
      <div className="w-more-in space-y-5">{children}</div>
    </details>
  )
}

// ---- status ----

export type Tone = 'ok' | 'warn' | 'bad' | 'info' | 'muted'
const toneClass: Record<Tone, string> = {
  ok: 'text-ok bg-ok/12 border-ok/20',
  warn: 'text-warn bg-warn/12 border-warn/20',
  bad: 'text-bad bg-bad/12 border-bad/20',
  info: 'text-primary-ink bg-primary/12 border-primary/20',
  muted: 'text-muted bg-raised border-line',
}
const toneIcon: Record<Tone, LucideIcon> = { ok: CheckCircle2, warn: AlertTriangle, bad: XCircle, info: Info, muted: CircleDashed }

/** Status is always text plus an icon, never colour alone. */
export function Badge({ tone = 'muted', children, icon, title }: { tone?: Tone; children: ReactNode; icon?: LucideIcon | false; title?: string }) {
  const Icon = icon === false ? null : (icon ?? toneIcon[tone])
  return (
    <span title={title} className={cls('inline-flex h-[22px] items-center gap-1 rounded-md border px-1.5 text-[12px] leading-none font-medium tracking-normal whitespace-nowrap', toneClass[tone])}>
      {Icon ? <Icon size={12} aria-hidden /> : null}
      {children}
    </span>
  )
}

export function Notice({ tone = 'info', title, children, actions }: { tone?: Tone; title?: ReactNode; children?: ReactNode; actions?: ReactNode }) {
  const Icon = toneIcon[tone]
  return (
    <div role={tone === 'bad' ? 'alert' : 'status'} className={cls('flex flex-wrap items-start gap-x-3 gap-y-2 rounded-card border px-3.5 py-3', toneClass[tone])}>
      <Icon size={18} className="mt-0.5 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1 basis-52 text-ink">
        {title ? <div className="font-semibold">{title}</div> : null}
        {children ? <div className={cls('text-[13px] text-muted', title ? 'mt-0.5' : '')}>{children}</div> : null}
      </div>
      {actions ? <div className="flex shrink-0 gap-2">{actions}</div> : null}
    </div>
  )
}

export function EmptyState({ icon: Icon, title, children, action }: { icon: LucideIcon; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-6 py-12 text-center">
      <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-card border border-primary/20 bg-primary/10 text-primary-ink">
        <Icon size={22} aria-hidden />
      </div>
      <h3 className="text-[15px] font-semibold">{title}</h3>
      {children ? <p className="mt-1.5 max-w-md text-muted">{children}</p> : null}
      {action ? <div className="mt-4 flex gap-2">{action}</div> : null}
    </div>
  )
}

export function ErrorState({ error, retry }: { error: unknown; retry?: () => void }) {
  const e = error as ApiError
  const denied = e?.status === 403
  return (
    <div className="p-4">
      <Notice tone={denied ? 'warn' : 'bad'} title={denied ? 'You do not have access to this' : 'This could not be loaded'} actions={retry && !denied ? <Button small onClick={retry}>Try again</Button> : undefined}>
        {e?.message ?? 'Unknown error'}
      </Notice>
    </div>
  )
}

export function Skeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="space-y-2.5 p-4" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="skeleton h-5" style={{ width: `${92 - ((i * 13) % 40)}%` }} />
      ))}
    </div>
  )
}

/** Shows the loading, error and empty states of a query in one place. */
export function Load<T>({ q, children, rows }: { q: { data: T | undefined; error: unknown; isLoading: boolean; refetch: () => void }; children: (data: T) => ReactNode; rows?: number }) {
  if (q.isLoading) return <Skeleton rows={rows} />
  if (q.error && q.data === undefined) return <ErrorState error={q.error} retry={q.refetch} />
  if (q.data === undefined) return <Skeleton rows={rows} />
  return <>{children(q.data)}</>
}

/** A figure tile. Same head as the Dashboard tiles (`Figures`): a coloured icon tile, then the label. */
export function Metric({ label, value, hint, icon, tone, chart }: { label: string; value: ReactNode; hint?: ReactNode; icon: LucideIcon; tone?: Tone; chart?: ReactNode }) {
  return (
    <div className="relative overflow-hidden rounded-card border border-line bg-surface p-4 shadow-card">
      <div className="flex items-center gap-2.5 text-[13px] font-medium text-muted">
        <CategoryIcon icon={icon} variant="metric" />
        {label}
      </div>
      <div className={cls('display mt-3 text-[28px] leading-9 font-semibold tnum', tone === 'bad' && 'text-bad', tone === 'warn' && 'text-warn', tone === 'ok' && 'text-ok')}>{value}</div>
      {/* The small graph sits beside the hint when the tile is wide enough for both, and in a
          row of its own when it is not. It never lies on top of the text. */}
      {hint || chart ? (
        <div className="mt-1 flex flex-wrap items-end justify-between gap-x-3 gap-y-2">
          {hint ? <div className="min-w-0 flex-1 basis-36 text-[12px] text-muted">{hint}</div> : null}
          {chart ? <div className="pointer-events-none ml-auto shrink-0 opacity-90">{chart}</div> : null}
        </div>
      ) : null}
    </div>
  )
}

export function Trend({ now, before, invert }: { now: number; before: number; invert?: boolean }) {
  if (!before) return <span>Nothing to compare yet</span>
  const pct = ((now - before) / before) * 100
  if (Math.abs(pct) < 0.5) return <span>same as the period before</span>
  const up = pct > 0
  const good = invert ? !up : up
  const Icon = up ? ArrowUp : ArrowDown
  return (
    <span className={cls('inline-flex items-center gap-0.5', good ? 'text-ok' : 'text-warn')}>
      <Icon size={12} aria-hidden />
      {Math.abs(pct).toFixed(pct > -10 && pct < 10 ? 1 : 0)}% {up ? 'more' : 'less'} than before
    </span>
  )
}

// ---- forms ----

const inputClass = 'w-input px-3'

// shown has the errors that stand at a field, so SaveError needs no words for that field.
const ErrCtx = createContext<{ errors: FieldError[]; prefix: string; shown: FieldError[]; show: (e: FieldError) => () => void }>({ errors: [], prefix: '', shown: [], show: () => () => {} })

/** Makes the server's field errors available to the fields inside. */
export function FormErrors({ error, prefix = '', children }: { error: unknown; prefix?: string; children: ReactNode }) {
  const errors = error instanceof ApiError ? error.fields : []
  const [shown, setShown] = useState<FieldError[]>([])
  const show = useCallback((e: FieldError) => {
    setShown((l) => [...l, e])
    return () => setShown((l) => l.filter((_, i) => i !== l.indexOf(e)))
  }, [])
  const value = useMemo(() => ({ errors, prefix, shown, show }), [errors, prefix, shown, show])
  return <ErrCtx.Provider value={value}>{children}</ErrCtx.Provider>
}

export function useFieldError(name?: string): string | undefined {
  const { errors, prefix, show } = useContext(ErrCtx)
  const full = prefix + name
  const own = name ? errors.find((e) => e.field === full || e.field === name || e.field.startsWith(full + '.') || e.field.startsWith(full + '[')) : undefined
  useLayoutEffect(() => (own ? show(own) : undefined), [own, show])
  return own?.message
}

/** "networks[1]" as people read it: "networks 2". The server's own names for objects stay as they are. */
const fieldWords = (field: string) => (/[\s"]/.test(field) ? field : field.replace(/\[(\d+)\]/g, (_, n) => ` ${Number(n) + 1} `).replace(/\./g, ' ').replace(/([a-z])([A-Z])/g, '$1 $2').replace(/\s+/g, ' ').trim().toLowerCase())

/** Error summary for a failed save: the message and any field that has no visible input. It comes up out of
 *  sight on a long page or under the save bar, so the first wrong field, or else this summary, is brought into view. */
export function SaveError({ error }: { error: unknown }) {
  const { shown } = useContext(ErrCtx)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const at = ref.current
    if (!error || !at) return
    const wrong = [...(at.closest('dialog, main') ?? document).querySelectorAll<HTMLElement>('[aria-invalid="true"]')].find((f) => f.getClientRects().length > 0)
    wrong?.focus({ preventScroll: true })
    ;(wrong ?? at).scrollIntoView({ block: 'center' })
  }, [error])
  if (!error) return null
  const e = error as ApiError
  const rest = e.fields?.filter((f) => f.message !== e.message)
  return (
    <div ref={ref}><Notice tone="bad" title={e.message ?? 'This could not be saved'}>
      {rest?.length ? (
        <ul className="mt-1 list-disc space-y-0.5 pl-4">
          {rest.slice(0, 8).map((f, i) => (
            <li key={i}>{shown.includes(f) ? null : fieldWords(f.field) + ': '}{f.message}</li>
          ))}
        </ul>
      ) : null}
    </Notice></div>
  )
}

export function Field({ label, hint, name, error, children, className, wide, num }: { label: ReactNode; hint?: ReactNode; name?: string; error?: string; children: (props: { id: string; 'aria-invalid'?: boolean; 'aria-describedby'?: string }) => ReactNode; className?: string; wide?: boolean; num?: boolean }) {
  const id = useId()
  const serverError = useFieldError(name)
  const err = error ?? serverError
  return (
    <div className={cls('field', className)} data-wide={wide || undefined} data-num={num || undefined}>
      <div className="field-in">
        <label htmlFor={id} className="field-label">{label}</label>
        <div className="field-ctl">
          {children({ id, 'aria-invalid': err ? true : undefined, 'aria-describedby': err ? id + '-e' : hint ? id + '-d' : undefined })}
          {err ? (
            <p id={id + '-e'} className="mt-1.5 flex items-start gap-1.5 text-[13px] text-bad">
              <AlertTriangle size={13} className="mt-[3px] shrink-0" aria-hidden />
              {err}
            </p>
          ) : null}
        </div>
        {hint ? <div className="field-hint"><Hint id={id + '-d'}>{hint}</Hint></div> : null}
      </div>
    </div>
  )
}

type BaseField = { label: ReactNode; hint?: ReactNode; name?: string; error?: string; className?: string }

export function TextField({ label, hint, name, error, className, value, onChange, mono, ...rest }: BaseField & Omit<InputHTMLAttributes<HTMLInputElement>, 'onChange' | 'value'> & { value: string; onChange: (v: string) => void; mono?: boolean }) {
  return (
    <Field label={label} hint={hint} name={name} error={error} className={className}>
      {(p) => <input {...p} {...rest} value={value ?? ''} onChange={(e) => onChange(e.target.value)} className={cls(inputClass, 'h-(--w-ctl)', mono && 'font-data')} />}
    </Field>
  )
}

export function NumberField({ label, hint, name, error, className, value, onChange, suffix, ...rest }: BaseField & Omit<InputHTMLAttributes<HTMLInputElement>, 'onChange' | 'value'> & { value: number | undefined; onChange: (v: number) => void; suffix?: string }) {
  return (
    <Field label={label} hint={hint} name={name} error={error} className={className} num>
      {(p) => (
        <div className="relative">
          <input {...p} {...rest} type="number" inputMode="numeric" value={value ?? 0} onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))} className={cls(inputClass, 'h-(--w-ctl) tnum')} style={suffix ? { paddingRight: `calc(${suffix.length}ch + 22px)` } : undefined} />
          {suffix ? <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-[13px] text-muted">{suffix}</span> : null}
        </div>
      )}
    </Field>
  )
}

export function SelectField({ label, hint, name, error, className, value, onChange, options, disabled, placeholder }: BaseField & { value: string; onChange: (v: string) => void; options: Option[]; disabled?: boolean; placeholder?: string }) {
  return (
    <Field label={label} hint={hint} name={name} error={error} className={className}>
      {(p) => <Dropdown {...p} value={value ?? ''} onChange={onChange} options={options} disabled={disabled} placeholder={placeholder} />}
    </Field>
  )
}

/** A dropdown without a visible label, for toolbars and filters. */
export function Select({ value, onChange, options, label, className, small }: { value: string; onChange: (v: string) => void; options: Option[]; label: string; className?: string; small?: boolean }) {
  return <Dropdown label={label} value={value} onChange={onChange} options={options} small={small} minWidth={180} className={cls('w-auto max-w-full min-w-32', className)} />
}

export function TextArea({ label, hint, name, error, className, value, onChange, mono, rows = 4, ...rest }: BaseField & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'onChange' | 'value'> & { value: string; onChange: (v: string) => void; mono?: boolean }) {
  return (
    <Field label={label} hint={hint} name={name} error={error} className={className} wide>
      {(p) => <textarea {...p} {...rest} rows={rows} value={value ?? ''} onChange={(e) => onChange(e.target.value)} spellCheck={!mono} className={cls(inputClass, 'py-2', mono && 'font-mono text-[12.5px] leading-5')} />}
    </Field>
  )
}

/**
 * A list of short values, shown as chips. `lines` keeps a plain text box with one value per
 * line, for values that may contain spaces.
 */
export function ListField({ label, hint, name, error, className, value, onChange, normalize, placeholder, rows = 3, mono = true, lines }: BaseField & { value: string[] | undefined; onChange: (v: string[]) => void; placeholder?: string; rows?: number; mono?: boolean; lines?: boolean; normalize?: (value: string) => string }) {
  if (lines) return <LinesField label={label} hint={hint} name={name} error={error} className={className} value={value} onChange={onChange} placeholder={placeholder} rows={rows} mono={mono} />
  return (
    <Field label={label} hint={hint ?? 'Press Enter or a comma after each one. You can paste a list.'} name={name} error={error} className={className}>
      {(p) => <TagInput {...p} normalize={normalize} value={value} onChange={onChange} placeholder={placeholder} mono={mono} />}
    </Field>
  )
}

function LinesField({ label, hint, name, error, className, value, onChange, placeholder, rows = 3, mono = true }: BaseField & { value: string[] | undefined; onChange: (v: string[]) => void; placeholder?: string; rows?: number; mono?: boolean }) {
  const [text, setText] = useState((value ?? []).join('\n'))
  const last = useRef(value)
  useEffect(() => {
    const joined = (value ?? []).join('\n')
    if (value !== last.current && joined !== text.split('\n').map((s) => s.trim()).filter(Boolean).join('\n')) setText(joined)
    last.current = value
  }, [value]) // eslint-disable-line
  return (
    <TextArea
      label={label}
      hint={hint ?? 'One per line.'}
      name={name}
      error={error}
      className={className}
      value={text}
      rows={rows}
      mono={mono}
      placeholder={placeholder}
      onChange={(t) => {
        setText(t)
        const next = t.split(/\n+/).map((s) => s.trim()).filter(Boolean)
        last.current = next
        onChange(next)
      }}
    />
  )
}

/** Countries chosen by name. The value is the list of two-letter codes. */
export function CountryField({ label, hint, name, error, className, value, onChange }: BaseField & { value: string[] | undefined; onChange: (v: string[]) => void }) {
  return (
    <Field label={label} hint={hint} name={name} error={error} className={className}>
      {(p) => <CountryPicker {...p} value={value} onChange={onChange} />}
    </Field>
  )
}

/** Write-only: shows whether a value is stored, never the value itself. */
export function SecretField({ label, hint, name, isSet, value, onChange, className, placeholder }: BaseField & { isSet?: boolean; value: string; onChange: (v: string) => void; placeholder?: string }) {
  return (
    <Field label={label} name={name} className={className} hint={hint ?? (isSet ? 'A value is stored. Leave this empty to keep it, or type a new one to replace it.' : undefined)}>
      {(p) => (
        <input {...p} type="password" autoComplete="new-password" value={value ?? ''} placeholder={placeholder ?? (isSet ? '•••••••• (stored)' : '')} onChange={(e) => onChange(e.target.value)} className={cls(inputClass, 'h-(--w-ctl)')} />
      )}
    </Field>
  )
}

/** A switch. The text is on the left and the switch on the right; `inline` puts them side by side. */
export function Toggle({ label, hint, checked, onChange, disabled, inline, className }: { label: ReactNode; hint?: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean; inline?: boolean; className?: string }) {
  const id = useId()
  return (
    <div className={cls('toggle', className)} data-inline={inline || undefined}>
      <div className="toggle-text">
        <label htmlFor={id}>{label}</label>
        {hint ? <Hint id={id + '-d'} className="mt-0.5">{hint}</Hint> : null}
      </div>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-describedby={hint ? id + '-d' : undefined}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cls('relative mt-px h-[22px] w-[38px] shrink-0 rounded-full transition-colors duration-150 disabled:opacity-50', checked ? 'bg-(--w-on)' : 'bg-(--w-off)')}
      >
        <span className={cls('absolute top-[3px] left-[3px] size-4 rounded-full bg-white shadow-sm transition-transform duration-150', checked && 'translate-x-4')} />
      </button>
    </div>
  )
}

/** Tiles to choose one of. With `tall` the icon stands above the text, for the big choices of a page; `heading` makes the label the title of that part. */
export function Choice<T extends string>({ label, value, onChange, options, columns = 2, tall, heading, name }: { name?: string; label: string; value: T; onChange: (v: T) => void; options: { value: T; title: string; text?: string; icon?: LucideIcon; disabled?: boolean }[]; columns?: number; tall?: boolean; heading?: boolean }) {
  const group = useId()
  const err = useFieldError(name)
  return (
    <fieldset className="min-w-0">
      <legend className={cls('float-left w-full', heading ? 'display mb-3 text-[19px] font-semibold' : 'field-label mb-2 text-[13.5px]')}>{label}</legend>
      <div className="clear-both grid gap-2.5" style={{ gridTemplateColumns: `repeat(auto-fit, minmax(min(100%, max(${columns >= 3 ? 165 : 210}px, calc((100% - ${(columns - 1) * 10}px) / ${columns}))), 1fr))` }}>
        {options.map((o) => (
          <label key={o.value} className={cls('w-tile', o.disabled && 'cursor-not-allowed opacity-50')} data-on={value === o.value || undefined} data-tall={tall || (columns > 2 && !!o.icon) || undefined}>
            <input type="radio" name={group} className="sr-only" checked={value === o.value} disabled={o.disabled} onChange={() => onChange(o.value)} />
            {o.icon ? <span className="w-tile-icon"><o.icon size={18} aria-hidden /></span> : null}
            <span className="min-w-0 flex-1">
              <span className="block font-semibold">{o.title}</span>
              {o.text ? <span className="w-hint mt-0.5 block">{o.text}</span> : null}
            </span>
            <span className="w-dot" aria-hidden />
          </label>
        ))}
      </div>
      {err ? <p role="alert" className="mt-1.5 text-[13px] text-bad">{err}</p> : null}
    </fieldset>
  )
}

const modeLook = { off: [CircleOff, 'slate'], detect: [Eye, 'blue'], block: [ShieldCheck, 'green'] } as const

/** Off, watch or block: how strict a protection is, as three tiles that say what each does. */
export function ModePicker({ label, value, onChange, texts }: { label: string; value: string; onChange: (v: 'off' | 'detect' | 'block') => void; texts?: Partial<Record<'off' | 'detect' | 'block', string>> }) {
  const text = { off: 'Nothing is checked.', detect: 'Records what it would block. Visitors notice nothing.', block: 'Refuses what matches.', ...texts }
  const all = ['off', 'detect', 'block'] as const
  const keys = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key]
    if (!step) return
    e.preventDefault()
    const next = (Math.max(0, all.indexOf(value as 'off')) + step + 3) % 3
    onChange(all[next])
    ;(e.currentTarget.children[next] as HTMLElement).focus()
  }
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={keys} className="grid gap-2.5 sm:grid-cols-3">
      {all.map((m, at) => {
        const [Icon, tone] = modeLook[m]
        const name = { off: 'Off', detect: 'Monitor', block: 'Block' }[m]
        return (
          <button key={m} type="button" role="radio" aria-checked={value === m} tabIndex={value === m || (at === 0 && !all.includes(value as 'off')) ? 0 : -1} aria-label={name} onClick={() => onChange(m)} className="w-tile" data-tall data-on={value === m || undefined}>
            <span className="w-tile-icon" style={value === m ? gloss(tone) : undefined}><Icon size={18} aria-hidden /></span>
            <span>
              <span className="block font-semibold">{name}</span>
              <span className="w-hint mt-0.5 block">{text[m]}</span>
            </span>
            <span className="w-dot" aria-hidden />
          </button>
        )
      })}
    </div>
  )
}

/** One group of settings: a title, one line about it, and the settings as rows. Stands on the page itself, not inside a Card. */
export function FormSection({ title, description, children, icon, tone, actions }: { title: string; description?: ReactNode; children: ReactNode; icon?: LucideIcon; tone?: IconTone; actions?: ReactNode }) {
  return (
    <section className="fs">
      <header className="fs-head">
        {icon ? <span className="fs-icon"><CategoryIcon icon={icon} tone={tone} variant="metric" /></span> : null}
        <div className="min-w-0 flex-1 basis-52">
          <h3>{title}</h3>
          {description ? <Hint className="max-w-[76ch]">{description}</Hint> : null}
        </div>
        {actions ? <div className="fs-actions flex max-w-full flex-wrap gap-2">{actions}</div> : null}
      </header>
      <div className="fs-body">{children}</div>
    </section>
  )
}

export function KeyValueField({ label, hint, value, onChange, keyLabel = 'Name', valueLabel = 'Value' }: { label: string; hint?: string; value: Record<string, string> | undefined; onChange: (v: Record<string, string>) => void; keyLabel?: string; valueLabel?: string }) {
  const [rows, setRows] = useState<[string, string][]>(() => Object.entries(value ?? {}))
  const push = (next: [string, string][]) => {
    setRows(next)
    onChange(Object.fromEntries(next.filter(([k]) => k.trim() !== '').map(([k, v]) => [k.trim(), v])))
  }
  return (
    <div>
      <div className="field-label mb-1.5 text-[13.5px]">{label}</div>
      <div className="space-y-2">
        {rows.map(([k, v], i) => (
          <div key={i} className="flex gap-2">
            <input aria-label={keyLabel} placeholder={keyLabel} value={k} onChange={(e) => push(rows.map((r, j) => (j === i ? [e.target.value, r[1]] : r)))} className={cls(inputClass, 'h-(--w-ctl) !w-2/5')} />
            <input aria-label={valueLabel} placeholder={valueLabel} value={v} onChange={(e) => push(rows.map((r, j) => (j === i ? [r[0], e.target.value] : r)))} className={cls(inputClass, 'h-(--w-ctl) flex-1')} />
            <IconButton icon={X} label="Remove" onClick={() => push(rows.filter((_, j) => j !== i))} />
          </div>
        ))}
        <Button small onClick={() => setRows([...rows, ['', '']])}>
          Add
        </Button>
      </div>
      {hint ? <p className="mt-1 text-[12px] text-muted">{hint}</p> : null}
    </div>
  )
}

export function SearchBox({ value, onChange, placeholder = 'Search', className }: { value: string; onChange: (v: string) => void; placeholder?: string; className?: string }) {
  return (
    <div className={cls('relative', className)}>
      <Search size={16} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" aria-hidden />
      <input type="search" aria-label={placeholder} placeholder={placeholder} value={value} onChange={(e) => onChange(e.target.value)} className={cls(inputClass, 'h-(--w-ctl) pl-9')} />
    </div>
  )
}

// ---- dialogs ----

/**
 * A modal window. Escape, the close button and a click on the dark area around it close it.
 * With `dirty` (unsaved changes) those ask first; the footer's own Cancel button never asks.
 */
export function Dialog({ open, onClose, title, description, icon, tone, children, footer, width = 560, drawer = false, dirty = false }: { description?: ReactNode; icon?: LucideIcon; tone?: IconTone; drawer?: boolean; open: boolean; onClose: () => void; title: ReactNode; children: ReactNode; footer?: ReactNode; width?: number; dirty?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const [asking, setAsking] = useState(false)
  // A press that starts on the dark area (not a text selection dragged out of the window), and
  // not while a list is open: that first press only closes the list.
  const pressedOutside = useRef(false)
  const listOpen = useRef(false)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
    if (!open) setAsking(false)
  }, [open])
  // The browser gives the focus back only when a window is closed before it is taken out of the page.
  useLayoutEffect(() => {
    const d = ref.current
    const before = document.activeElement
    if (!open || !d) return
    return () => {
      if (d.open) {
        d.addEventListener('close', (e) => e.stopImmediatePropagation(), { capture: true }) // onClose was called already
        d.close()
      }
      if (before instanceof HTMLElement && before.isConnected && (document.activeElement === document.body || !document.activeElement)) before.focus()
    }
  }, [open])
  useEffect(() => {
    if (!open) return
    const note = () => (listOpen.current = !!document.querySelector(':popover-open'))
    window.addEventListener('pointerdown', note, true)
    return () => window.removeEventListener('pointerdown', note, true)
  }, [open])
  if (!open) return null
  const dismiss = () => (dirty ? setAsking(true) : onClose())
  const outside = (e: { clientX: number; clientY: number; target: EventTarget }) => {
    const d = ref.current
    if (!d || e.target !== d) return false
    const r = d.getBoundingClientRect()
    return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
  }
  return (
    <dialog
      ref={ref}
      // The "Discard changes?" window sits inside this one: its own events are not ours.
      onClose={(e) => e.target === ref.current && onClose()}
      onCancel={(e) => {
        if (e.target !== ref.current) return
        e.preventDefault()
        dismiss()
      }}
      onPointerDown={(e) => (pressedOutside.current = outside(e) && !listOpen.current)}
      onClick={(e) => {
        if (pressedOutside.current && outside(e)) dismiss()
        pressedOutside.current = false
      }}
      className="m-auto max-h-[calc(100dvh-48px)] w-[calc(100vw-32px)] rounded-window border border-line bg-float p-0 shadow-pop"
      data-drawer={drawer || undefined}
      aria-labelledby={titleId}
      style={{ maxWidth: width }}
    >
      <div className="flex max-h-[calc(100dvh-48px)] flex-col">
        <header className="flex items-center gap-3.5 px-6 pt-5 pb-3">
          {icon ? <CategoryIcon icon={icon} tone={tone} variant="metric" /> : null}
          <div className="min-w-0 flex-1">
            <h2 id={titleId} className="display text-[19px] leading-6 font-semibold">{title}</h2>
            {description ? <p className="w-hint mt-0.5">{description}</p> : null}
          </div>
          <IconButton icon={X} label="Close" onClick={dismiss} />
        </header>
        <div className="relative min-h-0 flex-1 overflow-y-auto px-6 pt-3 pb-6">{children}</div>
        {footer ? <footer className="flex flex-wrap justify-end gap-2 border-t border-line px-6 py-4">{footer}</footer> : null}
      </div>
      <Dialog
        open={asking}
        onClose={() => setAsking(false)}
        title="Discard changes?"
        width={440}
        footer={
          <>
            <Button onClick={() => setAsking(false)}>Keep editing</Button>
            <Button variant="danger" onClick={() => (setAsking(false), onClose())}>Discard</Button>
          </>
        }
      >
        <p className="text-muted">You changed this and did not save it. Your changes will be lost.</p>
      </Dialog>
    </dialog>
  )
}

/** Confirmation for actions that cannot be undone. The object's name is always spelled out. */
export function ConfirmDialog({ open, onClose, onConfirm, title, name, children, confirmLabel = 'Delete', typeToConfirm, busy, error, danger = true }: {
  open: boolean; onClose: () => void; onConfirm: () => void; title: string; name?: string; children?: ReactNode; confirmLabel?: string; typeToConfirm?: string; busy?: boolean; error?: unknown; danger?: boolean
}) {
  const [typed, setTyped] = useState('')
  useEffect(() => {
    if (open) setTyped('')
  }, [open])
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      icon={danger ? Trash2 : undefined}
      width={480}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" className={danger ? '!bg-(--tone-red) !text-white [--w-glow:var(--tone-red)]' : undefined} busy={busy} disabled={typeToConfirm !== undefined && typed !== typeToConfirm} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        {name ? (
          <p>
            <span className="rounded bg-raised px-1.5 py-0.5 font-semibold">{name}</span>
          </p>
        ) : null}
        <div className="text-muted">{children}</div>
        {typeToConfirm !== undefined ? <TextField label={`Type ${typeToConfirm} to confirm`} value={typed} onChange={setTyped} autoComplete="off" /> : null}
        {error ? <SaveError error={error} /> : null}
      </div>
    </Dialog>
  )
}

// ---- menu ----

export type MenuItem = { label: string; icon?: LucideIcon; onClick: () => void; danger?: boolean; disabled?: boolean; hidden?: boolean }

export function RowMenu({ items, label = 'Actions' }: { items: MenuItem[]; label?: string }) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  // The menu is drawn on the page itself, not inside the table: a table scrolls sideways and
  // would cut the menu off (a list with one row showed no menu at all).
  const [at, setAt] = useState<{ top?: number; bottom?: number; right: number } | null>(null)
  const toggle = () => {
    const r = ref.current?.getBoundingClientRect()
    if (!open && r) {
      const right = Math.max(8, window.innerWidth - r.right)
      // Open upwards when there is more room above the button than below it.
      const below = window.innerHeight - r.bottom
      setAt(below < 220 && r.top > below ? { bottom: window.innerHeight - r.top + 4, right } : { top: r.bottom + 4, right })
    }
    setOpen(!open)
  }
  useEffect(() => {
    if (!open) return
    const close = (e: Event) => {
      if (e instanceof KeyboardEvent) {
        if (e.key === 'Escape') setOpen(false)
      } else if (e.type !== 'mousedown' || !(ref.current?.contains(e.target as Node) || menu.current?.contains(e.target as Node))) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', close)
    window.addEventListener('resize', close)
    window.addEventListener('scroll', close, true)
    return () => {
      document.removeEventListener('mousedown', close)
      document.removeEventListener('keydown', close)
      window.removeEventListener('resize', close)
      window.removeEventListener('scroll', close, true)
    }
  }, [open])
  const visible = items.filter((i) => !i.hidden)
  if (!visible.length) return null
  return (
    <div ref={ref} className="relative inline-block text-left">
      <IconButton icon={MoreHorizontal} label={label} aria-haspopup="menu" aria-expanded={open} onClick={toggle} />
      {open && at ? createPortal(
        <div ref={menu} role="menu" style={at} className="toast-in fixed z-50 min-w-48 rounded-[14px] border border-line bg-float p-1 text-left text-ink shadow-pop">
          {visible.map((it) => (
            <button
              key={it.label}
              role="menuitem"
              type="button"
              disabled={it.disabled}
              onClick={() => {
                setOpen(false)
                it.onClick()
              }}
              className={cls('flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-2 text-left disabled:opacity-40', it.danger ? 'text-bad hover:bg-bad/10' : 'hover:bg-raised')}
            >
              {it.icon ? <it.icon size={16} aria-hidden /> : null}
              {it.label}
            </button>
          ))}
        </div>,
        document.body,
      ) : null}
    </div>
  )
}

// ---- table ----

export type Column<T> = {
  key: string
  header: string
  cell: (row: T) => ReactNode
  sort?: (row: T) => string | number
  align?: 'right'
  width?: string
  hideBelow?: keyof typeof roomy
}

// A column shows when the list itself is wide enough. The window says little about that: the menu beside it is open or folded.
// Text in a cell that stands in for a hidden column asks the same: @min-[620px]/list:hidden is the partner of 'md'.
const roomy = {
  md: 'hidden @min-[620px]/list:table-cell',
  700: 'hidden @min-[700px]/list:table-cell',
  lg: 'hidden @min-[840px]/list:table-cell',
  1000: 'hidden @min-[1000px]/list:table-cell',
  1120: 'hidden @min-[1120px]/list:table-cell',
  1210: 'hidden @min-[1210px]/list:table-cell',
}

export function DataTable<T>({ rows, columns, rowKey, search, searchHint, filters, empty, pageSize = 25, onRowClick, initialSort, toolbar }: {
  searchHint?: string
  filters?: Record<string, (row: T) => string>
  rows: T[]; columns: Column<T>[]; rowKey: (row: T) => string | number; search?: (row: T) => string; empty?: ReactNode; pageSize?: number
  onRowClick?: (row: T) => void; initialSort?: { key: string; dir: 1 | -1 }; toolbar?: ReactNode
}) {
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<{ key: string; dir: 1 | -1 } | null>(initialSort ?? null)
  const [page, setPage] = useState(0)
  const [size, setSize] = useState(pageSize)
  const [selected, setSelected] = useState<Record<string, string>>({})
  const choices = Object.entries(filters ?? {})
  const hasSelection = choices.some(([label]) => !!selected[label])
  const reset = () => { setQ(''); setSelected({}); setPage(0) }
  const filtered = useMemo(() => {
    let out = rows
    for (const [label, read] of Object.entries(filters ?? {})) {
      if (selected[label]) out = out.filter(row => read(row) === selected[label])
    }
    if (search && q.trim()) {
      const needle = q.trim().toLowerCase()
      out = out.filter((r) => search(r).toLowerCase().includes(needle))
    }
    if (sort) {
      const col = columns.find((c) => c.key === sort.key)
      if (col?.sort) {
        const f = col.sort
        out = [...out].sort((a, b) => {
          const x = f(a)
          const y = f(b)
          return (x < y ? -1 : x > y ? 1 : 0) * sort.dir
        })
      }
    }
    return out
  }, [rows, q, sort, columns, search, filters, selected])
  const pages = Math.max(1, Math.ceil(filtered.length / size))
  const current = Math.min(page, pages - 1)
  const shown = filtered.slice(current * size, current * size + size)
  const hide = (c: Column<T>) => (c.hideBelow ? roomy[c.hideBelow] : '')
  return (
    <div className="@container/list">
      {(toolbar || ((search || choices.length) && (rows.length > 0 || q || hasSelection))) ? (
        <div className="flex flex-wrap items-center gap-2 px-4 py-3">
          {search && <SearchBox value={q} placeholder={searchHint} onChange={(v) => { setQ(v); setPage(0) }} className="w-full max-w-xs" />}
          {choices.map(([label, read]) => {
            const values = [...new Set(rows.map(read))].filter(Boolean).sort((a,b) => a.localeCompare(b, undefined, {numeric:true}))
            const value = selected[label] ?? ''
            if (!value && values.length < 2) return null
            if (value && !values.includes(value)) values.push(value)
            return <Select key={label} small label={label} value={value}
              options={[{value: '', label}, ...values.map(v => ({ value: v, label: v }))]}
              onChange={v => { setSelected(old => ({...old, [label]: v})); setPage(0) }} />
          })}
          {(q || hasSelection) && <button type="button" onClick={reset} className="px-2 text-[13px] font-medium text-primary-ink hover:underline">Reset</button>}
          <div className="ml-auto flex max-w-full min-w-0 flex-wrap items-center gap-3">
            {toolbar}
            {(search || choices.length > 0) && <span className="text-[12px] text-muted tnum" role="status">{filtered.length === rows.length ? filtered.length + (rows.length === 1 ? ' result' : ' results') : filtered.length + ' of ' + rows.length}</span>}
          </div>
        </div>
      ) : null}
      {filtered.length === 0 ? (
        (q || hasSelection ? <div className="p-8 text-center text-muted">No matching results. <button className="font-medium text-primary-ink" type="button" onClick={reset}>Clear search and filters</button></div> : empty) ?? <div className="p-8 text-center text-muted">Nothing here yet.</div>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left">
            <thead>
              <tr className="border-b border-line text-[12.5px] text-muted">
                {columns.map((c) => (
                  <th key={c.key} scope="col" style={{ width: c.width }} className={cls('px-3 @max-[400px]/list:px-2 py-2.5 font-medium whitespace-nowrap @max-[520px]/list:whitespace-normal first:pl-4 last:pr-3 sm:px-4 sm:first:pl-5 sm:last:pr-5', c.align === 'right' && 'text-right', hide(c))} aria-sort={sort?.key === c.key ? (sort.dir === 1 ? 'ascending' : 'descending') : undefined}>
                    {c.sort ? (
                      <button type="button" className="inline-flex items-center gap-1 hover:text-ink" onClick={() => { setPage(0); setSort(sort?.key === c.key ? { key: c.key, dir: sort.dir === 1 ? -1 : 1 } : { key: c.key, dir: 1 }) }}>
                        {c.header}
                        {sort?.key === c.key ? sort.dir === 1 ? <ArrowUp size={12} aria-hidden /> : <ArrowDown size={12} aria-hidden /> : null}
                      </button>
                    ) : (
                      c.header
                    )}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {shown.map((r) => (
                <tr key={rowKey(r)} tabIndex={onRowClick ? 0 : undefined}
                  onKeyDown={onRowClick ? e => { if (e.key === 'Enter' && e.target === e.currentTarget) onRowClick(r) } : undefined}
                  className={cls('border-b border-line/60 transition-colors duration-100 last:border-0 hover:bg-raised/40', onRowClick && 'cursor-pointer')} onClick={onRowClick ? (e) => !(e.target as HTMLElement).closest('button,a,input,[role=menu]') && onRowClick(r) : undefined}>
                  {columns.map((c) => (
                    <td key={c.key} className={cls('px-3 @max-[400px]/list:px-2 py-3 align-middle first:pl-4 last:pr-3 sm:px-4 sm:first:pl-5 sm:last:pr-5', c.align === 'right' && 'text-right tnum', hide(c))}>
                      {c.cell(r)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {filtered.length > Math.min(size, 10) ? (
        <div className="flex flex-wrap items-center gap-3 border-t border-line px-5 py-2 text-[13px] text-muted">
          <span className="tnum">
            {current * size + 1}–{Math.min(filtered.length, current * size + size)} of {filtered.length}
          </span>
          <Select label="Rows per page" value={String(size)} onChange={(v) => (setSize(Number(v)), setPage(0))} options={[10, 25, 50, 100].map((n) => ({ value: String(n), label: `${n} per page` }))} className="ml-auto" small />
          <IconButton icon={ChevronLeft} label="Previous page" disabled={current === 0} onClick={() => setPage(current - 1)} />
          <IconButton icon={ChevronRight} label="Next page" disabled={current >= pages - 1} onClick={() => setPage(current + 1)} />
        </div>
      ) : null}
    </div>
  )
}

// ---- small things ----

export function CopyButton({ text, label = 'Copy' }: { text: string; label?: string }) {
  const [done, setDone] = useState(false)
  return (
    <Button
      small
      icon={done ? Check : Copy}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
        } catch {
          const ta = document.createElement('textarea')
          ta.value = text
          document.body.appendChild(ta)
          ta.select()
          document.execCommand('copy')
          ta.remove()
        }
        setDone(true)
        setTimeout(() => setDone(false), 1500)
      }}
    >
      {done ? 'Copied' : label}
    </Button>
  )
}

export function Code({ children, block }: { children: ReactNode; block?: boolean }) {
  return block ? (
    <pre className="overflow-x-auto rounded-input border border-line bg-field p-3 font-mono text-[12px] leading-5 whitespace-pre-wrap">{children}</pre>
  ) : (
    <code className="rounded bg-raised px-1 py-0.5 font-mono text-[12px]">{children}</code>
  )
}

export function DefList({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[minmax(110px,max-content)_1fr] gap-x-6 gap-y-2 max-[359px]:grid-cols-[minmax(0,1fr)] max-[359px]:gap-y-1">
      {items.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

export function Bar({ value, max, tone = 'info' }: { value: number; max: number; tone?: Tone }) {
  const pct = max > 0 ? Math.min(100, (value / max) * 100) : 0
  const color = { ok: 'bg-ok', warn: 'bg-warn', bad: 'bg-bad', info: 'bg-primary', muted: 'bg-muted' }[tone]
  return (
    <div className="h-1 w-full overflow-hidden rounded-full bg-raised" aria-hidden>
      <div className={cls('h-full rounded-full', color)} style={{ width: `${pct}%` }} />
    </div>
  )
}

/** A ranked list with bars, used for "top" breakdowns. Readable without the bars. */
export function TopList({ items, total, format = (n) => String(n), label, empty = 'No data in this period.' }: { items: { key: string; count: number; label?: ReactNode }[]; total?: number; format?: (n: number) => string; label?: (key: string) => ReactNode; empty?: string }) {
  if (!items?.length) return <p className="py-4 text-center text-muted">{empty}</p>
  const max = Math.max(...items.map((i) => i.count))
  return (
    <ul className="space-y-2.5">
      {items.map((it) => (
        <li key={it.key}>
          <div className="mb-1 flex items-baseline gap-3">
            <span className="min-w-0 flex-1 truncate" title={it.key}>
              {it.label ?? (label ? label(it.key) : it.key)}
            </span>
            <span className="tnum text-muted">
              {format(it.count)}
              {total ? ` · ${((it.count / total) * 100).toFixed(0)}%` : ''}
            </span>
          </div>
          <Bar value={it.count} max={max} />
        </li>
      ))}
    </ul>
  )
}

// ---- toasts ----

type ToastAction = { label: string; onClick: () => void }
type Toast = { id: number; tone: Tone; text: string; action?: ToastAction }
const ToastCtx = createContext<(text: string, tone?: Tone, action?: ToastAction) => void>(() => {})
export const useToast = () => useContext(ToastCtx)

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const push = useCallback((text: string, tone: Tone = 'ok', action?: ToastAction) => {
    const id = Date.now() + Math.random()
    setToasts((t) => [...t.slice(-3), { id, tone, text, action }])
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), tone === 'bad' || action ? 9000 : 4500)
  }, [])
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div className="pointer-events-none fixed right-4 bottom-4 z-[100] flex w-[min(380px,calc(100vw-32px))] flex-col gap-2" aria-live="polite">
        {toasts.map((t) => {
          const Icon = toneIcon[t.tone]
          return (
            <div key={t.id} className="toast-in pointer-events-auto flex items-start gap-2.5 rounded-[18px] border border-line bg-float px-3.5 py-3 shadow-pop">
              <Icon size={18} className={cls('mt-0.5 shrink-0', t.tone === 'ok' && 'text-ok', t.tone === 'bad' && 'text-bad', t.tone === 'warn' && 'text-warn', t.tone === 'info' && 'text-primary-ink')} aria-hidden />
              <span className="min-w-0 flex-1 break-words">{t.text}</span>
              {t.action ? <Button small className="-my-1" onClick={() => { setToasts((x) => x.filter((y) => y.id !== t.id)); t.action?.onClick() }}>{t.action.label}</Button> : null}
              <IconButton icon={X} label="Dismiss" className="-my-1 -mr-1.5" onClick={() => setToasts((x) => x.filter((y) => y.id !== t.id))} />
            </div>
          )
        })}
      </div>
    </ToastCtx.Provider>
  )
}

export function errText(e: unknown): string {
  const a = e as ApiError
  if (a?.fields?.length) return `${a.message} ${a.fields[0].message}`
  return a?.message ?? 'Something went wrong.'
}

// ---- brand ----

export function Logo({ size = 28, mono }: { size?: number; mono?: boolean }) {
  return (
    <svg width={size} height={size} viewBox="0 0 64 64" role="img" aria-label="Wabby">
      <path d="M6 14h11l7 23.5L31.300 18.800h1.400L40 37.500 47 14h11L45.300 50h-9.600L32 39.300 28.300 50h-9.600L6 14z" fill={mono ? 'currentColor' : '#2563EB'} />
      {mono ? null : <path d="M47 14h11L45.300 50h-5.500L47 14z" fill="#38BDF8" />}
    </svg>
  )
}
