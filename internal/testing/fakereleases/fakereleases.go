// Package fakereleases serves a factory release the way the S3 bucket does:
// release.txt, checksums.txt and a gzipped binary per platform.
package fakereleases

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// knobs are the failure modes a test can turn on.
type knobs struct {
	// ReleaseTxt, when not empty, is the body of release.txt instead of the version.
	ReleaseTxt string
	// Checksums, when not empty, is the body of checksums.txt instead of the real one.
	Checksums string
	// Corrupt serves binary bytes that do not match the checksum.
	Corrupt bool
	// HangPath is a request path that never gets a response until the test ends.
	HangPath string
	// BinaryDelay delays the start of the binary's response.
	BinaryDelay time.Duration
	// Fail503Once makes the first binary request answer 503; later ones succeed.
	Fail503Once bool
}

// Server is a fake releases bucket. Set the knobs before the first request, or
// change them later through Configure.
type Server struct {
	*httptest.Server
	knobs

	// Status maps a request path to the status code answered instead of the file.
	Status map[string]int

	goos, goarch string
	binary       []byte
	done         chan struct{}
	closeDone    sync.Once

	mu      sync.Mutex
	version string
	paths   []string
	failed  bool
}

// New starts a server publishing version, with binary as the factory binary for
// goos/goarch. It is closed when the test ends.
func New(t *testing.T, version, goos, goarch string, binary []byte) *Server {
	t.Helper()
	s := &Server{
		Status:  map[string]int{},
		goos:    goos,
		goarch:  goarch,
		binary:  binary,
		version: version,
		done:    make(chan struct{}),
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(func() {
		s.closeDone.Do(func() { close(s.done) })
		s.Close()
	})
	return s
}

// Configure changes the knobs while the server runs. Use it when the requests
// come from another process, which the race detector cannot see ordering with.
func (s *Server) Configure(fn func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// SetVersion publishes version from now on.
func (s *Server) SetVersion(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = v
}

// SetRelease publishes version with binary as its factory binary from now on.
func (s *Server) SetRelease(version string, binary []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = version
	s.binary = binary
}

// Paths returns the request paths seen so far, in order.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// BinaryPath is the request path of the binary for the current version.
func (s *Server) BinaryPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.binaryPath()
}

func (s *Server) binaryPath() string {
	return fmt.Sprintf("/%s/%s/%s/factory", s.version, s.goos, s.goarch)
}

// Sum is the sha256 listed for the binary: of the decoded bytes.
func (s *Server) Sum() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sumOf(s.binary)
}

func sumOf(binary []byte) string {
	sum := sha256.Sum256(binary)
	return hex.EncodeToString(sum[:])
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	// Read every knob under the lock, so Configure can change them while
	// requests from another process are being served.
	k := s.knobs
	code, hasStatus := s.Status[r.URL.Path]
	s.paths = append(s.paths, r.URL.Path)
	version := s.version
	binary := s.binary
	isBinary := r.URL.Path == s.binaryPath()
	failNow := isBinary && k.Fail503Once && !s.failed
	if failNow {
		s.failed = true
	}
	s.mu.Unlock()

	if r.URL.Path == k.HangPath {
		select {
		case <-r.Context().Done():
		case <-s.done:
		}
		return
	}
	if hasStatus {
		http.Error(w, http.StatusText(code), code)
		return
	}
	if failNow {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}

	switch {
	case r.URL.Path == "/release.txt":
		body := version + "\n"
		if k.ReleaseTxt != "" {
			body = k.ReleaseTxt
		}
		_, _ = fmt.Fprint(w, body)
	case r.URL.Path == "/"+version+"/checksums.txt":
		body := fmt.Sprintf("%s *%s/%s/factory\n", sumOf(binary), s.goos, s.goarch)
		if k.Checksums != "" {
			body = k.Checksums
		}
		_, _ = fmt.Fprint(w, body)
	case isBinary:
		if k.BinaryDelay > 0 {
			select {
			case <-time.After(k.BinaryDelay):
			case <-r.Context().Done():
				return
			case <-s.done:
				return
			}
		}
		content := binary
		if k.Corrupt {
			content = append(append([]byte(nil), binary...), []byte("\n# corrupted\n")...)
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, _ = gz.Write(content)
		_ = gz.Close()
		// S3 serves the binary gzipped whatever the client asked for.
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(buf.Bytes())
	default:
		http.NotFound(w, r)
	}
}
