import { CategoryIcon } from '../CategoryIcon'
import type { Tone } from '../CategoryIcon'
import { createContext, useCallback, useContext, useEffect, useId, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import {
  Activity, AlertTriangle, Archive, BadgeCheck, Ban, Bell, BellRing, BookOpen, CalendarClock, CalendarX, ChartPie, ChevronRight, CircleAlert, CircleOff, Clock, Cloud, Cpu, Database, Eraser, Eye, FileClock, FileText, Files, FlaskConical,
  Gauge, Globe, Globe2, HardDrive, Info, KeyRound, Laptop, Lock, LogIn, MapPin, MemoryStick, Network, Plug, Plus, Radio, Scale, ScrollText, Send, Server, ServerCrash, Shield, ShieldCheck, ShieldX, SlidersHorizontal, Smartphone,
  Timer, Trash2, UserRoundCheck, UserX, Users, Wrench, Zap,
} from 'lucide-react'
import { ApiError, del, get, post, put } from '../api'
import { Avatar, displayName } from '../avatar'
import { invalidateConfig, useAuth, useConsoleAccess } from '../data'
import { ago, clone, cls, fmtBytes, fmtDate, fmtNum, roleRank } from '../lib'
import {
  Bar, Button, Card, Choice, SearchBox, Code, ConfirmDialog, CopyButton, DataTable, Dialog, EmptyState, ErrorState, FormErrors, FormSection, Hint, IconButton, LinkButton, ListField, Load, Notice, NumberField, PageHeader,
  SaveBar, SaveError, SecretField, SectionNav, SelectField, Tabs, TextField, Toggle, useFieldError, useToast, errText, Field,
} from '../ui'
import { Status } from '../status'
import { roleLabel } from './Users'
import { BackupDestination } from './BackupDestination'
import { AddressRows, SecureDialog } from '../consoleAddress'
import { openCommand, repairCommands, useConsoleAddress } from '../secure'
import type { ConsoleAccess, SiteDefaults } from '../api'
import { DefaultTLSFields, ErrorPageFields } from '../parts'
import type { IPList, IPListPreset } from '../api'
import { ListPicker, useIPLists } from '../iplists'
import { Dropdown } from '../pick'

const link = 'text-primary-ink hover:underline'

// ---- the pages of Settings: one list for the overview, the menu beside a page and the page itself ----

type PageId = 'general' | 'address' | 'websites' | 'engine' | 'cache' | 'sso' | 'tokens' | 'alerts' | 'retention' | 'backups'
type PageInfo = { to: string; label: string; detail: string; icon: LucideIcon; tone: Tone; admin?: boolean; keywords?: string }

const pages: Record<PageId, PageInfo> = {
  general: { to: '/settings/general', label: 'Sign-in and sessions', detail: 'Two-factor, lockout, uploads, public address', icon: SlidersHorizontal, tone: 'slate', admin: true, keywords: 'session limits password hours' },
  address: { to: '/settings/address', label: 'Secure address', detail: 'Name and HTTPS of this console, and who can open it', icon: Lock, tone: 'green', admin: true, keywords: 'trusted networks ip address console open secure wabby' },
  websites: { to: '/settings/websites', label: 'Website defaults', detail: 'HTTPS rules and error pages', icon: Globe, tone: 'cyan', keywords: 'default hsts redirect' },
  engine: { to: '/settings/engine', label: 'Engine and network', detail: 'Proxies and CDNs, limits, access log, CrowdSec', icon: Radio, tone: 'blue', keywords: 'trusted http/3 country lookup headers connections' },
  cache: { to: '/settings/cache', label: 'Cache', detail: 'Memory and disk for cached answers', icon: HardDrive, tone: 'teal', keywords: 'clear the cache' },
  sso: { to: '/settings/sso', label: 'Single sign-on', detail: 'Sign in through your OpenID Connect provider', icon: LogIn, tone: 'cyan', admin: true, keywords: 'oidc sso' },
  tokens: { to: '/settings/tokens', label: 'API tokens', detail: 'For scripts and the command line tool', icon: KeyRound, tone: 'amber' },
  alerts: { to: '/settings/alerts', label: 'Alerts', detail: 'When Wabby should notify you', icon: BellRing, tone: 'red', admin: true },
  retention: { to: '/settings/retention', label: 'Data retention', detail: 'How long statistics, events and logs are kept', icon: Database, tone: 'teal', admin: true, keywords: 'retention periods audit access log files' },
  backups: { to: '/settings/backups', label: 'Scheduled backups', detail: 'Daily schedule, passphrase and copies', icon: Archive, tone: 'indigo', admin: true, keywords: 's3 sftp backup history' },
}

/** How each page is set now, in two or three words, for the overview and the menu. */
function useNow(): Partial<Record<PageId, string>> {
  const { isAdmin } = useAuth()
  const s = useQuery({ queryKey: ['settings'], queryFn: () => get<any>('/settings'), enabled: isAdmin }).data
  const e = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: any }>('/settings/engine') }).data?.settings
  const access = useConsoleAccess().data
  const out: Partial<Record<PageId, string>> = {}
  if (access) out.address = access.shut ? 'Closed to everyone' : access.damaged ? 'Cannot be read' : access.networks.length ? 'Trusted networks only' : 'Open to everyone'
  if (s) {
    const a = s.alerts
    const on = [a.upstreamDown, a.engineOffline, a.errorRatePct, a.certExpiryDays, a.diskFreePct, a.securitySpike, a.failedSignIns, a.newSignIn, a.configPublished].filter(Boolean).length
    out.general = { off: 'Two-factor optional', admins: 'Two-factor for admins', everyone: 'Two-factor for all' }[s.requireTwoFactor as string]
    out.sso = s.oidc.enabled ? 'In use' : 'Not in use'
    out.alerts = `${on} of 9 on`
    out.retention = `Events for ${s.retention.eventDays} days`
    out.backups = s.backup.enabled ? `Daily at ${String(s.backup.hour).padStart(2, '0')}:00` : 'No daily backup'
  }
  if (e) {
    const p = e.siteDefaults?.errorPage
    out.websites = p ? (p.html ? 'Own error page' : 'Wabby error page') : 'Short error text'
    out.engine = e.http3 ? 'HTTP/3 is on' : 'HTTP/3 is off'
    out.cache = e.cacheDiskMB > 0 ? 'Memory and disk' : 'Memory only'
  }
  return out
}

// ---- the Settings list ----

type Row = { to: string; label: string; detail?: string; keywords?: string; icon: LucideIcon; tone?: Tone; show?: boolean; now?: string }

function Rows({ rows, title }: { rows: Row[]; title: string }) {
  if (!rows.length) return null
  return (
    <section className="overflow-hidden rounded-card border border-line bg-surface shadow-card">
      <h2 className="px-5 pt-4 pb-2 text-[15px] font-semibold">{title}</h2>
      {rows.map((r, i) => (
        <Link key={r.to} to={r.to} className={cls('group flex items-center gap-3.5 px-5 py-3 transition-colors hover:bg-raised/60 focus-visible:-outline-offset-2', i > 0 && 'border-t border-line/60')}>
          <CategoryIcon icon={r.icon} tone={r.tone} variant="metric" />
          <span className="min-w-0 flex-1">
            <span className="block font-semibold">{r.label}</span>
            {r.detail ? <span className="w-hint block">{r.detail}</span> : null}
          </span>
          {r.now ? <span className="hidden shrink-0 text-[13px] text-muted sm:block">{r.now}</span> : null}
          <ChevronRight size={16} className="shrink-0 text-muted transition-transform group-hover:translate-x-0.5" aria-hidden />
        </Link>
      ))}
    </section>
  )
}

