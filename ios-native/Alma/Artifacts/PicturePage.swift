// A picture file's page. Two fingers or a double tap zoom it where it is,
// one finger moves it once it is larger than the page, and a tap opens it
// full screen.

import SwiftUI
import UIKit

struct PicturePage: View {
    let name: String
    /// The copy with the pixels the page shows.
    let image: UIImage
    /// As it was sent, packed: what a zoom reads its pixels from.
    let data: Data
    let moves: Bool
    @Binding var zoomed: Bool
    let onOpen: () -> Void

    var body: some View {
        GeometryReader { geo in
            PictureZoom(page: self, room: geo.safeAreaInsets)
                .ignoresSafeArea()
        }
    }
}

private struct PictureZoom: UIViewRepresentable {
    let page: PicturePage
    /// The bars around the page: the picture rests between them, and a
    /// larger one can be moved out from under them.
    let room: EdgeInsets
    @Environment(\.accessibilityPlayAnimatedImages) private var plays

    func makeUIView(context: Context) -> PictureZoomView { PictureZoomView() }

    func updateUIView(_ view: PictureZoomView, context: Context) {
        view.onOpen = page.onOpen
        view.onZoomed = { [zoomed = page.$zoomed] now in
            if zoomed.wrappedValue != now { zoomed.wrappedValue = now }
        }
        view.picture.accessibilityLabel = page.name
        view.room = UIEdgeInsets(top: room.top, left: room.leading, bottom: room.bottom, right: room.trailing)
        view.show(page.image, data: page.data, moves: page.moves && plays)
    }

    static func dismantleUIView(_ view: PictureZoomView, coordinator: ()) { view.end() }
}

final class PictureZoomView: UIScrollView, UIScrollViewDelegate {
    private(set) var picture = UIImageView()
    var onOpen: () -> Void = {}
    var onZoomed: (Bool) -> Void = { _ in }
    var room: UIEdgeInsets = .zero { didSet { if room != oldValue { setNeedsLayout() } } }

    private var image: UIImage?
    private var data = Data()
    private var moves = false
    /// The size and the bars the picture was last fitted to.
    private var fitted: (bounds: CGSize, room: UIEdgeInsets, image: CGSize)?
    private var sharpening: Task<Void, Never>?
    private var sharp = false

    private static let corner: CGFloat = 12
    private static let margin = CGSize(width: Theme.Spacing.gutter, height: 16)

