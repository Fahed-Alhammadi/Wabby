// Controls for choosing: a dropdown list, a field of values shown as chips, a row of a few
// choices, and countries with their flags. They carry no label of their own; `ui.tsx` wraps
// them in a field.
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { Check, ChevronsUpDown, Globe2, Search, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { cls, countryName } from './lib'

export type Option = { value: string; label: string; hint?: string; keywords?: string; icon?: LucideIcon; flag?: string; disabled?: boolean }

const control =
  'rounded-input border border-line bg-bg text-ink transition-[border-color,box-shadow] duration-150 hover:border-muted/50 aria-[invalid=true]:border-bad focus-visible:border-accent focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-accent/25'

type Place = { left: number; width: number; top?: number; bottom?: number; maxHeight: number }

// Where a list opens: under its button, or above it when there is more room there.
function place(el: HTMLElement, rows: number, minWidth: number): Place {
  const r = el.getBoundingClientRect()
  const want = Math.min(340, rows * 38 + 60)
  const below = window.innerHeight - r.bottom - 12
  const above = r.top - 12
  const width = Math.max(r.width, minWidth)
  const left = Math.max(8, Math.min(r.left, window.innerWidth - width - 8))
  if (below >= Math.min(want, 180) || below >= above) return { left, width, top: r.bottom + 4, maxHeight: Math.max(140, Math.min(340, below)) }
  return { left, width, bottom: window.innerHeight - r.top + 4, maxHeight: Math.max(140, Math.min(340, above)) }
}

/**
 * A list that opens from a button. It is drawn in the browser's top layer, so it also works
 * inside a window, and the browser closes it on Escape or a click elsewhere. Longer lists get
 * a search box.
 */
export function Dropdown({ id, value, onChange, options, placeholder = 'Choose…', disabled, className, label, small, minWidth = 200, ...aria }: {
  id?: string; value: string; onChange: (v: string) => void; options: Option[]; placeholder?: string; disabled?: boolean; className?: string
  label?: string; small?: boolean; minWidth?: number; 'aria-invalid'?: boolean; 'aria-describedby'?: string
}) {
  const own = useId()
  const pid = own + 'list'
  const button = useRef<HTMLButtonElement>(null)
  const pop = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [at, setAt] = useState<Place | null>(null)
  const [q, setQ] = useState('')
  const [active, setActive] = useState(0)
  const searchable = options.length > 6 || options.some(o => o.keywords !== undefined)
  const selected = options.find((o) => o.value === value)
  const shown = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return needle ? options.filter((o) => `${o.label} ${o.value} ${o.hint ?? ''} ${o.keywords ?? ''}`.toLowerCase().includes(needle)) : options
  }, [options, q])
  const close = () => {
    try {
      pop.current?.hidePopover()
    } catch {
      /* already closed */
    }
  }
  useEffect(() => {
    if (!open) return
    const gone = (e: Event) => {
      if (e.type === 'scroll' && pop.current?.contains(e.target as Node)) return
      close()
    }
    // The browser's own light dismiss does not fire inside a modal dialog (the editor drawers),
    // so a press anywhere outside the list and its button closes it here too.
    const outside = (e: PointerEvent) => {
      const t = e.target as Node
      if (pop.current?.contains(t) || button.current?.contains(t)) return
      close()
    }
    window.addEventListener('resize', gone)
    window.addEventListener('scroll', gone, true)
    document.addEventListener('pointerdown', outside, true)
    return () => {
      window.removeEventListener('resize', gone)
      window.removeEventListener('scroll', gone, true)
      document.removeEventListener('pointerdown', outside, true)
    }
  }, [open])
  useEffect(() => {
    if (open) pop.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [active, open, shown])
  const choose = (o: Option | undefined) => {
    if (!o || o.disabled) return
    close()
    if (o.value !== value) onChange(o.value)
    button.current?.focus()
  }
  const keys = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown') (e.preventDefault(), setActive(Math.min(active + 1, shown.length - 1)))
    else if (e.key === 'ArrowUp') (e.preventDefault(), setActive(Math.max(active - 1, 0)))
    else if (e.key === 'Home') (e.preventDefault(), setActive(0))
    else if (e.key === 'End') (e.preventDefault(), setActive(shown.length - 1))
    else if (e.key === 'Enter' || (e.key === ' ' && !searchable)) (e.preventDefault(), choose(shown[active]))
    else if (e.key === 'Tab') close()
    else if (!searchable && e.key.length === 1) {
      // Typing a letter jumps to the next choice that starts with it.
      const k = e.key.toLowerCase()
      const next = shown.findIndex((o, i) => i > active && o.label.toLowerCase().startsWith(k))
      const first = shown.findIndex((o) => o.label.toLowerCase().startsWith(k))
      if (next >= 0 || first >= 0) setActive(next >= 0 ? next : first)
    }
  }
  return (
    <>
      <button
        ref={button}
        id={id}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={pid}
        aria-label={label}
        disabled={disabled}
        popoverTarget={pid}
        onKeyDown={(e) => {
          if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
            e.preventDefault()
            pop.current?.showPopover()
          }
        }}
        className={cls(control, 'flex items-center gap-2 text-left disabled:cursor-not-allowed disabled:opacity-60', small ? 'h-8 pr-1.5 pl-2.5 text-[13px]' : 'h-9 pr-2 pl-2.5', className ?? 'w-full')}
        {...aria}
      >
        {selected?.flag ? <Flag code={selected.flag} /> : selected?.icon ? <selected.icon size={15} className="shrink-0 text-muted" aria-hidden /> : null}
        <span className={cls('min-w-0 flex-1 truncate', !selected && 'text-muted/80')}>{selected?.label ?? placeholder}</span>
        <ChevronsUpDown size={14} className="shrink-0 text-muted" aria-hidden />
      </button>
      <div
        ref={pop}
        id={pid}
        popover="auto"
        onBeforeToggle={(e) => {
          if ((e as unknown as ToggleEvent).newState !== 'open' || !button.current) return
          setAt(place(button.current, options.length, minWidth))
          setQ('')
          setActive(Math.max(0, options.findIndex((o) => o.value === value)))
        }}
        onToggle={(e) => {
          const now = (e as unknown as ToggleEvent).newState === 'open'
          setOpen(now)
          if (now) requestAnimationFrame(() => (pop.current?.querySelector('[data-focus]') as HTMLElement | null)?.focus())
        }}
        style={at ? { left: at.left, width: at.width, top: at.top ?? 'auto', bottom: at.bottom ?? 'auto', maxHeight: at.maxHeight } : undefined}
        className="w-pop m-0 flex-col overflow-hidden rounded-[12px] border border-line bg-surface p-0 text-ink shadow-pop [&:popover-open]:flex"
      >
        {open ? (
          <>
            {searchable ? (
              <div className="flex shrink-0 items-center gap-2 border-b border-line px-3">
                <Search size={15} className="shrink-0 text-muted" aria-hidden />
                <input
                  data-focus
                  aria-label="Search the list"
                  aria-controls={pid + 'o'}
                  aria-activedescendant={shown[active] ? pid + shown[active].value : undefined}
                  placeholder="Search"
                  value={q}
                  onChange={(e) => (setQ(e.target.value), setActive(0))}
                  onKeyDown={keys}
                  className="h-10 min-w-0 flex-1 bg-transparent text-ink placeholder:text-muted/70 focus:outline-none"
                />
              </div>
            ) : null}
            <ul
              id={pid + 'o'}
              role="listbox"
              aria-label={label ?? 'Choices'}
              tabIndex={-1}
              {...(searchable ? {} : { 'data-focus': true })}
              aria-activedescendant={shown[active] ? pid + shown[active].value : undefined}
              onKeyDown={searchable ? undefined : keys}
              className="min-h-0 flex-1 overflow-y-auto p-1 focus:outline-none"
            >
              {shown.length === 0 ? <li className="px-3 py-6 text-center text-muted">Nothing matches.</li> : null}
              {shown.map((o, i) => (
                <li
                  key={o.value}
                  id={pid + o.value}
                  role="option"
                  aria-selected={o.value === value}
                  aria-disabled={o.disabled || undefined}
                  data-active={i === active}
                  onMouseMove={() => i !== active && setActive(i)}
                  onClick={() => choose(o)}
                  className={cls('flex min-h-9 items-center gap-2.5 rounded-lg px-2.5 py-1.5', i === active && 'bg-raised', o.disabled && 'cursor-not-allowed opacity-45')}
                >
                  {o.flag ? <Flag code={o.flag} /> : o.icon ? <o.icon size={15} className="shrink-0 text-muted" aria-hidden /> : null}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate">{o.label}</span>
                    {o.hint ? <span className="block text-[12px] leading-5 text-muted">{o.hint}</span> : null}
                  </span>
                  {o.value === value ? <Check size={15} className="shrink-0 text-primary-ink" aria-hidden /> : null}
                </li>
              ))}
            </ul>
          </>
        ) : null}
      </div>
    </>
  )
}

