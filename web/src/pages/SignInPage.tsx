import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { DoorOpen, ExternalLink, LogOut, Save, Send } from 'lucide-react'
import { get, post, put } from '../api'
import type { Certificate, Site, Visitor } from '../api'
import type { SignInPage as Page } from '../api'
import { AccountFields, CertFields, useAccountSetup } from '../certs'
import { invalidateConfig, useAuth, useConfigStatus, useList } from '../data'
import { clone } from '../lib'
import { blankSite, coveredBy } from '../parts'
import { PublishDialog } from '../shell'
import { Status } from '../status'
import { LinkDialog } from './People'
import type { LinkInfo } from './People'
import { NotForViewers, SignInNav, useSignInPage, useVisitors } from '../visitors'
import { Button, Card, ConfirmDialog, DefList, FormErrors, FormSection, Load, Notice, NumberField, PageHeader, SaveError, TextField, Toggle, errText, useToast } from '../ui'

const nameOK = (d: string) => /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/.test(d) && !/^[\d.]+$/.test(d)

/** The address where visitors sign in, and how long they stay signed in. */
export default function SignInSettings() {
  return useAuth().canWrite ? <Screen /> : <NotForViewers title="Sign-in page" />
}

function Screen() {
  const page = useSignInPage()
  return (
    <>
      <PageHeader title="Settings of the sign-in page" description="Its address, how long people stay signed in, and whether they need a second factor." />
      <SignInNav />
      <Load q={page}>{(p) => (!p.siteId ? <Card><p>There is no sign-in page yet. <Link className="text-primary-ink hover:underline" to="/security/sign-in">Set it up</Link></p></Card> : <div className="max-w-[860px] space-y-4"><Address page={p} /><Settings page={p} /></div>)}</Load>
    </>
  )
}

/** Names that no public certificate exists for. */
const noPublic = /(^|\.)(localhost|local|lan|internal|home|home\.arpa|test)$/

/**
 * The whole first setup: the address, yourself, and the first websites. All of it goes to the
 * draft, so one publish makes it live.
 */
export function Create({ onCreated }: { onCreated: (problem?: string) => void }) {
  const qc = useQueryClient()
  const { user } = useAuth()
  const [name, setName] = useState('')
  const [cert, setCert] = useState<{ certMode?: Site['certMode']; acmeChallenge: string; dnsProviderId: string; keyType: string }>({ acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256' })
  const [other, setOther] = useState(false)
  const [first, setFirst] = useState<string[]>([])
  const domain = name.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/[/:].*$/, '')
  const problem = domain && !nameOK(domain) ? 'Write a full name such as login.example.com, without https:// and not an IP address.' : null
  const good = domain && !problem ? domain : ''
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const have = good ? coveredBy([good], certs.data) : null
  const certMode = have && !other ? 'manual' : (cert.certMode ?? (noPublic.test(good) ? 'internal' : 'auto'))
  const sites = (useList<Site>('sites').data ?? []).filter((s) => s.data.enabled && s.data.tls.enabled && !s.data.accessPolicyId && s.data.type !== 'console' && !s.data.domains.includes(location.hostname))
  // Let's Encrypt asks for an address and its terms once. They are saved with the rest.
  const account = useAccountSetup()
  const askAccount = certMode === 'auto' && account.needed && account.canEdit
  const missing = askAccount ? account.local : null
  const [asked, setAsked] = useState('')
  useEffect(() => {
    const t = setTimeout(() => setAsked(good), 500)
    return () => clearTimeout(t)
  }, [good])
  const create = useMutation({
    mutationFn: async () => {
      if (certMode === 'auto' && cert.acmeChallenge === 'dns-01' && !cert.dnsProviderId) throw new Error('Choose a DNS provider, or another way to check the name.')
      if (askAccount) await account.save()
      const site: Site = {
        ...clone(blankSite), name: 'Sign-in page', type: 'signin', domains: [good], ...cert, certMode, profileId: 'balanced',
        tls: { enabled: true, redirectHttp: true, hsts: null }, own: { https: true, errorPage: false },
        routes: [{ name: 'Sign-in page', match: { path: '/', pathType: 'prefix' }, action: { type: 'signin', signIn: {} } }],
      }
      try {
        await post('/sites', { data: site })
      } catch (e) {
        if (!/profile/i.test(errText(e))) throw e
        await post('/sites', { data: { ...site, profileId: '' } }) // the profile Balanced was deleted
      }
      // The page exists now. What goes wrong from here on can be put right on the next screen.
      try {
        const same = (v: Visitor) => v.username.toLowerCase() === user.username.toLowerCase()
        const me = (await get<{ visitors: Visitor[] }>('/visitors')).visitors.find(same)
          ?? (await post<{ visitor: Visitor }>('/visitors', { username: user.username, name: user.name, email: user.email, groups: [], disabled: false })).visitor
        for (const id of first) await put(`/signin-page/apps/${id}`, { protected: true, visitors: [me.id] })
      } catch (e) {
        return errText(e)
      }
    },
    onSuccess: (late) => (invalidateConfig(qc), onCreated(late)),
  })
  return (
    <Card className="max-w-[860px]" title="Set up the sign-in" icon={DoorOpen}>
      <FormErrors error={create.error}>
        <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); if (e.target === e.currentTarget && good && !missing) create.mutate() }}>
          <TextField label="Where should people sign in?" name="domains" mono placeholder="auth.example.com" value={name} onChange={(v) => (setName(v), setOther(false))} hint="A name of its own. Pick one you will keep: passkeys belong to it." error={problem ?? undefined} />
          {asked && asked === good ? <NameCheck name={asked} /> : null}
          {have && !other ? <Notice tone="ok" title="The certificate is ready" actions={<Button small onClick={() => setOther(true)}>Choose another</Button>}>{have.map((c) => c.domains[0]).join(', ')} covers this name already.</Notice>
            : good && certs.data ? <CertFields {...cert} certMode={certMode} domains={[good]} account={<AccountFields setup={account} />} onChange={(p) => setCert((c) => ({ ...c, ...p }) as typeof c)} /> : null}
          {sites.length ? (
            <fieldset>
              <legend className="font-medium">Which websites should ask for it?</legend>
              <p className="mt-0.5 mb-2 text-[13px] text-muted">Start with one or two. Only you can open them at first; you let others in afterwards.</p>
              <div className="grid gap-2 sm:grid-cols-2">
                {sites.map((s) => (
                  <label key={s.id} className="flex min-h-11 cursor-pointer items-center gap-3 rounded-input border border-line px-3 py-2 hover:bg-raised">
                    <input type="checkbox" className="h-4 w-4 accent-primary" checked={first.includes(s.id)} onChange={(e) => setFirst(e.target.checked ? [...first, s.id] : first.filter((x) => x !== s.id))} />
                    <span className="min-w-0"><span className="block font-medium">{s.name}</span><span className="block truncate text-[13px] text-muted">{s.data.domains[0]}</span></span>
                  </label>
                ))}
              </div>
            </fieldset>
          ) : null}
          <p>You are added as <b>{user.username}</b>. This is not your login for the console: you choose a passkey or a password for it after publishing.</p>
          <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
            <Button type="submit" variant="primary" icon={DoorOpen} busy={create.isPending} disabled={!good || !!missing}>Set up and publish</Button>
            <span className="text-[13px] text-muted">{missing ?? 'You see what changes before it goes live.'}</span>
          </div>
          <SaveError error={create.error} />
        </form>
      </FormErrors>
    </Card>
  )
}

