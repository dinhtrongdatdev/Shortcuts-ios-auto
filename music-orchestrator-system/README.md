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
- `Device API Token` cố định là `dev-token-2026-change-me` và đã cài sẵn trong app MusicBridge. Dashboard không hiển thị và không đổi được token này. Muốn dùng token khác: đặt biến môi trường `DEVICE_API_TOKEN` khi chạy server và build lại app với cùng token (`BackendConfig.token` trong `StatusView.swift`).
- Dữ liệu lưu ở `DATA_FILE` (mặc định `data/state.json`, tính theo thư mục đang chạy lệnh). Khi deploy nên đặt đường dẫn tuyệt đối.

### Giao diện quản trị (12/2026)

Dashboard là **một trang duy nhất**, không còn tab, hiển thị cỡ 90% (như zoom 90% của trình duyệt) và nội dung rộng 80% cửa sổ, nằm giữa; cửa sổ nhỏ thì nội dung nới rộng ra (tới hết chiều rộng) để bảng máy không bị vỡ. Nút thao tác có màu theo việc nó làm (xanh lá: bật, đỏ: tắt/xoá, xanh dương: ping/lưu, vàng: đổi tên, tím: cài đặt/nhịp phát, xám: xem/huỷ) và icon **Font Awesome 5 Free** tải từ cdnjs; máy không có Internet thì nút vẫn hiện chữ, chỉ thiếu icon. Mọi thao tác làm đổi việc máy đang làm đều có **hộp hỏi lại** trước khi thực hiện (Huỷ thì không đổi gì).

- **Thanh trên cùng:**
  - số máy online, đang phát, **cần xử lý** (bấm để cuộn tới khối Cần xử lý), **lượt nghe hôm nay** (rê chuột để xem theo nền tảng);
  - **Cài đặt**: mở/gập một dải ngay dưới thanh, gồm Khi thiếu máy, chu kỳ Phím tắt hỏi lệnh (3, 6, 10, 20 giây), Cảnh báo Telegram, Đổi mật khẩu.
- **Thiết bị** (rộng hết trang, hiện đủ mọi máy), mỗi máy 1 hàng:
  - chấm trạng thái, tên (bấm vào tên mở bảng chi tiết bên phải), công tắc **Phát**;
  - **Đang làm**: album và bài đang phát, hoặc lỗi (mất kết nối, Shortcuts dừng);
  - **Nền tảng**: 4 nút Apple, Spotify, Amazon, YouTube; bấm để bật/tắt nền tảng cho máy đó. Mỗi nút có biểu tượng và tên nền tảng ở trên, trạng thái ngay dưới. **Đang hoạt động**: nền xanh lá, chữ trắng, biểu tượng nền tảng trong ô trắng. Không hoạt động: nền đỏ nhạt không viền, chữ đỏ đậm, dòng dưới ghi lý do (**Đang tắt**, **Lỗi tài khoản**, **Chưa cài app**, **Đang thử lại**);
  - **Kết nối**: online và lần hỏi lệnh gần nhất;
  - **Ping**, **Đổi tên**, **Xoá** luôn hiện trên hàng;
  - lọc nhanh (Tất cả, Đang phát, Cần xử lý, Mất kết nối, Đang tắt), ô tìm máy, **Bật tất cả**, **Tắt tất cả**, **Ping tất cả** (cùng một hàng ở đầu khối).
- **Phân bổ máy** (cột trái): thanh màu theo nhóm, và luôn hiện bảng đầy đủ: mỗi nhóm, mỗi nền tảng của nhóm và tổng theo nền tảng, với tỉ lệ, mục tiêu, số máy đang phát và lý do thiếu máy.
- **Cần xử lý** (ngay dưới Phân bổ máy): lỗi tài khoản (nút **Đã sửa tài khoản**), chưa cài app, Shortcuts dừng, mất kết nối, trùng Device ID; sau tên máy có nút **Ping** (iPhone hiện tên của nó để tìm đúng máy), cuối dòng là nút **Xem máy** mở bảng chi tiết.
- **Nhóm album** (cột phải, hiện đủ mọi nhóm), mỗi nhóm một thẻ:
  - công tắc bật/tắt nhóm, đổi tên, xoá nhóm;
  - 4 ô % nền tảng trên một hàng, gõ số trực tiếp; dòng Tổng báo đủ 100% hay chưa; **Lưu %**;
  - nhóm chưa lưu % được điền sẵn **Apple 50 · Amazon 30 · Spotify 10 · YouTube 10** (ghi "chưa lưu" cho tới khi bấm Lưu %). Nhóm mới tạo được lưu luôn tỉ lệ này;
  - **ô link album** hiện sẵn link mọi album của nhóm, mỗi dòng 1 link. Sửa thẳng trong ô: dán thêm dòng để thêm album, xoá dòng để bỏ album, sửa một link là bỏ album cũ và thêm album mới. Dưới ô báo ngay phần chưa lưu (+N album theo nền tảng, −N album, dòng bỏ qua). **Lưu album** hỏi lại (liệt kê album bị xoá) rồi mới lưu. **Bỏ sửa** trả ô về danh sách đang lưu. Muốn thay toàn bộ: xoá hết ô, dán danh sách mới, bấm Lưu album;
  - **Nhịp phát** chỉ để chỉnh nhịp phát (nghe mỗi bài, số bài mỗi album theo bài hoặc %, nghỉ giữa album, nghe trọn, tạm dừng), với 2 cách:
    - **Cả nhóm**: một nhịp cho mọi album của nhóm (thay luôn nhịp riêng của từng nền tảng);
    - **Theo nền tảng**: chọn Apple, Spotify, Amazon hoặc YouTube (chỉ hiện nền tảng nhóm có album) và đặt nhịp riêng cho album của nền tảng đó.
    Hộp hiện nhịp đang dùng của từng nền tảng để so sánh, và báo khi các album đang dùng nhiều nhịp khác nhau. **Lưu nhịp phát** hỏi lại rồi áp dụng; mỗi máy đổi từ album kế tiếp.
  - **Album mới lấy nhịp của nhóm:** album thêm qua ô link dùng nhịp mà nhóm đang dùng cho nền tảng của nó (nền tảng chưa có album thì dùng nhịp nhiều album của nhóm dùng nhất; nhóm chưa có album thì dùng nhịp mặc định 45–80 giây/bài, 4–6 bài). Không còn chỉnh nhịp từng album, cũng không còn preset lưu trong trình duyệt.
- **Nhật ký** (hàng cuối, rộng hết trang): mỗi dòng có giờ, tên máy, loại và nội dung; viền trái tô màu theo loại (vàng Cảnh báo, xanh lá Phát nhạc, xanh dương Kết nối, xám Thay đổi); lọc theo loại, tìm theo máy hoặc nội dung, tải CSV.

Thao tác có hộp hỏi lại: bật/tắt một máy, bật/tắt nền tảng của một máy, **Đã sửa tài khoản**, Bật tất cả, Tắt tất cả, Ping tất cả, xoá máy, bật/tắt nhóm, **Lưu %**, **Lưu album**, thêm album, thay toàn bộ album, xoá album, xoá nhóm, đổi Khi thiếu máy, đổi chu kỳ hỏi lệnh.

Các mục khác của README còn dùng tên cũ. Đối chiếu:

| Tên cũ | Bây giờ |
|---|---|
| tab *1. Thiết bị & Điều phối*, bảng *Danh sách Thiết bị iOS Kết nối* | khối **Thiết bị** |
| cột *Nền tảng*, nút ✏️ đổi tên, nút 📍 Ping, nút Xóa của một máy | nút trên hàng của máy |
| card *iPhone cần kiểm tra tài khoản* | khối **Cần xử lý** |
| ▶ Bật phát hàng loạt / ■ Dừng hàng loạt / 📍 Ping tất cả | **Bật tất cả** / **Tắt tất cả** / **Ping tất cả** (đầu khối Thiết bị) |
| tab *2. Danh mục Album*, *Nhập Danh Sách Thủ Công*, *Preset* | khối **Nhóm album** → ô link album của nhóm → **Lưu album**; nhịp phát ở nút **Nhịp phát** của nhóm |
| nút **Sửa** quy tắc phát của album | nút **Nhịp phát** của nhóm: cả nhóm hoặc theo nền tảng (không còn chỉnh từng album) |
| tab *3. Nhật ký Hoạt động* | khối **Nhật ký** |
| tab *4. Tài khoản & Cài đặt* | nút **Cài đặt** trên thanh trên cùng |

**API nhịp phát:** `PUT /api/v1/admin/groups/{id}/rules` với `{"rule": {...}, "platform": ""}` (`platform` rỗng = cả nhóm, hoặc `apple_music`, `spotify`, `amazon_music`, `youtube`). Trả `{"updated": số album}`; Nhật ký ghi `RULES_CHANGED`. `POST /api/v1/admin/catalog/import` có `group_id` mà không gửi `preset` thì album mới lấy nhịp của nhóm như trên; gửi `preset` thì dùng preset như trước.

**Lượt nghe hôm nay:**
- Đếm các bài đã phát hết thời gian nghe (ít nhất 45 giây theo nhịp mặc định, nên đủ ngưỡng 30 giây của các nền tảng), tính từ 0 giờ theo giờ server.
- Album mà iPhone báo nhạc chưa phát lần nào thì không được tính.
- Rê chuột vào ô lượt nghe để xem số lượt theo từng nền tảng.
- Lưu trong `state.json`; sang ngày mới đếm lại từ 0.
- API `GET /api/v1/admin/stats` trả `{"listens": {"day", "total", "by_platform"}}`.

## 2. Triển khai Production (Linux Binary / Docker / Caddy SSL)
- **Biên dịch file nhị phân độc lập (Zero-CGO):**
  ```bash
  make build-linux
  ```
  Trên Windows chạy `build.bat` (cùng kết quả, không cần `make`). File ra: `dist/server` (Ubuntu amd64), chép lên server vào `/opt/music-orchestrator/`.
- **Chạy bằng Docker Compose:**
  ```bash
  cd deploy && docker compose up -d --build
  ```
- **Bọc SSL tự động với Caddy:** Cấu hình tên miền trong `deploy/Caddyfile` để kích hoạt `https://` và `wss://`.

## 3. Thiết lập iPhone (bắt buộc cả App Swift lẫn Apple Shortcuts)
App Swift chỉ nhận lệnh, giữ chạy nền và mở cổng `127.0.0.1:8080`. iOS không cho app chạy nền tự mở ứng dụng nhạc hay bấm Play/Next, nên phải có phím tắt `MusicBridgeRunner` để làm việc đó. Thiếu phím tắt, Dashboard báo *"Shortcuts: chưa chạy"* và server tạm dừng điều phối.

Làm đủ 3 bước (tạo phím tắt 8 hành động, cấp quyền 127.0.0.1, chạy khi khoá và Apple Music, Automation tự phục hồi) theo [`shortcuts/SHORTCUT_SETUP_GUIDE.md`](shortcuts/SHORTCUT_SETUP_GUIDE.md).

### Cài app lên iPhone bằng MusicBridge Installer (Mac)

