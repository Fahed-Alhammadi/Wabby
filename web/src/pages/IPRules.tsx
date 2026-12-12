import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Ban, Plus, Trash2, Unlock } from 'lucide-react'
import { del, get } from '../api'
import type { IPRule, Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, until } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, IconButton, Load, PageHeader, SelectField, TextField, errText, useToast } from '../ui'

type Form = IPRule & { hours?: string }

export default function IPRules() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useList<IPRule>('ip-rules')
  const sites = useList<Site>('sites')
  const bans = useQuery({ queryKey: ['engine', 'bans'], queryFn: () => get<{ ip: string; siteId?: string; reason: string; expiresAt: string }[]>('/engine/bans'), refetchInterval: 10000, retry: false })
  const [edit, setEdit] = useState<Res<Form> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<IPRule> | null>(null)
  const lift = useMutation({ mutationFn: (ip: string) => del('/engine/bans/' + encodeURIComponent(ip)), onSuccess: () => (qc.invalidateQueries({ queryKey: ['engine', 'bans'] }), toast('Ban lifted.')), onError: (e) => toast(errText(e), 'bad') })
  const siteName = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <>
      <PageHeader title="IP rules" description="Always allow or always block an address or a range. These take effect at once, without publishing. An allow rule also skips the firewall and rate limits for that address." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add rule</Button> : undefined} />
      <Card pad={false} className="mb-4">
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<IPRule>>
              rows={rows}
              rowKey={(r) => r.id}
              search={(r) => r.data.cidr + ' ' + r.data.reason}
              empty={<EmptyState icon={Ban} title="No IP rules" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add rule</Button> : undefined} />}
              columns={[
                { key: 'cidr', header: 'Address or range', sort: (r) => r.data.cidr, cell: (r) => <span className="font-mono text-[13px]">{r.data.cidr}</span> },
                { key: 'action', header: 'Action', cell: (r) => (r.data.action === 'deny' ? <Badge tone="bad">Block</Badge> : <Badge tone="ok">Allow</Badge>) },
                { key: 'scope', header: 'Applies to', cell: (r) => (r.data.siteId ? siteName(r.data.siteId) : 'All websites'), hideBelow: 'md' },
                { key: 'exp', header: 'Ends', cell: (r) => (r.data.expiresAt ? (new Date(r.data.expiresAt) < new Date() ? <Badge tone="muted">Ended</Badge> : <span title={fmtDate(r.data.expiresAt)}>{until(r.data.expiresAt)}</span>) : 'Never') },
                { key: 'why', header: 'Reason', cell: (r) => r.data.reason || <span className="text-muted">—</span>, hideBelow: 'md' },
                { key: 'by', header: 'Added by', cell: (r) => r.data.createdBy, hideBelow: 'lg' },
                { key: 'act', header: '', align: 'right', cell: (r) => canWrite ? <IconButton icon={Trash2} label="Delete rule" onClick={() => setRemove(r)} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <Card pad={false} title="Automatic bans" icon={Ban}>
        <p className="border-b border-line px-4 py-2.5 text-[13px] text-muted">Addresses the engine shut out because they kept getting blocked. Bans end by themselves; they are not part of the configuration.</p>
        {bans.error ? <p className="p-6 text-center text-muted">The engine is not reachable, so its bans cannot be listed.</p> : (
          <Load q={bans}>
            {(rows) => (
              <DataTable
                rows={rows}
                rowKey={(b) => b.ip + (b.siteId ?? '')}
                empty={<p className="p-8 text-center text-muted">No address is banned right now.</p>}
                columns={[
                  { key: 'ip', header: 'Address', cell: (b) => <span className="font-mono text-[13px]">{b.ip}</span> },
                  { key: 'why', header: 'Reason', cell: (b) => b.reason },
                  { key: 'site', header: 'Website', cell: (b) => (b.siteId ? siteName(b.siteId) : 'All'), hideBelow: 'md' },
                  { key: 'end', header: 'Ends', cell: (b) => until(b.expiresAt) },
                  { key: 'act', header: '', align: 'right', cell: (b) => canWrite ? <Button small icon={Unlock} onClick={() => lift.mutate(b.ip)}>Lift</Button> : null },
                ]}
              />
            )}
          </Load>
        )}
      </Card>
      <EditDialog<Form> kind="ip-rules" item={edit} blank={{ cidr: '', action: 'deny', siteId: '', reason: '', expiresAt: null, hours: '0' }} noun="IP rule" onClose={() => setEdit(null)}>
        {(v, set) => (
          <>
            <TextField label="Address or range" name="cidr" hint="A single address such as 203.0.113.7, or a range such as 203.0.113.0/24. IPv6 works too." value={v.cidr} onChange={(x) => set({ cidr: x })} mono autoFocus />
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="Action" value={v.action} onChange={(x) => set({ action: x as 'allow' | 'deny' })} options={[{ value: 'deny', label: 'Block' }, { value: 'allow', label: 'Always allow' }]} />
              <SelectField label="Applies to" value={v.siteId} onChange={(x) => set({ siteId: x })} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))]} />
            </div>
            <SelectField
              label="Ends"
              value={v.hours ?? '0'}
              onChange={(x) => set({ hours: x, expiresAt: x === '0' ? null : new Date(Date.now() + Number(x) * 3600000).toISOString() })}
              options={[{ value: '0', label: 'Never' }, { value: '1', label: 'In 1 hour' }, { value: '24', label: 'In 1 day' }, { value: '168', label: 'In 7 days' }, { value: '720', label: 'In 30 days' }]}
            />
            <TextField label="Reason" hint="For your team; shown in this list." value={v.reason} onChange={(x) => set({ reason: x })} />
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="ip-rules" item={remove} noun="IP rule" onClose={() => setRemove(null)}>The rule stops applying at once.</DeleteDialog>
    </>
  )
}
