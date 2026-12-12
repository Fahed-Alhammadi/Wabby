import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { FolderOpen } from 'lucide-react'
import type { Site } from '../api'
import { useList } from '../data'
import { FileManager, Releases } from '../parts'
import { Card, EmptyState, LinkButton, Load, PageHeader, Select, Tabs } from '../ui'

export default function Files() {
  const sites = useList<Site>('sites')
  const [params, setParams] = useSearchParams()
  const [tab, setTab] = useState<'files' | 'releases'>('files')
  const siteId = params.get('site') ?? ''
  useEffect(() => {
    if (!siteId && sites.data?.length) setParams({ site: sites.data[0].id }, { replace: true })
  }, [siteId, sites.data]) // eslint-disable-line
  const site = sites.data?.find((s) => s.id === siteId)
  return (
    <>
      <PageHeader
        title="Files"
        description="The folder Wabby keeps for each website. Changes here are live at once; a release is a complete copy you can switch to and back from."
        actions={sites.data?.length ? <Select label="Website" value={siteId} onChange={(v) => setParams({ site: v })} options={sites.data.map((s) => ({ value: s.id, label: s.name }))} /> : undefined}
      />
      <Load q={sites}>
        {(rows) => rows.length === 0 ? (
          <Card><EmptyState icon={FolderOpen} title="No websites yet" action={<LinkButton to="/sites/new" variant="primary">New website</LinkButton>}>Files belong to a website. Create one first.</EmptyState></Card>
        ) : site ? (
          <>
            <Tabs value={tab} onChange={setTab} tabs={[{ id: 'files', label: 'Files' }, { id: 'releases', label: 'Releases' }]} />
            {!site.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed')) ? (
              <p className="mb-3 text-[13px] text-muted">No route of <Link className="text-primary-ink hover:underline" to={`/sites/${site.id}#routes`}>{site.name}</Link> serves this folder at the moment, so these files are not visible to visitors.</p>
            ) : null}
            <Card pad={false}>{tab === 'files' ? <FileManager siteId={site.id} /> : <Releases siteId={site.id} />}</Card>
          </>
        ) : null}
      </Load>
    </>
  )
}
