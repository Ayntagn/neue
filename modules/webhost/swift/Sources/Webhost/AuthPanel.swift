import Foundation
#if canImport(AppKit) && canImport(WebKit)
import AppKit
import WebKit

/// AuthPanel is an NSPanel dedicated to Sign-In and OAuth/SSO popups.
/// WebOverlayHost explicitly skips AuthPanel (and all NSPanel subclasses) when locating the main window.
@MainActor
final class AuthPanel: NSPanel {
    init(size: NSSize, title: String) {
        let rect = NSRect(origin: .zero, size: size)
        super.init(
            contentRect: rect,
            styleMask: [.titled, .closable, .resizable],
            backing: .buffered,
            defer: false
        )
        self.title = title
        self.isReleasedWhenClosed = false
        self.isFloatingPanel = false
        self.hidesOnDeactivate = false
        self.minSize = NSSize(width: 360, height: 420)
        Self.centerPanel(self)
    }

    static func popupSize(from features: WKWindowFeatures?) -> NSSize {
        let defaultWidth: CGFloat = 480
        let defaultHeight: CGFloat = 680
        let w = features?.width?.doubleValue ?? Double(defaultWidth)
        let h = features?.height?.doubleValue ?? Double(defaultHeight)
        let clampedW = CGFloat(max(360.0, min(1200.0, w > 0 ? w : Double(defaultWidth))))
        let clampedH = CGFloat(max(420.0, min(960.0, h > 0 ? h : Double(defaultHeight))))
        return NSSize(width: clampedW, height: clampedH)
    }

    private static func centerPanel(_ panel: NSPanel) {
        if let parent = WebOverlayHost.findMainSurfaceWindow(), parent.isVisible {
            let pf = parent.frame
            let sf = panel.frame
            let x = pf.midX - sf.width / 2
            let y = pf.midY - sf.height / 2
            panel.setFrameOrigin(NSPoint(x: x, y: y))
            return
        }
        if let parent = NSApp?.mainWindow, !(parent is NSPanel), parent.level == .normal, parent.isVisible {
            let pf = parent.frame
            let sf = panel.frame
            let x = pf.midX - sf.width / 2
            let y = pf.midY - sf.height / 2
            panel.setFrameOrigin(NSPoint(x: x, y: y))
            return
        }
        if let screenFrame = NSScreen.main?.visibleFrame {
            let sf = panel.frame
            let x = screenFrame.midX - sf.width / 2
            let y = screenFrame.midY - sf.height / 2
            panel.setFrameOrigin(NSPoint(x: x, y: y))
            return
        }
        panel.center()
    }
}

/// Shared JS dialog helpers for WKUIDelegate implementations.
@MainActor
enum WebAlertDialogs {
    static func runAlert(message: String, window: NSWindow?, completion: @escaping () -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        if let win = window {
            alert.beginSheetModal(for: win) { _ in
                completion()
            }
        } else {
            _ = alert.runModal()
            completion()
        }
    }

    static func runConfirm(message: String, window: NSWindow?, completion: @escaping (Bool) -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        if let win = window {
            alert.beginSheetModal(for: win) { response in
                completion(response == .alertFirstButtonReturn)
            }
        } else {
            let response = alert.runModal()
            completion(response == .alertFirstButtonReturn)
        }
    }

    static func runPrompt(prompt: String, defaultText: String?, window: NSWindow?, completion: @escaping (String?) -> Void) {
        let alert = NSAlert()
        alert.messageText = prompt
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        let input = NSTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 24))
        input.stringValue = defaultText ?? ""
        alert.accessoryView = input
        if let win = window {
            alert.beginSheetModal(for: win) { response in
                completion(response == .alertFirstButtonReturn ? input.stringValue : nil)
            }
            win.makeFirstResponder(input)
        } else {
            let response = alert.runModal()
            completion(response == .alertFirstButtonReturn ? input.stringValue : nil)
        }
    }
}

/// PopupAuthPanelController hosts an OAuth/SSO popup WKWebView inside a centered AuthPanel.
@MainActor
final class PopupAuthPanelController: NSObject, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate {
    static let maxPopupDepth = 2
    static let maxChildPanels = 3

    private let depth: Int
    private var panel: AuthPanel?
    private var webView: DeskWKWebView?
    private var childPopups: [PopupAuthPanelController] = []
    private var onClose: ((PopupAuthPanelController) -> Void)?
    private var closed = false

