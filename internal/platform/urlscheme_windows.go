//go:build windows

// urlscheme_windows.go — one-click subscription import (#172): registers
// the neurorift:// scheme handler (and opt-in clash://) under HKCU
// Software\Classes — no elevation required, per-user, removed on uninstall
// by NSIS if desired. Handler form: "C:\...\neurorift.exe" "%1" so Windows
// launches (or wakes, via single-instance forwarding) the app with the
// full scheme URL as argv[1].
package platform

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// RegisterURLScheme registers scheme:// pointing at this executable under
// HKCU. Idempotent: re-running overwrites the command (self-healing after
// a portable move).
func RegisterURLScheme(scheme string) error {
	scheme = strings.TrimSpace(strings.ToLower(scheme))
	if scheme == "" || !schemeNameRe.MatchString(scheme) {
		return fmt.Errorf("invalid scheme name %q", scheme)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	base := `Software\Classes\` + scheme
	k, _, err := registry.CreateKey(registry.CURRENT_USER, base, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create scheme key: %w", err)
	}
	defer k.Close()
	if err := k.SetStringValue("URL Protocol", ""); err != nil {
		return fmt.Errorf("set URL Protocol: %w", err)
	}
	ck, _, err := registry.CreateKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create command key: %w", err)
	}
	defer ck.Close()
	cmd := `"` + exe + `" "%1"`
	if err := ck.SetStringValue("", cmd); err != nil {
		return fmt.Errorf("set command: %w", err)
	}
	return nil
}

// UnregisterURLScheme removes the scheme registration (opt-out path for
// clash://; the deep subtree must be deleted bottom-up).
func UnregisterURLScheme(scheme string) error {
	scheme = strings.TrimSpace(strings.ToLower(scheme))
	if scheme == "" || !schemeNameRe.MatchString(scheme) {
		return fmt.Errorf("invalid scheme name %q", scheme)
	}
	base := `Software\Classes\` + scheme
	for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, ""} {
		if err := registry.DeleteKey(registry.CURRENT_USER, base+sub); err != nil {
			return fmt.Errorf("delete %s%s: %w", scheme, sub, err)
		}
	}
	return nil
}

// schemeNameRe: URL-scheme name grammar (letters/digits/plus/dash/dot).
var schemeNameRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,31}$`)
