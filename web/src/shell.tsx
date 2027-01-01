import { CategoryIcon, type Tone } from './CategoryIcon'
import { Blocks, BookOpen, Pin, PinOff } from 'lucide-react'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity, ArchiveRestore, ArrowLeftRight, Ban, ListChecks, ListFilter, BarChart3, Bell, Bot, ChevronDown, CircleUser, CloudCog, CornerDownLeft, CornerUpRight, FileClock,
  FolderOpen, Gauge, Globe, Globe2, HeartPulse, History, Info, KeyRound, LayoutDashboard, Lock, LogOut, Menu, Monitor, Moon, PanelLeftClose,
  PanelLeftOpen, PencilLine, Plus, ScrollText, Search, Server, Settings, ShieldAlert, Signpost, ShieldCheck, SlidersHorizontal, Sun, Upload, UserRoundCheck, Users, DoorOpen, Waypoints,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { ApiError, del, get, post, put, setCsrf } from './api'
import { Avatar, displayName } from './avatar'
import type { DiffEntry, GeoInfo, Site } from './api'
import { applyTheme, invalidateConfig, useAuth, useConfigStatus, useEngine, useList, useLiveUpdates } from './data'
import { cls, fmtDate } from './lib'
import { AddressClosed, SecureNotice } from './secure'
import { Badge, Button, Code, ConfirmDialog, Dialog, IconButton, LinkButton, Load, Logo, Notice, PageIconCtx, SaveError, TextField, errText, useShowOpen, useToast } from './ui'

// under: pages that belong to this item and are reached by its tabs. hidden: found by search only.
type NavItem = { to: string; label: string; icon: LucideIcon; write?: boolean; admin?: boolean; end?: boolean; under?: string[]; hidden?: boolean }
const nav: { title: string; tone?: Tone; items: NavItem[] }[] = [
  {
    title: '',
    items: [
      { to: '/', label: 'Dashboard', icon: LayoutDashboard, end: true },
      { to: '/sites', label: 'Websites', icon: Globe },
      { to: '/logs', label: 'Access logs', icon: ScrollText },
      { to: '/settings', label: 'Settings', icon: Settings },
    ],
  },
  {
    title: 'Hosting', tone: 'purple',
    items: [
      { to: '/routes', label: 'Reverse proxies', icon: Waypoints },
      { to: '/pools', label: 'Upstreams', icon: Server },
      { to: '/dns-records', label: 'DNS records', icon: Signpost },
      { to: '/redirects', label: 'Redirects', icon: CornerUpRight },
      { to: '/streams', label: 'TCP / UDP', icon: ArrowLeftRight },
      { to: '/files', label: 'Files', icon: FolderOpen },
    ],
  },
  {
    title: 'HTTPS', tone: 'green',
    items: [
      { to: '/certificates', label: 'Certificates', icon: Lock, end: true },
      { to: '/dns', label: 'DNS providers', icon: CloudCog },
      { to: '/ca', label: 'Internal CA', icon: KeyRound },
      { to: '/certificates/account', label: "Let's Encrypt account", icon: UserRoundCheck, admin: true },
    ],
  },
  {
    title: 'Security', tone: 'red',
    items: [
      { to: '/security', label: 'Shield overview', icon: ShieldCheck, end: true },
      { to: '/security/policies', label: 'Security profiles', icon: SlidersHorizontal, under: ['/security/rules', '/security/bots', '/security/rates', '/security/geo'] },
      { to: '/security/ip', label: 'IP rules', icon: Ban },
      { to: '/security/lists', label: 'IP lists', icon: ListChecks },
      { to: '/security/rules', label: 'Custom rules', icon: ListFilter, hidden: true },
      { to: '/security/bots', label: 'Bots', icon: Bot, hidden: true },
      { to: '/security/rates', label: 'Rate limits', icon: Gauge, hidden: true },
      { to: '/security/geo', label: 'Countries', icon: Globe2, hidden: true },
      { to: '/security/sign-in', label: 'Sign-in protection', icon: CircleUser, under: ['/security/access'] },
      { to: '/security/sign-in/settings', label: 'Sign-in page settings', icon: DoorOpen, write: true, hidden: true },
      { to: '/security/access', label: 'Sign-in policies', icon: SlidersHorizontal, hidden: true },
      { to: '/security/events', label: 'Security events', icon: ShieldAlert },
    ],
  },
  {
    title: 'Monitoring', tone: 'orange',
    items: [
      { to: '/analytics', label: 'Insights', icon: BarChart3 },
      { to: '/health', label: 'Health checks', icon: HeartPulse },
      { to: '/notifications', label: 'Notifications', icon: Bell },
    ],
  },
  {
    title: 'Administration', tone: 'indigo',
    items: [
      { to: '/revisions', label: 'Configuration history', icon: History },
      { to: '/backups', label: 'Backups', icon: ArchiveRestore, admin: true },
      { to: '/users', label: 'Users & roles', icon: Users, admin: true },
      { to: '/audit', label: 'Audit log', icon: FileClock, admin: true },
    ],
  },
]

