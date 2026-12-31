// Package targets stores shared deployment destinations and private checkout selections.
package targets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// Target names a transport and the public routing requested for that destination.
type Target struct {
	Host    string   `yaml:"host,omitempty"`
	Context string   `yaml:"context,omitempty"`
	Domain  string   `yaml:"domain,omitempty"`
	Ingress string   `yaml:"ingress,omitempty"`
	Publish []string `yaml:"publish,omitempty"`
}

// Config is the project-shared deploy.yaml configuration.
type Config struct {
	Targets map[string]Target `yaml:"targets"`
}

// Selection pins a private choice to its transport and observed Docker daemon ID.
// Host may also contain a credential-free DOCKER_HOST URI. Callers must compare
// these values with current configuration and Docker inspection before execution.
type Selection struct {
	Name    string `yaml:"name"`
	Project string `yaml:"project"`
	Binding string `yaml:"binding,omitempty"`
	Host    string `yaml:"host,omitempty"`
	Context string `yaml:"context,omitempty"`
	Daemon  string `yaml:"daemon"`
}

var targetName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var contextName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidProject accepts the same project names as Docker Compose and Ingress.
func ValidProject(name string) bool {
	return len(name) <= 128 && targetName.MatchString(name)
}

// ValidateName keeps targets safe for Compose project names and filesystem paths.
func ValidateName(name string) error {
	if name == "local" {
		return errors.New("local is reserved for clearing the active deployment target")
	}
	if len(name) > 63 || !targetName.MatchString(name) {
		return errors.New("target name must contain 1 to 63 lowercase letters, digits, underscores or hyphens, starting with a letter or digit")
	}
	return nil
}

// Load reads destinations from deploy.yaml in the current Project root.
func Load() (Config, error) {
	cfg, _, _, err := load()
	return cfg, err
}

// load retains the syntax tree so additions preserve comments on existing destinations.
func load() (Config, *yaml.Node, os.FileMode, error) {
	cfg := Config{Targets: make(map[string]Target)}
	info, err := os.Lstat("deploy.yaml")
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil, 0644, nil
	}
	if err != nil {
		return cfg, nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return cfg, nil, 0, errors.New("deploy.yaml must be a regular file")
	}
	data, err := os.ReadFile("deploy.yaml")
	if err != nil {
		return cfg, nil, 0, err
	}
	doc, err := decode(data, &cfg)
	if err != nil {
		return cfg, nil, 0, fmt.Errorf("read deploy.yaml: %w", err)
	}
	root := doc.Content[0]
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "targets" && root.Content[i+1].Kind != yaml.MappingNode {
			return cfg, nil, 0, errors.New("deploy.yaml targets must be a mapping")
		}
	}
	for name, target := range cfg.Targets {
		if err := validateTarget(name, target); err != nil {
			return cfg, nil, 0, fmt.Errorf("target %q: %w", name, err)
		}
	}
	return cfg, doc, info.Mode().Perm(), nil
}

// Save adds a target without replacing conflicting destinations from another user.
// The receiver is a snapshot; the current file is re-read before making changes.
func (c Config) Save(name string, t Target) error {
	if err := validateTarget(name, t); err != nil {
		return err
	}
	unlock, err := lockConfig()
	if err != nil {
		return fmt.Errorf("lock deploy.yaml for addition: %w", err)
	}
	defer unlock()
	cfg, doc, mode, err := load()
	if err != nil {
		return err
	}
	if existing, exists := cfg.Targets[name]; exists {
		if existing.Host == t.Host && existing.Context == t.Context && existing.Domain == t.Domain && existing.Ingress == t.Ingress && slices.Equal(existing.Publish, t.Publish) {
			return nil
		}
		return fmt.Errorf("target %q already exists with different settings; edit deploy.yaml explicitly", name)
	}
	if doc == nil {
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	var mapping *yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "targets" {
			mapping = root.Content[i+1]
		}
	}
	if mapping == nil {
		mapping = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "targets"}, mapping)
	}
	var value yaml.Node
	if err := value.Encode(t); err != nil {
		return err
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, &value)
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	return atomicWrite("deploy.yaml", out.Bytes(), mode)
}