`MusicBridgeInstaller/` là một app Mac: cắm iPhone, bấm **Cài**, app tự build MusicBridgeApp và cài lên máy. Không cần gõ lệnh như trước.

**Cần có trên Mac:**
- Xcode đã đăng nhập Apple ID (Xcode › Settings › Accounts).
- `xcodegen` (`~/.local/bin/xcodegen` hoặc Homebrew).
- `pymobiledevice3` (`~/pmd3/bin/pymobiledevice3`), chỉ cần cho iPhone chạy iOS 16 trở xuống.

**Build app Mac một lần** (sau mỗi lần sửa mã của nó):
```bash
cd music-orchestrator-system/MusicBridgeInstaller && ~/.local/bin/xcodegen generate && xcodebuild -project MusicBridgeInstaller.xcodeproj -scheme MusicBridgeInstaller -configuration Release -derivedDataPath build build
```
App nằm ở `MusicBridgeInstaller/build/Build/Products/Release/MusicBridgeInstaller.app`. Chép vào Applications để mở từ Launchpad hay Spotlight: `ditto MusicBridgeInstaller/build/Build/Products/Release/MusicBridgeInstaller.app "/Applications/MusicBridge Installer.app"`. App ký ad hoc, chỉ chạy trên Mac này, không cần team. Icon là icon của app iPhone, ở dạng Icon Composer (`Resources/AppIcon.icon`): app build bằng SDK macOS 26 trở lên mà chỉ có icon PNG kiểu cũ thì macOS đặt icon vào một khung xám.

**Dùng:**
- **Tài khoản:** chọn team trong các Apple ID đã đăng nhập Xcode. Mỗi Apple ID có thể có nhiều team (Personal Team và các team trả phí), app hiện hết. Muốn thêm Apple ID: bấm **Thêm tài khoản…**, Xcode mở ra, bấm Xcode › Settings… (⌘,) › Accounts › **+** › Apple ID và đăng nhập; quay lại app thì danh sách tự cập nhật. Xcode không tự ghi team của Apple ID vừa thêm vào chỗ app đọc được: app hỏi Apple qua `xcodebuild` (một lần build với team ID giả `0000000000`, dừng sau vài giây, trước khi biên dịch, không đổi gì trên tài khoản), và `xcodebuild` ghi danh sách team vào `com.apple.dt.xcodebuild`. Việc này tự chạy khi có Apple ID chưa có team; nút **Tải lại** thì lần nào cũng hỏi lại. Team ID không ghi vào repo; app truyền `DEVELOPMENT_TEAM` khi build. Tài khoản miễn phí (Personal Team) thì profile chỉ có hạn 7 ngày: app trên iPhone ngừng mở khi hết hạn, bấm Cài lại để gia hạn.
- **Bundle ID:** mỗi team một bundle ID, mặc định `com.musicbridge.MusicBridgeApp`. Một bundle ID chỉ thuộc team đăng ký nó đầu tiên: team khác build sẽ lỗi *"cannot be registered to your development team because it is not available"*, kể cả khi đã gỡ app khỏi iPhone. Gặp lỗi đó, app tự build lại với `com.musicbridge.<team ID viết thường>.MusicBridgeApp` và nhớ bundle ID này cho team đó (lưu trong cài đặt của app, không ghi vào repo; sửa được ở ô Bundle ID). Bundle ID khác là một app khác trên iPhone: gỡ app ký bằng team cũ trước, và trong Phím tắt chọn lại app MusicBridgeApp ở các automation (*Ứng dụng › Được mở*, *Thông báo*). Máy hiện như máy mới trên dashboard.
- **Khoá API** (chỉ team trả phí): khoá App Store Connect API để app tự đăng ký iPhone vào team. Cần cho iPhone mà Xcode không thấy: Xcode 27 không hỗ trợ iPhone iOS 16 (`devicectl` báo ghép nối *unsupported*), nên không tự đăng ký được iPhone 8. Tạo khoá một lần: App Store Connect › Users and Access › Integrations › App Store Connect API › **Team Keys** › **+** (quyền Admin), tải file `AuthKey_<Key ID>.p8` (chỉ tải được một lần), ghi lại Issuer ID ở đầu trang. Trong app bấm **Thêm khoá…**, chọn file `.p8`, nhập Issuer ID (Key ID tự điền từ tên file). App gọi thử API, kiểm tra khoá thuộc team đang chọn, rồi chép file vào `~/Library/Application Support/MusicBridgeInstaller/keys/` (chỉ người dùng này đọc được). Issuer ID và Key ID lưu trong cài đặt của app, không ghi vào repo. Có khoá thì bảng *iPhone đã cài* lấy thêm tên máy từ Apple.
- **Server:** *Production* (`https://music.amz.pw`), *Server thử trên Mac này* (`http://<IP của Mac>:<cổng>`, mặc định 8090), hoặc *Tự nhập*. Chọn khác Production thì app hiện cảnh báo màu cam. iOS chỉ cho dùng `http` với IP mạng nội bộ hoặc tên `.local`.
- **iPhone đang cắm:** cắm cáp, mở khoá, bấm Tin cậy. Mỗi máy có nút **Cài**; cắm nhiều máy thì có thêm **Cài tất cả**. Khi cài, app:
  1. chạy `xcodegen generate`, rồi `xcodebuild … -allowProvisioningUpdates DEVELOPMENT_TEAM=<team> PRODUCT_BUNDLE_IDENTIFIER=<bundle ID> MB_SERVER_URL=<server>` (Debug, thư mục `MusicBridgeApp/build` như build tay);
  2. có khoá API: đăng ký với Apple các máy chưa có trong profile (`POST /v1/devices`; máy đã có mà đang tắt thì bật lại), rồi build. Nếu profile Xcode đang giữ có từ trước khi đăng ký máy, app xoá profile đó và build lại để Xcode tải profile mới có máy này. Không có khoá: nếu máy chưa có trong provisioning profile, hoặc team chưa có máy nào (*"Your team has no devices"*), build riêng cho máy đó với `-allowProvisioningDeviceRegistration` để Xcode đăng ký nó vào tài khoản (máy cần bật Developer Mode). Xcode bản hiện tại chỉ build được cho iPhone mà `devicectl` thấy, nên không đăng ký được iPhone iOS 16 như iPhone 8 (thử thì `xcodebuild` chờ 1 phút rồi báo *"Unable to find a device matching…"*). Với những máy đó app không thử build: app copy UDID, mở trang thêm thiết bị của developer.apple.com (*Certificates, IDs & Profiles › Devices › +*) để đăng ký bằng tay, xong bấm Cài lại;
  3. cài bằng `xcrun devicectl` (iOS 17 trở lên, rồi tự mở app), hoặc `pymobiledevice3 apps install` (iOS 16, mở app bằng tay). Nếu bước cài treo quá 25 giây, app nhắc vuốt tắt MusicBridgeApp cũ trên iPhone.
- **Nhật ký:** các bước, lỗi và dòng ký của xcodebuild. Log build đầy đủ ở `~/Library/Application Support/MusicBridgeInstaller/logs/`.
- **iPhone đã cài:** mỗi máy một dòng, gồm tên, mã (UDID, viết như trang developer của Apple), đời máy, iOS, bản app và commit, server, lúc cài, ngày app hết hạn, và có trong profile không. Danh sách gộp lịch sử cài từ Mac này với các máy có trong provisioning profile. Không đọc trang developer của Apple, nên máy chỉ có UDID trong profile sẽ hiện "—": tên được nhớ khi máy được cắm vào, hoặc chuột phải › **Đặt tên…**. Dữ liệu lưu ở `~/Library/Application Support/MusicBridgeInstaller/` (`history.json`, `known-devices.json`).
- **Kiểm tra từ Terminal:** `MusicBridgeInstaller.app/Contents/MacOS/MusicBridgeInstaller --check` in ra team, iPhone đang cắm, profile và lịch sử (thêm `--refresh-teams` để hỏi lại Apple danh sách team); `--build [--server URL]` chỉ build MusicBridgeApp, không cài.

Build tay vẫn chạy như cũ. Server mặc định là `MB_SERVER_URL` trong `MusicBridgeApp/project.yml` (`https://music.amz.pw`). Bản thử trỏ vào Mac thì thêm `MB_SERVER_URL=http://<IP của Mac>:8090` vào lệnh `xcodebuild`, không cần sửa `StatusView.swift` nữa.

## 4. Định dạng danh sách album

**Cách nhanh (v4.3):** dán mỗi dòng một link album/playlist. Nền tảng (Apple Music, Amazon Music, Spotify, YouTube) và tên album được nhận diện từ link; thông số random lấy theo **Preset** ở tab *2. Danh mục Album*. Dòng không phải link hợp lệ bị bỏ qua và được đếm trong kết quả nhập. Nếu cả lô không có album hợp lệ nào, server trả lỗi 400 và **giữ nguyên** danh sách cũ.

Ô *Nhập Danh Sách Thủ Công* chỉ nhận TXT (mỗi dòng 1 link) và mặc định **Nối thêm vào cuối**. Album được thêm vào **nhóm đang xem** (xem mục *Nhóm album và chia % theo nền tảng*). Album đã có trong nhóm đó thì **không thêm lần nữa**; cùng link vẫn thêm được vào nhóm khác. Album lặp lại ngay trong ô dán cũng chỉ thêm một lần. Hai link được coi là cùng một album khi giống nhau sau khi bỏ `www.`, dấu `/` cuối, phần `#...` và các tham số chia sẻ như `?si=` của Spotify, `?uo=` của Apple, `utm_*`. Các tham số chọn nội dung như `?list=` của YouTube hay `?i=` của Apple vẫn được so sánh. Kết quả nhập báo số album bị bỏ qua (`duplicates` trong API). Khi chọn *Ghi đè*, album cũ **của nhóm đó** bị xoá (nhóm khác giữ nguyên) nên chỉ bỏ các link lặp trong chính lô mới.
```
https://music.apple.com/us/album/midnight-memories-deluxe/710688867
https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI
```

**Cách chi tiết:** TXT, mỗi dòng một album; chỉ cột url là bắt buộc (để trống platform thì tự nhận diện). Cột nào đã ghi thì thắng Preset:
```
platform|album_url|title|min_sec|max_sec|tracks|switch_delay|full_listen_prob
apple_music|https://music.apple.com/...|Tên album|45|80|4-6|8-25|0.15
```

| Cột | Ý nghĩa | Mặc định |
|---|---|---|
| `min_sec`, `max_sec` | Thời gian nghe ngắn mỗi bài | `45`–`80` |
| `tracks` | `4-6` = ngẫu nhiên 4–6 bài; `5` = 4–6 bài; `5-5` = đúng 5 bài; `100%` = cả album; `50-80%` = ngẫu nhiên 50–80% số bài của album | `5` (tức 4–6) |
| `switch_delay` | Nghỉ ngẫu nhiên (giây) trước khi mở album kế tiếp. Nhạc vẫn phát tiếp bài đang nghe trong lúc chờ | `8-25` |
| `full_listen_prob` | Xác suất một bài được nghe 150–240s thay vì nghe ngắn. `0` = tắt | `0.15` |

