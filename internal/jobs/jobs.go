// Package jobs 实现长任务异步契约（schema v1 §1）：提交立即返回 job 句柄，
// 执行在后台 goroutine，结果持久化到工程 .game-arena/jobs/<id>.json，
// MCP Server 重启后仍可按句柄查询。MCP 客户端的调用超时不作正确性边界。
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// Job 状态。
const (
	StateQueued    = "queued"
	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
	StateTimeout   = "timeout"
)

// Job 一次长任务的记录（落盘形态即对外查询形态的核心字段）。
type Job struct {
	ID          string          `json:"job_id"`
	Tool        string          `json:"tool"`
	State       string          `json:"state"`
	Progress    int             `json:"progress"`
	StartedAt   time.Time       `json:"started_at"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
	CloudTaskID string          `json:"cloud_task_id,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       *apierr.Error   `json:"error,omitempty"`
}

// ProgressFunc 由任务函数报告进度（0-100）。
type ProgressFunc func(int)

// TaskFunc 长任务体；返回结构化结果 JSON。
type TaskFunc func(ctx context.Context, progress ProgressFunc, setCloudTask func(string)) (json.RawMessage, error)

// Manager 管理 job 的启动、查询与持久化。
type Manager struct {
	dir  string
	mu   sync.Mutex
	jobs map[string]*Job
	now  func() time.Time
}

// NewManager 在 jobsDir（.game-arena/jobs）上构造管理器并载入历史记录。
func NewManager(jobsDir string) (*Manager, error) {
	m := &Manager{dir: jobsDir, jobs: map[string]*Job{}, now: time.Now}
	if err := os.MkdirAll(jobsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create jobs dir: %w", err)
	}
	entries, err := os.ReadDir(jobsDir)
	if err != nil {
		return nil, fmt.Errorf("read jobs dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(jobsDir, entry.Name()))
		if err != nil {
			continue
		}
		var job Job
		if err := json.Unmarshal(data, &job); err != nil {
			continue
		}
		// 重启时未终结的 job 视为失败：执行上下文已随进程消失，不可能续跑。
		if job.State == StateQueued || job.State == StateRunning {
			job.State = StateFailed
			job.Error = apierr.New(apierr.CodeUnavailable, "toolkit restarted while job was running")
			now := m.now()
			job.FinishedAt = &now
		}
		m.jobs[job.ID] = &job
	}
	return m, nil
}

// Start 启动长任务并立即返回句柄。
func (m *Manager) Start(tool string, fn TaskFunc) (string, error) {
	id, err := newJobID()
	if err != nil {
		return "", err
	}
	job := &Job{ID: id, Tool: tool, State: StateQueued, StartedAt: m.now()}
	m.mu.Lock()
	m.jobs[id] = job
	m.mu.Unlock()
	if err := m.persist(job); err != nil {
		return "", err
	}
	go m.run(job, fn)
	return id, nil
}

// Get 查询 job 快照；不存在返回 job_not_found。
func (m *Manager) Get(id string) (*Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	if !ok {
		return nil, apierr.New(apierr.CodeJobNotFound, "job not found: "+id)
	}
	cp := *job
	return &cp, nil
}

func (m *Manager) run(job *Job, fn TaskFunc) {
	m.update(job.ID, func(j *Job) { j.State = StateRunning })
	progress := func(p int) {
		if p < 0 {
			p = 0
		}
		if p > 100 {
			p = 100
		}
		m.update(job.ID, func(j *Job) { j.Progress = p })
	}
	setCloud := func(taskID string) {
		m.update(job.ID, func(j *Job) { j.CloudTaskID = taskID })
	}
	result, err := fn(context.Background(), progress, setCloud)
	m.update(job.ID, func(j *Job) {
		now := m.now()
		j.FinishedAt = &now
		j.Progress = 100
		if err != nil {
			if ae, ok := err.(*apierr.Error); ok && ae.Code == apierr.CodeTimeout {
				j.State = StateTimeout
			} else {
				j.State = StateFailed
			}
			j.Error = apierr.Wrap(err, apierr.CodeUnavailable, err.Error())
			return
		}
		j.State = StateSucceeded
		j.Result = result
	})
}

func (m *Manager) update(id string, mutate func(*Job)) {
	m.mu.Lock()
	job, ok := m.jobs[id]
	if ok {
		mutate(job)
		cp := *job
		m.mu.Unlock()
		_ = m.persist(&cp)
		return
	}
	m.mu.Unlock()
}

func (m *Manager) persist(job *Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(m.dir, job.ID+".json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(m.dir, job.ID+".json"))
}

func newJobID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate job id: %w", err)
	}
	return "job-" + hex.EncodeToString(buf), nil
}
