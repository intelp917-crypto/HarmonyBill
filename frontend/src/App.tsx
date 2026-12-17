import React, { useCallback, useEffect, useRef, useState } from 'react'
import { BrowserRouter, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { ApiError, ROLE_LABELS, User, api, getToken, setToken } from './api'
import { Icon, Spinner, fmt, useToast } from './ui'
import { todayJ } from './jalali'
import Dashboard from './pages/Dashboard'
import POS from './pages/POS'
import Sales from './pages/Sales'
import Purchases from './pages/Purchases'
import Products from './pages/Products'
import Inventory from './pages/Inventory'
import Parties from './pages/Parties'
import Accounting from './pages/Accounting'
import Employees from './pages/Employees'
import Reports from './pages/Reports'
import Settings from './pages/Settings'
import Login, { Setup } from './pages/Login'

export type AppCtx = {
  user: User
  settings: Record<string, string>
  reloadSettings: () => Promise<void>
  license: any
  reloadLicense: () => Promise<void>
  readOnly: boolean
  lock: () => void
  logout: () => void
}

export const Ctx = React.createContext<AppCtx>(null as any)
export const useApp = () => React.useContext(Ctx)

type NavDef = { to: string; label: string; icon: string; roles: string[]; pro?: boolean }
const NAV: NavDef[] = [
  { to: '/', label: 'داشبورد', icon: 'dashboard', roles: ['admin', 'cashier', 'warehouse', 'accountant'] },
  { to: '/pos', label: 'صندوق فروش', icon: 'pos', roles: ['admin', 'cashier'] },
  { to: '/sales', label: 'فروش', icon: 'sales', roles: ['admin', 'cashier', 'warehouse', 'accountant'] },
  { to: '/purchases', label: 'خرید', icon: 'purchases', roles: ['admin', 'warehouse', 'accountant'] },
  { to: '/products', label: 'کالاها', icon: 'products', roles: ['admin', 'cashier', 'warehouse', 'accountant'] },
  { to: '/inventory', label: 'انبار', icon: 'inventory', roles: ['admin', 'warehouse', 'accountant'] },
  { to: '/parties', label: 'مشتریان و تأمین‌کنندگان', icon: 'customers', roles: ['admin', 'cashier', 'warehouse', 'accountant'] },
  { to: '/accounting', label: 'حسابداری', icon: 'accounting', roles: ['admin', 'accountant'] },
  { to: '/employees', label: 'کارمندان', icon: 'employees', roles: ['admin', 'accountant'], pro: true },
  { to: '/reports', label: 'گزارش‌ها', icon: 'reports', roles: ['admin', 'accountant'] },
  { to: '/settings', label: 'تنظیمات', icon: 'settings', roles: ['admin'] },
]

function Shell() {
  const { user, settings, license, reloadLicense, readOnly, lock, logout } = useApp()
  const loc = useLocation()
  const [now, setNow] = useState(new Date())
  const [showUserMenu, setShowUserMenu] = useState(false)
  const [kb, setKb] = useState<{ available: boolean; layout: string } | null>(null)
  const idleRef = useRef<number>(Date.now())
  const lockMinutes = Math.max(1, Number(settings.lock_minutes || 5))

  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 30000)
    return () => clearInterval(t)
  }, [])

  useEffect(() => {
    let last = Date.now()
    const bump = () => { idleRef.current = Date.now(); last = idleRef.current }
    const evs = ['mousedown', 'keydown', 'touchstart', 'wheel']
    evs.forEach((e) => window.addEventListener(e, bump, { passive: true }))
    const t = setInterval(() => {
      if (Date.now() - last > lockMinutes * 60000) {
        last = Date.now()
        lock()
      }
    }, 5000)
    return () => {
      evs.forEach((e) => window.removeEventListener(e, bump))
      clearInterval(t)
    }
  }, [lockMinutes, lock])

  useEffect(() => { setShowUserMenu(false) }, [loc.pathname])

  useEffect(() => {
    api('/api/keyboard').then(setKb).catch(() => { /* not supported outside kiosk */ })
  }, [])
  const toggleKeyboard = async () => {
    try { setKb(await api('/api/keyboard/toggle', { method: 'POST' })) } catch { /* ignore */ }
  }

  useEffect(() => {
    reloadLicense()
  }, [loc.pathname])

  const nav = NAV.filter((n) => n.roles.includes(user.role) && (!n.pro || !license || license.plan !== 'free'))
  const licenseBanner = () => {
    if (!license) return null
    if (license.plan !== 'free') {
      if (license.exp) {
        return <div className="license-banner">پلن {license.plan_label} — اعتبار تا {license.exp}</div>
      }
      return null
    }
    if (readOnly) {
      return (
        <div className="license-banner readonly">
          <span>{license.reason || 'برنامه فقط‌خواندنی است'}</span>
          {user.role === 'admin' && <NavLink className="btn btn-sm" to="/settings?tab=license">فعال‌سازی کد نصب</NavLink>}
        </div>
      )
    }
    if (license.remaining <= 10) {
      return (
        <div className="license-banner">
          <span>پلن رایگان: {fmt(license.remaining)} فاکتور فروش از {fmt(license.limit)} در این ماه باقی مانده است.</span>
          {user.role === 'admin' && <NavLink className="btn btn-sm" to="/settings?tab=license">خرید و فعال‌سازی</NavLink>}
        </div>
      )
    }
    return null
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark">H</div>
          <div>
            <div className="brand-name">HarmonyBill</div>
            <div className="brand-sub">حسابداری و فروش</div>
          </div>
        </div>
        <nav className="nav">
          {nav.map((n) => (
            <NavLink key={n.to} to={n.to} end={n.to === '/'} className={({ isActive }) => 'nav-item' + (isActive ? ' active' : '')}>
              <Icon name={n.icon} /><span className="nav-label">{n.label}</span>
            </NavLink>
          ))}
        </nav>
        <div className="side-foot">
          <button className="nav-item" onClick={lock}><Icon name="lock" /><span className="nav-label">قفل صفحه</span></button>
          <div className="dev-credit">
            توسعه‌دهنده: <span dir="ltr">rahvandev.ir</span>
            <br />تماس: <span dir="ltr">09023363676</span>
          </div>
        </div>
      </aside>
      <div className="main">
        <header className="topbar">
          <div className="topbar-title">
            <div className="shop-chip">
              {settings.logo && <img src={settings.logo} alt="" />}
              <span className="shop-name">{settings.shop_name || 'فروشگاه من'}</span>
            </div>
          </div>
          <div className="topbar-left">
            <span className="clock">{todayJ()} — {now.toLocaleTimeString('fa-IR', { hour: '2-digit', minute: '2-digit' })}</span>
            <div style={{ position: 'relative' }}>
              <button className="user-chip" onClick={() => setShowUserMenu((v) => !v)}>
                <span className="avatar">{user.full_name.slice(0, 1)}</span>
                <span className="user-name">{user.full_name} <span className="muted">({ROLE_LABELS[user.role] || user.role})</span></span>
              </button>
              {showUserMenu && (
                <div className="calendar" style={{ width: 180, left: 0, right: 'auto' }}>
                  <button className="btn btn-ghost btn-sm" style={{ width: '100%', justifyContent: 'flex-start' }} onClick={lock}><Icon name="lock" size={15} /> قفل صفحه</button>
                  <button className="btn btn-ghost btn-sm" style={{ width: '100%', justifyContent: 'flex-start' }} onClick={logout}><Icon name="logout" size={15} /> خروج از حساب</button>
                </div>
              )}
            </div>
          </div>
        </header>
        {licenseBanner()}
        <main className="content">
          <Routes>
            <Route path="/" element={<Dashboard />} />
            <Route path="/pos" element={<Guarded roles={['admin', 'cashier']}><POS /></Guarded>} />
            <Route path="/sales" element={<Sales />} />
            <Route path="/purchases" element={<Guarded roles={['admin', 'warehouse', 'accountant']}><Purchases /></Guarded>} />
            <Route path="/products" element={<Products />} />
            <Route path="/inventory" element={<Guarded roles={['admin', 'warehouse', 'accountant']}><Inventory /></Guarded>} />
            <Route path="/parties" element={<Parties />} />
            <Route path="/accounting" element={<Guarded roles={['admin', 'accountant']}><Accounting /></Guarded>} />
            <Route path="/employees" element={<Guarded roles={['admin', 'accountant']}><Employees /></Guarded>} />
            <Route path="/reports" element={<Guarded roles={['admin', 'accountant']}><Reports /></Guarded>} />
            <Route path="/settings" element={<Guarded roles={['admin']}><Settings /></Guarded>} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </main>
      </div>
      {kb?.available && (
        <button className="kbd-toggle" onClick={toggleKeyboard} title="تغییر زبان صفحه‌کلید (Shift+Alt)" aria-label="تغییر زبان صفحه‌کلید">
          {kb.layout === 'en' ? 'EN' : 'فارسی'}
        </button>
      )}
    </div>
  )
}

