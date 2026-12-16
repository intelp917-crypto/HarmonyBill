import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, DOC_LABELS } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, fmt, money, qty, useToast } from '../ui'
import { addDaysJ, todayJ } from '../jalali'
import { invoicePrintHTML, printHTML, receiptTextHTML } from '../print'

type Item = { product_id: number; name: string; unit: string; qty: number; unit_price: number; discount: number; serials?: string }

export default function Sales() {
  const { settings, user, readOnly } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [f, setF] = useState({ from: '', to: '', doc_type: '', status: '', q: '' })
  const [detail, setDetail] = useState<any>(null)
  const [formDoc, setFormDoc] = useState<'invoice' | 'proforma' | 'return' | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const p = new URLSearchParams()
      if (f.from) p.set('from', f.from)
      if (f.to) p.set('to', f.to)
      if (f.doc_type) p.set('doc_type', f.doc_type)
      if (f.status) p.set('status', f.status)
      if (f.q) p.set('q', f.q)
      setRows(await api('/api/sales?' + p.toString()))
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [f])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const openDetail = async (id: number) => {
    try { setDetail(await api('/api/sales/' + id)) } catch (e: any) { toast(e.message, 'err') }
  }

  const voidSale = async () => {
    if (!detail) return
    const reason = window.prompt('دلیل ابطال را وارد کنید:')
    if (reason === null) return
    try {
      const r = await api(`/api/sales/${detail.id}/void`, { method: 'POST', body: { reason } })
      setDetail(r); toast('سند ابطال شد', 'ok'); load()
    } catch (e: any) { toast(e.message, 'err') }
  }

  const printThermal = async (id: number) => {
    try { await api('/api/print/thermal', { method: 'POST', body: { sale_id: id } }); toast('رسید به چاپگر ارسال شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
  }

  const totals = useMemo(() => {
    let s = 0, t = 0, c = 0
    rows.filter((r) => r.status !== 'voided' && r.doc_type !== 'proforma').forEach((r) => {
      if (r.doc_type === 'return') { s -= r.total; t -= r.tax; c -= r.credit } else { s += r.total; t += r.tax; c += r.credit }
    })
    return { s, t, c }
  }, [rows])

  return (
    <Page title="فروش" subtitle="فاکتور فروش، پیش‌فاکتور و برگشت از فروش"
      actions={<>
        <button className="btn" disabled={readOnly} onClick={() => setFormDoc('proforma')}>پیش‌فاکتور جدید</button>
        <button className="btn" disabled={readOnly} onClick={() => setFormDoc('return')}>برگشت از فروش</button>
        <button className="btn btn-primary" disabled={readOnly} onClick={() => setFormDoc('invoice')}>فاکتور فروش جدید</button>
      </>}>
      <Card>
        <div className="form-grid" style={{ gridTemplateColumns: 'repeat(6, minmax(0,1fr))' }}>
          <Field label="از تاریخ"><DateInput value={f.from} onChange={(v) => setF({ ...f, from: v })} placeholder="همه" /></Field>
          <Field label="تا تاریخ"><DateInput value={f.to} onChange={(v) => setF({ ...f, to: v })} placeholder="همه" /></Field>
          <Field label="نوع سند">
            <select className="select" value={f.doc_type} onChange={(e) => setF({ ...f, doc_type: e.target.value })}>
              <option value="">همه</option><option value="invoice">فاکتور فروش</option><option value="proforma">پیش‌فاکتور</option><option value="return">برگشت از فروش</option>
            </select>
          </Field>
          <Field label="وضعیت">
            <select className="select" value={f.status} onChange={(e) => setF({ ...f, status: e.target.value })}>
              <option value="">همه</option><option value="confirmed">تأییدشده</option><option value="voided">ابطال‌شده</option>
            </select>
          </Field>
          <Field label="جست‌وجو"><input className="input" placeholder="شماره، مشتری، توضیح…" value={f.q} onChange={(e) => setF({ ...f, q: e.target.value })} /></Field>
          <div style={{ display: 'flex', alignItems: 'flex-end' }}><button className="btn" style={{ width: '100%' }} onClick={load}>به‌روزرسانی</button></div>
        </div>
      </Card>
      <Card title={`اسناد فروش (${rows.length})`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="سندی پیدا نشد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>نوع</th><th>تاریخ</th><th>مشتری</th><th className="num">مبلغ کل</th><th className="num">نقد/کارت</th><th className="num">نسیه</th><th>وضعیت</th></tr></thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.id} className={'row-click' + (r.status === 'voided' ? ' voided' : '')} onClick={() => openDetail(r.id)}>
                    <td className="mono" dir="ltr">{r.number}</td>
                    <td>{DOC_LABELS[r.doc_type]} <span className="muted">({r.series === 'official' ? 'رسمی' : 'غیررسمی'})</span></td>
                    <td className="mono">{r.date}</td>
                    <td>{r.customer_name || 'متفرقه'}</td>
                    <td className="num">{money(r.total)}</td>
                    <td className="num">{money(r.paid_cash + r.paid_card)}</td>
                    <td className="num">{money(r.credit)}</td>
                    <td>{r.status === 'voided' ? <span className="badge red">ابطال‌شده</span> : r.status === 'proforma' ? <span className="badge amber">پیش‌فاکتور</span> : <span className="badge green">تأییدشده</span>}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot><tr><td colSpan={4}>جمع اسناد تأییدشده (بدون پیش‌فاکتور)</td><td className="num">{money(totals.s)}</td><td /><td className="num">{money(totals.c)}</td><td /></tr></tfoot>
            </table>
          </div>
        )}
      </Card>

      {formDoc && <SaleForm docType={formDoc} onClose={() => setFormDoc(null)} onDone={(sale) => { setFormDoc(null); load(); setDetail(sale) }} />}

      {detail && (
        <Modal open title={`${DOC_LABELS[detail.doc_type]} ${detail.number}`} onClose={() => setDetail(null)} wide
          footer={<>
            <button className="btn" onClick={() => setDetail(null)}>بستن</button>
            {detail.doc_type !== 'proforma' && settings.printer_thermal_mode && settings.printer_thermal_mode !== 'none' && detail.status === 'confirmed' && (
              <button className="btn" onClick={() => printThermal(detail.id)}>چاپ رسید حرارتی</button>
            )}
            <button className="btn" onClick={() => printHTML('رسید ' + detail.number, receiptTextHTML(detail, settings))}>چاپ / PDF رسید</button>
            <button className="btn" onClick={() => invoicePrintHTML(detail, settings)}>چاپ A4 / PDF</button>
            {(user.role === 'admin' || user.role === 'cashier') && detail.status !== 'voided' && (
              <button className="btn btn-danger" onClick={voidSale}>ابطال سند</button>
            )}
          </>}>
          <SaleDetailView sale={detail} />
        </Modal>
      )}
    </Page>
  )
}

