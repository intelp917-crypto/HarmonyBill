import React, { createContext, useContext, useEffect, useRef, useState } from 'react'
import { MONTHS, WEEKDAYS, daysInMonth, fmtJ, parseJ, todayJ, weekCol, weekdayOf } from './jalali'

export const fmt = (n: any, digits = 0) => {
  const v = Number(n || 0)
  return v.toLocaleString('en-US', { maximumFractionDigits: digits, minimumFractionDigits: 0 })
}
export const money = (n: any) => fmt(n === undefined || n === null || n === '' ? 0 : n)
export const qty = (n: any) => fmt(n, 3)

// ---------- toasts ----------
type Toast = { id: number; msg: string; kind: 'ok' | 'err' | 'info' }
const ToastCtx = createContext<{ push: (msg: string, kind?: 'ok' | 'err' | 'info') => void }>({ push: () => {} })
export function useToast() { return useContext(ToastCtx).push }

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [items, setItems] = useState<Toast[]>([])
  const push = (msg: string, kind: 'ok' | 'err' | 'info' = 'ok') => {
    const id = Date.now() + Math.random()
    setItems((x) => [...x, { id, msg, kind }])
    setTimeout(() => setItems((x) => x.filter((t) => t.id !== id)), kind === 'err' ? 6000 : 3200)
  }
  return (
    <ToastCtx.Provider value={{ push }}>
      {children}
      <div className="toasts">
        {items.map((t) => (
          <div key={t.id} className={'toast ' + t.kind} onClick={() => setItems((x) => x.filter((i) => i.id !== t.id))}>
            {t.msg}
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  )
}

// ---------- Modal ----------
export function Modal({ open, title, onClose, children, footer, wide }: {
  open: boolean; title: string; onClose: () => void; children: React.ReactNode; footer?: React.ReactNode; wide?: boolean
}) {
  useEffect(() => {
    if (!open) return
    const h = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    document.addEventListener('keydown', h)
    return () => document.removeEventListener('keydown', h)
  }, [open, onClose])
  if (!open) return null
  return (
    <div className="overlay" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className={'modal' + (wide ? ' wide' : '')} role="dialog" aria-modal="true">
        <div className="modal-head">
          <h3>{title}</h3>
          <button className="btn-icon" onClick={onClose} aria-label="بستن">×</button>
        </div>
        <div className="modal-body">{children}</div>
        {footer && <div className="modal-foot">{footer}</div>}
      </div>
    </div>
  )
}

// ---------- layout helpers ----------
export function Page({ title, subtitle, actions, children }: { title: string; subtitle?: string; actions?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>{title}</h1>
          {subtitle && <p className="muted">{subtitle}</p>}
        </div>
        {actions && <div className="page-actions">{actions}</div>}
      </div>
      {children}
    </div>
  )
}

export function Card({ title, actions, children, className }: { title?: string; actions?: React.ReactNode; children: React.ReactNode; className?: string }) {
  return (
    <div className={'card ' + (className || '')}>
      {(title || actions) && (
        <div className="card-head">
          {title && <h3>{title}</h3>}
          {actions && <div className="card-actions">{actions}</div>}
        </div>
      )}
      <div className="card-body">{children}</div>
    </div>
  )
}

export function Field({ label, children, hint, required }: { label: string; children: React.ReactNode; hint?: string; required?: boolean }) {
  return (
    <label className="field">
      <span className="field-label">{label}{required && <span className="req"> *</span>}</span>
      {children}
      {hint && <span className="field-hint">{hint}</span>}
    </label>
  )
}

export function Spinner({ text }: { text?: string }) {
  return <div className="spinner-wrap"><div className="spinner" />{text && <span>{text}</span>}</div>
}

export function Empty({ text }: { text: string }) {
  return <div className="empty">{text}</div>
}

export function Tabs({ tabs, active, onChange }: { tabs: { key: string; label: string }[]; active: string; onChange: (k: string) => void }) {
  return (
    <div className="tabs">
      {tabs.map((t) => (
        <button key={t.key} className={'tab' + (t.key === active ? ' active' : '')} onClick={() => onChange(t.key)}>{t.label}</button>
      ))}
    </div>
  )
}

export function Stat({ label, value, sub, tone }: { label: string; value: string; sub?: string; tone?: string }) {
  return (
    <div className={'stat ' + (tone || '')}>
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      {sub && <div className="stat-sub">{sub}</div>}
    </div>
  )
}

export function BarChart({ data, height = 150 }: { data: { label: string; value: number }[]; height?: number }) {
  const max = Math.max(1, ...data.map((d) => d.value))
  return (
    <div className="barchart" style={{ height }}>
      {data.map((d, i) => (
        <div className="bar-col" key={i} title={`${d.label}: ${fmt(d.value)}`}>
          <div className="bar-fill" style={{ height: Math.max(2, (d.value / max) * 100) + '%' }} />
          <div className="bar-label">{d.label}</div>
        </div>
      ))}
    </div>
  )
}

// ---------- Jalali date input with calendar ----------
export function DateInput({ value, onChange, placeholder }: { value: string; onChange: (v: string) => void; placeholder?: string }) {
  const [open, setOpen] = useState(false)
  const base = parseJ(value) || parseJ(todayJ())!
  const [view, setView] = useState({ jy: base.jy, jm: base.jm })
  const wrapRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (open) {
      const p = parseJ(value)
      if (p) setView({ jy: p.jy, jm: p.jm })
    }
  }, [open])
  useEffect(() => {
    const h = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', h)
    return () => document.removeEventListener('mousedown', h)
  }, [])
  const lead = weekCol(weekdayOf(view.jy, view.jm, 1))
  const dim = daysInMonth(view.jy, view.jm)
  const cells: (number | null)[] = [...Array(lead).fill(null), ...Array.from({ length: dim }, (_, i) => i + 1)]
  const move = (d: number) => {
    let jm = view.jm + d, jy = view.jy
    if (jm < 1) { jm = 12; jy-- }
    if (jm > 12) { jm = 1; jy++ }
    setView({ jy, jm })
  }
  const sel = parseJ(value)
  const invalid = value.length >= 8 && !sel
  return (
    <div className="dateinput" ref={wrapRef}>
      <input
        className={'input' + (invalid ? ' invalid' : '')}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder || '۱۴۰۴/۰۱/۰۱'}
        dir="ltr"
        onClick={() => setOpen(true)}
      />
      {open && (
        <div className="calendar">
          <div className="cal-head">
            <button type="button" className="btn-icon" onClick={() => move(-1)}>‹</button>
            <b>{MONTHS[view.jm - 1]} {view.jy}</b>
            <button type="button" className="btn-icon" onClick={() => move(1)}>›</button>
          </div>
          <div className="cal-grid">
            {WEEKDAYS.map((w) => <div key={w} className="cal-wd">{w}</div>)}
            {cells.map((c, i) => c === null ? <div key={'e' + i} /> : (
              <button
                type="button"
                key={i}
                className={'cal-day' + (sel && sel.jy === view.jy && sel.jm === view.jm && sel.jd === c ? ' active' : '')}
                onClick={() => { onChange(fmtJ(view.jy, view.jm, c)); setOpen(false) }}
              >{c}</button>
            ))}
          </div>
          <div className="cal-foot">
            <button type="button" className="btn-link" onClick={() => { onChange(todayJ()); setOpen(false) }}>امروز</button>
            <button type="button" className="btn-link" onClick={() => setOpen(false)}>بستن</button>
          </div>
        </div>
      )}
    </div>
  )
}

