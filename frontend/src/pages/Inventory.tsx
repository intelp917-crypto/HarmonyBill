import { useCallback, useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, Stat, Tabs, fmt, money, qty, useToast } from '../ui'
import { todayJ } from '../jalali'
import { reportPrintHTML } from '../print'
import { exportCSV } from '../api'

export default function Inventory() {
  const { user, settings, readOnly } = useApp()
  const canEdit = !readOnly && (user.role === 'admin' || user.role === 'warehouse')
  const toast = useToast()
  const [tab, setTab] = useState('stock')
  const [warehouses, setWarehouses] = useState<any[]>([])

  const loadWh = useCallback(async () => {
    try { setWarehouses(await api('/api/warehouses')) } catch { /* ignore */ }
  }, [])
  useEffect(() => { loadWh() }, [loadWh])

  return (
    <Page title="انبار و موجودی" subtitle="موجودی، کاردکس، جابه‌جایی بین انبارها، اصلاح شمارش و مدیریت انبارها">
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'stock', label: 'موجودی انبار' }, { key: 'card', label: 'کاردکس کالا' }, { key: 'transfers', label: 'انتقال بین انبارها' },
        { key: 'adjust', label: 'اصلاح موجودی' }, { key: 'warehouses', label: 'انبارها' },
      ]} />
      {tab === 'stock' && <StockTab warehouses={warehouses} />}
      {tab === 'card' && <CardTab warehouses={warehouses} />}
      {tab === 'transfers' && <TransfersTab warehouses={warehouses} canEdit={canEdit} />}
      {tab === 'adjust' && <AdjustTab warehouses={warehouses} canEdit={canEdit} />}
      {tab === 'warehouses' && <WarehousesTab warehouses={warehouses} reload={loadWh} canEdit={!readOnly && user.role === 'admin'} />}
    </Page>
  )
}

