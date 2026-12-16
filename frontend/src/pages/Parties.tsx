import { useCallback, useEffect, useState } from 'react'
import { api, CHEQUE_STATUS, METHOD_LABELS } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, Tabs, fmt, money, useToast } from '../ui'
import { addDaysJ, todayJ } from '../jalali'

export default function Parties() {
  const [tab, setTab] = useState('customers')
  return (
    <Page title="مشتریان و تأمین‌کنندگان" subtitle="حساب مشتریان، بدهی، چک، اقساط و پرداخت‌ها">
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'customers', label: 'مشتریان' }, { key: 'suppliers', label: 'تأمین‌کنندگان' }, { key: 'cheques', label: 'چک‌ها' }, { key: 'installments', label: 'اقساط' },
      ]} />
      {tab === 'customers' && <PartyList kind="customer" />}
      {tab === 'suppliers' && <PartyList kind="supplier" />}
      {tab === 'cheques' && <ChequesTab />}
      {tab === 'installments' && <InstallmentsTab />}
    </Page>
  )
}

function PartyList({ kind }: { kind: 'customer' | 'supplier' }) {
  const { user, readOnly } = useApp()
  const toast = useToast()
  const base = kind === 'customer' ? '/api/customers' : '/api/suppliers'
  const partner = kind === 'customer' ? 'suppliers' : 'customers'
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [q, setQ] = useState('')
  const [all, setAll] = useState(false)
  const [edit, setEdit] = useState<any>(null)
  const [statement, setStatement] = useState<any>(null)
  const [pay, setPay] = useState<any>(null)
  const [importOpen, setImportOpen] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try { setRows(await api(base + '?' + new URLSearchParams({ ...(q ? { q } : {}), ...(all ? { all: '1' } : {}) }))) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [q, all, base])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const openStatement = async (id: number) => {
    try {
      const r = await api(`${base}/${id}/statement`)
      // statement endpoint for suppliers lives at /api/suppliers/{id}/statement; customers likewise
      setStatement(r)
    } catch (e: any) { toast(e.message, 'err') }
  }

  const canWrite = !readOnly && ['admin', 'cashier', 'accountant', 'warehouse'].includes(user.role)
  return (
    <>
      <Card>
        <div className="row">
          <input className="input" style={{ maxWidth: 280 }} placeholder="جست‌وجوی نام یا تلفن…" value={q} onChange={(e) => setQ(e.target.value)} />
          <label className="checkbox"><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> نمایش غیرفعال‌ها</label>
          <span className="grow" />
          {kind === 'customer' && canWrite && <button className="btn btn-sm" onClick={() => setImportOpen(true)}>ورود از CSV</button>}
          {kind === 'customer' && canWrite && <button className="btn btn-sm" onClick={() => setPay({})}>دریافت از مشتری</button>}
          {kind === 'supplier' && canWrite && <button className="btn btn-sm" onClick={() => setPay({})}>پرداخت به تأمین‌کننده</button>}
          {canWrite && <button className="btn btn-sm btn-primary" onClick={() => setEdit({})}>{kind === 'customer' ? 'مشتری جدید' : 'تأمین‌کننده جدید'}</button>}
        </div>
      </Card>
      <Card title={`${kind === 'customer' ? 'مشتریان' : 'تأمین‌کنندگان'} (${rows.length})`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="رکوردی ثبت نشده است." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>نام</th><th>تلفن</th><th>نشانی</th><th className="num">{kind === 'customer' ? 'بدهی مشتری' : 'بدهی ما'}</th><th>وضعیت</th><th /></tr></thead>
              <tbody>
                {rows.map((p) => (
                  <tr key={p.id} className={!p.active ? 'voided' : ''}>
                    <td><b>{p.name}</b></td>
                    <td className="mono" dir="ltr">{p.phone || '—'}</td>
                    <td>{p.address || '—'}</td>
                    <td className="num">{p.balance > 0 ? <b>{money(p.balance)}</b> : money(p.balance)}</td>
                    <td>{p.active ? <span className="badge green">فعال</span> : <span className="badge">غیرفعال</span>}</td>
                    <td>
                      <div className="row">
                        <button className="btn btn-sm" onClick={() => openStatement(p.id)}>صورتحساب</button>
                        {canWrite && p.active && <button className="btn btn-sm" onClick={() => setPay({ partyId: p.id })}>{kind === 'customer' ? 'دریافت' : 'پرداخت'}</button>}
                        {canWrite && <button className="btn btn-sm" onClick={() => setEdit(p)}>ویرایش</button>}
                        {user.role === 'admin' && !readOnly && <button className="btn btn-sm btn-ghost" onClick={async () => {
                          if (!window.confirm(`«${p.name}» حذف شود؟`)) return
                          try { await api(base + '/' + p.id, { method: 'DELETE' }); load() } catch (e: any) { toast(e.message, 'err') }
                        }}>حذف</button>}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {edit && <PartyModal kind={kind} party={edit} onClose={() => setEdit(null)} onDone={() => { setEdit(null); load() }} />}
      {statement && <StatementModal data={statement} kind={kind} onClose={() => { setStatement(null); load() }} />}
      {pay && <PaymentModal kind={kind === 'customer' ? 'receipt' : 'payment'} fixedPartyId={pay.partyId} onClose={() => setPay(null)} onDone={() => { setPay(null); load() }} />}
      {importOpen && <ImportCustomers onClose={() => setImportOpen(false)} onDone={() => { setImportOpen(false); load() }} />}
      <span style={{ display: 'none' }}>{partner}</span>
    </>
  )
}

function PartyModal({ kind, party, onClose, onDone }: any) {
  const toast = useToast()
  const [f, setF] = useState({ name: party.name || '', phone: party.phone || '', address: party.address || '', note: party.note || '', active: party.active !== false })
  const [busy, setBusy] = useState(false)
  const save = async () => {
    if (!f.name.trim()) { toast('نام الزامی است', 'err'); return }
    setBusy(true)
    try {
      const base = kind === 'customer' ? '/api/customers' : '/api/suppliers'
      if (party.id) await api(base + '/' + party.id, { method: 'PUT', body: { ...f, id: party.id } })
      else await api(base, { method: 'POST', body: f })
      toast('ذخیره شد', 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title={party.id ? 'ویرایش' : kind === 'customer' ? 'مشتری جدید' : 'تأمین‌کننده جدید'} onClose={onClose}
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={save}>ذخیره</button></>}>
      <div className="stack">
        <Field label="نام" required><input className="input" autoFocus value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
        <div className="form-grid two">
          <Field label="تلفن"><input className="input" dir="ltr" value={f.phone} onChange={(e) => setF({ ...f, phone: e.target.value })} /></Field>
          <Field label="نشانی"><input className="input" value={f.address} onChange={(e) => setF({ ...f, address: e.target.value })} /></Field>
        </div>
        <Field label="یادداشت"><textarea className="textarea" value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} /></Field>
        {party.id && <label className="checkbox"><input type="checkbox" checked={f.active} onChange={(e) => setF({ ...f, active: e.target.checked })} /> فعال است</label>}
      </div>
    </Modal>
  )
}

function StatementModal({ data, kind, onClose }: any) {
  const p = data.party
  return (
    <Modal open title={`صورتحساب ${p.name}`} onClose={onClose} wide
      footer={<button className="btn" onClick={onClose}>بستن</button>}>
      <div className="row between" style={{ marginBottom: 10 }}>
        <div><span className="muted">تلفن: </span>{p.phone || '—'} <span className="muted" style={{ marginInlineStart: 10 }}>نشانی: </span>{p.address || '—'}</div>
        <span className={'badge ' + (p.balance > 0 ? 'amber' : 'green')}>{kind === 'customer' ? 'مانده بدهی: ' : 'مانده بدهی ما: '}<b>{money(Math.abs(p.balance))}</b> تومان</span>
      </div>
      <h3>گردش حساب</h3>
      {data.ledger.length === 0 ? <Empty text="گردشی ثبت نشده است." /> : (
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>تاریخ</th><th>شرح</th><th className="num">{kind === 'customer' ? 'بدهکار' : 'بدهکار (پرداخت ما)'}</th><th className="num">{kind === 'customer' ? 'بستانکار (دریافت)' : 'بستانکار (خرید)'}</th><th className="num">مانده</th></tr></thead>
            <tbody>
              {data.ledger.map((x: any) => (
                <tr key={x.id}><td className="mono">{x.date}</td><td>{x.description}</td><td className="num">{money(x.debit)}</td><td className="num">{money(x.credit)}</td><td className="num"><b>{money(x.balance)}</b></td></tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {data.installments && data.installments.length > 0 && (
        <>
          <h3 style={{ marginTop: 14 }}>اقساط</h3>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>فاکتور</th><th>سررسید</th><th className="num">مبلغ</th><th className="num">پرداخت‌شده</th><th>وضعیت</th></tr></thead>
              <tbody>{data.installments.map((x: any) => (
                <tr key={x.id}><td className="mono" dir="ltr">{x.sale_number}</td><td className="mono">{x.due_date}</td><td className="num">{money(x.amount)}</td><td className="num">{money(x.paid_amount)}</td>
                  <td>{x.status === 'paid' ? <span className="badge green">تسویه</span> : x.status === 'partial' ? <span className="badge amber">ناقص</span> : x.due_date < todayJ() ? <span className="badge red">سررسیدشده</span> : <span className="badge">در انتظار</span>}</td></tr>
              ))}</tbody>
            </table>
          </div>
        </>
      )}
      {data.cheques.length > 0 && (
        <>
          <h3 style={{ marginTop: 14 }}>چک‌ها</h3>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>بانک</th><th>سررسید</th><th className="num">مبلغ</th><th>نوع</th><th>وضعیت</th></tr></thead>
              <tbody>{data.cheques.map((c: any) => (
                <tr key={c.id}><td className="mono" dir="ltr">{c.number}</td><td>{c.bank}</td><td className="mono">{c.due_date}</td><td className="num">{money(c.amount)}</td><td>{c.direction === 'received' ? 'دریافتی' : 'پرداختنی'}</td><td>{CHEQUE_STATUS[c.status]}</td></tr>
              ))}</tbody>
            </table>
          </div>
        </>
      )}
      {data.payments.length > 0 && (
        <>
          <h3 style={{ marginTop: 14 }}>دریافت‌ها و پرداخت‌ها</h3>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>تاریخ</th><th>نوع</th><th>روش</th><th className="num">مبلغ</th><th>توضیح</th></tr></thead>
              <tbody>{data.payments.map((x: any) => (
                <tr key={x.id}><td className="mono">{x.date}</td><td>{x.kind === 'receipt' ? 'دریافت' : 'پرداخت'}</td><td>{METHOD_LABELS[x.method] || x.method}</td><td className="num">{money(x.amount)}</td><td>{x.description}</td></tr>
              ))}</tbody>
            </table>
          </div>
        </>
      )}
    </Modal>
  )
}

export function PaymentModal({ kind, fixedPartyId, onClose, onDone }: { kind: 'receipt' | 'payment'; fixedPartyId?: number; onClose: () => void; onDone: () => void }) {
  const toast = useToast()
  const isReceipt = kind === 'receipt'
  const [parties, setParties] = useState<any[]>([])
  const [partyId, setPartyId] = useState(fixedPartyId || 0)
  const [f, setF] = useState({ amount: '', method: 'cash', date: todayJ(), description: '', cheque_number: '', cheque_bank: '', cheque_due_date: addDaysJ(todayJ(), 30) })
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    api(isReceipt ? '/api/customers' : '/api/suppliers').then(setParties).catch(() => {})
  }, [isReceipt])
  const selected = parties.find((p) => p.id === partyId)
  const submit = async () => {
    if (!partyId) { toast('طرف حساب را انتخاب کنید', 'err'); return }
    if (!(Number(f.amount) > 0)) { toast('مبلغ را وارد کنید', 'err'); return }
    setBusy(true)
    try {
      await api('/api/payments', {
        method: 'POST', body: {
          kind, party_type: isReceipt ? 'customer' : 'supplier', party_id: partyId, amount: Number(f.amount), method: f.method,
          date: f.date, description: f.description, cheque_number: f.cheque_number, cheque_bank: f.cheque_bank, cheque_due_date: f.cheque_due_date,
        },
      })
      toast('ثبت شد', 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title={isReceipt ? 'دریافت از مشتری' : 'پرداخت به تأمین‌کننده'} onClose={onClose}
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت'}</button></>}>
      <div className="stack">
        <Field label={isReceipt ? 'مشتری' : 'تأمین‌کننده'} required>
          <select className="select" value={partyId} disabled={!!fixedPartyId} onChange={(e) => setPartyId(Number(e.target.value))}>
            <option value={0}>انتخاب کنید</option>
            {parties.map((p) => <option key={p.id} value={p.id}>{p.name}{p.balance > 0 ? ` (مانده ${money(p.balance)})` : ''}</option>)}
          </select>
        </Field>
        {selected && selected.balance > 0 && !isReceipt && <div className="pill-note">مانده بدهی ما به این تأمین‌کننده: {money(selected.balance)} تومان</div>}
        <div className="form-grid two">
          <Field label="مبلغ (تومان)" required><input className="input" type="number" min={0} autoFocus value={f.amount} onChange={(e) => setF({ ...f, amount: e.target.value })} dir="ltr" /></Field>
          <Field label="روش">
            <select className="select" value={f.method} onChange={(e) => setF({ ...f, method: e.target.value })}>
              <option value="cash">نقدی</option><option value="card">کارتخوان</option><option value="cheque">چک</option>
            </select>
          </Field>
          <Field label="تاریخ"><DateInput value={f.date} onChange={(v) => setF({ ...f, date: v })} /></Field>
          <Field label="توضیحات"><input className="input" value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></Field>
        </div>
        {f.method === 'cheque' && (
          <div className="form-grid">
            <Field label="شماره چک" required><input className="input" dir="ltr" value={f.cheque_number} onChange={(e) => setF({ ...f, cheque_number: e.target.value })} /></Field>
            <Field label="بانک"><input className="input" value={f.cheque_bank} onChange={(e) => setF({ ...f, cheque_bank: e.target.value })} /></Field>
            <Field label="سررسید چک" required><DateInput value={f.cheque_due_date} onChange={(v) => setF({ ...f, cheque_due_date: v })} /></Field>
          </div>
        )}
      </div>
    </Modal>
  )
}

function ChequesTab() {
  const { readOnly } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [f, setF] = useState({ status: '', direction: '', from: '', to: '' })
  const load = useCallback(async () => {
    setLoading(true)
    try {
      const p = new URLSearchParams()
      Object.entries(f).forEach(([k, v]) => { if (v) p.set(k, v) })
      setRows(await api('/api/cheques?' + p.toString()))
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [f])
  useEffect(() => { load() }, [load])
  const settle = async (id: number, action: 'cash' | 'bounce') => {
    if (!window.confirm(action === 'cash' ? 'این چک وصول شده است؟' : 'این چک برگشت خورده است؟')) return
    try { await api(`/api/cheques/${id}/${action}`, { method: 'POST' }); toast('وضعیت چک ثبت شد', 'ok'); load() } catch (e: any) { toast(e.message, 'err') }
  }
  const today = todayJ()
  return (
    <>
      <Card>
        <div className="form-grid" style={{ gridTemplateColumns: 'repeat(5, minmax(0,1fr))' }}>
          <Field label="وضعیت">
            <select className="select" value={f.status} onChange={(e) => setF({ ...f, status: e.target.value })}>
              <option value="">همه</option><option value="pending">در جریان</option><option value="cashed">وصول‌شده</option><option value="bounced">برگشتی</option>
            </select>
          </Field>
          <Field label="نوع">
            <select className="select" value={f.direction} onChange={(e) => setF({ ...f, direction: e.target.value })}>
              <option value="">همه</option><option value="received">دریافتی</option><option value="issued">پرداختنی</option>
            </select>
          </Field>
          <Field label="سررسید از"><DateInput value={f.from} onChange={(v) => setF({ ...f, from: v })} placeholder="همه" /></Field>
          <Field label="سررسید تا"><DateInput value={f.to} onChange={(v) => setF({ ...f, to: v })} placeholder="همه" /></Field>
          <div style={{ display: 'flex', alignItems: 'flex-end' }}><button className="btn" style={{ width: '100%' }} onClick={load}>به‌روزرسانی</button></div>
        </div>
      </Card>
      <Card title={`چک‌ها (${rows.length})`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="چکی پیدا نشد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره چک</th><th>بانک</th><th>طرف حساب</th><th>سررسید</th><th className="num">مبلغ</th><th>نوع</th><th>وضعیت</th><th /></tr></thead>
              <tbody>
                {rows.map((c) => (
                  <tr key={c.id}>
                    <td className="mono" dir="ltr">{c.number}</td>
                    <td>{c.bank || '—'}</td>
                    <td>{c.party_name}</td>
                    <td className="mono">{c.due_date} {c.status === 'pending' && c.due_date < today && <span className="badge red">سررسیدشده</span>}</td>
                    <td className="num">{money(c.amount)}</td>
                    <td>{c.direction === 'received' ? <span className="badge blue">دریافتی</span> : <span className="badge">پرداختنی</span>}</td>
                    <td>{c.status === 'pending' ? <span className="badge amber">در جریان</span> : c.status === 'cashed' ? <span className="badge green">وصول‌شده</span> : <span className="badge red">برگشتی</span>}</td>
                    <td>{c.status === 'pending' && !readOnly && <div className="row">
                      <button className="btn btn-sm" onClick={() => settle(c.id, 'cash')}>وصول شد</button>
                      <button className="btn btn-sm btn-ghost" onClick={() => settle(c.id, 'bounce')}>برگشت خورد</button>
                    </div>}</td>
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

function InstallmentsTab() {
  const { readOnly } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [status, setStatus] = useState('')
  const [q, setQ] = useState('')
  const [payInst, setPayInst] = useState<any>(null)
  const load = useCallback(async () => {
    setLoading(true)
    try { setRows(await api('/api/installments?' + (status ? 'status=' + status : ''))) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [status])
  useEffect(() => { load() }, [load])
  const today = todayJ()
  const view = rows.filter((x) => !q || x.customer_name.includes(q) || (x.sale_number || '').includes(q))
  return (
    <>
      <Card>
        <div className="row">
          <select className="select" style={{ width: 'auto' }} value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">همه اقساط</option><option value="pending">در انتظار</option><option value="partial">ناقص</option><option value="paid">تسویه‌شده</option>
          </select>
          <input className="input" style={{ maxWidth: 260 }} placeholder="جست‌وجوی مشتری یا شماره فاکتور…" value={q} onChange={(e) => setQ(e.target.value)} />
          <span className="grow" />
          <button className="btn btn-sm" onClick={load}>به‌روزرسانی</button>
        </div>
      </Card>
      <Card title={`اقساط (${view.length})`}>
        {loading ? <Spinner /> : view.length === 0 ? <Empty text="قسطی ثبت نشده است." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>مشتری</th><th>فاکتور</th><th>سررسید</th><th className="num">مبلغ</th><th className="num">پرداخت‌شده</th><th className="num">مانده</th><th>وضعیت</th><th /></tr></thead>
              <tbody>
                {view.map((x) => {
                  const overdue = x.status !== 'paid' && x.due_date < today
                  return (
                    <tr key={x.id}>
                      <td><b>{x.customer_name}</b></td>
                      <td className="mono" dir="ltr">{x.sale_number || '—'}</td>
                      <td className="mono">{x.due_date}</td>
                      <td className="num">{money(x.amount)}</td>
                      <td className="num">{money(x.paid_amount)}</td>
                      <td className="num">{money(x.amount - x.paid_amount)}</td>
                      <td>{x.status === 'paid' ? <span className="badge green">تسویه</span> : x.status === 'partial' ? <span className="badge amber">ناقص</span> : overdue ? <span className="badge red">سررسیدشده</span> : <span className="badge">در انتظار</span>}</td>
                      <td>{x.status !== 'paid' && !readOnly && <button className="btn btn-sm btn-primary" onClick={() => setPayInst(x)}>پرداخت قسط</button>}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {payInst && <InstallmentPayModal inst={payInst} onClose={() => setPayInst(null)} onDone={() => { setPayInst(null); load() }} />}
    </>
  )
}

function InstallmentPayModal({ inst, onClose, onDone }: any) {
  const toast = useToast()
  const remaining = Math.round(inst.amount - inst.paid_amount)
  const [amount, setAmount] = useState(String(remaining))
  const [method, setMethod] = useState('cash')
  const [date, setDate] = useState(todayJ())
  const [f, setF] = useState({ cheque_number: '', cheque_bank: '', cheque_due_date: addDaysJ(todayJ(), 30), description: '' })
  const [busy, setBusy] = useState(false)
  const submit = async () => {
    setBusy(true)
    try {
      await api(`/api/installments/${inst.id}/pay`, { method: 'POST', body: { amount: Number(amount), method, date, ...f } })
      toast('پرداخت قسط ثبت شد', 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title={`پرداخت قسط ${inst.customer_name} — سررسید ${inst.due_date}`} onClose={onClose}
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>ثبت پرداخت</button></>}>
      <div className="stack">
        <div className="summary-line"><span>مبلغ قسط</span><span>{money(inst.amount)}</span></div>
        <div className="summary-line"><span>پرداخت‌شده</span><span>{money(inst.paid_amount)}</span></div>
        <div className="summary-line total"><span>مانده</span><span>{money(remaining)} تومان</span></div>
        <div className="form-grid two">
          <Field label="مبلغ پرداخت" required><input className="input" type="number" min={1} max={remaining} value={amount} onChange={(e) => setAmount(e.target.value)} dir="ltr" /></Field>
          <Field label="روش">
            <select className="select" value={method} onChange={(e) => setMethod(e.target.value)}>
              <option value="cash">نقدی</option><option value="card">کارتخوان</option><option value="cheque">چک</option>
            </select>
          </Field>
          <Field label="تاریخ"><DateInput value={date} onChange={setDate} /></Field>
          <Field label="توضیحات"><input className="input" value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></Field>
        </div>
        {method === 'cheque' && (
          <div className="form-grid">
            <Field label="شماره چک" required><input className="input" dir="ltr" value={f.cheque_number} onChange={(e) => setF({ ...f, cheque_number: e.target.value })} /></Field>
            <Field label="بانک"><input className="input" value={f.cheque_bank} onChange={(e) => setF({ ...f, cheque_bank: e.target.value })} /></Field>
            <Field label="سررسید چک" required><DateInput value={f.cheque_due_date} onChange={(v) => setF({ ...f, cheque_due_date: v })} /></Field>
          </div>
        )}
      </div>
    </Modal>
  )
}

function ImportCustomers({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const toast = useToast()
  const [csv, setCsv] = useState('')
  const [result, setResult] = useState<any>(null)
  const [busy, setBusy] = useState(false)
  const submit = async () => {
    setBusy(true)
    try { const r = await api('/api/import/customers', { method: 'POST', body: { csv } }); setResult(r); toast(`${fmt(r.imported)} مشتری وارد شد`, 'ok'); onDone() } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title="ورود مشتریان از CSV" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>بستن</button><button className="btn btn-primary" disabled={busy || !csv.trim()} onClick={submit}>ورود مشتریان</button></>}>
      <div className="pill-note" style={{ marginBottom: 10 }}>ستون‌ها: نام، تلفن، نشانی. ردیف اول (عنوان) اختیاری است.</div>
      <input type="file" accept=".csv,text/csv" onChange={(e) => { const file = e.target.files?.[0]; if (!file) return; const rd = new FileReader(); rd.onload = () => setCsv(String(rd.result || '')); rd.readAsText(file, 'utf-8') }} />
      <div style={{ height: 8 }} />
      <textarea className="textarea" dir="ltr" style={{ minHeight: 160, fontFamily: 'monospace', fontSize: 12 }} value={csv} onChange={(e) => setCsv(e.target.value)} placeholder="name,phone,address&#10;علی رضایی,09121234567,تهران" />
      {result && <div className="pill-note" style={{ marginTop: 8 }}>واردشده: {fmt(result.imported)}</div>}
    </Modal>
  )
}
