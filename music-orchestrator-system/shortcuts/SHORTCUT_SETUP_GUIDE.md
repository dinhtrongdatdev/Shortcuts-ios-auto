# Thiết lập iPhone: App MusicBridge + Apple Shortcuts (`MusicBridgeRunner`)

> Trong App MusicBridge có sẵn mục **Hướng dẫn thiết lập**. Mục này liệt kê đủ các bước dưới đây, kèm nút **sao chép** URL, tên phím tắt và các giá trị cần gõ vào Phím tắt, để không phải gõ tay.

## Vì sao bắt buộc phải chạy cả Apple Shortcuts

**Phải thiết lập và chạy cả Apple Shortcuts. Chỉ chạy mỗi App Swift thì không đủ.**

App Swift (`MusicBridgeApp`) chỉ làm ba việc:
- nhận lệnh từ server Golang qua WebSocket;
- giữ tiến trình nền bằng âm thanh tĩnh `0dB`;
- mở cổng nội bộ `http://127.0.0.1:8080/next` (bản cũ dùng `/next-action`, vẫn được hỗ trợ).

Do giới hạn sandbox của iOS, App Swift khi chạy nền **không thể** tự mở ứng dụng nhạc khác hay bấm điều khiển media của hệ thống. Apple Shortcuts chính là tầng làm việc đó: lấy lệnh từ `127.0.0.1:8080`, mở Universal Link (Apple Music, Amazon Music, Spotify, YouTube) và bấm `Play/Pause`, `Skip Forward`.

Nếu thiếu Shortcuts, Web Dashboard sẽ hiện *"Shortcuts: chưa chạy"*, server ghi `SHORTCUT_STALLED` và **tạm dừng điều phối** cho tới khi phím tắt chạy.

Để hệ thống chạy tự động hoàn toàn trên iPhone, hãy làm đủ **4 bước** dưới đây.

---

## Bước 1. Tạo phím tắt `MusicBridgeRunner` (8 hành động)

Trong ứng dụng **Phím tắt (Shortcuts)**, tạo phím tắt mới, đặt tên **chính xác** là `MusicBridgeRunner`. Hướng dẫn viết theo giao diện tiếng Việt của iOS 16, kèm tên tiếng Anh. Script `make_runner_shortcut.py` tạo đúng 8 hành động này nếu bạn muốn nhập file thay vì tạo tay.

App trả về **một dòng chữ** thay vì JSON: link album khi cần mở album, hoặc một trong các từ `play_pause`, `next`, `exit`, `wait`. Khi chưa có lệnh, app **tự giữ yêu cầu** tối đa một chu kỳ poll rồi mới trả `wait`. Vì vậy phím tắt không cần Từ điển, không cần đặt biến, không cần hành động Chờ.

| # | Hành động | Cấu hình |
|---|---|---|
| 1 | **Số ngẫu nhiên (Random Number)** | Tối thiểu `100000`, tối đa `999999`. Nằm ngoài vòng lặp. |
| 2 | **Lặp lại (Repeat)** | `100000` lần. Hành động 3–8 nằm giữa *Lặp lại* và *Kết thúc lặp lại*. |
| 3 | **Lấy nội dung của URL (Get Contents of URL)** | URL `http://127.0.0.1:8080/next?rid=` rồi chèn biến **Số ngẫu nhiên** vào cuối. Giữ mặc định `GET`. |
| 4 | **Văn bản (Text)** | Nội dung là biến *Nội dung của URL*. Đổi câu trả lời thành chữ để *Nếu* so sánh đúng và *Mở URL* nhận đúng link album. |
| 5 | **Nếu (If)** *Văn bản* **bắt đầu bằng (begins with)** `http` | → **Mở URL (Open URLs)** với đầu vào *Văn bản* |
| 6 | **Nếu** *Văn bản* **là (is)** `play_pause` | → **Phát/Tạm dừng (Play/Pause)** |
| 7 | **Nếu** *Văn bản* **là** `next` | → **Bỏ qua tới (Skip Forward)** |
| 8 | **Nếu** *Văn bản* **là** `exit` | → **Dừng phím tắt này (Stop This Shortcut)** |

Mẹo thao tác:
- Chạm một hành động trong danh sách thì nó được thêm vào **cuối** phím tắt. Muốn đặt vào trong *Lặp lại* hoặc trong *Nếu*, hãy **giữ và kéo** hành động vào đúng chỗ.
- Mỗi *Nếu* tự tạo thêm *Nếu không* và *Kết thúc nếu*. Đặt hành động vào giữa *Nếu* và *Nếu không*; nhánh *Nếu không* để trống.
- Ở *Nếu* thứ 2, 3, 4, chạm ô đầu vào màu xanh → **Chọn biến (Select Variable)** → chạm *Văn bản* ở hành động 4.
- Không cần hành động *Chạy phím tắt* ở cuối: `Repeat 100000` kéo dài nhiều ngày, và Automation ở Bước 3 khởi động lại phím tắt.

