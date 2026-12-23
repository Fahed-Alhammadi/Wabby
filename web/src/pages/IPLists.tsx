import { Fragment, useId, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { ArrowRight, Check, CloudCog, CloudDownload, Eye, Hourglass, Keyboard, ListChecks, Pencil, Plus, RefreshCw, Search, SearchCheck, ShieldX, Trash2 } from 'lucide-react'
import { del, get, post, put } from '../api'
import type { IPList, IPListPreset } from '../api'
import { useAuth } from '../data'
import { ago, cls, fmtDate } from '../lib'
import { listCount, useIPLists } from '../iplists'
import {
  Badge, Button, Card, Choice, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, ListField, Load, Notice, PageHeader, RowMenu,
  SaveError, SelectField, TextArea, TextField, Toggle, errText, useToast,
} from '../ui'
import { Status } from '../status'

type Form = {
  name: string; description: string; source: 'manual' | 'url'; urls: string[]; intervalHours: number; autoApply: boolean; preset?: string
  entries?: string
}

const blank: Form = { name: '', description: '', source: 'manual', urls: [], intervalHours: 24, autoApply: true }

export const intervals = [
  { value: '1', label: 'Every hour' }, { value: '6', label: 'Every 6 hours' }, { value: '12', label: 'Every 12 hours' },
  { value: '24', label: 'Every day' }, { value: '168', label: 'Every week' }, { value: '0', label: 'Only when I ask' },
]
const every = (h: number) => intervals.find((i) => i.value === String(h))?.label.toLowerCase().replace(' i ', ' I ') ?? `every ${h} hours`

type Saved = { list: IPList; note?: string; syncError?: string }

function useListSaved() {
  const qc = useQueryClient()
  const toast = useToast()
  return (r: Saved, created: boolean) => {
    qc.invalidateQueries({ queryKey: ['iplists'] })
    if (r.syncError) toast(`Saved, but the download failed: ${r.syncError}`, 'bad')
    else toast(`${created ? 'IP list created' : 'Saved'}. ${listCount(r.list.entries)}${r.note ? `. ${r.note}` : ''}.`)
  }
}

function ListDialog({ item, onClose }: { item: IPList | 'new'; onClose: () => void }) {
  const isNew = item === 'new'
  const [v, setV] = useState<Form>(() => (isNew ? { ...blank } : { name: item.name, description: item.description, source: item.source, urls: item.urls ?? [], intervalHours: item.intervalHours, autoApply: item.autoApply, preset: item.preset }))
  const [start] = useState(() => JSON.stringify(v))
  const set = (p: Partial<Form>) => setV((o) => ({ ...o, ...p }))
  const saved = useListSaved()
  // A typed-in list is edited as text; it is loaded once, when the dialog opens.
  const text = useQuery({
    queryKey: ['iplists', 'text', isNew ? '' : item.id],
    queryFn: () => get<{ entries: string[]; more: boolean }>(`/ip-lists/${(item as IPList).id}/entries?limit=100000`),
    enabled: !isNew && item.source === 'manual', staleTime: Infinity, gcTime: 0,
  })
  const shown = v.entries ?? text.data?.entries.join('\n') ?? ''
  const save = useMutation({
    mutationFn: () => {
      const body = { ...v, entries: v.source === 'manual' ? shown : undefined }
      return isNew ? post<Saved>('/ip-lists', body) : put<Saved>(`/ip-lists/${item.id}`, body)
    },
    onSuccess: (r) => (saved(r, isNew), onClose()),
  })
  return (
    <Dialog drawer open onClose={onClose} dirty={JSON.stringify(v) !== start} width={680} icon={ListChecks} tone="red" title={isNew ? 'New IP list' : 'Edit IP list'}
      footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={save.isPending} onClick={() => save.mutate()}>{isNew && v.source === 'url' ? 'Save and download' : 'Save'}</Button></>}>
      <FormErrors error={save.error}>
        <div className="space-y-6">
          <div className="grid gap-5 sm:grid-cols-2">
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} placeholder="Office networks" />
            <TextField label="Description" name="description" value={v.description} onChange={(x) => set({ description: x })} placeholder="Optional, what it is for" />
          </div>
          <Choice label="Where the addresses come from" value={v.source} onChange={(source) => set({ source })} options={[
            { value: 'manual', icon: Keyboard, title: 'Typed in', text: 'You write or paste them here.' },
            { value: 'url', icon: CloudDownload, title: 'Downloaded from an address', text: 'Wabby fetches the list and keeps it up to date.' },
          ]} />
          {v.source === 'manual' ? (
            <>
              {text.data?.more ? <Notice tone="warn" title="Saving cuts this list short">Only the first 100,000 entries are shown here. Saving replaces the list with what is shown.</Notice> : null}
              <TextArea label="Addresses and ranges" name="entries" mono rows={12} value={shown} onChange={(x) => set({ entries: x })}
                placeholder={'203.0.113.7\n198.51.100.0/24\n2001:db8::/32'}
                hint="One per line. Comments after # are ignored. You can also paste a JSON list. Ranges wider than /8 (IPv4) or /16 (IPv6) are skipped." />
              {text.isLoading ? <p className="w-hint">Loading the addresses…</p> : null}
            </>
          ) : (
            <>
              <ListField label="Addresses of the list" name="urls" mono hint="Up to 4 https:// addresses, put together into one list. Plain text with one address or range per line, or JSON. GitHub file links are read as the raw file. Wabby downloads only from public addresses, at most 64 MB, and keeps the last good list when a download fails." value={v.urls} onChange={(urls) => set({ urls })} placeholder="https://www.cloudflare.com/ips-v4" />
              <SelectField label="Download again" name="intervalHours" value={String(v.intervalHours)} onChange={(x) => set({ intervalHours: Number(x) })} options={intervals} className="sm:max-w-64" />
              <div className="rounded-card border border-line px-4 py-3.5">
                <Toggle label="Use a new download at once" checked={v.autoApply} onChange={(autoApply) => set({ autoApply })}
                  hint="Off, a changed download waits here until you look at it and use it. A download that would remove more than half of the list always waits, and a failed or empty download never replaces the list." />
              </div>
            </>
          )}
          <SaveError error={save.error} />
        </div>
      </FormErrors>
    </Dialog>
  )
}

