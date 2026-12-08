import Foundation
#if canImport(AppKit) && canImport(WebKit)
import AppKit
import WebKit

@MainActor
func makeHost() throws -> any Host {
    NativeHost()
}

@MainActor
final class NativeHost: Host {
    func newSession(ephemeral: Bool) throws -> any Session {
        WebHostView(ephemeral: ephemeral)
    }
}

/// DeskWKWebView subclasses WKWebView to let Desk global keyboard shortcuts
/// bubble up cleanly instead of being swallowed by WebKit.
@MainActor
private final class DeskWKWebView: WKWebView {
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if Self.isDeskShortcut(event) {
            return false
        }
        return super.performKeyEquivalent(with: event)
    }

    private static func isDeskShortcut(_ event: NSEvent) -> Bool {
        let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let chars = (event.charactersIgnoringModifiers ?? "").lowercased()

        // ⌘K, ⌘W, ⌘P, ⌘L
        if mods == .command {
            if chars == "k" || chars == "w" || chars == "p" || chars == "l" {
                return true
            }
        }
        // ⌘⇧B
        if mods == [.command, .shift] && chars == "b" {
            return true
        }
        // ⌃Tab (and ⌃⇧Tab) and ⌃`
        if mods.contains(.control) && !mods.contains(.command) && !mods.contains(.option) {
            if chars == "\t" || chars == "`" || event.keyCode == 48 || event.keyCode == 50 {
                return true
            }
        }
        return false
    }
}

/// WebHostView is the NSView (NativeView) container hosting an ephemeral or standard
/// DeskWKWebView, releasing WKWebView immediately on close so macOS reclaims WebContent.
@MainActor
final class WebHostView: NSView, Session {
    private var webView: DeskWKWebView?
    private var closed = false

    init(ephemeral: Bool) {
        super.init(frame: .zero)
        let config = WKWebViewConfiguration()
        config.websiteDataStore = ephemeral ? .nonPersistent() : .default()
        config.mediaTypesRequiringUserActionForPlayback = .all
        config.preferences.javaScriptCanOpenWindowsAutomatically = false

        let wv = DeskWKWebView(frame: .zero, configuration: config)
        wv.autoresizingMask = [.width, .height]
        wv.allowsBackForwardNavigationGestures = true
        self.addSubview(wv)
        self.webView = wv
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("WebHostView does not support NSCoder")
    }

    override func layout() {
        super.layout()
        webView?.frame = self.bounds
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

    func loadURL(url: String) throws {
        let wv = try activeWebView()
        let trimmed = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let parsed = URL(string: trimmed),
              let scheme = parsed.scheme?.lowercased(),
              scheme == "http" || scheme == "https" || scheme == "file" || scheme == "about" else {
            throw WebhostError.invalidURL
        }
        wv.load(URLRequest(url: parsed))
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
        _ = try activeWebView()
        self.isHidden = hidden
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
}
#else
@MainActor
func makeHost() throws -> any Host {
    throw NativeError.unsupported
}
#endif
