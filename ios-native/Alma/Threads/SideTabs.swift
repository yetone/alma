import SwiftUI
import UIKit

/// Inbox | Alma | herdr | Remote Desktop as the system's own tab bar: a phone's
/// floating glass bar at the foot, a Duo's glass rail down the right edge
/// (as X has it, its buttons above the tabs). The press's liquid lens, the
/// tint following the finger and the labels a Duo's rail shows while held
/// are the system tab bar's; a drawn switch never had them.
/// Remote Desktop is an action, not a page: picking it opens the computer
/// and the tab picked before stays picked.
struct SideTabs<Inbox: View, Alma: View, Herdr: View>: View {
    @AppEnvironment private var app
    @Binding var side: SidebarSide
    var inbox = false
    var alma = true
    var herdr = true
    /// The computer has a screen to show (AppModel.hasScreen).
    var desktop = true
    let screen: () -> Void
    /// The pages as built by the caller, kept as values: the bar's pick
    /// changing runs this body only, not the caller's (Alma's whole chat
    /// list) nor the pages again (PM-393).
    let inboxPage: Inbox
    let almaPage: Alma
    let herdrPage: Herdr
    /// The tab bar's own pick. Remote Desktop taken here and handed back
    /// the next turn: a binding that only refused it left the bar on it,
    /// over an empty page.
    @State private var shown: SidebarSide?

    init(side: Binding<SidebarSide>, inbox: Bool = false, alma: Bool = true, herdr: Bool = true, desktop: Bool = true, screen: @escaping () -> Void,
         @ViewBuilder inboxPage: () -> Inbox, @ViewBuilder almaPage: () -> Alma, @ViewBuilder herdrPage: () -> Herdr) {
        _side = side
        self.inbox = inbox
        self.alma = alma
        self.herdr = herdr
        self.desktop = desktop
        self.screen = screen
        self.inboxPage = inboxPage()
        self.almaPage = almaPage()
        self.herdrPage = herdrPage()
        InboxTabBadge.coloured
    }

    var body: some View {
        // Read here, in this body: the side may live in an observable
        // object, and a read only inside the selection's getter (run by the
        // tab bar) is not this body's, so a switch would not redraw it.
        let current = shown ?? side
        TabView(selection: Binding(get: { current }, set: { pick in
            if pick == .screen {
                shown = .screen
                screen()
                Task { @MainActor in shown = nil }
            } else if pick != side {
                side = pick
            }
        })) {
            if inbox {
                inboxPage
                    .tabItem {
                        Label { Text("Inbox") } icon: {
                            if app.inbox.badge == .dot { Image(uiImage: InboxTabBadge.dotted) } else { Image(systemName: "tray") }
                        }
                    }
                    // Read in this body only: the pages are values, and a
                    // new number builds none of them.
                    .badge(app.inbox.badge.tab)
                    .tag(SidebarSide.inbox)
            }
            if alma {
                almaPage
                    .tabItem { Label { Text(verbatim: "Alma") } icon: { Image(systemName: "bubble.left.and.bubble.right") } }
                    .tag(SidebarSide.alma)
            }
            if herdr {
                herdrPage
                    .tabItem { Label { Text(verbatim: "herdr") } icon: { Image("HerdrMark") } }
                    .tag(SidebarSide.herdr)
            }
            if desktop {
                Color.clear
                    .tabItem { Label("Remote Desktop", systemImage: "display") }
                    .tag(SidebarSide.screen)
            }
        }
    }
}

/// The number on the inbox's tab is the waiting colour, not the system's red:
/// nothing has gone wrong. Every tab bar's, since no other tab has one. Before
/// the first bar is made, which keeps what it is made with; an item's own
/// `badgeColor` does nothing to a TabView's.
@MainActor
enum InboxTabBadge {
    static let coloured: Void = {
        let look = UITabBarAppearance()
        look.configureWithDefaultBackground()
        for item in [look.stackedLayoutAppearance, look.inlineLayoutAppearance, look.compactInlineLayoutAppearance] {
            for state in [item.normal, item.selected] {
                state.badgeBackgroundColor = UIColor(Theme.Status.waiting)
                state.badgeTextAttributes = [.foregroundColor: UIColor(Theme.Surface.background)]
            }
        }
        UITabBar.appearance().standardAppearance = look
    }()

