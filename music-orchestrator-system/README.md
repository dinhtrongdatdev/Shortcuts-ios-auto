# Music Orchestrator System (v4 — ACK từ iPhone, ngẫu nhiên hoá kịch bản phát, tự phục hồi Shortcuts)

## 1. Khởi chạy Golang Backend & Admin Dashboard
```bash
cd music-orchestrator-system/music-orchestrator-be
go mod tidy
go test -v ./...
go run ./cmd/server
```
- Truy cập giao diện quản trị: `http://localhost:8090/admin`
- Tài khoản mặc định: `admin` / `admin123` (Hệ thống sẽ nhắc đổi mật khẩu ngay sau lần đăng nhập đầu tiên).
- `Device API Token` cố định là `dev-token-2026-change-me` (dùng nội bộ, không đổi trên Dashboard). Nhập token này vào App Swift trên mọi iPhone; tab **4. Tài khoản & Cài đặt** có nút Copy. Muốn dùng token khác thì đặt biến môi trường `DEVICE_API_TOKEN` khi chạy server.
- Dữ liệu lưu ở `DATA_FILE` (mặc định `data/state.json`, tính theo thư mục đang chạy lệnh). Khi deploy nên đặt đường dẫn tuyệt đối.

## 2. Triển khai Production (Linux Binary / Docker / Caddy SSL)
- **Biên dịch file nhị phân độc lập (Zero-CGO):**
  ```bash
  make build-linux
  ```
- **Chạy bằng Docker Compose:**
  ```bash
  cd deploy && docker compose up -d --build
  ```
- **Bọc SSL tự động với Caddy:** Cấu hình tên miền trong `deploy/Caddyfile` để kích hoạt `https://` và `wss://`.

## 3. Thiết lập iPhone (bắt buộc cả App Swift lẫn Apple Shortcuts)
App Swift chỉ nhận lệnh, giữ chạy nền và mở cổng `127.0.0.1:8080`. iOS không cho app chạy nền tự mở ứng dụng nhạc hay bấm Play/Next, nên phải có phím tắt `MusicBridgeRunner` để làm việc đó. Thiếu phím tắt, Dashboard báo *"Shortcuts: chưa chạy"* và server tạm dừng điều phối.

Làm đủ 4 bước (tạo phím tắt 15 hành động, cấp quyền chạy khi khoá màn hình, Automation tự phục hồi, Voice Control) theo [`shortcuts/SHORTCUT_SETUP_GUIDE.md`](shortcuts/SHORTCUT_SETUP_GUIDE.md). Trong App MusicBridge có sẵn mục **Hướng dẫn thiết lập iPhone (4 bước)** với nút sao chép URL, tên phím tắt và các khoá cần gõ.

## 4. Định dạng danh sách album

**Cách nhanh (v4.3):** dán mỗi dòng một link album/playlist. Nền tảng (Apple Music, Amazon Music, Spotify, YouTube) và tên album được nhận diện từ link; thông số random lấy theo **Preset** ở tab *2. Danh mục Album*. Dòng không phải link hợp lệ bị bỏ qua và được đếm trong kết quả nhập. Nếu cả lô không có album hợp lệ nào, server trả lỗi 400 và **giữ nguyên** danh sách cũ (áp dụng cho cả *Đồng bộ URL*).
```
https://music.apple.com/us/album/midnight-memories-deluxe/710688867
https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI
```

**Cách chi tiết:** TXT, mỗi dòng một album; chỉ cột url là bắt buộc (để trống platform thì tự nhận diện). Cột nào đã ghi thì thắng Preset:
```
platform|album_url|title|min_sec|max_sec|tracks|switch_delay|full_listen_prob|voice
apple_music|https://music.apple.com/...|Tên album|45|80|4-6|8-25|0.15|on
```

| Cột | Ý nghĩa | Mặc định |
|---|---|---|
| `min_sec`, `max_sec` | Thời gian nghe ngắn mỗi bài | `45`–`80` |
| `tracks` | `4-6` = ngẫu nhiên 4–6 bài; `5` = 4–6 bài; `5-5` = đúng 5 bài | `5` (tức 4–6) |
| `switch_delay` | Nghỉ ngẫu nhiên (giây) trước khi mở album kế tiếp. Nhạc vẫn phát tiếp bài đang nghe trong lúc chờ | `8-25` |
| `full_listen_prob` | Xác suất một bài được nghe 150–240s thay vì nghe ngắn. `0` = tắt | `0.15` |
| `voice` | `on`/`off` — đọc "Tap Play" để Voice Control bấm Play | bật cho Apple Music, Amazon Music, Spotify |

XML/JSON có thêm các thuộc tính `pause_prob`, `pause_min`, `pause_max`, `full_min`, `full_max`, `assistive_phrase`, `assistive_delay`. Xem `sample_data/catalog.xml`.

