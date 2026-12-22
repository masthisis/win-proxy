package platform

import "testing"

// The bundled core is installed as mihomo-compatible.exe; missing it left
// orphaned cores holding our ports.
func TestIsCoreExeName(t *testing.T) {
	for name, want := range map[string]bool{
		"mihomo.exe": true, "Mihomo-Compatible.exe": true,
		"neurorift.exe": false, "mihomo-party.exe": false,
	} {
		if got := isCoreExeName(name); got != want {
			t.Errorf("isCoreExeName(%q) = %v, want %v", name, got, want)
		}
	}
}
