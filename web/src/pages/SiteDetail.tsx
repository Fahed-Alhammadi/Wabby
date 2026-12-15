import { useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { BarChart3, Eraser, ExternalLink, GitBranch, Info, Pencil, Plus, Power, Save, ScrollText, Send, ServerCrash, Timer, Trash2, Waypoints } from 'lucide-react'
import { get, post } from '../api'
import type { Job, LogEntry, Res, Route, Site, Summary } from '../api'
import { TrafficChart } from '../charts'
import { useAuth, useOne, useSave } from '../data'
import { clone, siteAddress, fmtBytes, fmtMs, fmtNum, fmtPct, fmtTime } from '../lib'
import { CertFields } from '../certs'
import { FileManager, JobDialog, Releases, RouteFields, SiteErrorPageFields, TLSFields, blankRoute, describeRoute, useLookups } from '../parts'
import {
  Button, Card, Choice, Code, CopyButton, DataTable, DefList, Dialog, EmptyState, FormErrors, FormSection, IconButton, KeyValueField, ListField, Load,
  Metric, Notice, PageHeader, RowMenu, Segmented, SaveError, SecretField, SelectField, Tabs, TextArea, TextField, Toggle, errText, useToast,
} from '../ui'
import { Status } from '../status'
import { DeleteDialog } from '../parts'
import { StatusCell } from './Logs'

type Tab = 'overview' | 'settings' | 'routes' | 'https' | 'security' | 'files' | 'releases' | 'deploy' | 'logs'

export default function SiteDetail() {
  const { id } = useParams()
  const q = useOne<Site>('sites', id)
  return <Load q={q} rows={8}>{(site) => <Inner key={site.id + ':' + site.version} site={site} />}</Load>
}

function Inner({ site }: { site: Res<Site> }) {
  const { canWrite } = useAuth()
  const navigate = useNavigate()
  const loc = useLocation()
  const toast = useToast()
  const save = useSave<Site>('sites')
  const hash = loc.hash.slice(1) as Tab
  const tab: Tab = ['overview','settings','routes','https','security','files','releases','deploy','logs'].includes(hash) ? hash : 'overview'
  const setTab = (next: Tab) => navigate({ hash: next }, { replace: true })
  const [draft, setDraft] = useState<Site>(() => clone(site.data))
  const about = useQuery({ queryKey: ['about'], queryFn: () => get<{ publicHttpPort?: number; publicHttpsPort?: number }>('/system/about'), staleTime: Infinity })
  const [remove, setRemove] = useState(false)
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
  const shown: Tab = !usesFiles && (tab === 'files' || tab === 'releases' || tab === 'deploy') ? 'overview' : tab
  const groups: { id: Tab; label: string; children: {value: Tab; label: string}[] }[] = [
    {id: 'overview', label: 'Overview', children: []},
    {id: 'settings', label: 'Configuration', children: [{value: 'settings', label: 'Domains & settings'}, {value: 'routes', label: 'Routes (' + site.data.routes.length + ')'}]},
    {id: 'https', label: 'Security', children: [{value: 'https', label: 'HTTPS'}, {value: 'security', label: 'Access & protection'}]},
    {id: 'files', label: 'Deployment', children: [{value: 'files', label: 'Files'}, {value: 'releases', label: 'Releases'}, {value: 'deploy', label: 'Git deploy'}]},
    {id: 'logs', label: 'Logs', children: []},
  ]
  const active = groups.find(g => g.id === shown || g.children.some(c => c.value === shown))!
  return (
    <>
      <PageHeader
        title={<span className="flex flex-wrap items-center gap-3">{site.name}<span className="text-[13px] font-normal"><Status of={site.data.enabled && site.data.maintenance?.enabled ? 'maintenance' : site.data.enabled ? 'enabled' : 'disabled'} /></span></span>}
        crumbs={[{ label: 'Websites', to: '/sites' }, { label: site.name }]}
        description={<span className="font-mono text-[13px]">{site.data.domains.join(', ')}</span>}
        actions={
          <>
            <a href={siteAddress(site.data.domains[0] ?? '', site.data.tls.enabled, about.data)} target="_blank" rel="noreferrer" className="inline-flex h-9 items-center gap-2 rounded-input border border-line bg-surface px-3.5 font-medium hover:bg-raised">Open <ExternalLink size={14} aria-hidden /></a>
            {canWrite && <RowMenu label="Website actions" items={[
              {label: site.data.enabled ? 'Disable' : 'Enable', icon: Power, disabled: dirty || save.isPending, onClick: () => store({ ...site.data, enabled: !site.data.enabled }, 'Change saved to the draft.')},
              ...(cached ? [{label: 'Clear cache', icon: Eraser, disabled: clearCache.isPending, onClick: () => clearCache.mutate()}] : []),
              {label: 'Delete website', icon: Trash2, danger: true, onClick: () => setRemove(true)},
            ]} />}
          </>
        }
      />
      {(loc.state as any)?.created ? <div className="mb-4"><Notice tone="ok" title="The website is saved to the draft">Use “Review & publish” at the top to make it live.{site.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed')) ? ' Then upload files under Deployment → Files.' : ''}</Notice></div> : null}
      <Tabs<Tab> value={active.id} onChange={setTab} tabs={groups.filter(g => usesFiles || g.id !== 'files')} />
      {active.children.length > 0 && <div className="mb-5"><Segmented label={active.label} value={shown} onChange={setTab} options={active.children} /></div>}
      {dirty && !formTabs.includes(tab) && <div className="mb-4"><Notice tone="warn">You have unsaved changes. Return to Configuration or Security to save them before changing routes or leaving this website.</Notice></div>}
      {shown === 'overview' ? <Overview site={site} /> : null}
      {shown === 'routes' ? <Routes site={site} /> : null}
      {shown === 'files' ? <Card pad={false}><FileManager siteId={site.id} /></Card> : null}
      {shown === 'releases' ? <Card pad={false}><Releases siteId={site.id} /></Card> : null}
      {shown === 'deploy' ? <Deploy site={site} /> : null}
      {tab === 'logs' ? <SiteLogs siteId={site.id} /> : null}
      {formTabs.includes(tab) ? (
        <FormErrors error={save.error}>
          <Card>
            <fieldset disabled={!canWrite} className="min-w-0">
              {tab === 'settings' ? (
                <>
                  <FormSection title="Name and domains" description="The website answers for exactly these names.">
                    <TextField label="Name" name="name" value={draft.name} onChange={(v) => patch({ name: v })} />
                    <ListField label="Domains" name="domains" value={draft.domains} onChange={(v) => patch({ domains: v })} hint="One per line. *.example.com covers every subdomain." />
                  </FormSection>
                  <FormSection title="Behaviour">
                    <Toggle label="Record requests in the access log" checked={draft.accessLog} onChange={(v) => patch({ accessLog: v })} />
                    <Toggle label="Allow encoded slashes (%2F) in paths" hint="Off by default: some apps treat them as a path separator, which attackers use to slip past rules." checked={draft.allowEncodedSlashes} onChange={(v) => patch({ allowEncodedSlashes: v })} />
                    <TextArea label="Notes" hint="Only for you and your team." value={draft.notes} onChange={(v) => patch({ notes: v })} rows={3} />
                  </FormSection>
                  <FormSection title="Maintenance" description="Close the website for visitors while you work on it. They see a “back soon” page; search engines are told to come back later.">
                    <Toggle label="Maintenance mode" checked={!!draft.maintenance?.enabled} onChange={(v) => patch({ maintenance: { ...(draft.maintenance ?? {}), enabled: v } })} />
                    {draft.maintenance?.enabled ? (
                      <>
                        <TextField label="Message" name="maintenance.message" value={draft.maintenance.message ?? ''} onChange={(v) => patch({ maintenance: { ...draft.maintenance!, message: v } })} placeholder="We are working on this site. It will be back soon." />
                        <ListField label="Addresses that still get in" name="maintenance.allowCidrs" hint="One address or network per line, for example your own. Everyone else sees the page." value={draft.maintenance.allowCidrs} onChange={(v) => patch({ maintenance: { ...draft.maintenance!, allowCidrs: v } })} rows={2} placeholder="203.0.113.10" />
                      </>
                    ) : null}
                  </FormSection>
                  <FormSection title="When something goes wrong" description="What browsers see when Wabby itself answers with an error: the app behind this website is down (502, 503, 504), nothing is served at the address (404) or the request was refused. Programs that call an API always get the short text. The page is part of the configuration, not a file of the website.">
                    <SiteErrorPageFields site={draft} onChange={patch} />
                  </FormSection>
                </>
              ) : null}
              {tab === 'https' ? (
                <>
                  <FormSection title="HTTPS" description="With HTTPS off the website is reachable over plain HTTP only.">
                    <Toggle label="Use HTTPS for this website" checked={draft.tls.enabled} onChange={(v) => patch({ tls: { ...draft.tls, enabled: v } })} />
                    {draft.tls.enabled ? <CertFields certMode={draft.certMode} acmeChallenge={draft.acmeChallenge} dnsProviderId={draft.dnsProviderId} keyType={draft.keyType} domains={draft.domains} onChange={(p) => patch(p as Partial<Site>)} /> : null}
                    {draft.tls.enabled ? <p className="text-[13px] text-muted">The certificate itself and its state are listed under <Link className="text-primary-ink hover:underline" to="/certificates">Certificates</Link>.</p> : null}
                  </FormSection>
                  {draft.tls.enabled ? (
                    <>
                      <FormSection title="Connection rules"><TLSFields site={draft} onChange={patch} /></FormSection>
                      <FormSection title="Client certificates" description="Only visitors that present a certificate signed by your own authority get in (mutual TLS).">
                        <Choice label="Client certificate" value={(draft.tls.clientAuth?.mode as 'require' | 'optional') ?? 'off'} onChange={(v: string) => patch({ tls: { ...draft.tls, clientAuth: v === 'off' ? null : { mode: v, caPem: draft.tls.clientAuth?.caPem ?? '' } } })} columns={3}
                          options={[{ value: 'off' as any, title: 'Not asked for' }, { value: 'optional', title: 'Optional', text: 'Checked when presented.' }, { value: 'require', title: 'Required', text: 'No certificate, no connection.' }]} />
                        {draft.tls.clientAuth ? <TextArea label="Certificate authority that signs the clients (PEM)" name="tls.clientAuth.caPem" mono rows={5} value={draft.tls.clientAuth.caPem} onChange={(v) => patch({ tls: { ...draft.tls, clientAuth: { ...draft.tls.clientAuth!, caPem: v } } })} /> : null}
                      </FormSection>
                    </>
                  ) : null}
                </>
              ) : null}
              {tab === 'security' ? <SecurityForm draft={draft} patch={patch} /> : null}
            </fieldset>
            {canWrite ? (
              <div className="mt-5 flex items-center gap-3 border-t border-line pt-4">
                <Button variant="primary" icon={Save} busy={save.isPending} disabled={!dirty} onClick={() => store()}>Save to draft</Button>
                {dirty ? <Button onClick={() => setDraft(clone(site.data))}>Undo changes</Button> : <span className="text-[13px] text-muted">No unsaved changes.</span>}
              </div>
            ) : null}
            <div className="mt-3"><SaveError error={save.error} /></div>
          </Card>
        </FormErrors>
      ) : null}
      <DeleteDialog kind="sites" item={remove ? site : null} noun="website" onClose={() => setRemove(false)} onDeleted={() => navigate('/sites')}>
        The website stops answering for {site.data.domains.join(', ')} once you publish. Its files are kept; delete them from the Websites list if you want them gone too.
      </DeleteDialog>
    </>
  )
}

function SecurityForm({ draft, patch }: { draft: Site; patch: (p: Partial<Site>) => void }) {
  const look = useLookups()
  return (
    <>
      <FormSection title="Protection" description={<>Profiles bundle the firewall, rate limits, bot and country rules. Edit them under <Link className="text-primary-ink hover:underline" to="/security/policies">Security profiles</Link>.</>}>
        <SelectField label="Security profile" name="profileId" value={draft.profileId} onChange={(v) => patch({ profileId: v })} options={look.profileOptions('None')} />
        <SelectField label="Sign-in protection" name="accessPolicyId" hint="Asks for a password before anything of this website is shown." value={draft.accessPolicyId} onChange={(v) => patch({ accessPolicyId: v })} options={look.policyOptions('None: open to everyone')} />
      </FormSection>
      <FormSection title="Response headers" description="Added to every answer of this website. Security headers are set by the profile.">
        <KeyValueField label="Headers" keyLabel="Header" value={draft.responseHeaders} onChange={(v) => patch({ responseHeaders: v })} />
      </FormSection>
    </>
  )
}

function Overview({ site }: { site: Res<Site> }) {
  const look = useLookups()
  const q = useQuery({ queryKey: ['insights', 'overview', '24h', site.id], queryFn: () => get<{ step: number; total: Summary; series: any[] }>(`/insights/overview?range=24h&site=${site.id}`), refetchInterval: 30000 })
  const d = site.data
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="Requests (24 h)" icon={BarChart3} value={q.data ? fmtNum(q.data.total.requests) : '—'} />
        <Metric label="Data sent (24 h)" icon={Send} value={q.data ? fmtBytes(q.data.total.bytesOut) : '—'} />
        <Metric label="Server errors" icon={ServerCrash} value={q.data ? fmtPct(q.data.total.errorRate) : '—'} tone={q.data && q.data.total.errorRate > 5 ? 'bad' : undefined} />
        <Metric label="Slow responses (95%)" icon={Timer} value={q.data ? fmtMs(q.data.total.p95Ms) : '—'} />
      </div>
      <div className="grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Traffic, last 24 hours" icon={BarChart3}>
          <Load q={q}>{(o) => (o.total.requests === 0 ? <p className="py-10 text-center text-muted">No requests yet. A website only gets traffic once it is published and its domain points here.</p> : <TrafficChart series={o.series} step={o.step} />)}</Load>
        </Card>
        <Card title="Summary" icon={Info}>
          <DefList
            items={[
              ['Domains', <span className="font-mono text-[13px]">{d.domains.join(', ')}</span>],
              ['Routes', <ul className="space-y-0.5">{d.routes.map((r, i) => <li key={i}><Code>{r.match.path}</Code> {describeRoute(r, look.poolName)}</li>)}</ul>],
              ['HTTPS', d.tls.enabled ? `${({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[d.certMode]}${d.tls.redirectHttp ? ', HTTP redirected' : ''}` : 'Off'],
              ['Security profile', d.profileId ? look.profileName(d.profileId) : 'None'],
              ['Sign-in protection', d.accessPolicyId ? (look.policies.find((p) => p.id === d.accessPolicyId)?.name ?? d.accessPolicyId) : 'None'],
              ...(d.notes ? ([['Notes', d.notes]] as [string, string][]) : []),
            ]}
          />
        </Card>
      </div>
    </div>
  )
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
    <Card pad={false} title="Routes" icon={Waypoints} actions={canWrite ? <Button small icon={Plus} onClick={() => (save.reset(), setEdit({ index: -1, route: blankRoute(site.data.type === 'static' ? 'static' : 'proxy') }))}>Add route</Button> : undefined}>
      <p className="border-b border-line px-4 py-2.5 text-[13px] text-muted">The most specific route wins: an exact path first, then a regular expression, then the longest matching prefix.</p>
      <DataTable
        rows={routes.map((r, i) => ({ r, i }))}
        rowKey={(x) => x.i}
        empty={<EmptyState icon={GitBranch} title="No routes">Without a route the website answers every request with “not found”.</EmptyState>}
        columns={[
          { key: 'path', header: 'Path', cell: ({ r }) => <span><Code>{r.match.path}</Code> <span className="text-[12px] text-muted">{{ prefix: 'and below', exact: 'exactly', regex: 'pattern' }[r.match.pathType]}</span>{r.match.methods?.length ? <span className="ml-1 text-[12px] text-muted">{r.match.methods.join(' ')}</span> : null}</span> },
          { key: 'does', header: 'What happens', cell: ({ r }) => describeRoute(r, look.poolName) },
          { key: 'label', header: 'Label', cell: ({ r }) => r.name || <span className="text-muted">—</span>, hideBelow: 'lg' },
          { key: 'sec', header: 'Profile', cell: ({ r }) => (r.profileId ? look.profileName(r.profileId) : <span className="text-muted">Website's</span>), hideBelow: 'lg' },
          { key: 'act', header: '', align: 'right', cell: ({ r, i }) => canWrite ? <span className="inline-flex"><IconButton icon={Pencil} label="Edit route" onClick={() => (save.reset(), setEdit({ index: i, route: clone(r) }))} /><IconButton icon={Trash2} label="Delete route" onClick={() => put(routes.filter((_, j) => j !== i), 'Route removed from the draft.')} /></span> : null },
        ]}
      />
      {save.error && !edit ? <div className="p-3"><SaveError error={save.error} /></div> : null}
      <Dialog
        open={!!edit}
        onClose={() => setEdit(null)}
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
    </Card>
  )
}

function Deploy({ site }: { site: Res<Site> }) {
  const { canFiles } = useAuth()
  const toast = useToast()
  const qc = useQueryClient()
  const save = useSave<Site>('sites')
  const [d, setD] = useState(() => site.data.deploy ?? { repo: '', branch: 'main', subdir: '', token: '', webhookSecret: '', autoActivate: true })
  const [job, setJob] = useState<string | null>(null)
  const info = useQuery({ queryKey: ['deploy', site.id, site.version], queryFn: () => get<{ configured: boolean; webhookPath?: string; webhookSecret?: string; gitAvailable?: boolean }>(`/sites/${site.id}/deploy`), enabled: canFiles })
  const run = useMutation({ mutationFn: () => post<Job>(`/sites/${site.id}/deploy`), onSuccess: (j) => setJob(j.id), onError: (e) => toast(errText(e), 'bad') })
  if (!canFiles) return <Card><Notice tone="warn">Your account may not manage files, so Git deploys are not available to you.</Notice></Card>
  const hook = info.data?.webhookPath ? window.location.origin + info.data.webhookPath : ''
  return (
    <FormErrors error={save.error}>
      <Card>
        <FormSection title="Repository" description={<>Wabby fetches the repository and turns its files into a new release. It copies files that are ready to serve; it does not run a build. Does the site need one? See <Link className="text-primary-ink hover:underline" to="/deployments#ci">Built by CI</Link>.</>}>
          <TextField label="Repository address" name="deploy.repo" value={d.repo} onChange={(v) => setD({ ...d, repo: v })} placeholder="https://github.com/you/site.git" mono />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField label="Branch" name="deploy.branch" value={d.branch} onChange={(v) => setD({ ...d, branch: v })} mono />
            <TextField label="Folder in the repository" hint="For example dist or public. Empty means the top." value={d.subdir} onChange={(v) => setD({ ...d, subdir: v })} mono />
          </div>
          <SecretField label="Access token (private repositories)" isSet={site.data.deploy?.tokenSet} value={d.token} onChange={(v) => setD({ ...d, token: v })} />
          <Toggle label="Make each new release live at once" hint="Off: releases wait under Releases until you activate them." checked={d.autoActivate} onChange={(v) => setD({ ...d, autoActivate: v })} />
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" icon={Save} busy={save.isPending} onClick={() => save.mutate({ id: site.id, version: site.version, data: { ...site.data, deploy: d.repo.trim() ? { ...d, webhookSecret: '' } : null } }, { onSuccess: () => (toast('Git settings saved.'), qc.invalidateQueries({ queryKey: ['deploy'] })) })}>Save</Button>
            {info.data?.configured ? <Button icon={GitBranch} busy={run.isPending} onClick={() => run.mutate()}>Deploy now</Button> : null}
          </div>
          <SaveError error={save.error} />
          {info.data?.configured && info.data.gitAvailable === false ? <Notice tone="warn" title="Git is not installed where the console runs">The official image includes it. Without Git, deploys cannot run.</Notice> : null}
        </FormSection>
        {info.data?.configured ? (
          <FormSection title="Deploy on push" description="Add this as a webhook in GitHub, GitLab, Gitea or Forgejo, for push events, with content type JSON.">
            <DefList items={[['Address', <span className="flex flex-wrap items-center gap-2"><Code>{hook}</Code><CopyButton text={hook} /></span>], ['Secret', <span className="flex flex-wrap items-center gap-2"><Code>{info.data.webhookSecret}</Code><CopyButton text={info.data.webhookSecret ?? ''} /></span>]]} />
            <p className="text-[13px] text-muted">The repository service must be able to reach the console at this address. Requests without the right signature are refused.</p>
          </FormSection>
        ) : null}
      </Card>
      <JobDialog id={job} title="Deploy" onClose={() => (setJob(null), qc.invalidateQueries({ queryKey: ['releases'] }))} />
    </FormErrors>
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
              { key: 't', header: 'Time', cell: (e) => fmtTime(e.time), width: '100px' },
              { key: 's', header: 'Status', cell: (e) => <StatusCell e={e} />, width: '120px' },
              { key: 'm', header: 'Request', cell: (e) => <span className="font-mono text-[13px]">{e.method} {e.path}</span> },
              { key: 'ip', header: 'Client', cell: (e) => <span className="font-mono text-[13px]">{e.clientIp}</span>, hideBelow: 'md' },
              { key: 'd', header: 'Took', align: 'right', cell: (e) => fmtMs(e.durationMs), hideBelow: 'md' },
            ]}
          />
        )}
      </Load>
    </Card>
  )
}
