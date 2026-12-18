// The editor for custom rules, shared by security profiles and websites. A rule matches when
// any of its groups matches; a group matches when all of its conditions match.
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Copy, FlaskConical, ListFilter, Plus, Trash2, X } from 'lucide-react'
import { get, post } from './api'
import type { CustomRule, RuleCondition } from './api'
import { clone, cls } from './lib'
import { ListSelect } from './iplists'
import { CountryPicker, Dropdown, Segmented, TagInput } from './pick'
import { Badge, Button, Dialog, IconButton, KeyValueField, SelectField, TextField, errText, useFieldError } from './ui'

export const ruleFields: { value: string; label: string; hint: string }[] = [
  { value: 'path', label: 'Path', hint: 'The path without the query, cleaned up: /a//b/../c is /a/c.' },
  { value: 'uri', label: 'Path and query', hint: 'The path with the query, as sent.' },
  { value: 'query', label: 'Query string', hint: 'Everything after the ?.' },
  { value: 'arg', label: 'Query parameter', hint: 'One parameter of the query, by name.' },
  { value: 'method', label: 'Method', hint: 'GET, POST and so on.' },
  { value: 'ip', label: 'Visitor address', hint: 'The address of the visitor, behind a CDN the real one.' },
  { value: 'country', label: 'Country', hint: 'Needs the country database.' },
  { value: 'userAgent', label: 'User agent', hint: 'What the client says it is.' },
  { value: 'referer', label: 'Referrer', hint: 'The page the visitor came from.' },
  { value: 'header', label: 'Header', hint: 'Any request header, by name.' },
  { value: 'host', label: 'Host', hint: 'The domain the request is for.' },
]

const opLabel: Record<string, string> = {
  equals: 'is', notEquals: 'is not', contains: 'contains', notContains: 'does not contain', startsWith: 'starts with', endsWith: 'ends with',
  regex: 'matches the pattern', notRegex: 'does not match the pattern', in: 'is one of', notIn: 'is none of', exists: 'is present', notExists: 'is missing',
  inList: 'is in the IP list', notInList: 'is not in the IP list',
}
const textOps = ['equals', 'notEquals', 'contains', 'notContains', 'startsWith', 'endsWith', 'regex', 'notRegex', 'in', 'notIn']
const fieldOps: Record<string, string[]> = {
  path: textOps, uri: textOps, host: textOps,
  query: [...textOps, 'exists', 'notExists'], arg: [...textOps, 'exists', 'notExists'], userAgent: [...textOps, 'exists', 'notExists'],
  referer: [...textOps, 'exists', 'notExists'], header: [...textOps, 'exists', 'notExists'],
  method: ['equals', 'notEquals', 'in', 'notIn'], ip: ['in', 'notIn', 'inList', 'notInList'], country: ['in', 'notIn'],
}
const many = (op: string) => op === 'in' || op === 'notIn'
const noValue = (op: string) => op === 'exists' || op === 'notExists'
const listOp = (op: string) => op === 'inList' || op === 'notInList'
const caseOps = new Set(['equals', 'notEquals', 'contains', 'notContains', 'startsWith', 'endsWith', 'in', 'notIn'])
const methods = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS']

const statusText: Record<number, string> = { 403: '403 Forbidden', 404: '404 Not found', 410: '410 Gone', 429: '429 Too many requests', 444: 'Close the connection (444)' }

export const blankRule = (): CustomRule => ({ name: '', enabled: true, groups: [{ conditions: [{ field: 'path', op: 'startsWith', value: '' }] }], action: 'block', status: 403 })

/** A short sentence for a rule, for the folded view. */
function summary(r: CustomRule): string {
  const cond = (c: RuleCondition) => {
    const f = ruleFields.find((x) => x.value === c.field)?.label.toLowerCase() ?? c.field
    const name = c.name ? ` ${c.name}` : ''
    const v = noValue(c.op) ? '' : listOp(c.op) ? '' : many(c.op) ? ` ${(c.values ?? []).slice(0, 3).join(', ')}${(c.values?.length ?? 0) > 3 ? '…' : ''}` : ` ${c.value ?? ''}`
    return `${f}${name} ${opLabel[c.op] ?? c.op}${v}`
  }
  return r.groups.map((g) => g.conditions.map(cond).join(' and ')).join(', or ')
}

