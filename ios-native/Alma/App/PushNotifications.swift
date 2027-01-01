// Phone notifications. The thread socket dies the moment the phone locks,
// so "the reply finished" and "Alma has a question" reach a pocketed phone
// only through Apple Push: the Mac hands the notification to the relay,
// the relay signs it and Apple delivers it here. This file owns the three
// things iOS asks of us — permission, the device token, and what to do
// when a notification is shown or tapped. The policy (when the Mac pushes
// at all) lives on the Mac; the phone only registers and opens threads.

import Foundation
import UIKit
import UserNotifications

/// Bridges UIKit's delegate callbacks into `AppModel`.
final class AppDelegate: NSObject, UIApplicationDelegate {
    /// Set by `AlmaApp` before the first scene connects.
    static weak var app: AppModel?

    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = PushCenter.shared
        UNUserNotificationCenter.current().setNotificationCategories(AgentNotificationAction.categories)
        PlainProse.warmUp()
        return true
    }

    /// Every way but upside down on a phone-width window, unless a page
    /// narrows it; every way on an iPad or an open iPhone Duo (see
    /// OrientationLock).
    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        OrientationLock.supported(for: window)
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        let hex = deviceToken.map { String(format: "%02x", $0) }.joined()
        Log.app.info("push token received (\(hex.prefix(8))…)")
        Self.app?.didReceivePushToken(hex)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Log.app.error("push registration failed: \(error.localizedDescription)")
    }

    /// The silent push of the inbox (`InboxPush`). It may be what started the
    /// app, with nothing on screen.
    func application(
        _ application: UIApplication,
        didReceiveRemoteNotification userInfo: [AnyHashable: Any],
        fetchCompletionHandler completionHandler: @escaping (UIBackgroundFetchResult) -> Void
    ) {
        guard let push = InboxPush(userInfo) else { return completionHandler(.noData) }
        if application.applicationState == .background {
            LaunchGuard.shared.ranInBackground()
            // No dialling for these few seconds; `resume` does, once there
            // is a screen.
            AppPresence.wentToBackground()
        }
        Self.app?.inboxChanged(push)
        // The system calls this on the main thread and wants its answer there.
        nonisolated(unsafe) let done = completionHandler
        PushCenter.removeNotifications(gone: push.gone, mac: push.mac) {
            DispatchQueue.main.async { done(.newData) }
        }
    }
}

/// What the Mac put under `alma` in the APNs payload.
struct PushInfo: Sendable {
    let threadId: String
    let kind: String
    /// Which paired Mac sent it (`Pairing.pushKey`); absent from older Macs.
    let mac: String?
    /// An agent's pane, and the screen its question was read from.
    let paneId: String?
    let screen: String?
    /// A legion's (kind `legion`): its operation, the question when it is
    /// one, the commander's conversation (a Lead ref), and the computer a
    /// herdr pane runs on when it isn't the sender (a push key).
    let legionOp: String?
    let legionAsk: String?
    let lead: String?
    let computerId: String?
    /// Sent silently: the phone asked for no sound (`NotifyPrefs`).
    let quiet: Bool
    /// A summary of this many pushes held back (`batch`); the rest of the
    /// keys are its newest item's, so a tap opens that one.
    let digest: Int?
    /// A herdr-core agent's terminal across computers ("<core>|<addr>").
    let mesh: String?

    init?(_ userInfo: [AnyHashable: Any]) {
        guard let alma = userInfo["alma"] as? [String: Any], let threadId = alma["threadId"] as? String, !threadId.isEmpty else { return nil }
        self.threadId = threadId
        kind = alma["kind"] as? String ?? "reply"
        mac = alma["mac"] as? String
        paneId = alma["paneId"] as? String
        screen = alma["screen"] as? String
        func text(_ k: String) -> String? { (alma[k] as? String).flatMap { $0.isEmpty ? nil : $0 } }
        legionOp = text("legionOp")
        legionAsk = text("legionAsk")
        lead = text("lead")
        computerId = text("computerId")
        quiet = text("quiet") == "1"
        digest = text("digest").flatMap(Int.init)
        mesh = text("mesh")
    }

    /// A legion question: it waits on the person, so it shows even over
    /// its own conversation, and its tap opens the battle sheet.
    var isLegionQuestion: Bool { kind == "legion" && legionOp != nil && legionAsk != nil }
}

