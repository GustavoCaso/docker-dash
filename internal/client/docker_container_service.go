package client

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"golang.org/x/sync/errgroup"
)

// Local Container Service.
type containerService struct {
	cli *client.Client
}

func (s *containerService) List(ctx context.Context) ([]Container, error) {
	log.Printf("[docker] ContainerList")
	du, err := s.cli.DiskUsage(ctx, client.DiskUsageOptions{
		Containers: true,
		// Without Verbose, API 1.52+ omits the individual items.
		Verbose: true,
	})
	if err != nil {
		return nil, err
	}

	containers := du.Containers.Items

	result := make([]Container, len(containers))
	resultMap := sync.Map{}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(parallelInspectLimit)

	for i, c := range containers {
		idx := i

		group.Go(func() error {
			container, containerErr := s.Get(groupCtx, c.ID)

			if containerErr != nil {
				return containerErr
			}

			resultMap.Store(idx, container)

			return nil
		})
	}

	groupErr := group.Wait()
	if groupErr != nil {
		return nil, groupErr
	}

	resultMap.Range(func(key, value any) bool {
		idx, _ := key.(int)
		c, _ := value.(Container)
		result[idx] = c
		return true
	})

	log.Printf("[docker] ContainerList: returned count=%d err=%v", len(result), err)
	return result, nil
}

func (s *containerService) Run(ctx context.Context, img Image, opts RunOptions) (string, error) {
	log.Printf("[docker] ContainerCreate+Start: image=%q name=%q", img.Name(), opts.Name)

	ports := network.PortSet{}

	if img.Config != nil {
		for port := range img.Config.ExposedPorts {
			exposedPort, err := network.ParsePort(port)
			if err != nil {
				return "", err
			}
			ports[exposedPort] = struct{}{}
		}
	}

	// Parse port bindings from opts.Ports (format: "hostPort:containerPort").
	portBindings := network.PortMap{}
	for _, p := range opts.Ports {
		parts := strings.SplitN(p, ":", 2) //nolint:mnd // splitting "hostPort:containerPort"
		if len(parts) != 2 {               //nolint:mnd // need exactly host:container
			continue
		}
		containerPort, err := network.ParsePort(parts[1])
		if err != nil {
			return "", fmt.Errorf("invalid port mapping %q: %w", p, err)
		}
		ports[containerPort] = struct{}{}
		portBindings[containerPort] = append(portBindings[containerPort], network.PortBinding{
			HostIP:   netip.IPv4Unspecified(),
			HostPort: parts[0],
		})
	}

	// Merge image env with user-supplied env (user values take precedence).
	var baseEnv []string
	if img.Config != nil {
		baseEnv = img.Config.Env
	}
	env := make([]string, 0, len(baseEnv)+len(opts.Env))
	env = append(env, baseEnv...)
	env = append(env, opts.Env...)

	var config *container.Config
	if img.Config != nil {
		config = &container.Config{
			User:         img.Config.User,
			WorkingDir:   img.Config.WorkingDir,
			Labels:       img.Config.Labels,
			Env:          env,
			Cmd:          img.Config.Cmd,
			Entrypoint:   img.Config.Entrypoint,
			Image:        img.Name(),
			Shell:        img.Config.Shell,
			OnBuild:      img.Config.OnBuild,
			Volumes:      img.Config.Volumes,
			ExposedPorts: ports,
			Healthcheck:  img.Config.Healthcheck,
		}
	} else {
		config = &container.Config{
			Env:          env,
			Image:        img.Name(),
			ExposedPorts: ports,
		}
	}

	hostConfig := &container.HostConfig{
		PortBindings: portBindings,
	}

	containerResponse, err := s.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     config,
		HostConfig: hostConfig,
		Name:       opts.Name,
	})
	if err != nil {
		return "", err
	}
	err = s.Start(ctx, containerResponse.ID)
	if err != nil {
		return "", err
	}
	log.Printf("[docker] ContainerCreate+Start: containerID=%q", containerResponse.ID)
	return containerResponse.ID, nil
}

