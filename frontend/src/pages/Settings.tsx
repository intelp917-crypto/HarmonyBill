import { useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ROLE_LABELS, api, downloadFile, getToken } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, Tabs, fmt, useToast } from '../ui'

export default function Settings() {
  const [params] = useSearchParams()
  const [tab, setTab] = useState(params.get('tab') || 'shop')
  useEffect(() => { const t = params.get('tab'); if (t) setTab(t) }, [params])
  return (
    <Page title="تنظیمات" subtitle="فروشگاه، فاکتور و مالیات، چاپگر، کاربران، پشتیبان‌گیری، کد نصب و سیستم">
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'shop', label: 'فروشگاه' }, { key: 'invoice', label: 'فاکتور و مالیات' }, { key: 'printers', label: 'چاپگرها' }, { key: 'users', label: 'کاربران' },
        { key: 'backup', label: 'پشتیبان‌گیری' }, { key: 'license', label: 'کد نصب' }, { key: 'system', label: 'سیستم' },
      ]} />
      {tab === 'shop' && <ShopTab />}
      {tab === 'invoice' && <InvoiceTab />}
      {tab === 'printers' && <PrintersTab />}
      {tab === 'users' && <UsersTab />}
      {tab === 'backup' && <BackupTab />}
      {tab === 'license' && <LicenseTab />}
      {tab === 'system' && <SystemTab />}
    </Page>
  )
}

function useSaveSettings() {
  const { reloadSettings } = useApp()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const save = async (data: Record<string, any>, okMsg = 'تنظیمات ذخیره شد') => {
    setBusy(true)
    try { await api('/api/settings', { method: 'PUT', body: data }); await reloadSettings(); toast(okMsg, 'ok'); return true }
    catch (e: any) { toast(e.message, 'err'); return false }
    finally { setBusy(false) }
  }
  return { save, busy }
}

function ShopTab() {
  const { settings } = useApp()
  const toast = useToast()
  const { save, busy } = useSaveSettings()
  const [f, setF] = useState<any>({ shop_name: '', shop_phone: '', shop_address: '', logo: '', industry_template: 'general', fiscal_start: '' })
  useEffect(() => {
    setF({
      shop_name: settings.shop_name || '', shop_phone: settings.shop_phone || '', shop_address: settings.shop_address || '',
      logo: settings.logo || '', industry_template: settings.industry_template || 'general',
      fiscal_start: settings.fiscal_start || (settings.shop_name ? '' : ''),
    })
  }, [settings])
  const set = (k: string, v: any) => setF((x: any) => ({ ...x, [k]: v }))
  const onLogo = (file: File | undefined) => {
    if (!file) return
    if (!file.type.startsWith('image/')) { toast('فقط فایل تصویری انتخاب کنید', 'err'); return }
    const rd = new FileReader()
    rd.onload = () => {
      const img = new Image()
      img.onload = () => {
        const maxW = 320
        const scale = Math.min(1, maxW / img.width)
        const canvas = document.createElement('canvas')
        canvas.width = Math.round(img.width * scale); canvas.height = Math.round(img.height * scale)
        const ctx = canvas.getContext('2d')!
        ctx.drawImage(img, 0, 0, canvas.width, canvas.height)
        const dataUrl = canvas.toDataURL('image/png')
        if (dataUrl.length > 2_500_000) { toast('حجم لوگو زیاد است؛ تصویر کوچک‌تری انتخاب کنید', 'err'); return }
        set('logo', dataUrl)
      }
      img.src = String(rd.result)
    }
    rd.readAsDataURL(file)
  }
  const submit = async () => {
    const body: any = { shop_name: f.shop_name, shop_phone: f.shop_phone, shop_address: f.shop_address, logo: f.logo, industry_template: f.industry_template }
    if (f.fiscal_start) body.fiscal_start = f.fiscal_start
    await save(body)
  }
  return (
    <Card title="اطلاعات فروشگاه">
      <div className="form-grid two">
        <Field label="نام فروشگاه" required><input className="input" value={f.shop_name} onChange={(e) => set('shop_name', e.target.value)} /></Field>
        <Field label="تلفن"><input className="input" dir="ltr" value={f.shop_phone} onChange={(e) => set('shop_phone', e.target.value)} /></Field>
        <Field label="نشانی"><input className="input" value={f.shop_address} onChange={(e) => set('shop_address', e.target.value)} /></Field>
        <Field label="صنف / قالب آماده" hint="قالب‌ها راهنمای سریع‌سازی راه‌اندازی هستند و همه قابلیت‌ها در همه قالب‌ها فعال است.">
          <select className="select" value={f.industry_template} onChange={(e) => set('industry_template', e.target.value)}>
            <option value="retail">خرده‌فروشی / سوپرمارکت</option><option value="restaurant">رستوران / کافه</option>
            <option value="services">خدمات (آرایشگاه، تعمیرگاه، مطب)</option><option value="wholesale">عمده‌فروشی</option>
            <option value="clothing">پوشاک</option><option value="pharmacy">داروخانه / تجهیزات پزشکی</option><option value="general">عمومی</option>
          </select>
        </Field>
        <Field label="تاریخ شروع سال مالی" hint="با ذخیره، سال مالی جدید در صورت نبود ثبت می‌شود."><DateInput value={f.fiscal_start || ''} onChange={(v) => set('fiscal_start', v)} /></Field>
        <div>
          <span className="field-label">لوگوی فروشگاه</span>
          <div className="row" style={{ marginTop: 4 }}>
            {f.logo && <img src={f.logo} alt="" style={{ height: 44, maxWidth: 120, objectFit: 'contain', border: '1px solid var(--line)', borderRadius: 8, padding: 3 }} />}
            <input type="file" accept="image/*" onChange={(e) => onLogo(e.target.files?.[0])} />
            {f.logo && <button className="btn btn-sm btn-ghost" onClick={() => set('logo', '')}>حذف لوگو</button>}
          </div>
        </div>
      </div>
      <div className="pill-note" style={{ marginTop: 12 }}>قالب صنف فقط پیش‌فرض‌های سریع را تغییر می‌دهد؛ همه صنف‌ها به همه امکانات برنامه دسترسی دارند.</div>
      <div className="row end" style={{ marginTop: 12 }}><button className="btn btn-primary" disabled={busy} onClick={submit}>{busy ? 'در حال ذخیره…' : 'ذخیره تنظیمات فروشگاه'}</button></div>
    </Card>
  )
}

