package litebrowser

import (
	"bytes"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	loginPathRe        = regexp.MustCompile(`(?i)/(?:login|signin|sign-in|log-in|auth|sso|passport|account/login|session/new)(?:$|/|\.(?:html?|php|aspx?|jsp))`)
	passwordInputRe    = regexp.MustCompile(`(?i)type\s*=\s*["']?password["']?`)
	notFreeSchemaRe    = regexp.MustCompile(`(?i)"isaccessibleforfree"\s*:\s*false`)
	loginPromptCueRe   = regexp.MustCompile(`(?i)(?:\bsign[\s-]?in\b|\blog[\s-]?in\b|\blogin\b|登录|登入)`)
)

const maxBotInterstitialRunes = 400

// DetectAuthState inspects an HTTP response to distinguish anti-bot / CAPTCHA challenges
// from normal authentication or paywall gates.
//
// Bot challenges are always checked first and return (authRequired=false, botChallenge=true)
// so callers never attempt to bypass them and instead let the user open the page directly.
func DetectAuthState(statusCode int, headers http.Header, finalURL *url.URL, rawHTML []byte, extractedMarkdown string) (authRequired bool, authDomain string, botChallenge bool) {
	domain := ""
	if finalURL != nil {
		domain = strings.ToLower(finalURL.Hostname())
	}

	lowerHTML := bytes.ToLower(rawHTML)
	mdRunes := utf8.RuneCountInString(strings.TrimSpace(extractedMarkdown))

	// 1. Bot / CAPTCHA challenge detection FIRST (never bypass).
	if isBotChallenge(statusCode, headers, finalURL, lowerHTML, mdRunes) {
		return false, domain, true
	}

	// 2. Scored auth-wall detection (threshold >= 3).
	score := 0

	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		score += 3
	}

	if isLoginOrIdPURL(finalURL) {
		score += 3
	}

	if mdRunes < 800 && hasPasswordForm(lowerHTML) {
		score += 2
		if loginPromptCueRe.Match(lowerHTML) {
			score += 1
		}
	}

	if mdRunes < 900 && hasPaywallMarker(lowerHTML) {
		score += 2
	}

	if score >= 3 {
		return true, domain, false
	}
	return false, "", false
}

func isBotChallenge(statusCode int, headers http.Header, finalURL *url.URL, lowerHTML []byte, mdRunes int) bool {
	if headers != nil {
		if strings.Contains(strings.ToLower(headers.Get("Cf-Mitigated")), "challenge") {
			return true
		}
	}
	if finalURL != nil {
		if strings.Contains(strings.ToLower(finalURL.String()), "/cdn-cgi/challenge-platform") {
			return true
		}
	}
	if len(lowerHTML) == 0 {
		return false
	}

	isChallengeStatus := statusCode == http.StatusForbidden ||
		statusCode == http.StatusTooManyRequests ||
		statusCode == http.StatusServiceUnavailable

	if isChallengeStatus {
		return hasChallengeStatusMarker(lowerHTML)
	}

	// On 200 OK (or other non-challenge statuses), never flag normal full-length articles
	// that merely embed a Turnstile/CAPTCHA widget in a comment or contact form.
	// Require a short/interstitial page structure plus explicit challenge cues.
	if mdRunes >= maxBotInterstitialRunes {
		return false
	}
	if bytes.Contains(lowerHTML, []byte("/cdn-cgi/challenge-platform")) {
		return true
	}
	if hasInterstitialChallengeCue(lowerHTML) && hasChallengeVendorMarker(lowerHTML) {
		return true
	}
	return false
}

func hasChallengeStatusMarker(lowerHTML []byte) bool {
	for _, marker := range [][]byte{
		[]byte("/cdn-cgi/challenge-platform"),
		[]byte("cf-turnstile"),
		[]byte("challenges.cloudflare.com/turnstile"),
		[]byte("cf-browser-verification"),
		[]byte("_cf_chl_opt"),
		[]byte("cf_chl_"),
		[]byte("cdn-cgi/challenge"),
		[]byte("just a moment"),
		[]byte("checking your browser"),
		[]byte("verify you are human"),
		[]byte("attention required! | cloudflare"),
		[]byte("ddos-guard"),
		[]byte("px-captcha"),
		[]byte("g-recaptcha"),
		[]byte("h-captcha"),
		[]byte("hcaptcha"),
	} {
		if bytes.Contains(lowerHTML, marker) {
			return true
		}
	}
	return false
}

func hasInterstitialChallengeCue(lowerHTML []byte) bool {
	for _, cue := range [][]byte{
		[]byte("just a moment"),
		[]byte("checking your browser"),
		[]byte("verify you are human"),
		[]byte("attention required"),
	} {
		if bytes.Contains(lowerHTML, cue) {
			return true
		}
	}
	return false
}

func hasChallengeVendorMarker(lowerHTML []byte) bool {
	for _, marker := range [][]byte{
		[]byte("_cf_chl_opt"),
		[]byte("cf_chl_"),
		[]byte("cloudflare"),
		[]byte("challenge-platform"),
		[]byte("cf-browser-verification"),
		[]byte("challenges.cloudflare.com"),
		[]byte("cdn-cgi/challenge"),
		[]byte("cf-turnstile"),
		[]byte("turnstile"),
		[]byte("captcha"),
		[]byte("ddos-guard"),
		[]byte("px-captcha"),
	} {
		if bytes.Contains(lowerHTML, marker) {
			return true
		}
	}
	return false
}

func isLoginOrIdPURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)

	switch host {
	case "accounts.google.com",
		"login.microsoftonline.com",
		"login.live.com",
		"appleid.apple.com",
		"idmsa.apple.com",
		"auth0.com":
		return true
	}
	if strings.HasPrefix(host, "passport.") || strings.HasSuffix(host, ".auth0.com") {
		return true
	}
	if host == "github.com" && (path == "/login" || strings.HasPrefix(path, "/login/") || path == "/session") {
		return true
	}
	return loginPathRe.MatchString(u.Path)
}

func hasPasswordForm(lowerHTML []byte) bool {
	if len(lowerHTML) == 0 {
		return false
	}
	return bytes.Contains(lowerHTML, []byte("<form")) && passwordInputRe.Match(lowerHTML)
}

func hasPaywallMarker(lowerHTML []byte) bool {
	if len(lowerHTML) == 0 {
		return false
	}
	if notFreeSchemaRe.Match(lowerHTML) {
		return true
	}
	return bytes.Contains(lowerHTML, []byte("paywall")) ||
		bytes.Contains(lowerHTML, []byte("regwall")) ||
		bytes.Contains(lowerHTML, []byte("metered"))
}
