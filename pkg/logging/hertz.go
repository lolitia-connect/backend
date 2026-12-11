package logging

import (
	"context"
	"fmt"
	"io"
	"strings"

	hertzerrors "github.com/cloudwego/hertz/pkg/common/errors"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type HertzLogger struct{}

func NewHertzLogger() HertzLogger {
	return HertzLogger{}
}

func (HertzLogger) Trace(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.DebugLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Debug(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.DebugLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Info(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.InfoLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Notice(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.InfoLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Warn(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.WarnLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Error(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.ErrorLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (HertzLogger) Fatal(v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.FatalLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprint(v...))))
}

func (l HertzLogger) Tracef(format string, v ...interface{}) {
	l.writef(zapcore.DebugLevel, format, v...)
}

func (l HertzLogger) Debugf(format string, v ...interface{}) {
	l.writef(zapcore.DebugLevel, format, v...)
}

func (l HertzLogger) Infof(format string, v ...interface{}) {
	l.writef(zapcore.InfoLevel, format, v...)
}

func (l HertzLogger) Noticef(format string, v ...interface{}) {
	l.writef(zapcore.InfoLevel, format, v...)
}

func (l HertzLogger) Warnf(format string, v ...interface{}) {
	l.writef(zapcore.WarnLevel, format, v...)
}

// writef keeps framework-provided text out of the message key: the message stays
// static and the rendered text travels in a bounded detail field.
func (HertzLogger) writef(level zapcore.Level, format string, v ...interface{}) {
	zap.L().Named("hertz").Log(level, "hertz log", zap.String("detail", Clamp(fmt.Sprintf(format, v...))))
}

func (HertzLogger) Errorf(format string, v ...interface{}) {
	// Hertz passes err.Error() here, after discarding the parser's error type.
	if (format == "HERTZ: "+hlog.EngineErrorFormat || format == hlog.EngineErrorFormat) && len(v) == 2 {
		if reason, ok := v[0].(string); ok && isExpectedRequestError(reason) {
			zap.L().Named("hertz").Debug("hertz expected request error ignored")
			return
		}
	}
	zap.L().Named("hertz").Log(zapcore.ErrorLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprintf(format, v...))))
}

func isExpectedRequestError(reason string) bool {
	if reason == hertzerrors.ErrHeaderTooLarge.Error() || reason == hertzerrors.ErrBodyTooLarge.Error() {
		return true
	}
	if strings.HasPrefix(reason, "connection read timeout ") || strings.HasPrefix(reason, "connection write timeout ") {
		return true
	}
	header, ok := strings.CutPrefix(reason, "error when reading request headers: ")
	if !ok {
		return false
	}
	cause, _, _ := strings.Cut(header, ". Buffer size=")
	switch cause {
	case "malformed HTTP request", "invalid header name", "non-numeric chars at the end of Content-Length",
		"EOF", "unexpected EOF", "timeout", "duplicate Content-Length header with conflicting values", "multiple Transfer-Encoding headers are not allowed":
		return true
	}
	return strings.HasPrefix(cause, "invalid header key ") || strings.HasPrefix(cause, "invalid header value ") ||
		strings.HasPrefix(cause, "unsupported Transfer-Encoding:") || strings.HasPrefix(cause, "both Transfer-Encoding and Content-Length headers are present in request:")
}

func (HertzLogger) Fatalf(format string, v ...interface{}) {
	zap.L().Named("hertz").Log(zapcore.FatalLevel, "hertz log", zap.String("detail", Clamp(fmt.Sprintf(format, v...))))
}

func (l HertzLogger) CtxTracef(_ context.Context, format string, v ...interface{}) {
	l.Tracef(format, v...)
}

func (l HertzLogger) CtxDebugf(_ context.Context, format string, v ...interface{}) {
	l.Debugf(format, v...)
}

func (l HertzLogger) CtxInfof(_ context.Context, format string, v ...interface{}) {
	l.Infof(format, v...)
}

func (l HertzLogger) CtxNoticef(_ context.Context, format string, v ...interface{}) {
	l.Noticef(format, v...)
}

func (l HertzLogger) CtxWarnf(_ context.Context, format string, v ...interface{}) {
	l.Warnf(format, v...)
}

func (l HertzLogger) CtxErrorf(_ context.Context, format string, v ...interface{}) {
	l.Errorf(format, v...)
}

func (l HertzLogger) CtxFatalf(_ context.Context, format string, v ...interface{}) {
	l.Fatalf(format, v...)
}

func (HertzLogger) SetLevel(hlog.Level) {
}

func (HertzLogger) SetOutput(io.Writer) {
}
