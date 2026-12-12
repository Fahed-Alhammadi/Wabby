import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity, ArchiveRestore, ArrowLeftRight, Ban, BarChart3, Bell, Bot, ChevronsLeft, ChevronsRight, CircleUser, CloudCog, CornerUpRight, FileClock,
  FolderOpen, Gauge, GitBranch, Globe, Globe2, HeartPulse, History, KeyRound, LayoutDashboard, Lock, LogOut, Menu, Monitor, Moon, ScrollText,
  Server, Settings, ShieldAlert, ShieldCheck, SlidersHorizontal, Sun, Upload, Users, Waypoints,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, post, put, setCsrf } from './api'
import type { DiffEntry } from './api'
import { applyTheme, invalidateConfig, useAuth, useConfigStatus, useEngine, useLiveUpdates } from './data'
import { cls, fmtDate } from './lib'
import { Badge, Button, Code, Dialog, IconButton, Load, Logo, Notice, SaveError, TextField, useToast } from './ui'

type NavItem = { to: string; label: string; icon: LucideIcon; admin?: boolean; end?: boolean }
const nav: { title: string; items: NavItem[] }[] = [
  { title: '', items: [{ to: '/', label: 'Dashboard', icon: LayoutDashboard, end: true }] },
  {
    title: 'Serve',
    items: [
      { to: '/sites', label: 'Websites', icon: Globe },
      { to: '/routes', label: 'Reverse proxies', icon: Waypoints },
      { to: '/pools', label: 'Upstreams', icon: Server },
      { to: '/redirects', label: 'Redirects', icon: CornerUpRight },
      { to: '/streams', label: 'TCP / UDP', icon: ArrowLeftRight },
      { to: '/files', label: 'Files', icon: FolderOpen },
      { to: '/deployments', label: 'Deployments', icon: GitBranch },
    ],
  },
  {
    title: 'HTTPS',
    items: [
      { to: '/certificates', label: 'Certificates', icon: Lock },
      { to: '/dns', label: 'DNS providers', icon: CloudCog },
      { to: '/ca', label: 'Internal CA', icon: KeyRound },
    ],
  },
  {
    title: 'Protect',
    items: [
      { to: '/security', label: 'Shield overview', icon: ShieldCheck, end: true },
      { to: '/security/policies', label: 'Security profiles', icon: SlidersHorizontal },
      { to: '/security/ip', label: 'IP rules', icon: Ban },
      { to: '/security/bots', label: 'Bots', icon: Bot },
      { to: '/security/rates', label: 'Rate limits', icon: Gauge },
      { to: '/security/geo', label: 'Countries', icon: Globe2 },
      { to: '/security/access', label: 'Sign-in protection', icon: CircleUser },
      { to: '/security/events', label: 'Security events', icon: ShieldAlert },
    ],
  },
  {
    title: 'Observe',
    items: [
      { to: '/analytics', label: 'Insights', icon: BarChart3 },
      { to: '/logs', label: 'Access logs', icon: ScrollText },
      { to: '/health', label: 'Health checks', icon: HeartPulse },
      { to: '/notifications', label: 'Notifications', icon: Bell },
    ],
  },
  {
    title: 'Manage',
    items: [
      { to: '/revisions', label: 'Configuration history', icon: History },
      { to: '/backups', label: 'Backups', icon: ArchiveRestore, admin: true },
      { to: '/users', label: 'Users & roles', icon: Users, admin: true },
      { to: '/audit', label: 'Audit log', icon: FileClock, admin: true },
      { to: '/settings', label: 'Settings', icon: Settings },
    ],
  },
]