function Index() {
  const { user, role, isAdmin } = useAuth()
  const now = useNow()
  const [query, setQuery] = useState('')
  const needle = query.trim().toLowerCase()
  const has = (...words: (string | undefined)[]) => words.join(' ').toLowerCase().includes(needle)
  const own = (id: PageId): Row => ({ ...pages[id], show: !pages[id].admin || isAdmin, now: now[id] })
  const left: [string, Row[]][] = [
    ['Console and hosting', [own('general'), own('address'), own('websites'), own('engine'), own('cache')]],
    ['Notifications', [
      own('alerts'),
      { to: '/notifications?tab=channels&from=settings', label: 'Notification channels', detail: 'Email, ntfy, webhook', icon: Bell, show: isAdmin },
    ]],
  ]
  const right: [string, Row[]][] = [
    ['Access and identity', [{ to: '/users?from=settings', label: 'Users', detail: 'Who can sign in, and their roles', icon: Users, show: isAdmin }, own('sso'), own('tokens')]],
    ['Storage and backups', [own('retention'), own('backups')]],
    ['Resources', [
      { to: '/setup?from=settings', label: 'Getting started', keywords: 'website setup account checklist', icon: BookOpen },
      { to: '/about', label: 'About Wabby', keywords: 'version licenses support documentation', icon: Info },
    ]],
  ]
  const found = (groups: [string, Row[]][]) => groups.map(([t, rows]): [string, Row[]] => [t, rows.filter((r) => r.show !== false && has(t, r.label, r.detail, r.keywords))]).filter(([, rows]) => rows.length)
  const columns = [found(left), found(right)].filter((c) => c.length)
  const account = !needle || has('account profile password passkeys two-factor appearance theme', roleLabel[role], user.username, user.email, displayName(user))
  return (
    <div className="mx-auto max-w-[1200px]">
      <PageHeader title="Settings" actions={<SearchBox value={query} onChange={setQuery} placeholder="Find a setting" className="w-72 max-w-full" />} />
      {account ? (
        <Link to="/settings/account" className="mb-5 flex items-center gap-4 rounded-card border border-line bg-surface px-5 py-4 shadow-card transition-colors hover:bg-raised/60">
          <Avatar user={user} size="md" solid />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[15px] font-semibold">{displayName(user)}</span>
            <span className="w-hint block truncate">{[roleLabel[role] ?? role, user.email || window.location.host].join(' · ')}</span>
          </span>
          <span className="hidden font-medium text-primary-ink sm:block">Manage account</span>
          <ChevronRight size={16} className="text-primary-ink" aria-hidden />
        </Link>
      ) : null}
      <div className={cls('grid items-start gap-5', columns.length > 1 && 'lg:grid-cols-2')}>
        {columns.map((groups, i) => <div key={i} className="min-w-0 space-y-5">{groups.map(([title, rows]) => <Rows key={title} title={title} rows={rows} />)}</div>)}
      </div>
      {!account && !columns.length ? <p className="py-10 text-center text-muted">No matching settings. <button type="button" onClick={() => setQuery('')} className={link}>Show all</button></p> : null}
    </div>
  )
}

// ---- one settings page: its header, the menu of all settings, and the content ----

// The forms of a page tell the menu whether something is not saved, so a click there asks first.
const Unsaved = createContext<(form: string, dirty: boolean) => void>(() => {})

function Save(props: Parameters<typeof SaveBar>[0]) {
  const note = useContext(Unsaved)
  const id = useId()
  useEffect(() => {
    note(id, props.dirty)
    return () => note(id, false)
  }, [note, id, props.dirty])
  return <SaveBar {...props} />
}

function SettingsFrame({ page, description, actions, children }: { page: PageId; description?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  const { isAdmin } = useAuth()
  const navigate = useNavigate()
  const now = useNow()
  const unsaved = useRef(new Set<string>())
  const [leave, setLeave] = useState<PageId | null>(null)
  const note = useCallback((form: string, dirty: boolean) => void (dirty ? unsaved.current.add(form) : unsaved.current.delete(form)), [])
  const p = pages[page]
  // On a narrow screen the menu is a strip that scrolls sideways: bring the open page into view.
  const split = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const strip = split.current?.querySelector('[role=tablist]')
    const open = strip?.querySelector<HTMLElement>('[aria-selected=true]')
    if (strip && open) strip.scrollLeft += open.getBoundingClientRect().left - strip.getBoundingClientRect().left
  }, [page])
  const go = (id: PageId) => id !== page && (unsaved.current.size ? setLeave(id) : navigate(pages[id].to))
  return (
    <>
      <PageHeader title={p.label} description={description} actions={actions} icon={<CategoryIcon icon={p.icon} tone={p.tone} variant="page" />} crumbs={[{ label: 'Settings', to: '/settings' }, { label: p.label }]} />
      <div ref={split} className="w-split">
        <SectionNav label="All settings" value={page} onChange={go} items={(Object.keys(pages) as PageId[]).filter((id) => !pages[id].admin || isAdmin).map((id) => ({ id, label: pages[id].label, icon: pages[id].icon, tone: pages[id].tone, meta: now[id] }))} />
        <div className="min-w-0"><Unsaved.Provider value={note}>{children}</Unsaved.Provider></div>
      </div>
      <ConfirmDialog open={!!leave} onClose={() => setLeave(null)} title="Discard changes?" confirmLabel="Discard" onConfirm={() => leave && navigate(pages[leave].to)}>You changed this page and did not save it. Your changes will be lost.</ConfirmDialog>
    </>
  )
}

// ---- rows of a settings section with an icon: a switch, or a number ----

function SwitchRow({ icon, tone, ...rest }: { icon: LucideIcon; tone?: Tone } & Parameters<typeof Toggle>[0]) {
  return <div className="flex items-center gap-4"><CategoryIcon icon={icon} tone={tone} variant="nav" /><Toggle {...rest} className="min-w-0 flex-1" /></div>
}

/** `zero` says what 0 means, and shows while the value is 0. */
function NumberRow({ icon, tone, label, hint, name, value, onChange, suffix, min, max, zero }: { icon: LucideIcon; tone?: Tone; label: string; hint?: string; name?: string; value: number | undefined; onChange: (v: number) => void; suffix?: string; min?: number; max?: number; zero?: string }) {
  const id = useId()
  const err = useFieldError(name)
  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2.5">
        <CategoryIcon icon={icon} tone={tone} variant="nav" />
        <div className="toggle-text basis-44"><label htmlFor={id}>{label}</label>{hint ? <Hint id={id + '-d'} className="mt-0.5">{hint}</Hint> : null}</div>
        {zero && !value ? <span className="text-[13px] text-muted max-sm:order-last">{zero}</span> : null}
        <div className="relative w-40 max-sm:ml-11">
          <input id={id} type="number" inputMode="numeric" min={min} max={max} aria-invalid={err ? true : undefined} aria-describedby={err ? id + '-e' : hint ? id + '-d' : undefined} value={value ?? 0} onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))} className="w-input h-(--w-ctl) px-3 tnum" style={suffix ? { paddingRight: `calc(${suffix.length}ch + 22px)` } : undefined} />
          {suffix ? <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-[13px] text-muted">{suffix}</span> : null}
        </div>
      </div>
      {err ? <p id={id + '-e'} className="mt-1.5 text-right text-[13px] text-bad max-sm:text-left">{err}</p> : null}
    </div>
  )
}

/** The server's message for a setting that is chosen with tiles. */
function ChoiceError({ name }: { name: string }) {
  const err = useFieldError(name)
  return err ? <p className="flex items-center gap-1.5 !border-t-0 !pt-0 text-[13px] text-bad"><AlertTriangle size={13} className="shrink-0" aria-hidden />{err}</p> : null
}

// ---- console settings (stored in the database, applied at once) ----

function ConsoleForm({ page, title, description, actions, after, children }: { after?: ReactNode; page?: PageId; title?: string; description?: ReactNode; actions?: ReactNode; children: (s: any, set: (patch: any) => void) => ReactNode }) {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['settings'], queryFn: () => get<any>('/settings') })
  const [s, setS] = useState<any>(null)
  useEffect(() => {
    if (q.data) setS(clone(q.data))
  }, [q.data])
  const save = useMutation({ mutationFn: () => put('/settings', s), onSuccess: () => (qc.invalidateQueries({ queryKey: ['settings'] }), qc.invalidateQueries({ queryKey: ['me'] }), qc.invalidateQueries({ queryKey: ['certificates', 'account'] }), toast('Settings saved. They apply at once.')) })
  const dirty = !!s && JSON.stringify(s) !== JSON.stringify(q.data)
  const form = (
    <Load q={q}>
      {() => s ? (
        <FormErrors error={save.error}>
          <div>
            {children(s, (patch) => setS((o: any) => ({ ...o, ...patch })))}
            <Save dirty={dirty} busy={save.isPending} error={save.error} label="Save" onSave={() => save.mutate()} onUndo={() => setS(clone(q.data))} />
          </div>
        </FormErrors>
      ) : null}
    </Load>
  )
  if (page) return <SettingsFrame page={page} description={description} actions={actions}>{form}{after}</SettingsFrame>
  // The Let's Encrypt account: reached from the menu (HTTPS), not from Settings.
  return <><PageHeader title={title} description={description} actions={actions} crumbs={[{ label: 'Certificates', to: '/certificates' }, { label: title ?? '' }]} />{form}</>
}