function EntriesDialog({ list, pending, onClose }: { list: IPList; pending?: boolean; onClose: () => void }) {
  const q = useQuery({ queryKey: ['iplists', 'entries', list.id, !!pending], queryFn: () => get<{ entries: string[]; more: boolean }>(`/ip-lists/${list.id}/entries?limit=2000${pending ? '&pending=1' : ''}`) })
  return (
    <Dialog open onClose={onClose} width={560} icon={pending ? Hourglass : ListChecks} tone={pending ? 'amber' : 'red'} description={pending ? `${listCount(list.pending?.entries ?? 0)} once you use it` : listCount(list.entries)} title={pending ? `${list.name}: downloaded change` : list.name} footer={<Button onClick={onClose}>Close</Button>}>
      <Load q={q} rows={6}>
        {(d) => d.entries.length === 0 ? <p className="text-muted">The list is empty.</p> : (
          <>
            <pre className="max-h-[55vh] overflow-auto rounded-input border border-line bg-field px-4 py-3 font-data text-[13px] leading-6">{d.entries.join('\n')}</pre>
            {d.more ? <p className="w-hint mt-2">The first 2,000 of {listCount(pending ? list.pending?.entries ?? 0 : list.entries)}.</p> : null}
          </>
        )}
      </Load>
    </Dialog>
  )
}

