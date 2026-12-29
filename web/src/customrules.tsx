import { gloss } from './CategoryIcon'
// The editor for custom rules, shared by security profiles and websites. A rule matches when
// any of its groups matches; a group matches when all of its conditions match.
import { Fragment, useId, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { ArrowDown, ArrowRight, ArrowUp, Ban, CaseSensitive, ChevronDown, CircleCheck, Copy, CornerUpRight, Eye, FlaskConical, ListFilter, Plus, Trash2, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, post } from './api'
import type { CustomRule, RuleCondition } from './api'
import { clone, cls } from './lib'
import { ListSelect } from './iplists'
import { CountryPicker, Dropdown, TagInput } from './pick'
import { Button, Choice, Dialog, IconButton, KeyValueField, SelectField, TextField, errText, useFieldError } from './ui'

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
const regex = (op: string) => op === 'regex' || op === 'notRegex'
const caseOps = new Set(['equals', 'notEquals', 'contains', 'notContains', 'startsWith', 'endsWith', 'in', 'notIn'])
const methods = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS']

const statusText: Record<number, string> = { 403: '403 Forbidden', 404: '404 Not found', 410: '410 Gone', 429: '429 Too many requests', 444: 'Close the connection (444)' }

export const blankRule = (): CustomRule => ({ name: '', enabled: true, groups: [{ conditions: [{ field: 'path', op: 'startsWith', value: '' }] }], action: 'block', status: 403 })

/** What a rule looks at, for the folded view: the values stand out, the words between them do not. */
function Summary({ r }: { r: CustomRule }) {
  const cond = (c: RuleCondition) => {
    const f = ruleFields.find((x) => x.value === c.field)?.label.toLowerCase() ?? c.field
    const v = noValue(c.op) || listOp(c.op) ? '' : many(c.op) ? `${(c.values ?? []).slice(0, 3).join(', ')}${(c.values?.length ?? 0) > 3 ? '…' : ''}` : c.value ?? ''
    return <>{f}{c.name ? ` ${c.name}` : ''} {opLabel[c.op] ?? c.op}{v ? <> <span className="font-data font-medium text-ink">{v}</span></> : null}</>
  }
  return (
    <span className="w-hint line-clamp-2 break-words">
      {r.groups.map((g, gi) => (
        <Fragment key={gi}>
          {gi ? ', or ' : 'If '}
          {g.conditions.map((c, ci) => <Fragment key={ci}>{ci ? ' and ' : ''}{cond(c)}</Fragment>)}
        </Fragment>
      ))}
    </span>
  )
}

// One action, one icon and colour: on the rule, in the choice and in the list.
const actions: Record<CustomRule['action'], { icon: LucideIcon; tone: string; title: string; text: string }> = {
  block: { icon: Ban, tone: 'red', title: 'Block', text: 'Refuse the request.' },
  allow: { icon: CircleCheck, tone: 'green', title: 'Allow', text: 'Skip the checks that follow.' },
  redirect: { icon: CornerUpRight, tone: 'amber', title: 'Redirect', text: 'Send the visitor to another address.' },
  log: { icon: Eye, tone: 'blue', title: 'Log only', text: 'Record it and go on to the next rule.' },
}
const actionText = (r: CustomRule) => (r.action === 'block' ? (r.status === 444 ? 'Closes the connection' : `Blocks with ${r.status ?? 403}`) : r.action === 'allow' ? 'Allows' : r.action === 'redirect' ? 'Redirects' : 'Only logs')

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
    <div role="group" aria-label={label}>
      <div className="flex flex-wrap items-start gap-2">
        <Dropdown label={`${label}: what to check`} minWidth={220} value={c.field} onChange={changeField} options={ruleFields.map((f) => ({ value: f.value, label: f.label, hint: f.hint }))} className="w-full sm:w-44" />
        {c.field === 'header' || c.field === 'arg' ? (
          <input aria-label={`${label}: ${c.field === 'header' ? 'header' : 'parameter'} name`} value={c.name ?? ''} placeholder={c.field === 'header' ? 'X-Api-Key' : 'id'} onChange={(e) => set({ name: e.target.value })} className="w-input h-(--w-ctl) px-3 font-mono text-[13px] sm:!w-36" />
        ) : null}
        <Dropdown label={`${label}: comparison`} minWidth={200} value={c.op} onChange={changeOp} options={ops.map((o) => ({ value: o, label: opLabel[o] ?? o }))} className="w-full sm:w-48" />
        <div className={cls('flex flex-1 items-start gap-2', noValue(c.op) ? 'justify-end' : 'min-w-[min(100%,260px)]')}>
          <div className={cls('min-w-0 flex-1', noValue(c.op) && 'hidden')}>
            {noValue(c.op) ? null : listOp(c.op) ? (
              <ListSelect label={`${label}: IP list`} value={c.listId ?? ''} onChange={(listId) => set({ listId })} aria-invalid={!!valueErr} />
            ) : many(c.op) ? (
              c.field === 'country' ? <CountryPicker value={c.values} onChange={(values) => set({ values })} aria-invalid={!!valueErr} />
                : c.field === 'method' ? <TagInput value={c.values} onChange={(values) => set({ values })} normalize={(v) => v.toUpperCase()} placeholder="GET POST" aria-invalid={!!valueErr} />
                  : <TagInput value={c.values} onChange={(values) => set({ values })} placeholder={c.field === 'ip' ? '203.0.113.0/24' : 'Press Enter after each value'} aria-invalid={!!valueErr} />
            ) : c.field === 'method' ? (
              <Dropdown label={`${label}: value`} value={c.value ?? ''} onChange={(value) => set({ value })} options={methods.map((m) => ({ value: m, label: m }))} />
            ) : (
              <input aria-label={`${label}: value`} aria-invalid={!!valueErr} value={c.value ?? ''} onChange={(e) => set({ value: e.target.value })}
                placeholder={regex(c.op) ? '^/(wp-admin|xmlrpc\\.php)' : c.field === 'path' ? '/admin' : ''}
                className={cls('w-input h-(--w-ctl) px-3', regex(c.op) ? 'font-mono text-[13px]' : 'font-data')} />
            )}
          </div>
          {caseOps.has(c.op) && !['method', 'country', 'ip'].includes(c.field) ? (
            <button type="button" role="checkbox" aria-checked={!!c.caseSensitive} aria-label="Upper and lower case must match" title="Upper and lower case must match"
              onClick={() => set({ caseSensitive: !c.caseSensitive || undefined })}
              className={cls('grid size-(--w-ctl) shrink-0 place-items-center rounded-input border transition-colors', c.caseSensitive ? 'border-primary-ink bg-(--w-selected) text-primary-ink' : 'border-(--w-field-line) text-muted hover:text-ink')}>
              <CaseSensitive size={19} aria-hidden />
            </button>
          ) : null}
          {remove ? <span className="grid h-(--w-ctl) place-items-center"><IconButton icon={X} label={`Remove ${label.toLowerCase()}`} onClick={remove} /></span> : null}
        </div>
      </div>
      {valueErr || err ? <p className="mt-1.5 text-[13px] text-bad">{valueErr ?? err}</p> : null}
    </div>
  )
}

