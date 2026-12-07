# Amazon Music: tự phát album/playlist trên iPhone

Tài liệu này ghi lại cách server làm cho app Amazon Music trên iPhone tự phát album/playlist, những gì đã thử (cả cách không chạy), và cách kiểm tra lại khi Amazon đổi. **Mỗi khi sửa phần Amazon Music, cập nhật tài liệu này** (mục 8 ghi lịch sử). Tài liệu tương tự cho Spotify: [`SPOTIFY.md`](SPOTIFY.md), cho YouTube: [`YOUTUBE.md`](YOUTUBE.md).

Không dùng Amazon Music API hay tài khoản developer của Amazon: chỉ dùng link riêng của app Amazon Music và phím tắt `MusicBridgeRunner`.

## 1. Tóm tắt

| Bước | Ai làm | Chi tiết |
|---|---|---|
| 1 | Server | Album Amazon trong danh sách: `https://music.amazon.<vùng>/albums/<ASIN>` (hoặc `/playlists/<id>`), hay địa chỉ trình phát web `https://www.amazon.<vùng>/music/player/albums/<ASIN>` |
| 2 | Server | Đổi sang link riêng của app: `amznmp3://albums/<ASIN>?do=play`. Chỉ đổi chuỗi, không cần mạng |
| 3 | Server | Album trước thuộc nền tảng khác: gửi `pause` cho nền tảng đó trước (`PLATFORM_SWITCH`). App MusicBridge 4.3 còn tự dừng Apple Music khi nhận `open_url` của nền tảng khác |
| 4 | Phím tắt | *Nếu Văn bản chứa `://`* → *Mở URL* → app Amazon Music mở album và **tự phát**. Lần đầu trên mỗi máy, iOS hỏi **Allow** |
| 5 | Server | **Không** gửi `play` (Play/Pause của phím tắt đi vào app phát gần nhất, thường là Apple Music) |
| 6 | Server | Các bài sau: `next` → phím tắt *Skip Forward* → Amazon chuyển bài trong album |
| 7 | Server | Nhạc dừng ngoài ý muốn quá 25 giây: gửi lại **cùng link** (`MUSIC_REOPENED`, tối đa 2 lần) |

Link Amazon khác (trang sản phẩm `amazon.<vùng>/dp/<ASIN>`, trang chủ, `/music/unlimited`) được gửi nguyên và được bấm Play như cách cũ. Play khi đó có thể rơi vào Apple Music (xem mục 3).

## 2. Các dạng link đã thử

Thử ngày 05/12/2026 trên iPhone số 1 (iPhone 8, iOS 16.7.16), Amazon Music 26.43.0, tài khoản Amazon Music Unlimited (log của app ghi `UNLIMITED`), album `B0FW5SLPC1`. Cột "Mở bằng" cho biết link được mở từ đâu: phím tắt `MusicBridgeRunner` (*Mở URL*, đường chạy thật) hay dán vào Safari.

| Link | Mở bằng | Kết quả |
|---|---|---|
| `https://www.amazon.com/music/player/albums/<ASIN>` (link trình phát web) | Phím tắt | iOS mở **Safari**, không mở app |
| `https://music.amazon.com/albums/<ASIN>?do=play` | Phím tắt | Mở app nhưng app **bỏ qua địa chỉ**: không mở album, **không phát** |
| `https://musicapp.amazon.com/albums/<ASIN>?do=play` | Phím tắt | Như trên |
| `https://music.amazon.com/albums/<ASIN>?do=playfull` | Phím tắt | Như trên |
| `https://music.amazon.com/albums/<ASIN>?trackAsin=<bài>&do=play` | Phím tắt | Như trên |
| `https://music.amazon.com/tracks/<bài>?do=play` | Phím tắt | Như trên |
| Link Branch `https://am.app.link/…?$deeplink_path=albums/<ASIN>?do=play` | Phím tắt | Như trên |
| `amznmp3://musicapp.amazon.com/albums/<ASIN>?do=play` | Safari | App đang khởi động, ghi "deferring" rồi mở trang chủ, **không phát** |
| `amznmp3:///albums/<ASIN>?do=play` (Safari tự đổi thành `amznmp3://albums/…`) | Safari | **Mở album và phát** ✔ |
| `amznmp3://albums/<ASIN>?do=play` (dạng server gửi) | Phím tắt | **Mở album và phát** ✔ |

