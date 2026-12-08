package forj

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/goforj/goforj/internal/projectupgrade"
	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// resourceMigrationFile captures the exact file state used for compare-before-publication and rollback.
type resourceMigrationFile struct {
	Digest string
	Mode   fs.FileMode
	Exists bool
}

// resourceMigrationChange describes an explicit mutation in a staged resource migration.
type resourceMigrationChange struct {
	Path   string
	Before resourceMigrationFile
	After  resourceMigrationFile
}

// removeResourceLayoutYAML removes the historical marker without reformatting owner settings.
func removeResourceLayoutYAML(source []byte) ([]byte, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf(".goforj.yml must use a top-level YAML mapping for migration")
	}
	mapping := document.Content[0]
	fields := mapping.Content
	lines := strings.Split(string(source), "\n")
	for index := 0; index+1 < len(fields); index += 2 {
		key, value := fields[index], fields[index+1]
		if key.Value != "resource_layout" {
			continue
		}
		if key.Line < 1 || value.Line < key.Line || value.Line > len(lines) {
			return nil, fmt.Errorf("cannot locate the layout marker in the original YAML")
		}
		if mapping.Style&yaml.FlowStyle == 0 {
			return removeBlockResourceLayout(lines, key, value, len(fields) == 2)
		}
		first, last := key.Line-1, value.Line-1
		keyLine := []rune(lines[first])
		valueLine := []rune(lines[last])
		start := value.Column - 1
		literal := value.Value
		switch value.Style {
		case yaml.DoubleQuotedStyle:
			literal = `"` + literal + `"`
		case yaml.SingleQuotedStyle:
			literal = "'" + literal + "'"
		}
		end := start + len([]rune(literal))
		if start < 0 || end > len(valueLine) || string(valueLine[start:end]) != literal ||
			key.Column < 1 || key.Column > len(keyLine) {
			return nil, fmt.Errorf("cannot preserve the layout marker's YAML formatting")
		}
		before := string(keyLine[:key.Column-1])
		after := strings.TrimLeft(string(valueLine[end:]), " \t")
		if first != last {
			_, comment, found := strings.Cut(string(keyLine[key.Column-1:]), "#")
			lines[first] = before
			if found {
				lines[first] += " #" + comment
			} else if strings.HasSuffix(string(keyLine), "\r") {
				lines[first] += "\r"
			}
			before = yamlLineIndent(lines[last])
		}
		removeFlowResourceLayout(lines, last, before, after)
		return []byte(strings.Join(lines, "\n")), nil
	}
	return source, nil
}

// removeBlockResourceLayout removes a block entry while retaining comments and blank lines.
func removeBlockResourceLayout(lines []string, key, value *yaml.Node, onlyField bool) ([]byte, error) {
	first, last := key.Line-1, value.Line-1
	if value.Style == yaml.LiteralStyle || value.Style == yaml.FoldedStyle {
		// The decoded marker is one word, even when YAML uses a block scalar.
		for last++; last < len(lines) && strings.TrimSpace(lines[last]) == ""; last++ {
		}
		if last == len(lines) || strings.TrimSpace(lines[last]) != value.Value {
			return nil, fmt.Errorf("cannot locate the resource_layout block scalar")
		}
	}
	preserved := make([]string, 0, last-first+1)
	for index := first; index <= last; index++ {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			preserved = append(preserved, line)
			continue
		}
		if _, comment, found := strings.Cut(line, "#"); found {
			preserved = append(preserved, yamlLineIndent(line)+"#"+comment)
		}
	}
	if onlyField {
		emptyMapping := "{}"
		if strings.HasSuffix(lines[last], "\r") {
			emptyMapping += "\r"
		}
		preserved = append(preserved, emptyMapping)
	}
	lines = slices.Replace(lines, first, last+1, preserved...)
	return []byte(strings.Join(lines, "\n")), nil
}