XML/JSON chỉ nhập được qua API `POST /api/v1/admin/catalog/import` (`{"format": "xml", "mode": "append", "group_id": "...", "raw": "..."}`; bỏ `group_id` thì nhập vào nhóm đang bật đầu tiên), Dashboard chỉ nhận TXT. Hai định dạng này có thêm các thuộc tính `pause_prob`, `pause_min`, `pause_max`, `full_min`, `full_max`, `tracks_pct_min`, `tracks_pct_max` (số bài theo %) và phần tử `total_tracks` (tổng số bài của album). Xem `sample_data/catalog.xml`.

File cũ còn cột `voice` (TXT) hoặc thuộc tính `assistive*` (XML) vẫn nhập được: phần đó bị bỏ qua vì tính năng Voice Control đã gỡ.

Album nhập từ bản v3 được tự điền giá trị mặc định khi server khởi động. Khi **ghi đè** album của một nhóm, các thiết bị đang ở album cũ của nhóm đó được xếp lại vào album mới. Khi **xoá** một album, con trỏ của các thiết bị được dịch lại để vẫn trỏ đúng album kế tiếp.

## 5. Thay đổi ở v4

- **Đã gỡ giờ nghỉ (Quiet Hours) và Voice Control (12/2026).** Server điều phối suốt ngày đêm, không còn trạng thái `QuietHoursRest`. App không còn đọc "Tap Play"; server không còn gửi các trường `trigger_assistive_play`, `assistive_*`, `voice_control_sleep`.
- **Stop / Stop All dừng ngay và giữ trạng thái dừng (app 4.3, 12/2026).** Bấm Stop luôn gửi lệnh `stop` tới iPhone, kể cả khi máy không có worker đang chạy (ví dụ sau khi server khởi động lại). App 4.3 dừng Apple Music ngay khi nhận lệnh qua WebSocket, không chờ phím tắt. App báo được trạng thái nhạc (v4.2 trở lên) còn nhận thêm `pause`, để Shortcuts dừng cả Spotify, Amazon, YouTube Music nếu đang phát; khi app vừa tự dừng Apple Music thì `pause` này không bấm Play/Pause nữa (bấm sẽ làm nhạc phát lại). Máy đã Stop không bị *Tự động khởi chạy* bật lại khi kết nối lại hay khi server khởi động lại, cho tới khi bấm **Start Auto** / **Start All**. Máy đang offline lúc bấm Stop sẽ nhận lệnh dừng khi kết nối lại (`STOP_DELIVERED` trong Nhật ký). Stop All ghi một dòng `STOP_ALL` và báo số máy đã dừng, số máy đang offline. App 4.1 trở xuống chỉ dừng điều phối, nhạc trên iPhone vẫn phát tiếp.
- **Tự phát album Apple Music (app 4.3, 12/2026).** Mở link album chỉ hiện trang album chứ không phát. Sau khi phím tắt mở link, App MusicBridge bảo ứng dụng Music phát đúng album/playlist đó theo mã trong link (cần cho phép quyền Apple Music một lần). Nếu sau vài giây Music vẫn không phát, App gửi `AUTOPLAY_FAILED` kèm lý do vào Nhật ký. Các nền tảng khác dùng bước bấm Play ở mục dưới.
- **Album Amazon Music mở bằng app và tự phát (12/2026, cần cập nhật server và sửa phím tắt trên từng iPhone).** App Amazon Music (bản 26.43) mở được bằng link `https://music.amazon.<vùng>/...` nhưng bỏ qua địa chỉ đó: chỉ hiện trang chủ, không phát. Lệnh `play` sau đó lại rơi vào ứng dụng phát gần nhất, thường là Apple Music, nên trước đây Apple Music phát thay cho Amazon. Server giờ đổi link album/playlist Amazon (`music.amazon.<vùng>/...` và trình phát web `www.amazon.<vùng>/music/player/...`) sang link riêng của app, ví dụ `amznmp3://albums/B0FW5SLPC1?do=play`. Đã thử trên iPhone: link này mở đúng album và phát, cả khi app Amazon đang mở lẫn khi đã tắt hẳn. Vì link tự phát nên server không gửi `play` cho album Amazon nữa. Link trang sản phẩm `amazon.<vùng>/dp/...` giữ nguyên vì mã ASIN ở đó có thể không phải album trong Amazon Music; loại link này vẫn được bấm Play như trước. Trên **mỗi iPhone** cần: (1) trong phím tắt `MusicBridgeRunner`, sửa *Nếu* đầu tiên thành *Văn bản* **chứa (contains)** `://` (trước là *bắt đầu bằng* `http`, không bắt được `amznmp3://`), bấm **Xong** rồi chạy lại phím tắt; (2) lần đầu nhận album Amazon, bấm **Allow** ở câu hỏi "Allow MusicBridgeRunner to open Amazon Music?". Chưa bấm thì phím tắt đứng chờ và máy không phát gì. Chi tiết các dạng link đã thử, mã nguồn, giới hạn và cách kiểm tra lại khi Amazon đổi: [`docs/AMAZON_MUSIC.md`](docs/AMAZON_MUSIC.md).
- **Album/playlist Spotify tự phát (12/2026, chỉ cần cập nhật server).** Link album hay playlist Spotify (`open.spotify.com/album/...`, `spotify://album/...`) chỉ mở trang, không phát; `spotify://album/<id>/play` bị từ chối ("Couldn't Open Link"). Link **bài hát kèm album làm ngữ cảnh** thì phát, ví dụ `https://open.spotify.com/track/<bài đầu>?context=spotify%3Aalbum%3A<id album>` (playlist: `spotify%3Aplaylist%3A<id>`). Đã thử trên iPhone (Spotify 9.2, iOS 16): link này mở đúng album/playlist và phát từ bài đó, cả khi Spotify đang mở, đã tắt hẳn (phát sau khoảng 8 giây), đang phát album khác hay vừa chuyển từ Apple Music; gửi lại cùng link thì phát lại từ bài đầu; `next` sau đó chuyển bài trong album. Bài không thuộc album thì chỉ phát riêng bài đó, nên server cần mã bài đầu: server đọc trang nhúng công khai `https://open.spotify.com/embed/album/<id>` (hoặc `/embed/playlist/<id>`, trình phát mà các trang web nhúng), trang này liệt kê bài theo thứ tự và không cần đăng nhập. Không dùng SDK, Web API hay tài khoản developer của Spotify. Kết quả được nhớ 24 giờ với album và 1 giờ với playlist (bảng xếp hạng đổi hằng ngày). Vì link tự phát nên album Spotify không còn được gửi `play`. Spotify thỉnh thoảng bỏ qua link (khoảng 1 trong 9 lần mở khi thử): 12 giây sau khi gửi link mà iPhone vẫn báo nhạc dừng, server gửi lại cùng link một lần và ghi `SPOTIFY_START_RETRY`, không chờ 25 giây như khi mở lại album. Nếu không đọc được trang nhúng (Spotify lỗi, album bị gỡ), Nhật ký ghi `SPOTIFY_LINK_FAILED` và album mở bằng link gốc rồi được bấm Play như trước; lỗi được nhớ 5 phút. Link bài hát lẻ, nghệ sĩ hay link rút gọn `spotify.link/...` giữ nguyên. Phím tắt không cần sửa: link bắt đầu bằng `https://` và không hỏi Allow. Chưa thử với tài khoản Spotify Free (theo Spotify, Free giới hạn số lần bỏ bài mỗi giờ trên điện thoại). Chi tiết các dạng link đã thử, cấu trúc trang nhúng, mã nguồn và cách kiểm tra lại khi Spotify đổi: [`docs/SPOTIFY.md`](docs/SPOTIFY.md).
- **Playlist YouTube phát từ bài đầu (07/12/2026, chỉ cần cập nhật server, chưa thử trên iPhone).** Link trang playlist `https://music.youtube.com/playlist?list=<id>` chỉ mở trang playlist, không phát. Lệnh `play` gửi sau đó tiếp tục hàng phát cũ của app (album trước, thường giữa bài) thay vì playlist vừa mở. Server giờ đổi link trang playlist sang link trình phát `https://music.youtube.com/watch?list=<id>` (giữ nguyên host: `www.`/`m.youtube.com` cũng đổi như vậy và vẫn mở bằng app YouTube). Link không có `v=` thì YouTube bắt đầu từ bài đầu playlist; gửi lại cùng link (khi mở lại album) cũng phát lại từ bài đầu. Server vẫn gửi `play` sau đó phòng khi link chỉ nạp playlist mà chưa phát; app chỉ bấm Play/Pause khi chưa có nhạc phát, và lúc đó hàng phát đã là playlist ở bài 1. Link `watch?v=...` và `youtu.be/...` giữ nguyên vì đã chỉ rõ bài phát. Phím tắt không cần sửa. Chi tiết và cách thử trên iPhone: [`docs/YOUTUBE.md`](docs/YOUTUBE.md).
- **Tự tắt nhạc khi chuyển nền tảng, tự bấm Play cho Spotify/Amazon/YouTube (12/2026, cần app báo được trạng thái nhạc, v4.2 trở lên).** Mở link album không làm ứng dụng đang phát dừng lại. Khi album kế tiếp thuộc nền tảng khác album trước, server gửi `pause` (kèm nền tảng cũ) rồi mới mở album mới, Nhật ký ghi `PLATFORM_SWITCH`. App 4.3 còn tự dừng Apple Music và huỷ lượt tự phát Apple Music đang chờ khi phím tắt mở album nền tảng khác. Sau khi mở album YouTube Music (Amazon Music và Spotify tự phát từ link, xem trên; playlist YouTube mở bằng link `watch?list=`, ở bài đầu), server chờ vài giây rồi gửi `play`; app chỉ bấm Play/Pause khi chưa có nhạc phát. Lưu ý: Play/Pause tiếp tục hàng phát của chính ứng dụng đó, nên nó không thay được link tự phát. App không báo được trạng thái nhạc thì không nhận hai lệnh này, vì lệnh đảo mù có thể làm nhạc đang dừng phát lên.
- **Tự mở lại album khi nhạc dừng ngoài ý muốn (12/2026, cần app báo được trạng thái nhạc, v4.2 trở lên).** Lệnh `next` hay Play/Pause không mở lại được app nhạc đã bị tắt (vuốt tắt trong trình đa nhiệm, cuộc gọi, máy giải phóng bộ nhớ), chỉ mở link album mới làm được. Trong lúc nghe một album, nếu iPhone báo nhạc dừng liên tục quá 25 giây mà không phải bước tạm dừng của Auto, server mở lại chính album đó (Apple Music, Amazon Music và Spotify tự phát lại từ link; playlist YouTube mở lại từ bài đầu và được bấm Play nếu chưa phát) và ghi `MUSIC_REOPENED` vào Nhật ký. Mỗi album mở lại tối đa 2 lần; vẫn dừng thì ghi `MUSIC_STILL_STOPPED` và chờ album kế tiếp. Bấm **Pause** trên Dashboard (từng máy hoặc Pause tất cả) thì server không mở lại album đó cho tới khi bấm **Play** hoặc sang album kế tiếp. Lưu ý: việc mở lại vẫn cần phím tắt `MusicBridgeRunner` đang chạy; nếu chính phím tắt bị dừng thì server chờ nó chạy lại (`SHORTCUT_STALLED`).
- **ACK thật từ iPhone:** khi Shortcuts lấy lệnh từ `127.0.0.1:8080`, App gửi `ACK_*` qua WebSocket. Server chỉ bắt đầu đếm thời gian nghe sau khi có ACK. Nếu quá ~30s không có ACK, server ghi `NO_ACK` và sau 3 lần sẽ bỏ qua album đó.
- **Phát hiện Shortcuts dừng:** App gửi heartbeat mỗi khi Shortcuts poll. Nếu quá 45s không thấy poll, server tạm ngưng điều phối (`SHORTCUT_STALLED`), Dashboard hiện cảnh báo, và App tự mở lại phím tắt hoặc gửi thông báo cho bạn.
- **Ngẫu nhiên hoá:** số bài, nghe ngắn hay nghe trọn, khoảng nghỉ giữa album đều ngẫu nhiên theo quy tắc của từng album.
- **Local server iOS:** chỉ nghe trên `127.0.0.1`. Tự thử lại khi cổng `8080` bận, hiện lý do lỗi trên màn hình. Chỉ một runner Shortcuts được nhận lệnh tại một thời điểm.
- **Sửa lỗi server:** không còn crash khi iPhone kết nối lại đúng lúc đang gửi lệnh. Bấm *Start Auto* nhiều lần không còn tạo ra worker không dừng được.

