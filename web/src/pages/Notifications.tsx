import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bell, CheckCheck, Mail, Pencil, Plus, Send, Trash2, Webhook } from 'lucide-react'
import { get, post } from '../api'
import type { Channel, Res } from '../api'
import { useAuth, useList } from '../data'
import { ago, fmtDate, utc } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { Badge, Button, Card, Choice, SearchBox, Select, DataTable, EmptyState, ListField, Load, NumberField, PageHeader, RowMenu, SecretField, SelectField, Tabs, TextField, Toggle, errText, useToast } from '../ui'

type Note = { id: number; time: string; severity: string; kind: string; title: string; body: string; read: boolean }
type Delivery = { id: number; time: string; channel: string; kind: string; title: string; severity: string; status: string; attempts: number; error: string }
const kindsOf: Record<string, string> = { certificate: 'Certificates', upstream: 'Upstream servers', engine: 'Engine', security: 'Security', backup: 'Backups', config: 'Configuration', system: 'System', traffic: 'Traffic', deploy: 'Deployments' }
const sevTone = (s: string) => (s === 'critical' ? 'bad' : s === 'warning' ? 'warn' : 'info') as 'bad' | 'warn' | 'info'
const blank: Channel = { name: '', type: 'ntfy', enabled: true, minSeverity: 'warning', kinds: [], ntfy: { url: 'https://ntfy.sh', topic: '', token: '' }, smtp: null, webhook: null }