// yamlLineIndent preserves the original indentation of surviving YAML comments.
func yamlLineIndent(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// removeFlowResourceLayout keeps adjacent mapping entries and comments when the separator spans lines.
func removeFlowResourceLayout(lines []string, index int, before, after string) {
	if suffix, found := strings.CutPrefix(after, ","); found {
		lines[index] = before + strings.TrimLeft(suffix, " \t")
		return
	}
	if after == "" || after == "\r" || strings.HasPrefix(after, "#") {
		for next := index + 1; next < len(lines); next++ {
			line := strings.TrimLeft(lines[next], " \t")
			if line == "" || line == "\r" || strings.HasPrefix(line, "#") {
				continue
			}
			if suffix, found := strings.CutPrefix(line, ","); found {
				lines[next] = lines[next][:len(lines[next])-len(line)] + strings.TrimLeft(suffix, " \t")
				lines[index] = before + after
				return
			}
			break
		}
	}
	if prefix, found := strings.CutSuffix(strings.TrimRight(before, " \t"), ","); found {
		before = prefix
		if strings.HasPrefix(after, "#") {
			// A plain YAML value needs whitespace before its comment.
			before += " "
		}
	}
	lines[index] = before + after
}

// captureResourceMigrationFile reads a regular file through the confined inspection boundary.
func captureResourceMigrationFile(root *os.Root, name string, copyTo io.Writer) (resourceMigrationFile, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return resourceMigrationFile{}, nil
	}
	if err != nil {
		return resourceMigrationFile{}, err
	}
	if !info.Mode().IsRegular() {
		return resourceMigrationFile{}, fmt.Errorf("expected a regular file at %s", name)
	}
	file, err := projectupgrade.InspectionFS(root).Open(filepath.ToSlash(name))
	if err != nil {
		return resourceMigrationFile{}, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return resourceMigrationFile{}, err
	}
	if !os.SameFile(before, info) {
		return resourceMigrationFile{}, fmt.Errorf("%s changed while opening it", name)
	}
	digest := sha256.New()
	writer := io.Writer(digest)
	if copyTo != nil {
		writer = io.MultiWriter(digest, copyTo)
	}
	size, err := io.Copy(writer, file)
	if err != nil {
		return resourceMigrationFile{}, err
	}
	after, err := file.Stat()
	if err != nil {
		return resourceMigrationFile{}, err
	}
	if size != before.Size() || size != after.Size() || after.Mode() != before.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return resourceMigrationFile{}, fmt.Errorf("%s changed while reading it", name)
	}
	return resourceMigrationFile{Digest: hex.EncodeToString(digest.Sum(nil)), Mode: after.Mode().Perm(), Exists: true}, nil
}

// copyResourceMigrationFile stages a byte-for-byte copy without requiring allocation proportional to file size.
func copyResourceMigrationFile(root *os.Root, name, destination string) (resourceMigrationFile, error) {
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return resourceMigrationFile{}, err
	}
	state, err := captureResourceMigrationFile(root, name, file)
	if err == nil && !state.Exists {
		err = fmt.Errorf("%s disappeared while staging", name)
	}
	if err == nil {
		err = file.Chmod(state.Mode)
	}
	return state, errors.Join(err, file.Close())
}

// resourceMigrationChanges names only artifacts the migration staged, even when tooling updates other scratch files.
func resourceMigrationChanges(stage string, initial map[string]resourceMigrationFile, touched map[string]bool) ([]resourceMigrationChange, error) {
	root, err := os.OpenRoot(stage)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var changes []resourceMigrationChange
	for _, name := range resourceMigrationOrder(touched) {
		after, err := captureResourceMigrationFile(root, name, nil)
		if err != nil {
			return nil, err
		}
		before := initial[name]
		if before.Exists && after.Exists {
			after.Mode = before.Mode
		}
		if after != before {
			changes = append(changes, resourceMigrationChange{Path: name, Before: before, After: after})
		}
	}
	return changes, nil
}

// resourceReservationPrefix identifies private preparation and cleanup directories.
const resourceReservationPrefix = ".goforj-resource-journal-"

