# Spotify: tự phát album/playlist trên iPhone

Tài liệu này ghi lại cách server làm cho app Spotify trên iPhone tự phát album/playlist, những gì đã thử (cả cách không chạy), và cách kiểm tra lại khi Spotify đổi. **Mỗi khi sửa phần Spotify, cập nhật tài liệu này** (mục 8 ghi lịch sử). Tài liệu tương tự cho Amazon Music: [`AMAZON_MUSIC.md`](AMAZON_MUSIC.md), cho YouTube: [`YOUTUBE.md`](YOUTUBE.md).

Ràng buộc từ đầu: **không dùng SDK, Spotify Web API hay tài khoản developer**. Mọi thứ dưới đây chỉ dùng link mở app và trang web công khai của Spotify.

## 1. Tóm tắt

| Bước | Ai làm | Chi tiết |
|---|---|---|
| 1 | Server | Album Spotify trong danh sách (`https://open.spotify.com/album/<id>` hoặc `/playlist/<id>`) |
| 2 | Server | Đọc trang nhúng `https://open.spotify.com/embed/album/<id>`, lấy **bài đầu tiên phát được** |
| 3 | Server | Gửi `open_url` với link `https://open.spotify.com/track/<bài đầu>?context=spotify%3Aalbum%3A<id>` |
| 4 | Phím tắt | *Mở URL* link đó → app Spotify mở album và **tự phát từ bài đầu** |
| 5 | Server | **Không** gửi `play` (Play/Pause là nút đảo, bấm sẽ dừng nhạc) |
| 5b | Server | 12 giây sau khi gửi link mà iPhone vẫn báo nhạc dừng (Spotify thỉnh thoảng bỏ qua link, xem 7e): gửi lại **cùng link** một lần, Nhật ký ghi `SPOTIFY_START_RETRY` |
| 6 | Server | Các bài sau: `next` → phím tắt *Skip Forward* → Spotify chuyển bài trong album |

Khi bước 2 lỗi: album mở bằng link gốc (chỉ hiện trang) rồi được bấm Play như trước, Nhật ký ghi `SPOTIFY_LINK_FAILED`.

## 2. Các dạng link đã thử

Thử ngày 06/12/2026 trên iPhone 8 Plus (iOS 16.7), Spotify 9.2.6, tài khoản đang dùng thử Premium. Link được mở bằng hành động *Mở URL* của phím tắt `MusicBridgeRunner`.

| Link | Kết quả |
|---|---|
| `https://open.spotify.com/album/<id>`, `/playlist/<id>` | Mở trang, **không phát** |
| `spotify://album/<id>`, `spotify://playlist/<id>` | Mở trang, không hỏi Allow, **không phát** |
| `spotify://album/<id>/play` | iOS báo **"Couldn't Open Link"** |
| `https://open.spotify.com/track/<bài trong album>?context=spotify%3Aalbum%3A<id>` | **Mở album và phát từ bài đó** ✔ |
| Như trên với `spotify%3Aplaylist%3A<id>` | **Mở playlist và phát từ bài đó** ✔ |
| `https://open.spotify.com/track/<bài KHÔNG thuộc album>?context=spotify%3Aalbum%3A<id>` | Chỉ phát **riêng bài đó** ("1 song"), bỏ qua album |

Các tình huống đã thử với link đúng (dòng ✔), lấy thời gian từ lúc phím tắt chạy *Mở URL* tới lúc iOS báo Spotify đang phát:

| Tình huống | Kết quả |
|---|---|
| Spotify đang mở, đang dừng | Phát sau ~1,2 giây |
| Spotify đã tắt hẳn (cold start) | Tự mở và phát sau ~8 giây |
| Apple Music đang phát | Phát sau ~2,3 giây. App MusicBridge tự dừng Apple Music trước (`leaveAppleMusic` trong `MusicBridgeApp/Core/AppleMusicStarter.swift`) |
| Spotify đang phát album khác | Chuyển thẳng sang album mới, **không cần** `pause` trước |
| Spotify đang phát bài 2 của chính playlist đó, gửi lại cùng link | Phát lại **từ bài đầu** |
| `next` sau khi link phát | Sang bài kế trong album/playlist |

Chưa thử (không cần vì dạng `context` đã chạy): `?play=true`, hậu tố `:autoplay:true` (theo diễn đàn Spotify đã bị bỏ), `spotify-action://...`, `spotifyexternal://...`, `spotify://track/<id>?context=...`.

