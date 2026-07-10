package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeResolver struct {
	mu          sync.Mutex
	addrs       map[string]string
	suspended   map[string]bool
	ready       map[string]bool
	resumeCalls []string
	onResume    func(string)
}

func newFakeResolver() *fakeResolver {
	return &fakeResolver{
		addrs:     map[string]string{},
		suspended: map[string]bool{},
		ready:     map[string]bool{},
	}
}

func (r *fakeResolver) ResolveBranch(_ context.Context, name string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	addr, ok := r.addrs[name]
	if !ok {
		return "", fmt.Errorf("branch %q not found", name)
	}
	return addr, nil
}

func (r *fakeResolver) ResumeBranchIfSuspended(_ context.Context, name string) error {
	r.mu.Lock()
	r.resumeCalls = append(r.resumeCalls, name)
	suspended := r.suspended[name]
	if suspended {
		r.suspended[name] = false
	}
	onResume := r.onResume
	r.mu.Unlock()

	if suspended && onResume != nil {
		onResume(name)
	}
	return nil
}

func (r *fakeResolver) IsBranchReady(_ context.Context, name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ready[name]
}

func (r *fakeResolver) setBranch(name, addr string, ready bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addrs[name] = addr
	r.ready[name] = ready
}

func (r *fakeResolver) setReady(name string, ready bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ready[name] = ready
}

func (r *fakeResolver) setSuspended(name string, suspended bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.suspended[name] = suspended
}

func (r *fakeResolver) resumeCount(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, call := range r.resumeCalls {
		if call == name {
			count++
		}
	}
	return count
}

type backendServer struct {
	t                 *testing.T
	listener          net.Listener
	usernames         chan string
	accepted          chan struct{}
	holdConnections   bool
	authResponseDelay time.Duration
}

func startBackendServer(t *testing.T) *backendServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
	}

	s := &backendServer{
		t:         t,
		listener:  ln,
		usernames: make(chan string, 10),
		accepted:  make(chan struct{}, 10),
	}

	go s.serve()
	return s
}

func (s *backendServer) Addr() string {
	return s.listener.Addr().String()
}

func (s *backendServer) Close() {
	_ = s.listener.Close()
}

func (s *backendServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *backendServer) handle(conn net.Conn) {
	defer conn.Close()

	if _, err := conn.Write(buildGreetingPacket(7)); err != nil {
		return
	}

	packet, err := readPacket(conn)
	if err != nil {
		return
	}
	username, _, _, err := usernameFromHandshakePacket(packet)
	if err != nil {
		s.t.Errorf("parse backend handshake: %v", err)
		return
	}
	s.usernames <- username

	if s.authResponseDelay > 0 {
		time.Sleep(s.authResponseDelay)
	}
	if _, err := conn.Write(okPacket(packet[3] + 1)); err != nil {
		return
	}
	s.accepted <- struct{}{}

	if s.holdConnections {
		select {}
	}

	_, _ = io.Copy(conn, conn)
}

func okPacket(seq byte) []byte {
	payload := []byte{0x00, 0x00, 0x00, 0x02, 0x00, 0x00, 0x00}
	return makePacket(seq, payload)
}

func handshakeAsClient(t *testing.T, addr, username string) (net.Conn, []byte) {
	t.Helper()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}

	greeting, err := readPacket(conn)
	if err != nil {
		t.Fatalf("read greeting: %v", err)
	}
	if len(greeting) == 0 || greeting[4] != 0x0a {
		t.Fatalf("unexpected greeting packet: %v", greeting)
	}

	if _, err := conn.Write(buildHandshakeResponsePacket(username)); err != nil {
		t.Fatalf("write handshake response: %v", err)
	}

	response, err := readPacket(conn)
	if err != nil {
		t.Fatalf("read auth response: %v", err)
	}
	return conn, response
}

