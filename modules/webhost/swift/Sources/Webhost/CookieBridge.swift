import Foundation
#if canImport(AppKit) && canImport(WebKit)
import AppKit
import WebKit

/// CookieBridge provides persistent WKWebsiteDataStore cookie bridging,
/// site data summarization/clearing, URL/OAuth classification, and User-Agent caching.
@MainActor
enum CookieBridge {
    private static var probedUA: String?
    private static var resolvedSystemUA: String?
    private static var cachedSafariAppName: String?
    private static var uaProbeStarted = false
    private static var uaProbeWebView: WKWebView?

    private static let sessionCookieTokens: [String] = [
        "sess", "sid", "auth", "token", "login", "_session", "jwt", "csrf", "uid", "user",
    ]

    private static let authCookieTokens: [String] = [
        "sess", "sid", "auth", "token", "login", "_session", "jwt", "uid", "user",
        "logged_in", "remember", "account", "identity", "access", "refresh",
    ]

    private static let nonAuthCookieExactNames: Set<String> = [
        "_ga", "_gid", "_gat", "_fbp", "_fbc", "_gcl_au", "_clck", "_clsk",
        "_uetsid", "_uetvid", "_pin_unauth", "_tt_enable_cookie", "_ttp",
        "cf_clearance", "__cf_bm", "__cfduid", "_cfuvid",
        "ajs_anonymous_id", "ajs_group_id", "amplitude_id", "mp_mixpanel",
        "optimizelyenduserid", "intercom-device-id", "hubspotutk", "__hstc", "__hssc", "__hssrc",
        "nid", "consent", "cookieconsent_status", "optanonconsent", "euconsent-v2",
    ]

    private static let nonAuthCookiePrefixes: [String] = [
        "_ga_", "_gat_", "_gcl_", "_hj", "_pk_", "utm_", "amplitude_", "mp_", "_dd_",
    ]

    private static let multiPartPublicSuffixes: Set<String> = [
        "co.uk", "org.uk", "ac.uk", "gov.uk",
        "com.cn", "net.cn", "org.cn", "edu.cn",
        "co.jp", "ne.jp", "or.jp", "go.jp",
        "com.au", "net.au", "org.au",
        "com.br", "com.tw", "com.hk",
        "co.kr", "com.sg", "co.nz",
        "github.io", "gitlab.io", "pages.dev", "vercel.app", "netlify.app",
        "herokuapp.com", "appspot.com", "web.app", "firebaseapp.com",
        "azurewebsites.net", "cloudfront.net", "amazonaws.com", "s3.amazonaws.com",
        "readthedocs.io", "notion.site", "substack.com", "blogspot.com", "wordpress.com",
    ]

    private static let oauthPathTokens: [String] = [
        "/oauth", "/authorize", "/login", "/signin", "/sign-in", "/sign_in",
    ]

    private static let authPagePathTokens: [String] = [
        "/oauth", "/authorize", "/login", "/signin", "/sign-in", "/sign_in",
        "/sso", "/auth/", "/session/new", "/authenticate", "/2fa", "/mfa", "/verify",
    ]

    private static let idpExactHosts: Set<String> = [
        "accounts.google.com",
        "login.microsoftonline.com",
        "appleid.apple.com",
        "open.weixin.qq.com",
    ]

    struct CookieSnapshotEntry: Equatable {
        let name: String
        let value: String
        let domain: String
        let isHTTPOnly: Bool
        let isSecure: Bool
    }

    // MARK: - User Agent

    /// Returns the Safari applicationNameForUserAgent token derived synchronously
    /// from the installed Safari.app bundle (e.g. "Version/18.3 Safari/605.1.15").
    static func safariApplicationName() -> String {
        if let cached = cachedSafariAppName {
            return cached
        }
        let appName: String
        if let safariVer = readInstalledSafariVersion() {
            appName = "Version/\(safariVer) Safari/605.1.15"
        } else {
            appName = "Safari/605.1.15"
        }
        cachedSafariAppName = appName
        return appName
    }

