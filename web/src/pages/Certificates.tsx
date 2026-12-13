import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, FileUp, Info, Lock, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { del, get, post, put } from '../api'
import type { Certificate, Job, Site } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate, until, utc } from '../lib'
import { JobDialog, KEY_TYPES, KEY_TYPE_HINT, keyTypeName, useLookups } from '../parts'
import { Badge, Button, Card, Choice, Code, ConfirmDialog, DataTable, DefList, Dialog, EmptyState, FormErrors, ListField, Load, Notice, PageHeader, RowMenu, SaveError, SelectField, TextArea, TextField, Toggle, errText, useToast } from '../ui'
import { certLabel, certTone } from './Dashboard'

const sourceName = { acme: "Let's Encrypt", internal: 'Internal CA', imported: 'Imported' }

export default function Certificates() {
  const { canWrite, isAdmin, user } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const look = useLookups()
  const sites = useList<Site>('sites')
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 15000 })
  const [detail, setDetail] = useState<Certificate | null>(null)
  const [remove, setRemove] = useState<Certificate | null>(null)
  const [job, setJob] = useState<string | null>(null)
  const [request, setRequest] = useState(false)
  const [imp, setImp] = useState(false)
  const [req, setReq] = useState({ source: 'acme', domains: [] as string[], challenge: 'http-01', dnsProviderId: '', keyType: 'ec256', name: '' })
  const [pem, setPem] = useState({ name: '', certPem: '', keyPem: '' })
  const refresh = () => qc.invalidateQueries({ queryKey: ['certificates'] })
  const renew = useMutation({ mutationFn: (id: string) => post<Job>(`/certificates/${id}/renew`), onSuccess: (j) => (setJob(j.id), refresh()), onError: (e) => toast(errText(e), 'bad') })
  const doRequest = useMutation({ mutationFn: () => post<{ job: Job }>('/certificates/request', req), onSuccess: (r) => (setRequest(false), setJob(r.job.id), refresh()) })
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
        actions={canWrite ? <><Button icon={FileUp} onClick={() => (doImport.reset(), setImp(true))}>Import</Button><Button variant="primary" icon={Plus} onClick={() => (doRequest.reset(), setRequest(true))}>Request certificate</Button></> : undefined}
      />
      <Card pad={false}>
        <Load q={certs}>
          {(rows) => (
            <DataTable<Certificate>
              rows={rows}
              rowKey={(c) => c.id}
              search={(c) => c.domains.join(' ') + ' ' + c.name}
              onRowClick={setDetail}
              initialSort={{ key: 'exp', dir: 1 }}
              empty={<EmptyState icon={Lock} title="No certificates yet">Turn on HTTPS for a website and Wabby requests one within a minute of publishing.</EmptyState>}
              columns={[
                { key: 'dom', header: 'Domains', sort: (c) => c.domains[0] ?? '', cell: (c) => <span className="font-mono text-[13px]">{c.domains[0]}{c.domains.length > 1 ? <span className="text-muted"> +{c.domains.length - 1}</span> : null}</span> },
                { key: 'src', header: 'From', cell: (c) => <span>{sourceName[c.source]}{c.source === 'acme' && c.challenge ? <span className="text-[12px] text-muted"> · {c.challenge}</span> : null}</span>, hideBelow: 'md' },
                { key: 'site', header: 'Used by', cell: (c) => { const s = sites.data?.find((x) => x.id === c.siteId); return s ? <Link to={`/sites/${s.id}`} className="hover:underline">{s.name}</Link> : <span className="text-muted">By domain name</span> }, hideBelow: 'lg' },
                { key: 'exp', header: 'Expires', sort: (c) => c.daysLeft ?? 99999, cell: (c) => (c.notAfter ? <span title={utc(c.notAfter)}>{fmtDate(c.notAfter).split(',').slice(0, 2).join(',')} <span className="text-muted">({c.daysLeft} days)</span></span> : '—') },
                { key: 'renew', header: 'Renewal', cell: (c) => (c.source === 'imported' ? 'By hand' : c.autoRenew ? 'Automatic' : 'Off'), hideBelow: 'lg' },
                { key: 'st', header: 'State', cell: (c) => <Badge tone={certTone(c)} title={c.lastError}>{certLabel(c)}</Badge> },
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
          )}
        </Load>
      </Card>

      <Dialog open={!!detail} onClose={() => setDetail(null)} title="Certificate" footer={<Button onClick={() => setDetail(null)}>Close</Button>}>
        {detail ? (
          <div className="space-y-4">
            {detail.lastError ? <Notice tone="bad" title="The last attempt failed">{detail.lastError}{detail.nextAttempt ? ` Next automatic attempt ${until(detail.nextAttempt)}.` : ''}</Notice> : null}
            <DefList items={[
              ['State', <Badge tone={certTone(detail)}>{certLabel(detail)}</Badge>],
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

      <Dialog open={request} onClose={() => setRequest(false)} title="Request a certificate" width={640} footer={<><Button onClick={() => setRequest(false)}>Cancel</Button><Button variant="primary" busy={doRequest.isPending} onClick={() => doRequest.mutate()}>Request</Button></>}>
        <FormErrors error={doRequest.error}>
          <div className="space-y-4">
            <p className="text-[13px] text-muted">Websites with HTTPS get their certificate by themselves. Request one here only for a name that no website uses yet.</p>
            <Choice label="From" value={req.source as 'acme' | 'internal'} onChange={(v) => setReq({ ...req, source: v })} options={[{ value: 'acme', title: "Let's Encrypt", text: 'Trusted by every browser. The domain must be reachable or use DNS.' }, { value: 'internal', title: 'Internal CA', text: 'Issued at once. Devices must trust the Wabby CA.' }]} />
            <ListField label="Domains" name="domains" value={req.domains} onChange={(v) => setReq({ ...req, domains: v })} placeholder="app.example.com" />
            {req.source === 'acme' ? (
              <div className="grid gap-4 sm:grid-cols-2">
                <SelectField label="How the domain is checked" name="challenge" value={req.challenge} onChange={(v) => setReq({ ...req, challenge: v })} options={[{ value: 'http-01', label: 'HTTP (port 80)' }, { value: 'tls-alpn-01', label: 'TLS (port 443)' }, { value: 'dns-01', label: 'DNS provider' }]} />
                {req.challenge === 'dns-01' ? <SelectField label="DNS provider" name="dnsProviderId" value={req.dnsProviderId} onChange={(v) => setReq({ ...req, dnsProviderId: v })} options={look.dnsOptions} /> : null}
              </div>
            ) : null}
            <SelectField label="Key type" name="keyType" value={req.keyType} onChange={(v) => setReq({ ...req, keyType: v })} options={KEY_TYPES} hint={KEY_TYPE_HINT} />
            <SaveError error={doRequest.error} />
          </div>
        </FormErrors>
      </Dialog>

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
