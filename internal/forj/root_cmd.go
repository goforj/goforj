package forj

import (
	"goforj.dev/command"
	"goforj.dev/internal/apiindex"
	"goforj.dev/internal/atlas"
	evalcommand "goforj.dev/internal/atlas/eval/command"
	"goforj.dev/internal/atlas/install"
	"goforj.dev/internal/atlas/skills"
	"goforj.dev/internal/backupcli"
	"goforj.dev/internal/bench"
	"goforj.dev/internal/build"
	"goforj.dev/internal/deploy"
	"goforj.dev/internal/forj/makeapp"
	"goforj.dev/internal/generate"
)

// RootCmd owns framework-level commands while app-owned commands are reached through delegation.
type RootCmd struct {
	Dev                       bool
	BuildCmd                  build.Cmd
	APIIndexCmd               apiindex.Cmd
	ValidateOpenAPICmd        apiindex.ValidateOpenAPICmd
	GenerateCmd               generate.Cmd
	NewProjectCmd             NewProjectCmd
	AtlasInstallCmd           install.InstallCmd
	AtlasUpdateCmd            install.UpdateCmd
	AtlasDoctorCmd            install.DoctorCmd
	AtlasListSkillsCmd        skills.ListSkillsCmd
	AtlasMakeSkillCmd         skills.MakeSkillCmd
	AtlasMCPCmd               atlas.MCPCmd
	AtlasEvalCmd              evalcommand.EvalCmd
	MakeAppCmd                makeapp.Cmd
	ResourcesListCmd          ResourcesListCmd
	ResourcesShowCmd          ResourcesShowCmd
	ProjectDescribeCmd        ProjectDescribeCmd
	LocalProvidersCmd         LocalProvidersCmd
	ProjectRenameModuleCmd    ProjectRenameModuleCmd
	DevCmd                    DevCmd
	DevStatusCmd              DevStatusCmd
	UpCmd                     UpCmd
	DownCmd                   DownCmd
	PSCmd                     PSCmd
	LogsCmd                   LogsCmd
	StartCmd                  StartCmd
	StopCmd                   StopCmd
	RestartCmd                RestartCmd
	HostProvisionCmd          HostProvisionCmd
	DeployStatusCmd           deploy.StatusCmd
	DeploySettingsCmd         deploy.SettingsCmd
	DeployListenCmd           deploy.ListenCmd
	DeployCICmd               deploy.CICmd
	DeployRollbackCmd         deploy.RollbackCmd
	DeployUnrouteCmd          deploy.UnrouteCmd
	DeployRenderCmd           deploy.RenderCmd
	DeployCmd                 deploy.Cmd
	UseCmd                    deploy.UseCmd
	BuildBinaryCmd            BuildBinaryCmd
	TestRenderCmd             TestRenderCmd
	TestRendersCmd            TestRendersCmd
	TestIntegrationCmd        TestIntegrationCmd
	InspectOverheadMeasureCmd bench.InspectOverheadMeasureCmd
	LoggerOverheadMeasureCmd  bench.LoggerOverheadMeasureCmd
	HTTPLiveProfileCmd        bench.HTTPLiveProfileCmd
	HTTPRuntimeProfileCmd     bench.HTTPRuntimeProfileCmd
	MetricsOverheadMeasureCmd bench.MetricsOverheadMeasureCmd
	TestConsoleCmd            TestConsoleCmd
	TestOpenAPICmd            TestOpenAPICmd
	ScenarioListCmd           ScenarioListCmd
	ScenarioGenerateCmd       ScenarioGenerateCmd
	ScenarioTestCmd           ScenarioTestCmd
	RenderCmd                 RenderCmd
	ResourceMigrationCmd      ResourceMigrationCmd
	EnvInitCmd                EnvInitCmd
	EnvSetCmd                 EnvSetCmd
	EnvCheckCmd               EnvCheckCmd
	RunCmd                    build.RunCmd
	BackupPlanCmd             backupcli.PlanCmd
	BackupListCmd             backupcli.ListCmd
	BackupCreateCmd           backupcli.CreateCmd
	BackupVerifyCmd           backupcli.VerifyCmd
	BackupRestoreCmd          backupcli.RestoreCmd
	BackupPruneCmd            backupcli.PruneCmd
	BackupStatusCmd           backupcli.StatusCmd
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

// CommandList exposes the wired command instances in declaration order.
func (r *RootCmd) CommandList() []command.Definition {
	return []command.Definition{
		&r.BuildCmd,
		&r.APIIndexCmd,
		&r.ValidateOpenAPICmd,
		&r.GenerateCmd,
		&r.NewProjectCmd,
		&r.AtlasInstallCmd,
		&r.AtlasUpdateCmd,
		&r.AtlasDoctorCmd,
		&r.AtlasListSkillsCmd,
		&r.AtlasMakeSkillCmd,
		&r.AtlasMCPCmd,
		&r.AtlasEvalCmd,
		&r.MakeAppCmd,
		&r.ResourcesListCmd,
		&r.ResourcesShowCmd,
		&r.ProjectDescribeCmd,
		&r.LocalProvidersCmd,
		&r.ProjectRenameModuleCmd,
		&r.DevCmd,
		&r.DevStatusCmd,
		&r.UpCmd,
		&r.DownCmd,
		&r.PSCmd,
		&r.LogsCmd,
		&r.StartCmd,
		&r.StopCmd,
		&r.RestartCmd,
		&r.HostProvisionCmd,
		&r.DeployRenderCmd,
		&r.DeployStatusCmd,
		&r.DeploySettingsCmd,
		&r.DeployListenCmd,
		&r.DeployCICmd,
		&r.DeployRollbackCmd,
		&r.DeployUnrouteCmd,
		&r.DeployCmd,
		&r.UseCmd,
		&r.BuildBinaryCmd,
		&r.TestRenderCmd,
		&r.TestRendersCmd,
		&r.TestIntegrationCmd,
		&r.InspectOverheadMeasureCmd,
		&r.LoggerOverheadMeasureCmd,
		&r.HTTPLiveProfileCmd,
		&r.HTTPRuntimeProfileCmd,
		&r.MetricsOverheadMeasureCmd,
		&r.TestConsoleCmd,
		&r.TestOpenAPICmd,
		&r.ScenarioListCmd,
		&r.ScenarioGenerateCmd,
		&r.ScenarioTestCmd,
		&r.RenderCmd,
		&r.ResourceMigrationCmd,
		&r.EnvInitCmd,
		&r.EnvSetCmd,
		&r.EnvCheckCmd,
		&r.RunCmd,
		&r.BackupPlanCmd,
		&r.BackupListCmd,
		&r.BackupCreateCmd,
		&r.BackupVerifyCmd,
		&r.BackupRestoreCmd,
		&r.BackupPruneCmd,
		&r.BackupStatusCmd,
	}
}

// Define exposes the developer switch to every subcommand.
func (r *RootCmd) Define(cmd *command.Command) {
	cmd.Name("goforj").Summary("GoForj CLI\n  The composable stack for building with Go.")
	cmd.Flag(&r.Dev).Alias("x").Env("FORJ_DEV").Hidden()
}