/** Says whether the name leads here. A misspelt DNS entry is the usual reason why it does not. */
export function NameCheck({ name, quiet }: { name: string; quiet?: boolean }) {
  const q = useQuery({ queryKey: ['visitors', 'check', name], queryFn: () => get<{ state: 'unknown' | 'same' | 'other' | 'found'; like: string }>('/signin-page/check?name=' + encodeURIComponent(name)), staleTime: 20000, refetchInterval: (x) => (x.state.data?.state === 'same' ? false : 30000) })
  const again = <Button small busy={q.isFetching} onClick={() => void q.refetch()}>Check again</Button>
  if (!q.data) return quiet || q.isError ? null : <p className="text-[13px] text-muted">Checking the name…</p>
  const { state, like } = q.data
  if (state === 'same') return quiet ? null : <Notice tone="ok" title="This name leads to your server">It goes to the same place as {like}.</Notice>
  if (state === 'found') return quiet ? null : <Notice tone="info" title="This name exists">There is no other website yet to compare it with. Make sure that it points to this server.</Notice>
  if (state === 'other') return <Notice tone="warn" title={`${name} leads somewhere else`} actions={again}>Your website {like} goes to another address. That is fine if you use a CDN for only one of them. If not, correct the DNS entry of {name}.</Notice>
  return <Notice tone="warn" title={`${name} is not known yet`} actions={again}>Add this name to your DNS{like ? <>, pointing to the same place as <b>{like}</b></> : ', pointing to this server'}. If you did that already, look for a spelling mistake in the entry.</Notice>
}