Với các link `https`, log của app Amazon không có dòng `handleURL` nào: app nhận yêu cầu mở nhưng không đưa địa chỉ vào bộ xử lý link. Ảnh chụp màn hình sau 6 lần thử: app vẫn đứng ở trang **Library**, thanh phát nhỏ đang dừng.

Các tình huống đã thử với link đúng (dòng ✔ cuối), qua phím tắt như server chạy thật:

| Tình huống | Kết quả |
|---|---|
| Amazon đang mở (21:53) | App nhận link, bắt đầu phát ~1 giây sau khi nhận (`handlePlaybackRequestV2`) |
| Amazon đã tắt hẳn (cold start, 21:54) | iOS mở app, app ghi `received app link before app is ready (deferring)`, chờ khởi động xong rồi mới mở album; bắt đầu phát ~7 giây sau *Mở URL*, Dashboard báo `playing` ~10 giây sau lệnh |
| Apple Music đang phát → album Amazon (server mới, 22:15 và 22:20) | Server `pause` Apple Music trước; Amazon nhận link và phát (22:15:36 nhận link, 22:15:37 bắt đầu phát), không có `play` sau đó nên Apple Music không phát lại |
| Album Amazon → Apple Music (22:19 và 22:21) | Server `pause` Amazon trước; Apple Music phát 5–6 giây sau khi Amazon dừng |
| `next` sau khi link phát | Phím tắt chạy *Skip Forward* (`WFSkipSongAction` 22:16:11), Amazon sang bài kế; người dùng đo được thời lượng từng bài |
| Link `amznmp3://` đầu tiên qua phím tắt trên máy | iOS hỏi **"Allow MusicBridgeRunner to open Amazon Music?"**; phím tắt đứng chờ tới khi bấm Allow. Link `https` không làm hiện câu hỏi này |

Chưa thử: playlist trên iPhone (chỉ có test Go), gửi lại cùng link khi album đó đang phát (Spotify thì phát lại từ bài đầu), tài khoản Prime hay miễn phí (không Unlimited), iOS 17 trở lên.

## 3. Vì sao các cách khác không dùng được

- **Link `https` (universal link):** app Amazon Music 26.43 mở lên nhưng không xử lý địa chỉ khi link do phím tắt mở (không có `AMDeeplinkRegistry handleURL`). Mọi dạng `https` ở mục 2 đều vậy, kể cả `?do=play`.
- **Địa chỉ trình phát web `www.amazon.<vùng>/music/player/...`:** `www.amazon.com` chỉ giao đường dẫn `/music-links/*` cho app Amazon Music (file `apple-app-site-association`), nên iOS mở Safari.
- **Play/Pause của phím tắt** (`is.workflow.actions.pausemusic`) đi tới app phát gần nhất theo MediaRemote, không phải app vừa mở. Amazon chưa phát gì thì app đó vẫn là Apple Music (vừa bị dừng khi chuyển nền tảng), nên Play làm Apple Music phát lại. Đây là lỗi "Amazon mở nhưng Apple Music phát" ngày 05/12.
- **Siri:** app khai báo `INPlayMediaIntent` và `INSearchForMediaIntent`. Chưa thử, vì link `amznmp3://` đã chạy.
- **Amazon Music Web API:** cần đăng ký developer với Amazon; không dùng.
- Thông tin app (đọc bằng `pymobiledevice3 apps query com.amazon.mp3.AmazonCloudPlayer`): URL scheme `amznmp3` và `wazeamznmp3`; bundle `com.amazon.mp3.AmazonCloudPlayer`, Team ID `J7P34ALZ5R`. Domain universal link (kiểm tra lại 06/12/2026): `music.amazon.<vùng>` (mọi đường dẫn trừ `/account`, `/settings`, `/unlimited`, `/prime`, `/help` …), `musicapp.amazon.com`, `am.app.link`, và `www.amazon.com/music-links/*`.

## 4. Link riêng của app (`amznmp3://`)

