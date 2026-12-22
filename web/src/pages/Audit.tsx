import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ClipboardList, Download } from 'lucide-react'
import { get, qs } from '../api'
import { download, fmtDate, toCSV, utc } from '../lib'
import { Button, Card, EmptyState, Load, PageHeader, SearchBox, Select } from '../ui'
import { Status } from '../status'

type Entry = { id: number; time: string; actor: string; ip: string; action: string; objectKind: string; objectId: string; objectName: string; result: string; detail: string }
// Each area is a list of action groups, exactly as the server writes them (the part before the dot).
const areas = [
  ['', 'Everything'],
  ['auth', 'Sign-ins'],
  ['config,import', 'Publishing and import'],
  ['site,redirect,stream,cache', 'Websites, redirects, TCP / UDP'],
  ['pool', 'Upstreams'],
  ['certificate,dnsProvider', 'Certificates and DNS'],
  ['profile,accessPolicy,ipRule,ban', 'Protection'],
  ['file,release,deploy', 'Files, versions and Git deploy'],
  ['backup', 'Backups'],
  ['user,token', 'Users and API tokens'],
  ['visitor', 'Visitors'],
  ['settings,channel', 'Settings and notifications'],
]

export default function Audit() {
  const [f, setF] = useState({ q: '', actor: '', area: '' })
  const [page, setPage] = useState(0)
  const size = 100
  const q = useQuery({ queryKey: ['audit', f, page], queryFn: () => get<{ items: Entry[]; total: number }>('/audit' + qs({ ...f, limit: size, offset: page * size })), placeholderData: (p) => p })
  const change = (p: Partial<typeof f>) => (setPage(0), setF({ ...f, ...p }))
  const pages = Math.max(1, Math.ceil((q.data?.total ?? 0) / size))
  return (
    <>
      <PageHeader title="Audit log" description="Who changed what, and from where. Entries cannot be edited or deleted from the console; old ones are removed after the period under Settings, Retention." actions={<Button icon={Download} disabled={q.isPlaceholderData || !q.data?.items.length} onClick={() => download('wabby-audit.csv', toCSV([['time (UTC)', 'who', 'address', 'action', 'object', 'result', 'detail'], ...(q.data?.items ?? []).map((e) => [e.time, e.actor, e.ip, e.action, e.objectName || e.objectId, e.result, e.detail])]), 'text/csv')}>Export this page</Button>} />
      <Card pad={false}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <SearchBox value={f.q} onChange={(v) => change({ q: v })} placeholder="Search details or object names" className="w-full max-w-xs" />
          <SearchBox value={f.actor} onChange={(v) => change({ actor: v })} placeholder="Filter by username" className="w-44" />
          <Select label="Area" value={f.area} onChange={(v) => change({ area: v })} options={areas.map(([value, label]) => ({ value, label }))} />
          {(f.actor || f.q || f.area) && <Button small onClick={() => change({q:'', actor:'', area:''})}>Reset filters</Button>}
          <span className="ml-auto text-[12px] text-muted tnum">{q.data ? `${q.data.total.toLocaleString()} entries` : ''}</span>
        </div>
        <Load q={q}>
          {(d) => d.items.length === 0 ? <EmptyState icon={ClipboardList} title="No entries match" /> : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left">
                <thead><tr className="border-b border-line text-[12px] text-muted">{['Time', 'Who', 'What happened', 'Action', 'Result'].map((h, i) => <th key={h} scope="col" className={'px-4 py-2.5 font-medium whitespace-nowrap' + (i === 3 ? ' hidden lg:table-cell' : '')}>{h}</th>)}</tr></thead>
                <tbody>
                  {d.items.map((e) => (
                    <tr key={e.id} className="border-b border-line/50 align-top last:border-0">
                      <td className="px-4 py-2 whitespace-nowrap" title={utc(e.time)}>{fmtDate(e.time)}</td>
                      <td className="px-4 py-2 whitespace-nowrap">{e.actor ? <button title="Filter by this user" className="font-medium text-primary-ink hover:underline" onClick={() => change({actor: e.actor})}>{e.actor}</button> : 'system'}{e.ip ? <span className="block font-mono text-[12px] text-muted">{e.ip}</span> : null}</td>
                      <td className="px-4 py-2 [overflow-wrap:anywhere]">{e.detail}{e.objectName && !e.detail.includes(e.objectName) ? <span className="text-muted"> ({e.objectName})</span> : null}</td>
                      <td className="hidden px-4 py-2 font-mono text-[12px] whitespace-nowrap text-muted lg:table-cell">{e.action}</td>
                      <td className="px-4 py-2">{e.result === 'ok' || e.result === '' ? <Status of="done" /> : <Status of="failed">{e.result === 'denied' ? 'Refused' : 'Failed'}</Status>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Load>
        {pages > 1 ? (
          <div className="flex items-center justify-end gap-2 border-t border-line p-3 text-[13px]">
            <span className="text-muted tnum">Page {page + 1} of {pages}</span>
            <Button small disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</Button>
            <Button small disabled={page >= pages - 1} onClick={() => setPage(page + 1)}>Next</Button>
          </div>
        ) : null}
      </Card>
    </>
  )
}
