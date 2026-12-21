package engine

// runner_guard_test.go: deterministic config-failure guard (user report
// 2026-12-21 — the 4s/8s/16s restart loop against a parse error is pure
// log spam; the config cannot heal between attempts).

import "testing"

func TestParseConfigFatal_Detects(t *testing.T) {
	yes := []string{
		`time="2026-12-21T20:33:50" level=info msg="Start initial configuration in progress"`,
		`time="2026-12-21T20:33:50" level=fatal msg="Parse config error: proxy 1: 'http-opts.headers[User-Agent]' is not a slice"`,
	}
	if !parseConfigFatal(yes) {
		t.Fatal("parse fatal not detected")
	}
	no := []string{
		`level=info msg="Start initial configuration in progress"`,
		`level=warning msg="provider sub-x health check failed"`,
		"[neurorift] core exited unexpectedly (exit status 1); restarting in 4s",
	}
	if parseConfigFatal(no) {
		t.Fatal("false positive on transient failures")
	}
}
