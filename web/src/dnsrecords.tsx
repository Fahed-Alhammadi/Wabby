import { useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Cloud, House, KeyRound, CloudCog, Layers, Signpost } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { ApiError, del, get, post, put } from './api'
import type { DNSOverview, DNSPlace, DNSPlaceState, DNSProvider, DNSRecord, Site, UnifiSite } from './api'
import { useAuth, useList } from './data'
import { cls, fmtDate } from './lib'
import { Badge, Button, Choice, Dialog, FormErrors, FormSection, LinkButton, NumberField, Notice, SaveError, SecretField, SelectField, TextField, Toggle, errText, useToast } from './ui'

// DNS records of UniFi (the names at home) and Cloudflare (the names on the internet). They are kept there:
// a change acts at once and is no part of the draft.

export const places: Record<DNSPlace, { title: string; service: string; icon: LucideIcon; tone: 'blue' | 'orange' }> = {
  home: { title: 'At home', service: 'UniFi', icon: House, tone: 'blue' },
  internet: { title: 'On the internet', service: 'Cloudflare', icon: Cloud, tone: 'orange' },
}
export const bothPlaces: DNSPlace[] = ['home', 'internet']

export function useDNS(enabled = true) {
  return useQuery({ queryKey: ['dns', 'records'], queryFn: () => get<DNSOverview>('/dns/records'), staleTime: 30000, retry: false, enabled })
}

// ---- what a record says ----

const typeWords: Record<string, string> = { FORWARD: 'Forward' }
const typeTone: Record<string, string> = { A: 'blue', AAAA: 'cyan', CNAME: 'purple', MX: 'teal', TXT: 'slate', SRV: 'amber', FORWARD: 'orange' }

export function TypeBadge({ type, className }: { type: string; className?: string }) {
  const ink = `var(--tone-${typeTone[type] ?? 'slate'}-ink)`
  return (
    <span className={cls('inline-flex h-[22px] min-w-[52px] shrink-0 items-center justify-center rounded-md border px-1.5 text-[12px] leading-none font-semibold', className)}
      style={{ color: ink, borderColor: `color-mix(in srgb, ${ink} 30%, transparent)`, background: `color-mix(in srgb, ${ink} 12%, transparent)` }}>
      {typeWords[type] ?? type}
    </span>
  )
}

export const canProxy = (type: string) => type === 'A' || type === 'AAAA' || type === 'CNAME'
export const recordText = (r: DNSRecord) => (r.type === 'MX' ? `${r.value} (priority ${r.priority})` : r.type === 'SRV' ? `${r.value}:${r.port}` : r.value)

export function ttlText(seconds: number): string {
  if (!seconds) return 'Automatic'
  const [n, unit] = seconds % 86400 === 0 ? [seconds / 86400, 'day'] : seconds % 3600 === 0 ? [seconds / 3600, 'hour'] : seconds % 60 === 0 ? [seconds / 60, 'minute'] : [seconds, 'second']
  return `${n} ${unit}${n === 1 ? '' : 's'}`
}

/** The record for all names (*) that answers for a name without a record of its own. */
export function wildcardFor(name: string, place: DNSPlace, records: DNSRecord[]): DNSRecord | undefined {
  return records.find((r) => r.place === place && r.enabled && canProxy(r.type) && r.name.startsWith('*.') && name !== r.name && name.endsWith(r.name.slice(1)))
}

/** Where most websites of Wabby point to, with records of these types. New records start with that. */
export function usualTarget(d: DNSOverview, place: DNSPlace, types: string[], notFor = ''): string {
  const own = new Set(d.names.map((n) => n.name))
  const count = new Map<string, number>()
  for (const r of d.records) {
    if (r.place === place && types.includes(r.type) && own.has(r.name) && r.value !== notFor) count.set(r.value, (count.get(r.value) ?? 0) + 1)
  }
  const best = [...count].sort((a, b) => b[1] - a[1])[0]?.[0] ?? ''
  // Somebody who opened the console at the IP address of the server is looking at that address.
  if (!best && place === 'home' && types.includes('A') && /^\d+\.\d+\.\d+\.\d+$/.test(location.hostname) && !location.hostname.startsWith('127.')) return location.hostname
  return best
}

const targetType = (v: string) => (/^\d+\.\d+\.\d+\.\d+$/.test(v) ? 'A' : v.includes(':') ? 'AAAA' : 'CNAME')

