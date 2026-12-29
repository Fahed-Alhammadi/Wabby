import { gloss } from './CategoryIcon'
import { AppWindow, Globe, Lock, LockOpen, ShieldCheck, ShieldOff, UserRoundCheck, UsersRound } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Tone } from './CategoryIcon'
import { cls } from './lib'

export type Stop = { key: string; icon: LucideIcon; tone: Tone; label: string; value: string; on: boolean; onClick?: () => void }

/** The way a visitor's request takes through Wabby, stop by stop. A stop that is off is drawn dashed. */
export function RequestPath({ stops, label = 'The way a request takes' }: { stops: Stop[]; label?: string }) {
  return (
    <div className="w-stage">
      <div role="group" className="w-path" aria-label={label}>
        {stops.map((s) => {
          const inner = (
            <>
              <span className="w-path-icon w-gloss" style={gloss(s.tone)}><s.icon size={20} aria-hidden /></span>
              <span className="min-w-0">
                <span className="block text-[12.5px] text-muted">{s.label}</span>
                {/* Words may take a second line; an address is one word and is cut. */}
                <span className={cls('font-semibold', s.value.includes(' ') ? 'line-clamp-2 break-words' : 'block truncate')} title={s.value}>{s.value}</span>
              </span>
            </>
          )
          return s.onClick
            ? <button key={s.key} type="button" className="w-path-node" data-state={s.on ? 'on' : 'off'} onClick={s.onClick}>{inner}</button>
            : <div key={s.key} className="w-path-node" data-state={s.on ? 'on' : 'off'}>{inner}</div>
        })}
      </div>
    </div>
  )
}

/** The usual stops: visitor, address, HTTPS, protection, sign-in, and what answers. */
export function siteStops(p: { domains: string[]; https: string; profile: string; signIn: string; target: string; targetIcon?: LucideIcon; go?: (part: 'address' | 'https' | 'security' | 'target') => void }): Stop[] {
  const to = (part: 'address' | 'https' | 'security' | 'target') => (p.go ? () => p.go!(part) : undefined)
  const more = p.domains.length > 1 ? ` +${p.domains.length - 1}` : ''
  return [
    { key: 'visitor', icon: UsersRound, tone: 'slate', label: 'From', value: 'Visitors', on: true },
    { key: 'address', icon: Globe, tone: 'cyan', label: 'Address', value: p.domains[0] ? p.domains[0] + more : 'No domain yet', on: !!p.domains[0], onClick: to('address') },
    { key: 'https', icon: p.https ? Lock : LockOpen, tone: 'green', label: 'HTTPS', value: p.https || 'Off', on: !!p.https, onClick: to('https') },
    { key: 'shield', icon: p.profile ? ShieldCheck : ShieldOff, tone: 'red', label: 'Protection', value: p.profile || 'None', on: !!p.profile, onClick: to('security') },
    { key: 'signin', icon: UserRoundCheck, tone: 'indigo', label: 'Sign-in', value: p.signIn || 'Open to everyone', on: !!p.signIn, onClick: to('security') },
    { key: 'target', icon: p.targetIcon ?? AppWindow, tone: 'purple', label: 'Answers', value: p.target || 'Not set yet', on: !!p.target, onClick: to('target') },
  ]
}
