package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const testCreated = "2026-01-02T03:04:05.000000006Z"

const (
	// legacyDiskUsageVersion is an API version using the /system/df response
	// that lists every item at the top level.
	legacyDiskUsageVersion = "1.48"
	// diskUsageVersion is the first API version that groups /system/df by
	// object type and only lists the items of verbose requests.
	diskUsageVersion = "1.52"
)

type diskUsage struct {
	layersSize int64
	images     []map[string]any
	containers []map[string]any
	volumes    []map[string]any
}

// response encodes the disk usage the way the given API version does.
func (d diskUsage) response(version string) map[string]any {
	if version == legacyDiskUsageVersion {
		return map[string]any{
			"LayersSize": d.layersSize,
			"Images":     d.images,
			"Containers": d.containers,
			"Volumes":    d.volumes,
		}
	}
	return map[string]any{
		"ImageUsage":     map[string]any{"TotalSize": d.layersSize, "Items": d.images},
		"ContainerUsage": map[string]any{"Items": d.containers},
		"VolumeUsage":    map[string]any{"Items": d.volumes},
	}
}

// forEachDiskUsageVersion runs test against both /system/df response formats.
func forEachDiskUsageVersion(t *testing.T, test func(t *testing.T, version string)) {
	t.Helper()
	for _, version := range []string{legacyDiskUsageVersion, diskUsageVersion} {
		t.Run("API "+version, func(t *testing.T) {
			t.Parallel()
			test(t, version)
		})
	}
}

// fakeEngine answers GET requests with the canned JSON registered for the
// request path (without the /vX.Y prefix).
func fakeEngine(t *testing.T, responses map[string]any) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, "/v1.") {
			path = path[strings.Index(path[1:], "/")+1:]
		}

		w.Header().Set("Content-Type", "application/json")
		response, ok := responses[path]
		if !ok {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Errorf("failed to encode response: %v", err)
		}
	}
}

func containerInspectResponse(id string, network map[string]any, ports map[string]any) map[string]any {
	return map[string]any{
		"Id":         id,
		"Name":       "/" + id,
		"Created":    testCreated,
		"State":      map[string]any{"Status": "running", "Running": true},
		"Config":     map[string]any{"Image": "nginx:latest"},
		"HostConfig": map[string]any{"RestartPolicy": map[string]any{"Name": "always"}},
		"NetworkSettings": map[string]any{
			"Ports":    ports,
			"Networks": map[string]any{"bridge": network},
		},
	}
}

func TestContainerServiceList(t *testing.T) {
	t.Parallel()

	forEachDiskUsageVersion(t, func(t *testing.T, version string) {
		t.Helper()

		cli := newTestEngineClientWithVersion(t, version, fakeEngine(t, map[string]any{
			"/system/df": diskUsage{
				containers: []map[string]any{{"Id": "connected"}, {"Id": "detached"}},
			}.response(version),
			"/containers/connected/json": containerInspectResponse(
				"connected",
				map[string]any{"IPAddress": "172.17.0.2", "Gateway": "172.17.0.1"},
				map[string]any{
					"80/tcp":  []map[string]any{{"HostIp": "0.0.0.0", "HostPort": "8080"}},
					"443/tcp": nil,
				},
			),
			"/containers/detached/json": containerInspectResponse(
				"detached",
				map[string]any{"IPAddress": "", "Gateway": ""},
				map[string]any{},
			),
		}))

		containers, err := (&containerService{cli: cli}).List(context.Background())
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if len(containers) != 2 {
			t.Fatalf("List() returned %d containers, want 2", len(containers))
		}

		connected, detached := containers[0], containers[1]
		if connected.Name != "connected" || detached.Name != "detached" {
			t.Fatalf("unexpected order: %q, %q", connected.Name, detached.Name)
		}
		if got := connected.Networks[0]; got.IPAddress != "172.17.0.2" || got.Gateway != "172.17.0.1" {
			t.Errorf("connected network = %+v", got)
		}
		if got := detached.Networks[0]; got.IPAddress != "" || got.Gateway != "" {
			t.Errorf("detached network = %+v, want empty addresses", got)
		}

		wantPort := PortMapping{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}
		if len(connected.Ports) != 1 || connected.Ports[0] != wantPort {
			t.Errorf("connected ports = %+v, want [%+v]", connected.Ports, wantPort)
		}
	})
}

