package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/cli/cli/context/docker"
	"github.com/docker/cli/cli/context/store"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

const (
	testContextName = "test"
	// transportEngineVersion is the API version transportEngine advertises.
	transportEngineVersion = "1.45"

	// Environment of the fake ssh command, see installFakeSSH.
	fakeSSHAddrEnv   = "FAKE_SSH_ADDR"
	fakeSSHBinaryEnv = "FAKE_SSH_BINARY"
	fakeSSHLogEnv    = "FAKE_SSH_LOG"
)

// transportEngine is a fake engine supporting a ping and an interactive exec,
// which hijacks the connection and echoes one line.
type transportEngine struct {
	mu    sync.Mutex
	paths []string
}

func (e *transportEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.paths = append(e.paths, r.URL.Path)
	e.mu.Unlock()

	switch {
	case strings.HasSuffix(r.URL.Path, "/_ping"):
		w.Header().Set("Api-Version", transportEngineVersion)
	case strings.HasSuffix(r.URL.Path, "/containers/ctr/exec"):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"Id":"exec"}`)
	case strings.HasSuffix(r.URL.Path, "/exec/exec/start"):
		echoLine(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (e *transportEngine) requested(path string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.paths {
		if p == path {
			return true
		}
	}
	return false
}

func echoLine(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()

	_, _ = io.WriteString(conn, "HTTP/1.1 101 UPGRADED\r\n"+
		"Content-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	line, err := rw.ReadString('\n')
	if err != nil {
		return
	}
	_, _ = io.WriteString(conn, line)
}

// useDockerContext makes a Docker CLI context for endpoint the active one.
func useDockerContext(t *testing.T, endpoint docker.EndpointMeta, tlsFiles map[string][]byte) {
	t.Helper()

	dir := t.TempDir()
	contextStore := newContextStore(dir)
	if err := contextStore.CreateOrUpdate(store.Metadata{
		Name:      testContextName,
		Endpoints: map[string]any{docker.DockerEndpoint: endpoint},
	}); err != nil {
		t.Fatalf("creating context: %v", err)
	}
	if tlsFiles != nil {
		if err := contextStore.ResetEndpointTLSMaterial(
			testContextName, docker.DockerEndpoint, &store.EndpointTLSData{Files: tlsFiles},
		); err != nil {
			t.Fatalf("storing TLS material: %v", err)
		}
	}

	t.Setenv("DOCKER_CONFIG", dir)
	t.Setenv("DOCKER_CONTEXT", testContextName)
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_API_VERSION", "")
}

func newContextClient(t *testing.T) Client {
	t.Helper()
	c, err := NewDockerClientFromConfig(config.DockerConfig{})
	if err != nil {
		t.Fatalf("NewDockerClientFromConfig() error = %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// checkTransport verifies that both regular requests and hijacked connections,
// which the SDK dials separately, reach engine using the wanted API version.
func checkTransport(t *testing.T, engine *transportEngine, wantVersion string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c := newContextClient(t)
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}

	session, err := c.Containers().Exec(ctx, "ctr", 80, 24)
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	defer session.Close()

	if _, err = io.WriteString(session.Writer, "hello\n"); err != nil {
		t.Fatalf("writing to exec session: %v", err)
	}
	got, err := bufio.NewReader(session.Reader).ReadString('\n')
	if err != nil {
		t.Fatalf("reading from exec session: %v", err)
	}
	if got != "hello\n" {
		t.Errorf("exec session echoed %q, want %q", got, "hello\n")
	}

	if want := "/v" + wantVersion + "/containers/ctr/exec"; !engine.requested(want) {
		t.Errorf("requests = %v, want %s", engine.paths, want)
	}
}

func tcpHost(server *httptest.Server) string {
	return "tcp://" + server.Listener.Addr().String()
}

func TestDockerContextTransport_TCP(t *testing.T) {
	engine := &transportEngine{}
	server := httptest.NewServer(engine)
	defer server.Close()

	useDockerContext(t, docker.EndpointMeta{Host: tcpHost(server)}, nil)
	checkTransport(t, engine, transportEngineVersion)
}

func TestDockerContextTransport_APIVersionFromEnv(t *testing.T) {
	engine := &transportEngine{}
	server := httptest.NewServer(engine)
	defer server.Close()

	useDockerContext(t, docker.EndpointMeta{Host: tcpHost(server)}, nil)
	t.Setenv("DOCKER_API_VERSION", "1.44")
	checkTransport(t, engine, "1.44")
}

func TestDockerContextTransport_UnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets are not a Docker transport on Windows")
	}

	// t.TempDir() can exceed the maximum length of a socket path.
	dir, err := os.MkdirTemp("", "dd") //nolint:usetesting // t.TempDir() paths are too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	socket := filepath.Join(dir, "docker.sock")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	engine := &transportEngine{}
	server := httptest.NewUnstartedServer(engine)
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()

	useDockerContext(t, docker.EndpointMeta{Host: "unix://" + socket}, nil)
	checkTransport(t, engine, transportEngineVersion)
}

func TestDockerContextTransport_MutualTLS(t *testing.T) {
	engine := &transportEngine{}
	server := httptest.NewUnstartedServer(engine)
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	key, err := x509.MarshalPKCS8PrivateKey(server.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})
	endpoint := docker.EndpointMeta{Host: tcpHost(server)}

	t.Run("with a client certificate", func(t *testing.T) {
		useDockerContext(t, endpoint, map[string][]byte{"ca.pem": certPEM, "cert.pem": certPEM, "key.pem": keyPEM})
		checkTransport(t, engine, transportEngineVersion)
	})

	t.Run("without a client certificate", func(t *testing.T) {
		useDockerContext(t, endpoint, map[string][]byte{"ca.pem": certPEM})
		if pingErr := newContextClient(t).Ping(t.Context()); pingErr == nil {
			t.Fatal("Ping() error = nil, want the server to reject the connection")
		}
	})
}

func TestDockerContextTransport_SSH(t *testing.T) {
	engine := &transportEngine{}
	server := httptest.NewServer(engine)
	defer server.Close()

	useDockerContext(t, docker.EndpointMeta{Host: "ssh://me@remote.example"}, nil)
	sshLog := installFakeSSH(t, server.Listener.Addr().String())
	checkTransport(t, engine, transportEngineVersion)

	args, err := os.ReadFile(sshLog)
	if err != nil {
		t.Fatalf("the ssh command was not used: %v", err)
	}
	for _, want := range []string{"-l me", "remote.example", "docker system dial-stdio"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("ssh arguments = %q, want them to contain %q", args, want)
		}
	}
}

// installFakeSSH puts an ssh command first in PATH that logs its arguments and
// pipes stdin and stdout to addr, like `docker system dial-stdio` does on the
// remote host. It returns the path of the arguments log.
func installFakeSSH(t *testing.T, addr string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh command is a shell script")
	}

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		`printf '%s\n' "$*" >> "$` + fakeSSHLogEnv + "\"\n" +
		`exec "$` + fakeSSHBinaryEnv + `" -test.run='^TestFakeSSHProcess$'` + "\n"
	if err = os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(dir, "args.log")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(fakeSSHAddrEnv, addr)
	t.Setenv(fakeSSHBinaryEnv, binary)
	t.Setenv(fakeSSHLogEnv, logPath)
	return logPath
}

// TestFakeSSHProcess is not a test: it is the process run by the fake ssh command.
func TestFakeSSHProcess(_ *testing.T) {
	addr := os.Getenv(fakeSSHAddrEnv)
	if addr == "" {
		return
	}

	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		os.Exit(1)
	}
	go func() { _, _ = io.Copy(conn, os.Stdin) }()
	_, _ = io.Copy(os.Stdout, conn)
	os.Exit(0)
}