func (s *containerService) Get(ctx context.Context, id string) (Container, error) {
	log.Printf("[docker] ContainerInspect: id=%q", id)
	inspectResult, err := s.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return Container{}, err
	}
	c := inspectResult.Container

	state := StateStopped
	switch {
	case c.State.Running:
		state = StateRunning
	case c.State.Paused:
		state = StatePaused
	case c.State.Restarting:
		state = StateRestarting
	}

	var created time.Time
	created, err = time.Parse(time.RFC3339Nano, c.Created)
	if err != nil {
		return Container{}, fmt.Errorf("parsing container created time: %w", err)
	}

	ports := make([]PortMapping, 0)
	for port, bindings := range c.NetworkSettings.Ports {
		for _, b := range bindings {
			hostPort, hostPortErr := strconv.ParseUint(b.HostPort, 10, 16)
			if hostPortErr != nil {
				continue
			}
			ports = append(ports, PortMapping{
				HostPort:      uint16(hostPort),
				ContainerPort: port.Num(),
				Protocol:      string(port.Proto()),
			})
		}
	}

	mounts := make([]Mount, len(c.Mounts))
	for i, m := range c.Mounts {
		mounts[i] = Mount{
			Type:        string(m.Type),
			Source:      m.Source,
			Destination: m.Destination,
		}
	}

	networks := make([]NetworkInfo, 0, len(c.NetworkSettings.Networks))
	for name, n := range c.NetworkSettings.Networks {
		networks = append(networks, NetworkInfo{
			Name:      name,
			IPAddress: addrString(n.IPAddress),
			Gateway:   addrString(n.Gateway),
			Aliases:   n.Aliases,
		})
	}

	health := buildContainerHealth(c.State.Health)

	restartPolicy := string(c.HostConfig.RestartPolicy.Name)
	if c.HostConfig.RestartPolicy.MaximumRetryCount > 0 {
		restartPolicy = fmt.Sprintf("%s:%d", restartPolicy, c.HostConfig.RestartPolicy.MaximumRetryCount)
	}

	log.Printf("[docker] ContainerInspect: done")
	return Container{
		ID:      c.ID,
		Name:    strings.TrimPrefix(c.Name, "/"),
		Image:   c.Config.Image,
		Status:  string(c.State.Status),
		State:   state,
		Created: created,
		Ports:   ports,
		Mounts:  mounts,
		// Networking
		Hostname:    c.Config.Hostname,
		NetworkMode: string(c.HostConfig.NetworkMode),
		Networks:    networks,
		// Runtime config
		Cmd:        c.Config.Cmd,
		Entrypoint: c.Config.Entrypoint,
		WorkingDir: c.Config.WorkingDir,
		Env:        c.Config.Env,
		Labels:     c.Config.Labels,
		Health:     health,
		// Resource limits
		MemoryLimit:   c.HostConfig.Memory,
		CPUShares:     c.HostConfig.CPUShares,
		RestartPolicy: restartPolicy,
		Privileged:    c.HostConfig.Privileged,
	}, nil
}

func (s *containerService) Start(ctx context.Context, id string) error {
	log.Printf("[docker] ContainerStart: id=%q", id)
	_, err := s.cli.ContainerStart(ctx, id, client.ContainerStartOptions{})
	log.Printf("[docker] ContainerStart: done err=%v", err)
	return err
}

func (s *containerService) Stop(ctx context.Context, id string) error {
	log.Printf("[docker] ContainerStop: id=%q", id)
	_, err := s.cli.ContainerStop(ctx, id, client.ContainerStopOptions{})
	log.Printf("[docker] ContainerStop: done err=%v", err)
	return err
}

func (s *containerService) Restart(ctx context.Context, id string) error {
	log.Printf("[docker] ContainerRestart: id=%q", id)
	_, err := s.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{})
	log.Printf("[docker] ContainerRestart: done err=%v", err)
	return err
}

func (s *containerService) Remove(ctx context.Context, id string, force bool) error {
	log.Printf("[docker] ContainerRemove: id=%q force=%v", id, force)
	_, err := s.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: force})
	log.Printf("[docker] ContainerRemove: done err=%v", err)
	return err
}

func (s *containerService) Kill(ctx context.Context, id string, signal string) error {
	log.Printf("[docker] ContainerKill: id=%q", id)
	_, err := s.cli.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: signal})
	log.Printf("[docker] ContainerKill: done err=%v", id)
	return err
}

func (s *containerService) Pause(ctx context.Context, id string) error {
	log.Printf("[docker] ContainerPause: id=%q", id)
	_, err := s.cli.ContainerPause(ctx, id, client.ContainerPauseOptions{})
	log.Printf("[docker] ContainerPause: done err=%v", err)
	return err
}

