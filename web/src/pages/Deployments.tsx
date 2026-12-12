import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { GitBranch, Play } from 'lucide-react'
import { get, post } from '../api'
import type { Job, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, utc } from '../lib'
import { JobDialog } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, Load, PageHeader, errText, useToast } from '../ui'

export function jobBadge(j: Job) {
  return j.status === 'done' ? <Badge tone="ok">Finished</Badge> : j.status === 'failed' ? <Badge tone="bad" title={j.message}>Failed</Badge> : <Badge tone="info">{j.status === 'queued' ? 'Waiting' : `Running ${j.progress}%`}</Badge>
}

export default function Deployments() {
  const { canFiles } = useAuth()
  const toast = useToast()
  const sites = useList<Site>('sites')
  const jobs = useQuery({ queryKey: ['jobs', 'deploy'], queryFn: () => get<Job[]>('/jobs?limit=200'), refetchInterval: 5000 })
  const [job, setJob] = useState<string | null>(null)
  const run = useMutation({ mutationFn: (id: string) => post<Job>(`/sites/${id}/deploy`), onSuccess: (j) => setJob(j.id), onError: (e) => toast(errText(e), 'bad') })
  const connected = (sites.data ?? []).filter((s) => s.data.deploy)
  const name = (id: string) => sites.data?.find((s) => s.id === id)?.name ?? id
  return (
    <>
      <PageHeader title="Deployments" description="Websites that take their files from a Git repository. Each deploy becomes a release, so going back is one click." />
      <Card pad={false} title="Connected websites" icon={GitBranch} className="mb-4">
        <Load q={sites}>
          {() => (
            <DataTable
              rows={connected}
              rowKey={(s) => s.id}
              empty={<EmptyState icon={GitBranch} title="No website is connected to a repository">Open a website and use its “Git deploy” tab to connect one.</EmptyState>}
              columns={[
                { key: 'site', header: 'Website', cell: (s) => <Link to={`/sites/${s.id}#deploy`} className="font-medium hover:underline">{s.name}</Link> },
                { key: 'repo', header: 'Repository', cell: (s) => <span className="font-mono text-[13px]">{s.data.deploy!.repo}</span> },
                { key: 'branch', header: 'Branch', cell: (s) => <span className="font-mono text-[13px]">{s.data.deploy!.branch}{s.data.deploy!.subdir ? ` /${s.data.deploy!.subdir}` : ''}</span>, hideBelow: 'md' },
                { key: 'auto', header: 'New releases', cell: (s) => (s.data.deploy!.autoActivate ? 'Go live at once' : 'Wait for activation'), hideBelow: 'md' },
                { key: 'act', header: '', align: 'right', cell: (s) => canFiles ? <Button small icon={Play} busy={run.isPending && run.variables === s.id} onClick={() => run.mutate(s.id)}>Deploy now</Button> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <Card pad={false} title="Recent deploys">
        <Load q={jobs}>
          {(rows) => (
            <DataTable<Job>
              rows={rows.filter((j) => j.kind.startsWith('deploy'))}
              rowKey={(j) => j.id}
              onRowClick={(j) => setJob(j.id)}
              empty={<p className="p-8 text-center text-muted">No deploys have run yet.</p>}
              columns={[
                { key: 'when', header: 'Started', cell: (j) => <span title={utc(j.createdAt)}>{fmtDate(j.createdAt)}</span> },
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