    init() {
        super.init(frame: .zero)
        delegate = self
        backgroundColor = .clear
        contentInsetAdjustmentBehavior = .never
        showsHorizontalScrollIndicator = false
        showsVerticalScrollIndicator = false
        decelerationRate = .fast
        accessibilityIdentifier = "filePreview.zoom"
        dress(picture)

        let twice = UITapGestureRecognizer(target: self, action: #selector(tappedTwice))
        twice.numberOfTapsRequired = 2
        let once = UITapGestureRecognizer(target: self, action: #selector(tapped))
        once.require(toFail: twice)
        addGestureRecognizer(twice)
        addGestureRecognizer(once)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("not from a nib") }

    func show(_ next: UIImage, data: Data, moves: Bool) {
        guard next !== image || moves != self.moves else { return }
        if moves {
            if let player = picture as? MovingPicture.Player {
                player.play(data)
            } else {
                swap(for: MovingPicture.Player(data: data))
            }
        } else if picture is MovingPicture.Player {
            swap(for: UIImageView())
        }
        image = next
        self.data = data
        self.moves = moves
        dull()
        picture.image = next
        setNeedsLayout()
        if zoomScale > 1 { sharpen() }
    }

    func end() {
        sharpening?.cancel()
        (picture as? MovingPicture.Player)?.stop()
    }

    private func swap(for view: UIImageView) {
        view.accessibilityLabel = picture.accessibilityLabel
        zoomScale = 1
        end()
        picture.removeFromSuperview()
        picture = view
        fitted = nil
        dress(view)
    }

    private func dress(_ view: UIImageView) {
        view.clipsToBounds = true
        view.layer.cornerCurve = .continuous
        view.isAccessibilityElement = true
        view.accessibilityTraits = [.image, .button]
        view.accessibilityIdentifier = "filePreview.picture"
        addSubview(view)
    }

    // MARK: Fitting

    override func layoutSubviews() {
        super.layoutSubviews()
        guard let image, bounds.width > 0, bounds.height > 0, image.size.width > 0, image.size.height > 0 else { return }
        if let fitted, fitted.bounds == bounds.size, fitted.room == room, fitted.image == image.size { return }
        fitted = (bounds.size, room, image.size)

        let space = bounds.inset(by: room).insetBy(dx: Self.margin.width, dy: Self.margin.height).size
        let ratio = max(0.001, min(space.width / image.size.width, space.height / image.size.height))
        let size = CGSize(width: image.size.width * ratio, height: image.size.height * ratio)
        // The page turned or grew under a zoomed picture: as large as it was.
        let was = zoomScale
        minimumZoomScale = 1
        maximumZoomScale = Self.largest(size, on: bounds.size)
        zoomScale = 1
        picture.frame = CGRect(origin: .zero, size: size)
        contentSize = size
        zoomScale = min(was, maximumZoomScale)
        centre()
        contentOffset = CGPoint(x: (contentSize.width + contentInset.left + contentInset.right - bounds.width) / 2 - contentInset.left,
                                y: (contentSize.height + contentInset.top + contentInset.bottom - bounds.height) / 2 - contentInset.top)
    }

    /// Four times, and for a long narrow one enough to read it: twice as
    /// wide (or as tall) as the page.
    static func largest(_ picture: CGSize, on page: CGSize) -> CGFloat {
        guard picture.width > 0, picture.height > 0 else { return 4 }
        return min(40, max(4, 2 * max(page.width / picture.width, page.height / picture.height)))
    }

    /// Between the bars while it is smaller than the room there, and free to
    /// move all the way out from under them when it is larger.
    private func centre() {
        let free = bounds.inset(by: room).size
        let x = max(0, (free.width - contentSize.width) / 2), y = max(0, (free.height - contentSize.height) / 2)
        let next = UIEdgeInsets(top: room.top + y, left: room.left + x, bottom: room.bottom + y, right: room.right + x)
        if next != contentInset { contentInset = next }
        picture.layer.cornerRadius = Self.corner / max(zoomScale, 0.1)
    }

    // MARK: Zooming

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { picture }

    func scrollViewDidZoom(_ scrollView: UIScrollView) {
        centre()
        let zoomed = zoomScale > 1.02
        // It follows a finger whichever way that sets off, also where it has
        // no more to show; at rest the drag is the sheet's.
        alwaysBounceVertical = zoomed
        alwaysBounceHorizontal = zoomed
        onZoomed(zoomed)
    }

    func scrollViewDidEndZooming(_ scrollView: UIScrollView, with view: UIView?, atScale scale: CGFloat) {
        if scale > 1.02 { sharpen() } else { dull() }
    }

    @objc private func tapped(_ tap: UITapGestureRecognizer) {
        guard zoomScale <= 1.02, picture.bounds.contains(tap.location(in: picture)) else { return }
        onOpen()
    }

    @objc private func tappedTwice(_ tap: UITapGestureRecognizer) {
        Haptics.selection()
        let animated = !UIAccessibility.isReduceMotionEnabled
        guard zoomScale <= 1.02 else { return setZoomScale(1, animated: animated) }
        // A narrow one goes to the page's width, where its lines are read.
        let to = min(maximumZoomScale, max(2.5, bounds.inset(by: room).width / max(picture.bounds.width, 1)))
        let size = CGSize(width: bounds.width / to, height: bounds.height / to)
        let at = tap.location(in: picture)
        zoom(to: CGRect(x: at.x - size.width / 2, y: at.y - size.height / 2, width: size.width, height: size.height), animated: animated)
    }

    /// The pixels a zoomed picture shows, once it is zoomed.
    private func sharpen() {
        guard !sharp, !moves, sharpening == nil, let image else { return }
        let data = data, zoom = maximumZoomScale, scale = traitCollection.displayScale
        let box = CGSize(width: bounds.width * scale, height: bounds.height * scale)
        sharpening = Task { [weak self] in
            let more = await Task.detached(priority: .userInitiated) { ImageCache.decode(data, box: box, zoom: zoom) }.value
            guard let self, !Task.isCancelled else { return }
            self.sharpening = nil
            guard let more, image === self.image, self.zoomScale > 1.02 else { return }
            self.sharp = true
            self.picture.image = more
        }
    }

    /// Lets go of them again.
    private func dull() {
        sharpening?.cancel()
        sharpening = nil
        guard sharp else { return }
        sharp = false
        picture.image = image
    }
}
