package app

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

func encodeCP1256(s string) []byte {
	enc := encoding.ReplaceUnsupported(charmap.Windows1256.NewEncoder())
	out, err := enc.Bytes([]byte(s))
	if err != nil {
		return []byte(s)
	}
	return out
}

func formatMoney(v float64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	n := int64(round2(v))
	s := strconvItoa(n)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	res := strings.Join(parts, ",")
	if neg {
		res = "-" + res
	}
	return res
}

func formatQty(v float64) string {
	if v == float64(int64(v)) {
		return strconvItoa(int64(v))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}

func appendQR(b *bytes.Buffer, data string) {
	d := []byte(data)
	// model 2
	b.Write([]byte{0x1D, 0x28, 0x6B, 0x04, 0x00, 0x31, 0x41, 0x32, 0x00})
	// module size 5
	b.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x43, 0x05})
	// error correction level M
	b.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x44, 0x31})
	l := len(d) + 3
	b.Write([]byte{0x1D, 0x28, 0x6B, byte(l & 0xff), byte((l >> 8) & 0xff), 0x31, 0x50, 0x30})
	b.Write(d)
	b.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x51, 0x30})
	b.WriteByte('\n')
}

// buildReceipt renders an ESC/POS receipt for a sale (80mm).
func (a *App) buildReceipt(s SaleDetail) []byte {
	settings := a.settingsMap()
	var b bytes.Buffer
	b.Write([]byte{0x1B, 0x40}) // init
	center := func() { b.Write([]byte{0x1B, 0x61, 0x01}) }
	left := func() { b.Write([]byte{0x1B, 0x61, 0x00}) }
	line := func(t string) {
		b.Write(encodeCP1256(t))
		b.WriteByte('\n')
	}
	sep := strings.Repeat("-", 42)
	title := "فاکتور فروش"
	switch s.DocType {
	case "proforma":
		title = "پیش‌فاکتور"
	case "return":
		title = "برگشت از فروش"
	}

	center()
	b.Write([]byte{0x1D, 0x21, 0x11}) // double size
	line(strings.TrimSpace(settings["shop_name"]))
	b.Write([]byte{0x1D, 0x21, 0x00})
	if ph := strings.TrimSpace(settings["shop_phone"]); ph != "" {
		line("تلفن: " + ph)
	}
	if ad := strings.TrimSpace(settings["shop_address"]); ad != "" {
		line(ad)
	}
	if hd := strings.TrimSpace(settings["receipt_header"]); hd != "" {
		line(hd)
	}
	line(title)
	left()
	line(sep)
	line("شماره: " + s.Number)
	line("تاریخ: " + s.Date)
	if s.Customer != "" {
		line("مشتری: " + s.Customer)
	}
	if s.UserName != "" {
		line("فروشنده: " + s.UserName)
	}
	line(sep)
	for _, it := range s.Items {
		line(it.Description)
		line(fmt.Sprintf("  %s × %s = %s", formatQty(it.Qty), formatMoney(it.UnitPrice), formatMoney(it.Total)))
		if it.Discount > 0 {
			line("  تخفیف: " + formatMoney(it.Discount))
		}
	}
	line(sep)
	line("جمع اقلام: " + formatMoney(s.Subtotal))
	if s.Discount > 0 {
		line("تخفیف: " + formatMoney(s.Discount))
	}
	if s.Tax > 0 {
		line(fmt.Sprintf("مالیات (%s%%): %s", formatQty(s.TaxRate), formatMoney(s.Tax)))
	}
	b.Write([]byte{0x1B, 0x45, 0x01}) // bold on
	line("مبلغ کل: " + formatMoney(s.Total))
	b.Write([]byte{0x1B, 0x45, 0x00})
	if s.DocType != "proforma" {
		if s.PaidCash > 0 {
			line("پرداخت نقدی: " + formatMoney(s.PaidCash))
		}
		if s.PaidCard > 0 {
			line("پرداخت کارتی: " + formatMoney(s.PaidCard))
		}
		if s.Credit > 0 {
			line("نسیه: " + formatMoney(s.Credit))
		}
	}
	line(sep)
	if s.DocType == "invoice" && settings["printer_qr"] == "1" {
		center()
		appendQR(&b, fmt.Sprintf("HB|%s|%s|%.0f", s.Number, s.Date, s.Total))
		left()
	}
	center()
	if ft := strings.TrimSpace(settings["receipt_footer"]); ft != "" {
		line(ft)
	}
	line("HarmonyBill")
	b.Write([]byte{0x0A, 0x0A, 0x0A})
	b.Write([]byte{0x1D, 0x56, 0x42, 0x00}) // cut
	return b.Bytes()
}

func (a *App) sendThermal(data []byte) error {
	mode := a.getSetting("printer_thermal_mode")
	switch mode {
	case "usb":
		path := strings.TrimSpace(a.getSetting("printer_usb_path"))
		if path == "" {
			return badReq("مسیر چاپگر USB تنظیم نشده است")
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return errf(http.StatusBadRequest, "PRINTER_ERROR", "ارتباط با چاپگر USB برقرار نشد: "+err.Error())
		}
		defer f.Close()
		if _, err := f.Write(data); err != nil {
			return errf(http.StatusBadRequest, "PRINTER_ERROR", "ارسال به چاپگر USB ناموفق بود: "+err.Error())
		}
		return nil
	case "lan":
		addr := strings.TrimSpace(a.getSetting("printer_lan_addr"))
		if addr == "" {
			return badReq("نشانی چاپگر شبکه تنظیم نشده است")
		}
		conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err != nil {
			return errf(http.StatusBadRequest, "PRINTER_ERROR", "اتصال به چاپگر شبکه برقرار نشد: "+err.Error())
		}
		defer conn.Close()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write(data); err != nil {
			return errf(http.StatusBadRequest, "PRINTER_ERROR", "ارسال به چاپگر شبکه ناموفق بود: "+err.Error())
		}
		return nil
	default:
		return errf(http.StatusBadRequest, "NO_PRINTER", "چاپگر حرارتی در تنظیمات انتخاب نشده است")
	}
}

func (a *App) handlePrintThermal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SaleID int64 `json:"sale_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAppErr(w, err)
		return
	}
	if in.SaleID <= 0 {
		writeAppErr(w, badReq("فاکتور را انتخاب کنید"))
		return
	}
	detail, err := a.saleDetail(a.db, in.SaleID)
	if err != nil {
		writeAppErr(w, err)
		return
	}
	data := a.buildReceipt(detail)
	if err := a.sendThermal(data); err != nil {
		writeAppErr(w, err)
		return
	}
	a.audit(userFromCtx(r).ID, "print_thermal", "sale", in.SaleID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