function actionBadge(r: CustomRule) {
  if (r.action === 'allow') return <Badge tone="ok">Allow</Badge>
  if (r.action === 'log') return <Badge tone="info">Log only</Badge>
  if (r.action === 'redirect') return <Badge tone="info">Redirect</Badge>
  return <Badge tone="bad">{r.status === 444 ? 'Close' : `Block ${r.status ?? 403}`}</Badge>
}

function ConditionRow({ c, set, remove, name, label }: { c: RuleCondition; set: (p: Partial<RuleCondition>) => void; remove?: () => void; name: string; label: string }) {
  const ops = fieldOps[c.field] ?? textOps
  const err = useFieldError(name)
  // Every hook runs on every render; only then pick the first message.
  const errs = [useFieldError(`${name}.value`), useFieldError(`${name}.values`), useFieldError(`${name}.listId`), useFieldError(`${name}.name`), useFieldError(`${name}.op`), useFieldError(`${name}.field`)]
  const valueErr = errs.find(Boolean)
  const changeField = (field: string) => {
    const next = fieldOps[field] ?? textOps
    const op = next.includes(c.op) ? c.op : next[0]
    set({ field, op, name: field === 'header' || field === 'arg' ? c.name ?? '' : undefined, value: many(op) || listOp(op) ? undefined : '', values: many(op) ? [] : undefined, listId: listOp(op) ? '' : undefined })
  }
  const changeOp = (op: string) => set({ op, value: many(op) || listOp(op) || noValue(op) ? undefined : c.value ?? '', values: many(op) ? (c.values?.length ? c.values : c.value ? [c.value] : []) : undefined, listId: listOp(op) ? c.listId ?? '' : undefined })
  return (
    <div role="group" aria-label={label} className="space-y-1.5">
      <div className="flex flex-wrap items-start gap-2">
        <Dropdown label={`${label}: what to check`} small minWidth={220} value={c.field} onChange={changeField} options={ruleFields.map((f) => ({ value: f.value, label: f.label, hint: f.hint }))} className="w-40" />
        {c.field === 'header' || c.field === 'arg' ? (
          <input aria-label={`${label}: ${c.field === 'header' ? 'header' : 'parameter'} name`} value={c.name ?? ''} placeholder={c.field === 'header' ? 'X-Api-Key' : 'id'} onChange={(e) => set({ name: e.target.value })} className="h-8 w-36 rounded-input border border-line bg-bg px-2.5 font-mono text-[13px]" />
        ) : null}
        <Dropdown label={`${label}: comparison`} small minWidth={200} value={c.op} onChange={changeOp} options={ops.map((o) => ({ value: o, label: opLabel[o] ?? o }))} className="w-48" />
        <div className="min-w-48 flex-1">
          {noValue(c.op) ? null : listOp(c.op) ? (
            <ListSelect small label={`${label}: IP list`} value={c.listId ?? ''} onChange={(listId) => set({ listId })} aria-invalid={!!valueErr} />
          ) : many(c.op) ? (
            c.field === 'country' ? <CountryPicker value={c.values} onChange={(values) => set({ values })} aria-invalid={!!valueErr} />
              : c.field === 'method' ? <TagInput value={c.values} onChange={(values) => set({ values })} normalize={(v) => v.toUpperCase()} placeholder="GET POST" aria-invalid={!!valueErr} />
                : <TagInput value={c.values} onChange={(values) => set({ values })} placeholder={c.field === 'ip' ? '203.0.113.0/24' : 'Press Enter after each value'} aria-invalid={!!valueErr} />
          ) : c.field === 'method' ? (
            <Dropdown label={`${label}: value`} small value={c.value ?? ''} onChange={(value) => set({ value })} options={methods.map((m) => ({ value: m, label: m }))} />
          ) : (
            <input aria-label={`${label}: value`} aria-invalid={!!valueErr} value={c.value ?? ''} onChange={(e) => set({ value: e.target.value })}
              placeholder={c.op === 'regex' || c.op === 'notRegex' ? '^/(wp-admin|xmlrpc\\.php)' : c.field === 'path' ? '/admin' : ''}
              className="h-8 w-full rounded-input border border-line bg-bg px-2.5 font-mono text-[13px] aria-[invalid=true]:border-bad" />
          )}
        </div>
        {remove ? <IconButton icon={X} label={`Remove ${label.toLowerCase()}`} onClick={remove} /> : null}
      </div>
      {caseOps.has(c.op) && !['method', 'country', 'ip'].includes(c.field) ? (
        <label className="ml-0.5 inline-flex items-center gap-2 text-[12px] text-muted">
          <input type="checkbox" checked={!!c.caseSensitive} onChange={(e) => set({ caseSensitive: e.target.checked || undefined })} /> Upper and lower case must match
        </label>
      ) : null}
      {valueErr || err ? <p className="text-[12px] text-bad">{valueErr ?? err}</p> : null}
    </div>
  )
}

