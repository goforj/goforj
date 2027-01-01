package compose

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	"goforj.dev/internal/devservices"
	"goforj.dev/project"
	"goforj.dev/templates"
)

// RenderDevelopment gives deployment and development the same generated service definitions.
func RenderDevelopment(components project.Components) ([]byte, error) {
	const path = "docker-compose.yml.tmpl"
	source, err := templates.FS.ReadFile(path)
	if err != nil {
		return nil, err
	}
	tmpl, err := ParseDevelopmentTemplate(source)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	data := struct{ Components, Resources project.Components }{components, components}
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ParseDevelopmentTemplate resolves the service catalog when rendering a Project or inspecting its defaults.
func ParseDevelopmentTemplate(source []byte) (*template.Template, error) {
	t := template.New("")
	definitions := devservices.Catalog()
	for _, definition := range definitions {
		partial, err := templates.FS.ReadFile(definition.Template)
		if err != nil {
			return nil, fmt.Errorf("read developer service template %s: %w", definition.Template, err)
		}
		if _, err := t.Parse(string(partial)); err != nil {
			return nil, fmt.Errorf("parse developer service template %s: %w", definition.Template, err)
		}
	}
	if _, err := t.Parse(developerServiceAggregateTemplate(definitions)); err != nil {
		return nil, fmt.Errorf("parse developer service catalog template: %w", err)
	}
	for _, definition := range definitions {
		for _, section := range []string{"volumes", "services"} {
			name := developerServiceTemplateName(definition, section)
			if t.Lookup(name) == nil {
				return nil, fmt.Errorf("developer service template %s does not define %q", definition.Template, name)
			}
		}
	}
	return t.Parse(string(source))
}

// developerServiceAggregateTemplate projects catalog order into the two Compose map sections.
func developerServiceAggregateTemplate(definitions []devservices.Definition) string {
	var source strings.Builder
	for _, section := range []string{"volumes", "services"} {
		fmt.Fprintf(&source, "{{ define %q }}", "developer-service-catalog-"+section)
		for _, definition := range definitions {
			fmt.Fprintf(&source, "{{ template %q . }}", developerServiceTemplateName(definition, section))
		}
		source.WriteString("{{ end }}")
	}
	return source.String()
}

// developerServiceTemplateName keeps partial identities deterministic from stable catalog keys.
func developerServiceTemplateName(definition devservices.Definition, section string) string {
	return "developer-service-" + string(definition.Key) + "-" + section
}
