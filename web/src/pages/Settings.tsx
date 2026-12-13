import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, Route, Routes } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { Archive, Bell, BellRing, ChevronRight, Database, FileInput, Info, KeyRound, Lock, LogIn, Plus, Radio, Save, SlidersHorizontal, Trash2, Users } from 'lucide-react'
import { del, get, post, put } from '../api'
import { invalidateConfig, useAuth } from '../data'
import { ago, clone, cls, fmtDate, roleRank } from '../lib'
import {
  Badge, Button, Card, Choice, Code, ConfirmDialog, CopyButton, DataTable, Dialog, EmptyState, FormErrors, FormSection, ListField, Load, Notice, NumberField, PageHeader,
  SaveError, SecretField, SelectField, TextArea, TextField, Toggle, useToast,
} from '../ui'
import { roleLabel } from './Users'

// ---- the Settings list ----

type Row = { to: string; label: string; detail?: string; icon: LucideIcon; color: string; show?: boolean }

function Rows({ rows }: { rows: Row[] }) {
  const visible = rows.filter((r) => r.show !== false)
  if (!visible.length) return null
  return (
    <div className="overflow-hidden rounded-card border border-line bg-surface">
      {visible.map((r, i) => (
        <Link key={r.to} to={r.to} className={cls('flex items-center gap-3 px-4 py-3 hover:bg-raised', i > 0 && 'border-t border-line/60')}>
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-white" style={{ background: r.color }}><r.icon size={17} aria-hidden /></span>
          <span className="min-w-0 flex-1"><span className="block font-medium">{r.label}</span>{r.detail ? <span className="block truncate text-[13px] text-muted">{r.detail}</span> : null}</span>
          <ChevronRight size={18} className="shrink-0 text-muted" aria-hidden />
        </Link>
      ))}
    </div>
  )
}

function Index() {
  const { user, role, isAdmin, canWrite } = useAuth()
  const initials = (user.name || user.username).split(/\s+/).map((p) => p[0]).slice(0, 2).join('').toUpperCase()
  return (
    <>
      <PageHeader title="Settings" />
      <div className="max-w-[720px] space-y-5">
        <Link to="/settings/account" className="flex items-center gap-4 rounded-card border border-line bg-surface p-4 hover:bg-raised">
          <span className="flex h-14 w-14 shrink-0 items-center justify-center rounded-full bg-primary text-[18px] font-semibold text-white" aria-hidden>{initials}</span>
          <span className="min-w-0 flex-1">
            <span className="block text-[16px] font-semibold">{user.name || user.username}</span>
            <span className="block truncate text-[13px] text-muted">{user.email || user.username} · {roleLabel[role] ?? role}</span>
            <span className="block truncate text-[13px] text-muted">{window.location.host}</span>
          </span>
          <ChevronRight size={18} className="shrink-0 text-muted" aria-hidden />
        </Link>
        <Rows rows={[
          { to: '/settings/general', label: 'Sign-in and sessions', detail: 'Session length, lockout, upload size, public address', icon: SlidersHorizontal, color: '#64748B', show: isAdmin },
          { to: '/settings/engine', label: 'Engine and network', detail: 'Trusted proxies, HTTP/3, limits, access log, CrowdSec', icon: Radio, color: '#2563EB' },
          { to: '/settings/certificates', label: 'Certificates', detail: "Let's Encrypt account and renewal", icon: Lock, color: '#16A34A', show: isAdmin },
        ]} />
        <Rows rows={[
          { to: '/users', label: 'Users', detail: 'Who can sign in, and their roles', icon: Users, color: '#7C3AED', show: isAdmin },
          { to: '/settings/sso', label: 'Single sign-on', detail: 'Sign in through your OpenID Connect provider', icon: LogIn, color: '#0891B2', show: isAdmin },
          { to: '/settings/tokens', label: 'API tokens', detail: 'For scripts and the command line tool', icon: KeyRound, color: '#D97706' },
        ]} />
        <Rows rows={[
          { to: '/settings/alerts', label: 'Alerts', detail: 'When Wabby should notify you', icon: BellRing, color: '#DC2626', show: isAdmin },
          { to: '/notifications', label: 'Notification channels', detail: 'Email, ntfy, webhook', icon: Bell, color: '#EA580C', show: isAdmin },
          { to: '/settings/retention', label: 'Data retention', detail: 'How long statistics, events and the audit log are kept', icon: Database, color: '#0D9488', show: isAdmin },
          { to: '/settings/backups', label: 'Scheduled backups', detail: 'Daily backup and how many to keep', icon: Archive, color: '#4F46E5', show: isAdmin },
        ]} />
        <Rows rows={[{ to: '/settings/import', label: 'Import from another proxy', detail: 'Nginx Proxy Manager, Traefik, Caddy', icon: FileInput, color: '#475569', show: canWrite }]} />
        <Rows rows={[{ to: '/about', label: 'About Wabby', icon: Info, color: '#1D4ED8' }]} />
      </div>
    </>
  )
}

