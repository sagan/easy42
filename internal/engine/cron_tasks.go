package engine

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"easy42/internal/agent"
	agentpb "easy42/internal/agent/proto"
	"easy42/internal/config"
	"easy42/internal/lookingglass"
	"github.com/google/uuid"
)

// setupAgentCronTasksListeners registers cron task reporting and registration hooks
func (m *Manager) setupAgentCronTasksListeners() {
	if m.agentHub == nil {
		return
	}

	// 1. When agent registers, immediately push its assigned cron tasks
	m.agentHub.OnRegister(func(conn *agent.AgentConnection) {
		m.SyncCronTasksToNode(conn.NodeName())
	})

	// 2. When agent reports a cron task execution result, parse and store into SQLite
	m.agentHub.OnCronTaskReport(func(nodeName string, r *agentpb.CronTaskReport) {
		if r == nil || m.stateStore == nil {
			return
		}

		// Look up task configuration for metadata
		cfg := m.store.Get()
		var foundTask *config.CronTask
		if cfg != nil {
			for _, t := range cfg.CronTasks {
				if t.ID == r.TaskId {
					foundTask = &t
					break
				}
			}
		}

		taskName := r.TaskId
		taskType := "ping"
		target := ""
		if foundTask != nil {
			taskName = foundTask.Name
			taskType = foundTask.TaskType
			if foundTask.Params != nil {
				target = foundTask.Params["target"]
			}
		}

		record := config.CronTaskResultRecord{
			TaskID:     r.TaskId,
			TaskName:   taskName,
			TaskType:   taskType,
			NodeName:   nodeName,
			ExecutedAt: r.ExecutedAt,
			DurationMs: int64(r.DurationMs),
			ExitCode:   int(r.ExitCode),
			Error:      r.ErrorMessage,
			Target:     target,
			RawOutput:  r.RawOutput,
		}
		if record.ExecutedAt == 0 {
			record.ExecutedAt = time.Now().Unix()
		}

		PopulateCronTaskParsedMetrics(&record)

		_ = m.stateStore.RecordCronTaskResult(record)

		// Check Looking Glass cron task failure (ping / tcp_ping tasks dispatched to nodes periodically)
		// Frequency limit: at most 1 event per cron task per node per day (24 hours).
		if isCronTaskFailed(&record) {
			hasRecent, err := m.stateStore.HasRecentCronTaskFailure(record.TaskID, record.NodeName, 24*time.Hour)
			if err == nil && !hasRecent {
				title := fmt.Sprintf("Cron task '%s' failed on %s", record.TaskName, record.NodeName)
				message := fmt.Sprintf("Looking Glass cron task '%s' (%s) failed on node %s: all probes failed (100%% loss) targeting %s", record.TaskName, record.TaskType, record.NodeName, record.Target)
				if record.Error != "" {
					message = fmt.Sprintf("Looking Glass cron task '%s' (%s) failed on node %s: %s", record.TaskName, record.TaskType, record.NodeName, record.Error)
				}
				evt := &config.Event{
					Type:     config.EventTypeCronTaskFailure,
					NodeName: record.NodeName,
					TaskID:   record.TaskID,
					Title:    title,
					Message:  message,
					Metadata: map[string]any{
						"task_id":          record.TaskID,
						"task_name":        record.TaskName,
						"task_type":        record.TaskType,
						"target":           record.Target,
						"packets_sent":     record.PacketsSent,
						"packets_received": record.PacketsReceived,
						"packet_loss_pct":  record.PacketLossPct,
						"error":            record.Error,
						"exit_code":        record.ExitCode,
					},
					CreatedAt: time.Now().UTC(),
				}
				_, _ = m.RecordEvent(evt)
			}
		}
	})
}

// isCronTaskFailed checks if a cron task execution timed out or failed
func isCronTaskFailed(record *config.CronTaskResultRecord) bool {
	if record == nil {
		return false
	}
	if record.ExitCode != 0 || record.Error != "" {
		return true
	}
	if record.PacketsSent > 0 && record.PacketsReceived == 0 {
		return true
	}
	if record.PacketLossPct >= 100.0 {
		return true
	}
	return false
}

