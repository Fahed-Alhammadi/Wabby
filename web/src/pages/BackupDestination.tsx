import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { CircleOff, Cloud, CloudUpload, PlugZap, Server } from 'lucide-react'
import { post } from '../api'
import { Button, Choice, Code, Dialog, Field, FormSection, Notice, NumberField, SaveError, SecretField, TextArea, TextField, Toggle } from '../ui'
import { Status } from '../status'

type Result = { ok: boolean; hostKey?: string; fingerprint?: string; changed?: boolean }

/** Scheduled backups: the other place they are copied to. `value` is settings.backup.remote. */
export function BackupDestination({ value: r, onChange }: { value: any; onChange: (v: any) => void }) {
  const [asked, setAsked] = useState<Result | null>(null)
  const [works, setWorks] = useState(false)
  const test = useMutation({
    mutationFn: (remote: any) => post<Result>('/settings/backup-destination/test', remote),
    onSuccess: (x) => (x.ok ? setWorks(true) : setAsked(x)),
  })
  const set = (patch: any) => {
    setWorks(false)
    test.reset()
    onChange({ ...r, ...patch })
  }
  const s3 = (p: any) => set({ s3: { ...r.s3, ...p } })
  const sftp = (p: any) => set({ sftp: { ...r.sftp, ...p } })
  // The accepted key belongs to one server.
  const server = (p: any) => sftp({ ...p, hostKey: '' })
  const accept = () => {
    const next = { ...r, sftp: { ...r.sftp, hostKey: asked!.hostKey } }
    setAsked(null)
    onChange(next)
    test.mutate(next)
  }
  return (
    <>
      <FormSection title="Copy to another place" icon={CloudUpload} tone="cyan" description="A lost server then does not take its backups with it. Every scheduled backup is sent there, and the file is encrypted before it leaves.">
        <Choice label="Copy to" value={r.type || 'none'} columns={3} onChange={(v: string) => set({ type: v === 'none' ? '' : v })} options={[
          { value: 'none', icon: CircleOff, title: 'Nowhere else', text: 'Only in the backup folder.' },
          { value: 's3', icon: Cloud, title: 'S3 storage', text: 'Amazon S3, Backblaze B2, Cloudflare R2, MinIO and others.' },
          { value: 'sftp', icon: Server, title: 'SFTP server', text: 'A NAS or any machine you reach over SSH.' },
        ]} />
        {r.type === 's3' ? (
          <>
            <TextField label="Address" name="backup.remote.s3.endpoint" value={r.s3.endpoint} onChange={(v) => s3({ endpoint: v })} placeholder="s3.eu-central-1.amazonaws.com" mono />
            <TextField label="Region" value={r.s3.region} onChange={(v) => s3({ region: v })} placeholder="us-east-1" hint="Leave it empty if your service has none." mono />
            <TextField label="Bucket" name="backup.remote.s3.bucket" value={r.s3.bucket} onChange={(v) => s3({ bucket: v })} mono />
            <TextField label="Folder (optional)" name="backup.remote.s3.folder" value={r.s3.folder} onChange={(v) => s3({ folder: v })} placeholder="wabby" mono />
            <TextField label="Access key" name="backup.remote.s3.accessKey" value={r.s3.accessKey} onChange={(v) => s3({ accessKey: v })} autoComplete="off" mono />
            <SecretField label="Secret key" name="backup.remote.s3.secretKey" isSet={r.s3.secretKeySet} value={r.s3.secretKey} onChange={(v) => s3({ secretKey: v })} />
            <Toggle label="Bucket name in the path" hint="Needed by most MinIO servers." checked={r.s3.pathStyle} onChange={(v) => s3({ pathStyle: v })} />
            <Toggle label="Allow plain HTTP" hint="Only for a server in your own network. Write http:// in front of the address." checked={r.s3.allowHttp} onChange={(v) => s3({ allowHttp: v })} />
          </>
        ) : null}
        {r.type === 'sftp' ? (
          <>
            <TextField label="Server" name="backup.remote.sftp.host" value={r.sftp.host} onChange={(v) => server({ host: v })} placeholder="nas.home.arpa" mono />
            <NumberField label="Port" name="backup.remote.sftp.port" min={1} max={65535} value={r.sftp.port || 22} onChange={(v) => server({ port: v })} />
            <TextField label="Username" name="backup.remote.sftp.username" value={r.sftp.username} onChange={(v) => sftp({ username: v })} autoComplete="off" mono />
            <SecretField label="Password" name="backup.remote.sftp.password" isSet={r.sftp.passwordSet} value={r.sftp.password} onChange={(v) => sftp({ password: v })} />
            <TextArea label="Or a private key" name="backup.remote.sftp.privateKey" rows={3} value={r.sftp.privateKey} onChange={(v) => sftp({ privateKey: v })} hint={r.sftp.privateKeySet ? 'A key is stored. Leave this empty to keep it. A new key or password replaces it.' : 'The whole file, without a passphrase.'} mono />
            <TextField label="Folder (optional)" name="backup.remote.sftp.folder" value={r.sftp.folder} onChange={(v) => sftp({ folder: v })} placeholder="/backups/wabby" hint="Made if it is not there. Without a slash in front it starts in the home folder of the user." mono />
          </>
        ) : null}
        {r.type ? <NumberField label="Keep there" suffix="copies" min={0} max={3650} hint="0 keeps every copy. Only copies made by Wabby are deleted." value={r.keep} onChange={(v) => set({ keep: v })} /> : null}
        {r.type === 'sftp' ? (
          <Field wide label="Key of the server" name="backup.remote.sftp.hostKey" hint={r.sftp.hostKey ? 'If the server shows another key, nothing is sent and you get an alert.' : 'Test the connection to see it.'}>
            {() => (r.sftp.hostKey ? <Code block>{r.sftp.hostKey}</Code> : <Status of="missing">Not accepted yet</Status>)}
          </Field>
        ) : null}
        {r.type ? (
          <>
            <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
              <div className="toggle-text basis-52">
                <div className="text-[14px] font-semibold">Try it before you rely on it</div>
                <p className="w-hint">Writes a small file, reads it back and deletes it.</p>
              </div>
              <Button icon={PlugZap} busy={test.isPending} onClick={() => (setWorks(false), test.mutate(r))}>Test the connection</Button>
            </div>
            {works ? <Notice tone="ok">The connection works. Save to use it.</Notice> : null}
            <SaveError error={test.error} />
            <Notice tone="warn">Keep the passphrase somewhere else too. Without it nobody can open the copies.</Notice>
          </>
        ) : null}
      </FormSection>
      <Dialog open={!!asked} onClose={() => setAsked(null)} icon={Server} tone={asked?.changed ? 'red' : 'cyan'} title={asked?.changed ? 'The server shows a different key' : 'Is this your server?'} footer={<><Button onClick={() => setAsked(null)}>Cancel</Button><Button variant={asked?.changed ? 'danger' : 'primary'} onClick={accept}>Accept this key</Button></>}>
        <div className="space-y-4">
          {asked?.changed ? <Notice tone="bad">This is not the key you accepted before. The server may have been set up again, or someone is between you and it. Nothing was sent. Accept it only if you know why it changed.</Notice> : null}
          <p>Compare this fingerprint with the one on the server. Your password is sent only after you accept the key.</p>
          <Code block>{asked?.fingerprint}</Code>
          <p className="w-hint">On the server: <Code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</Code> (or the file for another kind of key).</p>
        </div>
      </Dialog>
    </>
  )
}
