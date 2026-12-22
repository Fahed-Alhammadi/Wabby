import { CategoryIcon } from '../CategoryIcon'
import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, Navigate, Route, Routes } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { Archive, BookOpen, Bell, BellRing, ChevronRight, Database, Eraser, Globe, HardDrive, Info, KeyRound, LogIn, Plus, Radio, Save, ScrollText, SlidersHorizontal, Trash2, Users } from 'lucide-react'
import { del, get, post, put } from '../api'
import { Avatar, displayName } from '../avatar'
import { invalidateConfig, useAuth } from '../data'
import { ago, clone, cls, fmtBytes, fmtDate, fmtNum, roleRank } from '../lib'
import {
  Button, Card, SearchBox, Code, ConfirmDialog, CopyButton, DataTable, DefList, Dialog, EmptyState, FormErrors, FormSection, IconButton, ListField, Load, Notice, NumberField, PageHeader,
  SaveError, SecretField, SelectField, TextField, Toggle, useToast, errText, Field,
} from '../ui'
import { Status } from '../status'
import { roleLabel } from './Users'
import { BackupDestination } from './BackupDestination'
import type { SiteDefaults } from '../api'
import { DefaultTLSFields, ErrorPageFields } from '../parts'
import type { IPList, IPListPreset } from '../api'
import { ListPicker, useIPLists } from '../iplists'
import { Dropdown } from '../pick'

// ---- the Settings list ----

type Row = { to: string; label: string; detail?: string; icon: LucideIcon; show?: boolean }

