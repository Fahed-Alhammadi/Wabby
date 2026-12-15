import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { BarChart3, ScrollText, Waypoints, Globe, Pencil, Plus, Power, Trash2 } from 'lucide-react'
import { get } from '../api'
import type { DiffEntry, Profile, Res, Site } from '../api'
import { useAuth, useConfigStatus, useList, useSave } from '../data'
import { fmtNum } from '../lib'
import { DeleteDialog } from '../parts'
import { Dropdown } from '../pick'
import { Badge, Card, DataTable, EmptyState, LinkButton, Load, PageHeader, RowMenu, Select, Toggle, errText, useToast } from '../ui'

export const siteTypes: Record<string, string> = { static: 'Files', proxy: 'Reverse proxy', php: 'PHP', mixed: 'Mixed' }

export default function Sites() {
  const { canWrite } = useAuth()
  const navigate = useNavigate()
  const toast = useToast()
  const sites = useList<Site>('sites')
  const profiles = useList<Profile>('profiles')
  const pending = useConfigStatus().data?.pending
  const diff = useQuery({ queryKey: ['config', 'diff', 'draft'], queryFn: () => get<DiffEntry[]>('/config/diff?from=active&to=draft'), enabled: canWrite && !!pending })
  const drafts = new Set((pending && canWrite ? diff.data ?? [] : []).filter(d => d.kind === 'site').map(d => d.id))
  const save = useSave<Site>('sites')
  const overview = useQuery({ queryKey: ['insights', 'overview', '24h', ''], queryFn: () => get<{ sites: { id: string; requests: number }[] }>('/insights/overview?range=24h') })
  const [type, setType] = useState('')
  const [status, setStatus] = useState('')
  const stateOf = (site: Site) => !site.enabled ? 'Disabled' : site.maintenance?.enabled ? 'Maintenance' : 'Enabled'
  const [remove, setRemove] = useState<Res<Site> | null>(null)
  const [withFiles, setWithFiles] = useState(false)
  const req = new Map(overview.data?.sites.map((s) => [s.id, s.requests]))
  const profileName = (id: string | undefined) => (id ? (profiles.data?.find((p) => p.id === id)?.name ?? id) : '')
  const profileOptions = [{ value: '', label: 'None', hint: 'No firewall, rate limits or bot rules' }, ...(profiles.data ?? []).map((p) => ({ value: p.id, label: p.name }))]
  return (
    <>
      <PageHeader title="Websites" description="Each website answers for one or more domains. It can serve files, pass requests to an app, or both." actions={canWrite ? <LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton> : undefined} />
      <Card pad={false}>
        <Load q={sites}>
          {(rows) => (
            <DataTable<Res<Site>>
              rows={rows.filter(r => (!type || r.data.type === type) && (!status || stateOf(r.data) === status))}
              toolbar={rows.length > 0 && <>
                <Select label="Website type" small value={type} onChange={setType} options={[{value:'',label:'All types'}, ...Object.entries(siteTypes).map(([value,label]) => ({value,label}))]}/>
                <Select label="Website state" small value={status} onChange={setStatus} options={[{value:'',label:'All states'}, ...['Enabled','Disabled','Maintenance'].map(label => ({value:label,label}))]}/>
                {(type || status) && <button className="text-[13px] text-primary-ink" onClick={() => { setType(''); setStatus('') }}>Clear filters</button>}
              </>}
              rowKey={(r) => r.id}
              searchHint="Search websites, domains or profiles"
              search={(r) => `${r.name} ${r.data.domains.join(' ')} ${profileName(r.data.profileId)}`}
              onRowClick={(r) => navigate(`/sites/${r.id}`)}
              initialSort={{ key: 'name', dir: 1 }}
              empty={type || status ? <p className="p-8 text-center text-muted">No websites match these filters.</p> : <EmptyState icon={Globe} title="No websites yet" action={canWrite ? <LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton> : undefined}>Create one to serve a folder of files or to put an app behind Wabby.</EmptyState>}
              columns={[
                { key: 'name', header: 'Website', sort: (r) => r.name.toLowerCase(), cell: (r) => <div className="flex flex-wrap items-center gap-2"><Link to={`/sites/${r.id}`} className="font-medium hover:underline">{r.name}</Link>{drafts.has(r.id) && <Badge tone="warn" icon={false}>Draft</Badge>}</div> },
                { key: 'domains', header: 'Domains', sort: (r) => r.data.domains[0] ?? '', cell: (r) => <span className="font-mono text-[13px]">{r.data.domains[0]}{r.data.domains.length > 1 ? <span className="text-muted"> +{r.data.domains.length - 1}</span> : null}</span> },
                { key: 'type', header: 'Kind', cell: (r) => siteTypes[r.data.type] ?? r.data.type, hideBelow: 'md' },
                { key: 'tls', header: 'HTTPS', cell: (r) => (r.data.tls.enabled ? <Badge tone="ok">{({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[r.data.certMode] ?? 'On'}</Badge> : <Badge tone="muted">HTTP only</Badge>), hideBelow: 'md' },
                {
                  key: 'profile', header: 'Security profile', sort: (r) => profileName(r.data.profileId).toLowerCase(), hideBelow: 'md',
                  cell: (r) => canWrite ? (
                    // Changed right here, so several websites can be set in a row and published together.
                    <span onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
                      <Dropdown small label={`Security profile of ${r.name}`} className={r.data.profileId ? 'w-36' : 'w-36 text-warn'} minWidth={220} value={r.data.profileId ?? ''} options={profileOptions} disabled={save.isPending}
                        onChange={(v) => v !== (r.data.profileId ?? '') && save.mutate({ id: r.id, version: r.version, data: { ...r.data, profileId: v } }, { onSuccess: () => toast(`${r.name} gets ${v ? `the profile ${profileName(v)}` : 'no security profile'} when you publish.`), onError: (e) => toast(errText(e), 'bad') })} />
                    </span>
                  ) : (r.data.profileId ? profileName(r.data.profileId) : <Badge tone="warn" title="No firewall, rate limits or bot rules apply to this website">None</Badge>),
                },
                { key: 'req', header: 'Requests (24 h)', align: 'right', sort: (r) => req.get(r.id) ?? 0, cell: (r) => fmtNum(req.get(r.id) ?? 0), hideBelow: 'lg' },
                { key: 'state', header: 'State', sort: (r) => stateOf(r.data), cell: (r) => (stateOf(r.data) === 'Maintenance' ? <Badge tone="warn">Maintenance</Badge> : r.data.enabled ? <Badge tone="ok">Enabled</Badge> : <Badge tone="muted">Disabled</Badge>) },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => canWrite ? (
                    <RowMenu items={[
                      { label: 'Open', icon: Pencil, onClick: () => navigate(`/sites/${r.id}`) },
                      { label: 'Routes', icon: Waypoints, onClick: () => navigate('/sites/' + r.id + '#routes') },
                      { label: 'Insights', icon: BarChart3, onClick: () => navigate('/analytics?site=' + encodeURIComponent(r.id)) },
                      { label: 'Access logs', icon: ScrollText, onClick: () => navigate('/logs?site=' + encodeURIComponent(r.id)) },
                      { label: r.data.enabled ? 'Disable' : 'Enable', icon: Power, onClick: () => save.mutate({ id: r.id, version: r.version, data: { ...r.data, enabled: !r.data.enabled } }, { onSuccess: () => toast(`${r.name} will be ${r.data.enabled ? 'disabled' : 'enabled'} when you publish.`), onError: (e) => toast(errText(e), 'bad') }) },
                      { label: 'Delete', icon: Trash2, danger: true, onClick: () => (setWithFiles(false), setRemove(r)) },
                    ]} />
                  ) : null,
                },
              ]}
            />
          )}
        </Load>
      </Card>
      <DeleteDialog kind="sites" item={remove} noun="website" onClose={() => setRemove(null)} query={withFiles ? '?deleteFiles=1' : ''}>
        <div className="space-y-3">
          <p>The website stops answering for {remove?.data.domains.join(', ')} once you publish. Its certificates stay under Certificates until you delete them there.</p>
          <Toggle label="Also delete the site's files and releases" hint="Files in the folder Wabby keeps for this site are removed at once and cannot be brought back." checked={withFiles} onChange={setWithFiles} />
        </div>
      </DeleteDialog>
    </>
  )
}