    init(depth: Int = 1) {
        self.depth = depth
        super.init()
    }

    func present(
        configuration: WKWebViewConfiguration,
        initialURL: URL?,
        windowFeatures: WKWindowFeatures?,
        onClose: @escaping (PopupAuthPanelController) -> Void
    ) -> DeskWKWebView {
        self.onClose = onClose
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = false
        let size = AuthPanel.popupSize(from: windowFeatures)
        let hostTitle = initialURL?.host ?? "Sign In"
        let panel = AuthPanel(size: size, title: hostTitle)
        panel.delegate = self

        let wv = DeskWKWebView(frame: panel.contentView?.bounds ?? NSRect(origin: .zero, size: size), configuration: configuration)
        wv.autoresizingMask = [.width, .height]
        wv.allowsBackForwardNavigationGestures = true
        wv.navigationDelegate = self
        wv.uiDelegate = self
        panel.contentView?.addSubview(wv)

        self.panel = panel
        self.webView = wv

        panel.makeKeyAndOrderFront(nil)
        return wv
    }

    func closePanel() {
        guard !closed else { return }
        if let p = panel {
            p.close()
        } else {
            cleanup()
        }
    }

    private func cleanup() {
        guard !closed else { return }
        closed = true

        let children = childPopups
        childPopups.removeAll()
        for child in children {
            child.closePanel()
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
        panel?.delegate = nil
        panel = nil

        let cb = onClose
        onClose = nil
        cb?(self)
    }

    // MARK: - NSWindowDelegate

    func windowWillClose(_ notification: Notification) {
        cleanup()
    }

    // MARK: - WKNavigationDelegate

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationAction: WKNavigationAction,
        decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
    ) {
        decisionHandler(CookieBridge.isAllowedAuthNavigation(navigationAction) ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        if let host = webView.url?.host, !host.isEmpty {
            panel?.title = host
        }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        if let host = webView.url?.host, !host.isEmpty {
            panel?.title = host
        }
    }

    // MARK: - WKUIDelegate

    func webViewDidClose(_ webView: WKWebView) {
        closePanel()
    }

    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        guard !closed else { return nil }
        guard depth < Self.maxPopupDepth else { return nil }
        guard childPopups.count < Self.maxChildPanels else { return nil }
        guard CookieBridge.isAllowedPopupURL(navigationAction.request.url) else { return nil }

        let child = PopupAuthPanelController(depth: depth + 1)
        childPopups.append(child)
        return child.present(
            configuration: configuration,
            initialURL: navigationAction.request.url,
            windowFeatures: windowFeatures
        ) { [weak self] closedChild in
            self?.childPopups.removeAll { $0 === closedChild }
        }
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptAlertPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping () -> Void
    ) {
        WebAlertDialogs.runAlert(message: message, window: panel, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptConfirmPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (Bool) -> Void
    ) {
        WebAlertDialogs.runConfirm(message: message, window: panel, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptTextInputPanelWithPrompt prompt: String,
        defaultText: String?,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (String?) -> Void
    ) {
        WebAlertDialogs.runPrompt(prompt: prompt, defaultText: defaultText, window: panel, completion: completionHandler)
    }
}

/// SignInPanelController manages NativeHost.openAuthWindow(rawURL:) and authPanelState().
@MainActor
final class SignInPanelController: NSObject, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate {
    private final class WeakBox {
        weak var value: SignInPanelController?
        init(_ value: SignInPanelController) { self.value = value }
    }

    private static var activeControllers: [WeakBox] = []

    static func cancelAllActivePanels() {
        activeControllers.removeAll { $0.value == nil }
        for box in activeControllers {
            box.value?.cancelAndClose()
        }
    }

    private var panel: AuthPanel?
    private var webView: DeskWKWebView?
    private var childPopups: [PopupAuthPanelController] = []

    private var flowGen: UInt64 = 0
    private var closing = false
    private var initialHost: String = ""
    private var lastVisitedURL: String = ""
    private var baselineCookies: [String: CookieBridge.CookieSnapshotEntry] = [:]
    private var baselineCaptured = false
    private var cookiesChanged = false

    private(set) var state = AuthPanelState(open: false, completedDomain: "", finalURL: "")

    override init() {
        super.init()
        Self.activeControllers.removeAll { $0.value == nil }
        Self.activeControllers.append(WeakBox(self))
    }

    func open(rawURL: String) throws {
        let parsed = try CookieBridge.parseHTTPURL(rawURL)
        let host = CookieBridge.normalizeDomain(parsed.host ?? "")

        // Invalidate any in-flight tasks from a previous flow and tear down any existing panel.
        flowGen &+= 1
        let gen = flowGen
        closing = false
        teardownPanelViews()

        initialHost = host
        lastVisitedURL = parsed.absoluteString
        baselineCookies = [:]
        baselineCaptured = false
        cookiesChanged = false
        state = AuthPanelState(open: true, completedDomain: "", finalURL: "")

        let config = WKWebViewConfiguration()
        config.websiteDataStore = .default()
        config.mediaTypesRequiringUserActionForPlayback = .all
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.applicationNameForUserAgent = CookieBridge.safariApplicationName()

        let panel = AuthPanel(size: NSSize(width: 480, height: 680), title: "Sign In — \(host)")
        panel.delegate = self

        let wv = DeskWKWebView(
            frame: panel.contentView?.bounds ?? NSRect(x: 0, y: 0, width: 480, height: 680),
            configuration: config
        )
        wv.autoresizingMask = [.width, .height]
        wv.allowsBackForwardNavigationGestures = true
        wv.navigationDelegate = self
        wv.uiDelegate = self
        panel.contentView?.addSubview(wv)

        self.panel = panel
        self.webView = wv

        // Capture cookie baseline before loading so we can detect auth cookie writes/rotations.
        Task { @MainActor [weak self] in
            guard let self, self.flowGen == gen else { return }
            let cookies = await WKWebsiteDataStore.default().httpCookieStore.allCookies()
            guard self.flowGen == gen, !self.baselineCaptured else { return }
            self.baselineCookies = CookieBridge.cookieSnapshot(forSiteHost: host, cookies: cookies)
            self.baselineCaptured = true
        }

        wv.load(URLRequest(url: parsed))
        panel.makeKeyAndOrderFront(nil)
    }

    /// Immediately cancels any active sign-in flow and closes its panel + popups without
    /// publishing a completion result (used e.g. by ClearAllData before wiping cookies).
    func cancelAndClose() {
        flowGen &+= 1
        closing = false
        teardownPanelViews()
        initialHost = ""
        lastVisitedURL = ""
        baselineCookies = [:]
        baselineCaptured = false
        cookiesChanged = false
        state = AuthPanelState(open: false, completedDomain: "", finalURL: "")
    }

    private func teardownPanelViews() {
        let children = childPopups
        childPopups.removeAll()
        for child in children {
            child.closePanel()
        }

        if let p = panel {
            p.delegate = nil
            p.close()
            panel = nil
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
    }

    private func evaluateAuthProgress(currentURL: URL?) {
        guard !closing else { return }
        if let url = currentURL {
            lastVisitedURL = url.absoluteString
            if let host = url.host, !host.isEmpty {
                panel?.title = "Sign In — \(host)"
            }
        }

        let targetInitialHost = initialHost
        guard !targetInitialHost.isEmpty else { return }
        let gen = flowGen
        let navURL = currentURL

        Task { @MainActor [weak self] in
            guard let self, self.flowGen == gen, !self.closing else { return }
            let cookies = await WKWebsiteDataStore.default().httpCookieStore.allCookies()
            guard self.flowGen == gen, !self.closing else { return }

            let currentSnapshot = CookieBridge.cookieSnapshot(forSiteHost: targetInitialHost, cookies: cookies)

            var navigatedToTargetNonAuthPage = false
            var normalizedCurHost = ""
            if let url = navURL, let curHost = url.host {
                normalizedCurHost = CookieBridge.normalizeDomain(curHost)
                if CookieBridge.domainsShareSite(targetInitialHost, normalizedCurHost)
                    && !CookieBridge.isAuthOrLoginURL(url) {
                    navigatedToTargetNonAuthPage = true
                }
            }

            if CookieBridge.hasAuthCookieDelta(
                baseline: self.baselineCookies,
                current: currentSnapshot,
                baselineCaptured: self.baselineCaptured,
                navigatedToTargetNonAuthPage: navigatedToTargetNonAuthPage
            ) {
                self.cookiesChanged = true
            }

            if self.cookiesChanged, navigatedToTargetNonAuthPage, let url = navURL {
                self.state = AuthPanelState(
                    open: true,
                    completedDomain: normalizedCurHost,
                    finalURL: url.absoluteString
                )
            }
        }
    }

    // MARK: - NSWindowDelegate

    func windowWillClose(_ notification: Notification) {
        guard !closing else { return }
        closing = true

        let gen = flowGen
        let hostAtClose = initialHost
        let urlAtClose = lastVisitedURL
        let prevCompletedDomain = state.completedDomain
        let prevFinalURL = state.finalURL
        let alreadyChanged = cookiesChanged
        let capturedBaseline = baselineCookies
        let wasBaselineCaptured = baselineCaptured

        // Tear down UI immediately, but keep state.open == true until the final async
        // cookie check completes so Go's poller does not stop prematurely.
        teardownPanelViews()

        if !prevCompletedDomain.isEmpty {
            flowGen &+= 1
            closing = false
            state = AuthPanelState(
                open: false,
                completedDomain: prevCompletedDomain,
                finalURL: prevFinalURL
            )
            return
        }

        if hostAtClose.isEmpty {
            flowGen &+= 1
            closing = false
            state = AuthPanelState(open: false, completedDomain: "", finalURL: "")
            return
        }

        // Perform one final async cookie check before publishing ONE atomic terminal state.
        Task { @MainActor [weak self] in
            guard let self, self.flowGen == gen else { return }
            let cookies = await WKWebsiteDataStore.default().httpCookieStore.allCookies()
            guard self.flowGen == gen else { return }

            let currentSnapshot = CookieBridge.cookieSnapshot(forSiteHost: hostAtClose, cookies: cookies)
            var navigatedToTargetNonAuthPage = false
            if let url = URL(string: urlAtClose), let curHost = url.host {
                let normalizedCurHost = CookieBridge.normalizeDomain(curHost)
                if CookieBridge.domainsShareSite(hostAtClose, normalizedCurHost)
                    && !CookieBridge.isAuthOrLoginURL(url) {
                    navigatedToTargetNonAuthPage = true
                }
            }

            let deltaDetected = CookieBridge.hasAuthCookieDelta(
                baseline: wasBaselineCaptured ? capturedBaseline : [:],
                current: currentSnapshot,
                baselineCaptured: wasBaselineCaptured,
                navigatedToTargetNonAuthPage: navigatedToTargetNonAuthPage
            )

            let completedDomain: String
            let finalURL: String
            if alreadyChanged || deltaDetected {
                completedDomain = hostAtClose
                finalURL = urlAtClose
            } else {
                completedDomain = ""
                finalURL = ""
            }

            self.flowGen &+= 1
            self.closing = false
            self.state = AuthPanelState(
                open: false,
                completedDomain: completedDomain,
                finalURL: finalURL
            )
        }
    }

    // MARK: - WKNavigationDelegate

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationAction: WKNavigationAction,
        decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
    ) {
        decisionHandler(CookieBridge.isAllowedAuthNavigation(navigationAction) ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        evaluateAuthProgress(currentURL: webView.url)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        CookieBridge.captureUserAgent(from: webView)
        evaluateAuthProgress(currentURL: webView.url)
    }

    // MARK: - WKUIDelegate

    func webViewDidClose(_ webView: WKWebView) {
        panel?.close()
    }

    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        guard !closing else { return nil }
        guard childPopups.count < PopupAuthPanelController.maxChildPanels else { return nil }
        guard CookieBridge.isAllowedPopupURL(navigationAction.request.url) else { return nil }

        let child = PopupAuthPanelController(depth: 1)
        childPopups.append(child)
        return child.present(
            configuration: configuration,
            initialURL: navigationAction.request.url,
            windowFeatures: windowFeatures
        ) { [weak self] closedChild in
            self?.childPopups.removeAll { $0 === closedChild }
            // Re-evaluate auth cookies after an OAuth popup closes (IdP callback often completes right then).
            if let self, !self.closing {
                self.evaluateAuthProgress(currentURL: self.webView?.url)
            }
        }
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptAlertPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping () -> Void
    ) {
        WebAlertDialogs.runAlert(message: message, window: panel, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptConfirmPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (Bool) -> Void
    ) {
        WebAlertDialogs.runConfirm(message: message, window: panel, completion: completionHandler)
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptTextInputPanelWithPrompt prompt: String,
        defaultText: String?,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (String?) -> Void
    ) {
        WebAlertDialogs.runPrompt(prompt: prompt, defaultText: defaultText, window: panel, completion: completionHandler)
    }
}
#endif