## 3. Vì sao các cách khác không dùng được

- **Shortcuts không có hành động Spotify** trên iPhone thử (iOS 16). Spotify có quyền Siri nhưng không có hành động nào hiện trong Shortcuts.
- **Play/Pause của Shortcuts** (`is.workflow.actions.playpause`/`pausemusic`) đi tới ứng dụng phát gần nhất theo MediaRemote, không phải ứng dụng vừa mở. Sau khi chuyển từ Apple Music, iOS còn mở lại Apple Music để phát, kể cả khi Apple Music đã bị tắt.
- **Nút "Mở trong app" của trình phát web Spotify** chỉ tạo link `https://open.spotify.com/<loại>/<id>?go=1&sp_cid=…&utm_source=spotify_web_player&utm_medium=mobile&fallback=getapp&app_open_trigger=user_action&sp_origin=mwp`: không có tham số phát (đọc từ mã `mobile-web-player.*.js`).
- URL scheme khai báo trong `Info.plist` của Spotify 9.2.6: `spotify`, `spotify-action`, `spotify-sentinel`, `spotifyexternal` (tích hợp BMW), `spotify-auth-music`, `spotifywaze`, các scheme đăng nhập Facebook/Google. Domain universal link gồm `open.spotify.com`, `play.spotify.com`, `spotify.link`, `spotify.app.link`.

## 4. Trang nhúng (embed)

- Địa chỉ: `https://open.spotify.com/embed/album/<id>` hoặc `/embed/playlist/<id>`. Đây là trình phát mà các trang web nhúng, không cần đăng nhập, khoảng 6–11 KB, trả về được cho client Go mặc định (không cần User-Agent trình duyệt).
- Dữ liệu nằm trong `<script id="__NEXT_DATA__" type="application/json">`, đường dẫn `props.pageProps.state.data.entity`:
  - `uri`: `spotify:album:<id>` / `spotify:playlist:<id>` (server kiểm tra khớp với link).
  - `trackList[]`: các bài theo thứ tự, mỗi bài có `uri` (`spotify:track:<id>`, playlist podcast có thể có `spotify:episode:...`) và `isPlayable`.
- Server lấy bài đầu tiên có `uri` dạng `spotify:track:` và `isPlayable` khác `false`.
- Album/playlist không tồn tại: trang vẫn trả **HTTP 200** nhưng `props.pageProps.status` là `404` và không có `state`. Server báo "Spotify không tìm thấy ...".
- `trackList` còn cho biết tổng số bài: hiện **chưa dùng**. Tổng số bài album Spotify vẫn nhập tay ở nút Sửa.

## 5. Mã nguồn

| File | Nội dung |
|---|---|
| `music-orchestrator-be/internal/spotifylink/spotifylink.go` | `Ref` (nhận link album/playlist, có `/intl-xx/`, `?si=`, `/user/<tên>/playlist/`), `PlayLink` (tạo link), `FirstTrack` (đọc trang nhúng), `Resolver` (tải trang, nhớ kết quả) |
| `music-orchestrator-be/internal/scheduler/engine.go` | Interface `SpotifyLinks`, `SetSpotifyLinks`, `launchLink` (tìm link một lần mỗi album), `albumRun.link` / `albumRun.playsOnOpen` / `albumRun.checkStart` dùng cho `playAlbum`, `reopen`, `pressPlay`, `confirmStart` (gửi lại link khi vẫn dừng sau `startCheckSec` = 12 giây) |
| `music-orchestrator-be/cmd/server/main.go` | `engine.SetSpotifyLinks(&spotifylink.Resolver{})` |
| `music-orchestrator-be/internal/models/launch.go` | `LaunchURL` / `PlaysOnOpen` cho Apple, Amazon; Spotify không qua đây |
| `internal/spotifylink/spotifylink_test.go` | Test `Ref`, `PlayLink`, `FirstTrack` (trang giả cùng cấu trúc), cache, lỗi, huỷ |
| `internal/scheduler/spotify_test.go` | Engine: gửi link phát và không gửi `play`; lỗi thì quay về link gốc + `play`; mở lại dùng cùng link, chỉ tra một lần; link bị bỏ qua thì gửi lại sau 12 giây (cả lúc mở album lẫn lúc mở lại), đang phát thì không gửi lại |