- Dạng: `amznmp3://<loại>/<mã>?do=play`, ví dụ `amznmp3://albums/B0FW5SLPC1?do=play`. `<loại>/<mã>` là đường dẫn của link `music.amazon.<vùng>` (`albums/<ASIN>`, `playlists/<id>`). Link trình phát web bỏ phần `/music/player` trước.
- `do=play` là tham số riêng của Amazon, có trong mã trình phát web music.amazon.com ("mở và phát"); `do=playfull` thì phát và mở màn hình đang phát. Server luôn đặt `do=play`, ghi đè giá trị `do` cũ, giữ các tham số khác (`ref`, `trackAsin` …).
- Tên miền vùng (`.com`, `.co.uk`, `.de` …) bị bỏ: app dùng cửa hàng của tài khoản đang đăng nhập.
- Đường đi trong app (log iPhone, tiến trình `AmazonCloudPlayer`):
  1. `<AMMDefaultDeeplinkDispatcher …>: received app link: amznmp3://albums/<ASIN>?do=play` (khi app đang tắt có thêm dòng `… before app is ready (deferring)`);
  2. `<AMDeeplinkRegistry …> handleURL called with url: amznmp3://albums/<ASIN>?do=play`;
  3. `<AMPlaybackController …> - (1 of 15) IPD handlePlaybackRequestV2 start`;
  4. MediaRemote: `PlaybackState changed from Paused to Playing for …/client-com.amazon.mp3.AmazonCloudPlayer-<pid> (Amazon Music)/…`.
- Link có scheme riêng nên iOS hỏi **Allow** một lần cho mỗi phím tắt trên mỗi máy. Phím tắt chỉ mở link khi điều kiện *Nếu* đầu tiên là *Văn bản* **chứa** `://` (trước là *bắt đầu bằng* `http`, không bắt được `amznmp3://`).

## 5. Mã nguồn

| File | Nội dung |
|---|---|
| `music-orchestrator-be/internal/models/launch.go` | `LaunchURL` (gọi `amazonAppLink` đổi link album/playlist Amazon sang `amznmp3://`), `PlaysOnOpen` (link đã đổi thì tự phát, server không bấm Play), `amazonAppLink` (nhận `music.amazon.<vùng>/<loại>/<mã>` và `amazon.<vùng>/music/player/<loại>/<mã>`) |
| `music-orchestrator-be/internal/models/preset.go` | `DetectPlatformFromURL`: link có nhãn `amazon` (music.amazon.com, amazon.co.uk/music/…) là Amazon Music; `PlatformLabel` |
| `music-orchestrator-be/internal/scheduler/engine.go` | `launchLink` lấy `LaunchURL` / `PlaysOnOpen` cho `albumRun.link` / `albumRun.playsOnOpen`; `pressPlay` bỏ qua khi tự phát; `playAlbum` gửi `pause` nền tảng cũ khi chuyển nền tảng; `reopen` gửi lại cùng link. Không có gửi lại nhanh như Spotify (`confirmStart` chỉ dành cho Spotify) |
| `MusicBridgeApp/Core/AppleMusicStarter.swift` | `startSoon` → `leaveAppleMusic`: nhận `open_url` của nền tảng khác thì huỷ lượt tự phát Apple Music đang chờ và dừng Apple Music |
| `MusicBridgeApp/Core/PlaybackMonitor.swift` | Đọc trạng thái âm thanh mỗi giây, báo `playing` / `paused` về server (Amazon cũng nhận được) |
| `shortcuts/make_runner_shortcut.py` | Tạo phím tắt runner với điều kiện *Văn bản chứa `://`* |
| `shortcuts/SHORTCUT_SETUP_GUIDE.md` | Bước 5 (điều kiện `://`) và bước bấm Allow cho Amazon |
| `internal/models/launch_test.go` | `TestLaunchURLAmazon` (các dạng link → `amznmp3://`), `TestLaunchURLLeavesOthersAlone` (`/dp/`, trang chủ, `/music/unlimited`, link đã là `amznmp3://`, nền tảng khác) |
| `internal/scheduler/engine_test.go` | `TestEngineOpensAmazonAlbumsInTheApp`: gửi `amznmp3://` và không gửi `play` |
| `internal/scheduler/playback_test.go` | `TestSwitchFromAppleMusicToAmazonSendsNoPlay`: Apple Music → Amazon → Apple Music, có `pause` trước mỗi lần chuyển, không có `play` |
| `internal/scheduler/platforms_test.go` | Bật/tắt nền tảng cho từng máy (cột **Nền tảng** trên Dashboard): máy không phát được Amazon thì tắt Amazon cho máy đó |