function Sidebar({ collapsed, onNavigate, version }: { collapsed: boolean; onNavigate?: () => void; version?: string }) {
  const { isAdmin } = useAuth()
  return (
    <div className="flex h-full flex-col bg-side">
      <Link to="/" onClick={onNavigate} className={cls('flex h-16 shrink-0 items-center gap-2.5 border-b border-line', collapsed ? 'justify-center' : 'px-4')}>
        <Logo size={30} />
        {collapsed ? null : (
          <span>
            <span className="block text-[18px] leading-5 font-bold">Wabby</span>
            <span className="block text-[11px] text-muted">Serve. Route. Protect.</span>
          </span>
        )}
      </Link>
      <nav aria-label="Main" className="min-h-0 flex-1 overflow-y-auto px-2 py-3">
        {nav.map((group, gi) => (
          <div key={gi} className="mb-3">
            {group.title && !collapsed ? <div className="px-2.5 pb-1 text-[11px] font-semibold text-muted">{group.title}</div> : null}
            {group.title && collapsed ? <div className="mx-2 mb-2 border-t border-line" /> : null}
            <ul className="space-y-0.5">
              {group.items
                .filter((i) => !i.admin || isAdmin)
                .map((it) => (
                  <li key={it.to}>
                    <NavLink
                      to={it.to}
                      end={it.end}
                      onClick={onNavigate}
                      title={collapsed ? it.label : undefined}
                      className={({ isActive }) =>
                        cls('flex h-9 items-center gap-2.5 rounded-input font-medium', collapsed ? 'justify-center' : 'px-2.5', isActive ? 'bg-primary text-white' : 'text-muted hover:bg-raised hover:text-ink')
                      }
                    >
                      <it.icon size={18} aria-hidden />
                      {collapsed ? <span className="sr-only">{it.label}</span> : it.label}
                    </NavLink>
                  </li>
                ))}
            </ul>
          </div>
        ))}
      </nav>
      {collapsed || !version ? null : (
        <Link to="/about" onClick={onNavigate} className="m-2 flex items-center gap-2.5 rounded-card border border-line px-3 py-2 text-[12px] text-muted hover:bg-raised">
          <Logo size={18} />
          Wabby {version}
        </Link>
      )}
    </div>
  )
}

/** Review of the draft: what changed, whether it is valid, then publish or discard. */
export function PublishDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { canWrite } = useAuth()
  const [comment, setComment] = useState('')
  const diff = useQuery({ queryKey: ['config', 'diff', 'draft'], queryFn: () => get<DiffEntry[]>('/config/diff?from=active&to=draft'), enabled: open })
  const check = useQuery({ queryKey: ['config', 'validate'], queryFn: () => post<{ ok: boolean; engineChecked?: boolean; message?: string; errors?: { field: string; message: string }[] }>('/config/validate'), enabled: open, gcTime: 0 })
  const publish = useMutation({
    mutationFn: () => post('/config/publish', { comment }),
    onSuccess: (rev: any) => {
      invalidateConfig(qc)
      qc.invalidateQueries({ queryKey: ['engine'] })
      toast(`Published as ${rev.name}. The engine is running it now.`)
      setComment('')
      onClose()
    },
    onError: () => qc.invalidateQueries({ queryKey: ['config'] }),
  })
  const discard = useMutation({
    mutationFn: () => post('/config/discard'),
    onSuccess: () => {
      invalidateConfig(qc)
      toast('The draft was discarded.', 'info')
      onClose()
    },
  })
  useEffect(() => {
    if (open) publish.reset()
  }, [open]) // eslint-disable-line
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Review and publish"
      width={760}
      footer={
        canWrite ? (
          <>
            <Button variant="danger" busy={discard.isPending} disabled={!diff.data?.length} onClick={() => discard.mutate()} className="mr-auto">
              Discard draft
            </Button>
            <Button onClick={onClose}>Close</Button>
            <Button variant="primary" icon={Upload} busy={publish.isPending} disabled={!diff.data?.length || check.data?.ok === false} onClick={() => publish.mutate()}>
              Publish
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>Close</Button>
        )
      }
    >
      <div className="space-y-4">
        <p className="text-muted">Nothing below is live yet. Publishing sends the whole draft to the engine in one step; if the engine refuses it, the running configuration stays as it is.</p>
        {check.data ? (
          check.data.ok ? (
            <Notice tone="ok" title="The draft is valid">{check.data.engineChecked ? 'The engine checked it as well.' : check.data.message}</Notice>
          ) : (
            <Notice tone="bad" title={check.data.message || 'The draft has problems'}>
              <ul className="list-disc pl-4">{check.data.errors?.map((e, i) => <li key={i}><span className="font-mono text-[12px]">{e.field}</span>: {e.message}</li>)}</ul>
            </Notice>
          )
        ) : null}
        <Load q={diff} rows={3}>
          {(entries) => (entries.length === 0 ? <p className="py-4 text-center text-muted">There are no unpublished changes.</p> : <DiffList entries={entries} />)}
        </Load>
        {canWrite && diff.data?.length ? <TextField label="Comment (optional)" hint="Shown in the configuration history." value={comment} onChange={setComment} maxLength={200} /> : null}
        <SaveError error={publish.error ?? discard.error} />
      </div>
    </Dialog>
  )
}