// lockConfig uses the Project's ignored tool storage so process death cannot strand a writer.
// The lock file must stay in place so waiting processes continue to share one OS lock.
func lockConfig() (func(), error) {
	dir := filepath.Join("_data", "forj")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "deploy-targets.lock")).Lock()
}

// validateTarget prevents an incomplete shared target from selecting the default daemon.
func validateTarget(name string, t Target) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if err := validateTransport(t.Host, t.Context, false); err != nil {
		return err
	}
	if t.Ingress != "" && t.Ingress != "loopback" && t.Ingress != "external" {
		return errors.New("ingress must be loopback or external")
	}
	if t.Domain != "" {
		if t.Ingress == "external" {
			return errors.New("external ingress cannot be combined with a managed domain")
		}
		domain := strings.ToLower(strings.TrimSuffix(t.Domain, "."))
		if len(domain) > 253 || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil {
			return errors.New("domain must be a DNS hostname")
		}
		for _, label := range strings.Split(domain, ".") {
			if len(label) > 63 || !domainLabel.MatchString(label) {
				return errors.New("domain must be a DNS hostname")
			}
		}
	}
	return validatePublish(t.Publish)
}

// validatePublish checks syntax and listener conflicts without needing the Project App inventory.
func validatePublish(specs []string) error {
	seen := make(map[string]bool)
	for _, spec := range specs {
		if spec == "none" && len(specs) == 1 {
			return nil
		}
		address, protocol, found := strings.Cut(spec, "/")
		if !found {
			protocol = "tcp"
		}
		parts := strings.Split(address, ":")
		if len(parts) > 3 || len(parts) == 0 || (protocol != "tcp" && protocol != "udp") {
			return fmt.Errorf("invalid publish entry %q", spec)
		}
		for _, port := range []string{parts[0], parts[len(parts)-1]} {
			number, err := strconv.ParseUint(port, 10, 16)
			if err != nil || number == 0 || strconv.FormatUint(number, 10) != port {
				return fmt.Errorf("invalid publish port in %q", spec)
			}
		}
		if len(parts) == 3 && (len(parts[1]) > 128 || parts[1] == "localhost" || !project.IsSafeAppName(parts[1])) {
			return fmt.Errorf("invalid publish App in %q", spec)
		}
		if protocol == "tcp" && (parts[0] == "80" || parts[0] == "443" || parts[0] == "18081") {
			return fmt.Errorf("publish TCP port %s is reserved for ingress", parts[0])
		}
		key := protocol + ":" + parts[0]
		if seen[key] {
			return fmt.Errorf("duplicate publish listener %s", key)
		}
		seen[key] = true
	}
	return nil
}

// validateTransport accepts exactly one explicit endpoint without storing credentials.
func validateTransport(host, dockerContext string, direct bool) error {
	if (host == "") == (dockerContext == "") {
		return errors.New("specify exactly one host or context")
	}
	if dockerContext != "" {
		if len(dockerContext) > 255 || !contextName.MatchString(dockerContext) {
			return errors.New("invalid Docker context name")
		}
		return nil
	}
	if !strings.Contains(host, "://") {
		_, err := provision.SSHArgs(host)
		return err
	}
	if !direct {
		return errors.New("host must use [user@]host[:port] form; use context for a Docker context")
	}
	endpoint, err := url.Parse(host)
	if err != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || strings.ContainsAny(host, "\r\n\t ") {
		return errors.New("invalid Docker endpoint; credentials, queries and fragments cannot be stored")
	}
	if endpoint.User != nil {
		if _, password := endpoint.User.Password(); password || endpoint.Scheme != "ssh" {
			return errors.New("Docker endpoint credentials cannot be stored")
		}
	}
	switch endpoint.Scheme {
	case "ssh":
		if endpoint.Path != "" {
			return errors.New("SSH Docker endpoint must not include a path")
		}
		_, err = provision.SSHArgs(strings.TrimPrefix(host, "ssh://"))
		return err
	case "tcp":
		if endpoint.Host == "" || endpoint.Path != "" {
			return errors.New("TCP Docker endpoint must include a host and no path")
		}
		name, port, err := net.SplitHostPort(endpoint.Host)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || name == "" || portErr != nil || number == 0 {
			return errors.New("TCP Docker endpoint must include a host and valid port")
		}
		return nil
	case "unix", "npipe":
		if endpoint.Host != "" || !strings.HasPrefix(endpoint.Path, "/") || endpoint.Path == "/" {
			return errors.New("Docker socket endpoint must include an absolute path and no host")
		}
		return nil
	default:
		return errors.New("unsupported Docker endpoint scheme")
	}
}