/** What a new name would point to: what the others do, an address or a name. */
function suggested(d: DNSOverview, place: DNSPlace, names: string[]): string {
  const best = usualTarget(d, place, ['A', 'CNAME'], names[0])
  // A name cannot point to itself, and UniFi takes no CNAME for all names (*).
  return names.includes(best) || (place === 'home' && names.some((n) => n.startsWith('*.'))) ? usualTarget(d, place, ['A']) : best
}

/** Whether a record at home leads to an address, itself or through the name it points to. */
export function leadsTo(d: DNSOverview, r: DNSRecord, address: string): boolean {
  return !!address && r.place === 'home' && canProxy(r.type) && (r.value === address || (r.type === 'CNAME' && d.records.some((x) => x.place === 'home' && x.type === 'A' && x.name === r.value && x.value === address)))
}

const blank = (place: DNSPlace): DNSRecord => ({ place, id: '', type: 'A', name: '', value: '', ttl: place === 'home' ? 300 : 0, priority: 10, weight: 0, port: 443, proxied: false, comment: '', enabled: true })

// ---- saving ----

function useRecords() {
  const qc = useQueryClient()
  const refresh = () => qc.invalidateQueries({ queryKey: ['dns'] })
  return { refresh, add: (r: DNSRecord) => post<DNSRecord>('/dns/records', r), change: (was: DNSRecord, record: DNSRecord) => post<DNSRecord>('/dns/records/change', { was, record }), remove: (was: DNSRecord) => post('/dns/records/delete', { was }) }
}

/** One change from a list, such as the switch for the proxy, with a way back. */
export function useQuickChange() {
  const api = useRecords()
  const toast = useToast()
  return useMutation({
    mutationFn: (v: { was: DNSRecord; next: DNSRecord; text: string }) => api.change(v.was, v.next),
    onSuccess: (now, v) => toast(v.text, 'ok', { label: 'Undo', onClick: () => void api.change(now, v.was).then(() => toast('Changed back.'), (e) => toast(errText(e), 'bad')).finally(api.refresh) }),
    onError: (e) => toast(errText(e), 'bad'),
    onSettled: api.refresh,
  })
}

// ---- add and edit ----

const types: Record<DNSPlace, string[]> = { home: ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'SRV', 'FORWARD'], internet: ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'SRV'] }
const valueWords: Record<string, [label: string, example: string]> = {
  A: ['IPv4 address', '192.168.1.20'], AAAA: ['IPv6 address', '2001:db8::20'], CNAME: ['Points to this name', 'example.com'], MX: ['Mail server', 'mail.example.com'],
  TXT: ['Text', 'v=spf1 -all'], SRV: ['Server', 'server.example.com'], FORWARD: ['DNS server that answers', '192.168.1.53'],
}

/** `next` is a change to start with, when it needs a look before it is saved. */
export type RecordStart = { record?: DNSRecord; next?: DNSRecord; place?: DNSPlace | 'both'; name?: string }

export function RecordDialog({ start, data, onClose }: { start: RecordStart | null; data: DNSOverview; onClose: () => void }) {
  // Every opening is a fresh form, as in EditDialog.
  const opening = useRef(0)
  const last = useRef<RecordStart | null>(null)
  if (start !== last.current) {
    last.current = start
    if (start) opening.current++
  }
  return start ? <RecordForm key={opening.current} start={start} data={data} onClose={onClose} /> : null
}

