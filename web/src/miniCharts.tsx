import { useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { cls, fmtNum } from './lib'

// Small charts drawn directly. They live apart from charts.tsx, so a page that needs only these does not load the chart library.

// One colour means one thing on every chart: blue is traffic, red is blocked, amber is trouble.
export const hues = { primary: '#528afa', accent: '#239fae', ok: '#23a479', warn: '#d79229', bad: '#e45b64', violet: '#a78bfa', muted: '#858994' } as const
export type Hue = keyof typeof hues

/** A full circle is all of it: how much of a whole is in order. Decoration, the figure stands beside it. */
export function Ring({ part, color = 'ok', size = 44 }: { part: number; color?: Hue; size?: number }) {
  const len = 2 * Math.PI * 19
  return (
    <svg aria-hidden viewBox="0 0 44 44" width={size} height={size} className="w-ring block -rotate-90">
      <circle cx="22" cy="22" r="19" />
      {part > 0 ? <circle cx="22" cy="22" r="19" style={{ stroke: hues[color] }} strokeDasharray={`${Math.min(1, part) * len} ${len}`} /> : null}
    </svg>
  )
}

type Part = { name: string; value: number; color: Hue }

/** A ring of shares with the total in the middle and the parts listed next to it. */
export function Donut({ parts, size = 148, center, label = 'Total', format = fmtNum, legend = true }: { parts: Part[]; size?: number; center?: string; label?: string; format?: (n: number) => string; legend?: boolean }) {
  const total = parts.reduce((a, x) => a + x.value, 0)
  const r = 42
  const len = 2 * Math.PI * r
  const live = parts.filter((x) => x.value > 0)
  // A small gap between the parts, left out when there is only one.
  const gap = live.length > 1 ? 2.2 : 0
  let at = 0
  return (
    <figure className="m-0 flex flex-wrap items-center gap-x-6 gap-y-4">
      <div className="relative shrink-0" style={{ width: size, height: size }}>
        <svg viewBox="0 0 100 100" width={size} height={size} aria-hidden className="-rotate-90">
          <circle cx="50" cy="50" r={r} fill="none" stroke="var(--w-raised)" strokeWidth="11" />
          {live.map((x) => {
            const share = (x.value / total) * len
            const dash = Math.max(0.5, share - gap)
            const el = <circle key={x.name} cx="50" cy="50" r={r} fill="none" stroke={hues[x.color]} strokeWidth="11" strokeLinecap="butt" strokeDasharray={`${dash} ${len - dash}`} strokeDashoffset={-at} />
            at += share
            return el
          })}
        </svg>
        <div className="absolute inset-0 flex flex-col items-center justify-center text-center">
          <span className="display text-[22px] leading-6 font-semibold tnum">{center ?? format(total)}</span>
          <span className="text-[12px] text-muted">{label}</span>
        </div>
      </div>
      {legend ? (
        <ul className="min-w-52 flex-1 space-y-2">
          {parts.map((x) => (
            <li key={x.name} className="flex items-center gap-2.5">
              <span className="h-2.5 w-2.5 shrink-0 rounded-[3px]" style={{ background: hues[x.color] }} aria-hidden />
              <span className="min-w-0 flex-1 truncate" title={x.name}>{x.name}</span>
              <span className="tnum font-medium">{format(x.value)}</span>
              <span className="w-10 text-right text-[12px] text-muted tnum">{total ? `${Math.round((x.value / total) * 100)}%` : '—'}</span>
            </li>
          ))}
        </ul>
      ) : null}
      <figcaption className="sr-only">{parts.map((x) => `${x.name}: ${x.value}`).join(', ')}</figcaption>
    </figure>
  )
}

/** The shape of a figure over time, small enough to sit inside a tile. Decoration: no axes. */
export function Sparkline({ values, color = 'primary', width = 96, height = 32, className, fluid }: { values: number[]; color?: Hue; width?: number; height?: number; className?: string; fluid?: boolean }) {
  const max = Math.max(...values, 0)
  if (values.length < 2 || max <= 0) return <span aria-hidden className={cls('block', className)} style={{ width: fluid ? '100%' : width, height }} />
  const step = width / (values.length - 1)
  const y = (v: number) => height - 2 - (v / max) * (height - 5)
  const pts = values.map((v, i) => `${(i * step).toFixed(1)},${y(v).toFixed(1)}`)
  const id = 'sp' + color
  return (
    <svg aria-hidden viewBox={`0 0 ${width} ${height}`} width={fluid ? '100%' : width} height={height} className={cls('block overflow-visible', className)} preserveAspectRatio="none">
      <defs>
        <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={hues[color]} stopOpacity="0.35" />
          <stop offset="1" stopColor={hues[color]} stopOpacity="0" />
        </linearGradient>
      </defs>
      <path d={`M0,${height} L${pts.join(' L')} L${width},${height} Z`} fill={`url(#${id})`} />
      <polyline points={pts.join(' ')} fill="none" stroke={hues[color]} strokeWidth="1.75" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

/** One bar split into shares, for a quick read of a mix (status classes, sources). */
export function ShareBar({ parts, format = fmtNum }: { parts: Part[]; format?: (n: number) => string }) {
  const total = parts.reduce((a, x) => a + x.value, 0)
  return (
    <figure className="m-0">
      <div className="flex h-2.5 gap-0.5 overflow-hidden rounded-full bg-raised" aria-hidden>
        {total > 0 ? parts.filter((x) => x.value > 0).map((x) => <div key={x.name} style={{ width: `${(x.value / total) * 100}%`, background: hues[x.color] }} className="h-full min-w-1 first:rounded-l-full last:rounded-r-full" />) : null}
      </div>
      <ul className="mt-3 grid grid-cols-2 gap-x-5 gap-y-2 sm:grid-cols-4">
        {parts.map((x) => (
          <li key={x.name} className="min-w-0">
            <div className="flex items-center gap-1.5 text-[12px] text-muted">
              <span className="h-2 w-2 shrink-0 rounded-[2px]" style={{ background: hues[x.color] }} aria-hidden />
              <span className="truncate">{x.name}</span>
            </div>
            <div className="mt-0.5 font-semibold tnum">
              {format(x.value)} <span className="text-[12px] font-normal text-muted">{total ? `${Math.round((x.value / total) * 100)}%` : ''}</span>
            </div>
          </li>
        ))}
      </ul>
    </figure>
  )
}

export type RankItem = { key: string; count: number; label: ReactNode; sub?: ReactNode; lead?: ReactNode; to?: string; title?: string }

/** A "top" list. The share is drawn behind the row, so the name and its figure stay on one line. */
export function Ranking({ items, total, shown = 6, color = 'primary', format = fmtNum, empty = 'No data in this period.' }: { items: RankItem[]; total?: number; shown?: number; color?: Hue; format?: (n: number) => string; empty?: string }) {
  const [all, setAll] = useState(false)
  if (!items.length) return <p className="py-6 text-center text-muted">{empty}</p>
  const max = Math.max(...items.map((i) => i.count), 1)
  const row = 'flex items-center gap-3 rounded-input pr-1.5'
  return (
    <>
      <ul className="-mx-1 space-y-1">
        {(all ? items : items.slice(0, shown)).map((it) => {
          const inner = (
            <>
              <span className="relative flex min-h-9 min-w-0 flex-1 items-center gap-2.5 px-2.5 py-1.5">
                <span aria-hidden className="absolute inset-y-0 left-0 rounded-input" style={{ width: `${Math.max(1.5, (it.count / max) * 100)}%`, background: `color-mix(in srgb, ${hues[color]} 15%, transparent)` }} />
                {it.lead ? <span className="relative flex shrink-0">{it.lead}</span> : null}
                <span className="relative min-w-0 flex-1" title={it.title ?? it.key}>
                  <span className="block truncate font-medium">{it.label}</span>
                  {it.sub ? <span className="block truncate text-[12px] leading-4 text-muted">{it.sub}</span> : null}
                </span>
              </span>
              <span className="min-w-8 text-right font-medium tnum">{format(it.count)}</span>
              {total ? <span className="w-9 shrink-0 text-right text-[12.5px] text-muted tnum">{Math.round((it.count / total) * 100)}%</span> : null}
            </>
          )
          return <li key={it.key}>{it.to ? <Link to={it.to} className={cls(row, 'transition-colors duration-150 hover:bg-raised')}>{inner}</Link> : <div className={row}>{inner}</div>}</li>
        })}
      </ul>
      {items.length > shown ? <button type="button" aria-expanded={all} onClick={() => setAll(!all)} className="mt-2.5 rounded px-1.5 text-[13px] font-medium text-primary-ink hover:underline">{all ? 'Show fewer' : `Show all ${items.length}`}</button> : null}
    </>
  )
}
