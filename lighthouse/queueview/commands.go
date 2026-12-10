// Package queueview exposes the App queue inventory, history and job controls.
package queueview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/queue"
)

type console struct {
	agent        *lighthouse.Agent
	defaultQueue *queue.Queue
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
		c := console{agent: agent, defaultQueue: r.Default()}
		c.registerQueueCommands(ctx)
	}
}

// registerQueueCommands attaches the operator controls implemented by the live queue.
func (c *console) registerQueueCommands(ctx context.Context) {
	c.registerQueueControlCommands(ctx)
	c.registerQueueHistoryCommands(ctx)
	c.registerQueueJobCommands(ctx)
}

// registerQueueControlCommands exposes queue state changes and inventory.
func (c *console) registerQueueControlCommands(ctx context.Context) {
	c.agent.RegisterCommand("queue:queues", func(cmd lighthouse.Command) (any, error) {
		queues, err := c.queueSnapshots(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"queues": queues}, nil
	})

	c.agent.RegisterCommand("queue:pause", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.Pause(ctx, queueName); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.agent.RegisterCommand("queue:resume", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.Resume(ctx, queueName); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.agent.RegisterCommand("queue:clear", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.ClearQueue(ctx, queueName); err != nil {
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
		return map[string]any{"points": c.queueHistory(ctx, queueName, window)}, nil
	}

	c.agent.RegisterCommand("queue:history", queueHistoryHandler)
	c.agent.RegisterCommand("queue:metrics", queueHistoryHandler)

	c.agent.RegisterCommand("queue:metrics:all", func(cmd lighthouse.Command) (any, error) {
		params, err := lighthouse.Decode[struct {
			Queues []string `json:"queues"`
			Window string   `json:"window"`
		}](cmd)
		if err != nil {
			return nil, err
		}
		if _, err := c.requireDefaultQueue(); err != nil {
			return nil, err
		}
		window := parseHistoryWindow(params.Window)
		queueNames := c.resolveQueueNames(ctx, params.Queues)
		pointsByQueue := make(map[string][]QueueMetricPoint, len(queueNames))
		for _, name := range queueNames {
			pointsByQueue[name] = c.queueHistory(ctx, name, window)
		}
		return map[string]any{"points_by_queue": pointsByQueue}, nil
	})
}

// registerQueueJobCommands exposes individual job operations on the selected queue.
func (c *console) registerQueueJobCommands(ctx context.Context) {
	c.agent.RegisterCommand("queue:jobs", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		list, err := defaultQueue.ListJobs(ctx, queue.ListJobsOptions{
			Queue:    queueName,
			State:    parseJobState(params.State),
			Page:     params.Page,
			PageSize: params.PageSize,
		})
		if err != nil {
			return nil, err
		}
		jobs := make([]JobSnapshot, 0, len(list.Jobs))
		for _, job := range list.Jobs {
			next := ""
			if job.NextProcessAt != nil && !job.NextProcessAt.IsZero() {
				next = job.NextProcessAt.Format(time.RFC3339)
			}
			completed := ""
			if job.CompletedAt != nil && !job.CompletedAt.IsZero() {
				completed = job.CompletedAt.Format(time.RFC3339)
			}
			jobs = append(jobs, JobSnapshot{
				ID:            job.ID,
				Type:          job.Type,
				Payload:       job.Payload,
				NextProcessAt: next,
				CompletedAt:   completed,
			})
		}
		return map[string]any{"jobs": jobs, "total": list.Total}, nil
	})

	c.agent.RegisterCommand("queue:job:cancel", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.CancelJob(ctx, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.agent.RegisterCommand("queue:job:delete", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.DeleteJob(ctx, queueName, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	c.agent.RegisterCommand("queue:job:retry", func(cmd lighthouse.Command) (any, error) {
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
		defaultQueue, err := c.requireDefaultQueue()
		if err != nil {
			return nil, err
		}
		if err := defaultQueue.RetryJob(ctx, queueName, jobID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
}

// requireDefaultQueue rejects commands if the App has no configured queue.
func (c *console) requireDefaultQueue() (*queue.Queue, error) {
	if c.defaultQueue == nil {
		return nil, fmt.Errorf("queue is not configured")
	}
	return c.defaultQueue, nil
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
	if c.defaultQueue == nil {
		return nil, fmt.Errorf("queue is not configured")
	}
	snapshot, err := queueStats(ctx, c.defaultQueue)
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
func (c *console) queueHistory(ctx context.Context, queueName string, window queue.QueueHistoryWindow) []QueueMetricPoint {
	if c.defaultQueue == nil || queueName == "" {
		return nil
	}
	return readQueueMetricPoints(ctx, c.defaultQueue, queueName, window)
}

// resolveQueueNames resolves the inventory when the console omits queue names.
func (c *console) resolveQueueNames(ctx context.Context, names []string) []string {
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
		return queueNames
	}
	snapshot, err := queueStats(ctx, c.defaultQueue)
	if err != nil {
		return nil
	}
	for name := range snapshot.ByQueue {
		queueNames = append(queueNames, name)
	}
	sort.Strings(queueNames)
	return queueNames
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
) []QueueMetricPoint {
	if queueInstance == nil || queueName == "" {
		return nil
	}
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
		return points
	}
	return nil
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
