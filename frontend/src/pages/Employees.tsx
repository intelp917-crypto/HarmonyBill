import { useCallback, useEffect, useState } from 'react'
import { api } from '../api'
import { useApp } from '../App'
import { Card, DateInput, Empty, Field, Modal, Page, Spinner, Stat, Tabs, fmt, money, useToast } from '../ui'
import { currentMonth, todayJ } from '../jalali'

export default function Employees() {
  const { license } = useApp()
  const [tab, setTab] = useState('list')
  if (license && license.plan === 'free') {
    return (
      <Page title="کارمندان" subtitle="ماژول حقوق و دستمزد">
        <Card title="این بخش در پلن پولی فعال است">
          <div className="empty">ماژول کارمندان، حضور و غیاب و حقوق و دستمزد در پلن رایگان غیرفعال است. برای فعال‌سازی، کد نصب پولی را از بخش «تنظیمات ← کد نصب» وارد کنید.</div>
        </Card>
      </Page>
    )
  }
  return (
    <Page title="کارمندان" subtitle="پرونده کارمند، حضور و غیاب دستی، حقوق و مساعده">
      <Tabs active={tab} onChange={setTab} tabs={[
        { key: 'list', label: 'کارمندان' }, { key: 'attendance', label: 'حضور و غیاب' }, { key: 'payroll', label: 'حقوق و دستمزد' },
      ]} />
      {tab === 'list' && <EmployeesTab />}
      {tab === 'attendance' && <AttendanceTab />}
      {tab === 'payroll' && <PayrollTab />}
    </Page>
  )
}