// Keep the original category color when a link is pinned or the menu is collapsed.
const navTones = new Map(nav.flatMap(group => group.items.map(item => [item.to, group.tone] as const)))
const navKey = 'wabby.nav.groups.v2'
const groupIcons = [Blocks, Server, Lock, ShieldCheck, Activity, Users]
function storedClosed(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(navKey) ?? 'null')
    return Array.isArray(v) ? v : nav.slice(1).map(g => g.title)
  } catch {
    return []
  }
}

function Sidebar({ collapsed, onNavigate, version }: { collapsed: boolean; onNavigate?: () => void; version?: string }) {
  const { isAdmin, user } = useAuth()
  const loc = useLocation()
  const pinKey = 'wabby.pins.' + user.username
  const [pins, setPins] = useState<string[]>(() => {
    try {
      const saved = JSON.parse(localStorage.getItem(pinKey) ?? '[]')
      return Array.isArray(saved) ? saved.filter(p => typeof p === 'string') : []
    } catch { return [] }
  })
  const togglePin = (path: string) => {
    const next = pins.includes(path) ? pins.filter(p => p !== path) : [...pins, path]
    setPins(next)
    try { localStorage.setItem(pinKey, JSON.stringify(next)) } catch { /* session only */ }
  }
  const pinned = nav.slice(1).flatMap(group => group.items).filter(item => pins.includes(item.to) && !item.hidden && (!item.admin || isAdmin))
  const sidebar = useRef<HTMLElement>(null)

  // A group can be folded away. The choice is kept in this browser. A folded group still
  // shows the page that is open, so moving around never unfolds groups for good.
  const [closed, setClosed] = useState<string[]>(storedClosed)
  useEffect(() => {
    const frame = requestAnimationFrame(() => sidebar.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' }))
    return () => cancelAnimationFrame(frame)
  }, [loc.pathname])
  const toggle = (title: string) => {
    const next = closed.includes(title) ? closed.filter((t) => t !== title) : [...closed, title]
    setClosed(next)
    try {
      localStorage.setItem(navKey, JSON.stringify(next))
    } catch {
      /* private mode */
    }
  }
  function here(it: NavItem) { return (it.end ? loc.pathname === it.to : loc.pathname === it.to || loc.pathname.startsWith(it.to + '/')) || !!it.under?.some((u) => loc.pathname === u || loc.pathname.startsWith(u + '/')) }
  return (
    <div className="flex h-full flex-col">
      <Link to="/" onClick={onNavigate} className={cls('flex h-14 shrink-0 items-center gap-2.5', collapsed ? 'justify-center' : 'px-4')}>
        <Logo size={26} />
        {collapsed ? null : <span className="display text-[19px] leading-none font-bold">Wabby</span>}
      </Link>
      <nav ref={sidebar} aria-label="Main" className={cls('relative min-h-0 flex-1 scroll-py-3 overflow-y-auto pb-3', collapsed ? 'mb-3 px-2 [scrollbar-width:none]' : 'px-2.5')}>
        {nav.map((group, gi) => {
          const items = gi === 0 ? [...group.items, ...pinned] :
            group.items.filter(i => !i.hidden && (!i.admin || isAdmin) && !pins.includes(i.to))
          if (!items.length) return null
          const GroupIcon = groupIcons[gi]
          const folded = !collapsed && !!group.title && closed.includes(group.title)
          const shown = folded ? items.filter(here) : items
          return (
            <div key={gi} className={gi === 0 ? 'mb-4 border-b border-line pb-4' : 'mt-1'}>
              {group.title && !collapsed ? (
                <button type="button" aria-expanded={!folded} onClick={() => toggle(group.title)} className="group flex h-11 w-full items-center gap-2 rounded-input px-2.5 text-left text-[14px] font-semibold text-muted hover:bg-raised hover:text-ink">
                  <CategoryIcon icon={GroupIcon} variant="nav" tone={group.tone} /><span className="flex-1">{group.title}</span>
                  <ChevronDown size={13} aria-hidden className={cls('opacity-80 transition-[opacity,rotate] duration-150 group-hover:opacity-100 group-focus-visible:opacity-100', folded && '-rotate-90 opacity-100')} />
                </button>
              ) : null}
              {group.title && collapsed ? <div className="mx-2 mb-2 border-t border-line" /> : null}
              <ul className={cls("space-y-1", gi > 0 && !collapsed && "ml-6 border-l border-line pl-1")}>
                {shown.map((it) => (
                  <li key={it.to} className={cls("group/item relative", it === pinned[0] && "mt-2 border-t border-line pt-2")}>
                    {!collapsed && it === pinned[0] && <div className="mb-1 px-3 text-[12px] font-medium text-muted">Pinned</div>}
                    <div className="relative">
                    <NavLink
                      to={it.to}
                      end={it.end}
                      onClick={onNavigate}
                      title={it.label}
                      aria-current={here(it) ? 'page' : undefined}
                      className={() =>
                        cls(
                          'relative flex min-h-10 items-center gap-2 py-1 rounded-input transition-colors duration-100',
                          collapsed ? 'justify-center' : 'px-2.5',
                          !collapsed && (gi > 0 || pins.includes(it.to)) && 'pr-8 text-[13px]',
                          here(it) ? 'font-semibold' : 'font-medium text-muted hover:bg-raised hover:text-ink',
                        )
                      }
                    >
                      {() => (
                        <>
                          <CategoryIcon icon={it.icon} variant={group.title && !collapsed ? 'subnav' : 'nav'} tone={navTones.get(it.to)} />
                          {collapsed ? <span className="sr-only">{it.label}</span> : <span className="leading-tight">{it.label}</span>}
                        </>
                      )}
                    </NavLink>
                    {!collapsed && (gi > 0 || pins.includes(it.to)) && (
                      <button type="button" onClick={() => togglePin(it.to)}
                        title={(pins.includes(it.to) ? 'Unpin ' : 'Pin ') + it.label}
                        aria-label={(pins.includes(it.to) ? 'Unpin ' : 'Pin ') + it.label}
                        className="absolute top-1/2 right-1 grid h-7 w-7 -translate-y-1/2 place-items-center rounded-md text-muted opacity-0 group-hover/item:opacity-100 hover:bg-raised hover:text-ink focus-visible:opacity-100">
                        {pins.includes(it.to) ? <PinOff size={14} /> : <Pin size={14} />}
                      </button>
                    )}
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )
        })}
      </nav>
      {!collapsed && <Link to="/setup" onClick={onNavigate} aria-current={loc.pathname === '/setup' ? 'page' : undefined} className="mx-3 mb-2 flex items-center gap-3 rounded-input px-3 py-3 text-muted hover:bg-raised hover:text-ink "><CategoryIcon icon={BookOpen} variant="subnav" />Getting started</Link>}
      {collapsed || !version ? null : (
        <div className="shrink-0 border-t border-line p-1.5"><Link to="/about" aria-current={loc.pathname.startsWith("/about") ? "page" : undefined} onClick={onNavigate} className="flex h-10 items-center gap-2 rounded-[21px] px-3.5 text-[12.5px] text-muted hover:bg-raised hover:text-ink">
          <CategoryIcon icon={Info} variant="subnav" />
          <span>About Wabby</span>
          <span className="ml-auto tnum">{version}</span>
        </Link></div>
      )}
    </div>
  )
}

type Command = { key: string; label: string; hint?: string; group: string; icon: LucideIcon; tone?: Tone; to: string }
const finds = ['All', 'Pages', 'Websites'] as const

/** How well a name fits what was typed: the whole name, its start, the start of a word in it, or somewhere else. */
function fits(label: string, words: string[]) {
  const l = label.toLowerCase(), q = words.join(' ')
  return l === q ? 4 : l.startsWith(q) ? 3 : l.split(/[\s-]+/).some((x) => x.startsWith(words[0])) ? 2 : l.includes(words[0]) ? 1 : 0
}

/** Jump to any page or website by typing a few letters of its name. Opens with Ctrl or Cmd + K. */
function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { isAdmin, canWrite } = useAuth()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [at, setAt] = useState(0)
  const [only, setOnly] = useState<(typeof finds)[number]>('All')
  const field = useRef<HTMLInputElement>(null)
  const ref = useRef<HTMLDialogElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const sites = useList<Site>('sites', open)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
    if (open) {
      setQ('')
      setAt(0)
      setOnly('All')
    }
  }, [open])
  const all = useMemo(() => {
    const out: Command[] = [{ key: 'setup', label: 'Getting started', group: 'Help', icon: BookOpen, to: '/setup' }]
    if (canWrite) {
      out.push({ key: 'new-site', label: 'New website', group: 'Create', icon: Plus, to: '/sites/new' })
      out.push({ key: 'new-proxy', label: 'New reverse proxy', group: 'Create', icon: Plus, to: '/routes/new' })
    }
    for (const g of nav) for (const it of g.items) if ((!it.admin || isAdmin) && (!it.write || canWrite)) out.push({ key: it.to, label: it.label, group: g.title || 'Pages', icon: it.icon, tone: g.tone, to: it.to })
    out.push({ key: 'account', label: 'Your account', group: 'Manage', icon: CircleUser, to: '/settings/account' })
    out.push({ key: 'about', label: 'About Wabby', group: 'Manage', icon: Info, to: '/about' })
    for (const s of sites.data ?? []) out.push({ key: 'site-' + s.id, label: s.name, hint: s.data.domains?.join(', '), group: 'Websites', icon: Globe, to: `/sites/${s.id}` })
    return out
  }, [sites.data, isAdmin, canWrite])
  const found = useMemo(() => {
    const words = q.toLowerCase().split(/\s+/).filter(Boolean)
    const from = only === 'All' ? all : all.filter((c) => (c.group === 'Websites') === (only === 'Websites'))
    if (!words.length) return from
    return from.filter((c) => {
      const text = `${c.label} ${c.hint ?? ''} ${c.group}`.toLowerCase()
      return words.every((w) => text.includes(w))
    }).sort((a, b) => fits(b.label, words) - fits(a.label, words)) // the same fit keeps the order of the menu
  }, [all, q, only])
  const current = Math.min(at, Math.max(0, found.length - 1))
  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [current, found])
  const go = (c: Command | undefined) => {
    if (!c) return
    onClose()
    navigate(c.to)
  }
  if (!open) return null
  return (
    <dialog
      ref={ref}
      aria-label="Search"
      onClose={onClose}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClick={(e) => e.target === ref.current && onClose()}
      className="mx-auto mt-[12vh] mb-auto w-[calc(100vw-32px)] max-w-[600px] overflow-hidden rounded-window border border-line bg-float p-0 shadow-pop"
    >
      <div className="flex items-center gap-3 border-b border-line px-5">
        <Search size={20} className="shrink-0 text-muted" aria-hidden />
        <input
          ref={field}
          autoFocus
          role="combobox"
          aria-expanded
          aria-controls="w-commands"
          aria-activedescendant={found[current] ? 'w-cmd-' + found[current].key : undefined}
          aria-label="Search pages and websites"
          placeholder="Search pages and websites"
          value={q}
          onChange={(e) => (setQ(e.target.value), setAt(0))}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') (e.preventDefault(), setAt(Math.min(current + 1, found.length - 1)))
            else if (e.key === 'ArrowUp') (e.preventDefault(), setAt(Math.max(current - 1, 0)))
            else if (e.key === 'Enter') (e.preventDefault(), go(found[current]))
          }}
          className="h-15 min-w-0 flex-1 bg-transparent text-[17px] text-ink placeholder:text-muted/80 focus:outline-none"
        />
        <kbd className="rounded-md bg-raised px-1.5 py-0.5 font-sans text-[12px] text-muted">Esc</kbd>
      </div>
      <div role="group" aria-label="Search in" className="flex gap-1.5 px-4 pt-3 pb-1">
        {finds.map((f) => <button key={f} type="button" aria-pressed={only === f} onClick={() => (setOnly(f), setAt(0), field.current?.focus())} className={cls('h-8 rounded-full px-3.5 text-[13px] font-medium', only === f ? 'bg-(--w-selected) text-primary-ink' : 'bg-raised text-muted hover:text-ink')}>{f}</button>)}
      </div>
      {found.length === 0 ? (
        <p className="px-4 py-8 text-center text-muted">Nothing matches “{q}”.</p>
      ) : (
        <ul ref={list} id="w-commands" role="listbox" aria-label="Results" className="max-h-[min(52vh,420px)] overflow-y-auto p-2">
          {found.map((c, i) => (
            <li
              key={c.key}
              id={'w-cmd-' + c.key}
              role="option"
              aria-selected={i === current}
              onMouseMove={() => i !== current && setAt(i)}
              onClick={() => go(c)}
              className={cls('flex h-12 items-center gap-3 rounded-[14px] px-3', i === current && 'bg-(--w-selected)')}
            >
              <CategoryIcon icon={c.icon} tone={c.tone} />
              <span className="shrink-0 font-medium">{c.label}</span>
              {c.hint ? <span className="min-w-0 truncate text-[13px] text-muted">{c.hint}</span> : null}
              <span className="ml-auto shrink-0 text-[12px] text-muted">{c.group}</span>
              {i === current ? <CornerDownLeft size={14} aria-hidden className="shrink-0 text-muted" /> : null}
            </li>
          ))}
        </ul>
      )}
    </dialog>
  )
}

