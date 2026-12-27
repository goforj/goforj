package forj

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/goforj/execx"
)

// existingProjectVolumes lets Compose resolve the destination directory, active profiles
// and project name. Docker is optional, so a failed probe must not block creation.
func existingProjectVolumes(root string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var config struct {
		Volumes map[string]struct {
			Name     string
			External bool
		}
	}
	err := devComposeCommand("config", "--format", "json").
		Dir(root).
		WithContext(ctx).
		DecodeJSON().
		Into(&config)
	if err != nil || len(config.Volumes) == 0 {
		return nil
	}
	names, err := execx.Command("docker", "volume", "ls", "--quiet").
		Dir(root).
		WithContext(ctx).
		Output()
	if err != nil {
		return nil
	}
	var matches []string
	existing := strings.Fields(names)
	for _, volume := range config.Volumes {
		if !volume.External && slices.Contains(existing, volume.Name) {
			matches = append(matches, volume.Name)
		}
	}
	slices.Sort(matches)
	return matches
}
