# یادداشت‌های توسعه‌دهنده

## معماری

- **بک‌اند**: Go 1.23، تنها کتابخانه بیرونی `modernc.org/sqlite` (SQLite خالص Go، بدون CGO) و `golang.org/x/crypto` (scrypt) و `golang.org/x/text` (تبدیل به Windows-1256 برای چاپ حرارتی). کد در `backend/internal/app/` به تفکیک موضوع:
  - `db.go` — اسکیمای SQLite، seed حساب‌های استاندارد ایرانی، تنظیمات پیش‌فرض
  - `jalali.go` — تبدیل و محاسبه تاریخ شمسی (بدون وابستگی)
  - `auth.go` — ورود، JWT/HMAC، bcrypt، نقش‌ها، middleware `auth`/`authAlways` (فقط‌خواندنی برای درخواست‌های غیر GET)
  - `license.go` — بررسی کد نصب Ed25519، کد دستگاه، سقف پلن رایگان، `proOnly`
  - `accounting.go`, `products.go`, `inventory.go`, `sales.go`, `purchases.go`, `parties.go`, `employees.go`, `reports.go`, `misc.go`, `settings.go`, `printing.go`, `app.go`
- **دیتابیس**: SQLite در `<data-dir>/harmonybill.db` با WAL، `SetMaxOpenConns(8)`. تاریخ‌ها رشته شمسی `YYYY/MM/DD` (نرمال‌سازی با `NormalizeJalali`). مبالغ `float64` با گرد کردن `round2` در helper‌های حسابداری. مانده‌ها از `journal_lines` (بدهکار/بستانکار) محاسبه می‌شوند.
- **حسابداری**: هر رویداد مالی سند دوطرفه در `journals`/`journal_lines` می‌سازد. کلید حساب‌های نقش‌دار در `settings` (`account_map`) ذخیره می‌شود: `cash, bank, ar, ap, inventory, vat, sales_goods, sales_services, sales_discount, cogs, other_income, adjust_expense, payroll_expense, salary_payable, advance_employee, cheque_receivable, cheque_payable`. گزارش‌ها از همین اسناد ساخته می‌شوند (تراز آزمایشی، سود و زیان، ترازنامه، ارزش افزوده).
- **موجودی و بهای تمام‌شده**: میانگین موزون متحرک در `inventory` (به تفکیک انبار و کالا) و `stock_moves`؛ فروش، `unit_cost` را در `sale_items` ذخیره می‌کند تا سود فروش بعداً و حتی بعد از ابطال/برگشت دقیق بماند.
- **فرانت‌اند**: React 18 + TypeScript + Vite، بدون کتابخانه UI بیرونی؛ فونت وزیرمتن (`@fontsource/vazirmatn`)؛ استایل در `src/styles.css`. صفحات در `src/pages/`؛ `src/ui.tsx` کامپوننت‌های پایه (Card, Modal, Tabs, Stat, BarChart, Toast, …)؛ `src/api.ts` لایه fetch با توکن `hb_token` در `localStorage`؛ `src/print.ts` چاپ A4/PDF با iframe مخفی و چاپ حرارتی.
- **سروینگ**: `backend/internal/web/embed.go` پوشه `internal/web/dist` را با `go:embed all:dist` در باینری embed می‌کند و `handleStatic` SPA را serve می‌کند (fallback به `index.html` برای مسیرهای بدون پسوند؛ فایل‌های `assets/` کش طولانی). هنگام ساخت، خروجی `frontend/dist` در `backend/internal/web/dist` کپی می‌شود (در گیت نیست).
- **چاپ**: `printing.go` بافر ESC/POS می‌سازد (متن با کدپیج Windows-1256، چیدمان راست‌به‌چپ با ترتیب معکوس کاراکترها و چینش دو ستونه، کد QR با دستور GS ( k) و به مسیر USB (`/dev/usb/lp0`) یا سوکت TCP چاپگر LAN می‌فرستد. A4 و PDF از پنجره چاپ Chromium انجام می‌شود.
- **پشتیبان**: فرمت `HBBACK1\n` + scrypt + AES-GCM + gzip؛ خروجی/ورودی از فایل یا USB (`HARMONY_USB_DIR` برای تست). بازیابی با اتصال تازه انجام می‌شود.

## متغیرهای محیطی

| متغیر | کاربرد |
|---|---|
| `HARMONY_DATA` | مسیر داده (پیش‌فرض `./data`) |
| `HARMONY_ADDR` | آدرس گوش‌دهی (پیش‌فرض `127.0.0.1:8080`) |
| `HARMONY_WEB_DIR` | پوشه فرانت‌اند خارجی به‌جای embed (توسعه) |
| `HARMONY_HW` | بازنویسی شناسه‌های سخت‌افزاری برای تست: `board,disk,mac` |
| `HARMONY_USB_DIR` | مسیر ریشه حافظه‌های USB (تست) |
| `HARMONY_NO_POWER` | `1` = غیرفعال کردن خاموشی/راه‌اندازی مجدد (تست) |

پرچم‌های خط فرمان: `--data-dir`، `--addr`، `--web-dir`، `--version`.

## API (خلاصه)

همه مسیرها زیر `/api/` با JSON. احراز هویت با هدر `Authorization: Bearer <token>` (به‌جز `/api/auth/login`، `/api/setup*`، `/api/license*` عمومی، `/api/health`). نقش‌های مجاز هر مسیر در `app.go` (`all, admin, acc, wh, front, pos, inv`). درخواست‌های غیر GET در حالت فقط‌خواندنی رد می‌شوند (جز مسیرهای `authAlways` مانند پشتیبان، فعال‌سازی/حذف کد نصب، چاپ، خاموشی). ماژول‌های کارمند/حضور/حقوق و گزارش‌های آن‌ها با `proOnly` محدود به پلن پولی هستند.

- ورود/راه‌اندازی: `POST /api/auth/login`, `GET /api/setup/status`, `POST /api/setup`, `GET /api/auth/me`, `POST /api/auth/verify-password`
- کد نصب: `GET /api/license`, `POST /api/license/activate`, `DELETE /api/license`
- پایه: `GET/PUT /api/settings`, `GET /api/dashboard`, `GET /api/users`, `POST /api/users`, `PUT /api/users/{id}`
- کالاها: `GET/POST/PUT/DELETE /api/products…`, `GET /api/products/barcode/{code}`, `/api/categories`, `/api/variants/{id}`, `/api/serials`, `/api/import/products`, `/api/import/customers`
- انبار: `GET /api/inventory`, `GET /api/inventory/card`, `POST /api/inventory/adjust`, `/api/warehouses`, `/api/transfers` (+`DELETE /api/transfers/{id}`)
- فروش: `GET/POST /api/sales`, `GET /api/sales/{id}`, `POST /api/sales/{id}/void`
- خرید: `GET/POST /api/purchases`, `POST /api/purchases/{id}/void`
- طرف‌حساب‌ها: `/api/customers` (+ `/{id}/statement`), `/api/suppliers` (+ `/{id}/statement`)
- پرداخت‌ها: `GET/POST /api/payments`, `GET /api/cheques`, `POST /api/cheques/{id}/{action}`, `GET /api/installments`, `POST /api/installments/{id}/pay`
- حسابداری: `/api/accounts`, `/api/journal` (+`/{id}`), `GET /api/reports/{trial-balance,income-statement,balance-sheet,vat,sales,purchases,profit,inventory,customer-debts,cheques,payroll,attendance}`
- کارمندان: `/api/employees`, `/api/attendance`, `/api/payroll`
- صندوق: `/api/quick-keys`, `GET /api/shifts`, `GET /api/shifts/current`, `POST /api/shifts/open`, `POST /api/shifts/{id}/close`
- چاپ: `POST /api/print/thermal` (بدنه: `{sale_id}` یا `{kind:"..."}` طبق `printing.go`)
- سیستم: `GET /api/system/info`, `GET /api/system/usb`, `POST /api/system/{shutdown|reboot}`, `POST /api/backup/export`, `POST /api/backup/restore/upload` (هدر `X-Backup-Password`)، `POST /api/backup/restore/file`

## تست‌ها

```bash
cd backend
go test ./internal/app/ -count=1 -timeout 120s
```

تست‌ها در `backend/internal/app/app_test.go` شامل: تبدیل شمسی، چرخه کامل خرید→فروش→اقساط→برگشت→ابطال→اصلاح موجودی→گزارش‌ها→پشتیبان/بازیابی، تأیید مدیر برای تخفیف/تغییر قیمت، سقف پلن رایگان و فقط‌خواندنی، فعال‌سازی کد نصب و تحمل تغییر یک قطعه سخت‌افزار و انقضا، محافظت‌های setup/احراز هویت. برای تست‌ها کلید عمومی/جفت‌کلید موقت یا `HARMONY_HW` استفاده می‌شود.

## ساخت فرانت‌اند و بک‌اند

```bash
cd frontend && npm install && npm run build
rm -rf ../backend/internal/web/dist/* && cp -r dist/. ../backend/internal/web/dist/ && touch ../backend/internal/web/dist/.keep
cd ../backend && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o harmonybill ./cmd/harmonybill
cd ../keygen && go build -o hbkeygen .
cd ../installer && go build -o hb-installer .
```

## پایپ‌لاین ISO (`iso/`)

`iso/Dockerfile` سه مرحله دارد:

1. **fe** (`node:22-bookworm-slim`): `npm ci` و `npm run build`.
2. **be** (`debian:bookworm-slim` + Go 1.23.5 از آینه Aliyun): `go mod download` با `GOPROXY=https://mirrors.aliyun.com/goproxy/,direct`، ساخت استاتیک `harmonybill` (با فرانت‌اند embed شده)، `hbkeygen` و `hb-installer`.
3. **iso** (`debian:bookworm-slim`): نصب بسته‌های سیستم زنده (live-boot، live-boot-initramfs-tools، linux-image-amd64، xserver-xorg + درایورهای intel/amdgpu/nouveau/fbdev/vesa، xinput/libinput، openbox، chromium، fonts-vazirmatn، cups + printer-driver-all، network-manager، zram-tools، squashfs-tools، xorriso، grub-pc-bin، grub-efi-amd64-bin، mtools، gdisk، e2fsprogs، ...). سپس:
   - کپی باینری‌ها به `/opt/harmonybill` و فایل‌های `iso/rootfs/` به `/` (اسکریپت‌های `hb-install.sh`، `hb-update.sh`، `hb-live.sh`، `hb-kiosk.sh`، `hb-session.sh`؛ یونیت‌های systemd؛ سیاست Chromium؛ zram).
   - فعال‌سازی `hb-live.service` (فقط روی سیستم زنده) و `NetworkManager.service`؛ ساخت `initramfs` با قلاب‌های live-boot و کپی کرنل/ initrd در `/iso/live/`.
   - `rsync` ریشه فایل‌سیستم به `/export` با حذف مسیرهای زمان اجرا/ساخت + `mksquashfs` (gzip) → `/iso/live/filesystem.squashfs`.
   - `grub-mkrescue` با `iso/grub.cfg` → ISO هایبرید BIOS+UEFI با دو گزینه بوت (نصب / به‌روزرسانی بدون پاک شدن داده). متن منو انگلیسی است چون GRUB شکل‌دهی فارسی ندارد.
   - خروجی: `/out/harmonybill.iso` که با `bash iso/build.sh` در `iso/out/harmonybill.iso` کپی و sha256 آن ساخته می‌شود.

`iso/rootfs/usr/local/bin/hb-install.sh` (نصب و به‌روزرسانی):
- **نصب**: `sgdisk --zap-all`، ساخت GPT با ۴ پارتیشن (bios_grub 2M، EFI 512M FAT32، `hb-sys` 6G ext4، `hb-data` بقیه ext4)، قالب‌بندی، `unsquashfs` ریشه سیستم زنده روی `hb-sys`، mount پارتیشن EFI و داده، حذف لینک `hb-live.service`، فعال‌سازی `harmonybill.service` و `harmonybill-kiosk.service`، نوشتن `fstab` با UUID، نصب GRUB برای `i386-pc` (BIOS) و `x86_64-efi` (در حالت UEFI با efivars و fallback به `--removable`)، `grub-mkconfig`.
- **به‌روزرسانی**: پارتیشن‌ها با برچسب `hb-sys`/`hb-data` پیدا می‌شوند، همان مراحل کپی سیستم انجام می‌شود ولی پارتیشن داده mount/فرمت نمی‌شود و `fstab` با UUIDهای جدید بازنویسی می‌شود؛ داده‌ها دست‌نخورده می‌مانند.
- پیشرفت با خطوط `PROGRESS <درصد> <مرحله>` و پایان با `DONE` یا `ERROR <پیام>` در `/run/hb-installer.log` گزارش می‌شود و `hb-installer` آن را از طریق `/api/progress` به UI می‌دهد.

## نکات فنی و عیب‌یابی شناخته‌شده

- `filepath.Clean` روی ویندوز مسیرهای `//assets/...` را UNC می‌کند؛ در `handleStatic` از `path.Clean` استفاده می‌شود تا هم ویندوز و هم لینوکس درست کار کنند.
- فراخوانی `getSetting` داخل تراکنش با `SetMaxOpenConns(1)` قبلاً deadlock می‌ساخت؛ الان ۸ اتصال و خواندن تنظیمات قبل از تراکنش انجام می‌شود.
- Docker Hub روی این شبکه کند/مسدود است؛ Dockerfile فقط از `node:22-bookworm-slim` و `debian:bookworm-slim` (تصاویر محلی) و آینه Aliyun برای Go استفاده می‌کند.
- فایل `backend/internal/web/dist/assets` و `dist/index.html` در گیت نیستند؛ همیشه قبل از build بک‌اند از `frontend/dist` کپی کنید یا از Dockerfile استفاده کنید.