// reserveResourceMigrationJournal publishes an owner and its reservation together.
func reserveResourceMigrationJournal(root string, live *os.Root) error {
	temporary, err := os.MkdirTemp(root, resourceReservationPrefix)
	if err != nil {
		return err
	}
	name := filepath.Base(temporary)
	defer live.RemoveAll(name)
	if err := live.WriteFile(filepath.Join(name, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	if _, err := live.Lstat(project.ResourceMigrationJournal); err == nil {
		return fmt.Errorf("resource migration journal already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return live.Rename(name, project.ResourceMigrationJournal)
}

// retireResourceMigrationJournal commits cleanup before removing any recoverable backup.
func retireResourceMigrationJournal(live *os.Root) error {
	manifest := filepath.Join(project.ResourceMigrationJournal, "manifest.json")
	if err := live.Remove(manifest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return live.RemoveAll(project.ResourceMigrationJournal)
}

// publishResourceMigration reserves the Project journal and records old bytes before replacing any owner files.
func publishResourceMigration(root, stage string, changes []resourceMigrationChange, verify func(*os.Root) error) error {
	live, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer live.Close()
	candidate, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer candidate.Close()
	if err := reserveResourceMigrationJournal(root, live); err != nil {
		return fmt.Errorf("reserve resource migration journal: %w", err)
	}
	prepared := false
	defer func() {
		if !prepared {
			_ = retireResourceMigrationJournal(live)
		}
	}()

	for i, change := range changes {
		if err := validateResourceMigrationParents(live, change.Path); err != nil {
			return err
		}
		before, err := captureResourceMigrationFile(live, change.Path, nil)
		if err != nil {
			return err
		}
		if before != change.Before {
			return fmt.Errorf("%s changed while validating the migration; rerun the plan", change.Path)
		}
		if before.Exists {
			if err := writeResourceJournalFile(live, live, change.Path, resourceJournalFile("before", i), before); err != nil {
				return err
			}
		}
		if change.After.Exists {
			if err := writeResourceJournalFile(live, candidate, change.Path, resourceJournalFile("after", i), change.After); err != nil {
				return err
			}
		}
	}
	if err := verify(live); err != nil {
		return err
	}
	manifest, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(project.ResourceMigrationJournal, "manifest.json")
	if err := live.WriteFile(manifestPath+".tmp", manifest, 0o600); err != nil {
		return err
	}
	if err := live.Rename(manifestPath+".tmp", manifestPath); err != nil {
		return err
	}
	prepared = true

	for i, change := range changes {
		if err := publishResourceChange(live, i, change); err != nil {
			if rollbackErr := rollbackResourceChanges(live, changes[:i]); rollbackErr != nil {
				return errors.Join(err, fmt.Errorf("rollback requires recovery: %w", rollbackErr))
			}
			return errors.Join(err, retireResourceMigrationJournal(live))
		}
	}
	return retireResourceMigrationJournal(live)
}

// verifyResourceMigrationInputs rejects additions, edits, and deletions outside the publication list.
func verifyResourceMigrationInputs(root *os.Root, initial map[string]resourceMigrationFile) error {
	missing := maps.Clone(initial)
	if err := walkResourceMigrationProject(root, func(name string, entry fs.DirEntry) error {
		if entry.IsDir() {
			return nil
		}
		local := filepath.FromSlash(name)
		want, ok := initial[local]
		if !ok {
			return fmt.Errorf("%s changed while validating the migration; rerun the plan", name)
		}
		current, err := captureResourceMigrationFile(root, local, nil)
		if err != nil {
			return err
		}
		if current != want {
			return fmt.Errorf("%s changed while validating the migration; rerun the plan", name)
		}
		delete(missing, local)
		return nil
	}); err != nil {
		return err
	}
	if len(missing) > 0 {
		name := slices.Sorted(maps.Keys(missing))[0]
		return fmt.Errorf("%s changed while validating the migration; rerun the plan", filepath.ToSlash(name))
	}
	return nil
}

// resourceJournalFile addresses a private file by its manifest position.
func resourceJournalFile(phase string, index int) string {
	return filepath.Join(project.ResourceMigrationJournal, fmt.Sprintf("%s-%d", phase, index))
}

// writeResourceJournalFile prepares one verified backup or candidate under the Project journal.
func writeResourceJournalFile(journal, source *os.Root, name, target string, expected resourceMigrationFile) error {
	file, err := journal.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	state, err := captureResourceMigrationFile(source, name, file)
	if err == nil && (!state.Exists || state.Digest != expected.Digest) {
		err = fmt.Errorf("%s changed while preparing migration", name)
	}
	if err == nil {
		err = file.Chmod(expected.Mode)
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// publishResourceChange compares the live file again immediately before its atomic mutation.
func publishResourceChange(root *os.Root, index int, change resourceMigrationChange) error {
	if err := validateResourceMigrationParents(root, change.Path); err != nil {
		return err
	}
	current, err := captureResourceMigrationFile(root, change.Path, nil)
	if err != nil {
		return err
	}
	if current != change.Before {
		return fmt.Errorf("%s changed during migration", change.Path)
	}
	if !change.After.Exists {
		return root.Remove(change.Path)
	}
	if err := root.MkdirAll(filepath.Dir(change.Path), 0o755); err != nil {
		return err
	}
	return root.Rename(resourceJournalFile("after", index), change.Path)
}

// recoverResourceMigration restores the old source and layout after an interrupted publication.
func recoverResourceMigration(root string) error {
	projectRoot, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer projectRoot.Close()
	if _, err := projectRoot.Lstat(project.ResourceMigrationJournal); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	owner, err := projectRoot.ReadFile(filepath.Join(project.ResourceMigrationJournal, "pid"))
	if err == nil {
		pid, err := strconv.Atoi(string(owner))
		if err != nil || pid <= 0 {
			return fmt.Errorf("invalid resource migration journal owner")
		}
		if isProcessRunning(pid) {
			return fmt.Errorf("resource migration process %d is still running", pid)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source, err := projectRoot.ReadFile(filepath.Join(project.ResourceMigrationJournal, "manifest.json"))
	if errors.Is(err, os.ErrNotExist) {
		// The manifest is present from the start of publication until it finishes or rolls back.
		return retireResourceMigrationJournal(projectRoot)
	}
	if err != nil {
		return fmt.Errorf("read resource migration journal: %w", err)
	}
	var changes []resourceMigrationChange
	if err := json.Unmarshal(source, &changes); err != nil {
		return err
	}
	if len(changes) == 0 || changes[len(changes)-1].Path != ".goforj.yml" {
		return fmt.Errorf("invalid resource migration journal")
	}
	if err := rollbackResourceChanges(projectRoot, changes); err != nil {
		return err
	}
	return retireResourceMigrationJournal(projectRoot)
}

// rollbackResourceChanges restores only files that still match the staged transaction.
func rollbackResourceChanges(root *os.Root, changes []resourceMigrationChange) error {
	for index := len(changes) - 1; index >= 0; index-- {
		change := changes[index]
		if !filepath.IsLocal(change.Path) || change.Path == "." || strings.HasPrefix(change.Path, project.ResourceMigrationJournal) {
			return fmt.Errorf("invalid resource migration journal path %q", change.Path)
		}
		if err := validateResourceMigrationParents(root, change.Path); err != nil {
			return err
		}
		current, err := captureResourceMigrationFile(root, change.Path, nil)
		if err != nil {
			return err
		}
		if current == change.Before {
			continue
		}
		if current != change.After {
			return fmt.Errorf("%s differs from both migration versions; preserve or reconcile it before recovery", change.Path)
		}
		if change.Before.Exists {
			backup := resourceJournalFile("before", index)
			before, err := captureResourceMigrationFile(root, backup, nil)
			if err != nil {
				return err
			}
			if before != change.Before {
				return fmt.Errorf("invalid resource migration backup for %s", change.Path)
			}
			if err := root.Rename(backup, change.Path); err != nil {
				return err
			}
		} else if err := root.Remove(change.Path); err != nil {
			return err
		}
	}
	return nil
}

// validateResourceMigrationParents rejects changes through a replaced or symlinked directory.
func validateResourceMigrationParents(root *os.Root, name string) error {
	if !filepath.IsLocal(name) || name == "." {
		return fmt.Errorf("invalid resource migration path %q", name)
	}
	var parents []string
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		parents = append(parents, parent)
	}
	for index := len(parents) - 1; index >= 0; index-- {
		parent := parents[index]
		info, err := root.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("resource migration expects a real directory at %s", parent)
		}
	}
	return nil
}
