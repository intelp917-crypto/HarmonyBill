// Jalali calendar utilities (port of the jalaali algorithm)

const breaks = [-61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210, 1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178]
const div = (a: number, b: number) => Math.trunc(a / b)
const mod = (a: number, b: number) => a - b * Math.trunc(a / b)

function jalCal(jy: number, withoutLeap = false) {
  const bl = breaks.length
  let gy = jy + 621
  let leapJ = -14
  let jp = breaks[0]
  let jump = 0
  for (let i = 1; i < bl; i++) {
    const jm = breaks[i]
    jump = jm - jp
    if (jy < jm) break
    leapJ = leapJ + div(jump, 33) * 8 + div(mod(jump, 33), 4)
    jp = jm
  }
  let n = jy - jp
  leapJ = leapJ + div(n, 33) * 8 + div(mod(n, 33) + 3, 4)
  if (mod(jump, 33) === 4 && jump - n === 4) leapJ += 1
  const leapG = div(gy, 4) - div((div(gy, 100) + 1) * 3, 4) - 150
  const march = 20 + leapJ - leapG
  let leap = 0
  if (!withoutLeap) {
    if (jump - n < 6) n = n - jump + div(jump + 4, 33) * 33
    leap = mod(mod(n + 1, 33) - 1, 4)
    if (leap === -1) leap = 4
  }
  return { leap, gy, march }
}

function g2d(gy: number, gm: number, gd: number) {
  let d = div((gy + div(gm - 8, 6) + 100100) * 1461, 4) + div(153 * mod(gm + 9, 12) + 2, 5) + gd - 34840408
  d = d - div(div(gy + 100100 + div(gm - 8, 6), 100) * 3, 4) + 752
  return d
}

function d2g(jdn: number) {
  let j = 4 * jdn + 139361631
  j = j + div(div(4 * jdn + 183187720, 146097) * 3, 4) * 4 - 3908
  const i = div(mod(j, 1461), 4) * 5 + 308
  const gd = div(mod(i, 153), 5) + 1
  const gm = mod(div(i, 153), 12) + 1
  const gy = div(j, 1461) - 100100 + div(8 - gm, 6)
  return { gy, gm, gd }
}

export function j2d(jy: number, jm: number, jd: number) {
  const r = jalCal(jy, true)
  return g2d(r.gy, 3, r.march) + (jm - 1) * 31 - div(jm, 7) * (jm - 7) + jd - 1
}

export function d2j(jdn: number) {
  const g = d2g(jdn)
  let jy = g.gy - 621
  const r = jalCal(jy, false)
  const jdn1f = g2d(g.gy, 3, r.march)
  let k = jdn - jdn1f
  let jm: number, jd: number
  if (k >= 0) {
    if (k <= 185) {
      jm = 1 + div(k, 31)
      jd = mod(k, 31) + 1
      return { jy, jm, jd }
    } else {
      k -= 186
    }
  } else {
    jy -= 1
    k += 179
    if (r.leap === 1) k += 1
  }
  jm = 7 + div(k, 30)
  jd = mod(k, 30) + 1
  return { jy, jm, jd }
}

export function toJalali(date: Date) {
  return d2j(g2d(date.getFullYear(), date.getMonth() + 1, date.getDate()))
}

export function pad2(n: number) { return n < 10 ? '0' + n : '' + n }
export function fmtJ(jy: number, jm: number, jd: number) { return `${jy}/${pad2(jm)}/${pad2(jd)}` }
export function todayJ() { const j = toJalali(new Date()); return fmtJ(j.jy, j.jm, j.jd) }
export function currentMonth() { return todayJ().slice(0, 7) }

export function isLeap(jy: number) { return j2d(jy + 1, 1, 1) - j2d(jy, 1, 1) === 366 }
export function daysInMonth(jy: number, jm: number) {
  if (jm <= 6) return 31
  if (jm <= 11) return 30
  return isLeap(jy) ? 30 : 29
}

export function parseJ(s: string): { jy: number; jm: number; jd: number } | null {
  if (!s) return null
  const p = s.trim().replace(/-/g, '/').split('/')
  if (p.length !== 3) return null
  const jy = Number(p[0]), jm = Number(p[1]), jd = Number(p[2])
  if (!Number.isInteger(jy) || !Number.isInteger(jm) || !Number.isInteger(jd)) return null
  if (jy < 1300 || jy > 1500 || jm < 1 || jm > 12 || jd < 1 || jd > daysInMonth(jy, jm)) return null
  return { jy, jm, jd }
}

export function validJ(s: string) { return parseJ(s) !== null }

export function addDaysJ(s: string, days: number) {
  const p = parseJ(s)
  if (!p) return s
  return fmtJ2(d2j(j2d(p.jy, p.jm, p.jd) + days))
}

function fmtJ2(p: { jy: number; jm: number; jd: number }) { return fmtJ(p.jy, p.jm, p.jd) }

export function diffDays(a: string, b: string) {
  const pa = parseJ(a), pb = parseJ(b)
  if (!pa || !pb) return 0
  return j2d(pb.jy, pb.jm, pb.jd) - j2d(pa.jy, pa.jm, pa.jd)
}

export function weekdayOf(jy: number, jm: number, jd: number) {
  const r = jalCal(jy, true)
  const g = d2g(g2d(r.gy, 3, r.march) + (jm - 1) * 31 - div(jm, 7) * (jm - 7) + jd - 1)
  return new Date(g.gy, g.gm - 1, g.gd).getDay() // 0=Sun ... 6=Sat
}

export const MONTHS = ['فروردین', 'اردیبهشت', 'خرداد', 'تیر', 'مرداد', 'شهریور', 'مهر', 'آبان', 'آذر', 'دی', 'بهمن', 'اسفند']
// week starts on Saturday: map JS getDay (0=Sun..6=Sat) to column 0..6
export function weekCol(jsDay: number) { return (jsDay + 1) % 7 }
export const WEEKDAYS = ['ش', 'ی', 'د', 'س', 'چ', 'پ', 'ج']

export function monthLabel(ym: string) {
  const p = ym.split('/')
  if (p.length < 2) return ym
  const m = Number(p[1])
  return `${MONTHS[m - 1] || p[1]} ${p[0]}`
}

export function firstOfMonth(ym: string) { return ym + '/01' }
export function todayMonthRange(): [string, string] { const t = todayJ(); return [t.slice(0, 7) + '/01', t] }
