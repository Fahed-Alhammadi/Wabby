import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Ban, Bot, CircleOff, CodeXml, Copy, Database, Eye, EyeOff, FileLock2, FileSearch, Gauge, Globe2, ListChecks, ListFilter, Pencil, Plus, Scale, Share2, ShieldCheck, ShieldOff, ShieldX,
  Signal, SignalHigh, SignalLow, SignalMedium, SlidersHorizontal, Trash2, Upload, X, ChevronDown,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Tone } from '../CategoryIcon'
import { del, get, put, upload } from '../api'
import type { GeoInfo, Profile, RateLimit, Res, Site } from '../api'
import { invalidateConfig, useAuth, useEngine, useList, useSave } from '../data'
import { clone, cls, fmtNum } from '../lib'
import { DeleteDialog, EditDialog, describeProfile } from '../parts'
import { SubNav } from '../shell'
import {
  Button, Card, Choice, CountryField, DataTable, Disclosure, EmptyState, Field, FormErrors, FormSection, Hint, IconButton, ListField, Load, ModePicker, Notice, NumberField, PageHeader, RowMenu,
  SaveBar, SectionNav, SelectField, TextField, Toggle, errText, useFieldError, useToast,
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

type Section = 'waf' | 'answers' | 'bans' | 'rules' | 'rates' | 'bots' | 'geo' | 'headers'

// ---- a profile in words ----

const plural = (n: number, one: string) => `${fmtNum(n)} ${one}${n === 1 ? '' : 's'}`
/** 60 seconds are "a minute", 300 are "every 5 minutes". */
const span = (sec: number) => {
  const [n, unit] = sec >= 3600 && sec % 3600 === 0 ? [sec / 3600, 'hour'] : sec >= 60 && sec % 60 === 0 ? [sec / 60, 'minute'] : [sec, 'second']
  return n === 1 ? `${unit === 'hour' ? 'an' : 'a'} ${unit}` : `every ${fmtNum(n)} ${unit}s`
}
const limitWho: Record<string, string> = { ip: 'per visitor', ip_path: 'per visitor and path', site: 'for the whole website' }
const limitText = (r: RateLimit) => `${plural(r.requests, 'request')} ${span(r.windowSec)} ${limitWho[r.key] ?? ''}`
const limitScope = (r: RateLimit) => [
  r.methods?.length ? `Only ${r.methods.join(', ')}` : '',
  r.pathPrefix ? `${r.methods?.length ? 'on' : 'Only on'} ${r.pathPrefix}…` : '',
].filter(Boolean).join(' ')

type Part = { id: Section; label: string; icon: LucideIcon; tone: Tone; on: (p: Profile) => boolean; meta: (p: Profile) => string }
const modeMeta: Record<string, string> = { off: 'Off', detect: 'Monitoring', block: 'Blocking' }
const checks = (p: Profile) => p.responses?.inspect === 'detect' || p.responses?.inspect === 'block'
const headerCount = ({ headers: h }: Profile) => [h.contentTypeOptions, h.referrerPolicy, h.frameOptions, h.csp, h.permissionsPolicy, h.cors].filter(Boolean).length

/** The parts of a profile: what each is called, how it is set now, and whether it does anything. */
const parts: Part[] = [
  { id: 'waf', label: 'Firewall', icon: ShieldCheck, tone: 'red', on: (p) => p.waf.mode !== 'off', meta: (p) => (p.waf.mode === 'off' ? 'Off' : `${modeMeta[p.waf.mode]}, level ${p.waf.paranoiaLevel}`) },
  { id: 'answers', label: 'App answers', icon: EyeOff, tone: 'purple', on: (p) => !!(p.responses?.hideServer || p.responses?.hideErrors || checks(p)), meta: (p) => [p.responses?.hideErrors ? 'Errors hidden' : p.responses?.hideServer ? 'Software hidden' : '', checks(p) ? 'leaks checked' : ''].filter(Boolean).join(', ').replace(/^./, (c) => c.toUpperCase()) || 'Sent as they are' },
  { id: 'bans', label: 'Automatic bans', icon: ShieldX, tone: 'red', on: (p) => !!p.autoBan, meta: (p) => (p.autoBan ? `After ${p.autoBan.threshold} blocks` : 'Off') },
  { id: 'rules', label: 'Custom rules', icon: ListFilter, tone: 'blue', on: (p) => !!p.customRules?.length, meta: (p) => (p.customRules?.length ? plural(p.customRules.length, 'rule') : 'None') },
  { id: 'rates', label: 'Rate limits', icon: Gauge, tone: 'amber', on: (p) => !!(p.rateLimits?.length || p.maxConnsPerIp), meta: (p) => (p.rateLimits?.length ? plural(p.rateLimits.length, 'limit') : p.maxConnsPerIp ? 'Connections only' : 'None') },
  { id: 'bots', label: 'Bots', icon: Bot, tone: 'orange', on: (p) => p.bots.mode !== 'off', meta: (p) => modeMeta[p.bots.mode] ?? 'Off' },
  { id: 'geo', label: 'Countries', icon: Globe2, tone: 'cyan', on: (p) => p.geo.mode !== 'off', meta: (p) => { const n = p.geo.countries?.length ?? 0; return p.geo.mode === 'off' ? 'Everyone' : !n ? 'No country listed' : `${p.geo.mode === 'allow' ? 'Only' : 'Without'} ${n === 1 ? '1 country' : `${n} countries`}` } },
  { id: 'headers', label: 'Browser headers', icon: CodeXml, tone: 'slate', on: (p) => headerCount(p) > 0, meta: (p) => (headerCount(p) ? plural(headerCount(p), 'header') : 'None') },
]
const partOf = (id: Section) => parts.find((x) => x.id === id)!

// ---- small parts of the form ----

/** A number inside a sentence. */
function Num({ label, value, onChange, min }: { label: string; value: number; onChange: (v: number) => void; min?: number }) {
  return <input type="number" inputMode="numeric" aria-label={label} min={min} value={value ?? 0} onChange={(e) => onChange(e.target.value === '' ? 0 : Number(e.target.value))} className="w-input mx-1 inline-block h-9 !w-[72px] px-2 text-center font-semibold tnum" />
}

/** One rate limit: folded it reads as a sentence, unfolded its numbers can be changed. */
function RateLimitRow({ r, i, set, remove, open, setOpen }: { r: RateLimit; i: number; set: (p: Partial<RateLimit>) => void; remove: () => void; open: boolean; setOpen: (v: boolean) => void }) {
  const name = (f: string) => `rateLimits[${i}].${f}`
  const quiet = [r.name, limitScope(r), r.burst ? `${fmtNum(r.burst)} more in a short burst` : ''].filter(Boolean).join(' · ')
  return (
    <div role="group" aria-label={r.name || `Limit ${i + 1}`}>
      <div className="flex items-center gap-3">
        <button type="button" className="flex min-w-0 flex-1 items-center gap-3.5 rounded-input text-left" aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="grid size-10 shrink-0 place-items-center rounded-[11px] text-white" style={{ background: `var(--tone-${r.action === 'log' ? 'blue' : 'amber'})` }} aria-hidden>{r.action === 'log' ? <Eye size={18} /> : <Gauge size={18} />}</span>
          <span className="min-w-0 flex-1">
            <span className="block text-[15px] font-semibold">{limitText(r)}</span>
            <span className="w-hint block">{quiet || 'Every path and method'}</span>
          </span>
          <span className="shrink-0 text-[13px] font-medium max-sm:hidden">{r.action === 'log' ? 'Only records' : 'Refuses the rest'}</span>
          <ChevronDown size={17} className={cls('shrink-0 text-muted transition-transform', open && 'rotate-180')} aria-hidden />
        </button>
        <IconButton icon={Trash2} label="Remove limit" onClick={remove} />
      </div>
      {open ? (
        <div className="space-y-5 pt-5 pb-1">
          <div className="grid grid-cols-2 gap-4 lg:grid-cols-[1fr_1fr_1fr_1.5fr]">
            <NumberField label="Requests" name={name('requests')} min={1} value={r.requests} onChange={(v) => set({ requests: v })} />
            <NumberField label="Per" name={name('windowSec')} suffix="s" min={1} value={r.windowSec} onChange={(v) => set({ windowSec: v })} />
            <NumberField label="Burst allowed" name={name('burst')} min={0} value={r.burst} onChange={(v) => set({ burst: v })} />
            <SelectField label="Counted per" name={name('key')} value={r.key} onChange={(v) => set({ key: v })} options={[{ value: 'ip', label: 'Visitor address' }, { value: 'ip_path', label: 'Visitor and path' }, { value: 'site', label: 'Whole website' }]} />
          </div>
          <Choice label="When exceeded" value={r.action} onChange={(v) => set({ action: v })} options={[{ value: 'reject', icon: Ban, title: 'Refuse (429)', text: 'Until the visitor slows down.' }, { value: 'log', icon: Eye, title: 'Only record', text: 'The request goes on.' }]} />
          <Disclosure title="Only for some requests" hint={[r.name, limitScope(r)].filter(Boolean).join(' · ') || 'Every path and method'}>
          <div className="grid gap-4 sm:grid-cols-3">
            <TextField label="Name" name={name('name')} value={r.name ?? ''} onChange={(v) => set({ name: v })} placeholder="Sign-in page" />
            <TextField label="Only paths starting with" name={name('pathPrefix')} value={r.pathPrefix ?? ''} onChange={(v) => set({ pathPrefix: v })} placeholder="/login" mono />
            <TextField label="Only methods" value={(r.methods ?? []).join(' ')} onChange={(v) => set({ methods: v.toUpperCase().split(/[\s,]+/).filter(Boolean) })} placeholder="All, or for example POST" mono />
          </div>
          </Disclosure>
        </div>
      ) : null}
    </div>
  )
}

function RateLimits({ value, onChange }: { value: RateLimit[]; onChange: (v: RateLimit[]) => void }) {
  const [open, setOpen] = useState<number | null>(null)
  const add = <Button small={value.length > 0} icon={Plus} onClick={() => (onChange([...value, { name: '', key: 'ip', requests: 60, windowSec: 60, burst: 20, pathPrefix: '', methods: [], action: 'reject' }]), setOpen(value.length))}>Add limit</Button>
  if (!value.length) return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
      <span className="w-tile-icon !size-10"><Gauge size={18} aria-hidden /></span>
      <div className="min-w-0 flex-1 basis-60">
        <p className="font-semibold">No rate limits</p>
        <p className="w-hint">Visitors may send as many requests as they like.</p>
      </div>
      {add}
    </div>
  )
  return (
    <>
      {value.map((r, i) => (
        <RateLimitRow key={i} r={r} i={i} open={open === i} setOpen={(v) => setOpen(v ? i : null)}
          set={(p) => onChange(value.map((x, j) => (j === i ? { ...x, ...p } : x)))}
          remove={() => (onChange(value.filter((_, j) => j !== i)), setOpen(null))} />
      ))}
      <div>{add}</div>
    </>
  )
}

