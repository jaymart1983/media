package usenet

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrArticleNotFound is returned when an NNTP server replies 430 (or 420/423) No Such Article.
	ErrArticleNotFound = errors.New("nntp article not found (430)")
	// ErrNoServersConfigured indicates no enabled Usenet servers are available in the pool.
	ErrNoServersConfigured = errors.New("no enabled usenet servers configured")
	// ErrAuthFailed indicates AUTHINFO USER/PASS was rejected by the NNTP server.
	ErrAuthFailed = errors.New("nntp authentication failed")
)

// ServerConfig configures a single Usenet NNTP server (primary or backup/fill).
type ServerConfig struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLS           bool   `json:"tls"`
	StartTLS      bool   `json:"starttls"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	Connections   int    `json:"connections"`
	Priority      int    `json:"priority"`
	RetentionDays int    `json:"retention_days"`
	Enabled       bool   `json:"enabled"`
	// InsecureSkipVerify is only intended for local/self-signed tests.
	InsecureSkipVerify bool `json:"-"`
}

// TestResult captures a live NNTP server connection test outcome.
type TestResult struct {
	OK         bool   `json:"ok"`
	Banner     string `json:"banner,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	TLSVersion string `json:"tls_version,omitempty"`
	AuthOK     bool   `json:"auth_ok"`
	Error      string `json:"error,omitempty"`
}

// SpeedLimiter is a dynamic, thread-safe token-bucket rate limiter (in KB/s; 0 = unlimited).
type SpeedLimiter struct {
	mu          sync.Mutex
	limitBPS    int64
	tokens      float64
	lastRefill  time.Time
}

// NewSpeedLimiter constructs a SpeedLimiter initialized to limitKBPS (0 = unlimited).
func NewSpeedLimiter(limitKBPS int64) *SpeedLimiter {
	sl := &SpeedLimiter{lastRefill: time.Now()}
	sl.SetLimitKBPS(limitKBPS)
	return sl
}

// SetLimitKBPS dynamically updates the download cap in KB/s (0 disables throttling).
func (l *SpeedLimiter) SetLimitKBPS(kbps int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if kbps <= 0 {
		l.limitBPS = 0
		l.tokens = 0
		return
	}
	l.limitBPS = kbps * 1024
	l.tokens = float64(l.limitBPS) * 0.25
	l.lastRefill = time.Now()
}

// LimitKBPS returns the current configured cap in KB/s (0 = unlimited).
func (l *SpeedLimiter) LimitKBPS() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limitBPS / 1024
}

// Wait blocks until n bytes are permitted under the active speed cap or ctx is cancelled.
func (l *SpeedLimiter) Wait(ctx context.Context, n int) error {
	if l == nil || n <= 0 {
		return nil
	}
	remaining := float64(n)
	for remaining > 0 {
		l.mu.Lock()
		bps := l.limitBPS
		if bps <= 0 {
			l.mu.Unlock()
			return nil
		}
		now := time.Now()
		elapsed := now.Sub(l.lastRefill).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * float64(bps)
			maxBurst := float64(bps) * 0.5
			if maxBurst < 16384 {
				maxBurst = 16384
			}
			if l.tokens > maxBurst {
				l.tokens = maxBurst
			}
			l.lastRefill = now
		}
		if l.tokens >= remaining {
			l.tokens -= remaining
			l.mu.Unlock()
			return nil
		}
		if l.tokens > 0 {
			remaining -= l.tokens
			l.tokens = 0
		}
		waitSec := remaining / float64(bps)
		l.mu.Unlock()

		waitDur := time.Duration(waitSec * float64(time.Second))
		if waitDur < 5*time.Millisecond {
			waitDur = 5 * time.Millisecond
		}
		if waitDur > 100*time.Millisecond {
			waitDur = 100 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitDur):
		}
	}
	return nil
}

// NNTPConn represents a single persistent NNTP TCP/TLS connection.
type NNTPConn struct {
	conn       net.Conn
	r          *bufio.Reader
	w          *bufio.Writer
	banner     string
	tlsVersion string
	closed     bool
}

