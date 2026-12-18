import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CloudDownload, Eye, ListChecks, Pencil, Plus, RefreshCw, Search, Trash2 } from 'lucide-react'
import { del, get, post, put } from '../api'
import type { IPList, IPListPreset } from '../api'
import { useAuth } from '../data'
import { ago, fmtDate } from '../lib'
import { listCount, useIPLists } from '../iplists'
import { Segmented } from '../pick'
import {
  Badge, Button, Card, Code, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, ListField, Load, Notice, PageHeader, RowMenu,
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
const every = (h: number) => intervals.find((i) => i.value === String(h))?.label.toLowerCase() ?? `every ${h} hours`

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
    <Dialog drawer open onClose={onClose} dirty={JSON.stringify(v) !== start} width={680} title={isNew ? 'New IP list' : 'Edit IP list'}
      footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={save.isPending} onClick={() => save.mutate()}>{isNew && v.source === 'url' ? 'Save and download' : 'Save'}</Button></>}>
      <FormErrors error={save.error}>
        <div className="space-y-4">
          <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} placeholder="Office networks" />
          <TextField label="Description" name="description" hint="Optional. What the list is for." value={v.description} onChange={(x) => set({ description: x })} />
          <div>
            <div className="mb-1.5 text-[13px] font-medium">Where the addresses come from</div>
            <Segmented label="Where the addresses come from" value={v.source} onChange={(source) => set({ source })} options={[{ value: 'manual', label: 'Typed in' }, { value: 'url', label: 'Downloaded from an address' }]} />
          </div>
          {v.source === 'manual' ? (
            <>
              <TextArea label="Addresses and ranges" name="entries" mono rows={12} value={shown} onChange={(x) => set({ entries: x })}
                placeholder={'203.0.113.7\n198.51.100.0/24\n2001:db8::/32'}
                hint={text.data?.more ? 'Only the first 100,000 entries are shown here. Saving replaces the list with what is shown.' : 'One per line. Comments after # are ignored. You can also paste a JSON list. Ranges wider than /8 (IPv4) or /16 (IPv6) are skipped.'} />
              {text.isLoading ? <p className="text-[13px] text-muted">Loading the addresses…</p> : null}
            </>
          ) : (
            <>
              <ListField label="Addresses of the list" name="urls" mono hint="Up to 4 https:// addresses; their entries are put together. Plain text with one address or range per line, or JSON. GitHub file links are read as the raw file." value={v.urls} onChange={(urls) => set({ urls })} placeholder="https://www.cloudflare.com/ips-v4" />
              <SelectField label="Download again" name="intervalHours" value={String(v.intervalHours)} onChange={(x) => set({ intervalHours: Number(x) })} options={intervals} className="max-w-64" />
              <Toggle label="Use a new download at once" checked={v.autoApply} onChange={(autoApply) => set({ autoApply })}
                hint="Off: a changed download waits here until you look at it and use it. A download that would remove more than half of the list always waits, and a failed or empty download never replaces the list." />
              <Notice tone="info">Wabby downloads only from public addresses over HTTPS, at most 64 MB, and keeps the last good list when a download fails.</Notice>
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
    <Dialog open onClose={onClose} width={560} title={pending ? `${list.name}: downloaded change` : list.name} footer={<Button onClick={onClose}>Close</Button>}>
      <Load q={q} rows={6}>
        {(d) => d.entries.length === 0 ? <p className="text-muted">The list is empty.</p> : (
          <>
            <pre className="max-h-[55vh] overflow-auto rounded-input border border-line bg-bg p-3 font-mono text-[12.5px] leading-5">{d.entries.join('\n')}</pre>
            {d.more ? <p className="mt-2 text-[13px] text-muted">The first 2,000 of {listCount(pending ? list.pending?.entries ?? 0 : list.entries)}.</p> : null}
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
  const kinds: [IPListPreset['kind'], string][] = [['cdn', 'CDNs (to trust as proxies)'], ['allow', 'Search engine crawlers (to allow)'], ['block', 'Threat lists (to block)']]
  return (
    <Dialog open onClose={onClose} width={640} title="Add a list from a known source" footer={<Button onClick={onClose}>Close</Button>}>
      <Load q={presets} rows={6}>
        {(ps) => (
          <div className="space-y-5">
            {kinds.map(([k, title]) => (
              <section key={k}>
                <h3 className="mb-2 text-[13px] font-semibold text-muted">{title}</h3>
                <div className="space-y-2">
                  {ps.filter((p) => p.kind === k).map((p) => {
                    const have = lists.data?.some((l) => l.preset === p.id)
                    return (
                      <div key={p.id} className="flex items-start gap-3 rounded-card border border-line p-3">
                        <div className="min-w-0 flex-1">
                          <div className="font-medium">{p.name}</div>
                          <p className="mt-0.5 text-[13px] text-muted">{p.description} Downloaded {every(p.intervalHours)}.</p>
                          <div className="mt-1 truncate font-mono text-[12px] text-muted">{p.urls.join(' · ')}</div>
                        </div>
                        <Button small icon={have ? undefined : CloudDownload} disabled={have} busy={add.isPending && add.variables?.id === p.id} onClick={() => add.mutate(p)} aria-label={`Add ${p.name}`}>{have ? 'Added' : 'Add'}</Button>
                      </div>
                    )
                  })}
                </div>
              </section>
            ))}
            <p className="text-[13px] text-muted">These lists are published by others. Wabby checks every download and keeps the last good list, but what is in a list is up to its publisher.</p>
          </div>
        )}
      </Load>
    </Dialog>
  )
}

function Lookup() {
  const [ip, setIp] = useState('')
  const find = useMutation({ mutationFn: (a: string) => get<{ ip: string; lists: { id: string; name: string }[] }>('/ip-lists/lookup?ip=' + encodeURIComponent(a.trim())) })
  return (
    <Card title="Find an address" icon={Search} className="mb-4">
      <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => (e.preventDefault(), ip.trim() && find.mutate(ip))}>
        <TextField label="IP address" mono className="w-full max-w-xs" value={ip} onChange={setIp} placeholder="203.0.113.7" />
        <Button type="submit" busy={find.isPending}>Find</Button>
      </form>
      {find.error ? <p className="mt-3 text-[13px] text-bad">{errText(find.error)}</p> : null}
      {find.data ? (
        <p className="mt-3 text-[13px]" role="status">
          {find.data.lists.length === 0 ? <><Code>{find.data.ip}</Code> is in none of the lists.</> : <><Code>{find.data.ip}</Code> is in {find.data.lists.map((l) => l.name).join(', ')}.</>}
        </p>
      ) : null}
    </Card>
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
      <PageHeader title="IP lists" description="Lists of addresses and ranges, typed in or downloaded and kept up to date. Use them in IP rules, in custom rules, and as the addresses of a CDN. A change to a list takes effect at once, without publishing."
        actions={canWrite ? <><Button icon={CloudDownload} onClick={() => setPresets(true)}>From a known source</Button><Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New list</Button></> : undefined} />
      {waiting.map((l) => (
        <Notice key={l.id} tone="warn" title={`${l.name}: a downloaded change waits for you`}
          actions={canWrite ? <><Button small icon={Eye} onClick={() => setShow({ list: l, pending: true })}>Show</Button><Button small onClick={() => discard.mutate(l.id)} busy={discard.isPending && discard.variables === l.id}>Discard</Button><Button small variant="primary" onClick={() => apply.mutate(l.id)} busy={apply.isPending && apply.variables === l.id}>Use it</Button></> : undefined}>
          {l.pending!.added.toLocaleString()} added, {l.pending!.removed.toLocaleString()} removed: {listCount(l.pending!.entries)} instead of {l.entries.toLocaleString()}. Downloaded {ago(l.pending!.at)}.{l.pending!.note ? ` ${l.pending!.note}` : ''}
        </Notice>
      ))}
      <Card pad={false} className="mb-4">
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
                { key: 'name', header: 'List', sort: (r) => r.name, cell: (r) => <div className="min-w-0"><div className="font-medium">{r.name}</div>{r.description ? <div className="max-w-md truncate text-[12px] text-muted">{r.description}</div> : null}</div> },
                { key: 'source', header: 'Source', cell: (r) => r.source === 'url' ? <span title={(r.urls ?? []).join('\n')}>Downloaded, {every(r.intervalHours)}</span> : 'Typed in', hideBelow: 'md' },
                { key: 'entries', header: 'Entries', align: 'right', sort: (r) => r.entries, cell: (r) => <span className="tnum">{r.entries.toLocaleString()}</span> },
                { key: 'status', header: 'Status', cell: (r) => <ListStatus l={r} /> },
                { key: 'synced', header: 'Last download', sort: (r) => r.syncedAt, cell: (r) => r.source !== 'url' ? <span className="text-muted">—</span> : <span title={r.checkedAt ? `Last tried ${fmtDate(r.checkedAt)}` : undefined}>{r.syncedAt ? ago(r.syncedAt) : 'Never'}</span>, hideBelow: 'lg' },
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