**Kiểm tra:** bấm chạy thử phím tắt khi App MusicBridge đang bật. Mục *Shortcuts poll gần nhất* trong app phải cập nhật liên tục.

## Bước 2. Cấp quyền một lần

1. Lần chạy thử đầu tiên, khi iOS hỏi quyền kết nối tới `127.0.0.1`, chọn **Luôn cho phép (Always Allow)**. Lần đầu mở link album cũng có thể bị hỏi: chọn **Luôn cho phép**.
2. Trong phím tắt, chạm ⓘ ở thanh dưới. Nếu có **Cho phép chạy khi bị khoá (Allow Running When Locked)** thì bật. Một số bản iOS 16 không có mục này: bỏ qua.

**Kiểm tra:** khoá màn hình iPhone 1 phút rồi mở app: *Shortcuts poll gần nhất* vẫn mới.

## Bước 3. Tạo Personal Automation tự phục hồi

Vào **Phím tắt → Tự động hoá (Automation) → Tạo mục tự động hoá cá nhân** (hoặc dấu **+**). Ở màn hình cuối của mỗi mục:
- **iOS 16:** tắt **Hỏi trước khi chạy (Ask Before Running)** → chọn **Không hỏi (Don't Ask)** → **Xong**.
- **iOS 17 trở lên:** chọn **Chạy ngay lập tức (Run Immediately)** và tắt **Thông báo khi chạy (Notify When Run)**.

**A. Khi mở App (nên làm)**
**Ứng dụng (App)** → **Chọn** → tích **MusicBridgeApp** → **Xong** → để tích **Được mở (Is Opened)** → **Tiếp** → **Thêm tác vụ** → **Chạy phím tắt (Run Shortcut)** → chạm chữ *Phím tắt* màu xanh → chọn `MusicBridgeRunner` → **Tiếp**.

**B. Khi có thông báo dừng (chỉ iOS mới có trigger Thông báo)**
Nếu danh sách có **Thông báo (Notification)**: chọn ứng dụng **MusicBridgeApp**, lọc nội dung chứa `Shortcuts đã dừng` → **Chạy phím tắt** `MusicBridgeRunner`. iOS 16 không có trigger này: bỏ qua, mục A và C đã đủ.

Khi quá 45 giây không thấy phím tắt gọi app (lâu hơn nếu chu kỳ poll dài), watchdog trong app tự mở lại phím tắt nếu app đang mở, hoặc gửi thông báo *"MusicBridge: Shortcuts đã dừng"* nếu app chạy nền (tối đa 5 phút một lần, khi công tắc *"Tự chạy lại phím tắt khi bị dừng"* đang bật).

**C. Theo giờ (tuỳ chọn, làm lưới an toàn)**
**Thời gian trong ngày (Time of Day)**, ví dụ 08:00, 14:00, 20:00, lặp **Hằng ngày** → **Chạy phím tắt** `MusicBridgeRunner`. Nếu bản cũ còn chạy, bản mới tiếp quản ngay, bản cũ nhận `exit` và tự thoát.

**Kiểm tra:** mở App MusicBridgeApp, phím tắt tự chạy mà không cần bấm tay.

## Bước 4. Bật Voice Control cho nút Play tự động

Vào **Cài đặt → Trợ năng → Khẩu lệnh (Voice Control) → Bật**, đặt ngôn ngữ **English (United States)**. Giữ âm lượng media từ **50%** trở lên và dùng **loa ngoài iPhone** (không cắm tai nghe, không kết nối Bluetooth hay AirPlay). Khi đó App MusicBridge đọc *"Tap Play"* để Voice Control chạm nút Play đầu tiên trên Apple Music, Amazon Music và Spotify.

**Kiểm tra:** khi server gửi lệnh mở album, loa iPhone đọc *"Tap Play"* sau khoảng 4.5 giây và ứng dụng nhạc bắt đầu phát.

Chi tiết thêm:
- Mặc định đọc lệnh cho Apple Music, Amazon Music, Spotify; **không** đọc cho YouTube. Đổi theo từng album bằng cột `voice` (TXT) hoặc thuộc tính `assistive` (XML), hoặc bằng ô *Khẩu lệnh Voice Control* trong Preset ở tab 2 của Dashboard.
- Nếu âm thanh đang ra tai nghe, Bluetooth, AirPlay, hoặc iOS chưa xác định được đường ra âm thanh, app **bỏ qua** lần đọc đó và ghi `ASSISTIVE_SKIPPED` lên Dashboard.
- Câu lệnh phải khớp tên nút trên màn hình. Nếu iPhone dùng giao diện tiếng Việt, nút có thể tên là "Phát" thay vì "Play". Khi đó hãy đặt `assistive_phrase` (XML/JSON) cho phù hợp. Nói *"Show names"* với Voice Control để xem tên các nút.
- Muốn giảm việc iOS hạ nhỏ nhạc (ducking): trên Dashboard, tab *4. Tài khoản & Cài đặt*, bật **Cho Voice Control "ngủ" sau khi bấm Play**. App sẽ đọc *"Wake up"* → chờ 2 giây → *"Tap Play"* → chờ 1.2 giây → *"Go to sleep"*.

---

## Quy trình vận hành hằng ngày

1. Mở App MusicBridge và bấm **Kết nối** (đã kết nối thì nút này thành **Kiểm tra kết nối**). Backend (`https://music.amz.pw`) và token đã cài sẵn trong app.
2. Bấm **Mở Shortcuts**, hoặc để Automation tự chạy.
3. Trên Web Dashboard (`/admin`), kiểm tra cột tiến trình của thiết bị hiển thị xanh **Shortcuts: đang chạy** và **ACK ACK_OPEN_URL** sau mỗi lệnh mở album.

Nếu bật *Tự động khởi chạy Auto ngay khi iPhone kết nối* ở tab 4 của Dashboard, máy tự chạy ngay khi bước 1 kết nối xong, không cần bấm *Start Auto*.

## Xử lý sự cố nhanh

| Dấu hiệu | Cách xử lý |
|---|---|
| *Local Server* trong app hiện `Lỗi` | App tự thử lại sau 1, 2, 4, 8… giây và ghi lý do ngay bên dưới. Đợi vài giây hoặc bấm lại nút 1. |
| Dashboard hiện *Shortcuts: chưa chạy* / *đã dừng?* | Bấm nút 2 trong app, hoặc mở app để Automation A chạy phím tắt. |
| Có `NO_ACK` trong Nhật ký | Phím tắt không lấy lệnh kịp. Kiểm tra phím tắt còn chạy và đã được cấp quyền *Luôn cho phép* (bước 2). |
| Có `ASSISTIVE_SKIPPED` trong Nhật ký | Âm thanh đang ra tai nghe hoặc Bluetooth. Chuyển về loa ngoài (bước 4). |
| Dải đỏ nhấp nháy *"Mất kết nối máy chủ"* trong app | iPhone không tới được server quá 20 giây. Kiểm tra Wi-Fi/4G, Backend URL, và server còn chạy. App tự thử kết nối lại; khi được, dải đỏ biến mất và có thông báo "Đã kết nối lại máy chủ". |

## Kiểm thử nghiệm thu (v4.1)

| # | Thao tác | Đạt khi |
|---|---|---|
| 1 | **Cuộc gọi:** đang chạy Auto → gọi điện/FaceTime vào iPhone rồi cúp máy → khoá màn hình 5 phút. | Mục *Background Keep-Alive* trở lại `Active` sau khi cúp máy. Dashboard vẫn thấy `Shortcuts: đang chạy`. |
| 2 | **Request bị chia nhỏ:** chạy app trong **iOS Simulator** trên máy Mac, rồi chạy lệnh bên dưới trên Terminal của Mac. | Nhận `HTTP/1.1 200 OK` kèm `{"status":"ok",...}`. |
| 3 | **Tự nối vòng:** tạo bản sao phím tắt, đặt `Repeat` = `3`, chạy thử. | Sau 3 nhịp, phím tắt tự gọi lại chính nó và tiếp tục chạy. *Shortcuts poll gần nhất* không bị ngắt quá vài giây. |
| 4 | **Khoá màn hình:** bật Auto, khoá iPhone, chờ server gửi `open_url`. | Ứng dụng nhạc tự mở, Dashboard nhận `ACK_OPEN_URL`, không có hộp thoại hỏi quyền. |

Lệnh cho test 2:
```bash
(printf "GET /health "; sleep 0.2; printf "HTTP/1.1\r\nHost: localhost\r\n\r\n") | nc 127.0.0.1 8080
```

Lưu ý cho test 2:
- Server cục bộ chỉ nghe trên `127.0.0.1` **của chính thiết bị chạy app**. Terminal trên Mac chỉ với tới được app chạy trong Simulator, không với tới iPhone thật.
- Dùng đường dẫn `/health`, không dùng `/next?rid=999` hay `/next-action?rid=999`. Gọi hai đường dẫn này với một `rid` lạ sẽ được coi là runner mới nhất: nó **đá runner thật ra** và lấy mất một lệnh trong hàng đợi.

> Tuỳ chọn *Allow Untrusted Shortcuts* không cần thiết. Nó chỉ dùng để nhập phím tắt do người khác chia sẻ, và đã bị bỏ từ iOS 15.
