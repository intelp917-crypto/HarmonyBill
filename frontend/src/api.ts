export type User = { id: number; username: string; full_name: string; role: string; active: boolean }

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

const TOKEN_KEY = 'hb_token'

export function getToken() { return localStorage.getItem(TOKEN_KEY) || '' }
export function setToken(t: string) {
  if (t) localStorage.setItem(TOKEN_KEY, t)
  else localStorage.removeItem(TOKEN_KEY)
}

type Opts = { method?: string; body?: any; headers?: Record<string, string>; raw?: boolean }

export async function api<T = any>(path: string, opts: Opts = {}): Promise<T> {
  const headers: Record<string, string> = { ...(opts.headers || {}) }
  const token = getToken()
  if (token) headers['Authorization'] = 'Bearer ' + token
  let body: any = opts.body
  if (body !== undefined && typeof body !== 'string' && !(body instanceof Blob) && !(body instanceof ArrayBuffer)) {
    if (!headers['Content-Type']) headers['Content-Type'] = 'application/json'
    body = JSON.stringify(body)
  }
  let res: Response
  try {
    res = await fetch(path, { method: opts.method || 'GET', headers, body })
  } catch {
    throw new ApiError(0, 'NETWORK', 'ارتباط با سرور برنامه برقرار نشد')
  }
  if (opts.raw) {
    if (!res.ok) {
      let data: any = null
      try { data = await res.json() } catch { /* ignore */ }
      if (res.status === 401) window.dispatchEvent(new Event('hb-unauthorized'))
      throw new ApiError(res.status, data?.code || 'ERROR', data?.error || 'خطای نامشخص')
    }
    return (await res.blob()) as any
  }
  const text = await res.text()
  let data: any = null
  try { data = text ? JSON.parse(text) : null } catch { data = text }
  if (!res.ok) {
    if (res.status === 401 && path !== '/api/auth/login') window.dispatchEvent(new Event('hb-unauthorized'))
    throw new ApiError(res.status, data?.code || 'ERROR', data?.error || 'خطای نامشخص')
  }
  return data as T
}

export function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 5000)
}

export async function downloadFile(path: string, body: any, fallbackName: string) {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + getToken() },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    let data: any = null
    try { data = await res.json() } catch { /* ignore */ }
    throw new ApiError(res.status, data?.code || 'ERROR', data?.error || 'خطای دانلود فایل')
  }
  const cd = res.headers.get('Content-Disposition') || ''
  const m = cd.match(/filename="?([^";]+)"?/)
  saveBlob(await res.blob(), m ? m[1] : fallbackName)
}

export function exportCSV(filename: string, headers: string[], rows: any[][]) {
  const esc = (v: any) => {
    const s = v === null || v === undefined ? '' : String(v)
    return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s
  }
  const csv = '\ufeff' + [headers.map(esc).join(','), ...rows.map((r) => r.map(esc).join(','))].join('\r\n')
  saveBlob(new Blob([csv], { type: 'text/csv;charset=utf-8' }), filename)
}

export const ROLE_LABELS: Record<string, string> = {
  admin: 'مدیر',
  cashier: 'فروشنده / صندوق‌دار',
  warehouse: 'انباردار',
  accountant: 'حساب‌دار',
}

export const METHOD_LABELS: Record<string, string> = { cash: 'نقدی', card: 'کارتخوان', cheque: 'چک', credit: 'نسیه' }
export const DOC_LABELS: Record<string, string> = { invoice: 'فاکتور فروش', proforma: 'پیش‌فاکتور', return: 'برگشت از فروش' }
export const CHEQUE_STATUS: Record<string, string> = { pending: 'در جریان', cashed: 'وصول‌شده', bounced: 'برگشتی' }
