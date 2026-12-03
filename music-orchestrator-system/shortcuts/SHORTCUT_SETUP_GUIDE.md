# Hướng dẫn Thiết lập Apple Shortcuts (`MusicBridgeRunner`) — v4.1

## Vì sao phải làm lại phím tắt ở bản v4

Apple Shortcuts **không có khối try/catch**. Nếu hành động **Lấy nội dung của URL (Get Contents of URL)** gặp lỗi *"Could not connect to the server"*, ví dụ khi App MusicBridge vừa khởi động lại hoặc cổng `8080` chưa mở kịp, phím tắt sẽ **dừng hẳn**. Không có cách nào bắt lỗi này ngay bên trong phím tắt.

Vì vậy bản v4 không cố "chống lỗi" bên trong phím tắt nữa, mà **tự khởi động lại phím tắt** bằng 3 lớp bảo vệ:

1. **Mã runner (`rid`):** mỗi lần chạy, phím tắt tự tạo một mã ngẫu nhiên. App chỉ giao lệnh cho **một** runner: **runner mới nhất thắng**. Khi có runner mới (do automation khởi chạy lại, hoặc do phím tắt tự gọi lại chính nó ở cuối vòng lặp), runner mới nhận lệnh ngay. Runner cũ nhận `exit` ở lần poll kế tiếp và tự dừng. Nhờ vậy có thể cài automation khởi chạy lại thoải mái mà không bị chạy trùng.
2. **Personal Automation:** tự chạy `MusicBridgeRunner` khi App MusicBridge gửi thông báo *"Shortcuts đã dừng"*, khi mở App, và tuỳ chọn thêm theo giờ.
3. **Watchdog trong App:** nếu không thấy phím tắt gọi `/next-action` trong 45 giây (hoặc `2 × chu kỳ poll + 20` giây nếu chu kỳ poll trên Dashboard dài hơn):
   - app đang mở → tự mở lại phím tắt;
   - app đang chạy nền → gửi thông báo *"MusicBridge: Shortcuts đã dừng"*. Automation A bên dưới bắt thông báo này và chạy lại phím tắt mà không cần bạn chạm.

   Trên Web Dashboard, thiết bị cũng hiện *"Shortcuts: đã dừng?"* và server tạm ngưng điều phối cho tới khi phím tắt chạy lại.

> Tuỳ chọn *Allow Untrusted Shortcuts* không giúp gì ở đây. Nó chỉ dùng để nhập phím tắt do người khác chia sẻ, và đã bị bỏ từ iOS 15.

---

## 1. Tạo phím tắt `MusicBridgeRunner`

Tạo phím tắt mới trong app **Phím tắt (Shortcuts)**, đặt tên đúng là **`MusicBridgeRunner`** (hoặc tên bạn nhập ở ô *Tên phím tắt* trong App MusicBridge).

| # | Hành động | Cấu hình |
|---|---|---|
| 1 | **Số ngẫu nhiên (Random Number)** | Từ `100000` đến `999999` |
| 2 | **Đặt biến (Set Variable)** | Tên `RunnerID` = *Số ngẫu nhiên* |
| 3 | **Lặp lại (Repeat)** | `100000` lần |
| 4 | **Lấy nội dung của URL (Get Contents of URL)** | `http://127.0.0.1:8080/next-action?rid=`**`RunnerID`** (chèn biến `RunnerID` vào cuối URL), phương thức `GET` |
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
| 15 | **Chạy phím tắt (Run Shortcut)** | `MusicBridgeRunner` (chính nó). Tắt *Hiện khi chạy (Show While Running)* |

Lưu ý:
- Ở bước 6, 7 và 9, hãy chọn đúng biến **Từ điển** của bước 5 làm đầu vào. Nếu không, Shortcuts sẽ tự lấy kết quả của hành động ngay phía trên.
- Bước 12 xử lý trường hợp phản hồi rỗng hoặc hỏng. Thiếu bước này thì `Chờ` sẽ nhận 0 giây và vòng lặp quay liên tục.
- `next_poll_sec` lấy theo mục *Chu kỳ Polling mặc định* trên Dashboard. Đổi giá trị đó sẽ đổi nhịp chờ của phím tắt, cả khi đang rảnh, từ lệnh tiếp theo server gửi xuống.
- Lệnh `wait` không cần nhánh `Nếu` riêng: không nhánh nào khớp, phím tắt chỉ chờ `PollSec` rồi hỏi lại.
- Phím tắt cũ (không có `?rid=`) vẫn chạy được với app v4, nhưng sẽ không được chống chạy trùng.
- **Bước 15 nối vòng vô hạn.** `Repeat 100000` với chu kỳ 6 giây chỉ kéo dài khoảng 6,9 ngày. Hết vòng, phím tắt gọi lại chính nó: bản con tạo `RunnerID` mới và được app nhận ngay (runner mới nhất thắng). Bản cha đứng chờ bản con nên không poll nữa. Nếu phím tắt dừng vì nhận `exit` ở bước 8, *Dừng phím tắt này* thoát hẳn nên không chạy tới bước 15.
- App phải là **v4.1 trở lên** thì bước 15 mới chạy được. App v4 coi bản con là bản chạy trùng (vì bản cha vừa poll chưa tới 15 giây) và trả `exit`, làm cả chuỗi dừng theo.

