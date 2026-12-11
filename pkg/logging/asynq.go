package logging

import (
	"fmt"
	"regexp"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// AsynqLogger adapts the asynq library logger to structured, low-cardinality
// records.
//
// The library formats its messages itself (it only hands this adapter the final
// string), so the adapter maps the handful of known shapes onto static messages
// plus fields and keeps anything unrecognised as a single "asynq log" message
// with a bounded detail field.
type AsynqLogger struct {
	logger *zap.Logger
}

// NewAsynqLogger returns an adapter that writes through the global logger.
func NewAsynqLogger() AsynqLogger {
	return AsynqLogger{logger: NamedLogger(ModuleAsynq)}
}

var (
	taskIDInMessage = regexp.MustCompile(`\btask id=(\S+)`)
	taskTypePattern = regexp.MustCompile(`\btype=("?)([^"\s]+)"?`)
	taskQueue       = regexp.MustCompile(`\bqueue=("?)([^"\s]+)"?`)
)

func (a AsynqLogger) Debug(args ...interface{}) { a.emit(zapcore.DebugLevel, args...) }
func (a AsynqLogger) Info(args ...interface{})  { a.emit(zapcore.InfoLevel, args...) }
func (a AsynqLogger) Warn(args ...interface{})  { a.emit(zapcore.WarnLevel, args...) }
func (a AsynqLogger) Error(args ...interface{}) { a.emit(zapcore.ErrorLevel, args...) }
func (a AsynqLogger) Fatal(args ...interface{}) { a.emit(zapcore.FatalLevel, args...) }

// emit translates one library message. Retry exhaustion is intentionally not
// re-logged here: asynq.Config.ErrorHandler receives the same event with the
// task type, retry counters and cause, and it grades the level by task
// importance. Keeping the duplicate string would double every exhausted-retry
// record in Sentry Logs.
func (a AsynqLogger) emit(level zapcore.Level, args ...interface{}) {
	message := strings.TrimSpace(fmt.Sprint(args...))
	if message == "" {
		return
	}
	if level == zapcore.WarnLevel && strings.HasPrefix(message, "Retry exhausted for task id=") {
		return
	}

	logger := a.logger
	if logger == nil {
		logger = NamedLogger(ModuleAsynq)
	}
	fields := []zap.Field{zap.String("detail", Clamp(message))}
	if match := taskIDInMessage.FindStringSubmatch(message); match != nil {
		fields = append(fields, zap.String("task_id", match[1]))
	}
	if match := taskTypePattern.FindStringSubmatch(message); match != nil {
		fields = append(fields, zap.String("task_type", match[2]))
	}
	if match := taskQueue.FindStringSubmatch(message); match != nil {
		fields = append(fields, zap.String("queue", match[2]))
	}

	switch {
	case strings.Contains(message, "shutting down") || strings.HasPrefix(message, "Exiting") || strings.HasPrefix(message, "Starting graceful shutdown"):
		logger.Debug("asynq shutdown progress", fields...)
	case strings.HasPrefix(message, "Retry in ") || strings.Contains(message, "Will retry syncing"):
		logger.Debug("asynq task scheduled for retry", fields...)
	case strings.HasPrefix(message, "revoke task id="):
		logger.Debug("asynq task revoked", fields...)
	case strings.Contains(message, "connection refused") && ShuttingDown():
		// The broker connection is already gone because the process is
		// stopping; there is nobody left to act on it.
		logger.Debug("asynq broker unavailable during shutdown", fields...)
	default:
		logger.Log(level, "asynq log", fields...)
	}
}
