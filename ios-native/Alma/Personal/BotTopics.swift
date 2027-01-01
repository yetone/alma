import SwiftUI

/// A bot's several open chats, one for each thing it is on
/// (X: @huangqiqiqiqiqi), as under its row on the desktop
/// (desktop-native/internal/app/bots_topics.go). Its face opens its main
/// chat; the others, its topics, are in the menu held on the face and on the
/// title of any of its chats, and out of the chat list. An archived topic is
/// among the bot's Past Chats. Alma herself has none: her other chats are
/// ordinary chats.
extension BotsModel {
    /// The bot one of whose topics this chat is.
    func topicBot(for threadId: String) -> BotProfile? {
        guard let id = chatBot[threadId] else { return nil }
        return bots.first { $0.id == id && $0.hasTopics && $0.dmThreadId != threadId }
    }

    /// The ids of the bot's topics, in no order.
    func topicIds(of bot: BotProfile) -> [String] {
        guard bot.hasTopics else { return [] }
        return chatBot.compactMap { $0.value == bot.id && $0.key != bot.dmThreadId ? $0.key : nil }
    }

    /// The bot's topics, the newest first.
    func topics(of bot: BotProfile, in threads: [ChatThread]) -> [ChatThread] {
        let ids = Set(topicIds(of: bot))
        return ids.isEmpty ? [] : threads.filter { ids.contains($0.id) }.sorted { $0.updatedAt > $1.updatedAt }
    }
}

extension BotProfile {
    var hasTopics: Bool { enabled && !isDefault }
}

extension BotNewChat {
    /// Opens a topic with the bot beside its other chats, or in the place of
    /// one of them (/new in it), with `draft` in its composer.
    static func topic(_ app: AppModel, bot: BotProfile, replacing: String? = nil, draft: String = "") async throws {
        guard app.status.isOnline, let api = app.api else {
            throw APIError(status: 0, message: String(localized: "Your Mac is offline"))
        }
        let tid: String
        do {
            tid = try await api.openBotChat(bot.id, replacing: replacing)
        } catch let e as APIError where e.status == 404 {
            throw APIError(status: 404, message: String(localized: "Update Alma on your computer to open several chats with a bot."))
        }
        if !draft.isEmpty {
            ComposerDrafts.save(tid, draft, mac: app.pairing?.id)
            ComposerDrafts.flush()
        }
        Haptics.selection()
        app.bots.adoptTopic(tid, of: bot.id)
        app.requestedThreadId = tid
    }

    /// Puts a topic away and turns to the bot's main chat.
    static func archiveTopic(_ app: AppModel, bot: BotProfile, _ id: String) async {
        Haptics.selection()
        if let dm = bot.dmThreadId { app.requestedThreadId = dm }
        await app.archiveThread(id)
    }
}

extension AlmaAPI {
    func openBotChat(_ id: String, replacing: String?) async throws -> String {
        let body: JSONValue = .object(replacing.map { ["replace": .string($0)] } ?? [:])
        let j = try check(await backend.post("/api/bots/\(id)/chats", json: body)).json
        guard let tid = j?["threadId"]?.string, !tid.isEmpty else {
            throw APIError(status: 500, message: "Missing threadId")
        }
        return tid
    }
}

/// The bot's topics and New Topic, in the menu held on its face. A view of
/// its own: its body, which looks through every chat, runs when the menu
/// opens and not with each render of the list (postmortem/374).
struct BotTopicsMenu: View {
    @AppEnvironment private var app
    let bot: BotProfile
    let onError: (String) -> Void

    var body: some View {
        if bot.hasTopics {
            let topics = app.bots.topics(of: bot, in: app.threads)
            if !topics.isEmpty {
                Section {
                    ForEach(topics) { t in
                        Button {
                            Haptics.selection()
                            app.open(threadId: t.id, push: true)
                        } label: { Label(t.displayTitle, systemImage: app.topicSymbol(t.id)) }
                    }
                }
            }
            Button {
                Task {
                    do { try await BotNewChat.topic(app, bot: bot) } catch { onError(error.localizedDescription) }
                }
            } label: { Label("New Topic", systemImage: "plus.bubble") }
        }
    }
}

