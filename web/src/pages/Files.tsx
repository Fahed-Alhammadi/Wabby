import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, FolderOpen, FolderX, Trash2, Waypoints } from 'lucide-react'
import { del, get } from '../api'
import type { Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtBytes, fmtDate } from '../lib'
import { SiteFiles } from '../parts'
import { GitDeploy } from '../gitDeploy'
import { Card, ConfirmDialog, EmptyState, Hint, IconButton, LinkButton, Load, Notice, PageHeader, Select, useToast } from '../ui'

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
    <section className="mt-9">
      <h2 className="display flex items-center gap-2 text-[18px] font-semibold"><FolderX size={18} style={{ color: 'var(--tone-amber-ink)' }} aria-hidden />Folders without a website</h2>
      <Hint className="mb-4 max-w-[76ch]">Delete the ones you no longer need. They are in the sites folder but belong to no website, for example from a website deleted with its files kept. While one has a website's name, a new website with that name gets a number.</Hint>
      <ul className="w-rows overflow-hidden rounded-card border border-line bg-surface shadow-card">
        {q.data.map((r) => (
          <li key={r.name}>
            <span className="w-tile-icon"><Folder size={17} aria-hidden /></span>
            <div className="min-w-0 flex-1">
              <div className="font-data truncate font-semibold">{r.name}</div>
              <div className="w-hint tnum">{r.files} {r.files === 1 ? 'file' : 'files'} · {fmtBytes(r.size)} · changed {fmtDate(r.modified)}</div>
            </div>
            {canFiles ? <IconButton icon={Trash2} label={`Delete folder ${r.name}`} onClick={() => setRemove(r)} /> : null}
          </li>
        ))}
      </ul>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} onConfirm={() => remove && rm.mutate(remove.name)} busy={rm.isPending} error={rm.error}
        title="Delete folder?" name={remove?.name}>
        {remove ? `Its ${remove.files} files (${fmtBytes(remove.size)}) are deleted. This cannot be undone.` : null}
      </ConfirmDialog>
    </section>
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
        description={site ? <>What <span className="font-data text-ink">{site.data.domains.join(', ')}</span> serves, with its versions and Git deploy.</> : 'The folder Wabby keeps for each website that serves files.'}
        actions={site ? <>
          <LinkButton to={`/sites/${site.id}#routes`} icon={Waypoints}>Routes</LinkButton>
          <Select label="Website" value={site.id} onChange={(v) => setParams({ site: v })} options={withFiles.map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(", "), keywords: s.data.domains.join(" ") }))} className="min-w-48" />
        </> : undefined}
      />
      <Load q={sites}>
        {(rows) => withFiles.length === 0 ? (
          <Card><EmptyState icon={FolderOpen} title={rows.length ? 'No website serves files' : 'No websites yet'} action={canWrite && <LinkButton to="/sites/new" variant="primary">New website</LinkButton>}>{rows.length ? 'Your websites pass their requests to an app, so they have no files here. Create a website that serves files, or add a “Serve files” route to one.' : 'Files belong to a website. Create one first.'}</EmptyState></Card>
        ) : site ? (
          <>
            {!servesFiles(site) ? <div className="mb-5"><Notice tone="warn" title="Visitors do not see these files">No route of {site.name} serves this folder at the moment.</Notice></div> : null}
            <SiteFiles key={site.id} siteId={site.id} />
            <GitDeploy key={site.id + site.version} site={site} />
          </>
        ) : null}
      </Load>
      <LeftoverFolders />
    </>
  )
}