function Exclusions({ value, onChange }: { value: NonNullable<Profile['waf']['exclusions']>; onChange: (v: NonNullable<Profile['waf']['exclusions']>) => void }) {
  const set = (i: number, p: Partial<(typeof value)[number]>) => onChange(value.map((x, j) => (j === i ? { ...x, ...p } : x)))
  const wrong = useFieldError('waf.exclusions')
  const input = 'w-input h-(--w-ctl) px-3'
  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="min-w-0 flex-1 basis-60">
          <p className="font-medium">Exclusions for a path</p>
          <p className="w-hint">{value.length ? 'These rules do not apply below the path beside them.' : 'None. Every rule applies everywhere.'}</p>
        </div>
        <Button small icon={Plus} onClick={() => onChange([...value, { ruleId: 0, pathPrefix: '/', reason: '' }])}>Add exclusion</Button>
      </div>
      {value.length ? (
        <ul className="mt-4 space-y-2.5">
          {value.map((e, i) => (
            <li key={i} className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_32px] items-center gap-2 sm:grid-cols-[112px_minmax(0,1fr)_minmax(0,1.3fr)_32px]">
              <input aria-label="Rule number" type="number" value={e.ruleId || ''} placeholder="Rule" onChange={(ev) => set(i, { ruleId: Number(ev.target.value) })} className={cls(input, 'tnum')} />
              <input aria-label="Path prefix" value={e.pathPrefix} placeholder="/api/upload" onChange={(ev) => set(i, { pathPrefix: ev.target.value })} className={cls(input, 'font-data')} />
              <input aria-label="Reason" value={e.reason ?? ''} placeholder="Why (for your team)" onChange={(ev) => set(i, { reason: ev.target.value })} className={cls(input, 'max-sm:order-last max-sm:col-span-2')} />
              <IconButton icon={X} label="Remove exclusion" onClick={() => onChange(value.filter((_, j) => j !== i))} />
            </li>
          ))}
        </ul>
      ) : null}
      {wrong ? <p className="mt-2 text-[13px] text-bad">{wrong}</p> : null}
    </div>
  )
}

