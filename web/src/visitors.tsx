import { gloss } from './CategoryIcon'
import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Check, CircleUser, DoorOpen, EyeOff, SlidersHorizontal, UsersRound } from 'lucide-react'
import { get } from './api'
import type { SignInPage, Visitor, VisitorGroup } from './api'
import { Avatar } from './avatar'
import { useAuth } from './data'
import { cls } from './lib'
import { SubNav } from './shell'
import { Card, EmptyState, PageHeader } from './ui'

// What the pages about Wabby's sign-in page share. Visitors are people who open websites behind
// it; they are not users of this console. Viewers of the console do not see them.

export function useVisitors() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors'], queryFn: () => get<{ visitors: Visitor[]; pending: boolean }>('/visitors'), enabled: canWrite, refetchInterval: 30000 })
}
export function useGroups() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors', 'groups'], queryFn: () => get<VisitorGroup[]>('/visitor-groups'), enabled: canWrite })
}
export function useSignInPage() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors', 'page'], queryFn: () => get<SignInPage>('/signin-page'), enabled: canWrite })
}

/** Viewers of the console do not see who the visitors are. */
export function NotForViewers({ title }: { title: string }) {
  return <><PageHeader title={title} /><Card><EmptyState icon={EyeOff} title="Not for viewers">Only operators and administrators see this page.</EmptyState></Card></>
}

export function SignInNav() {
  const { canWrite } = useAuth()
  if (!canWrite) return null
  return <SubNav items={[{ to: '/security/sign-in', label: 'Who can open what', icon: CircleUser, end: true }, { to: '/security/sign-in/settings', label: 'Settings', icon: DoorOpen }, { to: '/security/access', label: 'Advanced', icon: SlidersHorizontal }]} />
}

export const personName = (v: Visitor) => v.name || v.username

/** A person's initials in a circle. */
export function Face({ person, size = 'md', className }: { person: Visitor; size?: 'sm' | 'md'; className?: string }) {
  const parts = (person.name || person.username).trim().split(/\s+/)
  return <Avatar size={size} className={className} user={{ username: person.username, name: person.name, firstName: parts[0], lastName: parts.length > 1 ? parts[parts.length - 1] : '', avatar: '' }} />
}

/** Several people as overlapping circles. The names are the label of the whole. */
export function Faces({ people, max = 4, label }: { people: Visitor[]; max?: number; label?: string }) {
  if (!people.length) return null
  const names = people.map(personName).join(', ')
  const rest = people.length - max
  return (
    <span role="img" aria-label={label ? `${label} ${names}` : names} title={names} className="flex shrink-0 -space-x-2">
      {people.slice(0, max).map((v) => <span key={v.id} className="rounded-full bg-float p-0.5"><Face person={v} size="sm" /></span>)}
      {rest > 0 ? <span className="rounded-full bg-float p-0.5"><span className="grid h-7 min-w-7 place-items-center rounded-full bg-raised px-1 text-[12px] font-semibold text-muted tnum">+{rest}</span></span> : null}
    </span>
  )
}

/** The square mark of a tile that can be ticked. */
export function TickMark({ on }: { on: boolean }) {
  return <span aria-hidden className={cls('ml-auto grid size-[18px] shrink-0 place-items-center rounded-[5px] border-[1.5px] transition-colors duration-150', on ? 'border-primary bg-primary text-white' : 'border-(--w-field-hover)')}>{on ? <Check size={12} strokeWidth={3.5} /> : null}</span>
}

/** Groups or people to tick, as tiles. */
export function Ticks({ label, options, value, onChange }: { label: string; options: { id: string; name: string; hint?: string; lead?: ReactNode }[]; value: string[]; onChange: (v: string[]) => void }) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-2 text-[13.5px] font-medium">{label}</legend>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,190px),1fr))] gap-2">
        {options.map((o) => {
          const on = value.includes(o.id)
          return (
            <label key={o.id} className="w-tile min-h-[52px] items-center !px-3 !py-2" data-on={on || undefined}>
              <input type="checkbox" className="absolute inset-0 z-[1] size-full cursor-pointer opacity-0" aria-label={o.name} aria-description={o.hint} checked={on} onChange={(e) => onChange(e.target.checked ? [...value, o.id] : value.filter((x) => x !== o.id))} />
              {o.lead}
              <span className="min-w-0 flex-1"><span className="block truncate font-medium" title={o.name}>{o.name}</span>{o.hint ? <span className="w-hint block truncate" title={o.hint}>{o.hint}</span> : null}</span>
              <TickMark on={on} />
            </label>
          )
        })}
      </div>
    </fieldset>
  )
}
export const groupLead = <span className="w-tile-icon !size-8 !rounded-[9px]"><UsersRound size={16} aria-hidden /></span>
export const membersOf = (people: Visitor[], group: string) => people.filter((v) => v.groups.includes(group)).map(personName).join(', ')

/** The sign-in page at a glance: its address, how it is doing, and what can be done with it. */
export function DoorCard({ name, state, facts, actions }: { name: string; state: ReactNode; facts: { label: string; value: ReactNode; hint?: ReactNode }[]; actions: ReactNode }) {
  return (
    <section className="w-stage !p-0" aria-label="The sign-in page">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 p-5">
        <span aria-hidden className="grid size-12 shrink-0 place-items-center rounded-[14px] w-gloss" style={gloss('indigo')}><DoorOpen size={23} /></span>
        <div className="min-w-0 flex-1 basis-56">
          <div className="display text-[19px] leading-6 font-semibold break-all">{name}</div>
          <div className="mt-1 text-[13.5px] text-muted">{state}</div>
        </div>
        <div className="flex flex-wrap items-center gap-2">{actions}</div>
      </div>
      <dl className="grid gap-x-8 gap-y-4 border-t border-line px-5 py-4 sm:auto-cols-fr sm:grid-flow-col">
        {facts.map((f) => (
          <div key={f.label} className="min-w-0">
            <dt className="text-[12.5px] text-muted">{f.label}</dt>
            <dd className="mt-0.5"><div className="text-[17px] leading-7 font-semibold tnum">{f.value}</div>{f.hint ? <div className="w-hint">{f.hint}</div> : null}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}
