// Package queueview exposes the App queue inventory, history and job controls.
package queueview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"goforj.dev/lighthouse"
	"goforj.dev/queue"
)

type console struct {
	handlers map[string]lighthouse.CommandHandler
	backend  *queue.Queue
}

// Commands registers queue controls and benchmark tasks on the queues owned by this process.
func Commands(r Manager, registerWorker func(*queue.Queue)) lighthouse.Capability {
	return func(ctx context.Context, agent *lighthouse.Agent) {
		agent.RegisterCapability("jobs")
		queues := lighthouseQueueInstances(r)
		if len(queues) > 0 {
			agent.RegisterCapability("queue")
		}
		for _, q := range queues {
			registerWorker(q)
		}
		for name, handler := range handlersFor(ctx, r.Default()) {
			agent.RegisterCommand(name, handler)
		}
		resources := newInventory(ctx, r)
		agent.RegisterCapability("queue:resources")
		agent.RegisterCommand("queue:resources", func(lighthouse.Command) (any, error) {
			return map[string]any{"resources": resources.list}, nil
		})
		agent.RegisterCommand("queue:resource", resources.run)
	}
}

// handlersFor binds each operation to one resource before it can reach a driver.
func handlersFor(ctx context.Context, q *queue.Queue) map[string]lighthouse.CommandHandler {
	c := console{backend: q, handlers: make(map[string]lighthouse.CommandHandler)}
	c.registerQueueCommands(ctx)
	return c.handlers
}

// register keeps the same operation set for default and named connections.
func (c *console) register(name string, h lighthouse.CommandHandler) { c.handlers[name] = h }

// registerQueueCommands attaches the operator controls implemented by the live queue.
func (c *console) registerQueueCommands(ctx context.Context) {
	c.registerQueueControlCommands(ctx)
	c.registerQueueHistoryCommands(ctx)
	c.registerQueueJobCommands(ctx)
}

