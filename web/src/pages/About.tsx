import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { ArrowUpRight, BookOpen, ChevronRight, Code2, Globe, Info, MessageSquare, Package, RefreshCw, Scale, ShieldCheck, Sparkles, TriangleAlert, Wrench } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link, useParams } from 'react-router-dom'
import { get } from '../api'
import { fmtDay } from '../lib'
import { CategoryIcon } from '../CategoryIcon'
import { Badge, Button, Load, Logo, PageHeader, useToast } from '../ui'

type AboutInfo = {
  name: string; version: string; tagline: string; developer: string; copyright: string; license: string
  website: string; help: string; feedback: string; privacy: string; source: string
}

const useAbout = () => useQuery({ queryKey: ['about'], queryFn: () => get<AboutInfo>('/system/about'), staleTime: Infinity })

// One row: a symbol, the title, a grey detail on the right, and an arrow that tells where it
// leads: up and out for another tab, a chevron for a page of the console.
function Row({ icon: Icon, title, detail, href, to }: { icon: LucideIcon; title: string; detail?: string; href?: string; to?: string }) {
  const inner = (
    <>
      <Icon size={19} className="shrink-0 text-primary-ink" aria-hidden />
      <span className="min-w-0 flex-1 font-medium">{title}</span>
      {detail ? <span className="shrink-0 text-[13px] text-muted">{detail}</span> : null}
      {href ? <ArrowUpRight size={18} className="shrink-0 text-muted" aria-label="Opens in a new tab" /> : <ChevronRight size={18} className="shrink-0 text-muted rtl:rotate-180" aria-hidden />}
    </>
  )
  const cls = 'flex min-h-[52px] items-center gap-3.5 px-5 py-3 transition-colors duration-100 hover:bg-raised/60 focus-visible:bg-raised focus-visible:outline-offset-[-2px]'
  return <li className="border-t border-line first:border-t-0">{href ? <a href={href} target="_blank" rel="noreferrer" className={cls}>{inner}</a> : <Link to={to!} className={cls}>{inner}</Link>}</li>
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = 'about-' + title.toLowerCase()
  return (
    <section aria-labelledby={id}>
      <h2 id={id} className="mb-2.5 px-1 text-[15px] font-semibold">{title}</h2>
      <ul className="overflow-hidden rounded-card border border-line bg-surface shadow-card">{children}</ul>
    </section>
  )
}