### v4.3: Tự khởi chạy (tab *4. Tài khoản & Cài đặt*)
- **Tự khởi chạy khi iPhone kết nối:** bật công tắc *Tự động khởi chạy Auto*. Máy rớt mạng rồi kết nối lại thì tiếp tục phiên đang chạy.
- **Máy rớt mạng:** server giữ phiên của máy thêm **60 giây**. Kết nối lại trong 60 giây thì máy chạy tiếp, Dashboard vẫn hiện Worker đang chạy (trạng thái "Đã kết nối lại" cho tới bước kế tiếp). Quá 60 giây thì server dừng điều phối máy đó và ghi `WORKER_STOPPED_OFFLINE` vào Nhật ký; khi máy kết nối lại, dòng máy hiện "Idle". Nếu đang tắt *Tự động khởi chạy Auto* thì phải bấm Start lại, nên với máy hay rớt mạng hãy bật công tắc này.

App iOS v3 vẫn kết nối được với server v4 nhưng chạy theo kiểu cũ (chỉ đếm giờ, không có ACK). Hướng dẫn dựng lại phím tắt: `shortcuts/SHORTCUT_SETUP_GUIDE.md`.

### v4.4: Sửa quy tắc phát, số bài theo %, biết iPhone đang phát hay dừng

**Sửa quy tắc phát của album đã thêm** (tab *2. Danh mục Album* → bảng *Hàng Đợi Album* → nút **Sửa**):
- Sửa được mọi thông số: nghe ngắn, số bài, tổng số bài của album, nghỉ chuyển album, nghe trọn (xác suất và thời gian), tạm dừng giữa bài (xác suất và thời gian).
- Tích *Áp dụng quy tắc này cho tất cả album* để ghi cùng quy tắc cho cả danh sách; tổng số bài vẫn giữ riêng từng album.
- Máy đang phát album đó dùng quy tắc mới từ lần mở album kế tiếp.
- API: `PUT /api/v1/admin/catalog/{id}` với `{"rule": {...}, "total_tracks": 12, "apply_all": false}`.

**Số bài mỗi album theo %** (ở Preset và ở nút Sửa, chọn đơn vị `bài` hoặc `%`):
- `100`–`100` % là phát hết album. `50`–`80` % là phát ngẫu nhiên 50–80% số bài, làm tròn, ít nhất 1 bài. Nhập số bài như cũ thì vẫn chạy như cũ.
- Cần biết **tổng số bài** của album. Album **Apple Music** được server tự lấy từ Apple (API tra cứu công khai `itunes.apple.com/lookup`): lúc khởi động, sau mỗi lần nhập danh sách và sau mỗi lần Sửa. Kết quả ghi `TRACK_TOTALS` vào Nhật ký, lỗi ghi `TRACK_TOTALS_FAILED`. Link playlist hoặc album không bán ở quốc gia trong link thì Apple không trả về.
- Album Spotify, Amazon, YouTube: nhập tổng số bài ở nút Sửa. Khi chưa biết tổng, album phát theo khoảng số bài dự phòng (mặc định 4–6) và bảng album hiện cảnh báo màu vàng.
- Khi đã biết tổng số bài, kiểu nhập số bài cũng không phát quá số bài thật của album (album 5 bài với quy tắc 4–6 bài sẽ phát 4–5 bài).
- Nhập lại một album đã có (cùng link) thì giữ tổng số bài đã biết.

**Biết iPhone đang phát hay dừng** (cần app iOS **v4.2** trở lên):
- App đọc trạng thái âm thanh của máy mỗi giây và báo về server khi đổi. Ứng dụng nhạc nào đang phát (Apple Music, Spotify, Amazon, YouTube Music) cũng nhận được. Ứng dụng nhạc đã dừng hoặc hết album đều tính là "đang dừng".
- Dashboard, cột *Trạng thái*: `▶ Đang phát nhạc` hoặc `⏸ Nhạc đang dừng`. Cột *Lệnh tức thời* chỉ hiện nút đúng với trạng thái: đang phát thì có **⏸ Pause**, đang dừng thì có **▶ Play**.
- Server có hai lệnh mới `play` và `pause` thay cho `play_pause` mù. App chỉ bấm Play/Pause trong Shortcuts khi cần (đang dừng mà nhận `pause` thì không làm gì), nên bấm nhầm hay lệnh bị trễ không còn làm đảo ngược trạng thái. Lượt tạm dừng giữa bài của Auto cũng dùng `pause` rồi `play`.
- **Stop** (và Stop All, Xoá thiết bị) giờ vừa dừng Auto vừa tạm dừng nhạc nếu đang phát, và máy giữ trạng thái dừng tới khi bấm Start (xem mục Stop ở trên). Khởi động lại Auto (bấm Start khi đang chạy) không dừng nhạc.
- Nút **⏸ Pause tất cả / ▶ Play tất cả** chỉ gửi tới máy báo được trạng thái.
- **Không cần sửa phím tắt** `MusicBridgeRunner`: app vẫn chỉ đưa cho Shortcuts chữ `play_pause` như cũ.
- App iOS cũ (v4.1 trở xuống) vẫn chạy: server đổi `play`/`pause` thành `play_pause` cho các máy này, Dashboard hiện *"không rõ đang phát hay dừng"* và giữ nút Play/Pause cũ. Stop không gửi lệnh tạm dừng tới app cũ, vì lệnh đảo có thể làm nhạc đang dừng phát lên.

### Bật/Tắt phát nhạc thay cho các nút Start, Stop, Play/Pause, Next

Bảng *Danh sách Thiết bị iOS Kết nối* chỉ còn **một công tắc Bật/Tắt** mỗi máy (cột *Phát nhạc*) và nút Xóa. Thao tác hàng loạt chỉ còn **▶ Bật phát hàng loạt** và **■ Dừng hàng loạt**, cả hai đều hỏi xác nhận. Các nút Start Auto, Stop, Play/Pause, Next, Start All Online, Pause/Play tất cả và Batch Next đã bỏ.

**Bật** để máy tự phát và không phải đụng tay nữa:
- Máy online phát ngay. Máy đang phát thì giữ nguyên album.
- Máy offline vẫn bật được: nó tự phát khi kết nối (`RESUMED_ON_CONNECT` trong Nhật ký). Dòng thiết bị hiện *"Đang bật: sẽ tự phát khi iPhone kết nối"*.
- Trạng thái Bật được lưu lại. Máy rớt mạng lâu, kết nối lại, hay server khởi động lại đều tự phát tiếp.
- Danh sách album trống: máy chờ ở trạng thái *"Chờ danh sách album"* và phát ngay khi có album.
- **Tự thử lại cho tới khi phát được nhạc** (app iOS v4.2 trở lên, loại báo được trạng thái nhạc):
  - Nhạc dừng ngoài ý muốn hơn 25 giây thì server mở lại album.
  - Sau 2 lần mở lại mà vẫn dừng, server ghi `MUSIC_STILL_STOPPED` và chuyển sang album kế tiếp để thử tiếp. Trước đây máy bỏ cuộc và đếm bài trong im lặng tới hết album.
  - Nếu nhiều album liên tiếp đều không phát được, mỗi album sau chờ lâu hơn trước khi thử: 30 giây, 1 phút, 2 phút, 4 phút, tối đa 5 phút. Dòng tiến trình hiện *"Nhạc chưa phát được: thử album kế tiếp sau …"*. Khi một album phát hết bình thường, thời gian chờ trở về 0.
  - Lệnh không tới được iPhone (không ACK) vẫn thử lại như cũ. Phím tắt ngừng chạy thì app iOS tự mở lại phím tắt, hoặc gửi thông báo.

**Tắt** thì dừng điều phối và dừng nhạc ngay. Máy offline sẽ dừng nhạc khi kết nối lại. Máy giữ trạng thái tắt, kể cả khi kết nối lại hay server khởi động lại, cho tới khi được bật lại.

iPhone mới kết nối lần đầu (chưa từng bật hay tắt trên dashboard) tự bật phát (xem mục *Cài đặt luôn bật* bên dưới).

API (cho script ngoài):
- `POST /api/v1/admin/devices/{id}/start` là Bật. Máy offline cũng trả 200, kèm `"waiting": true`.
- `POST /api/v1/admin/devices/{id}/stop` là Tắt.
- `POST /api/v1/admin/devices/batch-action` với `{"action": "enable_all"}` hoặc `{"action": "stop_all"}`.
- Các lệnh cũ (`start_all`, `play`, `pause`, `next` và `POST /api/v1/admin/devices/{id}/command`) vẫn còn trong API nhưng không còn nút trên dashboard.

### Cài đặt luôn bật, gỡ Đồng bộ URL, ẩn token

Tab *4. Tài khoản & Cài đặt* không còn hai ô bật/tắt sau. Cả hai **luôn bật**, kể cả với `state.json` cũ đã lưu ở trạng thái tắt:
- **Phát ngẫu nhiên thứ tự album/nền tảng trên từng máy:** mỗi iPhone chọn ngẫu nhiên album xuất phát và album kế tiếp (không lặp lại album vừa nghe), ưu tiên album chưa có máy nào khác đang phát.
- **Tự động bật phát cho iPhone mới kết nối:** máy chưa từng bật hay tắt trên dashboard tự phát khi kết nối, nếu danh sách album không trống. Máy đã tắt thì giữ trạng thái tắt cho tới khi bật lại.

API `PUT /api/v1/admin/settings` bỏ qua `random_album_order` và `auto_start_devices`.

