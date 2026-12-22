import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Archive, Download, Plus, RotateCcw, ShieldCheck, Trash2, Upload } from 'lucide-react'
import { del, get, post, upload } from '../api'
import type { Job } from '../api'
import { fmtBytes, fmtDate, utc } from '../lib'
import { JobDialog } from '../parts'
import { Badge, Button, Card, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, Load, Notice, PageHeader, RowMenu, SaveError, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'

type Backup = { id: string; createdAt: string; file: string; size: number; checksum: string; kind: string; note: string; includes: string; version: string; verifiedAt: string; missing: boolean }
const kindLabel: Record<string, string> = { manual: 'By hand', scheduled: 'Scheduled', uploaded: 'Uploaded', found: 'Found in the folder' }

type Copies = { configured: boolean; place: string; lastSuccess: string; lastError: string; copies: { backupId: string; status: string; attempts: number; error: string; uploadedAt: string }[] }

export default function Backups() {
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['backups'], queryFn: () => get<Backup[]>('/backups') })
  const copies = useQuery({ queryKey: ['backups', 'copies'], queryFn: () => get<Copies>('/backups/copies') })
  const settings = useQuery({ queryKey: ['settings'], queryFn: () => get<any>('/settings') })
  const stored = !!settings.data?.backup.passphraseSet
  const [create, setCreate] = useState(false)
  const [form, setForm] = useState({ passphrase: '', note: '', includeSites: true })
  const [job, setJob] = useState<string | null>(null)
  const [act, setAct] = useState<{ b: Backup; what: 'verify' | 'restore' } | null>(null)
  const [pass, setPass] = useState('')
  const [confirm, setConfirm] = useState('')
  const [remove, setRemove] = useState<Backup | null>(null)
  const [restarting, setRestarting] = useState<string | null>(null)
  const [pct, setPct] = useState<number | null>(null)
  const file = useRef<HTMLInputElement>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['backups'] })
  const doCreate = useMutation({ mutationFn: () => post<Job>('/backups', form), onSuccess: (j) => (setCreate(false), setForm({ passphrase: '', note: '', includeSites: true }), setJob(j.id)) })
  const doVerify = useMutation({ mutationFn: () => post<{ createdAt: string; version: string; sites: number }>(`/backups/${act!.b.id}/verify`, { passphrase: pass }), onSuccess: (r) => (toast(`The backup is complete and readable (made ${fmtDate(r.createdAt)} with Wabby ${r.version}).`), close(), refresh()) })
  const doRestore = useMutation({ mutationFn: () => post<{ restarting: boolean; message: string }>(`/backups/${act!.b.id}/restore`, { passphrase: pass, confirm }), onSuccess: (r) => (close(), setRestarting(r.restarting ? 'Wabby is restarting with the restored data. Sign in again in a few seconds; your password is the one from the backup.' : r.message + ' Restart the console to apply it.')) })
  const doRemove = useMutation({ mutationFn: (id: string) => del('/backups/' + id), onSuccess: () => (setRemove(null), refresh(), toast('Backup deleted.')) })
  const close = () => (setAct(null), setPass(''), setConfirm(''))
  const send = async (f: File) => {
    setPct(0)
    try {
      await upload('POST', '/backups/upload', f, setPct)
      toast('Backup file added. Verify it with its passphrase before you rely on it.')
      refresh()
    } catch (e) {
      toast(errText(e), 'bad')
    } finally {
      setPct(null)
      if (file.current) file.current.value = ''
    }
  }
  const busy = doVerify.isPending || doRestore.isPending
  const error = doVerify.error ?? doRestore.error
  return (
    <>
      <PageHeader
        title="Backups"
        description="A backup holds the configuration, users, certificates with their keys, the internal CA and, if you choose, the website files. Every backup is encrypted with a passphrase."
        actions={<>
          <input ref={file} type="file" accept=".wbk" hidden onChange={(e) => e.target.files?.[0] && send(e.target.files[0])} />
          <Button icon={Upload} busy={pct !== null} onClick={() => file.current?.click()}>{pct !== null ? `${pct}%` : 'Upload a backup'}</Button>
          <Button variant="primary" icon={Plus} onClick={() => (doCreate.reset(), setCreate(true))}>Back up now</Button>
        </>}
      />
      {!!list.data?.length && (
        <div className="mb-4 flex flex-wrap items-center gap-x-8 gap-y-3 rounded-card border border-line bg-surface px-5 py-4">
          <div><div className="text-[12px] text-muted">Available backups</div><b>{list.data.filter(b => !b.missing).length}</b></div>
          <div><div className="text-[12px] text-muted">Storage used</div><b>{fmtBytes(list.data.reduce((sum,b) => b.missing ? sum : sum + b.size, 0))}</b></div>
          <div><div className="text-[12px] text-muted">Awaiting verification</div><b>{list.data.filter(b => !b.verifiedAt && !b.missing).length}</b></div>
          {list.data.some(b => b.missing) && <Badge tone="bad">{list.data.filter(b => b.missing).length} missing</Badge>}
          <Link className="ml-auto text-primary-ink" to="/settings/backups">Backup schedule →</Link>
        </div>
      )}
      {copies.data?.configured ? (
        <div className="mb-4">
          <Notice tone={copies.data.lastError ? 'warn' : 'info'} title={<>Scheduled backups are copied to <span className="font-mono text-[13px] break-all">{copies.data.place}</span></>} actions={<Link to="/settings/backups" className="text-[13px] font-medium text-primary-ink hover:underline">Change</Link>}>
            {copies.data.lastSuccess ? <>Last copy: {fmtDate(copies.data.lastSuccess)}.</> : 'Nothing was copied yet. The next scheduled backup is the first.'}
            {copies.data.lastError ? <span className="block">Latest problem: {copies.data.lastError}</span> : null}
          </Notice>
        </div>
      ) : null}
      {restarting ? <div className="mb-4"><Notice tone="ok" title="Restore prepared">{restarting}</Notice></div> : null}
      {settings.data && !settings.data.backup.enabled ? <div className="mb-4"><Notice tone="info" title="Scheduled backups are off" actions={<Link to="/settings/backups" className="text-[13px] font-medium text-primary-ink hover:underline">Set up</Link>}>Turn on a daily backup under Settings, Backups. Copy backups to another machine as well: a backup on the same disk does not survive that disk.</Notice></div> : null}
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Backup>
              rows={rows}
              searchHint="Search notes or contents"
              search={b => [b.note,b.includes,kindLabel[b.kind]].join(' ')}
              filters={{ 'All kinds': b => kindLabel[b.kind] ?? b.kind, 'All checks': b => b.missing ? 'File missing' : b.verifiedAt ? 'Verified' : 'Not verified' }}
              rowKey={(b) => b.id}
              empty={<EmptyState icon={Archive} title="No backups yet" action={<Button variant="primary" icon={Plus} onClick={() => setCreate(true)}>Back up now</Button>}>Make one before larger changes and before every update.</EmptyState>}
              columns={[
                { key: 'when', header: 'Made', sort: b => b.createdAt, cell: (b) => <span title={utc(b.createdAt)}>{fmtDate(b.createdAt)}</span> },
                { key: 'kind', header: 'Kind', cell: (b) => kindLabel[b.kind] ?? b.kind, hideBelow: 'md' },
                { key: 'inc', header: 'Contains', cell: (b) => <span>{b.includes}{b.note ? <span className="block text-[12px] text-muted">{b.note}</span> : null}</span> },
                { key: 'size', header: 'Size', align: 'right', sort: b => b.size, cell: (b) => fmtBytes(b.size) },
                { key: 'ver', header: 'Checked', cell: (b) => (b.missing ? <Status of="fileMissing" /> : b.verifiedAt ? <Status of="verified" title={utc(b.verifiedAt)} /> : <Status of="notVerified">Not yet</Status>) },
                ...(copies.data?.configured || copies.data?.copies.length ? [{
                  key: 'copy', header: 'Copy', hideBelow: 'md' as const,
                  cell: (b: Backup) => {
                    const c = copies.data?.copies.find((x) => x.backupId === b.id)
                    if (!c || c.status === 'deleted') return <span className="text-muted">–</span>
                    return <Status of={c.status === 'done' ? 'copied' : c.status === 'failed' ? 'failed' : 'copyWaiting'} title={c.error || (c.uploadedAt ? utc(c.uploadedAt) : undefined)} />
                  },
                }] : []),
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (b) => <RowMenu items={[
                    { label: 'Verify', icon: ShieldCheck, onClick: () => (doVerify.reset(), setAct({ b, what: 'verify' })), hidden: b.missing },
                    { label: 'Download', icon: Download, onClick: () => window.open(`/api/v1/backups/${b.id}/download`), hidden: b.missing },
                    { label: 'Restore', icon: RotateCcw, onClick: () => (doRestore.reset(), setAct({ b, what: 'restore' })), hidden: b.missing },
                    { label: 'Delete', icon: Trash2, danger: true, onClick: () => (doRemove.reset(), setRemove(b)) },
                  ]} />,
                },
              ]}
            />
          )}
        </Load>
      </Card>

      <Dialog open={create} onClose={() => setCreate(false)} title="Back up now" footer={<><Button onClick={() => setCreate(false)}>Cancel</Button><Button variant="primary" busy={doCreate.isPending} onClick={() => doCreate.mutate()}>Create backup</Button></>}>
        <FormErrors error={doCreate.error}>
          <div className="space-y-4">
            <TextField label={stored ? 'Passphrase (empty uses the stored one)' : 'Passphrase'} name="passphrase" type="password" autoComplete="new-password" hint="At least 12 characters. Without it the backup cannot be opened: there is no way to recover a lost passphrase." value={form.passphrase} onChange={(v) => setForm({ ...form, passphrase: v })} />
            <Toggle label="Include the website files" hint="Files in folders that Wabby manages. Folders you mounted yourself are never included." checked={form.includeSites} onChange={(v) => setForm({ ...form, includeSites: v })} />
            <TextField label="Note (optional)" value={form.note} onChange={(v) => setForm({ ...form, note: v })} placeholder="Before the update" />
            <SaveError error={doCreate.error} />
          </div>
        </FormErrors>
      </Dialog>
      <Dialog open={!!act} onClose={close} title={act?.what === 'restore' ? 'Restore this backup' : 'Verify this backup'} footer={<><Button onClick={close}>Cancel</Button><Button variant={act?.what === 'restore' ? 'danger' : 'primary'} busy={busy} disabled={act?.what === 'restore' && confirm !== 'RESTORE'} onClick={() => (act?.what === 'restore' ? doRestore.mutate() : doVerify.mutate())}>{act?.what === 'restore' ? 'Restore' : 'Verify'}</Button></>}>
        <FormErrors error={error}>
          <div className="space-y-4">
            {act?.what === 'restore' ? (
              <Notice tone="warn" title="This replaces everything Wabby has now">The configuration, users, certificates{act.b.includes.includes('files') || act.b.includes.includes('site') ? ', website files' : ''} and history are replaced by the state from {fmtDate(act.b.createdAt)}. Wabby restarts, and the engine keeps serving with its current configuration until the restored one is applied.</Notice>
            ) : <p className="text-muted">Reads the whole backup from {fmtDate(act?.b.createdAt)} and checks every part, without changing anything.</p>}
            <TextField label={stored ? 'Passphrase (empty uses the stored one)' : 'Passphrase of this backup'} name="passphrase" type="password" autoComplete="off" value={pass} onChange={setPass} autoFocus />
            {act?.what === 'restore' ? <TextField label="Type RESTORE to confirm" value={confirm} onChange={setConfirm} autoComplete="off" /> : null}
            <SaveError error={error} />
          </div>
        </FormErrors>
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete backup?" name={remove ? fmtDate(remove.createdAt) : ''} busy={doRemove.isPending} error={doRemove.error} onConfirm={() => remove && doRemove.mutate(remove.id)}>The file is removed from the backup folder. This cannot be undone.</ConfirmDialog>
      <JobDialog id={job} title="Backup" onClose={() => (setJob(null), refresh())} />
    </>
  )
}