Thời gian nhớ kết quả (`spotifylink.go`): album 24 giờ, playlist 1 giờ (bảng xếp hạng đổi hằng ngày; bài đầu cũ đã rời playlist thì link chỉ phát riêng bài đó), lỗi 5 phút (Spotify trục trặc không làm chậm mọi lần mở album). Lượt tra bị huỷ do worker dừng thì không được nhớ.

Link không đổi: bài hát lẻ, nghệ sĩ, podcast, link rút gọn `spotify.link/...`. Các link này mở nguyên và được bấm Play như cũ.

## 6. Giới hạn đã biết

- **Chưa thử với tài khoản Spotify Free.** Theo Spotify, Free trên điện thoại giới hạn số lần bỏ bài mỗi giờ và nhiều playlist chỉ phát ngẫu nhiên: nhịp `next` mỗi 20–30 giây có thể không chạy.
- Nếu Spotify đổi cấu trúc trang nhúng, `FirstTrack` báo lỗi, Nhật ký ghi `SPOTIFY_LINK_FAILED` và album quay về cách cũ (chỉ mở trang + Play). Xem mục 7.
- Nếu Spotify bỏ tham số `context`, link sẽ chỉ phát riêng bài đầu.

## 7. Kiểm tra lại khi Spotify đổi

**a. Trang nhúng còn đúng cấu trúc không** (chạy trên máy bất kỳ):

```bash
curl -sS --compressed https://open.spotify.com/embed/album/4aawyAB9vmqN3uQ7FjRGTy | python3 -c 'import sys,re,json; d=json.loads(re.search(r"__NEXT_DATA__\" type=\"application/json\">(.*?)</script>",sys.stdin.read(),re.S).group(1)); e=d["props"]["pageProps"]["state"]["data"]["entity"]; print(e["uri"], e["trackList"][0]["uri"])'
```

Đúng thì in ra `spotify:album:4aawyAB9vmqN3uQ7FjRGTy spotify:track:6OmhkSOpvYBokMKQxpIGx2` (album *Global Warming* của Pitbull, bài 1 *Global Warming (feat. Sensato)*).

**b. Test Go:** trong `music-orchestrator-be`, chạy `go test ./internal/spotifylink ./internal/scheduler`.

**c. Thử trên iPhone** (cần máy cắm vào Mac, phím tắt `MusicBridgeRunner` đang chạy, worker của máy đó đang tắt để không chen lệnh):

1. Ghi log iPhone bằng `pymobiledevice3 syslog live -e '<regex>' -o raw.log`, với regex bắt `PlaybackState changed`, `identifier: is.workflow.actions.(openurl|pausemusic|skipforward)` và `item:<spotify:track`.
2. Gửi lệnh tới máy qua API Dashboard (đã đăng nhập): `POST /api/v1/admin/devices/<device_id>/command` với `{"action":"open_url","platform":"spotify","url":"<link>"}`; `{"action":"next","platform":"spotify"}` để thử chuyển bài; `{"action":"pause","platform":"spotify"}` để dừng.
3. Link phát được khi log có dòng `PlaybackState changed from Paused to Playing for ... client-com.spotify.client` và dòng `item:<spotify:track:<id bài>` là bài trong link. Chụp màn hình (`pymobiledevice3 developer dvt screenshot`) để xem Spotify mở đúng album, bài đầu tô xanh.
4. Log riêng của app Spotify không ghi cách xử lý link; chỉ nhìn được qua MediaRemote (dòng trên) và tên ngữ cảnh trong các dòng đọc cài đặt (`...spotify:playlist:<id>...`).

**d. Xem lại chuyện đã xảy ra** (không cần ghi log từ trước): iPhone tự lưu log hệ thống, lấy về được khi máy cắm vào Mac.

```bash
pymobiledevice3 syslog collect --start-time <giờ bắt đầu, unix timestamp> phone.logarchive
```

```bash
/usr/bin/log show phone.logarchive --start '2026-12-06 10:40:30' --end '2026-12-06 10:43:10' --style compact --predicate 'eventMessage CONTAINS "PlaybackState changed from" OR eventMessage CONTAINS "Running action <WFOpenURLAction" OR eventMessage CONTAINS "Running action <WFPlayPauseAction" OR eventMessage CONTAINS "Running action <WFSkip"'
```

