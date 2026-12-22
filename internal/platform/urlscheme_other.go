//go:build !windows

// urlscheme_other.go — URL-scheme registration is Windows-first (#172).
// The Linux/macOS equivalents (desktop .desktop/MIME apps, LaunchServices
// CFBundleURLTypes) are wired per-platform when those shells are built;
// the rest of the feature (arg parsing, forwarding, import) is portable.
package platform

import "fmt"

// RegisterURLScheme is a no-op outside Windows.
func RegisterURLScheme(scheme string) error { return nil }

// UnregisterURLScheme is a no-op outside Windows.
func UnregisterURLScheme(scheme string) error { return fmt.Errorf("not supported on this platform") }
