package usenet

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseNZB(t *testing.T) {
	xmlData := `<?xml version="1.0" encoding="UTF-8"?>
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
  <head>
    <meta type="title">Example Movie 2025 2160p HEVC</meta>
    <meta type="category">Movies</meta>
    <meta type="password">s3cr3t</meta>
  </head>
  <file poster="poster@example.net" date="1700000000" subject='[01/03] - "movie.part01.rar" yEnc (1/2)'>
    <groups><group>alt.binaries.movies</group></groups>
    <segments>
      <segment bytes="2048" number="2">seg2@example.net</segment>
      <segment bytes="1024" number="1">seg1@example.net</segment>
    </segments>
  </file>
  <file poster="poster@example.net" date="1700000001" subject='[02/03] - "movie.par2" yEnc (1/1)'>
    <groups><group>alt.binaries.movies</group></groups>
    <segments>
      <segment bytes="512" number="1">par1@example.net</segment>
    </segments>
  </file>
  <file poster="poster@example.net" date="1700000002" subject='[03/03] - "movie.vol00+01.par2" yEnc (1/1)'>
    <groups><group>alt.binaries.movies</group></groups>
    <segments>
      <segment bytes="768" number="1">parvol1@example.net</segment>
    </segments>
  </file>
</nzb>`

	nzb, err := ParseNZBBytes([]byte(xmlData))
	if err != nil {
		t.Fatalf("ParseNZBBytes failed: %v", err)
	}
	if nzb.Title != "Example Movie 2025 2160p HEVC" {
		t.Fatalf("unexpected title: %q", nzb.Title)
	}
	if nzb.Password != "s3cr3t" {
		t.Fatalf("unexpected password: %q", nzb.Password)
	}
	if nzb.TotalBytes != 1024+2048+512+768 {
		t.Fatalf("unexpected total bytes: %d", nzb.TotalBytes)
	}
	if nzb.TotalSegments != 4 {
		t.Fatalf("unexpected total segments: %d", nzb.TotalSegments)
	}
	if len(nzb.DataFiles()) != 1 || nzb.DataFiles()[0].Filename != "movie.part01.rar" {
		t.Fatalf("unexpected data files: %+v", nzb.DataFiles())
	}
	if nzb.DataFiles()[0].Segments[0].Number != 1 || nzb.DataFiles()[0].Segments[1].Number != 2 {
		t.Fatalf("segments not sorted: %+v", nzb.DataFiles()[0].Segments)
	}
	if len(nzb.Par2Files()) != 2 {
		t.Fatalf("expected 2 par2 files, got %d", len(nzb.Par2Files()))
	}
	if !nzb.Par2Files()[0].IsPar2Index || nzb.Par2Files()[1].IsPar2Index {
		t.Fatalf("par2 index detection mismatch: %+v", nzb.Par2Files())
	}
}

func TestYEncSingleAndMultipartCRC(t *testing.T) {
	// Include all edge-case bytes (0x00, 0x0A, 0x0D, '=', '.', 0xFF, etc.)
	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte(i % 256)
	}

	// Single-part round-trip
	encSingle := EncodeYEnc("sample video.mkv", payload, 0, 1, 0, int64(len(payload)))
	decSingle, err := DecodeYEnc(encSingle)
	if err != nil {
		t.Fatalf("DecodeYEnc single-part failed: %v", err)
	}
	if !decSingle.Verified {
		t.Fatalf("expected CRC32 verified=true")
	}
	if decSingle.Name != "sample video.mkv" {
		t.Fatalf("unexpected name: %q", decSingle.Name)
	}
	if !bytes.Equal(decSingle.Data, payload) {
		t.Fatalf("single-part decoded bytes mismatch")
	}

	// Multi-part round-trip with WriteAt offsets
	part1 := payload[:1500]
	part2 := payload[1500:]
	enc1 := EncodeYEnc("multi.mkv", part1, 1, 2, 0, int64(len(payload)))
	enc2 := EncodeYEnc("multi.mkv", part2, 2, 2, 1500, int64(len(payload)))

	dec1, err := DecodeYEnc(enc1)
	if err != nil || !dec1.Verified || dec1.Offset() != 0 {
		t.Fatalf("part1 decode failed: err=%v part=%+v", err, dec1)
	}
	dec2, err := DecodeYEnc(enc2)
	if err != nil || !dec2.Verified || dec2.Offset() != 1500 {
		t.Fatalf("part2 decode failed: err=%v part=%+v", err, dec2)
	}

	assembled := make([]byte, len(payload))
	copy(assembled[dec1.Offset():], dec1.Data)
	copy(assembled[dec2.Offset():], dec2.Data)
	if !bytes.Equal(assembled, payload) {
		t.Fatalf("multipart assembled bytes mismatch")
	}

	// Corrupt a byte to confirm CRC mismatch detection
	corrupt := bytes.Replace(encSingle, []byte("crc32="), []byte("crc32=deadbeef "), 1)
	if _, err := DecodeYEnc(corrupt); !errors.Is(err, ErrCRCMismatch) {
		t.Fatalf("expected ErrCRCMismatch, got: %v", err)
	}
}