const General = () => (
  <ConsoleForm page="general" description="Who gets into this console, and for how long.">
    {(s, set) => (
      <>
        <FormSection title="Sessions and wrong passwords" icon={Clock} tone="blue" description="The lock slows down password guessing. It applies per account and per address.">
          <NumberRow icon={Clock} tone="blue" label="Stay signed in for" suffix="hours" min={1} max={2160} hint="After this long without activity you are asked to sign in again." value={s.sessionHours} onChange={(v) => set({ sessionHours: v })} />
          <NumberRow icon={ShieldX} tone="red" label="Lock after failed attempts" suffix="tries" min={3} max={50} value={s.loginMaxFailures} onChange={(v) => set({ loginMaxFailures: v })} />
          <NumberRow icon={Lock} tone="amber" label="Lock for" suffix="min" min={1} max={1440} value={s.lockoutMinutes} onChange={(v) => set({ lockoutMinutes: v })} />
        </FormSection>
        <FormSection title="Two-factor sign-in" icon={Smartphone} tone="green" description="A code from an app after the password. Signing in with a passkey counts. Single sign-on is left to your provider.">
          <Choice label="Require two-factor sign-in" value={s.requireTwoFactor} columns={3} onChange={(v: string) => set({ requireTwoFactor: v })} options={[
            { value: 'off', icon: CircleOff, title: 'Off', text: 'Each person decides.' },
            { value: 'admins', icon: ShieldCheck, title: 'Administrators', text: 'Needed for the role with full access.' },
            { value: 'everyone', icon: Users, title: 'Everyone', text: 'Needed for every account.' },
          ]} />
          <ChoiceError name="requireTwoFactor" />
          <Hint className="!border-t-0 !pt-0">Have everyone set theirs up before you turn this on. Whoever signs in first with the password of an account without codes sets them up, also if the account has a passkey. People without codes see only the setup after their password.</Hint>
        </FormSection>
        <FormSection title="This console" icon={Laptop} tone="slate">
          <TextField label="Public address" name="publicUrl" hint="Single sign-on sends people back to this address. When it is empty, the address in the browser is used." value={s.publicUrl} onChange={(v) => set({ publicUrl: v })} placeholder={window.location.origin} mono />
          <NumberField label="Largest upload" suffix="MB" min={1} max={16384} hint="For website files and ZIP releases." value={s.uploadMaxMB} onChange={(v) => set({ uploadMaxMB: v })} />
        </FormSection>
      </>
    )}
  </ConsoleForm>
)

// ---- the console's own address: how it is reached, and by whom ----

type AccessChange = Partial<ConsoleAccess> & { approveProxies?: string; proxyOnServer?: boolean }
type Who = { who: 'all' | 'nets'; networks: string[]; keepOpen: boolean; requireTwoFactor: ConsoleAccess['requireTwoFactor'] }
const whoOf = (a: ConsoleAccess): Who => ({ who: a.networks.length ? 'nets' : 'all', networks: a.networks, keepOpen: a.keepOpen, requireTwoFactor: a.requireTwoFactor })

/** The network somebody is in, for "Add my network". Of a public IPv4 address only itself: its neighbours are strangers. */
function networkOf(address: string): { range: string; whole: boolean } {
  if (address.includes(':')) {
    // A device changes its own half of an IPv6 address every day; the first half is the network.
    const [head, tail] = address.split('::').map((s) => s.split(':').filter(Boolean))
    const zeros = tail ? Array<string>(Math.max(0, 8 - head.length - tail.length)).fill('0') : []
    return { range: [...head, ...zeros, ...(tail ?? [])].slice(0, 4).join(':') + '::/64', whole: true }
  }
  if (/^(10|192\.168|172\.(1[6-9]|2\d|3[01]))\./.test(address)) return { range: address.replace(/\.\d+$/, '.0/24'), whole: true }
  return { range: address, whole: false }
}

const CommandLine = ({ text }: { text: string }) => <span className="mt-2 flex flex-wrap items-center gap-2"><Code>{text}</Code><CopyButton text={text} /></span>

