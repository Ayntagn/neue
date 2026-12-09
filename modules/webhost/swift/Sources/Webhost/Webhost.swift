import Foundation
#if canImport(AppKit) && canImport(WebKit)
import AppKit
import QuartzCore
import WebKit

@MainActor
func makeHost() throws -> any Host {
    NativeHost()
}

@MainActor
final class NativeHost: Host {
    private let signInController = SignInPanelController()

    func newSession(ephemeral: Bool) throws -> any Session {
        WebHostView(ephemeral: ephemeral)
    }

    func cookiesForURL(rawURL: String) async throws -> [BridgeCookie] {
        try await CookieBridge.cookiesForURL(rawURL: rawURL)
    }

    func setCookies(rawURL: String, cookies: [BridgeCookie]) async throws {
        try await CookieBridge.setCookies(rawURL: rawURL, cookies: cookies)
    }

    func siteRecords() async throws -> [SiteRecord] {
        try await CookieBridge.siteRecords()
    }

    func clearSiteData(domain: String) async throws {
        try await CookieBridge.clearSiteData(domain: domain)
    }

    func clearAllData() async throws {
        signInController.cancelAndClose()
        try await CookieBridge.clearAllData()
    }

    func userAgent() throws -> String {
        CookieBridge.userAgent()
    }

    func openAuthWindow(rawURL: String) throws {
        try signInController.open(rawURL: rawURL)
    }

    func authPanelState() throws -> AuthPanelState {
        signInController.state
    }
}

/// WebOverlayHost is a transparent, flipped NSView attached directly above MyGoSurfaceView
/// inside the main app NSWindow's contentView, hosting all live WebHostView clip containers.
@MainActor
final class WebOverlayHost: NSView {
    override var isFlipped: Bool { true }

    override func hitTest(_ point: NSPoint) -> NSView? {
        let v = super.hitTest(point)
        return v === self ? nil : v
    }

    static func ensureAttached() -> WebOverlayHost? {
        guard let window = findMainSurfaceWindow(),
              let contentView = window.contentView else {
            return nil
        }

        if let existing = contentView.subviews.first(where: { $0 is WebOverlayHost }) as? WebOverlayHost {
            if existing.frame != contentView.bounds {
                existing.frame = contentView.bounds
            }
            existing.autoresizingMask = [.width, .height]
            if contentView.subviews.last !== existing {
                contentView.addSubview(existing, positioned: .above, relativeTo: nil)
            }
            return existing
        }

        let overlay = WebOverlayHost(frame: contentView.bounds)
        overlay.autoresizingMask = [.width, .height]
        contentView.addSubview(overlay, positioned: .above, relativeTo: nil)
        return overlay
    }

    private static weak var cachedPrimaryWindow: NSWindow?

    private static let excludedWindowTitles: Set<String> = [
        "file tree",
        "文件树",
        "檔案樹",
        "ファイルツリー",
    ]

    static func findMainSurfaceWindow() -> NSWindow? {
        guard let app = NSApp else { return nil }

        if let cached = cachedPrimaryWindow,
           app.windows.contains(where: { $0 === cached }),
           isValidMainSurfaceWindow(cached) {
            return cached
        }
        cachedPrimaryWindow = nil

        var bestVisible: NSWindow?
        var bestVisibleArea: CGFloat = -1
        var bestFallback: NSWindow?
        var bestFallbackArea: CGFloat = -1

        for window in app.windows {
            guard isValidMainSurfaceWindow(window) else { continue }
            let area = window.frame.width * window.frame.height
            if window.isVisible {
                if area > bestVisibleArea {
                    bestVisibleArea = area
                    bestVisible = window
                }
            } else if area > bestFallbackArea {
                bestFallbackArea = area
                bestFallback = window
            }
        }

        let chosen = bestVisible ?? bestFallback
        if let chosen {
            cachedPrimaryWindow = chosen
        }
        return chosen
    }