// mockNNTPServer implements a lightweight TCP/TLS NNTP server for testing pools, failover, auth, and manager.
type mockNNTPServer struct {
	ln       net.Listener
	host     string
	port     int
	useTLS   bool
	user     string
	pass     string
	articles map[string][]byte
	delay    time.Duration
	hits     atomic.Int64
	mu       sync.Mutex
	closed   bool
}

func startMockNNTPServer(t *testing.T, useTLS bool, user, pass string, articles map[string][]byte) *mockNNTPServer {
	t.Helper()
	var ln net.Listener
	var err error
	if useTLS {
		cert := selfSignedTestCert(t)
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen mock nntp: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	s := &mockNNTPServer{
		ln:       ln,
		host:     host,
		port:     port,
		useTLS:   useTLS,
		user:     user,
		pass:     pass,
		articles: articles,
	}
	go s.serve()
	t.Cleanup(s.Close)
	return s
}

func (s *mockNNTPServer) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		_ = s.ln.Close()
	}
	s.mu.Unlock()
}

func (s *mockNNTPServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *mockNNTPServer) handleConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	_, _ = w.WriteString("200 mock-usenet ready\r\n")
	_ = w.Flush()

	authed := s.user == ""
	var pendingUser string

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		parts := strings.SplitN(line, " ", 3)
		cmd := strings.ToUpper(parts[0])
		switch cmd {
		case "AUTHINFO":
			if len(parts) < 3 {
				_, _ = w.WriteString("501 syntax error\r\n")
				_ = w.Flush()
				continue
			}
			sub := strings.ToUpper(parts[1])
			if sub == "USER" {
				pendingUser = parts[2]
				_, _ = w.WriteString("381 password required\r\n")
			} else if sub == "PASS" {
				if pendingUser == s.user && parts[2] == s.pass {
					authed = true
					_, _ = w.WriteString("281 authentication accepted\r\n")
				} else {
					_, _ = w.WriteString("481 authentication rejected\r\n")
				}
			}
			_ = w.Flush()
		case "BODY":
			if !authed {
				_, _ = w.WriteString("480 authentication required\r\n")
				_ = w.Flush()
				continue
			}
			if s.delay > 0 {
				time.Sleep(s.delay)
			}
			msgID := ""
			if len(parts) >= 2 {
				msgID = strings.Trim(parts[1], "<>")
			}
			s.hits.Add(1)
			body, ok := s.articles[msgID]
			if !ok {
				_, _ = w.WriteString("430 no such article\r\n")
				_ = w.Flush()
				continue
			}
			_, _ = w.WriteString("222 0 <" + msgID + "> body follows\r\n")
			// Dot-stuff lines starting with '.'
			sc := bufio.NewScanner(bytes.NewReader(body))
			for sc.Scan() {
				l := sc.Bytes()
				if len(l) > 0 && l[0] == '.' {
					_ = w.WriteByte('.')
				}
				_, _ = w.Write(l)
				_, _ = w.WriteString("\r\n")
			}
			_, _ = w.WriteString(".\r\n")
			_ = w.Flush()
		case "QUIT":
			_, _ = w.WriteString("205 bye\r\n")
			_ = w.Flush()
			return
		default:
			_, _ = w.WriteString("500 unknown command\r\n")
			_ = w.Flush()
		}
	}
}

func selfSignedTestCert(t *testing.T) tls.Certificate {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
}

