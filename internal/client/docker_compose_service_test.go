package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	containerapi "github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

// recordingRunner captures the commands a composeProjectService runs instead
// of executing them.
type recordingRunner struct {
	cmds   []*exec.Cmd
	output []byte
	err    error
}

func (r *recordingRunner) run(cmd *exec.Cmd) ([]byte, error) {
	r.cmds = append(r.cmds, cmd)
	return r.output, r.err
}

// lastArgs returns the argv of the last command run, without argv[0].
func (r *recordingRunner) lastArgs(t *testing.T) []string {
	t.Helper()
	if len(r.cmds) == 0 {
		t.Fatal("expected a command to run")
	}
	return r.cmds[len(r.cmds)-1].Args[1:]
}

func newTestEngineClient(t *testing.T, handler http.HandlerFunc) *dockerclient.Client {
	t.Helper()
	return newTestEngineClientWithVersion(t, legacyDiskUsageVersion, handler)
}

func newTestEngineClientWithVersion(t *testing.T, version string, handler http.HandlerFunc) *dockerclient.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	cli, err := dockerclient.New(
		dockerclient.WithHost(server.URL),
		dockerclient.WithHTTPClient(server.Client()),
		dockerclient.WithAPIVersion(version),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	t.Cleanup(func() {
		_ = cli.Close()
	})

	return cli
}

// emptyContainerList answers every engine request with no containers.
func emptyContainerList(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode([]containerapi.Summary{}); err != nil {
			t.Errorf("failed to encode response: %v", err)
		}
	}
}

func newTestComposeService(
	t *testing.T,
	cli *dockerclient.Client,
	host string,
) (*composeProjectService, *recordingRunner) {
	t.Helper()
	runner := &recordingRunner{}
	service := newComposeProjectService(config.DockerConfig{Host: host}, cli)
	service.run = runner.run
	return service, runner
}

func TestComposeProjectServiceList_FiltersComposeContainers(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		gotFilters, err := url.QueryUnescape(r.URL.Query().Get("filters"))
		if err != nil {
			t.Fatalf("failed to decode filters: %v", err)
		}

		if !strings.Contains(gotFilters, composeProjectLabel) {
			t.Fatalf("expected compose label filter, got %q", gotFilters)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode([]containerapi.Summary{}); err != nil {
			t.Fatalf("failed to encode response: %v", err)
		}
	})

	service, _ := newTestComposeService(t, cli, "")

	projects, err := service.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(projects) != 0 {
		t.Fatalf("List() returned %d projects, want 0", len(projects))
	}
}

func TestComposeProjectServiceList_GroupsByComposeIdentity(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		containers := []containerapi.Summary{
			{
				ID:    "ctr-1",
				Names: []string{"/api-1"},
				Image: "nginx:latest",
				State: "running",
				Labels: map[string]string{
					composeProjectLabel:         "web",
					composeWorkingDirLabel:      "/tmp/project-a",
					composeConfigFilesLabel:     "/tmp/project-a/compose.yml",
					composeEnvironmentFileLabel: "/tmp/project-a/.env",
					composeServiceLabel:         "api",
				},
			},
			{
				ID:    "ctr-2",
				Names: []string{"/api-1"},
				Image: "nginx:stable",
				State: "exited",
				Labels: map[string]string{
					composeProjectLabel:         "web",
					composeWorkingDirLabel:      "/tmp/project-b",
					composeConfigFilesLabel:     "/tmp/project-b/compose.yml",
					composeEnvironmentFileLabel: "/tmp/project-b/.env",
					composeServiceLabel:         "api",
				},
			},
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(containers); err != nil {
			t.Fatalf("failed to encode response: %v", err)
		}
	})

	service, _ := newTestComposeService(t, cli, "")

	projects, err := service.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(projects) != 2 {
		t.Fatalf("List() returned %d projects, want 2", len(projects))
	}

	if projects[0].EnvironmentFiles == "" || projects[1].EnvironmentFiles == "" {
		t.Fatalf("expected environment files to be captured, got %+v", projects)
	}
}