/** Two to five choices side by side, for a setting people switch often (a time range, a view). */
export function Segmented<T extends string>({ value, onChange, options, label, small }: { value: T; onChange: (v: T) => void; options: { value: T; label: string; icon?: LucideIcon }[]; label: string; small?: boolean }) {
  return (
    <div role="radiogroup" aria-label={label} className={cls('inline-flex max-w-full shrink-0 items-center gap-0.5 overflow-x-auto rounded-input border border-line bg-bg p-0.5 [scrollbar-width:none]', small ? 'h-8' : 'h-9')}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={cls('inline-flex h-full shrink-0 items-center gap-1.5 rounded-[7px] px-2.5 text-[13px] font-medium whitespace-nowrap transition-colors duration-150', value === o.value ? 'bg-surface text-ink shadow-[0_1px_2px_rgb(10_20_50/0.18),0_0_0_1px_var(--w-line)]' : 'text-muted hover:text-ink')}
        >
          {o.icon ? <o.icon size={14} aria-hidden /> : null}
          {o.label}
        </button>
      ))}
    </div>
  )
}

const splitValues = (text: string, spaces: boolean) => text.split(spaces ? /[\s,]+/ : /[\n,]+/).map((s) => s.trim()).filter(Boolean)

/**
 * A list of short values (domains, addresses, header names) shown as chips. What is being
 * typed already counts, so a form can be saved without pressing Enter first. Pasting a list
 * separated by commas, spaces or lines adds every value.
 */
