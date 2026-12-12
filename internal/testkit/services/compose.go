package services

import (
	"fmt"
	"math/rand"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	testcontainers "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"goforj.dev/internal/testkit"
	"goforj.dev/str/v3"
	"gopkg.in/yaml.v3"
)

var (
	renderedComposePortsMu   sync.Mutex
	renderedComposePortsUsed = map[int]struct{}{}
	renderedComposePortSeed  atomic.Uint64
)

// RenderedComposeStack tracks the services started for one rendered-project test.
type RenderedComposeStack struct {
	projectDir string
	services   map[string]*StartedContainer
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	Image        string            `yaml:"image"`
	Build        *composeBuild     `yaml:"build"`
	Ports        []string          `yaml:"ports"`
	Environment  composeEnvEntries `yaml:"environment"`
	Profiles     []string          `yaml:"profiles"`
	RenderedTest *bool             `yaml:"x-forj-test"`
}

type composeBuild struct {
	Context    string           `yaml:"context"`
	Dockerfile string           `yaml:"dockerfile"`
	Args       composeKeyValues `yaml:"args"`
}

type composeResolvedPort struct {
	Container nat.Port
	Binding   nat.PortBinding
}

type composeEnvEntries map[string]string

// UnmarshalYAML centralizes unmarshal yaml behavior so callers follow the same contract.
func (e *composeEnvEntries) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		*e = nil
		return nil
	}
	switch value.Kind {
	case yaml.MappingNode:
		var m map[string]string
		if err := value.Decode(&m); err != nil {
			return err
		}
		*e = m
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := value.Decode(&items); err != nil {
			return err
		}
		m := make(map[string]string, len(items))
		for _, item := range items {
			key, rawValue, ok := strings.Cut(item, "=")
			if !ok {
				m[strings.TrimSpace(item)] = ""
				continue
			}
			m[strings.TrimSpace(key)] = strings.TrimSpace(rawValue)
		}
		*e = m
		return nil
	default:
		return fmt.Errorf("unsupported compose environment node kind %d", value.Kind)
	}
}

type composeKeyValues map[string]string

// UnmarshalYAML centralizes unmarshal yaml behavior so callers follow the same contract.
func (kv *composeKeyValues) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		*kv = nil
		return nil
	}
	switch value.Kind {
	case yaml.MappingNode:
		var m map[string]string
		if err := value.Decode(&m); err != nil {
			return err
		}
		*kv = m
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := value.Decode(&items); err != nil {
			return err
		}
		m := make(map[string]string, len(items))
		for _, item := range items {
			key, rawValue, ok := strings.Cut(item, "=")
			if !ok {
				m[strings.TrimSpace(item)] = ""
				continue
			}
			m[strings.TrimSpace(key)] = strings.TrimSpace(rawValue)
		}
		*kv = m
		return nil
	default:
		return fmt.Errorf("unsupported compose key/value node kind %d", value.Kind)
	}
}

// StartRenderedComposeServices centralizes start rendered compose services behavior so callers follow the same contract.
func StartRenderedComposeServices(projectDir string, logf testkit.Logf) (*RenderedComposeStack, error) {
	if err := prepareRenderedComposeTestEnv(projectDir); err != nil {
		return nil, err
	}
	model, err := loadRenderedCompose(projectDir)
	if err != nil {
		if os.IsNotExist(err) {
			return &RenderedComposeStack{
				projectDir: projectDir,
				services:   map[string]*StartedContainer{},
			}, nil
		}
		return nil, err
	}
	stack := &RenderedComposeStack{
		projectDir: projectDir,
		services:   make(map[string]*StartedContainer, len(model.Services)),
	}
	startedNames := make([]string, 0, len(model.Services))
	for name, service := range model.Services {
		if !composeServiceEnabledForRenderedTests(service) {
			continue
		}
		startedNames = append(startedNames, name)
	}
	sort.Strings(startedNames)
	for _, name := range startedNames {
		started, err := startComposeService(logf, projectDir, name, model.Services[name])
		if err != nil {
			stack.Stop()
			return nil, err
		}
		stack.services[name] = started
	}
	return stack, nil
}