Đã gỡ thẻ **Đồng Bộ Từ URL Online** ở tab *2. Danh mục Album*, cùng API `POST /api/v1/admin/catalog/sync-url`: server không còn tự tải danh sách từ một đường dẫn ngoài. Thêm album bằng ô *Nhập Danh Sách Thủ Công*, hoặc API `POST /api/v1/admin/catalog/import` cho TXT/XML/JSON.

Ô **Token kết nối cho App Swift trên iPhone** (kèm nút Copy) đã ẩn khỏi Dashboard, vì token đã cài sẵn trong app. API settings cũng không trả token về trình duyệt nữa.

### Đặt tên hiển thị cho iPhone

Từ iOS 16 tên máy thường chỉ là "iPhone", nên nhiều máy trùng tên. Bảng *Danh sách Thiết bị iOS Kết nối* có nút ✏️ cạnh tên để đặt tên riêng, ví dụ `Máy 01 - Kệ A`:
- Dòng đầu là tên hiển thị. Dòng *📱 Tên iPhone* bên dưới luôn là tên gốc của máy, do app báo lên mỗi lần kết nối. Đổi tên trong Cài đặt iPhone thì dòng này đổi theo, còn tên hiển thị giữ nguyên.
- Để trống, hoặc bấm **Dùng tên iPhone**, để quay về tên gốc. Tối đa 60 ký tự.
- Tên chỉ đổi trên server, không đổi gì trên iPhone và không cần cập nhật app.
- Bảng thiết bị xếp theo tên hiển thị, so số theo giá trị (`Máy 2` đứng trước `Máy 10`). Nhật ký hiện tên máy kèm ID, ô lọc tìm được theo tên, file CSV có thêm cột `DeviceName` ở cuối.
- Tin cảnh báo Telegram gọi máy bằng tên hiển thị ngay đầu tin, ví dụ `⚠️ Máy 01 mất kết nối với server…`; tên iPhone gốc và ID ở cuối tin (xem mục 6).
- Xoá thiết bị khỏi danh sách thì tên hiển thị cũng mất.
- API: `PUT /api/v1/admin/devices/{id}` với `{"display_name": "Máy 01"}` (chuỗi rỗng để bỏ tên).

### Bật/tắt nền tảng cho từng iPhone

Bảng *Danh sách Thiết bị iOS Kết nối* có cột **Nền tảng** với bốn công tắc cho mỗi máy: Apple Music, Spotify, Amazon Music, YouTube Music. Máy chỉ cài Apple Music và Amazon Music thì tắt Spotify và YouTube Music:
- **Máy đó không mở album nào của nền tảng đã tắt.** Server chọn album kế tiếp (ngẫu nhiên hay theo thứ tự) chỉ trong các nền tảng đang bật. Bước bỏ qua album sau 3 lần lỗi cũng vậy.
- **Tắt đúng nền tảng đang phát:** album đó dừng ngay (server kiểm tra mỗi 5 giây). Server gửi `pause` cho app nhạc đó, rồi mở album của nền tảng khác. Nhật ký ghi `PLATFORM_OFF`. App iOS không báo được trạng thái nhạc (trước v4.2) thì không nhận `pause`, như khi chuyển nền tảng.
- **Phải bật ít nhất một nền tảng** cho mỗi máy. Danh mục không có album nào của các nền tảng đang bật thì máy chờ, dòng máy hiện *"Chờ album thuộc nền tảng đang bật cho máy này"* và Nhật ký ghi `NO_ALBUM_FOR_PLATFORMS` một lần. Thêm album hoặc bật thêm nền tảng thì máy phát tiếp.
- Máy mới kết nối, và máy có từ trước bản này, bật sẵn cả bốn nền tảng. Cài đặt giữ nguyên khi máy kết nối lại hay server khởi động lại; xoá thiết bị thì mất.
- Mỗi lần đổi, Nhật ký ghi `PLATFORMS_CHANGED` với danh sách nền tảng đang bật và đã tắt.
- Chỉ đổi trên server: không cần cập nhật app hay phím tắt.
- API: `PUT /api/v1/admin/devices/{id}` với `{"platforms": {"spotify": false, "youtube": false}}`; `true` để bật lại. Nền tảng không ghi trong yêu cầu giữ nguyên. Mã nền tảng: `apple_music`, `spotify`, `amazon_music`, `youtube`. Danh sách thiết bị trả thêm `disabled_platforms` (không có trường này nghĩa là bật cả bốn).

### Nền tảng lỗi: iPhone cần kiểm tra tài khoản

Một nền tảng có thể hỏng trên riêng một máy: tài khoản bị đăng xuất hoặc hết gói, mạng không tới được nền tảng, app nhạc kẹt hoặc chưa cài. Trước đây server cứ mở album của nền tảng đó, mỗi album mất khoảng 100 giây mở đi mở lại rồi mới bỏ. Giờ server tự nhận ra và **ngừng mở album của nền tảng đó trên máy đó**, rồi chờ bạn sửa máy và bấm **Đã sửa tài khoản**. Máy phát các nền tảng khác trong lúc chờ. Chỉ đổi trên server, chạy với app 4.5 hiện tại.

**Khi nào tạm ngưng:**
- **2 album khác nhau liên tiếp** của cùng nền tảng, trên cùng máy, mở mà không phát. Album của nền tảng khác xen giữa không làm mất số đếm. "Không phát" là một trong hai trường hợp:
  - Đã mở lại 2 lần mà iPhone vẫn báo nhạc dừng (Nhật ký `MUSIC_STILL_STOPPED`).
  - Hết giờ nghe album mà nhạc **chưa phát lần nào** (Nhật ký `ALBUM_NOT_PLAYED`). Album ngắn (1–2 bài, nghe khoảng 20 giây mỗi bài) hết giờ trước khi kịp mở lại đủ 2 lần. Trước ngày 06/12/2026 album như vậy bị ghi là hoàn thành (`ALBUM_COMPLETED … 0 bài nghe trọn`), nên Amazon Music bị đăng xuất trên "Iphone số 2" không bao giờ bị tạm ngưng. Chỉ tính khi album đã mở được ít nhất 25 giây, iPhone đang báo nhạc dừng, và không ai bấm dừng trên dashboard.
- Một album của nền tảng đó phát được thì số đếm về 0.
- **Cùng một album không phát lần nữa thì không tính thêm**, vì có thể chính album đó hỏng (không có ở quốc gia của tài khoản, đã bị gỡ), chứ không phải nền tảng. Nhật ký ghi `ALBUM_SILENT_AGAIN` để bạn kiểm tra hoặc xóa album đó ở Danh mục Album. Ví dụ thật ngày 06/12/2026: trên một iPhone 8 Plus, album Apple Music *Midnight Memories* (link store Mỹ) không phát được (`MPMusicPlayerControllerErrorDomain error 6`), trong khi album Apple khác vẫn phát. Trước khi có luật này, album đó được chọn 2 lần liền và làm Apple Music bị tạm ngưng nhầm.
- **Ngoại lệ: nền tảng chỉ có 1 album trong danh sách.** Album đó không phát lần nào cũng được tính, vì không có album khác để biết lỗi nằm ở album hay ở tài khoản. 2 lần liền không phát thì nền tảng bị tạm ngưng. Trước ngày 06/12/2026 nền tảng như vậy không bao giờ bị tạm ngưng (danh sách production chỉ có 1 album Amazon, *Player*).
- Lỗi của phím tắt, không phải của nền tảng, **không tính**: `NO_ACK`, `SEND_FAILED`, phím tắt treo.
- Chỉ máy báo được trạng thái nhạc (app 4.2 trở lên) mới được theo dõi.

**Không tự thử lại; bấm Đã sửa tài khoản:**
- Bị ngừng thì nền tảng đó **không quay lại vòng phát của máy đó** cho tới khi bạn bấm **Đã sửa tài khoản**. Server không tự thử lại theo giờ nữa (trước 06/12/2026: 30 phút, gấp đôi tới 6 giờ; Amazon bị đăng xuất vì vậy cứ vài giờ lại được mở). Lỗi mạng thoáng qua cũng phải bấm tay.
- Sửa máy (thường là đăng nhập lại app nhạc) rồi bấm **Đã sửa tài khoản**: album kế tiếp của nền tảng đó là lượt thử. Phát được thì hết lỗi. Không phát thì nền tảng bị ngừng lại (lần 2, 3…), Telegram báo lại, và chờ bạn bấm lần nữa. Nếu lượt thử mở trúng chính album đã không phát lần trước thì lượt đó không tính; album khác kế tiếp mới là lượt thử. Nền tảng chỉ có 1 album thì album đó luôn là lượt thử.
- Lỗi được lưu vào `state.json`, nên server khởi động lại vẫn nhớ. Lỗi lưu từ bản cũ (còn giờ tự thử lại) vẫn tự thử lại đúng một lần theo giờ cũ; không phát thì từ đó chờ nút như trên.
- Lỗi là một lớp riêng, **không đụng tới công tắc** ở cột Nền tảng. Hết lỗi thì máy tự phát lại nền tảng đó, không cần bật lại.
- Mọi nền tảng có album của máy đều đang bị ngừng thì máy chờ. Dòng máy hiện *"Mọi nền tảng đang lỗi: chờ sửa tài khoản (bấm Đã sửa tài khoản)"* (hoặc *"chờ cài app nhạc trên iPhone"*) và Nhật ký ghi `PLATFORMS_ALL_BLOCKED` một lần.

**Trên dashboard** (tab *1. Thiết bị & Điều phối*):
- Card **iPhone cần kiểm tra tài khoản** luôn nằm trên bảng thiết bị. Không có lỗi thì tiêu đề ghi *"✅ … (0)"*; có lỗi thì *"⚠️ iPhone cần kiểm tra tài khoản (N)"*, N là số máy.
- Mỗi máy có lỗi là một dòng, mỗi nền tảng một ô. Ô ghi công tắc **Bật/Tắt** của nền tảng (giống cột Nền tảng ở bảng thiết bị) cạnh tình trạng:
  - *Không lỗi*, hoặc *Không mở album (đã tắt)*.
  - **⚠️ Lỗi tài khoản**: lỗi từ lúc nào, lần thứ mấy; rê chuột để xem lý do. Có nút **✓ Đã sửa tài khoản** và, nếu công tắc đang bật, **Tắt hẳn** (tắt công tắc của nền tảng cho máy đó, có hỏi xác nhận).
  - **⏳ Đang thử lại**: đã bấm Đã sửa tài khoản, chờ album kế tiếp của nền tảng.
  - **⚠️ Chưa cài app** (app 4.6): tự gỡ khi iPhone báo đã cài.
  - Công tắc đang tắt mà vẫn còn lỗi thì ô nhắc bật lại ở cột Nền tảng; bấm Đã sửa tài khoản chỉ gỡ lỗi, không bật công tắc.
- Ở cột Nền tảng của dòng máy, nền tảng đang lỗi có thêm *⚠️ lỗi tài khoản* (hoặc *⚠️ chưa cài app*). Rê chuột vào để xem lý do.