function InvoiceTab() {
  const { settings } = useApp()
  const { save, busy } = useSaveSettings()
  const [f, setF] = useState<any>({})
  useEffect(() => {
    setF({
      tax_rate: settings.tax_rate ?? '10', discount_limit: settings.discount_limit ?? '10', lock_minutes: settings.lock_minutes ?? '5',
      require_shift: settings.require_shift === '1', allow_negative_stock: settings.allow_negative_stock === '1',
      invoice_official_prefix: settings.invoice_official_prefix ?? 'OF-', invoice_unofficial_prefix: settings.invoice_unofficial_prefix ?? 'IN-',
      proforma_prefix: settings.proforma_prefix ?? 'PR-', return_prefix: settings.return_prefix ?? 'RT-',
      purchase_prefix: settings.purchase_prefix ?? 'PU-', purchase_return_prefix: settings.purchase_return_prefix ?? 'PRT-', transfer_prefix: settings.transfer_prefix ?? 'TR-',
      receipt_header: settings.receipt_header ?? '', receipt_footer: settings.receipt_footer ?? '',
    })
  }, [settings])
  const set = (k: string, v: any) => setF((x: any) => ({ ...x, [k]: v }))
  const submit = () => save(f)
  return (
    <Card title="فاکتور، مالیات و دسترسی صندوق">
      <div className="form-grid">
        <Field label="نرخ مالیات بر ارزش افزوده (٪)"><input className="input" type="number" min={0} max={100} dir="ltr" value={f.tax_rate ?? ''} onChange={(e) => set('tax_rate', e.target.value)} /></Field>
        <Field label="سقف تخفیف فروشنده (٪)" hint="بیش از این مقدار نیاز به تأیید مدیر دارد"><input className="input" type="number" min={0} max={100} dir="ltr" value={f.discount_limit ?? ''} onChange={(e) => set('discount_limit', e.target.value)} /></Field>
        <Field label="قفل خودکار صفحه بعد از بی‌کاری (دقیقه)"><input className="input" type="number" min={1} max={240} dir="ltr" value={f.lock_minutes ?? ''} onChange={(e) => set('lock_minutes', e.target.value)} /></Field>
        <Field label="پیشوند فاکتور رسمی"><input className="input" dir="ltr" value={f.invoice_official_prefix ?? ''} onChange={(e) => set('invoice_official_prefix', e.target.value)} /></Field>
        <Field label="پیشوند فاکتور غیررسمی"><input className="input" dir="ltr" value={f.invoice_unofficial_prefix ?? ''} onChange={(e) => set('invoice_unofficial_prefix', e.target.value)} /></Field>
        <Field label="پیشوند پیش‌فاکتور"><input className="input" dir="ltr" value={f.proforma_prefix ?? ''} onChange={(e) => set('proforma_prefix', e.target.value)} /></Field>
        <Field label="پیشوند برگشت از فروش"><input className="input" dir="ltr" value={f.return_prefix ?? ''} onChange={(e) => set('return_prefix', e.target.value)} /></Field>
        <Field label="پیشوند فاکتور خرید"><input className="input" dir="ltr" value={f.purchase_prefix ?? ''} onChange={(e) => set('purchase_prefix', e.target.value)} /></Field>
        <Field label="پیشوند برگشت به تأمین‌کننده"><input className="input" dir="ltr" value={f.purchase_return_prefix ?? ''} onChange={(e) => set('purchase_return_prefix', e.target.value)} /></Field>
        <Field label="پیشوند انتقال انبار"><input className="input" dir="ltr" value={f.transfer_prefix ?? ''} onChange={(e) => set('transfer_prefix', e.target.value)} /></Field>
        <div className="span-3"><Field label="سربرگ رسید حرارتی"><input className="input" value={f.receipt_header ?? ''} onChange={(e) => set('receipt_header', e.target.value)} /></Field></div>
        <div className="span-3"><Field label="پانویس رسید حرارتی"><input className="input" value={f.receipt_footer ?? ''} onChange={(e) => set('receipt_footer', e.target.value)} /></Field></div>
      </div>
      <div className="row" style={{ marginTop: 12, gap: 18 }}>
        <label className="checkbox"><input type="checkbox" checked={!!f.require_shift} onChange={(e) => set('require_shift', e.target.checked)} /> فروش فقط با شیفت باز صندوق</label>
        <label className="checkbox"><input type="checkbox" checked={!!f.allow_negative_stock} onChange={(e) => set('allow_negative_stock', e.target.checked)} /> اجازه فروش بیشتر از موجودی (موجودی منفی)</label>
      </div>
      <div className="row end" style={{ marginTop: 12 }}><button className="btn btn-primary" disabled={busy} onClick={submit}>{busy ? 'در حال ذخیره…' : 'ذخیره تنظیمات'}</button></div>
    </Card>
  )
}

