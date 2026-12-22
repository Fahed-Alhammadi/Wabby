import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Ban, Pencil, Plus, Trash2, Unlock } from 'lucide-react'
import { del, get } from '../api'
import type { IPRule, Profile, Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, until } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { Button, Card, DataTable, EmptyState, Field, IconButton, Load, PageHeader, SelectField, TextField, Toggle, errText, useToast } from '../ui'
import { Link } from 'react-router-dom'
import { Status } from '../status'
import { ListSelect, useIPLists } from '../iplists'
import { Segmented } from '../pick'

type Form = IPRule & { hours?: string; target?: 'cidr' | 'list'; scope?: 'all' | 'site' | 'profile' }

export default function IPRules() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useList<IPRule>('ip-rules')
  const sites = useList<Site>('sites')
  const profiles = useList<Profile>('profiles')
  const lists = useIPLists()
  const bans = useQuery({ queryKey: ['engine', 'bans'], queryFn: () => get<{ ip: string; siteId?: string; reason: string; expiresAt: string }[]>('/engine/bans'), refetchInterval: 10000, retry: false })
  const [edit, setEdit] = useState<Res<Form> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<IPRule> | null>(null)
  // An IPv6 ban covers a range. Any address in it lifts the ban, and an encoded slash would be refused when the console is opened through Wabby.
  const lift = useMutation({ mutationFn: (ip: string) => del('/engine/bans/' + encodeURIComponent(ip.split('/')[0])), onSuccess: () => (qc.invalidateQueries({ queryKey: ['engine', 'bans'] }), toast('Ban lifted.')), onError: (e) => toast(errText(e), 'bad') })
  const siteName = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  const profileName = (id: string) => profiles.data?.find((p) => p.id === id)?.name ?? id
  const listName = (id: string) => lists.data?.find((l) => l.id === id)?.name ?? 'Deleted list'
  const what = (r: IPRule) => (r.listId ? `List: ${listName(r.listId)}` : r.cidr)
  const scope = (r: IPRule) => (r.siteId ? siteName(r.siteId) : r.profileId ? `Profile: ${profileName(r.profileId)}` : 'All websites')
  return (
    <>
      <PageHeader title="IP rules" description="Always allow or always block an address, a range or a whole IP list. These take effect at once, without publishing. An allow rule skips bans, custom rules, country and bot checks and rate limits for that address. It skips the firewall only if you switch that on, for addresses you trust such as your own network." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add rule</Button> : undefined} />
      <Card pad={false} className="mb-4">
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<IPRule>>
              rows={rows}
              searchHint="Search address or reason"
              filters={{ 'All actions': r => r.data.action === 'deny' ? 'Block' : 'Allow', 'All scopes': r => scope(r.data), 'All durations': r => !r.data.expiresAt ? 'Permanent' : new Date(r.data.expiresAt) < new Date() ? 'Expired' : 'Temporary' }}
              rowKey={(r) => r.id}
              search={(r) => what(r.data) + ' ' + r.data.reason}
              onRowClick={canWrite ? (r) => setEdit(r) : undefined}
              empty={<EmptyState icon={Ban} title="No IP rules" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add rule</Button> : undefined} />}
              columns={[
                { key: 'cidr', header: 'Address, range or list', sort: (r) => what(r.data), cell: (r) => r.data.listId ? <span className="font-medium">{listName(r.data.listId)}</span> : <span className="font-mono text-[13px]">{r.data.cidr}</span> },
                { key: 'action', header: 'Action', cell: (r) => (r.data.action === 'deny' ? <span className="inline-flex flex-wrap items-center gap-3"><Status of="blocked">Block</Status>{r.data.drop ? <Status of="critical">Drop connection</Status> : null}</span> : <span className="inline-flex flex-wrap items-center gap-3"><Status of="allowed" />{r.data.skipFirewall ? <Status of="unprotected">No firewall</Status> : null}</span>) },
                { key: 'scope', header: 'Applies to', cell: (r) => scope(r.data), hideBelow: 'md' },
                { key: 'exp', header: 'Ends', cell: (r) => (r.data.expiresAt ? (new Date(r.data.expiresAt) < new Date() ? <Status of="ended" /> : <span title={fmtDate(r.data.expiresAt)}>{until(r.data.expiresAt)}</span>) : 'Never') },
                { key: 'why', header: 'Reason', cell: (r) => r.data.reason || <span className="text-muted">—</span>, hideBelow: 'md' },
                { key: 'by', header: 'Added by', cell: (r) => r.data.createdBy, hideBelow: 'lg' },
                { key: 'act', header: '', align: 'right', cell: (r) => canWrite ? <span className="inline-flex gap-1"><IconButton icon={Pencil} label={`Edit rule ${what(r.data)}`} onClick={() => setEdit(r)} /><IconButton icon={Trash2} label={`Delete rule ${what(r.data)}`} onClick={() => setRemove(r)} /></span> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <Card pad={false} title="Automatic bans" icon={Ban}>
        <p className="border-b border-line px-4 py-2.5 text-[13px] text-muted">Addresses the engine shut out because they kept getting blocked. An IPv6 ban covers the visitor's whole /64 range. Bans end by themselves; they are not part of the configuration.</p>
        {bans.error ? <p className="p-6 text-center text-muted">The engine is not reachable, so its bans cannot be listed.</p> : (
          <Load q={bans}>
            {(rows) => (
              <DataTable
                rows={rows}
                searchHint="Search bans by address or reason"
                search={b => b.ip + ' ' + b.reason}
                filters={{ 'All scopes': b => b.siteId ? siteName(b.siteId) : 'Global' }}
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
      <EditDialog<Form> kind="ip-rules" item={edit} blank={{ cidr: '', listId: '', action: 'deny', siteId: '', profileId: '', reason: '', expiresAt: null, skipFirewall: false, drop: false }} noun="IP rule" onClose={() => setEdit(null)}>
        {(v, set) => {
          const target = v.target ?? (v.listId ? 'list' : 'cidr')
          const where = v.scope ?? (v.siteId ? 'site' : v.profileId ? 'profile' : 'all')
          return (
          <>
            <div>
              <div className="mb-1.5 text-[13px] font-medium">Rule for</div>
              <Segmented label="Rule for" value={target} onChange={(t) => set(t === 'list' ? { target: t, cidr: '' } : { target: t, listId: '' })} options={[{ value: 'cidr', label: 'An address or range' }, { value: 'list', label: 'An IP list' }]} />
            </div>
            {target === 'cidr' ? (
              <TextField label="Address or range" name="cidr" hint="A single address such as 203.0.113.7, or a range such as 203.0.113.0/24. IPv6 works too." value={v.cidr} onChange={(x) => set({ cidr: x })} mono autoFocus />
            ) : (
              <Field label="IP list" name="listId" hint={<>Every address in the list. A typed address or range always counts before a list. Lists are kept under <Link className="text-primary-ink hover:underline" to="/security/lists">Security, IP lists</Link>.</>}>
                {(a) => <ListSelect {...a} label="IP list" value={v.listId ?? ''} onChange={(x) => set({ listId: x })} />}
              </Field>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="Action" value={v.action} onChange={(x) => set({ action: x as 'allow' | 'deny', ...(x === 'allow' ? { drop: false } : { skipFirewall: false }) })} options={[{ value: 'deny', label: 'Block' }, { value: 'allow', label: 'Always allow' }]} />
              <SelectField label="Applies to" value={where} onChange={(x) => set({ scope: x as Form['scope'], siteId: x === 'site' ? v.siteId : '', profileId: x === 'profile' ? v.profileId : '', ...(x !== 'all' ? { drop: false } : {}) })} options={[{ value: 'all', label: 'All websites' }, { value: 'site', label: 'One website' }, { value: 'profile', label: 'Websites with a security profile' }]} />
            </div>
            {where === 'site' ? <SelectField label="Website" name="siteId" value={v.siteId} onChange={(x) => set({ siteId: x })} placeholder="Choose a website…" options={(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))} /> : null}
            {where === 'profile' ? <SelectField label="Security profile" name="profileId" hint="Websites and routes that use this profile." value={v.profileId ?? ''} onChange={(x) => set({ profileId: x })} placeholder="Choose a profile…" options={(profiles.data ?? []).map((p) => ({ value: p.id, label: p.name }))} /> : null}
            <SelectField
              label="Ends"
              value={v.hours ?? (v.expiresAt ? 'keep' : '0')}
              onChange={(x) => x !== 'keep' && set({ hours: x, expiresAt: x === '0' ? null : new Date(Date.now() + Number(x) * 3600000).toISOString() })}
              options={[...(v.expiresAt && !v.hours ? [{ value: 'keep', label: `As set: ${fmtDate(v.expiresAt)}` }] : []), { value: '0', label: 'Never' }, { value: '1', label: 'In 1 hour' }, { value: '24', label: 'In 1 day' }, { value: '168', label: 'In 7 days' }, { value: '720', label: 'In 30 days' }]}
            />
            {v.action === 'allow' ? (
              <Toggle
                label="Also skip the firewall"
                hint="Only for addresses you trust, such as your own network or VPN. Requests from them are not checked for attacks, so a hacked device there could reach your apps unchecked. Sign-in protection still applies."
                checked={!!v.skipFirewall}
                onChange={(x) => set({ skipFirewall: x })}
              />
            ) : null}
            {v.action === 'deny' && where === 'all' ? (
              <Toggle
                label="Drop the connection"
                hint="Close the connection as soon as it opens, before any TLS or HTTP: no answer and no access log line, the least work for the server. Use it for floods and known attackers. An allow rule for the same address, at any scope, still wins."
                checked={!!v.drop}
                onChange={(x) => set({ drop: x })}
              />
            ) : null}
            <TextField label="Reason" hint="For your team; shown in this list." value={v.reason} onChange={(x) => set({ reason: x })} />
          </>
          )
        }}
      </EditDialog>
      <DeleteDialog kind="ip-rules" item={remove} noun="IP rule" onClose={() => setRemove(null)}>The rule stops applying at once.</DeleteDialog>
    </>
  )
}
