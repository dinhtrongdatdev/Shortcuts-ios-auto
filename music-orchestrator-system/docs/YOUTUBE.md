# YouTube: phát playlist từ bài đầu trên iPhone

Tài liệu này ghi lại cách server mở playlist YouTube để app phát **từ bài đầu**, thay vì phát tiếp hàng phát cũ, những gì đã kiểm tra và cách thử lại trên iPhone. **Mỗi khi sửa phần YouTube, cập nhật tài liệu này** (mục 6 ghi lịch sử). Tài liệu tương tự: [`SPOTIFY.md`](SPOTIFY.md), [`AMAZON_MUSIC.md`](AMAZON_MUSIC.md).

Không dùng YouTube Data API hay tài khoản developer: server chỉ đổi chuỗi link, không gọi mạng.

## 1. Lỗi trước đây

| Bước | Chuyện xảy ra |
|---|---|
| 1 | Server gửi nguyên link trang playlist, ví dụ `https://music.youtube.com/playlist?list=OLAK5uy_...` |
| 2 | App YouTube Music mở **trang** playlist, không phát |
| 3 | Vài giây sau server gửi `play`, app MusicBridge bấm Play/Pause (chỉ khi chưa có nhạc phát) |
| 4 | Play/Pause **tiếp tục hàng phát cũ** của YouTube Music: album/playlist nghe lần trước, thường ở giữa bài, chứ không phải playlist vừa mở |

## 2. Cách sửa (07/12/2026)

| Bước | Ai làm | Chi tiết |
|---|---|---|
| 1 | Server | Link trang playlist `<host>/playlist?list=<id>` (host là `youtube.com` hoặc tên con của nó: `music.`, `www.`, `m.`) được đổi sang link trình phát `<host>/watch?list=<id>`. Giữ host (nên vẫn mở đúng app) và các tham số khác (`si=`, `feature=`...), bỏ phần `#...` |
| 2 | Phím tắt | *Mở URL* như mọi link `https://`. Không cần sửa phím tắt, không hỏi Allow |
| 3 | App YouTube Music | Link `watch` không có `v=`: YouTube chọn bài đầu playlist (vị trí 0) và đặt hàng phát là playlist đó |
| 4 | Server | Vẫn gửi `play` sau `launchSettleSec` (phòng khi app chỉ nạp playlist mà chưa phát). App MusicBridge chỉ bấm khi chưa có nhạc phát; lúc này hàng phát đã là playlist ở bài 1, nên Play phát từ bài 1 |
| 5 | Server | Nhạc dừng ngoài ý muốn quá 25 giây: gửi lại **cùng link** (`MUSIC_REOPENED`), playlist phát lại từ bài đầu |

Giữ nguyên, không đổi:

- `watch?v=<bài>&list=<id>`, `watch?v=<bài>`, `youtu.be/<bài>`: link đã chỉ rõ bài phát.
- `music.youtube.com/browse/MPREb_...` (trang album mở từ thanh địa chỉ trình duyệt): trong link không có mã playlist, đổi được thì phải tra mạng. Link chia sẻ album của YouTube Music là dạng `playlist?list=OLAK5uy_...`, nên dùng link chia sẻ.
- Link không có `list=` hoặc `list=` rỗng.

## 3. Đã kiểm tra những gì

Chưa thử trên iPhone. Đã kiểm tra trên máy Mac ngày 07/12/2026:

- **Link mở bằng app, không phải Safari:** file `https://music.youtube.com/.well-known/apple-app-site-association` giao mọi đường dẫn (`*`, trừ `/premium`, `/music_premium...`, `/redirect`) cho app YouTube Music (`com.google.ios.youtubemusic`). File của `www.youtube.com` giao `/watch` và `/playlist` cho app YouTube (`com.google.ios.youtube`).
- **`watch?list=` không có `v=` bắt đầu từ bài đầu:** mở `https://www.youtube.com/watch?list=PLFgquLnL59alCl_2TQvOiD5Vgm1hCaGSI` (playlist công khai *Popular Music Videos*), dữ liệu trang có `currentVideoEndpoint.watchEndpoint.index = 0` và `currentIndex: 0`. Đây là trang web; app dùng cùng hệ thống phía máy chủ YouTube nhưng chưa được thử.
- Test Go: `TestLaunchURLYouTube` (các dạng link), `TestYouTubePlaylistOpensFromFirstTrack` (engine gửi link `watch?list=` và vẫn gửi `play`).

## 4. Mã nguồn

- `music-orchestrator-be/internal/models/launch.go`: `LaunchURL` gọi `youtubePlayLink` cho nền tảng `youtube`. `PlaysOnOpen` vẫn trả `false` cho YouTube để server gửi `play` dự phòng.
- `music-orchestrator-be/internal/scheduler/engine.go`: `launchLink` đặt `run.link = models.LaunchURL(...)`; `pressPlay` gửi `play`; `reopen` gửi lại `run.link`.
- Test: `internal/models/launch_test.go`, `internal/scheduler/youtube_test.go`.

## 5. Thử trên iPhone

Cần máy cắm vào Mac, phím tắt `MusicBridgeRunner` đang chạy, worker của máy đó đang tắt để không chen lệnh (giống [mục 7c của SPOTIFY.md](SPOTIFY.md#7-kiểm-tra-lại-khi-spotify-đổi)).

1. Mở YouTube Music, phát một album **khác**, tua tới giữa bài rồi dừng. Đây là trạng thái gây lỗi trước đây.
2. Ghi log: `pymobiledevice3 syslog live -e 'PlaybackState changed|is.workflow.actions.(openurl|pausemusic)|youtubemusic' -o raw.log`.
3. Gửi lệnh qua API Dashboard (đã đăng nhập): `POST /api/v1/admin/devices/<device_id>/command` với `{"action":"open_url","platform":"youtube","url":"https://music.youtube.com/watch?list=<id playlist>"}`.
4. Đúng khi: app mở trình phát của playlist mới ở **bài 1, từ giây 0**, và log có `PlaybackState changed from Paused to Playing` cho YouTube Music. Chụp màn hình (`pymobiledevice3 developer dvt screenshot`) để xem tên bài.
5. Nếu app mở playlist mà chưa phát: gửi `{"action":"play","platform":"youtube"}` và xem có phát từ bài 1 không (đây là đường dự phòng server đang dùng).
6. Thử thêm khi YouTube Music đã tắt hẳn (vuốt tắt), và sau khi Apple Music đang phát.

Nếu link `watch?list=` tự phát chắc chắn cả khi app đã tắt, có thể cho `PlaysOnOpen` trả `true` với YouTube để bỏ bước `play` (như Amazon, Spotify). Nếu app bỏ qua link hoặc không phát từ bài 1, cách tiếp theo là tra bài đầu playlist rồi gửi `watch?v=<bài đầu>&list=<id>` (giống cách làm Spotify), cần đọc trang YouTube từ server.

## 6. Lịch sử

- **07/12/2026:** Người dùng báo YouTube phát tiếp hàng phát cũ thay vì phát playlist từ đầu. Server đổi `playlist?list=` sang `watch?list=`, vẫn gửi `play` dự phòng. Kiểm tra file apple-app-site-association và trang `watch?list=` trên web (mục 3). Đã chạy `go vet` và `go test -race ./...`. Chưa thử trên iPhone, chưa deploy.

## 7. Nguồn tham khảo

- `https://music.youtube.com/.well-known/apple-app-site-association`, `https://www.youtube.com/.well-known/apple-app-site-association`: đường dẫn mở app YouTube Music và YouTube.
