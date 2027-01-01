package deploy

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/envcontract"
	"gopkg.in/yaml.v3"
)

const volumeOwnerLabel = "dev.goforj.volume"
const offlineMarker = "# forj:volume"

var offlineID = regexp.MustCompile(`^ (all|database_[a-z0-9_-]+) ([A-Z2-7]{26,})$`)

// deploymentVolume carries an opaque, random creation label only when an offline
// build supplied new credentials. It never contains a secret or a hash of one.
type deploymentVolume struct {
	Labels map[string]string `yaml:"labels,omitempty"`
}

// environmentExample keeps both render paths on the same production contract.
func (s deploymentStack) environmentExample() []byte {
	example := deploymentHeader + "APP_KEY=\nAPP_DIAG_TOKEN=\nAPI_JWT_SECRET_KEY=\n"
	for _, key := range slices.Sorted(maps.Values(s.passwordKeys)) {
		example += key + "=\n"
	}
	return []byte(example)
}

// readVolumeIDs follows the private environment across builds, bundle copies and CI.
// Restoring the original file restores its original ownership information as well.
func readVolumeIDs(dir string) (map[string]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return nil, err
	}
	return parseVolumeIDs(dir, string(data))
}

// parseVolumeIDs lets deployment planning read volume ownership and connection settings from the same file snapshot.
func parseVolumeIDs(dir, data string) (map[string]string, error) {
	ids := make(map[string]string)
	for line := range strings.Lines(data) {
		if raw, ok := strings.CutPrefix(strings.TrimSpace(line), offlineMarker); ok {
			fields := offlineID.FindStringSubmatch(raw)
			if fields == nil || ids[fields[1]] != "" {
				return nil, fmt.Errorf("invalid offline volume marker in %s/.env. Restore the original file", dir)
			}
			ids[fields[1]] = fields[2]
		}
	}
	return ids, nil
}

// prepareOfflineCredentials publishes each new secret and its marker together.
// An interrupted render must never leave unmarked credentials for the next deploy.
func (p *deploymentPlan) prepareOfflineCredentials(dir string) error {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(dir, ".env")
	staged := filepath.Join(stage, ".env")
	var original []byte
	targets := slices.Sorted(maps.Keys(p.newPasswordKeys))
	if p.createEnv {
		if err := os.WriteFile(filepath.Join(stage, ".env.example"), p.environmentExample(), 0600); err != nil {
			return err
		}
		if _, err := envcontract.Initialize(stage); err != nil {
			return err
		}
		p.volumeIDs = make(map[string]string)
		targets = []string{"all"}
	} else {
		original, err = os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(staged, original, 0600); err != nil {
			return err
		}
	}
	if err := p.ensureCredentials(stage); err != nil {
		return err
	}
	data, err := os.ReadFile(staged)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if p.volumeIDs[target] != "" {
			return restoreDatabasePassword(p.newPasswordKeys[target])
		}
		p.volumeIDs[target] = rand.Text()
		data = fmt.Appendf(data, "\n%s %s %s\n", offlineMarker, target, p.volumeIDs[target])
	}
	current, err := os.ReadFile(path)
	if p.createEnv && !os.IsNotExist(err) || !p.createEnv && (err != nil || !bytes.Equal(original, current)) {
		return fmt.Errorf("%s changed while preparing the bundle. Check the file and retry", path)
	}
	return atomicfile.Write(path, data, 0600)
}

// volumeID scopes a password added later to the new database alone.
func (p deploymentPlan) volumeID(volume string) string {
	if id := p.volumeIDs[volume]; id != "" {
		return id
	}
	return p.volumeIDs["all"]
}

// labelVolumes lets a repeat deployment recognize data initialized with this bundle,
// even when the first startup used Docker Compose directly.
func (p deploymentPlan) labelVolumes() {
	for volume := range p.Volumes {
		if id := p.volumeID(volume); id != "" {
			p.Volumes[volume] = deploymentVolume{Labels: map[string]string{volumeOwnerLabel: id}}
		}
	}
}

// checkBundleVolumes applies the same host check when a generated bundle is started directly.
func checkBundleVolumes(ctx context.Context, args []string, project, dir, saved string) error {
	ids, err := readVolumeIDs(dir)
	if err != nil {
		return err
	}
	raw := []byte(saved)
	if saved == "" {
		raw, err = os.ReadFile(filepath.Join(dir, "compose.yaml"))
		if err != nil {
			return err
		}
	}
	stack := newDeploymentStack(project)
	var manifest struct {
		Volumes  map[string]deploymentVolume
		Services map[string]map[string]any
	}
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("read bundle volumes: %w", err)
	}
	stack.Volumes = manifest.Volumes
	stack.Services = manifest.Services
	plan := deploymentPlan{deploymentStack: &stack, volumeIDs: ids}
	for name, volume := range stack.Volumes {
		if id := plan.volumeID(name); id != "" && id != volume.Labels[volumeOwnerLabel] {
			return fmt.Errorf("the production .env and Compose volume labels differ. Transfer both files from the same bundle")
		}
	}
	return plan.checkExistingVolumes(ctx, args)
}
