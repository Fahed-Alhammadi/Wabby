// The calls of the sign-in page. They go to its own server, which knows nothing of the console.

export class Failure extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message)
  }
}

let csrf = ''

export async function call<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  let r: Response
  try {
    r = await fetch(path, {
      method, credentials: 'same-origin', cache: 'no-store',
      headers: method === 'GET' ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: method === 'GET' ? undefined : JSON.stringify(body ?? {}),
    })
  } catch {
    throw new Failure(0, 'network', 'The sign-in page cannot be reached. Check your connection and try again.')
  }
  const j = await r.json().catch(() => null)
  if (!r.ok) throw new Failure(r.status, j?.error?.code ?? '', j?.error?.message ?? 'Signing in is not possible right now. Try again in a moment.')
  if (typeof j?.csrf === 'string') csrf = j.csrf
  return j as T
}

export type State = { app: { name: string; host: string; url: string; open?: string } | null; me: { username: string; name: string } | null; needsCode?: boolean; minPassword: number }
export type Me = {
  username: string; name: string; hasPassword: boolean; totpEnabled: boolean; recoveryLeft: number; needsSecondFactor: boolean; minPassword: number
  apps: { name: string; host: string; url: string }[]
  passkeys: { id: string; name: string; synced: boolean; createdAt: string; lastUsedAt: string }[]
  sessions: { id: string; signedInAt: number; lastSeen: number; ip: string; userAgent: string; current: boolean }[]
}
export type Invite = { username: string; name: string; again: boolean; requireSecondFactor: boolean; minPassword: number }
