# KẾ HOẠCH TRIỂN KHAI HỆ THỐNG ĐIỀU PHỐI PHÁT NHẠC ĐA NỀN TẢNG (GOLANG ↔ SWIFT ↔ SHORTCUTS)

## 1. Tổng quan Kiến trúc & Nguyên lý Xử lý

Hệ thống tách biệt rõ 3 tầng trách nhiệm nhằm đảm bảo tính ổn định trên thiết bị iOS nguyên bản (Non-Jailbreak) và khả năng quản lý tập trung từ xa:

1. **Golang Backend (Central Orchestrator):** Quản lý danh sách album/playlist (`.json`, `.xml`, `.txt`), tính toán lịch trình phát nhạc (State Machine), lưu trữ trạng thái thiết bị và đẩy lệnh thời gian thực qua WebSocket (`wss://`).
2. **App Swift trên iOS (Remote Client & Local Bridge):** Duy trì kết nối WebSocket với Backend, chạy luồng âm thanh tĩnh `0dB` (`AVAudioSession`) để giữ tiến trình nền luôn sống, và mở máy chủ HTTP nội bộ tại `http://127.0.0.1:8080` để giao tiếp với hệ điều hành.
3. **Apple Shortcuts (OS Execution Layer):** Chạy vòng lặp kiểm tra ngắn (Short-Polling 5–10s) vào `127.0.0.1:8080/next-action`, thực thi mở liên kết trực tiếp (Universal Links) tới **Apple Music, Amazon Music, Spotify, YouTube** và gửi lệnh điều khiển media hệ thống (`Play/Pause`, `Skip Forward`).

---

## 2. Thiết kế Cấu trúc Mã nguồn (Code Architecture)

### A. Cấu trúc thư mục Golang Backend (`music-orchestrator-be/`)
```text
music-orchestrator-be/
├── cmd/
│   └── server/
│       └── main.go              # Entry point, khởi tạo HTTP/WS server & Worker
├── internal/
│   ├── config/
│   │   └── config.go            # Cấu hình port, JWT secret, DB connection
│   ├── models/
│   │   ├── device.go            # Model thiết bị iOS, trạng thái online/offline
│   │   ├── media_item.go        # Model album, platform, playback_rule
│   │   └── command.go           # Struct gói tin JSON giao tiếp chuẩn
│   ├── ws/
│   │   ├── hub.go               # Quản lý pool kết nối WebSocket theo device_id
│   │   └── client.go            # Xử lý đọc/ghi socket, Ping/Pong heartbeat
│   ├── scheduler/
│   │   └── engine.go            # Goroutine tính toán thời gian chuyển bài/tạm dừng
│   └── api/
│       ├── handlers.go          # REST API CRUD playlist, upload XML/TXT
│       └── router.go            # Định tuyến Fiber/Gin
├── web/                         # Giao diện Web Dashboard quản lý thiết bị
└── go.mod
```

### B. Cấu trúc thư mục App Swift (`MusicBridgeApp/`)
```text
MusicBridgeApp/
├── App/
│   └── MusicBridgeApp.swift     # Khởi tạo vòng đời ứng dụng
├── Core/
│   ├── AudioKeepAlive.swift     # AVAudioSession (.playback) phát file tĩnh 0dB
│   ├── WebSocketManager.swift   # URLSessionWebSocketTask + Auto-Reconnect
│   ├── LocalHttpServer.swift    # Swifter/GCDWebServer mở cổng 127.0.0.1:8080
│   ├── CommandQueue.swift       # Hàng đợi Thread-safe lưu lệnh từ Golang
│   └── SpeechTrigger.swift      # AVSpeechSynthesizer (tùy chọn cho Voice Control)
├── Models/
│   └── ActionPayload.swift      # Codable struct khớp với JSON từ Backend
├── UI/
│   └── StatusView.swift         # Màn hình hiển thị trạng thái kết nối & log
└── Resources/
    ├── silence.m4a              # File âm thanh trống 0dB (1 giây, lặp vô hạn)
    └── Info.plist               # Khai báo UIBackgroundModes = audio
```

### C. Chuẩn giao tiếp JSON xuyên suốt (Contract)
```json
{
  "task_id": "task_001",
  "action": "open_url",
  "platform": "amazon_music",
  "url": "https://music.amazon.com/albums/B08XYZ123",
  "trigger_assistive_play": true,
  "next_poll_sec": 5
}
```
*Các giá trị hợp lệ của `action`: `"open_url"`, `"play_pause"`, `"next"`, `"wait"`, `"stop"`.*

---

## 3. Lộ trình Triển khai Chi tiết theo Phase

