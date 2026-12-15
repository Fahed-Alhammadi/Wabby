import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, GitCompare, History, RotateCcw, Upload } from 'lucide-react'
import { useRef } from 'react'
import { get, post } from '../api'
import type { DiffEntry, Revision } from '../api'
import { invalidateConfig, useAuth, useConfigStatus } from '../data'
import { download, fmtDate, utc } from '../lib'
import { DiffList } from '../shell'
import { Badge, Button, Card, ConfirmDialog, DataTable, Dialog, EmptyState, Load, Notice, PageHeader, RowMenu, errText, useToast } from '../ui'
import { Status } from '../status'

export default function Revisions() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const status = useConfigStatus()
  const list = useQuery({ queryKey: ['config', 'revisions'], queryFn: () => get<Revision[]>('/config/revisions?limit=200') })
  const [compare, setCompare] = useState<{ title: string; from: string; to: string } | null>(null)
  const [back, setBack] = useState<Revision | null>(null)
  const file = useRef<HTMLInputElement>(null)
  const diff = useQuery({ queryKey: ['config', 'diff', compare?.from, compare?.to], queryFn: () => get<DiffEntry[]>(`/config/diff?from=${compare!.from}&to=${compare!.to}`), enabled: !!compare })
  const rollback = useMutation({ mutationFn: (r: Revision) => post<Revision>(`/config/revisions/${r.id}/rollback`), onSuccess: (r) => (setBack(null), invalidateConfig(qc), toast(`Rolled back. The engine now runs ${r.name}.`)) })
  const exportIt = async () => {
    try {
      download(`wabby-config-${new Date().toISOString().slice(0, 10)}.json`, JSON.stringify(await get('/config/export'), null, 2), 'application/json')
    } catch (e) {
      toast(errText(e), 'bad')
    }
  }
  const importIt = async (f: File) => {
    try {
      const r = await post<{ objects: number }>('/config/import', JSON.parse(await f.text()))
      invalidateConfig(qc)
      toast(`Imported ${r.objects} objects into the draft. Review and publish to make them live.`)
    } catch (e) {
      toast(e instanceof SyntaxError ? 'This file is not valid JSON.' : errText(e), 'bad')
    } finally {
      if (file.current) file.current.value = ''
    }
  }
  const prev = (r: Revision) => list.data?.find((x) => x.id < r.id && x.status === 'applied')
  return (
    <>
      <PageHeader
        title="Revisions"
        description="Every publish is kept as a revision. Rolling back publishes an old revision again as a new one, so nothing is ever lost."
        actions={canWrite ? <>
          <input ref={file} type="file" accept=".json,application/json" hidden onChange={(e) => e.target.files?.[0] && importIt(e.target.files[0])} />
          <Button icon={Upload} onClick={() => file.current?.click()}>Import</Button>
          <Button icon={Download} onClick={exportIt}>Export</Button>
        </> : undefined}
      />
      {status.data?.pending ? <div className="mb-4"><Notice tone="warn" title={`The draft has ${status.data.changes} unpublished change${status.data.changes === 1 ? '' : 's'}`} actions={<Button small icon={GitCompare} onClick={() => setCompare({ title: 'Draft compared with what is live', from: 'active', to: 'draft' })}>Show changes</Button>}>Rolling back replaces the draft too.</Notice></div> : null}
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Revision>
              rows={rows}
              searchHint="Search revision, author or comment"
              search={r => [r.name,r.author,r.comment].join(' ')}
              filters={{ 'All authors': r => r.author, 'All results': r => r.status === 'failed' ? 'Refused' : r.status !== 'applied' ? 'Waiting' : r.warnings?.length ? 'Warnings' : 'Applied' }}
              rowKey={(r) => r.id}
              empty={<EmptyState icon={History} title="Nothing has been published yet">Create a website and use “Review & publish”.</EmptyState>}
              columns={[
                { key: 'name', header: 'Revision', sort: r => r.name, cell: (r) => <span className="flex items-center gap-2 font-medium tnum">{r.name}{r.active ? <Badge tone="ok">Live</Badge> : null}</span>, width: '140px' },
                { key: 'when', header: 'Published', sort: r => r.createdAt, cell: (r) => <span title={utc(r.createdAt)}>{fmtDate(r.createdAt)}</span> },
                { key: 'by', header: 'By', sort: r => r.author, cell: (r) => r.author, hideBelow: 'md' },
                { key: 'comment', header: 'Comment', cell: (r) => r.comment || <span className="text-muted">—</span> },
                { key: 'state', header: 'Result', cell: (r) => (r.status === 'applied' ? <Status of={r.warnings?.length ? 'warning' : 'done'} title={r.warnings?.join('\n')}>{r.warnings?.length ? `Applied, ${r.warnings.length} warning${r.warnings.length === 1 ? '' : 's'}` : 'Applied'}</Status> : r.status === 'failed' ? <Status of="failed" title={r.error}>Refused by the engine</Status> : <Status of="running">Waiting for the engine</Status>) },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => <RowMenu items={[
                    { label: 'Changes in this revision', icon: GitCompare, onClick: () => setCompare({ title: `Changes in ${r.name}`, from: prev(r) ? String(prev(r)!.id) : 'empty', to: String(r.id) }), hidden: !prev(r) },
                    { label: 'Compare with what is live', icon: GitCompare, onClick: () => setCompare({ title: `From ${r.name} to what is live`, from: String(r.id), to: 'active' }), hidden: r.active },
                    { label: 'Roll back to this', icon: RotateCcw, onClick: () => (rollback.reset(), setBack(r)), hidden: !canWrite || r.active || r.status !== 'applied' },
                  ]} />,
                },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog drawer open={!!compare} onClose={() => setCompare(null)} title={compare?.title ?? ''} width={860} footer={<Button onClick={() => setCompare(null)}>Close</Button>}>
        <Load q={diff}>{(d) => (d.length === 0 ? <p className="py-6 text-center text-muted">No differences.</p> : <DiffList entries={d} />)}</Load>
      </Dialog>
      <ConfirmDialog open={!!back} onClose={() => setBack(null)} danger={false} confirmLabel="Roll back" title={`Roll back to ${back?.name}?`} busy={rollback.isPending} error={rollback.error} onConfirm={() => back && rollback.mutate(back)}>
        The configuration from {fmtDate(back?.createdAt)} goes live at once as a new revision.{status.data?.pending ? ' Your unpublished draft changes are replaced.' : ''} Certificates, files and IP rules are not part of revisions and stay as they are.
      </ConfirmDialog>
    </>
  )
}
