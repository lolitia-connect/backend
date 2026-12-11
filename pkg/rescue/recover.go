package rescue

import (
	"context"
	"runtime/debug"

	"go.uber.org/zap"
)

// Recover is used with defer to do cleanup on panics.
// Use it like:
//
//	defer Recover(func() {})
func Recover(cleanups ...func()) {
	for _, cleanup := range cleanups {
		cleanup()
	}

	if p := recover(); p != nil {
		zap.S().Errorw("panic recovered",
			zap.Any("panic", p),
			zap.ByteString("stacktrace", debug.Stack()),
		)
	}
}

// RecoverCtx is used with defer to do cleanup on panics.
func RecoverCtx(ctx context.Context, cleanups ...func()) {
	for _, cleanup := range cleanups {
		cleanup()
	}

	if p := recover(); p != nil {
		zap.S().Errorw("panic recovered",
			zap.Any("panic", p),
			zap.ByteString("stacktrace", debug.Stack()),
		)
	}
}
