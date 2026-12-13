package forj

import (
	"github.com/alecthomas/kong"
	"goforj.dev/internal/apiindex"
	"goforj.dev/internal/atlas"
	"goforj.dev/internal/atlas/eval/command"
	"goforj.dev/internal/atlas/install"
	"goforj.dev/internal/atlas/skills"
	"goforj.dev/internal/backupcli"
	"goforj.dev/internal/bench"
	"goforj.dev/internal/build"
	"goforj.dev/internal/forj/makeapp"
	"goforj.dev/internal/generate"
)

// RootCmd owns framework-level commands while app-owned commands are reached through delegation.
type RootCmd struct {
	Version                   kong.VersionFlag                `help:"Show version information" version:"${version}"`
	Dev                       bool                            `name:"dev" aliases:"x" env:"FORJ_DEV" help:"Show developer/maintainer commands in help output" hidden:""`
	BuildCmd                  build.Cmd                       `cmd:""`
	APIIndexCmd               apiindex.Cmd                    `cmd:""`
	ValidateOpenAPICmd        apiindex.ValidateOpenAPICmd     `cmd:""`
	GenerateCmd               generate.Cmd                    `cmd:""`
	NewProjectCmd             NewProjectCmd                   `cmd:""`
	AtlasInstallCmd           install.InstallCmd              `cmd:""`
	AtlasUpdateCmd            install.UpdateCmd               `cmd:""`
	AtlasDoctorCmd            install.DoctorCmd               `cmd:""`
	AtlasListSkillsCmd        skills.ListSkillsCmd            `cmd:""`
	AtlasMakeSkillCmd         skills.MakeSkillCmd             `cmd:""`
	AtlasMCPCmd               atlas.MCPCmd                    `cmd:""`
	AtlasEvalCmd              command.EvalCmd                 `cmd:""`
	MakeAppCmd                makeapp.Cmd                     `cmd:""`
	ResourcesListCmd          ResourcesListCmd                `cmd:""`
	ResourcesShowCmd          ResourcesShowCmd                `cmd:""`
	ProjectDescribeCmd        ProjectDescribeCmd              `cmd:""`
	LocalProvidersCmd         LocalProvidersCmd               `cmd:""`
	ProjectRenameModuleCmd    ProjectRenameModuleCmd          `cmd:""`
	DevCmd                    DevCmd                          `cmd:""`
	DevStatusCmd              DevStatusCmd                    `cmd:""`
	DownCmd                   DownCmd                         `cmd:""`
	BuildBinaryCmd            BuildBinaryCmd                  `cmd:""`
	TestRenderCmd             TestRenderCmd                   `cmd:""`
	TestRendersCmd            TestRendersCmd                  `cmd:""`
	TestIntegrationCmd        TestIntegrationCmd              `cmd:""`
	InspectOverheadMeasureCmd bench.InspectOverheadMeasureCmd `cmd:""`
	LoggerOverheadMeasureCmd  bench.LoggerOverheadMeasureCmd  `cmd:""`
	HTTPLiveProfileCmd        bench.HTTPLiveProfileCmd        `cmd:""`
	HTTPRuntimeProfileCmd     bench.HTTPRuntimeProfileCmd     `cmd:""`
	MetricsOverheadMeasureCmd bench.MetricsOverheadMeasureCmd `cmd:""`
	TestConsoleCmd            TestConsoleCmd                  `cmd:""`
	TestOpenAPICmd            TestOpenAPICmd                  `cmd:""`
	ScenarioListCmd           ScenarioListCmd                 `cmd:""`
	ScenarioGenerateCmd       ScenarioGenerateCmd             `cmd:""`
	ScenarioTestCmd           ScenarioTestCmd                 `cmd:""`
	RenderCmd                 RenderCmd                       `cmd:""`
	ResourceMigrationCmd      ResourceMigrationCmd            `cmd:""`
	EnvInitCmd                EnvInitCmd                      `cmd:""`
	EnvSetCmd                 EnvSetCmd                       `cmd:""`
	EnvCheckCmd               EnvCheckCmd                     `cmd:""`
	RunCmd                    build.RunCmd                    `cmd:""`
	BackupPlanCmd             backupcli.PlanCmd               `cmd:""`
	BackupListCmd             backupcli.ListCmd               `cmd:""`
	BackupCreateCmd           backupcli.CreateCmd             `cmd:""`
	BackupVerifyCmd           backupcli.VerifyCmd             `cmd:""`
	BackupRestoreCmd          backupcli.RestoreCmd            `cmd:""`
	BackupPruneCmd            backupcli.PruneCmd              `cmd:""`
	BackupStatusCmd           backupcli.StatusCmd             `cmd:""`
}

// NewRootCmd wires only native framework commands so generated app generators do not appear in forj help.
func NewRootCmd(
	authoring *projectAuthoringCommands,
	builds *buildCommands,
	runtime *runtimeCommands,
	atlasCommands *atlasCommands,
	tests *testCommands,
	benchmarks *benchmarkCommands,
	scenarios *scenarioCommands,
	backups *backupCommands,
) *RootCmd {
	return &RootCmd{
		BuildCmd:                  builds.build,
		APIIndexCmd:               builds.apiIndex,
		ValidateOpenAPICmd:        builds.validateOpenAPI,
		GenerateCmd:               authoring.generate,
		NewProjectCmd:             authoring.newProject,
		AtlasInstallCmd:           atlasCommands.install,
		AtlasUpdateCmd:            atlasCommands.update,
		AtlasDoctorCmd:            atlasCommands.doctor,
		AtlasListSkillsCmd:        atlasCommands.listSkills,
		AtlasMakeSkillCmd:         atlasCommands.makeSkill,
		AtlasMCPCmd:               atlasCommands.mcp,
		AtlasEvalCmd:              atlasCommands.eval,
		MakeAppCmd:                authoring.makeApp,
		ProjectDescribeCmd:        ProjectDescribeCmd{},
		ProjectRenameModuleCmd:    ProjectRenameModuleCmd{},
		DevCmd:                    runtime.dev,
		DevStatusCmd:              runtime.devStatus,
		DownCmd:                   runtime.down,
		BuildBinaryCmd:            builds.buildBinary,
		TestRenderCmd:             tests.render,
		TestRendersCmd:            tests.renders,
		TestIntegrationCmd:        tests.integration,
		InspectOverheadMeasureCmd: benchmarks.inspectOverhead,
		LoggerOverheadMeasureCmd:  benchmarks.loggerOverhead,
		HTTPLiveProfileCmd:        benchmarks.httpLive,
		HTTPRuntimeProfileCmd:     benchmarks.httpRuntime,
		MetricsOverheadMeasureCmd: benchmarks.metricsOverhead,
		TestConsoleCmd:            tests.console,
		TestOpenAPICmd:            tests.openAPI,
		ScenarioListCmd:           scenarios.list,
		ScenarioGenerateCmd:       scenarios.generate,
		ScenarioTestCmd:           scenarios.test,
		RenderCmd:                 authoring.render,
		EnvInitCmd:                authoring.envInit,
		EnvSetCmd:                 authoring.envSet,
		EnvCheckCmd:               authoring.envCheck,
		RunCmd:                    runtime.run,
		BackupPlanCmd:             backups.plan,
		BackupListCmd:             backups.list,
		BackupCreateCmd:           backups.create,
		BackupVerifyCmd:           backups.verify,
		BackupRestoreCmd:          backups.restore,
		BackupPruneCmd:            backups.prune,
		BackupStatusCmd:           backups.status,
	}
}
