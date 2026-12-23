import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AppWindow, DoorOpen, ExternalLink, Globe, KeyRound, Lock, LogOut, Send, Timer, UserRoundCheck, UsersRound } from 'lucide-react'
import { get, post, put } from '../api'
import type { Certificate, Site, Visitor } from '../api'
import type { SignInPage as Page } from '../api'
import { AccountFields, CertFields, useAccountSetup } from '../certs'
import { RequestPath } from '../flow'
import { invalidateConfig, useAuth, useConfigStatus, useList } from '../data'
import { clone } from '../lib'
import { blankSite, coveredBy } from '../parts'
import { PublishDialog } from '../shell'
import { Status } from '../status'
import { LinkDialog } from './People'
import type { LinkInfo } from './People'
import { DoorCard, Face, NotForViewers, SignInNav, TickMark, useSignInPage, useVisitors } from '../visitors'
import { Button, Card, ConfirmDialog, EmptyState, FormErrors, FormSection, LinkButton, Load, Notice, NumberField, PageHeader, SaveBar, SaveError, TextField, Toggle, errText, useToast } from '../ui'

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
      <Load q={page}>{(p) => (!p.siteId ? <Card><EmptyState icon={DoorOpen} title="There is no sign-in page yet" action={<LinkButton to="/security/sign-in" variant="primary">Set it up</LinkButton>} /></Card> : <><Address page={p} /><Settings page={p} /></>)}</Load>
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
  const certName = !good ? '' : have && !other ? 'Certificate ready' : { auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' }[certMode as 'auto' | 'internal' | 'manual']
  const chosen = sites.filter((s) => first.includes(s.id))
  return (
    <FormErrors error={create.error}>
      <form onSubmit={(e) => { e.preventDefault(); if (e.target === e.currentTarget && good && !missing) create.mutate() }}>
        <div className="mb-7">
          <RequestPath label="What you are building" stops={[
            { key: 'who', icon: UsersRound, tone: 'slate', label: 'Who', value: 'You, then others', on: true },
            { key: 'address', icon: Globe, tone: 'cyan', label: 'Address', value: good || 'No name yet', on: !!good },
            { key: 'https', icon: Lock, tone: 'green', label: 'HTTPS', value: certName || 'After the name', on: !!certName },
            { key: 'signin', icon: UserRoundCheck, tone: 'indigo', label: 'Sign-in', value: 'Passkey or password', on: !!good },
            { key: 'sites', icon: AppWindow, tone: 'purple', label: 'Opens', value: chosen.length > 1 ? `${chosen.length} websites` : chosen[0]?.name ?? 'No website yet', on: !!chosen.length },
          ]} />
        </div>
        <FormSection title="Address" icon={Globe} tone="cyan" description="One page where people sign in, for all your websites.">
          <TextField className="col-span-full!" label="Where should people sign in?" name="domains" mono placeholder="auth.example.com" value={name} onChange={(v) => (setName(v), setOther(false))} hint="A name of its own. Pick one you will keep: passkeys belong to it." error={problem ?? undefined} />
          {asked && asked === good ? <div className="fs-sub empty:hidden"><NameCheck name={asked} /></div> : null}
        </FormSection>
        {good && certs.data ? (
          <FormSection title="HTTPS" icon={Lock} tone="green" description="A sign-in needs an encrypted connection.">
            {have && !other ? <div><Notice tone="ok" title="The certificate is ready" actions={<Button small onClick={() => setOther(true)}>Choose another</Button>}>{have.map((c) => c.domains[0]).join(', ')} covers this name already.</Notice></div>
              : <CertFields {...cert} certMode={certMode} domains={[good]} account={account.needed ? <div><AccountFields setup={account} /></div> : <></>} onChange={(p) => setCert((c) => ({ ...c, ...p }) as typeof c)} />}
          </FormSection>
        ) : null}
        {sites.length ? (
          <FormSection title="First websites" icon={AppWindow} tone="purple" description="Start with one or two. Only you can open them at first; you let others in afterwards.">
            <fieldset className="min-w-0">
              <legend className="float-left mb-2 w-full text-[13.5px] font-medium">Which websites should ask for it?</legend>
              <div className="clear-both grid grid-cols-[repeat(auto-fill,minmax(min(100%,230px),1fr))] gap-2.5">
                {sites.map((s) => {
                  const on = first.includes(s.id)
                  return (
                    <label key={s.id} className="w-tile items-center" data-on={on || undefined}>
                      <input type="checkbox" className="absolute inset-0 z-[1] size-full cursor-pointer opacity-0" checked={on} onChange={(e) => setFirst(e.target.checked ? [...first, s.id] : first.filter((x) => x !== s.id))} />
                      <span className="w-tile-icon"><AppWindow size={17} aria-hidden /></span>
                      <span className="min-w-0 flex-1"><span className="block truncate font-semibold">{s.name}</span><span className="w-hint font-data block truncate">{s.data.domains[0]}</span></span>
                      <TickMark on={on} />
                    </label>
                  )
                })}
              </div>
            </fieldset>
          </FormSection>
        ) : null}
        <div className="mt-6 flex items-start gap-3 px-0.5">
          <span aria-hidden className="grid size-9 shrink-0 place-items-center rounded-full border-[1.5px] border-dashed border-primary-ink text-primary-ink"><KeyRound size={17} /></span>
          <div className="min-w-0"><p className="font-semibold">You are added as {user.username}</p><p className="w-hint">This is not your login for the console. You choose a passkey or a password for it after publishing.</p></div>
        </div>
        {create.error ? <div className="mt-5"><SaveError error={create.error} /></div> : null}
        <div className="w-savebar-wrap"><div className="w-savebar">
          <span className="min-w-0 flex-1 basis-52 text-[13px] text-muted">{!good ? 'Start with the name of the page.' : missing ?? 'You see what changes before it goes live.'}</span>
          <Button type="submit" variant="primary" icon={DoorOpen} busy={create.isPending} disabled={!good || !!missing}>Set up and publish</Button>
        </div></div>
      </form>
    </FormErrors>
  )
}