export function TagInput({ id, value, onChange, normalize, placeholder, mono = true, render, disabled, ...aria }: {
  id?: string; value: string[] | undefined; onChange: (v: string[]) => void; placeholder?: string; mono?: boolean; disabled?: boolean
  normalize?: (v: string) => string
  render?: (v: string) => ReactNode; 'aria-invalid'?: boolean; 'aria-describedby'?: string
}) {
  const [done, setDone] = useState<string[]>(value ?? [])
  const [text, setText] = useState('')
  const sent = useRef<string[] | undefined>(value)
  const input = useRef<HTMLInputElement>(null)
  // A value set from outside (a form that was loaded or reset) replaces what is shown.
  useEffect(() => {
    if (value === sent.current || (value ?? []).join('\n') === (sent.current ?? []).join('\n')) return
    sent.current = value
    setDone(value ?? [])
    setText('')
  }, [value])
  // Keep the active input verbatim. The controlled value and completed chips
  // must agree even when a partial hostname ends in a dot or contains capitals.
  const parse = (raw: string) => {
    const parts = splitValues(raw, true)
    return normalize ? [...new Set(parts.map(normalize).filter(Boolean))] : parts
  }
  const emit = (chips: string[], typing: string) => {
    const next = [...chips, ...parse(typing).filter((v) => !chips.includes(v))]
    sent.current = next
    onChange(next)
  }
  const commit = (typing = text) => {
    const add = parse(typing).filter((v) => !done.includes(v))
    const next = [...done, ...add.filter((v, i) => add.indexOf(v) === i)]
    setDone(next)
    setText('')
    emit(next, '')
  }
  const remove = (i: number) => {
    const next = done.filter((_, j) => j !== i)
    setDone(next)
    emit(next, text)
    input.current?.focus()
  }
  return (
    <div
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          e.preventDefault()
          input.current?.focus()
        }
      }}
      className={cls(
        'flex min-h-9 w-full cursor-text flex-wrap items-center gap-1.5 rounded-input border border-line bg-bg px-1.5 py-1 transition-[border-color,box-shadow] duration-150 hover:border-muted/50',
        'focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/25 has-[[aria-invalid=true]]:border-bad',
        disabled && 'opacity-60',
      )}
    >
      {done.map((v, i) => (
        <span key={v} className={cls('inline-flex h-6 max-w-full items-center gap-1 rounded-md border border-line bg-raised pr-0.5 pl-2 text-[12.5px]', mono && 'font-mono')}>
          <span className="truncate">{render ? render(v) : v}</span>
          <button type="button" disabled={disabled} aria-label={`Remove ${v}`} onClick={() => remove(i)} className="flex h-5 w-5 shrink-0 items-center justify-center rounded text-muted hover:bg-bad/15 hover:text-bad">
            <X size={12} aria-hidden />
          </button>
        </span>
      ))}
      <input
        ref={input}
        id={id}
        value={text}
        disabled={disabled}
        placeholder={done.length ? '' : placeholder}
        autoComplete="off"
        autoCapitalize="off"
        spellCheck={false}
        onChange={(e) => {
          const t = e.target.value
          // A separator (typed, or inside pasted text) ends a value.
          if (/[,\n]/.test(t) || (/\s$/.test(t) && t.trim()) || /\s/.test(t.trim())) return commit(t)
          setText(t)
          emit(done, t)
        }}
        onPaste={(e) => {
          // A text box drops line breaks, so a pasted list is read from the clipboard itself.
          const pasted = e.clipboardData.getData('text')
          if (/[\s,]/.test(pasted.trim())) {
            e.preventDefault()
            commit(text + ' ' + pasted)
          }
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && text.trim()) (e.preventDefault(), commit())
          else if (e.key === 'Backspace' && !text && done.length) remove(done.length - 1)
        }}
        onBlur={() => text.trim() && commit()}
        className={cls('h-6 min-w-28 flex-1 bg-transparent px-1 text-ink placeholder:text-muted/70 focus:outline-none', mono && 'font-mono text-[13px]')}
        {...aria}
      />
    </div>
  )
}