    /// The tab's icon with a small dot: something to read, nothing to answer.
    /// The system's badge without a number is a disc as big as the number's.
    /// The tray as the bar draws its symbols, in the middle, so that it stands
    /// where it did.
    static let dotted: UIImage = {
        let tray = UIImage(systemName: "tray.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 18, weight: .medium, scale: .large)) ?? UIImage()
        let room: CGFloat = 4
        let size = CGSize(width: tray.size.width + room * 2, height: tray.size.height + room * 2)
        return UIGraphicsImageRenderer(size: size).image { _ in
            tray.draw(at: CGPoint(x: room, y: room))
            let dot = CGRect(x: size.width - 9, y: 1, width: 8, height: 8)
            UIBezierPath(ovalIn: dot.insetBy(dx: -2, dy: -2)).fill(with: .clear, alpha: 1)
            UIBezierPath(ovalIn: dot).fill()
        }.withRenderingMode(.alwaysTemplate)
    }()
}

/// A phone's tabs. Takes the object, not a binding to its side: making a
/// binding (`$tabs.side`, `Binding(get:set:)`) reads the value there and
/// then, so one made in ThreadsView's body ran that body, and with it every
/// chat row, on each switch (PM-394).
struct PhoneSideTabs<Inbox: View, Alma: View, Herdr: View>: View {
    @AppEnvironment private var app
    @Bindable var nav: PhoneTabsNav
    let inbox: Bool
    let alma: Bool
    let herdr: Bool
    /// The computer has yet to say whether it has herdr. A page asked for
    /// there meanwhile has its tab: without it the app stayed on Alma's
    /// home, and the page an agent's notification opens was lost (PM-423).
    let herdrUnknown: Bool
    let desktop: Bool
    let screen: () -> Void
    let inboxPage: Inbox
    let almaPage: Alma
    let herdrPage: Herdr

    init(nav: PhoneTabsNav, inbox: Bool, alma: Bool, herdr: Bool, herdrUnknown: Bool, desktop: Bool, screen: @escaping () -> Void,
         @ViewBuilder inboxPage: () -> Inbox, @ViewBuilder almaPage: () -> Alma, @ViewBuilder herdrPage: () -> Herdr) {
        self.nav = nav
        self.inbox = inbox
        self.alma = alma
        self.herdr = herdr
        self.herdrUnknown = herdrUnknown
        self.desktop = desktop
        self.screen = screen
        self.inboxPage = inboxPage()
        self.almaPage = almaPage()
        self.herdrPage = herdrPage()
    }

    var body: some View {
        // The tab goes with the last inbox, not from under its reader.
        SideTabs(side: $nav.side, inbox: inbox || nav.side == .inbox, alma: alma,
                 herdr: herdr || herdrUnknown && nav.side == .herdr, desktop: desktop, screen: screen) { inboxPage } almaPage: { almaPage } herdrPage: { herdrPage }
            .task(id: [herdr, inbox]) {
                guard alma, herdr else { return }
                await HerdrAhead.ready(after: inbox) { [app, nav] in
                    nav.side == .alma && nav.herdrPath.isEmpty && app.agentFleet()?.snapshot.tabs.isEmpty == false
                }
            }
    }
}

/// herdr's page laid out while Alma's is on show, as a Duo's column already
/// is (ThreadsView.pagedDuoList). The system's tab bar makes a tab's page at
/// its first tap: herdr's bar, list and rows were all built inside that tap
/// (postmortem/473).
@MainActor
enum HerdrAhead {
    /// Waits for herdr's chats, and for a moment nothing on screen moves.
    /// `wanted` says no for good once the page has been opened by hand.
    /// `after`: the inbox's tab comes before Alma's.
    static func ready(after inbox: Bool = false, _ wanted: @escaping @MainActor () -> Bool) async {
        // The launch's own work, and what FirstUse makes, come first.
        for _ in 0..<30 {
            guard (try? await Task.sleep(for: .seconds(2))) != nil else { return }
            guard wanted(), let window = FirstUse.window else { continue }
            var settled = false
            let ran = await FirstUse.atRest(window) {
                guard wanted(), let tabs = tabBar(under: window.rootViewController), !moving(tabs) else { return }
                make(in: tabs, after: inbox)
                settled = true
            }
            if ran, settled { return }
        }
    }