export function SaleDetailView({ sale }: { sale: any }) {
  return (
    <div>
      <div className="form-grid" style={{ marginBottom: 12 }}>
        <div><span className="muted">تاریخ: </span><b className="mono">{sale.date}</b></div>
        <div><span className="muted">مشتری: </span><b>{sale.customer_name || 'متفرقه'}</b></div>
        <div><span className="muted">انبار: </span><b>{sale.warehouse_name}</b></div>
      </div>
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>#</th><th>شرح</th><th className="num">تعداد</th><th className="num">قیمت واحد</th><th className="num">تخفیف</th><th className="num">مبلغ</th></tr></thead>
          <tbody>
            {(sale.items || []).map((it: any, i: number) => (
              <tr key={it.id}><td>{i + 1}</td><td>{it.description}</td><td className="num">{qty(it.qty)}</td><td className="num">{money(it.unit_price)}</td><td className="num">{money(it.discount)}</td><td className="num">{money(it.total)}</td></tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="totals-panel" style={{ marginTop: 12 }}>
        <div className="summary-line"><span>جمع اقلام</span><span>{money(sale.subtotal)}</span></div>
        {sale.discount > 0 && <div className="summary-line"><span>تخفیف</span><span>{money(sale.discount)}</span></div>}
        {sale.tax > 0 && <div className="summary-line"><span>مالیات ({fmt(sale.tax_rate)}٪)</span><span>{money(sale.tax)}</span></div>}
        <div className="summary-line total"><span>مبلغ کل</span><span>{money(sale.total)} تومان</span></div>
        {sale.doc_type !== 'proforma' && <>
          <div className="summary-line"><span>پرداخت نقدی</span><span>{money(sale.paid_cash)}</span></div>
          <div className="summary-line"><span>پرداخت کارتی</span><span>{money(sale.paid_card)}</span></div>
          <div className="summary-line"><span>{sale.doc_type === 'return' ? 'بستانکار مشتری' : 'نسیه'}</span><span>{money(sale.credit)}</span></div>
        </>}
      </div>
      {sale.installments && sale.installments.length > 0 && (
        <>
          <h3 style={{ marginTop: 14 }}>اقساط</h3>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>سررسید</th><th className="num">مبلغ</th><th className="num">پرداخت‌شده</th><th>وضعیت</th></tr></thead>
              <tbody>
                {sale.installments.map((x: any) => (
                  <tr key={x.id}><td className="mono">{x.due_date}</td><td className="num">{money(x.amount)}</td><td className="num">{money(x.paid_amount)}</td><td>{x.status === 'paid' ? <span className="badge green">تسویه</span> : x.status === 'partial' ? <span className="badge amber">ناقص</span> : <span className="badge">در انتظار</span>}</td></tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {sale.note && <div className="pill-note" style={{ marginTop: 10 }}>توضیحات: {sale.note}</div>}
      {sale.status === 'voided' && <div className="danger-note" style={{ marginTop: 10 }}>این سند ابطال شده است.</div>}
    </div>
  )
}

export function SaleForm({ docType, onClose, onDone }: { docType: 'invoice' | 'proforma' | 'return'; onClose: () => void; onDone: (sale: any) => void }) {
  const { settings, user } = useApp()
  const toast = useToast()
  const [customers, setCustomers] = useState<any[]>([])
  const [warehouses, setWarehouses] = useState<any[]>([])
  const [products, setProducts] = useState<any[]>([])
  const [pq, setPq] = useState('')
  const [items, setItems] = useState<Item[]>([])
  const [customerId, setCustomerId] = useState(0)
  const [warehouseId, setWarehouseId] = useState(0)
  const [date, setDate] = useState(todayJ())
  const [series, setSeries] = useState('official')
  const [discount, setDiscount] = useState('')
  const [taxRate, setTaxRate] = useState(String(settings.tax_rate ?? 10))
  const [paidCash, setPaidCash] = useState('')
  const [paidCard, setPaidCard] = useState('')
  const [note, setNote] = useState('')
  const [useInst, setUseInst] = useState(false)
  const [instCount, setInstCount] = useState('2')
  const [instFirst, setInstFirst] = useState(addDaysJ(todayJ(), 30))
  const [needManager, setNeedManager] = useState(false)
  const [mu, setMu] = useState('')
  const [mp, setMp] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    Promise.all([api('/api/customers'), api('/api/warehouses')]).then(([c, w]) => {
      setCustomers(c); setWarehouses(w)
      const d = w.find((x: any) => x.is_default) || w[0]
      if (d) setWarehouseId(d.id)
    }).catch(() => {})
  }, [])
  useEffect(() => {
    const t = setTimeout(() => { api('/api/products?limit=40' + (pq ? '&q=' + encodeURIComponent(pq) : '')).then(setProducts).catch(() => {}) }, 200)
    return () => clearTimeout(t)
  }, [pq])

  const addProduct = (p: any) => {
    if (items.find((x) => x.product_id === p.id)) { toast('این کالا قبلاً اضافه شده است', 'info'); return }
    setItems([...items, { product_id: p.id, name: p.name, unit: p.unit, qty: 1, unit_price: p.price_retail, discount: 0 }])
  }
  const upd = (i: number, k: keyof Item, v: any) => setItems(items.map((it, idx) => idx === i ? { ...it, [k]: v } : it))
  const remove = (i: number) => setItems(items.filter((_, idx) => idx !== i))

  const totals = useMemo(() => {
    let gross = 0, ld = 0
    for (const it of items) { const g = it.qty * it.unit_price; gross += g; ld += Math.min(it.discount || 0, g) }
    const subtotal = gross - ld
    const invDisc = Math.min(Number(discount) || 0, subtotal)
    const taxable = subtotal - invDisc
    const tr = Number(taxRate) || 0
    const tax = docType === 'proforma' ? 0 : taxable * tr / 100
    const total = taxable + tax
    const paid = docType === 'proforma' ? 0 : (Number(paidCash) || 0) + (Number(paidCard) || 0)
    return { subtotal, invDisc, tax, total, paid, credit: Math.max(0, round(total - paid)) }
  }, [items, discount, taxRate, paidCash, paidCard, docType])

  const submit = async () => {
    setErr('')
    if (items.length === 0) { setErr('حداقل یک قلم اضافه کنید'); return }
    if (docType === 'return' && !customerId && false) { /* optional */ }
    setBusy(true)
    try {
      let installments: any[] = []
      if (docType === 'invoice' && useInst && totals.credit > 0) {
        const n = Math.max(1, Math.min(36, Number(instCount) || 1))
        const base = Math.floor(totals.credit / n)
        let rem = totals.credit, due = instFirst
        for (let i = 0; i < n; i++) {
          const amount = i === n - 1 ? rem : base
          rem -= amount
          installments.push({ due_date: due, amount })
          due = addDaysJ(due, 30)
        }
      }
      const sale = await api('/api/sales', {
        method: 'POST', body: {
          doc_type: docType, series, date, customer_id: customerId, warehouse_id: warehouseId,
          items: items.map((it) => ({ product_id: it.product_id, qty: it.qty, unit_price: it.unit_price, discount: it.discount || 0, serials: it.serials ? it.serials.split(/[,،\n]/).map((s) => s.trim()).filter(Boolean) : [] })),
          discount: Number(discount) || 0, tax_rate: Number(taxRate) || 0,
          paid_cash: Number(paidCash) || 0, paid_card: Number(paidCard) || 0, note, installments,
          manager_username: mu, manager_password: mp,
        },
      })
      toast(`سند ${sale.number} ثبت شد`, 'ok')
      onDone(sale)
    } catch (e: any) {
      if (e.code === 'MANAGER_APPROVAL') { setNeedManager(true); setErr(e.message) }
      else setErr(e.message)
    } finally { setBusy(false) }
  }

  const title = docType === 'proforma' ? 'پیش‌فاکتور جدید' : docType === 'return' ? 'برگشت از فروش جدید' : 'فاکتور فروش جدید'
  return (
    <Modal open title={title} onClose={onClose} wide
      footer={<>
        <button className="btn" onClick={onClose}>انصراف</button>
        <button className="btn btn-primary btn-lg" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت سند'}</button>
      </>}>
      {err && <div className="auth-error">{err}</div>}
      <div className="form-grid">
        <Field label="تاریخ" required><DateInput value={date} onChange={setDate} /></Field>
        <Field label="مشتری">
          <select className="select" value={customerId} onChange={(e) => setCustomerId(Number(e.target.value))}>
            <option value={0}>متفرقه</option>
            {customers.map((c) => <option key={c.id} value={c.id}>{c.name}{c.balance > 0 ? ` (بدهی ${money(c.balance)})` : ''}</option>)}
          </select>
        </Field>
        <Field label="انبار">
          <select className="select" value={warehouseId} onChange={(e) => setWarehouseId(Number(e.target.value))}>
            {warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
          </select>
        </Field>
        {docType !== 'proforma' && (
          <Field label="سری فاکتور">
            <select className="select" value={series} onChange={(e) => setSeries(e.target.value)}>
              <option value="official">رسمی</option><option value="unofficial">غیررسمی</option>
            </select>
          </Field>
        )}
        <Field label="جست‌وجوی کالا">
          <input className="input" placeholder="نام یا بارکد کالا…" value={pq} onChange={(e) => setPq(e.target.value)} />
        </Field>
        <div style={{ display: 'flex', alignItems: 'flex-end' }}>
          <select className="select" value="" onChange={(e) => { const p = products.find((x) => String(x.id) === e.target.value); if (p) addProduct(p); e.target.value = '' }}>
            <option value="">افزودن از نتایج…</option>
            {products.map((p) => <option key={p.id} value={p.id}>{p.name} — {money(p.price_retail)}</option>)}
          </select>
        </div>
      </div>
      <div style={{ height: 10 }} />
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>کالا / خدمت</th><th className="num">تعداد</th><th className="num">قیمت واحد</th><th className="num">تخفیف ردیف</th><th className="num">مبلغ</th><th /></tr></thead>
          <tbody>
            {items.length === 0 && <tr><td colSpan={6}><div className="empty">قلمی اضافه نشده است. از کادر بالا کالا انتخاب کنید.</div></td></tr>}
            {items.map((it, i) => (
              <tr key={it.product_id}>
                <td>{it.name} <span className="muted">({it.unit})</span></td>
                <td className="num"><input className="qty-input" type="number" min={0} step="any" value={it.qty} onChange={(e) => upd(i, 'qty', Number(e.target.value) || 0)} dir="ltr" /></td>
                <td className="num"><input className="price-input" type="number" min={0} value={it.unit_price} onChange={(e) => upd(i, 'unit_price', Number(e.target.value) || 0)} dir="ltr" /></td>
                <td className="num"><input className="price-input" style={{ width: 80 }} type="number" min={0} value={it.discount} onChange={(e) => upd(i, 'discount', Number(e.target.value) || 0)} dir="ltr" /></td>
                <td className="num">{money(it.qty * it.unit_price - Math.min(it.discount || 0, it.qty * it.unit_price))}</td>
                <td><button className="btn-icon" onClick={() => remove(i)}>×</button></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="grid-2" style={{ marginTop: 12 }}>
        <div className="form-grid two">
          <Field label="تخفیف کل فاکتور"><input className="input" type="number" min={0} value={discount} onChange={(e) => setDiscount(e.target.value)} dir="ltr" /></Field>
          <Field label="نرخ مالیات (٪)"><input className="input" type="number" min={0} max={100} value={taxRate} onChange={(e) => setTaxRate(e.target.value)} dir="ltr" /></Field>
          {docType !== 'proforma' && <>
            <Field label="پرداخت نقدی"><input className="input" type="number" min={0} value={paidCash} onChange={(e) => setPaidCash(e.target.value)} dir="ltr" /></Field>
            <Field label="پرداخت کارتی"><input className="input" type="number" min={0} value={paidCard} onChange={(e) => setPaidCard(e.target.value)} dir="ltr" /></Field>
          </>}
          <div className="span-2">
            <Field label="توضیحات"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} /></Field>
          </div>
          {needManager && (
            <>
              <Field label="نام کاربری مدیر" required><input className="input" value={mu} onChange={(e) => setMu(e.target.value)} dir="ltr" /></Field>
              <Field label="رمز عبور مدیر" required><input className="input" type="password" value={mp} onChange={(e) => setMp(e.target.value)} /></Field>
            </>
          )}
        </div>
        <div>
          <div className="summary-line"><span>جمع اقلام</span><span>{money(totals.subtotal)}</span></div>
          <div className="summary-line"><span>تخفیف کل</span><span>{money(totals.invDisc)}</span></div>
          <div className="summary-line"><span>مالیات</span><span>{money(totals.tax)}</span></div>
          <div className="summary-line total"><span>مبلغ کل</span><span>{money(totals.total)} تومان</span></div>
          {docType !== 'proforma' && <>
            <div className="summary-line"><span>پرداختی</span><span>{money(totals.paid)}</span></div>
            <div className="summary-line"><span>{docType === 'return' ? 'بستانکار مشتری' : 'نسیه'}</span><b>{money(totals.credit)}</b></div>
          </>}
          {docType === 'invoice' && totals.credit > 0 && (
            <div className="stack" style={{ marginTop: 8 }}>
              <label className="checkbox"><input type="checkbox" checked={useInst} onChange={(e) => setUseInst(e.target.checked)} /> تقسیم نسیه به اقساط</label>
              {useInst && (
                <div className="form-grid two">
                  <Field label="تعداد اقساط"><input className="input" type="number" min={1} max={36} value={instCount} onChange={(e) => setInstCount(e.target.value)} dir="ltr" /></Field>
                  <Field label="سررسید اولین قسط"><DateInput value={instFirst} onChange={setInstFirst} /></Field>
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </Modal>
  )
}

function round(n: number) { return Math.round(n * 100) / 100 }