    private static func isValidMainSurfaceWindow(_ window: NSWindow) -> Bool {
        if window is NSPanel || window is AuthPanel {
            return false
        }
        if window.level != .normal {
            return false
        }
        if window.styleMask.contains(.utilityWindow)
            || window.styleMask.contains(.hudWindow)
            || window.styleMask.contains(.nonactivatingPanel) {
            return false
        }
        let normalizedTitle = window.title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if excludedWindowTitles.contains(normalizedTitle) {
            return false
        }
        guard let contentView = window.contentView else {
            return false
        }
        return containsMyGoSurfaceView(contentView)
    }

    private static func containsMyGoSurfaceView(_ view: NSView) -> Bool {
        if NSStringFromClass(type(of: view)).contains("MyGoSurfaceView") {
            return true
        }
        for subview in view.subviews {
            if containsMyGoSurfaceView(subview) {
                return true
            }
        }
        return false
    }
}

/// DeskWKWebView subclasses WKWebView to let Desk global keyboard shortcuts
/// bubble up cleanly instead of being swallowed by WebKit.
@MainActor
final class DeskWKWebView: WKWebView {
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if Self.isDeskShortcut(event) {
            return false
        }
        return super.performKeyEquivalent(with: event)
    }

    private static func isDeskShortcut(_ event: NSEvent) -> Bool {
        let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let chars = (event.charactersIgnoringModifiers ?? "").lowercased()

        // ⌘K, ⌘P, ⌘L, ⌘W, ⌘,
        if mods == .command {
            if chars == "k" || chars == "p" || chars == "l" || chars == "w" || chars == "," || event.keyCode == 43 {
                return true
            }
        }
        // ⌘⇧B
        if mods == [.command, .shift] && chars == "b" {
            return true
        }
        // ⌘⌥B
        if mods == [.command, .option] && (chars == "b" || event.keyCode == 11) {
            return true
        }
        // ⌃Tab (and ⌃⇧Tab) and ⌃`
        if mods.contains(.control) && !mods.contains(.command) && !mods.contains(.option) {
            if chars == "\t" || chars == "`" || chars == "~" || event.keyCode == 48 || event.keyCode == 50 {
                return true
            }
        }
        return false
    }
}

/// WebHostView is the clipped NSView container hosting a persistent or ephemeral DeskWKWebView
/// inside WebOverlayHost, releasing WKWebView immediately on close so macOS reclaims WebContent.
@MainActor
final class WebHostView: NSView, Session {
    private struct Placement {
        var x: Double
        var y: Double
        var w: Double
        var h: Double
        var clipX: Double
        var clipY: Double
        var clipW: Double
        var clipH: Double
        var visible: Bool
        var dark: Bool
        var bgRGB: UInt32

        func matches(_ other: Placement, tolerance: Double) -> Bool {
            visible == other.visible
                && dark == other.dark
                && bgRGB == other.bgRGB
                && abs(x - other.x) <= tolerance
                && abs(y - other.y) <= tolerance
                && abs(w - other.w) <= tolerance
                && abs(h - other.h) <= tolerance
                && abs(clipX - other.clipX) <= tolerance
                && abs(clipY - other.clipY) <= tolerance
                && abs(clipW - other.clipW) <= tolerance
                && abs(clipH - other.clipH) <= tolerance
        }
    }

    private var webView: DeskWKWebView?
    private var kvoObservations: [NSKeyValueObservation] = []
    private var popupPanels: [PopupAuthPanelController] = []

    private var closed = false
    private var hasCommittedFirstPage = false
    private var loadingProgressFloor: Double = 0.0
    private var explicitFileLoadURL: URL?
    private var lastProcessTerminationReload: Date?

    private var lastPlacement: Placement?
    private var lastBgCGColor: CGColor?
    private var explicitMediaSuspended = false
    private var effectiveMediaSuspended = false

    private var cachedSnapshot = SessionSnapshot(
        seq: 0,
        url: "",
        title: "",
        progress: 0,
        isLoading: false,
        canGoBack: false,
        canGoForward: false,
        secure: false,
        lastError: "",
        pendingPopupURL: ""
    )

