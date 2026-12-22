import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bot, CodeXml, ListFilter, Copy, Gauge, Globe2, Pencil, Plus, Save, ShieldCheck, SlidersHorizontal, Trash2, Upload, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { del, get, put, upload } from '../api'
import type { GeoInfo, Profile, RateLimit, Res, Site } from '../api'
import { invalidateConfig, useAuth, useEngine, useList, useSave } from '../data'
import { clone } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { SubNav } from '../shell'
import {
  Badge, Button, Card, Segmented, CountryField, DataTable, EmptyState, FormErrors, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, SaveError, SelectField,
  Tabs, TextField, Toggle, errText, useToast,
} from '../ui'
import { Status } from '../status'
import { CustomRules } from '../customrules'

export const blankProfile: Profile = {
  name: '',
  waf: { mode: 'detect', paranoiaLevel: 1, inboundThreshold: 5, disabledRules: [], exclusions: [], bodyLimitBytes: 1048576, oversizeAction: 'skip' },
  rateLimits: [], maxConnsPerIp: 0,
  bots: { mode: 'off', blockAiCrawlers: false, blockScanners: true, blockEmptyUa: false, deny: [], allow: [] },
  geo: { mode: 'off', countries: [], unknown: 'allow' },
  headers: { contentTypeOptions: true, referrerPolicy: 'strict-origin-when-cross-origin', frameOptions: 'SAMEORIGIN', csp: '', cspReportOnly: false, permissionsPolicy: '', cors: null },
  autoBan: null,
  responses: { hideServer: false, hideErrors: false, inspect: 'off', inspectLimitBytes: 0 },
}

type Section = 'waf' | 'rules' | 'rates' | 'bots' | 'geo' | 'headers'
const modeBadge = (m: string) => <Status of={m === 'block' ? 'protected' : m === 'detect' ? 'watching' : 'unprotected'} />

function RateLimits({ value, onChange }: { value: RateLimit[]; onChange: (v: RateLimit[]) => void }) {
  const set = (i: number, p: Partial<RateLimit>) => onChange(value.map((r, j) => (j === i ? { ...r, ...p } : r)))
  return (
    <div className="space-y-3">
      {value.length === 0 ? <p className="text-muted">No rate limits in this profile.</p> : null}
      {value.map((r, i) => (
        <div key={i} className="rounded-card border border-line p-3">
          <div className="flex gap-2">
            <TextField label="Name" value={r.name ?? ''} onChange={(v) => set(i, { name: v })} placeholder="Sign-in page" className="min-w-0 flex-1" />
            <div className="pt-5"><IconButton icon={X} label="Remove limit" onClick={() => onChange(value.filter((_, j) => j !== i))} /></div>
          </div>
          <div className="mt-3 grid gap-3 sm:grid-cols-4">
            <NumberField label="Requests" min={1} value={r.requests} onChange={(v) => set(i, { requests: v })} />
            <NumberField label="Per" suffix="s" min={1} value={r.windowSec} onChange={(v) => set(i, { windowSec: v })} />
            <NumberField label="Burst allowed" min={0} value={r.burst} onChange={(v) => set(i, { burst: v })} />
            <SelectField label="Counted per" value={r.key} onChange={(v) => set(i, { key: v })} options={[{ value: 'ip', label: 'Visitor address' }, { value: 'ip_path', label: 'Visitor and path' }, { value: 'site', label: 'Whole website' }]} />
          </div>
          <div className="mt-3 grid gap-3 sm:grid-cols-3">
            <TextField label="Only paths starting with" value={r.pathPrefix ?? ''} onChange={(v) => set(i, { pathPrefix: v })} placeholder="/login" mono />
            <TextField label="Only methods" hint="For example POST. Empty means all." value={(r.methods ?? []).join(' ')} onChange={(v) => set(i, { methods: v.toUpperCase().split(/[\s,]+/).filter(Boolean) })} mono />
            <SelectField label="When exceeded" value={r.action} onChange={(v) => set(i, { action: v })} options={[{ value: 'reject', label: 'Refuse (429)' }, { value: 'log', label: 'Only record' }]} />
          </div>
          <p className="mt-2 text-[12px] text-muted">In effect: {r.requests} request{r.requests === 1 ? '' : 's'} every {r.windowSec} s{r.burst ? `, with up to ${r.burst} extra in a short burst` : ''}, per {r.key === 'ip' ? 'visitor' : r.key === 'ip_path' ? 'visitor and path' : 'website'}{r.pathPrefix ? ` on ${r.pathPrefix}…` : ''}.</p>
        </div>
      ))}
      <Button small icon={Plus} onClick={() => onChange([...value, { name: '', key: 'ip', requests: 60, windowSec: 60, burst: 20, pathPrefix: '', methods: [], action: 'reject' }])}>Add limit</Button>
    </div>
  )
}

