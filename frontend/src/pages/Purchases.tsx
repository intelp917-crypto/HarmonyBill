import { useCallback, useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, fmt, money, qty, useToast } from '../ui'
import { todayJ } from '../jalali'
import { printHTML, shopHeader } from '../print'

type Item = { product_id: number; name: string; unit: string; qty: number; unit_price: number; serials: string }

export default function Purchases() {
  const { settings, readOnly } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [f, setF] = useState({ from: '', to: '', doc_type: '', status: '', q: '' })
  const [detail, setDetail] = useState<any>(null)
  const [formDoc, setFormDoc] = useState<'purchase' | 'return' | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const p = new URLSearchParams()
      Object.entries(f).forEach(([k, v]) => { if (v) p.set(k, v) })
      setRows(await api('/api/purchases?' + p.toString()))
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [f])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const openDetail = async (id: number) => {
    try { setDetail(await api('/api/purchases/' + id)) } catch (e: any) { toast(e.message, 'err') }
  }
  const voidDoc = async () => {
    if (!detail) return
    const reason = window.prompt('دلیل ابطال را وارد کنید:')
    if (reason === null) return
    try {
      const r = await api(`/api/purchases/${detail.id}/void`, { method: 'POST', body: { reason } })
      setDetail(r); toast('سند خرید ابطال شد', 'ok'); load()
    } catch (e: any) { toast(e.message, 'err') }
  }
  const printPurchase = (p: any) => {
    const title = p.doc_type === 'return' ? 'برگشت به تأمین‌کننده' : 'فاکتور خرید'
    const rowsHtml = (p.items || []).map((it: any, i: number) => `<tr><td>${i + 1}</td><td>${it.description}</td><td class="num">${qty(it.qty)}</td><td class="num">${money(it.unit_price)}</td><td class="num">${money(it.total)}</td></tr>`).join('')
    const html = `${shopHeader(settings, title, 'شماره: ' + p.number)}
      <div class="meta"><div><b>تاریخ:</b> ${p.date}</div><div><b>تأمین‌کننده:</b> ${p.supplier_name || '-'}</div><div><b>انبار:</b> ${p.warehouse_name}</div></div>
      <table><thead><tr><th style="width:32px">#</th><th>شرح کالا</th><th class="num">تعداد</th><th class="num">قیمت واحد</th><th class="num">مبلغ</th></tr></thead><tbody>${rowsHtml}</tbody></table>
      <table class="totals"><tr><td>جمع اقلام</td><td class="num">${money(p.subtotal)}</td></tr>${p.discount ? `<tr><td>تخفیف</td><td class="num">${money(p.discount)}</td></tr>` : ''}${p.tax ? `<tr><td>مالیات (${fmt(p.tax_rate)}٪)</td><td class="num">${money(p.tax)}</td></tr>` : ''}<tr class="grand"><td>مبلغ کل</td><td class="num">${money(p.total)} تومان</td></tr><tr><td>نقدی</td><td class="num">${money(p.paid_cash)}</td></tr><tr><td>کارتی</td><td class="num">${money(p.paid_card)}</td></tr><tr><td>نسیه</td><td class="num">${money(p.credit)}</td></tr></table>
      <div class="footer"><div class="sign">مهر و امضای فروشنده</div><div class="sign">امضای خریدار</div></div>`
    printHTML(title + ' ' + p.number, html)
  }

  const totals = useMemo(() => {
    let s = 0, c = 0
    rows.filter((r) => r.status !== 'voided').forEach((r) => { if (r.doc_type === 'return') { s -= r.total; c -= r.credit } else { s += r.total; c += r.credit } })
    return { s, c }
  }, [rows])

  return (
    <Page title="خرید" subtitle="فاکتور خرید، تأمین‌کنندگان و برگشت به تأمین‌کننده"
      actions={<>
        <button className="btn" disabled={readOnly} onClick={() => setFormDoc('return')}>برگشت به تأمین‌کننده</button>
        <button className="btn btn-primary" disabled={readOnly} onClick={() => setFormDoc('purchase')}>فاکتور خرید جدید</button>
      </>}>
      <Card>
        <div className="form-grid" style={{ gridTemplateColumns: 'repeat(6, minmax(0,1fr))' }}>
          <Field label="از تاریخ"><DateInput value={f.from} onChange={(v) => setF({ ...f, from: v })} placeholder="همه" /></Field>
          <Field label="تا تاریخ"><DateInput value={f.to} onChange={(v) => setF({ ...f, to: v })} placeholder="همه" /></Field>
          <Field label="نوع سند">
            <select className="select" value={f.doc_type} onChange={(e) => setF({ ...f, doc_type: e.target.value })}>
              <option value="">همه</option><option value="purchase">خرید</option><option value="return">برگشت به تأمین‌کننده</option>
            </select>
          </Field>
          <Field label="وضعیت">
            <select className="select" value={f.status} onChange={(e) => setF({ ...f, status: e.target.value })}>
              <option value="">همه</option><option value="confirmed">تأییدشده</option><option value="voided">ابطال‌شده</option>
            </select>
          </Field>
          <Field label="جست‌وجو"><input className="input" placeholder="شماره، تأمین‌کننده…" value={f.q} onChange={(e) => setF({ ...f, q: e.target.value })} /></Field>
          <div style={{ display: 'flex', alignItems: 'flex-end' }}><button className="btn" style={{ width: '100%' }} onClick={load}>به‌روزرسانی</button></div>
        </div>
      </Card>
      <Card title={`اسناد خرید (${rows.length})`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="سندی پیدا نشد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>نوع</th><th>تاریخ</th><th>تأمین‌کننده</th><th className="num">مبلغ کل</th><th className="num">پرداختی</th><th className="num">نسیه</th><th>وضعیت</th></tr></thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.id} className={'row-click' + (r.status === 'voided' ? ' voided' : '')} onClick={() => openDetail(r.id)}>
                    <td className="mono" dir="ltr">{r.number}</td>
                    <td>{r.doc_type === 'return' ? 'برگشت به تأمین‌کننده' : 'فاکتور خرید'}</td>
                    <td className="mono">{r.date}</td>
                    <td>{r.supplier_name || '—'}</td>
                    <td className="num">{money(r.total)}</td>
                    <td className="num">{money(r.paid_cash + r.paid_card)}</td>
                    <td className="num">{money(r.credit)}</td>
                    <td>{r.status === 'voided' ? <span className="badge red">ابطال‌شده</span> : <span className="badge green">تأییدشده</span>}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot><tr><td colSpan={4}>جمع اسناد تأییدشده</td><td className="num">{money(totals.s)}</td><td /><td className="num">{money(totals.c)}</td><td /></tr></tfoot>
            </table>
          </div>
        )}
      </Card>

      {formDoc && <PurchaseForm docType={formDoc} onClose={() => setFormDoc(null)} onDone={(p) => { setFormDoc(null); load(); setDetail(p) }} />}

      {detail && (
        <Modal open title={`${detail.doc_type === 'return' ? 'برگشت به تأمین‌کننده' : 'فاکتور خرید'} ${detail.number}`} onClose={() => setDetail(null)} wide
          footer={<>
            <button className="btn" onClick={() => setDetail(null)}>بستن</button>
            <button className="btn" onClick={() => printPurchase(detail)}>چاپ A4 / PDF</button>
            {detail.status !== 'voided' && <button className="btn btn-danger" onClick={voidDoc}>ابطال سند</button>}
          </>}>
          <div className="form-grid" style={{ marginBottom: 12 }}>
            <div><span className="muted">تاریخ: </span><b className="mono">{detail.date}</b></div>
            <div><span className="muted">تأمین‌کننده: </span><b>{detail.supplier_name || '—'}</b></div>
            <div><span className="muted">انبار: </span><b>{detail.warehouse_name}</b></div>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>#</th><th>شرح</th><th className="num">تعداد</th><th className="num">قیمت واحد</th><th className="num">مبلغ</th></tr></thead>
              <tbody>{detail.items.map((it: any, i: number) => <tr key={it.id}><td>{i + 1}</td><td>{it.description}</td><td className="num">{qty(it.qty)}</td><td className="num">{money(it.unit_price)}</td><td className="num">{money(it.total)}</td></tr>)}</tbody>
            </table>
          </div>
          <div className="totals-panel" style={{ marginTop: 12 }}>
            <div className="summary-line"><span>جمع اقلام</span><span>{money(detail.subtotal)}</span></div>
            <div className="summary-line"><span>تخفیف</span><span>{money(detail.discount)}</span></div>
            <div className="summary-line"><span>مالیات ({fmt(detail.tax_rate)}٪)</span><span>{money(detail.tax)}</span></div>
            <div className="summary-line total"><span>مبلغ کل</span><span>{money(detail.total)} تومان</span></div>
            <div className="summary-line"><span>نقدی / کارتی</span><span>{money(detail.paid_cash)} / {money(detail.paid_card)}</span></div>
            <div className="summary-line"><span>نسیه</span><span>{money(detail.credit)}</span></div>
          </div>
          {detail.note && <div className="pill-note" style={{ marginTop: 10 }}>توضیحات: {detail.note}</div>}
          {detail.status === 'voided' && <div className="danger-note" style={{ marginTop: 10 }}>این سند ابطال شده است.</div>}
        </Modal>
      )}
    </Page>
  )
}

