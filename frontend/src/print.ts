import { fmt, money } from './ui'

const baseCSS = `
@page { size: A4; margin: 12mm; }
* { box-sizing: border-box; }
body { font-family: Vazirmatn, Tahoma, sans-serif; color: #1b2a23; font-size: 12px; direction: rtl; margin: 0; }
h1 { font-size: 20px; margin: 0; }
h2 { font-size: 15px; margin: 0 0 8px; }
.muted { color: #667a70; }
.header { display: flex; justify-content: space-between; align-items: flex-start; border-bottom: 2px solid #2f7d5d; padding-bottom: 10px; margin-bottom: 14px; }
.shop-name { font-size: 18px; font-weight: 700; color: #1f5242; }
.logo { max-height: 64px; max-width: 160px; object-fit: contain; }
.meta { display: flex; gap: 24px; flex-wrap: wrap; margin-bottom: 12px; font-size: 12px; }
.meta div b { color: #1f5242; }
table { width: 100%; border-collapse: collapse; margin-bottom: 12px; }
th, td { border: 1px solid #cfdcd5; padding: 6px 8px; text-align: right; }
th { background: #eef5f1; font-weight: 600; }
td.num, th.num { text-align: left; direction: ltr; white-space: nowrap; }
.totals { width: 320px; margin-inline-start: auto; }
.totals td { border: none; padding: 4px 8px; }
.totals tr.grand td { font-weight: 700; font-size: 14px; border-top: 2px solid #2f7d5d; }
.footer { margin-top: 18px; display: flex; justify-content: space-between; gap: 20px; }
.sign { flex: 1; border-top: 1px dashed #9fb3a8; padding-top: 6px; text-align: center; color: #55685e; }
.note { background: #f5f8f6; border-radius: 6px; padding: 8px 10px; margin: 8px 0; }
@media print { .no-print { display: none; } }
`

export function printHTML(title: string, content: string) {
  const old = document.getElementById('hb-print-frame')
  if (old) old.remove()
  const iframe = document.createElement('iframe')
  iframe.id = 'hb-print-frame'
  iframe.style.position = 'fixed'
  iframe.style.left = '-9999px'
  iframe.style.width = '0'
  iframe.style.height = '0'
  document.body.appendChild(iframe)
  const doc = iframe.contentWindow!.document
  doc.open()
  doc.write(`<!doctype html><html dir="rtl" lang="fa"><head><meta charset="utf-8"><title>${title}</title><style>${baseCSS}</style></head><body>${content}</body></html>`)
  doc.close()
  setTimeout(() => {
    try {
      iframe.contentWindow!.focus()
      iframe.contentWindow!.print()
    } catch { /* ignore */ }
  }, 350)
}

export function shopHeader(settings: any, docTitle: string, extra = '') {
  const logo = settings?.logo ? `<img class="logo" src="${settings.logo}" />` : ''
  return `
  <div class="header">
    <div style="display:flex;gap:12px;align-items:center">${logo}<div>
      <div class="shop-name">${settings?.shop_name || 'فروشگاه من'}</div>
      <div class="muted">${settings?.shop_address || ''}</div>
      <div class="muted">${settings?.shop_phone ? 'تلفن: ' + settings.shop_phone : ''}</div>
    </div></div>
    <div style="text-align:left"><h1>${docTitle}</h1><div class="muted">${extra}</div></div>
  </div>`
}