export function ProfileSection({ section, value: p, set }: { section: Section; value: Profile; set: (patch: Partial<Profile>) => void }) {
  const waf = (x: Partial<Profile['waf']>) => set({ waf: { ...p.waf, ...x } })
  const bots = (x: Partial<Profile['bots']>) => set({ bots: { ...p.bots, ...x } })
  const geo = (x: Partial<Profile['geo']>) => set({ geo: { ...p.geo, ...x } })
  const hdr = (x: Partial<Profile['headers']>) => set({ headers: { ...p.headers, ...x } })
  const rs = { hideServer: false, hideErrors: false, inspect: 'off', inspectLimitBytes: 0, ...p.responses }
  const resp = (x: Partial<typeof rs>) => set({ responses: { ...rs, ...x } })
  if (section === 'rules') {
    return <CustomRules value={p.customRules} onChange={(customRules) => set({ customRules })} hitKey={p.id ? `profile:${p.id}` : undefined} />
  }
  if (section === 'waf') {
    return (
      <div className="space-y-4">
        <div>
          <h3 className="mb-2 font-semibold">Web application firewall (OWASP Core Rule Set)</h3>
          <Segmented label="Web application firewall (OWASP Core Rule Set)" value={p.waf.mode as 'off' | 'detect' | 'block'} onChange={(mode) => waf({ mode })}
            options={[{value:'off',label:'Off'}, {value:'detect',label:'Monitor'}, {value:'block',label:'Block'}]} />
          <p className="mt-2 text-[13px] text-muted">{p.waf.mode === 'block' ? 'Refuse matching requests.' : p.waf.mode === 'detect' ? 'Log matches without blocking requests.' : 'Rules are inactive.'}</p>
        </div>
        {p.waf.mode !== 'off' ? (
          <>
            {p.waf.mode === 'block' ? <Notice tone="info">Run a new app in Monitor for a few days first. Events that are false alarms can be excluded from the Security events screen.</Notice> : null}
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="Strictness" hint="Higher levels catch more and raise more false alarms." value={String(p.waf.paranoiaLevel)} onChange={(v) => waf({ paranoiaLevel: Number(v) })} options={[{ value: '1', label: '1: Standard (recommended)' }, { value: '2', label: '2: Stricter' }, { value: '3', label: '3: Very strict' }, { value: '4', label: '4: Extreme' }]} />
              <NumberField label="Score that blocks a request" hint="Each matching rule adds to the score. 5 blocks on the first serious match." min={1} max={100} value={p.waf.inboundThreshold} onChange={(v) => waf({ inboundThreshold: v })} />
              <NumberField label="Inspect request bodies up to" suffix="KB" min={0} value={Math.round(p.waf.bodyLimitBytes / 1024)} onChange={(v) => waf({ bodyLimitBytes: v * 1024 })} />
              <SelectField label="Larger bodies" value={p.waf.oversizeAction} onChange={(v) => waf({ oversizeAction: v })} options={[{ value: 'skip', label: 'Inspect the first part only' }, { value: 'reject', label: 'Refuse the request' }]} />
            </div>
            <div>
              <div className="mb-1 text-[12px] font-medium text-muted">Exclusions: rules that do not apply to a path</div>
              <div className="space-y-2">
                {(p.waf.exclusions ?? []).map((e, i) => (
                  <div key={i} className="flex flex-wrap gap-2">
                    <input aria-label="Rule number" type="number" value={e.ruleId || ''} placeholder="Rule" onChange={(ev) => waf({ exclusions: p.waf.exclusions!.map((x, j) => (j === i ? { ...x, ruleId: Number(ev.target.value) } : x)) })} className="h-9 w-28 rounded-input border border-line bg-bg px-2.5 tnum" />
                    <input aria-label="Path prefix" value={e.pathPrefix} placeholder="/api/upload" onChange={(ev) => waf({ exclusions: p.waf.exclusions!.map((x, j) => (j === i ? { ...x, pathPrefix: ev.target.value } : x)) })} className="h-9 w-44 rounded-input border border-line bg-bg px-2.5 font-mono text-[13px]" />
                    <input aria-label="Reason" value={e.reason ?? ''} placeholder="Why (for your team)" onChange={(ev) => waf({ exclusions: p.waf.exclusions!.map((x, j) => (j === i ? { ...x, reason: ev.target.value } : x)) })} className="h-9 min-w-40 flex-1 rounded-input border border-line bg-bg px-2.5" />
                    <IconButton icon={X} label="Remove exclusion" onClick={() => waf({ exclusions: p.waf.exclusions!.filter((_, j) => j !== i) })} />
                  </div>
                ))}
                <Button small icon={Plus} onClick={() => waf({ exclusions: [...(p.waf.exclusions ?? []), { ruleId: 0, pathPrefix: '/', reason: '' }] })}>Add exclusion</Button>
              </div>
            </div>
            <ListField label="Rules switched off everywhere" hint="Rule numbers, one per line. Prefer an exclusion for one path." value={(p.waf.disabledRules ?? []).map(String)} onChange={(v) => waf({ disabledRules: v.map(Number).filter((n) => n > 0) })} rows={2} />
          </>
        ) : null}
        <div className="space-y-4 border-t border-line pt-4">
          <div>
            <h3 className="font-semibold">App answers</h3>
            <p className="mt-1 text-[13px] text-muted">What apps send back, on proxy and PHP routes. Files Wabby serves itself are not changed.</p>
          </div>
          <Toggle label="Hide the server software" hint="Removes the Server, X-AspNet-Version, X-AspNetMvc-Version and X-Generator headers, which tell attackers what to try. No delay." checked={rs.hideServer} onChange={(v) => resp({ hideServer: v })} />
          <Toggle label="Hide app error pages" hint="When an app answers with a server error (500 to 599), visitors get Wabby's own error answer with the same code instead of the app's (the website's error page for browsers, if it has one), so stack traces and SQL errors never reach them. No delay. Turn it off while you debug the app." checked={rs.hideErrors} onChange={(v) => resp({ hideErrors: v })} />
          <div>
            <h4 className="mb-2 text-[13px] font-medium">Check answers for data leaks</h4>
            <Segmented label="Check answers for data leaks" value={rs.inspect === 'detect' || rs.inspect === 'block' ? rs.inspect : 'off'} onChange={(inspect) => resp({ inspect })}
              options={[{ value: 'off', label: 'Off' }, { value: 'detect', label: 'Monitor' }, { value: 'block', label: 'Block' }]} />
            <p className="mt-2 text-[13px] text-muted">
              {rs.inspect === 'block' ? 'An answer with a leak is replaced with an error page (502).' : rs.inspect === 'detect' ? 'Leaks are recorded as security events; the answer goes out unchanged.' : 'Answers are not checked.'}
              {' '}The Core Rule Set's response rules look for SQL and database errors, PHP source code, directory listings, Java, IIS and Ruby errors, and web shells.
            </p>
          </div>
          {rs.inspect === 'detect' || rs.inspect === 'block' ? (
            <>
              <NumberField label="Check answers up to" suffix="KB" min={4} max={16384} hint="Larger answers are sent on unchecked." value={Math.round((rs.inspectLimitBytes || 1048576) / 1024)} onChange={(v) => resp({ inspectLimitBytes: v * 1024 })} className="max-w-64" />
              <Notice tone="info">Each checked answer is held until all of it has arrived, so pages start to show a little later. Only HTML, JSON, XML and text answers are checked; downloads, streams, WebSockets, partial answers and answers compressed other than with gzip are never held.</Notice>
            </>
          ) : null}
        </div>
        <Toggle label="Ban addresses that keep getting blocked" hint="An address that is refused again and again is shut out completely for a while." checked={!!p.autoBan} onChange={(v) => set({ autoBan: v ? { threshold: 20, windowSec: 60, banSec: 600, escalate: true } : null })} />
        {p.autoBan ? (
          <div className="ml-12 grid gap-4 sm:grid-cols-3">
            <NumberField label="After blocked requests" min={2} value={p.autoBan.threshold} onChange={(v) => set({ autoBan: { ...p.autoBan!, threshold: v } })} />
            <NumberField label="Within" suffix="s" min={1} value={p.autoBan.windowSec} onChange={(v) => set({ autoBan: { ...p.autoBan!, windowSec: v } })} />
            <NumberField label="Ban for" suffix="min" min={1} value={Math.round(p.autoBan.banSec / 60)} onChange={(v) => set({ autoBan: { ...p.autoBan!, banSec: v * 60 } })} />
            <div className="sm:col-span-3">
              <Toggle label="Longer for repeat offenders" hint="Every new ban lasts twice as long as the one before, up to 30 days. Forgotten after 30 quiet days." checked={!!p.autoBan.escalate} onChange={(v) => set({ autoBan: { ...p.autoBan!, escalate: v || undefined } })} />
            </div>
          </div>
        ) : null}
      </div>
    )
  }
  if (section === 'rates') {
    return (
      <div className="space-y-4">
        <RateLimits value={p.rateLimits ?? []} onChange={(v) => set({ rateLimits: v })} />
        <NumberField label="Open connections per visitor address" hint="0 means no limit." min={0} value={p.maxConnsPerIp ?? 0} onChange={(v) => set({ maxConnsPerIp: v })} className="max-w-64" />
      </div>
    )
  }
  if (section === 'bots') {
    return (
      <div className="space-y-4">
        <div>
          <h3 className="mb-2 font-semibold">Bot rules</h3>
          <Segmented label="Bot rules" value={p.bots.mode as 'off' | 'detect' | 'block'} onChange={(mode) => bots({ mode })}
            options={[{value:'off',label:'Off'}, {value:'detect',label:'Monitor'}, {value:'block',label:'Block'}]} />
          <p className="mt-2 text-[13px] text-muted">{p.bots.mode === 'block' ? 'Refuse matching requests.' : p.bots.mode === 'detect' ? 'Log matches without blocking requests.' : 'Rules are inactive.'}</p>
        </div>
        {p.bots.mode !== 'off' ? (
          <>
            <Toggle label="AI crawlers" hint="GPTBot, ClaudeBot, CCBot, Bytespider and similar crawlers that collect pages for AI training." checked={p.bots.blockAiCrawlers} onChange={(v) => bots({ blockAiCrawlers: v })} />
            <Toggle label="Vulnerability scanners" hint="sqlmap, nikto, nuclei, masscan and similar tools." checked={p.bots.blockScanners} onChange={(v) => bots({ blockScanners: v })} />
            <Toggle label="Clients that send no user agent" hint="Mostly scripts. Some monitoring tools and APIs do this too." checked={p.bots.blockEmptyUa} onChange={(v) => bots({ blockEmptyUa: v })} />
            <div className="grid gap-4 sm:grid-cols-2">
              <ListField label="Also match these user agents" hint="Part of the name is enough, one per line." value={p.bots.deny} onChange={(v) => bots({ deny: v })} mono lines />
              <ListField label="Never match these" hint="For example your uptime monitor." value={p.bots.allow} onChange={(v) => bots({ allow: v })} mono lines />
            </div>
            <p className="text-[12px] text-muted">A user agent is only what a client claims to be. These rules stop honest crawlers and lazy tools; use rate limits and the firewall against the rest.</p>
          </>
        ) : null}
      </div>
    )
  }
  if (section === 'geo') {
    return (
      <div className="space-y-4">
        <SelectField label="Country rule" value={p.geo.mode} onChange={mode => geo({mode})}
          options={[{ value: 'off', label: 'Off' }, { value: 'deny', label: 'Block listed countries' }, { value: 'allow', label: 'Allow only listed countries' }]} />
        {p.geo.mode !== 'off' ? (
          <>
            <CountryField label="Countries" hint="Type a name to find a country. The country of a visitor is looked up from the IP address." value={p.geo.countries} onChange={(v) => geo({ countries: v })} />
            <SelectField label="Addresses whose country is unknown" value={p.geo.unknown || 'allow'} onChange={(v) => geo({ unknown: v })} options={[{ value: 'allow', label: 'Let through' }, { value: 'deny', label: 'Block' }]} className="max-w-64" />
          </>
        ) : null}
      </div>
    )
  }
  return (
    <div className="space-y-4">
      <p className="text-[13px] text-muted">Headers that tell browsers how to treat the website. They are added unless the app already sends its own.</p>
      <Toggle label="Stop browsers from guessing file types (X-Content-Type-Options)" checked={p.headers.contentTypeOptions} onChange={(v) => hdr({ contentTypeOptions: v })} />
      <div className="grid gap-4 sm:grid-cols-2">
        <SelectField label="Embedding in other sites (X-Frame-Options)" value={p.headers.frameOptions ?? ''} onChange={(v) => hdr({ frameOptions: v })} options={[{ value: '', label: 'Not set' }, { value: 'SAMEORIGIN', label: 'Only by the website itself' }, { value: 'DENY', label: 'Never' }]} />
        <SelectField label="Referrer sent to other sites" value={p.headers.referrerPolicy ?? ''} onChange={(v) => hdr({ referrerPolicy: v })} options={[{ value: '', label: 'Not set' }, { value: 'strict-origin-when-cross-origin', label: 'Only the domain (recommended)' }, { value: 'same-origin', label: 'Nothing' }, { value: 'no-referrer', label: 'Never any referrer' }]} />
      </div>
      <TextField label="Content-Security-Policy" hint="Empty sends none. A wrong policy breaks pages, so try “report only” first." value={p.headers.csp ?? ''} onChange={(v) => hdr({ csp: v })} mono placeholder="default-src 'self'" />
      {p.headers.csp ? <Toggle label="Report only (do not enforce)" checked={!!p.headers.cspReportOnly} onChange={(v) => hdr({ cspReportOnly: v })} /> : null}
      <TextField label="Permissions-Policy" value={p.headers.permissionsPolicy ?? ''} onChange={(v) => hdr({ permissionsPolicy: v })} mono placeholder="camera=(), microphone=(), geolocation=()" />
      <Toggle label="Allow other websites to call this one from the browser (CORS)" checked={!!p.headers.cors} onChange={(v) => hdr({ cors: v ? { allowOrigins: [], allowMethods: ['GET', 'POST'], allowHeaders: [], allowCredentials: false, maxAgeSec: 600 } : null })} />
      {p.headers.cors ? (
        <div className="ml-12 space-y-4">
          <ListField label="Allowed origins" hint="For example https://app.example.com. A single * allows every site (not together with credentials)." value={p.headers.cors.allowOrigins} onChange={(v) => hdr({ cors: { ...p.headers.cors!, allowOrigins: v } })} />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField label="Methods" value={(p.headers.cors.allowMethods ?? []).join(' ')} onChange={(v) => hdr({ cors: { ...p.headers.cors!, allowMethods: v.toUpperCase().split(/[\s,]+/).filter(Boolean) } })} mono />
            <TextField label="Request headers" value={(p.headers.cors.allowHeaders ?? []).join(' ')} onChange={(v) => hdr({ cors: { ...p.headers.cors!, allowHeaders: v.split(/[\s,]+/).filter(Boolean) } })} mono />
          </div>
          <Toggle label="Allow cookies and sign-in data" checked={!!p.headers.cors.allowCredentials} onChange={(v) => hdr({ cors: { ...p.headers.cors!, allowCredentials: v } })} />
        </div>
      ) : null}
    </div>
  )
}

