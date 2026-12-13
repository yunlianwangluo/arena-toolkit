package jobs_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/jobs"
)

func waitTerminal(t *testing.T, m *jobs.Manager, id string) *jobs.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		job, err := m.Get(id)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if job.State == jobs.StateSucceeded || job.State == jobs.StateFailed || job.State == jobs.StateTimeout {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, _ := m.Get(id)
	t.Fatalf("job not terminal: %+v", job)
	return nil
}

func TestJobLifecycleAndPersistence(t *testing.T) {
	dir := t.TempDir()
	manager, err := jobs.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := manager.Start("arena.check", func(ctx context.Context, progress jobs.ProgressFunc, setCloud func(string)) (json.RawMessage, error) {
		progress(50)
		setCloud("task-9")
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	job := waitTerminal(t, manager, id)
	if job.State != jobs.StateSucceeded || job.Progress != 100 || job.CloudTaskID != "task-9" || string(job.Result) != `{"ok":true}` {
		t.Fatalf("unexpected job: %+v", job)
	}

	// 超时错误码落终态 timeout。
	timeoutID, err := manager.Start("arena.build", func(ctx context.Context, progress jobs.ProgressFunc, setCloud func(string)) (json.RawMessage, error) {
		return nil, apierr.Timeout("too slow")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitTerminal(t, manager, timeoutID); got.State != jobs.StateTimeout {
		t.Fatalf("expected timeout state, got %+v", got)
	}

	// 重启恢复：已终结 job 可查，未知句柄返回 job_not_found。
	reloaded, err := jobs.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reloaded.Get(id); err != nil || got.State != jobs.StateSucceeded {
		t.Fatalf("reload get: %+v err=%v", got, err)
	}
	if _, err := reloaded.Get("job-nope"); err == nil {
		t.Fatal("expected error for unknown job")
	} else if ae, ok := err.(*apierr.Error); !ok || ae.Code != apierr.CodeJobNotFound {
		t.Fatalf("expected job_not_found code, got %v", err)
	}
}