### Phase 1: Xây dựng Core Backend & WebSocket Hub (Golang)
* **Thời gian dự kiến:** Ngày 1 – Ngày 3 (3 ngày)
* **Tiến độ mục tiêu:** 20% tổng dự án
* **Chức năng:**
  * Quản lý danh mục album/playlist hỗ trợ nhập liệu từ file `.txt`, `.xml` hoặc JSON.
  * Đăng ký, xác thực thiết bị iOS và duy trì kênh kết nối hai chiều thời gian thực.
* **Cách xử lý & Thiết kế mã:**
  * Sử dụng `Gin` hoặc `Fiber` cho REST API và `gorilla/websocket` cho WebSocket Hub.
  * Dùng `sync.RWMutex` kết hợp `map[string]*Client` trong `hub.go` để ánh xạ chính xác `device_id` với phiên kết nối hiện tại.
  * Thiết lập `ticker` gửi gói tin `Ping` mỗi 25 giây; tự động giải phóng kết nối nếu quá 60 giây không nhận được `Pong`.
* **Cách kiểm thử (Testing):**
  * Chạy Unit Test cho bộ parser `.xml`/`.txt` với các định dạng URL khác nhau.
  * Dùng công cụ `wscat` hoặc Postman mở đồng thời 10 kết nối WebSocket giả lập các `device_id` khác nhau, gọi API `POST /api/v1/devices/{id}/command` và kiểm tra độ trễ nhận gói tin (< 50ms).

---

### Phase 2: Phát triển App Swift (Keep-Alive, WebSocket & Local Server)
* **Thời gian dự kiến:** Ngày 4 – Ngày 7 (4 ngày)
* **Tiến độ mục tiêu:** 45% tổng dự án
* **Chức năng:**
  * Nhận lệnh từ Golang Backend và xếp vào hàng đợi cục bộ.
  * Duy trì hoạt động nền liên tục trên iOS và phục vụ endpoint nội bộ cho Shortcuts.
* **Cách xử lý & Thiết kế mã:**
  * **AudioKeepAlive:** Cấu hình `AVAudioSession.sharedInstance().setCategory(.playback, options: [.mixWithOthers])` để âm thanh im lặng không làm ngắt nhạc của Apple Music hay Amazon Music.
  * **LocalHttpServer:** Nhúng `Swifter`, mở route `GET /next-action`. Khi Shortcuts gọi tới, server lấy lệnh đầu tiên trong `CommandQueue` (cơ chế FIFO); nếu hàng đợi rỗng, mặc định trả về `{"action": "wait", "next_poll_sec": 8}`.
  * **WebSocketManager:** Bọc cơ chế tự động kết nối lại theo thuật toán Exponential Backoff (thử lại sau 2s, 4s, 8s, tối đa 30s) khi iPhone chuyển đổi giữa Wi-Fi và 4G.
* **Cách kiểm thử (Testing):**
  * Cài đặt lên iPhone thật, bật chế độ chạy nền, khóa màn hình hoặc mở ứng dụng khác trong 60 phút.
  * Dùng Safari truy cập `http://127.0.0.1:8080/next-action` và bắn lệnh từ Golang Backend để xác nhận App Swift không bị iOS đóng băng (suspend).

---

### Phase 3: Thiết kế Apple Shortcuts & Tích hợp Đa nền tảng Nhạc
* **Thời gian dự kiến:** Ngày 8 – Ngày 10 (3 ngày)
* **Tiến độ mục tiêu:** 70% tổng dự án
* **Chức năng:**
  * Thực thi lệnh điều hướng sang Apple Music, Amazon Music, Spotify, YouTube và điều khiển phát/dừng/chuyển bài.
* **Cách xử lý & Thiết kế mã:**
  * Tạo Shortcut tên `MusicBridgeRunner`:
    1. Khối `Repeat` (đặt `5000` lần).
    2. Khối `Get Contents of URL`: `GET http://127.0.0.1:8080/next-action`.
    3. Khối `Get Dictionary from Input` $\rightarrow$ lấy giá trị `action` và `next_poll_sec`.
    4. Khối `If` rẽ nhánh:
       * `action == "open_url"`: Chạy hành động **Open URLs** với giá trị trường `url`.
       * `action == "play_pause"`: Chạy hành động **Play/Pause**.
       * `action == "next"`: Chạy hành động **Skip Forward**.
    5. Khối `Wait` theo giá trị `next_poll_sec`.
  * **Xử lý nút Play đầu tiên trên Amazon Music:** Khi nhận cờ `"trigger_assistive_play": true`, sau khi mở URL 4 giây, App Swift kích hoạt `AVSpeechSynthesizer` đọc cụm từ khóa kích hoạt **Custom Command** của tính năng **Voice Control** đã gán sẵn vào tọa độ nút `Play`.