function GeoDatabase() {
  const { isAdmin, canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const input = useRef<HTMLInputElement>(null)
  const [pct, setPct] = useState<number | null>(null)
  const engine = useEngine()
  const q = useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: any; geoipInstalled: boolean; geoip?: GeoInfo }>('/settings/engine') })
  const toggle = useMutation({ mutationFn: (on: boolean) => put('/settings/engine', { ...q.data!.settings, geoip: on }), onSuccess: () => (invalidateConfig(qc), toast('Saved to the draft. Publish to make it live.')), onError: (e) => toast(errText(e), 'bad') })
  const remove = useMutation({ mutationFn: () => del('/settings/geoip'), onSuccess: () => (invalidateConfig(qc), toast('Country database removed.')), onError: (e) => toast(errText(e), 'bad') })
  const send = async (f: File) => {
    setPct(0)
    try {
      const r = await upload('PUT', '/settings/geoip', f, setPct)
      toast(`Country database installed (${r.type}).`)
      invalidateConfig(qc)
    } catch (e) {
      toast(errText(e), 'bad')
    } finally {
      setPct(null)
      if (input.current) input.current.value = ''
    }
  }
  return (
    <Card title="Country database" icon={Globe2} className="mb-4">
      <Load q={q} rows={2}>
        {(d) => (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              {d.geoipInstalled ? <Badge tone="ok">{d.geoip?.source === 'builtin' ? 'Built in' : d.geoip?.source === 'uploaded' ? 'Uploaded' : 'Installed'}</Badge> : <Badge tone="warn">Not installed</Badge>}
              {d.settings.geoip ? (engine.data?.status?.geoipLoaded ? <Badge tone="ok">In use by the engine</Badge> : <Badge tone="info">Switched on, publish to load it</Badge>) : <Badge tone="muted">Country lookup is off</Badge>}
            </div>
            {d.geoip?.source === 'builtin' ? (
              <p className="max-w-3xl text-[13px] text-muted">In use: the database that comes with Wabby, DB-IP “IP to Country Lite” from {d.geoip.built}. A newer one arrives with each Wabby update. <a className="text-primary-ink hover:underline" href="https://db-ip.com" target="_blank" rel="noreferrer">IP Geolocation by DB-IP</a>. You can upload another database in .mmdb format (for example MaxMind GeoLite2 Country) to use that instead. Lookups happen on this server; no address is sent anywhere.</p>
            ) : d.geoip?.source === 'uploaded' ? (
              <p className="max-w-3xl text-[13px] text-muted">In use: the database you uploaded ({d.geoip.type}, from {d.geoip.built}). It is kept across updates.{d.geoip.builtinAvailable ? ' Remove it to go back to the one that comes with Wabby.' : ''} Lookups happen on this server; no address is sent anywhere.</p>
            ) : (
              <p className="max-w-3xl text-[13px] text-muted">This installation has no country database. Get a free one in .mmdb format (DB-IP “IP to Country Lite”, or MaxMind GeoLite2 Country with a free account) and upload it here. Lookups happen on this server; no address is sent anywhere.</p>
            )}
            <div className="flex flex-wrap gap-2">
              {isAdmin ? <><input ref={input} type="file" accept=".mmdb" hidden onChange={(e) => e.target.files?.[0] && send(e.target.files[0])} /><Button icon={Upload} busy={pct !== null} onClick={() => input.current?.click()}>{pct !== null ? `${pct}%` : d.geoip?.source === 'builtin' ? 'Upload another database' : d.geoipInstalled ? 'Replace database' : 'Upload database'}</Button></> : null}
              {canWrite && d.geoipInstalled ? <Button busy={toggle.isPending} onClick={() => toggle.mutate(!d.settings.geoip)}>{d.settings.geoip ? 'Switch country lookup off' : 'Switch country lookup on'}</Button> : null}
              {isAdmin && d.geoipInstalled && d.geoip?.source !== 'builtin' && (!d.settings.geoip || d.geoip?.builtinAvailable) ? <Button variant="danger" icon={Trash2} busy={remove.isPending} onClick={() => remove.mutate()}>Remove</Button> : null}
            </div>
          </div>
        )}
      </Load>
    </Card>
  )
}

