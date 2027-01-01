import { StrictMode, Suspense, lazy, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import './app.css'
import './design.css'
import { ApiError, get, setCsrf, setKeptOutHandler, setSignedOutHandler, setTwoFactorHandler } from './api'
import { AuthCtx, applyTheme, storedTheme } from './data'
import type { Me } from './data'
import { Centered, Shell } from './shell'
import { Skeleton, ToastProvider } from './ui'
import Login from './pages/Login'
import TwoFactorRequired from './pages/TwoFactorRequired'

const Dashboard = lazy(() => import('./pages/Dashboard'))
const Sites = lazy(() => import('./pages/Sites'))
const SiteWizard = lazy(() => import('./pages/SiteWizard'))
const SiteDetail = lazy(() => import('./pages/SiteDetail'))
const Proxies = lazy(() => import('./pages/Proxies'))
const Pools = lazy(() => import('./pages/Pools'))
const Redirects = lazy(() => import('./pages/Redirects'))
const Streams = lazy(() => import('./pages/Streams'))
const Files = lazy(() => import('./pages/Files'))
const Certificates = lazy(() => import('./pages/Certificates'))
const DNSProviders = lazy(() => import('./pages/DNSProviders'))
const DNSRecords = lazy(() => import('./pages/DNSRecords'))
const InternalCA = lazy(() => import('./pages/InternalCA'))
const Security = lazy(() => import('./pages/Security'))
const Profiles = lazy(() => import('./pages/Profiles'))
const IPRules = lazy(() => import('./pages/IPRules'))
const IPLists = lazy(() => import('./pages/IPLists'))
const AccessPolicies = lazy(() => import('./pages/AccessPolicies'))
const SignInSettings = lazy(() => import('./pages/SignInPage'))
const SignIn = lazy(() => import('./pages/SignIn'))
const SecurityEvents = lazy(() => import('./pages/SecurityEvents'))
const Analytics = lazy(() => import('./pages/Analytics'))
const Logs = lazy(() => import('./pages/Logs'))
const Health = lazy(() => import('./pages/Health'))
const Notifications = lazy(() => import('./pages/Notifications'))
const Revisions = lazy(() => import('./pages/Revisions'))
const Backups = lazy(() => import('./pages/Backups'))
const UsersPage = lazy(() => import('./pages/Users'))
const Audit = lazy(() => import('./pages/Audit'))
const SettingsPage = lazy(() => import('./pages/Settings'))
const LetsEncryptAccount = lazy(() => import('./pages/Settings').then((m) => ({ default: m.LetsEncryptAccount })))
const Account = lazy(() => import('./pages/Account'))
const About = lazy(() => import('./pages/About'))
const AboutText = lazy(() => import('./pages/About').then((m) => ({ default: m.AboutText })))
const Setup = lazy(() => import('./pages/Setup'))

const qc = new QueryClient({
  defaultOptions: {
    queries: { retry: (n, e) => n < 2 && !(e instanceof ApiError && e.status >= 400 && e.status < 500), staleTime: 3000, refetchOnWindowFocus: true },
  },
})

applyTheme(storedTheme())

function App() {
  const client = useQueryClient()
  const loc = useLocation()
  const me = useQuery({
    queryKey: ['me'],
    queryFn: async () => {
      try {
        const m = await get<Me>('/auth/me', { quiet401: true })
        setCsrf(m.csrf ?? '')
        return m
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null
        throw e
      }
    },
    staleTime: 60000,
    retry: false,
  })
  // Why this address may not open the console: only trusted networks may (Settings, Secure address).
  const [keptOut, setKeptOut] = useState('')
  useEffect(() => {
    setSignedOutHandler(() => client.setQueryData(['me'], null))
    setKeptOutHandler(setKeptOut)
    setTwoFactorHandler(() => client.invalidateQueries({ queryKey: ['me'] }))
  }, [client])
  // Stays until the person says the recovery codes are saved, even though the console is open to
  // them from the moment the codes are on.
  const [setup, setSetup] = useState(false)
  useEffect(() => {
    if (me.data?.twoFactorSetup) setSetup(true)
    else if (me.data === null) setSetup(false)
  }, [me.data])
  useEffect(() => {
    if (me.data?.user) applyTheme(me.data.user.theme)
  }, [me.data?.user?.theme]) // eslint-disable-line

  if (me.isLoading) return <Centered><div className="w-64"><Skeleton rows={3} /></div></Centered>
  if (keptOut) {
    return (
      <Centered>
        <div className="max-w-md text-center" role="alert">
          <h1 className="text-[18px] font-semibold">You cannot open this console from here</h1>
          <p className="mt-2 text-muted [overflow-wrap:anywhere]">{keptOut}</p>
          <button className="w-btn mt-4 border border-(--w-field-line) bg-field px-4 py-2 font-semibold hover:border-accent" onClick={() => (setKeptOut(''), client.invalidateQueries({ queryKey: ['me'] }))}>Try again</button>
        </div>
      </Centered>
    )
  }
  if (me.error) {
    return (
      <Centered>
        <div className="max-w-sm text-center">
          <h1 className="text-[18px] font-semibold">The console cannot be reached</h1>
          <p className="mt-2 text-muted">{(me.error as Error).message}</p>
          <button className="w-btn mt-4 border border-(--w-field-line) bg-field px-4 py-2 font-semibold hover:border-accent" onClick={() => me.refetch()}>Try again</button>
        </div>
      </Centered>
    )
  }
  if (!me.data) {
    return (
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="*" element={<Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />} />
      </Routes>
    )
  }
  if (setup || me.data.twoFactorSetup) {
    return <TwoFactorRequired username={me.data.user.username} onDone={() => client.invalidateQueries({ queryKey: ['me'] }).then(() => setSetup(false))} />
  }
  const page = (el: React.ReactNode) => <Suspense fallback={<Skeleton rows={6} />}>{el}</Suspense>
  return (
    <AuthCtx.Provider value={{ user: me.data.user, role: me.data.role, twoFactorRequired: !!me.data.twoFactorRequired }}>
      <Routes>
        <Route path="/login" element={<Navigate to={(loc.state as any)?.from ?? '/'} replace />} />
        <Route element={<Shell />}>
          <Route path="/" element={page(<Dashboard />)} />
          <Route path="/setup" element={page(<Setup />)} />
          <Route path="/sites" element={page(<Sites />)} />
          <Route path="/sites/new" element={page(<SiteWizard />)} />
          <Route path="/sites/:id/*" element={page(<SiteDetail />)} />
          <Route path="/routes" element={page(<Proxies />)} />
          <Route path="/routes/new" element={page(<SiteWizard preset="proxy" />)} />
          <Route path="/pools" element={page(<Pools />)} />
          <Route path="/redirects" element={page(<Redirects />)} />
          <Route path="/streams" element={page(<Streams />)} />
          <Route path="/files" element={page(<Files />)} />
          <Route path="/deployments" element={<Navigate to="/files" replace />} />
          <Route path="/certificates" element={page(<Certificates />)} />
          <Route path="/certificates/account" element={page(<LetsEncryptAccount />)} />
          <Route path="/dns-records" element={page(<DNSRecords />)} />
          <Route path="/dns" element={page(<DNSProviders />)} />
          <Route path="/ca" element={page(<InternalCA />)} />
          <Route path="/security" element={page(<Security />)} />
          <Route path="/security/policies" element={page(<Profiles section="all" />)} />
          <Route path="/security/rules" element={page(<Profiles section="rules" />)} />
          <Route path="/security/bots" element={page(<Profiles section="bots" />)} />
          <Route path="/security/rates" element={page(<Profiles section="rates" />)} />
          <Route path="/security/geo" element={page(<Profiles section="geo" />)} />
          <Route path="/security/ip" element={page(<IPRules />)} />
          <Route path="/security/lists" element={page(<IPLists />)} />
          <Route path="/security/access" element={page(<AccessPolicies />)} />
          <Route path="/security/visitors" element={<Navigate to="/security/sign-in" replace />} />
          <Route path="/security/groups" element={<Navigate to="/security/sign-in" replace />} />
          <Route path="/security/sign-in" element={page(<SignIn />)} />
          <Route path="/security/sign-in/settings" element={page(<SignInSettings />)} />
          <Route path="/security/events" element={page(<SecurityEvents />)} />
          <Route path="/analytics" element={page(<Analytics />)} />
          <Route path="/logs" element={page(<Logs />)} />
          <Route path="/health" element={page(<Health />)} />
          <Route path="/notifications" element={page(<Notifications />)} />
          <Route path="/revisions" element={page(<Revisions />)} />
          <Route path="/backups" element={page(<Backups />)} />
          <Route path="/users" element={page(<UsersPage />)} />
          <Route path="/audit" element={page(<Audit />)} />
          <Route path="/settings/account" element={page(<Account />)} />
          <Route path="/settings/*" element={page(<SettingsPage />)} />
          <Route path="/about" element={page(<About />)} />
          <Route path="/about/:text" element={page(<AboutText />)} />
          <Route path="*" element={<div className="py-16 text-center"><h1 className="text-[20px] font-semibold">This page does not exist</h1><p className="mt-2 text-muted">Use the menu to find what you were looking for.</p></div>} />
        </Route>
      </Routes>
    </AuthCtx.Provider>
  )
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <BrowserRouter>
          <App />
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  </StrictMode>,
)