function RuleForm({ r, set, prefix }: { r: CustomRule; set: (p: Partial<CustomRule>) => void; prefix: string }) {
  const groups = r.groups
  const setGroup = (gi: number, conditions: RuleCondition[]) => set({ groups: groups.map((g, j) => (j === gi ? { conditions } : g)) })
  const groupErr = useFieldError(`${prefix}.groups`)
  return (
    <div className="space-y-7">
      <div className="grid gap-5 sm:grid-cols-2">
        <TextField label="Name" name={`${prefix}.name`} value={r.name} onChange={(name) => set({ name })} placeholder="Block the admin area" />
        <TextField label="Description" name={`${prefix}.description`} placeholder="Optional, for your team" value={r.description ?? ''} onChange={(description) => set({ description })} />
      </div>
      <div>
        <h4 className="mb-2 text-[13.5px] font-medium">When a request matches</h4>
        {groups.map((g, gi) => (
          <Fragment key={gi}>
            {gi > 0 ? <Joint>or</Joint> : null}
            <div role="group" aria-label={`Set ${gi + 1}`} className="rounded-card border border-line bg-raised/35 p-3.5">
              {g.conditions.map((c, ci) => (
                <Fragment key={ci}>
                  {ci > 0 ? <div className="py-1.5 pl-3 text-[12.5px] font-semibold text-muted">and</div> : null}
                  <ConditionRow c={c} name={`${prefix}.groups[${gi}].conditions[${ci}]`} label={`Condition ${ci + 1}${groups.length > 1 ? ` of set ${gi + 1}` : ''}`}
                    set={(p) => setGroup(gi, g.conditions.map((x, k) => (k === ci ? { ...x, ...p } : x)))}
                    remove={g.conditions.length > 1 ? () => setGroup(gi, g.conditions.filter((_, k) => k !== ci)) : undefined} />
                </Fragment>
              ))}
              <div className="mt-2.5 -mb-1 flex items-center justify-between">
                <Button small variant="ghost" icon={Plus} className="-ml-1" onClick={() => setGroup(gi, [...g.conditions, { field: 'method', op: 'equals', value: 'POST' }])}>And</Button>
                {groups.length > 1 ? <IconButton icon={Trash2} label={`Remove set ${gi + 1}`} onClick={() => set({ groups: groups.filter((_, j) => j !== gi) })} /> : null}
              </div>
            </div>
          </Fragment>
        ))}
        <Button small className="mt-3" icon={Plus} onClick={() => set({ groups: [...groups, { conditions: [{ field: 'path', op: 'startsWith', value: '' }] }] })}>Or another set</Button>
        {groupErr ? <p className="mt-2 text-[13px] text-bad">{groupErr}</p> : null}
      </div>
      <div className="space-y-4">
        <Choice label="Then" value={r.action} onChange={(action) => set({ action, status: action === 'block' ? r.status || 403 : undefined, redirectTo: action === 'redirect' ? r.redirectTo ?? '' : undefined, redirectCode: action === 'redirect' ? r.redirectCode || 302 : undefined })}
          options={(['block', 'allow', 'redirect', 'log'] as const).map((a) => ({ value: a, title: actions[a].title, text: actions[a].text, icon: actions[a].icon }))} />
        {r.action === 'allow' ? <p className="w-hint">It skips the rest of the custom rules, the country and bot rules, rate limits and the firewall. Sign-in protection still applies.</p> : null}
        {r.action === 'log' ? <p className="w-hint">Each match is recorded as a security event.</p> : null}
        {r.action === 'block' ? <SelectField label="Answer" name={`${prefix}.status`} className="max-w-80" value={String(r.status ?? 403)} onChange={(v) => set({ status: Number(v) })} options={Object.entries(statusText).map(([k, label]) => ({ value: k, label }))} /> : null}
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

/** The word between two sets, on a line. */
function Joint({ children }: { children: ReactNode }) {
  return <div className="my-3 flex items-center gap-3 text-[12.5px] font-semibold text-muted before:h-px before:flex-1 before:bg-line after:h-px after:flex-1 after:bg-line">{children}</div>
}

type TestResult = { matches: { id: string; name: string; action: string }[]; decision: string }

function TestDialog({ rules, onClose }: { rules: CustomRule[]; onClose: () => void }) {
  const [t, setT] = useState({ method: 'GET', url: '/', ip: '', country: '', headers: {} as Record<string, string> })
  const run = useMutation({ mutationFn: () => post<TestResult>('/custom-rules/test', { ...t, rules }) })
  const r = run.data
  const decided = r?.matches.find((m) => m.id === r.decision)
  const actionWord = (a: string) => (a === 'allow' ? 'allowed' : a === 'redirect' ? 'redirected' : a === 'log' ? 'logged' : 'blocked')
  return (
    <Dialog open onClose={onClose} width={640} icon={FlaskConical} tone="blue" title="Try the rules on a request" description="Checks the rules as they are in this form, saved or not. Nothing is sent to your websites." footer={<><Button onClick={onClose}>Close</Button><Button variant="primary" icon={FlaskConical} busy={run.isPending} onClick={() => run.mutate()}>Try</Button></>}>
      <div className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-[140px_1fr]">
          <SelectField label="Method" value={t.method} onChange={(method) => setT({ ...t, method })} options={methods.map((m) => ({ value: m, label: m }))} />
          <TextField label="Address" mono value={t.url} onChange={(url) => setT({ ...t, url })} placeholder="https://example.com/admin?id=1" />
          <TextField label="Visitor address" mono value={t.ip} onChange={(ip) => setT({ ...t, ip })} placeholder="203.0.113.7" />
          <TextField label="Country" value={t.country} onChange={(country) => setT({ ...t, country: country.toUpperCase().slice(0, 2) })} placeholder="DE" />
        </div>
        <KeyValueField label="Headers" value={t.headers} onChange={(headers) => setT({ ...t, headers })} keyLabel="Header" />
        {run.error ? <p className="text-[13px] text-bad" role="alert">{errText(run.error)}</p> : null}
        {r ? (
          <div role="status" className="flex items-start gap-3.5 rounded-card border border-line bg-raised/35 p-4">
            <ActionTile action={decided?.action ?? (r.matches.length ? 'log' : undefined)} />
            <div className="min-w-0 flex-1">
              {r.matches.length === 0 ? <><p className="font-semibold">No rule matches.</p><p className="w-hint">The request goes on to the other checks.</p></> : (
                <>
                  <p className="font-semibold">{decided ? `${decided.name || 'A rule'} decides: the request is ${actionWord(decided.action)}.` : 'Only log rules match. The request goes on to the other checks.'}</p>
                  {r.matches.length > 1 || !decided ? <ul className="mt-1.5 space-y-0.5 text-[13px] text-muted">{r.matches.map((m) => <li key={m.id}>{m.name || m.id}: {actionWord(m.action)}</li>)}</ul> : null}
                </>
              )}
            </div>
          </div>
        ) : null}
      </div>
    </Dialog>
  )
}

function ActionTile({ action, off }: { action?: string; off?: boolean }) {
  const a = actions[action as CustomRule['action']]
  const Icon = a?.icon ?? ArrowRight
  return <span aria-hidden className={cls('grid size-10 shrink-0 place-items-center rounded-[11px]', off || !a ? 'bg-raised text-muted' : 'w-gloss')} style={off || !a ? undefined : gloss(a.tone)}><Icon size={18} /></span>
}

/** One rule: folded it reads as a sentence, unfolded it is the form. */
function RuleRow({ r, i, count, matches, open, setOpen, set, move, copy, remove }: { r: CustomRule; i: number; count: number; matches?: number; open: boolean; setOpen: (v: boolean) => void; set: (p: Partial<CustomRule>) => void; move: (d: number) => void; copy: () => void; remove: () => void }) {
  const prefix = `customRules[${i}]`
  const wrong = !!useFieldError(prefix)
  const id = useId()
  const label = r.name || `rule ${i + 1}`
  const outcome = (
    <>
      <span className={cls('font-medium sm:block', wrong && 'text-bad')}>{wrong ? 'Check this rule' : actionText(r)}</span>
      {matches !== undefined ? <span className="text-muted tnum max-sm:ml-2" title="Matches since the engine started">{matches.toLocaleString()} {matches === 1 ? 'match' : 'matches'}</span> : null}
    </>
  )
  return (
    <div role="group" aria-label={r.name || `Rule ${i + 1}`}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <button type="button" className="flex min-w-0 flex-1 basis-64 items-center gap-3.5 rounded-input text-left" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          <ActionTile action={r.action} off={!r.enabled} />
          <span className="min-w-0 flex-1">
            <span className={cls('block truncate text-[15px] font-semibold', !r.enabled && 'text-muted')}>{r.name || 'Rule without a name'}</span>
            <Summary r={r} />
            <span className="mt-0.5 block text-[13px] sm:hidden">{outcome}</span>
          </span>
          <span className="shrink-0 text-right text-[13px] leading-[19px] max-sm:hidden">{outcome}</span>
          <ChevronDown size={17} className={cls('shrink-0 text-muted transition-transform', open && 'rotate-180')} aria-hidden />
        </button>
        <span className="flex items-center gap-3 max-sm:w-full max-sm:justify-between max-sm:pl-[54px]">
          {count > 1 ? (
            <span className="inline-flex">
              <IconButton icon={ArrowUp} className="!w-7" label={`Move ${label} up`} disabled={i === 0} onClick={() => move(-1)} />
              <IconButton icon={ArrowDown} className="!w-7" label={`Move ${label} down`} disabled={i === count - 1} onClick={() => move(1)} />
            </span>
          ) : null}
          <button type="button" role="switch" aria-checked={r.enabled} aria-label={`${r.name || `Rule ${i + 1}`} on`} title={r.enabled ? 'On' : 'Off'} onClick={() => set({ enabled: !r.enabled })}
            className={cls('relative h-[22px] w-[38px] shrink-0 rounded-full transition-colors duration-150 disabled:opacity-50', r.enabled ? 'bg-(--w-on)' : 'bg-(--w-off)')}>
            <span className={cls('absolute top-[3px] left-[3px] size-4 rounded-full bg-white shadow-sm transition-transform duration-150', r.enabled && 'translate-x-4')} />
          </button>
        </span>
      </div>
      {open ? (
        <div id={id} className="pt-5 pb-1">
          <RuleForm r={r} set={set} prefix={prefix} />
          <div className="mt-6 flex flex-wrap gap-2">
            <Button small icon={Copy} aria-label={`Duplicate ${label}`} onClick={copy}>Duplicate</Button>
            <Button small variant="danger" icon={Trash2} aria-label={`Remove ${label}`} onClick={remove}>Remove</Button>
          </div>
        </div>
      ) : null}
    </div>
  )
}

/**
 * The custom rules of one website or security profile. `hitKey` is the prefix of the engine's
 * hit counters ("site:<id>" or "profile:<id>"); empty for one that is not saved yet.
 * It stands inside a FormSection: every rule becomes a row of it.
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
  const add = <Button small={rules.length > 0} icon={Plus} disabled={rules.length >= 100} onClick={() => (onChange([...rules, blankRule()]), setOpen(rules.length))}>Add a rule</Button>
  if (rules.length === 0) {
    return (
      <div>
        {intro ? <p className="w-hint mb-4">{intro}</p> : null}
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
          <span className="w-tile-icon !size-10"><ListFilter size={18} aria-hidden /></span>
          <div className="min-w-0 flex-1 basis-60">
            <p className="font-semibold">No custom rules</p>
            <p className="w-hint">For example: block /wp-admin on a website without WordPress, allow your monitoring by its header, or send old paths elsewhere.</p>
          </div>
          {add}
        </div>
      </div>
    )
  }
  return (
    <>
      {intro ? <p className="w-hint">{intro}</p> : null}
      {rules.map((r, i) => (
        <RuleRow key={r.id ?? `new-${i}`} r={r} i={i} count={rules.length} matches={hitKey && r.id ? hits.data?.[`${hitKey}:${r.id}`] : undefined}
          open={open === i} setOpen={(v) => setOpen(v ? i : null)} set={(p) => setRule(i, p)} move={(d) => move(i, d)}
          copy={() => (onChange([...rules.slice(0, i + 1), { ...clone(r), id: undefined, name: r.name ? `${r.name} copy` : '' }, ...rules.slice(i + 1)]), setOpen(i + 1))}
          remove={() => (onChange(rules.filter((_, j) => j !== i)), setOpen(null))} />
      ))}
      <div className="flex flex-wrap gap-2">
        {add}
        <Button small variant="ghost" icon={FlaskConical} onClick={() => setTesting(true)}>Try on a request</Button>
        {testing ? <TestDialog rules={rules} onClose={() => setTesting(false)} /> : null}
      </div>
    </>
  )
}