export default function About() {
  const q = useAbout()
  const toast = useToast()
  const copy = async (v: string) => {
    try {
      await navigator.clipboard.writeText(v)
      toast(`Version ${v} copied.`)
    } catch {
      toast('The version could not be copied.', 'bad')
    }
  }
  return (
    <div className="mx-auto max-w-[620px]">
      <PageHeader title="About Wabby" icon={<CategoryIcon icon={Info} variant="page" />} crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'About Wabby' }]} />
      <Load q={q}>
        {(a) => (
          <div className="space-y-7">
            <div className="relative overflow-hidden rounded-[24px] px-6 py-7 text-center text-white" style={{ background: 'linear-gradient(160deg, #0B1220 0%, #12264F 55%, #2563EB 130%)' }}>
              {/* The brand motif: the routes of a proxy fanning out, drawn very faintly. */}
              <svg aria-hidden viewBox="0 0 600 220" preserveAspectRatio="none" className="absolute inset-0 h-full w-full opacity-[0.06]">
                {[20, 65, 110, 155, 200].map((y) => <path key={y} d={`M0 110 C 180 110, 260 ${y}, 600 ${y}`} fill="none" stroke="#FFFFFF" strokeWidth="2" />)}
                {[20, 65, 110, 155, 200].map((y) => <circle key={y} cx="560" cy={y} r="5" fill="#FFFFFF" />)}
              </svg>
              <div className="relative">
                <div className="mx-auto flex h-16 w-16 items-center justify-center rounded-[18px] bg-[#0F1B33] shadow-[0_10px_28px_rgba(0,0,0,0.45)] ring-1 ring-white/10"><Logo size={38} /></div>
                <div className="mt-3 text-[26px] leading-tight font-bold">{a.name}</div>
                {a.tagline ? <div className="mt-0.5 text-[13px] text-white/70">{a.tagline}</div> : null}
                <button type="button" onClick={() => copy(a.version)} title="Copy the version" className="mt-3 inline-flex min-h-7 items-center rounded-full bg-white/10 px-3 py-1 text-[12px] font-medium text-[#7DD3FC] tnum hover:bg-white/15 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#7DD3FC]">Version {a.version}</button>
                <div className="mt-3 text-[12px] text-white/60">Developed by {a.developer}</div>
              </div>
            </div>
            <Section title="Support">
              <Row icon={BookOpen} title="Help and documentation" href={a.help} />
              <Row icon={MessageSquare} title="Send feedback" href={a.feedback} />
            </Section>
            <Section title="Project">
              <Row icon={Globe} title="Official website" href={a.website} />
              <Row icon={Code2} title="Source code" href={a.source} />
              <Row icon={Sparkles} title="What's new" to="/about/whats-new" />
            </Section>
            <Section title="Legal">
              <Row icon={ShieldCheck} title="Privacy policy" href={a.privacy} />
              <Row icon={Scale} title="Software license" detail={a.license} to="/about/license" />
              <Row icon={Package} title="Third-party licenses" to="/about/third-party" />
            </Section>
            <p className="pb-2 text-center text-[13px] text-muted">{a.copyright}</p>
          </div>
        )}
      </Load>
    </div>
  )
}

// Bold, code and links inside a line of the changelog.
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = []
  const re = /\*\*(.+?)\*\*|`([^`]+)`|\[([^\]]+)\]\(([^)]+)\)/g
  let last = 0
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > last) out.push(text.slice(last, m.index))
    if (m[1] !== undefined) out.push(<b key={m.index} className="font-semibold text-ink">{m[1]}</b>)
    else if (m[2] !== undefined) out.push(<code key={m.index} className="rounded bg-raised px-1 py-0.5 font-mono text-[12.5px]">{m[2]}</code>)
    else if (/^https:\/\//.test(m[4])) out.push(<a key={m.index} href={m[4]} target="_blank" rel="noreferrer" className="text-primary-ink underline">{m[3]}</a>)
    else out.push(m[3])
    last = m.index + m[0].length
  }
  if (last < text.length) out.push(text.slice(last))
  return out
}

function groupIcon(name: string) {
  const [Icon, tone] = /^New/.test(name) ? [Sparkles, 'blue'] : /^Fixed/.test(name) ? [Wrench, 'green'] : /^Changed/.test(name) ? [RefreshCw, 'indigo'] : /^Before you update/.test(name) ? [TriangleAlert, 'amber'] : /^Security/.test(name) ? [ShieldCheck, 'red'] : [null, '']
  return Icon ? <Icon size={16} aria-hidden style={{ color: `var(--tone-${tone}-ink)` }} /> : null
}

type Release = { title: string; blocks: ({ kind: 'p' | 'li'; text: string } | { kind: 'code'; text: string })[] }

// The changelog is a plain file with one "## version (date)" heading per release. What is not
// released yet is left out, and so is the introduction above the first release.
function releases(md: string): Release[] {
  const out: Release[] = []
  let cur = null as Release | null
  let code: string[] | null = null
  let open: { kind: 'p' | 'li'; text: string } | null = null
  for (const line of md.split('\n')) {
    if (code) {
      if (line.startsWith('```')) {
        const done: Release | null = cur
        if (done) done.blocks.push({ kind: 'code', text: code.join('\n') })
        code = null
      } else code.push(line)
      continue
    }
    if (line.startsWith('## ')) {
      cur = { title: line.slice(3).trim(), blocks: [] }
      if (cur.title !== 'Unreleased') out.push(cur)
      open = null
    } else if (!cur) continue
    else if (line.startsWith('```')) (code = []), (open = null)
    else if (line.startsWith('- ')) cur.blocks.push((open = { kind: 'li', text: line.slice(2) }))
    else if (line.trim() === '') open = null
    else if (open) open.text += ' ' + line.trim()
    else cur.blocks.push((open = { kind: 'p', text: line.trim() }))
  }
  return out
}