// ---- countries ----

// The flags come as one separate file that is fetched the first time a flag is shown.
let flags: Record<string, string> | null = null
let loading: Promise<void> | null = null
const waiting = new Set<() => void>()
function loadFlags() {
  loading ??= import('country-flag-icons/string/3x2').then((m) => {
    flags = m as unknown as Record<string, string>
    waiting.forEach((f) => f())
    waiting.clear()
  })
  return loading
}

const srcs = new Map<string, string>()
function flagSrc(cc: string, svg: string) {
  let v = srcs.get(cc)
  if (!v) srcs.set(cc, (v = `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`))
  return v
}

/**
 * The flag of a country, by its two-letter code. It is decoration next to the name or code,
 * never the only sign: an unknown or missing code shows a plain globe.
 */
export function Flag({ code, size = 18 }: { code: string | undefined; size?: number }) {
  const cc = (code ?? '').toUpperCase()
  const [, bump] = useState(0)
  useEffect(() => {
    if (flags || !/^[A-Z]{2}$/.test(cc)) return
    const again = () => bump((n) => n + 1)
    waiting.add(again)
    loadFlags()
    return () => {
      waiting.delete(again)
    }
  }, [cc])
  const h = Math.round((size * 2) / 3)
  const svg = /^[A-Z]{2}$/.test(cc) ? flags?.[cc] : undefined
  if (!svg) {
    return (
      <span aria-hidden className="inline-flex shrink-0 items-center justify-center rounded-[3px] bg-raised text-muted" style={{ width: size, height: h }}>
        {flags || !/^[A-Z]{2}$/.test(cc) ? <Globe2 size={Math.max(9, h - 2)} /> : null}
      </span>
    )
  }
  return <img aria-hidden alt="" src={flagSrc(cc, svg)} width={size} height={h} className="inline-block shrink-0 rounded-[3px] object-cover shadow-[0_0_0_1px_rgb(127_140_170/0.28)]" style={{ width: size, height: h }} />
}

