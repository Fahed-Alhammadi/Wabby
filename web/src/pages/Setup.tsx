import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { CategoryIcon } from '../CategoryIcon'
import { useQuery } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { Archive, BadgeCheck, BookOpen, Check, Globe, Lock, ShieldCheck, Smartphone, UploadCloud } from 'lucide-react'
import { get } from '../api'
import { cls } from '../lib'
import type { Certificate, DiffEntry, Site } from '../api'
import { SecureDialog } from '../consoleAddress'
import { useAuth, useConfigStatus, useConsoleAccess, useEngine, useList } from '../data'
import { isConsoleSite, useConsoleAddress } from '../secure'
import { Button, LinkButton, PageHeader } from '../ui'

type Todo = { done: boolean; icon: LucideIcon; title: string; text: string; to: string; action: string; open?: () => void }

function Step({ done, icon: Icon, title, text, to, action, open, next }: Todo & { next: boolean }) {
  return (
    <li className={cls('!gap-4 !py-[18px] flex-wrap', next && 'bg-primary/7')}>
      {done ? <span className="grid size-9 shrink-0 place-items-center rounded-[9px] bg-ok/15 text-ok"><Check size={19} strokeWidth={2.5} aria-label="Done" /></span> : <CategoryIcon icon={Icon} variant="metric" />}
      <div className="min-w-0 flex-1 basis-56">
        <div className={cls('text-[15px] font-semibold', done && 'text-muted')}>{title}</div>
        {done ? null : <div className="w-hint [overflow-wrap:anywhere]">{text}</div>}
      </div>
      {open && !done ? <Button small variant={next ? 'primary' : 'secondary'} onClick={open}>{action}</Button>
        : <LinkButton to={to} small variant={done ? 'ghost' : next ? 'primary' : 'secondary'}>{done ? 'Open' : action}</LinkButton>}
    </li>
  )
}

// A checklist of first steps. Each tick is read from the real state, so it is right on
// every visit and for every user.
export default function Setup() {
  const [params] = useSearchParams()
  const { user, isAdmin, canWrite } = useAuth()
  const sites = useList<Site>('sites')
  const engine = useEngine()
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const backups = useQuery({ queryKey: ['backups'], queryFn: () => get<any[]>('/backups'), enabled: isAdmin })
  const status = useConfigStatus()
  const access = useConsoleAccess().data
  const address = useConsoleAddress()
  const [securing, setSecuring] = useState(false)
  // The website that leads to this console belongs to the first step and ticks no other.
  const own = (sites.data ?? []).filter(isConsoleSite)
  const list = (sites.data ?? []).filter((s) => !isConsoleSite(s))
  const diff = useQuery({ queryKey: ['config', 'diff', 'draft'], queryFn: () => get<DiffEntry[]>('/config/diff?from=active&to=draft'), enabled: own.length > 0 && !!status.data?.pending })
  const live = !own.length || (!!status.data && (!status.data.pending || !!diff.data) && list.some((s) => !diff.data?.some((e) => e.id === s.id && e.change === 'added')))
  const published = !!engine.data?.online && (engine.data.status?.sites ?? 0) > 0 && live
  const ownNames = own.flatMap((s) => s.data.domains)
  const hasCertificate = !!certs.data?.some(c => c.status === 'valid' && !own.some((s) => s.id === c.siteId) && !c.domains.every((d) => ownNames.includes(d)))
  const protectedSite = list.find(s => s.data.profileId)
  const hasBackup = !!backups.data?.some(b => !b.missing)
  // Done when the console was opened at its own name, or this browser came over HTTPS, as with a proxy of one's own.
  const secure = !!access?.confirmedHost || window.location.protocol === 'https:'
  const steps: Todo[] = [
    ...(isAdmin ? [{ done: secure, icon: Lock, title: 'Secure Wabby', text: address.published ? `Open ${address.url} and sign in there once to finish.` : 'Give Wabby its own name and HTTPS. You can also do this later in Settings.', to: '/settings/address', action: address.published ? 'Finish' : 'Set up', open: () => setSecuring(true) }] : []),
    { done: list.length > 0, icon: Globe, title: 'Create your first website', text: 'Serve a folder of files, or put an app behind a domain.', to: !canWrite || list.length ? '/sites' : '/sites/new', action: canWrite ? 'New website' : 'Websites' },
    { done: published, icon: UploadCloud, title: 'Publish', text: '“Review & publish” at the top shows what changed and makes it live.', to: '/revisions', action: 'Configuration history' },
    { done: hasCertificate, icon: BadgeCheck, title: 'Get a valid certificate', text: 'Request one for your domain, or import one you have.', to: '/certificates', action: 'Set up' },
    { done: !!protectedSite, icon: ShieldCheck, title: 'Protect a website', text: 'Choose a profile for it. Monitor only records what would be blocked.', to: protectedSite ? '/sites/' + protectedSite.id + '#security' : '/sites', action: 'Websites' },
    ...(user.hasPassword ? [{ done: !!user.totpEnabled, icon: Smartphone, title: 'Add two-factor sign-in', text: 'A code from your phone on top of your password.', to: '/settings/account', action: 'Set up' }] : []),
    ...(isAdmin ? [{ done: hasBackup, icon: Archive, title: 'Make a backup', text: 'Encrypted, with the configuration, certificates and website files.', to: '/backups', action: 'Back up' }] : []),
  ]
  const done = steps.filter((s) => s.done).length
  const next = steps.findIndex((s) => !s.done)
  return (
    <div className="mx-auto max-w-[860px]">
      <PageHeader title="Getting started" icon={<CategoryIcon icon={BookOpen} variant="page" />} crumbs={params.get('from') === 'settings' ? [{ label: 'Settings', to: '/settings' }, { label: 'Getting started' }] : undefined} description="Open any step to continue. The ticks come from how Wabby is set up now." />
      <section className="mb-5 rounded-card border border-line bg-surface p-6 shadow-card">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
          <h2 className="display text-[20px] font-semibold">{next < 0 ? 'Everything is set up' : `Next: ${steps[next].title.charAt(0).toLowerCase()}${steps[next].title.slice(1)}`}</h2>
          <span className="text-muted tnum">{done} of {steps.length} complete</span>
        </div>
        <div role="progressbar" aria-label="Setup progress" aria-valuenow={done} aria-valuemin={0} aria-valuemax={steps.length} className="mt-4 flex gap-1.5">
          {steps.map((s, i) => <span key={s.title} className={cls('h-2 flex-1 rounded-full', i < done ? 'bg-ok' : 'bg-raised')} />)}
        </div>
      </section>
      <ul className="w-rows overflow-hidden rounded-card border border-line bg-surface shadow-card">
        {steps.map((s, i) => <Step key={s.title} {...s} next={i === next} />)}
      </ul>
      <SecureDialog open={securing} onClose={() => setSecuring(false)} />
    </div>
  )
}
