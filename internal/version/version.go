// Package version holds the release identity, set at build time with -ldflags.
package version

// Version is the release number, for example "0.1.0".
var Version = "1.0.3"

// Build identifies the exact build (a short commit hash or CI run), shown in About.
var Build = "dev"

// Copyright is the line at the foot of About.
const Copyright = "© 2026 Fahed Alhammadi"

// Tagline is the one line under the name on About and on the sign-in page.
const Tagline = "Serve. Route. Protect."

// Links shown on the About screen. They point to the public project pages.
const (
	Website  = "https://fahed-alhammadi.github.io/Wabby/"
	Help     = "https://github.com/fahed-alhammadi/wabby#readme"
	Feedback = "https://github.com/fahed-alhammadi/wabby/issues"
	Privacy  = "https://fahed-alhammadi.github.io/Wabby/privacy.html"
	Source   = "https://github.com/fahed-alhammadi/wabby"
)
