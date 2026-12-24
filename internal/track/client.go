package track

import "sync"

// client is the queue of one stream. Putting something in never blocks, so a
// client who reads slowly can't hold up anybody else.
//
// It is small by nature: an order has only a few statuses, all of which are kept,
// and of locations and ETAs only the newest waits.
type client struct {
	mu            sync.Mutex
	steps         [][]byte // snapshot, status and rider_assigned
	location, eta []byte
	finished      bool
	ready         chan struct{} // there is something to take
}

func newClient() *client { return &client{ready: make(chan struct{}, 1)} }

func (c *client) push(kind string, event []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return
	}
	switch kind {
	case eventLocation:
		c.location = event
	case eventETA:
		c.eta = event
	default:
		c.steps = append(c.steps, event)
		// What waits here has the status from before. The new event has everything.
		c.location, c.eta = nil, nil
	}
	c.wake()
}

// finish ends the stream once everything before it is sent.
func (c *client) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finished = true
	c.wake()
}

func (c *client) wake() {
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

// take empties the queue, oldest first. finished means that nothing comes after.
func (c *client) take() (events [][]byte, finished bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	events = c.steps
	if c.location != nil {
		events = append(events, c.location)
	}
	if c.eta != nil {
		events = append(events, c.eta)
	}
	c.steps, c.location, c.eta = nil, nil, nil
	return events, c.finished
}
