package project

import (
	"fmt"
	"strings"
)

// StarterKitOptions controls optional surfaces layered onto a selected starter kit.
type StarterKitOptions struct {
	Auth             *bool `yaml:"auth,omitempty" json:"auth,omitempty"`
	ComponentLibrary *bool `yaml:"component_library,omitempty" json:"component_library,omitempty"`
}

// NewStarterKitOptions creates an explicit starter-kit option selection.
func NewStarterKitOptions(componentLibrary bool) *StarterKitOptions {
	return &StarterKitOptions{ComponentLibrary: &componentLibrary}
}

// ComponentLibraryEnabled resolves omitted starter-kit options to the compatibility default.
func (o *StarterKitOptions) ComponentLibraryEnabled() bool {
	return o == nil || o.ComponentLibrary == nil || *o.ComponentLibrary
}

// AuthEnabled defaults the browser UI to the App's session support.
func (o *StarterKitOptions) AuthEnabled(components Components) bool {
	return components.Auth && components.HasDatabase() && (o == nil || o.Auth == nil || *o.Auth)
}

// StarterOptions records only overrides so omitted Auth follows later changes to the App.
func StarterOptions(kit StarterKit, library, disableAuth bool) *StarterKitOptions {
	if NormalizeStarterKit(kit) == StarterKitNone || (library && !disableAuth) {
		return nil
	}
	options := &StarterKitOptions{}
	if !library {
		options.ComponentLibrary = &library
	}
	if disableAuth {
		options.Auth = new(bool)
	}
	return options
}

// applyAuth lets an explicit YAML opt-in add the same dependencies as the wizard.
func (o *StarterKitOptions) applyAuth(kit StarterKit, components *Components, available Components) error {
	if o == nil || o.Auth == nil || !*o.Auth {
		return nil
	}
	_, err := SelectFrontendAuth("on", kit, components, available)
	return err
}

// SelectFrontendAuth applies required Go components and reports whether the UI was explicitly disabled.
func SelectFrontendAuth(value string, kit StarterKit, components *Components, available Components) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return false, nil
	case "off":
		return true, nil
	case "on":
		if NormalizeStarterKit(kit) == StarterKitNone || !components.WebUI {
			return false, fmt.Errorf("frontend auth requires a starter kit and Web UI")
		}
		components.Auth = true
		if !components.HasDatabase() {
			if available.HasDatabase() {
				setAppDatabaseDriver(components, available.DatabaseDriver())
			} else {
				setAppDatabaseDriver(components, DefaultSelectedComponents().DatabaseDriver())
			}
		}
		components.ResolveDependencies()
		return false, nil
	default:
		return false, fmt.Errorf("invalid frontend auth %q, use auto, on or off", value)
	}
}