// registerQueueControlCommands exposes queue state changes and inventory.
func (c *console) registerQueueControlCommands(ctx context.Context) {
	c.register("queue:queues", func(cmd lighthouse.Command) (any, error) {
		queues, err := c.queueSnapshots(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"queues": queues}, nil
	})

	c.register("queue:pause", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue string `json:"queue"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.Pause(ctx, queueName); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.register("queue:resume", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue string `json:"queue"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.Resume(ctx, queueName); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.register("queue:clear", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue string `json:"queue"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.ClearQueue(ctx, queueName); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
}

// registerQueueHistoryCommands exposes the queue backend's own activity history.
func (c *console) registerQueueHistoryCommands(ctx context.Context) {
	queueHistoryHandler := func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue  string `json:"queue"`
			Window string `json:"window"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		window := parseHistoryWindow(params.Window)
		points, err := c.queueHistory(ctx, queueName, window)
		if err != nil {
			return nil, err
		}
		return map[string]any{"points": points}, nil
	}

	c.register("queue:history", queueHistoryHandler)
	c.register("queue:metrics", queueHistoryHandler)

	c.register("queue:metrics:all", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queues []string `json:"queues"`
			Window string   `json:"window"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		if _, err := c.requireBackend(); err != nil {
			return nil, err
		}
		window := parseHistoryWindow(params.Window)
		queueNames, err := c.resolveQueueNames(ctx, params.Queues)
		if err != nil {
			return nil, err
		}
		pointsByQueue := make(map[string][]QueueMetricPoint, len(queueNames))
		for _, name := range queueNames {
			pointsByQueue[name], err = c.queueHistory(ctx, name, window)
			if err != nil {
				return nil, err
			}
		}
		return map[string]any{"points_by_queue": pointsByQueue}, nil
	})
}

// registerQueueJobCommands exposes individual job operations on the selected queue.
func (c *console) registerQueueJobCommands(ctx context.Context) {
	c.register("queue:jobs", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue    string `json:"queue"`
			State    string `json:"state"`
			Page     int    `json:"page"`
			PageSize int    `json:"page_size"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		list, err := backend.ListJobs(ctx, queue.ListJobsOptions{
			Queue:    queueName,
			State:    parseJobState(params.State),
			Page:     params.Page,
			PageSize: params.PageSize,
		})
		if err != nil {
			return nil, err
		}
		jobs := make([]jobDetail, 0, len(list.Jobs))
		for _, job := range list.Jobs {
			next := ""
			if job.NextProcessAt != nil && !job.NextProcessAt.IsZero() {
				next = job.NextProcessAt.Format(time.RFC3339)
			}
			completed := ""
			if job.CompletedAt != nil && !job.CompletedAt.IsZero() {
				completed = job.CompletedAt.Format(time.RFC3339)
			}
			jobs = append(jobs, jobDetail{
				JobSnapshot: JobSnapshot{
					ID:            job.ID,
					Type:          job.Type,
					Payload:       job.Payload,
					NextProcessAt: next,
					CompletedAt:   completed,
				},
				ApplicationType: queue.ResolveObservedJobType(job.Type, []byte(job.Payload)),
				Attempt:         job.Attempt,
				MaxRetry:        job.MaxRetry,
				LastError:       job.LastError,
			})
		}
		return map[string]any{"jobs": jobs, "total": list.Total}, nil
	})

	c.register("queue:job:cancel", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			ID string `json:"id"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		jobID, err := requireJobID(params.ID)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.CancelJob(ctx, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.register("queue:job:delete", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue string `json:"queue"`
			ID    string `json:"id"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		jobID, err := requireJobID(params.ID)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.DeleteJob(ctx, queueName, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.register("queue:job:retry", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queue string `json:"queue"`
			ID    string `json:"id"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		queueName, err := c.requireQueueName(params.Queue)
		if err != nil {
			return nil, err
		}
		jobID, err := requireJobID(params.ID)
		if err != nil {
			return nil, err
		}
		backend, err := c.requireBackend()
		if err != nil {
			return nil, err
		}
		if err := backend.RetryJob(ctx, queueName, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
}

// requireBackend rejects commands if the App has no configured queue.
func (c *console) requireBackend() (*queue.Queue, error) {
	if c.backend == nil {
		return nil, fmt.Errorf("queue is not configured")
	}
	return c.backend, nil
}

// requireQueueName resolves a console selection before issuing a queue operation.
func (c *console) requireQueueName(name string) (string, error) {
	queueName := strings.TrimSpace(name)
	if queueName == "" {
		return "", fmt.Errorf("queue is required")
	}
	return queueName, nil
}

// requireJobID rejects empty job identifiers before dispatch.
func requireJobID(id string) (string, error) {
	jobID := strings.TrimSpace(id)
	if jobID == "" {
		return "", fmt.Errorf("job id is required")
	}
	return jobID, nil
}

// queueSnapshots reads the active queue backend for the operator overview.
func (c *console) queueSnapshots(ctx context.Context) ([]QueueSnapshot, error) {
	if c.backend == nil {
		return nil, fmt.Errorf("queue is not configured")
	}
	snapshot, err := queueStats(ctx, c.backend)
	if err != nil {
		return nil, err
	}
	queues := make([]QueueSnapshot, 0, len(snapshot.ByQueue))
	names := make([]string, 0, len(snapshot.ByQueue))
	for name := range snapshot.ByQueue {
		names = append(names, name)
	}
	sort.Strings(names)
	now := time.Now().Format(time.RFC3339)
	for _, name := range names {
		counters := snapshot.ByQueue[name]
		queues = append(queues, QueueSnapshot{
			Name:      name,
			Pending:   int(counters.Pending),
			Active:    int(counters.Active),
			Scheduled: int(counters.Scheduled),
			Retry:     int(counters.Retry),
			Archived:  int(counters.Archived),
			Processed: int(counters.Processed),
			Failed:    int(counters.Failed),
			Paused:    counters.Paused > 0,
			Timestamp: now,
		})
	}
	return queues, nil
}

// queueHistory reads activity for the requested physical queue and window.
func (c *console) queueHistory(ctx context.Context, queueName string, window queue.QueueHistoryWindow) ([]QueueMetricPoint, error) {
	if c.backend == nil || queueName == "" {
		return nil, fmt.Errorf("queue is required")
	}
	return readQueueMetricPoints(ctx, c.backend, queueName, window)
}

// resolveQueueNames resolves the inventory when the console omits queue names.
func (c *console) resolveQueueNames(ctx context.Context, names []string) ([]string, error) {
	queueNames := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		queueNames = append(queueNames, name)
	}
	if len(queueNames) > 0 {
		return queueNames, nil
	}
	snapshot, err := queueStats(ctx, c.backend)
	if err != nil {
		return nil, err
	}
	for name := range snapshot.ByQueue {
		queueNames = append(queueNames, name)
	}
	sort.Strings(queueNames)
	return queueNames, nil
}

// queueStats reads the backend snapshot for a live queue.
func queueStats(ctx context.Context, queueInstance *queue.Queue) (queue.StatsSnapshot, error) {
	if queueInstance == nil {
		return queue.StatsSnapshot{}, fmt.Errorf("queue is not configured")
	}
	return queueInstance.Stats(ctx)
}

// parseJobState maps a console filter to the queue's job state.
func parseJobState(raw string) queue.JobState {
	switch raw {
	case string(queue.JobStateActive):
		return queue.JobStateActive
	case string(queue.JobStateScheduled):
		return queue.JobStateScheduled
	case string(queue.JobStateRetry):
		return queue.JobStateRetry
	case string(queue.JobStateArchived):
		return queue.JobStateArchived
	case string(queue.JobStateCompleted):
		return queue.JobStateCompleted
	case string(queue.JobStatePending), "":
		return queue.JobStatePending
	default:
		return queue.JobStatePending
	}
}

// parseHistoryWindow maps the console window to backend history retention.
func parseHistoryWindow(raw string) queue.QueueHistoryWindow {
	switch raw {
	case string(queue.QueueHistoryDay):
		return queue.QueueHistoryDay
	case string(queue.QueueHistoryWeek):
		return queue.QueueHistoryWeek
	case string(queue.QueueHistoryHour), "":
		return queue.QueueHistoryHour
	default:
		return queue.QueueHistoryHour
	}
}

// QueueSnapshot describes a queue state for the dev console.
type QueueSnapshot struct {
	Name      string `json:"name"`
	Pending   int    `json:"pending"`
	Active    int    `json:"active"`
	Scheduled int    `json:"scheduled"`
	Retry     int    `json:"retry"`
	Archived  int    `json:"archived"`
	Processed int    `json:"processed"`
	Failed    int    `json:"failed"`
	Paused    bool   `json:"paused"`
	Timestamp string `json:"timestamp"`
}

// QueueMetricPoint describes a queue metrics snapshot for charting.
type QueueMetricPoint struct {
	Queue     string `json:"queue"`
	Timestamp int64  `json:"ts"`
	Date      string `json:"date"`
	Processed int    `json:"processed"`
	Failed    int    `json:"failed"`
	Pending   int    `json:"pending"`
	Active    int    `json:"active"`
	Scheduled int    `json:"scheduled"`
	Retry     int    `json:"retry"`
	Archived  int    `json:"archived"`
}

// jobDetail extends the original snapshot on the wire without changing its public Go fields.
type jobDetail struct {
	JobSnapshot
	ApplicationType string `json:"application_type"`
	Attempt         int    `json:"attempt"`
	MaxRetry        int    `json:"max_retry"`
	LastError       string `json:"last_error,omitempty"`
}

// JobSnapshot describes an individual queued job.
type JobSnapshot struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Payload       string `json:"payload"`
	NextProcessAt string `json:"next_process_at,omitempty"`
	CompletedAt   string `json:"completed_at,omitempty"`
}

// readQueueMetricPoints projects the backend's durable history into console rows.
func readQueueMetricPoints(
	ctx context.Context,
	queueInstance *queue.Queue,
	queueName string,
	window queue.QueueHistoryWindow,
) ([]QueueMetricPoint, error) {
	history, err := queueInstance.History(ctx, queueName, window)
	if err == nil && len(history) > 0 {
		points := make([]QueueMetricPoint, 0, len(history))
		for _, point := range history {
			at := point.At
			if at.IsZero() {
				at = time.Now()
			}
			points = append(points, QueueMetricPoint{
				Queue:     queueName,
				Timestamp: at.Unix(),
				Date:      at.Format(time.RFC3339),
				Processed: int(point.Processed),
				Failed:    int(point.Failed),
			})
		}
		return points, nil
	}
	return []QueueMetricPoint{}, err
}

// lighthouseQueueInstances deduplicates live queues before registering benchmark workers.
func lighthouseQueueInstances(manager Manager) []*queue.Queue {
	seen := map[*queue.Queue]struct{}{}
	out := make([]*queue.Queue, 0, 4)
	appendQueue := func(instance *queue.Queue) {
		if instance == nil {
			return
		}
		if _, ok := seen[instance]; ok {
			return
		}
		seen[instance] = struct{}{}
		out = append(out, instance)
	}
	if manager != nil {
		for _, instance := range manager.Instances() {
			appendQueue(instance.Queue)
		}
	}
	return out
}
