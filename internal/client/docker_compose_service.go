package client

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	containerapi "github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	"github.com/GustavoCaso/docker-dash/internal/config"
)

var ErrComposeProjectNameAmbiguous = errors.New("compose project name is ambiguous")

// Labels Docker Compose sets on every container it manages.
const (
	composeProjectLabel         = "com.docker.compose.project"
	composeServiceLabel         = "com.docker.compose.service"
	composeWorkingDirLabel      = "com.docker.compose.project.working_dir"
	composeConfigFilesLabel     = "com.docker.compose.project.config_files"
	composeEnvironmentFileLabel = "com.docker.compose.project.environment_file"
)

// commandRunner runs cmd and returns its combined stdout and stderr.
type commandRunner func(cmd *exec.Cmd) ([]byte, error)

func runCombined(cmd *exec.Cmd) ([]byte, error) {
	return cmd.CombinedOutput()
}

// composeProjectService discovers Compose projects from container labels and
// runs project actions through the `docker compose` CLI. For ssh:// hosts the
// CLI runs on the remote host, where the project's compose files live.
type composeProjectService struct {
	engineClient *dockerclient.Client
	// host is the configured daemon URL; empty means use the environment.
	host string
	// sshTarget is non-empty when host is an ssh:// URL.
	sshTarget string
	run       commandRunner
}

type composeProjectKey struct {
	name             string
	workingDir       string
	configFiles      string
	environmentFiles string
}

func newComposeProjectService(cfg config.DockerConfig, engineClient *dockerclient.Client) *composeProjectService {
	return &composeProjectService{
		engineClient: engineClient,
		host:         cfg.Host,
		sshTarget:    checkSSHTarget(cfg.Host),
		run:          runCombined,
	}
}

// List loads only Compose-managed containers and aggregates them into
// ComposeProject entries.
func (s *composeProjectService) List(ctx context.Context) ([]ComposeProject, error) {
	log.Printf("[compose] List")
	containers, err := s.listComposeContainers(ctx, "")
	if err != nil {
		return nil, err
	}

	projectMap := make(map[composeProjectKey]*ComposeProject)
	projectOrder := []composeProjectKey{}

	for _, c := range containers {
		key := projectKeyFromLabels(c.Labels)

		proj, exists := projectMap[key]
		if !exists {
			proj = &ComposeProject{
				Name:             key.name,
				WorkingDir:       key.workingDir,
				ConfigFiles:      key.configFiles,
				EnvironmentFiles: key.environmentFiles,
			}
			projectMap[key] = proj
			projectOrder = append(projectOrder, key)
		}

		serviceName := c.Labels[composeServiceLabel]
		if serviceName == "" {
			serviceName = firstContainerName(c.Names)
		}

		proj.Services = append(proj.Services, ComposeServiceInfo{
			Name:  serviceName,
			State: string(c.State),
			Image: c.Image,
		})
	}

	projects := make([]ComposeProject, 0, len(projectOrder))
	for _, key := range projectOrder {
		projects = append(projects, *projectMap[key])
	}

	log.Printf("[compose] List: found %d projects", len(projects))
	return projects, nil
}

func (s *composeProjectService) Up(ctx context.Context, project ComposeProject, opts ComposeUpOptions) error {
	if err := s.ensureProjectNameUnique(ctx, project); err != nil {
		return err
	}

	configPaths := splitLabelValues(project.ConfigFiles)
	if len(configPaths) == 0 {
		return fmt.Errorf("compose project %q has no config files label", project.Name)
	}

	args := []string{"-p", project.Name}
	if project.WorkingDir != "" {
		args = append(args, "--project-directory", project.WorkingDir)
	}
	for _, path := range configPaths {
		args = append(args, "-f", path)
	}
	for _, path := range splitLabelValues(project.EnvironmentFiles) {
		args = append(args, "--env-file", path)
	}

	args = append(args, "up", "--detach", "--yes")
	if opts.Build {
		args = append(args, "--build")
	}
	if opts.RemoveOrphans {
		args = append(args, "--remove-orphans")
	}
	if opts.Wait {
		args = append(args, "--wait")
	}

	return s.compose(ctx, args...)
}

func (s *composeProjectService) Down(ctx context.Context, project ComposeProject, opts ComposeDownOptions) error {
	if err := s.ensureProjectNameUnique(ctx, project); err != nil {
		return err
	}

	args := []string{"-p", project.Name, "down"}
	if opts.RemoveOrphans {
		args = append(args, "--remove-orphans")
	}
	if opts.Volumes {
		args = append(args, "--volumes")
	}
	if opts.Images != "" {
		args = append(args, "--rmi", opts.Images)
	}

	return s.compose(ctx, args...)
}

func (s *composeProjectService) Start(ctx context.Context, project ComposeProject, _ ComposeStartOptions) error {
	if err := s.ensureProjectNameUnique(ctx, project); err != nil {
		return err
	}

	return s.compose(ctx, "-p", project.Name, "start")
}

func (s *composeProjectService) Stop(ctx context.Context, project ComposeProject, opts ComposeStopOptions) error {
	if err := s.ensureProjectNameUnique(ctx, project); err != nil {
		return err
	}

	args := []string{"-p", project.Name, "stop"}
	args = appendTimeout(args, opts.Timeout)

	return s.compose(ctx, args...)
}