* **Cách kiểm thử (Testing):**
  * Chạy kịch bản chuyển đổi chéo: Mở 1 album Apple Music $\rightarrow$ gửi lệnh `next` $\rightarrow$ gửi lệnh `play_pause` $\rightarrow$ gửi lệnh `open_url` chuyển sang 1 album Amazon Music. Kiểm tra tính chính xác của thao tác trên màn hình iPhone.

---

### Phase 4: Bộ lập lịch Kịch bản Thông minh trên Golang (Scheduler Engine)
* **Thời gian dự kiến:** Ngày 11 – Ngày 13 (3 ngày)
* **Tiến độ mục tiêu:** 90% tổng dự án
* **Chức năng:**
  * Tự động hóa toàn bộ chu trình nghe nhạc theo thời lượng tùy chỉnh (nghe 45–80s, nghe trọn bài, tạm dừng nghỉ giữa chừng, tự động chuyển album khi hết danh sách) và lập lịch nghỉ theo khung giờ.
* **Cách xử lý & Thiết kế mã:**
  * Mỗi thiết bị kết nối sẽ khởi chạy một Goroutine quản lý phiên (`SessionWorker`) kèm `context.WithCancel` để dừng ngay lập tức khi có lệnh hủy.
  * Sử dụng `math/rand` sinh khoảng thời gian nghe linh hoạt theo cấu hình của từng album (`min_sec`, `max_sec`), tính toán xác suất tạm dừng (`pause_probability`) và thời gian nghỉ (`pause_duration`).
  * Lưu trạng thái tiến độ hiện tại (`current_album_index`, `current_track_count`) vào Redis/SQLite để phục hồi đúng vị trí nếu thiết bị khởi động lại.
* **Cách kiểm thử (Testing):**
  * Tạo danh sách gồm 3 album thuộc 3 nền tảng khác nhau với các quy tắc thời gian ngắn (ví dụ 15–20s/bài để test nhanh).
  * Theo dõi log trên Golang đảm bảo state machine chuyển trạng thái đúng thứ tự và tự động dừng khi đến khung giờ nghỉ đã cấu hình.

---

### Phase 5: Hoàn thiện Web Dashboard, Giám sát & Triển khai Production
* **Thời gian dự kiến:** Ngày 14 – Ngày 15 (2 ngày)
* **Tiến độ mục tiêu:** 100% tổng dự án
* **Chức năng:**
  * Giao diện quản trị trực quan theo dõi danh sách thiết bị, trạng thái phiên phát hiện tại, cập nhật danh sách album hàng loạt và ghi nhận nhật ký hoạt động.
* **Cách xử lý & Thiết kế mã:**
  * Nhúng thư mục giao diện tĩnh (`web/`) trực tiếp vào file thực thi Golang bằng gói chuẩn `//go:embed`.
  * Bổ sung cơ chế **Watchdog**: Nếu thiết bị không phản hồi trạng thái hoặc lỗi tải URL quá 3 lần liên tiếp, Worker tự động ghi log cảnh báo và bỏ qua sang album kế tiếp.
  * Đóng gói binary Linux (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build`), cấu hình dịch vụ `systemd` và reverse proxy Caddy/Nginx hỗ trợ SSL (`https://` và `wss://`).
* **Cách kiểm thử (Testing):**
  * Kiểm thử tải (Stress Test) toàn hệ thống chạy liên tục 24 giờ trên thiết bị thật qua cả mạng Wi-Fi và dữ liệu di động 4G, kiểm tra mức tiêu thụ RAM/CPU của server Golang và độ ổn định của App Swift.

---

## 4. Bảng Tổng hợp Tiến độ (Milestones)

| Phase | Hạng mục chính | Sản phẩm bàn giao (Deliverables) | Thời lượng | Mốc hoàn thành |
| :--- | :--- | :--- | :--- | :--- |
| **Phase 1** | Golang Core & WebSocket Hub | Binary server, REST API, WS Hub, Parser XML/TXT | 3 ngày | Ngày 3 |
| **Phase 2** | App Swift Bridge & Keep-Alive | File `.ipa` chạy nền ổn định, Local Server `:8080` | 4 ngày | Ngày 7 |
| **Phase 3** | Apple Shortcuts & App Routing | File `.shortcut` hoàn chỉnh, luồng mở đa ứng dụng | 3 ngày | Ngày 10 |
| **Phase 4** | Scheduler & State Machine | Worker tự động điều phối thời lượng & lịch nghỉ | 3 ngày | Ngày 13 |
| **Phase 5** | Dashboard, Watchdog & Deploy | Web Admin UI, hệ thống chạy Production có SSL | 2 ngày | Ngày 15 |