// ---- console settings (stored in the database, applied at once) ----

function ConsoleForm({ title, description, children }: { title: string; description?: string; children: (s: any, set: (patch: any) => void) => ReactNode }) {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['settings'], queryFn: () => get<any>('/settings') })
  const [s, setS] = useState<any>(null)
  useEffect(() => {
    if (q.data) setS(clone(q.data))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings', s), onSuccess: () => (qc.invalidateQueries({ queryKey: ['settings'] }), toast('Settings saved. They apply at once.')) })
  const dirty = s && JSON.stringify(s) !== JSON.stringify(q.data)
  return (
    <>
      <PageHeader title={title} description={description} crumbs={[{ label: 'Settings', to: '/settings' }, { label: title }]} />
      <Load q={q}>
        {() => s ? (
          <FormErrors error={save.error}>
            <Card className="max-w-[860px]">
              {children(s, (patch) => setS((o: any) => ({ ...o, ...patch })))}
              <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save</Button>
                {dirty ? <Button onClick={() => setS(clone(q.data))}>Undo changes</Button> : null}
              </div>
              <div className="mt-3"><SaveError error={save.error} /></div>
            </Card>
          </FormErrors>
        ) : null}
      </Load>
    </>
  )
}

const General = () => (
  <ConsoleForm title="Sign-in and sessions">
    {(s, set) => (
      <>
        <FormSection title="Sessions">
          <NumberField label="Stay signed in for" suffix="hours" min={1} max={2160} hint="After this time without activity you are asked to sign in again." value={s.sessionHours} onChange={(v) => set({ sessionHours: v })} className="max-w-64" />
        </FormSection>
        <FormSection title="Wrong passwords" description="Slows down password guessing. Applies per account and per address.">
          <div className="grid gap-4 sm:grid-cols-2">
            <NumberField label="Lock after failed attempts" min={3} max={50} value={s.loginMaxFailures} onChange={(v) => set({ loginMaxFailures: v })} />
            <NumberField label="Lock for" suffix="min" min={1} max={1440} value={s.lockoutMinutes} onChange={(v) => set({ lockoutMinutes: v })} />
          </div>
        </FormSection>
        <FormSection title="Uploads">
          <NumberField label="Largest upload" suffix="MB" min={1} max={16384} hint="For website files and ZIP releases." value={s.uploadMaxMB} onChange={(v) => set({ uploadMaxMB: v })} className="max-w-64" />
        </FormSection>
        <FormSection title="Address of this console" description="Used in links inside notifications and for single sign-on.">
          <TextField label="Public address" value={s.publicUrl} onChange={(v) => set({ publicUrl: v })} placeholder={window.location.origin} mono />
        </FormSection>
      </>
    )}
  </ConsoleForm>
)

const Acme = () => (
  <ConsoleForm title="Certificates" description="The account Wabby uses to request certificates for websites with HTTPS.">
    {(s, set) => {
      const a = (p: any) => set({ acme: { ...s.acme, ...p } })
      return (
        <>
          <FormSection title="Let's Encrypt account">
            <TextField label="Email address" name="acme.email" type="email" hint="Let's Encrypt writes here only about problems with your certificates." value={s.acme.email} onChange={(v) => a({ email: v })} />
            <Toggle label={<>I agree to the <a className="text-primary-ink hover:underline" href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">Let's Encrypt Subscriber Agreement</a></>} hint="Needed before the first certificate can be requested." checked={s.acme.agreeTos} onChange={(v) => a({ agreeTos: v })} />
          </FormSection>
          <FormSection title="Certificate authority">
            <Choice label="Where certificates come from" value={s.acme.directory} onChange={(v: string) => a({ directory: v })} columns={3} options={[
              { value: 'letsencrypt', title: "Let's Encrypt", text: 'Trusted by every browser.' },
              { value: 'letsencrypt-staging', title: 'Staging', text: 'For testing: untrusted, but no rate limits.' },
              { value: 'custom', title: 'Another ACME service', text: 'ZeroSSL, your own step-ca, …' },
            ]} />
            {s.acme.directory === 'custom' ? <TextField label="Directory address" name="acme.customUrl" value={s.acme.customUrl} onChange={(v) => a({ customUrl: v })} placeholder="https://acme.example.com/directory" mono /> : null}
            <NumberField label="Renew this long before a certificate expires" suffix="days" min={5} max={60} value={s.acme.renewDays} onChange={(v) => a({ renewDays: v })} className="max-w-72" />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const SSO = () => (
  <ConsoleForm title="Single sign-on" description="Let people sign in to this console through an OpenID Connect provider such as Authentik, Keycloak, Pocket ID, Google or Microsoft Entra.">
    {(s, set) => {
      const o = (p: any) => set({ oidc: { ...s.oidc, ...p } })
      const redirect = `${(s.publicUrl || window.location.origin).replace(/\/$/, '')}/api/v1/auth/oidc/callback`
      return (
        <>
          <FormSection title="Provider">
            <Toggle label="Allow single sign-on" checked={s.oidc.enabled} onChange={(v) => o({ enabled: v })} />
            <TextField label="Issuer address" hint="Wabby reads the rest from its /.well-known/openid-configuration." value={s.oidc.issuer} onChange={(v) => o({ issuer: v })} placeholder="https://id.example.com" mono />
            <div className="grid gap-4 sm:grid-cols-2">
              <TextField label="Client ID" value={s.oidc.clientId} onChange={(v) => o({ clientId: v })} mono autoComplete="off" />
              <SecretField label="Client secret" isSet={s.oidc.clientSecretSet} value={s.oidc.clientSecret} onChange={(v) => o({ clientSecret: v })} />
            </div>
            <div>
              <div className="mb-1 text-[12px] font-medium text-muted">Redirect address to enter at the provider</div>
              <div className="flex flex-wrap items-center gap-2"><Code>{redirect}</Code><CopyButton text={redirect} /></div>
            </div>
            <TextField label="Text on the sign-in button" value={s.oidc.buttonLabel} onChange={(v) => o({ buttonLabel: v })} className="max-w-80" />
          </FormSection>
          <FormSection title="Who may sign in" description="A person is matched to a user by their verified email address.">
            <SelectField label="People who are not users yet" name="oidc.defaultRole" value={s.oidc.defaultRole} onChange={(v) => o({ defaultRole: v })} options={[{ value: '', label: 'Are refused (recommended)' }, { value: 'viewer', label: 'Become a viewer' }, { value: 'operator', label: 'Become an operator' }, { value: 'admin', label: 'Become an administrator' }]} hint="With “refused”, add each person under Users first, with their email address." />
            <ListField label="Always administrators" hint="Email addresses that become administrators when they sign in." value={s.oidc.adminEmails} onChange={(v) => o({ adminEmails: v })} mono={false} rows={2} />
            <Notice tone="info">Signing in with a password keeps working, so a broken provider cannot lock you out.</Notice>
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const Alerts = () => (
  <ConsoleForm title="Alerts" description="What creates a notification. Where notifications are sent is set under Notification channels.">
    {(s, set) => {
      const a = (p: any) => set({ alerts: { ...s.alerts, ...p } })
      return (
        <>
          <FormSection title="Availability">
            <Toggle label="An upstream server goes down or comes back" checked={s.alerts.upstreamDown} onChange={(v) => a({ upstreamDown: v })} />
            <Toggle label="The engine is not reachable" checked={s.alerts.engineOffline} onChange={(v) => a({ engineOffline: v })} />
            <NumberField label="Server errors above" suffix="%" min={0} max={100} hint="Share of requests answered with a 5xx status over five minutes. 0 turns this off." value={s.alerts.errorRatePct} onChange={(v) => a({ errorRatePct: v })} className="max-w-64" />
          </FormSection>
          <FormSection title="Certificates and disk">
            <div className="grid gap-4 sm:grid-cols-2">
              <NumberField label="Certificate expires within" suffix="days" min={1} max={60} value={s.alerts.certExpiryDays} onChange={(v) => a({ certExpiryDays: v })} />
              <NumberField label="Free disk space below" suffix="%" min={0} max={90} hint="0 turns this off." value={s.alerts.diskFreePct} onChange={(v) => a({ diskFreePct: v })} />
            </div>
          </FormSection>
          <FormSection title="Security and changes">
            <NumberField label="Blocked requests in five minutes above" min={0} hint="A sudden wave of blocked requests. 0 turns this off." value={s.alerts.securitySpike} onChange={(v) => a({ securitySpike: v })} className="max-w-64" />
            <Toggle label="Repeated failed sign-ins to this console" checked={s.alerts.failedSignIns} onChange={(v) => a({ failedSignIns: v })} />
            <Toggle label="Someone publishes a configuration" checked={s.alerts.configPublished} onChange={(v) => a({ configPublished: v })} />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const Retention = () => (
  <ConsoleForm title="Data retention" description="Older data is removed every night. Shorter periods keep the database small.">
    {(s, set) => {
      const r = (p: any) => set({ retention: { ...s.retention, ...p } })
      return (
        <FormSection title="Keep for">
          <div className="grid gap-4 sm:grid-cols-2">
            <NumberField label="Statistics per minute" suffix="days" min={1} max={90} hint="Used by charts of up to 24 hours." value={s.retention.minuteDays} onChange={(v) => r({ minuteDays: v })} />
            <NumberField label="Statistics per hour" suffix="days" min={7} max={3650} hint="Used by longer charts." value={s.retention.hourDays} onChange={(v) => r({ hourDays: v })} />
            <NumberField label="Security events" suffix="days" min={1} max={3650} value={s.retention.eventDays} onChange={(v) => r({ eventDays: v })} />
            <NumberField label="Audit log" suffix="days" min={30} max={3650} value={s.retention.auditDays} onChange={(v) => r({ auditDays: v })} />
          </div>
          <p className="text-[13px] text-muted">The access log files of the engine are limited by size under Engine and network.</p>
        </FormSection>
      )
    }}
  </ConsoleForm>
)

const BackupSchedule = () => (
  <ConsoleForm title="Scheduled backups" description="A daily backup into the backup folder of the console's data volume.">
    {(s, set) => {
      const b = (p: any) => set({ backup: { ...s.backup, ...p } })
      return (
        <>
          <FormSection title="Passphrase" description="Encrypts scheduled backups, and backups made by hand when you leave their passphrase empty.">
            <SecretField label="Backup passphrase" name="backup.passphrase" isSet={s.backup.passphraseSet} value={s.backup.passphrase} onChange={(v) => b({ passphrase: v })} hint={s.backup.passphraseSet ? undefined : 'At least 12 characters. Keep a copy somewhere else: without it a backup cannot be opened.'} />
          </FormSection>
          <FormSection title="Schedule">
            <Toggle label="Back up every day" checked={s.backup.enabled} onChange={(v) => b({ enabled: v })} disabled={!s.backup.passphraseSet && !s.backup.passphrase} hint={!s.backup.passphraseSet && !s.backup.passphrase ? 'Set a passphrase first.' : undefined} />
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="At" value={String(s.backup.hour)} onChange={(v) => b({ hour: Number(v) })} options={Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: `${String(h).padStart(2, '0')}:00 (server time)` }))} />
              <NumberField label="Keep the newest" suffix="backups" min={1} max={365} hint="Older scheduled backups are deleted. Backups made by hand are kept." value={s.backup.keep} onChange={(v) => b({ keep: v })} />
            </div>
            <Toggle label="Include the website files" checked={s.backup.includeSites} onChange={(v) => b({ includeSites: v })} />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

// ---- engine settings (part of the published configuration) ----

function Engine() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: any; geoipInstalled: boolean }>('/settings/engine') })
  const [s, setS] = useState<any>(null)
  useEffect(() => {
    if (q.data) setS(clone(q.data.settings))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings/engine', s), onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')) })
  const set = (p: any) => setS((o: any) => ({ ...o, ...p }))
  const dirty = s && JSON.stringify(s) !== JSON.stringify(q.data?.settings)
  return (
    <>
      <PageHeader title="Engine and network" description="Options for the public side of Wabby. They are part of the configuration: a change goes to the draft and takes effect when you publish." crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Engine and network' }]} />
      <Load q={q}>
        {() => s ? (
          <FormErrors error={save.error}>
            <Card className="max-w-[860px]">
              <fieldset disabled={!canWrite} className="min-w-0">
                <FormSection title="Proxies in front of Wabby" description="Only needed when another proxy or a CDN passes traffic on to Wabby, for example Cloudflare or a load balancer.">
                  <ListField label="Trusted proxy addresses" name="trustedProxies" hint="Addresses or ranges, one per line. Only from these does Wabby believe the X-Forwarded-For header; from everyone else it is ignored, so visitors cannot fake their address." value={s.trustedProxies} onChange={(v) => set({ trustedProxies: v })} placeholder="173.245.48.0/20" />
                </FormSection>
                <FormSection title="Protocols and limits">
                  <Toggle label="HTTP/3" hint="Faster on poor connections. Needs UDP port 443 open in docker-compose.yaml and your firewall." checked={s.http3} onChange={(v) => set({ http3: v })} />
                  <div className="grid gap-4 sm:grid-cols-2">
                    <NumberField label="Largest request body by default" suffix="MB" min={0} hint="A route can set its own limit. 0 means no limit." value={s.defaultMaxBodyMB} onChange={(v) => set({ defaultMaxBodyMB: v })} />
                    <NumberField label="Largest request headers" suffix="KB" min={4} max={1024} value={s.maxHeaderKB} onChange={(v) => set({ maxHeaderKB: v })} />
                    <NumberField label="Memory for cached answers" suffix="MB" min={1} max={16384} hint="For proxy routes with caching on, all together. The oldest answers go first when it is full." value={s.cacheMB ?? 64} onChange={(v) => set({ cacheMB: v })} />
                    <NumberField label="Time to send the request headers" suffix="s" min={1} max={300} hint="Cuts off clients that open a connection and stall." value={s.readHeaderTimeoutSec} onChange={(v) => set({ readHeaderTimeoutSec: v })} />
                    <NumberField label="Close idle connections after" suffix="s" min={1} max={3600} value={s.idleTimeoutSec} onChange={(v) => set({ idleTimeoutSec: v })} />
                    <NumberField label="Most connections at once" min={0} hint="0 means no limit." value={s.maxConnections} onChange={(v) => set({ maxConnections: v })} />
                  </div>
                </FormSection>
                <FormSection title="Access log" description="Written as JSON lines to the log volume. Query strings and secret headers are never recorded.">
                  <Toggle label="Write the access log to files" checked={s.accessLog.enabled} onChange={(v) => set({ accessLog: { ...s.accessLog, enabled: v } })} />
                  <div className="grid gap-4 sm:grid-cols-2">
                    <NumberField label="Start a new file at" suffix="MB" min={1} max={4096} value={s.accessLog.maxSizeMB} onChange={(v) => set({ accessLog: { ...s.accessLog, maxSizeMB: v } })} />
                    <NumberField label="Keep files" min={1} max={1000} value={s.accessLog.maxFiles} onChange={(v) => set({ accessLog: { ...s.accessLog, maxFiles: v } })} />
                  </div>
                  <Toggle label="Shorten visitor addresses" hint="Stores 203.0.113.0 instead of 203.0.113.57. Security rules still see the full address." checked={s.accessLog.maskIPs} onChange={(v) => set({ accessLog: { ...s.accessLog, maskIPs: v } })} />
                </FormSection>
                <FormSection title="Country lookup" description={<>Needs a country database. Upload one under <Link className="text-primary-ink hover:underline" to="/security/geo">Protect, Countries</Link>.</>}>
                  <Toggle label="Look up the country of each visitor" checked={s.geoip} onChange={(v) => set({ geoip: v })} disabled={!q.data?.geoipInstalled} hint={q.data?.geoipInstalled ? undefined : 'No database is installed.'} />
                </FormSection>
                <FormSection title="CrowdSec" description="Optional. Blocks addresses that your own CrowdSec installation has decided to ban. Wabby asks its local API; nothing is sent to anyone else.">
                  <Toggle label="Use CrowdSec decisions" checked={s.crowdsec.enabled} onChange={(v) => set({ crowdsec: { ...s.crowdsec, enabled: v } })} />
                  {s.crowdsec.enabled ? (
                    <>
                      <div className="grid gap-4 sm:grid-cols-[1fr_180px]">
                        <TextField label="Address of the CrowdSec API" name="crowdsec.url" value={s.crowdsec.url} onChange={(v) => set({ crowdsec: { ...s.crowdsec, url: v } })} placeholder="http://crowdsec:8080" mono />
                        <NumberField label="Ask every" suffix="s" min={5} max={3600} value={s.crowdsec.intervalSec} onChange={(v) => set({ crowdsec: { ...s.crowdsec, intervalSec: v } })} />
                      </div>
                      <SecretField label="Bouncer key" name="crowdsec.apiKey" isSet={s.crowdsec.apiKeySet} value={s.crowdsec.apiKey} onChange={(v) => set({ crowdsec: { ...s.crowdsec, apiKey: v } })} hint={s.crowdsec.apiKeySet ? undefined : 'Create one with: cscli bouncers add wabby'} />
                    </>
                  ) : null}
                </FormSection>
              </fieldset>
              {canWrite ? (
                <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                  <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save to draft</Button>
                  {dirty ? <Button onClick={() => setS(clone(q.data!.settings))}>Undo changes</Button> : null}
                </div>
              ) : null}
              <div className="mt-3"><SaveError error={save.error} /></div>
            </Card>
          </FormErrors>
        ) : null}
      </Load>
    </>
  )
}

// ---- API tokens ----

type Token = { id: string; name: string; role: string; createdAt: string; lastUsedAt: string; expiresAt: string; owner: string }

function Tokens() {
  const { role, isAdmin } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['tokens'], queryFn: () => get<Token[]>('/tokens') })
  const [form, setForm] = useState<{ name: string; role: string; expiresDays: number } | null>(null)
  const [made, setMade] = useState<{ name: string; token: string } | null>(null)
  const [remove, setRemove] = useState<Token | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['tokens'] })
  const create = useMutation({ mutationFn: () => post<{ name: string; token: string }>('/tokens', form), onSuccess: (r) => (setForm(null), setMade(r), refresh()) })
  const revoke = useMutation({ mutationFn: (id: string) => del('/tokens/' + id), onSuccess: () => (setRemove(null), refresh(), toast('Token revoked.')) })
  return (
    <>
      <PageHeader title="API tokens" description="A token lets a script or the wabby-cli tool act with a role you choose, without your password." crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'API tokens' }]} actions={<Button variant="primary" icon={Plus} onClick={() => (create.reset(), setForm({ name: '', role: role === 'admin' ? 'operator' : role, expiresDays: 90 }))}>Create token</Button>} />
      <Card pad={false} className="max-w-[1000px]">
        <Load q={list}>
          {(rows) => (
            <DataTable<Token>
              rows={rows}
              rowKey={(t) => t.id}
              empty={<EmptyState icon={KeyRound} title="No API tokens">The API is described at <a className="text-primary-ink hover:underline" href="/api/v1/openapi.json" target="_blank" rel="noreferrer">/api/v1/openapi.json</a>.</EmptyState>}
              columns={[
                { key: 'name', header: 'Name', cell: (t) => <span className="font-medium">{t.name}</span> },
                { key: 'role', header: 'Role', cell: (t) => roleLabel[t.role] ?? t.role },
                ...(isAdmin ? [{ key: 'owner', header: 'Owner', cell: (t: Token) => t.owner, hideBelow: 'md' as const }] : []),
                { key: 'used', header: 'Last used', cell: (t) => (t.lastUsedAt ? ago(t.lastUsedAt) : 'Never'), hideBelow: 'md' },
                { key: 'exp', header: 'Expires', cell: (t) => (t.expiresAt ? (new Date(t.expiresAt) < new Date() ? <Badge tone="bad">Expired</Badge> : fmtDate(t.expiresAt)) : 'Never') },
                { key: 'act', header: '', align: 'right', cell: (t) => <Button small variant="danger" icon={Trash2} onClick={() => (revoke.reset(), setRemove(t))}>Revoke</Button> },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog open={!!form} onClose={() => setForm(null)} title="Create API token" footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={create.isPending} onClick={() => create.mutate()}>Create</Button></>}>
        {form ? (
          <FormErrors error={create.error}>
            <div className="space-y-4">
              <TextField label="Name" name="name" hint="What uses it, for example “deploy script”." value={form.name} onChange={(v) => setForm({ ...form, name: v })} autoFocus />
              <SelectField label="Role" name="role" hint="Give it the lowest role that does the job." value={form.role} onChange={(v) => setForm({ ...form, role: v })} options={['viewer', 'operator', 'admin'].filter((r) => roleRank[r] <= roleRank[role]).map((r) => ({ value: r, label: roleLabel[r] }))} />
              <SelectField label="Expires" value={String(form.expiresDays)} onChange={(v) => setForm({ ...form, expiresDays: Number(v) })} options={[{ value: '30', label: 'In 30 days' }, { value: '90', label: 'In 90 days' }, { value: '365', label: 'In one year' }, { value: '0', label: 'Never' }]} />
              <SaveError error={create.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <Dialog open={!!made} onClose={() => setMade(null)} title="Copy the token now" footer={<Button variant="primary" onClick={() => setMade(null)}>I have copied it</Button>}>
        {made ? (
          <div className="space-y-4">
            <Notice tone="warn">This is the only time the token is shown. Wabby stores only a fingerprint of it.</Notice>
            <Code block>{made.token}</Code>
            <CopyButton text={made.token} label="Copy token" />
            <p className="text-[13px] text-muted">Send it as <Code>Authorization: Bearer …</Code>, or set <Code>WABBY_TOKEN</Code> for wabby-cli.</p>
          </div>
        ) : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Revoke token?" name={remove?.name} confirmLabel="Revoke" busy={revoke.isPending} error={revoke.error} onConfirm={() => remove && revoke.mutate(remove.id)}>Whatever uses this token stops working at once.</ConfirmDialog>
    </>
  )
}

// ---- import from another proxy ----

type Report = { source: string; items: { kind: string; ref: string; name: string; data: any; notes: string[] }[]; warnings: string[] }
const kindNoun: Record<string, string> = { site: 'Website', pool: 'Upstream pool', redirect: 'Redirect', stream: 'Stream', 'access-policy': 'Sign-in policy' }
const sources = {
  npm: { title: 'Nginx Proxy Manager', help: 'Paste the JSON of your proxy hosts: in a browser signed in to Nginx Proxy Manager, open /api/nginx/proxy-hosts and copy everything. Redirection hosts (/api/nginx/redirection-hosts) can be imported the same way.' },
  traefik: { title: 'Traefik', help: 'Paste a dynamic configuration file (YAML) with http.routers and http.services. Labels on containers are not read.' },
  caddy: { title: 'Caddy', help: 'Paste your Caddyfile. Site blocks with reverse_proxy, file_server, redir and basic matchers are understood.' },
}

function Import() {
  const qc = useQueryClient()
  const [source, setSource] = useState<keyof typeof sources>('npm')
  const [content, setContent] = useState('')
  const [report, setReport] = useState<Report | null>(null)
  const [skip, setSkip] = useState<string[]>([])
  const [done, setDone] = useState<{ created: any[]; failed: any[] } | null>(null)
  const preview = useMutation({ mutationFn: () => post<Report>('/import/preview', { source, content }), onSuccess: (r) => (setReport(r), setSkip([]), setDone(null)) })
  const apply = useMutation({ mutationFn: () => post<{ created: any[]; failed: any[] }>('/import/apply', { source, content, skip }), onSuccess: (r) => (setDone(r), setReport(null), invalidateConfig(qc)) })
  const key = (i: Report['items'][number]) => `${i.kind}:${i.ref}`
  return (
    <>
      <PageHeader title="Import from another proxy" description="Reads the configuration of another proxy and creates matching websites in the draft. Nothing goes live until you review and publish. Certificates and passwords are not imported." crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Import' }]} />
      <div className="max-w-[960px] space-y-4">
        <Card>
          <div className="space-y-4">
            <Choice label="Import from" value={source} onChange={(v) => (setSource(v), setReport(null))} columns={3} options={Object.entries(sources).map(([value, s]) => ({ value: value as keyof typeof sources, title: s.title }))} />
            <p className="text-[13px] text-muted">{sources[source].help}</p>
            <TextArea label="Configuration" mono rows={10} value={content} onChange={(v) => (setContent(v), setReport(null))} spellCheck={false} />
            <input type="file" aria-label="Or choose a file" onChange={(e) => e.target.files?.[0]?.text().then((t) => (setContent(t), setReport(null)))} className="text-[13px] text-muted" />
            <div><Button variant="primary" busy={preview.isPending} disabled={!content.trim()} onClick={() => preview.mutate()}>Read it</Button></div>
            <SaveError error={preview.error} />
          </div>
        </Card>
        {report ? (
          <Card title={`Found ${report.items.length} object${report.items.length === 1 ? '' : 's'}`}>
            <div className="space-y-4">
              {report.warnings?.length ? <Notice tone="warn" title="Not everything could be read"><ul className="list-disc pl-5">{report.warnings.map((w, i) => <li key={i}>{w}</li>)}</ul></Notice> : null}
              {report.items.length === 0 ? <p className="text-muted">Nothing that Wabby can import was found.</p> : (
                <ul className="divide-y divide-line/60 rounded-card border border-line">
                  {report.items.map((it) => (
                    <li key={key(it)} className="flex items-start gap-3 px-3 py-2.5">
                      <input type="checkbox" className="mt-1" aria-label={`Import ${it.name}`} checked={!skip.includes(key(it))} onChange={(e) => setSkip(e.target.checked ? skip.filter((k) => k !== key(it)) : [...skip, key(it)])} />
                      <div className="min-w-0 flex-1">
                        <div><Badge tone="muted" icon={false}>{kindNoun[it.kind] ?? it.kind}</Badge> <span className="font-medium">{it.name}</span>{it.data?.domains ? <span className="ml-2 font-mono text-[12px] text-muted">{it.data.domains.join(', ')}</span> : null}</div>
                        {it.notes?.length ? <ul className="mt-1 list-disc pl-5 text-[13px] text-warn">{it.notes.map((n, i) => <li key={i}>{n}</li>)}</ul> : null}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
              <div className="flex gap-2"><Button variant="primary" busy={apply.isPending} disabled={report.items.length === skip.length} onClick={() => apply.mutate()}>Create {report.items.length - skip.length} in the draft</Button></div>
              <SaveError error={apply.error} />
            </div>
          </Card>
        ) : null}
        {done ? (
          <Notice tone={done.failed.length ? 'warn' : 'ok'} title={`${done.created.length} object${done.created.length === 1 ? '' : 's'} created in the draft`} actions={<Link to="/sites" className="text-[13px] font-medium text-primary-ink hover:underline">Open Websites</Link>}>
            Check each website, turn HTTPS on where you want it, then review and publish.
            {done.failed.length ? <ul className="mt-2 list-disc pl-5">{done.failed.map((f: any, i: number) => <li key={i}>{f.name ?? f.ref}: {f.error ?? f.message}</li>)}</ul> : null}
          </Notice>
        ) : null}
      </div>
    </>
  )
}

export default function SettingsPage() {
  return (
    <Routes>
      <Route index element={<Index />} />
      <Route path="general" element={<General />} />
      <Route path="engine" element={<Engine />} />
      <Route path="certificates" element={<Acme />} />
      <Route path="sso" element={<SSO />} />
      <Route path="alerts" element={<Alerts />} />
      <Route path="retention" element={<Retention />} />
      <Route path="backups" element={<BackupSchedule />} />
      <Route path="tokens" element={<Tokens />} />
      <Route path="import" element={<Import />} />
      <Route path="*" element={<Index />} />
    </Routes>
  )
}
