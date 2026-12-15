import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Download, FileUp, Info, Lock, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { del, get, post, put } from '../api'
import type { Certificate, Job, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, until, utc } from '../lib'
import { AccountSetupCard, RequestCertificateDialog } from '../certs'
import { JobDialog, keyTypeName } from '../parts'
import { Button, Card, Code, ConfirmDialog, DataTable, DefList, Dialog, EmptyState, FormErrors, Load, Notice, PageHeader, RowMenu, SaveError, Segmented, TextArea, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'
import { certKey, certLabel, certTone } from './Dashboard'

const sourceName = { acme: "Let's Encrypt", internal: 'Internal CA', imported: 'Imported' }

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
  const readFile = (f: File | undefined, key: 'certPem' | 'keyPem') => f?.text().then((t) => setPem((p) => ({ ...p, [key]: t })))
  const canExport = isAdmin && user.canExportCerts

  return (
    <>
      <PageHeader
        title="Certificates"
        description="Wabby requests and renews certificates for websites that use HTTPS. You can also request one yourself or import your own."
        actions={canWrite ? <><Button icon={FileUp} onClick={() => (doImport.reset(), setImp(true))}>Import</Button><Button variant="primary" icon={Plus} onClick={() => setRequest(true)}>Request certificate</Button></> : undefined}
      />
      {waiting ? <AccountSetupCard className="mb-4" /> : null}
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
                  <span className="block min-w-0">
                    <span className="font-mono text-[13px]" title={c.domains.join(', ')}>{c.domains[0]}{c.domains.length > 1 ? <span className="text-muted"> +{c.domains.length - 1}</span> : null}</span>
                    {c.lastError && c.status !== 'valid' ? <span className="mt-0.5 flex max-w-[46ch] items-start gap-1 text-[12px] text-bad"><AlertTriangle size={12} className="mt-0.5 shrink-0" aria-hidden /><span className="line-clamp-2">{c.lastError}</span></span> : null}
                  </span>
                ) },
                { key: 'src', header: 'From', cell: (c) => <span>{sourceName[c.source]}{c.source === 'acme' && c.challenge ? <span className="text-[12px] text-muted"> · {c.challenge}</span> : null}</span>, hideBelow: 'md' },
                { key: 'site', header: 'Used by', cell: (c) => { const s = sites.data?.find((x) => x.id === c.siteId); return s ? <Link to={`/sites/${s.id}`} className="hover:underline">{s.name}</Link> : <span className="text-muted">By domain name</span> }, hideBelow: 'lg' },
                { key: 'exp', header: 'Expires', sort: (c) => c.daysLeft ?? 99999, cell: (c) => (c.notAfter ? <span title={utc(c.notAfter)}>{fmtDate(c.notAfter).split(',').slice(0, 2).join(',')} <span className="text-muted">({c.daysLeft} days)</span></span> : '—') },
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

      <Dialog open={!!detail} onClose={() => setDetail(null)} title="Certificate" footer={<Button onClick={() => setDetail(null)}>Close</Button>}>
        {detail ? (
          <div className="space-y-4">
            {detail.lastError ? <Notice tone="bad" title="The last attempt failed">{detail.lastError}{detail.nextAttempt ? ` Next automatic attempt ${until(detail.nextAttempt)}.` : ''}</Notice> : null}
            <DefList items={[
              ['State', <Status of={certKey(detail)}>{certLabel(detail)}</Status>],
              ['Domains', <span className="font-mono text-[13px]">{detail.domains.join(', ')}</span>],
              ['From', sourceName[detail.source]],
              ['Issued by', detail.issuer || '—'],
              ['Key type', keyTypeName(detail.keyType)],
              ['Valid from', fmtDate(detail.notBefore)],
              ['Valid until', fmtDate(detail.notAfter)],
              ['Fingerprint (SHA-256)', detail.fingerprint ? <Code>{detail.fingerprint}</Code> : '—'],
              ['Last attempt', fmtDate(detail.lastAttempt)],
            ]} />
            {canWrite && detail.source !== 'imported' ? <Toggle label="Renew automatically" checked={detail.autoRenew} onChange={() => (setAuto.mutate(detail), setDetail({ ...detail, autoRenew: !detail.autoRenew }))} /> : null}
          </div>
        ) : null}
      </Dialog>

      <RequestCertificateDialog open={request} onClose={() => (setRequest(false), refresh())} />

      <Dialog open={imp} onClose={() => setImp(false)} title="Import a certificate" width={680} footer={<><Button onClick={() => setImp(false)}>Cancel</Button><Button variant="primary" busy={doImport.isPending} onClick={() => doImport.mutate()}>Import</Button></>}>
        <FormErrors error={doImport.error}>
          <div className="space-y-4">
            <TextField label="Name (optional)" value={pem.name} onChange={(v) => setPem({ ...pem, name: v })} />
            <TextArea label="Certificate with its chain (PEM)" name="certPem" mono rows={6} value={pem.certPem} onChange={(v) => setPem({ ...pem, certPem: v })} placeholder="-----BEGIN CERTIFICATE-----" />
            <input type="file" aria-label="Certificate file" accept=".pem,.crt,.cer,.txt" onChange={(e) => readFile(e.target.files?.[0], 'certPem')} className="text-[13px] text-muted" />
            <TextArea label="Private key (PEM, without a passphrase)" name="keyPem" mono rows={5} value={pem.keyPem} onChange={(v) => setPem({ ...pem, keyPem: v })} placeholder="-----BEGIN PRIVATE KEY-----" />
            <input type="file" aria-label="Key file" accept=".pem,.key,.txt" onChange={(e) => readFile(e.target.files?.[0], 'keyPem')} className="text-[13px] text-muted" />
            <p className="text-[12px] text-muted">The key is stored encrypted and is never shown again. Imported certificates are not renewed; import the new one before this one expires.</p>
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
