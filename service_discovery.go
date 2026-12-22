package main

// service_discovery.go — proxies found on the local network (#181).

import (
	"context"

	"github.com/neurorift/neurorift/internal/discovery"
)

// DiscoveryService exposes LAN proxy discovery.
type DiscoveryService struct{ c *Container }

// context is the app context, so shutdown cancels long scans.
func (s *DiscoveryService) context() context.Context {
	if s.c.ctx != nil {
		return s.c.ctx
	}
	return context.Background()
}

// List returns the proxies found so far.
func (s *DiscoveryService) List() discovery.State { return s.c.Discovery.List(s.context()) }

// ScanNow scans all connected networks and returns the result. It can take
// over a minute; discovery:changed reports results as they come in.
func (s *DiscoveryService) ScanNow() (discovery.State, error) {
	return s.c.Discovery.ScanNow(s.context())
}

// Add checks and saves a found proxy ("ip:port"). username and password are
// only used when the proxy asks for them. With connect it also becomes the
// current connection.
func (s *DiscoveryService) Add(id, username, password string, connect bool) (*discovery.AddResult, error) {
	return s.c.LANConnect.Add(s.context(), id, username, password, connect)
}

// Dismiss hides a suggestion on this network until the app restarts.
func (s *DiscoveryService) Dismiss(id string) { s.c.Discovery.Dismiss(s.context(), id) }