function Guarded({ roles, children }: { roles: string[]; children: React.ReactNode }) {
  const { user } = useApp()
  if (!roles.includes(user.role)) return <div className="card"><div className="card-body"><div className="empty">برای این بخش دسترسی ندارید.</div></div></div>
  return <>{children}</>
}

function LockScreen({ user, onUnlock, onLogout }: { user: User; onUnlock: () => void; onLogout: () => void }) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      await api('/api/auth/verify-password', { method: 'POST', body: { password } })
      onUnlock()
    } catch (err: any) {
      setError(err.message || 'رمز عبور اشتباه است')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="lock-screen">
      <form className="lock-card" onSubmit={submit}>
        <div className="avatar">{user.full_name.slice(0, 1)}</div>
        <h3>{user.full_name}</h3>
        <p className="muted">صفحه قفل شده است. برای ادامه رمز عبور را وارد کنید.</p>
        {error && <div className="auth-error" style={{ marginTop: 10 }}>{error}</div>}
        <input className="input" type="password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} placeholder="رمز عبور" />
        <button className="btn btn-primary btn-lg" style={{ width: '100%' }} disabled={busy || !password}>{busy ? 'در حال بررسی…' : 'باز کردن قفل'}</button>
        <button type="button" className="btn btn-ghost btn-sm" style={{ marginTop: 8 }} onClick={onLogout}>خروج از حساب کاربری</button>
      </form>
    </div>
  )
}

