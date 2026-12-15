import { useEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { FolderOpen } from 'lucide-react'
import type { Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { FileManager, Releases } from '../parts'
import { Card, EmptyState, LinkButton, Load, PageHeader, Select, Tabs } from '../ui'

export default function Files() {
  const sites = useList<Site>('sites')
  const [params, setParams] = useSearchParams()
  const { canWrite } = useAuth()
  const tab = params.get('tab') === 'releases' ? 'releases' : 'files'
  const setTab = (value: string) => setParams({site: siteId, tab: value})
  const siteId = params.get('site') ?? ''
  // Only websites that serve files have a folder. A website that only passes requests to an app has none.
  const servesFiles = (s: Res<Site>) => s.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed'))
  const withFiles = (sites.data ?? []).filter((s) => servesFiles(s) || !!s.data.deploy)
  const site = withFiles.find((s) => s.id === siteId)
  useEffect(() => {
    if (sites.data && !site && withFiles.length) setParams({ site: withFiles[0].id, tab }, { replace: true })
  }, [siteId, sites.data]) // eslint-disable-line
  return (
    <>
      <PageHeader
        title="Files"
        description="The folder Wabby keeps for each website that serves files. Changes here are live at once; a release is a complete copy you can switch to and back from."
        actions={withFiles.length ? <Select label="Website" value={site?.id ?? ''} onChange={(v) => setParams({ site: v, tab })} options={withFiles.map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(", "), keywords: s.data.domains.join(" ") }))} /> : undefined}
      />
      <Load q={sites}>
        {(rows) => withFiles.length === 0 ? (
          <Card><EmptyState icon={FolderOpen} title={rows.length ? 'No website serves files' : 'No websites yet'} action={canWrite && <LinkButton to="/sites/new" variant="primary">New website</LinkButton>}>{rows.length ? 'Your websites pass their requests to an app, so they have no files here. Create a website that serves files, or add a “Serve files” route to one.' : 'Files belong to a website. Create one first.'}</EmptyState></Card>
        ) : site ? (
          <>
            <div className="mb-4 flex flex-wrap items-center gap-4 rounded-card border border-line bg-surface px-5 py-4">
              <FolderOpen size={20} className="text-primary-ink"/>
              <div className="min-w-0 flex-1"><b>{site.name}</b><div className="text-[13px] break-all text-muted">{site.data.domains.join(', ')}</div></div>
              <Link className="font-medium text-primary-ink" to={`/sites/${site.id}#routes`}>Routes</Link>
              <Link className="font-medium text-primary-ink" to={`/sites/${site.id}#deploy`}>Git deploy</Link>
            </div>
            <Tabs value={tab} onChange={setTab} tabs={[{ id: 'files', label: 'Files' }, { id: 'releases', label: 'Releases' }]} />
            {!servesFiles(site) ? (
              <p className="mb-3 text-[13px] text-muted">No route of <Link className="text-primary-ink hover:underline" to={`/sites/${site.id}#routes`}>{site.name}</Link> serves this folder at the moment, so these files are not visible to visitors.</p>
            ) : null}
            <Card key={site.id} pad={false}>{tab === 'files' ? <FileManager siteId={site.id} /> : <Releases siteId={site.id} />}</Card>
          </>
        ) : null}
      </Load>
    </>
  )
}