Album nhập từ bản v3 được tự điền giá trị mặc định khi server khởi động. Khi **ghi đè** danh sách, mọi thiết bị quay về album đầu tiên. Khi **xoá** một album, con trỏ của các thiết bị được dịch lại để vẫn trỏ đúng album kế tiếp.

## 5. Thay đổi ở v4

- **ACK thật từ iPhone:** khi Shortcuts lấy lệnh từ `127.0.0.1:8080`, App gửi `ACK_*` qua WebSocket. Server chỉ bắt đầu đếm thời gian nghe sau khi có ACK. Nếu quá ~30s không có ACK, server ghi `NO_ACK` và sau 3 lần sẽ bỏ qua album đó.
- **Phát hiện Shortcuts dừng:** App gửi heartbeat mỗi khi Shortcuts poll. Nếu quá 45s không thấy poll, server tạm ngưng điều phối (`SHORTCUT_STALLED`), Dashboard hiện cảnh báo, và App tự mở lại phím tắt hoặc gửi thông báo cho bạn.
- **Ngẫu nhiên hoá:** số bài, nghe ngắn hay nghe trọn, khoảng nghỉ giữa album đều ngẫu nhiên theo quy tắc của từng album.
- **Voice Control:** bật/tắt theo từng album. App không đọc khi âm thanh đang ra tai nghe hoặc Bluetooth (ghi log `ASSISTIVE_SKIPPED`). Có tuỳ chọn "Wake up / Go to sleep" để giảm việc iOS hạ nhỏ nhạc.
- **Local server iOS:** chỉ nghe trên `127.0.0.1`. Tự thử lại khi cổng `8080` bận, hiện lý do lỗi trên màn hình. Chỉ một runner Shortcuts được nhận lệnh tại một thời điểm.
- **Sửa lỗi server:** không còn crash khi iPhone kết nối lại đúng lúc đang gửi lệnh. Bấm *Start Auto* nhiều lần không còn tạo ra worker không dừng được.

### v4.3: Tự khởi chạy (tab *4. Tài khoản & Cài đặt*)
- **Tự khởi chạy khi iPhone kết nối:** bật công tắc *Tự động khởi chạy Auto*. Máy rớt mạng rồi kết nối lại thì tiếp tục phiên đang chạy.
- **Máy rớt mạng:** server giữ phiên của máy thêm **60 giây**. Kết nối lại trong 60 giây thì máy chạy tiếp, Dashboard vẫn hiện Worker đang chạy (trạng thái "Đã kết nối lại" cho tới bước kế tiếp). Quá 60 giây thì server dừng điều phối máy đó và ghi `WORKER_STOPPED_OFFLINE` vào Nhật ký; khi máy kết nối lại, dòng máy hiện "Idle". Nếu đang tắt *Tự động khởi chạy Auto* thì phải bấm Start lại, nên với máy hay rớt mạng hãy bật công tắc này.

App iOS v3 vẫn kết nối được với server v4 nhưng chạy theo kiểu cũ (chỉ đếm giờ, không có ACK). Hướng dẫn dựng lại phím tắt: `shortcuts/SHORTCUT_SETUP_GUIDE.md`.

## 6. Cảnh báo mạng iPhone về nhóm Zalo (qua n8n)

**Trên server:**
- Server nhận ra một iPhone mất kết nối khi WebSocket bị ngắt. Nếu mạng chết lặng lẽ (không đóng kết nối), mất tối đa khoảng 60 giây (thời gian chờ ping).
- Nếu máy vẫn chưa kết nối lại sau **N giây** (mặc định 90, chỉnh được 30–3600), server **POST** một gói JSON tới webhook n8n.
- Tuỳ chọn gửi thêm một tin khi máy kết nối lại.
- Mỗi lần mất kết nối chỉ báo một lần. Tin được gửi tuần tự, có thử lại một lần nếu lỗi. Kết quả ghi `ALERT_SENT` hoặc `ALERT_FAILED` vào Nhật ký.
- Máy đã mất kết nối từ trước khi server khởi động sẽ không bị báo lại.

**Trên iPhone:** nếu app không kết nối được tới server quá 20 giây, màn hình chính hiện **dải đỏ nhấp nháy "Mất kết nối máy chủ"** và gửi thông báo. Thông báo được nhắc lại mỗi 10 phút; khi kết nối lại thì có thông báo "Đã kết nối lại máy chủ".

**Workflow n8n** (dựng một lần), gồm 3 node:
1. **Webhook**: HTTP Method `POST`, Path `musicbridge-alert`, Respond *Immediately*.
2. **Check Secret** (node If): `{{ $json.headers['x-webhook-secret'] }}` *is equal to* `<secret>`. Request không có đúng secret sẽ dừng ở đây.
3. **Send Zalo** (HTTP Request): `POST` tới cổng Zalo nội bộ (`/api/send`), body JSON:
   ```
   { "threadId": "{{ $json.body.zalo_group_id }}", "message": {{ JSON.stringify($json.body.text || '') }}, "type": 1 }
   ```
   Không đặt nhóm mặc định, để cảnh báo không bao giờ lọt vào nhóm khác.

