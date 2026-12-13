import { useEffect, useRef } from 'react'
import * as echarts from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { EChartsCoreOption } from 'echarts/core'
import { fmtBytes, fmtCompact, fmtMs } from './lib'

echarts.use([LineChart, BarChart, PieChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])

function css(name: string) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

export function palette() {
  return { ink: css('--w-ink'), muted: css('--w-muted'), line: css('--w-line'), surface: css('--w-surface'), primary: '#3b82f6', accent: '#38bdf8', ok: '#22c55e', warn: '#f59e0b', bad: '#ef4444', violet: '#a78bfa' }
}

/** A chart always comes with a text summary for people who cannot read it. */
export function Chart({ option, height = 240, summary }: { option: (p: ReturnType<typeof palette>) => EChartsCoreOption; height?: number; summary: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const chart = useRef<echarts.ECharts | null>(null)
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
    // The charts use the typeface of the page.
    const draw = () => chart.current?.setOption({ textStyle: { fontFamily: getComputedStyle(document.body).fontFamily }, ...option(palette()) }, true)
    draw()
    const mo = new MutationObserver(draw)
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
    return () => mo.disconnect()
  }, [option])
  return (
    <figure className="m-0">
      <div ref={ref} style={{ height }} aria-hidden />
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

function base(p: ReturnType<typeof palette>, series: Point[], step: number, fmt: (n: number) => string): EChartsCoreOption {
  return {
    animation: false,
    grid: { left: 8, right: 12, top: 28, bottom: 4, containLabel: true },
    tooltip: { trigger: 'axis', backgroundColor: p.surface, borderColor: p.line, textStyle: { color: p.ink, fontSize: 12 }, valueFormatter: (v: unknown) => fmt(Number(v)) },
    legend: { top: 0, right: 0, textStyle: { color: p.muted, fontSize: 12 }, icon: 'roundRect', itemWidth: 10, itemHeight: 10 },
    xAxis: { type: 'category', data: series.map((s) => timeLabel(s.ts, step)), boundaryGap: false, axisLine: { lineStyle: { color: p.line } }, axisTick: { show: false }, axisLabel: { color: p.muted, fontSize: 11, hideOverlap: true } },
    yAxis: { type: 'value', minInterval: 1, splitLine: { lineStyle: { color: p.line, opacity: 0.6 } }, axisLabel: { color: p.muted, fontSize: 11, formatter: (v: number) => fmt(v) } },
  }
}

const area = (color: string) => ({ type: 'line', smooth: 0.25, showSymbol: false, lineStyle: { width: 2, color }, itemStyle: { color }, areaStyle: { color, opacity: 0.12 } })

export function TrafficChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const total = series.reduce((a, s) => a + s.requests, 0)
  const peak = series.reduce((a, s) => (s.requests > a.requests ? s : a), series[0] ?? { ts: 0, requests: 0 })
  return (
    <Chart
      height={height}
      summary={`Requests over time: ${total} in total${peak?.requests ? `, busiest around ${timeLabel(peak.ts, step)} with ${peak.requests}` : ''}.`}
      option={(p) => ({
        ...base(p, series, step, fmtCompact),
        series: [
          { name: 'Requests', data: series.map((s) => s.requests), ...area(p.primary) },
          { name: 'Blocked', data: series.map((s) => s.blocked), ...area(p.bad) },
          { name: 'Server errors', data: series.map((s) => s.s5), ...area(p.warn) },
        ],
      })}
    />
  )
}

export function BandwidthChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const out = series.reduce((a, s) => a + s.bytesOut, 0)
  return (
    <Chart
      height={height}
      summary={`Data sent to visitors over time: ${fmtBytes(out)} in total.`}
      option={(p) => ({
        ...base(p, series, step, fmtBytes),
        series: [
          { name: 'Sent', data: series.map((s) => s.bytesOut), ...area(p.accent) },
          { name: 'Received', data: series.map((s) => s.bytesIn), ...area(p.violet) },
        ],
      })}
    />
  )
}

export function LatencyChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const worst = Math.max(0, ...series.map((s) => s.p95Ms))
  return (
    <Chart
      height={height}
      summary={`Response time (95th percentile) over time; the slowest interval was ${fmtMs(worst)}.`}
      option={(p) => ({ ...base(p, series, step, fmtMs), series: [{ name: '95% of requests faster than', data: series.map((s) => Math.round(s.p95Ms)), ...area(p.ok) }] })}
    />
  )
}

export function StatusChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  return (
    <Chart
      height={height}
      summary="Responses per status class over time."
      option={(p) => {
        const bar = (name: string, key: string, color: string) => ({ name, type: 'bar', stack: 's', data: series.map((s) => s[key]), itemStyle: { color }, barMaxWidth: 18 })
        return { ...base(p, series, step, fmtCompact), xAxis: { ...(base(p, series, step, fmtCompact).xAxis as object), boundaryGap: true }, series: [bar('2xx', 's2', p.ok), bar('3xx', 's3', p.accent), bar('4xx', 's4', p.warn), bar('5xx', 's5', p.bad)] }
      }}
    />
  )
}

export function SecurityChart({ series, step, height }: { series: Point[]; step: number; height?: number }) {
  const blocked = series.reduce((a, s) => a + s.blocked, 0)
  const detected = series.reduce((a, s) => a + s.detected, 0)
  return (
    <Chart
      height={height}
      summary={`Security events over time: ${blocked} blocked, ${detected} detected only.`}
      option={(p) => {
        const b = base(p, series, step, fmtCompact)
        const bar = (name: string, key: string, color: string) => ({ name, type: 'bar', stack: 's', data: series.map((s) => s[key]), itemStyle: { color }, barMaxWidth: 18 })
        return { ...b, xAxis: { ...(b.xAxis as object), boundaryGap: true }, series: [bar('Blocked', 'blocked', p.bad), bar('Detected only', 'detected', p.warn)] }
      }}
    />
  )
}

export function Donut({ parts, height = 180, center }: { parts: { name: string; value: number; color: 'ok' | 'warn' | 'bad' | 'primary' | 'accent' | 'violet' }[]; height?: number; center?: string }) {
  const total = parts.reduce((a, x) => a + x.value, 0)
  return (
    <Chart
      height={height}
      summary={parts.map((x) => `${x.name}: ${x.value}`).join(', ')}
      option={(p) => ({
        animation: false,
        tooltip: { trigger: 'item', backgroundColor: p.surface, borderColor: p.line, textStyle: { color: p.ink, fontSize: 12 } },
        title: center ? { text: center, left: 'center', top: 'center', textStyle: { color: p.ink, fontSize: 18, fontWeight: 600 } } : undefined,
        series: [{
          type: 'pie', radius: ['62%', '88%'], label: { show: false }, emphasis: { scale: false },
          itemStyle: { borderColor: p.surface, borderWidth: 2 },
          data: total > 0 ? parts.filter((x) => x.value > 0).map((x) => ({ name: x.name, value: x.value, itemStyle: { color: p[x.color] } })) : [{ name: 'No data', value: 1, itemStyle: { color: p.line } }],
        }],
      })}
    />
  )
}