func buildHandshakeResponsePacket(username string) []byte {
	const (
		clientLongPassword   = 0x00000001
		clientProtocol41     = 0x00000200
		clientSecureConn     = 0x00008000
		clientPluginAuth     = 0x00080000
		clientConnectWithDB  = 0x00000008
		defaultCapabilitySet = clientLongPassword | clientProtocol41 | clientSecureConn | clientPluginAuth | clientConnectWithDB
	)
	capabilities := uint32(defaultCapabilitySet)

	payload := make([]byte, 0, 64)
	payload = append(payload,
		byte(capabilities),
		byte(capabilities>>8),
		byte(capabilities>>16),
		byte(capabilities>>24),
	)
	payload = append(payload, 0x00, 0x00, 0x10, 0x00) // max packet size
	payload = append(payload, 0x21)                   // utf8_general_ci
	payload = append(payload, bytes.Repeat([]byte{0x00}, 23)...)
	payload = append(payload, []byte(username)...)
	payload = append(payload, 0x00) // NUL-terminated username
	payload = append(payload, 0x00) // auth response length
	payload = append(payload, []byte("testdb")...)
	payload = append(payload, 0x00) // db
	payload = append(payload, []byte("mysql_native_password")...)
	payload = append(payload, 0x00) // auth plugin name

	return makePacket(1, payload)
}