extension PushCenter {
    /// Takes a chat's reply notifications off the phone once it's read.
    nonisolated static func removeReplyNotifications(threadId: String) {
        remove { info, _ in info.threadId == threadId && info.kind == "reply" && info.paneId == nil }
    }

    enum Of: Hashable, Sendable {
        case thread(String), pane(String)

        /// `info` speaks of this chat, on the computer `mac` when both are
        /// known: two computers' panes can have the same id. A legion's news
        /// and a summary speak of more than one chat.
        func isOf(_ info: PushInfo, mac: String?) -> Bool {
            guard info.legionOp == nil, info.digest == nil else { return false }
            if let mac, let from = info.mac, from != mac { return false }
            return switch self {
            case .thread(let id): info.threadId == id && info.paneId == nil
            case .pane(let id): info.paneId == id
            }
        }
    }

    /// Everything said of chats that left the inbox, answered or read here.
    nonisolated static func removeNotifications(of chats: [Of], mac: String?) {
        remove { info, _ in chats.contains { $0.isOf(info, mac: mac) } }
    }

    /// The same for chats the computer says left it, each at its time.
    nonisolated static func removeNotifications(gone: [InboxPush.Gone], mac: String?, done: @escaping @Sendable () -> Void) {
        remove({ info, at in gone.contains { at <= $0.at && $0.chat.isOf(info, mac: mac) } }, done: done)
    }

    /// The daily reminders go once the inbox is looked at.
    nonisolated static func removeReminders() {
        UNUserNotificationCenter.current().getDeliveredNotifications { notes in
            let ids = notes.filter { InboxReminder($0.request.content.userInfo) != nil }.map(\.request.identifier)
            if !ids.isEmpty { UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }

    /// The number on the app's icon: how many chats wait for a decision.
    nonisolated static func setBadge(_ n: Int) {
        UNUserNotificationCenter.current().setBadgeCount(n)
    }

    /// `which`: what a notification says and when it came. `done` runs once
    /// they are off, on any thread.
    nonisolated private static func remove(_ which: @escaping @Sendable (PushInfo, Date) -> Bool, done: (@Sendable () -> Void)? = nil) {
        UNUserNotificationCenter.current().getDeliveredNotifications { notes in
            let ids = notes.filter {
                guard let info = PushInfo($0.request.content.userInfo) else { return false }
                return which(info, $0.date)
            }.map(\.request.identifier)
            if !ids.isEmpty { UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ids) }
            guard let done else { return }
            // Removing (and the icon's number) has no answer of its own; an
            // app suspended before the system took it would leave them there.
            // The system answers in order, so this answer means it did.
            UNUserNotificationCenter.current().getDeliveredNotifications { _ in done() }
        }
    }
}

/// Permission state and the notification-center delegate. `@MainActor`
/// because everything it touches (the model, UIApplication) is.
@MainActor
final class PushCenter: NSObject, UNUserNotificationCenterDelegate {
    static let shared = PushCenter()

    private(set) var status: UNAuthorizationStatus = .notDetermined