// PopulateCronTaskParsedMetrics parses raw task output and fills in metrics fields if not already populated
func PopulateCronTaskParsedMetrics(record *config.CronTaskResultRecord) {
	if record == nil || record.RawOutput == "" {
		return
	}

	if record.TaskType == "http" {
		httpRes := lookingglass.ParseHTTP(record.RawOutput, record.Target)
		if httpRes != nil {
			record.PacketsSent = httpRes.PacketsSent
			record.PacketsReceived = httpRes.PacketsReceived
			record.PacketLossPct = httpRes.PacketLossPct
			record.MinRTTMs = httpRes.MinTTFBMs
			record.AvgRTTMs = httpRes.AvgTTFBMs
			record.MaxRTTMs = httpRes.MaxTTFBMs
			record.MdevRTTMs = httpRes.MdevTTFBMs
			if record.Target == "" {
				record.Target = httpRes.Target
			}
			if record.ParsedJSON == "" {
				if jsonBytes, err := json.Marshal(httpRes); err == nil {
					record.ParsedJSON = string(jsonBytes)
				}
			}
		}
	} else if record.TaskType == "tcp_ping" {
		parsed := lookingglass.ParseOutput("tcp_ping", record.RawOutput, record.Target)
		var tcpRes *lookingglass.TCPPingResult
		if tp, ok := parsed.(*lookingglass.TCPPingResult); ok && tp != nil {
			tcpRes = tp
		} else if tp, ok := parsed.(lookingglass.TCPPingResult); ok {
			tcpRes = &tp
		}
		if tcpRes != nil {
			record.PacketsSent = tcpRes.PacketsSent
			record.PacketsReceived = tcpRes.PacketsReceived
			record.PacketLossPct = tcpRes.PacketLossPct
			record.MinRTTMs = tcpRes.MinRTT
			record.AvgRTTMs = tcpRes.AvgRTT
			record.MaxRTTMs = tcpRes.MaxRTT
			record.MdevRTTMs = tcpRes.MdevRTT
			if record.Target == "" {
				record.Target = tcpRes.Target
			}
			if record.ParsedJSON == "" {
				if jsonBytes, err := json.Marshal(tcpRes); err == nil {
					record.ParsedJSON = string(jsonBytes)
				}
			}
		}
	} else {
		// default: ping
		parsed := lookingglass.ParseOutput("ping", record.RawOutput, record.Target)
		var pingRes *lookingglass.PingResult
		if p, ok := parsed.(*lookingglass.PingResult); ok && p != nil {
			pingRes = p
		} else if p, ok := parsed.(lookingglass.PingResult); ok {
			pingRes = &p
		}
		if pingRes != nil {
			record.PacketsSent = pingRes.PacketsSent
			record.PacketsReceived = pingRes.PacketsReceived
			record.PacketLossPct = pingRes.PacketLossPct
			record.MinRTTMs = pingRes.MinRTT
			record.AvgRTTMs = pingRes.AvgRTT
			record.MaxRTTMs = pingRes.MaxRTT
			record.MdevRTTMs = pingRes.MdevRTT
			if record.Target == "" {
				record.Target = pingRes.Host
			}
			if record.ParsedJSON == "" {
				if jsonBytes, err := json.Marshal(pingRes); err == nil {
					record.ParsedJSON = string(jsonBytes)
				}
			}
		}
	}

	// If execution failed with non-zero exit code and no packets received, ensure packet loss is 100%
	if record.ExitCode != 0 && record.PacketsReceived == 0 {
		record.PacketLossPct = 100.0
	}
}

// GetCronTasks returns all configured cron tasks
func (m *Manager) GetCronTasks() ([]config.CronTask, error) {
	cfg, err := m.store.Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	if cfg.CronTasks == nil {
		return []config.CronTask{}, nil
	}
	return cfg.CronTasks, nil
}