func (s *containerService) Unpause(ctx context.Context, id string) error {
	log.Printf("[docker] ContainerUnpause: id=%q", id)
	_, err := s.cli.ContainerUnpause(ctx, id, client.ContainerUnpauseOptions{})
	log.Printf("[docker] ContainerUnpause: done err=%v", err)
	return err
}

func (s *containerService) CopyFromContainer(ctx context.Context, containerID, srcPath string) (io.ReadCloser, error) {
	log.Printf("[docker] CopyFromContainer: id=%q", containerID)
	result, err := s.cli.CopyFromContainer(ctx, containerID, client.CopyFromContainerOptions{SourcePath: srcPath})
	log.Printf("[docker]  CopyFromContainer: done err=%v", containerID)
	return result.Content, err
}

// sinceUnix converts a duration string (e.g. "2h", "10m") to a Unix timestamp
// string as required by the Docker API. Returns empty string if since is empty.
func sinceUnix(since string) string {
	if since == "" {
		return ""
	}
	d, err := time.ParseDuration(since)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(time.Now().Add(-d).Unix(), 10)
}

func (s *containerService) Logs(ctx context.Context, id string, opts LogOptions) (*LogsSession, error) {
	log.Printf("[docker] ContainerLogs: id=%q follow=%v tail=%q since=%q", id, opts.Follow, opts.Tail, opts.Since)
	reader, err := s.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     opts.Follow,
		Tail:       opts.Tail,
		Timestamps: opts.Timestamps,
		Since:      sinceUnix(opts.Since),
	})
	if err != nil {
		return nil, err
	}

	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(copyStream(pw, reader))
	}()

	log.Printf("[docker] ContainerLogs: session created")
	return NewLogsSession(
		io.NopCloser(pr),
		func() { _ = reader.Close() },
	), nil
}

// maxMuxStreamType is the highest valid STREAM_TYPE value in Docker's multiplexed stream format.
// Per the Docker API docs: 0=stdin, 1=stdout, 2=stderr.
// Frames start with an 8-byte header: [STREAM_TYPE, 0, 0, 0, SIZE1, SIZE2, SIZE3, SIZE4].
const maxMuxStreamType = 0x02

// copyStream detects whether r is a Docker multiplexed stream or a raw stream,
// then copies accordingly. This handles engines like OrbStack and Colima that
// may not use Docker's multiplexed format.
func copyStream(w io.Writer, r io.Reader) error {
	var streamType [1]byte
	_, err := io.ReadFull(r, streamType[:])
	if err != nil {
		return err
	}

	full := io.MultiReader(strings.NewReader(string(streamType[:])), r)

	if streamType[0] <= maxMuxStreamType {
		_, err = stdcopy.StdCopy(w, w, full)
	} else {
		log.Printf("[docker] ContainerLogs: raw stream detected (first byte=0x%02x), using io.Copy", streamType[0])
		_, err = io.Copy(w, full)
	}
	return err
}

func (s *containerService) Exec(ctx context.Context, id string, width, height uint) (*ExecSession, error) {
	log.Printf("[docker] ContainerExecCreate+Attach: id=%q", id)
	execConfig := client.ExecCreateOptions{
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		TTY:          true,
		ConsoleSize:  client.ConsoleSize{Height: height, Width: width},
		Cmd:          []string{"/bin/sh"},
	}

	execResp, err := s.cli.ExecCreate(ctx, id, execConfig)
	if err != nil {
		return nil, err
	}

	attachResp, err := s.cli.ExecAttach(ctx, execResp.ID, client.ExecAttachOptions{
		TTY:         true,
		ConsoleSize: client.ConsoleSize{Height: height, Width: width},
	})
	if err != nil {
		return nil, err
	}

	pr, pw := io.Pipe()
	go func() {
		_, copyErr := io.Copy(pw, attachResp.Reader)
		pw.CloseWithError(copyErr)
	}()

	log.Printf("[docker] ContainerExecCreate+Attach: done")
	return NewExecSession(
		execResp.ID,
		io.NopCloser(pr),
		attachResp.Conn,
		func() { attachResp.Close() },
	), nil
}

func (s *containerService) ExecResize(ctx context.Context, execID string, width, height uint) error {
	log.Printf("[docker] ContainerExecResize: execID=%q, width=%d, height=%d", execID, width, height)
	_, err := s.cli.ExecResize(ctx, execID, client.ExecResizeOptions{
		Width:  width,
		Height: height,
	})
	if err != nil {
		return err
	}
	log.Printf("[docker] ContainerExecResize: done")
	return nil
}

