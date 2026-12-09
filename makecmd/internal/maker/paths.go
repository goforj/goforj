package maker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goforj/console"
	"github.com/goforj/str/v2"
)

// firstExistingGeneratedPath lets generators prefer the current app layout while still supporting older renders.
func firstExistingGeneratedPath(paths ...string) string {
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

// ActiveAppName lets delegated app commands scope app-owned registration without adding generator flags.
func ActiveAppName() string {
	app := str.Of(os.Getenv("FORJ_APP")).Trim()
	if !app.IsBlank() && AppNameIsSafe(app.String()) {
		return app.String()
	}
	return "app"
}

// activeAppDir maps the default app to app/ and additional apps to app/<app>/.
func activeAppDir() string {
	app := ActiveAppName()
	if app == "app" {
		return "app"
	}
	return filepath.Join("app", app)
}

// ActiveAppFile keeps legacy fallback paths available only for the default single-app.
func ActiveAppFile(file string, legacyPaths ...string) string {
	path := filepath.Join(activeAppDir(), file)
	if ActiveAppName() != "app" {
		return path
	}
	return firstExistingGeneratedPath(append([]string{path}, legacyPaths...)...)
}

// ActiveAppWireFile scopes app-owned Wire injector mutations to the active app composition root.
func ActiveAppWireFile(file string, legacyPaths ...string) string {
	return ActiveAppFile(filepath.Join("wire", file), legacyPaths...)
}

// AppNameIsSafe prevents environment-provided app names from escaping app/.
func AppNameIsSafe(app string) bool {
	if app == "." || app == ".." {
		return false
	}
	for _, r := range app {
		if r >= 'a' && r <= 'z' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			continue
		}
		if r >= '0' && r <= '9' {
			continue
		}
		if r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// RemoveGeneratedFile reports or removes a conventional source file according to the dry-run flag.
func RemoveGeneratedFile(path string, dryRun bool) error {
	if err := ValidateBehaviorDestination(path); err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			console.Infof("No generated file found: %s", path)
			return nil
		}
		return err
	}
	if dryRun {
		console.Infof("Would remove generated file: %s", path)
		return nil
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	console.Successf("Removed generated file: %s", path)
	return nil
}

// GeneratedPackagePathParts returns compact directory names for grouped make command names.
// For example, Billing:UsageReports is split by callers and becomes []string{"billing", "usagereports"}.
func GeneratedPackagePathParts(parts []string) []string {
	packageParts := make([]string, 0, len(parts))
	for _, part := range parts {
		clean := GeneratedPackageSegment(part)
		if clean == "" {
			continue
		}
		packageParts = append(packageParts, clean)
	}
	return packageParts
}

// GeneratedPackagePathPartsFromPath normalizes slash-separated package paths into compact path segments.
// For example, internal/billing_portal becomes []string{"internal", "billingportal"}.
func GeneratedPackagePathPartsFromPath(pkg string) []string {
	return GeneratedPackagePathParts(strings.Split(filepath.ToSlash(pkg), "/"))
}

// GeneratedPackageSegment converts one user-provided name segment into a compact lowercase Go package segment.
// For example, BillingPortal and billing_portal both become billingportal.
func GeneratedPackageSegment(part string) string {
	return str.Of(part).Trim().Snake().ReplaceAll("_", "").String()
}

// ValidateBehaviorDestination keeps application makers out of the configured dependency namespace.
func ValidateBehaviorDestination(destination string) error {
	root, err := filepath.EvalSymlinks(".")
	if err != nil {
		return err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	namespace := filepath.Join(root, "internal", "resources")
	if resolved, err := filepath.EvalSymlinks(namespace); err == nil {
		namespace = resolved
	} else if !os.IsNotExist(err) {
		return err
	}
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	for current := absolute; ; current = filepath.Dir(current) {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			remainder, err := filepath.Rel(current, absolute)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(namespace, filepath.Join(resolved, remainder))
			if err == nil && filepath.IsLocal(relative) {
				return fmt.Errorf("application source belongs in a domain package under internal, outside internal/resources: %s", destination)
			}
			break
		} else if !os.IsNotExist(err) {
			return err
		}
		if current == filepath.Dir(current) {
			break
		}
	}
	return nil
}