function RecordForm({ start, data, onClose }: { start: RecordStart; data: DNSOverview; onClose: () => void }) {
  const was = start.record
  const api = useRecords()
  const toast = useToast()
  const open = bothPlaces.filter((p) => data[p].connected)
  const first = start.place ?? (open.length === 2 ? 'both' : open[0] ?? 'home')
  const [place, setPlace] = useState<DNSPlace | 'both'>(was?.place ?? first)
  const [r, setR] = useState<DNSRecord>(() => {
    if (was) return { comment: '', ...(start.next ?? was) }
    const at = first === 'internet' ? 'internet' : 'home'
    const value = start.name ? (first === 'both' ? usualTarget(data, at, ['A']) : suggested(data, at, [start.name])) : ''
    return { ...blank(at), name: start.name ?? '', value, type: value ? targetType(value) : 'A' }
  })
  const [value2, setValue2] = useState(() => (start.name && first === 'both' ? usualTarget(data, 'internet', ['A']) : ''))
  const [half, setHalf] = useState(false) // added at home, and Cloudflare refused
  const [asking, setAsking] = useState(false)
  const set = (p: Partial<DNSRecord>) => setR((x) => ({ ...x, ...p }))
  const [began] = useState(() => JSON.stringify([r, value2]))
  const both = place === 'both'
  const atHome = place !== 'internet'
  const onNet = place !== 'home'
  const proxied = onNet && canProxy(r.type) && r.proxied

  const save = useMutation({
    mutationFn: async () => {
      if (was) return api.change(was, r)
      if (!both) return api.add({ ...r, place, ttl: place === 'home' && !canProxy(r.type) ? 0 : r.ttl })
      if (!half) {
        await api.add({ ...r, place: 'home', proxied: false })
        setHalf(true)
      }
      return api.add({ ...r, place: 'internet', value: value2 }).catch((e) => {
        // The address on the internet has a field of its own.
        throw e instanceof ApiError ? new ApiError(e.status, e.code, e.message, e.fields.map((f) => (f.field === 'value' ? { ...f, field: 'value2' } : f))) : e
      })
    },
    onSuccess: (now) => {
      if (was) toast(`Saved at ${places[was.place].service}.`, 'ok', { label: 'Undo', onClick: () => void api.change(now, was).then(() => toast('Changed back.'), (e) => toast(errText(e), 'bad')).finally(api.refresh) })
      else toast(both ? `${now.name} was added in both places.` : `${now.name} was added at ${places[now.place].service}.`)
      onClose()
    },
    onSettled: api.refresh,
  })
  const choose = (p: DNSPlace | 'both') => {
    setPlace(p)
    const list = p === 'both' ? ['A', 'AAAA', 'CNAME'] : types[p]
    set({ ...(list.includes(r.type) ? {} : { type: 'A' }), ttl: p === 'home' ? r.ttl || 300 : p === 'both' ? 300 : 0 })
  }
  const offered = was ? [] : both ? ['A', 'AAAA', 'CNAME'] : types[place]
  const console_ = data.names.some((x) => x.kind === 'console' && x.name === was?.name)
  const [valueLabel, example] = valueWords[r.type] ?? ['Value', '']
  const quick = (at: DNSPlace, now: string, use: (v: string) => void) => {
    const v = usualTarget(data, at, [r.type], r.name)
    return v && v !== now ? <button type="button" className="min-h-7 text-[13px] font-semibold text-primary-ink hover:underline" onClick={() => use(v)}>{at === 'home' && r.type === 'A' ? `Use Wabby, ${v}` : `As your other websites, ${v}`}</button> : null
  }
  const ttls = [...new Set([...(atHome ? [] : [0]), 300, 3600, 86400, r.ttl])].filter((x) => atHome || x === 0 || x >= 60).sort((a, b) => a - b)
  const changes = was ? diff(was, r) : []
  const at = place === 'both' ? { service: '', icon: Layers, tone: 'purple' as const } : places[place]
  return (
    <>
      <Dialog drawer open onClose={onClose} width={560} icon={at.icon} tone={at.tone} dirty={JSON.stringify([r, value2]) !== began}
        title={was ? 'Edit record' : 'Add record'} description={was ? `${was.type} record at ${at.service}` : undefined}
        footer={<>
          {was ? <Button variant="danger" className="mr-auto" onClick={() => setAsking(true)}>Delete</Button> : null}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" busy={save.isPending} disabled={!!was && !changes.length} onClick={() => save.mutate()}>{was ? 'Save now' : both ? 'Add both' : 'Add record'}</Button>
        </>}>
        <FormErrors error={save.error}>
          <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); if (!save.isPending && (!was || changes.length)) save.mutate() }}>
            <button type="submit" hidden />
            {console_ ? <Notice tone="warn" title="You reach this console with this name">With a wrong address you can no longer open Wabby by its name.</Notice> : null}
            {half ? <Notice tone="ok" title="The record at home was added">Only the one at Cloudflare is missing.</Notice> : null}
            {!was && open.length > 1 ? (
              <fieldset disabled={half}>
                <Choice label="Where" columns={3} value={place} onChange={choose} options={[
                  { value: 'home', icon: House, title: 'At home', text: 'UniFi' }, { value: 'internet', icon: Cloud, title: 'Internet', text: 'Cloudflare' }, { value: 'both', icon: Layers, title: 'Both', text: 'Same name' },
                ]} />
              </fieldset>
            ) : null}
            {was ? null : (
              <fieldset disabled={half}>
                <legend className="field-label mb-2 text-[13.5px]">Type</legend>
                <div role="radiogroup" aria-label="Type" className="flex flex-wrap gap-1.5">
                  {offered.map((t) => (
                    <button key={t} type="button" role="radio" aria-checked={r.type === t} onClick={() => set({ type: t, value: '' })}
                      className={cls('h-9 rounded-full border px-3.5 text-[13px] font-semibold', r.type === t ? 'border-primary-ink' : 'border-(--w-field-line) bg-field hover:border-(--w-field-hover)')}>
                      {t === 'FORWARD' ? 'Forward domain' : t}
                    </button>
                  ))}
                </div>
              </fieldset>
            )}
            <TextField label={r.type === 'FORWARD' ? 'Domain' : 'Name'} name="name" disabled={half} value={r.name} onChange={(name) => set({ name })} placeholder={r.type === 'SRV' ? '_sip._tcp.example.com' : 'app.example.com'} mono spellCheck={false} autoCapitalize="none" autoFocus={!was && !start.name}
              hint={r.type === 'SRV' ? 'Starts with the service and its protocol.' : undefined} />
            {half ? null : (
              <div>
                <TextField label={both ? `${valueLabel} at home` : valueLabel} name="value" value={r.value} onChange={(value) => set({ value })} placeholder={example} mono={r.type !== 'TXT'} spellCheck={false} autoCapitalize="none" />
                {canProxy(r.type) ? quick(atHome ? 'home' : 'internet', r.value, (value) => set({ value })) : null}
              </div>
            )}
            {both ? (
              <div>
                <TextField label={`${valueLabel} on the internet`} name="value2" value={value2} onChange={setValue2} placeholder={r.type === 'A' ? '203.0.113.10' : example} mono spellCheck={false} autoCapitalize="none" />
                {quick('internet', value2, setValue2)}
              </div>
            ) : null}
            {r.type === 'MX' ? <NumberField label="Priority" name="priority" hint="The lowest number is tried first." value={r.priority} onChange={(priority) => set({ priority })} min={0} max={65535} /> : null}
            {r.type === 'SRV' ? (
              <div className="grid gap-4 sm:grid-cols-3">
                <NumberField label="Port" name="port" value={r.port} onChange={(port) => set({ port })} min={0} max={65535} />
                <NumberField label="Priority" name="priority" value={r.priority} onChange={(priority) => set({ priority })} min={0} max={65535} />
                <NumberField label="Weight" name="weight" value={r.weight} onChange={(weight) => set({ weight })} min={0} max={65535} />
              </div>
            ) : null}
            {(atHome && !canProxy(r.type)) || (proxied && !atHome) ? null : (
              <SelectField label="Devices remember it for" name="ttl" value={String(r.ttl)} onChange={(v) => set({ ttl: Number(v) })} options={ttls.map((x) => ({ value: String(x), label: ttlText(x) }))} />
            )}
            {onNet && canProxy(r.type) ? <Toggle label="Cloudflare proxy" hint="Hides your home address from visitors. Turn it off for large uploads, and for services that are not a website." checked={r.proxied} onChange={(v) => set({ proxied: v })} /> : null}
            {proxied && !data.trustsCloudflare ? <UntoldCloudflare /> : null}
            {place === 'home' ? <Toggle label="Active" hint="Off keeps the record in UniFi, but nobody gets an answer." checked={r.enabled} onChange={(enabled) => set({ enabled })} /> : null}
            {onNet ? <TextField label="Comment (optional)" name="comment" hint="Kept at Cloudflare. Only members of your account see it." value={r.comment ?? ''} onChange={(comment) => set({ comment })} maxLength={500} /> : null}
            {changes.length ? (
              <div>
                <div className="field-label mb-2 text-[13.5px]">What changes</div>
                <dl className="divide-y divide-line rounded-card border border-line">
                  {changes.map(([label, before, after]) => (
                    <div key={label} className="grid grid-cols-[88px_minmax(0,1fr)] gap-3 px-3.5 py-2.5">
                      <dt className="text-muted">{label}</dt>
                      <dd className="break-words"><del className="block text-bad">{before}</del><ins className="block font-semibold text-ok no-underline">{after}</ins></dd>
                    </div>
                  ))}
                </dl>
              </div>
            ) : null}
            {atHome && !half ? <p className="w-hint">Names at home may not answer for a second or two after you save.</p> : null}
            <SaveError error={save.error} />
          </form>
        </FormErrors>
      </Dialog>
      <DeleteRecord record={asking ? was ?? null : null} data={data} onClose={() => setAsking(false)} onDeleted={onClose} />
    </>
  )
}