    /// Reads the current permission; on an authorized phone also asks
    /// UIKit for the token again (it is not persisted and can rotate).
    func refresh() async {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        status = settings.authorizationStatus
        if status == .authorized || status == .provisional || status == .ephemeral {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    /// The one-time system prompt. Returns whether the reader said yes.
    func request() async -> Bool {
        #if DEBUG
        // Screenshot runs launch with a dev screen; the system prompt would cover it.
        if ProcessInfo.processInfo.environment["ALMA_DEV_SCREEN"] != nil { return false }
        #endif
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        Log.app.info("notification permission \(granted ? "granted" : "declined")")
        await refresh()
        return granted
    }

    func openSystemSettings() {
        if let url = URL(string: UIApplication.openNotificationSettingsURLString) {
            UIApplication.shared.open(url)
        }
    }

    // MARK: UNUserNotificationCenterDelegate
    //
    // The completion-handler forms, on purpose: with the `async` forms the
    // system's completion runs on whatever thread the continuation resumed,
    // and UIKit's state-restoration hop in the tap path asserts "must be on
    // main thread" (verified crash on the simulator). Here every callback
    // hops to main once and finishes there; only plain values cross over.

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping @Sendable (UNNotificationPresentationOptions) -> Void
    ) {
        if InboxPush(notification.request.content.userInfo) != nil {
            // Has nothing to show; the app open knows the number already.
            return DispatchQueue.main.async { completionHandler([]) }
        }
        if let daily = InboxReminder(notification.request.content.userInfo) {
            return DispatchQueue.main.async { completionHandler(NotifyPrefs.presentation(onScreen: false, quiet: daily.quiet)) }
        }
        let info = PushInfo(notification.request.content.userInfo)
        let delivered = notification.date
        let finished = notification.request.content.categoryIdentifier == AgentNotificationAction.doneCategory
        DispatchQueue.main.async {
            // Arriving while the app is open: the socket may have missed the
            // turn's end (a tunnel dead and not yet noticed).
            if let info, info.kind == "reply" {
                MainActor.assumeIsolated {
                    AppDelegate.app?.replyFinished(threadId: info.threadId, mac: info.mac, at: delivered)
                }
            }
            // The reader is looking at that very conversation (or agent
            // pane): the reply is already on screen, a banner over it would
            // be noise.
            let onScreen = MainActor.assumeIsolated {
                guard let info, UIApplication.shared.applicationState == .active, let app = AppDelegate.app else { return false }
                // A summary speaks for more than the page on screen.
                if info.isLegionQuestion || info.digest != nil { return false }
                if let pane = info.paneId {
                    let sameMac = info.mac == nil || app.pairing?.pushKey == info.mac
                    let scope = sameMac ? nil : app.peerPairing(pushKey: info.mac)?.id
                    return (sameMac || scope != nil) && app.visibleAgentPane == HerdrScope.scoped(pane, scope)
                }
                return app.visibleThread?.threadId == info.threadId
            }
            // With the app open, a pane that finished is already on the
            // agents list: Notification Center only, no banner or sound. A
            // pane that needs you still rings (Discord: xiangri1124).
            // Sent silently (the phone's Sound setting is off): the list only.
            let quiet = info?.quiet == true || finished && MainActor.assumeIsolated { UIApplication.shared.applicationState == .active }
            completionHandler(NotifyPrefs.presentation(onScreen: onScreen, quiet: quiet))
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping @Sendable () -> Void
    ) {
        let tapped = response.actionIdentifier == UNNotificationDefaultActionIdentifier
        let action = AgentNotificationAction(rawValue: response.actionIdentifier)
        let text = (response as? UNTextInputNotificationResponse)?.userText
        // With a computer's own window in front: Alma's is where it opens.
        if tapped { DispatchQueue.main.async { MainActor.assumeIsolated { AppScenes.showMain() } } }
        if tapped, InboxReminder(response.notification.request.content.userInfo) != nil {
            return DispatchQueue.main.async {
                MainActor.assumeIsolated { AppDelegate.app?.requestedInbox = .list }
                completionHandler()
            }
        }
        let info = PushInfo(response.notification.request.content.userInfo)
        let delivered = response.notification.date
        DispatchQueue.main.async {
            if let action, let info {
                MainActor.assumeIsolated {
                    // Done when the Mac has it; iOS gives a background action
                    // about 30 seconds, the background task asks for the rest.
                    if UIApplication.shared.applicationState == .background { LaunchGuard.shared.ranInBackground() }
                    let task = UIApplication.shared.beginBackgroundTask()
                    Task {
                        await AppDelegate.app?.perform(action, on: info, text: text)
                        completionHandler()
                        UIApplication.shared.endBackgroundTask(task)
                    }
                }
                return
            }
            if tapped, let info {
                MainActor.assumeIsolated {
                    Log.app.info("notification tapped → thread \(info.threadId)")
                    if info.kind == "legion", let app = AppDelegate.app {
                        if info.isLegionQuestion, let op = info.legionOp { app.requestedLegion = LegionRequest(op: op, at: .now) }
                        if app.openLegion(info, delivered: delivered) { completionHandler(); return }
                    }
                    guard let app = AppDelegate.app else { return }
                    app.openInInbox(ref: info.paneId.map { "herdr:" + $0 } ?? "alma:" + info.threadId, mac: info.mac) {
                        if let pane = info.paneId {
                            app.openAgentAlert(paneID: pane, threadId: info.threadId, mac: info.mac, mesh: info.mesh, delivered: delivered)
                        } else {
                            app.open(threadId: info.threadId, mac: info.mac, replyFinishedAt: info.kind == "reply" ? delivered : nil)
                        }
                    }
                }
            }
            completionHandler()
        }
    }
}
