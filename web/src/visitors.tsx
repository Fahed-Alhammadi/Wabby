import { useQuery } from '@tanstack/react-query'
import { CircleUser, DoorOpen, SlidersHorizontal, Users, UsersRound } from 'lucide-react'
import { get } from './api'
import type { SignInPage, Visitor, VisitorGroup } from './api'
import { useAuth } from './data'
import { SubNav } from './shell'
import { Card, PageHeader } from './ui'

// What the pages about Wabby's sign-in page share. Visitors are people who open websites behind
// it; they are not users of this console. Viewers of the console do not see them.

export function useVisitors() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors'], queryFn: () => get<{ visitors: Visitor[]; pending: boolean }>('/visitors'), enabled: canWrite, refetchInterval: 30000 })
}
export function useGroups() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors', 'groups'], queryFn: () => get<VisitorGroup[]>('/visitor-groups'), enabled: canWrite })
}
export function useSignInPage() {
  const { canWrite } = useAuth()
  return useQuery({ queryKey: ['visitors', 'page'], queryFn: () => get<SignInPage>('/signin-page'), enabled: canWrite })
}

/** Viewers of the console do not see who the visitors are. */
export function NotForViewers({ title }: { title: string }) {
  return <><PageHeader title={title} /><Card><p>Only operators and administrators see this page.</p></Card></>
}

export function SignInNav() {
  const { canWrite } = useAuth()
  if (!canWrite) return null
  return <SubNav items={[{ to: '/security/sign-in', label: 'Who can open what', icon: CircleUser, end: true }, { to: '/security/visitors', label: 'Visitors', icon: Users }, { to: '/security/groups', label: 'Groups', icon: UsersRound }, { to: '/security/sign-in/settings', label: 'Sign-in page', icon: DoorOpen }, { to: '/security/access', label: 'Policies', icon: SlidersHorizontal }]} />
}
