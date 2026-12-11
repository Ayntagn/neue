#if canImport(AppKit) && canImport(WebKit)
import AppKit
import WebKit
import XCTest
@testable import Webhost

final class HostWindowTests: XCTestCase {
    @MainActor
    func testMovingOneWebViewKeepsSiblingAndFailsClosedForMissingHost() async throws {
        _ = NSApplication.shared
        // Unshown, test-owned windows. No page loads or persistent stores.
        @MainActor
        func testWindow() -> NSWindow {
            let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 320),
                                  styleMask: [.titled], backing: .buffered, defer: false)
            window.isReleasedWhenClosed = false
            return window
        }
        func handle(_ window: NSWindow) -> UInt64 {
            UInt64(UInt(bitPattern: Unmanaged.passUnretained(window).toOpaque()))
        }
        @MainActor
        func place(_ view: WebHostView) throws {
            try view.setPlacement(x: 2, y: 8, w: 420, h: 250, clipX: 2, clipY: 8,
                                  clipW: 420, clipH: 250, visible: true, dark: false, bgRGB: 0xffffff)
        }
        let desk = testWindow(), floating = testWindow()
        defer { desk.close(); floating.close() }
        floating.setFrameOrigin(NSPoint(x: 200, y: 240))
        let panel = AuthPanel(size: NSSize(width: 380, height: 420), title: "Fixture", owner: floating)
        defer { panel.close() }
        XCTAssertEqual(panel.frame.midX, floating.frame.midX, accuracy: 1)
        XCTAssertEqual(panel.frame.midY, floating.frame.midY, accuracy: 1)
        let moving = WebHostView(ephemeral: true), sibling = WebHostView(ephemeral: true)
        defer { try? moving.close(); try? sibling.close() }
        let webView = try XCTUnwrap(moving.subviews.first { $0 is WKWebView })
        try moving.setHostWindow(windowPtr: handle(desk))
        try sibling.setHostWindow(windowPtr: handle(desk))
        try place(moving)
        try place(sibling)
        let deskOverlay = try XCTUnwrap(sibling.superview)
        try moving.setHostWindow(windowPtr: handle(floating))
        try moving.setHidden(hidden: false)
        XCTAssertTrue(moving.isHidden, "old Desk geometry must not appear in the float")
        try place(moving)
        XCTAssertTrue(moving.window === floating && !moving.isHidden)
        XCTAssertTrue(sibling.window === desk && sibling.superview === deskOverlay && !sibling.isHidden)
        XCTAssertTrue(webView.superview === moving)
        XCTAssertThrowsError(try moving.setHostWindow(windowPtr: .max))
        XCTAssertThrowsError(try place(moving))
        XCTAssertTrue(moving.isHidden && moving.window == nil)
        try moving.setHostWindow(windowPtr: handle(desk))
        try place(moving)
        XCTAssertTrue(moving.superview === deskOverlay && webView.superview === moving)
        try moving.setHostWindow(windowPtr: 0)
        XCTAssertTrue(moving.isHidden && moving.window == nil)
    }
}
#endif