export function invoicePrintHTML(sale: any, settings: any) {
  const title = sale.doc_type === 'proforma' ? 'پیش‌فاکتور' : sale.doc_type === 'return' ? 'برگشت از فروش' : 'فاکتور فروش'
  const rows = (sale.items || []).map((it: any, i: number) => `
    <tr>
      <td>${i + 1}</td>
      <td>${it.description}</td>
      <td class="num">${fmt(it.qty, 3)}</td>
      <td class="num">${money(it.unit_price)}</td>
      <td class="num">${money(it.discount)}</td>
      <td class="num">${money(it.total)}</td>
    </tr>`).join('')
  const content = `
    ${shopHeader(settings, title, 'شماره: ' + sale.number)}
    <div class="meta">
      <div><b>تاریخ:</b> ${sale.date}</div>
      <div><b>مشتری:</b> ${sale.customer_name || 'متفرقه'}</div>
      <div><b>انبار:</b> ${sale.warehouse_name || '-'}</div>
      <div><b>سری:</b> ${sale.series === 'official' ? 'رسمی' : 'غیررسمی'}</div>
    </div>
    <table>
      <thead><tr><th style="width:32px">#</th><th>شرح کالا / خدمت</th><th class="num" style="width:70px">تعداد</th><th class="num" style="width:100px">قیمت واحد</th><th class="num" style="width:90px">تخفیف</th><th class="num" style="width:110px">مبلغ کل</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
    <table class="totals">
      <tr><td>جمع اقلام</td><td class="num">${money(sale.subtotal)}</td></tr>
      ${sale.discount ? `<tr><td>تخفیف</td><td class="num">${money(sale.discount)}</td></tr>` : ''}
      ${sale.tax ? `<tr><td>مالیات بر ارزش افزوده (${fmt(sale.tax_rate, 2)}٪)</td><td class="num">${money(sale.tax)}</td></tr>` : ''}
      <tr class="grand"><td>مبلغ قابل پرداخت</td><td class="num">${money(sale.total)} تومان</td></tr>
      ${sale.doc_type !== 'proforma' ? `
        <tr><td>پرداخت نقدی</td><td class="num">${money(sale.paid_cash)}</td></tr>
        <tr><td>پرداخت کارتی</td><td class="num">${money(sale.paid_card)}</td></tr>
        <tr><td>${sale.doc_type === 'return' ? 'بستانکاری مشتری' : 'نسیه'}</td><td class="num">${money(sale.credit)}</td></tr>
      ` : ''}
    </table>
    ${sale.note ? `<div class="note"><b>توضیحات:</b> ${sale.note}</div>` : ''}
    ${(sale.installments && sale.installments.length) ? `<h2>اقساط</h2><table><thead><tr><th>#</th><th>سررسید</th><th class="num">مبلغ</th><th class="num">پرداخت‌شده</th><th>وضعیت</th></tr></thead><tbody>${sale.installments.map((x: any, i: number) => `<tr><td>${i + 1}</td><td>${x.due_date}</td><td class="num">${money(x.amount)}</td><td class="num">${money(x.paid_amount)}</td><td>${x.status === 'paid' ? 'تسویه' : x.status === 'partial' ? 'ناقص' : 'در انتظار'}</td></tr>`).join('')}</tbody></table>` : ''}
    <div class="footer">
      <div class="sign">مهر و امضای فروشنده</div>
      <div class="sign">امضای خریدار</div>
    </div>
    <p class="muted" style="margin-top:14px;text-align:center">صادرشده با HarmonyBill</p>
  `
  printHTML(title + ' ' + sale.number, content)
}

export function reportPrintHTML(title: string, subtitle: string, columns: string[], rows: any[][], settings: any, summary?: string) {
  const head = columns.map((c, i) => `<th${i > 0 ? ' class="num"' : ''}>${c}</th>`).join('')
  const body = rows.map((r) => '<tr>' + r.map((c, i) => `<td${i > 0 ? ' class="num"' : ''}>${c === null || c === undefined ? '' : c}</td>`).join('') + '</tr>').join('')
  const content = `
    ${shopHeader(settings, title, subtitle)}
    ${summary ? `<div class="note">${summary}</div>` : ''}
    <table><thead><tr>${head}</tr></thead><tbody>${body || `<tr><td colspan="${columns.length}" style="text-align:center">داده‌ای نیست</td></tr>`}</tbody></table>
    <p class="muted" style="text-align:center;margin-top:16px">صادرشده با HarmonyBill — ${new Date().toLocaleString('fa-IR')}</p>
  `
  printHTML(title, content)
}

export function receiptTextHTML(sale: any, settings: any) {
  // printable HTML preview approximating the thermal receipt
  const line = '<div style="border-top:1px dashed #999;margin:6px 0"></div>'
  const rows = (sale.items || []).map((it: any) => `<div>${it.description}</div><div style="display:flex;justify-content:space-between"><span>${fmt(it.qty, 3)} × ${money(it.unit_price)}</span><span>${money(it.total)}</span></div>`).join('')
  return `
    <div style="width:72mm;margin:0 auto;font-size:11px;line-height:1.7">
      <div style="text-align:center;font-size:15px;font-weight:700">${settings?.shop_name || ''}</div>
      <div style="text-align:center">${settings?.shop_phone || ''}</div>
      <div style="text-align:center">${settings?.shop_address || ''}</div>
      ${line}
      <div>شماره: ${sale.number}</div>
      <div>تاریخ: ${sale.date}</div>
      ${sale.customer_name ? `<div>مشتری: ${sale.customer_name}</div>` : ''}
      ${line}
      ${rows}
      ${line}
      <div style="display:flex;justify-content:space-between"><span>جمع اقلام</span><span>${money(sale.subtotal)}</span></div>
      ${sale.discount ? `<div style="display:flex;justify-content:space-between"><span>تخفیف</span><span>${money(sale.discount)}</span></div>` : ''}
      ${sale.tax ? `<div style="display:flex;justify-content:space-between"><span>مالیات</span><span>${money(sale.tax)}</span></div>` : ''}
      <div style="display:flex;justify-content:space-between;font-weight:700;font-size:13px"><span>مبلغ کل</span><span>${money(sale.total)}</span></div>
      ${sale.paid_cash ? `<div style="display:flex;justify-content:space-between"><span>نقدی</span><span>${money(sale.paid_cash)}</span></div>` : ''}
      ${sale.paid_card ? `<div style="display:flex;justify-content:space-between"><span>کارتی</span><span>${money(sale.paid_card)}</span></div>` : ''}
      ${sale.credit ? `<div style="display:flex;justify-content:space-between"><span>نسیه</span><span>${money(sale.credit)}</span></div>` : ''}
      ${line}
      <div style="text-align:center">${settings?.receipt_footer || ''}</div>
    </div>`
}
