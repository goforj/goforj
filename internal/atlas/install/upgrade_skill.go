package install

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"goforj.dev/templates"
)

// legacyRepositoryAdvice identifies the exact paragraphs emitted before native models.
const legacyRepositoryAdvice = "When the target upgrade notes cover context-first model repositories, refresh the Project's `internal/makecmd/model.tmpl` as described in `UPGRADING.md` before generating new models. For a selective update, get the template source from the target tag. The render snapshot lists the template's digest.\n\nIf adopting the signatures in an existing repository, follow the manual migration in `UPGRADING.md`. Update the repository, its custom queries, interfaces, and call sites together. Pass the existing caller context through to GORM and leave transaction handles intact. Check calls through bound repository variables and test doubles before building."

// refreshUpgradeSkill replaces only stock advice before Atlas copies Project skills to each agent.
func refreshUpgradeSkill(root string, dryRun bool) (string, error) {
	const name = ".ai/skills/upgrading-goforj/SKILL.md"
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	data, err := dir.ReadFile(name)
	if err != nil {
		return "", err
	}
	old := []byte(legacyRepositoryAdvice)
	if bytes.Contains(data, []byte("\r\n")) {
		old = bytes.ReplaceAll(old, []byte("\n"), []byte("\r\n"))
	}
	// The first native preview rendered a separate migration section.
	preview := fmt.Sprintf("%x", sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))) == "657cb04b1618b886da78542b647ef4cf80905e31bc5949555d4ce6adbdc89799"
	if !preview && !bytes.Contains(data, old) {
		return "", nil
	}
	tmpl, err := templates.FS.ReadFile(name + ".tmpl")
	if err != nil {
		return "", err
	}
	if preview {
		if bytes.Contains(data, []byte("\r\n")) {
			tmpl = bytes.ReplaceAll(tmpl, []byte("\n"), []byte("\r\n"))
		}
		if !dryRun {
			err = dir.WriteFile(name, tmpl, info.Mode().Perm())
		}
		return filepath.Join(root, name), err
	}
	for _, line := range bytes.Split(tmpl, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("For a database upgrade,")) {
			if !dryRun {
				err = dir.WriteFile(name, bytes.Replace(data, old, line, 1), info.Mode().Perm())
			}
			return filepath.Join(root, name), err
		}
	}
	return "", os.ErrInvalid
}