// Stop centralizes stop behavior so callers follow the same contract.
func (s *RenderedComposeStack) Stop() {
	if s == nil {
		return
	}
	names := make([]string, 0, len(s.services))
	for name := range s.services {
		names = append(names, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		if started := s.services[name]; started != nil {
			started.Stop()
		}
	}
}

// Service centralizes service behavior so callers follow the same contract.
func (s *RenderedComposeStack) Service(name string) (*StartedContainer, bool) {
	if s == nil {
		return nil, false
	}
	started, ok := s.services[name]
	return started, ok
}

// EnvOverrides centralizes env overrides behavior so callers follow the same contract.
func (s *RenderedComposeStack) EnvOverrides() map[string]string {
	overrides := map[string]string{}
	if mysql, ok := s.Service("mysql"); ok {
		overrides["DB_HOST"] = normalizeIntegrationHost(mysql.Host)
		overrides["DB_PORT"] = mysql.Port
		overrides["DB_HOST_INTEGRATION"] = normalizeIntegrationHost(mysql.Host)
		overrides["DB_PORT_INTEGRATION"] = mysql.Port
	}
	if postgres, ok := s.Service("postgres"); ok {
		overrides["DB_HOST"] = normalizeIntegrationHost(postgres.Host)
		overrides["DB_PORT"] = postgres.Port
		overrides["DB_HOST_INTEGRATION"] = normalizeIntegrationHost(postgres.Host)
		overrides["DB_PORT_INTEGRATION"] = postgres.Port
	}
	if redis, ok := s.Service("redis"); ok {
		overrides["REDIS_HOST"] = normalizeIntegrationHost(redis.Host)
		overrides["REDIS_PORT"] = redis.Port
	}
	if rustfs, ok := s.Service("rustfs"); ok {
		overrides["STORAGE_ENDPOINT"] = "http://" + net.JoinHostPort(normalizeIntegrationHost(rustfs.Host), rustfs.Port)
	}
	return overrides
}

// normalizeIntegrationHost keeps normalize integration host handling consistent across callers.
func normalizeIntegrationHost(host string) string {
	switch str.Of(host).ToLower().TrimSpace().String() {
	case "":
		return "127.0.0.1"
	default:
		return host
	}
}

// ApplyHostEnvOverrides centralizes apply host env overrides behavior so callers follow the same contract.
func (s *RenderedComposeStack) ApplyHostEnvOverrides(paths []string) error {
	if s == nil || len(paths) == 0 {
		return nil
	}
	overrides := s.EnvOverrides()
	if len(overrides) == 0 {
		return nil
	}
	return testkit.ReplaceOrAppendEnvValues(paths, overrides)
}

// loadRenderedCompose centralizes load rendered compose lookup for the surrounding workflow.
func loadRenderedCompose(projectDir string) (*composeFile, error) {
	model, env, err := readActiveComposeModel(projectDir)
	if err != nil {
		return nil, err
	}
	for name, service := range model.Services {
		model.Services[name] = interpolateComposeService(service, env)
	}
	return model, nil
}

// interpolateComposeService centralizes interpolate compose service behavior so callers follow the same contract.
func interpolateComposeService(service composeService, env map[string]string) composeService {
	service.Image = interpolateComposeValue(service.Image, env)
	for i := range service.Ports {
		service.Ports[i] = interpolateComposeValue(service.Ports[i], env)
	}
	if len(service.Environment) > 0 {
		resolved := make(map[string]string, len(service.Environment))
		for key, value := range service.Environment {
			resolved[key] = interpolateComposeValue(value, env)
		}
		service.Environment = resolved
	}
	if service.Build != nil {
		service.Build.Context = interpolateComposeValue(service.Build.Context, env)
		service.Build.Dockerfile = interpolateComposeValue(service.Build.Dockerfile, env)
		if len(service.Build.Args) > 0 {
			resolved := make(map[string]string, len(service.Build.Args))
			for key, value := range service.Build.Args {
				resolved[key] = interpolateComposeValue(value, env)
			}
			service.Build.Args = resolved
		}
	}
	return service
}

// interpolateComposeValue centralizes interpolate compose value behavior so callers follow the same contract.
func interpolateComposeValue(input string, env map[string]string) string {
	return interpolateComposeValueDepth(input, env, 0)
}

// interpolateComposeValueDepth centralizes interpolate compose value depth behavior so callers follow the same contract.
func interpolateComposeValueDepth(input string, env map[string]string, depth int) string {
	if input == "" {
		return ""
	}
	if depth > 8 {
		return input
	}
	var out strings.Builder
	for i := 0; i < len(input); {
		if input[i] == '$' && i+1 < len(input) && input[i+1] == '{' {
			end := strings.IndexByte(input[i+2:], '}')
			if end >= 0 {
				token := input[i+2 : i+2+end]
				key, fallback, hasFallback := strings.Cut(token, ":-")
				value := env[key]
				if value == "" && hasFallback {
					value = fallback
				}
				out.WriteString(value)
				i += end + 3
				continue
			}
		}
		out.WriteByte(input[i])
		i++
	}
	resolved := out.String()
	if strings.Contains(resolved, "${") && resolved != input {
		return interpolateComposeValueDepth(resolved, env, depth+1)
	}
	return resolved
}

// startComposeService centralizes start compose service behavior so callers follow the same contract.
func startComposeService(logf testkit.Logf, projectDir, name string, service composeService) (*StartedContainer, error) {
	resolvedPort, err := composeServiceContainerPort(service)
	if err != nil {
		return nil, fmt.Errorf("resolve compose service %s port: %w", name, err)
	}
	hostIP := netip.Addr{}
	if resolvedPort.Binding.HostIP != "" {
		hostIP = netip.MustParseAddr(resolvedPort.Binding.HostIP)
	}
	request := testcontainers.ContainerRequest{
		Image:        service.Image,
		Env:          cloneMap(service.Environment),
		ExposedPorts: []string{string(resolvedPort.Container)},
		WaitingFor:   composeServiceWaitStrategy(name, string(resolvedPort.Container)),
		HostConfigModifier: func(hostConfig *container.HostConfig) {
			hostConfig.PortBindings = network.PortMap{
				network.MustParsePort(string(resolvedPort.Container)): []network.PortBinding{{
					HostIP:   hostIP,
					HostPort: resolvedPort.Binding.HostPort,
				}},
			}
		},
	}
	if service.Build != nil {
		request.FromDockerfile = testcontainers.FromDockerfile{
			Context:    filepath.Join(projectDir, service.Build.Context),
			Dockerfile: service.Build.Dockerfile,
			BuildArgs:  stringifyBuildArgs(service.Build.Args),
		}
	}
	readyLabel := strings.ToUpper(name[:1]) + name[1:]
	return StartTestcontainer(logf, request, string(resolvedPort.Container), 60*time.Second, readyLabel)
}

// composeServiceContainerPort centralizes compose service container port behavior so callers follow the same contract.
func composeServiceContainerPort(service composeService) (composeResolvedPort, error) {
	if len(service.Ports) == 0 {
		return composeResolvedPort{}, fmt.Errorf("service does not expose any ports")
	}
	raw := str.Of(service.Ports[0]).TrimSpace().Trim("\"'").String()
	mappings, err := nat.ParsePortSpec(raw)
	if err != nil {
		return composeResolvedPort{}, fmt.Errorf("invalid container port %q: %w", raw, err)
	}
	if len(mappings) == 0 {
		return composeResolvedPort{}, fmt.Errorf("service port %q did not produce any container mappings", raw)
	}
	return composeResolvedPort{
		Container: mappings[0].Port,
		Binding:   mappings[0].Binding,
	}, nil
}

// composeServiceWaitStrategy centralizes compose service wait strategy behavior so callers follow the same contract.
func composeServiceWaitStrategy(name, containerPort string) wait.Strategy {
	switch name {
	case "mysql":
		return wait.ForListeningPort(containerPort).WithStartupTimeout(90 * time.Second)
	case "postgres":
		return wait.ForAll(
			wait.ForListeningPort(containerPort),
			wait.ForLog("database system is ready to accept connections"),
		).WithStartupTimeout(60 * time.Second)
	case "redis":
		return wait.ForAll(
			wait.ForListeningPort(containerPort),
			wait.ForLog("Ready to accept connections"),
		).WithStartupTimeout(60 * time.Second)
	default:
		return wait.ForListeningPort(containerPort).WithStartupTimeout(60 * time.Second)
	}
}

// stringifyBuildArgs centralizes stringify build args behavior so callers follow the same contract.
func stringifyBuildArgs(args map[string]string) map[string]*string {
	if len(args) == 0 {
		return nil
	}
	converted := make(map[string]*string, len(args))
	for key, value := range args {
		valueCopy := value
		converted[key] = &valueCopy
	}
	return converted
}

// cloneMap centralizes clone map behavior so callers follow the same contract.
func cloneMap(source map[string]string) map[string]string {
	if len(source) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

// composeServiceEnabledForRenderedTests keeps standalone tools out of an App dependency harness unless explicitly supported.
func composeServiceEnabledForRenderedTests(service composeService) bool {
	return service.RenderedTest == nil || *service.RenderedTest
}

// prepareRenderedComposeTestEnv centralizes prepare rendered compose test env behavior so callers follow the same contract.
func prepareRenderedComposeTestEnv(projectDir string) error {
	_ = os.Remove(filepath.Join(projectDir, ".env.host"))
	model, _, err := readActiveComposeModel(projectDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	overrides := map[string]string{}
	if _, ok := model.Services["mysql"]; ok {
		port, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate mysql test port: %w", err)
		}
		overrides["DB_HOST"] = "localhost"
		overrides["DB_PORT"] = strconv.Itoa(port)
	}
	if _, ok := model.Services["postgres"]; ok {
		port, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate postgres test port: %w", err)
		}
		overrides["DB_HOST"] = "localhost"
		overrides["DB_PORT"] = strconv.Itoa(port)
	}
	if _, ok := model.Services["redis"]; ok {
		port, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate redis test port: %w", err)
		}
		overrides["REDIS_HOST"] = "localhost"
		overrides["REDIS_PORT"] = strconv.Itoa(port)
	}
	if _, ok := model.Services["rustfs"]; ok {
		port, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate RustFS API test port: %w", err)
		}
		overrides["RUSTFS_API_PORT"] = strconv.Itoa(port)
		overrides["STORAGE_ENDPOINT"] = "http://" + net.JoinHostPort("localhost", strconv.Itoa(port))
	}
	if _, ok := model.Services["mailpit"]; ok {
		smtpPort, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate mailpit smtp test port: %w", err)
		}
		httpPort, err := AllocateRenderedComposePort()
		if err != nil {
			return fmt.Errorf("allocate mailpit http test port: %w", err)
		}
		overrides["MAILPIT_SMTP_PORT"] = strconv.Itoa(smtpPort)
		overrides["MAILPIT_HTTP_PORT"] = strconv.Itoa(httpPort)
	}
	if len(overrides) == 0 {
		return nil
	}
	return testkit.ReplaceOrAppendEnvValues([]string{filepath.Join(projectDir, ".env")}, overrides)
}