function Address({ page }: { page: Page }) {
  const status = useConfigStatus()
  const [publishing, setPublishing] = useState(false)
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 10000 })
  const cert = coveredBy([page.domain], certs.data)?.[0]
  const live = page.enabled && !!page.url && new URL(page.url).hostname === page.domain
  const off = !page.enabled
  return (
    <Card title="Address" icon={DoorOpen} actions={<Link className="text-[13px] text-primary-ink hover:underline" to={`/sites/${page.siteId}`}>Open the website</Link>}>
      <div className="space-y-4">
        <DefList items={[
          ['Name', <span className="font-mono">{page.domain}</span>],
          ['State', live ? <Status of="enabled">Published</Status> : off ? <Status of="disabled">Switched off</Status> : <Status of="notPublished">In the draft, not published yet</Status>],
          ['Certificate', <Status of={cert?.status === 'valid' ? 'certValid' : cert?.status === 'failed' ? 'failed' : 'certPending'}>{cert?.status === 'valid' ? 'Ready' : cert?.status === 'failed' ? `Failed: ${cert.lastError || 'see Certificates'}` : live ? 'Being issued' : 'Requested once published'}</Status>],
        ]} />
        {live ? (
          <>
            <a href={page.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-2 font-medium text-primary-ink hover:underline">Open the sign-in page <ExternalLink size={14} aria-hidden /></a>
            <p className="text-[13px] text-muted">If you change the name later, passkeys made here stop working, and people who have only a passkey need a new link.</p>
          </>
        ) : off ? <p>The website of the sign-in page is disabled, so nobody can sign in. <Link className="text-primary-ink hover:underline" to={`/sites/${page.siteId}`}>Open the website</Link>, choose Enable in its menu, and publish.</p> : <Button variant="primary" icon={Send} disabled={!status.data} onClick={() => setPublishing(true)}>Review & publish</Button>}
      </div>
      <PublishDialog open={publishing} onClose={() => setPublishing(false)} />
    </Card>
  )
}

function Settings({ page }: { page: Page }) {
  const { isAdmin } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const visitors = useVisitors()
  const [s, setS] = useState(page.settings)
  const [all, setAll] = useState(false)
  useEffect(() => setS(page.settings), [page.settings])
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const late = (r: { pending?: boolean }, text: string, now = '') => toast(r?.pending ? text + ' The engine cannot be reached right now; it follows as soon as it is back.' : text + now, r?.pending ? 'bad' : undefined)
  const save = useMutation({ mutationFn: () => put<{ pending: boolean }>('/signin-page', s), onSuccess: (r) => (refresh(), late(r, 'Settings saved.', ' They apply at once.')) })
  const out = useMutation({ mutationFn: () => post<{ pending: boolean }>('/visitors/signout'), onSuccess: (r) => (setAll(false), refresh(), late(r, 'Everyone was signed out.')) })
  const [link, setLink] = useState<LinkInfo | null>(null)
  const invite = useMutation({ mutationFn: (id: string) => post<LinkInfo>(`/visitors/${id}/invite`, { send: false }), onSuccess: (r) => (setLink(r), refresh()), onError: (e) => toast(errText(e), 'bad') })
  const weak = page.withoutSecondFactor.flatMap((id) => visitors.data?.visitors.find((v) => v.id === id) ?? [])
  const dirty = JSON.stringify(s) !== JSON.stringify(page.settings)
  return (
    <Card title="Signing in" icon={LogOut}>
      <FormSection title="Second factor" description="A passkey counts as one. A password needs a two-factor code besides it.">
        <Toggle label="Everyone needs a second factor" checked={s.requireSecondFactor} disabled={!isAdmin} onChange={(v) => setS({ ...s, requireSecondFactor: v })} />
        {weak.length ? (
          <Notice tone={s.requireSecondFactor ? 'warn' : 'info'} title="Only a password">
            {s.requireSecondFactor ? 'While they are signed in they can set up a second factor themselves. After that their password alone is refused, and they need a new link.' : 'They could sign in with the password alone.'}
            <ul className="mt-2 divide-y divide-line">{weak.map((v) => (
              <li key={v.id} className="flex min-h-11 items-center justify-between gap-3"><span className="min-w-0 break-words font-medium">{v.username}</span>
                {isAdmin ? <Button small busy={invite.isPending && invite.variables === v.id} aria-label={`New link for ${v.username}`} onClick={() => invite.mutate(v.id)}>New link</Button> : null}</li>
            ))}</ul>
          </Notice>
        ) : null}
      </FormSection>
      <FormSection title="How long" description="Applies to new sign-ins. The time without use counts at once.">
        <fieldset disabled={!isAdmin} className="grid min-w-0 gap-4 sm:grid-cols-2">
          <NumberField label="Signed in for at most" suffix="hours" min={1} max={2160} hint="720 hours are 30 days." value={s.sessionHours} onChange={(v) => setS({ ...s, sessionHours: v })} />
          <NumberField label="Signed out after no use for" suffix="hours" min={1} max={2160} hint="168 hours are 7 days." value={s.idleHours} onChange={(v) => setS({ ...s, idleHours: v })} />
        </fieldset>
      </FormSection>
      {isAdmin ? (
        <div className="mt-5 flex flex-wrap items-center gap-3 border-t border-line pt-4">
          <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>Save</Button>
          <Button icon={LogOut} onClick={() => setAll(true)}>Sign everyone out now</Button>
        </div>
      ) : null}
      <div className="mt-3"><SaveError error={save.error} /></div>
      <LinkDialog link={link} onClose={() => setLink(null)} />
      <ConfirmDialog open={all} onClose={() => setAll(false)} title="Sign everybody out?" confirmLabel="Sign everyone out" busy={out.isPending} error={out.error} onConfirm={() => out.mutate()}>Everyone signs in again at their next visit, at every app.</ConfirmDialog>
    </Card>
  )
}