export function DiffList({ entries }: { entries: DiffEntry[] }) {
  const [openId, setOpenId] = useState<string | null>(null)
  const tone = { added: 'ok', removed: 'bad', changed: 'info' } as const
  return (
    <ul className="divide-y divide-line rounded-card border border-line">
      {entries.map((e) => {
        const key = e.kind + e.id
        const open = openId === key
        return (
          <li key={key}>
            <button type="button" aria-expanded={open} onClick={() => setOpenId(open ? null : key)} className="flex w-full items-center gap-3 px-3 py-2.5 text-left hover:bg-raised/60">
              <Badge tone={tone[e.change]}>{e.change === 'added' ? 'Added' : e.change === 'removed' ? 'Removed' : 'Changed'}</Badge>
              <span className="text-muted">{e.label}</span>
              <span className="min-w-0 flex-1 truncate font-medium">{e.name || e.id}</span>
              {e.note ? <span className="text-[12px] text-muted">{e.note}</span> : null}
            </button>
            {open ? (
              <div className="grid gap-3 border-t border-line bg-bg p-3 md:grid-cols-2">
                {e.change !== 'added' ? <div><div className="mb-1 text-[12px] font-medium text-muted">Before</div><Code block>{e.before}</Code></div> : null}
                {e.change !== 'removed' ? <div><div className="mb-1 text-[12px] font-medium text-muted">After</div><Code block>{e.after}</Code></div> : null}
              </div>
            ) : null}
          </li>
        )
      })}
    </ul>
  )
}

function ThemeButton() {
  const { user } = useAuth()
  const qc = useQueryClient()
  const order = ['system', 'light', 'dark']
  const current = order.includes(user.theme) ? user.theme : 'system'
  const next = order[(order.indexOf(current) + 1) % 3]
  const Icon = current === 'light' ? Sun : current === 'dark' ? Moon : Monitor
  const save = useMutation({
    mutationFn: () => put('/auth/profile', { name: user.name, email: user.email, theme: next }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['me'] }),
  })
  return <IconButton icon={Icon} label={`Theme: ${current}. Switch to ${next}.`} onClick={() => (applyTheme(next), save.mutate())} />
}

function UserMenu() {
  const { user } = useAuth()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const logout = useMutation({
    mutationFn: () => post('/auth/logout'),
    onSettled: () => {
      setCsrf('')
      qc.clear()
      navigate('/login')
    },
  })
  const initial = (user.name || user.username || '?').slice(0, 1).toUpperCase()
  return (
    <div className="flex items-center gap-1">
      <Link to="/settings/account" className="flex h-9 items-center gap-2 rounded-input px-1.5 hover:bg-raised" title="Your account">
        <span className="flex h-7 w-7 items-center justify-center rounded-full bg-primary text-[13px] font-semibold text-white" aria-hidden>{initial}</span>
        <span className="hidden max-w-32 truncate font-medium sm:block">{user.name || user.username}</span>
      </Link>
      <IconButton icon={LogOut} label="Log out" onClick={() => logout.mutate()} />
    </div>
  )
}

