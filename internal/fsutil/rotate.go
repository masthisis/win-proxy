package fsutil

import (
	"os"
	"sync"
)

// RotatingFile is an append-only log file with a size limit. When a write
// would exceed it, the file moves to "<path>.1" (replacing the previous one)
// and a new one starts, so the logs never use more than twice the limit.
type RotatingFile struct {
	path string
	max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// OpenRotating opens or creates the log at path.
func OpenRotating(path string, maxBytes int64) (*RotatingFile, error) {
	r := &RotatingFile{path: path, max: maxBytes}
	if err := r.open(0); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *RotatingFile) open(flag int) error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|flag, 0o644)
	if err != nil {
		return err
	}
	r.f, r.size = f, 0
	if st, err := f.Stat(); err == nil {
		r.size = st.Size()
	}
	return nil
}

// Write appends p, rotating first when needed.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.max {
		_ = r.f.Close() // Windows cannot rename an open file
		r.f = nil
		flag := 0
		if os.Rename(r.path, r.path+".1") != nil {
			flag = os.O_TRUNC // somebody holds it open: start over in place
		}
		if err := r.open(flag); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// Close closes the file. Later writes fail.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
