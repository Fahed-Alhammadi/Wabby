import { gloss } from './CategoryIcon'
import type { ReactNode } from 'react'
import {
  Ban, BadgeCheck, CalendarClock, CalendarX, CheckCheck, CircleArrowDown, CircleArrowUp, CircleCheck, CircleDashed,
  CircleDotDashed, CircleHelp, CircleMinus, CircleX, Construction, Eye, FileCheck, FileKey, FileQuestion, FileX,
  Hourglass, Info, KeyRound, Landmark, LoaderCircle, Lock, LockOpen, OctagonAlert, Radio, ShieldAlert, ShieldCheck,
  ShieldOff, ToggleLeft, ToggleRight, TriangleAlert, UserCheck, UserX,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Tone as Hue } from './CategoryIcon'

type Level = 'ok' | 'warn' | 'bad' | 'info' | 'muted'
type Meaning = { icon: LucideIcon; hue: Hue; level: Level; label: string; spin?: boolean }
const m = (icon: LucideIcon, hue: Hue, level: Level, label: string, spin?: boolean): Meaning => ({ icon, hue, level, label, spin })

/** One meaning, one icon and one colour, on every page. Add a meaning here, never an icon at the call site. */
export const meanings = {
  // whether a thing is switched on
  enabled: m(CircleCheck, 'green', 'ok', 'Enabled'),
  disabled: m(CircleMinus, 'slate', 'muted', 'Disabled'),
  maintenance: m(Construction, 'amber', 'warn', 'Maintenance'),
  on: m(ToggleRight, 'green', 'ok', 'On'),
  off: m(ToggleLeft, 'slate', 'muted', 'Off'),
  userActive: m(UserCheck, 'green', 'ok', 'Active'),
  userDisabled: m(UserX, 'red', 'bad', 'Disabled'),
  // how a website answers HTTPS
  httpOnly: m(LockOpen, 'slate', 'muted', 'HTTP only'),
  letsEncrypt: m(Lock, 'green', 'ok', "Let's Encrypt"),
  internalCA: m(Landmark, 'purple', 'ok', 'Internal CA'),
  ownCert: m(FileKey, 'blue', 'ok', 'Existing certificate'),
  https: m(Lock, 'green', 'ok', 'HTTPS'),
  // a certificate
  certValid: m(BadgeCheck, 'green', 'ok', 'Valid'),
  certExpiring: m(CalendarClock, 'amber', 'warn', 'Expires soon'),
  certExpired: m(CalendarX, 'red', 'bad', 'Expired'),
  certPending: m(LoaderCircle, 'blue', 'info', 'Waiting', true),
  // a server or an app behind the proxy
  up: m(CircleArrowUp, 'green', 'ok', 'Up'),
  partly: m(TriangleAlert, 'amber', 'warn', 'Partly up'),
  down: m(CircleArrowDown, 'red', 'bad', 'Down'),
  notChecked: m(CircleHelp, 'slate', 'muted', 'Not checked'),
  checking: m(LoaderCircle, 'blue', 'info', 'Checking', true),
  unknown: m(CircleDashed, 'slate', 'muted', 'Unknown'),
  notPublished: m(CircleDotDashed, 'slate', 'muted', 'Not published'),
  draining: m(Hourglass, 'amber', 'warn', 'Draining'),
  listening: m(Radio, 'green', 'ok', 'Listening'),
  // a job, a message, a change
  done: m(CheckCheck, 'green', 'ok', 'Done'),
  failed: m(CircleX, 'red', 'bad', 'Failed'),
  running: m(LoaderCircle, 'blue', 'info', 'Running', true),
  warning: m(TriangleAlert, 'amber', 'warn', 'Warning'),
  ended: m(CalendarX, 'slate', 'muted', 'Ended'),
  expired: m(CalendarX, 'red', 'bad', 'Expired'),
  // backups
  copied: m(CheckCheck, 'green', 'ok', 'Copied'),
  copyWaiting: m(Hourglass, 'blue', 'info', 'Waiting'),
  verified: m(FileCheck, 'green', 'ok', 'Verified'),
  notVerified: m(FileQuestion, 'slate', 'muted', 'Not checked'),
  fileMissing: m(FileX, 'red', 'bad', 'File missing'),
  // security
  protected: m(ShieldCheck, 'green', 'ok', 'Blocking'),
  watching: m(Eye, 'blue', 'info', 'Monitoring'),
  unprotected: m(ShieldOff, 'slate', 'muted', 'Off'),
  noProfile: m(ShieldAlert, 'amber', 'warn', 'None'),
  blocked: m(Ban, 'red', 'bad', 'Blocked'),
  detected: m(Eye, 'amber', 'warn', 'Detected'),
  allowed: m(CircleCheck, 'green', 'ok', 'Allow'),
  stored: m(KeyRound, 'green', 'ok', 'Stored'),
  missing: m(KeyRound, 'amber', 'warn', 'Missing'),
  // notices
  critical: m(OctagonAlert, 'red', 'bad', 'Critical'),
  info: m(Info, 'blue', 'info', 'Info'),
} satisfies Record<string, Meaning>
export type StatusKey = keyof typeof meanings

/**
 * A status: a coloured tile whose icon shape carries the meaning, then the words. Never colour
 * alone. Problems (warn, bad) also colour the words, so they stand out in a long table.
 */
export function Status({ of, children, title }: { of: StatusKey; children?: ReactNode; title?: string }) {
  const s = meanings[of]
  const Icon = s.icon
  const label = children ?? s.label
  const spin = s.spin ? 'motion-safe:animate-spin [animation-duration:2s]' : ''
  return (
    <span title={title} className="inline-flex items-center gap-2 text-[13px] whitespace-nowrap">
      <span className="grid size-[22px] shrink-0 place-items-center rounded-[6px] w-gloss" style={gloss(s.hue)}>
        <Icon size={13} strokeWidth={2.25} aria-hidden className={spin} />
      </span>
      <span className={s.level === 'bad' ? 'font-medium text-bad' : s.level === 'warn' ? 'font-medium text-warn' : 'text-ink'}>{label}</span>
    </span>
  )
}
