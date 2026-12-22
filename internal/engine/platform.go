package engine

import (
	"sync"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
)

// gate blocks writers once closed, so that abandoned code stops.
type gate struct {
	mu     sync.Mutex
	closed bool
}

func (g *gate) wrap(write func([]byte) (int, error)) func([]byte) (int, error) {
	return func(p []byte) (int, error) {
		g.mu.Lock()
		if g.closed {
			g.mu.Unlock()
			select {}
		}
		defer g.mu.Unlock()
		return write(p)
	}
}

func (g *gate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
}

func runPlatform(platform pal.Platform, g *gate) (pal.Platform, func()) {
	signals := make(chan pal.Signal)
	platform.IO.Stdout = g.wrap(platform.IO.Stdout)
	platform.IO.Stderr = g.wrap(platform.IO.Stderr)
	platform.Signals = pal.SignalSource{Signals: signals}
	return platform, func() { close(signals) }
}