function PrintersTab() {
  const { settings } = useApp()
  const { save, busy } = useSaveSettings()
  const [f, setF] = useState<any>({})
  useEffect(() => {
    setF({
      printer_thermal_mode: settings.printer_thermal_mode || 'none', printer_usb_path: settings.printer_usb_path || '/dev/usb/lp0',
      printer_lan_addr: settings.printer_lan_addr || '', printer_qr: settings.printer_qr !== '0',
    })
  }, [settings])
  const set = (k: string, v: any) => setF((x: any) => ({ ...x, [k]: v }))
  return (
    <Card title="چاپگر حرارتی ۸۰ میلی‌متری (رسید)">
      <div className="form-grid">
        <Field label="نوع اتصال چاپگر">
          <select className="select" value={f.printer_thermal_mode} onChange={(e) => set('printer_thermal_mode', e.target.value)}>
            <option value="none">بدون چاپگر حرارتی</option><option value="usb">USB (مستقیم)</option><option value="lan">شبکه (LAN)</option>
          </select>
        </Field>
        {f.printer_thermal_mode === 'usb' && <Field label="مسیر دستگاه چاپگر USB" hint="معمولاً /dev/usb/lp0"><input className="input" dir="ltr" value={f.printer_usb_path} onChange={(e) => set('printer_usb_path', e.target.value)} /></Field>}
        {f.printer_thermal_mode === 'lan' && <Field label="نشانی چاپگر شبکه" hint="مثلاً 192.168.1.50:9100"><input className="input" dir="ltr" value={f.printer_lan_addr} onChange={(e) => set('printer_lan_addr', e.target.value)} placeholder="192.168.1.50:9100" /></Field>}
        <div style={{ display: 'flex', alignItems: 'flex-end' }}>
          <label className="checkbox"><input type="checkbox" checked={!!f.printer_qr} onChange={(e) => set('printer_qr', e.target.checked)} /> چاپ کد QR فاکتور روی رسید (در حالت پرداخت‌شده/تأییدشده)</label>
        </div>
      </div>
      <div className="pill-note" style={{ marginTop: 12 }}>
        چاپگر حرارتی باید از دستورهای ESC/POS و کدپیج عربی/فارسی (Windows-1256) پشتیبانی کند. چاپ A4 و خروجی PDF از طریق پنجره چاپ سیستم انجام می‌شود (ذخیره به‌صورت PDF یا چاپگر شبکه PCL/PostScript).
      </div>
      <div className="row end" style={{ marginTop: 12 }}><button className="btn btn-primary" disabled={busy} onClick={() => save(f)}>{busy ? 'در حال ذخیره…' : 'ذخیره تنظیمات چاپگر'}</button></div>
    </Card>
  )
}

