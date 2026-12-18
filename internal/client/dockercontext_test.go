package client

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

// writeDockerConfig creates a Docker CLI config dir holding config.json (when
// currentContext is non-empty) and one context store entry per name → host.
func writeDockerConfig(t *testing.T, currentContext string, contexts map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	if currentContext != "" {
		cfg := `{"auths":{},"currentContext":"` + currentContext + `"}`
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatalf("WriteFile config.json: %v", err)
		}
	}

	for name, host := range contexts {
		digest := sha256.Sum256([]byte(name))
		metaDir := filepath.Join(dir, "contexts", "meta", hex.EncodeToString(digest[:]))
		if err := os.MkdirAll(metaDir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		meta := `{"Name":"` + name + `","Metadata":{},"Endpoints":{"docker":{"Host":"` + host +
			`","SkipTLSVerify":false}}}`
		if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), []byte(meta), 0o600); err != nil {
			t.Fatalf("WriteFile meta.json: %v", err)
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

	digest := sha256.Sum256([]byte("secure"))
	tlsDir := filepath.Join(dir, "contexts", "tls", hex.EncodeToString(digest[:]), "docker")
	if err := os.MkdirAll(tlsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tlsDir, "ca.pem"), []byte("test-ca"), 0o600); err != nil {
		t.Fatalf("WriteFile ca.pem: %v", err)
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
