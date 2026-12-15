import { useSearchParams } from 'react-router-dom'
import { CategoryIcon } from '../CategoryIcon'
import { useQuery } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { Archive, Check, Globe, Lock, ShieldCheck, Smartphone } from 'lucide-react'
import { get } from '../api'
import type { Certificate, Site } from '../api'
import { useAuth, useEngine, useList } from '../data'
import { Card, LinkButton, PageHeader } from '../ui'

function Step({ done, icon: Icon, title, text, to, action }: { done: boolean; icon: LucideIcon; title: string; text: string; to: string; action: string }) {
  return (
    <li className="flex flex-wrap items-center gap-4 px-4 py-4">
      {done ? <span className="grid size-9 shrink-0 place-items-center rounded-[9px] bg-ok/15 text-ok"><Check size={20} aria-label="Done" /></span> : <CategoryIcon icon={Icon} variant="metric" />}
      <div className="min-w-0 flex-1 basis-64">
        <div className="font-medium">{title}</div>
        <div className="text-[13px] text-muted">{text}</div>
      </div>
      <LinkButton to={to} small variant={done ? 'secondary' : 'primary'}>{done ? 'Open' : action}</LinkButton>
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
  const list = sites.data ?? []
  const published = !!engine.data?.online && (engine.data.status?.sites ?? 0) > 0
  const hasCertificate = !!certs.data?.some(c => c.status === 'valid')
  const protectedSite = list.find(s => s.data.profileId)
  const hasBackup = !!backups.data?.some(b => !b.missing)
  const checks = [list.length > 0, published, hasCertificate, !!protectedSite, !!user.totpEnabled, ...(isAdmin ? [hasBackup] : [])]
  const done = checks.filter(Boolean).length
  return (
    <>
      <PageHeader title="Getting started" crumbs={params.get('from') === 'settings' ? [{ label: 'Settings', to: '/settings' }, { label: 'Getting started' }] : undefined} description="Check your setup and open any step to continue." />
      <div className="max-w-[960px]">
        <div className="w-hero mb-5 rounded-card p-6">
          <div className="flex items-center justify-between"><h2 className="text-[18px] font-semibold">Setup progress</h2><span className="font-semibold">{done} of {checks.length} complete</span></div>
          <progress className="mt-4 block h-2 w-full" aria-label="Setup progress" value={done} max={checks.length} />
        </div>
      <Card pad={false}>
        <ul className="divide-y divide-line/60">
          <Step done={list.length > 0} icon={Globe} title="Create your first website" text="Serve a folder of files, or put an app behind a domain as a reverse proxy." to={!canWrite || list.length ? '/sites' : '/sites/new'} action={canWrite ? 'New website' : 'Websites'} />
          <Step done={published} icon={Check} title="Publish" text="Changes collect in a draft. “Review & publish” at the top shows what changed and makes it live." to="/revisions" action="Revisions" />
          <Step done={hasCertificate} icon={Lock} title="Get a valid certificate" text="Request a certificate or import one for your domain." to="/certificates" action="Set up" />
          <Step done={!!protectedSite} icon={ShieldCheck} title="Protect a website" text="Choose a profile in Websites. Monitor records what would be blocked." to={protectedSite ? '/sites/' + protectedSite.id + '#security' : '/sites'} action="Websites" />
          <Step done={!!user.totpEnabled} icon={Smartphone} title="Add two-factor sign-in" text="A code from your phone on top of your password." to="/settings/account" action="Set up" />
          {isAdmin ? <Step done={hasBackup} icon={Archive} title="Make a backup" text="Encrypted, with the configuration, certificates and website files." to="/backups" action="Back up" /> : null}
        </ul>
      </Card>
      </div>
    </>
  )
}
