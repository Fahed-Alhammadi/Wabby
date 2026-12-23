import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import * as echarts from 'echarts/core'
import { BarChart, LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { EChartsCoreOption } from 'echarts/core'
import { cls, fmtBytes, fmtCompact, fmtMs, fmtNum } from './lib'

echarts.use([LineChart, BarChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])

function css(name: string) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

// One colour means one thing on every chart: blue is traffic, red is blocked, amber is trouble.
export const hues = { primary: '#528afa', accent: '#239fae', ok: '#23a479', warn: '#d79229', bad: '#e45b64', violet: '#a78bfa', muted: '#858994' } as const
export type Hue = keyof typeof hues

export function palette() {
  return { ...hues, ink: css('--w-ink'), muted: css('--w-muted'), line: css('--w-line'), surface: css('--w-surface'), raised: css('--w-raised') }
}
type Pal = ReturnType<typeof palette>

type Key = { name: string; color: string }

/** A chart always comes with a text summary for people who cannot read it. */
export function Chart({ option, height = 240, summary, empty }: { option: (p: Pal) => EChartsCoreOption; height?: number; summary: string; empty?: string | false }) {
  const ref = useRef<HTMLDivElement>(null)
  const chart = useRef<echarts.ECharts | null>(null)
  const [keys, setKeys] = useState<Key[]>([])
  const [off, setOff] = useState<string[]>([])
  const offRef = useRef(off)
  offRef.current = off
  useEffect(() => {
    if (!ref.current) return
    const c = echarts.init(ref.current)
    chart.current = c
    const ro = new ResizeObserver(() => c.resize())
    ro.observe(ref.current)
    return () => {
      ro.disconnect()
      c.dispose()
      chart.current = null
    }
  }, [])
  useEffect(() => {
    // The charts use the typeface of the page, also after the look changes or the font arrives late.
    const draw = () => {
      const o = option(palette()) as { series?: { name?: string; itemStyle?: { color?: string } }[] }
      const names = (o.series ?? []).filter((s) => s.name).map((s) => ({ name: s.name!, color: s.itemStyle?.color ?? hues.muted }))
      setKeys((old) => (JSON.stringify(old) === JSON.stringify(names) ? old : names))
      // The legend is drawn by the page below the plot (see Legend), where it can wrap without
      // covering the time labels. ECharts only keeps which series are switched off.
      chart.current?.setOption({ textStyle: { fontFamily: getComputedStyle(document.body).fontFamily }, ...o, legend: { show: false, selected: Object.fromEntries(offRef.current.map((n) => [n, false])) } }, true)
    }
    draw()
    const mo = new MutationObserver(draw)
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
    document.fonts?.addEventListener('loadingdone', draw)
    return () => {
      mo.disconnect()
      document.fonts?.removeEventListener('loadingdone', draw)
    }
  }, [option])
  const toggle = (name: string) => {
    chart.current?.dispatchAction({ type: 'legendToggleSelect', name })
    setOff((o) => (o.includes(name) ? o.filter((n) => n !== name) : [...o, name]))
  }
  return (
    <figure className="relative m-0">
      <div className="relative">
        <div ref={ref} style={{ height }} aria-hidden className={empty ? 'opacity-40' : undefined} />
        {empty ? <p className="pointer-events-none absolute inset-0 flex items-center justify-center text-[13px] text-muted">{empty}</p> : null}
      </div>
      {keys.length ? (
        <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1" aria-label="Lines of this chart">
          {keys.map((k) => {
            const on = !off.includes(k.name)
            return (
              <li key={k.name}>
                <button type="button" aria-pressed={on} title={on ? `Hide ${k.name}` : `Show ${k.name}`} onClick={() => toggle(k.name)} className={cls('inline-flex min-h-6 items-center gap-1.5 rounded text-[12.5px] text-muted hover:text-ink', !on && 'line-through opacity-50')}>
                  <span aria-hidden className="h-[9px] w-[9px] rounded-[3px]" style={{ background: on ? k.color : 'var(--w-line)' }} />
                  {k.name}
                </button>
              </li>
            )
          })}
        </ul>
      ) : null}
      <figcaption className="sr-only">{summary}</figcaption>
    </figure>
  )
}

type Point = { ts: number; [k: string]: number }

function timeLabel(ts: number, step: number) {
  const d = new Date(ts * 1000)
  if (step >= 86400) return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
  if (step >= 3600) return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit' })
  return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
}

const esc = (s: unknown) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]!)

