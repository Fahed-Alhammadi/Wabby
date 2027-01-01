import { gloss } from '../CategoryIcon'
import { useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import {
  ArchiveRestore, ArrowLeftRight, Ban, Bell, ClipboardList, CloudCog, CornerUpRight, Download, Eraser, FolderOpen, GitBranch, Globe, History, KeyRound, Layers,
  ListChecks, Lock, LogIn, Server, Settings2, ShieldCheck, SlidersHorizontal, UserRoundCheck, Users, Signpost,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, qs } from '../api'
import type { Tone } from '../CategoryIcon'
import { cls, download, fmtDay, toCSV, utc } from '../lib'
import { Button, Card, EmptyState, Load, PageHeader, SearchBox, Select } from '../ui'
import { Status } from '../status'

// ---- a timeline, grouped by day (also used by the configuration history and the notifications) ----

const clock = (t: string) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const dayKey = (t: string | number | Date) => new Date(t).toDateString()

/** Splits a list that is sorted by time into its days. */
export function byDay<T>(rows: T[], time: (row: T) => string): { key: string; when: string; rows: T[] }[] {
  const out: { key: string; when: string; rows: T[] }[] = []
  for (const r of rows) {
    const key = dayKey(time(r))
    if (out.at(-1)?.key === key) out.at(-1)!.rows.push(r)
    else out.push({ key, when: time(r), rows: [r] })
  }
  return out
}

/** One day of a timeline: its name, how much happened, and the rows. */
export function Day({ when, count, children }: { when: string; count?: string; children: ReactNode }) {
  const key = dayKey(when)
  const yesterday = new Date()
  yesterday.setDate(yesterday.getDate() - 1)
  const near = key === dayKey(new Date()) ? 'Today' : key === dayKey(yesterday) ? 'Yesterday' : ''
  const name = near || new Date(when).toLocaleDateString(undefined, { weekday: 'long' })
  return (
    <section className="mt-7 first:mt-0">
      <h2 className="mb-2.5 flex items-baseline gap-2.5 px-0.5 text-[16px] font-semibold">
        {name}
        <span className="text-[13px] font-normal text-muted">{fmtDay(when)}</span>
        {count ? <span className="ml-auto text-[13px] font-normal text-muted tnum">{count}</span> : null}
      </h2>
      <ol className="overflow-hidden rounded-card border border-line bg-surface py-1.5 shadow-card">{children}</ol>
    </section>
  )
}

/** One thing that happened: the time, an icon on the line, and what it was. */
export function Moment({ time, icon: Icon, tone, children, side, onClick, strong }: { time: string; icon: LucideIcon; tone: Tone; children: ReactNode; side?: ReactNode; onClick?: () => void; strong?: boolean }) {
  return (
    <li className={cls('group/m flex items-stretch gap-3.5 px-4 transition-colors duration-100 sm:gap-4 sm:px-5', onClick && 'cursor-pointer hover:bg-raised/50')} onClick={onClick ? (e) => !(e.target as HTMLElement).closest('button,a,[role=menu]') && onClick() : undefined}>
      <time dateTime={time} title={utc(time)} className="hidden w-[66px] shrink-0 pt-[19px] text-right text-[13px] leading-5 text-muted tnum sm:block">{clock(time)}</time>
      <span className="relative flex w-9 shrink-0 justify-center" aria-hidden>
        <span className="absolute inset-y-0 w-px bg-line group-first/m:top-6 group-last/m:bottom-auto group-last/m:h-6" />
        <span className={cls('relative mt-[11px] grid size-9 place-items-center rounded-[10px]', strong && 'w-gloss')} style={strong ? gloss(tone) : { color: `var(--tone-${tone}-ink)`, background: `color-mix(in srgb, var(--tone-${tone}-ink) 15%, var(--w-float))` }}>
          <Icon size={17} />
        </span>
      </span>
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-2 py-2.5">
        <div className="min-w-0 flex-1 basis-52">
          {children}
          <span className="text-[13px] text-muted tnum sm:hidden">{clock(time)}</span>
        </div>
        {side ? <div className="flex shrink-0 items-center gap-1.5">{side}</div> : null}
      </div>
    </li>
  )
}

type Entry = { id: number; time: string; actor: string; ip: string; action: string; objectKind: string; objectId: string; objectName: string; result: string; detail: string }
// Each area is a list of action groups, exactly as the server writes them (the part before the dot).
const areas = [
  ['', 'Everything'],
  ['auth', 'Sign-ins'],
  ['config,import', 'Publishing and import'],
  ['site,redirect,stream,cache', 'Websites, redirects, TCP / UDP'],
  ['pool', 'Upstreams'],
  ['certificate,dnsProvider', 'Certificates and DNS providers'],
  ['dns', 'DNS records'],
  ['profile,accessPolicy,ipRule,ban', 'Protection'],
  ['file,release,deploy', 'Files, versions and Git deploy'],
  ['backup', 'Backups'],
  ['user,token', 'Users and API tokens'],
  ['visitor', 'Visitors'],
  ['settings,channel', 'Settings and notifications'],
]

// What an entry is about, by the part of its action before the dot. The icons are those of the menu.
const looks: Record<string, [LucideIcon, Tone]> = {
  auth: [LogIn, 'cyan'], config: [History, 'indigo'], import: [History, 'indigo'], site: [Globe, 'cyan'], redirect: [CornerUpRight, 'amber'], stream: [ArrowLeftRight, 'purple'], cache: [Eraser, 'slate'],
  pool: [Server, 'purple'], certificate: [Lock, 'green'], dnsProvider: [CloudCog, 'green'], dns: [Signpost, 'purple'], profile: [SlidersHorizontal, 'red'], accessPolicy: [ShieldCheck, 'red'], ipRule: [Ban, 'red'], ban: [Ban, 'red'],
  iplist: [ListChecks, 'red'], file: [FolderOpen, 'teal'], release: [Layers, 'teal'], deploy: [GitBranch, 'teal'], backup: [ArchiveRestore, 'indigo'], user: [Users, 'purple'], token: [KeyRound, 'amber'],
  visitor: [UserRoundCheck, 'cyan'], settings: [Settings2, 'slate'], channel: [Bell, 'orange'],
}

// The same thing several times in a row (sign-ins, uploads) becomes one row that opens.
const same = (e: Entry) => [e.actor, e.ip, e.action, e.objectName, e.result, e.detail].join('\n')
function runs(rows: Entry[]): Entry[][] {
  const out: Entry[][] = []
  for (const e of rows) {
    const last = out.at(-1)
    if (last && same(last[0]) === same(e)) last.push(e)
    else out.push([e])
  }
  return out.flatMap((r) => (r.length > 2 ? [r] : r.map((e) => [e])))
}

export default function Audit() {
  const [f, setF] = useState({ q: '', actor: '', area: '' })
  const [page, setPage] = useState(0)
  const [open, setOpen] = useState<number[]>([])
  const size = 100
  const q = useQuery({ queryKey: ['audit', f, page], queryFn: () => get<{ items: Entry[]; total: number }>('/audit' + qs({ ...f, limit: size, offset: page * size })), placeholderData: (p) => p })
  const change = (p: Partial<typeof f>) => (setPage(0), setF({ ...f, ...p }))
  const pages = Math.max(1, Math.ceil((q.data?.total ?? 0) / size))
  const row = (e: Entry, more?: Entry[]) => {
    const [Icon, tone] = looks[e.action.split('.')[0]] ?? [ClipboardList, 'slate']
    const last = more?.at(-1)
    return (
      <Moment key={e.id} time={e.time} icon={Icon} tone={tone} side={
        <>
          {e.result === 'ok' || e.result === '' ? <span className="sr-only">Done</span> : <Status of="failed">{e.result === 'denied' ? 'Refused' : 'Failed'}</Status>}
          <span className="ml-2 hidden w-[136px] text-right font-mono text-[12px] text-muted lg:inline-block">{e.action}</span>
        </>
      }>
        <div className="[overflow-wrap:anywhere]">
          <span className="font-medium">{e.detail || e.action}</span>
          {e.objectName && e.objectName !== e.actor && !e.detail.includes(e.objectName) ? <span className="text-muted"> · {e.objectName}</span> : null}
        </div>
        <div className="flex flex-wrap items-center gap-x-2 text-[13px] text-muted">
          <span>
            {e.actor ? <button type="button" title="Filter by this user" className="font-medium text-ink/80 hover:text-primary-ink hover:underline" onClick={() => change({ actor: e.actor })}>{e.actor}</button> : e.ip ? null : 'system'}
            {e.ip ? <span className="font-data">{e.actor ? ' from ' : 'From '}{e.ip}</span> : null}
          </span>
          {more?.length && last ? <button type="button" className="font-medium text-primary-ink hover:underline" onClick={() => setOpen([...open, e.id])}>{more.length} more like this since {clock(last.time)}</button> : null}
        </div>
      </Moment>
    )
  }
  return (
    <>
      <PageHeader title="Audit log" description="Who changed what, and from where. Entries cannot be edited or deleted from the console; old ones are removed after the period under Settings, Retention." actions={<Button icon={Download} disabled={q.isPlaceholderData || !q.data?.items.length} onClick={() => download('wabby-audit.csv', toCSV([['time (UTC)', 'who', 'address', 'action', 'object', 'result', 'detail'], ...(q.data?.items ?? []).map((e) => [e.time, e.actor, e.ip, e.action, e.objectName || e.objectId, e.result, e.detail])]), 'text/csv')}>Export this page</Button>} />
      <div className="mb-6 flex flex-wrap items-center gap-2.5">
        <SearchBox value={f.q} onChange={(v) => change({ q: v })} placeholder="Search details or object names" className="w-full sm:w-80" />
        <SearchBox value={f.actor} onChange={(v) => change({ actor: v })} placeholder="Filter by username" className="w-full sm:w-52" />
        <Select small label="Area" value={f.area} onChange={(v) => change({ area: v })} options={areas.map(([value, label]) => ({ value, label }))} />
        {(f.actor || f.q || f.area) && <Button small variant="ghost" onClick={() => change({ q: '', actor: '', area: '' })}>Reset filters</Button>}
        <span className="ml-auto text-[13px] text-muted tnum" role="status">{q.data ? `${q.data.total.toLocaleString()} ${q.data.total === 1 ? 'entry' : 'entries'}` : ''}</span>
      </div>
      <Load q={q}>
        {(d) => d.items.length === 0 ? <Card><EmptyState icon={ClipboardList} title="No entries match" /></Card> : byDay(d.items, (e) => e.time).map((day) => (
          <Day key={day.key} when={day.when}>
            {runs(day.rows).flatMap((r) => (r.length > 1 && !open.includes(r[0].id) ? [row(r[0], r.slice(1))] : r.map((e) => row(e))))}
          </Day>
        ))}
      </Load>
      {pages > 1 ? (
        <div className="mt-5 flex items-center justify-end gap-2 text-[13px]">
          <span className="mr-1 text-muted tnum">Page {page + 1} of {pages}</span>
          <Button small disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</Button>
          <Button small disabled={page >= pages - 1} onClick={() => setPage(page + 1)}>Next</Button>
        </div>
      ) : null}
    </>
  )
}