**Lý do hiện ra:** *"2 album khác nhau liền mở mà không phát (có thể tài khoản Spotify bị đăng xuất hoặc hết gói, lỗi mạng, hoặc app không mở được)"*. Nền tảng chỉ có 1 album thì ghi *"album 'Player', album Amazon Music duy nhất trong danh sách, 2 lần liền mở mà không phát (…)"*. Nếu trong 10 phút trước đó iPhone có báo lỗi của nền tảng (hiện chỉ có `AUTOPLAY_FAILED` của Apple Music), câu báo đó được ghi thêm sau *"iPhone báo:"*.

**Giới hạn:** iOS không cho app đọc trạng thái bên trong Spotify, Amazon Music hay YouTube Music. Vì vậy server chỉ biết "đã mở mà không phát", và không phân biệt được tài khoản bị đăng xuất với app bị kẹt. Lý do chắc chắn duy nhất hiện có là **chưa cài app** (app 4.6, mục dưới). Apple Music hết gói hoặc chưa đăng nhập Apple ID, và không tới được máy chủ nền tảng, chưa làm.

#### Chưa cài app nhạc: không mở link (app 4.6)

iPhone chưa cài Spotify hoặc Amazon Music vẫn mở được link album, nhưng iOS mở nó trong **Safari** và không phát gì. Trước đây server phải mất 2 album (vài phút) mới tạm ngưng, rồi cứ 30 phút lại mở Safari một lần để thử lại.

App 4.6 tự kiểm tra máy có app nhạc nào:
- Kiểm tra lúc kết nối, mỗi 10 phút, và mỗi lần mở MusicBridgeApp lên màn hình. Sau mỗi lần kết nối lại, app gửi lại trạng thái của mọi app đã kiểm tra.
- **Chưa cài app**: server tạm ngưng nền tảng đó trên máy đó **ngay**, không cần chờ album nào hỏng, và **không tự thử lại**. Máy phát các nền tảng khác.
- **Đã cài app**: cài app rồi mở MusicBridgeApp (hoặc chờ tối đa 10 phút), server tự gỡ và máy mở lại album của nền tảng đó. Cài lại xong nhớ đăng nhập app nhạc.
- Nếu link của app chưa cài vẫn tới máy (app vừa bị gỡ, server chưa kịp biết), app **không đưa cho phím tắt mở**. Nó báo server là thiếu app, rồi gửi ACK `SKIP_OPEN_URL`: server chuyển ngay sang album của nền tảng khác, không chờ `NO_ACK` và không bấm Play.
- Nút **Đã sửa tài khoản** không gỡ được loại tạm ngưng này (trả 409), vì mở link lại vẫn ra Safari. Công tắc ở cột Nền tảng vẫn giữ nguyên.
- Dashboard ghi *"⚠️ chưa cài app"* ở cột Nền tảng, và *"Tự gỡ khi iPhone báo đã cài app"* ở card iPhone cần kiểm tra tài khoản. Nếu mọi nền tảng có album của máy đều thiếu app, dòng máy ghi *"Mọi nền tảng đang lỗi: chờ cài app nhạc trên iPhone"*.
- Chỉ kiểm tra **Spotify** (scheme `spotify`) và **Amazon Music** (scheme `amznmp3`). Apple Music có sẵn trên iPhone, và album của nó do app tự phát chứ không qua link. YouTube Music chưa kiểm tra vì scheme của nó chưa được thử trên máy thật.
- Máy chạy app cũ hơn 4.6 không gửi gì, và vẫn theo luật 2 album ở trên.

Giao thức: app thêm `platform_status` vào `caps`, và gửi `{"type":"platform_status","platform":"spotify","state":"error","reason":"not_installed","message":"…"}` khi thiếu app, `{"type":"platform_status","platform":"spotify","state":"ok"}` khi có. Server cũ không biết loại tin này và bỏ qua.

**Nhật ký:**
- `PLATFORM_BLOCKED` (WARN): ngừng mở album của nền tảng trên máy, ghi lần thứ mấy và lý do, nhắc kiểm tra tài khoản rồi bấm Đã sửa tài khoản. Với app 4.6: iPhone báo chưa cài app.
- `PLATFORM_RECOVERED` (OK): nền tảng phát lại được, hoặc iPhone báo đã cài app; bỏ khỏi danh sách.
- `PLATFORM_OFF` (OK): bỏ album đang mở vì nền tảng vừa bị tắt, bị tạm ngưng, hoặc iPhone báo chưa cài app.
- `PLATFORM_RETRY_MANUAL`: có người bấm Đã sửa tài khoản.
- `PLATFORMS_ALL_BLOCKED` (WARN): máy không còn nền tảng nào để phát.
- `ALBUM_NOT_PLAYED` (WARN): hết giờ nghe album mà nhạc chưa phát lần nào. Tính là album không phát, như `MUSIC_STILL_STOPPED`.
- `ALBUM_SILENT_AGAIN` (WARN): album đã không phát lần trước lại không phát. Không tính thêm lỗi cho nền tảng; nên kiểm tra album đó. Không ghi cho album duy nhất của nền tảng (album đó luôn được tính).

**Telegram** (nếu đã bật cảnh báo ở mục 6): một tin khi nền tảng bị ngừng, một tin nữa nếu sau khi bấm Đã sửa tài khoản album thử vẫn không phát, và một tin khi nó phát lại được nếu bật *Báo thêm khi máy kết nối lại, hoặc nền tảng phát lại được*. Tạm ngưng vì chưa cài app (app 4.6) thì tin ghi *"tới khi iPhone báo đã cài app"* và nhắc cài app rồi mở MusicBridgeApp, không nhắc Đã sửa tài khoản; cài xong thì tin báo *"đã cài app …, máy mở lại album của nó"*. Ví dụ:
```
⚠️ Máy 01: tạm ngưng Spotify, chờ bấm Đã sửa tài khoản.
Lý do: 2 album khác nhau liền mở mà không phát (có thể tài khoản Spotify bị đăng xuất hoặc hết gói, lỗi mạng, hoặc app không mở được).
Có thể tài khoản đã bị thoát. Máy vẫn phát các nền tảng khác; server không tự thử lại. Đăng nhập lại app nhạc trên iPhone (hoặc kiểm tra mạng, mở app nhạc), rồi bấm "Đã sửa tài khoản" ở mục iPhone cần kiểm tra tài khoản trên dashboard.
(iPhone "iPhone", ID 3F2A9C1B)
```

**API:**
- `POST /api/v1/admin/devices/{id}/platforms/{platform}/retry`: Đã sửa tài khoản. Trả thiết bị. Trả 400 khi mã nền tảng sai, 404 khi không có máy hoặc nền tảng không bị tạm ngưng, 409 khi nền tảng đang chờ cài app.
- Danh sách thiết bị trả thêm `platform_issues`, mỗi phần tử gồm `platform`, `reason` (`silent`: mở không phát, dashboard gọi là lỗi tài khoản; hoặc `not_installed` khi iPhone báo chưa cài app), `message`, `fails` (số album khác nhau liền không phát đang đếm), `last_album` (mã trong danh mục của album không phát gần nhất; trống khi đó là album duy nhất của nền tảng), `level` (số lần tạm ngưng liên tiếp; 0 là mới đếm, chưa tạm ngưng), `since`, `blocked_until` (năm 9999 khi đang chờ bấm Đã sửa tài khoản hoặc chờ cài app; bằng lúc bấm nút khi đang thử lại).

### Nhóm album và chia % theo nền tảng

Album được xếp vào **nhóm**. Mỗi nhóm chứa link album của nhiều nền tảng và có công tắc **Bật/Tắt**. **Mọi nhóm đang bật cùng phát**: số iPhone đang phát được chia cho các nhóm theo **số album** của nhóm, rồi trong mỗi nhóm chia theo **% nền tảng** của nhóm. Chỉ đổi trên server: không cần cập nhật app hay phím tắt, iPhone vẫn nhận `open_url` như trước.

**Ví dụ:** 15 máy, nhóm A có 10 album (đặt Apple Music 60%, Spotify 40%), nhóm B có 5 album Spotify (không đặt %). A nhận 10 máy: 6 Apple Music, 4 Spotify. B nhận 5 máy Spotify.

**Nhóm album** (tab *2. Danh mục Album*, bảng *Nhóm album*):
- Mỗi nhóm một dòng: công tắc **Bật/Tắt**, số album (theo nền tảng), **% máy** (phần máy nhóm nhận theo số album, chỉ tính các nhóm đang bật), % nền tảng, và nút **Xem album**, **Đổi tên**, **Xoá**.
- **+ Nhóm mới**: nhóm mới **đang bật sẵn**. Nhóm chưa có album không nhận máy nào, nên bật sẵn không ảnh hưởng gì cho tới khi nhập album vào.
- **Xem album** chọn nhóm để làm việc và cuộn xuống danh sách album của nhóm (card nháy viền): card *Chia % nền tảng*, ô *Nhập Danh Sách Thủ Công* và bảng album bên dưới bảng nhóm làm việc trên nhóm đang xem (nhãn *đang xem* ở dòng nhóm). Trình duyệt nhớ nhóm đang xem.
- **Tắt** một nhóm: máy đang phát album của nhóm **dừng ngay** (trong vòng khoảng 5 giây), được gửi `pause` (app 4.2 trở lên), rồi mở album của nhóm đang bật khác. Nhật ký ghi `GROUP_OFF` cho từng máy. **Bật** một nhóm: máy chuyển dần sang nhóm này, mỗi máy tính từ album kế tiếp của nó. Nhật ký ghi `GROUP_ON` / `GROUP_OFF` khi bật/tắt.
- Tắt hết nhóm thì mọi máy dừng nhạc và chờ, dòng máy hiện *"Chờ bật nhóm album (mọi nhóm đang tắt)"*.
- **Xoá nhóm** xoá cả album của nhóm (có hỏi xác nhận), kể cả nhóm đang bật; máy đang phát album của nhóm chuyển sang nhóm khác. Nhật ký ghi `GROUP_DELETED`.
- Cùng một link được nằm ở nhiều nhóm. Trong một nhóm, link đã có thì không thêm lần nữa. Ô *Áp dụng quy tắc này cho tất cả album* ở nút **Sửa** chỉ áp cho album **trong cùng nhóm**.