function UsersTab() {
  const { user } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [edit, setEdit] = useState<any>(null)
  const load = useCallback(async () => {
    setLoading(true)
    try { setRows(await api('/api/users')) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [])
  useEffect(() => { load() }, [load])
  return (
    <>
      <Card title={`کاربران (${rows.length})`} actions={<button className="btn btn-sm btn-primary" onClick={() => setEdit({})}>کاربر جدید</button>}>
        {loading ? <Spinner /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>نام کاربری</th><th>نام کامل</th><th>نقش</th><th>وضعیت</th><th /></tr></thead>
              <tbody>
                {rows.map((u) => (
                  <tr key={u.id} className={!u.active ? 'voided' : ''}>
                    <td className="mono" dir="ltr">{u.username}</td><td><b>{u.full_name}</b></td><td>{ROLE_LABELS[u.role] || u.role}</td>
                    <td>{u.active ? <span className="badge green">فعال</span> : <span className="badge">غیرفعال</span>}</td>
                    <td><button className="btn btn-sm" onClick={() => setEdit({ ...u, password: '' })}>ویرایش / تغییر رمز</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <div className="pill-note" style={{ marginBottom: 12 }}>رمز عبور همه کاربران حداقل ۶ کاراکتر است. مدیر می‌تواند رمز هر کاربر را بازنشانی کند.</div>
      {edit && (
        <Modal open title={edit.id ? 'ویرایش کاربر' : 'کاربر جدید'} onClose={() => setEdit(null)}
          footer={<>
            <button className="btn" onClick={() => setEdit(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                if (edit.id) {
                  const body: any = { full_name: edit.full_name, role: edit.role, active: edit.active !== false }
                  if (edit.password) body.password = edit.password
                  await api('/api/users/' + edit.id, { method: 'PUT', body })
                } else {
                  await api('/api/users', { method: 'POST', body: { username: edit.username, full_name: edit.full_name, password: edit.password, role: edit.role } })
                }
                setEdit(null); load(); toast('ذخیره شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ذخیره</button>
          </>}>
          <div className="stack">
            {!edit.id && <Field label="نام کاربری" required><input className="input" dir="ltr" autoFocus value={edit.username || ''} onChange={(e) => setEdit({ ...edit, username: e.target.value })} /></Field>}
            <Field label="نام کامل" required><input className="input" value={edit.full_name || ''} onChange={(e) => setEdit({ ...edit, full_name: e.target.value })} /></Field>
            <Field label="نقش" required>
              <select className="select" value={edit.role || 'cashier'} onChange={(e) => setEdit({ ...edit, role: e.target.value })}>
                {Object.entries(ROLE_LABELS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
              </select>
            </Field>
            <Field label={edit.id ? 'رمز عبور جدید (خالی = بدون تغییر)' : 'رمز عبور'} hint="حداقل ۶ کاراکتر" required={!edit.id}>
              <input className="input" type="password" autoComplete="new-password" value={edit.password || ''} onChange={(e) => setEdit({ ...edit, password: e.target.value })} />
            </Field>
            {edit.id && <label className="checkbox"><input type="checkbox" disabled={edit.id === user.id} checked={edit.active !== false} onChange={(e) => setEdit({ ...edit, active: e.target.checked })} /> حساب فعال است</label>}
          </div>
        </Modal>
      )}
    </>
  )
}

function BackupTab() {
  const toast = useToast()
  const [password, setPassword] = useState('')
  const [password2, setPassword2] = useState('')
  const [usb, setUsb] = useState<any[]>([])
  const [busy, setBusy] = useState(false)
  const [restoreFile, setRestoreFile] = useState<File | null>(null)
  const [restorePass, setRestorePass] = useState('')

  const loadUsb = useCallback(async () => { try { setUsb(await api('/api/system/usb')) } catch { /* ignore */ } }, [])
  useEffect(() => { loadUsb() }, [loadUsb])

  const checkPass = () => {
    if (password.length < 4) { toast('رمز پشتیبان باید حداقل ۴ کاراکتر باشد', 'err'); return false }
    if (password !== password2) { toast('تکرار رمز یکسان نیست', 'err'); return false }
    return true
  }
  const exportDownload = async () => {
    if (!checkPass()) return
    setBusy(true)
    try { await downloadFile('/api/backup/export', { password, usb: false }, 'HarmonyBill-backup.hbb'); toast('فایل پشتیبان دانلود شد', 'ok') }
    catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  const exportUSB = async () => {
    if (!checkPass()) return
    setBusy(true)
    try {
      const r = await api('/api/backup/export', { method: 'POST', body: { password, usb: true } })
      toast(`پشتیبان روی USB ذخیره شد: ${r.filename}`, 'ok'); loadUsb()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  const restoreFromUSB = async (d: any, f: string) => {
    const pass = window.prompt(`رمز فایل پشتیبان «${f}» را وارد کنید.\nتوجه: همه داده‌های فعلی با این فایل جایگزین می‌شوند.`)
    if (pass === null) return
    if (!window.confirm('مطمئنید؟ همه داده‌های فعلی جایگزین می‌شوند.')) return
    setBusy(true)
    try {
      await api('/api/backup/restore/file', { method: 'POST', body: { password: pass, path: d.path + '/' + f } })
      toast('بازیابی انجام شد. صفحه بارگذاری مجدد می‌شود…', 'ok')
      setTimeout(() => window.location.reload(), 900)
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  const restoreUpload = async () => {
    if (!restoreFile) { toast('فایل پشتیبان را انتخاب کنید', 'err'); return }
    if (!restorePass) { toast('رمز فایل پشتیبان را وارد کنید', 'err'); return }
    if (!window.confirm('مطمئنید؟ همه داده‌های فعلی با این فایل جایگزین می‌شوند.')) return
    setBusy(true)
    try {
      const buf = await restoreFile.arrayBuffer()
      const res = await fetch('/api/backup/restore/upload', {
        method: 'POST', headers: { Authorization: 'Bearer ' + getToken(), 'X-Backup-Password': restorePass, 'Content-Type': 'application/octet-stream' }, body: buf,
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(data.error || 'بازیابی ناموفق بود')
      toast('بازیابی انجام شد. صفحه بارگذاری مجدد می‌شود…', 'ok')
      setTimeout(() => window.location.reload(), 900)
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }

  return (
    <>
      <div className="grid-2">
        <Card title="تهیه پشتیبان رمزگذاری‌شده">
          <div className="stack">
            <Field label="رمز فایل پشتیبان" required><input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" /></Field>
            <Field label="تکرار رمز" required><input className="input" type="password" value={password2} onChange={(e) => setPassword2(e.target.value)} autoComplete="new-password" /></Field>
            <div className="pill-note">فایل پشتیبان با AES-256 رمزگذاری می‌شود. این رمز را فراموش نکنید؛ بدون آن بازیابی ممکن نیست.</div>
            <div className="row">
              <button className="btn" disabled={busy} onClick={exportUSB}>ذخیره مستقیم روی USB</button>
              <button className="btn btn-primary" disabled={busy} onClick={exportDownload}>دانلود فایل پشتیبان</button>
              <button className="btn btn-sm" onClick={loadUsb}>تازه‌سازی USB</button>
            </div>
          </div>
        </Card>
        <Card title="بازیابی از فایل">
          <div className="stack">
            <Field label="فایل پشتیبان (.hbb)" required><input type="file" accept=".hbb,application/octet-stream" onChange={(e) => setRestoreFile(e.target.files?.[0] || null)} /></Field>
            <Field label="رمز فایل پشتیبان" required><input className="input" type="password" value={restorePass} onChange={(e) => setRestorePass(e.target.value)} /></Field>
            <div className="danger-note">بازیابی همه داده‌های فعلی را با فایل پشتیبان جایگزین می‌کند. قبل از بازیابی، یک پشتیبان جدید بگیرید.</div>
            <div className="row end"><button className="btn btn-danger" disabled={busy || !restoreFile} onClick={restoreUpload}>بازیابی داده‌ها</button></div>
          </div>
        </Card>
      </div>
      <Card title="حافظه‌های USB متصل">
        {usb.length === 0 ? <Empty text="حافظه USB متصلی پیدا نشد. برای پشتیبان‌گیری، USB را وصل کنید و دکمه تازه‌سازی را بزنید." /> : usb.map((d) => (
          <div key={d.path} style={{ marginBottom: 10 }}>
            <div className="row between"><b>{d.name}</b><span className="muted ltr">{d.path}</span></div>
            {(!d.files || d.files.length === 0) ? <div className="muted">فایل پشتیبانی روی این حافظه نیست.</div> : (
              <div className="file-list" style={{ marginTop: 6 }}>
                {d.files.map((f: string) => (
                  <div key={f} className="file-item"><span className="ltr">{f}</span><button className="btn btn-sm" disabled={busy} onClick={() => restoreFromUSB(d, f)}>بازیابی از این فایل</button></div>
                ))}
              </div>
            )}
          </div>
        ))}
      </Card>
    </>
  )
}

function LicenseTab() {
  const { license, reloadLicense } = useApp()
  const toast = useToast()
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const activate = async () => {
    if (!key.trim()) { toast('کد نصب را وارد کنید', 'err'); return }
    setBusy(true)
    try {
      await api('/api/license/activate', { method: 'POST', body: { key: key.trim() } })
      setKey(''); await reloadLicense(); toast('کد نصب فعال شد', 'ok')
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  const removeKey = async () => {
    if (!window.confirm('کد نصب فعلی حذف و برنامه به پلن رایگان برگردد؟')) return
    try { await api('/api/license', { method: 'DELETE' }); await reloadLicense(); toast('کد نصب حذف شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
  }
  if (!license) return <Spinner />
  return (
    <>
      <Card title="وضعیت پلن">
        <div className="stats-grid">
          <div className="stat green"><div className="stat-label">پلن فعلی</div><div className="stat-value">{license.plan_label}</div>{license.name && <div className="stat-sub">{license.name}</div>}</div>
          <div className="stat"><div className="stat-label">اعتبار</div><div className="stat-value" style={{ fontSize: 17 }}>{license.exp ? `تا ${license.exp}` : license.plan === 'free' ? 'نامحدود (رایگان)' : 'دائمی'}</div></div>
          <div className="stat"><div className="stat-label">فاکتور فروش این ماه</div><div className="stat-value">{fmt(license.used)}{license.plan === 'free' ? ` / ${fmt(license.limit)}` : ''}</div>{license.plan === 'free' && <div className="stat-sub">باقی‌مانده: {fmt(license.remaining)}</div>}</div>
          <div className="stat"><div className="stat-label">وضعیت</div><div className="stat-value" style={{ fontSize: 17, color: license.read_only ? 'var(--danger)' : 'var(--primary-dark)' }}>{license.read_only ? 'فقط‌خواندنی' : 'فعال'}</div></div>
        </div>
        {license.reason && <div className="warn-note" style={{ marginTop: 12 }}>{license.reason}</div>}
        {license.plan === 'free' && <div className="pill-note" style={{ marginTop: 12 }}>پلن رایگان: حداکثر ۵۰ فاکتور فروش در هر ماه شمسی، بدون ماژول حقوق و نمودارها. با رسیدن به سقف، برنامه تا اول ماه بعد فقط‌خواندنی می‌شود. پلن پولی همه امکانات را بدون سقف فعال می‌کند.</div>}
      </Card>
      <div className="grid-2">
        <Card title="کد دستگاه">
          <p className="muted" style={{ marginBottom: 8 }}>این کد را برای سازنده برنامه بفرستید تا کد نصب مخصوص همین دستگاه را دریافت کنید. کد به سخت‌افزار این دستگاه گره می‌خورد و بدون اینترنت بررسی می‌شود.</p>
          <div className="code-box"><span>{license.device_code}</span></div>
          <div className="row" style={{ marginTop: 8 }}>
            <button className="btn btn-sm" onClick={async () => { try { await navigator.clipboard.writeText(license.device_code); toast('کد دستگاه کپی شد', 'ok') } catch { toast('کپی ناموفق بود؛ کد را دستی انتخاب کنید', 'err') } }}>کپی کد دستگاه</button>
          </div>
        </Card>
        <Card title="وارد کردن کد نصب">
          <Field label="کد نصب (با HB1. شروع می‌شود)" required>
            <textarea className="textarea" dir="ltr" style={{ fontFamily: 'monospace', fontSize: 12, minHeight: 110 }} value={key} onChange={(e) => setKey(e.target.value)} placeholder="HB1.…" />
          </Field>
          <div className="row" style={{ marginTop: 10 }}>
            <button className="btn btn-primary" disabled={busy || !key.trim()} onClick={activate}>{busy ? 'در حال بررسی…' : 'فعال‌سازی کد نصب'}</button>
            {license.plan !== 'free' && <button className="btn btn-ghost btn-sm" onClick={removeKey}>حذف کد نصب فعلی</button>}
          </div>
        </Card>
      </div>
    </>
  )
}

function SystemTab() {
  const toast = useToast()
  const [info, setInfo] = useState<any>(null)
  useEffect(() => { api('/api/system/info').then(setInfo).catch(() => {}) }, [])
  const power = async (action: 'shutdown' | 'reboot') => {
    if (!window.confirm(action === 'shutdown' ? 'دستگاه خاموش شود؟' : 'دستگاه راه‌اندازی مجدد شود؟')) return
    try { await api('/api/system/' + action, { method: 'POST' }); toast('دستور صادر شد…', 'ok') } catch (e: any) { toast(e.message, 'err') }
  }
  return (
    <div className="grid-2">
      <Card title="اطلاعات سیستم">
        {!info ? <Spinner /> : (
          <dl className="kv">
            <dt>نسخه برنامه</dt><dd className="ltr">{info.version}</dd>
            <dt>نام دستگاه</dt><dd className="ltr">{info.hostname}</dd>
            <dt>سیستم‌عامل</dt><dd className="ltr">{info.os} / {info.arch}</dd>
            <dt>مسیر داده‌ها</dt><dd className="ltr">{info.data_dir}</dd>
            <dt>تاریخ امروز</dt><dd>{info.today}</dd>
            <dt>کد دستگاه</dt><dd className="ltr" style={{ fontSize: 12 }}>{info.device_code}</dd>
          </dl>
        )}
      </Card>
      <Card title="خاموش کردن و راه‌اندازی مجدد">
        <p className="muted" style={{ marginBottom: 10 }}>این دکمه‌ها فقط برای مدیر نمایش داده می‌شوند و برای خاموش کردن ایمن دستگاه (بدون آسیب به داده‌ها) هستند.</p>
        <div className="row">
          <button className="btn" onClick={() => power('reboot')}>راه‌اندازی مجدد دستگاه</button>
          <button className="btn btn-danger" onClick={() => power('shutdown')}>خاموش کردن دستگاه</button>
        </div>
        <div className="divider" />
        <div className="pill-note">به‌روزرسانی برنامه: ISO نسخه جدید را روی USB بنویسید، از آن بوت کنید و گزینه «به‌روزرسانی بدون پاک شدن داده» را انتخاب کنید. داده‌های شما در پارتیشن جدا نگهداری می‌شود.</div>
      </Card>
      <Card title="درباره برنامه و توسعه‌دهنده">
        <dl className="kv">
          <dt>نام برنامه</dt><dd>HarmonyBill — نرم‌افزار حساب‌داری و فروش هماهنگ</dd>
          <dt>توسعه‌دهنده</dt><dd>تیم RahvanDev — <span className="ltr">rahvandev.ir</span></dd>
          <dt>تماس</dt><dd className="ltr">09023363676</dd>
          <dt>مخزن کد</dt><dd className="ltr" style={{ fontSize: 12 }}>github.com/intelp917-crypto/HarmonyBill</dd>
          <dt>تغییر زبان</dt><dd>در کیوسک با <span className="ltr">Shift+Alt</span> یا دکمه گوشه پایین صفحه</dd>
        </dl>
      </Card>
    </div>
  )
}