/** Without this Wabby takes Cloudflare itself for the visitor of a proxied website. */
export const UntoldCloudflare = () => (
  <Notice tone="warn" title="Add Cloudflare to the proxies in front of Wabby first" actions={<LinkButton small to="/settings/engine">Open settings</LinkButton>}>
    Until then Wabby takes Cloudflare for the visitor, and one ban or rate limit can shut out everybody.
  </Notice>
)

function diff(a: DNSRecord, b: DNSRecord): [string, string, string][] {
  const out: [string, string, string][] = []
  const add = (label: string, x: string, y: string) => x !== y && out.push([label, x || 'Empty', y || 'Empty'])
  const onOff = (v: boolean) => (v ? 'On' : 'Off')
  add('Name', a.name, b.name.trim())
  add('Points to', a.value, b.value.trim())
  if (a.type === 'MX' || a.type === 'SRV') add('Priority', String(a.priority), String(b.priority))
  if (a.type === 'SRV') { add('Port', String(a.port), String(b.port)); add('Weight', String(a.weight), String(b.weight)) }
  if (!b.proxied) add('Remember', ttlText(a.ttl), ttlText(b.ttl))
  if (a.place === 'home') add('Active', onOff(a.enabled), onOff(b.enabled))
  else { add('Proxy', onOff(a.proxied), onOff(b.proxied)); add('Comment', a.comment ?? '', (b.comment ?? '').trim()) }
  return out
}

