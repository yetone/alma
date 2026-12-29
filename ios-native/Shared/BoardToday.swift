import Foundation
import Security
import SwiftUI
import WidgetKit

/// 主屏幕只需要前七个标题、色号及总数。配对信息、正文和卡片 ID 均留在主应用中。
struct BoardTodaySnapshot: Codable, Equatable, Sendable {
    static let kind = "me.yetone.alma.widgets.board-today"
    static let limit = 7
    struct Row: Codable, Equatable, Sendable {
        let title: String
        let tint: Int
    }
    let day: String
    let rows: [Row]
    let total: Int

    static func localDay(_ date: Date = .now, zone: TimeZone = .current) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let c = calendar.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    /// 使用扩展自己的钥匙串组，主应用仅向此组写入待办摘要。
    private static var query: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrAccessGroup as String: "LY7MVTUDZG.me.yetone.alma.widgets",
         kSecAttrService as String: kind, kSecAttrAccount as String: "today",
         kSecUseDataProtectionKeychain as String: true]
    }

    static func read() -> Self? {
        var q = query
        q[kSecReturnData as String] = true
        var value: AnyObject?
        guard SecItemCopyMatching(q as CFDictionary, &value) == errSecSuccess,
              let data = value as? Data else { return nil }
        return try? JSONDecoder().decode(Self.self, from: data)
    }

    /// 按提交顺序在后台写入，防止旧看板的更新盖过刚切换的看板。
    private static let writes = DispatchQueue(label: kind)
    static func publish(_ snapshot: Self?) {
        writes.async {
            if let snapshot {
                guard read() != snapshot, let data = try? JSONEncoder().encode(snapshot) else { return }
                let update = [kSecValueData as String: data]
                let status = SecItemUpdate(query as CFDictionary, update as CFDictionary)
                if status == errSecItemNotFound {
                    var q = query
                    q[kSecValueData as String] = data
                    q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
                    guard SecItemAdd(q as CFDictionary, nil) == errSecSuccess else { return }
                } else if status != errSecSuccess { return }
            } else {
                guard SecItemDelete(query as CFDictionary) == errSecSuccess else { return }
            }
            WidgetCenter.shared.reloadTimelines(ofKind: kind)
        }
    }
}

enum BoardTodayStyle {
    static let dots = [0x90b9a7, 0x31b7ee, 0x9ccd64, 0x606ac4, 0x2f9faa]
    static func dot(_ tint: Int) -> Color {
        let hex = dots.indices.contains(tint) ? dots[tint] : dots[0]
        return Color(red: Double(hex >> 16) / 255, green: Double(hex >> 8 & 255) / 255, blue: Double(hex & 255) / 255)
    }
    static func background(dark: Bool) -> LinearGradient {
        LinearGradient(colors: dark ? [Color(white: 0.19), Color(white: 0.11)] : [.white, Color(white: 0.97)],
                       startPoint: .top, endPoint: .bottom)
    }
}

struct BoardTodayHeading: View {
    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "checkmark.circle.fill")
                .symbolRenderingMode(.palette)
                .foregroundStyle(Color(white: 0.17), Color(red: 0.68, green: 0.36, blue: 0.73))
            Text("Today").fontWeight(.heavy).lineLimit(1)
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}
