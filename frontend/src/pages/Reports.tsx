import { useEffect, useState } from 'react'
import { api, exportCSV } from '../api'
import { useApp } from '../App'
import { BarChart, Card, DateInput, Empty, Field, Page, Spinner, Stat, Tabs, fmt, money, qty } from '../ui'
import { currentMonth, todayMonthRange } from '../jalali'
import { reportPrintHTML } from '../print'

function Range({ from, to, setFrom, setTo, children }: any) {
  return (
    <Card>
      <div className="row">
        <div style={{ width: 165 }}><Field label="از تاریخ"><DateInput value={from} onChange={setFrom} /></Field></div>
        <div style={{ width: 165 }}><Field label="تا تاریخ"><DateInput value={to} onChange={setTo} /></Field></div>
        {children}
      </div>
    </Card>
  )
}

export default function Reports() {
  const { license } = useApp()
  const isFree = !!license && license.plan === 'free'
  const [tab, setTab] = useState('sales')
  const tabs = [
    { key: 'sales', label: 'فروش و سود' }, { key: 'purchases', label: 'خرید' }, { key: 'inventory', label: 'موجودی' },
    { key: 'debts', label: 'بدهی مشتریان' }, { key: 'cheques', label: 'چک‌ها' },
    ...(isFree ? [] : [{ key: 'payroll', label: 'حقوق' }, { key: 'attendance', label: 'حضور و غیاب' }]),
  ]
  return (
    <Page title="گزارش‌ها" subtitle={isFree ? 'گزارش‌های فروش، خرید، موجودی، بدهی و چک — خروجی CSV و چاپ / PDF' : 'گزارش‌های تحلیلی با نمودار، خروجی CSV و چاپ / PDF'}>
      <Tabs active={tab} onChange={setTab} tabs={tabs} />
      {tab === 'sales' && <SalesReport />}
      {tab === 'purchases' && <PurchasesReport />}
      {tab === 'inventory' && <InventoryReport />}
      {tab === 'debts' && <DebtsReport />}
      {tab === 'cheques' && <ChequesReport />}
      {tab === 'payroll' && !isFree && <PayrollReport />}
      {tab === 'attendance' && !isFree && <AttendanceReport />}
    </Page>
  )
}