function Rows({ rows, title, query }: { rows: Row[]; title: string; query: string }) {
  const visible = rows.filter(r => r.show !== false && [title, r.label, r.detail].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  if (!visible.length) return null
  return (
    <section className="overflow-hidden rounded-card border border-line bg-surface shadow-card"><h2 className="border-b border-line bg-raised/40 px-4 py-3 font-semibold">{title}</h2>
      {visible.map((r, i) => (
        <Link key={r.to} to={r.to} className={cls('flex items-center gap-3 px-4 py-2.5 hover:bg-raised focus-visible:-outline-offset-2', i > 0 && 'border-t border-line/60')}>
          <CategoryIcon icon={r.icon} />
          <span className="min-w-0 flex-1"><span className="block font-medium">{r.label}</span>{r.detail ? <span className="block text-[13px] text-muted">{r.detail}</span> : null}</span>
          <ChevronRight size={18} className="shrink-0 text-muted" aria-hidden />
        </Link>
      ))}
    </section>
  )
}

function Index() {
  const { user, role, isAdmin } = useAuth()
  const [query, setQuery] = useState('')
  return (
    <div className="mx-auto max-w-[1120px]">
      <PageHeader title="Settings" actions={<SearchBox value={query} onChange={setQuery} placeholder="Find a setting" className="w-72" />} />
      <div className="settings-list grid items-start gap-5 lg:grid-cols-2">
        {(!query.trim() || ['account profile password passkeys two-factor appearance theme', roleLabel[role], user.username, user.email, displayName(user)].join(' ').toLowerCase().includes(query.trim().toLowerCase())) && <Link to="/settings/account" className="col-span-full flex items-center gap-3 rounded-card border border-line bg-surface px-4 py-3 hover:bg-raised">
          <Avatar user={user} size="md" solid />
          <span className="min-w-0 flex-1">
            <span className="block truncate font-semibold">{displayName(user)}</span>
            <span className="block truncate text-[13px] text-muted">{[roleLabel[role] ?? role, user.email || window.location.host].join(' · ')}</span>
          </span>
          <span className="text-[13px] font-medium text-primary-ink">Manage account</span>
          <ChevronRight size={16} className="text-primary-ink" aria-hidden />
        </Link>}
        <Rows query={query} title="Console and hosting" rows={[
          { to: '/settings/general', label: 'Sign-in and sessions', detail: 'Session limits, lockout, uploads and public address', icon: SlidersHorizontal, show: isAdmin },
          { to: '/settings/websites', label: 'Website defaults', detail: 'Default HTTPS rules and error pages', icon: Globe },
          { to: '/settings/engine', label: 'Engine and network', detail: 'Trusted proxies, HTTP/3, limits, access log, CrowdSec', icon: Radio },
          { to: '/settings/cache', label: 'Cache', detail: 'Memory and disk for cached answers, clear the cache', icon: HardDrive },
        ]} />
        <Rows query={query} title="Access and identity" rows={[
          { to: '/users?from=settings', label: 'Users', detail: 'Who can sign in, and their roles', icon: Users, show: isAdmin },
          { to: '/settings/sso', label: 'Single sign-on', detail: 'Sign in through your OpenID Connect provider', icon: LogIn, show: isAdmin },
          { to: '/settings/tokens', label: 'API tokens', detail: 'For scripts and the command line tool', icon: KeyRound },
        ]} />
        <Rows query={query} title="Notifications" rows={[
          { to: '/settings/alerts', label: 'Alerts', detail: 'When Wabby should notify you', icon: BellRing, show: isAdmin },
          { to: '/notifications?tab=channels&from=settings', label: 'Notification channels', detail: 'Email, ntfy, webhook', icon: Bell, show: isAdmin },
        ]} />
        <Rows query={query} title="Storage and backups" rows={[
          { to: '/settings/retention', label: 'Data retention', detail: 'Retention periods for statistics, events, audit and access logs', icon: Database, show: isAdmin },
          { to: '/settings/backups', label: 'Scheduled backups', detail: 'Daily schedule and backup history', icon: Archive, show: isAdmin },
        ]} />
        {[
          { to: '/setup?from=settings', label: 'Getting started', keywords: 'website setup account checklist', icon: BookOpen },
          { to: '/about', label: 'About Wabby', keywords: 'version licenses support documentation', icon: Info },
        ].filter(r => ['resources', r.label, r.keywords].join(' ').toLowerCase().includes(query.trim().toLowerCase())).map(r => (
          <Link key={r.to} to={r.to} className="flex items-center gap-3 rounded-input px-4 py-2 text-[13px] font-medium text-primary-ink hover:bg-raised">
            <CategoryIcon icon={r.icon} variant="glyph" />{r.label}<ChevronRight size={16} className="ml-auto" aria-hidden />
          </Link>
        ))}
        <p className="no-settings text-muted">No matching settings. <button onClick={() => setQuery('')} className="text-primary-ink">Show all</button></p>
      </div>
    </div>
  )
}

// ---- console settings (stored in the database, applied at once) ----

function ConsoleForm({ title, description, children, home = { label: 'Settings', to: '/settings' } }: { title: string; description?: string; home?: { label: string; to: string }; children: (s: any, set: (patch: any) => void) => ReactNode }) {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['settings'], queryFn: () => get<any>('/settings') })
  const [s, setS] = useState<any>(null)
  useEffect(() => {
    if (q.data) setS(clone(q.data))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings', s), onSuccess: () => (qc.invalidateQueries({ queryKey: ['settings'] }), qc.invalidateQueries({ queryKey: ['me'] }), qc.invalidateQueries({ queryKey: ['certificates', 'account'] }), toast('Settings saved. They apply at once.')) })
  const dirty = s && JSON.stringify(s) !== JSON.stringify(q.data)
  return (
    <>
      <PageHeader title={title} description={description} crumbs={[home, { label: title }]} />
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
        <FormSection title="Two-factor sign-in" description="People without it see only the setup after their password. Signing in with a passkey counts. Single sign-on is left to your provider.">
          <SelectField label="Require two-factor sign-in" name="requireTwoFactor" value={s.requireTwoFactor} onChange={(v) => set({ requireTwoFactor: v })} options={[{ value: 'off', label: 'Off' }, { value: 'admins', label: 'Administrators' }, { value: 'everyone', label: 'Everyone' }]} hint="Whoever signs in first with the password of an account without codes sets them up, also if the account has a passkey. Have everyone set theirs up before you turn this on." className="max-w-96" />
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

// Reached from the menu (HTTPS), not from Settings.
export const LetsEncryptAccount = () => (
  <ConsoleForm title="Let's Encrypt account" home={{ label: 'Certificates', to: '/certificates' }} description="The account Wabby uses to request certificates. You can also fill it in while you request the first certificate.">
    {(s, set) => {
      const a = (p: any) => set({ acme: { ...s.acme, ...p } })
      return (
        <>
          <FormSection title="Let's Encrypt account">
            <TextField label="Email address" name="acme.email" type="email" hint="Let's Encrypt writes here only about problems with your certificates." value={s.acme.email} onChange={(v) => a({ email: v })} />
            <Toggle label={<>I agree to the <a className="text-primary-ink hover:underline" href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">Let's Encrypt Subscriber Agreement</a></>} hint="Needed before the first certificate can be requested." checked={s.acme.agreeTos} onChange={(v) => a({ agreeTos: v })} />
          </FormSection>
          <FormSection title="Certificate authority">
            <SelectField label="Certificate service" value={s.acme.directory} onChange={directory => a({directory})}
              options={[
                {value:'letsencrypt', label:"Let's Encrypt", hint:'Public certificates for production websites'},
                {value:'letsencrypt-staging', label:'Staging', hint:'Testing only. Browsers do not trust these certificates.'},
                {value:'custom', label:'Custom ACME service', hint:'Provide the directory URL of your service.'},
              ]} />
            {s.acme.directory === 'letsencrypt-staging' && <Notice tone="warn">Staging certificates are for testing. Browsers will show a trust warning.</Notice>}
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
            <Toggle label="Sign-in to this console from a new address" hint="New means not used by this account in the last 90 days. A phone on mobile data can cause it more often." checked={s.alerts.newSignIn} onChange={(v) => a({ newSignIn: v })} />
            <Toggle label="Someone publishes a configuration" checked={s.alerts.configPublished} onChange={(v) => a({ configPublished: v })} />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const Retention = () => (
  <>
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
            <NumberField label="Top lists" suffix="days" min={1} max={365} hint="Pages, visitors, countries, browsers and referrers, per hour. They hold IP addresses." value={s.retention.topDays ?? 30} onChange={(v) => r({ topDays: v })} />
          </div>
        </FormSection>
      )
    }}
  </ConsoleForm>
  <AccessLogFiles />
  </>
)

type LogFiles = { enabled: boolean; maxSizeMB: number; maxFiles: number; maxAgeDays?: number; maskIPs: boolean }

// The access log files belong to the engine, so they are part of the configuration and go to
// the draft, unlike the rest of this page.
function AccessLogFiles() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: { accessLog: LogFiles } }>('/settings/engine') })
  const [a, setA] = useState<LogFiles | null>(null)
  useEffect(() => {
    if (q.data) setA(clone(q.data.settings.accessLog))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings/engine', { accessLog: a }), onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')) })
  const dirty = a && JSON.stringify(a) !== JSON.stringify(q.data?.settings.accessLog)
  const set = (p: Partial<LogFiles>) => setA((o) => (o ? { ...o, ...p } : o))
  return (
    <Load q={q}>
      {() => a ? (
        <FormErrors error={save.error}>
          <Card className="mt-4 max-w-[860px]" title="Access log files" icon={ScrollText}>
            <p className="mb-4 text-[13px] text-muted">One line per request, in the log volume. Part of the configuration: a change goes to the draft and takes effect when you publish.</p>
            <fieldset disabled={!canWrite} className="min-w-0">
              <div className="grid gap-4 sm:grid-cols-3">
                <NumberField label="Delete files older than" suffix="days" min={0} max={3650} hint="0 keeps them until the number of files is reached. With a limit, a new file starts every day." value={a.maxAgeDays ?? 0} onChange={(v) => set({ maxAgeDays: v })} />
                <NumberField label="Start a new file at" suffix="MB" min={1} max={10240} value={a.maxSizeMB} onChange={(v) => set({ maxSizeMB: v })} />
                <NumberField label="Keep files" min={1} max={1000} hint="The oldest goes first." value={a.maxFiles} onChange={(v) => set({ maxFiles: v })} />
              </div>
            </fieldset>
            {canWrite ? (
              <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save to draft</Button>
                {dirty ? <Button onClick={() => setA(clone(q.data!.settings.accessLog))}>Undo changes</Button> : null}
              </div>
            ) : null}
            <div className="mt-3"><SaveError error={save.error} /></div>
          </Card>
        </FormErrors>
      ) : null}
    </Load>
  )
}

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
          <BackupDestination value={s.backup.remote} onChange={(remote) => b({ remote })} />
        </>
      )
    }}
  </ConsoleForm>
)

