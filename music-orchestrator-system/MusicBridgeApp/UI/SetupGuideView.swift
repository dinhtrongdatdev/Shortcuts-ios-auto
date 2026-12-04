import SwiftUI
import UIKit

/// The iPhone setup steps (see shortcuts/SHORTCUT_SETUP_GUIDE.md), with copy
/// buttons for every exact text to type into Shortcuts. Written against the
/// Vietnamese Shortcuts app on iOS 16, with the English names alongside.
struct SetupGuideView: View {
    let shortcutName: String
    let backendURL: String
    @ObservedObject var localServer: LocalHttpServer

    private var nextActionURL: String {
        "http://127.0.0.1:\(localServer.portNumber)/next?rid="
    }

    var body: some View {
        List {
            Section(header: Text("Vì sao bắt buộc cần Apple Shortcuts")) {
                Text("App MusicBridge chỉ nhận lệnh từ server, giữ chạy nền bằng âm thanh 0dB và mở cổng nội bộ 127.0.0.1:\(localServer.portNumber). iOS không cho app đang chạy nền tự mở ứng dụng nhạc hay bấm Play/Next, nên phím tắt \(shortcutName) làm việc đó: lấy lệnh từ cổng nội bộ, mở link album và bấm Play/Pause, Skip Forward.")
                    .font(.callout)
                Text("Thiếu phím tắt, Dashboard báo \"Shortcuts: chưa chạy\" và server tạm dừng điều phối.")
                    .font(.callout)
                    .foregroundColor(.secondary)
            }

            Section(header: Text("Bước 1 · Tạo phím tắt (8 hành động)"),
                    footer: Text("Không cần đặt biến hay dùng Từ điển. App tự chờ lệnh, nên phím tắt không cần hành động Chờ.")) {
                CopyRow(label: "Tên phím tắt (đặt chính xác)", value: shortcutName)
                ForEach(Self.buildTips) { tip in
                    StepRow(step: tip)
                }
                ForEach(Self.shortcutActions(nextActionURL: nextActionURL)) { step in
                    StepRow(step: step)
                }
                VerifyRow(text: "Bấm ▶ chạy thử khi app đang bật: \"Shortcuts poll gần nhất\" cập nhật liên tục. Bấm ■ để dừng.")
                PollStatusRow(lastPollAt: localServer.lastPollAt)
                OpenShortcutsButton()
            }

            Section(header: Text("Bước 2 · Cấp quyền một lần")) {
                StepRow(step: GuideStep(
                    marker: "1",
                    title: "Cho phép kết nối 127.0.0.1",
                    detail: "Lần chạy thử đầu tiên, iOS hỏi quyền cho phím tắt kết nối tới 127.0.0.1: chọn Luôn cho phép (Always Allow). Lần đầu gặp link album cũng có thể bị hỏi quyền mở ứng dụng: chọn Luôn cho phép.",
                    copies: []))
                StepRow(step: GuideStep(
                    marker: "2",
                    title: "Chạy khi khoá màn hình (nếu có)",
                    detail: "Trong phím tắt, chạm ⓘ ở thanh dưới → nếu thấy Cho phép chạy khi bị khoá (Allow Running When Locked) thì bật. Một số bản iOS 16 không có mục này: bỏ qua bước này.",
                    copies: []))
                VerifyRow(text: "Khoá màn hình 1 phút rồi mở app: \"Shortcuts poll gần nhất\" vẫn mới.")
            }

            Section(header: Text("Bước 3 · Tự chạy lại phím tắt"),
                    footer: Text("Phím tắt → tab Tự động hoá → Tạo mục tự động hoá cá nhân (hoặc dấu + ở góc trên). Ở màn hình cuối, tắt Hỏi trước khi chạy (Ask Before Running) → chọn Không hỏi (Don't Ask) → Xong. iOS 17 trở lên: chọn Chạy ngay lập tức (Run Immediately).")) {
                StepRow(step: GuideStep(
                    marker: "A",
                    title: "Khi mở app (nên làm)",
                    detail: "Chọn Ứng dụng (App) → Chọn → tích MusicBridgeApp → Xong → để tích Được mở (Is Opened) → Tiếp → Thêm tác vụ → tìm Chạy phím tắt (Run Shortcut) → chạm chữ Phím tắt màu xanh → chọn phím tắt bên dưới → Tiếp.",
                    copies: [shortcutName]))
                StepRow(step: GuideStep(
                    marker: "B",
                    title: "Khi có thông báo dừng (chỉ iOS mới)",
                    detail: "Nếu danh sách có Thông báo (Notification): chọn ứng dụng MusicBridgeApp, lọc nội dung chứa cụm bên dưới → Chạy phím tắt. iOS 16 không có mục này: bỏ qua, mục A và C đã đủ.",
                    copies: [ShortcutWatchdog.stalledPhrase, shortcutName]))
                StepRow(step: GuideStep(
                    marker: "C",
                    title: "Theo giờ (tuỳ chọn)",
                    detail: "Chọn Thời gian trong ngày (Time of Day), ví dụ 08:00, lặp Hằng ngày → Tiếp → Thêm tác vụ → Chạy phím tắt → chọn phím tắt bên dưới → Tiếp. Bản đang chạy sẽ tự thoát, không bị chạy trùng.",
                    copies: [shortcutName]))
                VerifyRow(text: "Mở app MusicBridgeApp: phím tắt tự chạy, không cần bấm tay.")
            }

            Section(header: Text("Bước 4 · Voice Control cho nút Play")) {
                StepRow(step: GuideStep(
                    marker: "1",
                    title: "Bật Khẩu lệnh (Voice Control)",
                    detail: "Cài đặt → Trợ năng → Khẩu lệnh (Voice Control) → Bật, ngôn ngữ English (United States).",
                    copies: []))
                StepRow(step: GuideStep(
                    marker: "2",
                    title: "Loa ngoài, âm lượng từ 50%",
                    detail: "Không cắm tai nghe, không kết nối Bluetooth hay AirPlay. Nếu âm thanh không ra loa iPhone, app bỏ qua lần đọc và ghi ASSISTIVE_SKIPPED lên Dashboard.",
                    copies: []))
                VerifyRow(text: "Khi server mở album, loa đọc \"Tap Play\" sau khoảng 4.5 giây và nhạc bắt đầu phát.")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Hướng dẫn thiết lập")
    }

    /// How to put actions where they belong; the usual stumbling block.
    static let buildTips: [GuideStep] = [
        GuideStep(marker: "•", title: "Cách thêm hành động",
                  detail: "Chạm Thêm tác vụ (hoặc ô tìm kiếm ở dưới), gõ tên hành động. Chạm vào kết quả thì hành động được thêm vào CUỐI phím tắt; muốn đặt vào giữa (bên trong Lặp lại hoặc Nếu) thì giữ ngón tay trên kết quả và kéo thả vào đúng chỗ. Hành động đã thêm cũng kéo lên xuống được.",
                  copies: []),
        GuideStep(marker: "•", title: "Cách chọn đầu vào màu xanh",
                  detail: "Chạm vào ô màu xanh nhạt (vd. \"Đầu vào\", \"URL\") → Chọn biến (Select Variable) → chạm vào ô Văn bản ở hành động 4 (riêng hành động 4 thì chạm ô Nội dung của URL ở hành động 3).",
                  copies: []),
    ]

    /// The 8 actions of MusicBridgeRunner, in order (same as
    /// shortcuts/make_runner_shortcut.py).
    static func shortcutActions(nextActionURL: String) -> [GuideStep] {
        [
            GuideStep(marker: "1", title: "Số ngẫu nhiên (Random Number)",
                      detail: "Nằm ngoài cùng, đầu phím tắt. Tối thiểu 100000, tối đa 999999.",
                      copies: ["100000", "999999"]),
            GuideStep(marker: "2", title: "Lặp lại (Repeat)",
                      detail: "Chạm số lần và gõ 100000. Hành động 3–8 phải nằm giữa Lặp lại và Kết thúc lặp lại.",
                      copies: ["100000"]),
            GuideStep(marker: "3", title: "Lấy nội dung của URL (Get Contents of URL)",
                      detail: "Chạm ô URL, dán URL bên dưới, rồi chạm biến Số ngẫu nhiên trên thanh phía trên bàn phím để chèn ngay sau \"rid=\". Không cần mở Hiện thêm: mặc định GET là đúng.",
                      copies: [nextActionURL]),
            GuideStep(marker: "4", title: "Văn bản (Text)",
                      detail: "Chạm vào ô văn bản, chọn biến Nội dung của URL trên thanh phía trên bàn phím. Bước này đổi câu trả lời thành chữ, để Nếu so sánh đúng và Mở URL nhận đúng link album.",
                      copies: []),
            GuideStep(marker: "5", title: "Nếu (If) · bắt đầu bằng · http",
                      detail: "Đầu vào: Văn bản. Điều kiện: bắt đầu bằng (begins with), gõ http. Kéo Mở URL (Open URLs) vào giữa Nếu và Nếu không; đầu vào của Mở URL cũng là Văn bản.",
                      copies: ["http"]),
            GuideStep(marker: "6", title: "Nếu · là · play_pause",
                      detail: "Đầu vào: Văn bản. Điều kiện: là (is). Kéo Phát/Tạm dừng (Play/Pause) vào trong Nếu.",
                      copies: ["play_pause"]),
            GuideStep(marker: "7", title: "Nếu · là · next",
                      detail: "Đầu vào: Văn bản. Điều kiện: là. Kéo Bỏ qua tới (Skip Forward) vào trong Nếu. Không thấy thì tìm \"bỏ qua\" hoặc \"skip\".",
                      copies: ["next"]),
            GuideStep(marker: "8", title: "Nếu · là · exit",
                      detail: "Đầu vào: Văn bản. Điều kiện: là. Kéo Dừng phím tắt này (Stop This Shortcut) vào trong Nếu.",
                      copies: ["exit"]),
        ]
    }
}

struct GuideStep: Identifiable {
    let marker: String
    let title: String
    let detail: String
    /// Exact texts to type in Shortcuts; each gets a copy button.
    let copies: [String]

    var id: String { marker + title }
}

private enum Clipboard {
    static func copy(_ text: String) {
        UIPasteboard.general.string = text
        UINotificationFeedbackGenerator().notificationOccurred(.success)
    }
}

private struct StepRow: View {
    let step: GuideStep

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(step.marker)
                    .font(.caption.bold())
                    .monospacedDigit()
                    .frame(minWidth: 22)
                    .padding(.vertical, 2)
                    .background(Capsule().fill(Color.accentColor.opacity(0.15)))
                Text(step.title)
                    .font(.subheadline.bold())
            }
            if !step.detail.isEmpty {
                Text(step.detail)
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
            if !step.copies.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(step.copies, id: \.self) { value in
                            CopyChip(value: value)
                        }
                    }
                }
            }
        }
        .padding(.vertical, 2)
    }
}

