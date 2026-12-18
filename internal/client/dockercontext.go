package client

import (
	"os"
	"path/filepath"

	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/context/docker"
	"github.com/docker/cli/cli/context/store"
	"github.com/docker/docker/client"
)

const (
	// defaultContextName is the Docker CLI's built-in context, which means
	// "use DOCKER_HOST or the platform default socket".
	defaultContextName = "default"
	// envOverrideContext selects a Docker CLI context, like `docker --context`.
	envOverrideContext = "DOCKER_CONTEXT"
	// contextsDir is the context store directory inside the CLI config dir.
	contextsDir = "contexts"
)

// activeContextEndpoint returns the Docker endpoint (host and TLS material) of
// the active Docker CLI context, e.g. OrbStack, Colima or Docker Desktop. ok is
// false when the default context applies, in which case the caller should fall
// back to DOCKER_HOST or the platform default socket.
//
// The context name follows the Docker CLI's precedence: DOCKER_HOST wins over
// any context, then DOCKER_CONTEXT, then currentContext in the CLI config file.
// The CLI keeps that selection unexported, so it is reproduced here; reading
// the config file and the context store uses the CLI's own packages.
func activeContextEndpoint(getenv func(string) string) (docker.Endpoint, bool, error) {
	if getenv(client.EnvOverrideHost) != "" {
		return docker.Endpoint{}, false, nil
	}

	configDir, err := dockerConfigDir(getenv)
	if err != nil {
		return docker.Endpoint{}, false, err
	}

	name := getenv(envOverrideContext)
	if name == "" {
		configFile, loadErr := config.Load(configDir)
		if loadErr != nil {
			return docker.Endpoint{}, false, loadErr
		}
		name = configFile.CurrentContext
	}

	if name == "" || name == defaultContextName {
		return docker.Endpoint{}, false, nil
	}

	contextStore := newContextStore(configDir)

	metadata, err := contextStore.GetMetadata(name)
	if err != nil {
		return docker.Endpoint{}, false, err
	}

	endpointMeta, err := docker.EndpointFromContext(metadata)
	if err != nil {
		return docker.Endpoint{}, false, err
	}

	endpoint, err := docker.WithTLSData(contextStore, name, endpointMeta)
	if err != nil {
		return docker.Endpoint{}, false, err
	}

	return endpoint, true, nil
}

// newContextStore opens the Docker CLI context store inside configDir, typed to
// read docker endpoints.
func newContextStore(configDir string) *store.ContextStore {
	return store.New(filepath.Join(configDir, contextsDir), store.NewConfig(
		nil, // context-level metadata is not needed
		store.EndpointTypeGetter(docker.DockerEndpoint, func() any { return &docker.EndpointMeta{} }),
	))
}

// dockerConfigDir returns the Docker CLI config directory: $DOCKER_CONFIG or
// ~/.docker. config.Dir() resolves the same path but caches it for the whole
// process, so it is resolved here to keep the environment injectable.
func dockerConfigDir(getenv func(string) string) (string, error) {
	if dir := getenv(config.EnvOverrideConfigDir); dir != "" {
		return dir, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".docker"), nil
}
