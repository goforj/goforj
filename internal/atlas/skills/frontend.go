package skills

import "embed"

// frontendWorkflow keeps design, implementation and review in the same order for every starter.
func frontendWorkflow(components string) string {
	return "For a new interface or redesign, use goforj-frontend-app-builder to plan the main task. " +
		"Use " + components + " to compose the installed components. " +
		"Follow explicit design requests. By default, reuse the installed kit without asking for a style choice. " +
		"Choose a different component or layout when it better serves the audience or task. Preserve routing, authentication and existing themes. " +
		"For new screens without a brand palette, start with the starter's neutral surfaces. Reserve color for actions, selection, status and artwork. " +
		"Only after the interface works, use goforj-impeccable for review and refinement. " +
		"Finish with goforj-ui-quality-gates. Run its review.mjs against the built App, inspect the captures, fix issues and retest. " +
		"Test persistence, failed saves and retry, refresh and browser history on desktop and phone. " +
		"Use local skills when available. For a small change, follow the existing design and check the affected states."
}

// vueApplication describes routing and persistence responsibilities of the Vue starter.
//
//go:embed frontend/vue-application.md
var vueApplication string

// frontendBuilder sets the product direction before implementation.
//
//go:embed frontend/frontend-app-builder.md
var frontendBuilder string

// shadcnVue describes the local components and starter navigation.
//
//go:embed frontend/shadcn-vue.md
var shadcnVue string

// shadcnReact follows the React starter's router and component APIs.
//
//go:embed frontend/shadcn-react.md
var shadcnReact string

// templComponents covers server-rendered components and htmx updates.
//
//go:embed frontend/templ-components.md
var templComponents string

// impeccable reviews the working App without choosing a second design direction.
//
//go:embed frontend/impeccable.md
var impeccable string

// qualityGates explains how to audit the built frontend and exercise its workflows.
//
//go:embed frontend/ui-quality-gates/SKILL.md
var qualityGates string

// reviewFiles keeps the browser runner and its pinned dependency manifest together.
//
//go:embed frontend/ui-quality-gates/review.mjs frontend/ui-quality-gates/tools-lock.json
var reviewFiles embed.FS

// frontendSkills supplies the shared design and review stages for supported starter kits.
var frontendSkills = []Skill{
	skill("goforj-frontend-app-builder", "Plan a new interface or redesign around its audience and main task.", frontendBuilder),
	skill("goforj-impeccable", "Review and refine an implemented interface after its main workflow works.", impeccable),
	skill("goforj-ui-quality-gates", "Audit a built App in a browser and verify its critical interactions.", qualityGates),
}

// componentSkills pairs each starter with its own navigation and component APIs.
var componentSkills = []Skill{
	skill("goforj-shadcn-vue", "Compose the installed shadcn-vue controls, navigation and theme.", shadcnVue),
	skill("goforj-shadcn-react", "Compose the installed shadcn/ui controls with React Router.", shadcnReact),
	skill("goforj-templ-components", "Compose templ components, Basecoat styles and htmx responses.", templComponents),
}
