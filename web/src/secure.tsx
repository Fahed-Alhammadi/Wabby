import { gloss } from './CategoryIcon'
// What the whole console knows about its own address: the website that leads to it, the notice
// over every page while the connection is not encrypted, and what is left to say once the server's
// IP address is closed. The window that sets the address up is in consoleAddress.tsx.
import { Suspense, lazy, useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ExternalLink, Lock, TriangleAlert } from 'lucide-react'
import { get } from './api'
import type { DiffEntry, Res, Site } from './api'
import { useAuth, useConfigStatus, useConsoleAccess, useEngine, useList } from './data'
import type { Closed } from './data'
import { cls, plainPage, siteAddress } from './lib'
import { Button, Code, CopyButton } from './ui'

const SecureDialog = lazy(() => import('./consoleAddress').then((m) => ({ default: m.SecureDialog })))

export const isConsoleSite = (s: Res<Site>) => s.data.routes.some((r) => r.action.type === 'console')
/** A website that is nothing but a name for this console, so it may be changed or removed as one. */
export const onlyConsole = (s: Res<Site>) => isConsoleSite(s) && s.data.routes.every((r) => r.action.type === 'console')

/** The way back in, on the server. */
export const openCommand = 'docker exec wabby wabby console open'

/** Puts a damaged access.json right: it is deleted, and Wabby makes a new one when it starts. */
export const repairCommands = ['docker exec wabby wabby-entrypoint rm /data/console/access.json', 'docker restart wabby']

export const covers = (domains: string[], name: string) => domains.includes(name) || domains.includes('*' + name.slice(name.indexOf('.')))

type Ports = { publicHttpPort?: number; publicHttpsPort?: number }
const usePorts = () => useQuery({ queryKey: ['about'], queryFn: () => get<Ports>('/system/about'), staleTime: Infinity }).data

/**
 * The website that leads to this console and the name to open it at. `published` says that it is
 * live under that name, not only in the draft. `ready` is false until all of it is known. `off` says
 * that no website opens now: the engine is away or runs without them. `others` are more websites that
 * lead here and nowhere else. With `at` it is about that name, if a website has it.
 */
export function useConsoleAddress(at = '') {
  const { isAdmin } = useAuth()
  const sites = useList<Site>('sites')
  const access = useConsoleAccess()
  const status = useConfigStatus()
  const ports = usePorts()
  const engine = useEngine(10000).data
  const confirmed = access.data?.confirmedHost ?? ''
  const all = (sites.data ?? []).filter(isConsoleSite)
  // The one an administrator signed in at comes first, then one that can work.
  const asked = at ? all.find((s) => covers(s.data.domains, at)) : undefined
  const site = asked || (confirmed && all.find((s) => covers(s.data.domains, confirmed))) || all.find((s) => s.data.enabled && s.data.tls.enabled) || all[0]
  const name = !site ? '' : asked ? at : confirmed && covers(site.data.domains, confirmed) ? confirmed : (site.data.domains.find((d) => !d.startsWith('*')) ?? '')
  const pending = !!status.data?.pending
  const diff = useQuery({ queryKey: ['config', 'diff', 'draft'], queryFn: () => get<DiffEntry[]>('/config/diff?from=active&to=draft'), enabled: !!site && pending })
  const change = pending ? diff.data?.find((e) => e.kind === 'site' && e.id === site?.id) : undefined
  const live = () => {
    if (!change) return true
    if (change.change !== 'changed') return false
    return covers((JSON.parse(change.before) as Site).domains, name)
  }
  const ready = !!sites.data && !!status.data && (!isAdmin || !!access.data) && (!site || !pending || !!diff.data)
  return {
    ready, site, name, others: all.filter((s) => s.id !== site?.id && s.data.enabled && onlyConsole(s)),
    off: engine?.online === false || !!engine?.status?.withoutWebsites,
    published: ready && !!name && !!site?.data.enabled && site.data.tls.enabled && !!status.data?.active && live(),
    url: name ? siteAddress(name, true, ports).replace(/\/$/, '') : '',
  }
}

/** A link that looks like the main button: the console at its own address is another page. */
export function OpenLink({ url, path = '', children }: { url: string; path?: string; children?: ReactNode }) {
  return (
    <a href={url + path} target="_blank" rel="noreferrer" data-main className="w-btn inline-flex h-(--w-ctl) max-w-full min-w-0 items-center gap-2 bg-btn px-4 font-semibold text-btn-ink hover:brightness-95">
      <span className="truncate">{children ?? <>Open {url}</>}</span><ExternalLink size={14} className="shrink-0" aria-hidden />
    </a>
  )
}