/** A country as people read it: flag, then the name, or the code where room is short. */
export function Country({ code, short, className }: { code: string | undefined; short?: boolean; className?: string }) {
  const cc = (code ?? '').toUpperCase()
  if (!cc) {
    return (
      <span className={cls('inline-flex items-center gap-1.5 text-muted', className)} title="The address is private, or not in the country database">
        <Flag code="" />
        {short ? '—' : 'Unknown'}
      </span>
    )
  }
  const name = countryName(cc)
  return (
    <span className={cls('inline-flex min-w-0 items-center gap-1.5', className)} title={short ? `${name} (by IP address)` : `${cc} (by IP address)`}>
      <Flag code={cc} />
      <span className={cls('truncate', short && 'font-mono text-[12px] text-muted')}>{short ? cc : name}</span>
    </span>
  )
}

// Every country code the browser can name, sorted by name.
export const allCountries = (() => {
  let list: { code: string; name: string }[] | null = null
  return () => {
    if (list) return list
    const out: { code: string; name: string }[] = []
    for (let a = 65; a <= 90; a++) {
      for (let b = 65; b <= 90; b++) {
        const code = String.fromCharCode(a, b)
        const name = countryName(code)
        // Codes that are not assigned come back unchanged.
        if (name && name !== code && !/^(Unknown|EU|EZ|UN|XA|XB|ZZ)/.test(name) && !['EU', 'EZ', 'UN', 'XA', 'XB', 'ZZ', 'QO'].includes(code)) out.push({ code, name })
      }
    }
    list = out.sort((x, y) => x.name.localeCompare(y.name))
    return list
  }
})()