/** One part of a profile. `title` replaces the name of the part where the page already says it. */
export function ProfileSection({ section, value: p, set, title }: { section: Section; value: Profile; set: (patch: Partial<Profile>) => void; title?: string }) {
  const waf = (x: Partial<Profile['waf']>) => set({ waf: { ...p.waf, ...x } })
  const bots = (x: Partial<Profile['bots']>) => set({ bots: { ...p.bots, ...x } })
  const geo = (x: Partial<Profile['geo']>) => set({ geo: { ...p.geo, ...x } })
  const hdr = (x: Partial<Profile['headers']>) => set({ headers: { ...p.headers, ...x } })
  const rs = { hideServer: false, hideErrors: false, inspect: 'off', inspectLimitBytes: 0, ...p.responses }
  const resp = (x: Partial<typeof rs>) => set({ responses: { ...rs, ...x } })
  const part = partOf(section)
  const head = { title: title ?? part.label, icon: part.icon, tone: part.tone }
  if (section === 'rules') {
    return (
      <FormSection {...head} description="Checked from top to bottom, and the first rule that blocks, allows or redirects decides. A log rule records the request and goes on. Custom rules come after the IP rules and before the country rules, bots, rate limits and firewall.">
        <CustomRules value={p.customRules} onChange={(customRules) => set({ customRules })} hitKey={p.id ? `profile:${p.id}` : undefined} />
      </FormSection>
    )
  }
  if (section === 'waf') {
    return (
      <>
        <FormSection {...head} description="Looks for attacks in every request, with the rules of the OWASP Core Rule Set.">
          <ModePicker label="Web application firewall (OWASP Core Rule Set)" value={p.waf.mode} onChange={(mode) => waf({ mode })}
            texts={{ off: 'Requests are not checked.', detect: 'Records attacks, refuses nothing. The right start for a new app.', block: 'Refuses attacks. Run a new app in Monitor for a few days first.' }} />
          {p.waf.mode !== 'off' ? (
            <Choice label="Strictness" columns={4} value={String(p.waf.paranoiaLevel)} onChange={(v) => waf({ paranoiaLevel: Number(v) })} options={[
              { value: '1', icon: SignalLow, title: '1: Standard', text: 'Recommended. Few false alarms.' },
              { value: '2', icon: SignalMedium, title: '2: Stricter', text: 'Catches more, some false alarms.' },
              { value: '3', icon: SignalHigh, title: '3: Very strict', text: 'Many false alarms to exclude.' },
              { value: '4', icon: Signal, title: '4: Extreme', text: 'Catches the most, disturbs the most.' },
            ]} />
          ) : null}
        </FormSection>
        {p.waf.mode !== 'off' ? (
          <>
            <FormSection title="False alarms" icon={ShieldOff} tone="amber" description="Switch a rule off where it stops something harmless. In Security events you can do this from the event itself.">
              <Exclusions value={p.waf.exclusions ?? []} onChange={(exclusions) => waf({ exclusions })} />
              <ListField label="Rules switched off everywhere" name="waf.disabledRules" hint="Rule numbers. An exclusion for one path is safer." placeholder="942100" value={(p.waf.disabledRules ?? []).map(String)} onChange={(v) => waf({ disabledRules: v.map(Number).filter((n) => n > 0) })} rows={2} />
            </FormSection>
            <FormSection title="Score and large requests" icon={Scale} tone="slate">
              <NumberField label="Score that blocks a request" name="waf.inboundThreshold" hint="Each matching rule adds to the score. 5 blocks on the first serious match." min={1} max={100} value={p.waf.inboundThreshold} onChange={(v) => waf({ inboundThreshold: v })} />
              <NumberField label="Inspect request bodies up to" name="waf.bodyLimitBytes" hint="Uploads and forms." suffix="KB" min={0} value={Math.round(p.waf.bodyLimitBytes / 1024)} onChange={(v) => waf({ bodyLimitBytes: v * 1024 })} />
              <SelectField label="Larger bodies" name="waf.oversizeAction" value={p.waf.oversizeAction} onChange={(v) => waf({ oversizeAction: v })} options={[{ value: 'skip', label: 'Inspect the first part only' }, { value: 'reject', label: 'Refuse the request' }]} />
            </FormSection>
          </>
        ) : null}
      </>
    )
  }
  if (section === 'answers') {
    return (
      <>
        <FormSection {...head} description="Keeps details of your apps from strangers. This applies to proxy and PHP routes. Files Wabby serves itself are not changed.">
          <Toggle label="Hide the server software" hint="Removes the headers that name it, which tell attackers what to try. These are Server, X-AspNet-Version, X-AspNetMvc-Version and X-Generator. No delay." checked={rs.hideServer} onChange={(v) => resp({ hideServer: v })} />
          <Toggle label="Hide app error pages" hint="Visitors get Wabby's own error page, so stack traces and SQL errors never reach them. This happens when an app answers with a server error (500 to 599). The code stays the same, and browsers see the website's error page if it has one. No delay. Turn it off while you debug the app." checked={rs.hideErrors} onChange={(v) => resp({ hideErrors: v })} />
        </FormSection>
        <FormSection title="Data leaks" icon={FileSearch} tone="teal" description="Reads the answers and looks for things that should stay inside. The Core Rule Set's response rules look for SQL and database errors, PHP source code, directory listings, Java, IIS and Ruby errors, and web shells.">
          <ModePicker label="Check answers for data leaks" value={checks(p) ? rs.inspect! : 'off'} onChange={(inspect) => resp({ inspect })}
            texts={{ off: 'Answers are not checked.', detect: 'Records leaks as security events. The answer goes out unchanged.', block: 'Replaces an answer with a leak by an error page (502).' }} />
          {checks(p) ? (
            <>
              <NumberField label="Check answers up to" name="responses.inspectLimitBytes" suffix="KB" min={4} max={16384} hint="Larger answers are sent on unchecked." value={Math.round((rs.inspectLimitBytes || 1048576) / 1024)} onChange={(v) => resp({ inspectLimitBytes: v * 1024 })} />
              <Notice tone="info"><Hint>Each checked answer is held until all of it has arrived, so pages start to show a little later. Only HTML, JSON, XML and text answers are checked. Downloads, streams, WebSockets, partial answers and answers compressed other than with gzip are never held.</Hint></Notice>
            </>
          ) : null}
        </FormSection>
      </>
    )
  }
  if (section === 'bans') {
    const ban = p.autoBan
    const put = (x: Partial<NonNullable<Profile['autoBan']>>) => set({ autoBan: { ...ban!, ...x } })
    return (
      <FormSection {...head} description="Shuts out addresses that do not give up. The current bans are listed under IP rules.">
        <Toggle label="Ban addresses that keep getting blocked" hint="An address that is refused again and again is shut out completely for a while." checked={!!ban} onChange={(v) => set({ autoBan: v ? { threshold: 20, windowSec: 60, banSec: 600, escalate: true } : null })} />
        {ban ? (
          <>
            <div className="text-[15px] leading-[46px]">
              After <Num label="After blocked requests" min={2} value={ban.threshold} onChange={(v) => put({ threshold: v })} /> blocked requests
              within <Num label="Within" min={1} value={ban.windowSec} onChange={(v) => put({ windowSec: v })} /> seconds,
              ban the address <span className="whitespace-nowrap">for <Num label="Ban for" min={1} value={Math.round(ban.banSec / 60)} onChange={(v) => put({ banSec: v * 60 })} /> minutes.</span>
              {ban.banSec >= 7200 ? <span className="ml-2 text-[13px] whitespace-nowrap text-muted">({ban.banSec % 86400 === 0 ? plural(ban.banSec / 86400, 'day') : `about ${ban.banSec >= 172800 ? `${Math.round(ban.banSec / 86400)} days` : `${Math.round(ban.banSec / 3600)} hours`}`})</span> : null}
            </div>
            <Toggle label="Longer for repeat offenders" hint="Every new ban lasts twice as long as the one before, up to 30 days. Forgotten after 30 quiet days." checked={!!ban.escalate} onChange={(v) => put({ escalate: v || undefined })} />
          </>
        ) : null}
      </FormSection>
    )
  }
  if (section === 'rates') {
    return (
      <FormSection {...head} description="How much one visitor may ask for. A tight limit on a sign-in page stops password guessing.">
        <RateLimits value={p.rateLimits ?? []} onChange={(v) => set({ rateLimits: v })} />
        <NumberField label="Open connections per visitor address" name="maxConnsPerIp" hint="0 means no limit." min={0} value={p.maxConnsPerIp ?? 0} onChange={(v) => set({ maxConnsPerIp: v })} />
      </FormSection>
    )
  }
  if (section === 'bots') {
    const own = (p.bots.deny?.length ?? 0) + (p.bots.allow?.length ?? 0)
    return (
      <FormSection {...head} description="Stops honest crawlers and lazy tools by the name they send. That name (the user agent) is only what a client claims to be. Use rate limits and the firewall against the rest.">
        <ModePicker label="Bot rules" value={p.bots.mode} onChange={(mode) => bots({ mode })} texts={{ off: 'Every client may come.', detect: 'Records matches. Bots notice nothing.', block: 'Refuses the bots chosen below.' }} />
        {p.bots.mode !== 'off' ? (
          <>
            <Toggle label="AI crawlers" hint="GPTBot, ClaudeBot, CCBot, Bytespider and others that collect pages for AI training." checked={p.bots.blockAiCrawlers} onChange={(v) => bots({ blockAiCrawlers: v })} />
            <Toggle label="Vulnerability scanners" hint="sqlmap, nikto, nuclei, masscan and similar tools." checked={p.bots.blockScanners} onChange={(v) => bots({ blockScanners: v })} />
            <Toggle label="Clients that send no user agent" hint="Mostly scripts. Some monitoring tools and APIs do this too." checked={p.bots.blockEmptyUa} onChange={(v) => bots({ blockEmptyUa: v })} />
            <Disclosure title="Your own names" hint={own ? `${p.bots.deny?.length ?? 0} matched, ${p.bots.allow?.length ?? 0} never matched` : 'Add a bot, or let your uptime monitor through'}>
              <div className="grid gap-5 sm:grid-cols-2">
                <ListField label="Also match these user agents" hint="Part of the name is enough, one per line." value={p.bots.deny} onChange={(v) => bots({ deny: v })} mono lines />
                <ListField label="Never match these" hint="For example your uptime monitor." value={p.bots.allow} onChange={(v) => bots({ allow: v })} mono lines />
              </div>
            </Disclosure>
          </>
        ) : null}
      </FormSection>
    )
  }
  if (section === 'geo') {
    return (
      <FormSection {...head} description="Who may come, by the country of their IP address.">
        <Choice label="Country rule" columns={3} value={p.geo.mode} onChange={(mode) => geo({ mode })} options={[
          { value: 'off', icon: CircleOff, title: 'Off', text: 'Visitors from everywhere.' },
          { value: 'deny', icon: Ban, title: 'Block listed countries', text: 'Everyone else may come.' },
          { value: 'allow', icon: ListChecks, title: 'Allow only listed countries', text: 'Everyone else is refused. Include your own.' },
        ]} />
        {p.geo.mode !== 'off' ? (
          <>
            <CountryField label="Countries" name="geo.countries" hint="Type a name to find a country." value={p.geo.countries} onChange={(v) => geo({ countries: v })} />
            <SelectField label="Addresses whose country is unknown" value={p.geo.unknown || 'allow'} onChange={(v) => geo({ unknown: v })} options={[{ value: 'allow', label: 'Let through' }, { value: 'deny', label: 'Block' }]} />
          </>
        ) : null}
      </FormSection>
    )
  }
  const mono = (label: string, name: string, value: string, onChange: (v: string) => void, placeholder: string, hint?: string) => (
    <Field label={label} name={name} hint={hint} wide>{(a) => <input {...a} value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} spellCheck={false} className="w-input h-(--w-ctl) px-3 font-mono text-[13px]" />}</Field>
  )
  const cors = p.headers.cors
  return (
    <>
      <FormSection {...head} description="Tell browsers how to treat the website. A header is added only when the app does not send its own.">
        <Toggle label="Stop browsers from guessing file types (X-Content-Type-Options)" checked={p.headers.contentTypeOptions} onChange={(v) => hdr({ contentTypeOptions: v })} />
        <SelectField label="Embedding in other sites (X-Frame-Options)" name="headers.frameOptions" value={p.headers.frameOptions ?? ''} onChange={(v) => hdr({ frameOptions: v })} options={[{ value: '', label: 'Not set' }, { value: 'SAMEORIGIN', label: 'Only by the website itself' }, { value: 'DENY', label: 'Never' }]} />
        <SelectField label="Referrer sent to other sites" name="headers.referrerPolicy" value={p.headers.referrerPolicy ?? ''} onChange={(v) => hdr({ referrerPolicy: v })} options={[{ value: '', label: 'Not set' }, { value: 'strict-origin-when-cross-origin', label: 'Only the domain (recommended)' }, { value: 'same-origin', label: 'Nothing' }, { value: 'no-referrer', label: 'Never any referrer' }]} />
      </FormSection>
      <FormSection title="Policies" icon={FileLock2} tone="indigo" description="What pages may load and use. Empty sends none.">
        {mono('Content-Security-Policy', 'headers.csp', p.headers.csp ?? '', (v) => hdr({ csp: v }), "default-src 'self'", 'A wrong policy breaks pages, so try “report only” first.')}
        {p.headers.csp ? <Toggle label="Report only (do not enforce)" checked={!!p.headers.cspReportOnly} onChange={(v) => hdr({ cspReportOnly: v })} /> : null}
        {mono('Permissions-Policy', 'headers.permissionsPolicy', p.headers.permissionsPolicy ?? '', (v) => hdr({ permissionsPolicy: v }), 'camera=(), microphone=(), geolocation=()')}
      </FormSection>
      <FormSection title="Calls from other websites" icon={Share2} tone="cyan" description="Needed when a page on another domain uses this one as its API.">
        <Toggle label="Allow other websites to call this one from the browser (CORS)" checked={!!cors} onChange={(v) => hdr({ cors: v ? { allowOrigins: [], allowMethods: ['GET', 'POST'], allowHeaders: [], allowCredentials: false, maxAgeSec: 600 } : null })} />
        {cors ? (
          <>
            <ListField label="Allowed origins" name="headers.cors.allowOrigins" placeholder="https://app.example.com" hint="A single * allows every site (not together with credentials)." value={cors.allowOrigins} onChange={(v) => hdr({ cors: { ...cors, allowOrigins: v } })} />
            <TextField label="Methods" value={(cors.allowMethods ?? []).join(' ')} onChange={(v) => hdr({ cors: { ...cors, allowMethods: v.toUpperCase().split(/[\s,]+/).filter(Boolean) } })} mono />
            <TextField label="Request headers" value={(cors.allowHeaders ?? []).join(' ')} onChange={(v) => hdr({ cors: { ...cors, allowHeaders: v.split(/[\s,]+/).filter(Boolean) } })} placeholder="Content-Type Authorization" mono />
            <Toggle label="Allow cookies and sign-in data" checked={!!cors.allowCredentials} onChange={(v) => hdr({ cors: { ...cors, allowCredentials: v } })} />
          </>
        ) : null}
      </FormSection>
    </>
  )
}

