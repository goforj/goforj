package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goforj.dev/str/v3"
)

// Service orchestrates native backup creation and verification.
type Service struct{ Hooks HookRegistry }

// CreatedBackup identifies the directory and manifest produced by one native backup operation.
type CreatedBackup struct {
	Directory string
	Manifest  Manifest
}

// NewService creates a native backup service.
func NewService() *Service {
	return &Service{}
}

// Create writes a native backup set under root and returns its directory and manifest together.
func (s *Service) Create(ctx context.Context, root string, resourceName string) (CreatedBackup, error) {
	return s.create(ctx, root, resourceName, nil)
}

// create preserves legacy selection while allowing operator integrations to require an exact resource set.
func (s *Service) create(ctx context.Context, root string, resourceName string, options *CreateOptions) (CreatedBackup, error) {
	if err := s.Hooks.Run(ctx, HookBeforeCreate); err != nil {
		return CreatedBackup{}, fmt.Errorf("before backup hook: %w", err)
	}
	if strings.TrimSpace(root) == "" {
		return CreatedBackup{}, fmt.Errorf("backup root is required")
	}
	plan, err := BuildPlan()
	if err != nil {
		return CreatedBackup{}, err
	}
	if options != nil {
		plan, err = selectBackupPlan(plan, options)
		if err != nil {
			return CreatedBackup{}, err
		}
	}
	if err := plan.Validate(); err != nil {
		return CreatedBackup{}, err
	}
	dir := filepath.Join(root, "backup-"+time.Now().UTC().Format("20060102T150405Z"))
	if err := createExclusivePrivateDirectory(dir); err != nil {
		return CreatedBackup{}, fmt.Errorf("create exclusive backup set: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "databases"), 0o700); err != nil {
		return CreatedBackup{}, fmt.Errorf("create backup set: %w", err)
	}
	manifest := Manifest{Version: 1, CreatedAt: time.Now().UTC(), App: AppMetadata{Name: strings.TrimSpace(os.Getenv("FORJ_APP"))}}
	if manifest.App.Name == "" {
		manifest.App.Name = "app"
	}
	resourceName = normalizeResourceName(resourceName)
	storageSelector := strings.HasPrefix(resourceName, "storage.")
	for _, planned := range plan.Resources {
		if storageSelector {
			continue
		}
		if resourceName != "" && resourceName != planned.Connection.Name {
			continue
		}
		strategy, err := NativeStrategy(planned.Connection.Driver)
		if err != nil {
			return CreatedBackup{}, err
		}
		artifactName := planned.Connection.Name + "." + normalizeDriver(planned.Connection.Driver) + ".backup"
		artifact := filepath.Join(dir, "databases", artifactName)
		if err := strategy.Backup(ctx, planned.Connection, artifact); err != nil {
			return CreatedBackup{}, fmt.Errorf("backup db.%s: %w", planned.Connection.Name, err)
		}
		fingerprint, err := Checksum(artifact)
		if err != nil {
			return CreatedBackup{}, err
		}
		manifest.Resources = append(manifest.Resources, Resource{
			Database: planned.Connection.Database, ID: "db." + planned.Connection.Name, Kind: "database", Name: planned.Connection.Name,
			Driver: normalizeDriver(planned.Connection.Driver), Strategy: strategy.Name(),
			Artifact: filepath.ToSlash(filepath.Join("databases", artifactName)), Checksum: fingerprint.Checksum, Size: fingerprint.Size,
		})
	}
	for _, storage := range plan.Storage {
		selector := "storage." + storage.Name
		if resourceName != "" && resourceName != selector && resourceName != storage.Name {
			continue
		}
		if storage.Driver == "s3" {
			if options != nil && options.CopyObjects {
				artifactName := storage.Name + ".objects.tar.zst"
				artifact := filepath.Join(dir, "storage", artifactName)
				if err := BackupObjectArchive(ctx, storage.Name, artifact, options.MaxBytes); err != nil {
					return CreatedBackup{}, fmt.Errorf("backup %s: %w", selector, err)
				}
				fingerprint, err := Checksum(artifact)
				if err != nil {
					return CreatedBackup{}, err
				}
				manifest.Resources = append(manifest.Resources, Resource{ID: selector, Kind: "storage", Name: storage.Name, Driver: storage.Driver, Strategy: "object-archive", Artifact: filepath.ToSlash(filepath.Join("storage", artifactName)), Checksum: fingerprint.Checksum, Size: fingerprint.Size})
				continue
			}

			objectStorage, err := ConfiguredObjectStorage(ctx, storage.Name)
			if err != nil {
				return CreatedBackup{}, fmt.Errorf("backup %s: %w", selector, err)
			}
			if storage.Prefix != "" {
				objectStorage.Prefix = storage.Prefix
			}
			objectManifest, err := BuildObjectManifest(ctx, StorageObjectLister{Disk: objectStorage.Disk}, objectStorage.Prefix)
			if err != nil {
				return CreatedBackup{}, fmt.Errorf("backup %s: %w", selector, err)
			}
			data, err := MarshalObjectManifest(objectManifest)
			if err != nil {
				return CreatedBackup{}, err
			}
			artifactName := storage.Name + ".objects.json"
			artifact := filepath.Join(dir, "storage", artifactName)
			if err := ensurePrivateDirectory(filepath.Dir(artifact)); err != nil {
				return CreatedBackup{}, err
			}
			if err := writePrivateFile(artifact, data); err != nil {
				return CreatedBackup{}, fmt.Errorf("write %s object manifest: %w", selector, err)
			}
			fingerprint, err := Checksum(artifact)
			if err != nil {
				return CreatedBackup{}, err
			}
			manifest.Resources = append(manifest.Resources, Resource{ID: selector, Kind: "storage", Name: storage.Name, Driver: storage.Driver, Strategy: "object-manifest", Artifact: filepath.ToSlash(filepath.Join("storage", artifactName)), Checksum: fingerprint.Checksum, Size: fingerprint.Size})
			continue
		}
		if storage.Driver != "local" {
			if resourceName == selector || resourceName == storage.Name {
				return CreatedBackup{}, fmt.Errorf("backup %s is managed by unsupported external driver %s", selector, storage.Driver)
			}
			continue
		}
		artifactName := storage.Name + ".local.tar.zst"
		artifact := filepath.Join(dir, "storage", artifactName)
		var archiveErr error
		if options != nil {
			archiveErr = archiveScopedDirectory(storage.Root, storage.Prefix, artifact)
		} else {
			archiveErr = ArchiveDirectory(storage.Root, artifact)
		}
		if archiveErr != nil {
			return CreatedBackup{}, fmt.Errorf("backup %s: %w", selector, archiveErr)
		}
		fingerprint, err := Checksum(artifact)
		if err != nil {
			return CreatedBackup{}, err
		}
		manifest.Resources = append(manifest.Resources, Resource{Scoped: options != nil, Prefix: storage.Prefix, ID: selector, Kind: "storage", Name: storage.Name, Driver: storage.Driver, Strategy: "local-archive", Artifact: filepath.ToSlash(filepath.Join("storage", artifactName)), Checksum: fingerprint.Checksum, Size: fingerprint.Size})
	}
	if len(manifest.Resources) == 0 {
		return CreatedBackup{}, fmt.Errorf("backup resource %q was not found", resourceName)
	}
	if options != nil && options.MaxBytes > 0 {
		var total int64
		for _, resource := range manifest.Resources {
			if resource.Size > options.MaxBytes-total {
				return CreatedBackup{}, fmt.Errorf("selected backup set exceeds its size limit")
			}
			total += resource.Size
		}
	}
	manifest.Version = backupManifestVersion(manifest)
	if err := WriteManifest(dir, manifest); err != nil {
		return CreatedBackup{}, err
	}
	if err := s.Hooks.Run(ctx, HookAfterCreate); err != nil {
		return CreatedBackup{}, fmt.Errorf("after backup hook: %w", err)
	}
	return CreatedBackup{Directory: dir, Manifest: manifest}, nil
}

// Verify checks every artifact referenced by a backup manifest.
func (s *Service) Verify(dir string) (Manifest, error) {
	return s.verify(context.Background(), dir)
}

// verify propagates restore cancellation through object archive validation.
func (s *Service) verify(ctx context.Context, dir string) (Manifest, error) {
	manifest, err := ReadManifest(dir)
	if err != nil {
		return Manifest{}, err
	}
	for _, resource := range manifest.Resources {
		artifact, err := safeArtifactPath(dir, resource.Artifact)
		if err != nil {
			return Manifest{}, fmt.Errorf("verify %s: %w", resource.ID, err)
		}
		if err := VerifyChecksum(artifact, resource.Checksum); err != nil {
			return Manifest{}, fmt.Errorf("verify %s: %w", resource.ID, err)
		}
		if resource.Strategy == "object-archive" {
			if _, err := inspectObjectArchive(ctx, artifact, storageArchiveMaxExpandedBytes); err != nil {
				return Manifest{}, fmt.Errorf("verify %s: %w", resource.ID, err)
			}
		}

	}
	return manifest, nil
}

// Restore restores selected native database and storage artifacts only after the backup set verifies successfully.
func (s *Service) Restore(ctx context.Context, dir string, resourceName string, confirmation string) error {
	if confirmation != "restore-production" {
		return fmt.Errorf("restore requires --confirm restore-production")
	}
	if err := s.Hooks.Run(ctx, HookBeforeRestore); err != nil {
		return fmt.Errorf("before restore hook: %w", err)
	}
	manifest, err := s.verify(ctx, dir)
	if err != nil {
		return err
	}
	plan, err := BuildPlan()
	if err != nil {
		return err
	}
	resourceName = normalizeResourceName(resourceName)
	restored := false
	for _, resource := range manifest.Resources {
		if resourceName != "" && resource.Name != resourceName && resource.ID != resourceName {
			continue
		}
		if resource.Kind == "storage" {
			if resource.Strategy == "object-manifest" {
				return fmt.Errorf("restore %s requires object materialization; this backup contains metadata only", resource.ID)
			}
			storage := findStoragePlan(plan.Storage, resource.Name)
			if storage == nil {
				return fmt.Errorf("restore %s: storage configuration not found", resource.ID)
			}
			if storage.Driver != resource.Driver {
				return fmt.Errorf("restore %s requires storage driver %s, target is %s", resource.ID, resource.Driver, storage.Driver)
			}
			artifact, err := safeArtifactPath(dir, resource.Artifact)
			if err != nil {
				return fmt.Errorf("restore %s: %w", resource.ID, err)
			}
			if resource.Strategy == "object-archive" {
				if err := RestoreObjectArchive(ctx, resource.Name, artifact); err != nil {
					return fmt.Errorf("restore %s: %w", resource.ID, err)
				}
				restored = true
				continue
			}
			var restoreErr error
			if resource.Scoped {
				restoreErr = restoreScopedDirectoryArchive(artifact, storage.Root, storage.Prefix, archiveRestoreLimits{entries: storageArchiveMaxEntries, bytes: storageArchiveMaxExpandedBytes})
			} else {
				restoreErr = RestoreDirectoryArchive(artifact, storage.Root)
			}
			if restoreErr != nil {
				return fmt.Errorf("restore %s: %w", resource.ID, restoreErr)
			}
			restored = true
			continue
		}
		connection := findPlanConnection(plan.Resources, resource.Name)
		if connection == nil {
			return fmt.Errorf("restore %s: database resource not found in App resource contract", resource.ID)
		}
		if normalizeDriver(connection.Connection.Driver) != resource.Driver {
			return fmt.Errorf("restore %s requires %s, target is %s; use --portable for cross-driver restore", resource.ID, resource.Driver, normalizeDriver(connection.Connection.Driver))
		}
		strategy, err := NativeStrategy(connection.Connection.Driver)
		if err != nil {
			return err
		}
		artifact, err := safeArtifactPath(dir, resource.Artifact)
		if err != nil {
			return fmt.Errorf("restore %s: %w", resource.ID, err)
		}
		if err := strategy.Restore(ctx, connection.Connection, artifact); err != nil {
			return fmt.Errorf("restore %s: %w", resource.ID, err)
		}
		restored = true
	}
	if resourceName != "" && !restored {
		return fmt.Errorf("restore resource %q was not found", resourceName)
	}
	return s.Hooks.Run(ctx, HookAfterRestore)
}

// findPlanConnection returns the contract-resolved database resource by name.
func findPlanConnection(resources []PlanResource, name string) *PlanResource {
	for i := range resources {
		if resources[i].Connection.Name == name {
			return &resources[i]
		}
	}
	return nil
}

// findStoragePlan returns one named storage configuration.
func findStoragePlan(resources []StoragePlanResource, name string) *StoragePlanResource {
	for i := range resources {
		if resources[i].Name == name {
			return &resources[i]
		}
	}
	return nil
}

// normalizeResourceName accepts both `reporting` and the stable `db.reporting` selector.
func normalizeResourceName(name string) string {
	name = strings.TrimSpace(name)
	return strings.TrimPrefix(name, "db.")
}

// normalizeDriver maps driver aliases to stable manifest names.
func normalizeDriver(driver string) string {
	switch str.Of(driver).TrimSpace().ToLower().String() {
	case "sqlite3":
		return "sqlite"
	case "mariadb":
		return "mysql"
	case "postgresql", "pgx":
		return "postgres"
	default:
		return str.Of(driver).TrimSpace().ToLower().String()
	}
}