// ---- engine settings (part of the published configuration) ----

/** Adds a CDN Wabby knows: its IP list (made if there is none yet) and its header. */
function KnownCDN({ onAdd, used }: { onAdd: (g: { name: string; ranges: string[]; lists: string[]; header: string }) => void; used: string[] }) {
  const lists = useIPLists()
  const qc = useQueryClient()
  const toast = useToast()
  const presets = useQuery({ queryKey: ['iplists', 'presets'], queryFn: () => get<IPListPreset[]>('/ip-lists/presets') })
  const add = useMutation({
    mutationFn: async (id: string) => {
      const p = presets.data!.find((x) => x.id === id)!
      const lists = await get<IPList[]>('/ip-lists')
      let list = lists.find((l) => l.preset === p.id)
      let failed = ''
      if (!list) {
        const r = await post<{ list: IPList; syncError?: string }>('/ip-lists', { name: p.name, description: p.description, source: 'url', urls: p.urls, intervalHours: p.intervalHours, autoApply: true, preset: p.id })
        list = r.list
        failed = r.syncError ?? ''
      }
      return { p, list, failed }
    },
    onSuccess: ({ p, list, failed }) => {
      qc.invalidateQueries({ queryKey: ['iplists'] })
      onAdd({ name: p.name, ranges: [], lists: [list.id], header: p.header ?? '' })
      toast(failed ? `${p.name} added, but its list could not be downloaded yet: ${failed}` : `${p.name} added with ${list.entries.toLocaleString()} address ranges. Save, then publish.`, failed ? 'bad' : undefined)
    },
    onError: (e) => toast(errText(e), 'bad'),
  })
  // A CDN whose list is already in a group is not offered again.
  const cdns = (presets.data ?? []).filter((p) => p.kind === 'cdn' && !lists.data?.some((l) => l.preset === p.id && used.includes(l.id)))
  if (!cdns.length) return null
  return <Dropdown small className="w-60" label="Add a known CDN" value="" placeholder={add.isPending ? 'Adding…' : 'Add a known CDN…'} disabled={add.isPending} onChange={(id) => id && add.mutate(id)} options={cdns.map((p) => ({ value: p.id, label: p.name, hint: p.header }))} />
}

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
                <FormSection title="Proxies in front of Wabby" description="Only needed when another proxy or a CDN passes traffic on to Wabby, for example Cloudflare or a load balancer. If your websites sit behind different CDNs, add each one below instead.">
                  <ListField label="Trusted proxy addresses" name="trustedProxies" hint="Addresses or ranges, one per line. Only from these does Wabby believe the X-Forwarded-For header; from everyone else it is ignored, so visitors cannot fake their address." value={s.trustedProxies} onChange={(v) => set({ trustedProxies: v })} placeholder="173.245.48.0/20" />
                  <TextField label="Header with the visitor's address" name="clientIPHeader" mono className="max-w-sm" list="client-ip-headers" placeholder="X-Forwarded-For" hint="Leave empty for X-Forwarded-For, which most proxies send. Cloudflare also sends CF-Connecting-IP; some CDNs use True-Client-IP or a name of their own. Believed only from the addresses above." value={s.clientIPHeader ?? ''} onChange={(v) => set({ clientIPHeader: v })} />
                  <datalist id="client-ip-headers"><option value="CF-Connecting-IP" /><option value="True-Client-IP" /><option value="X-Real-IP" /><option value="Fastly-Client-IP" /></datalist>
                  {s.clientIPHeader && s.trustedProxies.length === 0 ? <Notice tone="warn">Without trusted proxy addresses this header is ignored. Enter the address ranges of your proxy or CDN above.</Notice> : null}
                </FormSection>
                <FormSection title="CDNs with a header of their own" description="For a server whose websites sit behind different CDNs. A request is read with the header of the CDN it comes from, and the headers of the other CDNs are removed before it reaches your app.">
                  {(s.proxies ?? []).map((g: { name: string; ranges: string[]; lists?: string[]; header: string }, i: number) => {
                    const setG = (p: Partial<typeof g>) => set({ proxies: s.proxies.map((o: typeof g, j: number) => (j === i ? { ...o, ...p } : o)) })
                    return (
                      <div key={i} role="group" aria-label={g.name || `CDN ${i + 1}`} className="space-y-3 rounded-card border border-line p-4">
                        <div className="flex items-end gap-3">
                          <TextField label="Name" name={`proxies.${i}.name`} className="flex-1" placeholder="Cloudflare" value={g.name ?? ''} onChange={(v) => setG({ name: v })} />
                          <TextField label="Header with the visitor's address" name={`proxies.${i}.header`} mono className="flex-1" list="client-ip-headers" placeholder="X-Forwarded-For" value={g.header ?? ''} onChange={(v) => setG({ header: v })} />
                          <IconButton icon={Trash2} label={`Remove ${g.name || `CDN ${i + 1}`}`} className="mb-0.5" onClick={() => set({ proxies: s.proxies.filter((_: unknown, j: number) => j !== i) })} />
                        </div>
                        <Field label="IP lists with its addresses" name={`proxies.${i}.lists`} hint="Downloaded lists stay up to date by themselves. Manage them under Security, IP lists.">
                          {() => <ListPicker label={`Add an IP list to ${g.name || `CDN ${i + 1}`}`} value={g.lists} onChange={(v) => setG({ lists: v })} />}
                        </Field>
                        <ListField label="Other addresses it connects from" name={`proxies.${i}.ranges`} hint="Addresses or ranges typed in here; press Enter or comma after each one. Not needed when a list above has them all." value={g.ranges} onChange={(v) => setG({ ranges: v })} placeholder="173.245.48.0/20" />
                      </div>
                    )
                  })}
                  <div className="flex flex-wrap items-center gap-2">
                    <Button icon={Plus} small onClick={() => set({ proxies: [...(s.proxies ?? []), { name: '', ranges: [], lists: [], header: '' }] })}>Add a CDN</Button>
                    <KnownCDN used={(s.proxies ?? []).flatMap((g: { lists?: string[] }) => g.lists ?? [])} onAdd={(g) => set({ proxies: [...(s.proxies ?? []), g] })} />
                  </div>
                </FormSection>
                <FormSection title="Protocols and limits">
                  <Toggle label="HTTP/3" hint="Faster on poor connections. Needs UDP port 443 open in docker-compose.yaml and your firewall." checked={s.http3} onChange={(v) => set({ http3: v })} />
                  <div className="grid gap-4 sm:grid-cols-2">
                    <NumberField label="Largest request body by default" suffix="MB" min={0} hint="A route can set its own limit. 0 means no limit." value={s.defaultMaxBodyMB} onChange={(v) => set({ defaultMaxBodyMB: v })} />
                    <NumberField label="Largest request headers" suffix="KB" min={4} max={1024} value={s.maxHeaderKB} onChange={(v) => set({ maxHeaderKB: v })} />
                    <NumberField label="Time to send the request headers" suffix="s" min={1} max={300} hint="Cuts off clients that open a connection and stall." value={s.readHeaderTimeoutSec} onChange={(v) => set({ readHeaderTimeoutSec: v })} />
                    <NumberField label="Close idle connections after" suffix="s" min={1} max={3600} value={s.idleTimeoutSec} onChange={(v) => set({ idleTimeoutSec: v })} />
                    <NumberField label="Most connections at once" min={0} hint="0 means no limit." value={s.maxConnections} onChange={(v) => set({ maxConnections: v })} />
                  </div>
                </FormSection>
                <FormSection title="Access log" description="Written as JSON lines to the log volume. Query strings and secret headers are never recorded.">
                  <Toggle label="Write the access log to files" checked={s.accessLog.enabled} onChange={(v) => set({ accessLog: { ...s.accessLog, enabled: v } })} />
                  <p className="text-[13px] text-muted">How long and how much is kept: <Link className="text-primary-ink hover:underline" to="/settings/retention">Settings, Data retention</Link>.</p>
                  <Toggle label="Shorten visitor addresses" hint="Stores 203.0.113.0 instead of 203.0.113.57. Security rules still see the full address." checked={s.accessLog.maskIPs} onChange={(v) => set({ accessLog: { ...s.accessLog, maskIPs: v } })} />
                </FormSection>
                <FormSection title="Country lookup" description={<>Needs a country database. Upload one under <Link className="text-primary-ink hover:underline" to="/security/geo">Security profiles, Countries</Link>.</>}>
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
                { key: 'exp', header: 'Expires', cell: (t) => (t.expiresAt ? (new Date(t.expiresAt) < new Date() ? <Status of="expired" /> : fmtDate(t.expiresAt)) : 'Never') },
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