extension AppModel {
    /// What a topic's row in a menu leads with: that it waits for you, is
    /// worked on or has news, else a plain bubble.
    func topicSymbol(_ id: String) -> String {
        if waitingKind(for: id) != nil { return "exclamationmark.bubble" }
        if generatingIds.contains(id) { return "ellipsis.bubble" }
        return unseenReplies[id] != nil ? "bubble.left.fill" : "bubble.left"
    }

    /// The bot's chat its face opens: the main one, or the topic its mark is
    /// about when the main one has nothing new.
    func chatBehindFace(of bot: BotProfile) -> String? {
        let news = { [self] (id: String) in waitingKind(for: id) != nil || unseenReplies[id] != nil }
        if let dm = bot.dmThreadId, news(dm) { return dm }
        return bots.topicIds(of: bot).filter(news).sorted().first ?? bot.dmThreadId
    }
}

/// A bot's open chats in the menu of any of them, the current one ticked:
/// the main one by the bot's name, then its topics, and New Topic.
struct BotSwitchMenu: View {
    @AppEnvironment private var app
    let bot: BotProfile
    let current: String
    let onError: (String) -> Void

    var body: some View {
        if bot.hasTopics {
            let chats = app.openChats(of: bot)
            if chats.count > 1 {
                Picker(selection: Binding(get: { current }, set: { app.switchBotChat($0) })) {
                    ForEach(chats, id: \.id) { Text($0.title).tag($0.id) }
                } label: { EmptyView() }
                .pickerStyle(.inline)
            }
            Button {
                Task {
                    do { try await BotNewChat.topic(app, bot: bot) } catch { onError(error.localizedDescription) }
                }
            } label: { Label("New Topic", systemImage: "plus.bubble") }
            .disabled(!app.status.isOnline)
            if current != bot.dmThreadId {
                Button { Task { await BotNewChat.archiveTopic(app, bot: bot, current) } } label: { Label("Archive", systemImage: "archivebox") }
                    .disabled(!app.status.isOnline || app.topicWorks(current))
            }
        }
    }
}

extension AppModel {
    /// The bot's main chat, then its topics, the newest first.
    func openChats(of bot: BotProfile) -> [(id: String, title: String)] {
        ([bot.dmThreadId].compactMap { $0 }.map { ($0, bot.name) })
            + bots.topics(of: bot, in: threads).map { ($0.id, $0.displayTitle) }
    }

    func switchBotChat(_ id: String) {
        Haptics.selection()
        requestedThreadId = id
    }

    /// A topic that is worked on can't be archived.
    func topicWorks(_ id: String) -> Bool {
        threads.first { $0.id == id }.map { !canArchive($0) } ?? true
    }

    /// BotSwitchMenu as the composer's More rows.
    func botChatItems(_ bot: BotProfile, current: String, onError: @escaping (String) -> Void) -> [AttachMenuItem] {
        guard bot.hasTopics else { return [] }
        let chats = openChats(of: bot)
        var items: [AttachMenuItem] = []
        if chats.count > 1 {
            items = chats.map { c in AttachMenuItem(title: c.title, checked: c.id == current) { [weak self] in self?.switchBotChat(c.id) } }
        }
        items.append(AttachMenuItem(title: String(localized: "New Topic"), image: "plus.bubble", disabled: !status.isOnline,
                                    startsGroup: !items.isEmpty) { [weak self] in
            guard let self else { return }
            Task { do { try await BotNewChat.topic(self, bot: bot) } catch { onError(error.localizedDescription) } }
        })
        if current != bot.dmThreadId {
            items.append(AttachMenuItem(title: String(localized: "Archive"), image: "archivebox",
                                        disabled: !status.isOnline || topicWorks(current)) { [weak self] in
                guard let self else { return }
                Task { await BotNewChat.archiveTopic(self, bot: bot, current) }
            })
        }
        return items
    }
}
