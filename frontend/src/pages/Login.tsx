import React, { useState } from 'react'
import { User, api } from '../api'
import { DateInput, Field, useToast } from '../ui'
import { todayJ } from '../jalali'

export default function Login({ shopName, onLogin }: { shopName?: string; onLogin: (u: User, token: string) => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const r = await api('/api/auth/login', { method: 'POST', body: { username: username.trim(), password } })
      onLogin(r.user, r.token)
    } catch (err: any) {
      setError(err.message || 'ورود ناموفق بود')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <div className="auth-logo">
          <div className="brand-mark">H</div>
          <div>
            <div className="auth-title">HarmonyBill</div>
            <div className="muted">{shopName || 'حسابداری و فروش همه‌صنف'}</div>
          </div>
        </div>
        <div className="auth-sub">برای ادامه وارد شوید.</div>
        {error && <div className="auth-error">{error}</div>}
        <div className="stack">
          <Field label="نام کاربری" required>
            <input className="input" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" />
          </Field>
          <Field label="رمز عبور" required>
            <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
          </Field>
          <button className="btn btn-primary btn-lg" style={{ width: '100%' }} disabled={busy || !username || !password}>
            {busy ? 'در حال ورود…' : 'ورود به برنامه'}
          </button>
        </div>
        <p className="muted" style={{ marginTop: 16, textAlign: 'center' }}>نسخه آفلاین — بدون نیاز به اینترنت</p>
      </form>
    </div>
  )
}

const INDUSTRIES = [
  { key: 'retail', label: 'خرده‌فروشی / سوپرمارکت' },
  { key: 'restaurant', label: 'رستوران / کافه' },
  { key: 'services', label: 'خدمات (آرایشگاه، تعمیرگاه، مطب)' },
  { key: 'wholesale', label: 'عمده‌فروشی' },
  { key: 'clothing', label: 'پوشاک' },
  { key: 'pharmacy', label: 'داروخانه / تجهیزات پزشکی' },
  { key: 'general', label: 'عمومی' },
]

export function Setup({ onDone }: { onDone: () => void }) {
  const toast = useToast()
  const year = todayJ().slice(0, 4)
  const [form, setForm] = useState({
    shop_name: '', shop_phone: '', shop_address: '', industry: 'retail',
    fiscal_start: `${year}/01/01`, tax_rate: '10', warehouse_name: 'انبار اصلی',
    admin_name: '', admin_username: 'admin', admin_password: '', admin_password2: '',
  })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const set = (k: string, v: any) => setForm((f) => ({ ...f, [k]: v }))
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    if (!form.shop_name.trim()) { setError('نام فروشگاه را وارد کنید'); return }
    if (!form.admin_name.trim() || !form.admin_username.trim()) { setError('نام و نام کاربری مدیر را وارد کنید'); return }
    if (form.admin_password.length < 6) { setError('رمز عبور مدیر باید حداقل ۶ کاراکتر باشد'); return }
    if (form.admin_password !== form.admin_password2) { setError('تکرار رمز عبور با رمز عبور یکسان نیست'); return }
    setBusy(true)
    try {
      await api('/api/setup', {
        method: 'POST',
        body: {
          shop_name: form.shop_name, shop_phone: form.shop_phone, shop_address: form.shop_address,
          industry: form.industry, fiscal_start: form.fiscal_start, tax_rate: Number(form.tax_rate),
          warehouse_name: form.warehouse_name, admin_name: form.admin_name, admin_username: form.admin_username,
          admin_password: form.admin_password,
        },
      })
      toast('راه‌اندازی کامل شد. حالا وارد شوید.', 'ok')
      onDone()
    } catch (err: any) {
      setError(err.message || 'راه‌اندازی ناموفق بود')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="auth-page">
      <form className="auth-card wide" onSubmit={submit}>
        <div className="auth-logo">
          <div className="brand-mark">H</div>
          <div>
            <div className="auth-title">راه‌اندازی اولیه HarmonyBill</div>
            <div className="muted">اطلاعات فروشگاه و حساب مدیر را وارد کنید. همه چیز آفلاین روی همین دستگاه ذخیره می‌شود.</div>
          </div>
        </div>
        {error && <div className="auth-error" style={{ marginTop: 14 }}>{error}</div>}
        <div className="divider" />
        <h3 style={{ marginBottom: 8 }}>اطلاعات فروشگاه</h3>
        <div className="form-grid two">
          <Field label="نام فروشگاه" required>
            <input className="input" value={form.shop_name} onChange={(e) => set('shop_name', e.target.value)} autoFocus />
          </Field>
          <Field label="صنف">
            <select className="select" value={form.industry} onChange={(e) => set('industry', e.target.value)}>
              {INDUSTRIES.map((x) => <option key={x.key} value={x.key}>{x.label}</option>)}
            </select>
          </Field>
          <Field label="تلفن">
            <input className="input" value={form.shop_phone} onChange={(e) => set('shop_phone', e.target.value)} dir="ltr" />
          </Field>
          <Field label="نام انبار اصلی">
            <input className="input" value={form.warehouse_name} onChange={(e) => set('warehouse_name', e.target.value)} />
          </Field>
          <Field label="نشانی" hint="روی فاکتورها چاپ می‌شود">
            <input className="input" value={form.shop_address} onChange={(e) => set('shop_address', e.target.value)} />
          </Field>
          <div />
          <Field label="شروع سال مالی" required>
            <DateInput value={form.fiscal_start} onChange={(v) => set('fiscal_start', v)} />
          </Field>
          <Field label="نرخ مالیات بر ارزش افزوده (٪)" hint="در فاکتورها قابل تغییر است">
            <input className="input" type="number" min={0} max={100} value={form.tax_rate} onChange={(e) => set('tax_rate', e.target.value)} dir="ltr" />
          </Field>
        </div>
        <div className="divider" />
        <h3 style={{ marginBottom: 8 }}>حساب مدیر (دسترسی کامل)</h3>
        <div className="form-grid two">
          <Field label="نام و نام خانوادگی مدیر" required>
            <input className="input" value={form.admin_name} onChange={(e) => set('admin_name', e.target.value)} />
          </Field>
          <Field label="نام کاربری" required>
            <input className="input" value={form.admin_username} onChange={(e) => set('admin_username', e.target.value)} dir="ltr" autoComplete="username" />
          </Field>
          <Field label="رمز عبور" hint="حداقل ۶ کاراکتر" required>
            <input className="input" type="password" value={form.admin_password} onChange={(e) => set('admin_password', e.target.value)} autoComplete="new-password" />
          </Field>
          <Field label="تکرار رمز عبور" required>
            <input className="input" type="password" value={form.admin_password2} onChange={(e) => set('admin_password2', e.target.value)} autoComplete="new-password" />
          </Field>
        </div>
        <div className="row end" style={{ marginTop: 18 }}>
          <button className="btn btn-primary btn-lg" disabled={busy}>{busy ? 'در حال راه‌اندازی…' : 'تکمیل راه‌اندازی و رفتن به ورود'}</button>
        </div>
      </form>
    </div>
  )
}
