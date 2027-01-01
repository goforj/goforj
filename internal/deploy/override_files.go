package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const overrideFilesLimit = 8 << 20
const overrideFilesCount = 4096

// overrideFiles contains only explicitly referenced inputs and dedicated build
// subtrees. Credentials in the managed .env are stored separately.
type overrideFiles map[string]overrideFile

// overrideFile preserves executable scripts without retaining source write permissions.
type overrideFile struct {
	Data       []byte
	Executable bool
}

// collectOverrideFiles snapshots dependencies relative to deploy/<target>.
// Build contexts must have their own subdirectory so a context cannot sweep
// deployment credentials or generated release artifacts into the host record.
func collectOverrideFiles(dir string, override []byte) (overrideFiles, error) {
	files := make(overrideFiles)
	if len(override) == 0 {
		return files, nil
	}
	if err := checkManagedMounts(override); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if _, err := files.references(root, override, false); err != nil {
		return nil, err
	}
	return files, nil
}

// references applies the same Compose file policy before capture and before
// activation. A nil root confines verification to the supplied in-memory
// snapshot. Descriptors loaded from a host never select local input paths.
func (files overrideFiles) references(root *os.Root, raw []byte, generated bool) (map[string]imageOverride, error) {
	if err := files.validate(); err != nil {
		return nil, err
	}
	collector := overrideCollector{files: files}
	for _, body := range files {
		collector.total += len(body.Data)
	}
	if err := collector.references(root, raw, generated); err != nil {
		return nil, err
	}
	return collector.images, files.validate()
}

// imageOverride distinguishes a custom Dockerfile from a renamed generated
// image. Only a generated build can carry the saved recipe's artifact label.
type imageOverride struct {
	build bool
	image bool
}

// overrideCollector shares the capture budget and derives restore permissions from Compose roles.
// Restore-only role maps keep permission policy out of persisted snapshots.
type overrideCollector struct {
	files            overrideFiles
	total            int
	images           map[string]imageOverride
	buildFiles       map[string]bool
	buildDirectories map[string]bool
	privateFiles     map[string]bool
}

