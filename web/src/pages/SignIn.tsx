import { gloss } from '../CategoryIcon'
import { Fragment, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, Navigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { AppWindow, Check, ExternalLink, KeyRound, ListChecks, Lock, LockOpen, Plus, Send, Settings2, ShieldAlert, ShieldCheck, UserRoundCheck, UserRoundPlus, Users, UsersRound, Waypoints } from 'lucide-react'
import { get, put } from '../api'
import type { AccessPolicy, Certificate, Res, SignInPage, SignInPolicy, Site, Visitor } from '../api'
import { invalidateConfig, useAuth, useList } from '../data'
import { ago, cls } from '../lib'
import { Dropdown } from '../pick'
import { coveredBy } from '../parts'
import { PublishDialog } from '../shell'
import { DoorCard, Face, Faces, SignInNav, Ticks, groupLead, membersOf, personName, useGroups, useSignInPage, useVisitors } from '../visitors'
import { Badge, Button, Card, Dialog, EmptyState, ListField, Load, LinkButton, Notice, PageHeader, SaveError, SearchBox, errText, useToast } from '../ui'
import { Create, NameCheck } from './SignInPage'
import { GroupsDialog, howTheySignIn, usePersonActions, useVisitorForm } from './People'

// Who can open what, on one page: the websites on one side, the people on the other. Policies are
// found or made by the server, so nobody meets that word here unless they want more than this.

type Access = { version?: number; protected: boolean; everyone?: boolean; groups?: string[]; visitors?: string[]; openPaths?: string[] }

const colours = ['teal', 'amber', 'purple', 'green', 'cyan', 'blue', 'orange', 'indigo']
function Tile({ name }: { name: string }) {
  let n = 0
  for (const c of name) n = (n * 31 + (c.codePointAt(0) ?? 0)) % 9973
  return <span aria-hidden className="grid size-10 shrink-0 place-items-center rounded-[11px] text-[15px] font-bold w-gloss" style={gloss(colours[n % 8])}>{[...name][0]?.toUpperCase() ?? '?'}</span>
}

/** Whether the routes of a website decide who can open it, whatever is chosen for the website. */
const ownRules = (s: Site) => {
  const root = s.routes.find((r) => r.match.pathType === 'prefix' && r.match.path === '/')
  return root ? !!root.accessPolicyId : s.routes.length > 0 && s.routes.every((r) => r.accessPolicyId)
}

/** Apps whose phone apps and helpers use /api with a key of their own. */
const withKey = /\b(sonarr|radarr|lidarr|readarr|prowlarr)\b/i

export default function SignIn() {
  const { canWrite } = useAuth()
  return canWrite ? <Screen /> : <Navigate to="/security/access" replace />
}

const waits = (v: Visitor) => !v.hasPassword && !v.passkeys

function Screen() {
  const { isAdmin } = useAuth()
  const page = useSignInPage()
  const toast = useToast()
  const [publishing, setPublishing] = useState(false)
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 15000 })
  const p = page.data
  const live = !!p?.enabled && !!p.url && new URL(p.url).hostname === p.domain
  const noCert = live && !!certs.data && !coveredBy([p!.domain], certs.data)
  return (
    <>
      <PageHeader title="Sign-in protection" description="Who can open which website. People sign in once, for all of them." />
      <SignInNav />
      <Load q={page}>
        {(p) => !p.siteId ? (isAdmin ? <Create onCreated={(problem) => (problem && toast('The sign-in page was made, but not everything after it: ' + problem, 'bad'), setPublishing(true))} /> : <Card><EmptyState icon={UserRoundCheck} title="There is no sign-in page yet">An administrator can set up the sign-in page.</EmptyState></Card>) : (
          <div className="space-y-5">
            <Door page={p} live={live} noCert={noCert} onPublish={() => setPublishing(true)} />
            <NameCheck name={p.domain} quiet />
            <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)]">
              <Apps />
              <People live={live} />
            </div>
          </div>
        )}
      </Load>
      <PublishDialog open={publishing} onClose={() => setPublishing(false)} />
    </>
  )
}