Giờ trong `log show` là giờ máy Mac (giờ Việt Nam), còn Nhật ký trên Dashboard dùng UTC (chậm 7 giờ). Trong zsh phải gõ `/usr/bin/log`, vì `log` là lệnh có sẵn của zsh. Mỗi hành động của phím tắt hiện nhiều dòng (`requiresRemoteExecution` ...); chỉ dòng `Running action` là lúc bắt đầu chạy.

**e. Dấu hiệu lỗi đã gặp**

| Dấu hiệu | Nguyên nhân | Cách xử lý |
|---|---|---|
| Spotify mở nhưng không phát. Log iPhone có `WFPlayPauseAction` khoảng 7 giây sau `WFOpenURLAction` của Spotify, hành động này chạy ~32 giây mới xong. Nhật ký có `MUSIC_REOPENED` / `MUSIC_STILL_STOPPED` cho Spotify, **không** có `SPOTIFY_LINK_FAILED` | Server đang chạy bản **cũ** (trước commit `ba98879`): gửi link gốc rồi bấm Play | Deploy lại server từ `main` |
| Nhật ký có `SPOTIFY_LINK_FAILED` | Server không đọc được trang nhúng (mạng, Spotify lỗi, trang đổi cấu trúc) | Chạy lệnh ở mục 7a **trên máy chủ**; sửa `FirstTrack` nếu cấu trúc đổi |
| Spotify đôi khi **bỏ qua** link: log iPhone có `Received request to open "com.spotify.client" with url "https:…"` nhưng không có `Paused -> Playing … com.spotify.client`; Nhật ký có `SPOTIFY_START_RETRY` khoảng 12 giây sau khi mở và lần gửi lại **cùng link** thì phát (bản trước: `next` rơi vào Spotify đang dừng, khoảng 30 giây sau mới có `MUSIC_REOPENED`) | Chưa rõ, nằm trong app Spotify: cùng link, cùng tiến trình Spotify, lần đầu bỏ qua, lần sau phát. Gặp 1 trong khoảng 9 lần mở ngày 06/12 (máy khoá màn hình, nhưng lần mở thành công 11:01 cũng khoá màn hình) | Server gửi lại cùng link khi iPhone vẫn báo dừng 12 giây sau lúc gửi (`confirmStart`, Nhật ký ghi `SPOTIFY_START_RETRY`, không tính vào số lần mở lại). Lần gửi lại vẫn bị bỏ qua thì server mở lại album sau 25 giây như cũ (`MUSIC_REOPENED`, tối đa 2 lần). Trước bản này: khoảng 40 giây im lặng ở bài đầu |
| Card **⚠️ iPhone cần kiểm tra tài khoản** ghi *"⚠️ Lỗi tài khoản"* ở ô Spotify của một máy; Nhật ký có `PLATFORM_BLOCKED` sau 2 lần `MUSIC_STILL_STOPPED` hoặc `ALBUM_NOT_PLAYED` cho album Spotify của máy đó | 2 album Spotify khác nhau liên tiếp mở mà không phát trên máy đó (nếu danh sách chỉ có 1 album Spotify thì album đó 2 lần không phát): tài khoản Spotify bị đăng xuất hoặc hết gói, mạng không tới Spotify, hoặc app Spotify kẹt. Server không phân biệt được các nguyên nhân này | Server ngừng mở album Spotify trên máy đó, **không tự thử lại**, và phát nền tảng khác. Trên máy: mở Spotify, kiểm tra đã đăng nhập và phát tay được; ghi log theo mục 7d nếu cần; rồi bấm **✓ Đã sửa tài khoản** ở ô Spotify trên card. Album Spotify kế tiếp là lượt thử; không phát thì ngừng lại và Telegram báo lại. Xem README, mục *Nền tảng lỗi: iPhone cần kiểm tra tài khoản* |
| iPhone mở album Spotify trong **Safari** và không phát gì; với app 4.6: dashboard ghi *"⚠️ chưa cài app"* ở cột Nền tảng, Nhật ký có `PLATFORM_BLOCKED` *"iPhone báo chưa cài app Spotify"* | Máy chưa cài app Spotify (iOS mở link `https` của nền tảng trong Safari) | App 4.6 kiểm tra (scheme `spotify`) lúc kết nối, mỗi 10 phút và mỗi lần mở MusicBridgeApp: server tạm ngưng Spotify trên máy đó ngay, không tự thử lại, và app không đưa link của app thiếu cho phím tắt (ACK `SKIP_OPEN_URL`). Cài app Spotify và đăng nhập, rồi mở MusicBridgeApp: server tự gỡ. **Đã sửa tài khoản** không gỡ được loại này. App cũ hơn 4.6 thì theo dòng trên. Xem README, mục *Chưa cài app nhạc* |
| Spotify phát riêng một bài (trang "1 song") thay vì album | Bài đầu đã nhớ không còn trong playlist, hoặc Spotify bỏ tham số `context` | Chờ hết 1 giờ nhớ (playlist) hoặc khởi động lại server; nếu vẫn vậy, thử lại các dạng link ở mục 2 |

