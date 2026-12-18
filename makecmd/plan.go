package makecmd

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"goforj.dev/console"
	"goforj.dev/makecmd/internal/maker"
)

// makerPlan keeps edits in memory until every registration has been resolved.
type makerPlan struct {
	originals map[string]fileState
	edits     []makerEdit
}

// fileState distinguishes a missing destination from an existing empty file.
type fileState struct {
	data   []byte
	mode   os.FileMode
	exists bool
}

// makerEdit retains the original permissions when replacing a registration.
type makerEdit struct {
	path          string
	before, after fileState
}

// inspectFile rejects links and devices before reading or replacing a destination.
func inspectFile(path string) (fileState, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return fileState{}, nil
	}
	if err != nil {
		return fileState{}, err
	}
	if !info.Mode().IsRegular() {
		return fileState{}, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	return fileState{data, info.Mode().Perm(), true}, err
}

// read records the exact input used to compute an edit so a stale plan can be rejected.
func (p *makerPlan) read(path string) ([]byte, error) {
	state, err := inspectFile(path)
	if err != nil {
		return nil, err
	}
	if p.originals == nil {
		p.originals = make(map[string]fileState)
	}
	p.originals[path] = state
	if !state.exists {
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
	}
	return state.data, nil
}

// readLines supports the existing registration editors without losing original whitespace.
func (p *makerPlan) readLines(path string) ([]string, string, error) {
	data, err := p.read(path)
	if err != nil {
		return nil, "", err
	}
	if _, err := parser.ParseFile(token.NewFileSet(), path, data, parser.SkipObjectResolution); err != nil {
		return nil, "", err
	}
	text := string(data)
	return strings.Split(text, "\n"), text, nil
}

// createSource allows a repeat to repair wiring only when the implementation is unchanged.
func (p *makerPlan) createSource(kind, path string, src []byte) (bool, error) {
	formatted, err := format.Source(src)
	if err != nil {
		return false, fmt.Errorf("format %s: %w", path, err)
	}
	existing, err := p.read(path)
	if err == nil {
		if bytes.Equal(existing, formatted) {
			return false, nil
		}
		return false, fmt.Errorf("%s already exists\nFile  %s\nEdit the existing file or choose another name.", kind, path)
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	return true, p.stage(path, formatted)
}

// goLines verifies the intended registration exists before formatting the proposed file.
func (p *makerPlan) goLines(path string, lines []string, required ...string) error {
	for _, line := range required {
		if !containsLine(lines, line) {
			return fmt.Errorf("cannot register %s in %s, check the registration block", strings.TrimSpace(line), path)
		}
	}
	src := strings.Join(lines, "\n")
	if src == string(p.originals[path].data) {
		return nil
	}
	data, err := format.Source([]byte(src))
	if err != nil {
		return fmt.Errorf("format %s: %w", path, err)
	}
	return p.stage(path, data)
}

// stage skips unchanged destinations so replays do not touch modification times.
func (p *makerPlan) stage(path string, data []byte) error {
	before, ok := p.originals[path]
	if !ok {
		return fmt.Errorf("missing original for %s", path)
	}
	if before.exists && bytes.Equal(before.data, data) {
		return nil
	}
	mode := before.mode
	if !before.exists {
		mode = 0644
	}
	p.edits = append(p.edits, makerEdit{path, before, fileState{data, mode, true}})
	return nil
}

// preview shows only planned source edits. Wire runs after all sources are published.
func (p *makerPlan) preview(subject string, diff bool) error {
	console.Println(console.RenderSection("Preview · " + subject))
	if len(p.edits) == 0 {
		console.Println("  Already current · No files written")
		return nil
	}
	created := 0
	for _, edit := range p.edits {
		marker := console.Colorize(console.ColorYellow, "~")
		from := "a/" + filepath.ToSlash(edit.path)
		if !edit.before.exists {
			created++
			marker = console.Colorize(console.ColorGreen, "+")
			from = "/dev/null"
		}
		console.Printf("  %s %s\n", marker, edit.path)
		if diff {
			patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
				FromFile: from, ToFile: "b/" + filepath.ToSlash(edit.path),
				A: diffLines(edit.before.data), B: diffLines(edit.after.data), Context: 3,
			})
			if err != nil {
				return err
			}
			console.Print(patch)
		}
	}
	console.Printf("\n  %d to create · %d to update · No files written\n", created, len(p.edits)-created)
	return nil
}

