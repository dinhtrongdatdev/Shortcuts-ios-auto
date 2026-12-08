# Thiết lập iPhone: App MusicBridge + Apple Shortcuts (`MusicBridgeRunner`)

## Vì sao bắt buộc phải chạy cả Apple Shortcuts

**Phải thiết lập và chạy cả Apple Shortcuts. Chỉ chạy mỗi App Swift thì không đủ.**

App Swift (`MusicBridgeApp`) chỉ làm ba việc:
- nhận lệnh từ server Golang qua WebSocket;
- giữ tiến trình nền bằng âm thanh tĩnh `0dB`;
- mở cổng nội bộ `http://127.0.0.1:8080/next` (bản cũ dùng `/next-action`, vẫn được hỗ trợ).

Do giới hạn sandbox của iOS, App Swift khi chạy nền **không thể** tự mở ứng dụng nhạc khác hay bấm điều khiển media của hệ thống. Apple Shortcuts chính là tầng làm việc đó: lấy lệnh từ `127.0.0.1:8080`, mở Universal Link (Apple Music, Amazon Music, Spotify, YouTube) và bấm `Play/Pause`, `Skip Forward`.

Nếu thiếu Shortcuts, Web Dashboard sẽ hiện *"Shortcuts: chưa chạy"*, server ghi `SHORTCUT_STALLED` và **tạm dừng điều phối** cho tới khi phím tắt chạy.

Để hệ thống chạy tự động hoàn toàn trên iPhone, hãy làm đủ **3 bước** dưới đây.

---

## Bước 1. Tạo phím tắt `MusicBridgeRunner` (8 hành động)

**Cách nhanh (app từ bản 4.7):** khi phím tắt chưa từng chạy trên máy, app hiện mục **Phím tắt** với nút **Cài phím tắt**. Bấm nút, chọn **Phím tắt (Shortcuts)** trong bảng chia sẻ, rồi **Thêm phím tắt (Add Shortcut)**, sau đó bấm **Mở Shortcuts**. File phím tắt được tạo từ `make_runner_shortcut.py` và ký trên Mac lúc build app, nên Mac build app cần đăng nhập iCloud. Muốn cài lại (ví dụ khi phím tắt được cập nhật): mục **Thiết bị → Cài lại phím tắt MusicBridgeRunner**. Từ lúc phím tắt chạy lần đầu, mục này ẩn đi. iOS không cho app tự thêm phím tắt hay Automation, nên vẫn phải bấm Thêm và làm Bước 2, 3 bằng tay.

Trong ứng dụng **Phím tắt (Shortcuts)**, tạo phím tắt mới, đặt tên **chính xác** là `MusicBridgeRunner`. Hướng dẫn viết theo giao diện tiếng Việt của iOS 16, kèm tên tiếng Anh. Script `make_runner_shortcut.py` tạo đúng 8 hành động này nếu bạn muốn nhập file thay vì tạo tay.

App trả về **một dòng chữ** thay vì JSON: link album khi cần mở album, hoặc một trong các từ `play_pause`, `next`, `exit`, `wait`. Khi chưa có lệnh, app **tự giữ yêu cầu** tối đa một chu kỳ poll rồi mới trả `wait`. Vì vậy phím tắt không cần Từ điển, không cần đặt biến, không cần hành động Chờ.

| # | Hành động | Cấu hình |
|---|---|---|
| 1 | **Số ngẫu nhiên (Random Number)** | Tối thiểu `100000`, tối đa `999999`. Nằm ngoài vòng lặp. |
| 2 | **Lặp lại (Repeat)** | `100000` lần. Hành động 3–8 nằm giữa *Lặp lại* và *Kết thúc lặp lại*. |
| 3 | **Lấy nội dung của URL (Get Contents of URL)** | URL `http://127.0.0.1:8080/next?rid=` rồi chèn biến **Số ngẫu nhiên** vào cuối. Giữ mặc định `GET`. |
| 4 | **Văn bản (Text)** | Nội dung là biến *Nội dung của URL*. Đổi câu trả lời thành chữ để *Nếu* so sánh đúng và *Mở URL* nhận đúng link album. |
| 5 | **Nếu (If)** *Văn bản* **chứa (contains)** `://` | → **Mở URL (Open URLs)** với đầu vào *Văn bản*. Bắt cả link `https://` lẫn link app `amznmp3://` của Amazon Music. |
| 6 | **Nếu** *Văn bản* **là (is)** `play_pause` | → **Phát/Tạm dừng (Play/Pause)** |
| 7 | **Nếu** *Văn bản* **là** `next` | → **Bỏ qua tới (Skip Forward)** |
| 8 | **Nếu** *Văn bản* **là** `exit` | → **Dừng phím tắt này (Stop This Shortcut)** |

