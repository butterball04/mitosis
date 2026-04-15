package branch

import (
	"fmt"
	"net"
	"sync"
)

// PortChecker tests whether a port is available (not in TIME_WAIT or otherwise bound).
// The default implementation attempts a TCP bind. Override in tests.
type PortChecker func(port int) bool

// defaultPortChecker tries to bind to the port to see if it's available.
func defaultPortChecker(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

type PortPool struct {
	start    int
	end      int
	used     map[int]bool
	mu       sync.Mutex
	checker  PortChecker
}

func NewPortPool(start, end int) *PortPool {
	return &PortPool{
		start:   start,
		end:     end,
		used:    make(map[int]bool),
		checker: defaultPortChecker,
	}
}

// NewPortPoolWithChecker creates a PortPool with a custom port availability checker (for testing).
func NewPortPoolWithChecker(start, end int, checker PortChecker) *PortPool {
	return &PortPool{
		start:   start,
		end:     end,
		used:    make(map[int]bool),
		checker: checker,
	}
}

func (p *PortPool) Allocate() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for port := p.start; port <= p.end; port++ {
		if !p.used[port] {
			if p.checker != nil && !p.checker(port) {
				// Port is in TIME_WAIT or otherwise unavailable; skip it.
				continue
			}
			p.used[port] = true
			return port, nil
		}
	}

	usedCount := len(p.used)
	totalRange := p.end - p.start + 1
	return 0, fmt.Errorf(
		"no available ports: %d/%d ports in use in range %d-%d",
		usedCount, totalRange, p.start, p.end,
	)
}

func (p *PortPool) Release(port int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.used, port)
}

func (p *PortPool) MarkUsed(port int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.used[port] = true
}
