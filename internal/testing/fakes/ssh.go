package fakes

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/google/shlex"
	"golang.org/x/crypto/ssh"
)

// SSHServer is a WebSocket+SSH server for testing SSH-based sidecar interactions.
// It accepts a single authorized public key and records exec requests.
type SSHServer struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	stdout   string
	exitCode int
	resultFn func(command string) (string, int)
	// authorizedKey, when non-nil, is the only key the server accepts.
	authorizedKey ssh.PublicKey
	commands      []string
	envVars       map[string]string
	// runLocally, when set, executes each command on this machine instead of
	// returning a canned result.
	runLocally bool
	// rsyncMu is held while a local rsync runs. A test's fake sidecars share one
	// directory, where two rsyncs at once would delete each other's temporary
	// files. Real sidecars have a disk each.
	rsyncMu sync.Mutex
	// localOverride answers the commands it handles when runLocally is set,
	// instead of running them.
	localOverride func(command string) (stdout string, exitCode int, ok bool)
}

// GenerateSSHKeypair generates an ed25519 keypair, writes the private and public
// key files to a temp directory, and returns the private key file path and the
// corresponding ssh.PublicKey.
func GenerateSSHKeypair(t *testing.T) (keyFile string, pubKey ssh.PublicKey) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	privBytes, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privBytes})

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, privPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	// sidecar.OpenSession reads identityFile+".pub" to register the key.
	pubLine := ssh.MarshalAuthorizedKey(sshPub)
	if err := os.WriteFile(keyPath+".pub", pubLine, 0o644); err != nil {
		t.Fatal(err)
	}

	return keyPath, sshPub
}

// GenerateSSHKeypairAt generates an ed25519 keypair at the given path (private
// key at path, public key at path+".pub") and returns the parsed public key.
// The destination directory is created if it does not exist.
func GenerateSSHKeypairAt(t *testing.T, path string) ssh.PublicKey {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	privBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(privBlock)
	if err := os.WriteFile(path, privPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	pubLine := ssh.MarshalAuthorizedKey(sshPub)
	if err := os.WriteFile(path+".pub", pubLine, 0o644); err != nil {
		t.Fatal(err)
	}
	return sshPub
}

// NewSSHServer starts a WebSocket+SSH server that accepts connections
// authenticated with authorizedKey. The server is shut down automatically
// when the test ends.
func NewSSHServer(t *testing.T, authorizedKey ssh.PublicKey) *SSHServer {
	t.Helper()

	return newSSHServer(t, authorizedKey)
}

// NewSSHServerAcceptingAnyKey starts a server like NewSSHServer but authorises
// whichever key the client presents. Use it when chunk generates the keypair
// itself, so the test cannot know the public key in advance. Pair it with
// RestrictToKey once the generated key is known.
func NewSSHServerAcceptingAnyKey(t *testing.T) *SSHServer {
	t.Helper()

	return newSSHServer(t, nil)
}

// RestrictToKey narrows the server to accept only authorizedKey from now on.
// Keeping the same server (and so the same host key and address) lets a test
// first let chunk generate a keypair, then prove the private key chunk kept is
// the pair of the public key it registered.
func (s *SSHServer) RestrictToKey(authorizedKey ssh.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authorizedKey = authorizedKey
}

func newSSHServer(t *testing.T, authorizedKey ssh.PublicKey) *SSHServer {
	t.Helper()

	hostSigner := generateHostKey(t)

	srv := &SSHServer{t: t, authorizedKey: authorizedKey}

	sshCfg := &ssh.ServerConfig{PublicKeyCallback: srv.authorize}
	sshCfg.AddHostKey(hostSigner)

	mux := http.NewServeMux()
	mux.HandleFunc("/ssh/tunnel", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Logf("websocket accept: %v", err)
			return
		}
		// Use context.Background() so the SSH session outlives the HTTP handler.
		conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
		go srv.handleConn(conn, sshCfg)
	})

	srv.srv = httptest.NewServer(mux)
	t.Cleanup(srv.srv.Close)

	return srv
}

// authorize accepts any key unless the server has been restricted to one.
func (s *SSHServer) authorize(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	s.mu.Lock()
	authorized := s.authorizedKey
	s.mu.Unlock()

	if authorized == nil || bytes.Equal(key.Marshal(), authorized.Marshal()) {
		return &ssh.Permissions{}, nil
	}
	return nil, &unauthorizedKeyError{}
}

// Addr returns the "host:port" address the server is listening on.
// sidecar.OpenSession stores this as Session.URL; toWebSocketURL converts it
// to ws://host:port/ssh/tunnel before dialling.
func (s *SSHServer) Addr() string {
	return strings.TrimPrefix(s.srv.URL, "http://")
}

// SetResult configures the stdout output and exit code returned for exec requests.
func (s *SSHServer) SetResult(stdout string, exitCode int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stdout = stdout
	s.exitCode = exitCode
}

// SetResultFn configures a per-command result and takes precedence over
// SetResult. Use it when a test needs one command in a sequence to behave
// differently from the rest — a validate command exiting 127 while the sync
// commands before it succeed, say. The function is called outside the server's
// lock, so it may block to simulate a command that never returns.
func (s *SSHServer) SetResultFn(fn func(command string) (stdout string, exitCode int)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resultFn = fn
}

