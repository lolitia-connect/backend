package queue

import (
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap/zapcore"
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
