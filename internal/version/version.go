// Package version holds the release identity, set at build time with -ldflags.
package version

// Version is the release number, for example "0.1.0".
var Version = "0.1.0"

// Build identifies the exact build (a short commit hash or CI run), shown in About.
var Build = "dev"

// Copyright is the line shown in About and in the footer of the website.
const Copyright = "© 2026 Fahed Alhammadi. All rights reserved."