// ---- website defaults (part of the configuration, like the engine settings) ----

type CacheNow = { entries: number; bytes: number; maxBytes: number; diskOn: boolean; diskEntries: number; diskBytes: number; diskMaxBytes: number }
type CacheForm = { cacheMB: number; cacheDiskMB: number; cacheMaxObjectMB: number; cacheMaxAgeHours: number }

function CacheSettings() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: CacheForm }>('/settings/engine') })
  const now = useQuery({ queryKey: ['cache'], queryFn: () => get<CacheNow>('/cache'), refetchInterval: 10000, retry: false })
  const pick = (s: CacheForm): CacheForm => ({ cacheMB: s.cacheMB ?? 64, cacheDiskMB: s.cacheDiskMB ?? 0, cacheMaxObjectMB: s.cacheMaxObjectMB || 8, cacheMaxAgeHours: s.cacheMaxAgeHours || 168 })
  const [f, setF] = useState<CacheForm | null>(null)
  useEffect(() => {
    if (q.data) setF(pick(q.data.settings))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings/engine', f), onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')) })
  const [address, setAddress] = useState('')
  const [all, setAll] = useState(false)
  const clear = useMutation({
    mutationFn: (body: { address?: string }) => post<{ removed: number }>('/cache/clear', body),
    onSuccess: (r) => (setAll(false), setAddress(''), qc.invalidateQueries({ queryKey: ['cache'] }), toast(r.removed === 1 ? 'Cache cleared: 1 answer removed.' : `Cache cleared: ${fmtNum(r.removed)} answers removed.`)),
  })
  const dirty = f && q.data && JSON.stringify(f) !== JSON.stringify(pick(q.data.settings))
  const set = (p: Partial<CacheForm>) => setF((o) => (o ? { ...o, ...p } : o))
  const used = (n: number, of: number) => `${fmtBytes(n)} of ${fmtBytes(of)}`
  return (
    <>
      <PageHeader title="Cache" description="Answers from the apps behind your reverse proxy routes, kept so the next visitor gets them without asking the app again. Only routes with caching on use it, and only answers the app allows to be shared." crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Cache' }]} />
      <div className="max-w-[860px] space-y-4">
        <Card title="What it holds now" icon={HardDrive}>
          {now.error ? <p className="text-muted">The engine is not reachable.</p> : (
            <Load q={now} rows={2}>
              {(c) => (
                <DefList items={[
                  ['In memory', `${fmtNum(c.entries)} ${c.entries === 1 ? 'answer' : 'answers'}, ${used(c.bytes, c.maxBytes)}`],
                  ['On disk', c.diskOn ? `${fmtNum(c.diskEntries)} ${c.diskEntries === 1 ? 'answer' : 'answers'}, ${used(c.diskBytes, c.diskMaxBytes)}` : 'Off'],
                ]} />
              )}
            </Load>
          )}
          {canWrite ? (
            <FormErrors error={clear.error}>
              <div className="mt-5 border-t border-line pt-4">
                <div className="flex flex-wrap items-end gap-3">
                  <TextField label="Clear one address" name="address" mono className="min-w-[260px] flex-1" placeholder="shop.example.com/images/" hint="A host, or a host and the start of a path. Every cached answer that starts with it is removed." value={address} onChange={setAddress} />
                  <Button icon={Eraser} busy={clear.isPending && !all} disabled={!address.trim()} onClick={() => clear.mutate({ address })}>Clear</Button>
                </div>
                <div className="mt-4"><Button variant="danger" icon={Trash2} onClick={() => (clear.reset(), setAll(true))}>Clear the whole cache</Button></div>
                <div className="mt-3"><SaveError error={all ? null : clear.error} /></div>
              </div>
            </FormErrors>
          ) : null}
        </Card>
        <Load q={q}>
          {() => f ? (
            <FormErrors error={save.error}>
              <Card title="Limits" icon={SlidersHorizontal}>
                <p className="mb-4 text-[13px] text-muted">Part of the configuration: a change goes to the draft and takes effect when you publish. Publishing keeps the cached answers of websites it does not change.</p>
                <fieldset disabled={!canWrite} className="min-w-0 space-y-4">
                  <div className="grid gap-4 sm:grid-cols-2">
                    <NumberField label="Memory" suffix="MB" min={1} max={16384} hint="The fastest level. Emptied when Wabby restarts." value={f.cacheMB} onChange={(v) => set({ cacheMB: v })} />
                    <NumberField label="Keep an answer at most" suffix="hours" min={1} max={720} hint="Even when the app allows longer. Up to 30 days." value={f.cacheMaxAgeHours} onChange={(v) => set({ cacheMaxAgeHours: v })} />
                  </div>
                  <Toggle label="Also keep cached answers on disk" hint="In the data volume, under cache. They stay after a restart or an update, and larger answers fit." checked={f.cacheDiskMB > 0} onChange={(v) => set({ cacheDiskMB: v ? 1024 : 0 })} />
                  {f.cacheDiskMB > 0 ? (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <NumberField label="Disk space" suffix="MB" min={1} max={4194304} hint="The least used answers go first when it is full." value={f.cacheDiskMB} onChange={(v) => set({ cacheDiskMB: v })} />
                      <NumberField label="Largest answer to cache" suffix="MB" min={1} max={4096} hint="Memory keeps answers up to 8 MB; larger ones go to disk only." value={f.cacheMaxObjectMB} onChange={(v) => set({ cacheMaxObjectMB: v })} />
                    </div>
                  ) : null}
                </fieldset>
                {canWrite ? (
                  <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                    <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save to draft</Button>
                    {dirty ? <Button onClick={() => setF(pick(q.data!.settings))}>Undo changes</Button> : null}
                  </div>
                ) : null}
                <div className="mt-3"><SaveError error={save.error} /></div>
              </Card>
            </FormErrors>
          ) : null}
        </Load>
      </div>
      <ConfirmDialog open={all} onClose={() => setAll(false)} title="Clear the whole cache?" confirmLabel="Clear cache" busy={clear.isPending} error={clear.error} onConfirm={() => clear.mutate({})}>
        Every cached answer of every website is removed, in memory and on disk. The next visitors are answered by your apps again.
      </ConfirmDialog>
    </>
  )
}

