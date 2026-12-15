import {
  Activity, Archive, ArchiveRestore, BarChart3, Bell, BellRing, BookOpen, Cpu, Database,
  Fingerprint, GitBranch, Globe, Globe2, HeartPulse, Info, KeyRound, LayoutDashboard,
  Lock, LogIn, Radio, ScrollText, Send, Server, ShieldAlert, ShieldCheck, Smartphone, Users,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

// Use a solid tile for a destination and a quieter glyph in dense navigation.
const colors = {
  blue:   ['#2862d6', '#2356b8', '#83adff'],
  green:  ['#148345', '#13733c', '#68d49a'],
  red:    ['#cd343d', '#b72838', '#ff888e'],
  cyan:   ['#047e9b', '#006e89', '#59cce8'],
  purple: ['#7745d6', '#6635bd', '#b698ff'],
  orange: ['#c45012', '#aa430b', '#ff9a66'],
  amber:  ['#b56308', '#94520a', '#f3b658'],
  teal:   ['#087e76', '#066f67', '#55d2c2'],
  indigo: ['#544bd2', '#4c43bd', '#a6a1ff'],
  slate:  ['#606e82', '#535d6c', '#adb4bf'],
}
export type Tone = keyof typeof colors
const tones = new Map<LucideIcon, Tone>([
  [BarChart3, 'blue'], [LayoutDashboard, 'blue'], [Cpu, 'blue'], [BookOpen, 'blue'],
  [Lock, 'green'], [HeartPulse, 'green'], [ShieldCheck, 'red'], [ShieldAlert, 'red'],
  [Globe, 'cyan'], [Globe2, 'cyan'], [LogIn, 'cyan'], [Server, 'purple'], [Users, 'purple'],
  [Send, 'orange'], [Bell, 'orange'], [BellRing, 'red'], [KeyRound, 'amber'],
  [Database, 'teal'], [ScrollText, 'teal'], [Activity, 'teal'], [Fingerprint, 'teal'],
  [Archive, 'indigo'], [ArchiveRestore, 'indigo'], [Info, 'indigo'], [GitBranch, 'indigo'],
  [Smartphone, 'blue'], [Radio, 'blue'],
])

export function CategoryIcon({ icon: Icon, variant = 'tile', tone }: { icon: LucideIcon; tone?: Tone; variant?: 'tile' | 'metric' | 'glyph' | 'nav' | 'subnav' }) {
  const [base, light, dark] = colors[tone ?? tones.get(Icon) ?? 'slate']
  if (variant === 'nav' || variant === 'subnav') {
    return (
      <span aria-hidden className={'nav-icon ' + variant} style={{ '--nav-light': light, '--nav-dark': dark } as React.CSSProperties}>
        <Icon size={variant === 'nav' ? 17 : 16} />
      </span>
    )
  }
  if (variant === 'glyph') {
    return <Icon size={17} aria-hidden className="shrink-0 text-[var(--glyph-light)] dark:text-[var(--glyph-dark)]" style={{ '--glyph-light': light, '--glyph-dark': dark } as React.CSSProperties} />
  }
  const metric = variant === 'metric'
  return (
    <span aria-hidden className={'grid shrink-0 place-items-center text-white ' + (metric ? 'size-9 rounded-[9px]' : 'size-8 rounded-[7px]')} style={{ backgroundColor: base }}>
      <Icon size={metric ? 17 : 16} />
    </span>
  )
}