// decode rejects ambiguous documents and unknown fields before returning their syntax tree.
func decode(data []byte, value any) (*yaml.Node, error) {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("expected a YAML mapping")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("expected exactly one YAML document")
	}
	if err := validateNode(&doc); err != nil {
		return nil, err
	}
	decoder = yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(value); err != nil {
		return nil, err
	}
	return &doc, nil
}

// validateNode rejects aliases, nonstring keys and duplicate keys before struct decoding.
func validateNode(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Tag != "!!str" {
		return errors.New("deployment configuration values must be strings, mappings or lists")
	}
	if node.Kind == yaml.AliasNode {
		return errors.New("YAML aliases are not supported in deployment configuration")
	}
	if node.Kind == yaml.MappingNode {
		seen := make(map[string]bool)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return errors.New("deployment configuration keys must be strings")
			}
			if seen[key.Value] {
				return fmt.Errorf("duplicate YAML key %q", key.Value)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := validateNode(child); err != nil {
			return err
		}
	}
	return nil
}

// Active reads the selection for this canonical checkout without consulting Docker.
// POSIX permission bits are checked only on systems that implement them.
func Active() (Selection, error) {
	var selection Selection
	path, err := selectionPath()
	if err != nil {
		return selection, err
	}
	directory, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	}
	if err != nil {
		return selection, err
	}
	if !directory.IsDir() || (runtime.GOOS != "windows" && directory.Mode().Perm()&0077 != 0) {
		return selection, errors.New("active deployment selection directory must be a private regular directory")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	}
	if err != nil {
		return selection, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return selection, errors.New("active deployment selection must be a private regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return selection, err
	}
	if _, err := decode(data, &selection); err != nil {
		return Selection{}, fmt.Errorf("read active deployment selection: %w", err)
	}
	if err := validateSelection(selection); err != nil {
		return Selection{}, err
	}
	return selection, nil
}

// Select persists a verified destination or clears it for the empty and local names.
func Select(s Selection) error {
	path, err := selectionPath()
	if err != nil {
		return err
	}
	if s.Name == "" || s.Name == "local" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := validateSelection(s); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("active deployment selection directory must be a regular directory")
	}
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	return atomicWrite(path, data, 0600)
}

// validateSelection requires enough information for callers to detect destination changes.
func validateSelection(s Selection) error {
	if err := ValidateName(s.Name); err != nil {
		return err
	}
	if s.Binding != "" && s.Binding != s.Name+".yml" {
		return errors.New("active target has an invalid Compose binding")
	}
	if !ValidProject(s.Project) {
		return errors.New("active target requires a valid Compose project")
	}
	if strings.TrimSpace(s.Daemon) == "" || strings.ContainsAny(s.Daemon, "\r\n\t ") {
		return errors.New("active target requires an observed Docker daemon ID")
	}
	return validateTransport(s.Host, s.Context, true)
}

// selectionPath isolates independent checkouts while treating symlink aliases as one checkout.
func selectionPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	config := os.Getenv("FORJ_CONFIG_DIR")
	if config == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		config = filepath.Join(base, "forj")
	}
	if !filepath.IsAbs(config) {
		return "", errors.New("FORJ_CONFIG_DIR must be an absolute path")
	}
	digest := sha256.Sum256([]byte(canonical))
	return filepath.Join(config, "deploy-targets", hex.EncodeToString(digest[:])+".yaml"), nil
}

// atomicWrite publishes complete files with their intended permissions on the same filesystem.
func atomicWrite(path string, data []byte, mode os.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".forj-target-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