/** What to know before the draft or a revision goes live, such as that the console loses its address. */
export function PublishWarnings({ to }: { to: string | null }) {
  const q = useQuery({ queryKey: ['config', 'warnings', to], queryFn: () => get<{ warnings: string[] }>('/config/warnings?to=' + to), enabled: !!to, gcTime: 0 })
  if (!q.data?.warnings.length) return null
  return <div className="mb-4 space-y-3">{q.data.warnings.map((w) => <Notice key={w} tone="warn" title="This changes how you reach the console">{w}</Notice>)}</div>
}

/** Review of the draft: what changed, whether it is valid, then publish or discard. */
export function PublishDialog({ open, onClose, onPublished }: { open: boolean; onClose: () => void; onPublished?: () => void }) {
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
      onPublished?.()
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
        <PublishWarnings to={open ? 'draft' : null} />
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
    mutationFn: () => put('/auth/profile', { firstName: user.firstName, lastName: user.lastName, theme: next }),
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
  return (
    <div className="flex items-center gap-1">
      <Link to="/settings/account" className="flex h-9 items-center gap-2 rounded-input px-1.5 hover:bg-raised" title="Your account">
        <Avatar user={user} />
        <span className="hidden max-w-44 truncate font-medium sm:block">{displayName(user)}</span>
      </Link>
      <IconButton icon={LogOut} label="Log out" onClick={() => logout.mutate()} />
    </div>
  )
}

