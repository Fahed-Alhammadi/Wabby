import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Check, Download, FileUp, Info, Lock, Plus, RefreshCw, ShieldAlert, Timer, Trash2, Upload } from 'lucide-react'
import { del, get, post, put } from '../api'
import type { Certificate, Job, Site } from '../api'
import { useAuth, useList } from '../data'
import { cls, fmtDate, until } from '../lib'
import { AccountSetupCard, RequestCertificateDialog, Tile, TimeLeft, TimeRing, certSources, daysText, lifeLeft } from '../certs'
import { JobDialog, keyTypeName } from '../parts'
import { Button, Card, ConfirmDialog, CopyButton, DataTable, DefList, Dialog, EmptyState, FormErrors, Load, Metric, Notice, PageHeader, RowMenu, SaveError, Segmented, TextArea, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'
import { certKey, certLabel, certTone } from './Dashboard'

const sourceName = { acme: certSources.acme.name, internal: certSources.internal.name, imported: certSources.imported.name }
const checkedHow: Record<string, string> = { 'http-01': 'over HTTP', 'tls-alpn-01': 'over TLS', 'dns-01': 'through DNS' }

/** Four figures over the list: how many, which one runs out first, who renews, what is wrong. */
function Figures({ all }: { all: Certificate[] }) {
  const next = all.filter((c) => c.status === 'valid' && c.daysLeft !== null).sort((a, b) => a.daysLeft! - b.daysLeft!)[0]
  const auto = all.filter((c) => c.source !== 'imported' && c.autoRenew).length
  const bad = all.filter((c) => certTone(c) === 'bad').length, waiting = all.filter((c) => certTone(c) === 'info').length
  return (
    <div className="mb-5 grid grid-cols-2 gap-4 lg:grid-cols-4">
      <Metric label="Certificates" icon={Lock} value={all.length} hint={waiting ? `${waiting} not issued yet` : bad ? `${all.length - bad} in order` : 'All in order'} />
      <Metric label="Next to run out" icon={Timer} value={next ? daysText(next.daysLeft) : '—'} hint={next ? <span className="block truncate" title={next.domains[0]}>{next.domains[0]}</span> : 'None issued yet'} tone={next && certTone(next) === 'warn' ? 'warn' : undefined} />
      <Metric label="Renew by themselves" icon={RefreshCw} value={`${auto} / ${all.length}`} hint={auto === all.length ? 'Nothing to do by hand' : `${all.length - auto} by hand`} />
      <Metric label="Problems" icon={ShieldAlert} value={bad} hint={bad ? 'Open one to see why' : 'None'} tone={bad ? 'bad' : undefined} />
    </div>
  )
}

/** A PEM text: choose the file, drop it on the field, or paste it. */
function PemField({ label, name, rows, value, onChange, placeholder, fileLabel, accept }: { label: string; name: string; rows: number; value: string; onChange: (v: string) => void; placeholder: string; fileLabel: string; accept: string }) {
  const [over, setOver] = useState(false)
  const [from, setFrom] = useState('')
  const read = (f: File | undefined) => f?.text().then((t) => (onChange(t), setFrom(f.name)))
  return (
    <div
      className={cls('rounded-card border border-dashed p-4 transition-colors', over ? 'border-primary bg-primary/[0.08]' : 'border-muted/40')}
      onDragOver={(e) => e.dataTransfer.types.includes('Files') && (e.preventDefault(), setOver(true))}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => (setOver(false), e.dataTransfer.files.length ? (e.preventDefault(), read(e.dataTransfer.files[0])) : undefined)}
    >
      <TextArea label={label} name={name} mono rows={rows} value={value} onChange={(v) => (onChange(v), setFrom(''))} placeholder={placeholder} />
      <div className="mt-3 flex flex-wrap items-center gap-3">
        <label className="relative inline-flex h-8 cursor-pointer items-center gap-2 rounded-input border border-line bg-surface px-3 text-[13px] font-medium shadow-card hover:bg-raised has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent">
          <Upload size={15} aria-hidden />Choose a file
          <input type="file" aria-label={fileLabel} accept={accept} onChange={(e) => (read(e.target.files?.[0]), (e.target.value = ''))} className="sr-only" />
        </label>
        {from ? <span className="inline-flex min-w-0 items-center gap-1.5 text-[13px]"><Check size={15} className="shrink-0 text-ok" aria-hidden /><span className="truncate">{from}</span></span> : <span className="w-hint">Or drop it here, or paste the text.</span>}
      </div>
    </div>
  )
}