func TestContainerServiceRun_SendsPorts(t *testing.T) {
	t.Parallel()

	var body struct {
		ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		HostConfig   struct {
			PortBindings map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"PortBindings"`
		} `json:"HostConfig"`
	}

	cli := newTestEngineClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/start") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("failed to decode create request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"new"}`))
	})

	id, err := (&containerService{cli: cli}).Run(
		context.Background(),
		Image{Repo: "nginx", Tag: "latest"},
		RunOptions{Ports: []string{"8080:80"}},
	)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if id != "new" {
		t.Errorf("Run() = %q, want %q", id, "new")
	}
	if _, ok := body.ExposedPorts["80/tcp"]; !ok {
		t.Errorf("ExposedPorts = %v, want 80/tcp", body.ExposedPorts)
	}

	bindings := body.HostConfig.PortBindings["80/tcp"]
	if len(bindings) != 1 || bindings[0].HostIP != "0.0.0.0" || bindings[0].HostPort != "8080" {
		t.Errorf("PortBindings = %+v", body.HostConfig.PortBindings)
	}
}

func TestContainerServiceRun_RejectsInvalidPort(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, fakeEngine(t, nil))
	_, err := (&containerService{cli: cli}).Run(
		context.Background(),
		Image{Repo: "nginx", Tag: "latest"},
		RunOptions{Ports: []string{"8080:http"}},
	)
	if err == nil {
		t.Fatal("Run() error = nil, want invalid port error")
	}
}

func TestImageServiceList(t *testing.T) {
	t.Parallel()

	forEachDiskUsageVersion(t, func(t *testing.T, version string) {
		t.Helper()

		cli := newTestEngineClientWithVersion(t, version, fakeEngine(t, map[string]any{
			"/system/df": diskUsage{
				images: []map[string]any{{"Id": "img", "Containers": 3}},
			}.response(version),
			"/images/img/json": map[string]any{
				"Id":       "img",
				"RepoTags": []string{"nginx:latest"},
				"Created":  testCreated,
				"Size":     42,
			},
		}))

		images, err := (&imageService{cli: cli}).List(context.Background())
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if len(images) != 1 {
			t.Fatalf("List() returned %d images, want 1", len(images))
		}
		if got := images[0]; got.Name() != "nginx:latest" || got.Containers != 3 || got.Size != 42 {
			t.Errorf("unexpected image: %+v", got)
		}
	})
}

func TestImageServicePull_SendsPlatform(t *testing.T) {
	t.Parallel()

	for _, platform := range []string{"", "linux/amd64", "linux/arm/v7"} {
		t.Run(platform, func(t *testing.T) {
			t.Parallel()

			var got string
			cli := newTestEngineClient(t, func(_ http.ResponseWriter, r *http.Request) {
				got = r.URL.Query().Get("platform")
			})

			if err := (&imageService{cli: cli}).Pull(context.Background(), "nginx:latest", platform); err != nil {
				t.Fatalf("Pull() error = %v", err)
			}
			if got != platform {
				t.Errorf("platform = %q, want %q", got, platform)
			}
		})
	}
}

func TestVolumeServiceList(t *testing.T) {
	t.Parallel()

	forEachDiskUsageVersion(t, func(t *testing.T, version string) {
		t.Helper()

		cli := newTestEngineClientWithVersion(t, version, fakeEngine(t, map[string]any{
			"/system/df": diskUsage{
				volumes: []map[string]any{{
					"Name":       "data",
					"Driver":     "local",
					"Mountpoint": "/data",
					"UsageData":  map[string]any{"Size": 10, "RefCount": 2},
				}},
			}.response(version),
		}))

		volumes, err := (&volumeService{cli: cli}).List(context.Background())
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}

		want := Volume{Name: "data", Driver: "local", MountPath: "/data", Size: 10, UsedCount: 2}
		if len(volumes) != 1 || volumes[0] != want {
			t.Errorf("List() = %+v, want [%+v]", volumes, want)
		}
	})
}

