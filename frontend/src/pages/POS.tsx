import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, Field, Modal, Page, fmt, money, qty, useToast } from '../ui'
import { addDaysJ, todayJ } from '../jalali'
import { invoicePrintHTML, receiptTextHTML, printHTML } from '../print'

type CartItem = {
  key: string; product_id: number; name: string; unit: string; kind: string
  variant_id: number; variant_name?: string; qty: number; unit_price: number; discount: number
  track_serial: boolean; price_retail: number
}

const HELD_KEY = 'hb_held_sales'

export default function POS() {
  const { settings, readOnly } = useApp()
  const toast = useToast()
  const [products, setProducts] = useState<any[]>([])
  const [q, setQ] = useState('')
  const [barcode, setBarcode] = useState('')
  const [quick, setQuick] = useState<any[]>([])
  const [cart, setCart] = useState<CartItem[]>([])
  const [customers, setCustomers] = useState<any[]>([])
  const [customerId, setCustomerId] = useState<number>(0)
  const [warehouses, setWarehouses] = useState<any[]>([])
  const [warehouseId, setWarehouseId] = useState<number>(0)
  const [series, setSeries] = useState<'official' | 'unofficial'>('official')
  const [discount, setDiscount] = useState('')
  const [note, setNote] = useState('')
  const [taxRate, setTaxRate] = useState<number>(Number(settings.tax_rate || 10))
  const [shift, setShift] = useState<any>(null)
  const [payOpen, setPayOpen] = useState(false)
  const [variantPicker, setVariantPicker] = useState<any>(null)
  const [lastSale, setLastSale] = useState<any>(null)
  const [heldOpen, setHeldOpen] = useState(false)
  const [returnOpen, setReturnOpen] = useState(false)
  const [shiftOpen, setShiftOpen] = useState(false)
  const [shiftClose, setShiftClose] = useState(false)
  const [approval, setApproval] = useState<{ payload: any; message: string } | null>(null)
  const barcodeRef = useRef<HTMLInputElement>(null)
  const searchTimer = useRef<any>(null)

  const loadProducts = useCallback(async (query: string) => {
    try {
      const list = await api('/api/products?limit=60' + (query ? '&q=' + encodeURIComponent(query) : ''))
      setProducts(list)
    } catch { /* ignore */ }
  }, [])

  const loadMeta = useCallback(async () => {
    try {
      const [qs, cs, ws] = await Promise.all([api('/api/quick-keys'), api('/api/customers'), api('/api/warehouses')])
      setQuick(qs); setCustomers(cs); setWarehouses(ws)
      const def = ws.find((w: any) => w.is_default) || ws[0]
      if (def) setWarehouseId(def.id)
    } catch { /* ignore */ }
  }, [])

  const loadShift = useCallback(async () => {
    try { setShift(await api('/api/shifts/current')) } catch { setShift(null) }
  }, [])

  useEffect(() => {
    loadProducts(''); loadMeta(); loadShift()
  }, [loadProducts, loadMeta, loadShift])

  useEffect(() => { setTaxRate(Number(settings.tax_rate ?? 10)) }, [settings.tax_rate])

  useEffect(() => {
    clearTimeout(searchTimer.current)
    searchTimer.current = setTimeout(() => loadProducts(q.trim()), 220)
    return () => clearTimeout(searchTimer.current)
  }, [q, loadProducts])

  const addProduct = (p: any, variant?: any) => {
    if (readOnly) { toast('برنامه در حالت فقط‌خواندنی است؛ امکان فروش جدید نیست.', 'err'); return }
    const vid = variant?.id || 0
    const key = `${p.id}:${vid}`
    const price = variant ? (Number(variant.price_retail) || Number(p.price_retail)) : Number(p.price_retail)
    const sPrice = variant ? (Number(variant.price_wholesale) || price) : Number(p.price_wholesale)
    setCart((c) => {
      const found = c.find((x) => x.key === key)
      if (found) return c.map((x) => x.key === key ? { ...x, qty: x.qty + 1 } : x)
      return [...c, {
        key, product_id: p.id, name: p.name, unit: p.unit, kind: p.kind, variant_id: vid,
        variant_name: variant?.name, qty: 1, unit_price: price, discount: 0,
        track_serial: !!p.track_serial && p.kind === 'goods', price_retail: variant ? sPrice || price : Number(p.price_retail),
      }]
    })
  }

  const pickProduct = (p: any) => {
    if (p.kind === 'goods' && p.has_variants) {
      setVariantPicker(p)
      return
    }
    addProduct(p)
  }

  const handleBarcode = async (e: React.FormEvent) => {
    e.preventDefault()
    const code = barcode.trim()
    if (!code) return
    setBarcode('')
    try {
      const r = await api('/api/products/barcode/' + encodeURIComponent(code))
      if (r && r.product) addProduct(r.product)
      else addProduct(r)
      barcodeRef.current?.focus()
    } catch (err: any) {
      // fallback: try search match by barcode from current list
      const hit = products.find((p) => p.barcode === code)
      if (hit) { pickProduct(hit); return }
      toast(err.message || 'کالایی با این بارکد پیدا نشد', 'err')
      barcodeRef.current?.focus()
    }
  }

  const removeItem = (key: string) => setCart((c) => c.filter((x) => x.key !== key))
  const setQty = (key: string, v: number) => setCart((c) => c.map((x) => x.key === key ? { ...x, qty: v } : x))
  const setPrice = (key: string, v: number) => setCart((c) => c.map((x) => x.key === key ? { ...x, unit_price: v } : x))
  const setLineDisc = (key: string, v: number) => setCart((c) => c.map((x) => x.key === key ? { ...x, discount: v } : x))

  const totals = useMemo(() => {
    let gross = 0, lineDisc = 0
    for (const it of cart) {
      const g = it.qty * it.unit_price
      gross += g
      lineDisc += Math.min(it.discount || 0, g)
    }
    const subtotal = gross - lineDisc
    const invDisc = Math.min(Number(discount || 0), subtotal)
    const taxable = subtotal - invDisc
    const tax = taxable * taxRate / 100
    return { gross, lineDisc, subtotal, invDisc, tax, total: taxable + tax, totalDiscount: lineDisc + invDisc }
  }, [cart, discount, taxRate])

  const submitSale = async (payload: any) => {
    try {
      const sale = await api('/api/sales', { method: 'POST', body: payload })
      setPayOpen(false)
      setApproval(null)
      setLastSale(sale)
      setCart([]); setDiscount(''); setNote(''); setCustomerId(0)
      loadShift()
      toast(`فاکتور ${sale.number} ثبت شد`, 'ok')
    } catch (err: any) {
      if (err.code === 'MANAGER_APPROVAL') {
        setApproval({ payload, message: err.message })
        return
      }
      toast(err.message, 'err')
    }
  }

  const buildPayload = (extra: any, manager?: { u: string; p: string }) => ({
    doc_type: 'invoice', series, date: todayJ(), customer_id: customerId || 0, warehouse_id: warehouseId,
    items: cart.map((it) => ({
      product_id: it.product_id, variant_id: it.variant_id || 0, qty: it.qty, unit_price: it.unit_price,
      discount: it.discount || 0, serials: extra.serials?.[it.key] ? String(extra.serials[it.key]).split(/[,،\n]/).map((s: string) => s.trim()).filter(Boolean) : [],
    })),
    discount: Number(discount || 0), tax_rate: taxRate, paid_cash: Number(extra.cash || 0), paid_card: Number(extra.card || 0),
    note, installments: extra.installments || [],
    manager_username: manager?.u || '', manager_password: manager?.p || '',
  })

  const holdSale = () => {
    if (!cart.length) return
    const held = JSON.parse(localStorage.getItem(HELD_KEY) || '[]')
    held.push({ id: Date.now(), at: new Date().toLocaleString('fa-IR'), cart, customerId, discount, note })
    localStorage.setItem(HELD_KEY, JSON.stringify(held))
    setCart([]); setDiscount(''); setNote(''); setCustomerId(0)
    toast('فاکتور به‌صورت موقت نگه داشته شد', 'ok')
  }

  const printThermal = async (saleId: number) => {
    try {
      await api('/api/print/thermal', { method: 'POST', body: { sale_id: saleId } })
      toast('رسید به چاپگر ارسال شد', 'ok')
    } catch (e: any) { toast(e.message, 'err') }
  }

  const needShift = settings.require_shift === '1' && !shift

  return (
    <Page title="صندوق فروش" subtitle="فروش سریع با بارکدخوان، جست‌وجو و کلیدهای سریع"
      actions={<>
        {shift ? <span className="badge green">شیفت باز — {shift.user_name}</span> : <span className="badge">شیفت بسته</span>}
        <button className="btn btn-sm" onClick={() => loadShift()} title="به‌روزرسانی شیفت">↻</button>
        {shift ? <button className="btn btn-sm" onClick={() => setShiftClose(true)}>بستن شیفت</button> : <button className="btn btn-sm btn-primary" onClick={() => setShiftOpen(true)}>باز کردن شیفت</button>}
        <button className="btn btn-sm" onClick={() => setHeldOpen(true)}>فاکتورهای نگه‌داشته</button>
        <button className="btn btn-sm" onClick={() => setReturnOpen(true)}>مرجوعی بدون فاکتور</button>
      </>}>
      {needShift && (
        <div className="warn-note">برای ثبت فروش، ابتدا شیفت صندوق را باز کنید. <button className="btn btn-sm btn-primary" onClick={() => setShiftOpen(true)}>باز کردن شیفت</button></div>
      )}
      <div className="pos-layout">
        <div className="stack">
          <Card>
            <form className="pos-search-row" onSubmit={handleBarcode}>
              <input
                ref={barcodeRef} className="input" autoFocus placeholder="بارکد را اسکن کنید یا وارد کنید و Enter بزنید"
                value={barcode} onChange={(e) => setBarcode(e.target.value)} dir="ltr"
              />
              <button className="btn btn-primary">افزودن با بارکد</button>
            </form>
            <div style={{ height: 10 }} />
            <input className="input" placeholder="جست‌وجوی نام کالا یا بارکد…" value={q} onChange={(e) => setQ(e.target.value)} />
          </Card>
          {quick.length > 0 && (
            <Card title="کلیدهای سریع">
              <div className="quick-keys">
                {quick.filter((k) => k.active).map((k) => (
                  <button key={k.id} className="quick-key" onClick={() => pickProduct(k)}>
                    <b>{k.label || k.name}</b>
                    <span>{money(k.price_retail)} تومان</span>
                  </button>
                ))}
              </div>
            </Card>
          )}
          <Card title={q ? `نتایج جست‌وجو (${products.length})` : 'کالاها و خدمات'}>
            <div className="product-list">
              {products.length === 0 && <div className="empty">کالایی پیدا نشد.</div>}
              {products.map((p) => (
                <button key={p.id} className="product-row" onClick={() => pickProduct(p)}>
                  <div>
                    <div><b>{p.name}</b> {p.has_variants && <span className="badge">تنوع</span>} {p.kind === 'service' && <span className="badge blue">خدمت</span>}</div>
                    <div className="muted">{p.barcode ? 'بارکد ' + p.barcode + ' — ' : ''}موجودی: {p.kind === 'service' ? '—' : qty(p.stock) + ' ' + p.unit}</div>
                  </div>
                  <div style={{ textAlign: 'left' }}>
                    <b>{money(p.price_retail)}</b> <span className="muted">تومان</span>
                  </div>
                </button>
              ))}
            </div>
          </Card>
        </div>

        <div className="pos-cart">
          <Card title={`سبد فروش (${cart.length} قلم)`} actions={<button className="btn btn-sm btn-ghost" disabled={!cart.length} onClick={() => setCart([])}>خالی کردن</button>}>
            <div className="form-grid two" style={{ gap: 8 }}>
              <Field label="مشتری">
                <select className="select" value={customerId} onChange={(e) => setCustomerId(Number(e.target.value))}>
                  <option value={0}>مشتری متفرقه</option>
                  {customers.map((c) => <option key={c.id} value={c.id}>{c.name}{c.balance > 0 ? ` (بدهی ${money(c.balance)})` : ''}</option>)}
                </select>
              </Field>
              <Field label="انبار">
                <select className="select" value={warehouseId} onChange={(e) => setWarehouseId(Number(e.target.value))}>
                  {warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
                </select>
              </Field>
            </div>
            {cart.length === 0 ? <div className="empty">سبد خالی است. کالا را اسکن یا انتخاب کنید.</div> : (
              <div className="cart-items" style={{ marginTop: 10 }}>
                {cart.map((it) => (
                  <div key={it.key} className="cart-item">
                    <div className="cart-item-top">
                      <span className="cart-item-name">{it.name}{it.variant_name ? ` — ${it.variant_name}` : ''} <span className="muted">({it.unit})</span></span>
                      <button className="btn-icon" onClick={() => removeItem(it.key)} title="حذف">×</button>
                    </div>
                    <div className="cart-item-controls">
                      <button className="qty-btn" onClick={() => setQty(it.key, Math.max(0.001, Number((it.qty - 1).toFixed(3))))}>−</button>
                      <input className="qty-input" type="number" step="any" min={0} value={it.qty} onChange={(e) => setQty(it.key, Number(e.target.value) || 0)} dir="ltr" />
                      <button className="qty-btn" onClick={() => setQty(it.key, Number((it.qty + 1).toFixed(3)))}>+</button>
                      <span className="muted">×</span>
                      <input className="price-input" type="number" min={0} value={it.unit_price} onChange={(e) => setPrice(it.key, Number(e.target.value) || 0)} dir="ltr" />
                      <span className="muted">تخفیف</span>
                      <input className="price-input" style={{ width: 72 }} type="number" min={0} value={it.discount} onChange={(e) => setLineDisc(it.key, Number(e.target.value) || 0)} dir="ltr" />
                      <span className="grow" />
                      <b>{money(it.qty * it.unit_price - Math.min(it.discount || 0, it.qty * it.unit_price))}</b>
                    </div>
                  </div>
                ))}
              </div>
            )}
            <div className="totals-box">
              <div className="line"><span>جمع اقلام</span><span>{money(totals.gross)}</span></div>
              <div className="line"><span>تخفیف اقلام</span><span>{money(totals.lineDisc)}</span></div>
              <div className="line">
                <span>تخفیف کل فاکتور</span>
                <input className="price-input" type="number" min={0} value={discount} onChange={(e) => setDiscount(e.target.value)} dir="ltr" placeholder="0" />
              </div>
              <div className="line">
                <span>مالیات (٪)</span>
                <input className="price-input" style={{ width: 70 }} type="number" min={0} max={100} value={taxRate} onChange={(e) => setTaxRate(Number(e.target.value) || 0)} dir="ltr" />
              </div>
              <div className="line"><span>مالیات</span><span>{money(totals.tax)}</span></div>
              <div className="line grand"><span>قابل پرداخت</span><span>{money(totals.total)} تومان</span></div>
            </div>
            <div style={{ height: 8 }} />
            <input className="input" placeholder="توضیحات فاکتور (اختیاری)" value={note} onChange={(e) => setNote(e.target.value)} />
            <div className="row" style={{ marginTop: 10 }}>
              <select className="select" style={{ width: 'auto' }} value={series} onChange={(e) => setSeries(e.target.value as any)}>
                <option value="official">سری رسمی</option>
                <option value="unofficial">سری غیررسمی</option>
              </select>
              <span className="grow" />
              <button className="btn" disabled={!cart.length || readOnly || needShift} onClick={holdSale}>نگه داشتن</button>
              <button className="btn btn-primary btn-lg" disabled={!cart.length || readOnly || needShift} onClick={() => setPayOpen(true)}>ثبت و پرداخت</button>
            </div>
          </Card>
        </div>
      </div>

      {/* payment modal */}
      {payOpen && (
        <PaymentModal
          cart={cart} totals={totals} taxRate={taxRate} customerId={customerId} customers={customers}
          onClose={() => setPayOpen(false)}
          onSubmit={async (extra: any) => {
            const payload = buildPayload(extra)
            await submitSale(payload)
          }}
        />
      )}

      {/* manager approval */}
      {approval && (
        <ApprovalModal message={approval.message} onClose={() => setApproval(null)}
          onApprove={async (u, p) => {
            const payload = { ...approval.payload, manager_username: u, manager_password: p }
            try {
              const sale = await api('/api/sales', { method: 'POST', body: payload })
              setApproval(null); setPayOpen(false); setLastSale(sale); setCart([]); setDiscount(''); setNote(''); setCustomerId(0)
              toast(`فاکتور ${sale.number} با تأیید مدیر ثبت شد`, 'ok')
            } catch (e: any) { toast(e.message, 'err') }
          }} />
      )}

      {/* variant picker */}
      <Modal open={!!variantPicker} title={variantPicker ? `انتخاب تنوع: ${variantPicker.name}` : ''} onClose={() => setVariantPicker(null)}>
        {variantPicker && (
          <div className="stack">
            {(variantPicker.variants || []).map((v: any) => (
              <button key={v.id} className="product-row" style={{ border: '1px solid var(--line)', borderRadius: 10 }} onClick={() => { addProduct(variantPicker, v); setVariantPicker(null) }}>
                <b>{v.name}</b>
                <span>{money(v.price_retail)} تومان</span>
              </button>
            ))}
          </div>
        )}
      </Modal>

      {/* held list */}
      <HeldModal open={heldOpen} onClose={() => setHeldOpen(false)} onRestore={(h: any) => {
        setCart(h.cart || []); setCustomerId(h.customerId || 0); setDiscount(h.discount || ''); setNote(h.note || '')
        setHeldOpen(false)
      }} />

      {/* return without invoice */}
      {returnOpen && <ReturnModal onClose={() => setReturnOpen(false)} customers={customers} onDone={() => { setReturnOpen(false); loadMeta() }} />}

      {/* open shift */}
      <ShiftOpenModal open={shiftOpen} onClose={() => setShiftOpen(false)} onDone={(s: any) => { setShift(s); setShiftOpen(false) }} />

      {/* close shift */}
      {shiftClose && shift && (
        <ShiftCloseModal shift={shift} onClose={() => setShiftClose(false)} onDone={(s: any) => { setShift(null); setShiftClose(false); toast('شیفت بسته شد', 'ok') }} />
      )}

      {/* receipt after sale */}
      <Modal open={!!lastSale} title={lastSale ? `فاکتور ${lastSale.number} ثبت شد` : ''} onClose={() => setLastSale(null)} wide
        footer={<>
          <button className="btn" onClick={() => setLastSale(null)}>بستن</button>
          {lastSale && settings.printer_thermal_mode && settings.printer_thermal_mode !== 'none' && (
            <button className="btn" onClick={() => printThermal(lastSale.id)}>چاپ رسید حرارتی</button>
          )}
          {lastSale && <button className="btn" onClick={() => printHTML('رسید ' + lastSale.number, receiptTextHTML(lastSale, settings))}>چاپ / PDF رسید</button>}
          {lastSale && <button className="btn btn-primary" onClick={() => invoicePrintHTML(lastSale, settings)}>چاپ A4 / PDF فاکتور</button>}
        </>}>
        {lastSale && (
          <div>
            <div className="summary-line"><span>شماره</span><b dir="ltr">{lastSale.number}</b></div>
            <div className="summary-line"><span>مشتری</span><span>{lastSale.customer_name || 'متفرقه'}</span></div>
            <div className="summary-line"><span>مبلغ کل</span><b>{money(lastSale.total)} تومان</b></div>
            <div className="summary-line"><span>نقدی / کارتی</span><span>{money(lastSale.paid_cash)} / {money(lastSale.paid_card)}</span></div>
            {lastSale.credit > 0 && <div className="summary-line"><span>نسیه</span><b>{money(lastSale.credit)} تومان</b></div>}
            <div style={{ height: 10 }} />
            <div className="pill-note">اگر چاپگر حرارتی تنظیم نشده باشد، می‌توانید از «چاپ / PDF رسید» استفاده کنید.</div>
          </div>
        )}
      </Modal>
    </Page>
  )
}

// ---------------- Payment Modal ----------------
function PaymentModal({ cart, totals, taxRate, customerId, customers, onClose, onSubmit }: any) {
  const toast = useToast()
  const [method, setMethod] = useState<'cash' | 'card' | 'credit' | 'mixed'>('cash')
  const [cash, setCash] = useState(String(Math.round(totals.total)))
  const [card, setCard] = useState('0')
  const [serials, setSerials] = useState<Record<string, string>>({})
  const [useInstallments, setUseInstallments] = useState(false)
  const [instCount, setInstCount] = useState('2')
  const [instFirst, setInstFirst] = useState(addDaysJ(todayJ(), 30))
  const [busy, setBusy] = useState(false)

  const total = Math.round(totals.total)
  const c = Math.max(0, Math.round(Number(cash) || 0))
  const k = Math.max(0, Math.round(Number(card) || 0))
  const credit = Math.max(0, total - c - k)
  const serialItems = cart.filter((it: CartItem) => it.track_serial && it.kind === 'goods')

  const chooseMethod = (m: string) => {
    setMethod(m as any)
    if (m === 'cash') { setCash(String(total)); setCard('0'); setUseInstallments(false) }
    if (m === 'card') { setCash('0'); setCard(String(total)); setUseInstallments(false) }
    if (m === 'credit') { setCash('0'); setCard('0') }
  }
  useEffect(() => { chooseMethod('cash') }, [total])

  const buildInstallments = () => {
    const n = Math.max(1, Math.min(36, Number(instCount) || 1))
    if (!useInstallments || credit <= 0) return []
    const base = Math.floor(credit / n)
    const list = []
    let remaining = credit
    let due = instFirst
    for (let i = 0; i < n; i++) {
      const amount = i === n - 1 ? remaining : base
      remaining -= amount
      list.push({ due_date: due, amount })
      due = addDaysJ(due, 30)
    }
    return list
  }

  const submit = async () => {
    if (credit > 0 && !customerId) { toast('برای فروش نسیه، مشتری را انتخاب کنید', 'err'); return }
    for (const it of serialItems) {
      const list = (serials[it.key] || '').split(/[,،\n]/).map((s) => s.trim()).filter(Boolean)
      if (list.length !== it.qty) { toast(`برای «${it.name}» ${it.qty} سریال وارد کنید`, 'err'); return }
    }
    setBusy(true)
    try {
      await onSubmit({ cash: c, card: k, serials, installments: buildInstallments() })
    } finally { setBusy(false) }
  }

  return (
    <Modal open title="پرداخت فاکتور" onClose={onClose} wide
      footer={<>
        <button className="btn" onClick={onClose}>انصراف</button>
        <button className="btn btn-primary btn-lg" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت نهایی فاکتور'}</button>
      </>}>
      <div className="grid-2">
        <div className="stack">
          <div className="card" style={{ boxShadow: 'none', background: 'var(--surface-2)' }}>
            <div className="card-body">
              <div className="summary-line"><span>جمع اقلام</span><span>{money(totals.subtotal)}</span></div>
              <div className="summary-line"><span>تخفیف</span><span>{money(totals.totalDiscount)}</span></div>
              <div className="summary-line"><span>مالیات ({fmt(taxRate, 2)}٪)</span><span>{money(totals.tax)}</span></div>
              <div className="summary-line total"><span>قابل پرداخت</span><span>{money(totals.total)} تومان</span></div>
            </div>
          </div>
          <div className="pay-grid">
            <button className={'pay-btn' + (method === 'cash' ? ' active' : '')} onClick={() => chooseMethod('cash')}>نقدی</button>
            <button className={'pay-btn' + (method === 'card' ? ' active' : '')} onClick={() => chooseMethod('card')}>کارتخوان</button>
            <button className={'pay-btn' + (method === 'credit' ? ' active' : '')} onClick={() => chooseMethod('credit')}>نسیه</button>
          </div>
          <div className="form-grid two">
            <Field label="دریافت نقدی">
              <input className="input" type="number" min={0} value={cash} onChange={(e) => { setCash(e.target.value); setMethod('mixed') }} dir="ltr" />
            </Field>
            <Field label="دریافت کارتی">
              <input className="input" type="number" min={0} value={card} onChange={(e) => { setCard(e.target.value); setMethod('mixed') }} dir="ltr" />
            </Field>
          </div>
          <div className={'summary-line total'}><span>مانده (نسیه)</span><span>{money(credit)} تومان</span></div>
          {credit > 0 && (
            <>
              <div className="pill-note">مشتری: {customers.find((x: any) => x.id === customerId)?.name || 'انتخاب نشده — برای نسیه مشتری لازم است'}</div>
              <label className="checkbox"><input type="checkbox" checked={useInstallments} onChange={(e) => setUseInstallments(e.target.checked)} /> تقسیم نسیه به اقساط</label>
              {useInstallments && (
                <div className="form-grid two">
                  <Field label="تعداد اقساط">
                    <input className="input" type="number" min={1} max={36} value={instCount} onChange={(e) => setInstCount(e.target.value)} dir="ltr" />
                  </Field>
                  <Field label="سررسید اولین قسط">
                    <input className="input" value={instFirst} onChange={(e) => setInstFirst(e.target.value)} dir="ltr" placeholder="1404/02/12" />
                  </Field>
                </div>
              )}
            </>
          )}
        </div>
        <div className="stack">
          {serialItems.length > 0 && (
            <div className="stack">
              <div className="warn-note">این کالاها شماره سریال دارند؛ سریال هر واحد را با کاما جدا کنید.</div>
              {serialItems.map((it: CartItem) => (
                <Field key={it.key} label={`${it.name} (${it.qty} ${it.unit})`} required>
                  <input className="input" value={serials[it.key] || ''} onChange={(e) => setSerials({ ...serials, [it.key]: e.target.value })} dir="ltr" placeholder="SN001, SN002" />
                </Field>
              ))}
            </div>
          )}
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>قلم</th><th className="num">تعداد</th><th className="num">مبلغ</th></tr></thead>
              <tbody>
                {cart.map((it: CartItem) => (
                  <tr key={it.key}><td>{it.name}{it.variant_name ? ' — ' + it.variant_name : ''}</td><td className="num">{qty(it.qty)}</td><td className="num">{money(it.qty * it.unit_price - Math.min(it.discount || 0, it.qty * it.unit_price))}</td></tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </Modal>
  )
}

function ApprovalModal({ message, onClose, onApprove }: { message: string; onClose: () => void; onApprove: (u: string, p: string) => Promise<void> }) {
  const [u, setU] = useState('')
  const [p, setP] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <Modal open title="تأیید مدیر" onClose={onClose}
      footer={<>
        <button className="btn" onClick={onClose}>انصراف</button>
        <button className="btn btn-primary" disabled={busy || !u || !p} onClick={async () => { setBusy(true); try { await onApprove(u, p) } finally { setBusy(false) } }}>تأیید و ثبت</button>
      </>}>
      <div className="warn-note" style={{ marginBottom: 12 }}>{message}</div>
      <div className="stack">
        <Field label="نام کاربری مدیر" required><input className="input" value={u} onChange={(e) => setU(e.target.value)} dir="ltr" autoFocus /></Field>
        <Field label="رمز عبور مدیر" required><input className="input" type="password" value={p} onChange={(e) => setP(e.target.value)} /></Field>
      </div>
    </Modal>
  )
}

function HeldModal({ open, onClose, onRestore }: { open: boolean; onClose: () => void; onRestore: (h: any) => void }) {
  const [list, setList] = useState<any[]>([])
  useEffect(() => { if (open) setList(JSON.parse(localStorage.getItem(HELD_KEY) || '[]')) }, [open])
  const remove = (id: number) => {
    const next = list.filter((x) => x.id !== id)
    setList(next); localStorage.setItem(HELD_KEY, JSON.stringify(next))
  }
  return (
    <Modal open={open} title="فاکتورهای نگه‌داشته‌شده" onClose={onClose}>
      {list.length === 0 ? <div className="empty">فاکتور نگه‌داشته‌شده‌ای نیست.</div> : (
        <div className="stack">
          {list.map((h) => (
            <div key={h.id} className="file-item">
              <div>
                <b>{money((h.cart || []).reduce((s: number, it: any) => s + it.qty * it.unit_price, 0))} تومان</b>
                <div className="muted">{(h.cart || []).length} قلم — {h.at}</div>
              </div>
              <div className="row">
                <button className="btn btn-sm btn-primary" onClick={() => { onRestore(h); remove(h.id) }}>بازیابی</button>
                <button className="btn btn-sm btn-ghost" onClick={() => remove(h.id)}>حذف</button>
              </div>
            </div>
          ))}
        </div>
      )}
    </Modal>
  )
}

function ReturnModal({ onClose, customers, onDone }: any) {
  const toast = useToast()
  const [products, setProducts] = useState<any[]>([])
  const [q, setQ] = useState('')
  const [productId, setProductId] = useState<number>(0)
  const [items, setItems] = useState<any[]>([])
  const [customerId, setCustomerId] = useState(0)
  const [series, setSeries] = useState('official')
  const [refund, setRefund] = useState<'cash' | 'card' | 'credit'>('cash')
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const t = setTimeout(() => { api('/api/products?limit=40' + (q ? '&q=' + encodeURIComponent(q) : '')).then(setProducts).catch(() => {}) }, 200)
    return () => clearTimeout(t)
  }, [q])

  const add = (p: any) => {
    if (items.find((x) => x.product_id === p.id)) return
    setItems([...items, { product_id: p.id, name: p.name, unit: p.unit, qty: 1, unit_price: p.price_retail }])
  }
  const upd = (idx: number, k: string, v: number) => setItems(items.map((it, i) => i === idx ? { ...it, [k]: v } : it))
  const remove = (idx: number) => setItems(items.filter((_, i) => i !== idx))
  const subtotal = items.reduce((s, it) => s + it.qty * it.unit_price, 0)
  const taxRate = 10
  const [tr, setTr] = useState('10')
  const tax = subtotal * (Number(tr) || 0) / 100
  const total = subtotal + tax

  const submit = async () => {
    if (!items.length) { toast('حداقل یک کالا اضافه کنید', 'err'); return }
    if (refund === 'credit' && !customerId) { toast('برای برگشت به حساب مشتری، مشتری را انتخاب کنید', 'err'); return }
    setBusy(true)
    try {
      const r = await api('/api/sales', {
        method: 'POST', body: {
          doc_type: 'return', series, date: todayJ(), customer_id: customerId || 0,
          items: items.map((it) => ({ product_id: it.product_id, qty: it.qty, unit_price: it.unit_price })),
          tax_rate: Number(tr) || 0, paid_cash: refund === 'cash' ? total : 0, paid_card: refund === 'card' ? total : 0, note,
        },
      })
      toast(`برگشت از فروش ${r.number} ثبت شد`, 'ok')
      onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }

  return (
    <Modal open title="مرجوعی بدون فاکتور (برگشت از فروش)" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت برگشت از فروش'}</button></>}>
      <div className="grid-2">
        <div className="stack">
          <Field label="جست‌وجوی کالا"><input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder="نام کالا…" /></Field>
          <div className="product-list" style={{ maxHeight: 220 }}>
            {products.map((p) => <button key={p.id} className="product-row" onClick={() => add(p)}><span>{p.name}</span><span>{money(p.price_retail)} تومان</span></button>)}
          </div>
          <div className="form-grid two">
            <Field label="مشتری">
              <select className="select" value={customerId} onChange={(e) => setCustomerId(Number(e.target.value))}>
                <option value={0}>متفرقه</option>
                {customers.map((c: any) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </Field>
            <Field label="سری فاکتور">
              <select className="select" value={series} onChange={(e) => setSeries(e.target.value)}>
                <option value="official">رسمی</option><option value="unofficial">غیررسمی</option>
              </select>
            </Field>
            <Field label="نحوه برگشت وجه">
              <select className="select" value={refund} onChange={(e) => setRefund(e.target.value as any)}>
                <option value="cash">نقدی</option><option value="card">کارتی</option><option value="credit">بستانکار مشتری</option>
              </select>
            </Field>
            <Field label="نرخ مالیات (٪)"><input className="input" type="number" value={tr} onChange={(e) => setTr(e.target.value)} dir="ltr" /></Field>
          </div>
          <Field label="توضیحات"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        </div>
        <div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>کالا</th><th className="num">تعداد</th><th className="num">قیمت</th><th /></tr></thead>
              <tbody>
                {items.map((it, idx) => (
                  <tr key={it.product_id}>
                    <td>{it.name}</td>
                    <td className="num"><input className="qty-input" type="number" min={0} step="any" value={it.qty} onChange={(e) => upd(idx, 'qty', Number(e.target.value) || 0)} dir="ltr" /></td>
                    <td className="num"><input className="price-input" type="number" min={0} value={it.unit_price} onChange={(e) => upd(idx, 'unit_price', Number(e.target.value) || 0)} dir="ltr" /></td>
                    <td><button className="btn-icon" onClick={() => remove(idx)}>×</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="totals-box">
            <div className="line"><span>جمع اقلام</span><span>{money(subtotal)}</span></div>
            <div className="line"><span>مالیات</span><span>{money(tax)}</span></div>
            <div className="line grand"><span>مبلغ برگشتی</span><span>{money(total)} تومان</span></div>
          </div>
        </div>
      </div>
    </Modal>
  )
}

function ShiftOpenModal({ open, onClose, onDone }: any) {
  const [cash, setCash] = useState('0')
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const submit = async () => {
    setBusy(true)
    try {
      const s = await api('/api/shifts/open', { method: 'POST', body: { opening_cash: Number(cash) || 0 } })
      toast('شیفت باز شد', 'ok'); onDone(s)
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open={open} title="باز کردن شیفت صندوق" onClose={onClose}
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>باز کردن شیفت</button></>}>
      <Field label="موجودی اولیه صندوق (تومان)">
        <input className="input" type="number" min={0} value={cash} onChange={(e) => setCash(e.target.value)} dir="ltr" autoFocus />
      </Field>
    </Modal>
  )
}

function ShiftCloseModal({ shift, onClose, onDone }: any) {
  const [closing, setClosing] = useState(String(Math.round(shift.expected_cash || 0)))
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const submit = async () => {
    setBusy(true)
    try {
      const s = await api(`/api/shifts/${shift.id}/close`, { method: 'POST', body: { closing_cash: Number(closing) || 0, note } })
      toast(`شیفت بسته شد. مغایرت صندوق: ${money(s.cash_difference)} تومان`, Math.abs(s.cash_difference) > 0 ? 'info' : 'ok')
      onDone(s)
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  const diff = (Number(closing) || 0) - (shift.expected_cash || 0)
  return (
    <Modal open title="بستن شیفت صندوق" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>بستن شیفت</button></>}>
      <div className="grid-2">
        <div>
          <div className="summary-line"><span>موجودی اولیه</span><span>{money(shift.opening_cash)}</span></div>
          <div className="summary-line"><span>فروش نقدی ({fmt(shift.sales_count)} فاکتور)</span><span>{money(shift.sales_cash)}</span></div>
          <div className="summary-line"><span>برگشت نقدی</span><span>− {money(shift.returns_cash)}</span></div>
          <div className="summary-line"><span>دریافتی‌های نقدی (اقساط/بدهی)</span><span>{money(shift.receipts_cash)}</span></div>
          <div className="summary-line total"><span>صندوق مورد انتظار</span><span>{money(shift.expected_cash)} تومان</span></div>
        </div>
        <div className="stack">
          <div className="summary-line"><span>فروش کارتی</span><span>{money(shift.sales_card)}</span></div>
          <div className="summary-line"><span>برگشت کارتی</span><span>− {money(shift.returns_card)}</span></div>
          <div className="summary-line"><span>فروش نسیه</span><span>{money(shift.sales_credit)}</span></div>
          <div className="summary-line"><span>چک‌های دریافتی</span><span>{money(shift.receipts_cheque)}</span></div>
          <Field label="موجودی پایانی شمارش‌شده (تومان)" required>
            <input className="input" type="number" min={0} value={closing} onChange={(e) => setClosing(e.target.value)} dir="ltr" autoFocus />
          </Field>
          <div className={Math.abs(diff) > 0.5 ? 'warn-note' : 'pill-note'}>مغایرت صندوق: {money(diff)} تومان</div>
          <Field label="توضیحات"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        </div>
      </div>
    </Modal>
  )
}
