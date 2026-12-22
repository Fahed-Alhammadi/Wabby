import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { DoorOpen, ExternalLink, LogOut, Save, Send } from 'lucide-react'
import { get, post, put } from '../api'
import type { Certificate, Site } from '../api'
import type { SignInPage as Page } from '../api'
import { CertFields } from '../certs'
import { invalidateConfig, useAuth, useConfigStatus } from '../data'
import { clone } from '../lib'
import { blankSite, coveredBy } from '../parts'
import { PublishDialog } from '../shell'
import { Status } from '../status'
import { LinkDialog } from './Visitors'
import type { LinkInfo } from './Visitors'
import { NotForViewers, SignInNav, useSignInPage, useVisitors } from '../visitors'
import { Button, Card, ConfirmDialog, DefList, FormErrors, FormSection, Load, Notice, NumberField, PageHeader, SaveError, TextField, Toggle, errText, useToast } from '../ui'

const nameOK = (d: string) => /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/.test(d) && !/^[\d.]+$/.test(d)

/** The address where visitors sign in, and how long they stay signed in. */
export default function SignInPage() {
  return useAuth().canWrite ? <Screen /> : <NotForViewers title="Sign-in page" />
}

function Screen() {
  const page = useSignInPage()
  const { isAdmin } = useAuth()
  return (
    <>
      <PageHeader title="Sign-in page" description="One address where the people you add sign in once and then open every app they may use. Assign a policy with it to a website under Security." />
      <SignInNav />
      <Load q={page}>{(p) => (!p.siteId ? (isAdmin ? <Create /> : <Card><p>An administrator can set up the sign-in page.</p></Card>) : <div className="max-w-[860px] space-y-4"><Address page={p} /><Settings page={p} /></div>)}</Load>
    </>
  )
}

function Create() {
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [cert, setCert] = useState({ certMode: 'auto' as Site['certMode'], acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256' })
  const domain = name.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/[/:].*$/, '')
  const problem = domain && !nameOK(domain) ? 'Write a full name such as login.example.com, without https:// and not an IP address.' : null
  const create = useMutation({
    mutationFn: async () => {
      if (cert.certMode === 'auto' && cert.acmeChallenge === 'dns-01' && !cert.dnsProviderId) throw new Error('Choose a DNS provider, or another way to check the name.')
      const site: Site = {
        ...clone(blankSite), name: 'Sign-in page', type: 'signin', domains: [domain], ...cert, profileId: 'balanced',
        tls: { enabled: true, redirectHttp: true, hsts: null }, own: { https: true, errorPage: false },
        routes: [{ name: 'Sign-in page', match: { path: '/', pathType: 'prefix' }, action: { type: 'signin', signIn: {} } }],
      }
      try {
        return await post('/sites', { data: site })
      } catch (e) {
        if (!/profile/i.test(errText(e))) throw e
        return await post('/sites', { data: { ...site, profileId: '' } }) // the profile Balanced was deleted
      }
    },
    onSuccess: () => (invalidateConfig(qc), qc.invalidateQueries({ queryKey: ['visitors'] })),
  })
  return (
    <Card className="max-w-[860px]" title="Set up the sign-in page" icon={DoorOpen}>
      <FormErrors error={create.error}>
        <div className="space-y-4">
          <p>Choose a name of its own for it. Passkeys belong to this name, so pick one that can stay.</p>
          <TextField label="Name" name="domains" mono placeholder="login.example.com" value={name} onChange={setName} hint="Point this name at this server first, with an A or AAAA record at your DNS provider." error={problem ?? undefined} />
          {domain && !problem ? <CertFields {...cert} domains={[domain]} suggest onChange={(p) => setCert((c) => ({ ...c, ...p }))} /> : null}
          <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
            <Button variant="primary" icon={DoorOpen} busy={create.isPending} disabled={!domain || !!problem} onClick={() => create.mutate()}>Create the sign-in page</Button>
            <span className="text-[13px] text-muted">It goes to the draft. You publish it in the next step.</span>
          </div>
          <SaveError error={create.error} />
        </div>
      </FormErrors>
    </Card>
  )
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
            <p className="text-[13px] text-muted">Next: add <Link className="text-primary-ink hover:underline" to="/security/groups">groups</Link> and <Link className="text-primary-ink hover:underline" to="/security/visitors">visitors</Link>, make a <Link className="text-primary-ink hover:underline" to="/security/access">policy</Link> of the kind “Wabby sign-in page”, and choose it on the Security tab of a website. If you change the name later, passkeys made here stop working.</p>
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
            {s.requireSecondFactor ? 'While they are signed in they can set up a second factor themselves. After that their password alone is refused, and they need a new link from the Visitors page.' : 'They could sign in with the password alone.'}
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
      <ConfirmDialog open={all} onClose={() => setAll(false)} title="Sign every visitor out?" confirmLabel="Sign everyone out" busy={out.isPending} error={out.error} onConfirm={() => out.mutate()}>Everyone signs in again at their next visit, at every app.</ConfirmDialog>
    </Card>
  )
}