// SaveCronTask creates or updates a cron task
func (m *Manager) SaveCronTask(task config.CronTask, expectedUpdatedAt ...*time.Time) (config.CronTask, error) {
	task.Name = strings.TrimSpace(task.Name)
	if task.Name == "" {
		return task, fmt.Errorf("cron task name cannot be empty")
	}

	task.TaskType = strings.TrimSpace(task.TaskType)
	if task.TaskType != "ping" && task.TaskType != "tcp_ping" && task.TaskType != "http" {
		return task, fmt.Errorf("only 'ping', 'tcp_ping' and 'http' task types are supported for cron tasks")
	}

	task.CronExpr = strings.TrimSpace(task.CronExpr)
	if err := config.ValidateCronExpr(task.CronExpr); err != nil {
		return task, fmt.Errorf("invalid cron expression: %w", err)
	}

	if err := config.ValidateCronTask(task); err != nil {
		return task, err
	}

	if task.Params == nil || strings.TrimSpace(task.Params["target"]) == "" {
		return task, fmt.Errorf("task parameter 'target' is required")
	}

	// Validate target format per task type
	if task.TaskType == "http" {
		if err := lookingglass.ValidateHTTPURL(task.Params["target"]); err != nil {
			return task, fmt.Errorf("invalid http target URL: %w", err)
		}
	}

	// Validate count (HTTP probes are capped lower to limit target load)
	defaultCount, maxCount := 4, 20
	if task.TaskType == "http" {
		defaultCount, maxCount = 1, config.HTTPProbeMaxCount
	}
	if countStr, ok := task.Params["count"]; ok && countStr != "" {
		c, err := strconv.Atoi(countStr)
		if err != nil || c < 1 || c > maxCount {
			task.Params["count"] = strconv.Itoa(defaultCount)
		}
	} else {
		if task.Params == nil {
			task.Params = make(map[string]string)
		}
		task.Params["count"] = strconv.Itoa(defaultCount)
	}

	if task.TimeoutSec <= 0 {
		task.TimeoutSec = 15
	}
	if task.TimeoutSec > 60 {
		task.TimeoutSec = 60
	}

	cfg, err := m.store.Load()
	if err != nil {
		return task, fmt.Errorf("failed to load config: %w", err)
	}

	now := time.Now()
	if task.ID == "" {
		task.ID = "cron_" + uuid.New().String()[:8]
		task.CreatedAt = now
		task.UpdatedAt = now
		task.Enabled = true
	} else {
		task.UpdatedAt = now
	}

	// The selector must match at least one managed (non-external) node eligible for cron tasks
	matched := false
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if !n.IsUnmanaged() && config.CronTaskTargetsNode(task, n, n.Name) {
			matched = true
			break
		}
	}
	if !matched {
		return task, fmt.Errorf("no managed nodes match the cron task selector")
	}

	found := false
	for i, existing := range cfg.CronTasks {
		if existing.ID == task.ID {
			if err := checkCASTimestamp(existing.UpdatedAt, expectedUpdatedAt...); err != nil {
				return task, err
			}
			task.CreatedAt = existing.CreatedAt
			cfg.CronTasks[i] = task
			found = true
			break
		}
	}
	if !found {
		cfg.CronTasks = append(cfg.CronTasks, task)
	}

	if err := m.store.Save(cfg); err != nil {
		return task, fmt.Errorf("failed to save config: %w", err)
	}

	// Push updated task specs to all node agents
	m.SyncCronTasksToAgents()

	return task, nil
}

// DeleteCronTask removes a cron task and updates node agents
func (m *Manager) DeleteCronTask(taskID string) error {
	cfg, err := m.store.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	updated := make([]config.CronTask, 0, len(cfg.CronTasks))
	deleted := false
	for _, t := range cfg.CronTasks {
		if t.ID == taskID {
			deleted = true
			continue
		}
		updated = append(updated, t)
	}

	if !deleted {
		return fmt.Errorf("cron task '%s' not found", taskID)
	}

	cfg.CronTasks = updated
	if err := m.store.Save(cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	// Push updated task specs to agents so they remove deleted task
	m.SyncCronTasksToAgents()
	return nil
}

// ToggleCronTask enables or disables a cron task
func (m *Manager) ToggleCronTask(taskID string) (config.CronTask, error) {
	cfg, err := m.store.Load()
	if err != nil {
		return config.CronTask{}, fmt.Errorf("failed to load config: %w", err)
	}

	var updatedTask config.CronTask
	found := false
	for i, t := range cfg.CronTasks {
		if t.ID == taskID {
			cfg.CronTasks[i].Enabled = !cfg.CronTasks[i].Enabled
			cfg.CronTasks[i].UpdatedAt = time.Now()
			updatedTask = cfg.CronTasks[i]
			found = true
			break
		}
	}

	if !found {
		return config.CronTask{}, fmt.Errorf("cron task '%s' not found", taskID)
	}

	if err := m.store.Save(cfg); err != nil {
		return updatedTask, fmt.Errorf("failed to save config: %w", err)
	}

	m.SyncCronTasksToAgents()
	return updatedTask, nil
}

// SyncCronTasksToAgents pushes full cron task configurations to all connected node agents
func (m *Manager) SyncCronTasksToAgents() {
	if m.agentHub == nil {
		return
	}

	cfg, err := m.store.Load()
	if err != nil {
		return
	}

	for _, node := range cfg.Nodes {
		if node.IsUnmanaged() {
			continue
		}
		m.SyncCronTasksToNode(node.Name)
	}
}

// SyncCronTasksToNode compiles and pushes all active cron tasks for a single node
func (m *Manager) SyncCronTasksToNode(nodeName string) {
	if m.agentHub == nil {
		return
	}

	cfg, err := m.store.Load()
	if err != nil {
		return
	}

	var targetNode *config.Node
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if n.Name == nodeName {
			if n.IsUnmanaged() {
				return
			}
			targetNode = n
			break
		}
	}

	var specs []*agentpb.CronTaskSpec
	for _, t := range cfg.CronTasks {
		if !t.Enabled {
			continue
		}
		// Check if task targets this node via its selector
		if !config.CronTaskTargetsNode(t, targetNode, nodeName) {
			continue
		}

		target := ""
		count := uint32(4)
		if t.TaskType == "http" {
			count = 1
		}
		if t.Params != nil {
			target = t.Params["target"]
			if cStr, ok := t.Params["count"]; ok && cStr != "" {
				if parsed, err := strconv.ParseUint(cStr, 10, 32); err == nil && parsed > 0 {
					count = uint32(parsed)
				}
			}
		}

		timeoutSec := uint32(t.TimeoutSec)
		if timeoutSec == 0 {
			timeoutSec = 15
		}

		spec := &agentpb.CronTaskSpec{
			TaskId:         t.ID,
			Name:           t.Name,
			TaskType:       t.TaskType,
			CronExpr:       t.CronExpr,
			Target:         target,
			Count:          count,
			TimeoutSeconds: timeoutSec,
			Params:         t.Params,
		}
		specs = append(specs, spec)
	}

	_ = m.agentHub.SyncCronTasks(nodeName, specs)
}

