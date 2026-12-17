package workflows

import (
	"regexp"
	"slices"
	"strings"

	"goforj.dev/internal/atlas/skills"
)

// frameworkDocs adds the requested sections without losing specialized workflow references.
func frameworkDocs(task string, refs []DocReference) []DocReference {
	if task == "" {
		return refs
	}
	out := slices.Clone(refs)
	lower := strings.ToLower(task)
	for _, guide := range skills.FrameworkGuides() {
		for _, topic := range guide.Topics {
			if !topic.Matches(lower) {
				continue
			}
			if topic.Path == "applications/search" && hasTaskPrefix(lower, "search docs", "search documentation", "search logs", "search code") {
				continue
			}
			ref := frameworkReference(guide.Name, topic)
			// Preserve the section selected by a specialized workflow for the same page.
			i := slices.IndexFunc(out, func(existing DocReference) bool { return existing.Path == ref.Path })
			if i < 0 {
				out = append(out, ref)
			} else if out[i].Reason == "" {
				out[i].Reason = ref.Reason
			}
		}
	}

	return out
}

// frameworkReference preserves implementation advice when the docs provider is unavailable.
func frameworkReference(name string, topic skills.Topic) DocReference {
	return DocReference{Path: topic.Path + ".md", Heading: topic.Heading, Reason: name + ". " + topic.Action + " " + topic.Check}
}

// init gives in-place changes their own build and test plan instead of scaffolding a controller.
func init() {
	for _, guide := range skills.FrameworkGuides() {
		for _, topic := range guide.Topics {
			files := []string{"{composition}/routes.go"}
			switch topic.Path {
			case "applications/http-clients", "applications/services", "data/cache-patterns", "data/storage-patterns":
				files = []string{"{wire}/inject_services_app.go"}
			case "operations/logging", "applications/tracing":
				files = []string{"{composition}"}
			case "applications/cookies", "applications/csrf-protection", "applications/rate-limiting",
				"applications/middleware", "applications/url-generation", "security/sessions-cookies",
				"applications/requests-validation", "applications/websockets", "applications/error-handling",
				"applications/requests", "applications/responses-errors":
			default:
				continue
			}
			registerApplicationWorkflow(applicationWorkflowDefinition{
				id:        "goforj-" + strings.Split(topic.Path, "/")[1],
				docsTopic: topic.Matches,
				matches:   func(task string) bool { return frameworkChange(topic, task) },
				files:     files,
				commands:  []string{"{build}", "go test ./..."},
				docs:      []DocReference{frameworkReference(guide.Name, topic)},
				steps: []PlanStep{
					{Action: topic.Action, Purpose: "follow " + guide.Name + " in the owning App"},
					{Action: "{build}", Purpose: "regenerate and check the selected App's wiring"},
					{Action: topic.Check, Purpose: "verify the requested behavior"},
				},
			})
		}
	}
}

var newHTTPMethod = regexp.MustCompile("\\b(add|create|expose|implement) +((a|an) +)?`?(get|post|patch|put|delete) +/")

// frameworkChange limits focused plans to tasks without a more specific generator or resource workflow.
func frameworkChange(topic skills.Topic, task string) bool {
	if !topic.Matches(task) {
		return false
	}
	if newHTTPMethod.MatchString(task) || catalogSearchTask(task) || isFeatureRolloutTask(task) || isNotificationTask(task) || isEmailNotificationTask(task) {
		return false
	}
	if containsAny(task, "missing dependency", "no provider", "wire failure", "make:", "named cache", "named storage", "named disk") ||
		hasTaskWord(task, "migration", "database", "repository", "transaction", "queue", "job", "schedule", "command", "event", "debug", "diagnose", "model", "schema", "subscriber", "worker", "cron", "scheduler") {
		return false
	}
	for _, match := range applicationSurfacePattern.FindAllString(task, -1) {
		if !existingSurface(match) {
			return false
		}
	}
	switch topic.Path {
	case "applications/requests-validation":
		return containsAny(task, "request", "body", "input", "payload", "patch", "bindvalid", "json")
	case "applications/requests", "applications/responses-errors":
		return containsAny(task, "existing", "header", "query parameter", "path parameter", "return json", "redirect", "no content")
	case "operations/logging":
		return !containsAny(task, "investigate", "troubleshoot", "runtime failure")
	}
	return true
}

// existingSurface distinguishes adding a policy to a route from adding the route itself.
func existingSurface(match string) bool {
	return hasTaskWord(match, "existing", "current", "to", "in", "for", "on")
}
