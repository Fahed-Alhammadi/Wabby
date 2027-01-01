import { useState } from 'react'
import type { ReactNode } from 'react'
import { Check, Cloud, Columns2, Globe, House, List, Mail, Pencil, Plug, Plus, RefreshCw, Server, Settings2, Signpost, Trash2 } from 'lucide-react'
import type { DNSOverview, DNSPlace, DNSRecord } from '../api'
import { CategoryIcon } from '../CategoryIcon'
import { useAuth } from '../data'
import { ConnectDialog, DeleteRecord, RecordDialog, TypeBadge, bothPlaces, canProxy, leadsTo, places, recordText, ttlText, useDNS, useQuickChange, usualTarget, wildcardFor } from '../dnsrecords'
import type { RecordStart } from '../dnsrecords'
import { RequestPath } from '../flow'
import { cls } from '../lib'
import { Segmented } from '../pick'
import { Badge, Button, Card, IconButton, Load, PageHeader, SearchBox, Select, Tabs } from '../ui'

type View = 'name' | 'place'
type Show = '' | 'site' | 'missing' | 'one'
const viewKey = 'wabby.dns.view'
const storedView = (): View => { try { return localStorage.getItem(viewKey) === 'place' ? 'place' : 'name' } catch { return 'name' } }
const pageSize = 50

const domainOf = (name: string, zones: string[]) => zones.find((z) => name === z || name.endsWith('.' + z)) ?? name.replace(/^\*\./, '').split('.').slice(-2).join('.')

type Row = { name: string; kind?: string; home: DNSRecord[]; internet: DNSRecord[] }

export default function DNSRecords() {
  const { isAdmin } = useAuth()
  const q = useDNS()
  const [start, setStart] = useState<RecordStart | null>(null)
  const [remove, setRemove] = useState<DNSRecord | null>(null)
  const [connect, setConnect] = useState<DNSPlace | null>(null)
  const d = q.data
  const usable = !!d && bothPlaces.some((p) => d[p].connected)
  return (
    <>
      <PageHeader title="DNS records" description="Add and change the names of your home network and your domains. Changes work at once, without publishing. The records stay at UniFi and Cloudflare, which keep answering when Wabby is off."
        actions={isAdmin && usable ? <Button variant="primary" icon={Plus} onClick={() => setStart({})}>Add record</Button> : undefined} />
      <Load q={q}>
        {(data) => bothPlaces.some((p) => data[p].connected)
          ? <Records data={data} busy={q.isFetching} refresh={() => void q.refetch()} onAdd={setStart} onRemove={setRemove} onConnect={setConnect} />
          : <FirstStart onConnect={isAdmin ? setConnect : undefined} />}
      </Load>
      {d ? <>
        <RecordDialog start={start} data={d} onClose={() => setStart(null)} />
        <DeleteRecord record={remove} data={d} onClose={() => setRemove(null)} />
        <ConnectDialog place={connect} data={d} onClose={() => setConnect(null)} />
      </> : null}
    </>
  )
}

function FirstStart({ onConnect }: { onConnect?: (p: DNSPlace) => void }) {
  const cards = [
    { place: 'home' as const, text: 'Names inside your home network', points: ['See and change the records you made in UniFi', 'Needs UniFi Network 10.1 or newer', 'You need its address and an API key'] },
    { place: 'internet' as const, text: 'Names of your domains on the internet', points: ['See and change records, with the proxy', 'Works with the token you use for certificates', 'Or with a new one, limited to your domains'] },
  ]
  return (
    <div className="space-y-5">
      <div className="grid gap-4 lg:grid-cols-2">
        {cards.map(({ place, text, points }) => (
          <section key={place} className="flex flex-col gap-4 rounded-card border border-line bg-surface p-6 shadow-card">
            <div className="flex items-center gap-3.5">
              <CategoryIcon icon={places[place].icon} tone={places[place].tone} variant="page" />
              <div><h2 className="text-[19px] leading-6 font-bold">{places[place].service}</h2><p className="text-muted">{text}</p></div>
            </div>
            <ul className="space-y-2">{points.map((x) => <li key={x} className="flex items-start gap-2.5"><Check size={16} className="mt-0.5 shrink-0 text-ok" aria-hidden />{x}</li>)}</ul>
            {onConnect ? <Button variant="primary" icon={Plug} className="mt-auto" onClick={() => onConnect(place)}>Connect {places[place].service}</Button> : null}
          </section>
        ))}
      </div>
      <RequestPath label="Who answers for a name" stops={[
        { key: 'wabby', icon: Signpost, tone: 'purple', label: 'You change it in', value: 'Wabby', on: true },
        { key: 'home', icon: House, tone: 'blue', label: 'Your devices ask', value: 'UniFi', on: true },
        { key: 'net', icon: Cloud, tone: 'orange', label: 'Everyone else asks', value: 'Cloudflare', on: true },
      ]} />
      <p className="w-hint">{onConnect ? 'You can also use only one of the two.' : 'Only an administrator can connect them.'}</p>
    </div>
  )
}