// readComposeModel centralizes read compose model lookup for the surrounding workflow.
func readComposeModel(projectDir string) (*composeFile, error) {
	composePath := filepath.Join(projectDir, "docker-compose.yml")
	body, err := os.ReadFile(composePath)
	if err != nil {
		return nil, err
	}
	var model composeFile
	if err := yaml.Unmarshal(body, &model); err != nil {
		return nil, fmt.Errorf("parse docker-compose.yml: %w", err)
	}
	return &model, nil
}

// readActiveComposeModel applies the same exact profile selection that Compose uses for ordinary project startup.
func readActiveComposeModel(projectDir string) (*composeFile, map[string]string, error) {
	model, err := readComposeModel(projectDir)
	if err != nil {
		return nil, nil, err
	}
	env, err := testkit.ParseEnvFiles(filepath.Join(projectDir, ".env"))
	if err != nil {
		return nil, nil, err
	}
	profiles := env["COMPOSE_PROFILES"]
	if processProfiles, set := os.LookupEnv("COMPOSE_PROFILES"); set {
		profiles = processProfiles
	}
	activeProfiles := parseComposeProfiles(profiles)
	activeServices := make(map[string]composeService, len(model.Services))
	for name, service := range model.Services {
		if composeServiceProfileEnabled(service, activeProfiles) {
			activeServices[name] = service
		}
	}
	model.Services = activeServices
	return model, env, nil
}