// references discovers dependencies while sharing one budget across build trees.
func (collector *overrideCollector) references(root *os.Root, raw []byte, generated bool) error {
	if len(raw) == 0 {
		return nil
	}
	type resource struct {
		File        string `yaml:"file"`
		Environment string `yaml:"environment"`
	}
	var document struct {
		Services map[string]struct {
			EnvFile        yaml.Node `yaml:"env_file"`
			LabelFile      yaml.Node `yaml:"label_file"`
			Build          yaml.Node `yaml:"build"`
			Image          yaml.Node `yaml:"image"`
			Platform       yaml.Node `yaml:"platform"`
			PullPolicy     yaml.Node `yaml:"pull_policy"`
			Extends        yaml.Node `yaml:"extends"`
			CredentialSpec yaml.Node `yaml:"credential_spec"`
			Develop        yaml.Node `yaml:"develop"`
		} `yaml:"services"`
		Configs map[string]resource `yaml:"configs"`
		Secrets map[string]resource `yaml:"secrets"`
		Include yaml.Node           `yaml:"include"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&document); err != nil || decoder.Decode(new(yaml.Node)) != io.EOF {
		return errors.New("expected one valid Compose document")
	}
	if document.Include.Kind != 0 {
		return errors.New("use a self-contained Compose override without include")
	}
	for name, service := range document.Services {
		if !generated && (service.Build.Kind != 0 || service.Image.Kind != 0 || service.Platform.Kind != 0 || service.PullPolicy.Kind != 0) {
			if collector.images == nil {
				collector.images = make(map[string]imageOverride)
			}
			collector.images[name] = imageOverride{build: service.Build.Kind != 0, image: service.Image.Kind != 0}
		}
		if service.Extends.Kind != 0 || service.CredentialSpec.Kind != 0 || service.Develop.Kind != 0 {
			return errors.New("saved Compose files cannot use extends, credential_spec or develop")
		}
		for _, input := range []*yaml.Node{&service.EnvFile, &service.LabelFile} {
			if err := collector.collectEnv(root, input); err != nil {
				return err
			}
		}
		if generated && service.Build.Kind != 0 {
			digest, ok := strings.CutPrefix(service.Build.Value, "./image-")
			if service.Build.Kind != yaml.ScalarNode || !ok || !validDockerID(digest) {
				return errors.New("invalid saved build reference in generated Compose file")
			}
		} else if err := collector.collectBuild(root, &service.Build); err != nil {
			return err
		}
	}
	for _, resources := range []map[string]resource{document.Configs, document.Secrets} {
		for _, input := range resources {
			if input.Environment != "" {
				return errors.New("use a file for Compose configuration and secrets instead of client environment variables")
			}
			if input.File != "" {
				if err := collector.collectPrivateFile(root, input.File, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// collectEnv understands Compose's scalar, list and long env_file forms.
func (collector *overrideCollector) collectEnv(root *os.Root, node *yaml.Node) error {
	return collector.collectEnvNode(root, node, 0)
}

// collectEnvNode bounds alias expansion before following YAML anchors.
func (collector *overrideCollector) collectEnvNode(root *os.Root, node *yaml.Node, depth int) error {
	if depth > 64 {
		return errors.New("Compose env_file nesting is too deep")
	}
	if node.Kind == 0 {
		return nil
	}
	if node.Kind == yaml.AliasNode {
		return collector.collectEnvNode(root, node.Alias, depth+1)
	}
	if node.Kind == yaml.SequenceNode {
		for _, child := range node.Content {
			if err := collector.collectEnvNode(root, child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	name, optional := "", false
	switch node.Kind {
	case yaml.ScalarNode:
		name = node.Value
	case yaml.MappingNode:
		var value struct {
			Path     string `yaml:"path"`
			Required *bool  `yaml:"required"`
		}
		if err := node.Decode(&value); err != nil {
			return err
		}
		name, optional = value.Path, value.Required != nil && !*value.Required
	default:
		return errors.New("invalid Compose env_file dependency")
	}
	if name == ".env" || name == "./.env" {
		return nil
	}
	return collector.collectPrivateFile(root, name, optional)
}

// collectBuild preserves dedicated local contexts without interpreting Dockerfiles.
// Remote contexts remain Docker's responsibility. Explicit Dockerfile paths use
// Compose's convention of resolving relative to the build context.
func (collector *overrideCollector) collectBuild(root *os.Root, node *yaml.Node) error {
	if node.Kind == 0 {
		return nil
	}
	if node.Kind == yaml.AliasNode {
		return collector.collectBuild(root, node.Alias)
	}
	var context, dockerfile string
	var additional yaml.Node
	switch node.Kind {
	case yaml.ScalarNode:
		context = node.Value
	case yaml.MappingNode:
		var build struct {
			Context          string    `yaml:"context"`
			Dockerfile       string    `yaml:"dockerfile"`
			DockerfileInline string    `yaml:"dockerfile_inline"`
			Additional       yaml.Node `yaml:"additional_contexts"`
			SSH              yaml.Node `yaml:"ssh"`
			CacheFrom        yaml.Node `yaml:"cache_from"`
			CacheTo          yaml.Node `yaml:"cache_to"`
			Output           yaml.Node `yaml:"output"`
		}
		if err := node.Decode(&build); err != nil {
			return err
		}
		if build.SSH.Kind != 0 || build.CacheFrom.Kind != 0 || build.CacheTo.Kind != 0 || build.Output.Kind != 0 {
			return errors.New("saved builds cannot use client SSH, cache or output paths")
		}
		context, dockerfile, additional = build.Context, build.Dockerfile, build.Additional
		if dockerfile != "" {
			if _, err := overridePath(dockerfile); err != nil {
				return err
			}
		}
		if context == "" && build.DockerfileInline != "" {
			return errors.New("inline Dockerfiles need a dedicated build context in saved deployment overrides")
		}
	default:
		return errors.New("invalid Compose build dependency")
	}
	if !overrideRemoteContext(context) {
		if err := collector.collectTree(root, context); err != nil {
			return err
		}
		if dockerfile != "" {
			if err := collector.collectFile(root, path.Join(context, dockerfile), false); err != nil {
				return err
			}
		}
	}
	switch additional.Kind {
	case 0:
	case yaml.MappingNode:
		for i := 1; i < len(additional.Content); i += 2 {
			if err := collector.collectContext(root, additional.Content[i].Value); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for _, item := range additional.Content {
			_, value, ok := strings.Cut(item.Value, "=")
			if !ok {
				return errors.New("invalid additional build context")
			}
			if err := collector.collectContext(root, value); err != nil {
				return err
			}
		}
	default:
		return errors.New("invalid additional build contexts")
	}
	return nil
}

// overrideRemoteContext identifies contexts which Docker resolves without local files.
func overrideRemoteContext(name string) bool {
	if strings.ContainsAny(name, "$\\\r\n") {
		return false
	}
	for _, prefix := range []string{"https://", "http://", "git://", "git@", "service:", "docker-image:"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// collectContext distinguishes remote named contexts from local directories.
func (collector *overrideCollector) collectContext(root *os.Root, name string) error {
	if overrideRemoteContext(name) {
		return nil
	}
	return collector.collectTree(root, name)
}

// collectTree retains public .well-known assets in a dedicated context while
// excluding private and other hidden inputs. Docker ignore rules still apply
// when Docker builds the restored tree.
func (collector *overrideCollector) collectTree(root *os.Root, name string) error {
	clean, err := overridePath(name)
	if err != nil {
		return err
	}
	if root == nil {
		found := false
		for name := range collector.files {
			if strings.HasPrefix(name, clean+"/") {
				found = true
				if collector.buildFiles != nil {
					collector.buildFiles[name] = true
					for parent := path.Dir(name); parent == clean || strings.HasPrefix(parent, clean+"/"); parent = path.Dir(parent) {
						collector.buildDirectories[parent] = true
					}
				}
			}
		}
		if !found {
			return fmt.Errorf("missing saved build context %q", clean)
		}
		return nil
	}
	if err := overrideNoSymlinks(root, clean); err != nil {
		return err
	}
	info, err := root.Lstat(clean)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("override build context %q must be a directory", name)
	}
	return fs.WalkDir(root.FS(), clean, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		base := entry.Name()
		if (strings.HasPrefix(base, ".") && base != ".dockerignore" && base != ".well-known") || strings.EqualFold(base, "private") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			_, err := overridePath(name)
			return err
		}
		return collector.collectFile(root, name, false)
	})
}

// collectPrivateFile keeps explicit runtime dependencies private even when they also occur in a build context.
func (collector *overrideCollector) collectPrivateFile(root *os.Root, name string, optional bool) error {
	clean, err := overridePath(name)
	if err != nil {
		return err
	}
	if collector.privateFiles != nil {
		collector.privateFiles[clean] = true
	}
	return collector.collectFile(root, clean, optional)
}

// collectFile confines reads to the target directory and bounds memory before
// opening a dependency. Optional env files may be absent, but cannot be unsafe.
func (collector *overrideCollector) collectFile(root *os.Root, name string, optional bool) error {
	clean, err := overridePath(name)
	if err != nil {
		return err
	}
	if _, ok := collector.files[clean]; ok {
		return nil
	}
	if root == nil {
		if optional {
			return nil
		}
		return fmt.Errorf("missing saved Compose dependency %q", clean)
	}
	if err := overrideNoSymlinks(root, clean); err != nil {
		if optional && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	before, err := root.Lstat(clean)
	if err != nil {
		if optional && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !before.Mode().IsRegular() || before.Size() > overrideFilesLimit {
		return fmt.Errorf("override dependency %q must be a regular file of at most %d bytes", name, overrideFilesLimit)
	}
	if len(collector.files) >= overrideFilesCount {
		return errors.New("too many override dependency files")
	}
	remaining := overrideFilesLimit - collector.total
	if before.Size() > int64(remaining) {
		return fmt.Errorf("override dependencies exceed %d bytes", overrideFilesLimit)
	}
	file, err := root.Open(clean)
	if err != nil {
		return err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return fmt.Errorf("override dependency %q changed while reading", name)
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(remaining)+1))
	if err != nil {
		return err
	}
	if len(body) > remaining {
		return fmt.Errorf("override dependencies exceed %d bytes", overrideFilesLimit)
	}
	collector.files[clean] = overrideFile{Data: body, Executable: after.Mode().Perm()&0111 != 0}
	collector.total += len(body)
	return nil
}

// overridePath permits portable relative inputs without release-file collisions.
// Explicit .env.foo files are allowed, while the managed .env remains separate.
func overridePath(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:$\x00\r\n") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "~") {
		return "", fmt.Errorf("unsafe override dependency path %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || strings.HasSuffix(part, " ") || part != "." && strings.HasSuffix(part, ".") || strings.EqualFold(part, "private") || strings.HasPrefix(part, ".") && part != "." && part != ".dockerignore" && part != ".well-known" && !strings.HasPrefix(part, ".env.") {
			return "", fmt.Errorf("unsafe override dependency path %q", name)
		}
	}
	clean := path.Clean(name)
	if strings.HasPrefix(clean, "~") {
		return "", fmt.Errorf("unsafe override dependency path %q", name)
	}
	first := strings.ToLower(strings.Split(clean, "/")[0])
	switch first {
	case ".", ".env", "compose.yaml", "compose.yml", "compose.override.yaml", "compose.override.yml", "forj.deploy.yml", "forj.deploy.yaml":
		return "", fmt.Errorf("reserved override dependency path %q; use a dedicated dependency directory", name)
	}
	if strings.HasPrefix(first, "image-") {
		return "", fmt.Errorf("reserved override dependency path %q", name)
	}
	return clean, nil
}

// overrideNoSymlinks rejects links in every component, even links within the
// root, so a dependency never changes meaning when restored on another client.
func overrideNoSymlinks(root *os.Root, name string) error {
	var prefix string
	for _, part := range strings.Split(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("override dependency %q traverses a symlink", name)
		}
	}
	return nil
}

// validate checks untrusted host-supplied snapshots without consulting local
// YAML or reading client files. Canonical names prevent ambiguous overwrites.
func (files overrideFiles) validate() error {
	if len(files) > overrideFilesCount {
		return errors.New("too many override dependency files")
	}
	total := 0
	folded := make(map[string]string, len(files))
	for name := range files {
		lower := strings.ToLower(name)
		if previous, exists := folded[lower]; exists {
			return fmt.Errorf("conflicting override dependency paths %q and %q", name, previous)
		}
		folded[lower] = name
	}
	for name, body := range files {
		clean, err := overridePath(name)
		if err != nil {
			return err
		}
		if clean != name {
			return fmt.Errorf("noncanonical override dependency path %q", name)
		}
		total += len(body.Data)
		if total > overrideFilesLimit {
			return fmt.Errorf("override dependencies exceed %d bytes", overrideFilesLimit)
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if _, exists := folded[strings.ToLower(parent)]; exists {
				return fmt.Errorf("conflicting override dependency paths %q and %q", name, parent)
			}
		}
	}
	return nil
}

// restore writes a validated snapshot only into the caller's private workspace.
// Atomic replacement avoids following a preexisting destination symlink.
func (files overrideFiles) restore(dir string) error {
	return files.restoreInputs(dir, nil)
}

// restoreInputs gives Docker build inputs read and execute access inside the private workspace.
// The saved descriptor supplies roles for old snapshots without changing their format or digest.
func (files overrideFiles) restoreInputs(dir string, override []byte) error {
	if err := files.validate(); err != nil {
		return err
	}
	collector := overrideCollector{
		files:            files,
		buildFiles:       make(map[string]bool),
		buildDirectories: make(map[string]bool),
		privateFiles:     make(map[string]bool),
	}
	if err := collector.references(nil, override, false); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, body := range files {
		if err := overrideDirectories(root, path.Dir(name), collector.buildDirectories); err != nil {
			return err
		}
		if info, err := root.Lstat(name); err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("override destination %q is not a regular file", name)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		// The workspace is invocation-private; an exclusive temporary file also
		// protects repeated restores from truncating a previous dependency.
		temporary, err := os.CreateTemp(dir, ".override-input-")
		if err != nil {
			return err
		}
		tempName := filepath.Base(temporary.Name())
		_, writeErr := temporary.Write(body.Data)
		mode := os.FileMode(0600)
		if body.Executable {
			mode = 0700
		}
		if collector.buildFiles[name] && !collector.privateFiles[name] {
			mode = 0644
			if body.Executable {
				mode = 0755
			}
		}
		modeErr := temporary.Chmod(mode)
		closeErr := temporary.Close()
		if err := errors.Join(writeErr, modeErr, closeErr); err != nil {
			_ = root.Remove(tempName)
			return err
		}
		if err := root.Rename(tempName, name); err != nil {
			_ = root.Remove(tempName)
			return err
		}
	}
	return nil
}

// overrideDirectories creates parents one component at a time so existing
// symlinks are rejected before any child directories are created through them.
// Build parents gain access bits that Docker retains when copying directories.
func overrideDirectories(root *os.Root, name string, buildDirectories map[string]bool) error {
	if name == "." {
		return nil
	}
	prefix := ""
	for _, part := range strings.Split(name, "/") {
		prefix = path.Join(prefix, part)
		mode := os.FileMode(0700)
		if buildDirectories[prefix] {
			mode = 0755
		}
		info, err := root.Lstat(prefix)
		if os.IsNotExist(err) {
			if err := root.Mkdir(prefix, mode); err != nil {
				return err
			}
		} else if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return fmt.Errorf("override parent %q is not a directory", prefix)
		} else if err != nil {
			return err
		}
		if err := root.Chmod(prefix, mode); err != nil {
			return err
		}
	}
	return nil
}