**Chia máy:**
- **Giữa các nhóm:** theo số album của nhóm. Nhóm 10 album nhận gấp đôi nhóm 5 album.
- **Trong một nhóm:** theo % nền tảng của nhóm (card *Chia % nền tảng trong nhóm*, tổng phải bằng 100, nút **Chia đều phần còn lại** chia phần thiếu cho các ô trống). Nhóm không đặt % (để trống hết) thì chia theo số album từng nền tảng của nhóm.
- Máy đang phát là máy đang bật và phát được ít nhất một nền tảng có album trong các nhóm đang bật. Máy bật/tắt, online/offline thì số máy mỗi nhóm và mỗi nền tảng tự tính lại.
- **Làm tròn:** phần nguyên chia cố định; số máy lẻ còn lại được rút thăm theo phần lẻ mỗi khi một máy chọn album kế tiếp. Vì vậy chỗ nhỏ hơn 1 máy (ít máy, % nhỏ, nhóm ít album) vẫn được phát, tính **trung bình theo thời gian** đúng tỉ lệ. Ví dụ 3 máy với 60/30/10: trung bình 1,8 / 0,9 / 0,3 máy. Card Phân bổ hiện mục tiêu làm tròn cố định (3 máy là 2/1/0).
- **Xoay vòng:** hết mỗi album, máy có thể sang nhóm khác hoặc nền tảng khác; máy khác hết album sau đó bù vào chỗ vừa trống. Số máy mỗi chỗ lệch khoảng 1 máy trong lúc đổi. Máy chỉ rời một nền tảng khi có máy khác phát được nền tảng đó để bù, nên nền tảng ít máy phát được (ví dụ chỉ 1 máy còn tài khoản Apple) không bị bỏ trống, và máy phát được nền tảng hiếm được xếp vào đó trước. Máy chọn nhóm và nền tảng trước, rồi chọn ngẫu nhiên một album của chỗ đó (tránh album vừa nghe, ưu tiên album chưa máy nào phát). Chỗ chỉ có 1 album mà máy vừa nghe xong thì máy sang chỗ khác.
- Máy áp dụng % mới, nhóm mới bật, và cân đối lại khi số máy đổi, từ **album kế tiếp**. Album dài thì cân đối chậm hơn. Album đang phát chỉ bị cắt ngang khi nhóm của nó bị tắt, hoặc nền tảng của nó bị tắt hay bị tạm ngưng vì lỗi trên máy đó.
- Nhật ký ghi `SHARES_CHANGED` mỗi lần đổi % nền tảng của một nhóm.

**Khi thiếu máy** (một cài đặt chung cho mọi nhóm, ngay dưới bảng nhóm). Máy không phát được một nền tảng khi nền tảng đó bị tắt cho máy (cột *Nền tảng*), bị tạm ngưng vì lỗi tài khoản, hoặc iPhone báo chưa cài app. Ở ví dụ trên, nếu chỉ 4 máy còn phát được Apple Music:
- **Chia sang chỗ khác** (mặc định): A-Apple Music 4 máy; 2 máy dư chia theo tỉ lệ cho các chỗ còn chỗ: A-Spotify 5, B-Spotify 6. Máy nào cũng phát. Hết chỗ có % thì máy phát nền tảng 0% có album.
- **Giữ đúng %, máy dư chờ**: A-Apple Music 4, A-Spotify 4, B-Spotify 5, còn 2 máy **chờ**. Dòng máy hiện *"Chờ suất phát (giữ đúng %, máy dư chờ)"*, Nhật ký ghi `SHARE_WAIT` một lần mỗi đợt chờ. Máy thử lại mỗi 10 giây và phát khi có chỗ (sửa xong tài khoản, có máy tắt, bật thêm nhóm, đổi %).
- Nhật ký ghi `SHORTAGE_MODE_CHANGED` khi đổi.
- Server biết máy bị thoát tài khoản sau khoảng 2 album không phát (luật ở mục trên), chưa cài app thì biết ngay.

**Card *Phân bổ máy theo nhóm và nền tảng*** (tab *1. Thiết bị & Điều phối*, tự làm mới mỗi 5 giây): mỗi nhóm đang bật một dòng đậm (% máy, số album, mục tiêu, đang phát), các nền tảng của nhóm bên dưới (%, mục tiêu, đang phát). Cuối bảng là tổng theo nền tảng: số máy phát được và lý do thiếu (lỗi tài khoản, chưa cài app, đã tắt nền tảng). Số *Đang phát* tô vàng khi lệch mục tiêu hơn 1 máy (đang cân đối). Máy có phím tắt đang dừng (`SHORTCUT_STALLED`) vẫn giữ chỗ của album nó đang mở cho tới khi chạy lại.

**Nâng cấp:**
- Từ bản chưa có nhóm: mọi album vào *"Nhóm mặc định"*, đang bật, chưa đặt %.
- Từ bản một nhóm đang phát (12/2026): nhóm đang phát được bật, các nhóm khác tắt; chế độ *Khi thiếu máy* của nhóm đó thành cài đặt chung.
- Quay về server cũ vẫn chạy (server cũ bỏ qua các trường mới).

**API:**
- `GET /api/v1/admin/groups`: mỗi nhóm gồm `id`, `name`, `enabled`, `shares` (vd `{"apple_music": 60, "spotify": 40}`, không có nghĩa là chia theo số album), `album_count`, `platform_counts`, `phone_share` (% máy theo số album, 0 khi tắt).
- `POST /api/v1/admin/groups` với `{"name": "Kệ A"}` (nhóm mới đang bật).
- `PUT /api/v1/admin/groups/{id}` với `{"name": "...", "shares": {...}, "enabled": true}`; trường bỏ trống giữ nguyên. Tổng % khác 100 (và khác 0) trả 400, không đổi gì.
- `DELETE /api/v1/admin/groups/{id}`: trả `{"deleted": id, "albums_removed": n}`, 404 khi không có nhóm.
- `PUT /api/v1/admin/settings` với `{"shortage_mode": "share"}` hoặc `"wait"` (giá trị khác trả 400). `GET` settings trả thêm `shortage_mode`.
- `GET /api/v1/admin/allocation`: `shortage_mode`, `phones`, `waiting`, `groups[]` (mỗi nhóm `group_id`, `name`, `albums`, `shares_on`, `phone_share`, `target`, `playing`, `platforms[]` gồm `platform`, `share`, `albums`, `target`, `playing`) và `platforms[]` tổng (`platform`, `target`, `playing`, `able`, `off`, `not_installed`, `account_issue`).
- Album trong `GET /api/v1/admin/catalog` có `group_id`. Kết quả `POST /api/v1/admin/catalog/import` có `group_id` và `group_total` (số album của nhóm đó); `total` là số album của mọi nhóm. Bỏ `group_id` thì nhập vào nhóm đang bật đầu tiên.
- Đã bỏ `POST /api/v1/admin/groups/{id}/activate` của bản một nhóm đang phát.

### App iOS 4.4: kết nối lại ngay khi có mạng

Trước đây app thử kết nối lại sau 2, 4, 8, 16 rồi cứ **30 giây** một lần. Máy mất mạng lâu hơn nửa phút thì khi có mạng lại, server phải chờ thêm tới 30 giây mới thấy máy online.

App 4.4 theo dõi Wi-Fi/4G của máy, không cần thao tác gì:
- **Có mạng lại** (bật lại Wi-Fi, tắt Chế độ máy bay, đổi giữa Wi-Fi và 4G): app kết nối lại sau khoảng **1 giây**, bỏ qua thời gian chờ. Server thấy máy online sau khoảng 1–3 giây. Dashboard tự làm mới mỗi 5 giây, nên dòng máy chuyển online sau tối đa khoảng 8 giây. Tin Telegram "đã kết nối lại" (nếu bật) đi ở lượt kiểm tra cảnh báo kế tiếp, thêm tối đa 10 giây.
- **Có mạng nhưng không tới được server** (server tắt, sai Backend URL): vẫn thử lại sau 2, 4, 8, 16 rồi 30 giây một lần, để không dội liên tục vào server.
- **Một lần kết nối treo** (Wi-Fi không có internet): bỏ sau **15 giây** và thử lại, thay vì treo tới 60 giây.
- **Kết nối chết lặng lẽ:** app ping server mỗi 25 giây; không có phản hồi trong 10 giây thì kết nối lại. Khi máy đổi giữa Wi-Fi và 4G, app ping ngay để kiểm tra.

Chỉ cần cài lại app trên iPhone; server và phím tắt không đổi.

### Ping tìm iPhone (cần app iOS 4.5)

Dùng khi không biết dòng nào trên dashboard ứng với chiếc iPhone nào ngoài đời. Bảng *Danh sách Thiết bị iOS Kết nối* có nút **📍 Ping** ở mỗi dòng. Thanh thao tác hàng loạt có thêm **📍 Ping tất cả**.

**iPhone được ping sẽ:**
- Hiện thông báo *"📍 MusicBridge: Đây là Máy 03"*, kèm 6 ký tự cuối Device ID. Khi máy đang khóa, màn hình sáng lên. Khi đang dùng app khác, thông báo hiện thành banner.
- Hiện màn hình nháy màu toàn màn với tên máy, nếu app MusicBridge đang ở trước, hoặc sau khi bấm vào thông báo. Màn hình không tự tắt trong lúc này.
- Tắt cảnh báo khi bấm **Đã thấy** trên iPhone, hoặc tự tắt sau **60 giây**.
- Nhạc và phím tắt `MusicBridgeRunner` vẫn chạy bình thường: lệnh ping không vào hàng đợi lệnh của Shortcuts.

**Tên hiện trên iPhone** là tên hiển thị đặt trên dashboard, hoặc tên iPhone nếu chưa đặt (*"Chưa đặt tên"* khi máy không báo tên). Bấm **📍 Ping tất cả** thì mỗi máy online hiện tên của chính nó, tiện dán nhãn cả dàn máy.

**Dashboard, cột *Trạng thái*,** hiện kết quả trong 10 phút:
- *📍 iPhone đang hiện cảnh báo (còn …s)*
- *✅ Đã có người bấm Đã thấy trên iPhone lúc …*
- *⌛ Hết 60 giây, chưa ai bấm Đã thấy*
- *iPhone không báo đã hiện cảnh báo*, khi máy không trả lời trong 20 giây

**Nhật ký** ghi `IDENTIFY_SENT` (ping từng máy), một dòng `IDENTIFY_ALL_SENT` (Ping tất cả) và `IDENTIFY_SEEN` (có người bấm Đã thấy). Trạng thái "đã hiện" và "hết giờ" chỉ hiện trên dòng máy, không ghi vào Nhật ký, để Ping tất cả với nhiều máy không đẩy trôi các dòng khác.

**Giới hạn:**
- Chỉ ping được máy **đang online** (app đã bấm Kết nối). App không có push notification.
- App phải là bản **4.5** trở lên. Với máy chạy app cũ, nút Ping bị khóa, còn Ping tất cả đếm riêng các máy này. App cũ nhận tin ping thì bỏ qua, không ảnh hưởng gì.
- Chế độ Tập trung / Không làm phiền có thể chặn thông báo. Khi đó chỉ thấy màn nháy lúc mở app MusicBridge.
- Thông báo kêu theo âm thanh thông báo của máy và im khi gạt sang chế độ im lặng.

**API:**
- `POST /api/v1/admin/devices/{id}/identify`
  - Trả `{"sent": true, "ping_id": "...", "label": "Máy 03", "duration_sec": 60}`.
  - Trả 404 khi không có máy.
  - Trả 409 khi máy offline hoặc dùng app cũ.
- `POST /api/v1/admin/devices/batch-action` với `{"action": "identify_all"}`: trả `{"sent": 2, "old_app": 1}`.
- Danh sách thiết bị trả thêm `supports_identify`, `identify_state` (`sent`, `shown`, `seen`, `expired`) và `identify_at`. Server khởi động lại thì xoá trạng thái ping.