export default function App() {
  const [boot, setBoot] = useState<'loading' | 'setup' | 'login' | 'ready'>('loading')
  const [user, setUser] = useState<User | null>(null)
  const [settings, setSettings] = useState<Record<string, string>>({})
  const [license, setLicense] = useState<any>(null)
  const [locked, setLocked] = useState(false)

  const loadSettings = useCallback(async () => {
    try { setSettings(await api('/api/settings')) } catch { /* ignore */ }
  }, [])
  const reloadLicense = useCallback(async () => {
    try { setLicense(await api('/api/license')) } catch { /* ignore */ }
  }, [])

  const bootApp = useCallback(async () => {
    try {
      const st = await api('/api/setup/status')
      if (!st.setup_done) { setBoot('setup'); return }
      if (!getToken()) { setBoot('login'); return }
      try {
        const me = await api<User>('/api/auth/me')
        setUser(me)
        await Promise.all([loadSettings(), reloadLicense()])
        setBoot('ready')
      } catch {
        setToken('')
        setBoot('login')
      }
    } catch {
      setBoot('login')
    }
  }, [loadSettings, reloadLicense])

  useEffect(() => { bootApp() }, [bootApp])

  useEffect(() => {
    const h = () => { setToken(''); setUser(null); setLocked(false); setBoot('login') }
    window.addEventListener('hb-unauthorized', h)
    return () => window.removeEventListener('hb-unauthorized', h)
  }, [])

  if (boot === 'loading') return <div className="auth-page"><Spinner text="در حال بارگذاری HarmonyBill…" /></div>
  if (boot === 'setup') return <Setup onDone={() => { setBoot('login') }} />
  if (boot === 'login' || !user) {
    return <Login shopName={settings.shop_name} onLogin={async (u, token) => { setToken(token); setUser(u); await Promise.all([loadSettings(), reloadLicense()]); setBoot('ready') }} />
  }

  const ctx: AppCtx = {
    user, settings, license, reloadLicense, readOnly: !!license?.read_only,
    reloadSettings: loadSettings,
    lock: () => setLocked(true),
    logout: () => { setToken(''); setUser(null); setLocked(false); setBoot('login') },
  }
  return (
    <BrowserRouter>
      <Ctx.Provider value={ctx}>
        <Shell />
        {locked && <LockScreen user={user} onUnlock={() => setLocked(false)} onLogout={ctx.logout} />}
      </Ctx.Provider>
    </BrowserRouter>
  )
}