function Address() {
  const qc = useQueryClient()
  const toast = useToast()
  const { user, isAdmin, role } = useAuth()
  const q = useConsoleAccess()
  const address = useConsoleAddress()
  const [open, setOpen] = useState(false)
  const [v, setV] = useState<Who | null>(null)
  const [missing, setMissing] = useState<ApiError | null>(null) // no network in the list, which is not sent
  const [ask, setAsk] = useState<{ body: AccessChange; why: string } | null>(null) // about a proxy on this server
  const was = q.data ? JSON.stringify(whoOf(q.data)) : ''
  // Only a real change replaces what is being typed: the state is read again from time to time.
  useEffect(() => {
    if (was) setV(JSON.parse(was))
  }, [was])
  const save = useMutation({
    mutationFn: (body: AccessChange) => put<ConsoleAccess>('/console-access', body),
    onError: (e, body) => {
      if (e instanceof ApiError && e.code === 'proxy_on_server') setAsk({ body, why: e.message })
    },
    onSuccess: (a) => {
      setAsk(null)
      qc.setQueryData(['access'], a)
      setV(whoOf(a))
      for (const key of ['settings', 'me', 'access']) qc.invalidateQueries({ queryKey: [key] })
      toast('Saved. It applies at once.')
    },
  })
  if (!isAdmin) return <SettingsFrame page="address"><ErrorState error={new ApiError(403, 'forbidden', `Your role (${role}) does not allow this. It needs the admin role.`)} /></SettingsFrame>
  const change = (p: Partial<Who>) => (setMissing(null), setV((o) => (o ? { ...o, ...p } : o)))
  return (
    <SettingsFrame page="address" description="The name and HTTPS that Wabby uses for itself, and who can open it.">
      <Load q={q}>
        {(a) => {
          if (a.damaged) return <Notice tone="bad" title="Wabby cannot read who may open this console">{a.shut ? 'Only trusted networks could, so now nobody can, except while the command “wabby console open” holds.' : 'So it stays closed at the IP address of this server on port 80. The other ways in work as before.'} Delete the file access.json on the server and start Wabby again. Then set this page up again.
            {repairCommands.map((c) => <CommandLine key={c} text={c} />)}
            <p className="mt-2">This one opens the console for 30 minutes at the IP address of the server:</p>
            <CommandLine text={openCommand} />
          </Notice>
          if (!v) return null
          const old = whoOf(a)
          const nets = v.who === 'nets' ? v.networks : []
          const body: Partial<ConsoleAccess> = {}
          if (JSON.stringify(nets) !== JSON.stringify(a.networks)) body.networks = nets
          if (v.keepOpen !== a.keepOpen) body.keepOpen = v.keepOpen
          if (v.requireTwoFactor !== a.requireTwoFactor) body.requireTwoFactor = v.requireTwoFactor
          const mine = networkOf(a.yourAddress)
          const closes = a.windowUntil && !a.open ? `Open until ${new Date(a.windowUntil).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}, because somebody used the command “wabby console open” on the server.` : a.keepOpen ? 'Open, because the switch below says so.' : a.mode === 'setup' ? 'Open now. It closes when an administrator signs in at the secure address.' : a.mode === 'closed' ? `Closed since an administrator signed in at ${a.confirmedHost}.` : 'Closed. This installation opens the console at its own name, or on port 8090 if the compose file has the line for it.'
          return (
            <FormErrors error={missing ?? save.error}>
              <FormSection title="Secure address" icon={Lock} tone="green" description="How the console is reached now." actions={<Button variant={address.site ? 'secondary' : 'primary'} onClick={() => setOpen(true)}>{address.site ? 'Show' : 'Set up'}</Button>}>
                <ul className="w-rows !p-0 [&>li]:!px-6"><AddressRows settings /></ul>
                {user.hasPassword ? null : <Notice tone="warn" title="Your account cannot sign in at the IP address">It has no password. Passkeys work only at a name, and so does single sign-on, usually. Someone with access to the server can set one with the command “wabby-console reset-password”.</Notice>}
              </FormSection>
              <FormSection title="Who can open the console" icon={Users} tone="purple" description="Your websites stay open to everyone. This is only about the console.">
                <Choice label="Who can open the console" value={v.who} onChange={(who: Who['who']) => change({ who })} options={[
                  { value: 'nets', icon: Network, title: 'Only trusted networks', text: 'Your home network or VPN. Everyone else is refused.', disabled: !!a.addressProblem && !a.networks.length },
                  { value: 'all', icon: Globe, title: 'Everyone', text: 'Anyone who can reach this server sees the sign-in page.' },
                ]} />
                {a.addressProblem ? <Notice tone="warn" title={a.networks.length ? 'Look at who can open the console' : 'Trusted networks cannot be set from here'}>{a.addressProblem}</Notice> : null}
                {a.proxiesChanged ? (
                  <Notice tone="warn" title="The trusted proxies changed" actions={<Button small busy={save.isPending} onClick={() => save.mutate({ approveProxies: a.proxiesId })}>Approve them</Button>}>
                    <span className="[overflow-wrap:anywhere]">Who can open the console still goes by the proxies from before. Approve the new ones only if each of them is yours, because a proxy says where a visitor is. Now: {a.proxies || 'none'}.</span>
                  </Notice>
                ) : null}
                {v.who === 'nets' ? (
                  <ListField label="Trusted networks" name="networks" placeholder="192.168.1.0/24" value={v.networks} onChange={(networks) => change({ networks })} />
                ) : null}
                {v.who === 'nets' ? (
                  <div className="!border-t-0 !pt-0">
                    <Button small icon={Plus} disabled={!!a.addressProblem || v.networks.includes(mine.range)} onClick={() => change({ networks: [...v.networks, mine.range] })}>{mine.whole ? 'Add my network' : 'Add my address'}</Button>
                    <p className="w-hint mt-2.5">{a.yourAddress === 'unknown' ? null : `Wabby sees you at ${a.yourAddress}. This must be the address of your own device or network. If it belongs to a proxy, everybody who comes through that proxy gets in, and Wabby cannot notice every proxy by itself. `}It checks only this address, so if your devices use both IPv4 and IPv6, or a VPN, add those networks too. The list also holds for API tokens. It is not part of a backup.</p>
                    {a.proxies && !a.networks.length ? <p className="w-hint mt-2.5 [overflow-wrap:anywhere]">These trusted proxies may say where a visitor is, so each of them must be yours: {a.proxies}. Later changes to them need your approval here.</p> : null}
                    {a.proxies ? <p className="w-hint mt-2.5">{a.throughProxy ? `This page came through ${a.throughProxy}, so Wabby sees that it passes addresses on. If there are more proxies, open this page once through each of them.` : 'This page did not come through any of them, so Wabby cannot see whether they pass addresses on. Open this page once through each of them.'} Each one must overwrite the header with the address of the visitor. One that lets a header of the visitor pass lets everybody in.</p> : null}
                  </div>
                ) : null}
                <Toggle label="Require a passkey or two-factor code" checked={v.requireTwoFactor === 'everyone'} onChange={(on) => change({ requireTwoFactor: on ? 'everyone' : old.requireTwoFactor === 'everyone' ? 'off' : old.requireTwoFactor })}
                  // Not a plain text, which would be cut after its first sentence.
                  hint={<>Have everyone set up codes before you turn this on: whoever signs in first with the password of an account without codes sets them up. Single sign-on asks for no code here, that is left to your provider.{v.requireTwoFactor === 'admins' ? ' Now it is required for administrators only.' : ''}</>} />
                <ChoiceError name="requireTwoFactor" />
              </FormSection>
              <FormSection title="The IP address of this server" icon={Server} tone="slate" description={closes}>
                <Toggle label="Keep the IP address open" hint="Not encrypted, and if your router sends port 80 here, the internet can reach it too. The console then opens at http://SERVER-IP as well." checked={v.keepOpen} onChange={(keepOpen) => change({ keepOpen })} />
              </FormSection>
              <Save dirty={Object.keys(body).length > 0 || (v.who === 'nets' && !nets.length)} busy={save.isPending} error={missing ?? save.error} label="Save" onUndo={() => (save.reset(), setMissing(null), setV(old))}
                onSave={() => {
                  if (v.who !== 'nets' || nets.length) return save.mutate(body)
                  const message = `Add at least your own network. Wabby sees you at ${a.yourAddress}.`
                  save.reset()
                  setMissing(new ApiError(0, 'validation', message, [{ field: 'networks', message }]))
                }} />
            </FormErrors>
          )
        }}
      </Load>
      <SecureDialog open={open} onClose={() => setOpen(false)} />
      <ConfirmDialog open={!!ask} onClose={() => (save.reset(), setAsk(null))} danger={false} title="Does only your own proxy connect from there?" confirmLabel="Yes, only my proxy" busy={save.isPending} onConfirm={() => ask && save.mutate({ ...ask.body, proxyOnServer: true })}>
        {ask?.why}
      </ConfirmDialog>
    </SettingsFrame>
  )
}