## 2. Cài Personal Automation tự khởi chạy lại

Vào app **Phím tắt → Tự động hoá (Automation) → + → Tạo mục tự động hoá cá nhân**:

**A. Khi App MusicBridge báo "Shortcuts đã dừng" (khuyên dùng — tự phục hồi khi app chạy nền)**

iOS không cho app đang chạy nền tự mở Shortcuts. Nhưng automation loại *Thông báo* thì chạy được ngay cả khi màn hình tắt.
1. Chọn **Thông báo (Notification)** → **Ứng dụng**: chọn **MusicBridge**.
2. Thêm bộ lọc theo **tiêu đề hoặc nội dung** chứa `Shortcuts đã dừng`. App đặt cụm này ở cả tiêu đề lẫn nội dung thông báo, nên lọc theo trường nào cũng được.
3. Chọn **Chạy ngay lập tức (Run Immediately)** và tắt **Thông báo khi chạy (Notify When Run)**.
4. Hành động: **Chạy phím tắt (Run Shortcut)** → `MusicBridgeRunner`.

> Trigger *Thông báo* có trong ứng dụng Phím tắt của iOS 26 theo tài liệu của Apple. Tài liệu **không nói rõ** nó có cho chạy hoàn toàn tự động hay không: một số trigger như Email hay Tin nhắn luôn bắt bạn bấm xác nhận. Sau khi tạo xong, hãy kiểm tra xem có chọn được *Chạy ngay lập tức* không. Cách thử: trong App MusicBridge, bấm *1. Khởi chạy Bridge*, **không** chạy phím tắt, rồi khoá màn hình. Sau khoảng 45–60 giây, app sẽ gửi thông báo và phím tắt phải tự chạy. Nếu iOS chỉ cho chọn "Hỏi trước khi chạy", bạn vẫn phải chạm vào thông báo, giống bản v4.
>
> App chỉ gửi thông báo khi công tắc *"Tự chạy lại phím tắt khi bị dừng"* đang bật, và tối đa 5 phút một lần.

**B. Khi mở App MusicBridge (bắt buộc)**
1. Chọn **Ứng dụng (App)** → chọn **MusicBridge** → tích **Được mở (Is Opened)**.
2. Chọn **Chạy ngay lập tức (Run Immediately)** và tắt **Thông báo khi chạy (Notify When Run)**.
3. Hành động: **Chạy phím tắt (Run Shortcut)** → `MusicBridgeRunner`.

Nếu automation A không chạy được, chạm vào thông báo → app mở → automation B chạy lại phím tắt. Nếu automation B chưa kịp chạy, watchdog cũng tự mở lại phím tắt.

**C. Theo giờ (tuỳ chọn, làm lưới an toàn)**
Tạo vài automation **Thời gian trong ngày (Time of Day)**, ví dụ 08:00, 11:00, 14:00, 17:00, 20:00. Mỗi cái chọn *Chạy ngay lập tức* và hành động **Chạy phím tắt** `MusicBridgeRunner`. Nếu runner cũ còn sống, bản mới tiếp quản ngay, còn bản cũ nhận `exit` ở lần poll kế tiếp.

## 3. Cho phép chạy khi khoá màn hình

1. **Bật quyền chạy khi khoá cho chính phím tắt này.** Đây là công tắc riêng của từng phím tắt (có từ iOS 16.3), **không** nằm trong *Cài đặt → Phím tắt → Nâng cao*. Mở phím tắt `MusicBridgeRunner` → chạm vào tên phím tắt (hoặc nút ⓘ) → **Chi tiết** → **Quyền riêng tư (Privacy)** → bật **Cho phép chạy khi bị khoá (Allow Running When Locked)**. Tên và vị trí mục có thể khác đôi chút giữa các bản iOS.
2. **Cấp quyền kết nối `127.0.0.1` trước.** Chạy `MusicBridgeRunner` thủ công một lần khi màn hình đang mở. Khi Phím tắt hỏi có cho phép kết nối tới `127.0.0.1` không, chọn **Luôn cho phép (Always Allow)**. Nếu bỏ qua bước này, lần đầu chạy khi khoá màn hình, phím tắt sẽ dừng ở hộp thoại hỏi quyền.