// A line below the top bar. Solid, because it says something that must be read.
const barLine = 'flex flex-wrap items-center gap-x-3 gap-y-2 rounded-[20px] border bg-[color-mix(in_srgb,var(--bar)_12%,var(--w-float))] px-4 py-2 text-[13px] shadow-card'

/** Shown while the engine is away, or runs without the websites because its configuration stopped it. */
function EngineBar({ online }: { online?: boolean }) {
  const { isAdmin, canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const engine = useEngine(10000)
  const [asking, setAsking] = useState(false)
  const without = useMutation({
    mutationFn: () => post('/engine/start-without-websites'),
    onSuccess: () => setAsking(false),
    onSettled: () => qc.invalidateQueries({ queryKey: ['engine'] }),
  })
  const again = useMutation({
    mutationFn: () => post('/engine/start-websites'),
    onSuccess: () => toast('The engine runs the websites again.'),
    // An answer that is not from the console: the engine carries this connection, and stopped.
    onError: (e) => toast(e instanceof ApiError && ['network', 'error'].includes(e.code) ? 'The connection ended, so the engine probably stopped again with this configuration. Go back to an earlier revision.' : errText(e), 'bad'),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['engine'] })
      qc.invalidateQueries({ queryKey: ['config'] })
    },
  })
  const takeBack = useMutation({
    mutationFn: () => del('/engine/start-without-websites'),
    onSuccess: () => toast('The engine starts with the websites, as always.'),
    onError: (e) => toast(errText(e), 'bad'),
    onSettled: () => qc.invalidateQueries({ queryKey: ['engine'] }),
  })
  const undo = <Button small busy={takeBack.isPending} onClick={() => takeBack.mutate()}>Take it back</Button>
  useEffect(() => {
    if (online) setAsking(false)
  }, [online])
  if (online === false)
    return (
      <div className={cls(barLine, 'border-bad/40 text-bad [--bar:var(--w-bad)]')} role="alert">
        <p className="min-w-0 flex-1 basis-60">
          The console cannot reach the engine.{' '}
          {engine.data?.startsWithoutWebsites
            ? 'It starts without the websites at its next try, usually within 30 seconds.'
            : 'While it is stopped, your websites are off and nothing can be published. Wabby starts it again by itself.'}
        </p>
        {!isAdmin ? null : engine.data?.startsWithoutWebsites ? undo : <Button small onClick={() => (without.reset(), setAsking(true))}>Start without the websites</Button>}
        <ConfirmDialog open={asking} onClose={() => setAsking(false)} danger={false} title="Start without the websites?" confirmLabel="Start without the websites" busy={without.isPending} error={without.error} onConfirm={() => without.mutate()}>
          All websites stay off until you bring them back. Use this only when the engine keeps stopping. If the last configuration is the reason, you can then go back to an earlier revision. A start that fails for another reason, such as a port in use, is not helped by this.
        </ConfirmDialog>
      </div>
    )
  if (engine.data?.startsWithoutWebsites)
    return (
      <div className={cls(barLine, 'border-warn/40 [--bar:var(--w-warn)]')} role="status">
        <p className="min-w-0 flex-1 basis-60">The engine is running again. If it stops within the next minute, it still starts without the websites, as somebody asked.</p>
        {isAdmin ? undo : null}
      </div>
    )
  if (!engine.data?.status?.withoutWebsites) return null
  return (
    <div className={cls(barLine, 'border-bad/40 text-bad [--bar:var(--w-bad)]')} role="alert">
      <p className="min-w-0 flex-1 basis-60">
        All websites are off. The engine was started without them, because it kept stopping.{canWrite ? ' Go back to an earlier revision, publish a change, or try the last configuration again.' : ''}
      </p>
      {canWrite ? (
        <>
          <LinkButton small to="/revisions" icon={History}>Earlier revisions</LinkButton>
          <Button small busy={again.isPending} onClick={() => again.mutate()}>Try again</Button>
        </>
      ) : null}
    </div>
  )
}