export function DeleteRecord({ record: r, data, onClose, onDeleted }: { record: DNSRecord | null; data: DNSOverview; onClose: () => void; onDeleted?: () => void }) {
  const api = useRecords()
  const toast = useToast()
  const remove = useMutation({
    mutationFn: (x: DNSRecord) => api.remove(x),
    onSuccess: (_, x) => {
      toast(`Deleted ${x.name} at ${places[x.place].service}.`, 'ok', { label: 'Undo', onClick: () => void api.add(x).then(() => toast(`${x.name} is back.`), (e) => toast(errText(e), 'bad')).finally(api.refresh) })
      onClose()
      onDeleted?.()
    },
    onSettled: api.refresh,
  })
  useEffect(() => { if (r) remove.reset() }, [r]) // eslint-disable-line
  if (!r) return null
  const kind = data.names.find((n) => n.name === r.name)?.kind
  return (
    <Dialog open onClose={onClose} title="Delete this record?" icon={Signpost} tone="red" width={480} footer={<>
      <Button onClick={onClose}>Cancel</Button>
      <Button variant="primary" className="!bg-(--tone-red) !text-white [--w-glow:var(--tone-red)]" busy={remove.isPending} onClick={() => remove.mutate(r)}>Delete record</Button>
    </>}>
      <div className="space-y-4">
        <p className="flex items-center gap-2.5"><TypeBadge type={r.type} /><span className="min-w-0 font-semibold break-words">{r.name}</span></p>
        {kind === 'console' && canProxy(r.type) ? <Notice tone="warn" title="You reach this console with this name">Without the record you can no longer open Wabby by its name.</Notice> : null}
        <p className="text-muted">{places[r.place].title} this name stops working at once{canProxy(r.type) ? '' : ' for its purpose'}.{kind ? ' The website stays in Wabby.' : ''}</p>
        {remove.error ? <SaveError error={remove.error} /> : null}
      </div>
    </Dialog>
  )
}

// ---- connect ----

type Seen = { address: string; certificate: { fingerprint: string; trusted: boolean; name?: string; subject: string; endsAt: string } }
const pairs = (hex: string) => (hex.toUpperCase().match(/../g) ?? []).join(':')

