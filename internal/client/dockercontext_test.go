package client

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	cliconfig "github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/configfile"
	clicontext "github.com/docker/cli/cli/context"
	"github.com/docker/cli/cli/context/docker"
	"github.com/docker/cli/cli/context/store"
	"github.com/docker/docker/client"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

// writeDockerConfig creates a Docker CLI config dir with currentContext
// selected in config.json (skipped when empty) and one context per
// name → docker endpoint host. The files are written by the CLI's own config
// and context store packages, so they match what `docker context create` does.
func writeDockerConfig(t *testing.T, currentContext string, contexts map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	if currentContext != "" {
		configFile := configfile.New(filepath.Join(dir, cliconfig.ConfigFileName))
		configFile.CurrentContext = currentContext
		if err := configFile.Save(); err != nil {
			t.Fatalf("saving config.json: %v", err)
		}
	}

	contextStore := newContextStore(dir)
	for name, host := range contexts {
		metadata := store.Metadata{
			Name: name,
			Endpoints: map[string]any{
				docker.DockerEndpoint: docker.EndpointMeta{Host: host},
			},
		}
		if err := contextStore.CreateOrUpdate(metadata); err != nil {
			t.Fatalf("creating context %q: %v", name, err)
		}
	}

	return dir
}

func envFrom(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestActiveContextEndpoint(t *testing.T) {
	t.Parallel()

	contexts := map[string]string{
		"orbstack": "unix:///Users/me/.orbstack/run/docker.sock",
		"remote":   "ssh://me@remote",
	}

	tests := []struct {
		name           string
		currentContext string
		env            map[string]string
		wantOK         bool
		wantHost       string
	}{
		{
			name:           "current context from config",
			currentContext: "orbstack",
			wantOK:         true,
			wantHost:       "unix:///Users/me/.orbstack/run/docker.sock",
		},
		{
			name:           "DOCKER_CONTEXT overrides config",
			currentContext: "orbstack",
			env:            map[string]string{"DOCKER_CONTEXT": "remote"},
			wantOK:         true,
			wantHost:       "ssh://me@remote",
		},
		{
			name:           "DOCKER_HOST wins over any context",
			currentContext: "orbstack",
			env:            map[string]string{"DOCKER_HOST": "tcp://10.0.0.1:2375", "DOCKER_CONTEXT": "remote"},
		},
		{
			name:           "default context uses the default host",
			currentContext: "default",
		},
		{
			name: "no config file",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			env := map[string]string{"DOCKER_CONFIG": writeDockerConfig(t, tc.currentContext, contexts)}
			for k, v := range tc.env {
				env[k] = v
			}

			endpoint, ok, err := activeContextEndpoint(envFrom(env))
			if err != nil {
				t.Fatalf("activeContextEndpoint() error = %v", err)
			}
			if ok != tc.wantOK {
				t.Fatalf("activeContextEndpoint() ok = %v, want %v", ok, tc.wantOK)
			}
			if endpoint.Host != tc.wantHost {
				t.Fatalf("activeContextEndpoint() host = %q, want %q", endpoint.Host, tc.wantHost)
			}
		})
	}
}

func TestActiveContextEndpoint_LoadsTLSMaterial(t *testing.T) {
	t.Parallel()

	dir := writeDockerConfig(t, "secure", map[string]string{"secure": "tcp://10.0.0.1:2376"})

	tlsData := &store.EndpointTLSData{Files: map[string][]byte{"ca.pem": []byte("test-ca")}}
	if err := newContextStore(dir).ResetEndpointTLSMaterial("secure", docker.DockerEndpoint, tlsData); err != nil {
		t.Fatalf("storing TLS material: %v", err)
	}

	endpoint, ok, err := activeContextEndpoint(envFrom(map[string]string{"DOCKER_CONFIG": dir}))
	if err != nil || !ok {
		t.Fatalf("activeContextEndpoint() ok = %v, error = %v", ok, err)
	}
	if endpoint.TLSData == nil || string(endpoint.TLSData.CA) != "test-ca" {
		t.Fatalf("expected the context CA to be loaded, got %+v", endpoint.TLSData)
	}
}

