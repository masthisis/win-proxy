package nettest

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestHistoryKeepsConcurrentResults(t *testing.T) {
	h := NewHistoryStore(filepath.Join(t.TempDir(), "history.json"))
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { h.Append(SpeedResult{Node: "n", At: time.Now()}) })
	}
	wg.Wait()
	if n := len(h.List(time.Time{})); n != 20 {
		t.Fatalf("%d of 20 results kept", n)
	}
}

// A probe that waits for a running speed test must still obey its context.
func TestSelectorWaitObeysContext(t *testing.T) {
	m := NewManager(nil, nil, nil, nil)
	release, err := m.useSelector(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := m.useSelector(ctx); err == nil {
		t.Fatal("two tests must not hold the selector")
	}
	release()
	if release, err = m.useSelector(context.Background()); err != nil {
		t.Fatal(err)
	}
	release()
}
