import {
  Activity, Archive, ArchiveRestore, BarChart3, Bell, BellRing, BookOpen, Cpu, Database,
  Fingerprint, GitBranch, Globe, Globe2, HeartPulse, Info, KeyRound, LayoutDashboard,
  Lock, LogIn, Radio, ScrollText, Send, Server, ShieldAlert, ShieldCheck, Smartphone, Users,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

// Use a solid tile for a destination and a quieter glyph in dense navigation.
// The colours are tokens in app.css: --tone-<name> (tile) and --tone-<name>-ink (icon, per theme).
const toneNames = ['blue', 'green', 'red', 'cyan', 'purple', 'orange', 'amber', 'teal', 'indigo', 'slate'] as const
export type Tone = (typeof toneNames)[number]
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
  const t = tone ?? tones.get(Icon) ?? 'slate'
  const base = `var(--tone-${t})`
  const ink = `var(--tone-${t}-ink)`
  if (variant === 'nav' || variant === 'subnav') {
    return (
      <span aria-hidden className={'nav-icon ' + variant} style={{ '--nav-ink': ink } as React.CSSProperties}>
        <Icon size={variant === 'nav' ? 17 : 16} />
      </span>
    )
  }
  if (variant === 'glyph') {
    return <Icon size={17} aria-hidden className="shrink-0" style={{ color: ink }} />
  }
  const metric = variant === 'metric'
  return (
    <span aria-hidden className={'grid shrink-0 place-items-center text-white ' + (metric ? 'size-9 rounded-[9px]' : 'size-8 rounded-[7px]')} style={{ backgroundColor: base }}>
      <Icon size={metric ? 17 : 16} />
    </span>
  )
}