// GetNodeCronTasksResults retrieves historical cron task results and summaries for a node
func (m *Manager) GetNodeCronTasksResults(nodeName string, taskID string, rangeStr string, limit int) (config.NodeCronTasksResultsResponse, error) {
	duration, _ := ParseMetricRange(rangeStr)
	startTime := time.Now().Add(-duration)

	results, err := m.stateStore.GetNodeCronTaskResults(nodeName, taskID, startTime, limit)
	if err != nil {
		return config.NodeCronTasksResultsResponse{}, fmt.Errorf("failed to load cron task results: %w", err)
	}

	// Load all cron tasks targeting this node
	cfg, err := m.store.Load()
	var assignedTasks []config.CronTask
	if err == nil {
		var targetNode *config.Node
		for i := range cfg.Nodes {
			if cfg.Nodes[i].Name == nodeName {
				targetNode = &cfg.Nodes[i]
				break
			}
		}
		for _, t := range cfg.CronTasks {
			if config.CronTaskTargetsNode(t, targetNode, nodeName) {
				assignedTasks = append(assignedTasks, t)
			}
		}
	}

	// Compute summaries per task
	taskMap := make(map[string]*config.CronTaskStatsSummary)
	// Initialize with assigned tasks
	for _, t := range assignedTasks {
		target := ""
		if t.Params != nil {
			target = t.Params["target"]
		}
		taskMap[t.ID] = &config.CronTaskStatsSummary{
			TaskID:     t.ID,
			TaskName:   t.Name,
			TaskType:   t.TaskType,
			Target:     target,
			LastStatus: "unknown",
		}
	}

	type accum struct {
		totalRuns int
		sumRTT    float64
		sumLoss   float64
		latest    *config.CronTaskResultRecord
	}
	accumMap := make(map[string]*accum)

	// Results are ordered by executed_at DESC
	for i := range results {
		r := &results[i]
		if r.PacketsSent == 0 && r.RawOutput != "" {
			PopulateCronTaskParsedMetrics(r)
		}
		ac, exists := accumMap[r.TaskID]
		if !exists {
			ac = &accum{latest: r}
			accumMap[r.TaskID] = ac
		}
		runs := 1
		if r.RunsCount > 0 {
			runs = r.RunsCount
		}
		ac.totalRuns += runs
		ac.sumRTT += r.AvgRTTMs * float64(runs)
		ac.sumLoss += r.PacketLossPct * float64(runs)
	}

	for tid, ac := range accumMap {
		s, exists := taskMap[tid]
		if !exists {
			s = &config.CronTaskStatsSummary{
				TaskID:   tid,
				TaskName: ac.latest.TaskName,
				TaskType: ac.latest.TaskType,
				Target:   ac.latest.Target,
			}
			taskMap[tid] = s
		}
		s.TotalRuns = ac.totalRuns
		s.LatestRunTime = ac.latest.ExecutedAt
		s.LatestAvgRTT = ac.latest.AvgRTTMs
		s.LatestLossPct = ac.latest.PacketLossPct
		if ac.totalRuns > 0 {
			s.OverallAvgRTT = ac.sumRTT / float64(ac.totalRuns)
			s.OverallLossPct = ac.sumLoss / float64(ac.totalRuns)
		}
		if ac.latest.ExitCode != 0 || ac.latest.PacketLossPct >= 100.0 {
			s.LastStatus = "failed"
		} else if ac.latest.PacketLossPct > 0 {
			s.LastStatus = "degraded"
		} else {
			s.LastStatus = "ok"
		}
	}

	summaries := make([]config.CronTaskStatsSummary, 0, len(taskMap))
	for _, s := range taskMap {
		summaries = append(summaries, *s)
	}

	return config.NodeCronTasksResultsResponse{
		Results: results,
		Summary: summaries,
		Tasks:   assignedTasks,
	}, nil
}
