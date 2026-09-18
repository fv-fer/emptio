package service

import (
	"context"
	"sync"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
)

// deferCap bounds the in-memory deferral queue. Past it, a request is sent
// immediately: a queue that grows without limit is an outage waiting for a
// quiet-hours window, and being early is a smaller failure than being lost.
const deferCap = 512

// deferral holds requests whose not_before is in the future.
//
// The honest trade-off, in writing: this queue is in MEMORY, so a restart
// loses whatever was waiting. The delivery-log row stays `queued` and startup
// marks it `failed` ("interrupted"), which is true — no letter went out. The
// alternative (persisting the request) would mean storing a verification link
// in a database for as long as the deferral lasts, which is a worse trade for
// the one letter that matters. Nothing in the platform sets not_before today:
// the search-alert sweep does its own quiet-hours arithmetic and publishes when
// it is allowed to.
type deferral struct {
	mu      sync.Mutex
	items   map[string]deferred
	stopped bool
	tick    time.Duration
}

type deferred struct {
	entry model.LogEntry
	req   model.Request
	due   time.Time
}

func newDeferral(tick time.Duration) *deferral {
	if tick <= 0 {
		tick = 20 * time.Second
	}
	return &deferral{items: map[string]deferred{}, tick: tick}
}

// add queues a request. It reports false when it could not be queued (full, or
// shutting down), which the caller treats as "send it now".
func (d *deferral) add(id string, req model.Request, due time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped || len(d.items) >= deferCap {
		return false
	}
	d.items[id] = deferred{
		entry: model.LogEntry{
			ID: id, RequestID: id, UserID: req.UserID, Channel: req.Channel,
			Kind: req.Kind(), Template: req.Template, To: req.To,
			DedupeKey: req.EffectiveDedupeKey(), Status: model.StatusQueued,
			CreatedAt: req.CreatedAt,
		},
		req: req,
		due: due,
	}
	return true
}

// run fires due requests until ctx is cancelled, then stops accepting new ones.
func (d *deferral) run(ctx context.Context, send func(context.Context, model.LogEntry, model.Request)) {
	ticker := time.NewTicker(d.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			d.stop()
			return
		case <-ticker.C:
			for _, item := range d.due(time.Now().UTC()) {
				send(ctx, item.entry, item.req)
			}
		}
	}
}

// due removes and returns everything whose time has come.
func (d *deferral) due(now time.Time) []deferred {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []deferred
	for id, item := range d.items {
		if !item.due.After(now) {
			out = append(out, item)
			delete(d.items, id)
		}
	}
	return out
}

// stop refuses further deferrals.
func (d *deferral) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
}

// size is the queue's current depth (used by tests and the health log).
func (d *deferral) size() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.items)
}