// ---- the country database ----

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
    <section aria-label="Country database" className="keep-card mb-8 rounded-card border border-line bg-surface px-5 py-4 shadow-card">
      <Load q={q} rows={2}>
        {(d) => {
          const src = d.geoip?.source
          const about = src === 'builtin'
            ? `DB-IP “IP to Country Lite” from ${d.geoip!.built}, which comes with Wabby. A newer one arrives with each Wabby update. You can upload another database in .mmdb format (for example MaxMind GeoLite2 Country) to use that instead. Lookups happen on this server; no address is sent anywhere.`
            : src === 'uploaded'
              ? `Your own database (${d.geoip!.type}, from ${d.geoip!.built}), kept across updates.${d.geoip!.builtinAvailable ? ' Remove it to go back to the one that comes with Wabby.' : ''} Lookups happen on this server; no address is sent anywhere.`
              : 'Country rules need a database, and this installation has none. Get a free one in .mmdb format (DB-IP “IP to Country Lite”, or MaxMind GeoLite2 Country with a free account) and upload it here. Lookups happen on this server; no address is sent anywhere.'
          return (
            <div className="flex flex-wrap items-center gap-x-5 gap-y-4">
              <span className="grid size-10 shrink-0 place-items-center rounded-[11px] text-white" style={{ background: `var(--tone-${d.geoipInstalled ? 'teal' : 'amber'})` }} aria-hidden><Database size={18} /></span>
              <div className="min-w-0 flex-1 basis-56">
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                  <h2 className="text-[15px] font-semibold">Country database</h2>
                  {!d.geoipInstalled ? <Status of="missing">Not installed</Status> : d.settings.geoip ? (engine.data?.status?.geoipLoaded ? <Status of="on">In use</Status> : <Status of="notPublished">Publish to load it</Status>) : <Status of="off">Country lookup is off</Status>}
                </div>
                <Hint className="mt-0.5 max-w-[70ch]">{about}</Hint>
                {src === 'builtin' ? <a className="text-[13px] text-primary-ink hover:underline" href="https://db-ip.com" target="_blank" rel="noreferrer">IP Geolocation by DB-IP</a> : null}
              </div>
              <div className="flex flex-wrap gap-2">
                {isAdmin ? <><input ref={input} type="file" accept=".mmdb" hidden onChange={(e) => e.target.files?.[0] && send(e.target.files[0])} /><Button small variant={d.geoipInstalled ? 'secondary' : 'primary'} icon={Upload} busy={pct !== null} onClick={() => input.current?.click()}>{pct !== null ? `${pct}%` : src === 'builtin' ? 'Upload another database' : d.geoipInstalled ? 'Replace database' : 'Upload database'}</Button></> : null}
                {canWrite && d.geoipInstalled ? <Button small busy={toggle.isPending} onClick={() => toggle.mutate(!d.settings.geoip)}>{d.settings.geoip ? 'Switch country lookup off' : 'Switch country lookup on'}</Button> : null}
                {isAdmin && d.geoipInstalled && src !== 'builtin' && (!d.settings.geoip || d.geoip?.builtinAvailable) ? <Button small variant="danger" icon={Trash2} busy={remove.isPending} onClick={() => remove.mutate()}>Remove</Button> : null}
              </div>
            </div>
          )
        }}
      </Load>
    </section>
  )
}

