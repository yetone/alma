// The app may play with itself off screen (UIBackgroundModes audio) for one
// thing: a computer's screen in Picture in Picture, and its sound. All else
// that makes a sound stops as Alma leaves the screen, which the system saw
// to by itself before the app had that mode.

import AVKit
import SwiftUI
import UIKit
import WebKit

@MainActor enum OffScreenSound {
    private static let pages = NSHashTable<WKWebView>.weakObjects()
    private static let players = NSHashTable<AVPlayer>.weakObjects()
    private static var watching = false

    /// The page's sound holds while the app is off screen, and goes on with
    /// its return.
    static func hold(_ page: WKWebView) {
        pages.add(page)
        watch()
    }

    /// The player pauses as the app leaves the screen.
    static func hold(_ player: AVPlayer) {
        players.add(player)
        watch()
    }

    private static func watch() {
        guard !watching else { return }
        watching = true
        let center = NotificationCenter.default
        _ = center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                for page in pages.allObjects { page.setAllMediaPlaybackSuspended(true) }
                for player in players.allObjects { player.pause() }
            }
        }
        _ = center.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { for page in pages.allObjects { page.setAllMediaPlaybackSuspended(false) } }
        }
    }
}

/// The system's player for a file, in the page: no Picture in Picture of its
/// own (the computer's screen has that window), and quiet off screen.
struct FilePlayerView: UIViewControllerRepresentable {
    let player: AVPlayer?

    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let page = AVPlayerViewController()
        page.allowsPictureInPicturePlayback = false
        updateUIViewController(page, context: context)
        return page
    }

    func updateUIViewController(_ page: AVPlayerViewController, context: Context) {
        guard page.player !== player else { return }
        page.player = player
        if let player { OffScreenSound.hold(player) }
    }
}