function PlaceCard({ place, data, wabby, busy, refresh, onConnect }: { place: DNSPlace; data: DNSOverview; wabby: string; busy: boolean; refresh: () => void; onConnect?: () => void }) {
  const p = places[place], s = data[place], mine = data.records.filter((r) => r.place === place)
  const figures: [number, string][] = place === 'home'
    ? [[mine.length, mine.length === 1 ? 'record' : 'records'], ...(wabby ? [[mine.filter((r) => leadsTo(data, r, wabby)).length, 'to Wabby'] as [number, string]] : [])]
    : [[mine.length, mine.length === 1 ? 'record' : 'records'], [mine.filter((r) => r.proxied).length, 'proxied'], [s.zones?.length ?? 0, s.zones?.length === 1 ? 'domain' : 'domains']]
  return (
    <section aria-label={p.service} className="flex items-start gap-3.5 rounded-card border border-line bg-surface p-5 shadow-card">
      <CategoryIcon icon={p.icon} tone={s.connected ? p.tone : 'slate'} variant="page" />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1"><h2 className="text-[17px] leading-6 font-bold">{p.title}</h2>{s.error ? <Badge tone="bad">Problem</Badge> : s.connected ? <Badge tone="ok">Connected</Badge> : null}</div>
        {s.error ? <p className="mt-0.5 text-bad">{s.error}</p>
          : <p className="mt-0.5 break-words text-muted">{!s.connected ? `${p.service} is not connected.` : place === 'home' ? `UniFi at ${s.address?.replace('https://', '')}. Answers the devices in your network.` : 'Cloudflare. Answers everyone else.'}</p>}
        {s.connected && !s.error ? <div className="mt-2.5 flex flex-wrap gap-x-5 gap-y-1">{figures.map(([n, label]) => <span key={label} className="text-[13px] text-muted"><b className="display tnum mr-1.5 text-[22px] font-semibold text-ink">{n}</b>{label}</span>)}</div> : null}
        {!s.connected && onConnect ? <Button small icon={Plug} className="mt-3" onClick={onConnect}>Connect {p.service}</Button> : null}
      </div>
      {s.connected ? <div className="flex shrink-0">
        <IconButton icon={RefreshCw} label={`Read ${p.service} again`} className={busy ? 'animate-pulse' : undefined} disabled={busy} onClick={refresh} />
        {onConnect ? <IconButton icon={Settings2} label={`Connection to ${p.service}`} onClick={onConnect} /> : null}
      </div> : null}
    </section>
  )
}