Mẹo thao tác:
- Chạm một hành động trong danh sách thì nó được thêm vào **cuối** phím tắt. Muốn đặt vào trong *Lặp lại* hoặc trong *Nếu*, hãy **giữ và kéo** hành động vào đúng chỗ.
- Mỗi *Nếu* tự tạo thêm *Nếu không* và *Kết thúc nếu*. Đặt hành động vào giữa *Nếu* và *Nếu không*; nhánh *Nếu không* để trống.
- Ở *Nếu* thứ 2, 3, 4, chạm ô đầu vào màu xanh → **Chọn biến (Select Variable)** → chạm *Văn bản* ở hành động 4.
- Ở *Nếu* thứ nhất có **hai ô riêng**: chạm chữ phép so sánh màu xanh (mặc định *là*/*bắt đầu bằng*) để chọn **chứa (contains)**, rồi gõ `://` vào ô giá trị. Đừng gõ chữ "contains" vào ô giá trị.
- Không cần hành động *Chạy phím tắt* ở cuối: `Repeat 100000` kéo dài nhiều ngày, và Automation ở Bước 3 khởi động lại phím tắt.

**Kiểm tra:** bấm chạy thử phím tắt khi App MusicBridge đang bật. Mục *Shortcuts poll gần nhất* trong app phải cập nhật liên tục.

## Bước 2. Cấp quyền một lần

1. Lần chạy thử đầu tiên, khi iOS hỏi quyền kết nối tới `127.0.0.1`, chọn **Luôn cho phép (Always Allow)**. Lần đầu mở link album cũng có thể bị hỏi: chọn **Luôn cho phép**.
   Album Amazon Music đầu tiên mở bằng link `amznmp3://`, iOS hỏi **"Allow MusicBridgeRunner to open Amazon Music?"**: chọn **Allow**. Chưa ai bấm thì phím tắt đứng chờ ở câu hỏi đó và máy không phát gì. Muốn cấp trước: bật một album Amazon Music cho máy đó trên Dashboard khi đang cầm máy. Vì sao Amazon cần link `amznmp3://` và câu hỏi này: [`docs/AMAZON_MUSIC.md`](../docs/AMAZON_MUSIC.md).
   Album Spotify mở bằng link `https://open.spotify.com/track/...?context=...` (universal link), nên không có câu hỏi Allow; cần app Spotify đã đăng nhập. Chi tiết: [`docs/SPOTIFY.md`](../docs/SPOTIFY.md).
2. Trong phím tắt, chạm ⓘ ở thanh dưới. Nếu có **Cho phép chạy khi bị khoá (Allow Running When Locked)** thì bật. Một số bản iOS 16 không có mục này: bỏ qua.
3. Lần đầu bấm **Kết nối** trong App MusicBridge, app hỏi quyền truy cập **Apple Music**: chọn **OK**. Phím tắt chỉ mở trang album; app (từ bản 4.3) dùng quyền này để bấm phát đúng album/playlist đó. Lỡ chọn *Không cho phép*: **Cài đặt → MusicBridgeApp → bật Phương tiện & Apple Music**.

**Kiểm tra:** khoá màn hình iPhone 1 phút rồi mở app: *Shortcuts poll gần nhất* vẫn mới.

## Bước 3. Tạo Personal Automation tự phục hồi

Vào **Phím tắt → Tự động hoá (Automation) → Tạo mục tự động hoá cá nhân** (hoặc dấu **+**). Ở màn hình cuối của mỗi mục:
- **iOS 16:** tắt **Hỏi trước khi chạy (Ask Before Running)** → chọn **Không hỏi (Don't Ask)** → **Xong**.
- **iOS 17 trở lên:** chọn **Chạy ngay lập tức (Run Immediately)** và tắt **Thông báo khi chạy (Notify When Run)**.

**A. Khi mở App (nên làm)**
**Ứng dụng (App)** → **Chọn** → tích **MusicBridgeApp** → **Xong** → để tích **Được mở (Is Opened)** → **Tiếp** → **Thêm tác vụ** → **Chạy phím tắt (Run Shortcut)** → chạm chữ *Phím tắt* màu xanh → chọn `MusicBridgeRunner` → **Tiếp**.

**B. Khi có thông báo dừng (chỉ iOS mới có trigger Thông báo)**
Nếu danh sách có **Thông báo (Notification)**: chọn ứng dụng **MusicBridgeApp**, lọc nội dung chứa `Shortcuts đã dừng` → **Chạy phím tắt** `MusicBridgeRunner`. iOS 16 không có trigger này: bỏ qua, mục A và C đã đủ.

Khi quá 45 giây không thấy phím tắt gọi app (lâu hơn nếu chu kỳ poll dài), watchdog trong app tự mở lại phím tắt nếu app đang mở, hoặc gửi thông báo *"MusicBridge: Shortcuts đã dừng"* nếu app chạy nền (tối đa 5 phút một lần). Việc tự chạy lại luôn bật, không có công tắc trong app.

**C. Theo giờ (tuỳ chọn, làm lưới an toàn)**
**Thời gian trong ngày (Time of Day)**, ví dụ 08:00, 14:00, 20:00, lặp **Hằng ngày** → **Chạy phím tắt** `MusicBridgeRunner`. Nếu bản cũ còn chạy, bản mới tiếp quản ngay, bản cũ nhận `exit` và tự thoát.

**Kiểm tra:** mở App MusicBridgeApp, phím tắt tự chạy mà không cần bấm tay.

---

## Quy trình vận hành hằng ngày

1. Mở App MusicBridge và bấm **Kết nối** (đã kết nối thì nút này thành **Kiểm tra kết nối**). Backend (`https://music.amz.pw`) và token đã cài sẵn trong app.
2. Bấm **Mở Shortcuts**, hoặc để Automation tự chạy.
3. Trên Web Dashboard (`/admin`), kiểm tra cột tiến trình của thiết bị hiển thị xanh **Shortcuts: đang chạy** và **ACK ACK_OPEN_URL** sau mỗi lệnh mở album.

Gạt công tắc **Bật** ở cột *Phát nhạc* của máy trên Dashboard (bật trước cả khi máy chưa kết nối cũng được). Máy đã bật sẽ tự phát ngay khi bước 1 kết nối xong, và tự thử lại cho tới khi phát được nhạc. Máy mới kết nối lần đầu (chưa từng bật/tắt trên Dashboard) luôn tự bật phát, không cần gạt công tắc.

## Xử lý sự cố nhanh

| Dấu hiệu | Cách xử lý |
|---|---|
| *Local Server* trong app hiện `Lỗi` | App tự thử lại sau 1, 2, 4, 8… giây và ghi lý do ngay bên dưới. Đợi vài giây hoặc bấm lại nút 1. |
| Dashboard hiện *Shortcuts: chưa chạy* / *đã dừng?* | Bấm nút 2 trong app, hoặc mở app để Automation A chạy phím tắt. |
| Album Apple Music mở ra nhưng không phát, Nhật ký có `AUTOPLAY_FAILED` | Xem lời nhắn đi kèm. *Chưa cấp quyền Apple Music*: mở app và cho phép (bước 2, mục 3). Các lỗi khác: kiểm tra tài khoản còn gói Apple Music và mạng tải được nhạc (thử phát tay một bài). |
| Có `NO_ACK` trong Nhật ký | Phím tắt không lấy lệnh kịp. Kiểm tra phím tắt còn chạy và đã được cấp quyền *Luôn cho phép* (bước 2). |
| Dải đỏ nhấp nháy *"Mất kết nối máy chủ"* trong app | iPhone không tới được server quá 20 giây. Kiểm tra Wi-Fi/4G, Backend URL, và server còn chạy. App tự thử kết nối lại (từ bản 4.4: trong vài giây sau khi có mạng lại); khi được, dải đỏ biến mất và có thông báo "Đã kết nối lại máy chủ". |

## Kiểm thử nghiệm thu (v4.1)

| # | Thao tác | Đạt khi |
|---|---|---|
| 1 | **Cuộc gọi:** đang chạy Auto → gọi điện/FaceTime vào iPhone rồi cúp máy → khoá màn hình 5 phút. | Mục *Background Keep-Alive* trở lại `Active` sau khi cúp máy. Dashboard vẫn thấy `Shortcuts: đang chạy`. |
| 2 | **Request bị chia nhỏ:** chạy app trong **iOS Simulator** trên máy Mac, rồi chạy lệnh bên dưới trên Terminal của Mac. | Nhận `HTTP/1.1 200 OK` kèm `{"status":"ok",...}`. |
| 3 | **Tự nối vòng:** tạo bản sao phím tắt, đặt `Repeat` = `3`, chạy thử. | Sau 3 nhịp, phím tắt tự gọi lại chính nó và tiếp tục chạy. *Shortcuts poll gần nhất* không bị ngắt quá vài giây. |
| 4 | **Khoá màn hình:** bật Auto, khoá iPhone, chờ server gửi `open_url`. | Ứng dụng nhạc tự mở, Dashboard nhận `ACK_OPEN_URL`, không có hộp thoại hỏi quyền. |
| 5 | **Trạng thái nhạc (app v4.2 trở lên):** bấm Play/Pause trên màn hình khoá rồi xem mục *Nhạc trên máy* trong app và cột *Trạng thái* trên Dashboard. | Cả hai đổi giữa `Đang phát` và `Đang dừng` trong vòng vài giây. Bấm **⏸ Pause** trên Dashboard khi nhạc đang dừng thì không có gì xảy ra; khi đang phát thì nhạc dừng. |

Lệnh cho test 2:
```bash
(printf "GET /health "; sleep 0.2; printf "HTTP/1.1\r\nHost: localhost\r\n\r\n") | nc 127.0.0.1 8080
```

Lưu ý cho test 2:
- Server cục bộ chỉ nghe trên `127.0.0.1` **của chính thiết bị chạy app**. Terminal trên Mac chỉ với tới được app chạy trong Simulator, không với tới iPhone thật.
- Dùng đường dẫn `/health`, không dùng `/next?rid=999` hay `/next-action?rid=999`. Gọi hai đường dẫn này với một `rid` lạ sẽ được coi là runner mới nhất: nó **đá runner thật ra** và lấy mất một lệnh trong hàng đợi.

> Tuỳ chọn *Allow Untrusted Shortcuts* không cần thiết. Nó chỉ dùng để nhập phím tắt do người khác chia sẻ, và đã bị bỏ từ iOS 15.