// ---- one part of every profile ----

function PartForm({ profile, section, onDirty }: { profile: Res<Profile>; section: Section; onDirty: (dirty: boolean) => void }) {
  const { canWrite } = useAuth()
  const toast = useToast()
  const save = useSave<Profile>('profiles')
  const [v, setV] = useState<Profile>(() => clone({ ...blankProfile, ...profile.data }))
  const [round, setRound] = useState(0)
  const dirty = JSON.stringify(v) !== JSON.stringify({ ...blankProfile, ...profile.data })
  useEffect(() => { onDirty(dirty) }, [dirty]) // eslint-disable-line
  return (
    <FormErrors error={save.error}>
      <fieldset key={round} disabled={!canWrite} className="min-w-0">
        <ProfileSection section={section} title={profile.name} value={v} set={(p) => setV((o) => ({ ...o, ...p }))} />
      </fieldset>
      {canWrite ? <SaveBar dirty={dirty} busy={save.isPending} error={save.error} text={`${profile.name} has unsaved changes`}
        onSave={() => save.mutate({ id: profile.id, version: profile.version, data: v }, { onSuccess: () => toast('Saved to the draft. Publish to make it live.') })}
        onUndo={() => (setV(clone({ ...blankProfile, ...profile.data })), save.reset(), setRound(round + 1))} /> : null}
    </FormErrors>
  )
}