// The box that follows the pointer: the time, then one line per series with its colour and value.
function tooltip(p: Pal, fmt: (n: number) => string, total?: string) {
  return {
    trigger: 'axis',
    confine: true, // stays inside the chart, so its time is never cut off at the edge of a phone
    // Beside the pointer, on the side with room, and never down on the times of the axis.
    position: (pt: number[], _p: unknown, _el: unknown, _r: unknown, size: { contentSize: number[]; viewSize: number[] }) => {
      const [w, h] = size.contentSize
      const [vw, vh] = size.viewSize
      const x = pt[0] + 14 + w <= vw ? pt[0] + 14 : pt[0] - 14 - w
      return [Math.max(4, Math.min(x, vw - w - 4)), Math.max(4, Math.min(pt[1] - h / 2, vh - h - 34))]
    },
    backgroundColor: p.surface,
    borderColor: p.line,
    borderWidth: 1,
    padding: [10, 12],
    extraCssText: 'border-radius:12px;box-shadow:0 18px 48px -12px rgb(4 8 18 / 0.45);',
    textStyle: { color: p.ink, fontSize: 12.5, fontFamily: getComputedStyle(document.body).fontFamily },
    axisPointer: { type: 'line', lineStyle: { color: p.muted, opacity: 0.5, type: 'dashed' } },
    formatter: (items: any) => {
      const rows = (Array.isArray(items) ? items : [items]) as { axisValueLabel: string; seriesName: string; value: number; color: any }[]
      const colour = (c: any) => (typeof c === 'string' ? c : c?.colorStops?.[0]?.color ?? p.muted)
      const line = (name: string, value: string, dot?: string) =>
        `<div style="display:flex;align-items:center;gap:8px;margin-top:4px">${dot ? `<span style="width:8px;height:8px;border-radius:3px;background:${dot}"></span>` : '<span style="width:8px"></span>'}<span style="color:${p.muted};flex:1;padding-right:18px">${esc(name)}</span><b style="font-weight:600;font-variant-numeric:tabular-nums">${esc(value)}</b></div>`
      const sum = rows.reduce((a, r) => a + (Number(r.value) || 0), 0)
      return `<div style="font-weight:600;margin-bottom:2px">${esc(rows[0]?.axisValueLabel ?? '')}</div>${rows.map((r) => line(r.seriesName, fmt(Number(r.value)), colour(r.color))).join('')}${total ? `<div style="border-top:1px solid ${p.line};margin-top:6px;padding-top:2px">${line(total, fmt(sum))}</div>` : ''}`
    },
  }
}

function base(p: Pal, series: Point[], step: number, fmt: (n: number) => string, total?: string): EChartsCoreOption {
  return {
    animationDuration: 350,
    animationDurationUpdate: 200,
    grid: { left: 4, right: 26, top: 12, bottom: 2, containLabel: true }, // room on the right for half of the last time
    tooltip: tooltip(p, fmt, total),
    xAxis: { type: 'category', data: series.map((s) => timeLabel(s.ts, step)), boundaryGap: false, axisLine: { show: false }, axisTick: { show: false }, axisLabel: { color: p.muted, fontSize: 12, hideOverlap: true, margin: 12, alignMinLabel: 'left', alignMaxLabel: 'right' } },
    yAxis: { type: 'value', minInterval: 1, splitNumber: 4, splitLine: { lineStyle: { color: p.line, type: [3, 4], opacity: 0.9 } }, axisLabel: { color: p.muted, fontSize: 12, formatter: (v: number) => fmt(v) } },
  }
}

// Bars stand between the ticks, so their first and last time are centred below them.
const bars = (x: unknown) => ({ ...(x as object), boundaryGap: true, axisLabel: { ...(x as { axisLabel: object }).axisLabel, alignMinLabel: 'center', alignMaxLabel: 'center' } })