function RuleForm({ r, set, prefix }: { r: CustomRule; set: (p: Partial<CustomRule>) => void; prefix: string }) {
  const groups = r.groups
  const setGroup = (gi: number, conditions: RuleCondition[]) => set({ groups: groups.map((g, j) => (j === gi ? { conditions } : g)) })
  const groupErr = useFieldError(`${prefix}.groups`)
  return (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <TextField label="Name" name={`${prefix}.name`} value={r.name} onChange={(name) => set({ name })} placeholder="Block the admin area" />
        <TextField label="Description" name={`${prefix}.description`} hint="Optional, for your team." value={r.description ?? ''} onChange={(description) => set({ description })} />
      </div>
      <div>
        <div className="mb-1.5 text-[13px] font-medium">When a request matches</div>
        <div className="space-y-2">
          {groups.map((g, gi) => (
            <div key={gi}>
              {gi > 0 ? <div className="my-2 text-[12px] font-semibold text-muted">or</div> : null}
              <div role="group" aria-label={`Set ${gi + 1}`} className="space-y-3 rounded-card border border-line bg-raised/30 p-3">
                <div className="flex items-center justify-between text-[12px] text-muted">
                  <span>{g.conditions.length > 1 ? 'All of these' : 'This'}</span>
                  {groups.length > 1 ? <IconButton icon={Trash2} label={`Remove set ${gi + 1}`} onClick={() => set({ groups: groups.filter((_, j) => j !== gi) })} /> : null}
                </div>
                {g.conditions.map((c, ci) => (
                  <ConditionRow key={ci} c={c} name={`${prefix}.groups[${gi}].conditions[${ci}]`} label={`Condition ${ci + 1}${groups.length > 1 ? ` of set ${gi + 1}` : ''}`}
                    set={(p) => setGroup(gi, g.conditions.map((x, k) => (k === ci ? { ...x, ...p } : x)))}
                    remove={g.conditions.length > 1 ? () => setGroup(gi, g.conditions.filter((_, k) => k !== ci)) : undefined} />
                ))}
                <Button small icon={Plus} onClick={() => setGroup(gi, [...g.conditions, { field: 'method', op: 'equals', value: 'POST' }])}>And</Button>
              </div>
            </div>
          ))}
          <Button small icon={Plus} onClick={() => set({ groups: [...groups, { conditions: [{ field: 'path', op: 'startsWith', value: '' }] }] })}>Or another set</Button>
          {groupErr ? <p className="text-[12px] text-bad">{groupErr}</p> : null}
        </div>
      </div>
      <div className="space-y-3">
        <div className="mb-1.5 text-[13px] font-medium">Then</div>
        <Segmented label="Then" value={r.action} onChange={(action) => set({ action, status: action === 'block' ? r.status || 403 : undefined, redirectTo: action === 'redirect' ? r.redirectTo ?? '' : undefined, redirectCode: action === 'redirect' ? r.redirectCode || 302 : undefined })}
          options={[{ value: 'block', label: 'Block' }, { value: 'allow', label: 'Allow' }, { value: 'redirect', label: 'Redirect' }, { value: 'log', label: 'Log only' }]} />
        <p className="text-[13px] text-muted">
          {r.action === 'allow' ? 'The request skips the rest of the custom rules, the country and bot rules, rate limits and the firewall. Sign-in protection still applies.'
            : r.action === 'log' ? 'The request is recorded as a security event and goes on to the next rule.'
              : r.action === 'redirect' ? 'The visitor is sent to another address.' : 'The request is refused.'}
        </p>
        {r.action === 'block' ? <SelectField label="Answer" name={`${prefix}.status`} className="max-w-72" value={String(r.status ?? 403)} onChange={(v) => set({ status: Number(v) })} options={Object.entries(statusText).map(([k, label]) => ({ value: k, label }))} /> : null}
        {r.action === 'redirect' ? (
          <div className="grid gap-4 sm:grid-cols-[1fr_200px]">
            <TextField label="To" name={`${prefix}.redirectTo`} mono value={r.redirectTo ?? ''} onChange={(redirectTo) => set({ redirectTo })} placeholder="https://example.com/ or /maintenance" />
            <SelectField label="Code" name={`${prefix}.redirectCode`} value={String(r.redirectCode ?? 302)} onChange={(v) => set({ redirectCode: Number(v) })} options={[{ value: '302', label: '302 Temporary' }, { value: '307', label: '307 Temporary' }, { value: '301', label: '301 Permanent' }, { value: '308', label: '308 Permanent' }]} />
          </div>
        ) : null}
      </div>
    </div>
  )
}

