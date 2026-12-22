import { useState } from 'react'
import { Link, Navigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AppWindow, ExternalLink, Plus, Users } from 'lucide-react'
import { get, put } from '../api'
import type { AccessPolicy, Certificate, Res, SignInPolicy, Site, Visitor } from '../api'
import { invalidateConfig, useAuth, useList } from '../data'
import { ago, cls } from '../lib'
import { Dropdown } from '../pick'
import { coveredBy } from '../parts'
import { PublishDialog } from '../shell'
import { SignInNav, useGroups, useSignInPage, useVisitors } from '../visitors'
import { Badge, Button, Card, Dialog, ListField, Load, Notice, PageHeader, SaveError, errText, useToast } from '../ui'
import { Ticks } from './AccessPolicies'
import { Create, NameCheck } from './SignInPage'
import { GroupsDialog, howTheySignIn, usePersonActions, useVisitorForm } from './People'

// Who can open what, on one page: the websites on one side, the people on the other. Policies are
// found or made by the server, so nobody meets that word here unless they want more than this.

type Access = { version?: number; protected: boolean; everyone?: boolean; groups?: string[]; visitors?: string[]; openPaths?: string[] }

const colours = ['#0f766e', '#a16207', '#be185d', '#4d7c0f', '#0369a1', '#7c3aed', '#b91c1c', '#4338ca']
function Tile({ name }: { name: string }) {
  let n = 0
  for (const c of name) n = (n * 31 + (c.codePointAt(0) ?? 0)) % 9973
  return <span aria-hidden className="grid h-9 w-9 shrink-0 place-items-center rounded-[9px] font-bold text-white" style={{ background: colours[n % 8] }}>{[...name][0]?.toUpperCase() ?? '?'}</span>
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
        {(p) => !p.siteId ? (isAdmin ? <Create onCreated={(problem) => (problem && toast('The sign-in page was made, but not everything after it: ' + problem, 'bad'), setPublishing(true))} /> : <Card><p>An administrator can set up the sign-in page.</p></Card>) : (
          <div className="space-y-4">
            <Card>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <span className={cls('h-2.5 w-2.5 rounded-full', live && !noCert ? 'bg-ok' : 'bg-warn')} aria-hidden />
                <span className="font-mono text-[13px]">{p.domain}</span>
                <span className="grow text-[13px] text-muted">{noCert ? <>Its certificate is not ready yet. <Link className="text-primary-ink hover:underline" to="/certificates">Look at it</Link></> : live ? 'People sign in here.' : p.enabled ? 'Not published yet, so nobody can sign in.' : 'Switched off, so nobody can sign in.'}</span>
                {live ? <a href={p.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 font-medium text-primary-ink hover:underline">Open <ExternalLink size={14} aria-hidden /></a> : p.enabled ? <Button small variant="primary" onClick={() => setPublishing(true)}>Publish</Button> : null}
                <Link to="/security/sign-in/settings" className="font-medium text-primary-ink hover:underline">Settings</Link>
              </div>
            </Card>
            <NameCheck name={p.domain} quiet />
            <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.7fr)_minmax(0,1fr)]">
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

function Apps() {
  const sites = useList<Site>('sites')
  const policies = useList<AccessPolicy>('access-policies')
  const [q, setQ] = useState('')
  return (
    <Card pad={false} title="Websites" icon={AppWindow}>
      <Load q={sites}>
        {(all) => {
          const rows = all.filter((s) => s.data.enabled && s.data.type !== 'signin').sort((a, b) => a.name.localeCompare(b.name))
          const shown = rows.filter((s) => `${s.name} ${s.data.domains.join(' ')}`.toLowerCase().includes(q.trim().toLowerCase()))
          const closed = rows.filter((s) => s.data.accessPolicyId && !ownRules(s.data)).length
          if (!rows.length) return <p className="px-5 py-8 text-center text-muted">There is no website yet. <Link className="text-primary-ink hover:underline" to="/sites/new">Add one</Link></p>
          return (
            <>
              <div className="flex flex-wrap items-center gap-3 border-b border-line px-5 py-3">
                <span className="grow text-[13px] text-muted">{closed ? `${closed} of ${rows.length} ask for a sign-in.` : 'None of them asks for a sign-in yet. Start with one.'}</span>
                {rows.length > 8 ? <input type="search" aria-label="Search websites" placeholder="Search" value={q} onChange={(e) => setQ(e.target.value)} className="h-9 w-52 rounded-input border border-line bg-bg px-3" /> : null}
              </div>
              <ul className="divide-y divide-line">{shown.map((s) => <App key={s.id} site={s} policy={policies.data?.find((p) => p.id === s.data.accessPolicyId)} />)}</ul>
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
  const members = (id: string) => people.filter((v) => v.groups.includes(id)).map((v) => v.name || v.username).join(', ')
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
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
      <Tile name={site.name} />
      <div className="min-w-40 flex-1">
        <Link to={`/sites/${site.id}`} className="font-semibold hover:underline">{site.name}</Link>
        <div className="truncate text-[13px] text-muted">{site.data.domains[0]}{site.data.domains.length > 1 ? ` and ${site.data.domains.length - 1} more` : ''}</div>
        {console ? <div className="text-[13px] text-muted">This is Wabby's own console. You would sign in twice.</div> : null}
        {parts && !own ? <div className="text-[13px] text-muted">Some paths have a rule of their own.</div> : null}
        {paths.length ? <div className="text-[13px] text-muted"><span className="font-mono">{paths.join(', ')}</span> {paths.length === 1 ? 'needs' : 'need'} no sign-in. <button type="button" className="text-primary-ink hover:underline" onClick={() => setChoosing(true)}>Change</button></div>
          : now && withKey.test(site.name + ' ' + site.data.domains.join(' ')) ? <div className="text-[13px] text-muted">Using a phone app or a helper with it? <button type="button" className="text-primary-ink hover:underline" onClick={() => save.mutate({ protected: true, everyone: now.everyone, groups: now.groups, visitors: now.visitors, openPaths: ['/api'] })}>Leave /api open</button>, the app protects it with its own key.</div> : null}
      </div>
      {own ? <span className="max-w-72 text-[13px] text-muted">Its routes have rules of their own about who can open them. <Link className="text-primary-ink hover:underline" to={`/sites/${site.id}#routes`}>Look at them</Link></span> : ready ? (
        <Dropdown label={`Who can open ${site.name}`} className="w-60" minWidth={280} value={value} disabled={save.isPending || (console && !isAdmin)} onChange={pick} options={[
          { value: 'open', label: 'Everyone, no sign-in' },
          { value: 'all', label: 'Everybody who signs in', hint: 'All the people on this page' },
          ...groups.map((g) => ({ value: 'g:' + g.id, label: g.name, hint: members(g.id) || 'Nobody is in this group yet' })),
          ...(value === 'some' ? [{ value: 'some', label: names.join(', ') }] : []),
          ...(value === 'other' ? [{ value: 'other', label: policy?.data.type === 'forward' ? 'A sign-in service' : 'A username and password', hint: policy?.name }] : []),
          { value: 'choose', label: 'Choose people…' },
        ]} />
      ) : <span className="text-[13px] text-muted">Needs HTTPS first. <Link className="text-primary-ink hover:underline" to={`/sites/${site.id}#https`}>Turn it on</Link></span>}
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
    <Dialog open onClose={onClose} title={`Who can open ${name}?`} footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={busy} disabled={!all && !g.length && !v.length} onClick={() => onSave({ protected: true, everyone: all, groups: g, visitors: v, openPaths: paths })}>Save</Button></>}>
      <div className="space-y-4">
        {all ? <p>Everybody who signs in. Tick somebody below to allow only them.</p> : null}
        {groups.length ? <Ticks label="Groups" options={groups} value={g} onChange={setG} /> : null}
        {people.length ? <Ticks label="People" options={people.map((p) => ({ id: p.id, name: p.name || p.username }))} value={v} onChange={setV} /> : <p className="text-muted">There is nobody yet. Add yourself first, under People.</p>}
        <ListField label="Paths without a sign-in (optional)" mono placeholder="/api" hint="For phone apps and scripts, which cannot show a sign-in page. Only list paths that the app protects itself, for example with a key." value={paths} onChange={setPaths} />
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
  const waits = (v: Visitor) => !v.hasPassword && !v.passkeys
  const shown = all.filter((v) => `${v.username} ${v.name} ${v.email}`.toLowerCase().includes(q.trim().toLowerCase()))
  return (
    <Card pad={false} title="People" icon={Users} actions={isAdmin ? <span className="flex gap-2"><Button small onClick={() => setManaging(true)}>Groups</Button><Button small icon={Plus} onClick={() => open({})}>Add person</Button></span> : undefined}>
      {isAdmin && list.data && !me ? (
        <div className="border-b border-line px-5 py-4">
          <p className="mb-3">You are not in this list yet. Your login for this console does not work on the sign-in page.</p>
          <Button small variant="primary" onClick={() => open({ username: user.username, name: user.name, email: user.email })}>Add myself</Button>
        </div>
      ) : null}
      {isAdmin && me && waits(me) && !me.disabled ? (
        <div className="border-b border-line bg-(--w-selected) px-5 py-4">
          <p className="font-semibold">One step left: your own sign-in</p>
          <p className="mt-0.5 mb-3 text-[13px]">Open a link and choose a passkey or a password. Your login for this console does not work there.</p>
          <Button small variant="primary" disabled={!live} busy={person.invite.isPending} onClick={() => person.invite.mutate({ v: me, send: false })}>Make my link</Button>
          {live ? null : <span className="ml-3 text-[13px]">Publish first.</span>}
        </div>
      ) : null}
      {all.length > 8 ? <div className="border-b border-line px-5 py-3"><input type="search" aria-label="Search people" placeholder="Search" value={q} onChange={(e) => setQ(e.target.value)} className="h-9 w-full rounded-input border border-line bg-bg px-3" /></div> : null}
      <Load q={list}>
        {() => (
          <ul className="divide-y divide-line">
            {shown.map((v) => (
              <li key={v.id} className="flex items-center gap-3 px-5 py-3">
                <div className="min-w-0 flex-1">
                  {isAdmin ? <button type="button" className="text-left font-semibold hover:underline" onClick={() => open({ ...v })}>{v.name || v.username}</button> : <span className="font-semibold">{v.name || v.username}</span>}
                  <div className={cls('text-[13px]', waits(v) && !v.disabled ? 'text-warn' : 'text-muted')}>{v.disabled ? 'Disabled' : waits(v) ? (v.inviteUntil ? 'Has not used the link yet' : 'Needs a link') : howTheySignIn(v) + (v.lastLoginAt ? `, signed in ${ago(v.lastLoginAt)}` : '')}</div>
                </div>
                <span className="flex flex-wrap justify-end gap-1">{v.groups.map((id) => <Badge key={id} tone="muted" icon={false}>{groups.find((g) => g.id === id)?.name ?? '?'}</Badge>)}</span>
                {isAdmin ? person.menu(v, live) : null}
              </li>
            ))}
          </ul>
        )}
      </Load>
      <p className="border-t border-line px-5 py-3 text-[13px] text-muted">These are not users of this console: they cannot open Wabby's settings. Changes to people count at once.</p>
      {list.data?.pending ? <div className="px-5 pb-4"><Notice tone="warn">The engine does not have the latest changes yet. Wabby keeps trying.</Notice></div> : null}
      {element}
      {person.element}
      <GroupsDialog open={managing} onClose={() => setManaging(false)} />
    </Card>
  )
}