Sau đó **Publish** workflow và copy **Production URL** của node Webhook (dạng `https://<n8n>/webhook/musicbridge-alert`, không phải URL `webhook-test`).

**Trên Dashboard**, tab *4. Tài khoản & Cài đặt*, mục *Cảnh báo mạng iPhone về Zalo*:
1. Nhập **URL webhook**, **Secret** (trùng với node Check Secret) và **ID nhóm Zalo**.
2. Bật cảnh báo, bấm **Lưu Cấu Hình Hệ Thống**.
3. Bấm **Gửi thử tin nhắn về Zalo** để kiểm tra.

Đổi nhóm nhận cảnh báo chỉ cần sửa ID nhóm trên Dashboard, không phải sửa n8n.

Gói JSON server gửi:

| Trường | Ý nghĩa |
|---|---|
| `event` | `device_offline`, `device_online` hoặc `test` |
| `text` | Câu cảnh báo tiếng Việt viết sẵn, chuyển thẳng vào Zalo |
| `device_id`, `device_name`, `remote_ip` | Máy nào, IP cuối cùng server thấy |
| `offline_since`, `offline_seconds` | Mất kết nối từ lúc nào, bao lâu |
| `zalo_group_id` | ID nhóm Zalo đặt trên Dashboard; workflow dùng làm `threadId` |
| Header `X-Webhook-Secret` | Secret đặt trên Dashboard; node Check Secret so khớp |
| `time` | Thời điểm gửi (RFC 3339) |

## 7. Giả lập nhiều iPhone (kiểm thử tải)

`cmd/simulator` giả lập app Swift (WebSocket, hàng đợi lệnh, vòng lặp Shortcuts, ACK, heartbeat) cho hàng trăm máy cùng lúc. Các máy được chia thành nhiều tình huống:
- máy bình thường, máy chậm;
- Shortcuts không chạy, ACK bị mất;
- mạng chập chờn, máy chết hẳn;
- app v3 cũ, hai máy trùng Device ID.

Bộ giả lập còn thử token sai, gói rác, gói quá lớn và kết nối lại liên tục. Cuối cùng nó tự kiểm tra kết quả, và trả mã lỗi 1 nếu có phép kiểm tra không đạt.

> **Chỉ chạy vào một server thử nghiệm với `DATA_FILE` riêng.** Bộ giả lập sẽ **thay danh sách album** và **đổi cài đặt** (cảnh báo, chu kỳ poll, giờ nghỉ) của server đích, nên bắt buộc phải có cờ `-reset-test-server`.

Những gì lần giả lập 200 máy dẫn tới thay đổi:
- **Lưu trạng thái gộp.** Trạng thái thiết bị, tiến độ và nhật ký được ghi xuống `state.json` **tối đa 1 lần/giây**; trước đó mỗi cập nhật ghi lại cả file, khoảng 100 lần/giây với 200 máy. Thao tác của người quản trị (mật khẩu, đăng nhập, cài đặt, danh mục) vẫn ghi ngay. Tắt server bằng Ctrl+C, `systemctl stop` hoặc `docker stop` sẽ ghi nốt phần còn chờ; nếu tắt cưỡng bức (kill -9, mất điện) có thể mất tối đa khoảng 1 giây cập nhật gần nhất.
- **Nhật ký gọn hơn.** Không còn ghi từng `ACK_*` và từng lần đọc "Tap Play" thành công; ACK gần nhất vẫn hiện ở cột tiến trình của thiết bị. Các dòng quan trọng (`NO_ACK`, `ALERT_*`, `ASSISTIVE_SKIPPED`…) không bị đẩy khỏi nhật ký nhanh như trước.
- **Nhật ký giữ 200 dòng.** Server chỉ giữ 200 dòng mới nhất; dòng cũ hơn tự xoá khi có dòng mới (file `state.json` cũ có nhiều hơn cũng được cắt còn 200 khi khởi động). Tab *3. Nhật ký Hoạt động* chia trang, 20 dòng mỗi trang; ô lọc tìm trên cả 200 dòng. *Xuất CSV* cũng xuất 200 dòng này.
- **Thay danh mục khi bật phát ngẫu nhiên:** mỗi máy được chia một album ngẫu nhiên, không cùng dồn về album đầu.
- **Trùng Device ID:** khi hai máy dùng chung một Device ID và đá nhau liên tục, Nhật ký ghi `DUPLICATE_DEVICE_ID` (tối đa 1 lần mỗi 10 phút) và Dashboard hiện cảnh báo ở dòng thiết bị đó.

```bash
# Cửa sổ 1: server thử nghiệm
SERVER_ADDR=127.0.0.1:18300 DATA_FILE=/tmp/mb-test/state.json go run ./cmd/server
# Cửa sổ 2: 200 iPhone ảo trong 4 phút
go run ./cmd/simulator -reset-test-server -server http://127.0.0.1:18300 -devices 200 -duration 4m -report report.json
```
