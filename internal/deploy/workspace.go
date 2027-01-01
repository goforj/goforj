package deploy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/deploy/hoststate"
)

// releaseWork holds private Compose inputs for a single invocation. Portable
// renders use the operator's directory and never read or write the host store.
type releaseWork struct {
	dir       string
	target    string
	store     hoststate.Store
	artifacts map[string]artifact
	files     overrideFiles
}

// artifact identifies both inputs to the generated container image. Only the
// executable needs a separate transfer. The Dockerfile fits in the manifest.
type artifact struct {
	Binary     string
	Dockerfile string
}

// directory lets a standalone render use the same build and promotion paths.
func (w *releaseWork) directory() string {
	if w == nil {
		return deploymentDir
	}
	return w.dir
}

// targetName distinguishes a source deployment from an unbound portable bundle.
func (w *releaseWork) targetName() string {
	if w == nil {
		return ""
	}
	return w.target
}

// command keeps recovery on the source deployment's target.
func (w *releaseWork) command(name string) string {
	return deploymentCommand(w.targetName(), name)
}

// newReleaseWork isolates host credentials from the Git checkout, including
// projects with a tracked Compose override and developers sharing a machine.
func newReleaseWork(store hoststate.Store) (*releaseWork, error) {
	dir, err := os.MkdirTemp("", "forj-deploy-")
	if err != nil {
		return nil, err
	}
	return &releaseWork{dir: dir, store: store, artifacts: map[string]artifact{}}, nil
}

// close removes temporary credentials and binaries when the command finishes.
func (w *releaseWork) close() error { return os.RemoveAll(w.dir) }

// settings writes only known private inputs inside the new workspace.
func (w *releaseWork) settings(env, override []byte) error {
	for name, body := range map[string][]byte{".env": env, "compose.override.yaml": override} {
		if body != nil {
			if err := os.WriteFile(filepath.Join(w.dir, name), body, 0600); err != nil {
				return err
			}
		}
	}
	return nil
}

// optionalInput accepts an absent operator file but rejects links and devices.
func optionalInput(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, fmt.Errorf("expected a regular file of at most 4 MiB at %s", path)
	}
	return os.ReadFile(path)
}

// buildNames only accepts single, content-addressed subdirectories from the
// generated manifest. Files from a host must never choose a local write path.
func (r deploymentRelease) buildNames() ([]string, error) {
	if r.Project == "" {
		return nil, nil
	}
	manifest, err := r.parsedManifest()
	if err != nil {
		return nil, fmt.Errorf("read saved build references: %w", err)
	}
	return manifest.buildNames(r.runtimeServices())
}

// buildNames accepts only content-addressed directories for the requested services.
func (m releaseManifest) buildNames(services []string) ([]string, error) {
	var builds []string
	for _, svc := range services {
		raw := m.Services[svc].Build
		name, ok := strings.CutPrefix(raw, "./image-")
		if !ok || !validDockerID(name) {
			return nil, fmt.Errorf("invalid saved build reference for %s", svc)
		}
		builds = append(builds, "image-"+name)
	}
	slices.Sort(builds)
	return slices.Compact(builds), nil
}

// storeBuilds uploads only immutable inputs, before a new release can reach
// traffic. A failed transfer leaves the previous state and its builds intact.
func (r deploymentRelease) storeBuilds(ctx context.Context) error {
	names, err := r.buildNames()
	if err != nil {
		return err
	}
	sources := make(map[string]string, len(names))
	// The workspace initially shares the host index. Keep new builds private until stage saves them.
	artifacts := maps.Clone(r.work.artifacts)
	for _, name := range names {
		dir := filepath.Join(r.work.dir, name)
		recipe, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
		if err != nil {
			return err
		}
		binary := filepath.Join(dir, "app")
		digest, err := binaryDigest(binary)
		if err != nil {
			return err
		}
		if _, ok := sources[digest]; !ok {
			sources[digest] = binary
		}
		artifacts[name] = artifact{Binary: digest, Dockerfile: string(recipe)}
	}
	store := r.work.store
	store.UploadProgress = r.reportUpload
	if err := store.PutAll(ctx, sources); err != nil {
		return fmt.Errorf("store builds on deployment host: %w", err)
	}
	r.work.artifacts = artifacts
	return nil
}

// binaryDigest streams the executable so a multi-App deployment has bounded memory use.
func binaryDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// fetchBuilds recovers executables only when an operation needs to rebuild
// containers. Status, logs, and ordinary App commands never download binaries.
func (r deploymentRelease) fetchBuilds(ctx context.Context) error {
	if r.work == nil {
		return r.checkBuildFiles()
	}
	names, err := r.buildNames()
	if err != nil {
		return err
	}
	return r.work.fetchBuilds(ctx, names)
}

// fetchBuilds transfers only the verified build directories that Compose needs.
func (w *releaseWork) fetchBuilds(ctx context.Context, names []string) error {
	destinations := make(map[string][]string)
	var restoring []string
	for _, name := range names {
		dir := filepath.Join(w.dir, name)
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			a, ok := w.artifacts[name]
			if !ok || !validDockerID(a.Binary) || a.Dockerfile == "" {
				return fmt.Errorf("missing saved build %s on deployment host", name)
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(a.Dockerfile), 0600); err != nil {
				return err
			}
			destinations[a.Binary] = append(destinations[a.Binary], filepath.Join(dir, "app"))
			restoring = append(restoring, name)
		} else if err != nil {
			return err
		}
	}
	if err := w.store.GetAll(ctx, destinations); err != nil {
		return fmt.Errorf("restore %s from deployment host: %w", strings.Join(restoring, ", "), err)
	}
	for _, name := range names {
		dir := filepath.Join(w.dir, name)
		got, _, err := deploymentImageName(dir, "")
		if err != nil {
			return err
		}
		if got != name {
			return fmt.Errorf("saved build %s failed verification", name)
		}
	}
	return nil
}