export default function Certificates() {
  const { canWrite, isAdmin, user } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const sites = useList<Site>('sites')
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 15000 })
  // The account is asked for here only when something waits for it. The request window asks by itself.
  const waiting = (sites.data ?? []).some((x) => x.data.enabled && x.data.tls.enabled && x.data.certMode === 'auto') || (certs.data ?? []).some((c) => c.source === 'acme' && c.status !== 'valid')
  const [detail, setDetail] = useState<Certificate | null>(null)
  const [remove, setRemove] = useState<Certificate | null>(null)
  const [job, setJob] = useState<string | null>(null)
  const [request, setRequest] = useState(false)
  const [imp, setImp] = useState(false)
  const [show, setShow] = useState<'all' | 'ok' | 'soon' | 'bad' | 'pending'>('all')
  const [pem, setPem] = useState({ name: '', certPem: '', keyPem: '' })
  const refresh = () => qc.invalidateQueries({ queryKey: ['certificates'] })
  const renew = useMutation({ mutationFn: (id: string) => post<Job>(`/certificates/${id}/renew`), onSuccess: (j) => (setJob(j.id), refresh()), onError: (e) => toast(errText(e), 'bad') })
  const doImport = useMutation({ mutationFn: () => post('/certificates/import', pem), onSuccess: () => (setImp(false), setPem({ name: '', certPem: '', keyPem: '' }), toast('Certificate imported. The engine uses it at once.'), refresh()) })
  const doRemove = useMutation({ mutationFn: (id: string) => del('/certificates/' + id), onSuccess: () => (setRemove(null), toast('Certificate deleted.'), refresh()) })
  const setAuto = useMutation({ mutationFn: (c: Certificate) => put(`/certificates/${c.id}`, { name: c.name, autoRenew: !c.autoRenew }), onSuccess: refresh, onError: (e) => toast(errText(e), 'bad') })
  const canExport = isAdmin && user.canExportCerts

  return (
    <>
      <PageHeader
        title="Certificates"
        description="Wabby requests and renews certificates for websites that use HTTPS. You can also request one yourself or import your own."
        actions={canWrite ? <><Button icon={FileUp} onClick={() => (doImport.reset(), setImp(true))}>Import</Button><Button variant="primary" icon={Plus} onClick={() => setRequest(true)}>Request certificate</Button></> : undefined}
      />
      {waiting ? <AccountSetupCard className="mb-5" /> : null}
      {certs.data?.length ? <Figures all={certs.data} /> : null}
      <Card pad={false}>
        <Load q={certs}>
          {(all) => {
            const kind = (c: Certificate) => { const t = certTone(c); return t === 'ok' ? 'ok' : t === 'warn' ? 'soon' : t === 'bad' ? 'bad' : 'pending' }
            const count = (k: string) => all.filter((c) => kind(c) === k).length
            const rows = show === 'all' ? all : all.filter((c) => kind(c) === show)
            return (
            <DataTable<Certificate>
              rows={rows}
              searchHint="Search domain, issuer or website"
              filters={{ 'All sources': c => sourceName[c.source] ?? c.source }}
              toolbar={all.length > 1 || show !== 'all' ? <Segmented small label="Show" value={show} onChange={setShow} options={[{ value: 'all', label: `All ${all.length}` }, { value: 'ok', label: `Valid ${count('ok')}` }, ...(count('pending') || show === 'pending' ? [{ value: 'pending' as const, label: 'Pending ' + count('pending') }] : []), { value: 'soon', label: `Expiring ${count('soon')}` }, { value: 'bad', label: `Problems ${count('bad')}` }]} /> : undefined}
              rowKey={(c) => c.id}
              search={(c) => [...c.domains,c.name,sourceName[c.source],sites.data?.find(s => s.id === c.siteId)?.name].join(' ')}
              onRowClick={setDetail}
              initialSort={{ key: 'exp', dir: 1 }}
              empty={all.length ? <div className="p-8 text-center text-muted">No certificate in this group.</div> : <EmptyState icon={Lock} title="No certificates yet" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setRequest(true)}>Request certificate</Button> : undefined}>Turn on HTTPS for a website and Wabby requests one within a minute of publishing. Or request one here, for example a wildcard that several websites share.</EmptyState>}
              columns={[
                { key: 'dom', header: 'Domains', sort: (c) => c.domains[0] ?? '', cell: (c) => (
                  <span className="flex min-w-0 items-center gap-3">
                    <Tile icon={certSources[c.source].icon} tone={certSources[c.source].tone} />
                    <span className="min-w-0">
                      <span className="font-data block font-semibold" title={c.domains.join(', ')}>{c.domains[0]}{c.domains.length > 1 ? <span className="font-normal text-muted"> +{c.domains.length - 1}</span> : null}</span>
                      <span className="w-hint block">{sourceName[c.source]}{c.source === 'acme' && c.challenge ? `, ${checkedHow[c.challenge] ?? c.challenge}` : ''}</span>
                      {c.notAfter ? <span className={cls('block text-[13px] font-medium tnum md:hidden', certTone(c) === 'warn' && 'text-warn', certTone(c) === 'bad' && 'text-bad')}>{daysText(c.daysLeft)}{(c.daysLeft ?? 0) > 0 ? ' left' : ''}</span> : null}
                      {c.lastError && c.status !== 'valid' ? <span className="mt-0.5 flex max-w-[46ch] items-start gap-1 text-[13px] text-bad"><AlertTriangle size={13} className="mt-[3px] shrink-0" aria-hidden /><span className="line-clamp-2">{c.lastError}</span></span> : null}
                    </span>
                  </span>
                ) },
                { key: 'site', header: 'Used by', cell: (c) => { const s = sites.data?.find((x) => x.id === c.siteId); return s ? <Link to={`/sites/${s.id}`} className="hover:underline">{s.name}</Link> : <span className="whitespace-nowrap text-muted">By domain name</span> }, hideBelow: 'lg' },
                { key: 'exp', header: 'Time left', sort: (c) => c.daysLeft ?? 99999, cell: (c) => <TimeLeft cert={c} />, hideBelow: 'md', width: '230px' },
                { key: 'renew', header: 'Renewal', cell: (c) => (c.source === 'imported' ? 'By hand' : c.autoRenew ? 'Automatic' : 'Off'), hideBelow: 'lg' },
                { key: 'st', header: 'State', cell: (c) => <Status of={certKey(c)} title={c.lastError}>{certLabel(c)}</Status> },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (c) => (
                    <RowMenu items={[
                      { label: 'Details', icon: Info, onClick: () => setDetail(c) },
                      { label: c.status === 'failed' || c.status === 'pending' ? 'Try again now' : 'Renew now', icon: RefreshCw, onClick: () => renew.mutate(c.id), hidden: !canWrite || c.source === 'imported' },
                      { label: 'Download with private key', icon: Download, onClick: () => window.open(`/api/v1/certificates/${c.id}/export`), hidden: !canExport || c.status !== 'valid' },
                      { label: 'Delete', icon: Trash2, danger: true, onClick: () => (doRemove.reset(), setRemove(c)), hidden: !canWrite },
                    ]} />
                  ),
                },
              ]}
            />
            )
          }}
        </Load>
      </Card>

      <Dialog open={!!detail} onClose={() => setDetail(null)} title="Certificate" icon={Lock} description={detail ? `From ${sourceName[detail.source]}` : undefined} width={620} footer={<Button onClick={() => setDetail(null)}>Close</Button>}>
        {detail ? (
          <div className="space-y-5">
            {detail.lastError ? <Notice tone="bad" title="The last attempt failed">{detail.lastError}{detail.nextAttempt ? ` Next automatic attempt ${until(detail.nextAttempt)}.` : ''}</Notice> : null}
            <div className="flex flex-wrap items-center gap-5 rounded-card border border-line bg-raised/40 p-4">
              {detail.notAfter ? <TimeRing share={lifeLeft(detail)} tone={(detail.daysLeft ?? 0) <= 0 ? 'bad' : (detail.daysLeft ?? 0) <= 14 ? 'warn' : 'ok'} value={Math.max(0, detail.daysLeft ?? 0)} unit={detail.daysLeft === 1 ? 'day left' : 'days left'} /> : <Tile icon={certSources[detail.source].icon} tone={certSources[detail.source].tone} />}
              <div className="min-w-0 flex-1 basis-52">
                <ul className="font-data mb-2.5 space-y-0.5 text-[16px] leading-6 font-semibold break-all" aria-label="Domains">{detail.domains.map((d) => <li key={d}>{d}</li>)}</ul>
                <Status of={certKey(detail)}>{certLabel(detail)}</Status>
              </div>
            </div>
            {canWrite && detail.source !== 'imported' ? <div className="rounded-card border border-line px-4 py-3.5"><Toggle label="Renew automatically" checked={detail.autoRenew} onChange={() => (setAuto.mutate(detail), setDetail({ ...detail, autoRenew: !detail.autoRenew }))} /></div> : null}
            <DefList items={[
              ['Issued by', detail.issuer || '—'],
              ['Valid from', fmtDate(detail.notBefore)],
              ['Valid until', fmtDate(detail.notAfter)],
              ['Last attempt', fmtDate(detail.lastAttempt)],
              ['Key type', keyTypeName(detail.keyType)],
            ]} />
            {detail.fingerprint ? (
              <div>
                <div className="mb-2 flex items-center justify-between gap-3"><span className="text-[13.5px] font-medium">Fingerprint (SHA-256)</span><CopyButton text={detail.fingerprint} /></div>
                <p className="rounded-input bg-raised/60 px-3.5 py-2.5 font-mono text-[12.5px] leading-5 break-all">{detail.fingerprint}</p>
              </div>
            ) : null}
          </div>
        ) : null}
      </Dialog>

      <RequestCertificateDialog open={request} onClose={() => (setRequest(false), refresh())} />

      <Dialog open={imp} onClose={() => setImp(false)} title="Import a certificate" icon={FileUp} tone="blue" description="Wabby does not renew it. Import the new one before this one runs out." width={680} footer={<><Button onClick={() => setImp(false)}>Cancel</Button><Button variant="primary" busy={doImport.isPending} onClick={() => doImport.mutate()}>Import</Button></>}>
        <FormErrors error={doImport.error}>
          <div className="space-y-4">
            <PemField label="Certificate with its chain (PEM)" name="certPem" rows={5} value={pem.certPem} onChange={(v) => setPem((p) => ({ ...p, certPem: v }))} placeholder="-----BEGIN CERTIFICATE-----" fileLabel="Certificate file" accept=".pem,.crt,.cer,.txt" />
            <PemField label="Private key (PEM, without a passphrase)" name="keyPem" rows={4} value={pem.keyPem} onChange={(v) => setPem((p) => ({ ...p, keyPem: v }))} placeholder="-----BEGIN PRIVATE KEY-----" fileLabel="Key file" accept=".pem,.key,.txt" />
            <TextField label="Name (optional)" value={pem.name} onChange={(v) => setPem({ ...pem, name: v })} />
            <p className="flex items-center gap-2 text-[13px] text-muted"><Lock size={14} className="shrink-0" aria-hidden />The key is stored encrypted and is never shown again.</p>
            <SaveError error={doImport.error} />
          </div>
        </FormErrors>
      </Dialog>

      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete certificate?" name={remove?.domains.join(', ')} busy={doRemove.isPending} error={doRemove.error} onConfirm={() => remove && doRemove.mutate(remove.id)}>
        Visitors of these domains get a certificate warning until another certificate covers them.
      </ConfirmDialog>
      <JobDialog id={job} title="Certificate request" onClose={() => (setJob(null), refresh())} />
    </>
  )
}
