import { useCallback, useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, Empty, Field, Modal, Page, Spinner, Tabs, fmt, money, qty, useToast } from '../ui'

type Cat = { id: number; name: string; parent_id: number }
type Variant = { id?: number; product_id?: number; name: string; barcode: string; price_retail: number; price_wholesale: number }

function buildTree(cats: Cat[]) {
  const out: { cat: Cat; depth: number }[] = []
  const children = (pid: number) => cats.filter((c) => c.parent_id === pid).sort((a, b) => a.name.localeCompare(b.name))
  const walk = (pid: number, depth: number) => {
    for (const c of children(pid)) { out.push({ cat: c, depth }); walk(c.id, depth + 1) }
  }
  walk(0, 0)
  return out
}

export default function Products() {
  const { user, readOnly } = useApp()
  const canEdit = !readOnly && (user.role === 'admin' || user.role === 'warehouse')
  const toast = useToast()
  const [tab, setTab] = useState('list')
  const [products, setProducts] = useState<any[]>([])
  const [cats, setCats] = useState<Cat[]>([])
  const [loading, setLoading] = useState(true)
  const [q, setQ] = useState('')
  const [catFilter, setCatFilter] = useState(0)
  const [showAll, setShowAll] = useState(false)
  const [editing, setEditing] = useState<any>(null)
  const [catModal, setCatModal] = useState<any>(null)
  const [serials, setSerials] = useState<any[]>([])
  const [serialStatus, setSerialStatus] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const p = new URLSearchParams({ limit: '1000' })
      if (q) p.set('q', q)
      if (catFilter) p.set('category', String(catFilter))
      if (showAll) p.set('all', '1')
      const [ps, cs] = await Promise.all([api('/api/products?' + p.toString()), api('/api/categories')])
      setProducts(ps); setCats(cs)
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [q, catFilter, showAll])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const loadSerials = useCallback(async () => {
    try { setSerials(await api('/api/serials?' + (serialStatus ? 'status=' + serialStatus : ''))) } catch (e: any) { toast(e.message, 'err') }
  }, [serialStatus])
  useEffect(() => { if (tab === 'serials') loadSerials() }, [tab, loadSerials])

  const tree = useMemo(() => buildTree(cats), [cats])

  const delProduct = async (p: any) => {
    if (!window.confirm(`کالای «${p.name}» حذف شود؟`)) return
    try { await api('/api/products/' + p.id, { method: 'DELETE' }); toast('کالا حذف شد', 'ok'); load() } catch (e: any) { toast(e.message, 'err') }
  }

  return (
    <Page title="کالاها و خدمات" subtitle="مدیریت کالا، گروه‌بندی درختی، تنوع، سریال و ورود از CSV"
      actions={canEdit && tab === 'list' ? <button className="btn btn-primary" onClick={() => setEditing({})}>کالای جدید</button> : undefined}>
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'list', label: 'کالاها' }, { key: 'cats', label: 'گروه‌بندی' }, { key: 'serials', label: 'سریال‌ها' }, { key: 'import', label: 'ورود از CSV' },
      ]} />

      {tab === 'list' && (
        <>
          <Card>
            <div className="form-grid">
              <Field label="جست‌وجو"><input className="input" placeholder="نام یا بارکد…" value={q} onChange={(e) => setQ(e.target.value)} /></Field>
              <Field label="گروه">
                <select className="select" value={catFilter} onChange={(e) => setCatFilter(Number(e.target.value))}>
                  <option value={0}>همه گروه‌ها</option>
                  {tree.map(({ cat, depth }) => <option key={cat.id} value={cat.id}>{'— '.repeat(depth)}{cat.name}</option>)}
                </select>
              </Field>
              <div style={{ display: 'flex', alignItems: 'flex-end' }}>
                <label className="checkbox"><input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.target.checked)} /> نمایش کالاهای غیرفعال</label>
              </div>
            </div>
          </Card>
          <Card title={`کالاها (${products.length})`}>
            {loading ? <Spinner /> : products.length === 0 ? <Empty text="کالایی ثبت نشده است." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>نام</th><th>بارکد</th><th>گروه</th><th>واحد</th><th className="num">قیمت خرده</th><th className="num">قیمت عمده</th><th className="num">بهای تمام‌شده</th><th className="num">موجودی</th><th>وضعیت</th><th /></tr></thead>
                  <tbody>
                    {products.map((p) => (
                      <tr key={p.id} className={!p.active ? 'voided' : ''}>
                        <td><b>{p.name}</b> {p.kind === 'service' && <span className="badge blue">خدمت</span>} {p.has_variants && <span className="badge">تنوع</span>} {p.track_serial && <span className="badge">سریال</span>}</td>
                        <td className="mono" dir="ltr">{p.barcode || '—'}</td>
                        <td>{p.category_name || '—'}</td>
                        <td>{p.unit}</td>
                        <td className="num">{money(p.price_retail)}</td>
                        <td className="num">{money(p.price_wholesale)}</td>
                        <td className="num">{money(p.cost)}</td>
                        <td className="num">{p.kind === 'goods' ? qty(p.stock) : '—'} {p.min_stock > 0 && p.kind === 'goods' && p.stock <= p.min_stock && <span className="badge amber">کم</span>}</td>
                        <td>{p.active ? <span className="badge green">فعال</span> : <span className="badge">غیرفعال</span>}</td>
                        <td>
                          <div className="row">
                            {canEdit && <button className="btn btn-sm" onClick={() => setEditing(p)}>ویرایش</button>}
                            {user.role === 'admin' && !readOnly && <button className="btn btn-sm btn-ghost" onClick={() => delProduct(p)}>حذف</button>}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      )}

      {tab === 'cats' && (
        <Card title="گروه‌بندی کالا" actions={canEdit ? <button className="btn btn-sm btn-primary" onClick={() => setCatModal({ name: '', parent_id: 0 })}>گروه جدید</button> : undefined}>
          {tree.length === 0 ? <Empty text="گروهی ساخته نشده است." /> : tree.map(({ cat, depth }) => (
            <div key={cat.id} className="tree-row">
              <span style={{ width: depth * 20 }} />
              <span className="grow">{cat.name}</span>
              {canEdit && <>
                <button className="btn btn-sm" onClick={() => setCatModal({ ...cat })}>ویرایش</button>
                <button className="btn btn-sm btn-ghost" onClick={async () => {
                  if (!window.confirm(`گروه «${cat.name}» حذف شود؟`)) return
                  try { await api('/api/categories/' + cat.id, { method: 'DELETE' }); load() } catch (e: any) { toast(e.message, 'err') }
                }}>حذف</button>
              </>}
            </div>
          ))}
        </Card>
      )}

      {tab === 'serials' && (
        <Card title="شماره سریال‌ها" actions={
          <select className="select" style={{ width: 'auto' }} value={serialStatus} onChange={(e) => setSerialStatus(e.target.value)}>
            <option value="">همه وضعیت‌ها</option><option value="in_stock">موجود در انبار</option><option value="sold">فروخته‌شده</option><option value="returned">برگشتی به تأمین‌کننده</option>
          </select>
        }>
          {serials.length === 0 ? <Empty text="سریالی ثبت نشده است." /> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>کالا</th><th>سریال</th><th>وضعیت</th></tr></thead>
                <tbody>
                  {serials.map((s) => (
                    <tr key={s.id}>
                      <td>{s.product_name}</td>
                      <td className="mono" dir="ltr">{s.serial}</td>
                      <td>{s.status === 'in_stock' ? <span className="badge green">موجود</span> : s.status === 'sold' ? <span className="badge amber">فروخته‌شده</span> : <span className="badge">برگشتی</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}

      {tab === 'import' && <ImportPanel canEdit={canEdit} onDone={load} />}

      {editing && <ProductModal product={editing} tree={tree} onClose={() => setEditing(null)} onDone={() => { setEditing(null); load() }} />}
      {catModal && (
        <Modal open title={catModal.id ? 'ویرایش گروه' : 'گروه جدید'} onClose={() => setCatModal(null)}
          footer={<>
            <button className="btn" onClick={() => setCatModal(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                const body = { id: catModal.id || 0, name: catModal.name, parent_id: catModal.parent_id || 0 }
                if (catModal.id) await api('/api/categories/' + catModal.id, { method: 'PUT', body })
                else await api('/api/categories', { method: 'POST', body })
                setCatModal(null); load(); toast('گروه ذخیره شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ذخیره</button>
          </>}>
          <div className="stack">
            <Field label="نام گروه" required><input className="input" autoFocus value={catModal.name} onChange={(e) => setCatModal({ ...catModal, name: e.target.value })} /></Field>
            <Field label="گروه والد">
              <select className="select" value={catModal.parent_id || 0} onChange={(e) => setCatModal({ ...catModal, parent_id: Number(e.target.value) })}>
                <option value={0}>بدون والد (گروه اصلی)</option>
                {tree.filter(({ cat }) => cat.id !== catModal.id).map(({ cat, depth }) => <option key={cat.id} value={cat.id}>{'— '.repeat(depth)}{cat.name}</option>)}
              </select>
            </Field>
          </div>
        </Modal>
      )}
    </Page>
  )
}

function ImportPanel({ canEdit, onDone }: { canEdit: boolean; onDone: () => void }) {
  const toast = useToast()
  const [csv, setCsv] = useState('')
  const [result, setResult] = useState<any>(null)
  const [busy, setBusy] = useState(false)
  const sample = 'name,price_retail,price_wholesale,unit,barcode,min_stock\nبرنج ایرانی,85000,80000,کیلو,6260001,10\nروغن آفتابگردان,120000,110000,عدد,6260002,5'
  const submit = async () => {
    setBusy(true)
    try {
      const r = await api('/api/import/products', { method: 'POST', body: { csv } })
      setResult(r); toast(`${fmt(r.imported)} کالا وارد شد`, 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Card title="ورود کالا از CSV">
      <div className="pill-note" style={{ marginBottom: 10 }}>
        ستون‌ها به ترتیب: نام، قیمت خرده‌فروشی، قیمت عمده‌فروشی، واحد، بارکد، حداقل موجودی. ردیف اول (عنوان) اختیاری است. فایل را با Excel بسازید و با «ذخیره به‌صورت CSV UTF-8» ذخیره کنید.
      </div>
      <input type="file" accept=".csv,text/csv" onChange={(e) => {
        const file = e.target.files?.[0]
        if (!file) return
        const rd = new FileReader()
        rd.onload = () => setCsv(String(rd.result || ''))
        rd.readAsText(file, 'utf-8')
      }} />
      <div style={{ height: 8 }} />
      <textarea className="textarea" dir="ltr" style={{ minHeight: 180, fontFamily: 'monospace', fontSize: 12 }} value={csv} onChange={(e) => setCsv(e.target.value)} placeholder={sample} />
      <div className="row" style={{ marginTop: 10 }}>
        <button className="btn btn-sm" onClick={() => setCsv(sample)}>قرار دادن نمونه</button>
        <span className="grow" />
        <button className="btn btn-primary" disabled={!canEdit || !csv.trim() || busy} onClick={submit}>{busy ? 'در حال ورود…' : 'ورود کالاها'}</button>
      </div>
      {result && (
        <div className="pill-note" style={{ marginTop: 10 }}>
          واردشده: {fmt(result.imported)} — ردشده: {fmt(result.skipped)}
          {(result.warnings || []).length > 0 && <ul style={{ margin: '6px 0 0', paddingInlineStart: 18 }}>{result.warnings.map((w: string, i: number) => <li key={i}>{w}</li>)}</ul>}
        </div>
      )}
    </Card>
  )
}

function ProductModal({ product, tree, onClose, onDone }: { product: any; tree: { cat: Cat; depth: number }[]; onClose: () => void; onDone: () => void }) {
  const { readOnly } = useApp()
  const toast = useToast()
  const isNew = !product.id
  const [f, setF] = useState<any>({
    name: product.name || '', barcode: product.barcode || '', category_id: product.category_id || 0,
    kind: product.kind || 'goods', unit: product.unit || 'عدد',
    price_retail: product.price_retail ?? 0, price_wholesale: product.price_wholesale ?? 0,
    min_stock: product.min_stock ?? 0, track_serial: !!product.track_serial, active: product.active !== false,
  })
  const [variants, setVariants] = useState<Variant[]>(product.variants || [])
  const [serials, setSerials] = useState<string[]>(product.serials || [])
  const [newSerial, setNewSerial] = useState('')
  const [busy, setBusy] = useState(false)
  const set = (k: string, v: any) => setF((x: any) => ({ ...x, [k]: v }))

  const save = async () => {
    if (!f.name.trim()) { toast('نام کالا الزامی است', 'err'); return }
    setBusy(true)
    try {
      const body = { ...f, variants: variants.map((v) => ({ ...v, price_retail: Number(v.price_retail) || 0, price_wholesale: Number(v.price_wholesale) || 0 })) }
      const saved = isNew ? await api('/api/products', { method: 'POST', body }) : await api('/api/products/' + product.id, { method: 'PUT', body })
      toast('کالا ذخیره شد', 'ok')
      if (isNew) { onDone(); return }
      setF({ ...f, id: saved.id })
      onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }

  const addSerial = async () => {
    const list = newSerial.split(/[,،\n]/).map((s) => s.trim()).filter(Boolean)
    if (!list.length) return
    try {
      const r = await api('/api/serials', { method: 'POST', body: { product_id: product.id, serials: list } })
      toast(`${fmt(r.added)} سریال افزوده شد`, 'ok'); setNewSerial(''); setSerials([...serials, ...list])
    } catch (e: any) { toast(e.message, 'err') }
  }
  const addQuickKey = async () => {
    try { await api('/api/quick-keys', { method: 'POST', body: { product_id: product.id, label: f.name } }); toast('به کلیدهای سریع صندوق اضافه شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
  }

  return (
    <Modal open title={isNew ? 'کالای جدید' : `ویرایش کالا: ${product.name}`} onClose={onClose} wide
      footer={<>
        <button className="btn" onClick={onClose}>بستن</button>
        {!isNew && !readOnly && <button className="btn" onClick={addQuickKey}>افزودن به کلیدهای سریع صندوق</button>}
        <button className="btn btn-primary" disabled={busy || readOnly} onClick={save}>{busy ? 'در حال ذخیره…' : 'ذخیره کالا'}</button>
      </>}>
      <div className="form-grid">
        <Field label="نام کالا / خدمت" required><input className="input" autoFocus value={f.name} onChange={(e) => set('name', e.target.value)} /></Field>
        <Field label="بارکد"><input className="input" value={f.barcode} onChange={(e) => set('barcode', e.target.value)} dir="ltr" /></Field>
        <Field label="نوع">
          <select className="select" value={f.kind} onChange={(e) => set('kind', e.target.value)}>
            <option value="goods">کالای فیزیکی</option><option value="service">خدمت</option>
          </select>
        </Field>
        <Field label="گروه">
          <select className="select" value={f.category_id} onChange={(e) => set('category_id', Number(e.target.value))}>
            <option value={0}>بدون گروه</option>
            {tree.map(({ cat, depth }) => <option key={cat.id} value={cat.id}>{'— '.repeat(depth)}{cat.name}</option>)}
          </select>
        </Field>
        <Field label="واحد اندازه‌گیری"><input className="input" value={f.unit} onChange={(e) => set('unit', e.target.value)} placeholder="عدد، کیلو، متر…" /></Field>
        <Field label="حداقل موجودی (هشدار)"><input className="input" type="number" min={0} value={f.min_stock} onChange={(e) => set('min_stock', Number(e.target.value) || 0)} dir="ltr" /></Field>
        <Field label="قیمت خرده‌فروشی (تومان)"><input className="input" type="number" min={0} value={f.price_retail} onChange={(e) => set('price_retail', Number(e.target.value) || 0)} dir="ltr" /></Field>
        <Field label="قیمت عمده‌فروشی (تومان)"><input className="input" type="number" min={0} value={f.price_wholesale} onChange={(e) => set('price_wholesale', Number(e.target.value) || 0)} dir="ltr" /></Field>
        <div className="stack" style={{ justifyContent: 'flex-end', paddingBottom: 6 }}>
          <label className="checkbox"><input type="checkbox" checked={f.track_serial} onChange={(e) => set('track_serial', e.target.checked)} /> ردیابی با شماره سریال</label>
          {!isNew && <label className="checkbox"><input type="checkbox" checked={f.active} onChange={(e) => set('active', e.target.checked)} /> کالا فعال است</label>}
        </div>
      </div>

      <div className="divider" />
      <div className="row between">
        <h3>تنوع‌ها (سایز، رنگ و…)</h3>
        <button className="btn btn-sm" onClick={() => setVariants([...variants, { name: '', barcode: '', price_retail: Number(f.price_retail) || 0, price_wholesale: Number(f.price_wholesale) || 0 }])}>افزودن تنوع</button>
      </div>
      {variants.length === 0 ? <p className="muted">تنوعی تعریف نشده است.</p> : (
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>نام تنوع</th><th>بارکد</th><th className="num">قیمت خرده</th><th className="num">قیمت عمده</th><th /></tr></thead>
            <tbody>
              {variants.map((v, i) => (
                <tr key={i}>
                  <td><input className="input" value={v.name} onChange={(e) => setVariants(variants.map((x, j) => j === i ? { ...x, name: e.target.value } : x))} placeholder="مثلاً قرمز / سایز ۴۲" /></td>
                  <td><input className="input" dir="ltr" value={v.barcode} onChange={(e) => setVariants(variants.map((x, j) => j === i ? { ...x, barcode: e.target.value } : x))} /></td>
                  <td><input className="price-input" type="number" dir="ltr" value={v.price_retail} onChange={(e) => setVariants(variants.map((x, j) => j === i ? { ...x, price_retail: Number(e.target.value) || 0 } : x))} /></td>
                  <td><input className="price-input" type="number" dir="ltr" value={v.price_wholesale} onChange={(e) => setVariants(variants.map((x, j) => j === i ? { ...x, price_wholesale: Number(e.target.value) || 0 } : x))} /></td>
                  <td><button className="btn-icon" onClick={async () => {
                    if (v.id) { try { await api('/api/variants/' + v.id, { method: 'DELETE' }) } catch { /* ignore */ } }
                    setVariants(variants.filter((_, j) => j !== i))
                  }}>×</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {!isNew && f.track_serial && (
        <>
          <div className="divider" />
          <h3>شماره سریال‌های ثبت‌شده ({serials.length})</h3>
          <div className="row" style={{ margin: '8px 0' }}>
            <input className="input grow" dir="ltr" placeholder="شماره سریال‌ها را با کاما جدا کنید" value={newSerial} onChange={(e) => setNewSerial(e.target.value)} />
            <button className="btn" onClick={addSerial}>افزودن سریال</button>
          </div>
          {serials.length > 0 && <div className="row">{serials.map((s, i) => <span key={i} className="badge" dir="ltr">{s}</span>)}</div>}
        </>
      )}
    </Modal>
  )
}