    /// The page herdr's tab, next to Alma's, will show, put under the tab bar's view out of
    /// sight for as long as it takes to lay out (SwiftUI draws nothing
    /// outside a window), then taken out for the tab bar to put in place.
    /// Already made: nothing to do.
    @discardableResult
    static func make(in tabs: UITabBarController, after inbox: Bool = false) -> Bool {
        let alma = inbox ? 1 : 0
        guard #available(iOS 18.0, *), tabs.selectedIndex == alma, tabs.tabs.count > alma + 1,
              let page = tabs.tabs[alma + 1].viewController, page.parent === tabs, !page.isViewLoaded else { return false }
        let box = UIView(frame: tabs.view.bounds)
        box.isHidden = true
        tabs.view.insertSubview(box, at: 0)
        page.view.frame = box.bounds
        box.addSubview(page.view)
        box.layoutIfNeeded()
        page.view.removeFromSuperview()
        box.removeFromSuperview()
        return true
    }

    static func tabBar(under vc: UIViewController?) -> UITabBarController? {
        guard let vc else { return nil }
        if let tabs = vc as? UITabBarController { return tabs }
        for child in vc.children { if let tabs = tabBar(under: child) { return tabs } }
        return nil
    }

    /// A page is on its way in or out somewhere below.
    private static func moving(_ vc: UIViewController) -> Bool {
        vc.transitionCoordinator != nil || vc.children.contains(where: moving)
    }
}

/// A phone's tab on show and herdr's stack, outside ThreadsView's state:
/// written there (a notification, a menu), read by PhoneSideTabs and
/// PhoneHerdrStack only, so switching tabs or pushing an agent's page runs
/// neither ThreadsView's body nor Alma's chat list (PM-393).
@MainActor @Observable
final class PhoneTabsNav {
    var side: SidebarSide
    var herdrPath: [String] = []
    /// The card being dealt with, and the chats opened from it.
    var inboxPath: [String] = []
    /// Alma's page on show has the tabs at its foot: its list, not her home
    /// or a chat. ThreadsView writes it, HerdrFoot reads it.
    var almaFoot = true
    init(side: SidebarSide) { self.side = side }

    /// The page on show has the tabs at its foot.
    var foot: Bool {
        switch side {
        case .inbox: inboxPath.isEmpty
        case .alma, .screen: almaFoot
        case .herdr: herdrPath.isEmpty
        }
    }
}

/// Whether a stack that isn't Alma's asks for the tab bar. What a tab's page
/// asks for reaches the bar with another tab on show too, so off screen it
/// asks for what the page on show has: made ahead, herdr's brought the tabs
/// up over Alma's home (postmortem/473). A modifier, so that only this
/// follows the other stacks.
private struct SideFoot: ViewModifier {
    let nav: PhoneTabsNav

    func body(content: Content) -> some View {
        content.toolbar(nav.foot ? .visible : .hidden, for: .tabBar)
    }
}

/// The same for Alma's stack, whose own `foot` is known before the nav has
/// it: with another tab on show, a chat left open here took the tabs from
/// the inbox's list.
struct AlmaFoot: ViewModifier {
    let nav: PhoneTabsNav
    let foot: Bool

    func body(content: Content) -> some View {
        let shown = nav.side == .alma || nav.side == .screen ? foot : nav.foot
        content.toolbar(shown ? .visible : .hidden, for: .tabBar)
    }
}

/// A phone's herdr tab: its own stack over herdr's list.
struct PhoneHerdrStack<Other: View>: View {
    let nav: PhoneTabsNav
    let headerInPage: Bool
    /// Where the agent page open last is kept, for a launch onto it.
    let lastPageKey: String
    let onBack: (() -> Void)?
    let settings: SidebarAction
    let addMac: SidebarAction
    /// A page that isn't an agent's (Settings and the like), as Alma's stack builds it.
    let other: (String) -> Other