/** The sign-in page itself, and what it guards. */
function Door({ page, live, noCert, onPublish }: { page: SignInPage; live: boolean; noCert: boolean; onPublish: () => void }) {
  const sites = (useList<Site>('sites').data ?? []).filter(listed)
  const people = useVisitors().data?.visitors ?? []
  const closed = sites.filter(asks).length
  const waiting = people.filter((v) => waits(v) && !v.disabled).length
  return (
    <DoorCard
      name={page.domain}
      state={<span className="flex items-start gap-2"><span className={cls('mt-[7px] size-2 shrink-0 rounded-full', live && !noCert ? 'bg-ok' : 'bg-warn')} aria-hidden /><span>{noCert ? <>Its certificate is not ready yet. <Link className="text-primary-ink hover:underline" to="/certificates">Look at it</Link></> : live ? 'People sign in here.' : page.enabled ? 'Not published yet, so nobody can sign in.' : 'Switched off, so nobody can sign in.'}</span></span>}
      actions={<>
        <LinkButton to="/security/sign-in/settings" icon={Settings2}>Settings</LinkButton>
        {live ? <a href={page.url} target="_blank" rel="noreferrer" className="w-btn inline-flex h-(--w-ctl) items-center gap-2 border border-(--w-field-line) bg-field px-4 font-semibold hover:border-accent">Open <ExternalLink size={14} aria-hidden /></a> : page.enabled ? <Button variant="primary" icon={Send} onClick={onPublish}>Publish</Button> : null}
      </>}
      facts={[
        { label: 'Websites behind it', value: `${closed} of ${sites.length}` },
        { label: 'People', value: people.length, hint: waiting ? <span className="text-warn">{waiting === 1 ? '1 still needs' : `${waiting} still need`} to set up a sign-in</span> : people.length ? 'All of them can sign in' : 'Nobody yet' },
        { label: 'Second factor', value: page.settings.requireSecondFactor ? 'Required' : 'Not required', hint: page.settings.requireSecondFactor ? 'A passkey, or a password and a code' : 'A password alone is enough' },
      ]}
    />
  )
}

const listed = (s: Res<Site>) => s.data.enabled && s.data.type !== 'signin'
const asks = (s: Res<Site>) => !!s.data.accessPolicyId && !ownRules(s.data)

// The websites in the order of what guards them, so the page answers its question at a glance.
type Guard = 'closed' | 'own' | 'open' | 'http'
const guards: { id: Guard; title: string; icon: LucideIcon; tone: string }[] = [
  { id: 'closed', title: 'Behind a sign-in', icon: Lock, tone: 'green' },
  { id: 'own', title: 'Decided by their routes', icon: Waypoints, tone: 'cyan' },
  { id: 'open', title: 'Open to everyone', icon: LockOpen, tone: 'amber' },
  { id: 'http', title: 'Without HTTPS, which a sign-in needs', icon: ShieldAlert, tone: 'slate' },
]
const guardOf = (s: Site): Guard => (ownRules(s) ? 'own' : !s.tls.enabled ? 'http' : s.accessPolicyId ? 'closed' : 'open')

function Apps() {
  const sites = useList<Site>('sites')
  const policies = useList<AccessPolicy>('access-policies')
  const [q, setQ] = useState('')
  const total = (sites.data ?? []).filter(listed).length
  return (
    <Card pad={false} title="Websites" icon={AppWindow} actions={total > 8 ? <SearchBox placeholder="Search websites" value={q} onChange={setQ} className="w-52" /> : undefined}>
      <Load q={sites}>
        {(all) => {
          const rows = all.filter(listed).sort((a, b) => a.name.localeCompare(b.name))
          const shown = rows.filter((s) => `${s.name} ${s.data.domains.join(' ')}`.toLowerCase().includes(q.trim().toLowerCase()))
          if (!rows.length) return <EmptyState icon={AppWindow} title="There is no website yet" action={<LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton>} />
          return (
            <>
              {rows.some(asks) ? null : <p className="px-5 pb-3 text-muted">None of them asks for a sign-in yet. Start with one.</p>}
              <ul>
                {guards.map((g) => {
                  const mine = shown.filter((s) => guardOf(s.data) === g.id)
                  return mine.length ? (
                    <Fragment key={g.id}>
                      <li className="flex items-center gap-2 border-t border-line bg-raised/45 px-5 py-2 text-[13px] font-medium">
                        <g.icon size={14} aria-hidden style={{ color: `var(--tone-${g.tone}-ink)` }} />{g.title}<span className="ml-auto text-muted tnum">{mine.length}</span>
                      </li>
                      {mine.map((s) => <App key={s.id} site={s} policy={policies.data?.find((p) => p.id === s.data.accessPolicyId)} />)}
                    </Fragment>
                  ) : null
                })}
              </ul>
              {shown.length ? null : <p className="px-5 py-8 text-center text-muted">No website matches.</p>}
            </>
          )
        }}
      </Load>
    </Card>
  )
}

