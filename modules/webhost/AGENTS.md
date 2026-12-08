# Native module webhost

webhost is an optional macOS Swift MyGo native module wrapping `WKWebView`
as a `native.View` for ephemeral Web-mode browsing, with an automatic
`errors.ErrUnsupported` fallback on non-macOS platforms or when the native
library is not built.

- `webhost.go` declares the Go contract (`Host` entry point and `Session` view).
- `webhost_native.go` and `swift/Sources/Webhost/Webhost.mygo.swift` are generated
  by `go tool mygo native check ./modules/webhost` (never edit them by hand).
- `swift/Sources/Webhost/Webhost.swift` implements `WebHostView: WKWebView` with
  non-persistent storage, disabled autoplay, Desk shortcut pass-through, and
  immediate teardown on `Close()`.