## 6. Giới hạn đã biết

- **Mỗi iPhone phải làm hai việc một lần:** sửa *Nếu* đầu tiên của `MusicBridgeRunner` thành *chứa* `://` rồi chạy lại phím tắt, và bấm **Allow** ở lần mở Amazon đầu tiên. Máy chưa sửa thì bỏ qua dòng `amznmp3://` (không mở gì); máy chưa bấm Allow thì phím tắt đứng chờ ở câu hỏi.
- **Mới thử với tài khoản Unlimited.** Tài khoản Prime hay miễn phí có thể chỉ phát trộn bài hoặc không phát được album theo yêu cầu.
- **Không có gửi lại nhanh.** Nếu Amazon bỏ qua link, server chỉ mở lại sau 25 giây nhạc dừng (tối đa 2 lần) rồi ghi `MUSIC_STILL_STOPPED` và sang album kế. Đã gặp trên iPhone số 2 (xem 7d và mục 8).
- Nếu Amazon bỏ scheme `amznmp3` hay tham số `do=play`, app sẽ mở mà không phát; Nhật ký có `MUSIC_REOPENED` rồi `MUSIC_STILL_STOPPED` cho album Amazon. Xem mục 7.
- Link trang sản phẩm `/dp/<ASIN>` không được đổi (ASIN ở đó có thể là đĩa CD, không phải album trong Amazon Music): album mở bằng link gốc và được bấm Play, Play có thể rơi vào Apple Music. Nên dán link `music.amazon.com/albums/...`.
- Tổng số bài album Amazon không tự lấy được: nhập tay ở nút Sửa.

## 7. Kiểm tra lại khi Amazon đổi

**a. Test Go:** trong `music-orchestrator-be`, chạy `go test ./internal/models ./internal/scheduler`.

**b. Thử nhanh bằng tay:** trên iPhone, dán `amznmp3:///albums/<ASIN>?do=play` vào thanh địa chỉ Safari, bấm Đi rồi **Mở**. Album phải mở và phát sau vài giây.

**c. Thử trên iPhone qua phím tắt** (máy cắm vào Mac, `MusicBridgeRunner` đang chạy, worker của máy đó đang tắt để không chen lệnh):

1. Ghi log iPhone:
   ```bash
   pymobiledevice3 syslog live -e 'PlaybackState changed from|Running action <WF(OpenURL|PlayPause|SkipSong|Conditional)|received app link|handleURL called|handlePlaybackRequestV2' -o raw.log
   ```
2. Gửi lệnh tới máy qua API Dashboard (đã đăng nhập): `POST /api/v1/admin/devices/<device_id>/command` với `{"action":"open_url","platform":"amazon_music","url":"amznmp3://albums/<ASIN>?do=play"}`; `{"action":"next","platform":"amazon_music"}` để thử chuyển bài; `{"action":"pause","platform":"amazon_music"}` để dừng.
3. Link phát được khi log có lần lượt `received app link: amznmp3://albums/<ASIN>?do=play`, `handlePlaybackRequestV2 start` và `PlaybackState changed from Paused to Playing for … (Amazon Music)`. Thử cả hai trường hợp: Amazon đang mở, và Amazon đã vuốt tắt trong trình đa nhiệm.
4. Chụp màn hình (`pymobiledevice3 developer dvt screenshot`) để xem Amazon mở đúng album hay đứng ở trang chủ / Library.