export function Shell() {
  const [collapsed, setCollapsed] = useState(() => window.innerWidth < 1100)
  const [drawer, setDrawer] = useState(false)
  const [review, setReview] = useState(false)
  const { canWrite } = useAuth()
  const live = useLiveUpdates()
  const status = useConfigStatus()
  const engine = useEngine(10000)
  const about = useQuery({ queryKey: ['about'], queryFn: () => get('/system/about'), staleTime: Infinity })
  const notes = useQuery({ queryKey: ['notifications', 'count'], queryFn: () => get<{ unread: number }>('/notifications?limit=1'), refetchInterval: 30000 })
  const loc = useLocation()
  useEffect(() => {
    setDrawer(false)
    document.getElementById('main')?.scrollTo(0, 0)
  }, [loc.pathname])
  const online = engine.data?.online ?? status.data?.engineOnline
  return (
    <div className="flex h-screen overflow-hidden">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:m-2 focus:rounded focus:bg-primary focus:px-3 focus:py-2 focus:text-white">Skip to content</a>
      <aside className={cls('hidden shrink-0 border-r border-line md:block', collapsed ? 'w-16' : 'w-60')}>
        <Sidebar collapsed={collapsed} version={about.data?.version} />
      </aside>
      {drawer ? (
        <div className="fixed inset-0 z-40 md:hidden">
          <div className="absolute inset-0 bg-black/60" onClick={() => setDrawer(false)} aria-hidden />
          <aside className="absolute inset-y-0 left-0 w-64 border-r border-line shadow-2xl">
            <Sidebar collapsed={false} onNavigate={() => setDrawer(false)} version={about.data?.version} />
          </aside>
        </div>
      ) : null}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-16 shrink-0 items-center gap-2 border-b border-line bg-side px-3 md:px-5">
          <IconButton icon={Menu} label="Open menu" className="md:hidden" onClick={() => setDrawer(true)} />
          <IconButton icon={collapsed ? ChevronsRight : ChevronsLeft} label={collapsed ? 'Expand menu' : 'Collapse menu'} className="hidden md:inline-flex" onClick={() => setCollapsed(!collapsed)} />
          <div className="flex min-w-0 items-center gap-2">
            {online === undefined ? null : online ? (
              <Badge tone="ok" icon={Activity} title="The console is connected to the engine">Engine online</Badge>
            ) : (
              <Badge tone="bad" title={engine.data?.message}>Engine offline</Badge>
            )}
            {status.data?.active ? <span className="hidden text-[13px] text-muted lg:inline" title={`Published ${fmtDate(status.data.active.createdAt)} by ${status.data.active.author}`}>Running {status.data.engineRevision || status.data.active.name}</span> : null}
          </div>
          <div className="ml-auto flex items-center gap-1.5">
            {status.data?.pending ? (
              <Button variant="primary" small icon={Upload} onClick={() => setReview(true)}>
                {canWrite ? 'Review & publish' : 'Unpublished changes'}
                <span className="rounded-full bg-white/20 px-1.5 text-[11px] tnum">{status.data.changes}</span>
              </Button>
            ) : null}
            <Link to="/notifications" className="relative inline-flex h-8 w-8 items-center justify-center rounded-input text-muted hover:bg-raised hover:text-ink" aria-label={`Notifications${notes.data?.unread ? `, ${notes.data.unread} unread` : ''}`} title="Notifications">
              <Bell size={18} aria-hidden />
              {notes.data?.unread ? <span className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-bad px-1 text-center text-[10px] leading-4 font-semibold text-white tnum">{notes.data.unread > 99 ? '99+' : notes.data.unread}</span> : null}
            </Link>
            <ThemeButton />
            <UserMenu />
          </div>
        </header>
        {!live ? <div className="border-b border-warn/30 bg-warn/10 px-5 py-1.5 text-[13px] text-warn" role="status">Live updates are interrupted. What you see may be out of date; reconnecting…</div> : null}
        {online === false ? (
          <div className="border-b border-bad/30 bg-bad/10 px-5 py-1.5 text-[13px] text-bad" role="alert">
            The console cannot reach the engine. Websites may still be served, but changes cannot be published and live figures are missing.
          </div>
        ) : null}
        <main id="main" tabIndex={-1} className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-[1600px] p-4 md:p-6">
            <Outlet />
          </div>
        </main>
      </div>
      <PublishDialog open={review} onClose={() => setReview(false)} />
    </div>
  )
}

export function SubNav({ items }: { items: { to: string; label: string; icon?: LucideIcon; end?: boolean }[] }) {
  return (
    <nav className="mb-4 flex gap-1 overflow-x-auto border-b border-line">
      {items.map((t) => (
        <NavLink key={t.to} to={t.to} end={t.end} className={({ isActive }) => cls('-mb-px flex items-center gap-1.5 border-b-2 px-3 py-2 font-medium whitespace-nowrap', isActive ? 'border-primary text-ink' : 'border-transparent text-muted hover:text-ink')}>
          {t.icon ? <t.icon size={16} aria-hidden /> : null}
          {t.label}
        </NavLink>
      ))}
    </nav>
  )
}

export function Centered({ children }: { children: ReactNode }) {
  return <div className="flex min-h-screen items-center justify-center p-4">{children}</div>
}