function App({ site, policy }: { site: Res<Site>; policy?: Res<AccessPolicy> }) {
  const qc = useQueryClient()
  const toast = useToast()
  const groups = useGroups().data ?? []
  const people = useVisitors().data?.visitors ?? []
  const { isAdmin } = useAuth()
  const [choosing, setChoosing] = useState(false)
  const now: SignInPolicy | null = policy?.data.type === 'signin' ? policy.data.signIn ?? {} : null
  const save = useMutation({
    mutationFn: (a: Access) => put(`/signin-page/apps/${site.id}`, { ...a, version: site.version }),
    onSuccess: () => (setChoosing(false), invalidateConfig(qc), toast('Saved. Publish to make it live.')),
    onError: (e) => { if (!choosing) (toast(errText(e), 'bad'), invalidateConfig(qc)) },
  })
  const members = (id: string) => membersOf(people, id)
  const allowed = now ? people.filter((v) => !v.disabled && (now.everyone || now.visitors?.includes(v.id) || v.groups.some((g) => now.groups?.includes(g)))) : []
  const names = now ? [...(now.groups ?? []).map((id) => groups.find((g) => g.id === id)?.name ?? '?'), ...(now.visitors ?? []).map((id) => { const v = people.find((v) => v.id === id); return v ? v.name || v.username : '?' })] : []
  const one = now && !now.everyone && now.groups?.length === 1 && !now.visitors?.length ? 'g:' + now.groups[0] : ''
  const value = !site.data.accessPolicyId ? 'open' : !now ? 'other' : now.everyone ? 'all' : one || 'some'
  const paths = now?.openPaths ?? []
  const pick = (v: string) => {
    if (v === 'choose') return setChoosing(true)
    if (v === 'open') return save.mutate({ protected: false })
    save.mutate({ protected: true, everyone: v === 'all', groups: v.startsWith('g:') ? [v.slice(2)] : [], openPaths: paths })
  }
  const console = site.data.type === 'console' || site.data.domains.includes(location.hostname)
  const parts = site.data.routes.some((r) => r.accessPolicyId)
  const ready = site.data.tls.enabled
  const own = ownRules(site.data)
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2.5 border-t border-line/60 px-5 py-3">
      <Tile name={site.name} />
      <div className="min-w-40 flex-1">
        <Link to={`/sites/${site.id}`} className="font-semibold hover:underline">{site.name}</Link>
        <div className="font-data truncate text-[13px] text-muted">{site.data.domains[0]}{site.data.domains.length > 1 ? ` and ${site.data.domains.length - 1} more` : ''}</div>
        {console ? <div className="w-hint text-warn!">This is Wabby's own console. You would sign in twice.</div> : null}
        {parts && !own ? <div className="w-hint">Some paths have a rule of their own.</div> : null}
        {paths.length ? <div className="w-hint"><span className="font-data font-medium text-ink">{paths.join(', ')}</span> {paths.length === 1 ? 'needs' : 'need'} no sign-in. <button type="button" className="text-primary-ink hover:underline" onClick={() => setChoosing(true)}>Change</button></div>
          : now && withKey.test(site.name + ' ' + site.data.domains.join(' ')) ? <div className="w-hint">Using a phone app or a helper with it? <button type="button" className="text-primary-ink hover:underline" onClick={() => save.mutate({ protected: true, everyone: now.everyone, groups: now.groups, visitors: now.visitors, openPaths: ['/api'] })}>Leave /api open</button>, the app protects it with its own key.</div> : null}
      </div>
      {own ? <Link className="text-[13px] font-medium text-primary-ink hover:underline" to={`/sites/${site.id}#routes`}>Look at its routes</Link> : ready ? (
        <span className="flex max-w-full items-center gap-3 max-sm:w-full">
        <span className="hidden sm:flex"><Faces people={allowed} max={3} label="May open it:" /></span>
        <Dropdown label={`Who can open ${site.name}`} className="w-[242px] max-sm:w-full" minWidth={280} value={value} disabled={save.isPending || (console && !isAdmin)} onChange={pick} options={[
          { value: 'open', label: 'Everyone, no sign-in', icon: LockOpen },
          { value: 'all', label: 'Everybody who signs in', hint: 'All the people on this page', icon: UserRoundCheck },
          ...groups.map((g) => ({ value: 'g:' + g.id, label: g.name, hint: members(g.id) || 'Nobody is in this group yet', icon: UsersRound })),
          ...(value === 'some' ? [{ value: 'some', label: names.join(', '), icon: Check }] : []),
          ...(value === 'other' ? [{ value: 'other', label: policy?.data.type === 'forward' ? 'A sign-in service' : 'A username and password', hint: policy?.name, icon: policy?.data.type === 'forward' ? ShieldCheck : KeyRound }] : []),
          { value: 'choose', label: 'Choose people…', icon: ListChecks },
        ]} />
        </span>
      ) : <Link className="text-[13px] font-medium text-primary-ink hover:underline" to={`/sites/${site.id}#https`} aria-label={`Turn on HTTPS for ${site.name}`}>Turn on HTTPS</Link>}
      {choosing ? <Choose name={site.name} now={now} busy={save.isPending} error={save.error} onClose={() => (save.reset(), setChoosing(false))} onSave={(a) => save.mutate(a)} /> : null}
    </li>
  )
}

