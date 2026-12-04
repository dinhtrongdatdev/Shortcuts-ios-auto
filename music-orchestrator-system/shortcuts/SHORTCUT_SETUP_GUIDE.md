# Thiết lập iPhone: App MusicBridge + Apple Shortcuts (`MusicBridgeRunner`)

> Trong App MusicBridge có sẵn mục **Hướng dẫn thiết lập (4 bước)**. Mục này liệt kê đủ các bước dưới đây, kèm nút **sao chép** URL, tên phím tắt, tên biến, các khoá và giá trị cần gõ vào Phím tắt, để không phải gõ tay.

## Vì sao bắt buộc phải chạy cả Apple Shortcuts

**Phải thiết lập và chạy cả Apple Shortcuts. Chỉ chạy mỗi App Swift thì không đủ.**

App Swift (`MusicBridgeApp`) chỉ làm ba việc:
- nhận lệnh từ server Golang qua WebSocket;
- giữ tiến trình nền bằng âm thanh tĩnh `0dB`;
- mở cổng nội bộ `http://127.0.0.1:8080/next-action`.

Do giới hạn sandbox của iOS, App Swift khi chạy nền **không thể** tự mở ứng dụng nhạc khác hay bấm điều khiển media của hệ thống. Apple Shortcuts chính là tầng làm việc đó: lấy lệnh từ `127.0.0.1:8080`, mở Universal Link (Apple Music, Amazon Music, Spotify, YouTube) và bấm `Play/Pause`, `Skip Forward`.

Nếu thiếu Shortcuts, Web Dashboard sẽ hiện *"Shortcuts: chưa chạy"*, server ghi `SHORTCUT_STALLED` và **tạm dừng điều phối** cho tới khi phím tắt chạy.

Để hệ thống chạy tự động hoàn toàn trên iPhone, hãy làm đủ **4 bước** dưới đây.

---

## Bước 1. Tạo phím tắt `MusicBridgeRunner` (15 hành động)

Trong ứng dụng **Phím tắt (Shortcuts)**, tạo phím tắt mới, đặt tên **chính xác** là `MusicBridgeRunner` (hoặc đúng tên bạn nhập ở ô *Tên phím tắt* trong App MusicBridge), với thứ tự các khối lệnh sau:

| # | Hành động | Cấu hình |
|---|---|---|
| 1 | **Số ngẫu nhiên (Random Number)** | Từ `100000` đến `999999` |
| 2 | **Đặt biến (Set Variable)** | Tên `RunnerID` = *Số ngẫu nhiên* |
| 3 | **Lặp lại (Repeat)** | `100000` lần |
| 4 | **Lấy nội dung của URL (Get Contents of URL)** | Phương thức `GET`, URL `http://127.0.0.1:8080/next-action?rid=` rồi chèn biến **`RunnerID`** vào cuối |
| 5 | **Lấy từ điển từ đầu vào (Get Dictionary from Input)** | Đầu vào: *Nội dung của URL* |
| 6 | **Lấy giá trị từ điển (Get Dictionary Value)** | Khoá `action` trong *Từ điển* → **Đặt biến** `CurrentAction` |
| 7 | **Lấy giá trị từ điển** | Khoá `next_poll_sec` trong *Từ điển* → **Đặt biến** `PollSec` |
| 8 | **Nếu (If)** `CurrentAction` **là** `exit` | → **Dừng phím tắt này (Stop This Shortcut)** → **Kết thúc Nếu** |
| 9 | **Nếu** `CurrentAction` **là** `open_url` | → **Lấy giá trị từ điển** khoá `url` trong *Từ điển* → **Mở URL (Open URLs)** → **Kết thúc Nếu** |
| 10 | **Nếu** `CurrentAction` **là** `play_pause` | → **Phát/Tạm dừng (Play/Pause)** → **Kết thúc Nếu** |
| 11 | **Nếu** `CurrentAction` **là** `next` | → **Bỏ qua tới (Skip Forward)** → **Kết thúc Nếu** |
| 12 | **Nếu** `PollSec` **không có giá trị (does not have any value)** | → **Số (Number)** `6` → **Đặt biến** `PollSec` → **Kết thúc Nếu** |
| 13 | **Chờ (Wait)** | `PollSec` giây |
| 14 | **Kết thúc Lặp lại (End Repeat)** | |
| 15 | **Chạy phím tắt (Run Shortcut)** | `MusicBridgeRunner` (chính nó), tắt *Hiện khi chạy (Show While Running)*, để nối vòng vô hạn sau mỗi 100.000 nhịp |

**Kiểm tra:** bấm chạy thử phím tắt khi App MusicBridge đang bật. Mục *Shortcuts poll gần nhất* trong app phải cập nhật thời gian vài giây một lần.

Lưu ý:
- Ở hành động 6, 7 và 9, hãy chọn đúng biến **Từ điển** của hành động 5 làm đầu vào. Nếu không, Phím tắt sẽ tự lấy kết quả của hành động ngay phía trên.
- Hành động 12 xử lý trường hợp phản hồi rỗng hoặc hỏng. Thiếu nó thì `Chờ` nhận 0 giây và vòng lặp quay liên tục.
- `next_poll_sec` lấy theo mục *Chu kỳ Polling mặc định* trên Dashboard.
- Lệnh `wait` không cần nhánh `Nếu` riêng: không nhánh nào khớp, phím tắt chỉ chờ `PollSec` rồi hỏi lại.
- **Nối vòng (hành động 15):** `Repeat 100000` với chu kỳ 6 giây kéo dài khoảng 6,9 ngày. Hết vòng, phím tắt gọi lại chính nó. Bản con tạo `RunnerID` mới và được app nhận ngay, vì app áp dụng luật *runner mới nhất thắng*: runner cũ nhận `exit` ở lần poll kế tiếp. Nếu phím tắt dừng vì nhận `exit` ở hành động 8, nó thoát hẳn và không chạy tới hành động 15.
- App phải là **v4.1 trở lên** thì hành động 15 mới chạy được.