export default function Notifications() {
  const { isAdmin } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const requested = params.get('tab')
  const tab = isAdmin && (requested === 'channels' || requested === 'deliveries') ? requested : 'inbox'
  const fromSettings = params.get('from') === 'settings'
  const setTab = (tab: string) => setParams(fromSettings ? { tab, from: 'settings' } : { tab })
  const crumb = tab === 'channels' ? 'Notification channels' : tab === 'deliveries' ? 'Delivery history' : 'Notifications'
  const [filter, setFilter] = useState('')
  const [query, setQuery] = useState('')
  const inbox = useQuery({ queryKey: ['notifications', 'list'], queryFn: () => get<{ items: Note[]; unread: number }>('/notifications?limit=200') })
  const channels = useList<Channel>('channels', isAdmin)
  const deliveries = useQuery({ queryKey: ['notifications', 'deliveries'], queryFn: () => get<Delivery[]>('/deliveries?limit=200'), enabled: isAdmin && tab === 'deliveries', refetchInterval: 10000 })
  const [edit, setEdit] = useState<Res<Channel> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Channel> | null>(null)
  const notes = (inbox.data?.items ?? []).filter(n => (!filter || (filter === 'unread' ? !n.read : n.severity === filter))
    && [n.title,n.body,kindsOf[n.kind]].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  const markRead = useMutation({ mutationFn: () => post('/notifications/read'), onSuccess: () => qc.invalidateQueries({ queryKey: ['notifications'] }) })
  const test = useMutation({ mutationFn: (id: string) => post(`/channels/${id}/test`), onSuccess: () => toast('Test message sent.'), onError: (e) => toast(errText(e), 'bad') })
  return (
    <>
      <PageHeader title="Notifications" crumbs={fromSettings ? [{ label: 'Settings', to: '/settings' }, { label: crumb }] : undefined} description="What needs your attention: certificates about to expire, servers that went down, failed backups. Channels send the same messages to you outside the console." actions={tab === 'inbox' && inbox.data?.unread ? <Button icon={CheckCheck} onClick={() => markRead.mutate()}>Mark all as read</Button> : tab === 'channels' && isAdmin ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add channel</Button> : undefined} />
      <Tabs value={tab} onChange={setTab} tabs={[{ id: 'inbox', label: 'Inbox', count: inbox.data?.unread || undefined }, ...(isAdmin ? [{ id: 'channels' as const, label: 'Channels' }, { id: 'deliveries' as const, label: 'Delivery history' }] : [])]} />
      {tab === 'inbox' ? (
        <Card pad={false}>
          {!!inbox.data?.items.length && <div className="flex flex-wrap items-center gap-3 border-b border-line p-4">
            <SearchBox value={query} onChange={setQuery} placeholder="Search notifications" className="w-72"/>
            <Select label="Show notifications" value={filter} onChange={setFilter} options={[
              {value:'', label:'All notifications'}, {value:'unread', label:'Unread'}, {value:'critical', label:'Critical'}, {value:'warning',label:'Warnings'}, {value:'info',label:'Information'}
            ]}/>
            {(query || filter) && <Button small onClick={() => { setQuery(''); setFilter('') }}>Reset</Button>}
            <span className="ml-auto text-[13px] text-muted">{notes.length} of {inbox.data.items.length}</span>
          </div>}
          <Load q={inbox}>
            {(d) => d.items.length === 0 ? <EmptyState icon={Bell} title="Nothing to report">Notifications appear here when something needs attention. Thresholds are under Settings, Alerts.</EmptyState> : (
              <ul className="divide-y divide-line/60">
                {!notes.length && <li className="p-6 text-center text-muted">No matching notifications.</li>}
                {notes.map((n) => (
                  <li key={n.id} className="flex items-start gap-3 px-4 py-3">
                    <Badge tone={sevTone(n.severity)}>{n.severity === 'critical' ? 'Critical' : n.severity === 'warning' ? 'Warning' : 'Info'}</Badge>
                    <div className="min-w-0 flex-1">
                      <div className={n.read ? '' : 'font-semibold'}>{n.title}{n.read ? null : <span className="sr-only"> (unread)</span>}</div>
                      {n.body ? <div className="mt-0.5 text-[13px] whitespace-pre-wrap text-muted">{n.body}</div> : null}
                      <div className="mt-0.5 text-[12px] text-muted">{kindsOf[n.kind] ?? n.kind}</div>
                    </div>
                    <span className="shrink-0 text-[12px] text-muted" title={utc(n.time)}>{ago(n.time)}</span>
                  </li>
                ))}
              </ul>
            )}
          </Load>
        </Card>
      ) : null}
      {tab === 'channels' ? (
        <Card pad={false}>
          <Load q={channels}>
            {(rows) => (
              <DataTable<Res<Channel>>
                rows={rows}
                searchHint="Search channels"
                search={r => r.name}
                filters={{ 'All methods': r => r.data.type === 'smtp' ? 'Email' : r.data.type, 'All states': r => r.data.enabled ? 'On' : 'Off' }}
                rowKey={(r) => r.id}
                onRowClick={setEdit}
                empty={<EmptyState icon={Send} title="No channels" action={<Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add channel</Button>}>Without a channel, notifications only show in this inbox.</EmptyState>}
                columns={[
                  { key: 'name', header: 'Channel', sort: r => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
                  { key: 'type', header: 'Sends by', cell: (r) => ({ smtp: 'Email', ntfy: 'ntfy push', webhook: 'Webhook' })[r.data.type] },
                  { key: 'sev', header: 'From severity', cell: (r) => ({ info: 'Everything', warning: 'Warnings and critical', critical: 'Critical only' } as Record<string, string>)[r.data.minSeverity], hideBelow: 'md' },
                  { key: 'kinds', header: 'About', cell: (r) => (r.data.kinds?.length ? r.data.kinds.map((k) => kindsOf[k] ?? k).join(', ') : 'Everything'), hideBelow: 'md' },
                  { key: 'state', header: 'State', cell: (r) => (r.data.enabled ? <Badge tone="ok">On</Badge> : <Badge tone="muted">Off</Badge>) },
                  { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => <RowMenu items={[{ label: 'Send a test message', icon: Send, onClick: () => test.mutate(r.id) }, { label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> },
                ]}
              />
            )}
          </Load>
        </Card>
      ) : null}
      {tab === 'deliveries' ? (
        <Card pad={false}>
          <Load q={deliveries}>
            {(rows) => (
              <DataTable<Delivery>
                rows={rows}
                searchHint="Search deliveries"
                search={r => [r.channel,r.title,r.error].join(' ')}
                filters={{ 'All results': r => r.status, 'All channels': r => r.channel }}
                rowKey={(r) => r.id}
                empty={<p className="p-8 text-center text-muted">Nothing has been sent yet.</p>}
                columns={[
                  { key: 't', header: 'Time', sort: r => r.time, cell: (r) => <span title={utc(r.time)}>{fmtDate(r.time)}</span> },
                  { key: 'c', header: 'Channel', cell: (r) => r.channel },
                  { key: 'm', header: 'Message', cell: (r) => r.title },
                  { key: 's', header: 'State', cell: (r) => (r.status === 'sent' ? <Badge tone="ok">Sent</Badge> : r.status === 'failed' ? <Badge tone="bad" title={r.error}>Failed</Badge> : <Badge tone="info" title={r.error}>Retrying ({r.attempts})</Badge>) },
                  { key: 'e', header: 'Problem', cell: (r) => (r.error ? <span className="text-[13px] text-muted">{r.error}</span> : '—'), hideBelow: 'md' },
                ]}
              />
            )}
          </Load>
        </Card>
      ) : null}
      <EditDialog kind="channels" item={edit} blank={blank} noun="notification channel" onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <Choice label="Send by" value={v.type} columns={3} onChange={(t) => set({ type: t, smtp: t === 'smtp' ? (v.smtp ?? { host: '', port: 587, security: 'starttls', username: '', password: '', from: '', to: [] }) : null, ntfy: t === 'ntfy' ? (v.ntfy ?? { url: 'https://ntfy.sh', topic: '', token: '' }) : null, webhook: t === 'webhook' ? (v.webhook ?? { url: '', secret: '' }) : null })} options={[
              { value: 'ntfy', icon: Bell, title: 'ntfy', text: 'Push to your phone.' }, { value: 'smtp', icon: Mail, title: 'Email', text: 'Through your mail server.' }, { value: 'webhook', icon: Webhook, title: 'Webhook', text: 'JSON to your own address.' },
            ]} />
            {v.type === 'ntfy' && v.ntfy ? (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <TextField label="Server" name="ntfy.url" hint="ntfy.sh, or your own ntfy server." value={v.ntfy.url} onChange={(x) => set({ ntfy: { ...v.ntfy!, url: x } })} mono />
                  <TextField label="Topic" name="ntfy.topic" hint="On a public server, anyone who knows the topic can read it: pick a long random one." value={v.ntfy.topic} onChange={(x) => set({ ntfy: { ...v.ntfy!, topic: x } })} mono />
                </div>
                <SecretField label="Access token (optional)" isSet={v.ntfy.tokenSet} value={v.ntfy.token} onChange={(x) => set({ ntfy: { ...v.ntfy!, token: x } })} />
              </>
            ) : null}
            {v.type === 'smtp' && v.smtp ? (
              <>
                <div className="grid gap-4 sm:grid-cols-[1fr_100px_170px]">
                  <TextField label="Mail server" name="smtp.host" value={v.smtp.host} onChange={(x) => set({ smtp: { ...v.smtp!, host: x } })} mono />
                  <NumberField label="Port" value={v.smtp.port} onChange={(x) => set({ smtp: { ...v.smtp!, port: x } })} />
                  <SelectField label="Encryption" value={v.smtp.security} onChange={(x) => set({ smtp: { ...v.smtp!, security: x, port: x === 'tls' ? 465 : x === 'starttls' ? 587 : v.smtp!.port } })} options={[{ value: 'starttls', label: 'STARTTLS' }, { value: 'tls', label: 'TLS' }, { value: 'none', label: 'None (unsafe)' }]} />
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <TextField label="Username" value={v.smtp.username} onChange={(x) => set({ smtp: { ...v.smtp!, username: x } })} autoComplete="off" />
                  <SecretField label="Password" isSet={v.smtp.passwordSet} value={v.smtp.password} onChange={(x) => set({ smtp: { ...v.smtp!, password: x } })} />
                </div>
                <TextField label="From" name="smtp.from" value={v.smtp.from} onChange={(x) => set({ smtp: { ...v.smtp!, from: x } })} placeholder="wabby@example.com" />
                <ListField label="To" name="smtp.to" value={v.smtp.to} onChange={(x) => set({ smtp: { ...v.smtp!, to: x } })} rows={2} mono={false} />
              </>
            ) : null}
            {v.type === 'webhook' && v.webhook ? (
              <>
                <TextField label="Address" name="webhook.url" value={v.webhook.url} onChange={(x) => set({ webhook: { ...v.webhook!, url: x } })} placeholder="https://example.com/hooks/wabby" mono />
                <SecretField label="Signing secret (optional)" hint={v.webhook.secretSet ? undefined : 'With a secret, each message carries an X-Wabby-Signature header (HMAC-SHA256 of the body) so the receiver can check it came from Wabby.'} isSet={v.webhook.secretSet} value={v.webhook.secret} onChange={(x) => set({ webhook: { ...v.webhook!, secret: x } })} />
              </>
            ) : null}
            <SelectField label="Send from severity" value={v.minSeverity} onChange={(x) => set({ minSeverity: x })} options={[{ value: 'info', label: 'Everything, including information' }, { value: 'warning', label: 'Warnings and critical' }, { value: 'critical', label: 'Critical only' }]} />
            <fieldset>
              <legend className="mb-1.5 text-[12px] font-medium text-muted">About (none ticked means everything)</legend>
              <div className="grid grid-cols-2 gap-x-4 gap-y-1.5 sm:grid-cols-3">
                {Object.entries(kindsOf).map(([k, label]) => (
                  <label key={k} className="flex items-center gap-2">
                    <input type="checkbox" checked={v.kinds?.includes(k) ?? false} onChange={(e) => set({ kinds: e.target.checked ? [...(v.kinds ?? []), k] : (v.kinds ?? []).filter((x) => x !== k) })} />
                    {label}
                  </label>
                ))}
              </div>
            </fieldset>
            <Toggle label="Enabled" checked={v.enabled} onChange={(x) => set({ enabled: x })} />
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="channels" item={remove} noun="notification channel" onClose={() => setRemove(null)} />
    </>
  )
}
