package forj

import (
	"strings"
	"testing"
)

// TestNewProjectDirectory checks that the named shortcut cannot escape the working directory.
func TestNewProjectDirectory(t *testing.T) {
	for _, c := range []NewProjectCmd{{Directory: "foo", Name: "bar"}, {Directory: "foo", Path: "bar"}, {Directory: "."}, {Directory: ".."}, {Directory: "/tmp"}, {Directory: "../foo"}, {Directory: `a\b`}, {Directory: " foo"}, {Directory: strings.Repeat("a", 65)}} {
		if c.directoryDefaults() == nil {
			t.Fatalf("accepted %q", c.Directory)
		}
	}
	for _, module := range []string{"", "example.org/team/shop"} {
		c := NewProjectCmd{Directory: "shop", Module: module}
		if err := c.directoryDefaults(); err != nil {
			t.Fatal(err)
		}
		if module == "" {
			module = "example.com/shop"
		}
		if c.Path != "shop" || c.Name != "shop" || c.Module != module {
			t.Fatalf("%+v", c)
		}
	}
}
