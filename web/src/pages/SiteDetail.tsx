import { gloss } from '../CategoryIcon'
import { CustomRules } from '../customrules'
import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, AppWindow, BarChart3, CodeXml, Construction, CornerUpRight, Eraser, ExternalLink, FileBadge, FileText, FolderOpen, GitBranch, Globe, LayoutDashboard, ListFilter, Lock, MonitorSmartphone, NotebookPen, Pencil, Plus, Power, ScrollText, Send, ServerCrash, Settings2, ShieldCheck, Timer, Trash2, UserRoundCheck, Waypoints } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { RequestPath, siteStops } from '../flow'
import { ApiError, get, post } from '../api'
import type { LogEntry, Res, Route, Site, Summary } from '../api'
import { TrafficChart } from '../charts'
import { useAuth, useConfigStatus, useOne, useSave } from '../data'
import { clone, countryName, siteAddress, fmtBytes, fmtMs, fmtNum, fmtPct, fmtTime } from '../lib'
import { CertFields } from '../certs'
import { GitDeploy } from '../gitDeploy'
import { ProfilePicker, RouteFields, SiteFiles, SiteErrorPageFields, TLSFields, blankRoute, describeRoute, useLookups } from '../parts'
import {
  Button, Card, Choice, DataTable, Dialog, EmptyState, Flag, FormErrors, FormSection, IconButton, KeyValueField, ListField, Load,
  Metric, Notice, PageHeader, RowMenu, SaveBar, SaveError, SectionNav, SelectField, TextArea, TextField, Toggle, errText, useToast,
} from '../ui'
import { Status } from '../status'
import { DeleteDialog } from '../parts'
import { RequestText, StatusCell } from './Logs'

type Tab = 'overview' | 'settings' | 'routes' | 'https' | 'security' | 'files' | 'logs'

export default function SiteDetail() {
  const { id } = useParams()
  const q = useOne<Site>('sites', id)
  // It was here and is not any more, for example after "Discard draft". The last answer is still kept then.
  if (id && q.data && q.error instanceof ApiError && q.error.status === 404) return <Gone id={id} />
  return <Load q={q} rows={8}>{(site) => <Inner key={site.id + ':' + site.version} site={site} />}</Load>
}

function Gone({ id }: { id: string }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  useEffect(() => {
    // Forget the old answer, or the page would leave at once when a rollback brings the website back.
    qc.removeQueries({ queryKey: ['res', 'sites', id], exact: true })
    navigate('/sites', { replace: true })
  }, [id]) // eslint-disable-line
  return null
}

