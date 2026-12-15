// Package version holds the cognos build version. Overridden at release
// build time via -ldflags "-X cognos/internal/version.Version=2.0.0".
package version

// Version is the running build's version string.
var Version = "4.2.0"