export const LetsEncryptAccount = () => (
  <ConsoleForm title="Let's Encrypt account" description="The account Wabby uses to request certificates. You can also fill it in while you request the first certificate.">
    {(s, set) => {
      const a = (p: any) => set({ acme: { ...s.acme, ...p } })
      return (
        <>
          <FormSection title="Your account" icon={UserRoundCheck} tone="green" description="Who Let's Encrypt writes to, and when certificates are renewed.">
            <TextField label="Email address" name="acme.email" type="email" placeholder="you@example.com" hint="Let's Encrypt writes here only about problems with your certificates." value={s.acme.email} onChange={(v) => a({ email: v })} />
            <NumberField label="Renew this long before a certificate expires" suffix="days" min={5} max={60} value={s.acme.renewDays} onChange={(v) => a({ renewDays: v })} />
            <Toggle label={<>I agree to the <a className={link} href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">Let's Encrypt Subscriber Agreement</a></>} hint="Needed before the first certificate can be requested." checked={s.acme.agreeTos} onChange={(v) => a({ agreeTos: v })} />
          </FormSection>
          <FormSection title="Certificate authority" icon={Shield} tone="blue" description="Who signs the certificates.">
            <Choice label="Certificate service" value={s.acme.directory} columns={3} onChange={(directory: string) => a({ directory })} options={[
              { value: 'letsencrypt', icon: BadgeCheck, title: "Let's Encrypt", text: 'Public certificates for production websites.' },
              { value: 'letsencrypt-staging', icon: FlaskConical, title: 'Staging', text: 'Testing only. Browsers do not trust these.' },
              { value: 'custom', icon: Server, title: 'Custom ACME service', text: 'Any service with a directory address.' },
            ]} />
            {s.acme.directory === 'letsencrypt-staging' && <Notice tone="warn">Staging certificates are for testing. Browsers will show a trust warning.</Notice>}
            {s.acme.directory === 'custom' ? <TextField label="Directory address" name="acme.customUrl" value={s.acme.customUrl} onChange={(v) => a({ customUrl: v })} placeholder="https://acme.example.com/directory" mono /> : null}
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const SSO = () => (
  <ConsoleForm page="sso" description="Sign in to this console through an OpenID Connect provider. For example Authentik, Keycloak, Pocket ID, Google or Microsoft Entra.">
    {(s, set) => {
      const o = (p: any) => set({ oidc: { ...s.oidc, ...p } })
      const redirect = `${(s.publicUrl || window.location.origin).replace(/\/$/, '')}/api/v1/auth/oidc/callback`
      return (
        <>
          <FormSection title="Provider" icon={LogIn} tone="cyan" description="Register Wabby at your provider, then copy the details here.">
            <Toggle label="Allow single sign-on" hint="Signing in with a password keeps working, so a broken provider cannot lock you out." checked={s.oidc.enabled} onChange={(v) => o({ enabled: v })} />
            <div>
              <div className="text-[14px] font-semibold">Redirect address to enter at the provider</div>
              <div className="mt-2 flex items-center gap-2 rounded-input border border-line bg-raised/50 py-1.5 pr-1.5 pl-3">
                <span className="font-data min-w-0 flex-1 break-all">{redirect}</span><CopyButton text={redirect} />
              </div>
            </div>
            <TextField label="Issuer address" hint="Wabby reads the rest from its /.well-known/openid-configuration." value={s.oidc.issuer} onChange={(v) => o({ issuer: v })} placeholder="https://id.example.com" mono />
            <TextField label="Text on the sign-in button" value={s.oidc.buttonLabel} onChange={(v) => o({ buttonLabel: v })} />
            <TextField label="Client ID" value={s.oidc.clientId} onChange={(v) => o({ clientId: v })} mono autoComplete="off" />
            <SecretField label="Client secret" isSet={s.oidc.clientSecretSet} value={s.oidc.clientSecret} onChange={(v) => o({ clientSecret: v })} />
          </FormSection>
          <FormSection title="Who may sign in" icon={Users} tone="purple" description="A person is matched to a user by their verified email address.">
            <Choice label="People who are not users yet" value={s.oidc.defaultRole} columns={2} onChange={(v: string) => o({ defaultRole: v })} options={[
              { value: '', icon: UserX, title: 'Are refused', text: 'Recommended. Add each person under Users first, with their email address.' },
              { value: 'viewer', icon: Eye, title: 'Become a viewer', text: 'They look and change nothing.' },
              { value: 'operator', icon: Wrench, title: 'Become an operator', text: 'They manage websites and protection.' },
              { value: 'admin', icon: ShieldCheck, title: 'Become an administrator', text: 'Everyone your provider lets in gets full access.' },
            ]} />
            <ChoiceError name="oidc.defaultRole" />
            <ListField label="Always administrators" hint="Email addresses that become administrators when they sign in." placeholder="you@example.com" value={s.oidc.adminEmails} onChange={(v) => o({ adminEmails: v })} mono={false} />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const Alerts = () => (
  <ConsoleForm page="alerts" description="What creates a notification." actions={<LinkButton to="/notifications?tab=channels&from=settings" icon={Send}>Where they are sent</LinkButton>}>
    {(s, set) => {
      const a = (p: any) => set({ alerts: { ...s.alerts, ...p } })
      return (
        <>
          <FormSection title="Availability" icon={Activity} tone="green">
            <SwitchRow icon={Server} label="An upstream server goes down or comes back" checked={s.alerts.upstreamDown} onChange={(v) => a({ upstreamDown: v })} />
            {s.alerts.upstreamDown ? <NumberRow icon={Timer} label="Tell me after" suffix="minutes" min={0} max={1440} zero="At once" hint="A server that is back sooner sends no message, such as an app that restarts for an update." value={s.alerts.upstreamDownMinutes} onChange={(v) => a({ upstreamDownMinutes: v })} /> : null}
            <SwitchRow icon={Cpu} label="The engine is not reachable" checked={s.alerts.engineOffline} onChange={(v) => a({ engineOffline: v })} />
            <NumberRow icon={ServerCrash} label="Server errors above" suffix="%" min={0} max={100} zero="Off" hint="Share of 5xx answers over five minutes. 0 turns this off." value={s.alerts.errorRatePct} onChange={(v) => a({ errorRatePct: v })} />
          </FormSection>
          <FormSection title="Certificates and disk" icon={CalendarClock} tone="amber">
            <NumberRow icon={CalendarX} tone="green" label="Certificate expires within" suffix="days" min={1} max={60} value={s.alerts.certExpiryDays} onChange={(v) => a({ certExpiryDays: v })} />
            <NumberRow icon={HardDrive} tone="teal" label="Free disk space below" suffix="%" min={0} max={90} zero="Off" hint="0 turns this off." value={s.alerts.diskFreePct} onChange={(v) => a({ diskFreePct: v })} />
          </FormSection>
          <FormSection title="Security and changes" icon={ShieldCheck} tone="red">
            <NumberRow icon={ShieldX} label="Blocked requests in five minutes above" min={0} zero="Off" hint="A sudden wave of blocked requests. 0 turns this off." value={s.alerts.securitySpike} onChange={(v) => a({ securitySpike: v })} />
            <SwitchRow icon={CircleAlert} tone="red" label="Repeated failed sign-ins to this console" checked={s.alerts.failedSignIns} onChange={(v) => a({ failedSignIns: v })} />
            <SwitchRow icon={MapPin} tone="purple" label="Sign-in to this console from a new address" hint="Not used by this account in the last 90 days. A phone on mobile data can cause it more often." checked={s.alerts.newSignIn} onChange={(v) => a({ newSignIn: v })} />
            <SwitchRow icon={Send} tone="blue" label="Someone publishes a configuration" checked={s.alerts.configPublished} onChange={(v) => a({ configPublished: v })} />
          </FormSection>
        </>
      )
    }}
  </ConsoleForm>
)

const Retention = () => (
  <ConsoleForm page="retention" after={<AccessLogFiles />} description="Older data is removed every night. Shorter periods keep the database small.">
    {(s, set) => {
      const r = (p: any) => set({ retention: { ...s.retention, ...p } })
      return (
        <FormSection title="Keep for" icon={Database} tone="teal" description="In the console's own database.">
          <NumberRow icon={Activity} tone="blue" label="Statistics per minute" suffix="days" min={1} max={90} hint="Used by charts of up to 24 hours." value={s.retention.minuteDays} onChange={(v) => r({ minuteDays: v })} />
          <NumberRow icon={ChartPie} label="Statistics per hour" suffix="days" min={7} max={3650} hint="Used by longer charts." value={s.retention.hourDays} onChange={(v) => r({ hourDays: v })} />
          <NumberRow icon={Globe2} label="Top lists" suffix="days" min={1} max={365} hint="They hold IP addresses. Pages, visitors, countries, browsers and referrers, per hour." value={s.retention.topDays ?? 30} onChange={(v) => r({ topDays: v })} />
          <NumberRow icon={ShieldX} label="Security events" suffix="days" min={1} max={3650} value={s.retention.eventDays} onChange={(v) => r({ eventDays: v })} />
          <NumberRow icon={FileClock} tone="indigo" label="Audit log" suffix="days" min={30} max={3650} hint="Who changed what in this console." value={s.retention.auditDays} onChange={(v) => r({ auditDays: v })} />
        </FormSection>
      )
    }}
  </ConsoleForm>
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
  const dirty = !!a && JSON.stringify(a) !== JSON.stringify(q.data?.settings.accessLog)
  const set = (p: Partial<LogFiles>) => setA((o) => (o ? { ...o, ...p } : o))
  return (
    <Load q={q}>
      {() => a ? (
        <FormErrors error={save.error}>
          <div className="mt-6">
            <fieldset disabled={!canWrite} className="min-w-0">
              <FormSection title="Access log files" icon={ScrollText} tone="teal" description="One line per request, in the log volume. Part of the configuration: a change goes to the draft and takes effect when you publish.">
                <NumberRow icon={CalendarX} tone="teal" label="Delete files older than" suffix="days" min={0} max={3650} zero="Never" hint="0 keeps them until the number of files is reached. With a limit, a new file starts every day." value={a.maxAgeDays ?? 0} onChange={(v) => set({ maxAgeDays: v })} />
                <NumberRow icon={FileText} label="Start a new file at" suffix="MB" min={1} max={10240} value={a.maxSizeMB} onChange={(v) => set({ maxSizeMB: v })} />
                <NumberRow icon={Files} tone="teal" label="Keep files" suffix="files" min={1} max={1000} hint="The oldest goes first." value={a.maxFiles} onChange={(v) => set({ maxFiles: v })} />
              </FormSection>
            </fieldset>
            {canWrite ? <Save dirty={dirty} busy={save.isPending} error={save.error} text="The access log files are not saved yet" onSave={() => save.mutate()} onUndo={() => setA(clone(q.data!.settings.accessLog))} /> : null}
          </div>
        </FormErrors>
      ) : null}
    </Load>
  )
}

const BackupSchedule = () => (
  <ConsoleForm page="backups" description="A daily backup into the backup folder of the console's data volume." actions={<LinkButton to="/backups" icon={Archive}>All backups</LinkButton>}>
    {(s, set) => {
      const b = (p: any) => set({ backup: { ...s.backup, ...p } })
      const none = !s.backup.passphraseSet && !s.backup.passphrase
      return (
        <>
          <FormSection title="Passphrase" icon={KeyRound} tone="amber" description="Without it nobody can open a backup, so keep a copy somewhere else. It encrypts scheduled backups, and backups made by hand when you leave their passphrase empty.">
            <SecretField label="Backup passphrase" name="backup.passphrase" isSet={s.backup.passphraseSet} value={s.backup.passphrase} onChange={(v) => b({ passphrase: v })} hint={s.backup.passphraseSet ? undefined : 'At least 12 characters.'} />
          </FormSection>
          <FormSection title="Schedule" icon={CalendarClock} tone="indigo">
            <Toggle label="Back up every day" checked={s.backup.enabled} onChange={(v) => b({ enabled: v })} disabled={none} hint={none ? 'Set a passphrase first.' : undefined} />
            <SelectField label="At" hint="The clock of the server." value={String(s.backup.hour)} onChange={(v) => b({ hour: Number(v) })} options={Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: `${String(h).padStart(2, '0')}:00 (server time)` }))} />
            <NumberField label="Keep the newest" suffix="backups" min={1} max={365} hint="Older scheduled backups are deleted. Backups made by hand are kept." value={s.backup.keep} onChange={(v) => b({ keep: v })} />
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

type EnginePart = 'proxies' | 'limits' | 'lookups'
const enginePart = (field: string): EnginePart => (/^(trustedProxies|clientIPHeader|proxies)/.test(field) ? 'proxies' : /^(accessLog|geoip|crowdsec)/.test(field) ? 'lookups' : 'limits')

type CDN = { name: string; ranges: string[]; lists?: string[]; header: string }

function Engine() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const hash = useLocation().hash.slice(1)
  const part: EnginePart = hash === 'limits' || hash === 'lookups' ? hash : 'proxies'
  const show = (p: EnginePart) => navigate({ hash: p }, { replace: true })
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: any; geoipInstalled: boolean }>('/settings/engine') })
  const [s, setS] = useState<any>(null)
  useEffect(() => {
    if (q.data) setS(clone(q.data.settings))
  }, [q.data])
  const save = useMutation({
    mutationFn: () => put('/settings/engine', s),
    onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')),
    // Nothing to correct on this tab: go to the first setting that was refused.
    onError: (e) => {
      const parts = e instanceof ApiError ? e.fields.map((f) => enginePart(f.field)) : []
      if (parts.length && !parts.includes(part)) show(parts[0])
    },
  })
  const set = (p: any) => setS((o: any) => ({ ...o, ...p }))
  const log = (p: any) => set({ accessLog: { ...s.accessLog, ...p } })
  const crowdsec = (p: any) => set({ crowdsec: { ...s.crowdsec, ...p } })
  const dirty = !!s && JSON.stringify(s) !== JSON.stringify(q.data?.settings)
  const cdns: CDN[] = s?.proxies ?? []
  return (
    <SettingsFrame page="engine" description="The public side of Wabby. These settings are part of the configuration: a change goes to the draft and takes effect when you publish.">
      <Load q={q}>
        {() => s ? (
          <FormErrors error={save.error}>
            <Tabs value={part} onChange={show} tabs={[{ id: 'proxies', label: 'Proxies and CDNs', icon: Cloud }, { id: 'limits', label: 'Protocols and limits', icon: Gauge }, { id: 'lookups', label: 'Log and lookups', icon: ScrollText }]} />
            <fieldset disabled={!canWrite} className="min-w-0">
              {part === 'proxies' ? (
                <>
                  <FormSection title="Proxies in front of Wabby" icon={Network} tone="cyan" description="Only needed when another proxy or a CDN passes traffic on to Wabby. For example Cloudflare or a load balancer. If your websites sit behind different CDNs, add each one below instead.">
                    <ListField label="Trusted proxy addresses" name="trustedProxies" hint="Visitors cannot fake their address: only these proxies are believed. From everyone else the header with the visitor's address is ignored. Enter addresses or ranges, one per line." value={s.trustedProxies} onChange={(v) => set({ trustedProxies: v })} placeholder="173.245.48.0/20" />
                    <TextField label="Header with the visitor's address" name="clientIPHeader" mono list="client-ip-headers" placeholder="X-Forwarded-For" hint="Leave empty for X-Forwarded-For, which most proxies send. Cloudflare also sends CF-Connecting-IP; some CDNs use True-Client-IP or a name of their own. Believed only from the trusted addresses." value={s.clientIPHeader ?? ''} onChange={(v) => set({ clientIPHeader: v })} />
                    {s.clientIPHeader && s.trustedProxies.length === 0 ? <Notice tone="warn">Without trusted proxy addresses this header is ignored. Enter the address ranges of your proxy or CDN above.</Notice> : null}
                  </FormSection>
                  <FormSection title="CDNs with a header of their own" icon={Cloud} tone="orange" description="For websites that sit behind different CDNs. A request is read with the header of the CDN it comes from, and the headers of the other CDNs are removed before it reaches your app.">
                    {cdns.map((g, i) => {
                      const setG = (p: Partial<CDN>) => set({ proxies: cdns.map((o, j) => (j === i ? { ...o, ...p } : o)) })
                      const name = g.name || `CDN ${i + 1}`
                      return (
                        <div key={i} role="group" aria-label={name} className="space-y-4">
                          <div className="flex items-center gap-3">
                            <CategoryIcon icon={Cloud} tone="orange" variant="nav" />
                            <span className="min-w-0 flex-1 truncate text-[15px] font-semibold" aria-hidden>{name}</span>
                            <IconButton icon={Trash2} label={`Remove ${name}`} onClick={() => set({ proxies: cdns.filter((_, j) => j !== i) })} />
                          </div>
                          <div className="grid gap-x-8 gap-y-5 sm:grid-cols-2">
                            <TextField label="Name" name={`proxies.${i}.name`} placeholder="Cloudflare" value={g.name ?? ''} onChange={(v) => setG({ name: v })} />
                            <TextField label="Header with the visitor's address" name={`proxies.${i}.header`} mono list="client-ip-headers" placeholder="X-Forwarded-For" value={g.header ?? ''} onChange={(v) => setG({ header: v })} />
                            <Field label="IP lists with its addresses" name={`proxies.${i}.lists`} hint="Downloaded lists stay up to date by themselves. Manage them under Security, IP lists.">
                              {() => <ListPicker label={`Add an IP list to ${name}`} value={g.lists} onChange={(v) => setG({ lists: v })} />}
                            </Field>
                            <ListField label="Other addresses it connects from" name={`proxies.${i}.ranges`} hint="Not needed when a list has them all. Press Enter or a comma after each address or range." value={g.ranges} onChange={(v) => setG({ ranges: v })} placeholder="173.245.48.0/20" />
                          </div>
                        </div>
                      )
                    })}
                    <div className="flex flex-wrap items-center gap-2">
                      <KnownCDN used={cdns.flatMap((g) => g.lists ?? [])} onAdd={(g) => set({ proxies: [...cdns, g] })} />
                      <Button icon={Plus} small onClick={() => set({ proxies: [...cdns, { name: '', ranges: [], lists: [], header: '' }] })}>Add a CDN</Button>
                    </div>
                  </FormSection>
                  <datalist id="client-ip-headers"><option value="CF-Connecting-IP" /><option value="True-Client-IP" /><option value="X-Real-IP" /><option value="Fastly-Client-IP" /></datalist>
                </>
              ) : null}
              {part === 'limits' ? (
                <>
                  <FormSection title="Protocols" icon={Zap} tone="blue">
                    <Toggle label="HTTP/3" hint="Faster on poor connections. Needs UDP port 443 open in docker-compose.yaml and your firewall." checked={s.http3} onChange={(v) => set({ http3: v })} />
                  </FormSection>
                  <FormSection title="Limits" icon={Gauge} tone="amber" description="How much one request or connection may use.">
                    <NumberRow icon={Scale} tone="amber" label="Largest request body by default" name="defaultMaxBodyMB" suffix="MB" min={0} zero="No limit" hint="A route can set its own limit. 0 means no limit." value={s.defaultMaxBodyMB} onChange={(v) => set({ defaultMaxBodyMB: v })} />
                    <NumberRow icon={HardDrive} tone="amber" label="Space for uploads to PHP websites" name="phpUploadSpaceMB" suffix="MB" min={1024} max={1048576} hint="For all visitors together, and one visitor gets a quarter of it. Uploads are stored on the server until PHP takes them. When the space is full, uploads that hardly move are ended for new ones." value={s.phpUploadSpaceMB} onChange={(v) => set({ phpUploadSpaceMB: v })} />
                    <NumberRow icon={FileText} tone="amber" label="Largest request headers" name="maxHeaderKB" suffix="KB" min={4} max={1024} value={s.maxHeaderKB} onChange={(v) => set({ maxHeaderKB: v })} />
                    <NumberRow icon={Timer} label="Time to send the request headers" name="readHeaderTimeoutSec" suffix="s" min={1} max={300} hint="Cuts off clients that open a connection and stall." value={s.readHeaderTimeoutSec} onChange={(v) => set({ readHeaderTimeoutSec: v })} />
                    <NumberRow icon={Clock} tone="amber" label="Close idle connections after" name="idleTimeoutSec" suffix="s" min={1} max={3600} value={s.idleTimeoutSec} onChange={(v) => set({ idleTimeoutSec: v })} />
                    <NumberRow icon={Plug} tone="amber" label="Most connections at once" name="maxConnections" min={0} zero="No limit" hint="At least 100, or 0 for no limit." value={s.maxConnections} onChange={(v) => set({ maxConnections: v })} />
                  </FormSection>
                </>
              ) : null}
              {part === 'lookups' ? (
                <>
                  <FormSection title="Access log" icon={ScrollText} tone="teal" description={<>Query strings and secret headers are never recorded. How long it is kept is set under <Link className={link} to="/settings/retention">Data retention</Link>.</>}>
                    <Toggle label="Write the access log to files" hint="As JSON lines, to the log volume." checked={s.accessLog.enabled} onChange={(v) => log({ enabled: v })} />
                    <Toggle label="Shorten visitor addresses" hint="Stores 203.0.113.0 instead of 203.0.113.57. Security rules still see the full address." checked={s.accessLog.maskIPs} onChange={(v) => log({ maskIPs: v })} />
                  </FormSection>
                  <FormSection title="Country lookup" icon={Globe2} tone="cyan" description={<>Needs a country database. Upload one under <Link className={link} to="/security/geo">Security profiles, Countries</Link>.</>}>
                    <Toggle label="Look up the country of each visitor" checked={s.geoip} onChange={(v) => set({ geoip: v })} disabled={!q.data?.geoipInstalled} hint={q.data?.geoipInstalled ? undefined : 'No database is installed.'} />
                  </FormSection>
                  <FormSection title="CrowdSec" icon={Ban} tone="red" description="Blocks addresses that your own CrowdSec installation has decided to ban. Wabby asks its local API; nothing is sent to anyone else.">
                    <Toggle label="Use CrowdSec decisions" checked={s.crowdsec.enabled} onChange={(v) => crowdsec({ enabled: v })} />
                    {s.crowdsec.enabled ? (
                      <>
                        <TextField label="Address of the CrowdSec API" name="crowdsec.url" value={s.crowdsec.url} onChange={(v) => crowdsec({ url: v })} placeholder="http://crowdsec:8080" mono />
                        <SecretField label="Bouncer key" name="crowdsec.apiKey" isSet={s.crowdsec.apiKeySet} value={s.crowdsec.apiKey} onChange={(v) => crowdsec({ apiKey: v })} hint={s.crowdsec.apiKeySet ? undefined : 'Create one with: cscli bouncers add wabby'} />
                        <NumberField label="Ask every" suffix="s" min={5} max={3600} value={s.crowdsec.intervalSec} onChange={(v) => crowdsec({ intervalSec: v })} />
                      </>
                    ) : null}
                  </FormSection>
                </>
              ) : null}
            </fieldset>
            {canWrite ? <Save dirty={dirty} busy={save.isPending} error={save.error} onSave={() => save.mutate()} onUndo={() => setS(clone(q.data!.settings))} /> : null}
          </FormErrors>
        ) : null}
      </Load>
    </SettingsFrame>
  )
}

// ---- API tokens ----

type Token = { id: string; name: string; role: string; createdAt: string; lastUsedAt: string; expiresAt: string; owner: string }

const tokenRoles = [
  { value: 'viewer', title: 'Viewer', icon: Eye, text: 'Looks, changes nothing.' },
  { value: 'operator', title: 'Operator', icon: Wrench, text: 'Manages websites and protection.' },
  { value: 'admin', title: 'Administrator', icon: ShieldCheck, text: 'Everything, also users and roles.' },
]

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
  const add = () => (create.reset(), setForm({ name: '', role: role === 'admin' ? 'operator' : role, expiresDays: 90 }))
  return (
    <SettingsFrame page="tokens" description="Lets a script or the wabby-cli tool act with a role you choose, without your password." actions={<Button variant="primary" icon={Plus} onClick={add}>Create token</Button>}>
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Token>
              rows={rows}
              rowKey={(t) => t.id}
              empty={<EmptyState icon={KeyRound} title="No API tokens" action={<Button variant="primary" icon={Plus} onClick={add}>Create token</Button>}>The API is described at <a className={link} href="/api/v1/openapi.json" target="_blank" rel="noreferrer">/api/v1/openapi.json</a>.</EmptyState>}
              columns={[
                { key: 'name', header: 'Name', cell: (t) => (
                  <span className="flex items-center gap-3">
                    <CategoryIcon icon={KeyRound} variant="metric" />
                    <span className="min-w-0"><span className="block font-semibold">{t.name}</span><span className="w-hint block">{[roleLabel[t.role] ?? t.role, isAdmin ? t.owner : ''].filter(Boolean).join(' · ')}</span></span>
                  </span>
                ) },
                { key: 'used', header: 'Last used', cell: (t) => (t.lastUsedAt ? ago(t.lastUsedAt) : <span className="text-muted">Never</span>), hideBelow: 'md' },
                { key: 'exp', header: 'Expires', cell: (t) => (t.expiresAt ? (new Date(t.expiresAt) < new Date() ? <Status of="expired" /> : fmtDate(t.expiresAt)) : 'Never') },
                { key: 'act', header: '', align: 'right', cell: (t) => <Button small variant="danger" icon={Trash2} onClick={() => (revoke.reset(), setRemove(t))}>Revoke</Button> },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog open={!!form} onClose={() => setForm(null)} title="Create API token" icon={KeyRound} width={600} footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={create.isPending} onClick={() => create.mutate()}>Create</Button></>}>
        {form ? (
          <FormErrors error={create.error}>
            <div className="space-y-5">
              <TextField label="Name" name="name" hint="What uses it, for example “deploy script”." value={form.name} onChange={(v) => setForm({ ...form, name: v })} autoFocus />
              <div>
                <Choice label="Role" columns={3} value={form.role} onChange={(v) => setForm({ ...form, role: v })} options={tokenRoles.filter((r) => roleRank[r.value] <= roleRank[role])} />
                <Hint className="mt-2">Give it the lowest role that does the job.</Hint>
                <ChoiceError name="role" />
              </div>
              <SelectField label="Expires" value={String(form.expiresDays)} onChange={(v) => setForm({ ...form, expiresDays: Number(v) })} options={[{ value: '30', label: 'In 30 days' }, { value: '90', label: 'In 90 days' }, { value: '365', label: 'In one year' }, { value: '0', label: 'Never' }]} />
              <SaveError error={create.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <Dialog open={!!made} onClose={() => setMade(null)} title="Copy the token now" icon={KeyRound} footer={<Button variant="primary" onClick={() => setMade(null)}>I have copied it</Button>}>
        {made ? (
          <div className="space-y-4">
            <Notice tone="warn">This is the only time the token is shown. Wabby stores only a fingerprint of it.</Notice>
            <Code block>{made.token}</Code>
            <CopyButton text={made.token} label="Copy token" />
            <p className="w-hint">Send it as <Code>Authorization: Bearer …</Code>, or set <Code>WABBY_TOKEN</Code> for wabby-cli.</p>
          </div>
        ) : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Revoke token?" name={remove?.name} confirmLabel="Revoke" busy={revoke.isPending} error={revoke.error} onConfirm={() => remove && revoke.mutate(remove.id)}>Whatever uses this token stops working at once.</ConfirmDialog>
    </SettingsFrame>
  )
}

// ---- cache ----

type CacheNow = { entries: number; bytes: number; maxBytes: number; diskOn: boolean; diskEntries: number; diskBytes: number; diskMaxBytes: number }
type CacheForm = { cacheMB: number; cacheDiskMB: number; cacheMaxObjectMB: number; cacheMaxAgeHours: number }

/** How full one level of the cache is. */
function Level({ icon, label, entries, bytes, max, off }: { icon: LucideIcon; label: string; entries: number; bytes: number; max: number; off?: boolean }) {
  return (
    <div>
      <div className="flex items-center gap-2.5 text-[13px] font-medium text-muted"><CategoryIcon icon={icon} tone={off ? 'slate' : undefined} variant="metric" />{label}</div>
      <div className="display mt-3 text-[26px] leading-8 font-semibold tnum">{off ? 'Off' : fmtBytes(bytes)}</div>
      <div className="w-hint mt-1">{off ? 'Turn it on under Limits.' : `of ${fmtBytes(max)}, ${fmtNum(entries)} ${entries === 1 ? 'answer' : 'answers'}`}</div>
      {off ? null : <div className="mt-3"><Bar value={bytes} max={max} /></div>}
    </div>
  )
}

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
  const dirty = !!f && !!q.data && JSON.stringify(f) !== JSON.stringify(pick(q.data.settings))
  const set = (p: Partial<CacheForm>) => setF((o) => (o ? { ...o, ...p } : o))
  return (
    <SettingsFrame page="cache" description="Answers of your apps, kept so the next visitor gets them at once. Only reverse proxy routes with caching on use it, and only answers the app allows to be shared.">
      <FormSection title="What it holds now" icon={HardDrive} tone="teal">
        {now.error ? <p className="text-muted">The engine is not reachable.</p> : (
          <Load q={now} rows={2}>
            {(c) => (
              <div className="grid gap-x-12 gap-y-6 sm:grid-cols-2">
                <Level icon={MemoryStick} label="In memory" entries={c.entries} bytes={c.bytes} max={c.maxBytes} />
                <Level icon={Database} label="On disk" entries={c.diskEntries} bytes={c.diskBytes} max={c.diskMaxBytes} off={!c.diskOn} />
              </div>
            )}
          </Load>
        )}
      </FormSection>
      <div className="mt-6">
        <Load q={q}>
          {() => f ? (
            <FormErrors error={save.error}>
              <fieldset disabled={!canWrite} className="min-w-0">
                <FormSection title="Limits" icon={Gauge} tone="amber" description="Saved to the draft, and used after you publish. Publishing keeps the cached answers of websites it does not change.">
                  <NumberRow icon={MemoryStick} label="Memory" name="cacheMB" suffix="MB" min={1} max={16384} hint="The fastest level. Emptied when Wabby restarts." value={f.cacheMB} onChange={(v) => set({ cacheMB: v })} />
                  <NumberRow icon={Clock} tone="amber" label="Keep an answer at most" name="cacheMaxAgeHours" suffix="hours" min={1} max={720} hint="Even when the app allows longer. Up to 30 days." value={f.cacheMaxAgeHours} onChange={(v) => set({ cacheMaxAgeHours: v })} />
                  <SwitchRow icon={Database} label="Also keep cached answers on disk" hint="They stay after a restart or an update, and larger answers fit. Kept in the data volume, under cache." checked={f.cacheDiskMB > 0} onChange={(v) => set({ cacheDiskMB: v ? 1024 : 0 })} />
                  {f.cacheDiskMB > 0 ? (
                    <>
                      <NumberRow icon={HardDrive} tone="teal" label="Disk space" name="cacheDiskMB" suffix="MB" min={1} max={4194304} hint="The least used answers go first when it is full." value={f.cacheDiskMB} onChange={(v) => set({ cacheDiskMB: v })} />
                      <NumberRow icon={Scale} tone="teal" label="Largest answer to cache" name="cacheMaxObjectMB" suffix="MB" min={1} max={4096} hint="Memory keeps answers up to 8 MB; larger ones go to disk only." value={f.cacheMaxObjectMB} onChange={(v) => set({ cacheMaxObjectMB: v })} />
                    </>
                  ) : null}
                </FormSection>
              </fieldset>
              {canWrite ? <Save dirty={dirty} busy={save.isPending} error={save.error} onSave={() => save.mutate()} onUndo={() => setF(pick(q.data!.settings))} /> : null}
            </FormErrors>
          ) : null}
        </Load>
      </div>
      {canWrite ? (
        <FormErrors error={clear.error}>
          <div className="mt-6">
            <FormSection title="Clear" icon={Eraser} tone="red" description="For when an app changed and visitors still see the old answer.">
              <Field label="Clear one address" name="address" wide hint="A host, or a host and the start of a path. Every cached answer that starts with it is removed.">
                {(p) => (
                  <div className="flex gap-2.5">
                    <input {...p} value={address} onChange={(e) => setAddress(e.target.value)} placeholder="shop.example.com/images/" className="w-input font-data h-(--w-ctl) min-w-0 px-3" />
                    <Button icon={Eraser} busy={clear.isPending && !all} disabled={!address.trim()} onClick={() => clear.mutate({ address })}>Clear</Button>
                  </div>
                )}
              </Field>
              {clear.error && !all ? <SaveError error={clear.error} /> : null}
              <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
                <div className="toggle-text basis-52"><div className="text-[14px] font-semibold">Everything</div><p className="w-hint">Your apps answer the next visitors again.</p></div>
                <Button variant="danger" icon={Trash2} onClick={() => (clear.reset(), setAll(true))}>Clear the whole cache</Button>
              </div>
            </FormSection>
          </div>
        </FormErrors>
      ) : null}
      <ConfirmDialog open={all} onClose={() => setAll(false)} title="Clear the whole cache?" confirmLabel="Clear cache" busy={clear.isPending} error={clear.error} onConfirm={() => clear.mutate({})}>
        Every cached answer of every website is removed, in memory and on disk. The next visitors are answered by your apps again.
      </ConfirmDialog>
    </SettingsFrame>
  )
}

// ---- website defaults (part of the configuration, like the engine settings) ----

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
  const dirty = !!d && JSON.stringify(d) !== JSON.stringify(q.data?.settings.siteDefaults)
  return (
    <SettingsFrame page="websites" description="What every website does unless it makes its own choice. A website changes it under its HTTPS and Configuration. A change here goes to the draft and takes effect when you publish.">
      <Load q={q}>
        {() => d ? (
          <FormErrors error={save.error}>
            <fieldset disabled={!canWrite} className="min-w-0">
              <FormSection title="HTTPS" icon={Lock} tone="green" description="For websites that use HTTPS. Including subdomains and the browser preload list are set per website only.">
                <DefaultTLSFields value={d} onChange={setD} />
              </FormSection>
              <FormSection title="When something goes wrong" icon={AlertTriangle} tone="orange" description="The page visitors see when Wabby itself answers with an error. That happens when the app behind a website is down (502, 503, 504), nothing is served at the address (404), the request was refused, or the website is in maintenance mode. Programs that call an API always get the short text. The page is kept in the configuration, never in a website's folder.">
                <ErrorPageFields value={d.errorPage} onChange={(p) => setD({ ...d, errorPage: p })} name="siteDefaults.errorPage.html" />
              </FormSection>
            </fieldset>
            {canWrite ? <Save dirty={dirty} busy={save.isPending} error={save.error} onSave={() => save.mutate()} onUndo={() => setD(clone(q.data!.settings.siteDefaults))} /> : null}
          </FormErrors>
        ) : null}
      </Load>
    </SettingsFrame>
  )
}

export default function SettingsPage() {
  return (
    <Routes>
      <Route index element={<Index />} />
      <Route path="general" element={<General />} />
      <Route path="address" element={<Address />} />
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