/** Says whether the name leads here. A misspelt DNS entry is the usual reason why it does not. */
export function NameCheck({ name, quiet }: { name: string; quiet?: boolean }) {
  const q = useQuery({ queryKey: ['visitors', 'check', name], queryFn: () => get<{ state: 'unknown' | 'same' | 'other' | 'found'; like: string }>('/signin-page/check?name=' + encodeURIComponent(name)), staleTime: 20000, refetchInterval: (x) => (x.state.data?.state === 'same' ? false : 30000) })
  const again = <Button small busy={q.isFetching} onClick={() => void q.refetch()}>Check again</Button>
  if (!q.data) return quiet || q.isError ? null : <p className="w-hint">Checking the name…</p>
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
  const outLink = 'inline-flex h-(--w-ctl) items-center gap-2 rounded-input border px-4 font-medium'
  return (
    <div className="mb-8">
      <DoorCard
        name={page.domain}
        state={live ? 'Changing the name later breaks the passkeys made here. People who have only a passkey then need a new link.' : off ? <>The website of the sign-in page is disabled, so nobody can sign in. Open the website, choose Enable in its menu, and publish.</> : 'Nobody can sign in until you publish it.'}
        actions={<>
          <LinkButton to={`/sites/${page.siteId}`}>Open the website</LinkButton>
          {live ? <a href={page.url} target="_blank" rel="noreferrer" className={outLink + ' border-line bg-surface shadow-card hover:bg-raised'}>Open the sign-in page <ExternalLink size={14} aria-hidden /></a>
            : off ? null : <Button variant="primary" icon={Send} disabled={!status.data} onClick={() => setPublishing(true)}>Review & publish</Button>}
        </>}
        facts={[
          { label: 'State', value: live ? <Status of="enabled">Published</Status> : off ? <Status of="disabled">Switched off</Status> : <Status of="notPublished">In the draft, not published yet</Status> },
          { label: 'Certificate', value: <Status of={cert?.status === 'valid' ? 'certValid' : cert?.status === 'failed' ? 'failed' : 'certPending'}>{cert?.status === 'valid' ? 'Ready' : cert?.status === 'failed' ? 'Failed' : live ? 'Being issued' : 'Requested once published'}</Status>, hint: cert?.status === 'failed' ? cert.lastError || 'See Certificates.' : undefined },
        ]}
      />
      <PublishDialog open={publishing} onClose={() => setPublishing(false)} />
    </div>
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
  const days = (h: number) => (h >= 48 ? `${h} hours are ${Number((h / 24).toFixed(1))} days.` : undefined)
  return (
    <>
      <fieldset disabled={!isAdmin} className="min-w-0">
        <FormSection title="Second factor" icon={KeyRound} tone="amber" description="A passkey counts as one. A password needs a two-factor code besides it.">
          <Toggle label="Everyone needs a second factor" checked={s.requireSecondFactor} disabled={!isAdmin} onChange={(v) => setS({ ...s, requireSecondFactor: v })} />
          {weak.length ? (
            <div className="fs-sub"><Notice tone={s.requireSecondFactor ? 'warn' : 'info'} title={weak.length === 1 ? '1 person has only a password' : `${weak.length} people have only a password`}>
              {s.requireSecondFactor ? 'Their password alone is refused, and they need a new link. While they are still signed in they can set up a second factor themselves.' : 'They could sign in with the password alone.'}
              <ul className="mt-2 divide-y divide-line">{weak.map((v) => (
                <li key={v.id} className="flex min-h-12 items-center gap-3 text-ink"><Face person={v} size="sm" /><span className="min-w-0 flex-1 font-medium break-words">{v.username}</span>
                  {isAdmin ? <Button small busy={invite.isPending && invite.variables === v.id} aria-label={`New link for ${v.username}`} onClick={() => invite.mutate(v.id)}>New link</Button> : null}</li>
              ))}</ul>
            </Notice></div>
          ) : null}
        </FormSection>
        <FormSection title="How long" icon={Timer} tone="blue" description="How long somebody stays signed in on a device.">
          <NumberField label="Signed in for at most" suffix="hours" min={1} max={2160} hint={['Applies to new sign-ins.', days(s.sessionHours)].filter(Boolean).join(' ')} value={s.sessionHours} onChange={(v) => setS({ ...s, sessionHours: v })} />
          <NumberField label="Signed out after no use for" suffix="hours" min={1} max={2160} hint={['Counts at once, for everyone.', days(s.idleHours)].filter(Boolean).join(' ')} value={s.idleHours} onChange={(v) => setS({ ...s, idleHours: v })} />
          {isAdmin ? (
            <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
              <div className="min-w-0 flex-1 basis-60"><div className="font-[550]">Sign everyone out</div><p className="w-hint mt-0.5">For example after a device was lost. Everyone signs in again at their next visit.</p></div>
              <Button icon={LogOut} onClick={() => setAll(true)}>Sign everyone out now</Button>
            </div>
          ) : null}
        </FormSection>
      </fieldset>
      {isAdmin ? <SaveBar dirty={dirty} busy={save.isPending} error={save.error} label="Save" onSave={() => save.mutate()} onUndo={() => (save.reset(), setS(page.settings))} /> : null}
      <LinkDialog link={link} onClose={() => setLink(null)} />
      <ConfirmDialog open={all} onClose={() => setAll(false)} title="Sign everybody out?" confirmLabel="Sign everyone out" busy={out.isPending} error={out.error} onConfirm={() => out.mutate()}>Everyone signs in again at their next visit, at every app.</ConfirmDialog>
    </>
  )
}