function Records({ data, busy, refresh, onAdd, onRemove, onConnect }: { data: DNSOverview; busy: boolean; refresh: () => void; onAdd: (s: RecordStart) => void; onRemove: (r: DNSRecord) => void; onConnect: (p: DNSPlace) => void }) {
  const { isAdmin } = useAuth()
  const quick = useQuickChange()
  const [view, setView] = useState<View>(storedView)
  const [tab, setTab] = useState<DNSPlace>(data.home.connected ? 'home' : 'internet')
  const [show, setShow] = useState<Show>('')
  const [find, setFind] = useState('')
  const [domain, setDomain] = useState('')
  const [limit, setLimit] = useState(pageSize)
  const wabby = usualTarget(data, 'home', ['A'])
  const kinds = new Map(data.names.map((n) => [n.name, n.kind]))
  const zones = (data.internet.zones ?? []).map((z) => z.name).sort((a, b) => b.length - a.length)
  // Names of one domain stand together, the domain itself first.
  const order = (a: string, b: string) => domainOf(a, zones).localeCompare(domainOf(b, zones)) || Number(b === domainOf(b, zones)) - Number(a === domainOf(a, zones)) || a.localeCompare(b)
  const rows: Row[] = [...new Set([...data.records.map((r) => r.name), ...data.names.map((n) => n.name)])].sort(order).map((name) => {
    const mine = data.records.filter((r) => r.name === name)
    return { name, kind: kinds.get(name), home: mine.filter((r) => r.place === 'home'), internet: mine.filter((r) => r.place === 'internet') }
  })
  // Nothing is missing at a place that could not be read, or that a record for all names covers.
  const ready = bothPlaces.filter((p) => data[p].connected && !data[p].error)
  const answered = (r: Row, p: DNSPlace) => r[p].length > 0 || !!wildcardFor(r.name, p, data.records)
  const missing = (r: Row) => !!r.kind && ready.length === bothPlaces.filter((p) => data[p].connected).length && ready.length > 0 && !ready.some((p) => answered(r, p))
  const fits = { '': () => true, site: (r: Row) => !!r.kind, missing, one: (r: Row) => ready.length === 2 && answered(r, 'home') !== answered(r, 'internet') }
  const words = find.trim().toLowerCase()
  const text = (r: DNSRecord) => `${r.name} ${recordText(r)} ${r.comment ?? ''} ${r.type}`.toLowerCase()
  const inDomain = (name: string) => !domain || domainOf(name, zones) === domain
  const names = rows.filter((r) => fits[show](r) && inDomain(r.name) && (!words || r.name.includes(words) || [...r.home, ...r.internet].some((x) => text(x).includes(words))))
  const records = data.records.filter((r) => r.place === tab && inDomain(r.name) && (!words || text(r).includes(words))).sort((a, b) => order(a.name, b.name) || a.type.localeCompare(b.type))
  const domains = [...new Set(rows.map((r) => domainOf(r.name, zones)))].sort()
  const count = view === 'name' ? names.length : records.length
  const edit = (r: DNSRecord) => onAdd({ record: r })
  const more = (r: Row) => [...r.home, ...r.internet].find((x) => x.comment)?.comment ?? { console: 'This console', site: 'Website in Wabby', redirect: 'Redirect in Wabby' }[r.kind ?? ''] ?? (r.name.startsWith('_') ? 'For a service' : 'Other device or service')

  const mark = (name: string) => kinds.has(name) ? <span className="grid w-[36px] shrink-0 place-items-center"><CategoryIcon icon={Globe} variant="metric" /></span> : <span className="w-tile-icon">{name.startsWith('_') ? <Mail size={17} aria-hidden /> : <Server size={17} aria-hidden />}</span>
  const nameCell = (name: string, under: ReactNode) => <div className="flex min-w-0 items-center gap-3">{mark(name)}<div className="min-w-0"><div className="font-data font-semibold break-words">{name}</div><div className="w-hint break-words">{under}</div></div></div>

  const cell = (row: Row, p: DNSPlace) => {
    const list = row[p], star = wildcardFor(row.name, p, data.records)
    if (!data[p].connected || data[p].error) return <span className="text-[13px] text-muted">{data[p].error ? 'Could not be read' : 'Not connected'}</span>
    if (!list.length) {
      if (star) return <span className="text-[13px] text-muted">Covered by {star.name}</span>
      if (p === 'home' && row.name.startsWith('_')) return <span className="text-[13px] text-muted">Not needed at home</span>
      if (!isAdmin) return <span className="text-[13px] text-muted">No record</span>
      const gone = missing(row)
      return <button type="button" aria-label={`Add ${row.name} ${p === 'home' ? 'at home' : 'on the internet'}`} onClick={() => onAdd({ place: p, name: row.name })}
        className={cls('flex min-h-11 w-full items-center gap-2 rounded-input border border-dashed px-3 text-left text-[13px] hover:border-primary-ink hover:text-primary-ink', gone ? 'border-warn/60 text-warn' : 'border-(--w-field-line) text-muted')}>
        <Plus size={15} aria-hidden />{gone ? 'Missing, add it' : 'Add'}
      </button>
    }
    return list.map((r) => {
      const under = !r.enabled ? 'Off' : r.place === 'internet' && canProxy(r.type) ? (r.proxied ? 'Proxied' : 'DNS only') : leadsTo(data, r, wabby) ? 'Wabby' : ''
      const inner = <>
        <TypeBadge type={r.type} />
        <span className="min-w-0 flex-1"><span className="font-data block truncate" title={recordText(r)}>{recordText(r)}</span>{under ? <span className={cls('block text-[12.5px] leading-4', r.proxied ? 'text-(--tone-orange-ink)' : 'text-muted')}>{under}</span> : null}</span>
      </>
      const look = cls('flex min-h-11 w-full min-w-0 items-center gap-2.5 rounded-input border border-(--w-field-line) bg-field px-2.5 py-1.5 text-left', !r.enabled && 'opacity-70')
      return isAdmin && !r.locked
        ? <button key={r.id} type="button" aria-label={`Edit ${r.type} ${r.name} ${p === 'home' ? 'at home' : 'on the internet'}`} className={cls(look, 'hover:border-(--w-field-hover)')} onClick={() => edit(r)}>{inner}<Pencil size={14} className="shrink-0 text-muted" aria-hidden /></button>
        : <div key={r.id} className={look} title={r.locked}>{inner}</div>
    })
  }
  const flip = (r: DNSRecord) => {
    const next = r.place === 'home' ? { ...r, enabled: !r.enabled } : { ...r, proxied: !r.proxied, ttl: 0 }
    // These two can shut people out, so the window says so first.
    const risky = (next.proxied && !r.proxied && !data.trustsCloudflare) || (!next.enabled && kinds.get(r.name) === 'console')
    if (risky) return onAdd({ record: r, next })
    quick.mutate({ was: r, next, text: `${r.name}: ${r.place === 'home' ? (next.enabled ? 'on' : 'off') : next.proxied ? 'proxied' : 'DNS only'}.` })
  }
  const onState = (r: DNSRecord) => (r.place === 'home' ? r.enabled : r.proxied)
  const stateText = (r: DNSRecord) => (r.place === 'home' ? (r.enabled ? 'On' : 'Off') : r.proxied ? 'Proxied' : 'DNS only')
  const rowLine = 'grid items-center gap-x-4 gap-y-2.5 border-t border-line/60 px-4 py-3 hover:bg-raised/40 sm:px-5'
  const byName = 'grid-cols-1 @min-[760px]/list:grid-cols-[minmax(0,1.05fr)_minmax(0,1fr)_minmax(0,1fr)]'
  const byPlace = 'grid-cols-[minmax(0,1fr)_auto] @min-[820px]/list:grid-cols-[minmax(0,1.3fr)_60px_minmax(0,1.3fr)_140px_84px_76px]'
  const head = 'hidden gap-x-4 border-t border-line px-5 py-2.5 text-[12.5px] font-medium text-muted'
  return (
    <>
      <div className="mb-5 grid gap-4 xl:grid-cols-2">
        {bothPlaces.map((p) => <PlaceCard key={p} place={p} data={data} wabby={wabby} busy={busy} refresh={refresh} onConnect={isAdmin ? () => onConnect(p) : undefined} />)}
      </div>
      <div className="flex flex-col-reverse xl:flex-row xl:items-start xl:justify-between xl:gap-4">
        <div className="min-w-0 [&>.w-tabs]:mb-4">
          {view === 'name'
            ? <Tabs<Show | 'all'> value={show || 'all'} onChange={(x) => (setShow(x === 'all' ? '' : x), setLimit(pageSize))} tabs={[
              { id: 'all', label: 'All names', count: rows.length }, { id: 'site', label: 'Websites', count: rows.filter(fits.site).length },
              { id: 'missing', label: 'No record yet', count: rows.filter(missing).length }, ...(ready.length === 2 ? [{ id: 'one' as const, label: 'Only in one place', count: rows.filter(fits.one).length }] : []),
            ]} />
            : <Tabs<DNSPlace> value={tab} onChange={(x) => (setTab(x), setLimit(pageSize))} tabs={bothPlaces.map((p) => ({ id: p, label: places[p].title, icon: places[p].icon, count: data.records.filter((r) => r.place === p).length }))} />}
        </div>
        <div className="mb-4 max-sm:[&>div]:flex max-sm:[&>div>button]:flex-1 max-sm:[&>div>button]:justify-center">
          <Segmented<View> label="View" value={view} onChange={(v) => { setView(v); setLimit(pageSize); try { localStorage.setItem(viewKey, v) } catch { /* private mode */ } }} options={[{ value: 'name', label: 'By name', icon: Columns2 }, { value: 'place', label: 'By place', icon: List }]} />
        </div>
      </div>
      <Card pad={false}>
        <div className="@container/list">
          <div className="flex flex-wrap items-center gap-2 px-4 py-3">
            <SearchBox value={find} onChange={(v) => (setFind(v), setLimit(pageSize))} placeholder="Search name or address" className="w-full max-w-xs" />
            {domains.length > 1 ? <Select small label="Domain" value={domain} onChange={setDomain} options={[{ value: '', label: 'All domains' }, ...domains.map((x) => ({ value: x, label: x }))]} /> : null}
            <span role="status" className="tnum ml-auto text-[12px] text-muted">{count} {view === 'name' ? (count === 1 ? 'name' : 'names') : count === 1 ? 'record' : 'records'}</span>
          </div>
          {!count ? (
            <div className="border-t border-line p-8 text-center text-muted">{find || domain || show ? <>Nothing fits. <button type="button" className="font-medium text-primary-ink" onClick={() => { setFind(''); setDomain(''); setShow('') }}>Show everything</button></> : view === 'place' && data[tab].error ? 'The records could not be read.' : view === 'place' && !data[tab].connected ? `${places[tab].service} is not connected.` : 'No records yet.'}</div>
          ) : view === 'name' ? (
            <>
              <div className={cls(head, byName, '@min-[760px]/list:grid')} aria-hidden><span>Name</span>{bothPlaces.map((p) => { const Icon = places[p].icon; return <span key={p} className="flex items-center gap-2"><Icon size={15} />{places[p].title}, {places[p].service}</span> })}</div>
              <ul aria-label="Names">
                {names.slice(0, limit).map((r) => (
                  <li key={r.name} className={cls(rowLine, byName)}>
                    {nameCell(r.name, missing(r) ? 'Website in Wabby, no record yet' : more(r))}
                    {bothPlaces.map((p) => <div key={p} className="grid min-w-0 gap-1.5"><span className="text-[12px] font-semibold text-muted @min-[760px]/list:hidden">{places[p].title}</span>{cell(r, p)}</div>)}
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <>
              <div className={cls(head, byPlace, '@min-[820px]/list:grid')} aria-hidden><span>Name</span><span>Type</span><span>Points to</span><span>{tab === 'home' ? 'Active' : 'Cloudflare proxy'}</span><span>TTL</span><span /></div>
              <ul aria-label="Records">
                {records.slice(0, limit).map((r) => (
                  <li key={r.id} className={cls(rowLine, byPlace, !r.enabled && 'text-muted')}>
                    {nameCell(r.name, r.locked ? r.locked : r.comment || more({ name: r.name, kind: kinds.get(r.name), home: [], internet: [] }))}
                    <span className="hidden @min-[820px]/list:block"><TypeBadge type={r.type} /></span>
                    <div className="flex min-w-0 items-start gap-2.5 @max-[820px]/list:col-span-2 @max-[820px]/list:row-start-2"><TypeBadge type={r.type} className="@min-[820px]/list:hidden" /><span className="min-w-0"><span className="font-data line-clamp-3 break-all">{recordText(r)}</span>{leadsTo(data, r, wabby) ? <span className="w-hint block">Wabby</span> : null}</span></div>
                    <div className="flex items-center gap-2.5 @max-[820px]/list:col-span-2">
                      {isAdmin && !r.locked && (r.place === 'home' || canProxy(r.type)) ? (
                        <button type="button" role="switch" aria-checked={onState(r)} aria-label={`${r.place === 'home' ? 'Active' : 'Proxy'}: ${r.type} ${r.name}`} disabled={quick.isPending} onClick={() => flip(r)}
                          className={cls('relative h-[22px] w-[38px] shrink-0 rounded-full transition-colors duration-150 before:absolute before:-inset-2 disabled:opacity-50', onState(r) ? 'bg-(--w-on)' : 'bg-(--w-off)')}>
                          <span className={cls('absolute top-[3px] left-[3px] size-4 rounded-full bg-white shadow-sm transition-transform duration-150', onState(r) && 'translate-x-4')} />
                        </button>
                      ) : null}
                      <span className={cls('text-[13px]', r.proxied ? 'text-(--tone-orange-ink)' : 'text-muted')}>{stateText(r)}</span>
                    </div>
                    <span className="hidden text-[13px] text-muted @min-[820px]/list:block">{r.place === 'home' && !canProxy(r.type) ? '' : ttlText(r.ttl)}</span>
                    <span className="inline-flex justify-end gap-1 @max-[820px]/list:col-start-2 @max-[820px]/list:row-start-1">{isAdmin && !r.locked ? <><IconButton icon={Pencil} label={`Edit ${r.type} ${r.name}`} onClick={() => edit(r)} /><IconButton icon={Trash2} label={`Delete ${r.type} ${r.name}`} onClick={() => onRemove(r)} /></> : null}</span>
                  </li>
                ))}
              </ul>
            </>
          )}
          {count > limit ? <div className="border-t border-line p-3 text-center"><Button small onClick={() => setLimit(limit + pageSize)}>Show more</Button></div> : null}
          {data.home.connected ? <p className="w-hint border-t border-line px-5 py-3">Names set on the page of a device in UniFi are not listed, because UniFi does not share them.</p> : null}
        </div>
      </Card>
    </>
  )
}