const isIP = (host: string) => /^[\d.]+$|^\[/.test(host)

/** Whether this page is open at the server's IP address on port 80, the way in that closes later. */
export function useAtAddress() {
  const port = Number(window.location.port || 80)
  return isIP(window.location.hostname) && window.location.protocol === 'http:' && port === (usePorts()?.publicHttpPort ?? 80)
}

/** Over every page, for administrators, only while the browser itself uses plain HTTP over the network. */
export function SecureNotice() {
  const { isAdmin } = useAuth()
  return isAdmin && plainPage() ? <PlainNotice /> : null
}

// "Not now" is kept in this browser, for each of the two texts.
const laterKey = (kind: string) => 'wabby.secure.later.' + kind
function stored(kind: string) {
  try {
    return localStorage.getItem(laterKey(kind)) === '1'
  } catch {
    return false
  }
}

function PlainNotice() {
  const address = useConsoleAddress()
  const access = useConsoleAccess().data
  const atAddress = useAtAddress()
  const [open, setOpen] = useState(false)
  const [later, setLater] = useState<string[]>([])
  const kind = address.published ? 'open' : 'setup'
  const notNow = () => {
    setLater([...later, kind])
    try {
      localStorage.setItem(laterKey(kind), '1')
    } catch {
      /* private mode: until the page is loaded again */
    }
  }
  // The button would lead to a website that is off, away from the bar that says how to bring it back.
  const show = address.ready && !address.off && !later.includes(kind) && !stored(kind)
  const last = access?.mode === 'setup' && !access.keepOpen
  return (
    <>
      {show ? (
        <section role="status" aria-label="Connection" className={cls('mb-5 flex flex-wrap items-center gap-x-4 gap-y-3 rounded-card border bg-surface px-5 py-3.5 shadow-card', address.published ? 'border-line' : 'border-warn/50')}>
          {address.published ? <Lock size={21} className="shrink-0 text-ok" aria-hidden /> : <TriangleAlert size={21} className="shrink-0 text-warn" aria-hidden />}
          <div className="min-w-0 flex-1 basis-60">
            <p className="font-semibold">{address.published ? 'Wabby has a secure address' : 'This connection is not encrypted'}</p>
            <p className="w-hint">
              {!address.published ? 'Others on the network could read your password. Wabby can give itself a name and HTTPS.'
                : last ? <>Sign in there once to finish.{atAddress ? <> After that, {window.location.origin} no longer opens Wabby.</> : null}</>
                  : 'This page is not encrypted. Others on the network could read your password here.'}
            </p>
          </div>
          <div className="flex min-w-0 flex-wrap gap-2">
            <Button onClick={notNow}>Not now</Button>
            {address.published ? <OpenLink url={address.url} /> : <Button variant="primary" icon={Lock} onClick={() => setOpen(true)}>Secure Wabby</Button>}
          </div>
        </section>
      ) : null}
      {open ? <Suspense><SecureDialog open onClose={() => setOpen(false)} /></Suspense> : null}
    </>
  )
}

/** Instead of the console: it was closed at the address of this page, so nothing here works any more. */
export function AddressClosed({ host, window: over }: Closed) {
  const known = useConsoleAddress()
  const access = useConsoleAccess().data // from before
  const ports = usePorts()
  // A page that missed the message, for example on a phone that slept, may still know when the time ended.
  const ended = over || (!host && !!access?.windowUntil && Date.parse(access.windowUntil) <= Date.now())
  // What is known may still say that this page is at the console's own name.
  const here = window.location.hostname
  const gone = window.location.protocol === 'https:'
  const proven = [host, access?.confirmedHost].find((h) => h && !(gone && h === here))
  const url = proven ? siteAddress(proven, true, ports).replace(/\/$/, '') : known.published && !(gone && known.name === here) ? known.url : ''
  const moved = !!proven && !ended && !gone
  return (
    <div className="flex w-full max-w-md flex-col items-center text-center" role="alert">
      <span className="mb-4 grid size-12 place-items-center w-gloss rounded-[14px]" style={gloss('green')}><Lock size={22} aria-hidden /></span>
      <h1 className="text-[18px] font-semibold">{gone ? 'This address no longer leads to Wabby' : moved ? 'Wabby has moved to its secure address' : ended ? 'The time of the command is over' : 'Wabby no longer opens at this address'}</h1>
      <p className="mt-2 mb-5 text-muted [overflow-wrap:anywhere]">
        {window.location.origin} {gone ? 'does not open the console any more, because its website was removed or changed.' : moved ? 'no longer opens the console.' : ended ? 'was open for 30 minutes at most, because somebody used a command on the server.' : 'was closed for the console.'}
        {gone ? (url ? ' Open it at its other name, or use the command.' : access?.mode === 'off' ? ' Use the port of the console if it has one, or the command on the server.' : ' Open it at http://SERVER-IP, the IP address of this server. If that does not open, use the command on the server first.')
          : moved ? null : url ? ' Open it at its own name, or use the command again.' : ' Use the port of the console if it has one, or the command on the server.'}
      </p>
      {url ? <OpenLink url={url} /> : null}
      {moved ? null : <span className="mt-4 inline-flex flex-wrap items-center justify-center gap-2"><Code>{openCommand}</Code><CopyButton text={openCommand} /></span>}
    </div>
  )
}