**d. Xem lại chuyện đã xảy ra:** lấy log lưu sẵn của iPhone như [mục 7d của SPOTIFY.md](SPOTIFY.md#7-kiểm-tra-lại-khi-spotify-đổi), với điều kiện lọc:

```bash
/usr/bin/log show phone.logarchive --start '2026-12-06 10:43:50' --end '2026-12-06 10:45:45' --style compact --predicate 'eventMessage CONTAINS "PlaybackState changed from" OR eventMessage CONTAINS "Running action <WFOpenURLAction" OR eventMessage CONTAINS "Running action <WFPlayPauseAction" OR eventMessage CONTAINS "Running action <WFSkip" OR (process == "SpringBoard" AND eventMessage CONTAINS "amznmp3")'
```

Dòng SpringBoard `Received request to open "com.amazon.mp3.AmazonCloudPlayer" with url "amznmp3:<private>"` cho biết phím tắt đã mở link (đã thấy trong log lưu sẵn ngày 06/12). Các dòng riêng của app Amazon (`received app link`, `handleURL`) mới thấy khi ghi log trực tiếp (7c); chưa kiểm tra chúng có trong log lưu sẵn không. Giờ trong `log show` là giờ máy Mac, Nhật ký Dashboard dùng UTC (chậm 7 giờ).

**e. Dấu hiệu lỗi đã gặp**

| Dấu hiệu | Nguyên nhân | Cách xử lý |
|---|---|---|
| Album Amazon mở trong **Safari** | Link trình phát web `www.amazon.<vùng>/music/player/...` được gửi nguyên: server bản cũ (trước commit `6abe0d7`) | Deploy lại server từ `main` |
| Amazon mở (trang chủ, Library hay màn hình đang phát) nhưng không phát; **Apple Music phát**. Log iPhone có `WFPlayPauseAction` ~8 giây sau `WFOpenURLAction`, Apple Music `Paused -> Playing` | Server bản cũ (trước commit `940c080`): gửi link `https` rồi bấm Play, Play đi vào Apple Music | Deploy lại server từ `main` |
| Phím tắt nhận dòng `amznmp3://…` nhưng không mở gì: log chỉ có `WFConditionalAction`, không có `WFOpenURLAction` | *Nếu* đầu tiên của runner vẫn là *bắt đầu bằng* `http` (hoặc gõ nhầm "contains" vào ô giá trị: *bắt đầu bằng* `contains ://`) | Sửa thành *Văn bản* **chứa** `://` (chọn "contains" ở ô phép so sánh), bấm Xong, chạy lại runner |
| Máy đứng yên, màn hình có câu hỏi **"Allow MusicBridgeRunner to open Amazon Music?"** | Lần đầu máy nhận link `amznmp3://` | Bấm **Allow** |
| Log có SpringBoard `Received request to open "com.amazon.mp3.AmazonCloudPlayer" with url "amznmp3:<private>"` nhưng không có `Paused -> Playing … AmazonCloudPlayer`; Nhật ký có `MUSIC_REOPENED` rồi `MUSIC_STILL_STOPPED` cho album Amazon | **Chưa rõ.** Gặp trên iPhone số 2 ngày 06/12 (3 lần mở 10:44:00, 10:44:36, 10:45:08, không lần nào phát). Phím tắt đã mở link (đã qua câu hỏi Allow), nên lỗi nằm trong app Amazon trên máy đó | Trên máy đó: mở Amazon Music, kiểm tra đã đăng nhập, gói Unlimited và phát tay được album; thử link ở 7b; ghi log theo 7c để xem có `received app link` / `handleURL` / `handlePlaybackRequestV2` không. Trong lúc chờ, server tự tạm ngưng Amazon cho máy đó sau 2 album (dòng dưới); muốn tắt hẳn thì dùng cột **Nền tảng** |
| Card **⚠️ iPhone cần kiểm tra tài khoản** ghi *"⚠️ Lỗi tài khoản"* ở ô Amazon Music của một máy; Nhật ký có `PLATFORM_BLOCKED` sau 2 lần `MUSIC_STILL_STOPPED` hoặc `ALBUM_NOT_PLAYED` cho album Amazon của máy đó | 2 album Amazon khác nhau liên tiếp mở mà không phát trên máy đó (như dòng trên); nếu danh sách chỉ có 1 album Amazon thì album đó 2 lần không phát: tài khoản bị đăng xuất hoặc hết gói, mạng, hoặc app Amazon kẹt. Server không phân biệt được các nguyên nhân này | Server ngừng mở album Amazon trên máy đó, **không tự thử lại**, và phát nền tảng khác; không cần tắt tay. Sửa máy như dòng trên (đăng nhập lại Amazon Music) rồi bấm **✓ Đã sửa tài khoản** ở ô Amazon Music trên card. Album Amazon kế tiếp là lượt thử; không phát thì ngừng lại và Telegram báo lại. Xem README, mục *Nền tảng lỗi: iPhone cần kiểm tra tài khoản* |
| Amazon bị đăng xuất trên một máy mà card *iPhone cần kiểm tra tài khoản* không ghi gì; Nhật ký có `ALBUM_COMPLETED` *"Hoàn thành album 'Player' (1 bài, 0 bài nghe trọn)"* cho album Amazon, có khi kèm 1 lần `MUSIC_REOPENED` | Server bản cũ (trước bản sửa ngày 06/12/2026, sau commit `6ef3fc6`): album ngắn (1–2 bài, nghe 20–23 giây) hết giờ trước khi mở lại đủ 2 lần, nên bị ghi là hoàn thành dù chưa phát; và album Amazon duy nhất trong danh sách không phát lần nữa thì không được tính | Deploy lại server từ `main`. Bản mới ghi `ALBUM_NOT_PLAYED` và tạm ngưng Amazon sau 2 lần |
| iPhone mở album Amazon Music trong **Safari** và không phát gì; với app 4.6: dashboard ghi *"⚠️ chưa cài app"* ở cột Nền tảng, Nhật ký có `PLATFORM_BLOCKED` *"iPhone báo chưa cài app Amazon Music"* | Máy chưa cài app Amazon Music (iOS mở link `https` của nền tảng trong Safari) | App 4.6 kiểm tra (scheme `amznmp3`) lúc kết nối, mỗi 10 phút và mỗi lần mở MusicBridgeApp: server tạm ngưng Amazon Music trên máy đó ngay, không tự thử lại, và app không đưa link của app thiếu cho phím tắt (ACK `SKIP_OPEN_URL`). Cài app Amazon Music và đăng nhập, rồi mở MusicBridgeApp: server tự gỡ. **Đã sửa tài khoản** không gỡ được loại này. App cũ hơn 4.6 thì theo dòng trên. Xem README, mục *Chưa cài app nhạc* |
| App nhận link (`handleURL`) nhưng về **trang chủ** | Gặp một lần khi thử từ Safari lúc app vừa khởi động nguội (05/12 21:34): ngay sau link album, app nhận thêm link trống `amznmp3:///` của bước thử trước, nhiều khả năng link trống đưa app về trang chủ. Chưa gặp qua phím tắt | Thử lại; server tự mở lại sau 25 giây nếu nhạc vẫn dừng |

## 8. Lịch sử

- **05/12/2026, 20:49:** Server đổi link trình phát web sang `https://music.amazon.<vùng>/...` và thêm `?do=play`, vẫn bấm Play dự phòng (commit `6abe0d7`, merge `28ce184`). Chưa thử trên iPhone.
- **05/12/2026, 21:05–21:20:** Log iPhone số 1: 6 lần mở album Amazon, Amazon không phát lần nào; lần nào Play cũng làm Apple Music phát lại (ví dụ 21:07:23 dừng Apple Music, 21:07:25 mở link Amazon, 21:07:33 Play → Apple Music phát).
- **05/12/2026, 21:26–21:54:** Thử 6 dạng link `https` (đều không phát) và các dạng `amznmp3://` (mục 2). Tìm ra `amznmp3://albums/<ASIN>?do=play`. Sửa *Nếu* đầu tiên của runner thành *chứa* `://`, bấm Allow, thử qua phím tắt khi Amazon đang mở (21:53) và đã tắt (21:54): đều phát.
- **05/12/2026, 21:58:** Server gửi `amznmp3://<loại>/<mã>?do=play` và không bấm Play sau đó; file tạo phím tắt và hướng dẫn cài đặt dùng điều kiện `://` (commit `940c080`, merge `0a793cf`).
- **05/12/2026, 21:59:** Server music.amz.pw vẫn là bản cũ nên Apple Music phát lại (Play lúc 21:59:26). Thêm test Apple Music → Amazon → Apple Music (commit `7c2179b`, merge `cd5af4a`).
- **05/12/2026, 22:15–22:22:** Server mới chạy thật: Apple Music → Amazon (22:15:36, 22:20:21) Amazon tự phát, không có Play; Amazon → Apple Music (22:19:23, 22:21:47) dừng Amazon trước rồi Apple Music phát.
- **06/12/2026, 10:44–10:45:** iPhone số 2 nhận link `amznmp3://` 3 lần nhưng Amazon không phát (xem 7e). Sau đó Amazon được tắt cho máy này trên Dashboard (tính năng bật/tắt nền tảng từng máy, commit `5b5343d`).
- **06/12/2026:** Viết tài liệu này.
- **06/12/2026:** Server tự tạm ngưng một nền tảng trên một máy sau 2 album liên tiếp không phát (`PLATFORM_BLOCKED`), thay cho việc tắt Amazon bằng tay như lần 10:44–10:45. Đã chạy test Go.
- **06/12/2026, 19:44–19:53, thử trên iPhone thật:** iPhone 8 Plus (iOS 16.7.16), app 4.5 (bản thử trỏ vào server mới chạy trên Mac), Amazon Music 26.43.0 **chưa đăng nhập**, Spotify và Apple Music chạy bình thường.
  - *Amazon 1* (`B0FW5SLPC1`) và *Amazon 2* (`B0848Q6BNX`): mỗi album mở 3 lần (gồm 2 lần mở lại) mà không phát. Giữa hai album này máy phát một album Apple Music; album đó không làm đếm lại số lỗi của Amazon.
  - 19:48:42: server ghi `PLATFORM_BLOCKED` và tạm ngưng Amazon 30 phút. Máy chuyển ngay sang Spotify. Dashboard hiện card *Nền tảng đang lỗi* và dấu "⚠️ lỗi" cạnh công tắc Amazon. Telegram nhận đúng 1 tin ⚠️ (gửi vào bot giả).
  - Trong 5 phút sau đó máy chỉ mở album Spotify và Apple Music.
  - Lần thử này cũng cho thấy một lỗi: Apple Music bị tạm ngưng nhầm lúc 19:55. Nguyên nhân là album *Midnight Memories* (link store Mỹ) không phát được trên máy này và bị chọn 2 lần liền, trong khi album Apple khác vẫn phát. Đã sửa: chỉ đếm các album **khác nhau** (README, mục *Nền tảng lỗi*).
- **06/12/2026, 20:00–20:12, thử lại trên cùng máy với bản đã sửa:** Amazon bị tạm ngưng lúc 20:05:47 sau *Amazon 1* và *Amazon 2*, Telegram nhận 1 tin. *Midnight Memories* không phát 3 lần nhưng Apple Music không bị tạm ngưng: 2 lần sau chỉ ghi `ALBUM_SILENT_AGAIN`. Spotify phát bình thường.
- **06/12/2026:** App 4.6 báo server máy có cài app Amazon Music không (`platform_status`). Thiếu app thì server tạm ngưng Amazon Music trên máy đó ngay và chỉ gỡ khi iPhone báo đã cài; app cũng không đưa link của app thiếu cho phím tắt, để iOS không mở nó trong Safari. Đã chạy test Go và build app.
- **06/12/2026, 21:52–21:58, thử app 4.6 trên iPhone số 1** (iPhone 8, iOS 16.7.16, Amazon Music 26.43.0, không có Spotify; bản thử trỏ vào server trên Mac): app báo có Amazon Music, server không tạm ngưng Amazon, chỉ tạm ngưng Spotify (chưa cài).
  - *Amazon 2* (`B0848Q6BNX`) mở lúc 21:52:50, mở lại 2 lần mà không phát (`MUSIC_STILL_STOPPED` 21:54:27). *Amazon 1* (`B0FW5SLPC1`) mở ngay sau đó và phát lúc 21:54:30. Một album hỏng không làm tạm ngưng Amazon (cần 2 album khác nhau).
  - Chưa rõ vì sao *Amazon 2* không phát trên máy này (tài khoản Unlimited, cùng máy với lần thử 05/12).
- **06/12/2026:** Nền tảng bị tạm ngưng vì 2 album khác nhau không phát (thường do tài khoản Amazon Music bị thoát) **không còn tự thử lại** sau 30 phút…6 giờ: server chờ bấm **✓ Đã sửa tài khoản** trên card mới *iPhone cần kiểm tra tài khoản* (mỗi máy một dòng, mỗi nền tảng ghi Bật/Tắt cạnh lỗi). Lý do: Amazon Music bị đăng xuất vẫn được mở lại vài lần mỗi ngày. Đã chạy test Go và xem card trên dashboard chạy trên Mac. Đã deploy lên music.amz.pw cùng ngày (commit `6a4dd7e`, merge `6ef3fc6`).
- **06/12/2026, 15:04–15:38, production (music.amz.pw):** "Iphone số 2" (iPhone 8 Plus, app 4.5) bị thoát tài khoản Amazon Music nhưng không hiện trên card *iPhone cần kiểm tra tài khoản*. Nhật ký có 10 lần album *Player* (album Amazon duy nhất trong danh sách, quy tắc nghe 20–23 giây, 1–2 bài) kết thúc bằng `ALBUM_COMPLETED … 0 bài nghe trọn`, 5 lần có 1 `MUSIC_REOPENED` trước đó; không lần nào có `MUSIC_STILL_STOPPED`. Album Apple Music trên cùng máy phát bình thường. Hai nguyên nhân:
  - Album hết giờ nghe trước khi server mở lại đủ 2 lần (25 giây mỗi lần), nên album không phát vẫn bị coi là hoàn thành.
  - Luật "cùng một album không tính lại" làm album Amazon duy nhất chỉ được đếm 1 lần.
- **06/12/2026, sửa:** Album hết giờ nghe mà chưa phát lần nào (đã mở ít nhất 25 giây, iPhone báo nhạc dừng) giờ ghi `ALBUM_NOT_PLAYED` và tính là album không phát. Album duy nhất của một nền tảng trong danh sách được tính mỗi lần không phát. Đã chạy test Go (commit `b55879d`, merge `122be22`).
- **06/12/2026, 15:47–15:53 UTC, production sau khi deploy bản sửa, "Iphone số 2"** (app 4.5, Amazon Music bị thoát tài khoản, máy bật Apple Music và Amazon Music):
  - 15:48:48: *Player* (2 bài, có 1 `MUSIC_REOPENED`) ghi `ALBUM_NOT_PLAYED`; Amazon đếm 1.
  - 15:51:38: *Player* (1 bài) lại `ALBUM_NOT_PLAYED`, rồi `PLATFORM_BLOCKED` *"album 'Player', album Amazon Music duy nhất trong danh sách, 2 lần liền mở mà không phát"*. Telegram gửi lúc 15:51:48 (`ALERT_SENT`).
  - Card *iPhone cần kiểm tra tài khoản* hiện "Iphone số 2" với ô Amazon Music ghi Bật, *⚠️ Lỗi tài khoản*, nút **✓ Đã sửa tài khoản** và **Tắt hẳn**.
  - Sau đó máy chỉ phát *Qué Onda Perdida Single* và *Playaz Only Live Once* (Apple Music), bỏ qua *Player*.
  - Chưa thử: đăng nhập lại Amazon rồi bấm **Đã sửa tài khoản**.

## 9. Nguồn tham khảo

- `https://music.amazon.com/.well-known/apple-app-site-association`, `https://musicapp.amazon.com/.well-known/apple-app-site-association`, `https://am.app.link/apple-app-site-association`, `https://www.amazon.com/.well-known/apple-app-site-association`: domain và đường dẫn mở app Amazon Music.
- Mã trình phát web music.amazon.com (gói `web-hornet`): tham số `do=play` / `do=playfull`, link Branch `am.app.link` với `$deeplink_path`.
- [Amazon Music Web API: albums](https://developer.amazon.com/docs/music/API_web_albums.html) (không dùng, cần tài khoản developer).