/** The profiles as a menu, and the part of the chosen one beside it. Every form stays open behind it, so nothing typed is lost by looking at another profile. */
function PartPage({ rows, section }: { rows: Res<Profile>[]; section: Section }) {
  const [chosen, setChosen] = useState('')
  const [dirty, setDirty] = useState<Record<string, boolean>>({})
  const part = partOf(section)
  const sel = rows.some((r) => r.id === chosen) ? chosen : rows[0].id
  const look = (p: Profile): { icon: LucideIcon; tone: Tone } => (section === 'bots' ? { off: { icon: CircleOff, tone: 'slate' as Tone }, detect: { icon: Eye, tone: 'blue' as Tone }, block: { icon: ShieldCheck, tone: 'green' as Tone } }[p.bots.mode] : undefined) ?? { icon: part.icon, tone: part.on(p) ? part.tone : 'slate' }
  return (
    <div className="w-split">
      <SectionNav label="Security profiles" value={sel} onChange={setChosen} items={rows.map((r) => ({ id: r.id, label: r.name, ...look(r.data), meta: dirty[r.id] ? <span className="font-medium text-warn">Not saved</span> : part.meta(r.data) }))} />
      <div className="min-w-0">
        {rows.map((r) => <div key={r.id + r.version} hidden={r.id !== sel}><PartForm profile={r} section={section} onDirty={(d) => setDirty((o) => ({ ...o, [r.id]: d }))} /></div>)}
      </div>
    </div>
  )
}

