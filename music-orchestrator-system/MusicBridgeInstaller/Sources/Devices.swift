import Foundation

/// An iPhone the Mac can reach right now.
struct PhoneDevice: Identifiable, Hashable {
    var udid: String
    var name: String
    var model: String
    var productType: String
    var iosVersion: String
    /// "USB" or "Wi-Fi".
    var connection: String
    /// devicectl (CoreDevice, iOS 17+) sees the phone and can install on it.
    var viaDevicectl = false
    /// usbmux (pymobiledevice3) sees the phone.
    var viaUsbmux = false
    /// devicectl's "enabled" / "disabled"; nil when unknown (iOS 16).
    var developerMode: String?

    var id: String { udid }
    var iosMajor: Int { Int(iosVersion.split(separator: ".").first ?? "") ?? 0 }
    /// iOS 17+ installs with devicectl; older iPhones with pymobiledevice3.
    var usesDevicectl: Bool { viaDevicectl && iosMajor >= 17 }
    var installTool: String { usesDevicectl ? "devicectl" : "pymobiledevice3" }
}

enum DeviceScanner {
    /// The iPhones plugged in (or paired over Wi-Fi) now, and what could not
    /// be read.
    static func scan() async -> (devices: [PhoneDevice], problems: [String]) {
        async let core = devicectlDevices()
        async let usb = usbmuxDevices()
        let (coreDevices, coreProblem) = await core
        let (usbDevices, usbProblem) = await usb

        var byID: [String: PhoneDevice] = [:]
        var order: [String] = []
        for d in coreDevices + usbDevices {
            let key = d.udid.uppercased()
            if var known = byID[key] {
                known.viaDevicectl = known.viaDevicectl || d.viaDevicectl
                known.viaUsbmux = known.viaUsbmux || d.viaUsbmux
                if d.connection == "USB" { known.connection = "USB" }
                if known.developerMode == nil { known.developerMode = d.developerMode }
                byID[key] = known
            } else {
                byID[key] = d
                order.append(key)
            }
        }
        let devices = order.compactMap { byID[$0] }
            .sorted { ($0.connection == "USB" ? 0 : 1, $0.name) < ($1.connection == "USB" ? 0 : 1, $1.name) }
        return (devices, [coreProblem, usbProblem].compactMap { $0 })
    }

    /// Phones CoreDevice can reach (`xcrun devicectl list devices`).
    private static func devicectlDevices() async -> ([PhoneDevice], String?) {
        let file = FileManager.default.temporaryDirectory
            .appendingPathComponent("mbi-devices-\(UUID().uuidString).json")
        defer { try? FileManager.default.removeItem(at: file) }
        let r = await Shell.run(Tools.xcrun, ["devicectl", "list", "devices", "--json-output", file.path], timeout: 30)
        guard r.ok, let data = try? Data(contentsOf: file),
              let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let result = root["result"] as? [String: Any],
              let list = result["devices"] as? [[String: Any]] else {
            return ([], "devicectl: " + (r.tail(2).isEmpty ? "không đọc được danh sách máy" : r.tail(2)))
        }
        var out: [PhoneDevice] = []
        for item in list {
            let hw = item["hardwareProperties"] as? [String: Any] ?? [:]
            let dev = item["deviceProperties"] as? [String: Any] ?? [:]
            let conn = item["connectionProperties"] as? [String: Any] ?? [:]
            guard hw["reality"] as? String == "physical", hw["platform"] as? String == "iOS",
                  let udid = hw["udid"] as? String,
                  let transport = conn["transportType"] as? String else { continue }
            let tunnel = conn["tunnelState"] as? String ?? ""
            if transport != "wired" && tunnel != "connected" { continue }
            let productType = hw["productType"] as? String ?? ""
            out.append(PhoneDevice(
                udid: udid,
                name: dev["name"] as? String ?? udid,
                model: hw["marketingName"] as? String ?? modelName(productType),
                productType: productType,
                iosVersion: dev["osVersionNumber"] as? String ?? "?",
                connection: transport == "wired" ? "USB" : "Wi-Fi",
                viaDevicectl: true,
                developerMode: dev["developerModeStatus"] as? String))
        }
        return (out, nil)
    }

    /// Phones on usbmux (`pymobiledevice3 usbmux list`): the only way to see
    /// iPhones with iOS 16 and older.
    private static func usbmuxDevices() async -> ([PhoneDevice], String?) {
        guard let pmd3 = Tools.pymobiledevice3 else { return ([], nil) }
        let r = await Shell.run(pmd3, ["usbmux", "list"], timeout: 30)
        guard r.ok, let start = r.out.firstIndex(of: "["),
              let list = try? JSONSerialization.jsonObject(with: Data(r.out[start...].utf8)) as? [[String: Any]] else {
            return ([], "pymobiledevice3: " + (r.tail(2).isEmpty ? "không đọc được danh sách máy" : r.tail(2)))
        }
        return (list.compactMap { item in
            guard let udid = item["UniqueDeviceID"] as? String ?? item["Identifier"] as? String,
                  ["iPhone", "iPad", "iPod"].contains(item["DeviceClass"] as? String ?? "iPhone") else { return nil }
            let productType = item["ProductType"] as? String ?? ""
            return PhoneDevice(
                udid: udid,
                name: item["DeviceName"] as? String ?? udid,
                model: modelName(productType),
                productType: productType,
                iosVersion: item["ProductVersion"] as? String ?? "?",
                connection: (item["ConnectionType"] as? String) == "USB" ? "USB" : "Wi-Fi",
                viaUsbmux: true)
        }, nil)
    }

    static func modelName(_ productType: String) -> String {
        let names = [
            "iPhone9,1": "iPhone 7", "iPhone9,3": "iPhone 7", "iPhone9,2": "iPhone 7 Plus", "iPhone9,4": "iPhone 7 Plus",
            "iPhone10,1": "iPhone 8", "iPhone10,4": "iPhone 8", "iPhone10,2": "iPhone 8 Plus", "iPhone10,5": "iPhone 8 Plus",
            "iPhone10,3": "iPhone X", "iPhone10,6": "iPhone X", "iPhone11,2": "iPhone XS",
            "iPhone11,4": "iPhone XS Max", "iPhone11,6": "iPhone XS Max", "iPhone11,8": "iPhone XR",
            "iPhone12,1": "iPhone 11", "iPhone12,3": "iPhone 11 Pro", "iPhone12,5": "iPhone 11 Pro Max",
            "iPhone12,8": "iPhone SE (2nd generation)", "iPhone13,1": "iPhone 12 mini", "iPhone13,2": "iPhone 12",
            "iPhone13,3": "iPhone 12 Pro", "iPhone13,4": "iPhone 12 Pro Max", "iPhone14,4": "iPhone 13 mini",
            "iPhone14,5": "iPhone 13", "iPhone14,2": "iPhone 13 Pro", "iPhone14,3": "iPhone 13 Pro Max",
            "iPhone14,6": "iPhone SE (3rd generation)",
        ]
        return names[productType] ?? (productType.isEmpty ? "iPhone" : productType)
    }
}