## 8. Lịch sử

- **06/12/2026:** Thêm link bài hát + `context` và đọc bài đầu từ trang nhúng (commit `ba98879`, merge `290be34`). Trước đó album Spotify chỉ mở trang rồi bấm Play, nên Play thường rơi vào Apple Music.
- **06/12/2026, 10:41:** Chạy thật nhưng Spotify không phát: server khi đó còn là bản cũ (log iPhone có Play/Pause 7 giây sau khi mở link, xem mục 7e). Album Amazon trong cùng lượt đã mở bằng `amznmp3://` nhưng app Amazon trên iPhone số 2 cũng không phát; sau đó Amazon được tắt cho máy này.
- **06/12/2026, 11:00–11:04:** Chạy thật trên server đã deploy bản mới, iPhone số 2, danh sách Apple Music + playlist Top 50: Spotify phát 1,7–2,5 giây sau khi mở link, không có Play/Pause sau đó; `next` chuyển bài 1 → 2 → 3; hết playlist server `pause` Spotify rồi mở Apple Music; vòng sau mở lại playlist thì phát lại từ bài 1.
- **06/12/2026, 11:05–11:13:** Thêm album thứ hai (`4faMbTZifuYsBllYHZsFKJ`). Chuyển thẳng từ playlist Spotify này sang album Spotify kia không cần `pause`. Lúc 11:09:54 (từ Apple Music sang album mới, máy khoá màn hình) Spotify nhận link nhưng không phát; server mở lại lúc 11:10:33 thì phát và album chạy đủ 3 bài. Các lần mở Spotify trước và sau đó (11:01, 11:04, 11:05, 11:06, 11:12) đều phát trong 1,5–2,5 giây. Xem dòng "bỏ qua link" ở mục 7e.
- **06/12/2026:** Thêm gửi lại link nhanh (`confirmStart`): 12 giây sau khi gửi link Spotify (lúc mở album và lúc mở lại) mà iPhone vẫn báo dừng thì gửi lại cùng link một lần, ghi `SPOTIFY_START_RETRY`; không chờ 25 giây và không gửi `next` vào lúc im lặng. 12 giây chừa chỗ cho Spotify khởi động nguội (phát sau khoảng 8 giây, app báo trạng thái sau 2 lần đọc cách nhau 1 giây). Đã chạy test Go; **chưa thử trên iPhone** (cần deploy server).
- **06/12/2026:** Server tự tạm ngưng một nền tảng trên một máy sau 2 album liên tiếp không phát (`PLATFORM_BLOCKED`), thử lại sau 30 phút, gấp đôi tới 6 giờ, và hiện card *Nền tảng đang lỗi* trên Dashboard kèm nút Thử lại ngay. Áp dụng cho Spotify như mọi nền tảng. Đã chạy test Go. Sau đó luật được sửa thành 2 album **khác nhau** (README, mục *Nền tảng lỗi*).
- **06/12/2026, 20:47–21:06, thử trên iPhone thật với Spotify đã đăng xuất:** iPhone XS Max (iOS 18.7.12), Spotify 9.2.6, app 4.5 (bản thử trỏ vào server mới chạy trên Mac). Danh mục gồm 2 album Spotify và 1 album Apple Music. Apple Music trên máy này cũng không phát (`MPMusicPlayerControllerErrorDomain error 6`).
  - Mỗi lần mở album Spotify, server gửi lại link sau 12 giây (`SPOTIFY_START_RETRY`), rồi mở lại 2 lần, nhưng Spotify vẫn không phát.
  - *Future Nostalgia* không phát 2 lần (20:50, 20:55). Lần thứ hai chỉ ghi `ALBUM_SILENT_AGAIN`, không tính thêm lỗi.
  - 21:05:31: *Spotify 2* cũng không phát. Server ghi `PLATFORM_BLOCKED` và tạm ngưng Spotify 30 phút. Telegram nhận 1 tin ⚠️ (gửi vào bot giả).
  - Mất 18 phút mới tạm ngưng, vì thứ tự album ngẫu nhiên đưa *Future Nostalgia* lên 2 lần, và vì Apple Music cũng không phát nên server chờ thêm giữa các album im lặng.