export function Shell() {
  const [collapsed, setCollapsed] = useState(() => window.innerWidth < 1100)
  const [drawer, setDrawer] = useState(false)
  const [review, setReview] = useState(false)
  const [search, setSearch] = useState(false)
  const { canWrite } = useAuth()
  const { live, closed } = useLiveUpdates()
  const status = useConfigStatus()
  const engine = useEngine(10000)
  const about = useQuery({ queryKey: ['about'], queryFn: () => get('/system/about'), staleTime: Infinity })
  const geo = useQuery({ queryKey: ['config', 'geoip'], queryFn: () => get<GeoInfo>('/settings/geoip'), staleTime: 300000 })
  const notes = useQuery({ queryKey: ['notifications', 'count'], queryFn: () => get<{ unread: number }>('/notifications?limit=1'), refetchInterval: 30000 })
  const loc = useLocation()
  useEffect(() => {
    setDrawer(false)
    document.getElementById('main')?.scrollTo(0, 0)
  }, [loc.pathname])
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setSearch((v) => !v)
      }
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [])
  // The top bar floats over the page, together with the lines below it that come and go. The page keeps that much room at its top.
  const frame = useRef<HTMLDivElement>(null)
  const bars = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (!bars.current) return
    const fit = () => frame.current?.style.setProperty('--w-head', (bars.current?.offsetHeight ?? 56) + 24 + 'px')
    const ro = new ResizeObserver(fit)
    ro.observe(bars.current)
    fit()
    return () => ro.disconnect()
  }, [closed])
  const online = engine.data?.online ?? status.data?.engineOnline
  const mac = /Mac|iPhone|iPad/.test(navigator.platform)
  const changes = status.data?.changes ?? 0
  const icon = useMemo(() => pageIcon(loc.pathname), [loc.pathname])
  if (closed !== null) return <Centered><AddressClosed {...closed} /></Centered>
  return (
    <div className="flex h-dvh overflow-hidden">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:m-2 focus:rounded focus:bg-primary focus:px-3 focus:py-2 focus:text-white">Skip to content</a>
      <aside className={cls('w-glass z-10 my-3 ml-3 hidden shrink-0 overflow-hidden rounded-[28px] md:block', collapsed ? 'w-[68px]' : 'w-[248px]')}>
        <Sidebar collapsed={collapsed} version={about.data?.version} />
      </aside>
      {drawer ? (
        <div className="fixed inset-0 z-40 md:hidden">
          <div className="absolute inset-0 bg-[#081028]/45" onClick={() => setDrawer(false)} aria-hidden />
          <aside className="absolute inset-y-0 left-0 w-[272px] overflow-hidden rounded-r-[28px] bg-float shadow-pop">
            <Sidebar collapsed={false} onNavigate={() => setDrawer(false)} version={about.data?.version} />
          </aside>
        </div>
      ) : null}
      <div ref={frame} className="relative min-w-0 flex-1">
        <div ref={bars} className="absolute inset-x-3 top-3 z-10 flex flex-col gap-2">
        <header className="w-glass flex h-14 shrink-0 items-center gap-2 rounded-full px-3 max-[359px]:gap-1 md:px-3.5">
          <IconButton icon={Menu} label="Open menu" className="md:hidden" onClick={() => setDrawer(true)} />
          <IconButton icon={collapsed ? PanelLeftOpen : PanelLeftClose} label={collapsed ? 'Expand menu' : 'Collapse menu'} className="hidden md:inline-flex" onClick={() => setCollapsed(!collapsed)} />
          <div className="flex shrink-0 items-center gap-2.5">
            {online === undefined ? null : online ? (
              <Badge tone="ok" icon={Activity} title="The console is connected to the engine"><span className="max-[400px]:sr-only">Engine </span>online</Badge>
            ) : (
              <Badge tone="bad" title={engine.data?.message}><span className="max-[400px]:sr-only">Engine </span>offline</Badge>
            )}
            {status.data?.active && status.data.engineRevision !== 'empty' && !engine.data?.status?.withoutWebsites ? <Link to="/revisions" className="hidden text-[13px] text-muted hover:text-ink lg:inline" title={`Published ${fmtDate(status.data.active.createdAt)} by ${status.data.active.author}`}>Running {status.data.engineRevision || status.data.active.name}</Link> : null}
          </div>
          <div className="ml-auto flex items-center gap-1.5">
            <button type="button" onClick={() => setSearch(true)} aria-label="Search" aria-keyshortcuts={mac ? 'Meta+K' : 'Control+K'} className="mr-1 flex h-9 items-center gap-2 rounded-full border max-[359px]:mr-0 max-[359px]:px-2 border-(--w-field-line) bg-field px-3 text-[13px] text-muted transition-colors duration-150 hover:border-accent hover:text-ink lg:w-60">
              <Search size={15} aria-hidden />
              <span className="hidden flex-1 text-left lg:inline">Search</span>
              <kbd className="hidden rounded-md bg-raised px-1.5 font-sans text-[12px] leading-[20px] lg:inline">{mac ? '⌘K' : 'Ctrl K'}</kbd>
            </button>
            <Link to="/notifications" className="relative inline-flex h-8 w-8 items-center justify-center rounded-input text-muted transition-colors duration-150 hover:bg-raised hover:text-ink" aria-label={`Notifications${notes.data?.unread ? `, ${notes.data.unread} unread` : ''}`} title="Notifications">
              <Bell size={18} aria-hidden />
              {notes.data?.unread ? <span className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-primary px-1 text-center text-[10px] leading-4 font-semibold text-white tnum">{notes.data.unread > 99 ? '99+' : notes.data.unread}</span> : null}
            </Link>
            <ThemeButton />
            <span className="mx-1 hidden h-5 w-px bg-line sm:block" aria-hidden />
            <UserMenu />
          </div>
        </header>
        {status.data?.pending ? (
          <div role="status" className={cls(barLine, 'border-warn/40 [--bar:var(--w-warn)]')}>
            <PencilLine size={16} className="shrink-0 text-warn" aria-hidden />
            <p className="min-w-0 flex-1 basis-60 text-[13px]">
              <span className="font-semibold">{changes === 1 ? '1 change is not live yet.' : `${changes} changes are not live yet.`}</span>{' '}
              <span className="text-muted">Visitors get the published configuration until you publish.</span>
            </p>
            <Button variant="primary" small icon={Upload} onClick={() => setReview(true)}>
              {canWrite ? 'Review & publish' : 'Unpublished changes'}
            </Button>
          </div>
        ) : null}
        {!live ? <div className={cls(barLine, 'border-warn/40 text-warn [--bar:var(--w-warn)]')} role="status">Live updates are interrupted. What you see may be out of date; reconnecting…</div> : null}
        <EngineBar online={online} />
        </div>
        {/* Relative: hidden labels (sr-only) are absolute and would otherwise make the whole document longer. */}
        <main id="main" tabIndex={-1} className="absolute inset-0 overflow-y-auto focus:outline-none">
          <div className="relative mx-auto max-w-[1480px] px-4 pt-3 pb-6 md:px-6 md:pt-4 md:pb-7">
            {online ? <SecureNotice /> : null}
            <PageIconCtx.Provider value={icon}><Outlet /></PageIconCtx.Provider>
            {/* The license of the built-in country database asks for this link where its results show. */}
            {geo.data?.source === 'builtin' ? <p className="mt-8 text-[12px] text-muted">Countries: <a className="hover:underline" href="https://db-ip.com" target="_blank" rel="noreferrer">IP Geolocation by DB-IP</a></p> : null}
          </div>
        </main>
      </div>
      <PublishDialog open={review} onClose={() => setReview(false)} />
      <CommandPalette open={search} onClose={() => setSearch(false)} />
    </div>
  )
}

export function SubNav({ items }: { items: { to: string; label: string; icon?: LucideIcon; end?: boolean }[] }) {
  const strip = useShowOpen(useLocation().pathname)
  return (
    <nav ref={strip} className="w-tabs">
      {items.map((t) => (
        <NavLink key={t.to} to={t.to} end={t.end} className="w-tab">
          {t.icon ? <t.icon size={16} aria-hidden /> : null}
          {t.label}
        </NavLink>
      ))}
    </nav>
  )
}

/** The menu item a page belongs to: the longest address that starts it. */
function pageIcon(path: string) {
  let best: { icon: LucideIcon; tone?: string; at: number } | null = null
  for (const g of nav) for (const it of g.items) {
    if (path !== it.to && !path.startsWith(it.to === '/' ? '//' : it.to + '/')) continue
    if (!best || it.to.length > best.at) best = { icon: it.icon, tone: g.tone, at: it.to.length }
  }
  return best
}

export function Centered({ children }: { children: ReactNode }) {
  return <div className="flex min-h-dvh items-center justify-center p-4">{children}</div>
}

