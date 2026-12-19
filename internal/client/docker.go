package client

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/docker/cli/cli/context/docker"
	"github.com/moby/moby/client"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

// parallelInspectLimit caps concurrent inspect calls in List operations.
// Prevents overwhelming SSH transports (MaxStartups / connection reset).
const parallelInspectLimit = 8

// dockerClient connects to a local or remote Docker daemon.
type dockerClient struct {
	cli        *client.Client
	containers *containerService
	images     *imageService
	volumes    *volumeService
	networks   *networkService
	compose    *composeProjectService
}

// NewDockerClientFromConfig creates a dockerClient using settings from cfg.
//
// Connection logic:
//   - cfg.Host set → connect to it (ssh:// goes through the docker CLI connection helper)
//   - cfg.Host empty and DOCKER_HOST unset → the active Docker CLI context, if not the default one
//   - otherwise → client.FromEnv (reads DOCKER_HOST, etc. from environment or uses the default host)
func NewDockerClientFromConfig(cfg config.DockerConfig) (Client, error) {
	opts, composeHost, err := connectionOpts(cfg, os.Getenv)
	if err != nil {
		return nil, err
	}

	cli, err := client.New(opts...)
	if err != nil {
		return nil, err
	}

	composeCfg := cfg
	composeCfg.Host = composeHost

	c := &dockerClient{cli: cli}
	c.containers = &containerService{cli: cli}
	c.images = &imageService{cli: cli}
	c.volumes = &volumeService{cli: cli}
	c.networks = &networkService{cli: cli}
	c.compose = newComposeProjectService(composeCfg, cli)
	return c, nil
}

// connectionOpts returns the engine client options for cfg, and the host that
// compose actions should target ("" lets the docker CLI resolve it itself).
func connectionOpts(cfg config.DockerConfig, getenv func(string) string) ([]client.Opt, string, error) {
	if cfg.Host != "" {
		endpoint := docker.Endpoint{EndpointMeta: docker.EndpointMeta{Host: cfg.Host}}
		opts, err := endpoint.ClientOpts()
		return opts, cfg.Host, err
	}

	endpoint, ok, err := activeContextEndpoint(getenv)
	if err != nil {
		log.Printf("[docker] resolving docker context: %v; using default host", err)
	}
	if !ok {
		return []client.Opt{client.FromEnv}, "", nil
	}

	log.Printf("[docker] using docker context host %s", endpoint.Host)
	opts, err := endpoint.ClientOpts()
	if err != nil {
		return nil, "", err
	}

	// The docker CLI resolves the same context on its own, TLS material
	// included. Only ssh:// hosts need compose to run on the remote host.
	composeHost := ""
	if isSSHHost(endpoint.Host) {
		composeHost = endpoint.Host
	}

	return opts, composeHost, nil
}

// isSSHHost reports whether host is an ssh:// URL.
func isSSHHost(host string) bool {
	return strings.HasPrefix(host, "ssh://")
}

func (c *dockerClient) Containers() ContainerService   { return c.containers }
func (c *dockerClient) Images() ImageService           { return c.images }
func (c *dockerClient) Volumes() VolumeService         { return c.volumes }
func (c *dockerClient) Networks() NetworkService       { return c.networks }
func (c *dockerClient) Compose() ComposeProjectService { return c.compose }
func (c *dockerClient) Info(ctx context.Context) (SystemInfo, error) {
	infoResult, err := c.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return SystemInfo{}, err
	}
	systemInfo := infoResult.Info

	diskUsage, err := c.cli.DiskUsage(ctx, client.DiskUsageOptions{
		Containers: true,
		Images:     true,
		Volumes:    true,
		// Without Verbose, API 1.52+ omits the individual items.
		Verbose: true,
	})
	if err != nil {
		return SystemInfo{}, err
	}

	var (
		imagesSize     int64
		volumesSize    int64
		containersSize int64
	)

	for _, usage := range diskUsage.Images.Items {
		imagesSize += usage.Size
	}

	for _, usage := range diskUsage.Volumes.Items {
		if usage.UsageData != nil {
			volumesSize += usage.UsageData.Size
		}
	}

	for _, usage := range diskUsage.Containers.Items {
		containersSize += usage.SizeRootFs
	}

	return SystemInfo{
		DockerVersion:    systemInfo.ServerVersion,
		APIVersion:       c.cli.ClientVersion(),
		OS:               systemInfo.OSType,
		Arch:             systemInfo.Architecture,
		Kernel:           systemInfo.KernelVersion,
		CPUs:             systemInfo.NCPU,
		TotalMemoryBytes: systemInfo.MemTotal,
		StorageDriver: StorageDriver{
			Driver:       systemInfo.Driver,
			DriverStatus: systemInfo.DriverStatus,
		},
		DiskUsage: DiskUsage{
			LayerSize:      diskUsage.Images.TotalSize,
			ImagesSize:     imagesSize,
			VolumesSize:    volumesSize,
			ContainersSize: containersSize,
		},
		Warnings: systemInfo.Warnings,
	}, nil
}

func (c *dockerClient) Ping(ctx context.Context) error {
	log.Printf("[docker] Ping")
	_, err := c.cli.Ping(ctx, client.PingOptions{})
	log.Printf("[docker] Ping: done err=%v", err)
	return err
}

func (c *dockerClient) Close() error {
	log.Printf("[docker] Close")
	return c.cli.Close()
}

func (c *dockerClient) Kill(ctx context.Context, id string, signal string) error {
	_, err := c.cli.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: signal})
	return err
}

// timeFromUnix converts Unix timestamp to time.Time.
func timeFromUnix(unix int64) time.Time {
	return time.Unix(unix, 0)
}