function SalesReport() {
  const { settings, license } = useApp()
  const isFree = !!license && license.plan === 'free'
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(range[0])
  const [to, setTo] = useState(range[1])
  const [group, setGroup] = useState('day')
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(false)
  useEffect(() => {
    setLoading(true)
    api('/api/reports/sales?' + new URLSearchParams({ from, to, group })).then(setData).catch(() => {}).finally(() => setLoading(false))
  }, [from, to, group])
  const GROUP_LABELS: Record<string, string> = { day: 'روزانه', month: 'ماهانه', product: 'بر اساس کالا', category: 'بر اساس گروه', customer: 'بر اساس مشتری' }
  const t = data?.totals
  return (
    <>
      <Range from={from} to={to} setFrom={setFrom} setTo={setTo}>
        <div style={{ width: 170 }}><Field label="گروه‌بندی">
          <select className="select" value={group} onChange={(e) => setGroup(e.target.value)}>
            {Object.entries(GROUP_LABELS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
        </Field></div>
        {data && <>
          <span className="grow" />
          <button className="btn btn-sm" onClick={() => exportCSV('sales-report.csv', ['عنوان', 'فروش', 'برگشت', 'خالص', 'بهای تمام‌شده', 'سود'], data.rows.map((r: any) => [r.label, r.sales, r.returns, r.net, r.cogs, r.profit]))}>خروجی CSV</button>
          <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش فروش و سود', `${GROUP_LABELS[group]} — از ${from} تا ${to}`, ['عنوان', 'فروش', 'برگشت', 'خالص', 'بهای تمام‌شده', 'سود'], data.rows.map((r: any) => [r.label, money(r.sales), money(r.returns), money(r.net), money(r.cogs), money(r.profit)]), settings, `فروش خالص: ${money(t.net_sales)} تومان — سود ناخالص: ${money(t.profit)} تومان`)}>چاپ / PDF</button>
        </>}
      </Range>
      {loading || !data ? <Spinner /> : (
        <>
          <div className="stats-grid">
            <Stat label="فروش خالص" value={money(t.net_sales) + ' تومان'} sub={`فروش ${money(t.gross_sales)} − برگشت ${money(t.returns)}`} tone="green" />
            <Stat label="بهای تمام‌شده" value={money(t.cogs) + ' تومان'} />
            <Stat label="سود ناخالص" value={money(t.profit) + ' تومان'} sub={`حاشیه سود: ${t.net_sales > 0 ? fmt(t.profit / t.net_sales * 100, 1) : '0'}٪`} tone={t.profit >= 0 ? 'green' : 'red'} />
            <Stat label="تعداد اسناد" value={`${fmt(t.invoice_count)} فروش / ${fmt(t.return_count)} برگشت`} sub={`تخفیف ${money(t.discount)} — مالیات ${money(t.tax)}`} tone="blue" />
          </div>
          {isFree ? (
            <Card title="نمودار فروش خالص">
              <div className="empty">نمودارها در پلن رایگان غیرفعال است. با فعال‌سازی کد نصب پولی، نمودارها فعال می‌شوند.</div>
            </Card>
          ) : (
            <Card title="نمودار فروش خالص">
              <BarChart height={170} data={data.rows.slice(0, 30).map((r: any) => ({ label: group === 'day' ? r.label.slice(8) : r.label.slice(0, 12), value: r.net }))} />
            </Card>
          )}
          <Card title={`جزئیات (${data.rows.length})`}>
            {data.rows.length === 0 ? <Empty text="داده‌ای در این بازه نیست." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>{GROUP_LABELS[group].replace('بر اساس ', '')}</th><th className="num">فروش</th><th className="num">برگشت</th><th className="num">خالص</th><th className="num">بهای تمام‌شده</th><th className="num">سود</th><th className="num">تعداد</th></tr></thead>
                  <tbody>{data.rows.map((r: any, i: number) => (
                    <tr key={i}><td>{r.label}</td><td className="num">{money(r.sales)}</td><td className="num">{money(r.returns)}</td><td className="num">{money(r.net)}</td><td className="num">{money(r.cogs)}</td><td className="num"><b>{money(r.profit)}</b></td><td className="num">{fmt(r.count)}</td></tr>
                  ))}</tbody>
                </table>
              </div>
            )}
            {group !== 'day' && group !== 'month' && <div className="muted" style={{ marginTop: 8 }}>در گروه‌بندی کالا/گروه/مشتری، فروش هر ردیف بر اساس جمع ردیف‌های فاکتور (پس از تخفیف ردیف) است؛ تخفیف کل فاکتور در جمع کل لحاظ شده است.</div>}
          </Card>
        </>
      )}
    </>
  )
}

function PurchasesReport() {
  const { settings } = useApp()
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(range[0])
  const [to, setTo] = useState(range[1])
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/purchases?' + new URLSearchParams({ from, to })).then(setData).catch(() => {}) }, [from, to])
  return (
    <>
      <Range from={from} to={to} setFrom={setFrom} setTo={setTo}>
        {data && <>
          <span className="grow" />
          <button className="btn btn-sm" onClick={() => exportCSV('purchases-report.csv', ['تاریخ', 'شماره', 'نوع', 'تأمین‌کننده', 'مبلغ', 'مالیات', 'وضعیت'], data.rows.map((r: any) => [r.date, r.number, r.doc_type === 'return' ? 'برگشت' : 'خرید', r.supplier_name, r.total, r.tax, r.status]))}>خروجی CSV</button>
          <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش خرید', `از ${from} تا ${to}`, ['تاریخ', 'شماره', 'نوع', 'تأمین‌کننده', 'مبلغ', 'مالیات'], data.rows.map((r: any) => [r.date, r.number, r.doc_type === 'return' ? 'برگشت' : 'خرید', r.supplier_name, money(r.total), money(r.tax)]), settings, `جمع خرید: ${money(data.net)} تومان`)}>چاپ / PDF</button>
        </>}
      </Range>
      {!data ? <Spinner /> : (
        <>
          <div className="stats-grid">
            <Stat label="جمع خرید" value={money(data.net) + ' تومان'} tone="blue" />
            <Stat label="تعداد فاکتور خرید" value={fmt(data.purchase_count)} />
            <Stat label="برگشت به تأمین‌کننده" value={money(data.returns) + ' تومان'} />
            <Stat label="مالیات خرید" value={money(data.tax) + ' تومان'} />
          </div>
          <Card title={`اسناد خرید (${data.rows.length})`}>
            {data.rows.length === 0 ? <Empty text="سندی در این بازه نیست." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>تاریخ</th><th>شماره</th><th>نوع</th><th>تأمین‌کننده</th><th className="num">مبلغ کل</th><th className="num">مالیات</th><th>وضعیت</th></tr></thead>
                  <tbody>{data.rows.map((r: any, i: number) => (
                    <tr key={i} className={r.status === 'voided' ? 'voided' : ''}><td className="mono">{r.date}</td><td className="mono" dir="ltr">{r.number}</td><td>{r.doc_type === 'return' ? 'برگشت' : 'خرید'}</td><td>{r.supplier_name || '—'}</td><td className="num">{money(r.total)}</td><td className="num">{money(r.tax)}</td><td>{r.status === 'voided' ? 'ابطال‌شده' : 'تأییدشده'}</td></tr>
                  ))}</tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      )}
    </>
  )
}

function InventoryReport() {
  const { settings } = useApp()
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/inventory').then(setData).catch(() => {}) }, [])
  if (!data) return <Spinner />
  return (
    <>
      <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
        <Stat label="ارزش کل موجودی" value={money(data.total_value) + ' تومان'} tone="green" />
        <Stat label="تعداد اقلام" value={fmt(data.rows.length)} />
        <Stat label="اقلام زیر حداقل موجودی" value={fmt(data.low_count)} tone={data.low_count > 0 ? 'amber' : ''} />
      </div>
      <Card title="ارزیابی موجودی" actions={<div className="row">
        <button className="btn btn-sm" onClick={() => exportCSV('inventory-valuation.csv', ['کالا', 'واحد', 'موجودی', 'بهای تمام‌شده', 'ارزش', 'حداقل موجودی'], data.rows.map((r: any) => [r.name, r.unit, r.stock, r.cost, r.value, r.min_stock]))}>خروجی CSV</button>
        <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش ارزیابی موجودی', 'تا تاریخ ' + data.as_of, ['کالا', 'واحد', 'موجودی', 'بهای تمام‌شده', 'ارزش', 'کمبود'], data.rows.map((r: any) => [r.name, r.unit, qty(r.stock), money(r.cost), money(r.value), r.low ? 'بله' : '']), settings, `ارزش کل موجودی: ${money(data.total_value)} تومان`)}>چاپ / PDF</button>
      </div>}>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>کالا</th><th>واحد</th><th className="num">موجودی</th><th className="num">بهای تمام‌شده</th><th className="num">ارزش موجودی</th><th className="num">حداقل</th><th>وضعیت</th></tr></thead>
            <tbody>{data.rows.map((r: any) => (
              <tr key={r.product_id}><td>{r.name}</td><td>{r.unit}</td><td className="num">{qty(r.stock)}</td><td className="num">{money(r.cost)}</td><td className="num">{money(r.value)}</td><td className="num">{qty(r.min_stock)}</td><td>{r.low ? <span className="badge amber">کمبود</span> : <span className="badge green">عادی</span>}</td></tr>
            ))}</tbody>
            <tfoot><tr><td colSpan={4}>جمع ارزش موجودی</td><td className="num">{money(data.total_value)}</td><td colSpan={2} /></tr></tfoot>
          </table>
        </div>
      </Card>
    </>
  )
}

function DebtsReport() {
  const { settings } = useApp()
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/customer-debts').then(setData).catch(() => {}) }, [])
  if (!data) return <Spinner />
  return (
    <>
      <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
        <Stat label="جمع بدهی مشتریان" value={money(data.total) + ' تومان'} tone="amber" />
        <Stat label="اقساط سررسیدشده" value={money(data.total_overdue) + ' تومان'} tone="red" />
        <Stat label="تعداد بدهکاران" value={fmt(data.rows.length)} />
      </div>
      <Card title="بدهی مشتریان" actions={<div className="row">
        <button className="btn btn-sm" onClick={() => exportCSV('customer-debts.csv', ['مشتری', 'تلفن', 'بدهی', 'اقساط سررسیدشده'], data.rows.map((r: any) => [r.name, r.phone, r.balance, r.overdue]))}>خروجی CSV</button>
        <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش بدهی مشتریان', 'تا تاریخ ' + data.as_of, ['مشتری', 'تلفن', 'بدهی', 'اقساط سررسیدشده'], data.rows.map((r: any) => [r.name, r.phone, money(r.balance), money(r.overdue)]), settings, `جمع بدهی: ${money(data.total)} تومان — سررسیدشده: ${money(data.total_overdue)} تومان`)}>چاپ / PDF</button>
      </div>}>
        {data.rows.length === 0 ? <Empty text="مشتری بدهکاری وجود ندارد." /> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>مشتری</th><th>تلفن</th><th className="num">بدهی</th><th className="num">اقساط سررسیدشده</th></tr></thead>
              <tbody>{data.rows.map((r: any) => <tr key={r.customer_id}><td><b>{r.name}</b></td><td className="mono" dir="ltr">{r.phone || '—'}</td><td className="num">{money(r.balance)}</td><td className="num">{r.overdue > 0 ? <span className="badge red">{money(r.overdue)}</span> : '—'}</td></tr>)}</tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  )
}

function ChequesReport() {
  const { settings } = useApp()
  const [range] = useState(todayMonthRange())
  const [from, setFrom] = useState(currentMonth() + '/01')
  const [to, setTo] = useState(range[1])
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/cheques?' + new URLSearchParams({ from, to })).then(setData).catch(() => {}) }, [from, to])
  return (
    <>
      <Range from={from} to={to} setFrom={setFrom} setTo={setTo}>
        {data && <>
          <span className="grow" />
          <button className="btn btn-sm" onClick={() => exportCSV('cheques-report.csv', ['سررسید', 'شماره', 'بانک', 'طرف حساب', 'نوع', 'مبلغ', 'وضعیت'], data.rows.map((r: any) => [r.due_date, r.number, r.bank, r.party_name, r.direction === 'received' ? 'دریافتی' : 'پرداختنی', r.amount, r.status]))}>خروجی CSV</button>
          <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش چک‌ها', `سررسید از ${from} تا ${to}`, ['سررسید', 'شماره', 'بانک', 'طرف حساب', 'نوع', 'مبلغ', 'وضعیت'], data.rows.map((r: any) => [r.due_date, r.number, r.bank, r.party_name, r.direction === 'received' ? 'دریافتی' : 'پرداختنی', money(r.amount), r.status]), settings)}>چاپ / PDF</button>
        </>}
      </Range>
      {!data ? <Spinner /> : (
        <>
          <div className="stats-grid" style={{ gridTemplateColumns: 'repeat(3, minmax(0,1fr))' }}>
            <Stat label="چک‌های دریافتی در جریان" value={money(data.received_pending) + ' تومان'} tone="amber" />
            <Stat label="چک‌های پرداختنی در جریان" value={money(data.issued_pending) + ' تومان'} tone="blue" />
            <Stat label="تعداد چک‌ها" value={fmt(data.rows.length)} />
          </div>
          <Card title="چک‌ها">
            {data.rows.length === 0 ? <Empty text="چکی در این بازه نیست." /> : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>سررسید</th><th>شماره</th><th>بانک</th><th>طرف حساب</th><th>نوع</th><th className="num">مبلغ</th><th>وضعیت</th></tr></thead>
                  <tbody>{data.rows.map((r: any) => <tr key={r.id}><td className="mono">{r.due_date}</td><td className="mono" dir="ltr">{r.number}</td><td>{r.bank}</td><td>{r.party_name}</td><td>{r.direction === 'received' ? 'دریافتی' : 'پرداختنی'}</td><td className="num">{money(r.amount)}</td><td>{r.status === 'pending' ? 'در جریان' : r.status === 'cashed' ? 'وصول‌شده' : 'برگشتی'}</td></tr>)}</tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      )}
    </>
  )
}

function PayrollReport() {
  const { settings } = useApp()
  const [ym, setYm] = useState(currentMonth())
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/payroll?year_month=' + encodeURIComponent(ym)).then(setData).catch(() => {}) }, [ym])
  return (
    <>
      <Card><div className="row"><Field label="ماه (YYYY/MM)"><input className="input" style={{ width: 130 }} dir="ltr" value={ym} onChange={(e) => setYm(e.target.value)} /></Field>
        <span className="grow" />
        {data && <>
          <button className="btn btn-sm" onClick={() => exportCSV('payroll-' + ym.replace('/', '-') + '.csv', ['کارمند', 'حقوق پایه', 'مزایا', 'کسورات', 'مساعده', 'خالص'], data.rows.map((r: any) => [r.employee_name, r.base_salary, r.additions, r.deductions, r.advance, r.net]))}>خروجی CSV</button>
          <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش حقوق و دستمزد', 'ماه ' + ym, ['کارمند', 'حقوق پایه', 'مزایا', 'کسورات', 'مساعده', 'خالص'], data.rows.map((r: any) => [r.employee_name, money(r.base_salary), money(r.additions), money(r.deductions), money(r.advance), money(r.net)]), settings, `جمع خالص پرداختی: ${money(data.total_net)} تومان`)}>چاپ / PDF</button>
        </>}
      </div></Card>
      {!data ? <Spinner /> : (
        <Card title={`حقوق ماه ${ym}`}>
          {data.rows.length === 0 ? <Empty text="فیش حقوقی برای این ماه نیست." /> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>کارمند</th><th className="num">حقوق پایه</th><th className="num">مزایا</th><th className="num">کسورات</th><th className="num">مساعده</th><th className="num">خالص پرداختی</th><th>تاریخ</th></tr></thead>
                <tbody>{data.rows.map((r: any) => <tr key={r.id}><td><b>{r.employee_name}</b></td><td className="num">{money(r.base_salary)}</td><td className="num">{money(r.additions)}</td><td className="num">{money(r.deductions)}</td><td className="num">{money(r.advance)}</td><td className="num"><b>{money(r.net)}</b></td><td className="mono">{r.date}</td></tr>)}</tbody>
                <tfoot><tr><td colSpan={5}>جمع</td><td className="num">{money(data.total_net)}</td><td /></tr></tfoot>
              </table>
            </div>
          )}
        </Card>
      )}
    </>
  )
}

function AttendanceReport() {
  const { settings } = useApp()
  const [ym, setYm] = useState(currentMonth())
  const [data, setData] = useState<any>(null)
  useEffect(() => { api('/api/reports/attendance?year_month=' + encodeURIComponent(ym)).then(setData).catch(() => {}) }, [ym])
  return (
    <>
      <Card><div className="row"><Field label="ماه (YYYY/MM)"><input className="input" style={{ width: 130 }} dir="ltr" value={ym} onChange={(e) => setYm(e.target.value)} /></Field>
        <span className="grow" />
        {data && <>
          <button className="btn btn-sm" onClick={() => exportCSV('attendance-' + ym.replace('/', '-') + '.csv', ['کارمند', 'روزهای کاری', 'مرخصی', 'استراحت', 'ساعت کار'], data.rows.map((r: any) => [r.name, r.work_days, r.leave_days, r.rest_days, r.hours]))}>خروجی CSV</button>
          <button className="btn btn-sm" onClick={() => reportPrintHTML('گزارش حضور و غیاب', 'ماه ' + ym, ['کارمند', 'سمت', 'روز کاری', 'مرخصی', 'استراحت', 'ساعت کار'], data.rows.map((r: any) => [r.name, r.position, fmt(r.work_days), fmt(r.leave_days), fmt(r.rest_days), fmt(r.hours, 2)]), settings)}>چاپ / PDF</button>
        </>}
      </div></Card>
      {!data ? <Spinner /> : (
        <Card title={`حضور و غیاب ماه ${ym}`}>
          {data.rows.length === 0 ? <Empty text="کارمند فعالی نیست." /> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>کارمند</th><th>سمت</th><th className="num">روزهای کاری</th><th className="num">مرخصی</th><th className="num">استراحت</th><th className="num">جمع ساعت کار</th></tr></thead>
                <tbody>{data.rows.map((r: any) => <tr key={r.employee_id}><td><b>{r.name}</b></td><td>{r.position || '—'}</td><td className="num">{fmt(r.work_days)}</td><td className="num">{fmt(r.leave_days)}</td><td className="num">{fmt(r.rest_days)}</td><td className="num">{fmt(r.hours, 2)}</td></tr>)}</tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </>
  )
}