/// A small "copy this exact text" button.
private struct CopyChip: View {
    let value: String
    @State private var copied = false

    var body: some View {
        Button {
            Clipboard.copy(value)
            copied = true
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { copied = false }
        } label: {
            HStack(spacing: 4) {
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
                Text(value)
                    .font(.system(.caption, design: .monospaced))
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(Capsule().fill(Color.accentColor.opacity(copied ? 0.3 : 0.12)))
        }
        .buttonStyle(.borderless)
        .accessibilityLabel("Sao chép \(value)")
    }
}

/// A labelled value with a full-size copy button, for long texts like URLs.
private struct CopyRow: View {
    let label: String
    let value: String
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(.caption)
                .foregroundColor(.secondary)
            HStack(alignment: .center) {
                Text(value)
                    .font(.system(.callout, design: .monospaced))
                    .lineLimit(2)
                    .textSelection(.enabled)
                Spacer(minLength: 8)
                Button {
                    Clipboard.copy(value)
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { copied = false }
                } label: {
                    Label(copied ? "Đã chép" : "Sao chép", systemImage: copied ? "checkmark" : "doc.on.doc")
                        .font(.caption.bold())
                }
                .buttonStyle(.borderless)
            }
        }
        .padding(.vertical, 2)
    }
}

private struct VerifyRow: View {
    let text: String

    var body: some View {
        Label(text, systemImage: "checkmark.seal")
            .font(.caption)
            .foregroundColor(.green)
    }
}

private struct PollStatusRow: View {
    let lastPollAt: Date?

    var body: some View {
        HStack {
            Text("Shortcuts poll gần nhất")
                .font(.caption)
            Spacer()
            if let last = lastPollAt {
                Text(last, style: .relative)
                    .font(.caption.bold())
                    .foregroundColor(.green)
            } else {
                Text("Chưa thấy phím tắt gọi tới")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
        }
    }
}

private struct OpenShortcutsButton: View {
    var body: some View {
        Button {
            if let url = URL(string: "shortcuts://") {
                UIApplication.shared.open(url)
            }
        } label: {
            Label("Mở app Phím tắt", systemImage: "arrow.up.forward.app")
        }
    }
}
