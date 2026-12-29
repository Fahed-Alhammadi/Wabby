import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Archive, CalendarClock, CloudUpload, Download, FileQuestion, FolderSearch, HardDrive, History, Plus, RotateCcw, ShieldCheck, Trash2, Upload, UserRound } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { CategoryIcon } from '../CategoryIcon'
import { del, get, post, upload } from '../api'
import type { Job } from '../api'
import { ago, fmtBytes, fmtDate, utc } from '../lib'
import { JobDialog } from '../parts'
import { Button, Card, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, LinkButton, Load, Metric, Notice, PageHeader, RowMenu, SaveError, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'

type Backup = { id: string; createdAt: string; file: string; size: number; checksum: string; kind: string; note: string; includes: string; version: string; verifiedAt: string; missing: boolean }
const kindLabel: Record<string, string> = { manual: 'By hand', scheduled: 'Scheduled', uploaded: 'Uploaded', found: 'Found in the folder' }
const kindIcon: Record<string, LucideIcon> = { manual: UserRound, scheduled: CalendarClock, uploaded: Upload, found: FolderSearch }
const checked = (b: Backup, not = 'Not yet') => (b.missing ? <Status of="fileMissing" /> : b.verifiedAt ? <Status of="verified" title={utc(b.verifiedAt)} /> : <Status of="notVerified">{not}</Status>)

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
      // The console checks this too, but a wrong file should not travel there first.
      if ((await f.slice(0, 8).text()) !== 'WABBYBK1') throw new Error('This is not a Wabby backup file.')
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
  const here = list.data?.filter((b) => !b.missing) ?? []
  const gone = (list.data?.length ?? 0) - here.length
  const newest = here.reduce<Backup | undefined>((a, b) => (!a || b.createdAt > a.createdAt ? b : a), undefined)
  const schedule = settings.data?.backup
  const to = copies.data
  const busy = doVerify.isPending || doRestore.isPending
  const error = doVerify.error ?? doRestore.error
  return (
    <>
      <PageHeader
        title="Backups"
        description="Everything needed to bring Wabby back, encrypted with a passphrase. A backup holds the configuration, users, certificates with their keys, the internal CA and, if you choose, the website files."
        actions={<>
          <input ref={file} type="file" accept=".wbk" hidden onChange={(e) => e.target.files?.[0] && send(e.target.files[0])} />
          <Button icon={Upload} busy={pct !== null} onClick={() => file.current?.click()}>{pct !== null ? `${pct}%` : 'Upload a backup'}</Button>
          <Button variant="primary" icon={Plus} onClick={() => (doCreate.reset(), setCreate(true))}>Back up now</Button>
        </>}
      />
      {restarting ? <div className="mb-5"><Notice tone="ok" title="Restore prepared">{restarting}</Notice></div> : null}
      {list.data?.length ? (
        <div className="mb-5 grid grid-cols-2 gap-4 lg:grid-cols-4">
          <Metric label="Latest backup" icon={History} value={newest ? ago(newest.createdAt) : '—'} hint={newest ? fmtDate(newest.createdAt) : undefined} />
          <Metric label="Available backups" icon={Archive} value={here.length} tone={gone ? 'bad' : undefined} hint={gone ? `${gone} missing` : undefined} />
          <Metric label="Storage used" icon={HardDrive} value={fmtBytes(here.reduce((sum, b) => sum + b.size, 0))} />
          <Metric label="Awaiting verification" icon={FileQuestion} value={here.filter((b) => !b.verifiedAt).length} hint="Verify a backup before you rely on it." />
        </div>
      ) : null}
      {schedule ? (
        <ul className="w-rows mb-5 overflow-hidden rounded-card border border-line bg-surface shadow-card">
          <li>
            <CategoryIcon icon={CalendarClock} tone={schedule.enabled ? 'indigo' : 'slate'} variant="metric" />
            <div className="min-w-0 flex-1">
              <div className="font-semibold">{schedule.enabled ? 'Daily backup' : 'Scheduled backups are off'}</div>
              <div className="w-hint">{schedule.enabled ? `Every day at ${String(schedule.hour).padStart(2, '0')}:00 (server time). The newest ${schedule.keep} are kept.` : 'Let Wabby make one every day, so you do not have to remember it.'}</div>
            </div>
            <LinkButton small to="/settings/backups">{schedule.enabled ? 'Change' : 'Set up'}</LinkButton>
          </li>
          <li>
            <CategoryIcon icon={CloudUpload} tone={!to?.configured ? 'slate' : to.lastError ? 'amber' : 'cyan'} variant="metric" />
            <div className="min-w-0 flex-1">
              <div className="font-semibold">{to?.configured ? <>Scheduled backups are copied to <span className="font-data break-all">{to.place}</span></> : 'No copy at another place'}</div>
              <div className="w-hint">{to?.configured ? (to.lastSuccess ? `Last copy: ${fmtDate(to.lastSuccess)}.` : 'Nothing was copied yet. The next scheduled backup is the first.') : 'A backup on the same disk does not survive that disk. Copy it to another machine.'}</div>
              {to?.configured && to.lastError ? <div className="mt-1 flex items-start gap-1.5 text-[13px] text-warn"><AlertTriangle size={14} className="mt-[3px] shrink-0" aria-hidden />Latest problem: {to.lastError}</div> : null}
            </div>
            <LinkButton small to="/settings/backups">{to?.configured ? 'Change' : 'Set up'}</LinkButton>
          </li>
        </ul>
      ) : null}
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
                { key: 'when', header: 'Made', sort: b => b.createdAt, cell: (b) => (
                  <span className="flex items-center gap-3">
                    <CategoryIcon icon={kindIcon[b.kind] ?? Archive} tone={b.missing ? 'slate' : 'indigo'} variant="metric" />
                    <span className="min-w-0"><span className="block font-semibold whitespace-nowrap" title={utc(b.createdAt)}>{fmtDate(b.createdAt)}</span><span className="w-hint block">{[kindLabel[b.kind] ?? b.kind, b.note].filter(Boolean).join(' · ')}<span className="@min-[620px]/list:hidden"> · {fmtBytes(b.size)}</span></span><span className="mt-1.5 block @min-[620px]/list:hidden">{checked(b, 'Not checked')}</span></span>
                  </span>
                ) },
                { key: 'inc', header: 'Contains', cell: (b) => <span className="inline-block first-letter:uppercase">{b.includes}</span>, hideBelow: 'md' },
                { key: 'size', header: 'Size', align: 'right', sort: b => b.size, cell: (b) => fmtBytes(b.size), hideBelow: 'md' },
                { key: 'ver', header: 'Checked', cell: (b) => checked(b), hideBelow: 'md' },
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

      <Dialog open={create} onClose={() => setCreate(false)} title="Back up now" icon={Archive} description="Made in the background, in the backup folder." footer={<><Button onClick={() => setCreate(false)}>Cancel</Button><Button variant="primary" busy={doCreate.isPending} onClick={() => doCreate.mutate()}>Create backup</Button></>}>
        <FormErrors error={doCreate.error}>
          <div className="space-y-5">
            <TextField label={stored ? 'Passphrase (empty uses the stored one)' : 'Passphrase'} name="passphrase" type="password" autoComplete="new-password" hint="Without it the backup cannot be opened, and a lost passphrase cannot be recovered. At least 12 characters." value={form.passphrase} onChange={(v) => setForm({ ...form, passphrase: v })} />
            <Toggle label="Include the website files" hint="Files in folders that Wabby manages. Folders you mounted yourself are never included." checked={form.includeSites} onChange={(v) => setForm({ ...form, includeSites: v })} />
            <TextField label="Note (optional)" value={form.note} onChange={(v) => setForm({ ...form, note: v })} placeholder="Before the update" maxLength={200} />
            <SaveError error={doCreate.error} />
          </div>
        </FormErrors>
      </Dialog>
      <Dialog open={!!act} onClose={close} title={act?.what === 'restore' ? 'Restore this backup' : 'Verify this backup'} icon={act?.what === 'restore' ? RotateCcw : ShieldCheck} tone={act?.what === 'restore' ? 'amber' : 'green'} footer={<><Button onClick={close}>Cancel</Button><Button variant={act?.what === 'restore' ? 'danger' : 'primary'} busy={busy} disabled={act?.what === 'restore' && confirm !== 'RESTORE'} onClick={() => (act?.what === 'restore' ? doRestore.mutate() : doVerify.mutate())}>{act?.what === 'restore' ? 'Restore' : 'Verify'}</Button></>}>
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