    override var isFlipped: Bool { true }
    override var mouseDownCanMoveWindow: Bool { false }

    init(ephemeral: Bool) {
        super.init(frame: .zero)
        self.wantsLayer = true
        self.layer?.masksToBounds = true
        self.isHidden = true

        let config = WKWebViewConfiguration()
        config.websiteDataStore = ephemeral ? .nonPersistent() : .default()
        config.mediaTypesRequiringUserActionForPlayback = .all
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.applicationNameForUserAgent = CookieBridge.safariApplicationName()

        let wv = DeskWKWebView(frame: .zero, configuration: config)
        wv.allowsBackForwardNavigationGestures = true
        wv.navigationDelegate = self
        wv.uiDelegate = self
        wv.alphaValue = 0
        self.addSubview(wv)
        self.webView = wv

        installKVO(on: wv)
        _ = attachToOverlayIfNeeded()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("WebHostView does not support NSCoder")
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        self.wantsLayer = true
        self.layer?.masksToBounds = true
        if let cgColor = lastBgCGColor {
            self.layer?.backgroundColor = cgColor
        }
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        syncWebViewFrameIfUnplaced()
    }

    override func layout() {
        super.layout()
        syncWebViewFrameIfUnplaced()
    }

    private func syncWebViewFrameIfUnplaced() {
        guard let wv = webView else { return }
        if let p = lastPlacement {
            let expectedW = max(0.0, p.clipW)
            let expectedH = max(0.0, p.clipH)
            if abs(Double(self.bounds.width) - expectedW) <= 0.5
                && abs(Double(self.bounds.height) - expectedH) <= 0.5 {
                let target = NSRect(
                    x: p.x - p.clipX,
                    y: p.y - p.clipY,
                    width: max(0.0, p.w),
                    height: max(0.0, p.h)
                )
                if wv.frame != target {
                    wv.frame = target
                }
                return
            }
        }
        if wv.frame != self.bounds {
            wv.frame = self.bounds
        }
    }

    @discardableResult
    private func attachToOverlayIfNeeded() -> Bool {
        guard !closed else { return false }
        guard let overlay = WebOverlayHost.ensureAttached() else {
            return false
        }
        if self.superview !== overlay {
            self.removeFromSuperview()
            overlay.addSubview(self)
            return true
        }
        return false
    }

    private func activeWebView() throws -> DeskWKWebView {
        if closed {
            throw NativeError.closed
        }
        guard let wv = webView else {
            throw NativeError.closed
        }
        return wv
    }

    private func syncMediaSuspension(for wv: DeskWKWebView) {
        let shouldSuspend = explicitMediaSuspended || self.isHidden
        guard shouldSuspend != effectiveMediaSuspended else { return }
        effectiveMediaSuspended = shouldSuspend
        if shouldSuspend {
            wv.pauseAllMediaPlayback(completionHandler: nil)
        }
        wv.setAllMediaPlaybackSuspended(shouldSuspend, completionHandler: nil)
    }

    // MARK: - KVO & Snapshot Sync

    private func installKVO(on wv: DeskWKWebView) {
        let onChange: @Sendable () -> Void = { [weak self] in
            if Thread.isMainThread {
                MainActor.assumeIsolated {
                    self?.refreshSnapshotFromWebView()
                }
            } else {
                DispatchQueue.main.async {
                    MainActor.assumeIsolated {
                        self?.refreshSnapshotFromWebView()
                    }
                }
            }
        }

        kvoObservations = [
            wv.observe(\.url, options: [.new]) { _, _ in onChange() },
            wv.observe(\.title, options: [.new]) { _, _ in onChange() },
            wv.observe(\.estimatedProgress, options: [.new]) { _, _ in onChange() },
            wv.observe(\.isLoading, options: [.new]) { _, _ in onChange() },
            wv.observe(\.canGoBack, options: [.new]) { _, _ in onChange() },
            wv.observe(\.canGoForward, options: [.new]) { _, _ in onChange() },
            wv.observe(\.hasOnlySecureContent, options: [.new]) { _, _ in onChange() },
        ]
    }

