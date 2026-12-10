package backup

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/goforj/goforj/internal/migrationpath"
)

// MigrationNames returns the ordered migration identities in a project directory.
func MigrationNames(root string) ([]string, error) {
	dir := filepath.Join(root, "migrations")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, nil
	}
	var names []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		id, typed := migrationpath.ID(entry.Name())
		if entry.IsDir() || !typed {
			return nil
		}
		rel, err := filepath.Rel(filepath.Join(root, "migrations"), path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(filepath.Join(filepath.Dir(rel), id))
		if parts := strings.Split(rel, "/"); len(parts) == 3 {
			app, connection := migrationpath.Stream(parts[0], parts[1])
			rel = app + "/" + connection + "/" + id
		}
		if strings.HasPrefix(rel, "app/") {
			rel = strings.TrimPrefix(strings.TrimPrefix(rel, "app/"), "default/")
		}
		names = append(names, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

// ProjectMigrationFingerprint returns the migration contract fingerprint for a project directory.
func ProjectMigrationFingerprint(root string) (string, error) {
	names, err := MigrationNames(root)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", nil
	}
	return MigrationFingerprint(names), nil
}
