import { gloss } from '../CategoryIcon'
import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Archive, Bell, CheckCheck, ChartNoAxesColumn, Check, Cpu, GitBranch, History, Info, ListChecks, Lock, Mail, OctagonAlert, Pencil, Plus, Send, Server, Settings2, ShieldAlert, Trash2, TriangleAlert, Webhook } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, post } from '../api'
import type { Channel, Res } from '../api'
import { useAuth, useList } from '../data'
import { cls, fmtDate, utc } from '../lib'
import type { Tone } from '../CategoryIcon'
import { DeleteDialog, EditDialog } from '../parts'
import { Button, Card, Choice, SearchBox, Select, DataTable, EmptyState, ListField, Load, NumberField, PageHeader, RowMenu, SecretField, SelectField, Tabs, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'
import { Day, Moment, byDay } from './Audit'

type Note = { id: number; time: string; severity: string; kind: string; title: string; body: string; read: boolean }
type Delivery = { id: number; time: string; channel: string; kind: string; title: string; severity: string; status: string; attempts: number; error: string }
const kindsOf: Record<string, string> = { certificate: 'Certificates', upstream: 'Upstream servers', engine: 'Engine', security: 'Security', backup: 'Backups', config: 'Configuration', system: 'System', traffic: 'Traffic', deploy: 'Deployments', iplist: 'IP lists' }
const kindLook: Record<string, [LucideIcon, Tone]> = {
  certificate: [Lock, 'green'], upstream: [Server, 'purple'], engine: [Cpu, 'blue'], security: [ShieldAlert, 'red'], backup: [Archive, 'indigo'], config: [History, 'indigo'],
  system: [Settings2, 'slate'], traffic: [ChartNoAxesColumn, 'blue'], deploy: [GitBranch, 'teal'], iplist: [ListChecks, 'red'],
}
const methods: Record<Channel['type'], { icon: LucideIcon; name: string; tone: Tone }> = { ntfy: { icon: Bell, name: 'ntfy push', tone: 'orange' }, smtp: { icon: Mail, name: 'Email', tone: 'blue' }, webhook: { icon: Webhook, name: 'Webhook', tone: 'purple' } }
const severities: Record<string, string> = { info: 'Everything', warning: 'Warnings and critical', critical: 'Critical only' }
const goesTo = (c: Channel) => (c.type === 'ntfy' ? c.ntfy?.topic : c.type === 'smtp' ? c.smtp?.to?.join(', ') : c.webhook?.url) ?? ''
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
  const [channelQuery, setChannelQuery] = useState('')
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
      <PageHeader title="Notifications" crumbs={fromSettings ? [{ label: 'Settings', to: '/settings' }, { label: crumb }] : undefined} description="What needs your attention, such as an expiring certificate, a server that is down or a failed backup. Channels send the same messages to you outside the console." actions={tab === 'inbox' && inbox.data?.unread ? <Button icon={CheckCheck} onClick={() => markRead.mutate()}>Mark all as read</Button> : tab === 'channels' && isAdmin ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add channel</Button> : undefined} />
      <Tabs value={tab} onChange={setTab} tabs={[{ id: 'inbox', label: 'Inbox', icon: Bell, count: inbox.data?.unread || undefined }, ...(isAdmin ? [{ id: 'channels' as const, label: 'Channels', icon: Send }, { id: 'deliveries' as const, label: 'Delivery history', icon: History }] : [])]} />
      {tab === 'inbox' ? (
        <>
          {!!inbox.data?.items.length && <div className="mb-6 flex flex-wrap items-center gap-2.5">
            <SearchBox value={query} onChange={setQuery} placeholder="Search notifications" className="w-full sm:w-80" />
            <Select small label="Show notifications" value={filter} onChange={setFilter} options={[
              { value: '', label: 'All notifications' }, { value: 'unread', label: 'Unread' }, { value: 'critical', label: 'Critical' }, { value: 'warning', label: 'Warnings' }, { value: 'info', label: 'Information' },
            ]} />
            {(query || filter) && <Button small variant="ghost" onClick={() => { setQuery(''); setFilter('') }}>Reset</Button>}
            <span className="ml-auto text-[13px] text-muted tnum" role="status">{notes.length} of {inbox.data.items.length}</span>
          </div>}
          <Load q={inbox}>
            {(d) => d.items.length === 0 ? <Card><EmptyState icon={Bell} title="Nothing to report">Notifications appear here when something needs attention. Thresholds are under Settings, Alerts.</EmptyState></Card>
              : !notes.length ? <Card><p className="p-4 text-center text-muted">No matching notifications.</p></Card>
              : byDay(notes, (n) => n.time).map((day) => (
                <Day key={day.key} when={day.when}>
                  {day.rows.map((n) => {
                    const [Icon, tone] = kindLook[n.kind] ?? [Info, 'blue']
                    const bad = n.severity === 'critical'
                    const loud = bad || n.severity === 'warning'
                    return (
                      <Moment key={n.id} time={n.time} icon={Icon} tone={bad ? 'red' : loud ? 'amber' : tone} strong={loud && !n.read} side={loud ? <Status of={bad ? 'critical' : 'warning'} /> : <span className="sr-only">Info</span>}>
                        <div className={cls('[overflow-wrap:anywhere]', n.read ? 'text-ink/85' : 'font-semibold')}>
                          {n.read ? null : <><span className="mr-2 mb-px inline-block size-2 rounded-full bg-primary-ink" aria-hidden /><span className="sr-only">Unread: </span></>}{n.title}
                        </div>
                        <div className="text-[13px] whitespace-pre-wrap text-muted [overflow-wrap:anywhere]">{[kindsOf[n.kind] ?? n.kind, n.body].filter(Boolean).join(' · ')}</div>
                      </Moment>
                    )
                  })}
                </Day>
              ))}
          </Load>
        </>
      ) : null}
      {tab === 'channels' ? (
        <Load q={channels}>
          {(rows) => rows.length === 0 ? <Card><EmptyState icon={Send} title="No channels" action={<Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add channel</Button>}>Without a channel, notifications only show in this inbox.</EmptyState></Card> : (
            <>
              {rows.length > 5 ? <SearchBox value={channelQuery} onChange={setChannelQuery} placeholder="Search channels" className="mb-4 w-full sm:w-80" /> : null}
              <ul className="w-rows overflow-hidden rounded-card border border-line bg-surface shadow-card">
                {rows.filter((r) => [r.name, methods[r.data.type].name, goesTo(r.data)].join(' ').toLowerCase().includes(rows.length > 5 ? channelQuery.trim().toLowerCase() : '')).map((r) => {
                  const m = methods[r.data.type]
                  return (
                    <li key={r.id} className="cursor-pointer flex-wrap transition-colors hover:bg-raised/40" onClick={(e) => !(e.target as HTMLElement).closest('button,a,[role=menu]') && setEdit(r)}>
                      <span className={cls('grid size-10 shrink-0 place-items-center rounded-[11px]', r.data.enabled ? 'w-gloss' : 'bg-raised text-muted')} style={r.data.enabled ? gloss(m.tone) : undefined} aria-hidden><m.icon size={18} /></span>
                      <div className="min-w-0 flex-1 md:flex md:items-center md:gap-6">
                        <div className="min-w-0 md:w-2/5">
                          <button type="button" className="block max-w-full truncate text-[15px] font-semibold hover:underline" onClick={() => setEdit(r)}>{r.name}</button>
                          <div className="w-hint truncate">{[m.name, goesTo(r.data)].filter(Boolean).join(' · ')}</div>
                        </div>
                        <div className="min-w-0 flex-1">
                          <div className="font-medium">{severities[r.data.minSeverity]}</div>
                          <div className="w-hint">{r.data.kinds?.length ? 'About ' + r.data.kinds.map((k) => kindsOf[k] ?? k).join(', ') : 'About every subject'}</div>
                        </div>
                      </div>
                      <Status of={r.data.enabled ? 'on' : 'off'} />
                      <RowMenu label={`Actions for ${r.name}`} items={[{ label: 'Send a test message', icon: Send, onClick: () => test.mutate(r.id) }, { label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} />
                    </li>
                  )
                })}
              </ul>
            </>
          )}
        </Load>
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
                empty={<EmptyState icon={Send} title="Nothing has been sent yet">Every message a channel sends is listed here, with its result.</EmptyState>}
                columns={[
                  { key: 'm', header: 'Message', cell: (r) => { const [Icon] = kindLook[r.kind] ?? [Info]; return <span className="flex items-center gap-3"><span className="w-tile-icon"><Icon size={17} aria-hidden /></span><span className="min-w-0"><span className="block font-semibold">{r.title}</span><span className="w-hint block">To {r.channel}</span></span></span> } },
                  { key: 's', header: 'State', cell: (r) => <>{r.status === 'sent' ? <Status of="done">Sent</Status> : r.status === 'failed' ? <Status of="failed" title={r.error} /> : <Status of="running" title={r.error}>Retrying ({r.attempts})</Status>}{r.error ? <span className="mt-1 block max-w-[44ch] text-[13px] text-muted [overflow-wrap:anywhere]">{r.error}</span> : null}</> },
                  { key: 't', header: 'Time', sort: r => r.time, cell: (r) => <span className="whitespace-nowrap" title={utc(r.time)}>{fmtDate(r.time)}</span>, hideBelow: 'md' },
                ]}
              />
            )}
          </Load>
        </Card>
      ) : null}
      <EditDialog kind="channels" item={edit} blank={blank} noun="notification channel" icon={Send} onClose={() => setEdit(null)} width={680}>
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
            <Choice label="Send from severity" columns={3} value={v.minSeverity} onChange={(x) => set({ minSeverity: x })} options={[
              { value: 'info', icon: Info, title: 'Everything', text: 'Information too.' }, { value: 'warning', icon: TriangleAlert, title: 'Warnings and critical', text: 'What may need you.' }, { value: 'critical', icon: OctagonAlert, title: 'Critical only', text: 'What cannot wait.' },
            ]} />
            <fieldset>
              <legend className="text-[13.5px] font-medium">About</legend>
              <p className="w-hint mb-2.5">Choose none to be told about everything.</p>
              <div className="flex flex-wrap gap-2">
                {Object.entries(kindsOf).map(([k, label]) => {
                  const [Icon] = kindLook[k]
                  const on = v.kinds?.includes(k) ?? false
                  return (
                    <label key={k} className="w-tile !items-center !gap-2 !rounded-full !px-3.5 !py-1.5 text-[13px] font-medium" data-on={on || undefined}>
                      <input type="checkbox" className="sr-only" checked={on} onChange={(e) => set({ kinds: e.target.checked ? [...(v.kinds ?? []), k] : (v.kinds ?? []).filter((x) => x !== k) })} />
                      {on ? <Check size={15} className="text-primary-ink" aria-hidden /> : <Icon size={15} className="text-muted" aria-hidden />}
                      {label}
                    </label>
                  )
                })}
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