    private func refreshSnapshotFromWebView(forceBump: Bool = false) {
        guard !closed, let wv = webView else { return }
        let newURL = wv.url?.absoluteString ?? ""
        let newTitle = wv.title ?? ""
        let isLoading = wv.isLoading
        let rawProgress = wv.estimatedProgress
        let newProgress = isLoading ? max(rawProgress, loadingProgressFloor) : rawProgress
        let newCanGoBack = wv.canGoBack
        let newCanGoForward = wv.canGoForward
        let newSecure = wv.hasOnlySecureContent

        let changed = forceBump
            || cachedSnapshot.url != newURL
            || cachedSnapshot.title != newTitle
            || cachedSnapshot.progress != newProgress
            || cachedSnapshot.isLoading != isLoading
            || cachedSnapshot.canGoBack != newCanGoBack
            || cachedSnapshot.canGoForward != newCanGoForward
            || cachedSnapshot.secure != newSecure

        guard changed else { return }

        cachedSnapshot.url = newURL
        cachedSnapshot.title = newTitle
        cachedSnapshot.progress = newProgress
        cachedSnapshot.isLoading = isLoading
        cachedSnapshot.canGoBack = newCanGoBack
        cachedSnapshot.canGoForward = newCanGoForward
        cachedSnapshot.secure = newSecure
        cachedSnapshot.seq &+= 1
    }

    private func setSnapshotError(_ message: String) {
        guard !closed else { return }
        cachedSnapshot.lastError = message
        cachedSnapshot.seq &+= 1
    }

    // MARK: - Session Protocol

    func loadURL(url: String) throws {
        let wv = try activeWebView()
        let trimmed = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let parsed = URL(string: trimmed),
              let scheme = parsed.scheme?.lowercased(),
              scheme == "http" || scheme == "https" || scheme == "file" || scheme == "about" else {
            throw WebhostError.invalidURL
        }
        if !hasCommittedFirstPage {
            wv.alphaValue = 0
        }
        if scheme == "file" {
            explicitFileLoadURL = parsed.standardizedFileURL
            wv.loadFileURL(parsed, allowingReadAccessTo: parsed.deletingLastPathComponent())
        } else {
            explicitFileLoadURL = nil
            wv.load(URLRequest(url: parsed))
        }
    }

    func goBack() throws {
        let wv = try activeWebView()
        if wv.canGoBack {
            wv.goBack()
        }
    }

    func goForward() throws {
        let wv = try activeWebView()
        if wv.canGoForward {
            wv.goForward()
        }
    }

    func reload() throws {
        let wv = try activeWebView()
        wv.reload()
    }

    func stop() throws {
        let wv = try activeWebView()
        wv.stopLoading()
    }

    func currentURL() throws -> String {
        let wv = try activeWebView()
        return wv.url?.absoluteString ?? ""
    }

    func title() throws -> String {
        let wv = try activeWebView()
        return wv.title ?? ""
    }

    func canGoBack() throws -> Bool {
        let wv = try activeWebView()
        return wv.canGoBack
    }

    func canGoForward() throws -> Bool {
        let wv = try activeWebView()
        return wv.canGoForward
    }

    func isLoading() throws -> Bool {
        let wv = try activeWebView()
        return wv.isLoading
    }

    func setHidden(hidden: Bool) throws {
        let wv = try activeWebView()
        self.isHidden = hidden
        if var p = lastPlacement {
            p.visible = !hidden
            lastPlacement = p
        }
        syncMediaSuspension(for: wv)
    }