func TestComposeProjectServiceStart_ErrorsOnAmbiguousProjectName(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		gotFilters, err := url.QueryUnescape(r.URL.Query().Get("filters"))
		if err != nil {
			t.Fatalf("failed to decode filters: %v", err)
		}
		if !strings.Contains(gotFilters, composeProjectLabel+"=web") {
			t.Fatalf("expected project-name label filter, got %q", gotFilters)
		}

		containers := []containerapi.Summary{
			{
				ID:    "ctr-1",
				Names: []string{"/api-1"},
				State: "running",
				Labels: map[string]string{
					composeProjectLabel:     "web",
					composeWorkingDirLabel:  "/tmp/project-a",
					composeConfigFilesLabel: "/tmp/project-a/compose.yml",
				},
			},
			{
				ID:    "ctr-2",
				Names: []string{"/api-1"},
				State: "running",
				Labels: map[string]string{
					composeProjectLabel:     "web",
					composeWorkingDirLabel:  "/tmp/project-b",
					composeConfigFilesLabel: "/tmp/project-b/compose.yml",
				},
			},
		}

		w.Header().Set("Content-Type", "application/json")
		if err = json.NewEncoder(w).Encode(containers); err != nil {
			t.Fatalf("failed to encode response: %v", err)
		}
	})

	service, _ := newTestComposeService(t, cli, "")

	err := service.Start(context.Background(), ComposeProject{
		Name:        "web",
		WorkingDir:  "/tmp/project-a",
		ConfigFiles: "/tmp/project-a/compose.yml",
	}, ComposeStartOptions{})
	if !errors.Is(err, ErrComposeProjectNameAmbiguous) {
		t.Fatalf("expected ambiguous project error, got %v", err)
	}
}

func TestCheckSSHTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "host only", input: "ssh://myhost", want: "ssh://myhost"},
		{name: "user and host", input: "ssh://alice@myhost", want: "ssh://alice@myhost"},
		{name: "user host port", input: "ssh://alice@myhost:2222", want: "ssh://alice@myhost:2222"},
		{name: "non-ssh url", input: "tcp://myhost:2375", want: ""},
		{name: "unix socket", input: "unix:///var/run/docker.sock", want: ""},
		{name: "empty", input: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := checkSSHTarget(tc.input)
			if got != tc.want {
				t.Fatalf("checkSSHTarget(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestComposeProjectServiceUp_BuildsCommandFromLabels(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(t, newTestEngineClient(t, emptyContainerList(t)), "")

	project := ComposeProject{
		Name:             "web",
		WorkingDir:       "/srv/web",
		ConfigFiles:      "/srv/web/compose.yml,/srv/web/compose.override.yml",
		EnvironmentFiles: "/srv/web/.env",
	}
	opts := ComposeUpOptions{Build: true, RemoveOrphans: true, Wait: true}
	if err := service.Up(context.Background(), project, opts); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	cmd := runner.cmds[0]
	if cmd.Args[0] != "docker" {
		t.Fatalf("command = %q, want docker", cmd.Args[0])
	}

	want := []string{
		"compose", "--ansi", "never",
		"-p", "web",
		"--project-directory", "/srv/web",
		"-f", "/srv/web/compose.yml",
		"-f", "/srv/web/compose.override.yml",
		"--env-file", "/srv/web/.env",
		"up", "--detach", "--yes", "--build", "--remove-orphans", "--wait",
	}
	if got := runner.lastArgs(t); !slices.Equal(got, want) {
		t.Fatalf("args = %q\nwant   %q", got, want)
	}
}

func TestComposeProjectServiceUp_ErrorsWithoutConfigFiles(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(t, newTestEngineClient(t, emptyContainerList(t)), "")

	err := service.Up(context.Background(), ComposeProject{Name: "web"}, ComposeUpOptions{})
	if err == nil {
		t.Fatal("expected Up() to fail without config files")
	}
	if len(runner.cmds) != 0 {
		t.Fatalf("expected no command to run, ran %d", len(runner.cmds))
	}
}

func TestComposeProjectService_ProjectNameActions(t *testing.T) {
	t.Parallel()

	timeout := 7 * time.Second
	project := ComposeProject{Name: "web", WorkingDir: "/srv/web", ConfigFiles: "/srv/web/compose.yml"}
	prefix := []string{"compose", "--ansi", "never", "-p", "web"}

	tests := []struct {
		name   string
		action func(context.Context, *composeProjectService) error
		want   []string
	}{
		{
			name: "down",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Down(ctx, project, ComposeDownOptions{})
			},
			want: []string{"down"},
		},
		{
			name: "down with options",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Down(ctx, project, ComposeDownOptions{RemoveOrphans: true, Volumes: true, Images: "local"})
			},
			want: []string{"down", "--remove-orphans", "--volumes", "--rmi", "local"},
		},
		{
			name: "start",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Start(ctx, project, ComposeStartOptions{})
			},
			want: []string{"start"},
		},
		{
			name: "stop",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Stop(ctx, project, ComposeStopOptions{})
			},
			want: []string{"stop"},
		},
		{
			name: "stop with timeout",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Stop(ctx, project, ComposeStopOptions{Timeout: &timeout})
			},
			want: []string{"stop", "--timeout", "7"},
		},
		{
			name: "restart with options",
			action: func(ctx context.Context, s *composeProjectService) error {
				return s.Restart(ctx, project, ComposeRestartOptions{Timeout: &timeout, NoDeps: true})
			},
			want: []string{"restart", "--timeout", "7", "--no-deps"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service, runner := newTestComposeService(t, newTestEngineClient(t, emptyContainerList(t)), "")
			if err := tc.action(context.Background(), service); err != nil {
				t.Fatalf("action error = %v", err)
			}

			want := append(slices.Clone(prefix), tc.want...)
			if got := runner.lastArgs(t); !slices.Equal(got, want) {
				t.Fatalf("args = %q\nwant   %q", got, want)
			}
		})
	}
}

