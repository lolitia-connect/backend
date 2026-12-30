package middleware

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/hertzx"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/perfect-panel/server/pkg/logredact"
	"github.com/perfect-panel/server/pkg/requestmeta"
	"github.com/perfect-panel/server/pkg/xerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const serverStatusPath = "/v1/server/status"

func LoggerMiddleware(svc *svc.ServiceContext) app.HandlerFunc {
	return func(c context.Context, ctx *app.RequestContext) {
		// Capture request metadata and store in context
		clientIP := ctx.ClientIP()
		userAgent := string(ctx.UserAgent())
		metadata := requestmeta.New(clientIP, userAgent)

		// Enrich with IP metadata if available
		if svc.GeoIP != nil {
			metadata = svc.GeoIP.EnrichMetadata(metadata)
		}

		c = requestmeta.With(c, metadata)

		start := time.Now()
		ctx.Next(c)

		cost := time.Since(start)
		responseStatus := responseStatus(ctx)
		method := string(ctx.Method())
		path := string(ctx.Path())
		host := string(ctx.Host())

		// The request line and query string carry credentials (subscription
		// tokens, secret_key) and the bodies can carry identifiers, so every
		// free-text field goes through the redactor before it reaches a sink.
		logs := []zap.Field{
			zap.Int("status", responseStatus),
			zap.String("method", method),
			zap.String("route", path),
			zap.String("request", logredact.Text(method+" "+host+string(ctx.URI().RequestURI()))),
		}
		if errMessage := hertzxErrorMessage(ctx); errMessage != "" {
			logs = append(logs, zap.String("err", logredact.Text(errMessage)))
		}
		if shouldLogBody(method, path) {
			logs = append(logs, zap.Any("request_body", logredact.Text(string(maskSensitiveFields(ctx.Request.Body(), []string{"password", "old_password", "new_password", "api_key", "api_token"})))))
			logs = append(logs, zap.Any("response_body", logredact.Text(string(ctx.Response.Body()))))
		} else if isBodyMethod(method) {
			logs = append(logs, zap.Bool("body_omitted", true))
		}
		logs = append(logs, logging.DurationMS(cost))

		// Classify ordinary business rejections separately from routine skips and retries.
		level, message := requestLogLevel(ctx, responseStatus)
		zap.L().Log(level, message, logs...)

		if responseStatus == consts.StatusNotFound {
			zap.L().Debug("route not matched",
				zap.String("host", host),
				zap.String("route", path),
				zap.Bool("pan_domain", svc.Config.Subscribe.PanDomain),
			)
		}
	}
}

// requestLogLevel picks the single level for an access record.
func requestLogLevel(ctx *app.RequestContext, status int) (zapcore.Level, string) {
	if status >= 500 && status <= 599 {
		if isExpectedRetry(ctx) {
			return zapcore.DebugLevel, "http request deferred"
		}
		return zapcore.ErrorLevel, "http request failed"
	}
	last := requestError(ctx)
	switch {
	case last == nil:
		return zapcore.DebugLevel, "http request completed"
	case isStatusReportForMissingServer(ctx, last):
		return zapcore.DebugLevel, "server status report skipped"
	case xerr.IsRejection(last):
		return zapcore.InfoLevel, "http request rejected"
	default:
		return zapcore.ErrorLevel, "http request failed"
	}
}

func isStatusReportForMissingServer(ctx *app.RequestContext, err error) bool {
	if string(ctx.Method()) != consts.MethodPost || string(ctx.Path()) != serverStatusPath {
		return false
	}
	code, ok := xerr.CodeOf(err)
	return ok && code == xerr.NodeNotExist
}

func requestError(ctx *app.RequestContext) error {
	if wrapped, ok := hertzx.ContextFromRequestContext(ctx); ok {
		if last := wrapped.Errors.Last(); last != nil {
			return last.Err
		}
	}
	if last := ctx.Errors.Last(); last != nil {
		return last.Err
	}
	return nil
}

func isExpectedRetry(ctx *app.RequestContext) bool {
	err := requestError(ctx)
	return ctx.Response.StatusCode() == consts.StatusServiceUnavailable && err != nil && errors.Is(err, node.ErrServerBusy)
}

func responseStatus(ctx *app.RequestContext) int {
	status := ctx.Response.StatusCode()
	if status == 0 {
		return consts.StatusOK
	}
	return status
}

func hertzxErrorMessage(ctx *app.RequestContext) string {
	c, ok := hertzx.ContextFromRequestContext(ctx)
	if !ok || c.Errors.Last() == nil {
		return ""
	}
	var e *xerr.CodeError
	if errors.As(c.Errors.Last().Err, &e) {
		return e.GetErrMsg()
	}
	return c.Errors.Last().Error()
}

func shouldLogBody(method, path string) bool {
	path = strings.TrimSuffix(path, "/")
	return isBodyMethod(method) && !isServerTelemetryPath(path) && path != "/v1/admin/log/setting" && path != "/v1/public/redemption"
}

func isBodyMethod(method string) bool {
	switch method {
	case consts.MethodPost, consts.MethodPut, consts.MethodDelete:
		return true
	default:
		return false
	}
}

func isServerTelemetryPath(path string) bool {
	switch {
	case path == "/v1/server/online":
		return true
	case path == "/v1/server/push":
		return true
	case path == serverStatusPath:
		return true
	case strings.HasPrefix(path, "/v2/server/"):
		return true
	default:
		return false
	}
}

func maskSensitiveFields(data []byte, fieldsToMask []string) []byte {
	var jsonData map[string]interface{}
	if err := json.Unmarshal(data, &jsonData); err != nil {
		return data
	}

	for _, field := range fieldsToMask {
		if _, exists := jsonData[field]; exists {
			jsonData[field] = "***" // use *** to mask sensitive fields
		}
	}
	maskedData, err := json.Marshal(jsonData)
	if err != nil {
		return data
	}
	return maskedData
}
