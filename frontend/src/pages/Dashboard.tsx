import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, DOC_LABELS } from '../api'
import { useApp } from '../App'
import { BarChart, Card, Page, Spinner, Stat, fmt, money, qty, useToast } from '../ui'

export default function Dashboard() {
  const { user, license } = useApp()
  const isFree = !!license && license.plan === 'free'
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(true)
  const toast = useToast()
  const load = async () => {
    try { setData(await api('/api/dashboard')) } catch (e: any) { toast(e.message, 'err') } finally { setLoading(false) }
  }
  useEffect(() => { load() }, [])

  if (loading) return <Spinner text="در حال دریافت داشبورد…" />
  if (!data) return <div className="empty">داده‌ای موجود نیست.</div>
  const mt = data.month_totals || {}

  return (
    <Page title="داشبورد" subtitle={`امروز ${data.today} — خلاصه وضعیت فروشگاه`}
      actions={user.role === 'admin' || user.role === 'cashier' ? <Link to="/pos" className="btn btn-primary">رفتن به صندوق فروش</Link> : undefined}>
      <div className="stats-grid">
        <Stat label="فروش امروز" value={money(data.today_total) + ' تومان'} sub={`${fmt(data.today_count)} فاکتور`} tone="green" />
        <Stat label="فروش این ماه" value={money(mt.net_sales) + ' تومان'} sub={`${fmt(mt.invoice_count)} فاکتور، ${fmt(mt.return_count)} برگشت`} tone="blue" />
        <Stat label="سود ناخالص این ماه" value={money(mt.profit) + ' تومان'} sub={`بهای تمام‌شده ${money(mt.cogs)}`} tone={mt.profit >= 0 ? 'green' : 'red'} />
        <Stat label="بدهی مشتریان" value={money(data.customer_debt) + ' تومان'} sub={`${fmt(data.overdue_installments_count)} قسط سررسیدشده: ${money(data.overdue_installments_amount)}`} tone={data.customer_debt > 0 ? 'amber' : ''} />
      </div>
      <div className="stats-grid">
        <Stat label="کالاهای زیر حداقل موجودی" value={fmt(data.low_stock_count)} sub="برای مشاهده به انبار بروید" tone={data.low_stock_count > 0 ? 'amber' : ''} />
        <Stat label="چک‌های دریافتنی سررسید ۷ روز آینده" value={money(data.cheques_due_amount) + ' تومان'} sub={`${fmt(data.cheques_due_count)} فقره`} tone={data.cheques_due_count > 0 ? 'amber' : ''} />
        <Stat label="اقساط سررسیدشده" value={money(data.overdue_installments_amount) + ' تومان'} sub={`${fmt(data.overdue_installments_count)} قسط`} tone={data.overdue_installments_count > 0 ? 'red' : ''} />
        <Stat label="تعداد فروش‌های نسیه این ماه" value={fmt(mt.invoice_count ? mt.invoice_count : 0)} sub={`دریافتی نقد ${money(mt.cash)} / کارت ${money(mt.card)}`} />
      </div>

      <div className="grid-2">
        {isFree ? (
          <Card title="نمودار فروش ۱۴ روز گذشته">
            <div className="empty">نمودارها در پلن رایگان غیرفعال است. با فعال‌سازی کد نصب پولی، نمودارها فعال می‌شوند.</div>
          </Card>
        ) : (
          <Card title="نمودار فروش ۱۴ روز گذشته">
            <BarChart data={(data.chart || []).map((c: any) => ({ label: c.label, value: c.total }))} height={170} />
          </Card>
        )}
        <Card title="پرفروش‌ترین کالاهای این ماه">
          {(data.top_products || []).length === 0 ? <div className="empty">هنوز فروشی ثبت نشده است.</div> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>کالا</th><th className="num">تعداد</th><th className="num">مبلغ (تومان)</th></tr></thead>
                <tbody>
                  {data.top_products.map((t: any, i: number) => (
                    <tr key={i}><td>{t.name}</td><td className="num">{qty(t.qty)}</td><td className="num">{money(t.total)}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      </div>

      <Card title="آخرین فاکتورها" actions={<Link className="btn btn-sm" to="/sales">همه فروش‌ها</Link>}>
        {(data.recent_sales || []).length === 0 ? <div className="empty">هنوز فاکتوری ثبت نشده است.</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>شماره</th><th>نوع</th><th>تاریخ</th><th>مشتری</th><th className="num">مبلغ کل (تومان)</th><th>وضعیت</th></tr></thead>
              <tbody>
                {data.recent_sales.map((s: any) => (
                  <tr key={s.id} className={s.status === 'voided' ? 'voided' : ''}>
                    <td className="mono" dir="ltr">{s.number}</td>
                    <td>{DOC_LABELS[s.doc_type] || s.doc_type}</td>
                    <td className="mono">{s.date}</td>
                    <td>{s.customer_name || 'متفرقه'}</td>
                    <td className="num">{money(s.total)}</td>
                    <td>
                      {s.status === 'voided' ? <span className="badge red">ابطال‌شده</span> : s.status === 'proforma' ? <span className="badge amber">پیش‌فاکتور</span> : <span className="badge green">تأییدشده</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </Page>
  )
}
