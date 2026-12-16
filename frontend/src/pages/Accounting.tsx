import { useCallback, useEffect, useMemo, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, Stat, Tabs, fmt, money, useToast } from '../ui'
import { todayMonthRange } from '../jalali'
import { reportPrintHTML } from '../print'

const TYPE_LABELS: Record<string, string> = { asset: 'دارایی', liability: 'بدهی', equity: 'سرمایه', revenue: 'درآمد', expense: 'هزینه' }
const SOURCE_LABELS: Record<string, string> = { manual: 'دستی', sale: 'فروش', purchase: 'خرید', payment: 'پرداخت', cheque: 'چک', payroll: 'حقوق', inventory: 'انبار', sale_void: 'ابطال فروش', purchase_void: 'ابطال خرید', payroll_void: 'ابطال حقوق' }

export default function Accounting() {
  const [tab, setTab] = useState('journal')
  return (
    <Page title="حسابداری" subtitle="دفتر کل دوطرفه، سند دستی، تراز آزمایشی، سود و زیان، ترازنامه و ارزش افزوده">
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'journal', label: 'اسناد حسابداری' }, { key: 'accounts', label: 'دفتر حساب‌ها' }, { key: 'trial', label: 'تراز آزمایشی' },
        { key: 'income', label: 'سود و زیان' }, { key: 'balance', label: 'ترازنامه' }, { key: 'vat', label: 'ارزش افزوده' },
      ]} />
      {tab === 'journal' && <JournalTab />}
      {tab === 'accounts' && <AccountsTab />}
      {tab === 'trial' && <TrialTab />}
      {tab === 'income' && <IncomeTab />}
      {tab === 'balance' && <BalanceTab />}
      {tab === 'vat' && <VatTab />}
    </Page>
  )
}