function Inner({ site }: { site: Res<Site> }) {
  const auth = useAuth()
  // The sign-in page of the visitors: a website whose content nobody edits, and only for administrators.
  const signin = site.data.type === 'signin'
  const canWrite = auth.canWrite && (!signin || auth.isAdmin)
  const navigate = useNavigate()
  const loc = useLocation()
  const toast = useToast()
  const save = useSave<Site>('sites')
  const hash = loc.hash.slice(1)
  // #releases and #deploy are old links: versions and Git deploy are part of Files now.
  const tab: Tab = hash === 'releases' || hash === 'deploy' ? 'files' : (['overview','settings','routes','https','security','files','logs'] as string[]).includes(hash) ? hash as Tab : 'overview'
  const setTab = (next: Tab) => navigate({ hash: next }, { replace: true, state: loc.state })
  // Just made by the wizard and not live yet. The dates decide, not "nothing is pending": a status from before
  // the save knows only older revisions, and a revision made after the website holds it for good.
  const status = useConfigStatus().data
  const unpublished = !!(loc.state as any)?.created && !!status && !(status.active && Date.parse(status.active.createdAt) >= Date.parse(site.createdAt))
  const [draft, setDraft] = useState<Site>(() => clone(site.data))
  const about = useQuery({ queryKey: ['about'], queryFn: () => get<{ publicHttpPort?: number; publicHttpsPort?: number }>('/system/about'), staleTime: Infinity })
  const [remove, setRemove] = useState(false)
  const [withFiles, setWithFiles] = useState(true)
  const dirty = JSON.stringify(draft) !== JSON.stringify(site.data)
  const patch = (p: Partial<Site>) => setDraft((d) => ({ ...d, ...p }))
  const store = (data: Site = draft, msg = 'Saved to the draft. Publish to make it live.') => save.mutate({ id: site.id, version: site.version, data }, { onSuccess: () => toast(msg) })
  const formTabs: Tab[] = ['settings', 'https', 'security']
  const cached = site.data.routes.some((r) => r.action.proxy?.cache)
  const clearCache = useMutation({
    mutationFn: () => post<{ removed: number }>('/cache/clear', { siteId: site.id }),
    onSuccess: (r) => toast(r.removed === 1 ? 'Cache cleared: 1 answer removed.' : `Cache cleared: ${fmtNum(r.removed)} answers removed.`),
    onError: (e) => toast(errText(e), 'bad'),
  })
  const usesFiles = site.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed'))
  const shown: Tab = !usesFiles && tab === 'files' ? 'overview' : tab
  const look = useLookups()
  const d = site.data
  const certName = d.tls.enabled ? ({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[d.certMode] ?? 'On' : 'Off'
  const parts: { id: Tab; label: string; icon: LucideIcon; tone: 'blue' | 'cyan' | 'slate' | 'green' | 'red' | 'teal' | 'orange'; meta: ReactNode }[] = [
    { id: 'overview', label: 'Overview', icon: LayoutDashboard, tone: 'blue', meta: 'Last 24 hours' },
    ...(signin ? [] : [{ id: 'routes' as Tab, label: 'Routes', icon: Waypoints, tone: 'cyan' as const, meta: d.routes.length === 1 ? '1 route' : `${d.routes.length} routes` }]),
    { id: 'https', label: 'HTTPS', icon: Lock, tone: 'green', meta: certName },
    { id: 'security', label: 'Protection', icon: ShieldCheck, tone: 'red', meta: d.profileId ? look.profileName(d.profileId) : 'No profile' },
    ...(usesFiles ? [{ id: 'files' as Tab, label: 'Files', icon: FolderOpen, tone: 'teal' as const, meta: d.deploy ? 'Deployed from Git' : 'Upload and versions' }] : []),
    { id: 'logs', label: 'Logs', icon: ScrollText, tone: 'teal', meta: d.accessLog ? 'Latest requests' : 'Not recorded' },
    { id: 'settings', label: 'Configuration', icon: Settings2, tone: 'slate', meta: d.maintenance?.enabled ? 'Maintenance is on' : 'Name, domains, errors' },
  ]
  return (
    <>
      <PageHeader
        title={<span className="flex flex-wrap items-center gap-3">{site.name}<span className="text-[13px] font-normal"><Status of={site.data.enabled && site.data.maintenance?.enabled ? 'maintenance' : site.data.enabled ? 'enabled' : 'disabled'} /></span></span>}
        crumbs={[{ label: 'Websites', to: '/sites' }, { label: site.name }]}
        description={<span className="font-data">{site.data.domains.join(', ')}</span>}
        actions={
          <>
            <a href={siteAddress(site.data.domains[0] ?? '', site.data.tls.enabled, about.data)} target="_blank" rel="noreferrer" className="w-btn inline-flex h-(--w-ctl) items-center gap-2 border border-(--w-field-line) bg-field px-4 font-semibold hover:border-accent">Open <ExternalLink size={14} aria-hidden /></a>
            {canWrite && <RowMenu label="Website actions" items={[
              {label: site.data.enabled ? 'Disable' : 'Enable', icon: Power, disabled: dirty || save.isPending, onClick: () => store({ ...site.data, enabled: !site.data.enabled }, 'Change saved to the draft.')},
              ...(cached ? [{label: 'Clear cache', icon: Eraser, disabled: clearCache.isPending, onClick: () => clearCache.mutate()}] : []),
              {label: 'Delete website', icon: Trash2, danger: true, onClick: () => (setWithFiles(true), setRemove(true))},
            ]} />}
          </>
        }
      />
      {unpublished ? <div className="mb-4"><Notice tone="ok" title="The website is saved to the draft">Use “Review & publish” at the top to make it live.{site.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed')) ? ' Then upload files under Files.' : ''}</Notice></div> : null}
      {signin ? <div className="mb-4"><Notice tone="info" title="This is the sign-in page" actions={<Link to="/security/sign-in" className="text-[13px] font-medium text-primary-ink hover:underline">Its settings</Link>}>{auth.isAdmin ? 'Here you change its name, certificate and security profile. If you change the name, passkeys made at the old one stop working: publishing tells you how many people need a new link.' : 'Only an administrator can change it.'}</Notice></div> : null}
      <div className="w-split">
      <SectionNav label="Parts of this website" items={parts} value={shown} onChange={setTab} />
      <div className="min-w-0">
      {dirty && !formTabs.includes(tab) && <div className="mb-4"><Notice tone="warn">You have unsaved changes. Go back to HTTPS, Protection or Configuration to save them first.</Notice></div>}
      {shown === 'overview' ? <Overview site={site} go={setTab} /> : null}
      {shown === 'routes' ? <Routes site={site} /> : null}
      {shown === 'files' ? <><SiteFiles siteId={site.id} /><GitDeploy key={site.id + site.version} site={site} /></> : null}
      {tab === 'logs' ? <SiteLogs siteId={site.id} /> : null}
      {formTabs.includes(tab) ? (
        <FormErrors error={save.error}>
            <fieldset disabled={!canWrite} className="min-w-0">
              {tab === 'settings' ? (
                <>
                  <FormSection title="Name and domains" icon={Globe} tone="cyan" description="The website answers for exactly these names.">
                    <TextField label="Name" name="name" value={draft.name} onChange={(v) => patch({ name: v })} />
                    <ListField label="Domains" name="domains" value={draft.domains} onChange={(v) => patch({ domains: v })} hint="*.example.com covers every subdomain." />
                  </FormSection>
                  <FormSection title="Behaviour" icon={NotebookPen} tone="slate">
                    <Toggle label="Record requests in the access log" checked={draft.accessLog} onChange={(v) => patch({ accessLog: v })} />
                    <Toggle label="Allow encoded slashes (%2F) in paths" hint="Off is safer. Some apps treat them as a path separator, which attackers use to slip past rules." checked={draft.allowEncodedSlashes} onChange={(v) => patch({ allowEncodedSlashes: v })} />
                    <TextArea label="Notes" hint="Only for you and your team." value={draft.notes} onChange={(v) => patch({ notes: v })} rows={3} />
                  </FormSection>
                  {signin ? null : <>
                  <FormSection title="Maintenance" icon={Construction} tone="amber" description="Close the website for visitors while you work on it. They see a “back soon” page; search engines are told to come back later.">
                    <Toggle label="Maintenance mode" checked={!!draft.maintenance?.enabled} onChange={(v) => patch({ maintenance: { ...(draft.maintenance ?? {}), enabled: v } })} />
                    {draft.maintenance?.enabled ? (
                      <>
                        <TextField label="Message" name="maintenance.message" value={draft.maintenance.message ?? ''} onChange={(v) => patch({ maintenance: { ...draft.maintenance!, message: v } })} placeholder="We are working on this site. It will be back soon." />
                        <ListField label="Addresses that still get in" name="maintenance.allowCidrs" hint="One address or network per line, for example your own. Everyone else sees the page." value={draft.maintenance.allowCidrs} onChange={(v) => patch({ maintenance: { ...draft.maintenance!, allowCidrs: v } })} rows={2} placeholder="203.0.113.10" />
                      </>
                    ) : null}
                  </FormSection>
                  <FormSection title="When something goes wrong" icon={AlertTriangle} tone="orange" description="The page visitors see when Wabby itself answers with an error. That happens when the app behind this website is down (502, 503, 504), nothing is served at the address (404) or the request was refused. Programs that call an API always get the short text. The page is part of the configuration, not a file of the website.">
                    <SiteErrorPageFields site={draft} onChange={patch} />
                  </FormSection>
                  </>}
                </>
              ) : null}
              {tab === 'https' ? (
                <>
                  <FormSection title="HTTPS" icon={Lock} tone="green" description={draft.tls.enabled ? <>The certificate and its state are listed under <Link className="text-primary-ink hover:underline" to="/certificates">Certificates</Link>.</> : 'The website is reachable over plain HTTP only.'}>
                    <Toggle label="Use HTTPS for this website" checked={draft.tls.enabled} onChange={(v) => patch({ tls: { ...draft.tls, enabled: v } })} />
                    {draft.tls.enabled ? <CertFields certMode={draft.certMode} acmeChallenge={draft.acmeChallenge} dnsProviderId={draft.dnsProviderId} keyType={draft.keyType} domains={draft.domains} onChange={(p) => patch(p as Partial<Site>)} /> : null}
                  </FormSection>
                  {draft.tls.enabled ? (
                    <>
                      <FormSection title="Connection rules" icon={MonitorSmartphone} tone="blue"><TLSFields site={draft} onChange={patch} /></FormSection>
                      <FormSection title="Client certificates" icon={FileBadge} tone="purple" description="Let in only visitors that present a certificate signed by your own authority (mutual TLS).">
                        <Choice label="Client certificate" value={(draft.tls.clientAuth?.mode as 'require' | 'optional') ?? 'off'} onChange={(v: string) => patch({ tls: { ...draft.tls, clientAuth: v === 'off' ? null : { mode: v, caPem: draft.tls.clientAuth?.caPem ?? '' } } })} columns={3}
                          options={[{ value: 'off' as any, title: 'Not asked for', text: 'Everyone may connect.' }, { value: 'optional', title: 'Optional', text: 'Checked when presented.' }, { value: 'require', title: 'Required', text: 'No certificate, no connection.' }]} />
                        {draft.tls.clientAuth ? <TextArea label="Certificate authority that signs the clients (PEM)" name="tls.clientAuth.caPem" mono rows={5} value={draft.tls.clientAuth.caPem} onChange={(v) => patch({ tls: { ...draft.tls, clientAuth: { ...draft.tls.clientAuth!, caPem: v } } })} /> : null}
                      </FormSection>
                    </>
                  ) : null}
                </>
              ) : null}
              {tab === 'security' ? <SecurityForm draft={draft} patch={patch} siteId={site.id} /> : null}
            </fieldset>
            {canWrite ? <SaveBar dirty={dirty} busy={save.isPending} error={save.error} onSave={() => store()} onUndo={() => setDraft(clone(site.data))} /> : null}
        </FormErrors>
      ) : null}
      </div>
      </div>
      <DeleteDialog kind="sites" item={remove ? site : null} noun="website" onClose={() => setRemove(false)} onDeleted={() => navigate('/sites')} query={withFiles ? '?deleteFiles=1' : ''}>
        <div className="space-y-3">
          <p>The website stops answering for {site.data.domains.join(', ')} once you publish. Its certificates stay under Certificates until you delete them there.</p>
          {usesFiles || site.data.deploy ? <Toggle label="Also delete its files and versions" hint="They cannot be brought back. The website's folder is removed with every version in it when you publish the deletion. Off: the folder stays." checked={withFiles} onChange={setWithFiles} /> : null}
        </div>
      </DeleteDialog>
    </>
  )
}

function SecurityForm({ draft, patch, siteId }: { draft: Site; patch: (p: Partial<Site>) => void; siteId: string }) {
  const look = useLookups()
  return (
    <>
      <FormSection title="Protection" icon={ShieldCheck} tone="red" description={<>Profiles bundle the firewall, custom rules, rate limits, bot and country rules. Edit them under <Link className="text-primary-ink hover:underline" to="/security/policies">Security profiles</Link>.</>}>
        <ProfilePicker value={draft.profileId} onChange={(v) => patch({ profileId: v })} />
        {draft.type === 'signin' ? null : <SelectField label="Sign-in protection" name="accessPolicyId" hint="Asks for a password before anything of this website is shown." value={draft.accessPolicyId} onChange={(v) => patch({ accessPolicyId: v })} options={look.policyOptions('None: open to everyone')} />}
      </FormSection>
      {draft.type === 'signin' ? null : <>
      <FormSection title="Custom rules" icon={ListFilter} tone="blue" description="Rules for this website only. They are checked before the custom rules of its security profile, and apply even without a profile.">
        <CustomRules value={draft.customRules} onChange={(customRules) => patch({ customRules })} hitKey={`site:${siteId}`} intro="" />
      </FormSection>
      <FormSection title="Response headers" icon={CodeXml} tone="slate" description="Added to every answer of this website. Security headers are set by the profile.">
        <KeyValueField label="Headers" keyLabel="Header" value={draft.responseHeaders} onChange={(v) => patch({ responseHeaders: v })} />
      </FormSection>
      </>}
    </>
  )
}

const targetIcons: Partial<Record<Route['action']['type'], LucideIcon>> = { static: FolderOpen, fastcgi: CodeXml, redirect: CornerUpRight }

function Overview({ site, go }: { site: Res<Site>; go: (tab: Tab) => void }) {
  const look = useLookups()
  const q = useQuery({ queryKey: ['insights', 'overview', '24h', site.id], queryFn: () => get<{ step: number; total: Summary; series: any[] }>(`/insights/overview?range=24h&site=${site.id}`), refetchInterval: 30000 })
  const d = site.data
  const signin = d.type === 'signin'
  const last = d.routes[d.routes.length - 1]
  const answers = d.routes.length === 1 ? describeRoute(last, look.poolName).replace(/^(Proxy to|Files from) /, '').replace(/^./, (c) => c.toUpperCase()) : `${d.routes.length} routes`
  const https = d.tls.enabled ? ({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[d.certMode] ?? 'On' : ''
  const policy = d.accessPolicyId ? (look.policies.find((p) => p.id === d.accessPolicyId)?.name ?? d.accessPolicyId) : ''
  return (
    <div className="space-y-5">
      <RequestPath stops={siteStops({ domains: d.domains, https, profile: d.profileId ? look.profileName(d.profileId) : '', signIn: signin ? 'Happens here' : policy, target: answers, targetIcon: d.routes.length > 1 ? Waypoints : last ? targetIcons[last.action.type] : undefined, go: (p) => go(p === 'address' ? 'settings' : p === 'target' ? (signin ? 'overview' : 'routes') : p) })} />
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Metric label="Requests" icon={BarChart3} value={q.data ? fmtNum(q.data.total.requests) : '—'} />
        <Metric label="Data sent" icon={Send} value={q.data ? fmtBytes(q.data.total.bytesOut) : '—'} />
        <Metric label="Server errors" icon={ServerCrash} value={q.data ? fmtPct(q.data.total.errorRate) : '—'} tone={q.data && q.data.total.errorRate > 5 ? 'bad' : undefined} />
        <Metric label="Slow responses (95%)" icon={Timer} value={q.data ? fmtMs(q.data.total.p95Ms) : '—'} />
      </div>
      <Card title="Traffic, last 24 hours" icon={BarChart3}>
        <Load q={q}>{(o) => (o.total.requests === 0 ? <p className="py-10 text-center text-muted">No requests yet. A website only gets traffic once it is published and its domain points here.</p> : <TrafficChart series={o.series} step={o.step} />)}</Load>
      </Card>
      {d.notes ? <Card title="Notes" icon={FileText}><p className="whitespace-pre-wrap text-muted">{d.notes}</p></Card> : null}
    </div>
  )
}

const routeLook: Record<string, [LucideIcon, string, string]> = {
  proxy: [AppWindow, 'purple', 'Reverse proxy'], static: [FolderOpen, 'teal', 'Files'], fastcgi: [CodeXml, 'indigo', 'PHP'],
  redirect: [CornerUpRight, 'amber', 'Redirect'], fixed: [FileText, 'slate', 'Fixed answer'], console: [Settings2, 'blue', 'Wabby console'], signin: [UserRoundCheck, 'indigo', 'Sign-in page'],
}

function Routes({ site }: { site: Res<Site> }) {
  const { canWrite } = useAuth()
  const look = useLookups()
  const toast = useToast()
  const save = useSave<Site>('sites')
  const [edit, setEdit] = useState<{ index: number; route: Route } | null>(null)
  const routes = site.data.routes
  const put = (next: Route[], msg: string, done?: () => void) => save.mutate({ id: site.id, version: site.version, data: { ...site.data, routes: next } }, { onSuccess: () => (toast(msg), done?.()) })
  return (
    <section>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="display text-[18px] font-semibold">Routes</h2>
          <p className="w-hint">Which part of the website answers where. The most specific path wins.</p>
        </div>
        {canWrite ? <Button icon={Plus} onClick={() => (save.reset(), setEdit({ index: -1, route: blankRoute(site.data.type === 'static' ? 'static' : 'proxy') }))}>Add route</Button> : null}
      </div>
      {routes.length === 0 ? <Card><EmptyState icon={GitBranch} title="No routes">Without a route the website answers every request with “not found”.</EmptyState></Card> : (
        <ul className="w-rows overflow-hidden rounded-card border border-line bg-surface shadow-card">
          {routes.map((r, i) => {
            const [Icon, tone] = routeLook[r.action.type] ?? routeLook.fixed
            const own = [r.name, r.match.methods?.length ? `Only ${r.match.methods.join(', ')}` : '', r.profileId ? `Profile ${look.profileName(r.profileId)}` : '', r.accessPolicyId === 'none' ? 'No sign-in' : r.accessPolicyId ? 'Own sign-in' : ''].filter(Boolean).join(' · ')
            return (
              <li key={i}>
                <span className="grid size-10 shrink-0 place-items-center rounded-[11px] w-gloss" style={gloss(tone)} aria-hidden><Icon size={18} /></span>
                <div className="min-w-0 flex-1 sm:flex sm:items-center sm:gap-6">
                  <div className="min-w-0 sm:w-2/5">
                    <div className="truncate text-[15px] font-semibold">{r.match.path}</div>
                    <div className="w-hint">{{ prefix: 'This path and below', exact: 'Exactly this path', regex: 'Regular expression' }[r.match.pathType]}</div>
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium">{describeRoute(r, look.poolName)}</div>
                    {own ? <div className="w-hint truncate">{own}</div> : null}
                  </div>
                </div>
                {canWrite ? <span className="inline-flex"><IconButton icon={Pencil} label="Edit route" onClick={() => (save.reset(), setEdit({ index: i, route: clone(r) }))} /><IconButton icon={Trash2} label="Delete route" onClick={() => put(routes.filter((_, j) => j !== i), 'Route removed from the draft.')} /></span> : null}
              </li>
            )
          })}
        </ul>
      )}
      {save.error && !edit ? <div className="p-3"><SaveError error={save.error} /></div> : null}
      <Dialog
        open={!!edit}
        onClose={() => setEdit(null)}
        drawer
        icon={Waypoints}
        width={720}
        title={edit?.index === -1 ? 'Add route' : 'Edit route'}
        footer={<><Button onClick={() => setEdit(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} onClick={() => edit && put(edit.index === -1 ? [...routes, edit.route] : routes.map((r, j) => (j === edit.index ? edit.route : r)), 'Saved to the draft. Publish to make it live.', () => setEdit(null))}>Save</Button></>}
      >
        {edit ? (
          <FormErrors error={save.error}>
            <div className="space-y-4">
              <RouteFields value={edit.route} index={edit.index === -1 ? routes.length : edit.index} onChange={(r) => setEdit({ ...edit, route: r })} />
              <SaveError error={save.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
    </section>
  )
}

function SiteLogs({ siteId }: { siteId: string }) {
  const q = useQuery({ queryKey: ['logs', 'site', siteId], queryFn: () => get<{ entries: LogEntry[] }>(`/logs?limit=50&site=${siteId}`), refetchInterval: 5000 })
  return (
    <Card pad={false} title="Latest requests" icon={ScrollText} actions={<Link to={`/logs?site=${siteId}`} className="text-[13px] text-primary-ink hover:underline">Open in Access logs</Link>}>
      <Load q={q}>
        {(d) => (
          <DataTable
            rows={d.entries}
            rowKey={(e) => e.seq}
            pageSize={50}
            empty={<p className="p-8 text-center text-muted">No recent requests for this website.</p>}
            columns={[
              { key: 't', header: 'Time', cell: (e) => <span className="whitespace-nowrap text-muted tnum">{fmtTime(e.time)}</span>, hideBelow: 'md' },
              { key: 's', header: 'Status', cell: (e) => <StatusCell e={e} />, width: '120px' },
              { key: 'm', header: 'Request', cell: (e) => <div className="max-w-[46vw] min-w-0 xl:max-w-[34vw]"><RequestText method={e.method} host="" path={e.path} /><div className="mt-1 flex items-center gap-2 text-[12.5px] text-muted @min-[620px]/list:hidden"><Flag code={e.country} size={16} />{e.clientIp}</div></div> },
              { key: 'ip', header: 'Client', cell: (e) => <span className="font-data inline-flex items-center gap-2.5" title={e.country ? `${countryName(e.country)} (by IP address)` : undefined}><Flag code={e.country} size={20} />{e.clientIp}</span>, hideBelow: 'md' },
              { key: 'd', header: 'Took', align: 'right', cell: (e) => fmtMs(e.durationMs), hideBelow: 'md' },
            ]}
          />
        )}
      </Load>
    </Card>
  )
}