func startProxy(t *testing.T, cfg Config, resolver BranchResolver) (*Proxy, context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	proxy := New(cfg, resolver)

	errCh := make(chan error, 1)
	go func() {
		errCh <- proxy.ListenAndServe(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if proxy.Addr() != nil {
			return proxy, cancel
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-errCh:
		t.Fatalf("proxy did not start listening: %v", err)
	default:
		t.Fatal("proxy did not start listening in time")
	}
	return nil, nil
}

func TestParseHandshakeResponseExtractsBaseUserAndBranch(t *testing.T) {
	packet := buildHandshakeResponsePacket("root__dev-alice")

	username, branch, rewritten, err := parseHandshakeResponse(packet, "user")
	if err != nil {
		t.Fatalf("parseHandshakeResponse() error: %v", err)
	}
	if username != "root" {
		t.Fatalf("username = %q, want root", username)
	}
	if branch != "dev-alice" {
		t.Fatalf("branch = %q, want dev-alice", branch)
	}

	rewrittenUser, _, _, err := usernameFromHandshakePacket(rewritten)
	if err != nil {
		t.Fatalf("parse rewritten handshake: %v", err)
	}
	if rewrittenUser != "root" {
		t.Fatalf("rewritten username = %q, want root", rewrittenUser)
	}
}

func TestParseHandshakeResponseRejectsUsernameWithoutBranch(t *testing.T) {
	packet := buildHandshakeResponsePacket("root")

	_, _, _, err := parseHandshakeResponse(packet, "user")
	if err == nil {
		t.Fatal("expected missing branch separator error, got nil")
	}
	if !strings.Contains(err.Error(), "__") {
		t.Fatalf("error = %v, want separator guidance", err)
	}
}

func TestProxyRoutesToBackendAndForwardsBytes(t *testing.T) {
	backend := startBackendServer(t)
	defer backend.Close()

	resolver := newFakeResolver()
	resolver.setBranch("dev-alice", backend.Addr(), true)

	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  time.Second,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root__dev-alice")
	defer conn.Close()

	if response[4] != 0x00 {
		t.Fatalf("expected OK auth response, got %v", response)
	}

	select {
	case username := <-backend.usernames:
		if username != "root" {
			t.Fatalf("backend username = %q, want root", username)
		}
	case <-time.After(time.Second):
		t.Fatal("backend did not receive handshake")
	}

	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write through proxy: %v", err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("read echoed bytes: %v", err)
	}
	if string(reply) != "ping" {
		t.Fatalf("reply = %q, want ping", string(reply))
	}
}

func TestProxyRejectsUnknownBranch(t *testing.T) {
	resolver := newFakeResolver()
	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  50 * time.Millisecond,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root__missing-branch")
	defer conn.Close()

	if response[4] != 0xff {
		t.Fatalf("expected ERR packet, got %v", response)
	}
	if !strings.Contains(string(response[13:]), "missing-branch") {
		t.Fatalf("error payload = %q, want branch name", string(response[13:]))
	}
}

func TestProxyRejectsUsernameWithoutBranchSeparator(t *testing.T) {
	resolver := newFakeResolver()
	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  time.Second,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root")
	defer conn.Close()

	if response[4] != 0xff {
		t.Fatalf("expected ERR packet, got %v", response)
	}
	if !strings.Contains(string(response[13:]), "__") {
		t.Fatalf("error payload = %q, want separator guidance", string(response[13:]))
	}
}

func TestProxyAutoResumesSuspendedBranches(t *testing.T) {
	backend := startBackendServer(t)
	defer backend.Close()

	resolver := newFakeResolver()
	resolver.setBranch("dev-resume", backend.Addr(), false)
	resolver.setSuspended("dev-resume", true)
	resolver.onResume = func(name string) {
		go func() {
			time.Sleep(50 * time.Millisecond)
			resolver.setReady(name, true)
		}()
	}

	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  time.Second,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root__dev-resume")
	defer conn.Close()

	if response[4] != 0x00 {
		t.Fatalf("expected OK auth response, got %v", response)
	}
	if resolver.resumeCount("dev-resume") == 0 {
		t.Fatal("expected ResumeBranchIfSuspended to be called")
	}
}

func TestProxyReturnsErrorWhenResumeTimesOut(t *testing.T) {
	backend := startBackendServer(t)
	defer backend.Close()

	resolver := newFakeResolver()
	resolver.setBranch("dev-timeout", backend.Addr(), false)
	resolver.setSuspended("dev-timeout", true)

	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  50 * time.Millisecond,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root__dev-timeout")
	defer conn.Close()

	if response[4] != 0xff {
		t.Fatalf("expected ERR packet, got %v", response)
	}
	if !strings.Contains(string(response[13:]), "timed out") {
		t.Fatalf("error payload = %q, want timeout detail", string(response[13:]))
	}
}

func TestProxyEnforcesMaxConnections(t *testing.T) {
	backend := startBackendServer(t)
	defer backend.Close()
	backend.holdConnections = true

	resolver := newFakeResolver()
	resolver.setBranch("dev-one", backend.Addr(), true)

	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  time.Second,
		MaxConnections: 1,
		RoutingMode:    "user",
	}, resolver)
	defer cancel()

	conn1, response1 := handshakeAsClient(t, proxy.Addr().String(), "root__dev-one")
	defer conn1.Close()
	if response1[4] != 0x00 {
		t.Fatalf("first connection should succeed, got %v", response1)
	}
	if got := proxy.ActiveConnectionsForBranch("dev-one"); got != 1 {
		t.Fatalf("branch active connections = %d, want 1", got)
	}

	conn2, err := net.Dial("tcp", proxy.Addr().String())
	if err != nil {
		t.Fatalf("dial second client: %v", err)
	}
	defer conn2.Close()

	response2, err := readPacket(conn2)
	if err != nil {
		t.Fatalf("read max-connections error: %v", err)
	}
	if response2[4] != 0xff {
		t.Fatalf("expected ERR packet, got %v", response2)
	}
	if !strings.Contains(string(response2[13:]), "too many") {
		t.Fatalf("error payload = %q, want max-connections detail", string(response2[13:]))
	}
}

func TestProxyGracefullyStopsAcceptingNewConnectionsOnShutdown(t *testing.T) {
	backend := startBackendServer(t)
	defer backend.Close()

	resolver := newFakeResolver()
	resolver.setBranch("dev-drain", backend.Addr(), true)

	proxy, cancel := startProxy(t, Config{
		ListenAddr:     "127.0.0.1:0",
		ReadTimeout:    time.Second,
		ResumeTimeout:  time.Second,
		MaxConnections: 10,
		RoutingMode:    "user",
	}, resolver)

	conn, response := handshakeAsClient(t, proxy.Addr().String(), "root__dev-drain")
	defer conn.Close()
	if response[4] != 0x00 {
		t.Fatalf("expected OK auth response, got %v", response)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)

	if _, err := conn.Write([]byte("pong")); err != nil {
		t.Fatalf("existing connection should stay alive after shutdown: %v", err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("read drained connection reply: %v", err)
	}
	if string(reply) != "pong" {
		t.Fatalf("reply = %q, want pong", string(reply))
	}

	if _, err := net.DialTimeout("tcp", proxy.Addr().String(), 100*time.Millisecond); err == nil {
		t.Fatal("expected new connections to fail after shutdown")
	}
}