export function ConnectDialog({ place, data, onClose }: { place: DNSPlace | null; data: DNSOverview; onClose: () => void }) {
  if (!place) return null
  return place === 'home' ? <ConnectUnifi state={data.home} onClose={onClose} /> : <ConnectCloudflare state={data.internet} onClose={onClose} />
}

function useDisconnect(place: DNSPlace, onClose: () => void) {
  const api = useRecords()
  const toast = useToast()
  return useMutation({
    mutationFn: () => del('/dns/' + (place === 'home' ? 'unifi' : 'cloudflare')),
    onSuccess: () => { toast(`${places[place].service} is disconnected. Its records stay there.`); onClose() },
    onError: (e) => toast(errText(e), 'bad'),
    onSettled: api.refresh,
  })
}

function ConnectUnifi({ state, onClose }: { state: DNSPlaceState; onClose: () => void }) {
  const api = useRecords()
  const toast = useToast()
  const [address, setAddress] = useState(state.address ?? '')
  const [apiKey, setKey] = useState('')
  const [siteId, setSite] = useState(state.siteId ?? '')
  const [seen, setSeen] = useState<Seen | null>(null)
  const sites = useQuery({ queryKey: ['dns', 'sites'], queryFn: () => get<UnifiSite[]>('/dns/unifi/sites'), enabled: state.connected && !state.error, retry: false })
  const off = useDisconnect('home', onClose)
  const connect = useMutation({
    mutationFn: async (trusted: Seen | null) => {
      const now = trusted ?? await post<Seen>('/dns/unifi/look', { address })
      // A certificate that nobody vouches for, and that was not compared before: the key waits.
      const known = state.connected && now.address === state.address && now.certificate.fingerprint === state.fingerprint
      if (!trusted && !now.certificate.trusted && !known) return now
      await put('/dns/unifi', { address: now.address, apiKey, siteId: now.address === state.address ? siteId : '', fingerprint: now.certificate.trusted ? '' : now.certificate.fingerprint })
      return null
    },
    onSuccess: (now) => {
      setSeen(now)
      if (now) return
      toast(state.connected ? 'Saved.' : 'UniFi is connected.')
      api.refresh()
      onClose()
    },
  })
  const same = address.trim().replace(/\/+$/, '') === state.address
  return (
    <Dialog open onClose={onClose} width={540} icon={House} tone="blue" title={state.connected ? 'UniFi' : 'Connect UniFi'} description="Names inside your home network"
      footer={<>
        {state.connected && !seen ? <Button variant="danger" className="mr-auto" busy={off.isPending} onClick={() => off.mutate()}>Disconnect</Button> : null}
        <Button onClick={seen ? () => setSeen(null) : onClose}>{seen ? 'Back' : 'Cancel'}</Button>
        <Button variant="primary" busy={connect.isPending} onClick={() => connect.mutate(seen)}>{seen ? 'Trust and connect' : state.connected ? 'Save' : 'Connect'}</Button>
      </>}>
      <FormErrors error={connect.error}>
        {seen ? (
          <div className="space-y-5">
            <Notice tone="warn" title={state.connected && same ? 'UniFi shows another certificate than before' : 'Is this your UniFi?'}>
              {state.connected && same ? 'That is normal after UniFi was set up again or its certificate was renewed. If not, somebody may stand in between. ' : ''}{seen.certificate.name ? 'Its certificate is for a name, not for this address. ' : 'No certificate authority vouches for it, which is usual for UniFi. '}Your key is sent only after you trust it, and never to another certificate.
            </Notice>
            {seen.certificate.name ? (
              <Notice tone="info" title={`Better: use its name, ${seen.certificate.name}`} actions={<Button small onClick={() => { setAddress(`https://${seen.certificate.name}${new URL(seen.address).port ? ':' + new URL(seen.address).port : ''}`); setSeen(null) }}>Use this name</Button>}>
                There is nothing to compare then, and Wabby stays connected when the certificate is renewed.
              </Notice>
            ) : null}
            <dl className="divide-y divide-line rounded-card border border-line">
              {[['Address', seen.address], ['Name in it', seen.certificate.subject || 'None'], ['Valid until', fmtDate(seen.certificate.endsAt)], ['Fingerprint (SHA-256)', pairs(seen.certificate.fingerprint)]].map(([k, v]) => (
                <div key={k} className="px-3.5 py-2.5"><dt className="text-[13px] text-muted">{k}</dt><dd className={cls('break-all', k.startsWith('Finger') && 'font-mono text-[12.5px] leading-5')}>{v}</dd></div>
              ))}
            </dl>
            <SaveError error={connect.error} />
          </div>
        ) : (
          <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); connect.mutate(null) }}>
            <button type="submit" hidden />
            {state.error ? <Notice tone="bad" title={state.error} /> : null}
            <Notice tone="warn" title="This key can change your whole UniFi network, not only DNS">UniFi has no smaller one. Wabby keeps it encrypted and uses it only for DNS records.</Notice>
            <TextField label="Address of UniFi" name="address" value={address} onChange={setAddress} placeholder="https://192.168.1.1" mono autoFocus={!state.connected} spellCheck={false} autoCapitalize="none" hint="UniFi Network 10.1 or newer." />
            <SecretField label="API key" name="apiKey" isSet={state.connected && same} value={apiKey} onChange={setKey} hint={state.connected && same ? undefined : 'In UniFi: Settings, Integrations, Create New API Key.'} />
            {sites.data && sites.data.length > 1 && same ? <SelectField label="Network" name="siteId" value={siteId} onChange={setSite} options={sites.data.map((s) => ({ value: s.id, label: s.name }))} /> : null}
            <SaveError error={connect.error} />
          </form>
        )}
      </FormErrors>
    </Dialog>
  )
}

