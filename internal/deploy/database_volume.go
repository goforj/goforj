package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"goforj.dev/internal/compose"
)

// databaseVolumeDriver recognizes managed database services, including catalog images pinned by digest.
func (p deploymentPlan) databaseVolumeDriver(volume string) string {
	if !strings.HasPrefix(volume, "database_") {
		return ""
	}
	image, _ := p.Services[volume]["image"].(string)
	image, _, _ = strings.Cut(image, "@")
	image = image[strings.LastIndex(image, "/")+1:]
	image, _, _ = strings.Cut(image, ":")
	switch image {
	case "postgres":
		return "postgres"
	case "mysql", "mariadb":
		return "mysql"
	}
	return ""
}

// hasDatabaseVolumes keeps target checks active when the original password is still present.
func (p deploymentPlan) hasDatabaseVolumes() bool {
	for volume := range p.Volumes {
		if p.databaseVolumeDriver(volume) != "" {
			return true
		}
	}
	return false
}

// checkDatabaseVolume catches driver changes even with the original credentials in a new checkout.
func (p deploymentPlan) checkDatabaseVolume(ctx context.Context, args []string, name, volume string) error {
	wanted := p.databaseVolumeDriver(volume)
	if wanted == "" {
		return nil
	}
	// A stopped or newly created container may never have opened the restored data.
	existing, err := probeDatabaseVolume(ctx, args, name, wanted)
	if err != nil {
		return fmt.Errorf("check database engine for volume %s: %w", name, err)
	}
	if existing != "" && existing != wanted {
		return fmt.Errorf("database volume %s belongs to %s and cannot be started with %s. Restore the original database driver or migrate the data to another Project or external database", name, existing, wanted)
	}
	return nil
}

// probeDatabaseVolume identifies data after Compose down without changing volume labels,
// which would prompt Compose to recreate the volume. Only the catalog image is trusted.
func probeDatabaseVolume(ctx context.Context, args []string, name, driver string) (string, error) {
	service, err := databaseService(driver, name, "")
	if err != nil {
		return "", err
	}
	const probe = `cd /data
test -r .
if [ -f PG_VERSION ]; then echo postgres; fi
if [ -d mysql ] || [ -f ibdata1 ]; then echo mysql; fi
if [ ! -f PG_VERSION ] && [ ! -d mysql ] && [ ! -f ibdata1 ]; then
  for file in * .[!.]* ..?*; do
    if [ "$file" != lost+found ] && [ -e "$file" ]; then echo unknown; break; fi
  done
fi`
	out, err := compose.Docker(ctx, args, "run", "--rm", "--network", "none", "--read-only",
		"--mount", "type=volume,source="+name+",target=/data,readonly,volume-nocopy",
		"--entrypoint", "/bin/sh", service["image"].(string), "-ec", probe).Output()
	if err != nil {
		return "", fmt.Errorf("could not inspect the data read-only with %s. Check image access and volume permissions: %w", service["image"], err)
	}
	switch result := strings.TrimSpace(string(out)); result {
	case "", "postgres", "mysql":
		return result, nil
	default:
		return "", errors.New("unrecognized or mixed data. Check the volume and restore the original database before deploying")
	}
}
