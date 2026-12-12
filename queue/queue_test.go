package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/perfect-panel/server/queue/types"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestShutdownReturnsFromRun(t *testing.T) {
	redis := miniredis.RunT(t)
	service := NewService(&svc.ServiceContext{Config: config.Config{Redis: config.RedisConfig{Host: redis.Addr()}}})
	result := make(chan error, 1)
	go func() { result <- service.Run() }()
	service.Stop()
	service.Stop()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("queue still waiting after shutdown")
	}
}

func TestRetryDelayIsCapped(t *testing.T) {
	task := asynq.NewTask("test:task", nil)
	for retry := 0; retry < 40; retry++ {
		if got := retryDelay(retry, errors.New("boom"), task); got > retryBackoffLimit {
			t.Fatalf("retryDelay(%d) = %v, want <= %v", retry, got, retryBackoffLimit)
		}
	}
	if got := retryDelay(30, errors.New("boom"), task); got != retryBackoffLimit {
		t.Fatalf("retryDelay(30) = %v, want the %v cap", got, retryBackoffLimit)
	}
}

func TestTerminalSkipLevelGradesByImportance(t *testing.T) {
	tests := []struct {
		name string
		err  error
		core bool
		want zapcore.Level
	}{
		{name: "business rejection non-core", err: xerr.NewErrCode(xerr.InsufficientBalance), want: zapcore.InfoLevel},
		{name: "business rejection core", err: xerr.NewErrCode(xerr.OrderNotExist), core: true, want: zapcore.InfoLevel},
		{name: "infrastructure non-core", err: errors.New("connection refused"), want: zapcore.WarnLevel},
		{name: "infrastructure core", err: errors.New("connection refused"), core: true, want: zapcore.ErrorLevel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := terminalSkipLevel(tc.err, tc.core); got != tc.want {
				t.Fatalf("terminalSkipLevel(%v, core=%v) = %v, want %v", tc.err, tc.core, got, tc.want)
			}
		})
	}
}

// A lost lease means the worker stopped renewing the task, not that the task
// kept failing. Grading it as an exhausted core task pages someone for a
// worker outage and hides the real signal.
func TestLeaseExpiredIsReportedAsWorkerOutage(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()

	err := errors.New("asynq: task lease expired")
	// A zero-value context carries no retry metadata, so the counters read as
	// 0/0: the same shape production records for a task on its last attempt.
	handleTaskError(context.Background(), asynq.NewTask(types.DeferCloseOrder, []byte(`{"order_no":"o1"}`)), err)

	entries := logs.FilterMessage("task lease expired")
	if entries.Len() != 1 {
		t.Fatalf("lease expiry records = %d, want 1: %+v", entries.Len(), logs.All())
	}
	if entries.All()[0].Level != zapcore.WarnLevel {
		t.Fatalf("lease expiry logged at %v, want warn", entries.All()[0].Level)
	}
	if logs.FilterMessage("task retries exhausted").Len() != 0 {
		t.Fatalf("lease expiry was also graded as exhausted retries: %+v", logs.All())
	}

	// A genuine failure of the same core task must still be an error.
	logs.FilterMessage("task lease expired")
	handleTaskError(context.Background(), asynq.NewTask(types.DeferCloseOrder, []byte(`{"order_no":"o1"}`)), errors.New("connection refused"))
	if logs.FilterMessage("task retries exhausted").FilterLevelExact(zapcore.ErrorLevel).Len() != 1 {
		t.Fatalf("a real exhausted core task was not reported as an error: %+v", logs.All())
	}
}