const sectionIcon: Record<Section, LucideIcon> = { waf: ShieldCheck, rules: ListFilter, rates: Gauge, bots: Bot, geo: Globe2, headers: CodeXml }

function SectionCard({ profile, section }: { profile: Res<Profile>; section: Section }) {
  const { canWrite } = useAuth()
  const toast = useToast()
  const save = useSave<Profile>('profiles')
  const [v, setV] = useState<Profile>(() => clone({ ...blankProfile, ...profile.data }))
  const dirty = JSON.stringify(v) !== JSON.stringify({ ...blankProfile, ...profile.data })
  return (
    <Card title={profile.name} icon={sectionIcon[section]} className="mb-4" actions={canWrite ? <Button small variant="primary" icon={Save} disabled={!dirty} busy={save.isPending} onClick={() => save.mutate({ id: profile.id, version: profile.version, data: v }, { onSuccess: () => toast('Saved to the draft. Publish to make it live.') })}>Save to draft</Button> : undefined}>
      <FormErrors error={save.error}>
        <fieldset disabled={!canWrite} className="min-w-0 max-w-[860px] space-y-4">
          <ProfileSection section={section} value={v} set={(p) => setV((o) => ({ ...o, ...p }))} />
          <SaveError error={save.error} />
        </fieldset>
      </FormErrors>
    </Card>
  )
}

