package skills

import "embed"

// vueWorkflow keeps the design and review stages in the same order across native instructions and MCP.
const vueWorkflow = "For a new Vue interface or redesign, use goforj-frontend-app-builder to plan the main task. " +
	"Use goforj-shadcn-vue to compose the installed components. " +
	"Only after the interface works, use goforj-impeccable for review and refinement. " +
	"Finish with goforj-ui-quality-gates. Run its review.mjs against the built App, inspect the captures, fix issues and retest. " +
	"Use the local skills when available. For a small change, follow the existing design and check the affected states."

// vueApplication describes routing and persistence responsibilities of the Vue starter.
//
//go:embed vue-application.md
var vueApplication string

// frontendBuilder sets the product direction before implementation.
//
//go:embed vue/frontend-app-builder.md
var frontendBuilder string

// shadcnVue describes the local components and starter navigation.
//
//go:embed vue/shadcn-vue.md
var shadcnVue string

// impeccable reviews the working App without choosing a second design direction.
//
//go:embed vue/impeccable.md
var impeccable string

// qualityGates explains how to audit the built frontend and exercise its workflows.
//
//go:embed vue/ui-quality-gates/SKILL.md
var qualityGates string

// reviewFiles keeps the browser runner and its pinned dependency manifest together.
//
//go:embed vue/ui-quality-gates/review.mjs vue/ui-quality-gates/tools-lock.json
var reviewFiles embed.FS

// vueSkills contains the companions installed with the Vue starter.
var vueSkills = []Skill{
	skill("goforj-frontend-app-builder", "Plan a new Vue surface or redesign around its audience and main task.", frontendBuilder),
	skill("goforj-shadcn-vue", "Compose the installed shadcn-vue controls, navigation and theme.", shadcnVue),
	skill("goforj-impeccable", "Review and refine an implemented Vue interface after its main workflow works.", impeccable),
	skill("goforj-ui-quality-gates", "Audit a built Vue App in a browser and verify its critical interactions.", qualityGates),
}