function Choose({ name, now, busy, error, onClose, onSave }: { name: string; now: SignInPolicy | null; busy: boolean; error: unknown; onClose: () => void; onSave: (a: Access) => void }) {
  const groups = useGroups().data ?? []
  const people = useVisitors().data?.visitors ?? []
  const [g, setG] = useState((now?.groups ?? []).filter((id) => groups.some((x) => x.id === id)))
  const [v, setV] = useState((now?.visitors ?? []).filter((id) => people.some((x) => x.id === id)))
  const [paths, setPaths] = useState(now?.openPaths ?? [])
  const all = !!now?.everyone && !g.length && !v.length
  return (
    <Dialog open onClose={onClose} icon={UserRoundCheck} tone="indigo" width={620} title={`Who can open ${name}?`} footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={busy} disabled={!all && !g.length && !v.length} onClick={() => onSave({ protected: true, everyone: all, groups: g, visitors: v, openPaths: paths })}>Save</Button></>}>
      <div className="space-y-6">
        {all ? <Notice tone="info" title="Now: everybody who signs in">Tick somebody below to allow only them.</Notice> : null}
        {groups.length ? <Ticks label="Groups" options={groups.map((x) => ({ id: x.id, name: x.name, hint: membersOf(people, x.id) || 'Nobody yet', lead: groupLead }))} value={g} onChange={setG} /> : null}
        {people.length ? <Ticks label="People" options={people.map((p) => ({ id: p.id, name: personName(p), lead: <Face person={p} size="sm" /> }))} value={v} onChange={setV} /> : <p className="text-muted">There is nobody yet. Add yourself first, under People.</p>}
        <ListField label="Paths without a sign-in (optional)" mono placeholder="/api" hint="Only list paths that the app protects itself, for example with a key. This is for phone apps and scripts, which cannot show a sign-in page." value={paths} onChange={setPaths} />
        <SaveError error={error} />
      </div>
    </Dialog>
  )
}