    init(nav: PhoneTabsNav, headerInPage: Bool, lastPageKey: String, onBack: (() -> Void)?,
         settings: @escaping () -> Void, addMac: @escaping () -> Void, @ViewBuilder other: @escaping (String) -> Other) {
        self.nav = nav
        self.headerInPage = headerInPage
        self.lastPageKey = lastPageKey
        self.onBack = onBack
        self.settings = SidebarAction(settings)
        self.addMac = SidebarAction(addMac)
        self.other = other
    }

    var body: some View {
        @Bindable var nav = nav
        let covered = !nav.herdrPath.isEmpty
        NavigationStack(path: $nav.herdrPath) {
            AgentsHomeView(isActive: nav.side == .herdr, inTabs: true, onBack: onBack)
                .environment(\.sidebarSettings, settings)
                .environment(\.sidebarAddMac, addMac)
                .environment(\.chatHeaderInPage, headerInPage)
                .environment(\.agentsListCovered, covered)
                .navigationDestination(for: String.self) { id in page(id) }
        }
        .modifier(SideFoot(nav: nav))
        .onChange(of: nav.herdrPath) { _, now in
            let page = now.last { $0.hasPrefix(AgentRoute.panePrefix) || $0.hasPrefix(AgentRoute.tabPrefix) } ?? ""
            LastAgentPage.note(page, key: lastPageKey)
        }
    }

    @ViewBuilder
    private func page(_ id: String) -> some View {
        if AgentRoute.isAgentPage(id) {
            AgentRoute.page(for: id)
                .environment(\.agentsListCovered, nav.herdrPath.last != id)
                .environment(\.chatHeaderInPage, headerInPage)
        } else {
            other(id)
        }
    }
}

/// A phone's inbox tab: the list, the card over it, and the chats opened
/// from a card.
struct PhoneInboxStack<Other: View>: View {
    @AppEnvironment private var app
    let nav: PhoneTabsNav
    let headerInPage: Bool
    /// Back to the personal bot's home, where that is the app's first page.
    let onBack: (() -> Void)?
    let settings: SidebarAction
    let addMac: SidebarAction
    /// A chat's page, as Alma's stack builds it.
    let other: (String) -> Other

    init(nav: PhoneTabsNav, headerInPage: Bool, onBack: (() -> Void)?, settings: @escaping () -> Void,
         addMac: @escaping () -> Void, @ViewBuilder other: @escaping (String) -> Other) {
        self.nav = nav
        self.headerInPage = headerInPage
        self.onBack = onBack
        self.settings = SidebarAction(settings)
        self.addMac = SidebarAction(addMac)
        self.other = other
    }

    var body: some View {
        @Bindable var nav = nav
        NavigationStack(path: $nav.inboxPath) {
            InboxListPage(headerInPage: headerInPage, onBack: onBack) { nav.inboxPath = [InboxRoute.card] }
                .environment(\.sidebarSettings, settings)
                .environment(\.sidebarAddMac, addMac)
                .navigationDestination(for: String.self) { id in page(id) }
        }
        .modifier(SideFoot(nav: nav))
        .modifier(InboxCardFollows(path: $nav.inboxPath, root: []))
    }

    @ViewBuilder
    private func page(_ id: String) -> some View {
        if id == InboxRoute.card {
            InboxCardPage()
                .environment(\.chatHeaderInPage, headerInPage)
        } else if AgentRoute.isAgentPage(id) {
            AgentRoute.page(for: id)
                .environment(\.agentsListCovered, nav.inboxPath.last != id)
                .environment(\.chatHeaderInPage, headerInPage)
        } else {
            other(id)
        }
    }
}

/// The agent page open last on a phone, for a launch straight onto it.
/// Written when the app goes to the background, not on each push: every
/// UserDefaults write tells each @AppStorage in the app, and opening an
/// agent's page built Alma's chat list and herdr's list again (PM-393).
@MainActor
enum LastAgentPage {
    private static var pending: (key: String, value: String)?
    private static var observer: NSObjectProtocol?

    static func note(_ value: String, key: String) {
        if let p = pending, p.key != key { flush() }
        pending = (key, value)
        guard observer == nil else { return }
        observer = NotificationCenter.default.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { flush() }
        }
    }

    static func flush() {
        guard let p = pending else { return }
        pending = nil
        let d = UserDefaults.standard
        if (d.string(forKey: p.key) ?? "") != p.value { d.set(p.value, forKey: p.key) }
    }
}