## Bước 2. Cấp quyền chạy khi khoá màn hình và kết nối nội bộ

1. Mở phím tắt `MusicBridgeRunner` → chạm vào tên phím tắt (hoặc biểu tượng ⓘ) → **Chi tiết** → **Quyền riêng tư (Privacy)** → bật **Cho phép chạy khi bị khoá (Allow Running When Locked)**.
   - Đây là công tắc riêng của từng phím tắt (có từ iOS 16.3), **không** nằm trong *Cài đặt → Phím tắt → Nâng cao*. Tên và vị trí mục có thể khác đôi chút giữa các bản iOS.
2. Chạy thử phím tắt **một lần khi màn hình đang mở**. Khi iOS hỏi quyền kết nối tới `127.0.0.1`, chọn **Luôn cho phép (Always Allow)**. Nếu bỏ qua bước này, lần đầu chạy khi khoá màn hình, phím tắt sẽ dừng ở hộp thoại hỏi quyền.

**Kiểm tra:** khoá màn hình iPhone trong 1 phút. Phím tắt vẫn tiếp tục gọi `/next-action` (mục *Shortcuts poll gần nhất* vẫn cập nhật khi mở lại app) mà không bị dừng bởi hộp thoại hỏi quyền.

## Bước 3. Tạo Personal Automation tự phục hồi

Vào **Phím tắt → Tự động hoá (Automation) → + → Tạo mục tự động hoá cá nhân** và tạo các mục sau. Mục nào cũng chọn **Chạy ngay lập tức (Run Immediately)** và tắt **Thông báo khi chạy (Notify When Run)**:

**A. Khi mở App (bắt buộc)**
Chọn **Ứng dụng (App)** → chọn **MusicBridge** → tích **Được mở (Is Opened)** → hành động **Chạy phím tắt** `MusicBridgeRunner`.

**B. Khi có thông báo dừng (tự phục hồi khi app chạy nền)**
Chọn **Thông báo (Notification)** → ứng dụng **MusicBridge** → lọc **tiêu đề hoặc nội dung** chứa `Shortcuts đã dừng` → hành động **Chạy phím tắt** `MusicBridgeRunner`.

Cách mục B hoạt động: nếu quá 45 giây không thấy phím tắt gọi `/next-action` (lâu hơn nếu chu kỳ poll dài), watchdog trong app sẽ:
- **khi app đang mở:** tự mở lại phím tắt;
- **khi app chạy nền:** gửi thông báo *"MusicBridge: Shortcuts đã dừng"* (cụm này nằm ở cả tiêu đề lẫn nội dung). App chỉ gửi khi công tắc *"Tự chạy lại phím tắt khi bị dừng"* đang bật, và tối đa 5 phút một lần.

> **Cần thử trên máy thật.** Trigger *Thông báo* có trong ứng dụng Phím tắt của iOS 26 theo tài liệu của Apple, nhưng tài liệu **không nói rõ** nó có cho chọn *Chạy ngay lập tức* hay không (một số trigger như Email, Tin nhắn luôn bắt bấm xác nhận).
>
> Cách thử: trong app bấm *1. Khởi chạy Bridge*, **không** chạy phím tắt, rồi khoá màn hình. Sau khoảng 45–60 giây, app sẽ gửi thông báo và phím tắt phải tự chạy. Nếu iOS chỉ cho "Hỏi trước khi chạy", bạn chạm vào thông báo: app mở ra và mục A sẽ chạy phím tắt.

**C. Theo giờ (tuỳ chọn, làm lưới an toàn)**
Tạo vài mục **Thời gian trong ngày (Time of Day)**, ví dụ 08:00, 14:00, 20:00, chạy `MusicBridgeRunner`. Nếu runner cũ còn sống, bản mới tiếp quản ngay, còn bản cũ tự thoát.

**Kiểm tra:** khi mở App MusicBridge, phím tắt `MusicBridgeRunner` tự kích hoạt ngay mà không cần bấm tay.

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

1. Mở App MusicBridge, nhập đúng **Backend URL** và **Device API Token** (lấy ở tab *4. Tài khoản & Cài đặt* trên Web Dashboard), rồi bấm **1. Khởi chạy Bridge & Kết nối Backend**.
2. Bấm **2. Mở Apple Shortcuts (MusicBridgeRunner)**, hoặc để Automation tự chạy.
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
- Dùng đường dẫn `/health`, không dùng `/next-action?rid=999`. Gọi `/next-action` với một `rid` lạ sẽ được coi là runner mới nhất: nó **đá runner thật ra** và lấy mất một lệnh trong hàng đợi.

> Tuỳ chọn *Allow Untrusted Shortcuts* không cần thiết. Nó chỉ dùng để nhập phím tắt do người khác chia sẻ, và đã bị bỏ từ iOS 15.