function People({ live }: { live: boolean }) {
  const { isAdmin, user } = useAuth()
  const list = useVisitors()
  const groups = useGroups().data ?? []
  const { open, setLink, element } = useVisitorForm()
  const person = usePersonActions((v) => open({ ...v }), setLink)
  const [managing, setManaging] = useState(false)
  const [q, setQ] = useState('')
  const all = list.data?.visitors ?? []
  const me = all.find((v) => v.username.toLowerCase() === user.username.toLowerCase())
  const shown = all.filter((v) => `${v.username} ${v.name} ${v.email}`.toLowerCase().includes(q.trim().toLowerCase()))
  return (
    <Card pad={false} title="People" icon={Users} actions={isAdmin ? <span className="flex gap-2"><Button small onClick={() => setManaging(true)}>Groups</Button><Button small icon={Plus} onClick={() => open({})}>Add person</Button></span> : undefined}>
      {isAdmin && list.data && !me ? (
        <Step icon={UserRoundPlus} title="You are not in this list yet" text="Your login for this console does not work on the sign-in page.">
          <Button small variant="primary" onClick={() => open({ username: user.username, name: user.name, email: user.email })}>Add myself</Button>
        </Step>
      ) : null}
      {isAdmin && me && waits(me) && !me.disabled ? (
        <Step icon={KeyRound} title="One step left: your own sign-in" text="Open a link and choose a passkey or a password. Your login for this console does not work there.">
          <Button small variant="primary" disabled={!live} busy={person.invite.isPending} onClick={() => person.invite.mutate({ v: me, send: false })}>Make my link</Button>
          {live ? null : <span className="text-[13px] text-muted">Publish first.</span>}
        </Step>
      ) : null}
      {all.length > 8 ? <div className="px-5 pb-3"><SearchBox placeholder="Search people" value={q} onChange={setQ} /></div> : null}
      <Load q={list}>
        {() => (
          <ul>
            {shown.map((v) => (
              <li key={v.id} className="flex items-center gap-3 border-t border-line/60 px-5 py-3">
                <span className={v.disabled ? 'opacity-45' : undefined}><Face person={v} /></span>
                <div className="min-w-0 flex-1">
                  {isAdmin ? <button type="button" className="block max-w-full truncate text-left font-semibold hover:underline" onClick={() => open({ ...v })}>{personName(v)}</button> : <span className="font-semibold">{personName(v)}</span>}
                  <div className={cls('text-[13px]', waits(v) && !v.disabled ? 'text-warn' : 'text-muted')}>{v.disabled ? 'Disabled' : waits(v) ? (v.inviteUntil ? 'Has not used the link yet' : 'Needs a link') : howTheySignIn(v) + (v.lastLoginAt ? `, signed in ${ago(v.lastLoginAt)}` : '')}</div>
                </div>
                <span className="flex max-w-[45%] flex-wrap justify-end gap-1">{v.groups.map((id) => <Badge key={id} tone="muted" icon={false}>{groups.find((g) => g.id === id)?.name ?? '?'}</Badge>)}</span>
                {isAdmin ? person.menu(v, live) : null}
              </li>
            ))}
          </ul>
        )}
      </Load>
      <p className="w-hint border-t border-line px-5 py-3">They cannot open this console or its settings. Changes to people count at once.</p>
      {list.data?.pending ? <div className="px-5 pb-4"><Notice tone="warn">The engine does not have the latest changes yet. Wabby keeps trying.</Notice></div> : null}
      {element}
      {person.element}
      <GroupsDialog open={managing} onClose={() => setManaging(false)} />
    </Card>
  )
}

/** The next thing to do, on top of the list it belongs to. */
function Step({ icon: Icon, title, text, children }: { icon: LucideIcon; title: string; text: string; children: ReactNode }) {
  return (
    <div className="mx-4 mt-1 mb-4 flex items-start gap-3 rounded-card border border-primary-ink/30 bg-[color-mix(in_srgb,var(--w-selected)_55%,var(--w-surface))] p-4">
      <span aria-hidden className="grid size-9 shrink-0 place-items-center rounded-full border-[1.5px] border-dashed border-primary-ink text-primary-ink"><Icon size={17} /></span>
      <div className="min-w-0 flex-1">
        <p className="font-semibold">{title}</p>
        <p className="mt-0.5 mb-3 text-[13px]">{text}</p>
        <div className="flex flex-wrap items-center gap-3">{children}</div>
      </div>
    </div>
  )
}