    func setPlacement(
        x: Double,
        y: Double,
        w: Double,
        h: Double,
        clipX: Double,
        clipY: Double,
        clipW: Double,
        clipH: Double,
        visible: Bool,
        dark: Bool,
        bgRGB: UInt32
    ) throws {
        let wv = try activeWebView()
        let didAttach = attachToOverlayIfNeeded()

        let next = Placement(
            x: x,
            y: y,
            w: w,
            h: h,
            clipX: clipX,
            clipY: clipY,
            clipW: clipW,
            clipH: clipH,
            visible: visible,
            dark: dark,
            bgRGB: bgRGB
        )

        if !didAttach, let prev = lastPlacement, prev.matches(next, tolerance: 0.5) {
            return
        }

        CATransaction.begin()
        CATransaction.setDisableActions(true)
        defer { CATransaction.commit() }

        lastPlacement = next

        self.isHidden = !visible
        syncMediaSuspension(for: wv)

        let clipFrame = NSRect(
            x: clipX,
            y: clipY,
            width: max(0.0, clipW),
            height: max(0.0, clipH)
        )
        if self.frame != clipFrame {
            self.frame = clipFrame
        }

        let webFrame = NSRect(
            x: x - clipX,
            y: y - clipY,
            width: max(0.0, w),
            height: max(0.0, h)
        )
        if wv.frame != webFrame {
            wv.frame = webFrame
        }

        let r = CGFloat((bgRGB >> 16) & 0xFF) / 255.0
        let g = CGFloat((bgRGB >> 8) & 0xFF) / 255.0
        let b = CGFloat(bgRGB & 0xFF) / 255.0
        let bgColor = NSColor(srgbRed: r, green: g, blue: b, alpha: 1.0)
        lastBgCGColor = bgColor.cgColor

        self.wantsLayer = true
        self.layer?.masksToBounds = true
        self.layer?.backgroundColor = bgColor.cgColor
        wv.underPageBackgroundColor = bgColor
        wv.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
    }

    func snapshot() throws -> SessionSnapshot {
        _ = try activeWebView()
        return cachedSnapshot
    }

    func consumePopupURL() throws -> String {
        _ = try activeWebView()
        let pending = cachedSnapshot.pendingPopupURL
        if !pending.isEmpty {
            cachedSnapshot.pendingPopupURL = ""
            cachedSnapshot.seq &+= 1
        }
        return pending
    }

    func setMediaSuspended(suspended: Bool) throws {
        let wv = try activeWebView()
        explicitMediaSuspended = suspended
        syncMediaSuspension(for: wv)
    }

    nonisolated func close() throws {
        if Thread.isMainThread {
            MainActor.assumeIsolated {
                self.teardown()
            }
        } else {
            DispatchQueue.main.sync {
                MainActor.assumeIsolated {
                    self.teardown()
                }
            }
        }
    }

    private func teardown() {
        if closed {
            return
        }
        closed = true

        for obs in kvoObservations {
            obs.invalidate()
        }
        kvoObservations.removeAll()

        let popups = popupPanels
        popupPanels.removeAll()
        for popup in popups {
            popup.closePanel()
        }

        if let wv = webView {
            wv.stopLoading()
            wv.pauseAllMediaPlayback(completionHandler: nil)
            wv.setAllMediaPlaybackSuspended(true, completionHandler: nil)
            wv.navigationDelegate = nil
            wv.uiDelegate = nil
            wv.loadHTMLString("", baseURL: nil)
            wv.removeFromSuperview()
            webView = nil
        }
        self.removeFromSuperview()
    }

    private static func isIgnorableNavigationError(_ error: Error) -> Bool {
        let nsError = error as NSError
        if nsError.domain == NSURLErrorDomain && nsError.code == NSURLErrorCancelled {
            return true
        }
        if nsError.domain == "WebKitErrorDomain" && nsError.code == 102 {
            return true
        }
        return false
    }

    private static func conciseErrorMessage(_ error: Error) -> String {
        let nsError = error as NSError
        let desc = nsError.localizedDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        if !desc.isEmpty {
            return desc
        }
        return "Navigation error (\(nsError.domain) \(nsError.code))"
    }
}

// MARK: - WKNavigationDelegate