function PresetDialog({ onClose }: { onClose: () => void }) {
  const presets = useQuery({ queryKey: ['iplists', 'presets'], queryFn: () => get<IPListPreset[]>('/ip-lists/presets') })
  const lists = useIPLists()
  const saved = useListSaved()
  const toast = useToast()
  const add = useMutation({
    mutationFn: (p: IPListPreset) => post<Saved>('/ip-lists', { name: p.name, description: p.description, source: 'url', urls: p.urls, intervalHours: p.intervalHours, autoApply: true, preset: p.id }),
    onSuccess: (r) => (saved(r, true), onClose()),
    onError: (e) => toast(errText(e), 'bad'),
  })
  const kinds: { id: IPListPreset['kind']; title: string; text: string; icon: LucideIcon; tone: string }[] = [
    { id: 'cdn', title: 'CDNs', text: 'To trust as proxies', icon: CloudCog, tone: 'cyan' },
    { id: 'allow', title: 'Search engine crawlers', text: 'To allow', icon: SearchCheck, tone: 'green' },
    { id: 'block', title: 'Threat lists', text: 'To block', icon: ShieldX, tone: 'red' },
  ]
  return (
    <Dialog open onClose={onClose} width={680} icon={CloudDownload} tone="blue" title="Add a list from a known source" description="Wabby downloads it and keeps it up to date." footer={<Button onClick={onClose}>Close</Button>}>
      <Load q={presets} rows={6}>
        {(ps) => (
          <div className="space-y-6">
            {kinds.map((k) => (
              <section key={k.id}>
                <h3 className="mb-2 flex items-baseline gap-2 font-semibold">{k.title}<span className="text-[13px] font-normal text-muted">{k.text}</span></h3>
                <ul className="w-rows rounded-card border border-line">
                  {ps.filter((p) => p.kind === k.id).map((p) => {
                    const have = lists.data?.some((l) => l.preset === p.id)
                    return (
                      <li key={p.id} className="!px-4">
                        <span aria-hidden className="grid size-9 shrink-0 place-items-center self-start rounded-[10px] text-white" style={{ background: `var(--tone-${k.tone})` }}><k.icon size={17} /></span>
                        <div className="min-w-0 flex-1">
                          <div className="font-semibold">{p.name}</div>
                          <p className="w-hint mt-0.5">{p.description} Downloaded {every(p.intervalHours)}.</p>
                          <div className="font-data mt-0.5 truncate text-[12px] text-muted" title={p.urls.join('\n')}>{p.urls.join(' · ')}</div>
                        </div>
                        <Button small icon={have ? Check : Plus} disabled={have} busy={add.isPending && add.variables?.id === p.id} onClick={() => add.mutate(p)} aria-label={`Add ${p.name}`}>{have ? 'Added' : 'Add'}</Button>
                      </li>
                    )
                  })}
                </ul>
              </section>
            ))}
            <p className="w-hint">What is in a list is up to its publisher. Wabby checks every download and keeps the last good list.</p>
          </div>
        )}
      </Load>
    </Dialog>
  )
}

function Lookup() {
  const [ip, setIp] = useState('')
  const id = useId()
  const find = useMutation({ mutationFn: (a: string) => get<{ ip: string; lists: { id: string; name: string }[] }>('/ip-lists/lookup?ip=' + encodeURIComponent(a.trim())) })
  return (
    <section aria-label="Find an address" className="w-stage !p-5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-4">
        <span aria-hidden className="grid size-11 shrink-0 place-items-center rounded-[13px] text-white" style={{ background: 'var(--tone-blue)' }}><Search size={20} /></span>
        <div className="min-w-0 flex-1 basis-48">
          <h2 className="font-semibold">Find an address</h2>
          <p className="w-hint">See which of your lists it is in.</p>
        </div>
        <form className="flex w-full min-w-0 gap-2 sm:w-[400px]" onSubmit={(e) => (e.preventDefault(), ip.trim() && find.mutate(ip))}>
          <label htmlFor={id} className="sr-only">IP address</label>
          <input id={id} value={ip} onChange={(e) => setIp(e.target.value)} placeholder="203.0.113.7" autoComplete="off" spellCheck={false} className="w-input font-data h-(--w-ctl) min-w-0 flex-1 px-3" />
          <Button type="submit" busy={find.isPending}>Find</Button>
        </form>
      </div>
      {find.error ? <p role="alert" className="mt-4 border-t border-line pt-4 text-bad">{errText(find.error)}</p> : null}
      {find.data ? (
        <p className="mt-4 border-t border-line pt-4" role="status">
          <span className="font-data font-semibold">{find.data.ip}</span> {find.data.lists.length === 0 ? 'is in none of the lists.' : <>is in {find.data.lists.map((l, i) => <Fragment key={l.id}>{i ? ', ' : ''}<span className="font-semibold">{l.name}</span></Fragment>)}.</>}
        </p>
      ) : null}
    </section>
  )
}

