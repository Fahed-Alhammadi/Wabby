import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, GitBranch, Rocket, Webhook } from 'lucide-react'
import { get, post } from './api'
import type { Job, Res, Site } from './api'
import { useAuth, useSave } from './data'
import { RequestPath } from './flow'
import { JobDialog } from './parts'
import { Button, CopyButton, FormErrors, FormSection, Hint, Notice, SaveBar, SecretField, TextField, Toggle, errText, useToast } from './ui'

/** A value to paste somewhere else. */
function CopyRow({ label, hint, text }: { label: string; hint?: string; text: string }) {
  return (
    <div>
      <div className="field-label mb-1.5 text-[13.5px] font-medium">{label}</div>
      <div className="flex min-w-0 items-center gap-2 rounded-input border border-line bg-bg py-1.5 pr-1.5 pl-3">
        <code className="min-w-0 flex-1 font-mono text-[12.5px] leading-5 break-all">{text}</code>
        <CopyButton text={text} />
      </div>
      {hint ? <Hint className="mt-1.5">{hint}</Hint> : null}
    </div>
  )
}

/** "https://github.com/you/site.git" as "you/site". */
const repoName = (url: string) => url.replace(/\/+$/, '').replace(/\.git$/, '').split(/[/:]/).filter(Boolean).slice(-2).join('/')

/** Git deploy: Wabby fetches a repository and turns its files into a new version of the website. */
export function GitDeploy({ site }: { site: Res<Site> }) {
  const { canFiles } = useAuth()
  const toast = useToast()
  const qc = useQueryClient()
  const save = useSave<Site>('sites')
  const [first] = useState(() => site.data.deploy ?? { repo: '', branch: 'main', subdir: '', token: '', webhookSecret: '', autoActivate: true })
  const [d, setD] = useState(first)
  const [job, setJob] = useState<string | null>(null)
  const info = useQuery({ queryKey: ['deploy', site.id, site.version], queryFn: () => get<{ configured: boolean; webhookPath?: string; webhookAddress?: string; webhookSecret?: string; gitAvailable?: boolean }>(`/sites/${site.id}/deploy`), enabled: canFiles })
  const run = useMutation({ mutationFn: () => post<Job>(`/sites/${site.id}/deploy`), onSuccess: (j) => setJob(j.id), onError: (e) => toast(errText(e), 'bad') })
  if (!canFiles) return null
  const viaConsole = info.data?.webhookPath ? window.location.origin + info.data.webhookPath : ''
  const hook = info.data?.webhookAddress || viaConsole
  const stored = site.data.deploy
  return (
    <FormErrors error={save.error}>
      <section className="mt-9">
        <div className="mb-4 flex flex-wrap items-center gap-3">
          <div className="min-w-0 flex-1 basis-64">
            <h2 className="display text-[18px] font-semibold">Git deploy</h2>
            <Hint className="max-w-[76ch]">Turns the files of a repository into a new version. Wabby does not run a build: point it at the folder that holds the finished site, such as dist or public.</Hint>
          </div>
          {info.data?.configured ? <Button icon={Rocket} busy={run.isPending} onClick={() => run.mutate()}>Deploy now</Button> : null}
        </div>
        {info.data?.configured && info.data.gitAvailable === false ? <div className="mb-4"><Notice tone="warn" title="Git is not installed where the console runs">The official image includes it. Without Git, deploys cannot run.</Notice></div> : null}
        {stored?.repo ? (
          <div className="mb-5">
            <RequestPath label="How a deployment runs" stops={[
              { key: 'repo', icon: GitBranch, tone: 'indigo', label: 'Repository', value: repoName(stored.repo), on: true },
              { key: 'branch', icon: Webhook, tone: 'cyan', label: 'Starts on a push to', value: stored.branch, on: true },
              { key: 'folder', icon: Folder, tone: 'teal', label: 'Takes', value: stored.subdir || 'All files', on: true },
              { key: 'version', icon: Rocket, tone: 'green', label: 'New version', value: stored.autoActivate ? 'Live at once' : 'Waits for you', on: stored.autoActivate },
            ]} />
          </div>
        ) : null}
        <FormSection title="Repository" icon={GitBranch} tone="indigo">
          <TextField label="Repository address" name="deploy.repo" value={d.repo} onChange={(v) => setD({ ...d, repo: v })} placeholder="https://github.com/you/site.git" mono />
          <TextField label="Branch" name="deploy.branch" value={d.branch} onChange={(v) => setD({ ...d, branch: v })} mono />
          <TextField label="Folder in the repository" hint="For example dist or public. Empty means the top." value={d.subdir} onChange={(v) => setD({ ...d, subdir: v })} mono />
          <SecretField label="Access token (private repositories)" name="deploy.token" isSet={site.data.deploy?.tokenSet} value={d.token} onChange={(v) => setD({ ...d, token: v })} />
          <Toggle label="Make each new version live at once" hint="Off: new versions wait under Versions until you make them live." checked={d.autoActivate} onChange={(v) => setD({ ...d, autoActivate: v })} />
        </FormSection>
        {info.data?.configured ? (
          <FormSection title="Deploy on push" icon={Webhook} tone="cyan" description="Add this as a webhook in GitHub, GitLab, Gitea or Forgejo. Choose push events and the content type JSON. Only a push to the branch above starts a deployment.">
            <CopyRow label="Address" text={hook} hint={info.data.webhookAddress
              ? 'Works once the website is published. It is on this website, so the console does not have to be reachable from the internet. Only this one address is passed to the console, the firewall of the security profile does not read it, and requests without the right signature are refused. Country rules still apply: GitHub sends from the United States.'
              : 'The repository service must be able to reach the console here. Give the website a domain to get an address on the website itself. Requests without the right signature are refused.'} />
            <CopyRow label="Secret" text={info.data.webhookSecret ?? ''} />
            {info.data.webhookAddress ? <CopyRow label="Through the console" text={viaConsole} hint="The same, for a service that can reach the console." /> : null}
          </FormSection>
        ) : null}
        <SaveBar label="Save" text="Git settings are not saved" dirty={JSON.stringify(d) !== JSON.stringify(first)} busy={save.isPending} error={save.error} onUndo={() => setD(first)}
          onSave={() => save.mutate({ id: site.id, version: site.version, data: { ...site.data, deploy: d.repo.trim() ? { ...d, webhookSecret: '' } : null } }, { onSuccess: () => (toast('Git settings saved.'), qc.invalidateQueries({ queryKey: ['deploy'] })) })} />
      </section>
      <JobDialog id={job} title="Deploy" onClose={() => (setJob(null), qc.invalidateQueries({ queryKey: ['releases'] }))} />
    </FormErrors>
  )
}