function ConnectCloudflare({ state, onClose }: { state: DNSPlaceState; onClose: () => void }) {
  const api = useRecords()
  const toast = useToast()
  const providers = useList<DNSProvider>('dns-providers')
  const have = (providers.data ?? []).filter((p) => p.data.type === 'cloudflare')
  const [picked, setPicked] = useState<'old' | 'new' | ''>(state.connected ? (state.providerId ? 'old' : 'new') : '')
  const how = picked || (have.length ? 'old' : 'new')
  const [providerId, setProvider] = useState(state.providerId ?? '')
  const [token, setToken] = useState('')
  const off = useDisconnect('internet', onClose)
  const connect = useMutation({
    mutationFn: () => put<{ zones: unknown[] }>('/dns/cloudflare', how === 'old' ? { providerId: providerId || have[0]?.id } : { token }),
    onSuccess: (x) => {
      toast(`Cloudflare is connected, with ${x.zones.length} ${x.zones.length === 1 ? 'domain' : 'domains'}.`)
      api.refresh()
      onClose()
    },
  })
  return (
    <Dialog open onClose={onClose} width={540} icon={Cloud} tone="orange" title={state.connected ? 'Cloudflare' : 'Connect Cloudflare'} description="Names of your domains on the internet"
      footer={<>
        {state.connected ? <Button variant="danger" className="mr-auto" busy={off.isPending} onClick={() => off.mutate()}>Disconnect</Button> : null}
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="primary" busy={connect.isPending} onClick={() => connect.mutate()}>{state.connected ? 'Save' : 'Connect'}</Button>
      </>}>
      <FormErrors error={connect.error}>
        <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); connect.mutate() }}>
          <button type="submit" hidden />
          {state.error ? <Notice tone="bad" title={state.error} /> : null}
          {have.length ? (
            <Choice label="Token" value={how} onChange={setPicked} options={[{ value: 'old', icon: CloudCog, title: 'Use the one you have', text: 'From DNS providers, as for certificates' }, { value: 'new', icon: KeyRound, title: 'Another token', text: 'Only for DNS records' }]} />
          ) : null}
          {how === 'old' && have.length > 1 ? <SelectField label="DNS provider" value={providerId || have[0].id} onChange={setProvider} options={have.map((p) => ({ value: p.id, label: p.name }))} /> : null}
          {how === 'new' ? <SecretField label="API token" name="token" value={token} onChange={setToken} placeholder={state.connected && !state.providerId ? 'Stored. Type a new one to replace it.' : ''} hint="At Cloudflare, make a token with the template Edit zone DNS, limited to your domains." /> : null}
          <SaveError error={connect.error} />
        </form>
      </FormErrors>
    </Dialog>
  )
}

// ---- records of a new website ----

export type SiteRecords = { home: boolean; internet: boolean; homeTarget: string | null; internetTarget: string | null; proxied: boolean }
export const noSiteRecords: SiteRecords = { home: true, internet: false, homeTarget: null, internetTarget: null, proxied: false }