func TestNetworkServiceList(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, fakeEngine(t, map[string]any{
		"/networks": []map[string]any{{"Id": "bridge", "Name": "bridge"}, {"Id": "host", "Name": "host"}},
		"/networks/bridge": map[string]any{
			"Id": "bridge",
			"IPAM": map[string]any{
				"Config": []map[string]any{{"Subnet": "172.17.0.0/16", "Gateway": "172.17.0.1"}},
			},
			"Containers": map[string]any{"c1": map[string]any{
				"Name":        "web",
				"MacAddress":  "02:42:ac:11:00:02",
				"IPv4Address": "172.17.0.2/16",
				"IPv6Address": "",
			}},
		},
		"/networks/host": map[string]any{
			"Id": "host",
			// Some drivers report a config entry without any address.
			"IPAM": map[string]any{"Config": []map[string]any{{}}},
			"Containers": map[string]any{"c1": map[string]any{
				"Name":        "agent",
				"MacAddress":  "",
				"IPv4Address": "",
				"IPv6Address": "",
			}},
		},
	}))

	networks, err := (&networkService{cli: cli}).List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(networks) != 2 {
		t.Fatalf("List() returned %d networks, want 2", len(networks))
	}

	bridge, host := networks[0], networks[1]
	if want := (NetworkIPAM{Subnet: "172.17.0.0/16", Gateway: "172.17.0.1"}); bridge.IPAM != want {
		t.Errorf("bridge IPAM = %+v, want %+v", bridge.IPAM, want)
	}
	wantContainer := NetworkContainer{Name: "web", IPv4Address: "172.17.0.2/16", MacAddress: "02:42:ac:11:00:02"}
	if len(bridge.ConnectedContainers) != 1 || bridge.ConnectedContainers[0] != wantContainer {
		t.Errorf("bridge containers = %+v, want [%+v]", bridge.ConnectedContainers, wantContainer)
	}
	if want := (NetworkIPAM{}); host.IPAM != want {
		t.Errorf("host IPAM = %+v, want empty", host.IPAM)
	}
	if want := (NetworkContainer{Name: "agent"}); len(host.ConnectedContainers) != 1 ||
		host.ConnectedContainers[0] != want {
		t.Errorf("host containers = %+v, want [%+v]", host.ConnectedContainers, want)
	}
}

func TestDockerClientInfo(t *testing.T) {
	t.Parallel()

	forEachDiskUsageVersion(t, func(t *testing.T, version string) {
		t.Helper()

		cli := newTestEngineClientWithVersion(t, version, fakeEngine(t, map[string]any{
			"/info": map[string]any{"ServerVersion": "29.0.0", "NCPU": 4},
			"/system/df": diskUsage{
				layersSize: 100,
				images:     []map[string]any{{"Id": "img", "Size": 70}, {"Id": "img2", "Size": 50}},
				containers: []map[string]any{{"Id": "c1", "SizeRw": 1, "SizeRootFs": 30}},
				volumes: []map[string]any{
					{"Name": "data", "UsageData": map[string]any{"Size": 10, "RefCount": 1}},
					{"Name": "unknown"},
				},
			}.response(version),
		}))

		info, err := (&dockerClient{cli: cli}).Info(context.Background())
		if err != nil {
			t.Fatalf("Info() error = %v", err)
		}

		want := DiskUsage{LayerSize: 100, ImagesSize: 120, VolumesSize: 10, ContainersSize: 30}
		if info.DiskUsage != want {
			t.Errorf("DiskUsage = %+v, want %+v", info.DiskUsage, want)
		}
		if info.DockerVersion != "29.0.0" || info.CPUs != 4 {
			t.Errorf("unexpected info: %+v", info)
		}
	})
}

func TestContainerServiceExec_SendsConsoleSizeAsHeightWidth(t *testing.T) {
	t.Parallel()

	var got struct {
		ConsoleSize [2]uint `json:"ConsoleSize"`
	}
	cli := newTestEngineClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/exec") {
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("failed to decode exec request: %v", err)
			}
		}
		// Stop before attaching, which needs a hijacked connection.
		w.WriteHeader(http.StatusInternalServerError)
	})

	if _, err := (&containerService{cli: cli}).Exec(context.Background(), "id", 120, 40); err == nil {
		t.Fatal("Exec() error = nil, want the fake engine error")
	}
	if want := [2]uint{40, 120}; got.ConsoleSize != want {
		t.Errorf("ConsoleSize = %v, want [height width] %v", got.ConsoleSize, want)
	}
}
