import Foundation

extension URL {
    /// A test file's `#filePath`, as a file in this tree. The compile cache
    /// compiles the worktree root as "/^wt" (Config/Debug.xcconfig), so that
    /// worktrees share it; the scheme tells the test where the tree is.
    init(sourcePath: String) {
        var path = sourcePath
        if path.hasPrefix("/^wt/"), let src = ProcessInfo.processInfo.environment["ALMA_SOURCE_ROOT"] {
            path = (src as NSString).deletingLastPathComponent + path.dropFirst("/^wt".count)
        }
        self.init(fileURLWithPath: path)
    }
}