function JournalTab() {
  const { user, readOnly } = useApp()
  const toast = useToast()
  const [from, to] = todayMonthRange()
  const [f, setF] = useState({ from: '', to: '', q: '' })
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [detail, setDetail] = useState<any>(null)
  const [newOpen, setNewOpen] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const p = new URLSearchParams()
      Object.entries(f).forEach(([k, v]) => { if (v) p.set(k, v) })
      setRows(await api('/api/journal?' + p.toString()))
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [f])
  useEffect(() => { const t = setTimeout(load, 200); return () => clearTimeout(t) }, [load])

  const openDetail = async (id: number) => { try { setDetail(await api('/api/journal/' + id)) } catch (e: any) { toast(e.message, 'err') } }
  const del = async () => {
    if (!detail) return
    if (!window.confirm('این سند دستی حذف شود؟')) return
    try { await api('/api/journal/' + detail.entry.id, { method: 'DELETE' }); setDetail(null); load(); toast('سند حذف شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
  }
  return (
    <>
      <Card>
        <div className="form-grid" style={{ gridTemplateColumns: 'repeat(4, minmax(0,1fr))' }}>
          <Field label="از تاریخ"><DateInput value={f.from} onChange={(v) => setF({ ...f, from: v })} placeholder={from} /></Field>
          <Field label="تا تاریخ"><DateInput value={f.to} onChange={(v) => setF({ ...f, to: v })} placeholder={to} /></Field>
          <Field label="جست‌وجو"><input className="input" placeholder="شرح، شماره سند…" value={f.q} onChange={(e) => setF({ ...f, q: e.target.value })} /></Field>
          <div className="row end">
            <button className="btn" onClick={load}>به‌روزرسانی</button>
            <button className="btn btn-primary" disabled={readOnly} onClick={() => setNewOpen(true)}>سند دستی جدید</button>
          </div>
        </div>
      </Card>
      <Card title={`اسناد (${rows.length})`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="سندی پیدا نشد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>تاریخ</th><th>شرح</th><th>منبع</th><th className="num">مبلغ (تومان)</th></tr></thead>
              <tbody>
                {rows.map((e) => (
                  <tr key={e.id} className="row-click" onClick={() => openDetail(e.id)}>
                    <td className="mono">{e.number}</td><td className="mono">{e.date}</td><td>{e.description}</td>
                    <td><span className="badge">{SOURCE_LABELS[e.source] || e.source}</span></td><td className="num">{money(e.amount)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {detail && (
        <Modal open title={`سند شماره ${detail.entry.number}`} onClose={() => setDetail(null)} wide
          footer={<>
            <button className="btn" onClick={() => setDetail(null)}>بستن</button>
            {detail.entry.source === 'manual' && user.role === 'admin' && !readOnly && <button className="btn btn-danger" onClick={del}>حذف سند</button>}
          </>}>
          <div className="row between" style={{ marginBottom: 10 }}>
            <div><span className="muted">تاریخ: </span><b className="mono">{detail.entry.date}</b> <span className="muted" style={{ marginInlineStart: 12 }}>منبع: </span>{SOURCE_LABELS[detail.entry.source] || detail.entry.source}</div>
            <div>{detail.entry.description}</div>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>کد</th><th>حساب</th><th>شرح ردیف</th><th className="num">بدهکار</th><th className="num">بستانکار</th></tr></thead>
              <tbody>
                {detail.lines.map((l: any, i: number) => (
                  <tr key={i}><td className="mono">{l.account_code}</td><td>{l.account_name}</td><td>{l.description}</td><td className="num">{money(l.debit)}</td><td className="num">{money(l.credit)}</td></tr>
                ))}
              </tbody>
              <tfoot><tr><td colSpan={3}>جمع</td><td className="num">{money(detail.lines.reduce((s: number, l: any) => s + l.debit, 0))}</td><td className="num">{money(detail.lines.reduce((s: number, l: any) => s + l.credit, 0))}</td></tr></tfoot>
            </table>
          </div>
        </Modal>
      )}
      {newOpen && <JournalForm onClose={() => setNewOpen(false)} onDone={() => { setNewOpen(false); load() }} />}
    </>
  )
}

function JournalForm({ onClose, onDone }: any) {
  const toast = useToast()
  const [accounts, setAccounts] = useState<any[]>([])
  const [date, setDate] = useState(todayMonthRange()[1])
  const [description, setDescription] = useState('')
  const [lines, setLines] = useState<any[]>([{ account_id: 0, debit: '', credit: '', description: '' }, { account_id: 0, debit: '', credit: '', description: '' }])
  const [busy, setBusy] = useState(false)
  useEffect(() => { api('/api/accounts').then((a) => setAccounts(a.filter((x: any) => !x.is_group))).catch(() => {}) }, [])
  const debit = lines.reduce((s, l) => s + (Number(l.debit) || 0), 0)
  const credit = lines.reduce((s, l) => s + (Number(l.credit) || 0), 0)
  const upd = (i: number, k: string, v: any) => setLines(lines.map((l, j) => j === i ? { ...l, [k]: v } : l))
  const submit = async () => {
    if (!lines.every((l) => l.account_id)) { toast('حساب همه ردیف‌ها را انتخاب کنید', 'err'); return }
    setBusy(true)
    try {
      await api('/api/journal', { method: 'POST', body: { date, description, lines: lines.map((l) => ({ account_id: Number(l.account_id), debit: Number(l.debit) || 0, credit: Number(l.credit) || 0, description: l.description })) } })
      toast('سند ثبت شد', 'ok'); onDone()
    } catch (e: any) { toast(e.message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal open title="سند حسابداری دستی" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>انصراف</button><button className="btn btn-primary" disabled={busy} onClick={submit}>{busy ? 'در حال ثبت…' : 'ثبت سند'}</button></>}>
      <div className="form-grid two">
        <Field label="تاریخ" required><DateInput value={date} onChange={setDate} /></Field>
        <Field label="شرح سند"><input className="input" value={description} onChange={(e) => setDescription(e.target.value)} placeholder="مثلاً واریز به حساب بانکی" /></Field>
      </div>
      <div style={{ height: 8 }} />
      <div className="table-wrap">
        <table className="table">
          <thead><tr><th>حساب</th><th>شرح ردیف</th><th className="num">بدهکار</th><th className="num">بستانکار</th><th /></tr></thead>
          <tbody>
            {lines.map((l, i) => (
              <tr key={i}>
                <td>
                  <select className="select" value={l.account_id} onChange={(e) => upd(i, 'account_id', Number(e.target.value))}>
                    <option value={0}>انتخاب حساب…</option>
                    {accounts.map((a) => <option key={a.id} value={a.id}>{a.code} — {a.name}</option>)}
                  </select>
                </td>
                <td><input className="input" value={l.description} onChange={(e) => upd(i, 'description', e.target.value)} /></td>
                <td className="num"><input className="price-input" type="number" min={0} value={l.debit} onChange={(e) => upd(i, 'debit', e.target.value)} dir="ltr" /></td>
                <td className="num"><input className="price-input" type="number" min={0} value={l.credit} onChange={(e) => upd(i, 'credit', e.target.value)} dir="ltr" /></td>
                <td><button className="btn-icon" disabled={lines.length <= 2} onClick={() => setLines(lines.filter((_, j) => j !== i))}>×</button></td>
              </tr>
            ))}
          </tbody>
          <tfoot><tr><td colSpan={2}>جمع</td><td className="num">{money(debit)}</td><td className="num">{money(credit)}</td><td /></tr></tfoot>
        </table>
      </div>
      <div className="row between" style={{ marginTop: 8 }}>
        <button className="btn btn-sm" onClick={() => setLines([...lines, { account_id: 0, debit: '', credit: '', description: '' }])}>افزودن ردیف</button>
        <span className={Math.abs(debit - credit) < 0.01 && debit > 0 ? 'badge green' : 'badge amber'}>{Math.abs(debit - credit) < 0.01 ? (debit > 0 ? 'سند تراز است' : 'مبالغ را وارد کنید') : `مغایرت: ${money(Math.abs(debit - credit))} تومان`}</span>
      </div>
    </Modal>
  )
}

function AccountsTab() {
  const { readOnly } = useApp()
  const toast = useToast()
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [modal, setModal] = useState<any>(null)
  const load = useCallback(async () => {
    setLoading(true)
    try { setRows(await api('/api/accounts')) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [])
  useEffect(() => { load() }, [load])
  const byParent = useMemo(() => {
    const m: Record<number, any[]> = {}
    rows.forEach((a) => { const p = a.parent_id || 0; (m[p] = m[p] || []).push(a) })
    return m
  }, [rows])
  const render = (parent: number, depth: number): any[] => {
    const list = byParent[parent] || []
    return list.flatMap((a) => [<div key={a.id} className={'tree-row' + (a.is_group ? ' tree-group' : '')} style={{ paddingInlineStart: depth * 22 + 8 }}>
      <span className="tree-code">{a.code}</span>
      <span className="grow">{a.name} {a.map_key && <span className="badge">حساب پیش‌فرض</span>}</span>
      {!a.is_group && <span className="num mono muted">{money(Math.abs(a.balance))} {a.balance >= 0 ? 'بد' : 'بس'}</span>}
      {!readOnly && <>
        {a.is_group && <button className="btn btn-sm btn-ghost" onClick={() => setModal({ parent_id: a.id, type: a.type, code: '', name: '', is_group: false })}>+ زیرحساب</button>}
        <button className="btn btn-sm" onClick={() => setModal({ ...a })}>ویرایش</button>
        {!a.system && <button className="btn btn-sm btn-ghost" onClick={async () => {
          if (!window.confirm(`حساب «${a.name}» حذف شود؟`)) return
          try { await api('/api/accounts/' + a.id, { method: 'DELETE' }); load(); toast('حساب حذف شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
        }}>حذف</button>}
      </>}
    </div>, ...render(a.id, depth + 1)])
  }
  const groups = rows.filter((a) => (a.parent_id || 0) === 0)
  return (
    <>
      <Card title="دفتر حساب‌ها" actions={!readOnly ? <button className="btn btn-sm btn-primary" onClick={() => setModal({ parent_id: 0, type: 'asset', code: '', name: '', is_group: true })}>گروه حساب جدید</button> : undefined}>
        {loading ? <Spinner /> : groups.map((g) => (
          <div key={g.id} style={{ marginBottom: 10 }}>
            <div className="row" style={{ padding: '4px 8px' }}><span className="badge blue">{TYPE_LABELS[g.type]}</span></div>
            {render(g.id, 0)}
          </div>
        ))}
        <div className="muted" style={{ marginTop: 8 }}>مانده‌ها به‌صورت تجمعی از ابتدای فعالیت محاسبه شده‌اند (بد = بدهکار، بس = بستانکار).</div>
      </Card>
      {modal && (
        <Modal open title={modal.id ? 'ویرایش حساب' : 'حساب جدید'} onClose={() => setModal(null)}
          footer={<>
            <button className="btn" onClick={() => setModal(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                if (modal.id) await api('/api/accounts/' + modal.id, { method: 'PUT', body: { code: modal.code, name: modal.name } })
                else await api('/api/accounts', { method: 'POST', body: { code: modal.code, name: modal.name, parent_id: modal.parent_id || 0, type: modal.type, is_group: !!modal.is_group } })
                setModal(null); load(); toast('ذخیره شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ذخیره</button>
          </>}>
          <div className="stack">
            <Field label="کد حساب" required><input className="input" dir="ltr" value={modal.code} onChange={(e) => setModal({ ...modal, code: e.target.value })} /></Field>
            <Field label="نام حساب" required><input className="input" value={modal.name} onChange={(e) => setModal({ ...modal, name: e.target.value })} /></Field>
            {!modal.id && (
              <>
                <Field label="حساب والد (گروه)">
                  <select className="select" value={modal.parent_id || 0} onChange={(e) => {
                    const pid = Number(e.target.value)
                    const parent = rows.find((x) => x.id === pid)
                    setModal({ ...modal, parent_id: pid, type: parent ? parent.type : modal.type })
                  }}>
                    <option value={0}>بدون والد (گروه اصلی)</option>
                    {rows.filter((a) => a.is_group).map((a) => <option key={a.id} value={a.id}>{a.code} — {a.name}</option>)}
                  </select>
                </Field>
                <Field label="نوع حساب">
                  <select className="select" value={modal.type} onChange={(e) => setModal({ ...modal, type: e.target.value })}>
                    {Object.entries(TYPE_LABELS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                  </select>
                </Field>
                <label className="checkbox"><input type="checkbox" checked={!!modal.is_group} onChange={(e) => setModal({ ...modal, is_group: e.target.checked })} /> این حساب گروه است (فقط برای دسته‌بندی)</label>
              </>
            )}
          </div>
        </Modal>
      )}
    </>
  )
}

function RangeBar({ from, to, setFrom, setTo, single, onPrint }: any) {
  return (
    <Card>
      <div className="row">
        <div style={{ width: 170 }}><Field label={single ? 'تا تاریخ' : 'از تاریخ'}><DateInput value={from} onChange={setFrom} /></Field></div>
        {!single && <div style={{ width: 170 }}><Field label="تا تاریخ"><DateInput value={to} onChange={setTo} /></Field></div>}
        <span className="grow" />
        {onPrint && <button className="btn btn-sm" onClick={onPrint}>چاپ / PDF</button>}
      </div>
    </Card>
  )
}

function TrialTab() {
  const { settings } = useApp()
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(range[0])
  const [to, setTo] = useState(range[1])
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(false)
  const load = async () => { setLoading(true); try { setData(await api('/api/reports/trial-balance?' + new URLSearchParams({ from, to }))) } finally { setLoading(false) } }
  useEffect(() => { load() }, [from, to])
  return (
    <>
      <RangeBar from={from} to={to} setFrom={setFrom} setTo={setTo} onPrint={() => data && reportPrintHTML('تراز آزمایشی', `از ${data.from} تا ${data.to}`, ['کد', 'حساب', 'بدهکار', 'بستانکار'], data.rows.map((r: any) => [r.code, r.name, money(r.debit), money(r.credit)]), settings, `جمع بدهکار: ${money(data.total_debit)} — جمع بستانکار: ${money(data.total_credit)}`)} />
      <Card title="تراز آزمایشی">
        {loading ? <Spinner /> : !data ? <Empty text="داده‌ای نیست." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>کد</th><th>نام حساب</th><th>نوع</th><th className="num">بدهکار</th><th className="num">بستانکار</th></tr></thead>
              <tbody>{data.rows.map((r: any) => <tr key={r.account_id}><td className="mono">{r.code}</td><td>{r.name}</td><td>{TYPE_LABELS[r.type]}</td><td className="num">{money(r.debit)}</td><td className="num">{money(r.credit)}</td></tr>)}</tbody>
              <tfoot><tr><td colSpan={3}>جمع کل</td><td className="num">{money(data.total_debit)}</td><td className="num">{money(data.total_credit)}</td></tr></tfoot>
            </table>
          </div>
        )}
      </Card>
    </>
  )
}

function IncomeTab() {
  const { settings } = useApp()
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(range[0])
  const [to, setTo] = useState(range[1])
  const [data, setData] = useState<any>(null)
  const load = async () => { try { setData(await api('/api/reports/income-statement?' + new URLSearchParams({ from, to }))) } catch { /* ignore */ } }
  useEffect(() => { load() }, [from, to])
  return (
    <>
      <RangeBar from={from} to={to} setFrom={setFrom} setTo={setTo} />
      {!data ? <Spinner /> : (
        <>
          <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
            <Stat label="جمع درآمدها" value={money(data.total_revenue) + ' تومان'} tone="green" />
            <Stat label="جمع هزینه‌ها و بهای تمام‌شده" value={money(data.total_expense) + ' تومان'} tone="red" />
            <Stat label="سود (زیان) خالص" value={money(data.net_profit) + ' تومان'} tone={data.net_profit >= 0 ? 'green' : 'red'} />
          </div>
          <div className="grid-2">
            <Card title="درآمدها">
              <table className="table"><tbody>{data.revenues.map((r: any) => <tr key={r.account_id}><td>{r.code} — {r.name}</td><td className="num">{money(r.balance)}</td></tr>)}</tbody><tfoot><tr><td>جمع</td><td className="num">{money(data.total_revenue)}</td></tr></tfoot></table>
            </Card>
            <Card title="هزینه‌ها و بهای تمام‌شده">
              <table className="table"><tbody>{data.expenses.map((r: any) => <tr key={r.account_id}><td>{r.code} — {r.name}</td><td className="num">{money(r.balance)}</td></tr>)}</tbody><tfoot><tr><td>جمع</td><td className="num">{money(data.total_expense)}</td></tr></tfoot></table>
            </Card>
          </div>
        </>
      )}
    </>
  )
}

function BalanceTab() {
  const [asOf, setAsOf] = useState(todayMonthRange()[1])
  const [data, setData] = useState<any>(null)
  const load = async () => { try { setData(await api('/api/reports/balance-sheet?' + new URLSearchParams({ as_of: asOf }))) } catch { /* ignore */ } }
  useEffect(() => { load() }, [asOf])
  return (
    <>
      <RangeBar from={asOf} to="" setFrom={setAsOf} setTo={() => {}} single />
      {!data ? <Spinner /> : (
        <>
          <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
            <Stat label="جمع دارایی‌ها" value={money(data.total_assets) + ' تومان'} tone="green" />
            <Stat label="جمع بدهی‌ها" value={money(data.total_liabilities) + ' تومان'} tone="amber" />
            <Stat label="جمع حقوق صاحبان سهام (با سود دوره)" value={money(data.total_equity + data.net_income) + ' تومان'} tone="blue" sub={`سود انباشته دوره: ${money(data.net_income)}`} />
          </div>
          <div className="grid-2">
            <Card title="دارایی‌ها">
              <table className="table"><tbody>{data.assets.map((r: any) => <tr key={r.account_id}><td>{r.code} — {r.name}</td><td className="num">{money(r.balance)}</td></tr>)}</tbody><tfoot><tr><td>جمع</td><td className="num">{money(data.total_assets)}</td></tr></tfoot></table>
            </Card>
            <Card title="بدهی‌ها و حقوق صاحبان سهام">
              <table className="table">
                <tbody>
                  {data.liabilities.map((r: any) => <tr key={r.account_id}><td>{r.code} — {r.name}</td><td className="num">{money(r.balance)}</td></tr>)}
                  {data.equity.map((r: any) => <tr key={r.account_id}><td>{r.code} — {r.name}</td><td className="num">{money(r.balance)}</td></tr>)}
                  <tr><td>سود (زیان) دوره جاری</td><td className="num">{money(data.net_income)}</td></tr>
                </tbody>
                <tfoot><tr><td>جمع</td><td className="num">{money(data.total_liabilities_and_equity)}</td></tr></tfoot>
              </table>
            </Card>
          </div>
          {Math.abs(data.total_assets - data.total_liabilities_and_equity) > 1 && <div className="warn-note">ترازنامه تراز نیست! مغایرت: {money(data.total_assets - data.total_liabilities_and_equity)} تومان</div>}
        </>
      )}
    </>
  )
}

function VatTab() {
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(range[0])
  const [to, setTo] = useState(range[1])
  const [data, setData] = useState<any>(null)
  const load = async () => { try { setData(await api('/api/reports/vat?' + new URLSearchParams({ from, to }))) } catch { /* ignore */ } }
  useEffect(() => { load() }, [from, to])
  return (
    <>
      <RangeBar from={from} to={to} setFrom={setFrom} setTo={setTo} />
      {!data ? <Spinner /> : (
        <>
          <div className="stats-grid">
            <Stat label="مالیات فروش (خروجی)" value={money(data.output_tax) + ' تومان'} />
            <Stat label="مالیات خرید (ورودی)" value={money(data.input_tax) + ' تومان'} />
            <Stat label="مالیات قابل پرداخت" value={money(data.net_payable) + ' تومان'} tone={data.net_payable > 0 ? 'amber' : 'green'} />
            <Stat label="جمع فروش مشمول (بدون مالیات)" value={money((data.by_rate || []).reduce((s: number, r: any) => s + r.base, 0)) + ' تومان'} />
          </div>
          <Card title="جزئیات بر اساس نرخ مالیات">
            {(data.by_rate || []).length === 0 ? <Empty text="فاکتور مشمول مالیاتی در این بازه نیست." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th className="num">نرخ (٪)</th><th className="num">فروش خالص (بدون مالیات)</th><th className="num">مالیات فروش</th><th className="num">مالیات برگشت از فروش</th></tr></thead>
                  <tbody>{data.by_rate.map((r: any, i: number) => <tr key={i}><td className="num">{fmt(r.rate, 2)}</td><td className="num">{money(r.base)}</td><td className="num">{money(r.sales_tax)}</td><td className="num">{money(r.return_tax)}</td></tr>)}</tbody>
                </table>
              </div>
            )}
          </Card>
          <div className="pill-note">مالیات خرید: {money(data.purchase_tax)} — برگشت مالیات خرید: {money(data.purchase_return_tax)}</div>
        </>
      )}
    </>
  )
}
