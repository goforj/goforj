package forj

import (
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
	"goforj.dev/internal/logger"
)

// projectAuthoringCommands carries commands that create or reconcile generated project structure.
type projectAuthoringCommands struct {
	generate   generate.Cmd
	newProject NewProjectCmd
	makeApp    makeapp.Cmd
	render     RenderCmd
	envInit    EnvInitCmd
	envSet     EnvSetCmd
	envCheck   EnvCheckCmd
}

// NewProjectAuthoringCommands constructs the project-authoring family from its shared renderer dependencies.
func NewProjectAuthoringCommands(appLogger *logger.AppLogger, renderer *ProjectRenderer) *projectAuthoringCommands {
	return &projectAuthoringCommands{
		generate:   *generate.NewCmd(),
		newProject: *NewNewProjectCmd(appLogger, renderer),
		makeApp:    *makeapp.NewCmd(appLogger, renderer),
		render:     *NewCmd(appLogger, renderer),
		envInit:    EnvInitCmd{},
		envSet:     *NewEnvSetCmd(),
		envCheck:   EnvCheckCmd{},
	}
}

// buildCommands carries commands that compile GoForj or prepare build artifacts.
type buildCommands struct {
	build           build.Cmd
	apiIndex        apiindex.Cmd
	validateOpenAPI apiindex.ValidateOpenAPICmd
	buildBinary     BuildBinaryCmd
}

// NewBuildCommands constructs the build family around one API index runner.
func NewBuildCommands(appLogger *logger.AppLogger, runner *apiindex.Runner) *buildCommands {
	return &buildCommands{
		build:           *build.NewCmd(appLogger, runner),
		apiIndex:        *apiindex.NewCmd(runner),
		validateOpenAPI: *apiindex.NewValidateOpenAPICmd(build.ActiveApp),
		buildBinary:     *NewBuildBinaryCmd(appLogger),
	}
}

// runtimeCommands carries commands that start, supervise, or stop an App runtime.
type runtimeCommands struct {
	dev       DevCmd
	devStatus DevStatusCmd
	down      DownCmd
	run       build.RunCmd
}

// NewRuntimeCommands constructs the runtime family around its shared logger and API index runner.
func NewRuntimeCommands(appLogger *logger.AppLogger, runner *apiindex.Runner) *runtimeCommands {
	return &runtimeCommands{
		dev:       DevCmd{},
		devStatus: DevStatusCmd{},
		down:      *NewDownCmd(appLogger),
		run:       *build.NewRunCmd(appLogger, runner),
	}
}

// atlasCommands carries the Atlas support commands as one composition unit.
type atlasCommands struct {
	install    install.InstallCmd
	update     install.UpdateCmd
	doctor     install.DoctorCmd
	listSkills skills.ListSkillsCmd
	makeSkill  skills.MakeSkillCmd
	mcp        atlas.MCPCmd
	eval       command.EvalCmd
}

// NewAtlasCommands constructs the complete dependency-free Atlas command family.
func NewAtlasCommands() *atlasCommands {
	return &atlasCommands{}
}

// testCommands carries framework test and diagnostic commands as one composition unit.
type testCommands struct {
	render      TestRenderCmd
	renders     TestRendersCmd
	integration TestIntegrationCmd
	console     TestConsoleCmd
	openAPI     TestOpenAPICmd
}

// NewTestCommands constructs the complete test family from its shared logger.
func NewTestCommands(appLogger *logger.AppLogger) *testCommands {
	return &testCommands{
		render:      *NewTestRenderCmd(appLogger),
		renders:     *NewTestRendersCmd(),
		integration: *NewTestIntegrationCmd(appLogger),
		console:     *NewTestConsoleCmd(),
		openAPI:     *NewTestOpenAPICmd(appLogger),
	}
}

// benchmarkCommands carries runtime measurement and profiling commands as one composition unit.
type benchmarkCommands struct {
	inspectOverhead bench.InspectOverheadMeasureCmd
	loggerOverhead  bench.LoggerOverheadMeasureCmd
	httpLive        bench.HTTPLiveProfileCmd
	httpRuntime     bench.HTTPRuntimeProfileCmd
	metricsOverhead bench.MetricsOverheadMeasureCmd
}

// NewBenchmarkCommands constructs the complete benchmark family from its shared logger.
func NewBenchmarkCommands(appLogger *logger.AppLogger) *benchmarkCommands {
	return &benchmarkCommands{
		inspectOverhead: *bench.NewInspectOverheadMeasureCmd(appLogger),
		loggerOverhead:  *bench.NewLoggerOverheadMeasureCmd(appLogger),
		httpLive:        *bench.NewHTTPLiveProfileCmd(appLogger),
		httpRuntime:     *bench.NewHTTPRuntimeProfileCmd(appLogger),
		metricsOverhead: *bench.NewMetricsOverheadMeasureCmd(appLogger),
	}
}

// scenarioCommands carries scenario inventory, generation, and execution commands as one composition unit.
type scenarioCommands struct {
	list     ScenarioListCmd
	generate ScenarioGenerateCmd
	test     ScenarioTestCmd
}

// NewScenarioCommands constructs the complete scenario family from its shared logger.
func NewScenarioCommands(appLogger *logger.AppLogger) *scenarioCommands {
	return &scenarioCommands{
		list:     *NewScenarioListCmd(),
		generate: *NewScenarioGenerateCmd(),
		test:     *NewScenarioTestCmd(appLogger),
	}
}

// backupCommands carries backup planning and execution commands as one composition unit.
type backupCommands struct {
	plan    backupcli.PlanCmd
	list    backupcli.ListCmd
	create  backupcli.CreateCmd
	verify  backupcli.VerifyCmd
	restore backupcli.RestoreCmd
	prune   backupcli.PruneCmd
	status  backupcli.StatusCmd
}

// NewBackupCommands constructs the complete dependency-free backup command family.
func NewBackupCommands() *backupCommands {
	return &backupCommands{
		plan:    *backupcli.NewPlanCmd(),
		list:    *backupcli.NewListCmd(),
		create:  *backupcli.NewCreateCmd(),
		verify:  *backupcli.NewVerifyCmd(),
		restore: *backupcli.NewRestoreCmd(),
		prune:   *backupcli.NewPruneCmd(),
		status:  *backupcli.NewStatusCmd(),
	}
}
