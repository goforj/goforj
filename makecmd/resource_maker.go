package makecmd

import (
	"fmt"
	"strings"

	"goforj.dev/console"
)

// ResourceInput carries raw command input keyed by resource field name.
type ResourceInput map[string]string

// ResourceValues carries resolved command input keyed by resource field name.
type ResourceValues map[string]string

// FieldDefault computes a default value from already resolved values.
type FieldDefault func(ResourceValues) string

// FieldValidator validates a resolved field value.
type FieldValidator func(string) error

// EnvWriteBuilder builds env writes from resolved values.
type EnvWriteBuilder func(ResourceValues) []EnvWrite

// ResourceMaker defines a reusable make command contract.
type ResourceMaker struct {
	CommandName string
	Kind        string
	Fields      []ResourceField
	Env         ResourceEnv
	Examples    []string
	BuildWrites EnvWriteBuilder
}

// ResourceField defines one field shared by direct CLI input and prompted input.
type ResourceField struct {
	Name                  string
	Label                 string
	Prompt                string
	Description           string
	Required              bool
	PromptWhenInteractive bool
	Default               FieldDefault
	Validate              FieldValidator
}

// ResourceEnv defines where env writes should be applied.
type ResourceEnv struct {
	File        string
	Section     string
	InsertAfter string
}

// ResourceMakerResult describes the completed resource maker run.
type ResourceMakerResult struct {
	Values  ResourceValues
	Changes []EnvChange
}

// Run resolves resource input, writes env values, and returns the resulting changes.
func (m ResourceMaker) Run(input ResourceInput) (ResourceMakerResult, error) {
	values, err := m.resolveValues(input)
	if err != nil {
		return ResourceMakerResult{}, err
	}
	writes := m.BuildWrites(values)
	changes, err := ApplyEnvSectionWrites(m.Env.File, m.Env.Section, m.Env.InsertAfter, writes)
	if err != nil {
		return ResourceMakerResult{}, err
	}
	return ResourceMakerResult{Values: values, Changes: changes}, nil
}

// resolveValues keeps explicit flags authoritative and computes defaults from earlier answers.
func (m ResourceMaker) resolveValues(input ResourceInput) (ResourceValues, error) {
	c := console.Default()
	interactive := c.IsInteractive() && m.needsInput(input)
	values := make(ResourceValues, len(m.Fields))
	for _, field := range m.Fields {
		value := strings.TrimSpace(input[field.Name])
		if value == "" {
			if field.Default != nil {
				value = strings.TrimSpace(field.Default(values))
			}
			if interactive && (field.Required || field.PromptWhenInteractive) {
				answer, err := field.ask(c, value)
				if err != nil {
					return nil, err
				}
				values[field.Name] = answer
				continue
			}
		}
		if value == "" && field.Required {
			return nil, m.missingFieldError(field)
		}
		if err := field.validate(value); err != nil {
			return nil, err
		}
		values[field.Name] = value
	}
	return values, nil
}

// needsInput prevents optional questions from blocking a complete command.
func (m ResourceMaker) needsInput(input ResourceInput) bool {
	for _, field := range m.Fields {
		if field.Required && strings.TrimSpace(input[field.Name]) == "" {
			return true
		}
	}
	return false
}

// validate applies the same field rules to arguments, defaults and prompt answers.
func (field ResourceField) validate(value string) error {
	if value != "" && field.Validate != nil {
		return field.Validate(value)
	}
	return nil
}

// ask retries only the current field so an invalid answer never loses earlier input.
func (field ResourceField) ask(c *console.Console, fallback string) (string, error) {
	label := resourceFieldPromptLabel(field)
	if hint := strings.TrimSpace(field.Description); hint != "" {
		c.Println(c.Colorize(console.ColorGray, hint))
	}
	if field.Required && fallback == "" {
		return c.AskRequired(label, field.validate)
	}
	for {
		var answer string
		var err error
		if fallback != "" {
			answer, err = c.AskDefault(label, fallback)
		} else {
			answer, err = c.Ask(label)
		}
		if err != nil {
			return "", err
		}
		if err := field.validate(answer); err != nil {
			c.Warn(err.Error())
			continue
		}
		return answer, nil
	}
}

// missingFieldError builds the clean non-interactive missing field error.
func (m ResourceMaker) missingFieldError(field ResourceField) error {
	label := strings.TrimSpace(field.Label)
	if label == "" {
		label = field.Name
	}
	message := fmt.Sprintf("missing %s", strings.ToLower(label))
	if example := m.firstExample(); example != "" {
		message += "\nexample: " + example
	}
	return fmt.Errorf("%s", message)
}

// firstExample returns the first configured command example.
func (m ResourceMaker) firstExample() string {
	for _, example := range m.Examples {
		if clean := strings.TrimSpace(example); clean != "" {
			return clean
		}
	}
	return ""
}

// resourceFieldPromptLabel returns the display label for a field prompt.
func resourceFieldPromptLabel(field ResourceField) string {
	label := strings.TrimSpace(field.Prompt)
	if label == "" {
		label = strings.TrimSpace(field.Label)
	}
	if label == "" {
		label = field.Name
	}
	return label
}