extension WebHostView: WKNavigationDelegate {
    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        guard !closed else { return }
        cachedSnapshot.lastError = ""
        loadingProgressFloor = 0.1
        refreshSnapshotFromWebView(forceBump: true)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        guard !closed else { return }
        hasCommittedFirstPage = true
        webView.alphaValue = 1
        cachedSnapshot.lastError = ""
        refreshSnapshotFromWebView(forceBump: true)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        guard !closed else { return }
        hasCommittedFirstPage = true
        webView.alphaValue = 1
        loadingProgressFloor = 0.0
        explicitFileLoadURL = nil
        CookieBridge.captureUserAgent(from: webView)
        refreshSnapshotFromWebView(forceBump: true)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        guard !closed else { return }
        loadingProgressFloor = 0.0
        webView.alphaValue = 1
        if Self.isIgnorableNavigationError(error) {
            refreshSnapshotFromWebView()
            return
        }
        setSnapshotError(Self.conciseErrorMessage(error))
        refreshSnapshotFromWebView()
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        guard !closed else { return }
        loadingProgressFloor = 0.0
        webView.alphaValue = 1
        if Self.isIgnorableNavigationError(error) {
            refreshSnapshotFromWebView()
            return
        }
        setSnapshotError(Self.conciseErrorMessage(error))
        refreshSnapshotFromWebView()
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        guard !closed else { return }
        loadingProgressFloor = 0.0
        webView.alphaValue = 1
        setSnapshotError("Web content process terminated")
        refreshSnapshotFromWebView()

        guard !self.isHidden else { return }
        let now = Date()
        if let last = lastProcessTerminationReload, now.timeIntervalSince(last) < 30.0 {
            return
        }
        lastProcessTerminationReload = now
        webView.reload()
    }

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationAction: WKNavigationAction,
        decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
    ) {
        if let url = navigationAction.request.url,
           url.scheme?.lowercased() == "file" {
            let allowed = navigationAction.navigationType == .other
                && explicitFileLoadURL != nil
                && url.standardizedFileURL == explicitFileLoadURL?.standardizedFileURL
            decisionHandler(allowed ? .allow : .cancel)
            return
        }
        decisionHandler(.allow)
    }
}

// MARK: - WKUIDelegate

extension WebHostView: WKUIDelegate {
    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        guard !closed else { return nil }
        let targetURL = navigationAction.request.url
        let isPlainTargetBlank =
            navigationAction.navigationType == .linkActivated
            && windowFeatures.width == nil
            && windowFeatures.height == nil
            && !(targetURL.map(CookieBridge.isOAuthOrIdPURL) ?? false)

        if isPlainTargetBlank {
            if CookieBridge.isWebHTTPURL(targetURL),
               let urlStr = targetURL?.absoluteString,
               !urlStr.isEmpty {
                cachedSnapshot.pendingPopupURL = urlStr
                cachedSnapshot.seq &+= 1
            }
            return nil
        }

        guard CookieBridge.isAllowedPopupURL(targetURL) else { return nil }
        guard popupPanels.count < PopupAuthPanelController.maxChildPanels else { return nil }

        let popup = PopupAuthPanelController(depth: 1)
        popupPanels.append(popup)
        return popup.present(
            configuration: configuration,
            initialURL: targetURL,
            windowFeatures: windowFeatures
        ) { [weak self] closedPopup in
            self?.popupPanels.removeAll { $0 === closedPopup }
        }
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptAlertPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping () -> Void
    ) {
        WebAlertDialogs.runAlert(message: message, window: self.window, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptConfirmPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (Bool) -> Void
    ) {
        WebAlertDialogs.runConfirm(message: message, window: self.window, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptTextInputPanelWithPrompt prompt: String,
        defaultText: String?,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (String?) -> Void
    ) {
        WebAlertDialogs.runPrompt(prompt: prompt, defaultText: defaultText, window: self.window, completion: completionHandler)
    }
}
#else
@MainActor
func makeHost() throws -> any Host {
    throw NativeError.unsupported
}
#endif