type memJobStore struct {
	mu   sync.RWMutex
	jobs map[string]Job
}

func newMemJobStore() *memJobStore {
	return &memJobStore{jobs: make(map[string]Job)}
}

func (s *memJobStore) UpsertUsenetJob(_ context.Context, j *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs[j.ID] = *j
	return nil
}

func (s *memJobStore) GetUsenetJob(_ context.Context, id string) (*Job, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.jobs[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return &j, nil
}

func (s *memJobStore) ListUsenetJobs(_ context.Context, _ int) ([]Job, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j)
	}
	return out, nil
}

func (s *memJobStore) DeleteUsenetJob(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, id)
	return nil
}

func TestNNTPPoolFailoverTLSAndSpeedLimit(t *testing.T) {
	// Build a 16KB synthetic .mkv file split into 4 segments; primary misses seg3, fill server has seg3!
	fullFile := make([]byte, 16384)
	for i := range fullFile {
		fullFile[i] = byte((i * 31) % 251)
	}
	primaryArticles := map[string][]byte{
		"seg1@test": EncodeYEnc("clip.mkv", fullFile[0:4096], 1, 4, 0, int64(len(fullFile))),
		"seg2@test": EncodeYEnc("clip.mkv", fullFile[4096:8192], 2, 4, 4096, int64(len(fullFile))),
		// seg3 intentionally missing on primary -> 430 failover to fill server
		"seg4@test": EncodeYEnc("clip.mkv", fullFile[12288:16384], 4, 4, 12288, int64(len(fullFile))),
	}
	fillArticles := map[string][]byte{
		"seg3@test": EncodeYEnc("clip.mkv", fullFile[8192:12288], 3, 4, 8192, int64(len(fullFile))),
	}

	primary := startMockNNTPServer(t, true, "alice", "secret", primaryArticles)
	fill := startMockNNTPServer(t, false, "bob", "fillpass", fillArticles)

	primaryCfg := ServerConfig{
		ID:                 "primary",
		Name:               "Primary TLS",
		Host:               primary.host,
		Port:               primary.port,
		TLS:                true,
		Username:           "alice",
		Password:           "secret",
		Connections:        4,
		Priority:           0,
		Enabled:            true,
		InsecureSkipVerify: true,
	}
	fillCfg := ServerConfig{
		ID:          "fill",
		Name:        "Fill Backup",
		Host:        fill.host,
		Port:        fill.port,
		TLS:         false,
		Username:    "bob",
		Password:    "fillpass",
		Connections: 2,
		Priority:    1,
		Enabled:     true,
	}

	// 1. Live TestServer check
	res := TestServer(context.Background(), primaryCfg)
	if !res.OK || !res.AuthOK || res.TLSVersion == "" || !strings.Contains(res.Banner, "200") {
		t.Fatalf("TestServer failed: %+v", res)
	}

	// 2. Bad password fails auth cleanly
	badCfg := primaryCfg
	badCfg.Password = "wrong"
	badRes := TestServer(context.Background(), badCfg)
	if badRes.OK {
		t.Fatalf("expected auth failure for wrong password")
	}

	// 3. Full Manager download with 430 fill failover + positioned WriteAt + completion callback
	pool := NewPool([]ServerConfig{fillCfg, primaryCfg}, 0)
	defer pool.Close()

	store := newMemJobStore()
	dlDir := t.TempDir()
	completedCh := make(chan string, 1)

	mgr := NewManager(ManagerOptions{
		Pool:          pool,
		Store:         store,
		DownloadsRoot: dlDir,
		MaxActiveJobs: 1,
		Callbacks: ManagerCallbacks{
			OnJobCompleted: func(_ context.Context, _ *Job, pp *PostProcessResult) error {
				completedCh <- pp.PrimaryVideo
				return nil
			},
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	defer mgr.Close()

	nzbXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<nzb>
  <file subject='"clip.mkv" yEnc (1/4)'>
    <groups><group>alt.binaries.test</group></groups>
    <segments>
      <segment bytes="4096" number="1">seg1@test</segment>
      <segment bytes="4096" number="2">seg2@test</segment>
      <segment bytes="4096" number="3">seg3@test</segment>
      <segment bytes="4096" number="4">seg4@test</segment>
    </segments>
  </file>
</nzb>`)

	job, err := mgr.EnqueueNZBBytes(ctx, &Job{Title: "Test Clip", Category: "Movies"}, []byte(nzbXML))
	if err != nil {
		t.Fatalf("EnqueueNZBBytes failed: %v", err)
	}

	select {
	case outPath := <-completedCh:
		gotBytes, readErr := os.ReadFile(outPath)
		if readErr != nil {
			t.Fatalf("read output file: %v", readErr)
		}
		if !bytes.Equal(gotBytes, fullFile) {
			t.Fatalf("assembled file bytes mismatch (got %d, want %d)", len(gotBytes), len(fullFile))
		}
		if filepath.Base(outPath) != "clip.mkv" {
			t.Fatalf("unexpected filename: %s", outPath)
		}
	case <-time.After(8 * time.Second):
		j, _ := store.GetUsenetJob(ctx, job.ID)
		t.Fatalf("timed out waiting for job completion; status=%+v", j)
	}

	if fill.hits.Load() != 1 {
		t.Fatalf("expected fill server to serve exactly 1 missing article, got %d", fill.hits.Load())
	}

	// 4. Speed limiter pacing test (64 KB/s cap for 32 KB -> >= ~150ms taking burst into account)
	lim := NewSpeedLimiter(64)
	start := time.Now()
	if err := lim.Wait(context.Background(), 48*1024); err != nil {
		t.Fatalf("limiter wait failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 120*time.Millisecond {
		t.Fatalf("expected speed limiter to throttle; elapsed=%v", elapsed)
	}
}

func TestManagerPauseResumeReorderCancelAndFailureCallback(t *testing.T) {
	// Server returns 430 for all articles so failure callback fires when unpaused
	emptySrv := startMockNNTPServer(t, false, "", "", map[string][]byte{})
	pool := NewPool([]ServerConfig{{
		ID:          "empty",
		Name:        "Empty",
		Host:        emptySrv.host,
		Port:        emptySrv.port,
		Connections: 2,
		Enabled:     true,
	}}, 0)
	defer pool.Close()

	store := newMemJobStore()
	failedCh := make(chan string, 1)
	mgr := NewManager(ManagerOptions{
		Pool:          pool,
		Store:         store,
		DownloadsRoot: t.TempDir(),
		MaxActiveJobs: 1,
		Callbacks: ManagerCallbacks{
			OnJobFailed: func(_ context.Context, j *Job, reason string) {
				failedCh <- j.ID + ":" + reason
			},
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Pause globally before starting so we can test queue reorder & cancel cleanly
	mgr.PauseAll(ctx)
	mgr.Start(ctx)
	defer mgr.Close()

	nzb := []byte(`<nzb><file subject='"missing.mkv"'><segments>
		<segment bytes="100" number="1">m1@x</segment>
		<segment bytes="100" number="2">m2@x</segment>
		<segment bytes="100" number="3">m3@x</segment>
	</segments></file></nzb>`)

	j1, err := mgr.EnqueueNZBBytes(ctx, &Job{Title: "First", Priority: 50}, nzb)
	if err != nil {
		t.Fatal(err)
	}
	j2, err := mgr.EnqueueNZBBytes(ctx, &Job{Title: "Second", Priority: 60}, nzb)
	if err != nil {
		t.Fatal(err)
	}

	// Move j2 to top
	if _, err := mgr.ReorderJob(ctx, j2.ID, "top", nil); err != nil {
		t.Fatal(err)
	}
	stats, queue, _ := mgr.StatusSnapshot(ctx)
	if !stats.Paused || len(queue) != 2 || queue[0].ID != j2.ID {
		t.Fatalf("expected paused queue with j2 first, got stats=%+v queue=%+v", stats, queue)
	}

	// Cancel j1
	if _, err := mgr.CancelJob(ctx, j1.ID); err != nil {
		t.Fatal(err)
	}

	// Resume globally -> j2 runs, hits 430s, triggers OnJobFailed
	mgr.ResumeAll(ctx)
	select {
	case msg := <-failedCh:
		if !strings.HasPrefix(msg, j2.ID+":") {
			t.Fatalf("unexpected failed job callback: %s", msg)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("timed out waiting for OnJobFailed callback")
	}
}