- **06/12/2026:** App 4.6 báo server máy có cài app Spotify không (`platform_status`). Thiếu app thì server tạm ngưng Spotify trên máy đó ngay và chỉ gỡ khi iPhone báo đã cài; app cũng không đưa link của app thiếu cho phím tắt, để iOS không mở nó trong Safari. Đã chạy test Go và build app.
- **06/12/2026, 21:52–21:58, thử app 4.6 trên iPhone thật chưa cài Spotify:** iPhone số 1 (iPhone 8, iOS 16.7.16), bản thử 4.6 trỏ vào server mới chạy trên Mac. Máy có Amazon Music và Apple Music, không có Spotify. Danh mục gồm 2 album Spotify, 1 Apple Music, 2 Amazon.
  - 21:52:17: máy kết nối (app 4.6). Cùng giây đó server ghi `PLATFORM_BLOCKED` *"iPhone báo chưa cài app Spotify"*, `blocked_until` năm 9999 (không tự thử lại). Telegram nhận 1 tin ⚠️ nhắc cài app (gửi vào bot giả). Amazon không bị tạm ngưng.
  - Trong 6 phút sau khi chạy phím tắt, server chỉ mở album Amazon; không có album Spotify nào được gửi, không có `PLATFORM_OFF` hay `PLATFORM_SWITCH` sang Spotify, máy không mở Safari.
- **06/12/2026:** Nền tảng bị tạm ngưng vì 2 album khác nhau không phát (thường do tài khoản Spotify bị thoát) **không còn tự thử lại** sau 30 phút…6 giờ: server chờ bấm **✓ Đã sửa tài khoản** trên card mới *iPhone cần kiểm tra tài khoản* (mỗi máy một dòng, mỗi nền tảng ghi Bật/Tắt cạnh lỗi). Lý do: Spotify bị đăng xuất vẫn được mở lại vài lần mỗi ngày. Đã chạy test Go và xem card trên dashboard chạy trên Mac. Đã deploy lên music.amz.pw cùng ngày (commit `6a4dd7e`, merge `6ef3fc6`).
- **06/12/2026:** Album hết giờ nghe mà nhạc chưa phát lần nào giờ ghi `ALBUM_NOT_PLAYED` và tính là album không phát, như `MUSIC_STILL_STOPPED`. Trước đó album ngắn (1–2 bài, nghe khoảng 20 giây) hết giờ trước khi mở lại đủ 2 lần và bị ghi là hoàn thành, nên tài khoản bị thoát không bao giờ bị phát hiện (gặp với Amazon Music trên production). Album duy nhất của nền tảng trong danh sách giờ được tính mỗi lần không phát. Áp dụng cho Spotify như mọi nền tảng. Đã chạy test Go; chưa deploy.

## 9. Nguồn tham khảo

- [Lemon8: link bài hát kèm context phát cả playlist](https://www.lemon8-app.com/@thehappyplanningclub/7460970904722342443?region=us)
- [Spotify Community: hậu tố autoplay bị bỏ](https://community.spotify.com/t5/Live-Ideas/All-Platforms-Configure-Autoplay-setting-when-opening-Spotify/idi-p/4899142)
- [Spotify Community: Autoplaying a playlist from Spotify URI](https://community.spotify.com/t5/iOS-iPhone-iPad/Autoplaying-a-playlist-from-Spotify-URI/m-p/1112763/highlight/true)
- [Spotify Community: Autoplay when clicking on a shared link](https://community.spotify.com/t5/Spotify-for-Developers/Autoplay-when-clicking-on-a-shared-link/m-p/5648300)
- [Spotify iOS Content Linking](https://developer.spotify.com/documentation/ios/tutorials/content-linking)