/** One row of tabs for the profiles and the views that edit one part of every profile. */
function ProfilesNav() {
  return <SubNav items={[{ to: '/security/policies', label: 'Profiles', icon: SlidersHorizontal }, { to: '/security/rules', label: 'Custom rules', icon: ListFilter }, { to: '/security/rates', label: 'Rate limits', icon: Gauge }, { to: '/security/bots', label: 'Bots', icon: Bot }, { to: '/security/geo', label: 'Countries', icon: Globe2 }]} />
}

const pages = {
  rules: { title: 'Custom rules', icon: ListFilter, text: 'Your own rules to block, allow, redirect or log requests. They look at the path, method, address, IP list, country, user agent, headers and more. A website gets them through its security profile, and can have rules of its own.' },
  bots: { title: 'Bots', icon: Bot, text: 'Rules for crawlers and automated tools. A website gets them through its security profile.' },
  rates: { title: 'Rate limits', icon: Gauge, text: 'How many requests a visitor may send. A website gets its limits through its security profile.' },
  geo: { title: 'Countries', icon: Globe2, text: 'Allow or block visitors by country. A website gets the rule through its security profile.' },
}

// ---- the profiles ----

/** How strict the firewall is, as four bars. */
function Level({ p }: { p: Profile }) {
  const n = p.waf.mode === 'off' ? 0 : p.waf.paranoiaLevel
  return (
    <span className="inline-flex items-center gap-2.5" title={n ? `Strictness ${n} of 4` : undefined}>
      <span className="flex h-4 items-end gap-[3px]" aria-hidden>
        {[1, 2, 3, 4].map((i) => <span key={i} className="w-[5px] rounded-[2px]" style={{ height: 4 + i * 3, background: i <= n ? `var(--tone-${p.waf.mode === 'block' ? 'green' : 'blue'})` : 'var(--w-line)' }} />)}
      </span>
      {n ? <span className="text-[13px] whitespace-nowrap text-muted">Level {n}</span> : null}
    </span>
  )
}

/** Which parts of a profile do something: lit when on, with a number where there are several. */
function PartStrip({ p }: { p: Profile }) {
  const count: Partial<Record<Section, number>> = { rules: p.customRules?.length, rates: p.rateLimits?.length, geo: p.geo.mode === 'off' ? 0 : p.geo.countries?.length }
  return (
    <ul className="flex gap-1.5">
      {(['rules', 'rates', 'bots', 'geo', 'bans', 'answers'] as Section[]).map(partOf).map((x) => {
        const on = x.on(p)
        const ink = `var(--tone-${x.tone}-ink)`
        return (
          <li key={x.id} title={`${x.label}: ${x.meta(p)}`} className={cls('inline-flex h-7 min-w-7 items-center justify-center gap-1 rounded-lg px-1.5 text-[12.5px] font-semibold tnum', !on && 'text-muted opacity-45')} style={on ? { color: ink, background: `color-mix(in srgb, ${ink} 14%, transparent)` } : undefined}>
            <x.icon size={15} aria-hidden />
            {on && count[x.id] ? <span aria-hidden>{count[x.id]}</span> : null}
            <span className="sr-only">{x.label}: {x.meta(p)}</span>
          </li>
        )
      })}
    </ul>
  )
}

const profileLook: Record<string, [LucideIcon, Tone]> = { block: [ShieldCheck, 'green'], detect: [Eye, 'blue'], off: [ShieldOff, 'slate'] }

