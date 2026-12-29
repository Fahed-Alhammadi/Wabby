import { gloss } from '../CategoryIcon'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { AppWindow, BarChart3, CodeXml, FolderOpen, Globe, Pencil, Plus, Power, ScrollText, Settings2, Trash2, UserRoundCheck, Waypoints } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get } from '../api'
import type { DiffEntry, Profile, Res, Site } from '../api'
import { useAuth, useConfigStatus, useList, useSave } from '../data'
import { fmtNum } from '../lib'
import { DeleteDialog } from '../parts'
import { Dropdown } from '../pick'
import { Badge, Card, DataTable, EmptyState, LinkButton, Load, PageHeader, RowMenu, Select, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'
import type { Tone } from '../CategoryIcon'

export const siteTypes: Record<string, string> = { static: 'Files', proxy: 'Reverse proxy', php: 'PHP', mixed: 'Mixed', console: 'Wabby console', signin: 'Sign-in page' }

/** A quiet coloured tile that leads a row. The colour is the kind of thing, never its state. */
export function SoftTile({ icon: Icon, tone, small, title }: { icon: LucideIcon; tone: Tone; small?: boolean; title?: string }) {
  return (
    <span aria-hidden title={title} className={'w-gloss grid shrink-0 place-items-center ' + (small ? 'size-7 rounded-[8px]' : 'size-9 rounded-[10px]')} style={gloss(tone)}>
      <Icon size={small ? 15 : 18} />
    </span>
  )
}

// The same icons and colours as the routes on a website's own page.
const siteLook: Record<string, [LucideIcon, Tone]> = { proxy: [AppWindow, 'purple'], static: [FolderOpen, 'teal'], php: [CodeXml, 'indigo'], mixed: [Waypoints, 'cyan'], console: [Settings2, 'blue'], signin: [UserRoundCheck, 'indigo'] }

export function SiteTile({ type, small }: { type?: string; small?: boolean }) {
  const [icon, tone] = siteLook[type ?? ''] ?? [Globe, 'slate' as Tone]
  return <SoftTile icon={icon} tone={tone} small={small} title={siteTypes[type ?? '']} />
}

/** Domains of a website: the first one, and how many more. */
export function Domains({ of }: { of: string[] }) {
  return <span className="font-data" title={of.join(', ')}>{of[0]}{of.length > 1 ? <span className="text-muted"> +{of.length - 1}</span> : null}</span>
}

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
  const [withFiles, setWithFiles] = useState(true)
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
                {(type || status) && <button className="text-[13px] font-medium text-primary-ink hover:underline" onClick={() => { setType(''); setStatus('') }}>Clear filters</button>}
              </>}
              rowKey={(r) => r.id}
              searchHint="Search name, domain, profile"
              search={(r) => `${r.name} ${r.data.domains.join(' ')} ${profileName(r.data.profileId)}`}
              onRowClick={(r) => navigate(`/sites/${r.id}`)}
              initialSort={{ key: 'name', dir: 1 }}
              empty={type || status ? <p className="p-8 text-center text-muted">No websites match these filters.</p> : <EmptyState icon={Globe} title="No websites yet" action={canWrite ? <LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton> : undefined}>Create one to serve a folder of files or to put an app behind Wabby.</EmptyState>}
              columns={[
                { key: 'name', header: 'Website', sort: (r) => r.name.toLowerCase(), cell: (r) => <div className="flex items-center gap-3"><span className="@max-[420px]/list:hidden"><SiteTile type={r.data.type} /></span><span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1"><Link to={`/sites/${r.id}`} className="font-semibold hover:underline">{r.name}<span className="block text-[13px] font-normal text-muted [overflow-wrap:anywhere] @min-[840px]/list:hidden"><Domains of={r.data.domains} /></span></Link>{drafts.has(r.id) && <Badge tone="warn" icon={false}>Draft</Badge>}</span></div> },
                { key: 'domains', header: 'Domains', sort: (r) => r.data.domains[0] ?? '', cell: (r) => <Domains of={r.data.domains} />, hideBelow: 'lg' },
                { key: 'type', header: 'Kind', cell: (r) => siteTypes[r.data.type] ?? r.data.type, hideBelow: 1210 },
                { key: 'tls', header: 'HTTPS', cell: (r) => (r.data.tls.enabled ? <Status of={({ auto: 'letsEncrypt', internal: 'internalCA', manual: 'ownCert' } as const)[r.data.certMode as 'auto'] ?? 'https'} /> : <Status of="httpOnly" />), hideBelow: 1000 },
                {
                  key: 'profile', header: 'Security profile', sort: (r) => profileName(r.data.profileId).toLowerCase(), hideBelow: 'lg',
                  cell: (r) => canWrite ? (
                    // Changed right here, so several websites can be set in a row and published together.
                    <span onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
                      <Dropdown small label={`Security profile of ${r.name}`} className={r.data.profileId ? 'w-36' : 'w-36 text-warn'} minWidth={220} value={r.data.profileId ?? ''} options={profileOptions} disabled={save.isPending}
                        onChange={(v) => v !== (r.data.profileId ?? '') && save.mutate({ id: r.id, version: r.version, data: { ...r.data, profileId: v } }, { onSuccess: () => toast(`${r.name} gets ${v ? `the profile ${profileName(v)}` : 'no security profile'} when you publish.`), onError: (e) => toast(errText(e), 'bad') })} />
                    </span>
                  ) : (r.data.profileId ? profileName(r.data.profileId) : <Status of="noProfile" title="No firewall, rate limits or bot rules apply to this website" />),
                },
                { key: 'req', header: 'Requests (24 h)', align: 'right', sort: (r) => req.get(r.id) ?? 0, cell: (r) => fmtNum(req.get(r.id) ?? 0), hideBelow: 1120 },
                { key: 'state', header: 'State', sort: (r) => stateOf(r.data), cell: (r) => <Status of={stateOf(r.data) === 'Maintenance' ? 'maintenance' : r.data.enabled ? 'enabled' : 'disabled'} /> },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => canWrite ? (
                    <RowMenu items={[
                      { label: 'Open', icon: Pencil, onClick: () => navigate(`/sites/${r.id}`) },
                      { label: 'Routes', icon: Waypoints, onClick: () => navigate('/sites/' + r.id + '#routes') },
                      { label: 'Insights', icon: BarChart3, onClick: () => navigate('/analytics?site=' + encodeURIComponent(r.id)) },
                      { label: 'Access logs', icon: ScrollText, onClick: () => navigate('/logs?site=' + encodeURIComponent(r.id)) },
                      { label: r.data.enabled ? 'Disable' : 'Enable', icon: Power, onClick: () => save.mutate({ id: r.id, version: r.version, data: { ...r.data, enabled: !r.data.enabled } }, { onSuccess: () => toast(`${r.name} will be ${r.data.enabled ? 'disabled' : 'enabled'} when you publish.`), onError: (e) => toast(errText(e), 'bad') }) },
                      { label: 'Delete', icon: Trash2, danger: true, onClick: () => (setWithFiles(true), setRemove(r)) },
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
          <Toggle label="Also delete its files and versions" hint="They cannot be brought back. The website's folder is removed with every version in it when you publish the deletion. Off: the folder stays." checked={withFiles} onChange={setWithFiles} />
        </div>
      </DeleteDialog>
    </>
  )
}
