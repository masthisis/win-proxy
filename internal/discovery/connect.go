package discovery

// connect.go — turn an accepted suggestion into a saved, working node.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/neurorift/neurorift/internal/engine"
	"github.com/neurorift/neurorift/internal/nettest"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/profile"
)

// Connector saves discovered proxies and switches to them.
type Connector struct {
	Discovery *Manager
	Profiles  *profile.Manager
	Engine    *engine.Manager
	NetTest   *nettest.Manager
}

// AddResult describes an accepted suggestion.
type AddResult struct {
	Node      string `json:"node"`
	Connected bool   `json:"connected"`
	LatencyMS int    `json:"latencyMs"`
}

// Add verifies and saves a discovered proxy. With connect it also makes it
// the current connection and proves that traffic passes.
func (c *Connector) Add(ctx context.Context, id, user, pass string, connect bool) (*AddResult, error) {
	link, err := c.Discovery.Link(ctx, id, user, pass)
	if err != nil {
		return nil, err
	}
	p, node, err := c.Profiles.UpsertLAN(ctx, link)
	if err != nil {
		return nil, fmt.Errorf("save proxy: %w", err)
	}
	defer c.Discovery.emit(ctx)
	res := &AddResult{Node: node}
	if !connect {
		return res, nil
	}
	if c.Profiles.ActiveID() != p.ID {
		if err := c.Profiles.SetActive(ctx, p.ID); err != nil {
			return res, fmt.Errorf("activate profile: %w", err)
		}
	}
	if err := c.ensureRunning(ctx); err != nil {
		return res, fmt.Errorf("start engine: %w", err)
	}
	if err := c.selectNode(ctx, node); err != nil {
		return res, fmt.Errorf("select %s: %w", node, err)
	}
	s, err := c.NetTest.TestNodeLatency(ctx, node)
	if err != nil {
		return res, fmt.Errorf("%s was added, but no traffic passes through it: %w", node, err)
	}
	res.Connected, res.LatencyMS = true, s.Delay
	return res, nil
}

// ensureRunning starts the engine, or waits when a start is in progress.
func (c *Connector) ensureRunning(ctx context.Context) error {
	for {
		switch st := c.Engine.Status(); st.State {
		case nr.CoreRunning:
			return nil
		case nr.CoreStarting, nr.CoreUpdating:
			if !sleep(ctx, 300*time.Millisecond) {
				return ctx.Err()
			}
		default:
			return c.Engine.Start(ctx)
		}
	}
}

// selectNode picks the node explicitly. Activating its profile is not
// enough: DIRECT is the group's first entry, and the core remembers earlier
// selections. Providers load asynchronously (pitfall P7), hence the retry.
func (c *Connector) selectNode(ctx context.Context, node string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := errors.New("engine is not running")
	for {
		if api := c.Engine.API(); api != nil {
			if err = api.SelectProxy(ctx, nr.GroupNodeSelect, node); err == nil {
				return nil
			}
		}
		if !sleep(ctx, 300*time.Millisecond) {
			return err
		}
	}
}

// Usage implements Manager.Usage. A saved endpoint counts as in use only
// while it is the selected node; the "LAN proxies" profile being active is
// not enough, it may hold several.
func (c *Connector) Usage(ctx context.Context, ip string, port int) (saved, inUse bool) {
	var lanNode string
	if lan, ok := c.Profiles.LANProfile(); ok {
		lanNode = c.Profiles.EndpointNode(lan.ID, ip, port)
	}
	saved = lanNode != ""
	active, ok := c.Profiles.Active()
	if !ok {
		return saved, false
	}
	if active.Source != profile.SourceLAN {
		return saved, c.Profiles.EndpointNode(active.ID, ip, port) != ""
	}
	api := c.Engine.API()
	if !saved || api == nil || c.Engine.Status().State != nr.CoreRunning {
		return saved, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	proxies, err := api.Proxies(ctx)
	if err != nil {
		return saved, false
	}
	return saved, slices.Contains([]string{lanNode, nr.GroupAutoSelect}, proxies[nr.GroupNodeSelect].Now)
}