function ProfileName({ r }: { r: Res<Profile> }) {
  const [Icon, tone] = profileLook[r.data.waf.mode] ?? profileLook.off
  const first = r.data.rateLimits?.[0]
  return (
    <span className="flex items-center gap-3.5">
      <span className="grid size-10 shrink-0 place-items-center rounded-[11px] text-white" style={{ background: `var(--tone-${tone})` }} aria-hidden><Icon size={18} /></span>
      <span className="min-w-0">
        <span className="block text-[15px] font-semibold">{r.name}</span>
        <span className="w-hint block"><span className="md:hidden">{modeMeta[r.data.waf.mode]}. </span>{first ? limitText(first) : 'No rate limit'}</span>
      </span>
    </span>
  )
}

/** The form of a profile: its parts as a menu, each with how it is set now. */
function ProfileForm({ v, set }: { v: Profile; set: (p: Partial<Profile>) => void }) {
  const [tab, setTab] = useState<Section>('waf')
  // The parts that the server found something wrong in say so in the menu.
  const wrong: Record<Section, boolean> = {
    waf: !!useFieldError('waf'), answers: !!useFieldError('responses'), bans: !!useFieldError('autoBan'), rules: !!useFieldError('customRules'),
    rates: !!useFieldError('rateLimits'), bots: !!useFieldError('bots'), geo: !!useFieldError('geo'), headers: !!useFieldError('headers'),
  }
  const meta = (x: Part): ReactNode => (wrong[x.id] ? <span className="font-medium text-bad">Check this part</span> : x.meta(v))
  return (
    <>
      <div className="grid items-end gap-x-8 gap-y-3 pb-2 md:grid-cols-2">
        <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} />
        <p className="w-hint flex min-h-(--w-ctl) items-center">{describeProfile(v)}</p>
      </div>
      <div className="w-split">
        <SectionNav label="Parts of this profile" value={tab} onChange={setTab} items={parts.map((x) => ({ id: x.id, label: x.label, icon: x.icon, tone: x.on(v) ? x.tone : 'slate', meta: meta(x) }))} />
        <div className="min-w-0"><ProfileSection key={tab} section={tab} value={v} set={set} /></div>
      </div>
    </>
  )
}

export default function Profiles({ section }: { section: 'all' | 'rules' | 'bots' | 'rates' | 'geo' }) {
  const { canWrite } = useAuth()
  const list = useList<Profile>('profiles')
  const sites = useList<Site>('sites')
  const [edit, setEdit] = useState<Res<Profile> | 'new' | null>(null)
  const [template, setTemplate] = useState<Profile>(blankProfile)
  const [remove, setRemove] = useState<Res<Profile> | null>(null)
  const usedBy = (id: string) => (sites.data ?? []).filter((s) => s.data.profileId === id || s.data.routes.some((r) => r.profileId === id)).length

  if (section !== 'all') {
    const pg = pages[section]
    return (
      <>
        <PageHeader title={pg.title} description={pg.text} />
        <ProfilesNav />
        {section === 'geo' ? <GeoDatabase /> : null}
        <Load q={list}>{(rows) => (rows.length === 0 ? <Card><EmptyState icon={pg.icon} title="No security profiles" /></Card> : <PartPage key={section} rows={rows} section={section} />)}</Load>
      </>
    )
  }
  return (
    <>
      <PageHeader title="Security profiles" description="How strictly a website is protected. A profile bundles the firewall, custom rules, rate limits, bot rules, country rules and browser headers. Assign one to a website, or to a single route." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => (setTemplate(blankProfile), setEdit('new'))}>New profile</Button> : undefined} />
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
              onRowClick={canWrite ? (r) => setEdit(r) : undefined}
              empty={<EmptyState icon={SlidersHorizontal} title="No security profiles" />}
              columns={[
                { key: 'name', header: 'Profile', sort: r => r.name, cell: (r) => <ProfileName r={r} /> },
                { key: 'waf', header: 'Firewall', cell: (r) => <Status of={r.data.waf.mode === 'block' ? 'protected' : r.data.waf.mode === 'detect' ? 'watching' : 'unprotected'} />, hideBelow: 'md' },
                { key: 'level', header: 'Strictness', cell: (r) => <Level p={r.data} />, hideBelow: 'lg' },
                { key: 'parts', header: 'Also protects with', cell: (r) => <PartStrip p={r.data} />, hideBelow: 'md' },
                { key: 'used', header: 'Used by', sort: r => usedBy(r.id), cell: (r) => { const n = usedBy(r.id); return n ? <span className="whitespace-nowrap">{plural(n, 'website')}</span> : <span className="text-muted">Not used</span> } },
                {
                  key: 'menu', header: '', align: 'right', width: '56px',
                  cell: (r) => canWrite ? <RowMenu items={[
                    { label: 'Edit', icon: Pencil, onClick: () => setEdit(r) },
                    { label: 'Duplicate', icon: Copy, onClick: () => (setTemplate({ ...clone(r.data), id: undefined, name: r.name + ' copy' }), setEdit('new')) },
                    { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) },
                  ]} /> : null,
                },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog<Profile> kind="profiles" item={edit} blank={template} noun="security profile" icon={ShieldCheck} onClose={() => setEdit(null)} width={1120}>
        {(v, set) => <ProfileForm v={v} set={set} />}
      </EditDialog>
      <DeleteDialog kind="profiles" item={remove} noun="security profile" onClose={() => setRemove(null)}>A profile that a website or route still uses cannot be deleted.</DeleteDialog>
    </>
  )
}