function WebsiteDefaults() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: { siteDefaults: SiteDefaults } }>('/settings/engine') })
  const [d, setD] = useState<SiteDefaults | null>(null)
  useEffect(() => {
    if (q.data) setD(clone(q.data.settings.siteDefaults))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings/engine', { siteDefaults: d }), onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')) })
  const dirty = d && JSON.stringify(d) !== JSON.stringify(q.data?.settings.siteDefaults)
  return (
    <>
      <PageHeader title="Website defaults" description="What every website does unless it makes its own choice. A website changes it on its Settings and HTTPS tabs. A change here goes to the draft and takes effect when you publish." crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Website defaults' }]} />
      <Load q={q}>
        {() => d ? (
          <FormErrors error={save.error}>
            <Card className="max-w-[860px]">
              <fieldset disabled={!canWrite} className="min-w-0">
                <FormSection title="HTTPS" description="For websites that use HTTPS. Including subdomains and the browser preload list are set per website only.">
                  <DefaultTLSFields value={d} onChange={setD} />
                </FormSection>
                <FormSection title="When something goes wrong" description="What browsers see when Wabby itself answers with an error: the app behind a website is down (502, 503, 504), nothing is served at the address (404), the request was refused, or the website is in maintenance mode. Programs that call an API always get the short text. The page is kept in the configuration, never in a website's folder.">
                  <ErrorPageFields value={d.errorPage} onChange={(p) => setD({ ...d, errorPage: p })} name="siteDefaults.errorPage.html" />
                </FormSection>
              </fieldset>
              {canWrite ? (
                <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                  <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save to draft</Button>
                  {dirty ? <Button onClick={() => setD(clone(q.data!.settings.siteDefaults))}>Undo changes</Button> : null}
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

export default function SettingsPage() {
  return (
    <Routes>
      <Route index element={<Index />} />
      <Route path="general" element={<General />} />
      <Route path="engine" element={<Engine />} />
      <Route path="certificates" element={<Navigate to="/certificates/account" replace />} />
      <Route path="sso" element={<SSO />} />
      <Route path="alerts" element={<Alerts />} />
      <Route path="retention" element={<Retention />} />
      <Route path="backups" element={<BackupSchedule />} />
      <Route path="tokens" element={<Tokens />} />
      <Route path="websites" element={<WebsiteDefaults />} />
      <Route path="cache" element={<CacheSettings />} />
      <Route path="*" element={<Index />} />
    </Routes>
  )
}