function StockTab({ warehouses }: { warehouses: any[] }) {
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [totalValue, setTotalValue] = useState(0)
  const [loading, setLoading] = useState(true)
  const [wh, setWh] = useState(0)
  const [q, setQ] = useState('')
  const [onlyLow, setOnlyLow] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const r = await api('/api/inventory?' + new URLSearchParams({ ...(wh ? { warehouse_id: String(wh) } : {}), ...(q ? { q } : {}) }))
      setRows(r.items); setTotalValue(r.total_value)
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [wh, q])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const view = onlyLow ? rows.filter((r) => r.low) : rows
  return (
    <>
      <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
        <Stat label="ارزش موجودی (به بهای تمام‌شده)" value={money(totalValue) + ' تومان'} />
        <Stat label="تعداد اقلام کالا" value={fmt(rows.length)} />
        <Stat label="اقلام زیر حداقل موجودی" value={fmt(rows.filter((r) => r.low).length)} tone={rows.some((r) => r.low) ? 'amber' : ''} />
      </div>
      <Card>
        <div className="form-grid" style={{ gridTemplateColumns: 'repeat(4, minmax(0,1fr))' }}>
          <Field label="انبار">
            <select className="select" value={wh} onChange={(e) => setWh(Number(e.target.value))}>
              <option value={0}>همه انبارها</option>
              {warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
            </select>
          </Field>
          <Field label="جست‌وجو"><input className="input" placeholder="نام یا بارکد…" value={q} onChange={(e) => setQ(e.target.value)} /></Field>
          <div style={{ display: 'flex', alignItems: 'flex-end' }}>
            <label className="checkbox"><input type="checkbox" checked={onlyLow} onChange={(e) => setOnlyLow(e.target.checked)} /> فقط کالاهای زیر حداقل موجودی</label>
          </div>
          <div className="row end">
            <button className="btn btn-sm" onClick={() => exportCSV('inventory.csv', ['کالا', 'بارکد', 'واحد', 'موجودی', 'بهای تمام‌شده', 'ارزش'], view.map((r) => [r.name, r.barcode, r.unit, r.stock, r.cost, r.value]))}>خروجی CSV</button>
            <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش موجودی انبار', 'تا تاریخ ' + todayJ(), ['کالا', 'واحد', 'موجودی', 'بهای تمام‌شده', 'ارزش (تومان)'], view.map((r) => [r.name, r.unit, qty(r.stock), money(r.cost), money(r.value)]), { shop_name: '' }, `ارزش کل موجودی: ${money(totalValue)} تومان`)}>چاپ / PDF</button>
          </div>
        </div>
      </Card>
      <Card title={`موجودی کالاها (${view.length})`}>
        {loading ? <Spinner /> : view.length === 0 ? <Empty text="کالایی پیدا نشد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>کالا</th><th>بارکد</th><th>گروه</th><th>واحد</th><th className="num">موجودی</th><th className="num">حداقل</th><th className="num">بهای تمام‌شده</th><th className="num">ارزش</th><th className="num">قیمت فروش</th></tr></thead>
              <tbody>
                {view.map((r) => (
                  <tr key={r.product_id}>
                    <td><b>{r.name}</b> {r.low && <span className="badge amber">کمبود</span>}</td>
                    <td className="mono" dir="ltr">{r.barcode || '—'}</td>
                    <td>{r.category_name || '—'}</td>
                    <td>{r.unit}</td>
                    <td className="num">{qty(r.stock)}</td>
                    <td className="num">{qty(r.min_stock)}</td>
                    <td className="num">{money(r.cost)}</td>
                    <td className="num">{money(r.value)}</td>
                    <td className="num">{money(r.price)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  )
}

function CardTab({ warehouses }: { warehouses: any[] }) {
  const toast = useToast()
  const [q, setQ] = useState('')
  const [products, setProducts] = useState<any[]>([])
  const [pid, setPid] = useState(0)
  const [wh, setWh] = useState(0)
  const [data, setData] = useState<any>(null)
  useEffect(() => {
    const t = setTimeout(() => { api('/api/products?limit=30' + (q ? '&q=' + encodeURIComponent(q) : '')).then(setProducts).catch(() => {}) }, 200)
    return () => clearTimeout(t)
  }, [q])
  const load = async (productId: number) => {
    if (!productId) return
    try { setData(await api(`/api/inventory/card?product_id=${productId}${wh ? '&warehouse_id=' + wh : ''}`)) } catch (e: any) { toast(e.message, 'err') }
  }
  useEffect(() => { if (pid) load(pid) }, [pid, wh])
  return (
    <>
      <Card>
        <div className="form-grid">
          <Field label="انتخاب کالا">
            <select className="select" value={pid} onChange={(e) => setPid(Number(e.target.value))}>
              <option value={0}>کالا را انتخاب کنید</option>
              {products.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </Field>
          <Field label="جست‌وجوی کالا"><input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder="نام کالا…" /></Field>
          <Field label="انبار">
            <select className="select" value={wh} onChange={(e) => setWh(Number(e.target.value))}>
              <option value={0}>همه انبارها</option>
              {warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
            </select>
          </Field>
        </div>
      </Card>
      {data && (
        <Card title={`کاردکس: ${data.product.name}`} actions={<span className="badge green">مانده فعلی: {qty(data.balance)} {data.product.unit}</span>}>
          {data.moves.length === 0 ? <Empty text="گردشی ثبت نشده است." /> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>تاریخ</th><th>انبار</th><th>شرح</th><th className="num">ورود</th><th className="num">خروج</th><th className="num">بهای واحد</th><th className="num">مانده</th></tr></thead>
                <tbody>
                  {data.moves.map((m: any) => (
                    <tr key={m.id}>
                      <td className="mono">{m.date}</td>
                      <td>{m.warehouse}</td>
                      <td>{m.note || m.ref_type}</td>
                      <td className="num">{m.qty > 0 ? qty(m.qty) : ''}</td>
                      <td className="num">{m.qty < 0 ? qty(-m.qty) : ''}</td>
                      <td className="num">{money(m.cost)}</td>
                      <td className="num"><b>{qty(m.balance)}</b></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </>
  )
}

function TransfersTab({ warehouses, canEdit }: { warehouses: any[]; canEdit: boolean }) {
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [modal, setModal] = useState(false)
  const load = async () => { try { setRows(await api('/api/transfers')) } catch (e: any) { toast(e.message, 'err') } }
  useEffect(() => { load() }, [])
  return (
    <>
      <Card title={`انتقال‌های بین انبارها (${rows.length})`} actions={canEdit ? <button className="btn btn-sm btn-primary" onClick={() => setModal(true)}>انتقال جدید</button> : undefined}>
        {rows.length === 0 ? <Empty text="انتقالی ثبت نشده است." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>تاریخ</th><th>از انبار</th><th>به انبار</th><th>اقلام</th><th>توضیح</th><th /></tr></thead>
              <tbody>
                {rows.map((t) => (
                  <tr key={t.id}>
                    <td className="mono" dir="ltr">{t.number}</td>
                    <td className="mono">{t.date}</td>
                    <td>{t.from_name}</td>
                    <td>{t.to_name}</td>
                    <td>{t.items.map((it: any) => `${it.name} (${qty(it.qty)})`).join('، ')}</td>
                    <td>{t.note || '—'}</td>
                    <td>{canEdit && <button className="btn btn-sm btn-ghost" onClick={async () => {
                      if (!window.confirm('این انتقال حذف و برگشت داده شود؟')) return
                      try { await api('/api/transfers/' + t.id, { method: 'DELETE' }); toast('انتقال برگشت داده شد', 'ok'); load() } catch (e: any) { toast(e.message, 'err') }
                    }}>حذف و برگشت</button>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {modal && <TransferModal warehouses={warehouses} onClose={() => setModal(false)} onDone={() => { setModal(false); load() }} />}
    </>
  )
}

function TransferModal({ warehouses, onClose, onDone }: any) {
  const toast = useToast()
  const [date, setDate] = useState(todayJ())
  const [from, setFrom] = useState(warehouses[0]?.id || 0)
  const [to, setTo] = useState(warehouses[1]?.id || 0)
  const [note, setNote] = useState('')
  const [products, setProducts] = useState<any[]>([])
  const [pid, setPid] = useState(0)
  const [items, setItems] = useState<any[]>([])
  const [busy, setBusy] = useState(false)
  useEffect(() => { api('/api/products?limit=100').then((ps) => setProducts(ps.filter((p: any) => p.kind === 'goods'))).catch(() => {}) }, [])
  const add = () => {
    const p = products.find((x) => x.id === pid)
    if (!p) return
    if (items.find((x) => x.product_id === p.id)) { toast('این کالا قبلاً اضافه شده است', 'info'); return }
    setItems([...items, { product_id: p.id, name: p.name, stock: p.stock, unit: p.unit, qty: 1 }])
  }
  const submit = async () => {
    if (from === to) { toast('انبار مبدأ و مقصد باید متفاوت باشند', 'err'); return }
    setBusy(true)
    try {
      await api('/api/transfers', { method: 'POST', body: { date, from_warehouse_id: from, to_warehouse_id: to, note, items: items.map((it) => ({ product_id: it.product_id, qty: it.qty })) } })
      toast('انتقال ثبت شد', 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title="انتقال بین انبارها" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy || !items.length} onClick={submit}>ثبت انتقال</button></>}>
      <div className="form-grid">
        <Field label="تاریخ"><DateInput value={date} onChange={setDate} /></Field>
        <Field label="از انبار" required>
          <select className="select" value={from} onChange={(e) => setFrom(Number(e.target.value))}>{warehouses.map((w: any) => <option key={w.id} value={w.id}>{w.name}</option>)}</select>
        </Field>
        <Field label="به انبار" required>
          <select className="select" value={to} onChange={(e) => setTo(Number(e.target.value))}>{warehouses.map((w: any) => <option key={w.id} value={w.id}>{w.name}</option>)}</select>
        </Field>
      </div>
      <div style={{ height: 8 }} />
      <div className="row">
        <select className="select grow" value={pid} onChange={(e) => setPid(Number(e.target.value))}>
          <option value={0}>انتخاب کالا برای انتقال…</option>
          {products.map((p) => <option key={p.id} value={p.id}>{p.name} (موجودی کل {qty(p.stock)})</option>)}
        </select>
        <button className="btn" onClick={add}>افزودن</button>
      </div>
      <div style={{ height: 8 }} />
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>کالا</th><th className="num">موجودی کل</th><th className="num">تعداد انتقال</th><th /></tr></thead>
          <tbody>
            {items.map((it, i) => (
              <tr key={it.product_id}>
                <td>{it.name}</td><td className="num">{qty(it.stock)} {it.unit}</td>
                <td className="num"><input className="qty-input" type="number" min={0} step="any" value={it.qty} onChange={(e) => setItems(items.map((x, j) => j === i ? { ...x, qty: Number(e.target.value) || 0 } : x))} dir="ltr" /></td>
                <td><button className="btn-icon" onClick={() => setItems(items.filter((_, j) => j !== i))}>×</button></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div style={{ height: 8 }} />
      <Field label="توضیحات"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} /></Field>
    </Modal>
  )
}

function AdjustTab({ warehouses, canEdit }: { warehouses: any[]; canEdit: boolean }) {
  const toast = useToast()
  const [products, setProducts] = useState<any[]>([])
  const [q, setQ] = useState('')
  const [pid, setPid] = useState(0)
  const [wh, setWh] = useState(warehouses[0]?.id || 0)
  const [current, setCurrent] = useState<number | null>(null)
  const [counted, setCounted] = useState('')
  const [date, setDate] = useState(todayJ())
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    const t = setTimeout(() => { api('/api/products?limit=30&q=' + encodeURIComponent(q)).then((ps) => setProducts(ps.filter((p: any) => p.kind === 'goods'))).catch(() => {}) }, 200)
    return () => clearTimeout(t)
  }, [q])
  useEffect(() => {
    if (!pid) { setCurrent(null); return }
    api(`/api/inventory/card?product_id=${pid}${wh ? '&warehouse_id=' + wh : ''}`).then((d) => setCurrent(d.balance)).catch(() => setCurrent(null))
  }, [pid, wh])
  const diff = current === null || counted === '' ? null : Number(counted) - current
  const submit = async () => {
    setBusy(true)
    try {
      await api('/api/inventory/adjust', { method: 'POST', body: { product_id: pid, warehouse_id: wh, qty: Number(counted), date, note } })
      toast('موجودی اصلاح شد', 'ok'); setCounted(''); setNote('')
      const d = await api(`/api/inventory/card?product_id=${pid}${wh ? '&warehouse_id=' + wh : ''}`)
      setCurrent(d.balance)
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Card title="اصلاح موجودی (شمارش انبار)">
      {!canEdit && <div className="warn-note" style={{ marginBottom: 10 }}>فقط مدیر یا انباردار می‌تواند موجودی را اصلاح کند.</div>}
      <div className="form-grid">
        <Field label="جست‌وجوی کالا"><input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder="نام کالا…" /></Field>
        <Field label="کالا" required>
          <select className="select" value={pid} onChange={(e) => setPid(Number(e.target.value))}>
            <option value={0}>انتخاب کنید</option>
            {products.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </select>
        </Field>
        <Field label="انبار" required>
          <select className="select" value={wh} onChange={(e) => setWh(Number(e.target.value))}>{warehouses.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}</select>
        </Field>
        <Field label="موجودی فعلی سیستم">{current === null ? '—' : <b>{qty(current)}</b>}</Field>
        <Field label="موجودی شمارش‌شده واقعی" required><input className="input" type="number" min={0} step="any" value={counted} onChange={(e) => setCounted(e.target.value)} dir="ltr" /></Field>
        <Field label="تاریخ"><DateInput value={date} onChange={setDate} /></Field>
        <div className="span-2"><Field label="توضیح"><input className="input" value={note} onChange={(e) => setNote(e.target.value)} placeholder="مثلاً شمارش پایان ماه" /></Field></div>
      </div>
      {diff !== null && diff !== 0 && <div className="warn-note" style={{ marginTop: 10 }}>مغایرت: {diff > 0 ? 'مازاد ' : 'کسری '}{qty(Math.abs(diff))} {diff > 0 ? '(ثبت به عنوان درآمد متفرقه)' : '(ثبت به عنوان هزینه متفرقه)'}</div>}
      <div className="row end" style={{ marginTop: 12 }}>
        <button className="btn btn-primary" disabled={!canEdit || busy || !pid || counted === '' || diff === 0} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت اصلاح موجودی'}</button>
      </div>
    </Card>
  )
}

function WarehousesTab({ warehouses, reload, canEdit }: any) {
  const toast = useToast()
  const [name, setName] = useState('')
  const [editing, setEditing] = useState<any>(null)
  return (
    <Card title="انبارها" actions={canEdit && (
      <div className="row">
        <input className="input" style={{ width: 200 }} placeholder="نام انبار جدید" value={name} onChange={(e) => setName(e.target.value)} />
        <button className="btn btn-sm btn-primary" disabled={!name.trim()} onClick={async () => {
          try { await api('/api/warehouses', { method: 'POST', body: { name } }); setName(''); reload(); toast('انبار ساخته شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
        }}>افزودن انبار</button>
      </div>
    )}>
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>نام انبار</th><th>وضعیت</th><th /></tr></thead>
          <tbody>
            {warehouses.map((w: any) => (
              <tr key={w.id}>
                <td>{editing?.id === w.id ? <input className="input" value={editing.name} onChange={(e) => setEditing({ ...editing, name: e.target.value })} /> : <b>{w.name}</b>}</td>
                <td>{w.is_default ? <span className="badge green">پیش‌فرض</span> : <span className="badge">عادی</span>}</td>
                <td>{canEdit && <div className="row">
                  {editing?.id === w.id ? (
                    <button className="btn btn-sm btn-primary" onClick={async () => {
                      try { await api('/api/warehouses/' + w.id, { method: 'PUT', body: { name: editing.name } }); setEditing(null); reload() } catch (e: any) { toast(e.message, 'err') }
                    }}>ذخیره</button>
                  ) : <button className="btn btn-sm" onClick={() => setEditing({ id: w.id, name: w.name })}>تغییر نام</button>}
                  {!w.is_default && <button className="btn btn-sm btn-ghost" onClick={async () => {
                    if (!window.confirm(`انبار «${w.name}» حذف شود؟`)) return
                    try { await api('/api/warehouses/' + w.id, { method: 'DELETE' }); reload(); toast('انبار حذف شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
                  }}>حذف</button>}
                </div>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  )
}