type TestResult = { matches: { id: string; name: string; action: string }[]; decision: string }

function TestDialog({ rules, onClose }: { rules: CustomRule[]; onClose: () => void }) {
  const [t, setT] = useState({ method: 'GET', url: '/', ip: '', country: '', headers: {} as Record<string, string> })
  const run = useMutation({ mutationFn: () => post<TestResult>('/custom-rules/test', { ...t, rules }) })
  const r = run.data
  const decided = r?.matches.find((m) => m.id === r.decision)
  const actionWord = (a: string) => (a === 'allow' ? 'allowed' : a === 'redirect' ? 'redirected' : a === 'log' ? 'logged' : 'blocked')
  return (
    <Dialog open onClose={onClose} width={620} title="Try the rules on a request" footer={<><Button onClick={onClose}>Close</Button><Button variant="primary" icon={FlaskConical} busy={run.isPending} onClick={() => run.mutate()}>Try</Button></>}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">Checks the rules as they are in this form, saved or not. Nothing is sent to your websites.</p>
        <div className="grid gap-4 sm:grid-cols-[140px_1fr]">
          <SelectField label="Method" value={t.method} onChange={(method) => setT({ ...t, method })} options={methods.map((m) => ({ value: m, label: m }))} />
          <TextField label="Address" mono value={t.url} onChange={(url) => setT({ ...t, url })} placeholder="https://example.com/admin?id=1" />
          <TextField label="Visitor address" mono value={t.ip} onChange={(ip) => setT({ ...t, ip })} placeholder="203.0.113.7" />
          <TextField label="Country" value={t.country} onChange={(country) => setT({ ...t, country: country.toUpperCase().slice(0, 2) })} placeholder="DE" />
        </div>
        <KeyValueField label="Headers" value={t.headers} onChange={(headers) => setT({ ...t, headers })} keyLabel="Header" />
        {run.error ? <p className="text-[13px] text-bad" role="alert">{errText(run.error)}</p> : null}
        {r ? (
          <div role="status" className="rounded-card border border-line p-3 text-[13px]">
            {r.matches.length === 0 ? <p>No rule matches. The request goes on to the other checks.</p> : (
              <>
                <p className="font-medium">{decided ? `${decided.name || 'A rule'} decides: the request is ${actionWord(decided.action)}.` : 'Only log rules match. The request goes on to the other checks.'}</p>
                <ul className="mt-2 list-disc space-y-0.5 pl-5 text-muted">{r.matches.map((m) => <li key={m.id}>{m.name || m.id}: {actionWord(m.action)}</li>)}</ul>
              </>
            )}
          </div>
        ) : null}
      </div>
    </Dialog>
  )
}

/**
 * The custom rules of one website or security profile. `hitKey` is the prefix of the engine's
 * hit counters ("site:<id>" or "profile:<id>"); empty for one that is not saved yet.
 */