const texts: Record<string, { title: string; api: string }> = {
  'whats-new': { title: "What's new", api: 'changelog' },
  license: { title: 'Software license', api: 'license' },
  'third-party': { title: 'Third-party licenses', api: 'third-party' },
}

/** A text of About that is read inside the console: the changelog, the license, the notices. */
export function AboutText() {
  const { text = '' } = useParams()
  const page = texts[text]
  const [older, setOlder] = useState(false)
  const about = useAbout()
  const q = useQuery({ queryKey: ['about', page?.api], queryFn: () => get<{ text: string }>('/system/about/' + page.api), enabled: !!page, staleTime: Infinity })
  if (!page) return <div className="py-16 text-center"><h1 className="text-[20px] font-semibold">This page does not exist</h1></div>
  return (
    <div className={'mx-auto ' + (text === 'whats-new' ? 'max-w-[980px]' : 'max-w-[860px]')}>
      <PageHeader title={page.title} crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'About Wabby', to: '/about' }, { label: page.title }]} />
      <Load q={q}>
        {(d) => (
          <div>
            {text === 'whats-new' ? releases(d.text).slice(0, older ? undefined : 8).map((r) => {
              const installed = !!about.data && r.title.startsWith(about.data.version + ' ')
              const [, version = r.title, date = ''] = /^(\S+) \((.+)\)$/.exec(r.title) ?? []
              return (
                <section key={r.title} className="grid gap-x-10 gap-y-3 border-t border-line py-7 first:border-t-0 first:pt-1 md:grid-cols-[150px_minmax(0,1fr)]">
                  <header className="self-start md:sticky md:top-6">
                    <h2 className="display text-[22px] leading-7 font-semibold tnum">{version}</h2>
                    {date ? <p className="text-[13px] text-muted">{fmtDay(date + 'T12:00:00')}</p> : null}
                    {installed ? <div className="mt-2"><Badge tone="ok">This version</Badge></div> : null}
                  </header>
                  <div className="space-y-2.5 text-[14px] leading-[22px] text-muted">
                    {r.blocks.map((b, i) => {
                      // A line that is only bold: the summary of the release, or the name of a group.
                      const bold = b.kind === 'p' ? /^\*\*([^*]+)\*\*$/.exec(b.text)?.[1] : undefined
                      if (bold) return i === 0
                        ? <p key={i} className="pb-1 text-[17px] leading-6 font-semibold text-balance text-ink">{inline(bold)}</p>
                        : <h3 key={i} className="flex items-center gap-2 pt-2.5 text-[14px] font-semibold text-ink">{groupIcon(bold)}{bold}</h3>
                      return b.kind === 'code'
                        ? <pre key={i} className="overflow-x-auto rounded-input bg-raised p-3 font-mono text-[12.5px] text-ink">{b.text}</pre>
                        : b.kind === 'li'
                          ? <p key={i} className="flex gap-3"><span aria-hidden className="mt-[9px] size-1 shrink-0 rounded-full bg-muted" /><span className="min-w-0">{inline(b.text)}</span></p>
                          : <p key={i}>{inline(b.text)}</p>
                    })}
                  </div>
                </section>
              )
            }) : (
              <pre className="overflow-x-auto rounded-card border border-line bg-surface p-6 font-mono text-[12.5px] leading-relaxed whitespace-pre-wrap text-ink shadow-card">{d.text}</pre>
            )}
            {text === 'whats-new' && !older ? <div className="border-t border-line pt-6 text-center"><Button onClick={() => setOlder(true)}>Show older versions</Button></div> : null}
          </div>
        )}
      </Load>
    </div>
  )
}
