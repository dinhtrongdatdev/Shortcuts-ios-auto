import SwiftUI
import UIKit

/// In-app copy of shortcuts/SHORTCUT_SETUP_GUIDE.md: the four iPhone setup
/// steps, with copy buttons for every exact text to type into Shortcuts.
struct SetupGuideView: View {
    let shortcutName: String
    let backendURL: String
    @ObservedObject var localServer: LocalHttpServer

    private var nextActionURL: String {
        "http://127.0.0.1:\(localServer.portNumber)/next-action?rid="
    }

    private var dashboardURL: String {
        backendURL.trimmingCharacters(in: CharacterSet(charactersIn: "/ ")) + "/admin"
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

            Section(header: Text("Bước 1 · Tạo phím tắt (15 hành động)"),
                    footer: Text("Ở hành động 6, 7 và 9, chọn đúng biến \"Từ điển\" của hành động 5 làm đầu vào. Lệnh \"wait\" không cần nhánh Nếu riêng.")) {
                CopyRow(label: "Tên phím tắt (đặt chính xác)", value: shortcutName)
                CopyRow(label: "URL cho hành động 4 (chèn biến RunnerID vào cuối)", value: nextActionURL)
                ForEach(Self.shortcutActions(shortcutName: shortcutName, nextActionURL: nextActionURL)) { step in
                    StepRow(step: step)
                }
                VerifyRow(text: "Chạy thử phím tắt khi app đang bật: \"Shortcuts poll gần nhất\" cập nhật vài giây một lần.")
                PollStatusRow(lastPollAt: localServer.lastPollAt)
                OpenShortcutsButton()
            }

            Section(header: Text("Bước 2 · Quyền chạy khi khoá màn hình")) {
                StepRow(step: GuideStep(
                    marker: "1",
                    title: "Cho phép chạy khi bị khoá",
                    detail: "Mở phím tắt \(shortcutName) → chạm tên phím tắt (hoặc ⓘ) → Chi tiết → Quyền riêng tư (Privacy) → bật Cho phép chạy khi bị khoá (Allow Running When Locked). Công tắc này nằm trong từng phím tắt (iOS 16.3+), không nằm trong Cài đặt → Phím tắt → Nâng cao.",
                    copies: []))
                StepRow(step: GuideStep(
                    marker: "2",
                    title: "Cấp quyền kết nối 127.0.0.1",
                    detail: "Chạy thử phím tắt một lần khi màn hình đang mở. Khi iOS hỏi quyền kết nối tới 127.0.0.1, chọn Luôn cho phép (Always Allow).",
                    copies: []))
                VerifyRow(text: "Khoá màn hình 1 phút: phím tắt vẫn gọi /next-action, không bị hộp thoại hỏi quyền chặn.")
                OpenShortcutsButton()
            }

            Section(header: Text("Bước 3 · Automation tự phục hồi"),
                    footer: Text("Vào Phím tắt → Tự động hoá → + → Tạo mục tự động hoá cá nhân. Mục nào cũng chọn Chạy ngay lập tức (Run Immediately) và tắt Thông báo khi chạy.")) {
                StepRow(step: GuideStep(
                    marker: "A",
                    title: "Khi mở App (bắt buộc)",
                    detail: "Ứng dụng (App) → MusicBridge → tích Được mở (Is Opened) → hành động Chạy phím tắt.",
                    copies: [shortcutName]))
                StepRow(step: GuideStep(
                    marker: "B",
                    title: "Khi có thông báo dừng",
                    detail: "Thông báo (Notification) → ứng dụng MusicBridge → lọc tiêu đề hoặc nội dung chứa cụm bên dưới → hành động Chạy phím tắt.",
                    copies: [ShortcutWatchdog.stalledPhrase, shortcutName]))
                Label("Cần thử trên máy thật: Apple chưa xác nhận trigger Thông báo cho chọn Chạy ngay lập tức. Nếu iOS chỉ cho Hỏi trước khi chạy, hãy chạm vào thông báo để mở app; mục A sẽ chạy phím tắt.",
                      systemImage: "exclamationmark.triangle")
                    .font(.caption)
                    .foregroundColor(.orange)
                StepRow(step: GuideStep(
                    marker: "C",
                    title: "Theo giờ (tuỳ chọn)",
                    detail: "Thời gian trong ngày (Time of Day), ví dụ 08:00, 14:00, 20:00 → Chạy phím tắt. Runner cũ còn sống sẽ tự thoát, không bị chạy trùng.",
                    copies: [shortcutName]))
                VerifyRow(text: "Mở App MusicBridge: phím tắt tự chạy ngay, không cần bấm tay.")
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

            Section(header: Text("Vận hành hằng ngày")) {
                StepRow(step: GuideStep(
                    marker: "1",
                    title: "Khởi chạy Bridge",
                    detail: "Nhập Backend URL và Device API Token (lấy ở tab 4 trên Dashboard), bấm \"1. Khởi chạy Bridge & Kết nối Backend\".",
                    copies: []))
                StepRow(step: GuideStep(
                    marker: "2",
                    title: "Chạy phím tắt",
                    detail: "Bấm \"2. Mở Apple Shortcuts\", hoặc để Automation tự chạy.",
                    copies: []))
                StepRow(step: GuideStep(
                    marker: "3",
                    title: "Kiểm tra trên Dashboard",
                    detail: "Cột tiến trình của máy hiện \"Shortcuts: đang chạy\" và ACK_OPEN_URL sau mỗi lần mở album.",
                    copies: []))
                CopyRow(label: "Địa chỉ Web Dashboard", value: dashboardURL)
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Hướng dẫn thiết lập")
    }

    /// The 15 actions of MusicBridgeRunner, in order.
    static func shortcutActions(shortcutName: String, nextActionURL: String) -> [GuideStep] {
        [
            GuideStep(marker: "1", title: "Số ngẫu nhiên (Random Number)",
                      detail: "Từ 100000 đến 999999.", copies: ["100000", "999999"]),
            GuideStep(marker: "2", title: "Đặt biến (Set Variable)",
                      detail: "Tên biến RunnerID = Số ngẫu nhiên.", copies: ["RunnerID"]),
            GuideStep(marker: "3", title: "Lặp lại (Repeat)",
                      detail: "100000 lần. Các hành động 4–13 nằm bên trong.", copies: ["100000"]),
            GuideStep(marker: "4", title: "Lấy nội dung của URL (Get Contents of URL)",
                      detail: "Phương thức GET. Dán URL rồi chèn biến RunnerID ngay sau \"rid=\".",
                      copies: [nextActionURL, "RunnerID"]),
            GuideStep(marker: "5", title: "Lấy từ điển từ đầu vào (Get Dictionary from Input)",
                      detail: "Đầu vào: Nội dung của URL.", copies: []),
            GuideStep(marker: "6", title: "Lấy giá trị từ điển (Get Dictionary Value)",
                      detail: "Khoá action trong Từ điển → Đặt biến CurrentAction.",
                      copies: ["action", "CurrentAction"]),
            GuideStep(marker: "7", title: "Lấy giá trị từ điển",
                      detail: "Khoá next_poll_sec trong Từ điển → Đặt biến PollSec.",
                      copies: ["next_poll_sec", "PollSec"]),
            GuideStep(marker: "8", title: "Nếu CurrentAction là exit",
                      detail: "→ Dừng phím tắt này (Stop This Shortcut) → Kết thúc Nếu.",
                      copies: ["exit"]),
            GuideStep(marker: "9", title: "Nếu CurrentAction là open_url",
                      detail: "→ Lấy giá trị từ điển khoá url trong Từ điển → Mở URL (Open URLs) → Kết thúc Nếu.",
                      copies: ["open_url", "url"]),
            GuideStep(marker: "10", title: "Nếu CurrentAction là play_pause",
                      detail: "→ Phát/Tạm dừng (Play/Pause) → Kết thúc Nếu.", copies: ["play_pause"]),
            GuideStep(marker: "11", title: "Nếu CurrentAction là next",
                      detail: "→ Bỏ qua tới (Skip Forward) → Kết thúc Nếu.", copies: ["next"]),
            GuideStep(marker: "12", title: "Nếu PollSec không có giá trị",
                      detail: "→ Số (Number) 6 → Đặt biến PollSec → Kết thúc Nếu.", copies: ["PollSec"]),
            GuideStep(marker: "13", title: "Chờ (Wait)",
                      detail: "PollSec giây.", copies: []),
            GuideStep(marker: "14", title: "Kết thúc Lặp lại (End Repeat)",
                      detail: "", copies: []),
            GuideStep(marker: "15", title: "Chạy phím tắt (Run Shortcut)",
                      detail: "Chọn chính \(shortcutName), tắt Hiện khi chạy (Show While Running), để nối vòng vô hạn sau mỗi 100.000 nhịp.",
                      copies: [shortcutName]),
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
