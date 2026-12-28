import { createContext, useContext, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { del, get, post, put } from './api'
import type { EngineStatus, Job, Res, Revision, User } from './api'
import { roleRank } from './lib'

export type Me = { user: User; role: string; csrf?: string; twoFactorSetup?: boolean; twoFactorRequired?: boolean }

export const AuthCtx = createContext<{ user: User; role: string; twoFactorRequired?: boolean }>({ user: {} as User, role: 'viewer' })

export function useAuth() {
  const { user, role, twoFactorRequired } = useContext(AuthCtx)
  return {
    user,
    role,
    twoFactorRequired,
    isAdmin: role === 'admin',
    canWrite: roleRank[role] >= 2,
    canFiles: roleRank[role] >= 2 && user.canManageFiles,
  }
}

// ---- configuration objects ----

export const kinds = {
  sites: 'Website', redirects: 'Redirect', pools: 'Upstream pool', streams: 'Stream', profiles: 'Security profile',
  'access-policies': 'Access policy', 'ip-rules': 'IP rule', 'dns-providers': 'DNS provider', channels: 'Notification channel',
} as const
export type Kind = keyof typeof kinds

export function useList<T>(kind: Kind, enabled = true) {
  return useQuery({ queryKey: ['res', kind], queryFn: () => get<Res<T>[]>('/' + kind), enabled })
}

export function useOne<T>(kind: Kind, id: string | undefined) {
  return useQuery({ queryKey: ['res', kind, id], queryFn: () => get<Res<T>>(`/${kind}/${id}`), enabled: !!id })
}

export function invalidateConfig(qc: QueryClient) {
  qc.invalidateQueries({ queryKey: ['res'] })
  qc.invalidateQueries({ queryKey: ['config'] })
  // An IP list says where it is used, so it changes with the configuration.
  qc.invalidateQueries({ queryKey: ['iplists'] })
  // The sign-in page is a website: it exists, and is live, as the configuration says.
  qc.invalidateQueries({ queryKey: ['visitors'] })
}

export function useSave<T>(kind: Kind) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (v: { id?: string; version?: number; data: T }) => (v.id ? put<Res<T>>(`/${kind}/${v.id}`, { version: v.version, data: v.data }) : post<Res<T>>('/' + kind, { data: v.data })),
    onSuccess: () => invalidateConfig(qc),
  })
}

export function useRemove(kind: Kind) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (v: { id: string; query?: string }) => del(`/${kind}/${v.id}${v.query ?? ''}`),
    onSuccess: () => invalidateConfig(qc),
  })
}

// ---- state shared by many screens ----

export type ConfigStatus = { engineOnline: boolean; pending: boolean; changes: number; active?: Revision; engineRevision?: string; inSync?: boolean }

export function useConfigStatus() {
  return useQuery({ queryKey: ['config', 'status'], queryFn: () => get<ConfigStatus>('/config/status'), refetchInterval: 10000 })
}

export function useEngine(interval = 5000) {
  return useQuery({ queryKey: ['engine', 'status'], queryFn: () => get<{ online: boolean; status?: EngineStatus; message?: string; startsWithoutWebsites?: boolean }>('/engine/status'), refetchInterval: interval })
}

/** Follows a background job until it ends. */
export function useJob(id: string | undefined | null) {
  return useQuery({
    queryKey: ['job', id],
    queryFn: () => get<Job>('/jobs/' + id),
    enabled: !!id,
    refetchInterval: (q) => (q.state.data && (q.state.data.status === 'done' || q.state.data.status === 'failed') ? false : 800),
  })
}

/** Live updates from the console. Returns false while the connection is down. */
export function useLiveUpdates(): boolean {
  const qc = useQueryClient()
  const [live, setLive] = useState(true)
  useEffect(() => {
    let es: EventSource | null = null
    let timer: number | undefined
    let stopped = false
    const topics: Record<string, string[][]> = {
      config: [['res'], ['config'], ['engine']], engine: [['engine'], ['config']], certificates: [['certificates'], ['engine']],
      releases: [['files'], ['releases']], backups: [['backups']], job: [['jobs'], ['job']], notification: [['notifications']], events: [['events'], ['insights']], iplists: [['iplists']], visitors: [['visitors']],
    }
    const connect = () => {
      if (stopped) return
      es = new EventSource('/api/v1/stream')
      es.onopen = () => setLive(true)
      es.onerror = () => {
        setLive(false)
        es?.close()
        timer = window.setTimeout(connect, 5000)
      }
      for (const [topic, keys] of Object.entries(topics)) {
        es.addEventListener(topic, () => keys.forEach((k) => qc.invalidateQueries({ queryKey: k })))
      }
    }
    connect()
    return () => {
      stopped = true
      es?.close()
      window.clearTimeout(timer)
    }
  }, [qc])
  return live
}

// ---- theme ----

export function applyTheme(theme: string | undefined) {
  const t = theme === 'light' || theme === 'dark' ? theme : window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
  document.documentElement.dataset.theme = t
  try {
    localStorage.setItem('wabby.theme', theme || 'system')
  } catch {
    /* private mode */
  }
}

export function storedTheme(): string {
  try {
    return localStorage.getItem('wabby.theme') || 'system'
  } catch {
    return 'system'
  }
}

export const managedRoot = '@managed'