/** A downloaded change that waits for a decision: what it does to the list, in figures. */
function Waiting({ l, actions }: { l: IPList; actions?: ReactNode }) {
  const p = l.pending!
  return (
    <section role="status" className="overflow-hidden rounded-card border border-warn/40 bg-surface shadow-card keep-card">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 py-4">
        <span aria-hidden className="grid size-11 shrink-0 place-items-center rounded-[13px] text-white" style={{ background: 'var(--tone-amber)' }}><Hourglass size={20} /></span>
        <div className="min-w-0 flex-1 basis-64">
          <h2 className="font-semibold">{l.name}: a downloaded change waits for you</h2>
          <p className="w-hint">Downloaded {ago(p.at)}. The list stays as it is until you use the change.</p>
        </div>
        {actions ? <div className="flex flex-wrap gap-2">{actions}</div> : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-8 gap-y-2 border-t border-line px-5 py-3.5 text-[13.5px]">
        <span><b className="text-[17px] font-semibold text-ok tnum">{p.added.toLocaleString()}</b> added</span>
        <span><b className={cls('text-[17px] font-semibold tnum', p.removed ? 'text-bad' : 'text-muted')}>{p.removed.toLocaleString()}</b> removed</span>
        <span className="inline-flex items-center gap-2"><b className="text-[17px] font-semibold tnum">{l.entries.toLocaleString()}</b><span className="text-muted">now</span><ArrowRight size={15} className="text-muted" aria-hidden /><b className="text-[17px] font-semibold tnum">{p.entries.toLocaleString()}</b><span className="text-muted">{p.entries === 1 ? 'entry' : 'entries'} after</span></span>
        {p.note ? <span className="basis-full text-warn">{p.note}</span> : null}
      </div>
    </section>
  )
}

function ListStatus({ l }: { l: IPList }) {
  if (l.pending) return <Status of="warning">Change waiting</Status>
  if (l.syncError) return <Status of="failed" title={l.syncError}>Download failed</Status>
  if (l.source === 'url' && !l.syncedAt) return <Status of="notChecked">Not downloaded yet</Status>
  return <Status of="done">{l.source === 'url' ? 'Up to date' : 'Ready'}</Status>
}

export default function IPLists() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const lists = useIPLists()
  const [edit, setEdit] = useState<IPList | 'new' | null>(null)
  const [show, setShow] = useState<{ list: IPList; pending?: boolean } | null>(null)
  const [remove, setRemove] = useState<IPList | null>(null)
  const [presets, setPresets] = useState(false)
  const done = () => qc.invalidateQueries({ queryKey: ['iplists'] })
  const sync = useMutation({ mutationFn: (id: string) => post<IPList>(`/ip-lists/${id}/sync`), onSuccess: (l) => (done(), toast(l.pending ? 'Downloaded. The change waits for you to look at it.' : `Downloaded. ${listCount(l.entries)}.`)), onError: (e) => (done(), toast(errText(e), 'bad')) })
  const apply = useMutation({ mutationFn: (id: string) => post<IPList>(`/ip-lists/${id}/pending`), onSuccess: (l) => (done(), toast(`Change used. ${listCount(l.entries)}.`)), onError: (e) => toast(errText(e), 'bad') })
  const discard = useMutation({ mutationFn: (id: string) => del(`/ip-lists/${id}/pending`), onSuccess: () => (done(), toast('Change discarded.')), onError: (e) => toast(errText(e), 'bad') })
  const drop = useMutation({ mutationFn: (id: string) => del(`/ip-lists/${id}`), onSuccess: () => (done(), toast('IP list deleted.'), setRemove(null)) })
  const waiting = (lists.data ?? []).filter((l) => l.pending)
  return (
    <>
      <PageHeader title="IP lists" description="A change to a list takes effect at once, without publishing. Lists hold addresses and ranges, typed in or downloaded and kept up to date. Use them in IP rules, in custom rules, and as the addresses of a CDN."
        actions={canWrite ? <><Button icon={CloudDownload} onClick={() => setPresets(true)}>From a known source</Button><Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New list</Button></> : undefined} />
      {waiting.length ? <div className="mb-5 space-y-3">{waiting.map((l) => (
        <Waiting key={l.id} l={l}
          actions={canWrite ? <><Button small icon={Eye} onClick={() => setShow({ list: l, pending: true })}>Show</Button><Button small onClick={() => discard.mutate(l.id)} busy={discard.isPending && discard.variables === l.id}>Discard</Button><Button small variant="primary" onClick={() => apply.mutate(l.id)} busy={apply.isPending && apply.variables === l.id}>Use it</Button></> : undefined} />
      ))}</div> : null}
      <Card pad={false} className="mb-5">
        <Load q={lists}>
          {(rows) => (
            <DataTable<IPList>
              rows={rows}
              rowKey={(r) => r.id}
              searchHint="Search IP lists"
              search={(r) => `${r.name} ${r.description} ${(r.urls ?? []).join(' ')}`}
              filters={{ 'All sources': (r) => (r.source === 'url' ? 'Downloaded' : 'Typed in'), 'All usage': (r) => (r.usedBy?.length ? 'In use' : 'Not used') }}
              onRowClick={canWrite ? (r) => setEdit(r) : (r) => setShow({ list: r })}
              empty={<EmptyState icon={ListChecks} title="No IP lists" action={canWrite ? <Button variant="primary" icon={CloudDownload} onClick={() => setPresets(true)}>From a known source</Button> : undefined}>For example the addresses of Cloudflare, your office networks, or a list of known attackers.</EmptyState>}
              columns={[
                { key: 'name', header: 'List', sort: (r) => r.name, cell: (r) => <div className="flex items-center gap-3.5"><span className="w-tile-icon max-sm:hidden">{r.source === 'url' ? <CloudDownload size={17} aria-hidden /> : <ListChecks size={17} aria-hidden />}</span><div className="min-w-0"><div className="font-semibold">{r.name}</div>{r.description ? <div className="w-hint max-w-md">{r.description}</div> : null}<div className="w-hint md:hidden">{listCount(r.entries)}</div></div></div> },
                { key: 'entries', header: 'Entries', align: 'right', sort: (r) => r.entries, cell: (r) => <span className="text-[15px] font-semibold tnum">{r.entries.toLocaleString()}</span>, hideBelow: 'md' },
                { key: 'status', header: 'Status', cell: (r) => <ListStatus l={r} /> },
                { key: 'synced', header: 'Source', sort: (r) => r.syncedAt, cell: (r) => r.source !== 'url' ? 'Typed in' : <div title={(r.urls ?? []).join('\n')}><div>Downloaded, {every(r.intervalHours)}</div><div className="w-hint" title={r.checkedAt ? `Last tried ${fmtDate(r.checkedAt)}` : undefined}>{r.syncedAt ? `Last ${ago(r.syncedAt)}` : 'Never downloaded'}</div></div>, hideBelow: 'md' },
                { key: 'used', header: 'Used by', cell: (r) => r.usedBy?.length ? <span title={r.usedBy.join('\n')}>{r.usedBy.length === 1 ? r.usedBy[0] : `${r.usedBy.length} places`}</span> : <Badge tone="muted">Not used</Badge>, hideBelow: 'md' },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => <RowMenu label={`Actions for ${r.name}`} items={[
                    { label: 'Show entries', icon: Eye, onClick: () => setShow({ list: r }) },
                    { label: 'Edit', icon: Pencil, onClick: () => setEdit(r), hidden: !canWrite },
                    { label: 'Download now', icon: RefreshCw, onClick: () => sync.mutate(r.id), hidden: !canWrite || r.source !== 'url', disabled: sync.isPending },
                    { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r), hidden: !canWrite },
                  ]} />,
                },
              ]}
            />
          )}
        </Load>
      </Card>
      <Lookup />
      {edit ? <ListDialog item={edit} onClose={() => setEdit(null)} /> : null}
      {show ? <EntriesDialog list={show.list} pending={show.pending} onClose={() => setShow(null)} /> : null}
      {presets ? <PresetDialog onClose={() => setPresets(false)} /> : null}
      <ConfirmDialog open={!!remove} onClose={() => (drop.reset(), setRemove(null))} title="Delete IP list?" name={remove?.name} busy={drop.isPending} error={drop.error} onConfirm={() => remove && drop.mutate(remove.id)}>
        {remove?.usedBy?.length ? `It is still used by ${remove.usedBy.join(', ')}. Remove it there first.` : 'This cannot be undone.'}
      </ConfirmDialog>
    </>
  )
}
