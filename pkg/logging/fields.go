package logging

import (
	"context"
	"errors"
	"time"

	"github.com/perfect-panel/server/pkg/requestmeta"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Module names are lower snake_case and ride on logger.Named, so records stay
// attributable without a hand-written "[Module]" message prefix.
const (
	ModuleAsynq         = "asynq"
	ModuleScheduler     = "scheduler"
	ModuleMiddleware    = "middleware"
	ModuleStartup       = "startup"
	ModuleTelegram      = "telegram"
	ModuleOAuth         = "oauth"
	ModuleOrder         = "order"
	ModuleTraffic       = "traffic"
	ModulePurchase      = "purchase"
	ModuleSubscription  = "subscription"
	ModuleEmail         = "email"
	ModuleSMS           = "sms"
	ModuleQuota         = "quota"
	ModuleUser          = "user"
	ModulePayment       = "payment"
	ModulePlugin        = "plugin"
	ModuleServer        = "server"
	ModuleNotification  = "notification"
	ModuleConfiguration = "configuration"
	ModuleShutdown      = "shutdown"
)

// MaxFieldBytes bounds free text coming from remote systems before it lands in
// a structured field.
const MaxFieldBytes = 512

// Sugar returns the global sugared logger tagged with module. Prefer this over a
// bare zap.S() so module attribution never depends on the message text.
func Sugar(module string) *zap.SugaredLogger {
	if module == "" {
		return zap.S()
	}
	return zap.S().Named(module)
}

// NamedLogger returns the unsugared global logger tagged with module for call
// sites that pass zap.Field values directly.
func NamedLogger(module string) *zap.Logger {
	if module == "" {
		return zap.L()
	}
	return zap.L().Named(module)
}

// Ctx returns a logger carrying the request identity that is safe to log. The
// raw client IP, user agent, e-mail and session identifiers stay out of
// structured fields: the redaction policy drops whole records carrying them.
func Ctx(ctx context.Context, module string) *zap.SugaredLogger {
	logger := Sugar(module)
	if ctx == nil {
		return logger
	}
	if metadata, ok := requestmeta.From(ctx); ok && metadata.ActorID != 0 {
		return logger.With("user_id", metadata.ActorID)
	}
	return logger
}

// Err attaches an error under the canonical "err" field name.
func Err(err error) zap.Field {
	if err == nil {
		return zap.Skip()
	}
	// The error text can embed a token or e-mail returned by a remote service.
	return zap.String("err", Clamp(err.Error()))
}

// DurationMS records elapsed milliseconds under "duration_ms".
func DurationMS(d time.Duration) zap.Field {
	return zap.Int64("duration_ms", d.Milliseconds())
}

// Clamp bounds free text so a remote response body cannot inflate a record.
func Clamp(value string) string {
	if len(value) <= MaxFieldBytes {
		return value
	}
	return value[:MaxFieldBytes]
}

// IsBusinessError reports whether err is an expected, client-caused failure: a
// known 4xx-style rejection that needs no human intervention.
func IsBusinessError(err error) bool {
	return err != nil && xerr.IsRejection(err)
}

// FailureLevel grades a failure by "does a human need to act on this": expected
// business rejections are informational, everything else is an error.
func FailureLevel(err error) zapcore.Level {
	switch {
	case err == nil:
		return zapcore.DebugLevel
	case IsBusinessError(err):
		return zapcore.InfoLevel
	default:
		return zapcore.ErrorLevel
	}
}

// Failure logs err at the level implied by FailureLevel. Use it in the single
// boundary that reports a failure (HTTP middleware, queue error handler): inner
// layers wrap with fmt.Errorf("...: %w", err) and return instead of logging
// again.
func Failure(logger *zap.SugaredLogger, msg string, err error, fields ...zap.Field) {
	if logger == nil {
		return
	}
	if err == nil {
		logger.Desugar().Debug(msg, fields...)
		return
	}
	logger.Desugar().Log(FailureLevel(err), msg, append(fields, Err(err))...)
}

// ErrShutdownInProgress marks a failure caused by the process already stopping.
var ErrShutdownInProgress = errors.New("process is shutting down")

// shutdownState is flipped by BeginShutdown. Infrastructure logs consult it so
// the tail of a graceful stop stays out of Sentry.
type shutdownState struct {
	done chan struct{}
}

var processShutdown = &shutdownState{done: make(chan struct{})}

// BeginShutdown records that the process started its graceful stop sequence.
func BeginShutdown() {
	select {
	case <-processShutdown.done:
	default:
		close(processShutdown.done)
	}
}

// ShuttingDown reports whether BeginShutdown already ran.
func ShuttingDown() bool {
	select {
	case <-processShutdown.done:
		return true
	default:
		return false
	}
}
