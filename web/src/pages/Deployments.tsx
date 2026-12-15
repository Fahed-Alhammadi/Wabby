import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { GitBranch, History, Play } from 'lucide-react'
import { get, post } from '../api'
import type { Job, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, utc } from '../lib'
import { JobDialog } from '../parts'
import { Button, Card, DataTable, EmptyState, Load, PageHeader, errText, useToast } from '../ui'
import { Status } from '../status'
import { BuiltByCI, usesFiles } from '../ciRecipes'

export function jobBadge(j: Job) {
  return j.status === 'done' ? <Status of="done">Finished</Status> : j.status === 'failed' ? <Status of="failed" title={j.message} /> : <Status of="running">{j.status === 'queued' ? 'Waiting' : `Running ${j.progress}%`}</Status>
}

export default function Deployments() {
  const { canFiles, canWrite } = useAuth()
  const toast = useToast()
  const sites = useList<Site>('sites')
  const jobs = useQuery({ queryKey: ['jobs', 'deploy'], queryFn: () => get<Job[]>('/jobs?limit=200'), refetchInterval: 5000 })
  const [job, setJob] = useState<string | null>(null)
  const run = useMutation({ mutationFn: (id: string) => post<Job>(`/sites/${id}/deploy`), onSuccess: (j) => setJob(j.id), onError: (e) => toast(errText(e), 'bad') })
  const connected = (sites.data ?? []).filter((s) => s.data.deploy)
  const eligible = (sites.data ?? []).filter(s => !s.data.deploy && usesFiles(s))
  const name = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <>
      <PageHeader title="Deployments" description="Websites that take their files from a Git repository or from a CI build. Each deploy becomes a release, so going back is one click." />
      <Card pad={false} title="Connected websites" icon={GitBranch} className="mb-4">
        <Load q={sites}>
          {() => (
            <DataTable
              rows={connected}
              searchHint="Search website, repository or branch"
              search={s => [s.name, s.data.deploy!.repo, s.data.deploy!.branch].join(' ')}
              filters={{ 'All releases': s => s.data.deploy!.autoActivate ? 'Automatic' : 'Manual activation' }}
              rowKey={(s) => s.id}
              empty={<EmptyState icon={GitBranch} title="No repositories connected">
                {eligible.length ? 'Choose a website to open its Git deployment settings.' : 'Start with a website that serves files managed by Wabby.'}
                <span className="mt-4 flex flex-wrap justify-center gap-2">
                  {eligible.slice(0,4).map(site => <Link key={site.id} className="rounded-input border border-line px-3 py-2 font-medium text-primary-ink" to={'/sites/' + site.id + '#deploy'}>{site.name} →</Link>)}
                  {eligible.length > 4 && <Link className="p-2 text-primary-ink" to="/sites">All websites →</Link>}
                  {!eligible.length && canWrite && <Link className="p-2 text-primary-ink" to="/sites/new">New website →</Link>}
                </span>
              </EmptyState>}
              columns={[
                { key: 'site', header: 'Website', sort: s => s.name, cell: (s) => <Link to={`/sites/${s.id}#deploy`} className="font-medium hover:underline">{s.name}</Link> },
                { key: 'repo', header: 'Repository', cell: (s) => <span className="font-mono text-[13px]">{s.data.deploy!.repo}</span> },
                { key: 'branch', header: 'Branch', sort: s => s.data.deploy!.branch, cell: (s) => <span className="font-mono text-[13px]">{s.data.deploy!.branch}{s.data.deploy!.subdir ? ` /${s.data.deploy!.subdir}` : ''}</span>, hideBelow: 'md' },
                { key: 'auto', header: 'New releases', cell: (s) => (s.data.deploy!.autoActivate ? 'Go live at once' : 'Wait for activation'), hideBelow: 'md' },
                { key: 'act', header: '', align: 'right', cell: (s) => canFiles ? <Button small icon={Play} busy={run.isPending && run.variables === s.id} onClick={() => run.mutate(s.id)}>Deploy now</Button> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      {canFiles && sites.data ? <div id="ci"><BuiltByCI sites={sites.data} /></div> : null}
      <Card pad={false} title="Recent deploys" icon={History}>
        <Load q={jobs}>
          {(rows) => (
            <DataTable<Job>
              rows={rows.filter((j) => j.kind.startsWith('deploy'))}
              searchHint="Search website, author or result"
              search={j => [name(j.targetId),j.author,j.message].join(' ')}
              filters={{ 'All states': j => j.status, 'All websites': j => name(j.targetId) }}
              rowKey={(j) => j.id}
              onRowClick={(j) => setJob(j.id)}
              empty={<p className="p-8 text-center text-muted">No deploys have run yet.</p>}
              columns={[
                { key: 'when', header: 'Started', sort: j => j.createdAt, cell: (j) => <span title={utc(j.createdAt)}>{fmtDate(j.createdAt)}</span> },
                { key: 'site', header: 'Website', cell: (j) => name(j.targetId) },
                { key: 'by', header: 'Started by', cell: (j) => j.author, hideBelow: 'md' },
                { key: 'msg', header: 'Result', cell: (j) => <span className="text-muted">{j.message}</span>, hideBelow: 'md' },
                { key: 'st', header: 'State', cell: jobBadge },
              ]}
            />
          )}
        </Load>
      </Card>
      <JobDialog id={job} title="Deploy" onClose={() => setJob(null)} />
    </>
  )
}