/** What would be made for a website, and what stands in the way, for each place. */
export function siteRecordPlan(d: DNSOverview | undefined, domains: string[], v: SiteRecords) {
  const plan = (place: DNSPlace) => {
    const typed = place === 'home' ? v.homeTarget : v.internetTarget
    const none = { place, usable: false, target: typed ?? '', make: [] as DNSRecord[], there: [] as string[], foreign: [] as string[] }
    if (!d?.[place].connected || d[place].error) return none
    const there: string[] = [], foreign: string[] = [], free: string[] = []
    for (const raw of domains) {
      const name = raw.toLowerCase()
      if (d.records.some((r) => r.place === place && r.name === name && canProxy(r.type)) || wildcardFor(name, place, d.records)) there.push(name)
      else if (place === 'internet' && !d.internet.zones?.some((z) => name === z.name || name.endsWith('.' + z.name))) foreign.push(name)
      else free.push(name)
    }
    const usual = suggested(d, place, free)
    const target = (typed ?? usual).trim()
    const make = target ? free.map((name) => ({ ...blank(place), type: targetType(target), name, value: target, proxied: place === 'internet' && v.proxied })) : []
    return { place, usable: free.length > 0, target: typed ?? usual, make, there, foreign }
  }
  return { home: plan('home'), internet: plan('internet') }
}

export const plannedRecords = (d: DNSOverview | undefined, site: Site, v: SiteRecords): DNSRecord[] => {
  const p = siteRecordPlan(d, site.domains, v)
  return [...(v.home ? p.home.make : []), ...(v.internet ? p.internet.make : [])]
}

export function SiteRecordFields({ domains, value: v, onChange }: { domains: string[]; value: SiteRecords; onChange: (v: SiteRecords) => void }) {
  const { isAdmin } = useAuth()
  const q = useDNS(isAdmin)
  const d = q.data
  const p = useMemo(() => siteRecordPlan(d, domains, v), [d, domains, v])
  if (!isAdmin || !d || !(d.home.connected || d.internet.connected)) return null
  const row = (place: DNSPlace) => {
    const s = d[place], x = p[place], label = `${places[place].title}, ${places[place].service}`
    if (!s.connected) return null
    if (s.error) return <div key={place}><Notice tone="warn" title={`${places[place].service}: ${s.error}`}>No record is made there.</Notice></div>
    if (!x.usable) return <div key={place} className="flex flex-wrap items-center gap-x-3 gap-y-1"><span className="font-semibold">{label}</span>{x.foreign.length ? <span className="text-muted">{x.foreign.join(', ')} {x.foreign.length === 1 ? 'is' : 'are'} not in your Cloudflare account.</span> : <Badge tone="ok">Has a record already</Badge>}</div>
    const on = v[place]
    return [
      <Toggle key={place} label={label} hint={on && x.make.length ? x.make.map((r) => `${r.name} points to ${r.value}`).join(', ') + '.' : place === 'internet' ? 'People on the internet can then find this website.' : 'Devices in your network can then find this website.'} checked={on} onChange={(c) => onChange({ ...v, [place]: c })} />,
      on ? <TextField key={place + 't'} label={place === 'home' ? 'Wabby at home' : 'Your home on the internet'} hint={place === 'home' ? 'The address of Wabby, or a name that leads to it.' : 'Its IP address, or a name that leads to it.'} value={x.target} onChange={(t) => onChange({ ...v, [place === 'home' ? 'homeTarget' : 'internetTarget']: t })} placeholder={place === 'home' ? '192.168.1.10' : 'example.com'} mono spellCheck={false} /> : null,
      on && place === 'internet' ? <Toggle key="proxy" label="Through the Cloudflare proxy" hint="Hides your home address from visitors. Turn it off for large uploads or video." checked={v.proxied} onChange={(proxied) => onChange({ ...v, proxied })} /> : null,
      on && place === 'internet' && v.proxied && !d.trustsCloudflare ? <UntoldCloudflare key="told" /> : null,
    ]
  }
  return (
    <FormSection title="DNS records" icon={Signpost} tone="purple" description="Wabby makes these when you publish the website.">
      {row('home')}
      {row('internet')}
    </FormSection>
  )
}