function EmployeesTab() {
  const { user, readOnly } = useApp()
  const toast = useToast()
  const canWrite = !readOnly && user.role === 'admin'
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [edit, setEdit] = useState<any>(null)
  const load = useCallback(async () => {
    setLoading(true)
    try { setRows(await api('/api/employees')) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [])
  useEffect(() => { load() }, [load])
  return (
    <>
      <Card title={`کارمندان (${rows.length})`} actions={canWrite ? <button className="btn btn-sm btn-primary" onClick={() => setEdit({})}>کارمند جدید</button> : undefined}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="کارمندی ثبت نشده است." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>نام</th><th>سمت</th><th>تلفن</th><th className="num">حقوق پایه</th><th>وضعیت</th><th /></tr></thead>
              <tbody>
                {rows.map((e) => (
                  <tr key={e.id} className={!e.active ? 'voided' : ''}>
                    <td><b>{e.name}</b></td><td>{e.position || '—'}</td><td className="mono" dir="ltr">{e.phone || '—'}</td><td className="num">{money(e.base_salary)}</td>
                    <td>{e.active ? <span className="badge green">فعال</span> : <span className="badge">غیرفعال</span>}</td>
                    <td>{canWrite && <div className="row">
                      <button className="btn btn-sm" onClick={() => setEdit(e)}>ویرایش</button>
                      <button className="btn btn-sm btn-ghost" onClick={async () => {
                        if (!window.confirm(`«${e.name}» حذف شود؟`)) return
                        try { await api('/api/employees/' + e.id, { method: 'DELETE' }); load() } catch (err: any) { toast(err.message, 'err') }
                      }}>حذف</button>
                    </div>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {edit && (
        <Modal open title={edit.id ? 'ویرایش کارمند' : 'کارمند جدید'} onClose={() => setEdit(null)}
          footer={<>
            <button className="btn" onClick={() => setEdit(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                const body = { id: edit.id || 0, name: edit.name, position: edit.position || '', phone: edit.phone || '', base_salary: Number(edit.base_salary) || 0, active: edit.active !== false }
                if (edit.id) await api('/api/employees/' + edit.id, { method: 'PUT', body })
                else await api('/api/employees', { method: 'POST', body })
                setEdit(null); load(); toast('ذخیره شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ذخیره</button>
          </>}>
          <div className="stack">
            <Field label="نام و نام خانوادگی" required><input className="input" autoFocus value={edit.name || ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
            <div className="form-grid two">
              <Field label="سمت"><input className="input" value={edit.position || ''} onChange={(e) => setEdit({ ...edit, position: e.target.value })} /></Field>
              <Field label="تلفن"><input className="input" dir="ltr" value={edit.phone || ''} onChange={(e) => setEdit({ ...edit, phone: e.target.value })} /></Field>
            </div>
            <Field label="حقوق پایه ماهانه (تومان)"><input className="input" type="number" min={0} dir="ltr" value={edit.base_salary || 0} onChange={(e) => setEdit({ ...edit, base_salary: e.target.value })} /></Field>
            {edit.id && <label className="checkbox"><input type="checkbox" checked={edit.active !== false} onChange={(e) => setEdit({ ...edit, active: e.target.checked })} /> فعال است</label>}
          </div>
        </Modal>
      )}
    </>
  )
}

function AttendanceTab() {
  const { user, readOnly } = useApp()
  const toast = useToast()
  const canWrite = !readOnly && user.role === 'admin'
  const [ym, setYm] = useState(currentMonth())
  const [employees, setEmployees] = useState<any[]>([])
  const [rows, setRows] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [edit, setEdit] = useState<any>(null)
  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [emps, att] = await Promise.all([api('/api/employees'), api('/api/attendance?year_month=' + encodeURIComponent(ym))])
      setEmployees(emps); setRows(att)
    } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }, [ym])
  useEffect(() => { load() }, [load])
  const KIND: Record<string, string> = { work: 'کار', leave: 'مرخصی', rest: 'استراحت' }
  return (
    <>
      <Card>
        <div className="row">
          <Field label="ماه (YYYY/MM)"><input className="input" style={{ width: 130 }} dir="ltr" value={ym} onChange={(e) => setYm(e.target.value)} /></Field>
          <span className="grow" />
          {canWrite && <button className="btn btn-primary" onClick={() => setEdit({ employee_id: employees[0]?.id || 0, date: todayJ(), check_in: '08:00', check_out: '16:00', kind: 'work', note: '' })}>ثبت حضور</button>}
        </div>
      </Card>
      <Card title={`حضور و غیاب ماه ${ym} (${rows.length} رکورد)`}>
        {loading ? <Spinner /> : rows.length === 0 ? <Empty text="رکوردی برای این ماه ثبت نشده است." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>کارمند</th><th>تاریخ</th><th>نوع</th><th>ورود</th><th>خروج</th><th className="num">ساعت</th><th>توضیح</th><th /></tr></thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.id}>
                    <td><b>{r.employee_name}</b></td><td className="mono">{r.date}</td>
                    <td>{r.kind === 'work' ? <span className="badge green">کار</span> : r.kind === 'leave' ? <span className="badge amber">مرخصی</span> : <span className="badge">استراحت</span>}</td>
                    <td className="mono" dir="ltr">{r.check_in || '—'}</td><td className="mono" dir="ltr">{r.check_out || '—'}</td><td className="num">{r.kind === 'work' ? fmt(r.hours, 2) : '—'}</td>
                    <td>{r.note || '—'}</td>
                    <td>{canWrite && <div className="row">
                      <button className="btn btn-sm" onClick={() => setEdit(r)}>ویرایش</button>
                      <button className="btn btn-sm btn-ghost" onClick={async () => {
                        if (!window.confirm('این رکورد حذف شود؟')) return
                        try { await api('/api/attendance/' + r.id, { method: 'DELETE' }); load() } catch (e: any) { toast(e.message, 'err') }
                      }}>حذف</button>
                    </div>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {edit && (
        <Modal open title={edit.id ? 'ویرایش حضور' : 'ثبت حضور و غیاب'} onClose={() => setEdit(null)}
          footer={<>
            <button className="btn" onClick={() => setEdit(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                await api('/api/attendance', { method: 'POST', body: { ...edit, employee_id: Number(edit.employee_id), id: edit.id || 0 } })
                setEdit(null); load(); toast('ثبت شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ذخیره</button>
          </>}>
          <div className="stack">
            <Field label="کارمند" required>
              <select className="select" value={edit.employee_id} onChange={(e) => setEdit({ ...edit, employee_id: Number(e.target.value) })}>
                <option value={0}>انتخاب کنید</option>
                {employees.map((e) => <option key={e.id} value={e.id}>{e.name}</option>)}
              </select>
            </Field>
            <div className="form-grid two">
              <Field label="تاریخ" required><DateInput value={edit.date} onChange={(v) => setEdit({ ...edit, date: v })} /></Field>
              <Field label="نوع">
                <select className="select" value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value })}>
                  <option value="work">روز کاری</option><option value="leave">مرخصی</option><option value="rest">استراحت / تعطیل</option>
                </select>
              </Field>
              {edit.kind === 'work' && <>
                <Field label="ساعت ورود" required><input className="input" dir="ltr" placeholder="08:00" value={edit.check_in} onChange={(e) => setEdit({ ...edit, check_in: e.target.value })} /></Field>
                <Field label="ساعت خروج" required><input className="input" dir="ltr" placeholder="16:00" value={edit.check_out} onChange={(e) => setEdit({ ...edit, check_out: e.target.value })} /></Field>
              </>}
            </div>
            <Field label="توضیحات"><input className="input" value={edit.note || ''} onChange={(e) => setEdit({ ...edit, note: e.target.value })} /></Field>
          </div>
        </Modal>
      )}
    </>
  )
}

function PayrollTab() {
  const { user, readOnly } = useApp()
  const toast = useToast()
  const canWrite = !readOnly && user.role === 'admin'
  const [ym, setYm] = useState(currentMonth())
  const [data, setData] = useState<any>(null)
  const [employees, setEmployees] = useState<any[]>([])
  const [modal, setModal] = useState<any>(null)
  const load = useCallback(async () => {
    try {
      const [r, emps] = await Promise.all([api('/api/reports/payroll?year_month=' + encodeURIComponent(ym)), api('/api/employees')])
      setData(r); setEmployees(emps)
    } catch (e: any) { toast(e.message, 'err') }
  }, [ym])
  useEffect(() => { load() }, [load])
  const openNew = () => {
    const e = employees.find((x: any) => x.active) || employees[0]
    setModal({ employee_id: e?.id || 0, year_month: ym, base_salary: e?.base_salary || 0, additions: 0, deductions: 0, advance: 0, date: todayJ(), note: '' })
  }
  return (
    <>
      <Card>
        <div className="row">
          <Field label="ماه حقوق (YYYY/MM)"><input className="input" style={{ width: 130 }} dir="ltr" value={ym} onChange={(e) => setYm(e.target.value)} /></Field>
          <span className="grow" />
          {canWrite && <button className="btn btn-primary" onClick={openNew}>ثبت حقوق ماه</button>}
        </div>
      </Card>
      {data && (
        <>
          <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
            <Stat label="جمع هزینه حقوق و مزایا" value={money(data.total_expense) + ' تومان'} />
            <Stat label="جمع پرداختی خالص" value={money(data.total_net) + ' تومان'} tone="green" />
            <Stat label="تعداد کارمندان" value={fmt(data.rows.length)} />
          </div>
          <Card title={`فیش‌های حقوق ماه ${ym}`}>
            {data.rows.length === 0 ? <Empty text="برای این ماه حقوقی ثبت نشده است." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>کارمند</th><th className="num">حقوق پایه</th><th className="num">مزایا</th><th className="num">کسورات</th><th className="num">مساعده</th><th className="num">خالص پرداختی</th><th>تاریخ</th><th /></tr></thead>
                  <tbody>
                    {data.rows.map((p: any) => (
                      <tr key={p.id}>
                        <td><b>{p.employee_name}</b></td><td className="num">{money(p.base_salary)}</td><td className="num">{money(p.additions)}</td><td className="num">{money(p.deductions)}</td><td className="num">{money(p.advance)}</td>
                        <td className="num"><b>{money(p.net)}</b></td><td className="mono">{p.date}</td>
                        <td>{canWrite && <button className="btn btn-sm btn-ghost" onClick={async () => {
                          if (!window.confirm('این فیش حقوق و سند آن حذف شود؟')) return
                          try { await api('/api/payroll/' + p.id, { method: 'DELETE' }); load(); toast('حذف شد', 'ok') } catch (e: any) { toast(e.message, 'err') }
                        }}>حذف</button>}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      )}
      {modal && (
        <Modal open title="ثبت حقوق و دستمزد" onClose={() => setModal(null)}
          footer={<>
            <button className="btn" onClick={() => setModal(null)}>انصراف</button>
            <button className="btn btn-primary" onClick={async () => {
              try {
                await api('/api/payroll', { method: 'POST', body: { ...modal, employee_id: Number(modal.employee_id), base_salary: Number(modal.base_salary) || 0, additions: Number(modal.additions) || 0, deductions: Number(modal.deductions) || 0, advance: Number(modal.advance) || 0 } })
                setModal(null); load(); toast('فیش حقوق ثبت و سند صادر شد', 'ok')
              } catch (e: any) { toast(e.message, 'err') }
            }}>ثبت حقوق</button>
          </>}>
          <div className="stack">
            <div className="form-grid two">
              <Field label="کارمند" required>
                <select className="select" value={modal.employee_id} onChange={(e) => {
                  const emp = employees.find((x: any) => x.id === Number(e.target.value))
                  setModal({ ...modal, employee_id: Number(e.target.value), base_salary: emp ? emp.base_salary : modal.base_salary })
                }}>
                  <option value={0}>انتخاب کنید</option>
                  {employees.filter((e: any) => e.active || e.id === modal.employee_id).map((e: any) => <option key={e.id} value={e.id}>{e.name}</option>)}
                </select>
              </Field>
              <Field label="ماه (YYYY/MM)" required><input className="input" dir="ltr" value={modal.year_month} onChange={(e) => setModal({ ...modal, year_month: e.target.value })} /></Field>
              <Field label="حقوق پایه (تومان)"><input className="input" type="number" min={0} dir="ltr" value={modal.base_salary} onChange={(e) => setModal({ ...modal, base_salary: e.target.value })} /></Field>
              <Field label="مزایا و اضافه‌کاری"><input className="input" type="number" min={0} dir="ltr" value={modal.additions} onChange={(e) => setModal({ ...modal, additions: e.target.value })} /></Field>
              <Field label="کسورات (بیمه، مالیات و…)"><input className="input" type="number" min={0} dir="ltr" value={modal.deductions} onChange={(e) => setModal({ ...modal, deductions: e.target.value })} /></Field>
              <Field label="مساعده پرداخت‌شده قبلی"><input className="input" type="number" min={0} dir="ltr" value={modal.advance} onChange={(e) => setModal({ ...modal, advance: e.target.value })} /></Field>
              <Field label="تاریخ پرداخت"><DateInput value={modal.date} onChange={(v) => setModal({ ...modal, date: v })} /></Field>
              <Field label="توضیحات"><input className="input" value={modal.note} onChange={(e) => setModal({ ...modal, note: e.target.value })} /></Field>
            </div>
            <div className="summary-line total"><span>خالص پرداختی</span><span>{money((Number(modal.base_salary) || 0) + (Number(modal.additions) || 0) - (Number(modal.deductions) || 0) - (Number(modal.advance) || 0))} تومان</span></div>
            <div className="pill-note">سند خودکار: بدهکار هزینه حقوق (حقوق پایه + مزایا)؛ بستانکار صندوق (خالص پرداختی)، حقوق پرداختنی (کسورات) و مساعده کارکنان (مساعده). پرداخت از صندوق نقدی فرض شده است.</div>
          </div>
        </Modal>
      )}
    </>
  )
}
