export function fmtBytes(n: number | undefined | null): string {
  if (!n || n < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}

export function fmtNum(n: number | undefined | null): string {
  return new Intl.NumberFormat().format(Math.round(n ?? 0))
}

export function fmtCompact(n: number | undefined | null): string {
  const v = n ?? 0
  if (v < 10000) return fmtNum(v)
  return new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 }).format(v)
}

export function fmtMs(n: number | undefined | null): string {
  const v = n ?? 0
  if (v <= 0) return '0 ms'
  if (v < 1) return '<1 ms'
  if (v < 1000) return `${Math.round(v)} ms`
  return `${(v / 1000).toFixed(v < 10000 ? 2 : 1)} s`
}

export function fmtPct(n: number | undefined | null, digits = 1): string {
  return `${(n ?? 0).toFixed(digits)}%`
}

function toDate(t: string | number | Date | undefined | null): Date | null {
  if (t === undefined || t === null || t === '') return null
  const d = typeof t === 'number' ? new Date(t * 1000) : new Date(t)
  return isNaN(d.getTime()) || d.getFullYear() < 1971 ? null : d
}

export function fmtDate(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  return d ? d.toLocaleString(undefined, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : '—'
}

export function fmtDay(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  return d ? d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' }) : '—'
}

export function fmtTime(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  return d ? d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '—'
}

/** UTC form, shown as a tooltip next to local times. */
export function utc(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  return d ? d.toISOString().replace('T', ' ').replace(/\.\d+Z$/, ' UTC') : ''
}

export function ago(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  if (!d) return 'never'
  const s = Math.round((Date.now() - d.getTime()) / 1000)
  if (s < 0) return until(d)
  if (s < 45) return 'just now'
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  if (s < 86400) return `${Math.round(s / 3600)} h ago`
  const days = Math.round(s / 86400)
  if (s < 86400 * 60) return days === 1 ? '1 day ago' : `${days} days ago`
  return fmtDay(d)
}

export function until(t: string | number | Date | undefined | null): string {
  const d = toDate(t)
  if (!d) return '—'
  const s = Math.round((d.getTime() - Date.now()) / 1000)
  if (s <= 0) return 'now'
  if (s < 3600) return `in ${Math.max(1, Math.round(s / 60))} min`
  if (s < 86400) return `in ${Math.round(s / 3600)} h`
  return `in ${Math.round(s / 86400)} days`
}

export function duration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds))
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d > 0) return `${d} d ${h} h`
  if (h > 0) return `${h} h ${m} min`
  return `${m} min`
}

export function cls(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(' ')
}

export function download(name: string, content: string | Blob, type = 'text/plain') {
  const blob = content instanceof Blob ? content : new Blob([content], { type })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(a.href), 2000)
}

export function toCSV(rows: (string | number)[][]): string {
  return rows.map((r) => r.map((c) => (/[",\n]/.test(String(c)) ? `"${String(c).replace(/"/g, '""')}"` : String(c))).join(',')).join('\n')
}

export function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v))
}

export function splitList(s: string): string[] {
  return s.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean)
}

export const roleRank: Record<string, number> = { viewer: 1, operator: 2, admin: 3 }

export const countryName = (() => {
  let dn: Intl.DisplayNames | null = null
  try {
    dn = new Intl.DisplayNames(undefined, { type: 'region' })
  } catch {
    dn = null
  }
  return (code: string) => {
    try {
      return dn?.of(code.toUpperCase()) ?? code
    } catch {
      return code
    }
  }
})()

export const eventTypeLabel: Record<string, string> = {
  waf: 'Firewall rule', ratelimit: 'Rate limit', bot: 'Bot rule', ip: 'IP rule', geo: 'Country rule', auth: 'Sign-in protection', hook: 'Deploy webhook', rule: 'Custom rule',
  ban: 'Automatic ban', upstream: 'Upstream', certificate: 'Certificate', config: 'Configuration', listener: 'Listener',
}

/** Whether others on the network can read what this page sends. Not on this computer itself, where a tunnel ends too. */
export const plainPage = () => window.location.protocol === 'http:' && !/^(localhost|.+\.localhost|127\.[\d.]+|\[::1\])$/.test(window.location.hostname)

// The address of a website as a visitor types it. The port is left out when it is the usual one.
export function siteAddress(domain: string, https: boolean, ports?: { publicHttpPort?: number; publicHttpsPort?: number }): string {
  const port = https ? ports?.publicHttpsPort ?? 443 : ports?.publicHttpPort ?? 80
  const usual = https ? 443 : 80
  return `${https ? 'https' : 'http'}://${domain.replace('*.', 'www.')}${port === usual ? '' : ':' + port}/`
}