export function CustomRules({ value, onChange, hitKey, intro }: { value: CustomRule[] | undefined; onChange: (v: CustomRule[]) => void; hitKey?: string; intro?: string }) {
  const rules = value ?? []
  const [open, setOpen] = useState<number | null>(null)
  const [testing, setTesting] = useState(false)
  const hits = useQuery({ queryKey: ['engine', 'rule-hits'], queryFn: () => get<Record<string, number>>('/custom-rules/hits'), refetchInterval: 15000, retry: false, enabled: !!hitKey })
  const setRule = (i: number, p: Partial<CustomRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...p } : r)))
  const move = (i: number, d: number) => {
    const next = [...rules]
    const [r] = next.splice(i, 1)
    next.splice(i + d, 0, r)
    onChange(next)
    if (open === i) setOpen(i + d)
  }
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p className="max-w-2xl text-[13px] text-muted">{intro ?? 'Your own rules, checked from top to bottom after the IP rules and before the country rules, bots, rate limits and firewall. The first rule that blocks, allows or redirects decides; a log rule records the request and goes on.'}</p>
        {rules.length ? <Button small icon={FlaskConical} onClick={() => setTesting(true)}>Try on a request</Button> : null}
      </div>
      {rules.map((r, i) => {
        const n = hitKey && r.id ? hits.data?.[`${hitKey}:${r.id}`] : undefined
        const unfolded = open === i
        return (
          <div key={r.id ?? `new-${i}`} role="group" aria-label={r.name || `Rule ${i + 1}`} className={cls('rounded-card border', unfolded ? 'border-primary-ink/40' : 'border-line', !r.enabled && 'opacity-70')}>
            <div className="flex items-center gap-2 p-2.5 pl-3">
              <button type="button" className="flex min-w-0 flex-1 items-center gap-2 text-left" aria-expanded={unfolded} onClick={() => setOpen(unfolded ? null : i)}>
                {unfolded ? <ChevronDown size={16} aria-hidden /> : <ChevronRight size={16} aria-hidden />}
                <span className="w-6 shrink-0 text-[12px] text-muted tnum">{i + 1}.</span>
                <span className="min-w-0">
                  <span className="block truncate font-medium">{r.name || 'Rule without a name'}</span>
                  <span className="block truncate text-[12px] text-muted">{summary(r)}</span>
                </span>
              </button>
              {actionBadge(r)}
              {n !== undefined ? <span className="hidden text-[12px] text-muted tnum sm:inline" title="Matches since the engine started">{n.toLocaleString()} {n === 1 ? 'match' : 'matches'}</span> : null}
              <label className="inline-flex items-center gap-1.5 text-[12px] text-muted"><input type="checkbox" aria-label={`${r.name || `Rule ${i + 1}`} on`} checked={r.enabled} onChange={(e) => setRule(i, { enabled: e.target.checked })} /> On</label>
              <IconButton icon={ArrowUp} label={`Move ${r.name || `rule ${i + 1}`} up`} disabled={i === 0} onClick={() => move(i, -1)} />
              <IconButton icon={ArrowDown} label={`Move ${r.name || `rule ${i + 1}`} down`} disabled={i === rules.length - 1} onClick={() => move(i, 1)} />
              <IconButton icon={Copy} label={`Duplicate ${r.name || `rule ${i + 1}`}`} onClick={() => (onChange([...rules.slice(0, i + 1), { ...clone(r), id: undefined, name: r.name ? `${r.name} copy` : '' }, ...rules.slice(i + 1)]), setOpen(i + 1))} />
              <IconButton icon={Trash2} label={`Remove ${r.name || `rule ${i + 1}`}`} onClick={() => (onChange(rules.filter((_, j) => j !== i)), setOpen(null))} />
            </div>
            {unfolded ? <div className="border-t border-line p-4"><RuleForm r={r} set={(p) => setRule(i, p)} prefix={`customRules[${i}]`} /></div> : null}
          </div>
        )
      })}
      {rules.length === 0 ? (
        <div className="rounded-card border border-dashed border-line p-6 text-center text-[13px] text-muted">
          <ListFilter className="mx-auto mb-2" size={20} aria-hidden />
          No custom rules. For example: block /wp-admin on a website without WordPress, allow your monitoring by its header, or send old paths elsewhere.
        </div>
      ) : null}
      <Button small icon={Plus} disabled={rules.length >= 100} onClick={() => (onChange([...rules, blankRule()]), setOpen(rules.length))}>Add a rule</Button>
      {testing ? <TestDialog rules={rules} onClose={() => setTesting(false)} /> : null}
    </div>
  )
}

