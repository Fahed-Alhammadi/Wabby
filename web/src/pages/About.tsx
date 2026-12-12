import { useQuery } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { ArrowUpRight, Globe, LifeBuoy, MessageSquare, ShieldCheck } from 'lucide-react'
import { get } from '../api'
import { Load, Logo, PageHeader } from '../ui'

type AboutInfo = { name: string; version: string; build: string; copyright: string; license: string; website: string; help: string; feedback: string; privacy: string }

function LinkRow({ icon: Icon, title, detail, href, first }: { icon: LucideIcon; title: string; detail?: string; href: string; first?: boolean }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className={'flex items-center gap-3 px-4 py-3 hover:bg-raised' + (first ? '' : ' border-t border-line/60')}>
      <Icon size={20} className="shrink-0 text-accent" aria-hidden />
      <span className="min-w-0 flex-1"><span className="block font-medium">{title}</span>{detail ? <span className="block truncate text-[13px] text-muted">{detail}</span> : null}</span>
      <ArrowUpRight size={18} className="shrink-0 text-muted" aria-label="Opens in a new tab" />
    </a>
  )
}

export default function About() {
  const q = useQuery({ queryKey: ['about'], queryFn: () => get<AboutInfo>('/system/about') })
  return (
    <>
      <PageHeader title="About Wabby" crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'About Wabby' }]} />
      <Load q={q}>
        {(a) => (
          <div className="max-w-[640px] space-y-5">
            <div className="relative overflow-hidden rounded-card px-6 py-10 text-center text-white" style={{ background: 'linear-gradient(160deg, #0B1220 0%, #12264F 55%, #2563EB 130%)' }}>
              {/* The brand motif: the routes of a proxy fanning out, drawn very faintly. */}
              <svg aria-hidden viewBox="0 0 600 260" preserveAspectRatio="none" className="absolute inset-0 h-full w-full opacity-[0.13]">
                {[30, 80, 130, 180, 230].map((y) => <path key={y} d={`M0 130 C 180 130, 260 ${y}, 600 ${y}`} fill="none" stroke="#38BDF8" strokeWidth="1.5" />)}
                {[30, 80, 130, 180, 230].map((y) => <circle key={y} cx="560" cy={y} r="4" fill="#38BDF8" />)}
              </svg>
              <div className="relative">
                <div className="mx-auto flex h-20 w-20 items-center justify-center rounded-[22px] bg-[#0F1B33] shadow-[0_12px_32px_rgba(0,0,0,0.45)] ring-1 ring-white/10"><Logo size={48} /></div>
                <div className="mt-4 text-[30px] leading-tight font-bold">{a.name}</div>
                <div className="mt-1 text-[13px] text-white/70">{a.copyright}</div>
                <div className="mt-4 inline-block rounded-full bg-white/10 px-3 py-1 text-[12px] font-medium text-[#7DD3FC] tnum">Version {a.version} ({a.build})</div>
              </div>
            </div>
            <div className="overflow-hidden rounded-card border border-line bg-surface">
              <LinkRow first icon={LifeBuoy} title="Help" detail="Guides and answers" href={a.help} />
              <LinkRow icon={MessageSquare} title="Send feedback" detail="Report a problem or suggest an idea" href={a.feedback} />
            </div>
            <div className="overflow-hidden rounded-card border border-line bg-surface">
              <LinkRow first icon={Globe} title="Website" detail={a.website.replace(/^https?:\/\//, '').replace(/\/$/, '')} href={a.website} />
              <LinkRow icon={ShieldCheck} title="Privacy policy" href={a.privacy} />
            </div>
            <p className="text-center text-[13px] text-muted">Open source under the {a.license} License.</p>
          </div>
        )}
      </Load>
    </>
  )
}