func TestComposeProjectService_SetsDockerHostForConfiguredHost(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(
		t,
		newTestEngineClient(t, emptyContainerList(t)),
		"tcp://10.0.0.5:2375",
	)

	if err := service.Start(context.Background(), ComposeProject{Name: "web"}, ComposeStartOptions{}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	cmd := runner.cmds[0]
	if !slices.Contains(cmd.Env, "DOCKER_HOST=tcp://10.0.0.5:2375") {
		t.Fatalf("expected DOCKER_HOST in env, got %q", cmd.Env)
	}
	if cmd.Dir == "" {
		t.Fatal("expected command to run from a neutral directory")
	}
}

func TestComposeProjectService_LocalCommandUsesScrubbedEnvironment(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(t, newTestEngineClient(t, emptyContainerList(t)), "")

	if err := service.Start(context.Background(), ComposeProject{Name: "web"}, ComposeStartOptions{}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if got, want := runner.cmds[0].Env, composeEnv(os.Environ(), ""); !slices.Equal(got, want) {
		t.Fatalf("command env = %q\nwant          %q", got, want)
	}
}

func TestComposeEnv(t *testing.T) {
	t.Parallel()

	environ := []string{
		"HOME=/home/me",
		"COMPOSE_FILE=/elsewhere/compose.yml",
		"COMPOSE_PROJECT_NAME=other",
		"COMPOSE_PROFILES=debug",
		"COMPOSE_ENV_FILES=/elsewhere/.env",
		"COMPOSE_PARALLEL_LIMIT=4",
		"DOCKER_CONTEXT=orbstack",
	}

	tests := []struct {
		name string
		host string
		want []string
	}{
		{
			name: "drops compose selection overrides",
			want: []string{"HOME=/home/me", "COMPOSE_PARALLEL_LIMIT=4", "DOCKER_CONTEXT=orbstack"},
		},
		{
			name: "adds DOCKER_HOST for a configured host",
			host: "tcp://10.0.0.5:2375",
			want: []string{
				"HOME=/home/me", "COMPOSE_PARALLEL_LIMIT=4", "DOCKER_CONTEXT=orbstack",
				"DOCKER_HOST=tcp://10.0.0.5:2375",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := composeEnv(environ, tc.host); !slices.Equal(got, tc.want) {
				t.Fatalf("composeEnv() = %q\nwant         %q", got, tc.want)
			}
		})
	}
}

func TestComposeProjectService_RunsOverSSHForSSHHost(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(
		t,
		newTestEngineClient(t, emptyContainerList(t)),
		"ssh://alice@myhost:2222",
	)

	project := ComposeProject{
		Name:        "web",
		WorkingDir:  "/srv/it's web",
		ConfigFiles: "/srv/it's web/compose.yml",
	}
	if err := service.Up(context.Background(), project, ComposeUpOptions{}); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	cmd := runner.cmds[0]
	if cmd.Args[0] != "ssh" {
		t.Fatalf("command = %q, want ssh", cmd.Args[0])
	}

	want := []string{
		"-T", "-o", "BatchMode=yes", "--", "ssh://alice@myhost:2222",
		"cd / && env -u COMPOSE_FILE -u COMPOSE_PROJECT_NAME -u COMPOSE_PROFILES -u COMPOSE_ENV_FILES " +
			"docker 'compose' '--ansi' 'never' '-p' 'web' " +
			`'--project-directory' '/srv/it'\''s web' '-f' '/srv/it'\''s web/compose.yml' ` +
			"'up' '--detach' '--yes'",
	}
	if got := runner.lastArgs(t); !slices.Equal(got, want) {
		t.Fatalf("args = %q\nwant   %q", got, want)
	}
}

func TestComposeProjectService_ErrorIncludesComposeOutput(t *testing.T) {
	t.Parallel()

	service, runner := newTestComposeService(t, newTestEngineClient(t, emptyContainerList(t)), "")
	runner.err = errors.New("exit status 1")
	runner.output = []byte("pulling web\nno such service: web\n")

	err := service.Start(context.Background(), ComposeProject{Name: "web"}, ComposeStartOptions{})
	if err == nil {
		t.Fatal("expected Start() to fail")
	}
	if !errors.Is(err, runner.err) {
		t.Fatalf("expected wrapped runner error, got %v", err)
	}

	want := "docker compose start: exit status 1: no such service: web"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

func TestComposeProjectService_AmbiguousProjectRunsNothing(t *testing.T) {
	t.Parallel()

	cli := newTestEngineClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		containers := []containerapi.Summary{{
			ID:     "ctr-1",
			Labels: map[string]string{composeProjectLabel: "web", composeWorkingDirLabel: "/elsewhere"},
		}}
		if err := json.NewEncoder(w).Encode(containers); err != nil {
			t.Errorf("failed to encode response: %v", err)
		}
	})
	service, runner := newTestComposeService(t, cli, "")

	err := service.Down(context.Background(), ComposeProject{Name: "web", WorkingDir: "/srv/web"}, ComposeDownOptions{})
	if !errors.Is(err, ErrComposeProjectNameAmbiguous) {
		t.Fatalf("expected ambiguous project error, got %v", err)
	}
	if len(runner.cmds) != 0 {
		t.Fatalf("expected no command to run, ran %d", len(runner.cmds))
	}
}

func TestComposeSubcommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"-p", "web", "down", "--volumes"}, want: "down"},
		{args: []string{"-p", "web", "--project-directory", "/srv", "-f", "a.yml", "up"}, want: "up"},
		{args: []string{"-p", "web"}, want: ""},
	}

	for _, tc := range tests {
		if got := composeSubcommand(tc.args); got != tc.want {
			t.Errorf("composeSubcommand(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}
