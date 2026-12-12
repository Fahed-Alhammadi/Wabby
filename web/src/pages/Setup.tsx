import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import type { LucideIcon } from 'lucide-react'
import { Archive, Check, Globe, Lock, ShieldCheck, Smartphone } from 'lucide-react'
import { get } from '../api'
import type { Certificate, Site } from '../api'
import { useAuth, useConfigStatus, useList } from '../data'
import { Card, LinkButton, PageHeader } from '../ui'

function Step({ done, icon: Icon, title, text, to, action }: { done: boolean; icon: LucideIcon; title: string; text: string; to: string; action: string }) {
  return (
    <li className="flex flex-wrap items-center gap-4 px-4 py-4">
      <span className={'flex h-10 w-10 shrink-0 items-center justify-center rounded-full ' + (done ? 'bg-ok/15 text-ok' : 'bg-raised text-muted')}>{done ? <Check size={20} aria-label="Done" /> : <Icon size={20} aria-hidden />}</span>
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
  const { user, isAdmin } = useAuth()
  const sites = useList<Site>('sites')
  const status = useConfigStatus()
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const backups = useQuery({ queryKey: ['backups'], queryFn: () => get<any[]>('/backups'), enabled: isAdmin })
  const list = sites.data ?? []
  return (
    <>
      <PageHeader title="Getting started" description="The first steps with a new Wabby installation. Do them in any order; come back here from the dashboard at any time." />
      <Card pad={false} className="max-w-[860px]">
        <ul className="divide-y divide-line/60">
          <Step done={list.length > 0} icon={Globe} title="Create your first website" text="Serve a folder of files, or put an app behind a domain as a reverse proxy." to={list.length ? '/sites' : '/sites/new'} action="New website" />
          <Step done={!!status.data?.active} icon={Check} title="Publish" text="Changes collect in a draft. “Review & publish” at the top shows what changed and makes it live." to="/revisions" action="Revisions" />
          <Step done={(certs.data ?? []).some((c) => c.status === 'valid')} icon={Lock} title="Turn on HTTPS" text="Add your email for Let's Encrypt once; then each website gets and renews its certificate by itself." to={isAdmin ? '/settings/certificates' : '/certificates'} action="Set up" />
          <Step done={list.some((s) => s.data.profileId)} icon={ShieldCheck} title="Protect a website" text="Assign a security profile: start with Monitor to see what would be blocked, then switch to Balanced." to="/security" action="Shield" />
          <Step done={!!user.totpEnabled} icon={Smartphone} title="Add two-factor sign-in" text="A code from your phone on top of your password." to="/settings/account" action="Set up" />
          {isAdmin ? <Step done={(backups.data ?? []).length > 0} icon={Archive} title="Make a backup" text="Encrypted, with the configuration, certificates and website files." to="/backups" action="Back up" /> : null}
        </ul>
      </Card>
      <p className="mt-4 max-w-[860px] text-[13px] text-muted">Moving from another proxy? <Link className="text-primary-ink hover:underline" to="/settings/import">Import from Nginx Proxy Manager, Traefik or Caddy</Link>.</p>
    </>
  )
}
