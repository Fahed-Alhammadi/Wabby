import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleX, Download, GitCommitVertical, GitCompare, History, Radio, RotateCcw, Upload } from 'lucide-react'
import { get, post } from '../api'
import type { DiffEntry, Revision } from '../api'
import { invalidateConfig, useAuth, useConfigStatus } from '../data'
import { cls, download, fmtDate } from '../lib'
import { DiffList, PublishWarnings } from '../shell'
import { Badge, Button, Card, ConfirmDialog, Dialog, EmptyState, Load, Notice, PageHeader, RowMenu, SearchBox, Select, errText, useToast } from '../ui'
import { Status } from '../status'
import { Day, Moment, byDay } from './Audit'

export default function Revisions() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const status = useConfigStatus()
  const list = useQuery({ queryKey: ['config', 'revisions'], queryFn: () => get<Revision[]>('/config/revisions?limit=200') })
  const [compare, setCompare] = useState<{ title: string; from: string; to: string } | null>(null)
  const [back, setBack] = useState<Revision | null>(null)
  const [imported, setImported] = useState<string[]>([])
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
      const r = await post<{ objects: number; warnings?: string[] }>('/config/import', JSON.parse(await f.text()))
      invalidateConfig(qc)
      setImported(r.warnings ?? [])
      toast(`Imported ${r.objects} objects into the draft. Review and publish to make them live.`)
    } catch (e) {
      toast(e instanceof SyntaxError ? 'This file is not valid JSON.' : errText(e), 'bad')
    } finally {
      if (file.current) file.current.value = ''
    }
  }
  const prev = (r: Revision) => list.data?.find((x) => x.id < r.id && x.status === 'applied')
  const [query, setQuery] = useState('')
  const [author, setAuthor] = useState('')
  const [result, setResult] = useState('')
  const [count, setCount] = useState(50)
  const all = list.data ?? []
  const outcome = (r: Revision) => (r.status === 'failed' ? 'Refused' : r.status !== 'applied' ? 'Waiting' : r.warnings?.length ? 'Warnings' : 'Applied')
  const rows = all.filter((r) => (!author || r.author === author) && (!result || outcome(r) === result) && [r.name, r.author, r.comment].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  const filtered = !!(query || author || result)
  const reset = () => (setQuery(''), setAuthor(''), setResult(''))
  const choice = (label: string, value: string, set: (v: string) => void, values: string[]) => (value || values.length > 1 ? <Select small label={label} value={value} onChange={set} options={[{ value: '', label }, ...values.map((v) => ({ value: v, label: v }))]} /> : null)
  const changes = (r: Revision) => setCompare({ title: `Changes in ${r.name}`, from: prev(r) ? String(prev(r)!.id) : 'empty', to: String(r.id) })
  return (
    <>
      <PageHeader
        title="Configuration history"
        description="Every publish is kept, and you can go back to any of them. Rolling back publishes an old revision again as a new one, so nothing is ever lost."
        actions={canWrite ? <>
          <input ref={file} type="file" accept=".json,application/json" hidden onChange={(e) => e.target.files?.[0] && importIt(e.target.files[0])} />
          <Button icon={Upload} onClick={() => file.current?.click()}>Import</Button>
          <Button icon={Download} onClick={exportIt}>Export</Button>
        </> : undefined}
      />
      {status.data?.pending ? <div className="mb-6"><Notice tone="warn" title={`The draft has ${status.data.changes} unpublished change${status.data.changes === 1 ? '' : 's'}`} actions={<Button small icon={GitCompare} onClick={() => setCompare({ title: 'Draft compared with what is live', from: 'active', to: 'draft' })}>Show changes</Button>}>Rolling back replaces the draft too.</Notice></div> : null}
      {status.data?.pending && imported.length ? <div className="mb-6 space-y-3">{imported.map((w) => <Notice key={w} tone="warn" title="Before you publish the import">{w}</Notice>)}</div> : null}
      {all.length ? (
        <div className="mb-6 flex flex-wrap items-center gap-2.5">
          <SearchBox value={query} onChange={setQuery} placeholder="Search revision, author or comment" className="w-full sm:w-[340px]" />
          {choice('All authors', author, setAuthor, [...new Set(all.map((r) => r.author))].filter(Boolean).sort())}
          {choice('All results', result, setResult, [...new Set(all.map(outcome))].sort())}
          {filtered ? <Button small variant="ghost" onClick={reset}>Reset</Button> : null}
          <span className="ml-auto text-[13px] text-muted tnum" role="status">{rows.length === all.length ? `${all.length} revision${all.length === 1 ? '' : 's'}` : `${rows.length} of ${all.length}`}</span>
        </div>
      ) : null}
      <Load q={list}>
        {() => all.length === 0 ? <Card><EmptyState icon={History} title="Nothing has been published yet">Create a website and use “Review & publish”.</EmptyState></Card>
          : rows.length === 0 ? <Card><p className="p-4 text-center text-muted">No matching results.</p></Card>
          : byDay(rows.slice(0, count), (r) => r.createdAt).map((day) => (
            <Day key={day.key} when={day.when}>
              {day.rows.map((r) => (
                <Moment key={r.id} time={r.createdAt} strong={r.active} icon={r.active ? Radio : r.status === 'failed' ? CircleX : GitCommitVertical} tone={r.active ? 'green' : r.status === 'failed' ? 'red' : r.warnings?.length ? 'amber' : 'indigo'} onClick={prev(r) ? () => changes(r) : undefined} side={
                  <>
                    {r.status === 'applied' ? (r.warnings?.length ? <Status of="warning">{`Applied, ${r.warnings.length} warning${r.warnings.length === 1 ? '' : 's'}`}</Status> : <span className="sr-only">Applied</span>) : r.status === 'failed' ? <Status of="failed">Refused by the engine</Status> : <Status of="running">Waiting for the engine</Status>}
                    {prev(r) ? <Button small variant="ghost" icon={GitCompare} aria-label={`Changes in ${r.name}`} onClick={() => changes(r)}><span className="hidden sm:inline">Changes</span></Button> : null}
                    <span className="flex w-8 justify-end"><RowMenu label={`Actions for ${r.name}`} items={[
                      { label: 'Compare with what is live', icon: GitCompare, onClick: () => setCompare({ title: `From ${r.name} to what is live`, from: String(r.id), to: 'active' }), hidden: r.active },
                      { label: 'Roll back to this', icon: RotateCcw, onClick: () => (rollback.reset(), setBack(r)), hidden: !canWrite || r.active || r.status !== 'applied' },
                    ]} /></span>
                  </>
                }>
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                    <span className="rounded-md bg-raised px-1.5 text-[12.5px] leading-[22px] font-semibold tnum">{r.name}</span>
                    <span className={r.comment ? 'font-semibold' : 'text-muted'}>{r.comment || 'No comment'}</span>
                    {r.active ? <Badge tone="ok">Live</Badge> : null}
                  </div>
                  <div className="mt-0.5 text-[13px] text-muted">by {r.author}</div>
                  {[...(r.error ? [r.error] : []), ...(r.warnings ?? [])].map((w, i) => <div key={i} className={cls('mt-0.5 text-[13px] [overflow-wrap:anywhere]', r.error && i === 0 ? 'text-bad' : 'text-warn')}>{w}</div>)}
                </Moment>
              ))}
            </Day>
          ))}
      </Load>
      {rows.length > count ? <div className="mt-5 text-center"><Button onClick={() => setCount(count + 50)}>Show older revisions</Button></div> : null}
      <Dialog drawer icon={GitCompare} tone="indigo" open={!!compare} onClose={() => setCompare(null)} title={compare?.title ?? ''} width={860} footer={<Button onClick={() => setCompare(null)}>Close</Button>}>
        <Load q={diff}>{(d) => (d.length === 0 ? <p className="py-6 text-center text-muted">No differences.</p> : <DiffList entries={d} />)}</Load>
      </Dialog>
      <ConfirmDialog open={!!back} onClose={() => setBack(null)} danger={false} confirmLabel="Roll back" title={`Roll back to ${back?.name}?`} busy={rollback.isPending} error={rollback.error} onConfirm={() => back && rollback.mutate(back)}>
        <PublishWarnings to={back ? String(back.id) : null} />
        The configuration from {fmtDate(back?.createdAt)} goes live at once as a new revision.{status.data?.pending ? ' Your unpublished draft changes are replaced.' : ''} Certificates, files and IP rules are not part of revisions and stay as they are.
      </ConfirmDialog>
    </>
  )
}
