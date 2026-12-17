
// Jalali calendar conversion (port of the well-known jalaali algorithm).

fn j_div(a: i64, b: i64) -> i64 {
    a / b
}

fn j_mod(a: i64, b: i64) -> i64 {
    let r = a % b;
    if r < 0 {
        r + b
    } else {
        r
    }
}

const JAL_BREAKS: [i64; 20] = [
    -61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210, 1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178,
];

fn jal_cal(jy: i64, without_leap: bool) -> Result<(i64, i64, i64), String> {
    let bl = JAL_BREAKS.len();
    if jy < JAL_BREAKS[0] || jy >= JAL_BREAKS[bl - 1] {
        return Err(format!("سال شمسی نامعتبر: {}", jy));
    }
    let gy = jy + 621;
    let mut leap_j: i64 = -14;
    let mut jp = JAL_BREAKS[0];
    let mut jump = 0i64;
    for i in 1..bl {
        let jm = JAL_BREAKS[i];
        jump = jm - jp;
        if jy < jm {
            break;
        }
        leap_j = leap_j + j_div(jump, 33) * 8 + j_div(j_mod(jump, 33), 4);
        jp = jm;
    }
    let mut n = jy - jp;
    leap_j = leap_j + j_div(n, 33) * 8 + j_div(j_mod(n, 33) + 3, 4);
    if j_mod(jump, 33) == 4 && jump - n == 4 {
        leap_j += 1;
    }
    let leap_g = j_div(gy, 4) - j_div((j_div(gy, 100) + 1) * 3, 4) - 150;
    let march = 20 + leap_j - leap_g;
    let mut leap = 0i64;
    if !without_leap {
        if jump - n < 6 {
            n = n - jump + j_div(jump + 4, 33) * 33;
        }
        leap = j_mod(j_mod(n + 1, 33) - 1, 4);
        if leap == -1 {
            leap = 4;
        }
    }
    Ok((leap, gy, march))
}

fn g2d(gy: i64, gm: i64, gd: i64) -> i64 {
    let mut d = j_div((gy + j_div(gm - 8, 6) + 100100) * 1461, 4)
        + j_div(153 * j_mod(gm + 9, 12) + 2, 5)
        + gd
        - 34840408;
    d = d - j_div(j_div(gy + 100100 + j_div(gm - 8, 6), 100) * 3, 4) + 752;
    d
}

fn d2g(jdn: i64) -> (i64, i64, i64) {
    let mut j = 4 * jdn + 139361631;
    j = j + j_div(j_div(4 * jdn + 183187720, 146097) * 3, 4) * 4 - 3908;
    let i = j_div(j_mod(j, 1461), 4) * 5 + 308;
    let gd = j_div(j_mod(i, 153), 5) + 1;
    let gm = j_mod(j_div(i, 153), 12) + 1;
    let gy = j_div(j, 1461) - 100100 + j_div(8 - gm, 6);
    (gy, gm, gd)
}

fn j2d(jy: i64, jm: i64, jd: i64) -> Result<i64, String> {
    let (_, gy, march) = jal_cal(jy, true)?;
    Ok(g2d(gy, 3, march) + (jm - 1) * 31 - j_div(jm, 7) * (jm - 7) + jd - 1)
}

fn d2j(jdn: i64) -> (i64, i64, i64) {
    let (gy, _, _) = d2g(jdn);
    let mut jy = gy - 621;
    let (_, _, march) = match jal_cal(jy, false) {
        Ok(v) => v,
        Err(_) => return (0, 0, 0),
    };
    let jdn1f = g2d(gy, 3, march);
    let mut k = jdn - jdn1f;
    if k >= 0 {
        if k <= 185 {
            let jm = 1 + j_div(k, 31);
            let jd = j_mod(k, 31) + 1;
            return (jy, jm, jd);
        }
        k -= 186;
    } else {
        jy -= 1;
        k += 179;
        if let Ok((leap, _, _)) = jal_cal(jy, false) {
            if leap == 0 {
                k += 1;
            }
        }
    }
    let jm = 7 + j_div(k, 30);
    let jd = j_mod(k, 30) + 1;
    (jy, jm, jd)
}

pub fn jalali_to_gregorian(jy: i64, jm: i64, jd: i64) -> Result<(i64, i64, i64), String> {
    let jdn = j2d(jy, jm, jd)?;
    Ok(d2g(jdn))
}

pub fn gregorian_to_jalali(gy: i64, gm: i64, gd: i64) -> (i64, i64, i64) {
    d2j(g2d(gy, gm, gd))
}

fn is_jalali_leap(jy: i64) -> bool {
    match (j2d(jy, 1, 1), j2d(jy + 1, 1, 1)) {
        (Ok(a), Ok(b)) => b - a == 366,
        _ => false,
    }
}

pub fn days_in_jalali_month(jy: i64, jm: i64) -> i64 {
    if jm <= 6 {
        31
    } else if jm <= 11 {
        30
    } else if is_jalali_leap(jy) {
        30
    } else {
        29
    }
}

pub fn jalali_string(jy: i64, jm: i64, jd: i64) -> String {
    format!("{:04}/{:02}/{:02}", jy, jm, jd)
}

pub fn today_jalali() -> String {
    use chrono::{Datelike, Local};
    let now = Local::now();
    let (jy, jm, jd) = gregorian_to_jalali(now.year() as i64, now.month() as i64, now.day() as i64);
    jalali_string(jy, jm, jd)
}

pub fn parse_jalali(s: &str) -> Result<(i64, i64, i64), String> {
    let s = s.trim().replace('-', "/");
    let parts: Vec<&str> = s.split('/').collect();
    if parts.len() != 3 {
        return Err(format!("تاریخ نامعتبر: {}", s));
    }
    let jy = parts[0].parse::<i64>().map_err(|_| format!("تاریخ نامعتبر: {}", s))?;
    let jm = parts[1].parse::<i64>().map_err(|_| format!("تاریخ نامعتبر: {}", s))?;
    let jd = parts[2].parse::<i64>().map_err(|_| format!("تاریخ نامعتبر: {}", s))?;
    if jm < 1 || jm > 12 || jd < 1 || jd > days_in_jalali_month(jy, jm) {
        return Err(format!("تاریخ نامعتبر: {}", s));
    }
    j2d(jy, jm, jd)?;
    Ok((jy, jm, jd))
}

pub fn normalize_jalali(s: &str) -> Result<String, String> {
    let (jy, jm, jd) = parse_jalali(s)?;
    Ok(jalali_string(jy, jm, jd))
}

pub fn jalali_add_days(s: &str, days: i64) -> Result<String, String> {
    let (jy, jm, jd) = parse_jalali(s)?;
    let jdn = j2d(jy, jm, jd)?;
    let (ny, nm, nd) = d2j(jdn + days);
    Ok(jalali_string(ny, nm, nd))
}

pub fn jalali_month(s: &str) -> String {
    if s.len() >= 7 {
        s[..7].to_string()
    } else {
        s.to_string()
    }
}

pub fn jalali_days_between(a: &str, b: &str) -> Result<i64, String> {
    let (ay, am, ad) = parse_jalali(a)?;
    let (by, bm, bd) = parse_jalali(b)?;
    let aj = j2d(ay, am, ad)?;
    let bj = j2d(by, bm, bd)?;
    Ok(bj - aj)
}