// ---------- icons ----------
export function Icon({ name, size = 18 }: { name: string; size?: number }) {
  const paths: Record<string, string> = {
    dashboard: 'M3 3h7v7H3V3zm11 0h7v7h-7V3zM3 14h7v7H3v-7zm11 0h7v7h-7v-7z',
    pos: 'M3 5h2l2.4 10.2A2 2 0 0 0 9.35 17H18a2 2 0 0 0 1.95-1.55L21.5 9H6.2M9 21a1 1 0 1 0 0-2 1 1 0 0 0 0 2zm9 0a1 1 0 1 0 0-2 1 1 0 0 0 0 2z',
    sales: 'M6 3h12a1 1 0 0 1 1 1v17l-3-2-2 2-2-2-2 2-2-2-3 2V4a1 1 0 0 1 1-1zm2 5h8M8 12h8M8 16h5',
    purchases: 'M3 7l9-4 9 4-9 4-9-4zm0 5l9 4 9-4M3 17l9 4 9-4',
    products: 'M20.6 13.4l-7.2 7.2a2 2 0 0 1-2.8 0L2 12V2h10l8.6 8.6a2 2 0 0 1 0 2.8zM6.5 6.5h.01',
    inventory: 'M4 7h16v13H4V7zm2-4h12v4H6V3zm3 8h6',
    customers: 'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm13 10v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75',
    accounting: 'M4 4h16v16H4V4zm4 4h8M8 12h8M8 16h5',
    employees: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm-7 9a7 7 0 0 1 14 0',
    reports: 'M4 20V10m6 10V4m6 16v-7m4 7H2',
    settings: 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zm7.4-3a7.4 7.4 0 0 0-.1-1.2l2-1.6-2-3.4-2.4 1a7.5 7.5 0 0 0-2-1.2L14.5 3h-4l-.4 2.6a7.5 7.5 0 0 0-2 1.2l-2.4-1-2 3.4 2 1.6a7.4 7.4 0 0 0 0 2.4l-2 1.6 2 3.4 2.4-1a7.5 7.5 0 0 0 2 1.2l.4 2.6h4l.4-2.6a7.5 7.5 0 0 0 2-1.2l2.4 1 2-3.4-2-1.6c.06-.4.1-.8.1-1.2z',
    logout: 'M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4m7 14l5-5-5-5m5 5H9',
    plus: 'M12 5v14M5 12h14',
    lock: 'M7 11V7a5 5 0 0 1 10 0v4M5 11h14v10H5V11z',
    print: 'M6 9V2h12v7M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2M6 14h12v8H6v-8z',
  }
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={paths[name] || paths.dashboard} />
    </svg>
  )
}
