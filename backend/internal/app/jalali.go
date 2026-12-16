package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Jalali calendar conversion (port of the well-known jalaali algorithm).

func jDiv(a, b int) int { return a / b }

func jMod(a, b int) int {
	r := a % b
	if r < 0 {
		r += b
	}
	return r
}

var jalBreaks = []int{-61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210, 1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178}

func jalCal(jy int, withoutLeap bool) (leap, gy, march int, err error) {
	bl := len(jalBreaks)
	if jy < jalBreaks[0] || jy >= jalBreaks[bl-1] {
		return 0, 0, 0, fmt.Errorf("سال شمسی نامعتبر: %d", jy)
	}
	gy = jy + 621
	leapJ := -14
	jp := jalBreaks[0]
	jump := 0
	for i := 1; i < bl; i++ {
		jm := jalBreaks[i]
		jump = jm - jp
		if jy < jm {
			break
		}
		leapJ = leapJ + jDiv(jump, 33)*8 + jDiv(jMod(jump, 33), 4)
		jp = jm
	}
	n := jy - jp
	leapJ = leapJ + jDiv(n, 33)*8 + jDiv(jMod(n, 33)+3, 4)
	if jMod(jump, 33) == 4 && jump-n == 4 {
		leapJ++
	}
	leapG := jDiv(gy, 4) - jDiv((jDiv(gy, 100)+1)*3, 4) - 150
	march = 20 + leapJ - leapG
	if !withoutLeap {
		if jump-n < 6 {
			n = n - jump + jDiv(jump+4, 33)*33
		}
		leap = jMod(jMod(n+1, 33)-1, 4)
		if leap == -1 {
			leap = 4
		}
	}
	return leap, gy, march, nil
}

func g2d(gy, gm, gd int) int {
	d := jDiv((gy+jDiv(gm-8, 6)+100100)*1461, 4) + jDiv(153*jMod(gm+9, 12)+2, 5) + gd - 34840408
	d = d - jDiv(jDiv(gy+100100+jDiv(gm-8, 6), 100)*3, 4) + 752
	return d
}

func d2g(jdn int) (gy, gm, gd int) {
	j := 4*jdn + 139361631
	j = j + jDiv(jDiv(4*jdn+183187720, 146097)*3, 4)*4 - 3908
	i := jDiv(jMod(j, 1461), 4)*5 + 308
	gd = jDiv(jMod(i, 153), 5) + 1
	gm = jMod(jDiv(i, 153), 12) + 1
	gy = jDiv(j, 1461) - 100100 + jDiv(8-gm, 6)
	return
}

func j2d(jy, jm, jd int) (int, error) {
	_, gy, march, err := jalCal(jy, true)
	if err != nil {
		return 0, err
	}
	return g2d(gy, 3, march) + (jm-1)*31 - jDiv(jm, 7)*(jm-7) + jd - 1, nil
}

func d2j(jdn int) (jy, jm, jd int) {
	gy, _, _ := d2g(jdn)
	jy = gy - 621
	_, _, march, err := jalCal(jy, false)
	if err != nil {
		return 0, 0, 0
	}
	jdn1f := g2d(gy, 3, march)
	k := jdn - jdn1f
	if k >= 0 {
		if k <= 185 {
			jm = 1 + jDiv(k, 31)
			jd = jMod(k, 31) + 1
			return
		}
		k -= 186
	} else {
		jy--
		k += 179
		leap, _, _, _ := jalCal(jy, false)
		if leap == 0 {
			k++
		}
	}
	jm = 7 + jDiv(k, 30)
	jd = jMod(k, 30) + 1
	return
}

// JalaliToGregorian converts a Jalali date to Gregorian.
func JalaliToGregorian(jy, jm, jd int) (int, int, int, error) {
	jdn, err := j2d(jy, jm, jd)
	if err != nil {
		return 0, 0, 0, err
	}
	gy, gm, gd := d2g(jdn)
	return gy, gm, gd, nil
}

// GregorianToJalali converts a Gregorian date to Jalali.
func GregorianToJalali(gy, gm, gd int) (int, int, int) {
	return d2j(g2d(gy, gm, gd))
}

func isJalaliLeap(jy int) bool {
	a, err1 := j2d(jy, 1, 1)
	b, err2 := j2d(jy+1, 1, 1)
	if err1 != nil || err2 != nil {
		return false
	}
	return b-a == 366
}

// DaysInJalaliMonth returns the number of days in a Jalali month.
func DaysInJalaliMonth(jy, jm int) int {
	if jm <= 6 {
		return 31
	}
	if jm <= 11 {
		return 30
	}
	if isJalaliLeap(jy) {
		return 30
	}
	return 29
}

// JalaliString formats a Jalali date as YYYY/MM/DD.
func JalaliString(jy, jm, jd int) string {
	return fmt.Sprintf("%04d/%02d/%02d", jy, jm, jd)
}

// TodayJalali returns today's Jalali date as YYYY/MM/DD.
func TodayJalali() string {
	now := time.Now()
	jy, jm, jd := GregorianToJalali(now.Year(), int(now.Month()), now.Day())
	return JalaliString(jy, jm, jd)
}

// ParseJalali parses and validates a YYYY/MM/DD Jalali date.
func ParseJalali(s string) (jy, jm, jd int, err error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "-", "/"))
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return 0, 0, 0, fmt.Errorf("تاریخ نامعتبر: %s", s)
	}
	jy, err1 := strconv.Atoi(parts[0])
	jm, err2 := strconv.Atoi(parts[1])
	jd, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, fmt.Errorf("تاریخ نامعتبر: %s", s)
	}
	if jm < 1 || jm > 12 || jd < 1 || jd > DaysInJalaliMonth(jy, jm) {
		return 0, 0, 0, fmt.Errorf("تاریخ نامعتبر: %s", s)
	}
	if _, err := j2d(jy, jm, jd); err != nil {
		return 0, 0, 0, err
	}
	return jy, jm, jd, nil
}

// NormalizeJalali validates and returns YYYY/MM/DD.
func NormalizeJalali(s string) (string, error) {
	jy, jm, jd, err := ParseJalali(s)
	if err != nil {
		return "", err
	}
	return JalaliString(jy, jm, jd), nil
}

// JalaliAddDays adds days to a Jalali date.
func JalaliAddDays(s string, days int) (string, error) {
	jy, jm, jd, err := ParseJalali(s)
	if err != nil {
		return "", err
	}
	jdn, err := j2d(jy, jm, jd)
	if err != nil {
		return "", err
	}
	ny, nm, nd := d2j(jdn + days)
	return JalaliString(ny, nm, nd), nil
}

// JalaliMonth returns YYYY/MM for a Jalali date.
func JalaliMonth(s string) string {
	if len(s) >= 7 {
		return s[:7]
	}
	return s
}

// JalaliDaysBetween returns b - a in days.
func JalaliDaysBetween(a, b string) (int, error) {
	ay, am, ad, err := ParseJalali(a)
	if err != nil {
		return 0, err
	}
	by, bm, bd, err := ParseJalali(b)
	if err != nil {
		return 0, err
	}
	aj, err := j2d(ay, am, ad)
	if err != nil {
		return 0, err
	}
	bj, err := j2d(by, bm, bd)
	if err != nil {
		return 0, err
	}
	return bj - aj, nil
}