/** Choose countries by name, with their flags. The value is the list of two-letter codes. */
export function CountryPicker({ id, value, onChange, ...aria }: { id?: string; value: string[] | undefined; onChange: (v: string[]) => void; 'aria-invalid'?: boolean; 'aria-describedby'?: string }) {
  const own = useId()
  const pid = own + 'c'
  const box = useRef<HTMLDivElement>(null)
  const pop = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const [at, setAt] = useState<Place | null>(null)
  const [active, setActive] = useState(0)
  const chosen = (value ?? []).map((c) => c.toUpperCase())
  const found = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const all = allCountries()
    return needle ? all.filter((c) => c.name.toLowerCase().includes(needle) || c.code.toLowerCase() === needle) : all
  }, [q])
  const show = () => {
    if (!box.current || open) return
    setAt(place(box.current, 8, 280))
    try {
      pop.current?.showPopover()
    } catch {
      /* already open */
    }
  }
  const toggle = (code: string) => {
    onChange(chosen.includes(code) ? chosen.filter((c) => c !== code) : [...chosen, code])
    setQ('')
    input.current?.focus()
  }
  useEffect(() => {
    if (open) pop.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [active, open, found])
  return (
    <>
      <div
        ref={box}
        onMouseDown={(e) => {
          if (e.target === e.currentTarget) {
            e.preventDefault()
            input.current?.focus()
            show()
          }
        }}
        className="flex min-h-9 w-full cursor-text flex-wrap items-center gap-1.5 rounded-input border border-line bg-bg px-1.5 py-1 transition-[border-color,box-shadow] duration-150 hover:border-muted/50 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/25"
      >
        {chosen.map((c) => (
          <span key={c} className="inline-flex h-6 items-center gap-1.5 rounded-md border border-line bg-raised pr-0.5 pl-1.5 text-[12.5px]">
            <Flag code={c} size={16} />
            {countryName(c)}
            <button type="button" aria-label={`Remove ${countryName(c)}`} onClick={() => onChange(chosen.filter((x) => x !== c))} className="flex h-5 w-5 items-center justify-center rounded text-muted hover:bg-bad/15 hover:text-bad">
              <X size={12} aria-hidden />
            </button>
          </span>
        ))}
        <input
          ref={input}
          id={id}
          role="combobox"
          aria-expanded={open}
          aria-controls={pid}
          aria-autocomplete="list"
          aria-activedescendant={open && found[active] ? pid + found[active].code : undefined}
          value={q}
          placeholder={chosen.length ? 'Add a country' : 'Search for a country'}
          autoComplete="off"
          onFocus={show}
          onClick={show}
          onChange={(e) => (setQ(e.target.value), setActive(0), show())}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') (e.preventDefault(), show(), setActive(Math.min(active + 1, found.length - 1)))
            else if (e.key === 'ArrowUp') (e.preventDefault(), setActive(Math.max(active - 1, 0)))
            else if (e.key === 'Enter' && open && found[active]) (e.preventDefault(), toggle(found[active].code))
            else if (e.key === 'Backspace' && !q && chosen.length) onChange(chosen.slice(0, -1))
          }}
          className="h-6 min-w-36 flex-1 bg-transparent px-1 text-ink placeholder:text-muted/70 focus:outline-none"
          {...aria}
        />
      </div>
      <div
        ref={pop}
        id={pid}
        popover="manual"
        onToggle={(e) => setOpen((e as unknown as ToggleEvent).newState === 'open')}
        style={at ? { left: at.left, width: at.width, top: at.top ?? 'auto', bottom: at.bottom ?? 'auto', maxHeight: Math.min(300, at.maxHeight) } : undefined}
        className="w-pop m-0 flex-col overflow-hidden rounded-[12px] border border-line bg-surface p-0 text-ink shadow-pop [&:popover-open]:flex"
      >
        {open ? (
          <ul role="listbox" aria-label="Countries" aria-multiselectable className="min-h-0 flex-1 overflow-y-auto p-1">
            {found.length === 0 ? <li className="px-3 py-6 text-center text-muted">No country matches “{q}”.</li> : null}
            {found.map((c, i) => (
              <li
                key={c.code}
                id={pid + c.code}
                role="option"
                aria-selected={chosen.includes(c.code)}
                data-active={i === active}
                onMouseMove={() => i !== active && setActive(i)}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => toggle(c.code)}
                className={cls('flex h-9 items-center gap-2.5 rounded-lg px-2.5', i === active && 'bg-raised')}
              >
                <Flag code={c.code} />
                <span className="min-w-0 flex-1 truncate">{c.name}</span>
                <span className="font-mono text-[12px] text-muted">{c.code}</span>
                {chosen.includes(c.code) ? <Check size={15} className="shrink-0 text-primary-ink" aria-hidden /> : <span className="w-[15px]" />}
              </li>
            ))}
          </ul>
        ) : null}
      </div>
      <Outside on={open} refs={[box, pop]} onAway={() => { try { pop.current?.hidePopover() } catch { /* closed */ } }} />
    </>
  )
}

// Closes something when the person clicks elsewhere, presses Escape, or the page moves under it.
function Outside({ on, refs, onAway }: { on: boolean; refs: { current: HTMLElement | null }[]; onAway: () => void }) {
  useEffect(() => {
    if (!on) return
    const away = (e: Event) => {
      if (e instanceof KeyboardEvent) {
        if (e.key === 'Escape') (e.stopPropagation(), e.preventDefault(), onAway())
        else if (e.key === 'Tab') onAway()
        return
      }
      if (refs.some((r) => r.current?.contains(e.target as Node))) return
      onAway()
    }
    document.addEventListener('mousedown', away)
    document.addEventListener('keydown', away, true)
    window.addEventListener('resize', away)
    window.addEventListener('scroll', away, true)
    return () => {
      document.removeEventListener('mousedown', away)
      document.removeEventListener('keydown', away, true)
      window.removeEventListener('resize', away)
      window.removeEventListener('scroll', away, true)
    }
  }, [on]) // eslint-disable-line
  return null
}