func (s *composeProjectService) Restart(
	ctx context.Context,
	project ComposeProject,
	opts ComposeRestartOptions,
) error {
	if err := s.ensureProjectNameUnique(ctx, project); err != nil {
		return err
	}

	args := []string{"-p", project.Name, "restart"}
	args = appendTimeout(args, opts.Timeout)
	if opts.NoDeps {
		args = append(args, "--no-deps")
	}

	return s.compose(ctx, args...)
}

func appendTimeout(args []string, timeout *time.Duration) []string {
	if timeout == nil {
		return args
	}

	return append(args, "--timeout", strconv.Itoa(int(timeout.Seconds())))
}

// compose runs `docker compose <args>` against the configured daemon.
func (s *composeProjectService) compose(ctx context.Context, args ...string) error {
	cmd := s.composeCmd(ctx, args)
	log.Printf("[compose] exec: %s", strings.Join(cmd.Args, " "))

	output, err := s.run(cmd)
	if err != nil {
		// The error banner only has room for one line; keep the full output
		// in the debug log.
		log.Printf("[compose] exec failed: %v\n%s", err, output)
		if detail := lastOutputLine(output); detail != "" {
			return fmt.Errorf("docker compose %s: %w: %s", composeSubcommand(args), err, detail)
		}
		return fmt.Errorf("docker compose %s: %w", composeSubcommand(args), err)
	}

	return nil
}

// composeEnvOverrides are the variables the docker compose CLI reads to pick
// compose files, project name, profiles and env files. Every action derives
// those from container labels, so values exported in the user's shell must not
// leak in (e.g. COMPOSE_PROFILES starting extra services on `up`, or
// COMPOSE_ENV_FILES replacing the project's .env).
var composeEnvOverrides = []string{ //nolint:gochecknoglobals // read-only list
	"COMPOSE_FILE",
	"COMPOSE_PROJECT_NAME",
	"COMPOSE_PROFILES",
	"COMPOSE_ENV_FILES",
}

// composeCmd builds the command for `docker compose <args>`.
//
// Commands run from a neutral directory: actions that only name the project
// (down, start, ...) would otherwise pick up a compose file found in the
// current directory or its parents.
func (s *composeProjectService) composeCmd(ctx context.Context, args []string) *exec.Cmd {
	composeArgs := append([]string{"compose", "--ansi", "never"}, args...)

	if s.sshTarget != "" {
		remote := []string{"env"}
		for _, name := range composeEnvOverrides {
			remote = append(remote, "-u", name)
		}
		remote = append(remote, "docker")
		for _, arg := range composeArgs {
			remote = append(remote, shellQuote(arg))
		}
		// BatchMode stops ssh from prompting for a password or host key on the
		// terminal the TUI owns; it fails with an error instead.
		//nolint:gosec // the target comes from the user's config; the remote command is shell-quoted
		return exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "--", s.sshTarget,
			"cd / && "+strings.Join(remote, " "))
	}

	cmd := exec.CommandContext(ctx, "docker", composeArgs...)
	cmd.Dir = os.TempDir()
	cmd.Env = composeEnv(os.Environ(), s.host)

	return cmd
}

// composeEnv returns environ without composeEnvOverrides, plus DOCKER_HOST
// when host is set.
func composeEnv(environ []string, host string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(composeEnvOverrides, name) {
			env = append(env, kv)
		}
	}

	if host != "" {
		env = append(env, "DOCKER_HOST="+host)
	}

	return env
}

// composeSubcommand returns the compose subcommand in args (e.g. "up") for
// error messages.
func composeSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			i++ // skip the flag's value
			continue
		}
		return args[i]
	}

	return ""
}

// lastOutputLine returns the last non-empty line of output, which is where
// docker compose reports the reason it failed.
func lastOutputLine(output []byte) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *composeProjectService) ensureProjectNameUnique(ctx context.Context, project ComposeProject) error {
	containers, err := s.listComposeContainers(ctx, project.Name)
	if err != nil {
		return err
	}

	targetKey := composeProjectKey{
		name:             project.Name,
		workingDir:       project.WorkingDir,
		configFiles:      project.ConfigFiles,
		environmentFiles: project.EnvironmentFiles,
	}

	for _, existing := range containers {
		if projectKeyFromLabels(existing.Labels) != targetKey {
			return fmt.Errorf("%w: %s", ErrComposeProjectNameAmbiguous, project.Name)
		}
	}

	return nil
}

func projectKeyFromLabels(labels map[string]string) composeProjectKey {
	return composeProjectKey{
		name:             labels[composeProjectLabel],
		workingDir:       labels[composeWorkingDirLabel],
		configFiles:      labels[composeConfigFilesLabel],
		environmentFiles: labels[composeEnvironmentFileLabel],
	}
}

func (s *composeProjectService) listComposeContainers(
	ctx context.Context,
	projectName string,
) ([]containerapi.Summary, error) {
	filterArgs := dockerclient.Filters{}.Add("label", composeProjectLabel)
	if projectName != "" {
		filterArgs.Add("label", fmt.Sprintf("%s=%s", composeProjectLabel, projectName))
	}

	result, err := s.engineClient.ContainerList(ctx, dockerclient.ContainerListOptions{
		All:     true,
		Filters: filterArgs,
	})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func splitLabelValues(values string) []string {
	if values == "" {
		return nil
	}

	parts := strings.Split(values, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}

	return result
}

func firstContainerName(names []string) string {
	if len(names) == 0 {
		return ""
	}

	if len(names[0]) > 0 && names[0][0] == '/' {
		return names[0][1:]
	}

	return names[0]
}

func checkSSHTarget(host string) string {
	if isSSHHost(host) {
		return host
	}

	return ""
}