func TestActiveContextEndpoint_UnknownContext(t *testing.T) {
	t.Parallel()

	dir := writeDockerConfig(t, "missing", nil)

	_, ok, err := activeContextEndpoint(envFrom(map[string]string{"DOCKER_CONFIG": dir}))
	if err == nil {
		t.Fatal("expected an error for an unknown context")
	}
	if ok {
		t.Fatal("expected ok = false on error")
	}
}

func TestConnectionOpts_ComposeHost(t *testing.T) {
	t.Parallel()

	contexts := map[string]string{
		"orbstack": "unix:///Users/me/.orbstack/run/docker.sock",
		"remote":   "ssh://me@remote",
	}

	tests := []struct {
		name            string
		configuredHost  string
		currentContext  string
		wantComposeHost string
	}{
		{
			name:            "configured host is passed through",
			configuredHost:  "tcp://10.0.0.1:2375",
			currentContext:  "orbstack",
			wantComposeHost: "tcp://10.0.0.1:2375",
		},
		{
			name:            "local context is left to the docker CLI",
			currentContext:  "orbstack",
			wantComposeHost: "",
		},
		{
			name:            "ssh context runs compose on the remote host",
			currentContext:  "remote",
			wantComposeHost: "ssh://me@remote",
		},
		{
			name:            "no context uses the environment",
			wantComposeHost: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			env := envFrom(map[string]string{"DOCKER_CONFIG": writeDockerConfig(t, tc.currentContext, contexts)})

			opts, composeHost, err := connectionOpts(config.DockerConfig{Host: tc.configuredHost}, env)
			if err != nil {
				t.Fatalf("connectionOpts() error = %v", err)
			}
			if len(opts) == 0 {
				t.Fatal("expected client options")
			}
			if composeHost != tc.wantComposeHost {
				t.Fatalf("compose host = %q, want %q", composeHost, tc.wantComposeHost)
			}
		})
	}
}

func TestEndpointOpts_Connects(t *testing.T) {
	t.Parallel()

	ping := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.45")
	})

	plain := httptest.NewServer(ping)
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(ping)
	t.Cleanup(secure.Close)

	serverCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
	tcpHost := func(server *httptest.Server) string {
		return "tcp://" + strings.TrimPrefix(strings.TrimPrefix(server.URL, "https://"), "http://")
	}

	tests := []struct {
		name     string
		endpoint docker.Endpoint
		wantErr  bool
	}{
		{
			name:     "plain tcp",
			endpoint: docker.Endpoint{EndpointMeta: docker.EndpointMeta{Host: tcpHost(plain)}},
		},
		{
			name: "tls with the endpoint CA",
			endpoint: docker.Endpoint{
				EndpointMeta: docker.EndpointMeta{Host: tcpHost(secure)},
				TLSData:      &clicontext.TLSData{CA: serverCA},
			},
		},
		{
			name: "tls with verification skipped",
			endpoint: docker.Endpoint{
				EndpointMeta: docker.EndpointMeta{Host: tcpHost(secure), SkipTLSVerify: true},
			},
		},
		{
			name: "tls rejects an untrusted certificate",
			endpoint: docker.Endpoint{
				EndpointMeta: docker.EndpointMeta{Host: tcpHost(secure)},
				TLSData:      &clicontext.TLSData{},
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts, err := endpointOpts(tc.endpoint)
			if err != nil {
				t.Fatalf("endpointOpts() error = %v", err)
			}
			cli, err := client.NewClientWithOpts(opts...)
			if err != nil {
				t.Fatalf("NewClientWithOpts() error = %v", err)
			}
			t.Cleanup(func() { _ = cli.Close() })

			if _, err = cli.Ping(t.Context()); (err != nil) != tc.wantErr {
				t.Fatalf("Ping() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
