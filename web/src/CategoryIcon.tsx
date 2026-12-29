import {
  CloudCog, CornerUpRight, RefreshCw,
  Activity, Archive, ArchiveRestore, BadgeCheck, BarChart3, Bell, BellRing, BookOpen, Cpu, Database,
  Fingerprint, GitBranch, Globe, Globe2, HeartPulse, Info, KeyRound, LayoutDashboard,
  Lock, LogIn, Radio, ScrollText, Send, Server, ShieldAlert, ShieldCheck, Smartphone, Users,
  AppWindow, Ban, Bot, Cable, ChartPie, CodeXml, FileText, Gauge, History, Layers, Link2, ListChecks,
  ListOrdered, MemoryStick, MonitorSmartphone, Network, Plug, ServerCrash, ShieldX, Timer, Trash2,
  UserRound, Waypoints,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

// A glossy tile (.w-gloss) for a subject, a plain coloured glyph in dense navigation and card titles.
// The colours are tokens in app.css: --tone-<name> (tile) and --tone-<name>-ink (icon, per theme).
const toneNames = ['blue', 'green', 'red', 'cyan', 'purple', 'orange', 'amber', 'teal', 'indigo', 'slate'] as const
export type Tone = (typeof toneNames)[number]
const tones = new Map<LucideIcon, Tone>([
  [BarChart3, 'blue'], [LayoutDashboard, 'blue'], [Cpu, 'blue'], [BookOpen, 'blue'],
  [Lock, 'green'], [BadgeCheck, 'green'], [HeartPulse, 'green'], [ShieldCheck, 'red'], [ShieldAlert, 'red'],
  [Globe, 'cyan'], [Globe2, 'cyan'], [LogIn, 'cyan'], [Server, 'purple'], [Users, 'purple'],
  [Send, 'orange'], [Bell, 'orange'], [BellRing, 'red'], [KeyRound, 'amber'],
  [Database, 'teal'], [ScrollText, 'teal'], [Activity, 'teal'], [Fingerprint, 'teal'],
  [Archive, 'indigo'], [ArchiveRestore, 'indigo'], [Info, 'indigo'], [GitBranch, 'indigo'],
  [Smartphone, 'blue'], [Radio, 'blue'],
  // Figures and cards on Insights, Shield, Health and a website's page. The same meaning keeps
  // the same icon and colour everywhere (Blocked is always ShieldX, Data sent always Send).
  [ShieldX, 'red'], [Ban, 'red'], [ServerCrash, 'red'], [Trash2, 'red'],
  [Timer, 'amber'], [Gauge, 'amber'], [Bot, 'orange'],
  [ListChecks, 'blue'], [ChartPie, 'blue'], [ListOrdered, 'indigo'], [Layers, 'indigo'],
  [Network, 'cyan'], [Link2, 'cyan'], [Waypoints, 'cyan'], [FileText, 'teal'], [AppWindow, 'purple'],
  [Cable, 'purple'], [Plug, 'purple'], [MemoryStick, 'blue'], [History, 'indigo'],
  [MonitorSmartphone, 'green'], [CodeXml, 'slate'], [UserRound, 'purple'],
  [CornerUpRight, 'amber'], [CloudCog, 'cyan'], [RefreshCw, 'blue'],
])

/** The style of a glossy tile (.w-gloss) in the colour of a category. */
export const gloss = (tone: string) => ({ '--gloss': `var(--tone-${tone})` }) as React.CSSProperties

export function CategoryIcon({ icon: Icon, variant = 'tile', tone }: { icon: LucideIcon; tone?: Tone; variant?: 'tile' | 'metric' | 'glyph' | 'nav' | 'subnav' | 'page' }) {
  const t = tone ?? tones.get(Icon) ?? 'slate'
  const base = `var(--tone-${t})`
  const ink = `var(--tone-${t}-ink)`
  if (variant === 'nav' || variant === 'subnav') {
    return (
      <span aria-hidden className={'nav-icon ' + variant + (variant === 'nav' ? ' w-gloss' : '')} style={{ '--nav-ink': ink, '--gloss': base } as React.CSSProperties}>
        <Icon size={16} />
      </span>
    )
  }
  if (variant === 'page') {
    return (
      <span aria-hidden className="w-gloss grid size-12 shrink-0 place-items-center rounded-[15px]" style={{ '--gloss': base } as React.CSSProperties}>
        <Icon size={23} />
      </span>
    )
  }
  if (variant === 'glyph') {
    return <Icon size={17} aria-hidden className="shrink-0" style={{ color: ink }} />
  }
  const metric = variant === 'metric'
  return (
    <span aria-hidden className={'w-gloss grid shrink-0 place-items-center ' + (metric ? 'size-9 rounded-[10px]' : 'size-8 rounded-[9px]')} style={{ '--gloss': base } as React.CSSProperties}>
      <Icon size={metric ? 17 : 16} />
    </span>
  )
}