// parseComposeProfiles normalizes the comma-separated Compose profile contract without allowing substring matches.
func parseComposeProfiles(value string) map[string]struct{} {
	profiles := map[string]struct{}{}
	for _, candidate := range strings.Split(value, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" {
			profiles[candidate] = struct{}{}
		}
	}
	return profiles
}

// composeServiceProfileEnabled keeps unprofiled services active and admits profiled services on exact token membership.
func composeServiceProfileEnabled(service composeService, activeProfiles map[string]struct{}) bool {
	if len(service.Profiles) == 0 {
		return true
	}
	if _, all := activeProfiles["*"]; all {
		return true
	}
	for _, profile := range service.Profiles {
		if _, active := activeProfiles[profile]; active {
			return true
		}
	}
	return false
}

// AllocateRenderedComposePort selects an available port from the shared test range without reusing it in this process.
// The low default range avoids Docker's automatic ephemeral host-port allocations.
func AllocateRenderedComposePort() (int, error) {
	start, end := renderedComposePortRange()
	width := end - start + 1
	renderedComposePortsMu.Lock()
	defer renderedComposePortsMu.Unlock()
	offset := 0
	if width > 1 {
		offset = int(renderedComposePortSeed.Add(1)-1) % width
	}
	for attempt := 0; attempt < width; attempt++ {
		port := start + ((offset + attempt) % width)
		if _, used := renderedComposePortsUsed[port]; used {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		_ = listener.Close()
		renderedComposePortsUsed[port] = struct{}{}
		return port, nil
	}
	return 0, fmt.Errorf("no open port available in range %d-%d", start, end)
}

// renderedComposePortRange keeps explicit test bindings below the ephemeral range Docker uses for automatic host ports.
func renderedComposePortRange() (int, int) {
	start := parsePortRangeValue("FORJ_INTEGRATION_PORT_RANGE_START", 20000)
	end := parsePortRangeValue("FORJ_INTEGRATION_PORT_RANGE_END", 20999)
	if start > end {
		start, end = end, start
	}
	return start, end
}

// init centralizes init behavior so callers follow the same contract.
func init() {
	renderedComposePortSeed.Store(uint64(time.Now().UnixNano() + int64(rand.Intn(1024))))
}

// parsePortRangeValue keeps parse port range value handling consistent across callers.
func parsePortRangeValue(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 || value > 65535 {
		return fallback
	}
	return value
}