/** One row of tabs for the profiles and the three views that edit one part of every profile. */
function ProfilesNav() {
  return <SubNav items={[{ to: '/security/policies', label: 'Profiles', icon: SlidersHorizontal }, { to: '/security/rules', label: 'Custom rules', icon: ListFilter }, { to: '/security/rates', label: 'Rate limits', icon: Gauge }, { to: '/security/bots', label: 'Bots', icon: Bot }, { to: '/security/geo', label: 'Countries', icon: Globe2 }]} />
}

const pages = {
  rules: { title: 'Custom rules', icon: ListFilter, text: 'Your own rules per security profile: block, allow, redirect or log requests by path, method, address, IP list, country, user agent, headers and more. A website gets them through its profile, and can have rules of its own.' },
  bots: { title: 'Bots', icon: Bot, text: 'Rules for crawlers and automated tools, per security profile. A website gets them through its profile.' },
  rates: { title: 'Rate limits', icon: Gauge, text: 'How many requests a visitor may send, per security profile. Tight limits on sign-in pages stop password guessing.' },
  geo: { title: 'Countries', icon: Globe2, text: 'Allow or block visitors by country, per security profile. Needs a country database.' },
}

export default function Profiles({ section }: { section: 'all' | 'rules' | 'bots' | 'rates' | 'geo' }) {
  const { canWrite } = useAuth()
  const list = useList<Profile>('profiles')
  const sites = useList<Site>('sites')
  const [edit, setEdit] = useState<Res<Profile> | 'new' | null>(null)
  const [template, setTemplate] = useState<Profile>(blankProfile)
  const [remove, setRemove] = useState<Res<Profile> | null>(null)
  const [tab, setTab] = useState<Section>('waf')
  const usedBy = (id: string) => (sites.data ?? []).filter((s) => s.data.profileId === id || s.data.routes.some((r) => r.profileId === id)).length

  if (section !== 'all') {
    const pg = pages[section]
    return (
      <>
        <PageHeader title={pg.title} description={pg.text} />
        <ProfilesNav />
        {section === 'geo' ? <GeoDatabase /> : null}
        <Load q={list}>{(rows) => (rows.length === 0 ? <Card><EmptyState icon={pg.icon} title="No security profiles" /></Card> : <>{rows.map((p) => <SectionCard key={p.id + p.version} profile={p} section={section} />)}</>)}</Load>
      </>
    )
  }
  return (
    <>
      <PageHeader title="Security profiles" description="A profile bundles the firewall, custom rules, rate limits, bot rules, country rules and browser headers. Assign one to a website, or to a single route." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => (setTemplate(blankProfile), setTab('waf'), setEdit('new'))}>New profile</Button> : undefined} />
      <ProfilesNav />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<Profile>>
              rows={rows}
              searchHint="Search security profiles"
              search={r => r.name}
              filters={{ 'All firewall modes': r => r.data.waf.mode === 'block' ? 'Blocking' : r.data.waf.mode === 'detect' ? 'Monitoring' : 'Off', 'All usage': r => usedBy(r.id) ? 'Assigned' : 'Unused' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? (r) => (setTab('waf'), setEdit(r)) : undefined}
              empty={<EmptyState icon={SlidersHorizontal} title="No security profiles" />}
              columns={[
                { key: 'name', header: 'Profile', sort: r => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'waf', header: 'Firewall', cell: (r) => <span className="flex items-center gap-2">{modeBadge(r.data.waf.mode)}{r.data.waf.mode !== 'off' ? <span className="text-[12px] text-muted">level {r.data.waf.paranoiaLevel}</span> : null}</span> },
                { key: 'rules', header: 'Custom rules', cell: (r) => r.data.customRules?.length || <span className="text-muted">None</span>, hideBelow: 'lg' },
                { key: 'rates', header: 'Rate limits', cell: (r) => r.data.rateLimits?.length || <span className="text-muted">None</span>, hideBelow: 'md' },
                { key: 'bots', header: 'Bots', cell: (r) => modeBadge(r.data.bots.mode), hideBelow: 'md' },
                { key: 'geo', header: 'Countries', cell: (r) => (r.data.geo.mode === 'off' ? <span className="text-muted">Off</span> : `${r.data.geo.mode === 'allow' ? 'Only' : 'Block'} ${r.data.geo.countries?.length ?? 0}`), hideBelow: 'lg' },
                { key: 'used', header: 'Used by', sort: r => usedBy(r.id), cell: (r) => { const n = usedBy(r.id); return n ? `${n} website${n === 1 ? '' : 's'}` : <span className="text-muted">Not used</span> } },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => canWrite ? <RowMenu items={[
                    { label: 'Edit', icon: Pencil, onClick: () => (setTab('waf'), setEdit(r)) },
                    { label: 'Duplicate', icon: Copy, onClick: () => (setTemplate({ ...clone(r.data), id: undefined, name: r.name + ' copy' }), setTab('waf'), setEdit('new')) },
                    { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) },
                  ]} /> : null,
                },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="profiles" item={edit} blank={template} noun="security profile" onClose={() => setEdit(null)} width={860}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} />
            <Tabs<Section> value={tab} onChange={setTab} tabs={[{ id: 'waf', label: 'Firewall' }, { id: 'rules', label: 'Custom rules', count: v.customRules?.length ?? 0 }, { id: 'rates', label: 'Rate limits', count: v.rateLimits?.length ?? 0 }, { id: 'bots', label: 'Bots' }, { id: 'geo', label: 'Countries' }, { id: 'headers', label: 'Browser headers' }]} />
            <ProfileSection section={tab} value={v} set={set} />
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="profiles" item={remove} noun="security profile" onClose={() => setRemove(null)}>A profile that a website or route still uses cannot be deleted.</DeleteDialog>
    </>
  )
}