// DialNNTP connects, optionally wraps TLS/STARTTLS, reads greeting, and authenticates.
func DialNNTP(ctx context.Context, cfg ServerConfig) (*NNTPConn, error) {
	port := cfg.Port
	if port <= 0 {
		if cfg.TLS {
			port = 563
		} else {
			port = 119
		}
	}
	addr := net.JoinHostPort(strings.TrimSpace(cfg.Host), strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}

	var rawConn net.Conn
	var err error
	tlsVersion := ""

	if cfg.TLS {
		tlsCfg := &tls.Config{
			ServerName:         strings.TrimSpace(cfg.Host),
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.InsecureSkipVerify,
		}
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		rawConn, err = tlsDialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("tls dial %s: %w", addr, err)
		}
		if tc, ok := rawConn.(*tls.Conn); ok {
			tlsVersion = tlsVersionName(tc.ConnectionState().Version)
		}
	} else {
		rawConn, err = dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("tcp dial %s: %w", addr, err)
		}
	}

	c := &NNTPConn{
		conn:       rawConn,
		r:          bufio.NewReaderSize(rawConn, 64*1024),
		w:          bufio.NewWriterSize(rawConn, 4*1024),
		tlsVersion: tlsVersion,
	}

	// Read server greeting (200 or 201)
	code, msg, err := c.readStatus(ctx)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("nntp greeting: %w", err)
	}
	if code != 200 && code != 201 {
		_ = c.Close()
		return nil, fmt.Errorf("nntp greeting rejected (%d %s)", code, msg)
	}
	c.banner = fmt.Sprintf("%d %s", code, msg)

	// Optional STARTTLS upgrade when plain TCP + StartTLS requested
	if !cfg.TLS && cfg.StartTLS {
		code, msg, err := c.cmd(ctx, "STARTTLS")
		if err != nil || code != 382 {
			_ = c.Close()
			if err != nil {
				return nil, fmt.Errorf("starttls: %w", err)
			}
			return nil, fmt.Errorf("starttls rejected (%d %s)", code, msg)
		}
		tlsCfg := &tls.Config{
			ServerName:         strings.TrimSpace(cfg.Host),
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.InsecureSkipVerify,
		}
		tc := tls.Client(c.conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("starttls handshake: %w", err)
		}
		c.conn = tc
		c.r = bufio.NewReaderSize(tc, 64*1024)
		c.w = bufio.NewWriterSize(tc, 4*1024)
		c.tlsVersion = tlsVersionName(tc.ConnectionState().Version)
	}

	// Authenticate if credentials are provided
	if strings.TrimSpace(cfg.Username) != "" {
		code, msg, err := c.cmd(ctx, "AUTHINFO USER "+strings.TrimSpace(cfg.Username))
		if err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("authinfo user: %w", err)
		}
		if code == 381 {
			code, msg, err = c.cmd(ctx, "AUTHINFO PASS "+cfg.Password)
			if err != nil {
				_ = c.Close()
				return nil, fmt.Errorf("authinfo pass: %w", err)
			}
		}
		if code != 281 {
			_ = c.Close()
			return nil, fmt.Errorf("%w (%d %s)", ErrAuthFailed, code, msg)
		}
	}

	return c, nil
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS10:
		return "TLS 1.0"
	default:
		return ""
	}
}

