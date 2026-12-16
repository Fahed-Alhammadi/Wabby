import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FolderOpen, FolderX, Trash2 } from 'lucide-react'
import { del, get } from '../api'
import type { Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtBytes, fmtTime } from '../lib'
import { SiteFiles } from '../parts'
import { GitDeploy } from '../gitDeploy'
import { Card, ConfirmDialog, DataTable, EmptyState, IconButton, LinkButton, Load, PageHeader, Select, useToast } from '../ui'

type Leftover = { name: string; size: number; files: number; modified: string }

/** Folders in the sites folder that belong to no website, with a way to delete them. Hidden when there are none. */
function LeftoverFolders() {
  const { canFiles } = useAuth()
  const toast = useToast()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['leftover-folders'], queryFn: () => get<Leftover[]>('/site-folders/leftover'), refetchOnMount: 'always' })
  const [remove, setRemove] = useState<Leftover | null>(null)
  const rm = useMutation({
    mutationFn: (name: string) => del(`/site-folders/leftover/${encodeURIComponent(name)}`),
    onSuccess: () => (toast(`Folder ${remove?.name} deleted.`), setRemove(null), qc.invalidateQueries({ queryKey: ['leftover-folders'] })),
  })
  if (!q.data?.length) return null
  return (
    <Card title="Folders without a website" icon={FolderX} pad={false} className="mt-4">
      <p className="border-b border-line px-5 py-3 text-[13px] text-muted">These folders are in the sites folder but belong to no website, for example from a website deleted with its files kept. While one has a website's name, a new website with that name gets a number. Delete the ones you no longer need.</p>
      <DataTable rows={q.data} rowKey={(r) => r.name} columns={[
        { key: 'name', header: 'Folder', cell: (r) => <span className="font-mono">{r.name}</span> },
        { key: 'files', header: 'Files', cell: (r) => r.files },
        { key: 'size', header: 'Size', cell: (r) => fmtBytes(r.size) },
        { key: 'modified', header: 'Changed', cell: (r) => fmtTime(r.modified), hideBelow: 'md' },
        { key: 'actions', header: '', cell: (r) => canFiles ? <IconButton icon={Trash2} label={`Delete folder ${r.name}`} onClick={() => setRemove(r)} /> : null },
      ]} />
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} onConfirm={() => remove && rm.mutate(remove.name)} busy={rm.isPending} error={rm.error}
        title="Delete folder?" name={remove?.name}>
        {remove ? `Its ${remove.files} files (${fmtBytes(remove.size)}) are deleted. This cannot be undone.` : null}
      </ConfirmDialog>
    </Card>
  )
}

export default function Files() {
  const sites = useList<Site>('sites')
  const [params, setParams] = useSearchParams()
  const { canWrite } = useAuth()
  const siteId = params.get('site') ?? ''
  // Only websites that serve files have a folder. A website that only passes requests to an app has none.
  const servesFiles = (s: Res<Site>) => s.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed'))
  const withFiles = (sites.data ?? []).filter((s) => servesFiles(s) || !!s.data.deploy)
  const site = withFiles.find((s) => s.id === siteId)
  useEffect(() => {
    if (sites.data && !site && withFiles.length) setParams({ site: withFiles[0].id }, { replace: true })
  }, [siteId, sites.data]) // eslint-disable-line
  return (
    <>
      <PageHeader
        title="Files"
        description="The folder Wabby keeps for each website that serves files. Changes here are live at once; a version is a complete copy of the site you can switch to and back from."
        actions={withFiles.length ? <Select label="Website" value={site?.id ?? ''} onChange={(v) => setParams({ site: v })} options={withFiles.map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(", "), keywords: s.data.domains.join(" ") }))} /> : undefined}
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
            </div>
            {!servesFiles(site) ? (
              <p className="mb-3 text-[13px] text-muted">No route of <Link className="text-primary-ink hover:underline" to={`/sites/${site.id}#routes`}>{site.name}</Link> serves this folder at the moment, so these files are not visible to visitors.</p>
            ) : null}
            <SiteFiles key={site.id} siteId={site.id} />
            <GitDeploy key={site.id + site.version} site={site} />
          </>
        ) : null}
      </Load>
      <LeftoverFolders />
    </>
  )
}
