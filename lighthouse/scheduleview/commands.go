// Package scheduleview exposes scheduler inventory and operator commands.
package scheduleview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/goforj/goforj/lighthouse"
	"github.com/goforj/scheduler/v2"
	"github.com/goforj/str/v2"
	"github.com/google/uuid"
)

// ScheduleInfo describes a scheduled job for the dev console.
type ScheduleInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Schedule     string   `json:"schedule"`
	Handler      string   `json:"handler"`
	HandlerRaw   string   `json:"handler_raw"`
	EditorSymbol string   `json:"editor_symbol"`
	Next         string   `json:"next"`
	NextRun      string   `json:"next_run"`
	Tags         []string `json:"tags"`
	Paused       bool     `json:"paused"`
}

// Commands attaches schedule inspection and operator controls to the App's scheduler.
func Commands(engine *scheduler.Scheduler) lighthouse.Capability {
	return func(_ context.Context, agent *lighthouse.Agent) {
		agent.RegisterCapability("schedule")
		agent.RegisterCommand("schedule:list", func(cmd lighthouse.Command) (any, error) {
			return scheduleSnapshot(engine), nil
		})
		agent.RegisterCommand("schedule:pause", func(cmd lighthouse.Command) (any, error) {
			params, err := lighthouse.Decode[struct {
				ID string `json:"id"`
			}](cmd)
			if err != nil {
				return nil, err
			}
			if err := pauseSchedule(engine, params.ID); err != nil {
				return nil, err
			}
			return scheduleSnapshot(engine), nil
		})
		agent.RegisterCommand("schedule:resume", func(cmd lighthouse.Command) (any, error) {
			params, err := lighthouse.Decode[struct {
				ID string `json:"id"`
			}](cmd)
			if err != nil {
				return nil, err
			}
			if err := resumeSchedule(engine, params.ID); err != nil {
				return nil, err
			}
			return scheduleSnapshot(engine), nil
		})
		agent.RegisterCommand("schedule:restart", func(cmd lighthouse.Command) (any, error) {
			params, err := lighthouse.Decode[struct {
				ID string `json:"id"`
			}](cmd)
			if err != nil {
				return nil, err
			}
			if err := restartSchedule(engine, params.ID); err != nil {
				return nil, err
			}
			return scheduleSnapshot(engine), nil
		})
		agent.RegisterCommand("schedule:pause-all", func(cmd lighthouse.Command) (any, error) {
			if err := engine.PauseAll(); err != nil {
				return nil, err
			}
			return scheduleSnapshot(engine), nil
		})
		agent.RegisterCommand("schedule:resume-all", func(cmd lighthouse.Command) (any, error) {
			if err := engine.ResumeAll(); err != nil {
				return nil, err
			}
			return scheduleSnapshot(engine), nil
		})
	}
}

// scheduleSnapshot returns the scheduler state exposed to Lighthouse.
func scheduleSnapshot(s *scheduler.Scheduler) map[string]any {
	return map[string]any{
		"schedules":  listSchedules(s),
		"paused_all": s.IsPausedAll(),
	}
}

// listSchedules converts scheduler jobs into stable dev console rows.
func listSchedules(s *scheduler.Scheduler) []ScheduleInfo {
	jobInfos := s.JobsInfo()
	nextRunByID := map[uuid.UUID]time.Time{}
	for _, job := range s.Jobs() {
		next, err := job.NextRun()
		if err != nil {
			continue
		}
		nextRunByID[job.ID()] = next
	}

	now := time.Now()
	out := make([]ScheduleInfo, 0, len(jobInfos))
	for _, info := range jobInfos {
		nextRun := nextRunByID[info.ID]
		jobType := normalizeScheduleType(info.TargetKind)
		handler := strings.TrimSpace(info.Handler)
		if jobType == "" {
			if strings.Contains(info.Name, ":") {
				jobType = "command"
			} else {
				jobType = "function"
			}
		}
		schedule := strings.TrimSpace(info.Schedule)
		if schedule == "" {
			schedule = "-"
		}
		if handler == "" {
			if jobType == "command" {
				handler = strings.TrimSpace(info.Command)
				if handler == "" {
					handler = "-"
				}
			} else {
				handler = info.Name
			}
		}
		name := strings.TrimSpace(info.Name)
		if name == "" {
			name = strings.TrimSpace(info.Command)
		}
		if name == "" {
			name = "-"
		}
		rawHandler := handler
		out = append(out, ScheduleInfo{
			ID:           info.ID.String(),
			Name:         name,
			Type:         jobType,
			Schedule:     schedule,
			Handler:      handler,
			HandlerRaw:   rawHandler,
			EditorSymbol: scheduleEditorSymbol(rawHandler),
			Next:         formatRelativeTime(now, nextRun),
			NextRun:      nextRun.Format(time.RFC3339),
			Tags:         info.Tags,
			Paused:       info.Paused,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// pauseSchedule pauses a single schedule by UUID string.
func pauseSchedule(s *scheduler.Scheduler, id string) error {
	jobID, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("invalid schedule id")
	}
	return s.PauseJob(jobID)
}

// resumeSchedule resumes a single schedule by UUID string.
func resumeSchedule(s *scheduler.Scheduler, id string) error {
	jobID, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("invalid schedule id")
	}
	return s.ResumeJob(jobID)
}

// restartSchedule runs a schedule immediately while preserving its paused state.
func restartSchedule(s *scheduler.Scheduler, id string) error {
	jobID, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("invalid schedule id")
	}
	wasAllPaused := s.IsPausedAll()
	wasJobPaused := s.IsJobPaused(jobID)
	if wasAllPaused {
		if err := s.ResumeAll(); err != nil {
			return err
		}
		defer func() {
			_ = s.PauseAll()
		}()
	} else if wasJobPaused {
		if err := s.ResumeJob(jobID); err != nil {
			return err
		}
		defer func() {
			_ = s.PauseJob(jobID)
		}()
	}
	for _, job := range s.Jobs() {
		if job.ID() != jobID {
			continue
		}
		return job.RunNow()
	}
	return nil
}

// scheduleEditorSymbol returns an editor lookup symbol when a handler name is source-addressable.
func scheduleEditorSymbol(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "-" {
		return ""
	}
	if strings.Contains(trimmed, ":") {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "anon func") {
		return ""
	}
	if strings.Contains(trimmed, " ") {
		return ""
	}
	if !strings.Contains(trimmed, ".") {
		return ""
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) == 2 && len(parts[0]) > 0 && strings.ToUpper(parts[0][:1]) == parts[0][:1] {
		return "scheduler." + trimmed
	}
	return trimmed
}

// normalizeScheduleType returns the display type for a scheduler target kind.
func normalizeScheduleType(value string) string {
	trimmed := str.Of(value).ToLower().Trim().String()
	if trimmed == "" {
		return "function"
	}
	return trimmed
}

// formatRelativeTime formats the next run time for schedule inventory.
func formatRelativeTime(now, next time.Time) string {
	if next.IsZero() {
		return "-"
	}
	if next.Before(now) {
		return "now"
	}
	return "in " + time.Until(next).Round(time.Second).String()
}