## 4. Thiết lập Voice Control cho lệnh "Tap Play"

Server gửi `trigger_assistive_play` theo từng album. Mặc định **bật cho Apple Music, Amazon Music và Spotify**, **tắt cho YouTube**. Bạn có thể đổi bằng cột `voice` (TXT) hoặc thuộc tính `assistive` (XML).

Khi phím tắt lấy lệnh `open_url`, App MusicBridge chờ vài giây (mặc định 4.5s, đổi được bằng `assistive_delay`) rồi đọc to câu lệnh qua loa để Voice Control bấm nút Play. Nếu lúc đó iOS chưa xác định được âm thanh đang ra loa nào (ví dụ vừa rút tai nghe), app cũng bỏ qua lần đó cho an toàn.

1. **Cài đặt → Trợ năng → Khẩu lệnh (Voice Control) → Bật.** Ngôn ngữ: *English (United States)*.
2. **Phải dùng loa ngoài của iPhone.** Micro không nghe được âm thanh đi ra tai nghe, Bluetooth hay AirPlay. Trong trường hợp đó app sẽ **bỏ qua**, không đọc, và ghi log `ASSISTIVE_SKIPPED` lên Dashboard.
3. Để âm lượng media khoảng 50% trở lên. Câu lệnh được đọc ở 80% âm lượng media.
4. Câu lệnh phải khớp tên nút trên màn hình. Nếu iPhone dùng giao diện tiếng Việt, nút có thể tên là "Phát" thay vì "Play". Khi đó hãy đặt `assistive_phrase` (XML/JSON) thành câu phù hợp. Có thể nói *"Show names"* với Voice Control để xem tên các nút.
5. **Giảm việc iOS hạ nhỏ nhạc (ducking):** trên Dashboard, tab *Tài khoản & Cài đặt*, bật **Cho Voice Control "ngủ" sau khi bấm Play**. App sẽ đọc *"Wake up"* → chờ 2 giây cho Voice Control mở micro → *"Tap Play"* → chờ 1.2 giây → *"Go to sleep"*.

## 5. Kiểm tra nhanh

- Mở App MusicBridge → bấm **1. Khởi chạy Bridge** → mục *Local Server* phải hiện `Ready`. Nếu hiện `Lỗi`, app sẽ tự thử lại sau 1, 2, 4, 8… giây và ghi lý do ngay bên dưới.
- Mục *Shortcuts poll gần nhất* phải cập nhật vài giây một lần khi phím tắt đang chạy.
- Trên Dashboard, cột tiến trình của thiết bị phải hiện `Shortcuts: đang chạy` và `ACK …` sau mỗi lệnh.

## 6. Kiểm thử nghiệm thu bản v4.1

| # | Thao tác | Đạt khi |
|---|---|---|
| 1 | **Cuộc gọi:** đang chạy Auto → gọi điện/FaceTime vào iPhone rồi cúp máy → khoá màn hình 5 phút. | Mục *Background Keep-Alive* trở lại `Active` sau khi cúp máy. Dashboard vẫn thấy `Shortcuts: đang chạy`. |
| 2 | **Request bị chia nhỏ:** chạy app trong **iOS Simulator** trên máy Mac, rồi trên Terminal của Mac chạy:<br>`(printf "GET /health "; sleep 0.2; printf "HTTP/1.1\r\nHost: localhost\r\n\r\n") \| nc 127.0.0.1 8080` | Nhận `HTTP/1.1 200 OK` kèm `{"status":"ok",...}`. |
| 3 | **Tự nối vòng:** tạo bản sao phím tắt, đặt `Repeat` = `3`, chạy thử. | Sau 3 nhịp, phím tắt tự gọi lại chính nó và tiếp tục chạy. *Shortcuts poll gần nhất* trong app không bị ngắt quá vài giây. |
| 4 | **Khoá màn hình:** bật Auto, khoá iPhone, gửi lệnh từ Dashboard (hoặc chờ server gửi `open_url`). | Ứng dụng nhạc tự mở, Dashboard nhận `ACK_OPEN_URL`, không có hộp thoại hỏi quyền. |

Lưu ý cho test 2:
- Server cục bộ chỉ nghe trên `127.0.0.1` **của chính thiết bị chạy app**. Terminal trên Mac chỉ với tới được app chạy trong Simulator, không với tới iPhone thật.
- Dùng đường dẫn `/health` thay cho `/next-action?rid=999`. Gọi `/next-action` với một `rid` lạ sẽ được coi là runner mới nhất: nó **đá runner thật ra** (runner thật nhận `exit`) và lấy mất một lệnh trong hàng đợi.
