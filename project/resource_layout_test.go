package project

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// TestProjectResourceLayout keeps format selection independent of resource enablement.
func TestProjectResourceLayout(t *testing.T) {
	for _, test := range []struct {
		name, field string
		layout      ResourceLayout
		invalid     bool
	}{
		{name: "omitted"},
		{name: "flat", field: "resource_layout: flat\n", layout: FlatResourceLayout},
		{name: "namespaced", field: "resource_layout: resources-v1\n", layout: NamespacedResourceLayout},
		{name: "null", field: "resource_layout: null\n", invalid: true},
		{name: "blank", field: "resource_layout: ''\n", invalid: true},
		{name: "number", field: "resource_layout: 1\n", invalid: true},
		{name: "list", field: "resource_layout: [resources-v1]\n", invalid: true},
		{name: "unknown", field: "resource_layout: resources-v2\n", invalid: true},
		{name: "merged", field: "other: &layout {resource_layout: resources-v1}\n<<: *layout\n", invalid: true},
		{name: "duplicate", field: "resource_layout: flat\nresource_layout: resources-v1\n", invalid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var config Config
			err := yaml.Unmarshal([]byte(test.field+"render: {components: []}\n"), &config)
			if test.invalid {
				if err == nil {
					t.Fatal("invalid resource layout was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if config.ResourceLayout != test.layout {
				t.Fatalf("layout = %q, want %q", config.ResourceLayout, test.layout)
			}
			encoded, err := yaml.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			var roundTrip Config
			if err := yaml.Unmarshal(encoded, &roundTrip); err != nil {
				t.Fatal(err)
			}
			if roundTrip.ResourceLayout != test.layout {
				t.Fatalf("round-trip layout = %q, want %q", roundTrip.ResourceLayout, test.layout)
			}
		})
	}
}