func (s *containerService) Stats(ctx context.Context, id string) (*StatsSession, error) {
	log.Printf("[docker] ContainerStats: id=%q stream=true", id)
	reader, err := s.cli.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return nil, err
	}

	pr, pw := io.Pipe()
	go func() {
		_, copyErr := io.Copy(pw, reader.Body)
		pw.CloseWithError(copyErr)
	}()

	log.Printf("[docker] ContainerStats: session created")
	return NewStatsSession(
		io.NopCloser(pr),
		func() { _ = reader.Body.Close() },
	), nil
}

func (s *containerService) Prune(ctx context.Context, _ PruneOptions) (PruneReport, error) {
	log.Printf("[docker] ContainersPrune")
	result, err := s.cli.ContainerPrune(ctx, client.ContainerPruneOptions{})
	if err != nil {
		return PruneReport{}, err
	}
	r := result.Report
	log.Printf("[docker] ContainersPrune: deleted=%d spaceReclaimed=%d", len(r.ContainersDeleted), r.SpaceReclaimed)
	return PruneReport{ItemsDeleted: len(r.ContainersDeleted), SpaceReclaimed: r.SpaceReclaimed}, nil
}

func (s *containerService) FileTree(ctx context.Context, id string, emit func([]FileEntry)) error {
	// Listing metadata with find inside the container is far cheaper than an
	// export, which streams every file's contents just to read the tar headers.
	n, err := s.fileTreeViaExec(ctx, id, emit)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if n > 0 {
		return err
	}

	log.Printf("[docker] file tree via exec unavailable (%v), falling back to ContainerExport: id=%q", err, id)
	return s.fileTreeViaExport(ctx, id, emit)
}

func (s *containerService) fileTreeViaExec(ctx context.Context, id string, emit func([]FileEntry)) (int, error) {
	log.Printf("[docker] ContainerExecCreate (file tree): id=%q", id)
	execResp, err := s.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		// Run as root so the listing matches an export, which sees every file.
		User:         "0",
		AttachStdout: true,
		AttachStderr: true,
		Cmd:          []string{"/bin/sh", "-c", fileTreeScript},
	})
	if err != nil {
		return 0, err
	}

	attachResp, err := s.cli.ExecAttach(ctx, execResp.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, err
	}
	defer attachResp.Close()
	// Closing the connection unblocks the reader when the caller gives up.
	stop := context.AfterFunc(ctx, attachResp.Close)
	defer stop()

	pr, pw := io.Pipe()
	defer pr.Close()
	go func() {
		_, copyErr := stdcopy.StdCopy(pw, io.Discard, attachResp.Reader)
		pw.CloseWithError(copyErr)
	}()

	n, err := parseFindOutput(pr, emit)
	log.Printf("[docker] file tree via exec: done entries=%d err=%v", n, err)
	return n, err
}

func (s *containerService) fileTreeViaExport(ctx context.Context, id string, emit func([]FileEntry)) error {
	log.Printf("[docker] ContainerExport (file tree): id=%q", id)
	reader, err := s.cli.ContainerExport(ctx, id, client.ContainerExportOptions{})
	if err != nil {
		return err
	}
	defer reader.Close()

	n, err := readTarEntries(reader, emit)
	log.Printf("[docker] ContainerExport: done entries=%d err=%v", n, err)
	return err
}

// addrString formats addr, returning "" instead of "invalid IP" when it is unset.
func addrString(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

func buildContainerHealth(h *container.Health) *HealthInfo {
	if h == nil {
		return &HealthInfo{
			Status: HealthNone,
		}
	}

	healthStatus := HealthNone
	switch h.Status {
	case container.Healthy:
		healthStatus = HealthHealthy
	case container.Unhealthy:
		healthStatus = HealthUnhealthy
	case container.Starting:
		healthStatus = HealthStarting
	case container.NoHealthcheck:
		healthStatus = HealthNone
	}

	var (
		lastCheckTime time.Time
		lastOutput    string
	)

	if len(h.Log) > 0 {
		last := h.Log[len(h.Log)-1]
		lastCheckTime = last.End
		lastOutput = last.Output
	}

	return &HealthInfo{
		Status:        healthStatus,
		FailingStreak: h.FailingStreak,
		LastCheck:     lastCheckTime,
		Output:        lastOutput,
	}
}