// RunLocally makes the server execute each command on this machine, wiring the
// session's stdin, stdout and stderr to it, instead of returning a canned
// result. Like a real sidecar it runs no shell, so a command with shell syntax
// fails unless it is handed to one. Paths on the "sidecar" are then local
// paths, which lets a test drive a real rsync through the same tunnel chunk
// uses for a sidecar. Only one rsync runs at a time.
func (s *SSHServer) RunLocally() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runLocally = true
}

// OverrideLocally answers each command fn handles with the stdout and exit
// code it returns, rather than running it on this machine as RunLocally does.
// Use it for a command whose result would depend on what this machine has
// installed.
func (s *SSHServer) OverrideLocally(fn func(command string) (stdout string, exitCode int, ok bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.localOverride = fn
}

// Commands returns a copy of all exec command strings received so far.
func (s *SSHServer) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.commands))
	copy(out, s.commands)
	return out
}

// Reset clears the recorded commands so a test can assert on a fresh sync.
func (s *SSHServer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = nil
}

// EnvVars returns a copy of all environment variables received via "env" requests.
func (s *SSHServer) EnvVars() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.envVars))
	for k, v := range s.envVars {
		out[k] = v
	}
	return out
}

func (s *SSHServer) handleConn(conn net.Conn, cfg *ssh.ServerConfig) {
	defer conn.Close() //nolint:errcheck

	sshConn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sshConn.Close() }()

	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, requests, err := newChan.Accept()
		if err != nil {
			return
		}
		go s.handleSession(ch, requests)
	}
}

func (s *SSHServer) handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {

	for req := range requests {
		switch req.Type {
		case "env":
			_ = req.Reply(true, nil)
			// SSH env request payload: [4-byte name length][name bytes][4-byte value length][value bytes]
			nameLen := binary.BigEndian.Uint32(req.Payload[:4])
			name := string(req.Payload[4 : 4+nameLen])
			valLen := binary.BigEndian.Uint32(req.Payload[4+nameLen : 8+nameLen])
			val := string(req.Payload[8+nameLen : 8+nameLen+valLen])
			s.mu.Lock()
			if s.envVars == nil {
				s.envVars = make(map[string]string)
			}
			s.envVars[name] = val
			s.mu.Unlock()
			continue
		case "exec":
			// handled below
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}

		if len(req.Payload) < 4 {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		cmdLen := binary.BigEndian.Uint32(req.Payload[:4])
		if int(cmdLen) > len(req.Payload)-4 {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		cmd := string(req.Payload[4 : 4+cmdLen])

		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		stdout := s.stdout
		exitCode := s.exitCode
		resultFn := s.resultFn
		runLocally := s.runLocally
		localOverride := s.localOverride
		s.mu.Unlock()

		if req.WantReply {
			_ = req.Reply(true, nil)
		}
		overridden := false
		if runLocally && localOverride != nil {
			stdout, exitCode, overridden = localOverride(cmd)
		}
		if runLocally && !overridden {
			exitCode = s.runLocalCommand(ch, cmd)
			exitPayload := make([]byte, 4)
			binary.BigEndian.PutUint32(exitPayload, uint32(exitCode)) //nolint:gosec // exit codes are 0-255
			_, _ = ch.SendRequest("exit-status", false, exitPayload)
			_ = ch.Close()
			return
		}
		// Called after the lock is released so a resultFn that blocks — standing in
		// for a command that never returns — does not stall the whole server.
		if resultFn != nil && !overridden {
			stdout, exitCode = resultFn(cmd)
		}
		if stdout != "" {
			_, _ = ch.Write([]byte(stdout))
		}
		exitPayload := make([]byte, 4)
		binary.BigEndian.PutUint32(exitPayload, uint32(exitCode)) //nolint:gosec // exit codes are 0-255
		_, _ = ch.SendRequest("exit-status", false, exitPayload)
		// Signal EOF on stdout/stderr, then drain stdin before closing the
		// channel. Without the drain, the client's stdin write (e.g. a patch
		// piped to git apply) races with channel close and returns io.EOF.
		_ = ch.CloseWrite()
		_, _ = io.Copy(io.Discard, ch)
		_ = ch.Close()
		return // one exec per session
	}
}

// runLocalCommand is runCommand, with one rsync at a time.
func (s *SSHServer) runLocalCommand(ch ssh.Channel, command string) int {
	if strings.HasPrefix(command, "rsync ") {
		s.rsyncMu.Lock()
		defer s.rsyncMu.Unlock()
	}
	return runCommand(ch, command)
}

// runCommand runs command, streaming the channel to and from it, and returns
// its exit code. Like a real sidecar's SSH server it runs no shell: it splits
// command into words, honouring quotes, and runs the first. Stdin is copied by
// hand rather than assigned to the command: exec would then wait for the client
// to close its end, which rsync does only after the server side has exited.
func runCommand(ch ssh.Channel, command string) int {
	words, err := shlex.Split(command)
	if err != nil || len(words) == 0 {
		_, _ = fmt.Fprintf(ch.Stderr(), "cannot run %q: %v\n", command, err)
		return 127
	}
	cmd := exec.Command(words[0], words[1:]...) //nolint:gosec // a test fake; running the command is its purpose
	cmd.Stdout = ch
	cmd.Stderr = ch.Stderr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 1
	}
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintln(ch.Stderr(), err)
		return 127
	}
	go func() {
		_, _ = io.Copy(stdin, ch)
		_ = stdin.Close()
	}()
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

func generateHostKey(t *testing.T) ssh.Signer {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

type unauthorizedKeyError struct{}

func (e *unauthorizedKeyError) Error() string { return "unauthorized key" }