    /// Returns the real Safari/WebKit user-agent string.
    /// Prefers a live probed WKWebView UA once available; otherwise resolves synchronously
    /// from Safari.app + WebKit.framework metadata (returning "" only if system metadata
    /// cannot be inspected yet, so callers never pin a hardcoded stale provisional UA).
    static func userAgent() -> String {
        if let ua = probedUA, !ua.isEmpty {
            return ua
        }
        startUserAgentProbeIfNeeded()
        if let ua = resolvedSystemUA, !ua.isEmpty {
            return ua
        }
        if let ua = resolveSystemSafariUserAgent() {
            resolvedSystemUA = ua
            return ua
        }
        return ""
    }

    static func recordUserAgent(_ ua: String) {
        let trimmed = ua.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            probedUA = trimmed
        }
    }

    static func captureUserAgent(from webView: WKWebView) {
        guard probedUA == nil else { return }
        webView.evaluateJavaScript("navigator.userAgent") { result, _ in
            guard let ua = result as? String else { return }
            Task { @MainActor in
                Self.recordUserAgent(ua)
            }
        }
    }

    private static func readInstalledSafariVersion() -> String? {
        let candidatePaths = [
            "/Applications/Safari.app",
            "/System/Cryptexes/App/System/Applications/Safari.app",
        ]
        for path in candidatePaths {
            if let ver = Bundle(path: path)?.infoDictionary?["CFBundleShortVersionString"] as? String {
                let trimmed = ver.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmed.isEmpty {
                    return trimmed
                }
            }
        }
        return nil
    }

    private static func resolveSystemSafariUserAgent() -> String? {
        let hasWebKitBundle = (Bundle(identifier: "com.apple.WebKit") ?? Bundle(for: WKWebView.self)).bundleIdentifier != nil
        if let safariVer = readInstalledSafariVersion() {
            return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/\(safariVer) Safari/605.1.15"
        }
        if hasWebKitBundle {
            return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Safari/605.1.15"
        }
        return nil
    }

    private static func startUserAgentProbeIfNeeded() {
        guard !uaProbeStarted, NSApp != nil else { return }
        uaProbeStarted = true
        let cfg = WKWebViewConfiguration()
        cfg.websiteDataStore = .nonPersistent()
        cfg.applicationNameForUserAgent = safariApplicationName()
        let probe = WKWebView(frame: .zero, configuration: cfg)
        uaProbeWebView = probe
        probe.evaluateJavaScript("navigator.userAgent") { result, _ in
            let ua = result as? String
            Task { @MainActor in
                if let ua {
                    Self.recordUserAgent(ua)
                }
                Self.uaProbeWebView = nil
            }
        }
    }

    // MARK: - URL & Auth Classification

    static func parseHTTPURL(_ rawURL: String) throws -> URL {
        let trimmed = rawURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let parsed = URL(string: trimmed),
              let scheme = parsed.scheme?.lowercased(),
              (scheme == "http" || scheme == "https"),
              let host = parsed.host,
              !host.isEmpty else {
            throw WebhostError.invalidURL
        }
        return parsed
    }

    /// Strict check for external tab / target="_blank" popup URLs: only http and https with a host.
    static func isWebHTTPURL(_ url: URL?) -> Bool {
        guard let url,
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = url.host,
              !host.isEmpty else {
            return false
        }
        return true
    }

    /// Allows http/https URLs (with non-empty host), or nil/empty/about:blank for JS
    /// `window.open("")` OAuth flows that navigate immediately via `window.opener`.
    /// Rejects file://, javascript:, data:, blob:, and custom schemes.
    static func isAllowedPopupURL(_ url: URL?) -> Bool {
        guard let url else {
            return true
        }
        let raw = url.absoluteString.trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty {
            return true
        }
        guard let scheme = url.scheme?.lowercased() else {
            return false
        }
        if scheme == "http" || scheme == "https" {
            guard let host = url.host, !host.isEmpty else {
                return false
            }
            return true
        }
        if scheme == "about" {
            return raw.lowercased() == "about:blank"
        }
        return false
    }

    /// Navigation policy for AuthPanel / PopupAuthPanelController webviews.
    /// Unconditionally blocks file:// and restricts main-frame navigations to http/https/about:blank/about:srcdoc.
    static func isAllowedAuthNavigation(_ navigationAction: WKNavigationAction) -> Bool {
        guard let url = navigationAction.request.url,
              let scheme = url.scheme?.lowercased() else {
            return false
        }
        if scheme == "file" {
            return false
        }
        let isMainFrame = navigationAction.targetFrame?.isMainFrame ?? true
        if isMainFrame {
            if scheme == "http" || scheme == "https" {
                guard let host = url.host, !host.isEmpty else { return false }
                return true
            }
            if scheme == "about" {
                let raw = url.absoluteString.lowercased()
                return raw == "about:blank" || raw == "about:srcdoc"
            }
            return false
        }
        return scheme == "http" || scheme == "https" || scheme == "about" || scheme == "blob" || scheme == "data"
    }

    static func normalizeDomain(_ raw: String) -> String {
        var d = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        while d.hasPrefix(".") {
            d.removeFirst()
        }
        while d.hasSuffix(".") {
            d.removeLast()
        }
        return d
    }

    private static func isIPAddress(_ host: String) -> Bool {
        if host.contains(":") {
            return true
        }
        let parts = host.split(separator: ".")
        guard parts.count == 4 else { return false }
        for part in parts {
            guard let val = Int(part), val >= 0 && val <= 255 else {
                return false
            }
        }
        return true
    }

    static func isPublicSuffix(_ host: String) -> Bool {
        let clean = normalizeDomain(host)
        guard !clean.isEmpty else { return false }
        if clean == "localhost" || isIPAddress(clean) {
            return false
        }
        if multiPartPublicSuffixes.contains(clean) {
            return true
        }
        let labels = clean.split(separator: ".")
        return labels.count == 1
    }

    static func registrableDomain(_ host: String) -> String {
        let clean = normalizeDomain(host)
        guard !clean.isEmpty else { return "" }
        if clean == "localhost" || isIPAddress(clean) {
            return clean
        }
        let labels = clean.split(separator: ".").map(String.init)
        if labels.count <= 1 {
            return clean
        }
        if labels.count >= 4 {
            let last3 = labels.suffix(3).joined(separator: ".")
            if multiPartPublicSuffixes.contains(last3) {
                return labels.suffix(4).joined(separator: ".")
            }
        }
        if labels.count == 3 && multiPartPublicSuffixes.contains(clean) {
            return clean
        }
        if labels.count >= 3 {
            let last2 = labels.suffix(2).joined(separator: ".")
            if multiPartPublicSuffixes.contains(last2) {
                return labels.suffix(3).joined(separator: ".")
            }
        }
        if labels.count == 2 && multiPartPublicSuffixes.contains(clean) {
            return clean
        }
        return labels.suffix(2).joined(separator: ".")
    }

    static func domainMatchesScope(_ candidate: String, target: String) -> Bool {
        let cleanCandidate = normalizeDomain(candidate)
        let cleanTarget = normalizeDomain(target)
        guard !cleanCandidate.isEmpty, !cleanTarget.isEmpty else { return false }
        return cleanCandidate == cleanTarget || cleanCandidate.hasSuffix("." + cleanTarget)
    }

    static func isOAuthOrIdPURL(_ url: URL) -> Bool {
        let host = (url.host ?? "").lowercased()
        let path = url.path.lowercased()
        let hostAndPath = host + path

        if idpExactHosts.contains(host) {
            return true
        }
        if host.contains("passport.") {
            return true
        }
        if hostAndPath.contains("github.com/login") || hostAndPath.contains("github.com/sessions") {
            return true
        }
        for token in oauthPathTokens {
            if path.contains(token) {
                return true
            }
        }
        return false
    }

    static func isAuthOrLoginURL(_ url: URL) -> Bool {
        if isOAuthOrIdPURL(url) {
            return true
        }
        let host = (url.host ?? "").lowercased()
        let path = url.path.lowercased()
        if host.hasPrefix("login.") || host.hasPrefix("auth.") || host.hasPrefix("sso.") || host.hasPrefix("accounts.") {
            return true
        }
        for token in authPagePathTokens {
            if path.contains(token) {
                return true
            }
        }
        return false
    }

    static func domainsShareSite(_ hostA: String, _ hostB: String) -> Bool {
        let a = normalizeDomain(hostA)
        let b = normalizeDomain(hostB)
        if a.isEmpty || b.isEmpty {
            return false
        }
        if a == b {
            return true
        }
        if isPublicSuffix(a) || isPublicSuffix(b) {
            return false
        }
        let regA = registrableDomain(a)
        let regB = registrableDomain(b)
        return !regA.isEmpty && regA == regB
    }

    // MARK: - Cookie Bridge

    static func cookiesForURL(rawURL: String) async throws -> [BridgeCookie] {
        let parsed = try parseHTTPURL(rawURL)
        let reqHost = normalizeDomain(parsed.host ?? "")
        let isHTTPS = parsed.scheme?.lowercased() == "https"
        let now = Date()

        let store = WKWebsiteDataStore.default().httpCookieStore
        let allCookies = await store.allCookies()

        var result: [BridgeCookie] = []
        result.reserveCapacity(allCookies.count)

        for cookie in allCookies {
            if let expires = cookie.expiresDate, expires <= now {
                continue
            }
            let isLocalLoopback = (reqHost == "localhost" || reqHost == "127.0.0.1" || reqHost == "::1")
            if cookie.isSecure && !isHTTPS && !isLocalLoopback {
                continue
            }
            let hostOnly = !cookie.domain.hasPrefix(".")
            let cleanDomain = normalizeDomain(cookie.domain)
            if cleanDomain.isEmpty {
                continue
            }
            let matches: Bool
            if hostOnly {
                matches = (reqHost == cleanDomain)
            } else {
                matches = (reqHost == cleanDomain) || reqHost.hasSuffix("." + cleanDomain)
            }
            guard matches else { continue }

            result.append(toBridgeCookie(cookie, hostOnly: hostOnly))
        }
        return result
    }

    static func setCookies(rawURL: String, cookies: [BridgeCookie]) async throws {
        let parsed = try parseHTTPURL(rawURL)
        let reqHost = normalizeDomain(parsed.host ?? "")
        let now = Date()
        let store = WKWebsiteDataStore.default().httpCookieStore

        var cachedExistingCookies: [HTTPCookie]?

        for bc in cookies {
            let name = bc.name.trimmingCharacters(in: .whitespacesAndNewlines)
            if name.isEmpty {
                continue
            }

            let effectiveDomain: String
            let cleanEffectiveDomain: String
            if bc.domain.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                effectiveDomain = reqHost
                cleanEffectiveDomain = reqHost
            } else {
                let rawDomain = bc.domain.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                let cleanDomain = normalizeDomain(rawDomain)
                guard !cleanDomain.isEmpty else { continue }
                guard cleanDomain == "localhost" || cleanDomain.contains(".") else { continue }
                guard !isPublicSuffix(cleanDomain) else { continue }
                guard reqHost == cleanDomain || reqHost.hasSuffix("." + cleanDomain) else { continue }
                cleanEffectiveDomain = cleanDomain
                if bc.hostOnly || cleanDomain == "localhost" {
                    effectiveDomain = cleanDomain
                } else {
                    effectiveDomain = rawDomain.hasPrefix(".") ? rawDomain : "." + cleanDomain
                }
            }

            let path = bc.path.hasPrefix("/") ? bc.path : "/"

            // ExpiresUnix < 0 means explicit cookie deletion;
            // ExpiresUnix == 0 means session cookie (no expiresDate);
            // ExpiresUnix > 0 means dated cookie (delete if already expired <= now).
            let shouldDelete: Bool
            let expiresDate: Date?
            if bc.expiresUnix < 0 {
                shouldDelete = true
                expiresDate = nil
            } else if bc.expiresUnix == 0 {
                shouldDelete = false
                expiresDate = nil
            } else {
                let d = Date(timeIntervalSince1970: TimeInterval(bc.expiresUnix))
                if d <= now {
                    shouldDelete = true
                    expiresDate = d
                } else {
                    shouldDelete = false
                    expiresDate = d
                }
            }

            if shouldDelete {
                let existing: [HTTPCookie]
                if let cached = cachedExistingCookies {
                    existing = cached
                } else {
                    existing = await store.allCookies()
                    cachedExistingCookies = existing
                }

                var deletedAny = false
                for cookie in existing {
                    let existingPath = cookie.path.isEmpty ? "/" : cookie.path
                    if cookie.name == name
                        && existingPath == path
                        && normalizeDomain(cookie.domain) == cleanEffectiveDomain {
                        await store.deleteCookie(cookie)
                        deletedAny = true
                    }
                }
                if !deletedAny {
                    let delProps: [HTTPCookiePropertyKey: Any] = [
                        .name: name,
                        .value: "",
                        .domain: effectiveDomain,
                        .path: path,
                        .expires: Date(timeIntervalSince1970: 0),
                    ]
                    if let fallbackCookie = HTTPCookie(properties: delProps) {
                        await store.deleteCookie(fallbackCookie)
                    }
                }
                if deletedAny {
                    cachedExistingCookies = nil
                }
                continue
            }

            var props: [HTTPCookiePropertyKey: Any] = [
                .name: name,
                .value: bc.value,
                .domain: effectiveDomain,
                .path: path,
            ]
            if let exp = expiresDate {
                props[.expires] = exp
            }
            if bc.secure {
                props[.secure] = "TRUE"
            }
            if bc.httpOnly {
                props[HTTPCookiePropertyKey("HttpOnly")] = "TRUE"
            }
            switch bc.sameSite.lowercased() {
            case "lax":
                props[.sameSitePolicy] = HTTPCookieStringPolicy.sameSiteLax
            case "strict":
                props[.sameSitePolicy] = HTTPCookieStringPolicy.sameSiteStrict
            case "none":
                props[.sameSitePolicy] = HTTPCookieStringPolicy(rawValue: "None")
            default:
                break
            }

            guard let httpCookie = HTTPCookie(properties: props) else { continue }
            await store.setCookie(httpCookie)
            cachedExistingCookies = nil
        }
    }

    static func siteRecords() async throws -> [SiteRecord] {
        let store = WKWebsiteDataStore.default()
        let dataRecords = await store.dataRecords(ofTypes: [WKWebsiteDataTypeCookies])
        let cookies = await store.httpCookieStore.allCookies()
        let now = Date()

        var recordDomains: Set<String> = []
        var counts: [String: Int] = [:]
        var hasSession: [String: Bool] = [:]

        for rec in dataRecords {
            let domain = normalizeDomain(rec.displayName)
            guard !domain.isEmpty else { continue }
            recordDomains.insert(domain)
            counts[domain] = counts[domain] ?? 0
            hasSession[domain] = hasSession[domain] ?? false
        }

        // Sort known record domains longest-first for accurate suffix grouping.
        let sortedRecordDomains = recordDomains.sorted { $0.count > $1.count }

        for cookie in cookies {
            if let exp = cookie.expiresDate, exp <= now {
                continue
            }
            let cleanDomain = normalizeDomain(cookie.domain)
            guard !cleanDomain.isEmpty else { continue }

            let bucketDomain: String
            if let matched = sortedRecordDomains.first(where: {
                domainMatchesScope(cleanDomain, target: $0)
            }) {
                bucketDomain = matched
            } else {
                bucketDomain = cleanDomain
            }

            counts[bucketDomain, default: 0] += 1
            if isSessionCookieName(cookie.name) {
                hasSession[bucketDomain] = true
            } else if hasSession[bucketDomain] == nil {
                hasSession[bucketDomain] = false
            }
        }

        let sortedDomains = counts.keys.sorted()
        return sortedDomains.map { domain in
            SiteRecord(
                domain: domain,
                hasSessionCookie: hasSession[domain] ?? false,
                cookieCount: counts[domain] ?? 0
            )
        }
    }

    static func clearSiteData(domain: String) async throws {
        let target = normalizeDomain(domain)
        guard !target.isEmpty else { return }

        let store = WKWebsiteDataStore.default()
        let allTypes = WKWebsiteDataStore.allWebsiteDataTypes()
        let records = await store.dataRecords(ofTypes: allTypes)
        // Strictly match records equal to target or a subdomain of target; NEVER delete parent-domain records.
        let matching = records.filter { rec in
            domainMatchesScope(rec.displayName, target: target)
        }
        if !matching.isEmpty {
            await store.removeData(ofTypes: allTypes, for: matching)
        }

        let cookies = await store.httpCookieStore.allCookies()
        for cookie in cookies {
            if domainMatchesScope(cookie.domain, target: target) {
                await store.httpCookieStore.deleteCookie(cookie)
            }
        }
    }

    static func clearAllData() async throws {
        // Close and cancel any active standalone Sign-In panel BEFORE removing website data,
        // so an open panel cannot write cookies back after clearing.
        SignInPanelController.cancelAllActivePanels()

        let store = WKWebsiteDataStore.default()
        let allTypes = WKWebsiteDataStore.allWebsiteDataTypes()
        await store.removeData(ofTypes: allTypes, modifiedSince: .distantPast)
        let cookies = await store.httpCookieStore.allCookies()
        for cookie in cookies {
            await store.httpCookieStore.deleteCookie(cookie)
        }
    }

    // MARK: - Helpers

    static func isSessionCookieName(_ name: String) -> Bool {
        let lower = name.lowercased()
        for token in sessionCookieTokens {
            if lower.contains(token) {
                return true
            }
        }
        return false
    }

    static func isNonAuthTrackingCookie(_ name: String) -> Bool {
        let lower = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if lower.isEmpty {
            return true
        }
        if nonAuthCookieExactNames.contains(lower) {
            return true
        }
        for prefix in nonAuthCookiePrefixes {
            if lower.hasPrefix(prefix) {
                return true
            }
        }
        return false
    }

    static func isAuthCookieName(_ name: String) -> Bool {
        let lower = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if isNonAuthTrackingCookie(lower) {
            return false
        }
        if lower.contains("csrf") || lower.contains("xsrf") {
            return false
        }
        for token in authCookieTokens {
            if lower.contains(token) {
                return true
            }
        }
        return false
    }

    static func cookieSnapshot(forSiteHost host: String, cookies: [HTTPCookie]) -> [String: CookieSnapshotEntry] {
        let now = Date()
        var map: [String: CookieSnapshotEntry] = [:]
        for cookie in cookies {
            if let exp = cookie.expiresDate, exp <= now {
                continue
            }
            let cleanDomain = normalizeDomain(cookie.domain)
            guard domainsShareSite(host, cleanDomain) else { continue }
            let key = "\(cleanDomain)|\(cookie.path)|\(cookie.name)"
            map[key] = CookieSnapshotEntry(
                name: cookie.name,
                value: cookie.value,
                domain: cleanDomain,
                isHTTPOnly: cookie.isHTTPOnly,
                isSecure: cookie.isSecure
            )
        }
        return map
    }

    /// Evaluates whether a meaningful authentication cookie was added or rotated on the target site.
    /// Filters out analytics/tracking/bot-challenge cookies (such as _ga, _gid, _fbp, cf_clearance)
    /// and standalone CSRF cookies so visiting a login form does not falsely report login completion.
    static func hasAuthCookieDelta(
        baseline: [String: CookieSnapshotEntry],
        current: [String: CookieSnapshotEntry],
        baselineCaptured: Bool,
        navigatedToTargetNonAuthPage: Bool = false
    ) -> Bool {
        var changedEntries: [CookieSnapshotEntry] = []
        for (key, entry) in current {
            if !baselineCaptured || baseline[key]?.value != entry.value {
                if !isNonAuthTrackingCookie(entry.name) {
                    changedEntries.append(entry)
                }
            }
        }
        if changedEntries.isEmpty {
            return false
        }
        for entry in changedEntries {
            if entry.isHTTPOnly || isAuthCookieName(entry.name) {
                return true
            }
        }
        if navigatedToTargetNonAuthPage {
            for entry in changedEntries {
                let lower = entry.name.lowercased()
                if !lower.contains("csrf") && !lower.contains("xsrf") {
                    return true
                }
            }
        }
        return false
    }

    private static func toBridgeCookie(_ cookie: HTTPCookie, hostOnly: Bool) -> BridgeCookie {
        let sameSite: String
        if let policy = cookie.sameSitePolicy {
            switch policy {
            case .sameSiteLax:
                sameSite = "lax"
            case .sameSiteStrict:
                sameSite = "strict"
            default:
                let raw = policy.rawValue.lowercased()
                if raw == "lax" || raw == "strict" || raw == "none" {
                    sameSite = raw
                } else {
                    sameSite = ""
                }
            }
        } else {
            sameSite = ""
        }

        let expiresUnix: Int64 = cookie.expiresDate.map { Int64($0.timeIntervalSince1970) } ?? 0

        return BridgeCookie(
            name: cookie.name,
            value: cookie.value,
            domain: cookie.domain,
            path: cookie.path.isEmpty ? "/" : cookie.path,
            expiresUnix: expiresUnix,
            secure: cookie.isSecure,
            httpOnly: cookie.isHTTPOnly,
            hostOnly: hostOnly,
            sameSite: sameSite
        )
    }
}
#endif
