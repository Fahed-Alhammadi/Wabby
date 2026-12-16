import { useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { GitBranch, Save } from 'lucide-react'
import { get, post } from './api'
import type { Job, Res, Site } from './api'
import { useAuth, useSave } from './data'
import { JobDialog } from './parts'
import { Button, Card, Code, CopyButton, DefList, FormErrors, FormSection, Notice, SaveError, SecretField, TextField, Toggle, errText, useToast } from './ui'

/** Git deploy: Wabby fetches a repository and turns its files into a new version of the website. */
export function GitDeploy({ site }: { site: Res<Site> }) {
  const { canFiles } = useAuth()
  const toast = useToast()
  const qc = useQueryClient()
  const save = useSave<Site>('sites')
  const [d, setD] = useState(() => site.data.deploy ?? { repo: '', branch: 'main', subdir: '', token: '', webhookSecret: '', autoActivate: true })
  const [job, setJob] = useState<string | null>(null)
  const info = useQuery({ queryKey: ['deploy', site.id, site.version], queryFn: () => get<{ configured: boolean; webhookPath?: string; webhookAddress?: string; webhookSecret?: string; gitAvailable?: boolean }>(`/sites/${site.id}/deploy`), enabled: canFiles })
  const run = useMutation({ mutationFn: () => post<Job>(`/sites/${site.id}/deploy`), onSuccess: (j) => setJob(j.id), onError: (e) => toast(errText(e), 'bad') })
  if (!canFiles) return null
  const viaConsole = info.data?.webhookPath ? window.location.origin + info.data.webhookPath : ''
  const hook = info.data?.webhookAddress || viaConsole
  return (
    <FormErrors error={save.error}>
      <Card title="Git deploy" icon={GitBranch} className="mt-4">
        <FormSection title="Repository" description="Wabby fetches the repository and turns its files into a new version. It copies files that are ready to serve and does not run a build: point it at the folder that holds the finished site, such as dist or public.">
          <TextField label="Repository address" name="deploy.repo" value={d.repo} onChange={(v) => setD({ ...d, repo: v })} placeholder="https://github.com/you/site.git" mono />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField label="Branch" name="deploy.branch" value={d.branch} onChange={(v) => setD({ ...d, branch: v })} mono />
            <TextField label="Folder in the repository" hint="For example dist or public. Empty means the top." value={d.subdir} onChange={(v) => setD({ ...d, subdir: v })} mono />
          </div>
          <SecretField label="Access token (private repositories)" isSet={site.data.deploy?.tokenSet} value={d.token} onChange={(v) => setD({ ...d, token: v })} />
          <Toggle label="Make each new version live at once" hint="Off: new versions wait under Versions until you make them live." checked={d.autoActivate} onChange={(v) => setD({ ...d, autoActivate: v })} />
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" icon={Save} busy={save.isPending} onClick={() => save.mutate({ id: site.id, version: site.version, data: { ...site.data, deploy: d.repo.trim() ? { ...d, webhookSecret: '' } : null } }, { onSuccess: () => (toast('Git settings saved.'), qc.invalidateQueries({ queryKey: ['deploy'] })) })}>Save</Button>
            {info.data?.configured ? <Button icon={GitBranch} busy={run.isPending} onClick={() => run.mutate()}>Deploy now</Button> : null}
          </div>
          <SaveError error={save.error} />
          {info.data?.configured && info.data.gitAvailable === false ? <Notice tone="warn" title="Git is not installed where the console runs">The official image includes it. Without Git, deploys cannot run.</Notice> : null}
        </FormSection>
        {info.data?.configured ? (
          <FormSection title="Deploy on push" description="Add this as a webhook in GitHub, GitLab, Gitea or Forgejo, for push events, with content type JSON. Only a push to the branch above starts a deployment.">
            <DefList items={[
              ['Address', <span className="flex min-w-0 flex-wrap items-center gap-2 [overflow-wrap:anywhere]"><Code>{hook}</Code><CopyButton text={hook} /></span>],
              ['Secret', <span className="flex min-w-0 flex-wrap items-center gap-2 [overflow-wrap:anywhere]"><Code>{info.data.webhookSecret}</Code><CopyButton text={info.data.webhookSecret ?? ''} /></span>],
              ...(info.data.webhookAddress ? [['Through the console', <span className="flex min-w-0 flex-wrap items-center gap-2 [overflow-wrap:anywhere]"><Code>{viaConsole}</Code><CopyButton text={viaConsole} /></span>] as [string, ReactNode]] : []),
            ]} />
            {info.data.webhookAddress ? (
              <p className="text-[13px] text-muted">The address is on this website, so the console does not have to be reachable from the internet. It works once the website is published. Only this one address is passed to the console, the firewall of the security profile does not read it, and requests without the right signature are refused. Country rules still apply: GitHub sends from the United States.</p>
            ) : (
              <p className="text-[13px] text-muted">The repository service must be able to reach the console at this address. Give the website a domain to get an address on the website itself. Requests without the right signature are refused.</p>
            )}
          </FormSection>
        ) : null}
      </Card>
      <JobDialog id={job} title="Deploy" onClose={() => (setJob(null), qc.invalidateQueries({ queryKey: ['releases'] }))} />
    </FormErrors>
  )
}
