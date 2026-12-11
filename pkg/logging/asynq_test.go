package logging

import (
	"errors"
	"testing"

	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestFailureLevelGradesByWhoMustAct(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want zapcore.Level
	}{
		{name: "nil", err: nil, want: zapcore.DebugLevel},
		{name: "business rejection", err: xerr.NewErrCode(xerr.InsufficientBalance), want: zapcore.InfoLevel},
		{name: "wrapped business rejection", err: wrappedError{xerr.NewErrCode(xerr.OrderNotExist)}, want: zapcore.InfoLevel},
		{name: "infrastructure failure", err: errors.New("connection refused"), want: zapcore.ErrorLevel},
		{name: "unknown code", err: xerr.NewErrCode(xerr.ERROR), want: zapcore.ErrorLevel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FailureLevel(tc.err); got != tc.want {
				t.Fatalf("FailureLevel(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

type wrappedError struct{ error }

func (w wrappedError) Unwrap() error { return w.error }

func observedAsynqLogger(level zapcore.Level) (AsynqLogger, *observer.ObservedLogs) {
	core, logs := observer.New(level)
	return AsynqLogger{logger: zap.New(core)}, logs
}

func TestAsynqLoggerKeepsMessageStaticAndCarriesTaskIdentity(t *testing.T) {
	logger, logs := observedAsynqLogger(zapcore.DebugLevel)

	logger.Warn(`Retry in 3s for task id=abc type="defer:order:close"`)
	logger.Info("Starting processing")

	entries := logs.All()
	if len(entries) != 2 {
		t.Fatalf("recorded %d entries, want 2: %+v", len(entries), entries)
	}
	if got := entries[0].Message; got != "asynq task scheduled for retry" {
		t.Fatalf("retry message = %q, want a static template", got)
	}
	if got := entries[1].Message; got != "asynq log" {
		t.Fatalf("lifecycle message = %q, want a static template", got)
	}
	contextMap := entries[0].ContextMap()
	if contextMap["task_id"] != "abc" {
		t.Fatalf("task_id = %v, want abc", contextMap["task_id"])
	}
	if contextMap["task_type"] != "defer:order:close" {
		t.Fatalf("task_type = %v, want defer:order:close", contextMap["task_type"])
	}
}

// The library repeats every exhausted retry as an unstructured warning; the
// structured ErrorHandler already reports the same event with the retry budget,
// so the duplicate must not reach a sink.
func TestAsynqLoggerSkipsRetryExhaustedDuplicate(t *testing.T) {
	logger, logs := observedAsynqLogger(zapcore.DebugLevel)

	logger.Warn("Retry exhausted for task id=abc")

	if entries := logs.All(); len(entries) != 0 {
		t.Fatalf("recorded %d entries, want none: %+v", len(entries), entries)
	}
}