function PurchaseForm({ docType, onClose, onDone }: { docType: 'purchase' | 'return'; onClose: () => void; onDone: (p: any) => void }) {
  const { settings } = useApp()
  const toast = useToast()
  const [suppliers, setSuppliers] = useState<any[]>([])
  const [warehouses, setWarehouses] = useState<any[]>([])
  const [products, setProducts] = useState<any[]>([])
  const [pq, setPq] = useState('')
  const [items, setItems] = useState<Item[]>([])
  const [supplierId, setSupplierId] = useState(0)
  const [warehouseId, setWarehouseId] = useState(0)
  const [date, setDate] = useState(todayJ())
  const [discount, setDiscount] = useState('')
  const [taxRate, setTaxRate] = useState(String(settings.tax_rate ?? 10))
  const [paidCash, setPaidCash] = useState('')
  const [paidCard, setPaidCard] = useState('')
  const [note, setNote] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    Promise.all([api('/api/suppliers'), api('/api/warehouses')]).then(([s, w]) => {
      setSuppliers(s); setWarehouses(w)
      const d = w.find((x: any) => x.is_default) || w[0]
      if (d) setWarehouseId(d.id)
    }).catch(() => {})
  }, [])
  useEffect(() => {
    const t = setTimeout(() => { api('/api/products?limit=40&all=1' + (pq ? '&q=' + encodeURIComponent(pq) : '')).then(setProducts).catch(() => {}) }, 200)
    return () => clearTimeout(t)
  }, [pq])

  const addProduct = (p: any) => {
    if (p.kind !== 'goods') { toast('فقط کالای فیزیکی قابل خرید است', 'info'); return }
    if (items.find((x) => x.product_id === p.id)) { toast('این کالا قبلاً اضافه شده است', 'info'); return }
    setItems([...items, { product_id: p.id, name: p.name, unit: p.unit, qty: 1, unit_price: p.cost ? Math.round(p.cost) : 0, serials: '' }])
  }
  const upd = (i: number, k: keyof Item, v: any) => setItems(items.map((it, idx) => idx === i ? { ...it, [k]: v } : it))
  const remove = (i: number) => setItems(items.filter((_, idx) => idx !== i))

  const totals = useMemo(() => {
    const subtotal = items.reduce((s, it) => s + it.qty * it.unit_price, 0)
    const invDisc = Math.min(Number(discount) || 0, subtotal)
    const net = subtotal - invDisc
    const tax = net * (Number(taxRate) || 0) / 100
    const total = net + tax
    const paid = (Number(paidCash) || 0) + (Number(paidCard) || 0)
    return { subtotal, invDisc, net, tax, total, paid, credit: Math.max(0, total - paid) }
  }, [items, discount, taxRate, paidCash, paidCard])

  const submit = async () => {
    setErr('')
    if (!items.length) { setErr('حداقل یک قلم اضافه کنید'); return }
    setBusy(true)
    try {
      const p = await api('/api/purchases', {
        method: 'POST', body: {
          doc_type: docType, date, supplier_id: supplierId, warehouse_id: warehouseId,
          items: items.map((it) => ({ product_id: it.product_id, qty: it.qty, unit_price: it.unit_price, serials: it.serials.split(/[,،\n]/).map((s) => s.trim()).filter(Boolean) })),
          discount: Number(discount) || 0, tax_rate: Number(taxRate) || 0,
          paid_cash: Number(paidCash) || 0, paid_card: Number(paidCard) || 0, note,
        },
      })
      toast(`سند ${p.number} ثبت شد`, 'ok'); onDone(p)
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  return (
    <Modal open title={docType === 'return' ? 'برگشت به تأمین‌کننده' : 'فاکتور خرید جدید'} onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary btn-lg" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت سند'}</button></>}>
      {err && <div className="auth-error">{err}</div>}
      <div className="form-grid">
        <Field label="تاریخ" required><DateInput value={date} onChange={setDate} /></Field>
        <Field label="تأمین‌کننده">
          <select className="select" value={supplierId} onChange={(e) => setSupplierId(Number(e.target.value))}>
            <option value={0}>بدون تأمین‌کننده (نقدی)</option>
            {suppliers.map((s) => <option key={s.id} value={s.id}>{s.name}{s.balance > 0 ? ` (بدهی ${money(s.balance)})` : ''}</option>)}
          </select>
        </Field>
        <Field label="انبار">
          <select className="select" value={warehouseId} onChange={(e) => setWarehouseId(Number(e.target.value))}>
            {warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
          </select>
        </Field>
        <Field label="جست‌وجوی کالا"><input className="input" value={pq} onChange={(e) => setPq(e.target.value)} placeholder="نام کالا…" /></Field>
        <Field label="افزودن کالا">
          <select className="select" value="" onChange={(e) => { const p = products.find((x) => String(x.id) === e.target.value); if (p) addProduct(p); e.target.value = '' }}>
            <option value="">انتخاب از نتایج…</option>
            {products.map((p) => <option key={p.id} value={p.id}>{p.name} (موجودی {qty(p.stock)})</option>)}
          </select>
        </Field>
      </div>
      <div style={{ height: 10 }} />
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>کالا</th><th className="num">تعداد</th><th className="num">قیمت خرید واحد</th>{docType === 'purchase' && <th>سریال‌ها (اختیاری، با کاما)</th>}<th className="num">مبلغ</th><th /></tr></thead>
          <tbody>
            {items.length === 0 && <tr><td colSpan={6}><div className="empty">قلمی اضافه نشده است.</div></td></tr>}
            {items.map((it, i) => (
              <tr key={it.product_id}>
                <td>{it.name} <span className="muted">({it.unit})</span></td>
                <td className="num"><input className="qty-input" type="number" min={0} step="any" value={it.qty} onChange={(e) => upd(i, 'qty', Number(e.target.value) || 0)} dir="ltr" /></td>
                <td className="num"><input className="price-input" type="number" min={0} value={it.unit_price} onChange={(e) => upd(i, 'unit_price', Number(e.target.value) || 0)} dir="ltr" /></td>
                {docType === 'purchase' && <td><input className="input" style={{ minWidth: 130 }} value={it.serials} onChange={(e) => upd(i, 'serials', e.target.value)} dir="ltr" placeholder="SN1, SN2" /></td>}
                <td className="num">{money(it.qty * it.unit_price)}</td>
                <td><button className="btn-icon" onClick={() => remove(i)}>×</button></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="grid-2" style={{ marginTop: 12 }}>
        <div className="form-grid two">
          <Field label="تخفیف کل"><input className="input" type="number" min={0} value={discount} onChange={(e) => setDiscount(e.target.value)} dir="ltr" /></Field>
          <Field label="نرخ مالیات (٪)"><input className="input" type="number" min={0} max={100} value={taxRate} onChange={(e) => setTaxRate(e.target.value)} dir="ltr" /></Field>
          <Field label={docType === 'return' ? 'دریافت نقدی' : 'پرداخت نقدی'}><input className="input" type="number" min={0} value={paidCash} onChange={(e) => setPaidCash(e.target.value)} dir="ltr" /></Field>
          <Field label={docType === 'return' ? 'دریافت کارتی' : 'پرداخت کارتی'}><input className="input" type="number" min={0} value={paidCard} onChange={(e) => setPaidCard(e.target.value)} dir="ltr" /></Field>
          <div className="span-2"><Field label="توضیحات"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} /></Field></div>
        </div>
        <div>
          <div className="summary-line"><span>جمع اقلام</span><span>{money(totals.subtotal)}</span></div>
          <div className="summary-line"><span>تخفیف</span><span>{money(totals.invDisc)}</span></div>
          <div className="summary-line"><span>مالیات</span><span>{money(totals.tax)}</span></div>
          <div className="summary-line total"><span>مبلغ کل</span><span>{money(totals.total)} تومان</span></div>
          <div className="summary-line"><span>پرداختی</span><span>{money(totals.paid)}</span></div>
          <div className="summary-line"><span>نسیه</span><b>{money(totals.credit)}</b></div>
        </div>
      </div>
    </Modal>
  )
}