// diffLines avoids a spurious blank line for new files and trailing newlines.
func diffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	} else {
		lines[len(lines)-1] += "\n"
	}
	return lines
}

// apply runs Wire only after the complete set of sources is available.
func (p *makerPlan) apply() (err error) {
	var dirs []string
	applied := 0
	defer func() {
		if err == nil {
			return
		}
		for i := applied - 1; i >= 0; i-- {
			e := p.edits[i]
			if undo := replaceState(e.path, e.after, e.before); undo != nil {
				err = errors.Join(err, fmt.Errorf("rollback %s: %w", e.path, undo))
			}
		}
		for i := len(dirs) - 1; i >= 0; i-- {
			_ = os.Remove(dirs[i])
		}
	}()
	for _, e := range p.edits {
		if err := ensureDirectory(filepath.Dir(e.path), &dirs); err != nil {
			return err
		}
		if err := replaceState(e.path, e.before, e.after); err != nil {
			return err
		}
		applied++
	}
	for _, e := range p.edits {
		if err := refreshWireGeneratedFile(e.path); err != nil {
			return err
		}
	}
	return nil
}

// ensureDirectory records only directories created by this invocation for rollback.
func ensureDirectory(dir string, created *[]string) error {
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		return err
	}
	if err := ensureDirectory(filepath.Dir(dir), created); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	*created = append(*created, dir)
	return nil
}

// replaceState stages complete bytes beside the destination, checking for owner edits before publication or rollback.
func replaceState(path string, from, to fileState) error {
	var tmp string
	if to.exists {
		f, err := os.CreateTemp(filepath.Dir(path), ".forj-make-*")
		if err != nil {
			return err
		}
		tmp = f.Name()
		defer os.Remove(tmp)
		_, writeErr := f.Write(to.data)
		if err := errors.Join(writeErr, f.Chmod(to.mode), f.Close()); err != nil {
			return err
		}
	}
	current, err := inspectFile(path)
	if err != nil {
		return err
	}
	if current.exists != from.exists || current.mode != from.mode || !bytes.Equal(current.data, from.data) {
		return fmt.Errorf("%s changed during generation, review it and retry", path)
	}
	if !to.exists {
		return os.Remove(path)
	}
	if !from.exists {
		return os.Link(tmp, path)
	}
	return os.Rename(tmp, path)
}

// finishRemoval keeps the implementation until every registration edit is valid.
func (p *makerPlan) finishRemoval(path string, preview bool) error {
	if err := maker.ValidateBehaviorDestination(path); err != nil {
		return err
	}
	// Keep the snapshot that passed the ownership checks before generation.
	source, inspected := p.originals[path]
	if !inspected {
		var err error
		source, err = inspectFile(path)
		if err != nil {
			return err
		}
	}
	if source.exists {
		p.edits = append(p.edits, makerEdit{path: path, before: source})
	}
	if len(p.edits) == 0 {
		console.Infof("No matching files or wiring for %s", path)
		return nil
	}
	if !preview {
		if err := p.apply(); err != nil {
			return err
		}
	}
	for _, edit := range p.edits {
		if preview {
			if edit.after.exists {
				console.Infof("Would update %s", edit.path)
			} else {
				console.Infof("Would remove %s", edit.path)
			}
		} else if edit.after.exists {
			console.Successf("Updated %s", edit.path)
		} else {
			console.Successf("Removed %s", edit.path)
		}
	}
	return nil
}