func (c *NNTPConn) setDeadline(ctx context.Context) {
	deadline := time.Now().Add(45 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
}

func (c *NNTPConn) readStatus(ctx context.Context) (int, string, error) {
	c.setDeadline(ctx)
	line, err := c.r.ReadString('\n')
	if err != nil {
		return 0, "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) < 3 {
		return 0, line, fmt.Errorf("malformed nntp status: %q", line)
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		return 0, line, fmt.Errorf("invalid nntp status code: %q", line)
	}
	msg := strings.TrimSpace(line[3:])
	return code, msg, nil
}

func (c *NNTPConn) cmd(ctx context.Context, line string) (int, string, error) {
	c.setDeadline(ctx)
	if _, err := c.w.WriteString(line + "\r\n"); err != nil {
		return 0, "", err
	}
	if err := c.w.Flush(); err != nil {
		return 0, "", err
	}
	return c.readStatus(ctx)
}

// FetchBody executes `BODY <msgid>`, unstuffs dot-escaped lines, and streams bytes through the speed limiter.
func (c *NNTPConn) FetchBody(ctx context.Context, msgID string, limiter *SpeedLimiter, onBytes func(int)) ([]byte, error) {
	id := strings.TrimSpace(msgID)
	if !strings.HasPrefix(id, "<") {
		id = "<" + id
	}
	if !strings.HasSuffix(id, ">") {
		id += ">"
	}

	code, msg, err := c.cmd(ctx, "BODY "+id)
	if err != nil {
		return nil, err
	}
	switch code {
	case 222:
		// OK, body follows
	case 430, 420, 423:
		return nil, ErrArticleNotFound
	default:
		return nil, fmt.Errorf("nntp BODY %s failed (%d %s)", id, code, msg)
	}

	var buf bytes.Buffer
	buf.Grow(512 * 1024)
	pendingLimit := 0
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.setDeadline(ctx)
		line, err := c.r.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
		// Handle lines longer than bufio buffer
		if errors.Is(err, bufio.ErrBufferFull) {
			full := append([]byte(nil), line...)
			for errors.Is(err, bufio.ErrBufferFull) {
				var chunk []byte
				chunk, err = c.r.ReadSlice('\n')
				full = append(full, chunk...)
			}
			if err != nil && err != io.EOF {
				return nil, err
			}
			line = full
		}

		// Dot termination check: ".\r\n" or ".\n"
		if bytes.Equal(line, []byte(".\r\n")) || bytes.Equal(line, []byte(".\n")) {
			break
		}
		// RFC 3977 dot-unstuffing: leading ".." -> "."
		if len(line) >= 2 && line[0] == '.' && line[1] == '.' {
			line = line[1:]
		}
		buf.Write(line)
		n := len(line)
		pendingLimit += n
		if onBytes != nil {
			onBytes(n)
		}
		if limiter != nil && pendingLimit >= 16384 {
			if err := limiter.Wait(ctx, pendingLimit); err != nil {
				return nil, err
			}
			pendingLimit = 0
		}
	}
	if limiter != nil && pendingLimit > 0 {
		if err := limiter.Wait(ctx, pendingLimit); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// Close terminates the NNTP connection cleanly.
func (c *NNTPConn) Close() error {
	if c == nil || c.closed {
		return nil
	}
	c.closed = true
	_ = c.conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	_, _ = c.w.WriteString("QUIT\r\n")
	_ = c.w.Flush()
	return c.conn.Close()
}

// TestServer dials, authenticates, checks banner/TLS, and closes cleanly.
func TestServer(ctx context.Context, cfg ServerConfig) TestResult {
	start := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	conn, err := DialNNTP(testCtx, cfg)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return TestResult{
			OK:        false,
			LatencyMS: lat,
			AuthOK:    false,
			Error:     err.Error(),
		}
	}
	res := TestResult{
		OK:         true,
		Banner:     conn.banner,
		LatencyMS:  lat,
		TLSVersion: conn.tlsVersion,
		AuthOK:     true,
	}
	_ = conn.Close()
	return res
}

// ServerPool maintains a bounded pool of reusable NNTP connections to one server.
type ServerPool struct {
	cfg     ServerConfig
	sem     chan struct{}
	mu      sync.Mutex
	idle    []*NNTPConn
	closed  bool
	active  atomic.Int32
}

// NewServerPool creates a bounded connection pool for one NNTP server.
func NewServerPool(cfg ServerConfig) *ServerPool {
	conns := cfg.Connections
	if conns <= 0 {
		conns = 10
	}
	if conns > 50 {
		conns = 50
	}
	cfg.Connections = conns
	return &ServerPool{
		cfg: cfg,
		sem: make(chan struct{}, conns),
	}
}

func (sp *ServerPool) acquire(ctx context.Context) (*NNTPConn, error) {
	select {
	case sp.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	sp.mu.Lock()
	if sp.closed {
		sp.mu.Unlock()
		<-sp.sem
		return nil, errors.New("server pool closed")
	}
	var conn *NNTPConn
	if n := len(sp.idle); n > 0 {
		conn = sp.idle[n-1]
		sp.idle = sp.idle[:n-1]
	}
	sp.mu.Unlock()

	if conn != nil {
		sp.active.Add(1)
		return conn, nil
	}

	c, err := DialNNTP(ctx, sp.cfg)
	if err != nil {
		<-sp.sem
		return nil, err
	}
	sp.active.Add(1)
	return c, nil
}

func (sp *ServerPool) release(conn *NNTPConn, healthy bool) {
	sp.active.Add(-1)
	defer func() { <-sp.sem }()

	if !healthy || conn == nil {
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	sp.mu.Lock()
	if sp.closed {
		sp.mu.Unlock()
		_ = conn.Close()
		return
	}
	sp.idle = append(sp.idle, conn)
	sp.mu.Unlock()
}

// FetchBody fetches one article from this server, retrying once with a fresh connection on transient EOF.
func (sp *ServerPool) FetchBody(ctx context.Context, msgID string, limiter *SpeedLimiter, onBytes func(int)) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		conn, err := sp.acquire(ctx)
		if err != nil {
			return nil, err
		}
		body, err := conn.FetchBody(ctx, msgID, limiter, onBytes)
		if err == nil {
			sp.release(conn, true)
			return body, nil
		}
		if errors.Is(err, ErrArticleNotFound) {
			// Server is healthy; article simply missing on this provider.
			sp.release(conn, true)
			return nil, ErrArticleNotFound
		}
		// Network / EOF / protocol error: drop broken connection and retry once.
		sp.release(conn, false)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("server %s failed after reconnect retry", sp.cfg.Name)
}

// Close closes all idle connections in this server pool.
func (sp *ServerPool) Close() {
	sp.mu.Lock()
	sp.closed = true
	idle := sp.idle
	sp.idle = nil
	sp.mu.Unlock()
	for _, c := range idle {
		_ = c.Close()
	}
}

// Pool coordinates multiple priority-ordered Usenet ServerPools with automatic 430 failover
// and a shared global SpeedLimiter.
type Pool struct {
	mu      sync.RWMutex
	servers []*ServerPool
	limiter *SpeedLimiter
}

// NewPool creates a multi-server NNTP Pool.
func NewPool(configs []ServerConfig, speedLimitKBPS int64) *Pool {
	p := &Pool{
		limiter: NewSpeedLimiter(speedLimitKBPS),
	}
	p.UpdateServers(configs)
	return p
}

// UpdateServers replaces active server pools sorted by Priority ascending (0 primary, 1+ fill).
func (p *Pool) UpdateServers(configs []ServerConfig) {
	enabled := make([]ServerConfig, 0, len(configs))
	for _, c := range configs {
		if c.Enabled && strings.TrimSpace(c.Host) != "" {
			enabled = append(enabled, c)
		}
	}
	sort.Slice(enabled, func(i, j int) bool {
		if enabled[i].Priority != enabled[j].Priority {
			return enabled[i].Priority < enabled[j].Priority
		}
		return enabled[i].Name < enabled[j].Name
	})

	next := make([]*ServerPool, 0, len(enabled))
	for _, c := range enabled {
		next = append(next, NewServerPool(c))
	}

	p.mu.Lock()
	old := p.servers
	p.servers = next
	p.mu.Unlock()

	for _, sp := range old {
		sp.Close()
	}
}

// SpeedLimiter returns the shared download speed limiter.
func (p *Pool) SpeedLimiter() *SpeedLimiter {
	return p.limiter
}

// ActiveConnections returns the total number of in-flight NNTP connections across all servers.
func (p *Pool) ActiveConnections() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	total := 0
	for _, sp := range p.servers {
		total += int(sp.active.Load())
	}
	return total
}

// MaxConnections returns the sum of configured connection slots across enabled servers.
func (p *Pool) MaxConnections() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	total := 0
	for _, sp := range p.servers {
		total += sp.cfg.Connections
	}
	return total
}

// ServerCount returns the number of enabled servers in the pool.
func (p *Pool) ServerCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.servers)
}

// FetchArticle retrieves an article body trying primary (Level 0) then backup/fill servers (Level 1+) on 430 or error.
func (p *Pool) FetchArticle(ctx context.Context, msgID string, onBytes func(int)) ([]byte, error) {
	p.mu.RLock()
	servers := append([]*ServerPool(nil), p.servers...)
	p.mu.RUnlock()

	if len(servers) == 0 {
		return nil, ErrNoServersConfigured
	}

	var lastErr error
	allNotFound := true
	for _, sp := range servers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		body, err := sp.FetchBody(ctx, msgID, p.limiter, onBytes)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !errors.Is(err, ErrArticleNotFound) {
			allNotFound = false
		}
	}
	if allNotFound {
		return nil, ErrArticleNotFound
	}
	return nil, lastErr
}

// Close closes all server pools.
func (p *Pool) Close() {
	p.mu.Lock()
	servers := p.servers
	p.servers = nil
	p.mu.Unlock()
	for _, sp := range servers {
		sp.Close()
	}
}
