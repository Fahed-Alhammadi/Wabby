// IP lists used by other screens: the query, and pickers for one list or several.
import { useQuery } from '@tanstack/react-query'
import { ListChecks, X } from 'lucide-react'
import { get } from './api'
import type { IPList } from './api'
import { Dropdown } from './pick'

export function useIPLists(enabled = true) {
  return useQuery({ queryKey: ['iplists'], queryFn: () => get<IPList[]>('/ip-lists'), enabled })
}

export const listCount = (n: number) => `${n.toLocaleString()} ${n === 1 ? 'entry' : 'entries'}`

/** Chooses one IP list. */
export function ListSelect({ value, onChange, label, id, small, ...aria }: { value: string; onChange: (v: string) => void; label: string; id?: string; small?: boolean; 'aria-invalid'?: boolean; 'aria-describedby'?: string }) {
  const lists = useIPLists()
  return (
    <Dropdown id={id} label={label} small={small} value={value} onChange={onChange} placeholder={lists.data?.length === 0 ? 'No IP lists yet' : 'Choose a list…'} {...aria}
      options={(lists.data ?? []).map((l) => ({ value: l.id, label: l.name, hint: listCount(l.entries), icon: ListChecks }))} />
  )
}

/** Chooses any number of IP lists, shown as chips. */
export function ListPicker({ value, onChange, label, id }: { value: string[] | undefined; onChange: (v: string[]) => void; label: string; id?: string }) {
  const lists = useIPLists()
  const chosen = value ?? []
  const name = (lid: string) => lists.data?.find((l) => l.id === lid)?.name ?? 'Deleted list'
  const left = (lists.data ?? []).filter((l) => !chosen.includes(l.id))
  return (
    <div className="flex flex-wrap items-center gap-2">
      {chosen.map((lid) => (
        <span key={lid} className="inline-flex h-8 items-center gap-1 rounded-input border border-line bg-raised pr-1 pl-2.5 text-[13px] font-medium">
          <ListChecks size={14} className="mr-0.5 text-muted" aria-hidden />
          {name(lid)}
          <button type="button" aria-label={`Remove ${name(lid)}`} className="grid h-6 w-6 place-items-center rounded text-muted hover:bg-bg hover:text-ink" onClick={() => onChange(chosen.filter((x) => x !== lid))}><X size={13} aria-hidden /></button>
        </span>
      ))}
      {left.length ? (
        <Dropdown id={id} label={label} small value="" onChange={(v) => v && onChange([...chosen, v])} placeholder="Add a list…" minWidth={240}
          options={left.map((l) => ({ value: l.id, label: l.name, hint: listCount(l.entries), icon: ListChecks }))} />
      ) : chosen.length === 0 ? <span className="w-hint">No IP lists yet. Make one under Security, IP lists.</span> : null}
    </div>
  )
}
