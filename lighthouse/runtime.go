package lighthouse

import (
	"context"
	"sync"

	"goforj.dev/lighthouse/telemetry"
	"goforj.dev/web"
)

// Capability registers the commands an App process can serve when its agent starts.
type Capability func(context.Context, *Agent)

// LogSource connects the process logger to the shared agent.
type LogSource interface {
	// AddLighthouseSink subscribes the agent to the App's log stream.
	AddLighthouseSink(func(LogEntry))
}

// InspectSource binds the shared App history to the publishers for its running agents.
type InspectSource[R routedRecord[R]] interface {
	// BindLighthouse connects capture and delivery to the same source routing table.
	BindLighthouse(telemetry.InspectSink[R])
}

// Agents creates the independently runnable Lighthouse agents for one App.
type Agents struct {
	startInspects func(context.Context, *Agent)
}

// NewAgents shares one inspect router across the processes hosted in the same binary.
func NewAgents[R routedRecord[R]](inspects InspectSource[R], metrics InspectMetrics) *Agents {
	router := &InspectRouter[R]{}
	bind := sync.OnceFunc(func() { inspects.BindLighthouse(router) })
	return &Agents{startInspects: func(ctx context.Context, agent *Agent) {
		router.start(ctx, agent, metrics)
		bind()
	}}
}

// HTTPAgent is the agent started by the HTTP server.
type HTTPAgent struct{ *processAgent }

// JobsAgent is the agent started by the queue worker.
type JobsAgent struct{ *processAgent }

// ScheduleAgent is the agent started by the scheduler.
type ScheduleAgent struct{ *processAgent }

// HTTP creates the HTTP agent with the App's selected capabilities.
func (a *Agents) HTTP(capabilities ...Capability) *HTTPAgent {
	return &HTTPAgent{a.process("http", capabilities)}
}

// Jobs creates the jobs agent with the App's queues and benchmark suites.
func (a *Agents) Jobs(capabilities ...Capability) *JobsAgent {
	return &JobsAgent{a.process("jobs", capabilities)}
}

// Schedules creates the scheduler agent with the App's schedule controls.
func (a *Agents) Schedules(capabilities ...Capability) *ScheduleAgent {
	return &ScheduleAgent{a.process("scheduler", capabilities)}
}

type processAgent struct {
	*Agents
	agent        *Agent
	capabilities []Capability
}

// process captures the process identity at construction and defers connecting until Start.
func (a *Agents) process(source string, capabilities []Capability) *processAgent {
	return &processAgent{Agents: a, agent: NewAgent(LoadAgentConfig(source)), capabilities: capabilities}
}

// Start subscribes to App telemetry and connects the agent for the lifetime of ctx.
func (r *processAgent) Start(ctx context.Context, logs LogSource) {
	if !Enabled() {
		return
	}
	agent := r.agent
	warnings, _ := logs.(authWarningLogger)
	logs.AddLighthouseSink(NewLogSink(agent))
	r.startInspects(ctx, agent)
	agent.RegisterCapability("inspects")
	agent.RegisterCapability("cli")
	registerCLI(ctx, agent)
	for _, capability := range r.capabilities {
		capability(ctx, agent)
	}
	go func() { _ = agent.start(ctx, warnings) }()
}

// Routes reads the current route groups when the operator requests the HTTP route list.
func Routes(groups func() []web.RouteGroup) Capability {
	return func(_ context.Context, agent *Agent) {
		agent.RegisterCapability("routes")
		agent.RegisterCommand("routes:list", func(Command) (any, error) {
			return map[string]any{"routes": web.BuildRouteEntries(groups())}, nil
		})
	}
}

// registerCLI binds the App's command inventory and command runner to its agent.
func registerCLI(ctx context.Context, agent *Agent) {
	agent.RegisterCommand("cli:run", func(cmd Command) (any, error) {
		params, err := Decode[struct {
			Args []string `json:"args"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		result, _ := RunCLICommand(ctx, params.Args)
		return map[string]any{"result": result}, nil
	})

	agent.RegisterCommand("cli:list", func(cmd Command) (any, error) {
		commands, err := ListCLICommands(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"commands": commands}, nil
	})
}