**Giao thức WebSocket:**
- Server gửi `{"type":"identify","ping_id":"idf_…","label":"Máy 03","duration_sec":60,"timestamp":…}`. Tin này là loại riêng, không có `task_id`/`action`, nên app cũ không đưa nó cho Shortcuts.
- App trả `{"type":"identify","ping_id":"idf_…","state":"shown"|"seen"|"expired"}`. Server chỉ nhận câu trả lời cho lần ping mới nhất của máy, và câu trả lời này không được tính là Shortcuts đang chạy (khác với ACK).
- App 4.5 thêm `identify` vào `caps` khi kết nối.

## 6. Cảnh báo iPhone qua Telegram

Server dùng một **bot Telegram** gửi thẳng tin vào nhóm, kênh hoặc chat riêng của bạn (Telegram Bot API `sendMessage`), không cần n8n hay dịch vụ trung gian. Cảnh báo về Zalo qua n8n đã được gỡ.

Bot báo khi một iPhone mất kết nối (dưới đây), và khi một nền tảng bị tạm ngưng trên một máy vì lỗi (xem mục *Nền tảng lỗi: iPhone cần kiểm tra tài khoản*). Cả hai dùng chung bot, chat và tuỳ chọn báo khi hết lỗi. Nhiều nền tảng bị tạm ngưng trong cùng một lượt kiểm tra (10 giây) được gộp vào một tin.

**Trên server:**
- Server nhận ra một iPhone mất kết nối khi WebSocket bị ngắt. Nếu mạng chết lặng lẽ (không đóng kết nối), mất tối đa khoảng 60 giây (thời gian chờ ping).
- Nếu máy vẫn chưa kết nối lại sau **N giây** (mặc định 90, chỉnh được 30–3600), bot gửi tin cảnh báo. Tuỳ chọn gửi thêm một tin khi máy kết nối lại.
- Mỗi lần mất kết nối chỉ báo một lần. Máy đã mất kết nối từ trước khi server khởi động sẽ không bị báo lại.
- **Nhiều máy cùng lúc được gộp vào một tin**, mỗi máy một dòng, ví dụ khi Wi-Fi cả cửa hàng mất. Danh sách quá dài (giới hạn 4096 ký tự của Telegram) thì chia thành "phần 1/2", "phần 2/2". Nhờ vậy nhóm không bị dồn tin, và server không vượt giới hạn khoảng 20 tin/phút cho mỗi nhóm của Telegram.
- Tin được gửi lần lượt và có thử lại một lần nếu lỗi. Nếu Telegram báo gửi quá nhanh (lỗi 429), server chờ đúng thời gian Telegram yêu cầu (tối đa 1 phút) rồi mới thử lại. Kết quả ghi `ALERT_SENT` hoặc `ALERT_FAILED` vào Nhật ký, kèm câu giải thích lỗi.
- Tin gửi dạng văn bản thường, nên tên máy có ký tự đặc biệt vẫn hiện đúng.
- **Máy được gọi bằng "Tên hiển thị trên dashboard"** (đặt bằng nút ✏️ ở bảng thiết bị), ngay đầu tin. Tên iPhone gốc và ID ở cuối tin, để tìm đúng máy và phân biệt hai máy trùng tên. Máy chưa đặt tên thì gọi bằng tên iPhone gốc, và tin ghi thêm "chưa đặt tên trên dashboard". Ví dụ:
  ```
  ⚠️ Máy 01 mất kết nối với server từ 15:04:05 05/12 (đã 1 phút 35 giây).
  Kiểm tra Wi-Fi/4G của máy và app MusicBridge.
  (iPhone "iPhone", ID 3F2A9C1B)
  ```
  ```
  ✅ Máy 01 đã kết nối lại lúc 15:10:40 05/12, sau 6 phút 35 giây mất kết nối.
  (iPhone "iPhone", ID 3F2A9C1B)
  ```
  Trong tin gộp nhiều máy, mỗi máy một dòng, xếp theo tên (`Máy 2` trước `Máy 10`):
  ```
  ⚠️ 3 iPhone mất kết nối với server:
  • iPhone của Tuấn từ 15:04:06 05/12 (đã 2 phút) (chưa đặt tên trên dashboard, ID 91D2B6F0)
  • Kho từ 15:04:05 05/12 (đã 2 phút) (ID 7C1E04AA)
  • Máy 01 từ 15:04:06 05/12 (đã 2 phút) (iPhone "iPhone", ID 3F2A9C1B)
  Kiểm tra Wi-Fi/4G của các máy và app MusicBridge.
  ```

**Trên iPhone:** nếu app không kết nối được tới server quá 20 giây, màn hình chính hiện **dải đỏ nhấp nháy "Mất kết nối máy chủ"** và gửi thông báo. Thông báo được nhắc lại mỗi 10 phút; khi kết nối lại thì có thông báo "Đã kết nối lại máy chủ". Từ app 4.4, máy kết nối lại trong vài giây sau khi có mạng lại (xem mục *App iOS 4.4* ở trên).

**Cài đặt** (một lần), ở tab *4. Tài khoản & Cài đặt*, mục *Cảnh báo iPhone qua Telegram*:
1. **Tạo bot:** trong Telegram mở **@BotFather**, gõ `/newbot`, đặt tên. BotFather trả về **bot token** dạng `123456789:AAH...`. Dán token vào ô *Bot token*.
2. **Thêm bot vào nhóm** nhận cảnh báo, rồi gửi một tin bất kỳ trong nhóm. Với kênh, thêm bot làm quản trị viên có quyền đăng tin. Với chat riêng, mở bot và bấm **Start**.
3. Bấm **Tìm chat**: server hỏi Telegram những chat bot vừa thấy (trong 24 giờ gần nhất) và hiện danh sách. Chọn nhóm cần nhận, Chat ID được điền sẵn. Chat ID của nhóm bắt đầu bằng `-100`; có thể nhập tay, hoặc dùng `@tenkenh` với kênh công khai.
4. Tích *Gửi cảnh báo khi một iPhone mất kết nối hoặc một nền tảng bị tạm ngưng vì lỗi*, bấm **Lưu Cấu Hình Hệ Thống**, rồi bấm **Gửi thử tin nhắn Telegram**.

Gửi thử và Tìm chat dùng giá trị đang gõ trong form, chưa cần lưu. Khi Telegram từ chối, Dashboard hiện lời Telegram kèm cách sửa, ví dụ *"chat not found: kiểm tra Chat ID và đã thêm bot vào nhóm chưa"*, hay *bot token sai*, *bot bị xoá khỏi nhóm*, *nhóm đã nâng cấp thành supergroup*.

**Bảo mật bot token:**
- Token lưu trong `state.json` trên server và **không bao giờ gửi về trình duyệt**. Dashboard chỉ biết đã có token hay chưa.
- Ô token để trống khi lưu thì giữ nguyên token cũ; chỉ nhập khi muốn đổi bot.
- Token cũng không xuất hiện trong thông báo lỗi hay Nhật ký.
- Ai có token thì điều khiển được bot. Nếu lộ token, vào @BotFather dùng `/revoke` rồi nhập token mới.

**Nâng cấp từ bản dùng Zalo:** URL webhook, secret và ID nhóm Zalo cũ bị bỏ qua. Nếu cảnh báo đang bật mà chưa có bot Telegram, server tự tắt cảnh báo khi khởi động, cho tới khi bạn nhập bot và Chat ID.

**Máy chủ không vào được api.telegram.org:** đặt biến môi trường `TELEGRAM_API_URL` trỏ tới một [Telegram Bot API server](https://github.com/tdlib/telegram-bot-api) tự chạy, hoặc một proxy chuyển tiếp nguyên đường dẫn `/bot<token>/<method>`.

## 7. Giả lập nhiều iPhone (kiểm thử tải)

`cmd/simulator` giả lập app Swift (WebSocket, hàng đợi lệnh, vòng lặp Shortcuts, ACK, heartbeat) cho hàng trăm máy cùng lúc. Các máy được chia thành nhiều tình huống:
- máy bình thường, máy chậm;
- Shortcuts không chạy, ACK bị mất;
- mạng chập chờn, máy chết hẳn;
- app v3 cũ, hai máy trùng Device ID.

Bộ giả lập còn thử token sai, gói rác, gói quá lớn và kết nối lại liên tục. Cuối cùng nó tự kiểm tra kết quả, và trả mã lỗi 1 nếu có phép kiểm tra không đạt.

> **Chỉ chạy vào một server thử nghiệm với `DATA_FILE` riêng.** Bộ giả lập sẽ **thay danh sách album** và **đổi cài đặt** (cảnh báo, chu kỳ poll) của server đích, nên bắt buộc phải có cờ `-reset-test-server`.

Những gì lần giả lập 200 máy dẫn tới thay đổi:
- **Lưu trạng thái gộp.** Trạng thái thiết bị, tiến độ và nhật ký được ghi xuống `state.json` **tối đa 1 lần/giây**; trước đó mỗi cập nhật ghi lại cả file, khoảng 100 lần/giây với 200 máy. Thao tác của người quản trị (mật khẩu, đăng nhập, cài đặt, danh mục) vẫn ghi ngay. Tắt server bằng Ctrl+C, `systemctl stop` hoặc `docker stop` sẽ ghi nốt phần còn chờ; nếu tắt cưỡng bức (kill -9, mất điện) có thể mất tối đa khoảng 1 giây cập nhật gần nhất.
- **Nhật ký gọn hơn.** Không còn ghi từng `ACK_*`; ACK gần nhất vẫn hiện ở cột tiến trình của thiết bị. Các dòng quan trọng (`NO_ACK`, `ALERT_*`…) không bị đẩy khỏi nhật ký nhanh như trước.
- **Nhật ký giữ 200 dòng.** Server chỉ giữ 200 dòng mới nhất; dòng cũ hơn tự xoá khi có dòng mới (file `state.json` cũ có nhiều hơn cũng được cắt còn 200 khi khởi động). Tab *3. Nhật ký Hoạt động* chia trang, 20 dòng mỗi trang; ô lọc tìm trên cả 200 dòng. *Xuất CSV* cũng xuất 200 dòng này.
- **Thay danh mục khi bật phát ngẫu nhiên:** mỗi máy được chia một album ngẫu nhiên, không cùng dồn về album đầu.
- **Trùng Device ID:** khi hai máy dùng chung một Device ID và đá nhau liên tục, Nhật ký ghi `DUPLICATE_DEVICE_ID` (tối đa 1 lần mỗi 10 phút) và Dashboard hiện cảnh báo ở dòng thiết bị đó.

```bash
# Cửa sổ 1: server thử nghiệm, gửi cảnh báo tới Telegram giả của bộ giả lập
SERVER_ADDR=127.0.0.1:18300 DATA_FILE=/tmp/mb-test/state.json TELEGRAM_API_URL=http://127.0.0.1:18399 go run ./cmd/server
# Cửa sổ 2: 200 iPhone ảo trong 4 phút
go run ./cmd/simulator -reset-test-server -server http://127.0.0.1:18300 -devices 200 -duration 4m -report report.json
```

Bộ giả lập tự dựng một Telegram Bot API giả ở `127.0.0.1:18399` (đổi bằng `-hook`) và kiểm tra cảnh báo qua đó. Nếu server không đặt `TELEGRAM_API_URL` trỏ tới địa chỉ này, bộ giả lập dừng ngay từ đầu và báo cách sửa.