// A line with a soft fill that fades out below it.
const area = (color: string, strong = false) => ({
  type: 'line', smooth: 0.3, smoothMonotone: 'x', showSymbol: false, symbol: 'circle', symbolSize: 7,
  lineStyle: { width: strong ? 2.5 : 2, color }, itemStyle: { color, borderColor: '#fff', borderWidth: 1.5 },
  emphasis: { focus: 'none', scale: 1.2 },
  areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [{ offset: 0, color: color + (strong ? '55' : '33') }, { offset: 1, color: color + '00' }]) },
})
const bar = (name: string, data: number[], color: string, last: boolean) => ({ name, type: 'bar', stack: 's', data, itemStyle: { color, borderRadius: last ? [3, 3, 0, 0] : 0 }, barMaxWidth: 16, barCategoryGap: '35%', emphasis: { focus: 'none' } })

const nothing = (series: Point[], keys: string[], text = 'Nothing in this period yet.') => (series.some((s) => keys.some((k) => s[k] > 0)) ? false : text)

export function TrafficChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const total = series.reduce((a, s) => a + s.requests, 0)
  const peak = series.reduce((a, s) => (s.requests > a.requests ? s : a), series[0] ?? { ts: 0, requests: 0 })
  const option = useMemo(() => (p: Pal) => ({
    ...base(p, series, step, fmtCompact),
    series: [
      { name: 'Requests', data: series.map((s) => s.requests), ...area(p.primary, true) },
      { name: 'Blocked', data: series.map((s) => s.blocked), ...area(p.bad) },
      { name: 'Server errors', data: series.map((s) => s.s5), ...area(p.warn) },
    ],
  }), [series, step])
  return <Chart height={height} empty={nothing(series, ['requests'], 'No requests in this period yet.')} summary={`Requests over time: ${total} in total${peak?.requests ? `, busiest around ${timeLabel(peak.ts, step)} with ${peak.requests}` : ''}.`} option={option} />
}

export function BandwidthChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const out = series.reduce((a, s) => a + s.bytesOut, 0)
  const option = useMemo(() => (p: Pal) => ({
    ...base(p, series, step, fmtBytes),
    series: [
      { name: 'Sent', data: series.map((s) => s.bytesOut), ...area(p.accent, true) },
      { name: 'Received', data: series.map((s) => s.bytesIn), ...area(p.violet) },
    ],
  }), [series, step])
  return <Chart height={height} empty={nothing(series, ['bytesOut', 'bytesIn'])} summary={`Data sent to visitors over time: ${fmtBytes(out)} in total.`} option={option} />
}

export function LatencyChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const worst = Math.max(0, ...series.map((s) => s.p95Ms))
  const option = useMemo(() => (p: Pal) => ({ ...base(p, series, step, fmtMs), series: [{ name: '95% of requests faster than', data: series.map((s) => Math.round(s.p95Ms)), ...area(p.ok, true) }] }), [series, step])
  return <Chart height={height} empty={nothing(series, ['p95Ms'])} summary={`Response time (95th percentile) over time; the slowest interval was ${fmtMs(worst)}.`} option={option} />
}

export function StatusChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const option = useMemo(() => (p: Pal) => {
    const b = base(p, series, step, fmtCompact, 'All')
    const col = (name: string, key: string, color: string, last = false) => bar(name, series.map((s) => s[key]), color, last)
    return { ...b, xAxis: bars(b.xAxis), series: [col('2xx', 's2', p.ok), col('3xx', 's3', p.accent), col('4xx', 's4', p.warn), col('5xx', 's5', p.bad, true)] }
  }, [series, step])
  return <Chart height={height} empty={nothing(series, ['s2', 's3', 's4', 's5'])} summary="Responses per status class over time." option={option} />
}

export function SecurityChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const blocked = series.reduce((a, s) => a + s.blocked, 0)
  const detected = series.reduce((a, s) => a + s.detected, 0)
  const option = useMemo(() => (p: Pal) => {
    const b = base(p, series, step, fmtCompact, 'All')
    return { ...b, xAxis: bars(b.xAxis), series: [bar('Blocked', series.map((s) => s.blocked), p.bad, false), bar('Detected only', series.map((s) => s.detected), p.warn, true)] }
  }, [series, step])
  return <Chart height={height} empty={nothing(series, ['blocked', 'detected'], 'Nothing was blocked or flagged in this period.')} summary={`Security events over time: ${blocked} blocked, ${detected} detected only.`} option={option} />
}

// ---- drawn directly, without the chart library ----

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
