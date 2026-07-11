package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// BranchResolver resolves branch names to backend database endpoints.
type BranchResolver interface {
	ResolveBranch(ctx context.Context, branchName string) (addr string, err error)
	ResumeBranchIfSuspended(ctx context.Context, branchName string) error
	IsBranchReady(ctx context.Context, branchName string) bool
}

// Config controls proxy behavior.
type Config struct {
	ListenAddr     string
	ReadTimeout    time.Duration
	ResumeTimeout  time.Duration
	MaxConnections int
	RoutingMode    string
}

// Proxy routes MySQL client connections to branch backends.
type Proxy struct {
	config   Config
	resolver BranchResolver

	listenerMu sync.RWMutex
	listener   net.Listener
	listenAddr net.Addr
	wg         sync.WaitGroup

	nextConnectionID atomic.Uint32
	activeConns      atomic.Int64
	branchMu         sync.RWMutex
	branchConns      map[string]int64
}

// New creates a new proxy instance.
func New(cfg Config, resolver BranchResolver) *Proxy {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "0.0.0.0:3306"
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 5 * time.Second
	}
	if cfg.ResumeTimeout == 0 {
		cfg.ResumeTimeout = 30 * time.Second
	}
	if cfg.MaxConnections == 0 {
		cfg.MaxConnections = 200
	}
	if cfg.RoutingMode == "" {
		cfg.RoutingMode = "user"
	}

	return &Proxy{
		config:      cfg,
		resolver:    resolver,
		branchConns: make(map[string]int64),
	}
}

// ActiveConnectionsForBranch returns the number of sessions currently routed
// to a branch, including sessions that are resuming or authenticating.
func (p *Proxy) ActiveConnectionsForBranch(branchName string) int64 {
	p.branchMu.RLock()
	defer p.branchMu.RUnlock()
	return p.branchConns[branchName]
}

// Addr returns the bound listener address once ListenAndServe has started.
func (p *Proxy) Addr() net.Addr {
	p.listenerMu.RLock()
	defer p.listenerMu.RUnlock()
	return p.listenAddr
}

// ActiveConnections returns the current count of open proxied connections.
func (p *Proxy) ActiveConnections() int64 {
	return p.activeConns.Load()
}

// ListenAndServe accepts connections until the context is cancelled.
func (p *Proxy) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", p.config.ListenAddr)
	if err != nil {
		return err
	}
	p.listenerMu.Lock()
	p.listener = ln
	p.listenAddr = ln.Addr()
	p.listenerMu.Unlock()

	shutdownDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
			p.wg.Wait()
		case <-shutdownDone:
		}
		close(shutdownDone)
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				<-shutdownDone
				return nil
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Temporary() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return err
		}

		if p.config.MaxConnections > 0 && p.activeConns.Load() >= int64(p.config.MaxConnections) {
			_, _ = conn.Write(errPacket(0, mysqlErrTooManyUsers, "too many proxy connections"))
			_ = conn.Close()
			continue
		}

		p.activeConns.Add(1)
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			defer p.activeConns.Add(-1)
			defer conn.Close()

			if err := p.handleConnection(ctx, conn); err != nil {
				// Best effort error response; if the client has already disconnected
				// or received a protocol response, writes may fail and can be ignored.
			}
		}()
	}
}

func (p *Proxy) handleConnection(ctx context.Context, clientConn net.Conn) error {
	greeting := buildGreetingPacket(p.nextConnectionID.Add(1))
	if _, err := clientConn.Write(greeting); err != nil {
		return err
	}

	if err := clientConn.SetReadDeadline(time.Now().Add(p.config.ReadTimeout)); err != nil {
		return err
	}
	clientPacket, err := readPacket(clientConn)
	if err != nil {
		return err
	}
	_ = clientConn.SetReadDeadline(time.Time{})

	_, branchName, rewrittenPacket, err := parseHandshakeResponse(clientPacket, p.config.RoutingMode)
	if err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrAccessDenied, err.Error()))
		return err
	}
	p.branchMu.Lock()
	p.branchConns[branchName]++
	p.branchMu.Unlock()
	defer func() {
		p.branchMu.Lock()
		p.branchConns[branchName]--
		if p.branchConns[branchName] <= 0 {
			delete(p.branchConns, branchName)
		}
		p.branchMu.Unlock()
	}()

	backendAddr, err := p.resolver.ResolveBranch(ctx, branchName)
	if err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownBranch, fmt.Sprintf("branch %q not found", branchName)))
		return err
	}

	if err := p.resolver.ResumeBranchIfSuspended(ctx, branchName); err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownError, err.Error()))
		return err
	}
	if err := p.waitForReady(ctx, branchName); err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrServerShutdown, err.Error()))
		return err
	}

	backendConn, err := net.DialTimeout("tcp", backendAddr, p.config.ReadTimeout)
	if err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownError, fmt.Sprintf("connect backend: %v", err)))
		return err
	}
	defer backendConn.Close()

	if err := backendConn.SetReadDeadline(time.Now().Add(p.config.ReadTimeout)); err != nil {
		return err
	}
	if _, err := readPacket(backendConn); err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownError, fmt.Sprintf("read backend greeting: %v", err)))
		return err
	}
	_ = backendConn.SetReadDeadline(time.Time{})

	if _, err := backendConn.Write(rewrittenPacket); err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownError, fmt.Sprintf("forward handshake: %v", err)))
		return err
	}

	if err := backendConn.SetReadDeadline(time.Now().Add(p.config.ReadTimeout)); err != nil {
		return err
	}
	authResponse, err := readPacket(backendConn)
	if err != nil {
		_, _ = clientConn.Write(errPacket(clientPacket[3]+1, mysqlErrUnknownError, fmt.Sprintf("read backend auth response: %v", err)))
		return err
	}
	_ = backendConn.SetReadDeadline(time.Time{})

	if _, err := clientConn.Write(authResponse); err != nil {
		return err
	}

	copyErrCh := make(chan error, 2)
	go proxyCopy(copyErrCh, backendConn, clientConn)
	go proxyCopy(copyErrCh, clientConn, backendConn)

	err = <-copyErrCh
	if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return nil
	}
	var netErr net.Error
	if errors.As(err, &netErr) && !netErr.Timeout() {
		return nil
	}
	return err
}

func (p *Proxy) waitForReady(ctx context.Context, branchName string) error {
	deadline := time.Now().Add(p.config.ResumeTimeout)
	backoff := 25 * time.Millisecond

	for {
		if p.resolver.IsBranchReady(ctx, branchName) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("branch %q resume timed out", branchName)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
}

func proxyCopy(errCh chan<- error, dst io.WriteCloser, src io.Reader) {
	_, err := io.Copy(dst, src)
	_ = dst.Close()
	if err != nil {
		errCh <- err
		return
	}
	errCh <- io.EOF
}
