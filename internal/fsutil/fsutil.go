// Package fsutil provides crash-safe file replacement that tolerates Windows
// sharing violations.
//
// The app and the mihomo core read/write the same files (runtime config,
// provider YAMLs): a reader that holds the target open without
// FILE_SHARE_DELETE makes os.Rename fail with a sharing violation — which
// used to abort subscription updates while the engine was running (user
// report 2026-11: "could not update the subscription while the app is
// running"). WriteFileAtomic retries the rename briefly, then falls back to
// an in-place truncate-write: a rare torn read beats a failed update.
package fsutil

import (
	"os"
	"path/filepath"
	"time"
)

// renameFunc is swapped out by tests to simulate a persistently failing
// rename (drives the in-place fallback path on every platform).
var renameFunc = os.Rename

// WriteFileAtomic writes data to path in a way that survives crashes
// (write to a sibling temp file, then rename over the target) and Windows
// file-sharing conflicts (brief rename retries, then an in-place write).
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	err := renameFunc(tmp, path)
	if err == nil {
		return nil
	}

	// Sharing violation (Windows) or a transient EBUSY: the holder is
	// normally a short-lived reader (mihomo re-reading a provider), so
	// retry the rename for a while before degrading.
	lastErr := err
	for i := 0; i < 5; i++ {
		time.Sleep(150 * time.Millisecond)
		err := renameFunc(tmp, path)
		if err == nil {
			return nil
		}
		lastErr = err
	}

	// Fallback: write in place. A reader may observe a torn file once, but
	// the update lands and the next read succeeds.
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm); err == nil {
		_, werr := f.Write(data)
		cerr := f.Close()
		_ = os.Remove(tmp)
		if werr != nil {
			return werr
		}
		return cerr
	}
	_ = os.Remove(tmp)
	return lastErr
}
