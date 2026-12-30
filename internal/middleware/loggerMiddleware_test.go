package middleware

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/perfect-panel/server/internal/model/node"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/hertzx"
	"github.com/perfect-panel/server/pkg/logredact"
	"github.com/perfect-panel/server/pkg/xerr"
	"go.uber.org/zap/zapcore"
)

func TestOnlyKnownRefreshRejectionDowngrades503(t *testing.T) {
	ctx := app.NewContext(0)
	ctx.Response.SetStatusCode(consts.StatusServiceUnavailable)
	ctx.Response.Header.Set("Retry-After", "1")
	if isExpectedRetry(ctx) {
		t.Fatal("a genuine 503 was classified as an expected retry")
	}
	if level, _ := requestLogLevel(ctx, consts.StatusServiceUnavailable); level != zapcore.ErrorLevel {
		t.Fatalf("genuine 503 log level = %v, want error", level)
	}
	ctx.Error(node.ErrServerBusy)
	if !isExpectedRetry(ctx) {
		t.Fatal("the node refresh refusal was classified as a service failure")
	}
	if level, _ := requestLogLevel(ctx, consts.StatusServiceUnavailable); level != zapcore.DebugLevel {
		t.Fatalf("expected retry log level = %v, want debug", level)
	}
}

func TestOtherBusinessRejectionsKeepInfoLevel(t *testing.T) {
	for _, tc := range []struct {
		method string
		path   string
		code   uint32
	}{
		{consts.MethodGet, "/v1/admin/server/detail", xerr.NodeNotExist},
		{consts.MethodPost, "/v1/server/status", xerr.InvalidParams},
	} {
		t.Run(tc.path, func(t *testing.T) {
			ctx := app.NewContext(0)
			ctx.Request.Header.SetMethod(tc.method)
			ctx.Request.SetRequestURI(tc.path)
			ctx.Error(xerr.NewErrCode(tc.code))
			if level, _ := requestLogLevel(ctx, consts.StatusOK); level != zapcore.InfoLevel {
				t.Fatalf("business rejection log level = %v, want info", level)
			}
		})
	}
}

func TestBusinessErrorInHertzXContextIsLoggedAsFailure(t *testing.T) {
	ctx := app.NewContext(0)
	wrapped := hertzx.NewContext(context.Background(), ctx)
	wrapped.Error(xerr.NewErrCode(xerr.ERROR))

	level, message := requestLogLevel(ctx, consts.StatusOK)
	if level != zapcore.ErrorLevel || message != "http request failed" {
		t.Fatalf("request log = %v/%q, want error/http request failed", level, message)
	}
}

// A subscription URL carries the user's token as a query parameter and the
// access log writes the whole request line, so the token must not survive into
// the sink.
func TestLoggedRequestLineRedactsSubscriptionToken(t *testing.T) {
	requestLine := "GET example.test/v1/subscribe?token=abcdef123456&flag=clash"
	got := logredact.Text(requestLine)

	if strings.Contains(got, "abcdef123456") {
		t.Fatalf("subscription token survived redaction: %s", got)
	}
	if !strings.Contains(got, "flag=clash") {
		t.Fatalf("harmless query parameter was dropped: %s", got)
	}
}

func TestDownlinkTraceDoesNotExposeNodeSecret(t *testing.T) {
	ctx := app.NewContext(0)
	ctx.Request.SetRequestURI("/v1/server/downlink/events?server_id=7&secret_key=nodecredential")
	for _, attr := range requestAttributes(ctx) {
		if strings.Contains(attr.Value.AsString(), "nodecredential") {
			t.Fatalf("node secret exposed in trace attribute %s", attr.Key)
		}
	}
	if string(ctx.QueryArgs().Peek("secret_key")) != "nodecredential" {
		t.Fatal("trace redaction modified the authenticated request")
	}
}

func TestLoggedQueryRedactsNodeSecret(t *testing.T) {
	got := logredact.Text("secret_key=nodecredential&protocol=vless")

	if strings.Contains(got, "nodecredential") {
		t.Fatalf("node secret survived redaction: %s", got)
	}
}

// Bodies are masked by key first and then redacted, so a credential that sits
// in a field the key list does not know about is still removed.
func TestLoggedBodyRedactsBeyondKeyMasking(t *testing.T) {
	body := []byte(`{"email":"alice@example.com","password":"hunter2","api_key":"nkp_private_key","api_token":"legacy-private-key","note":"ping admin@example.com"}`)

	masked := maskSensitiveFields(body, []string{"password", "old_password", "new_password", "api_key", "api_token"})
	if strings.Contains(string(masked), "hunter2") || strings.Contains(string(masked), "nkp_private_key") || strings.Contains(string(masked), "legacy-private-key") {
		t.Fatalf("key masking left the password in place: %s", masked)
	}

	got := logredact.Text(string(masked))
	if strings.Contains(got, "alice@example.com") || strings.Contains(got, "admin@example.com") {
		t.Fatalf("redaction left an e-mail address in place: %s", got)
	}
	if !strings.Contains(got, "ping") {
		t.Fatalf("redaction dropped the surrounding diagnostic text: %s", got)
	}
}

// maskSensitiveFields must not corrupt a body it cannot parse.
func TestMaskSensitiveFieldsLeavesNonJSONAlone(t *testing.T) {
	body := []byte("not json at all")
	if got := maskSensitiveFields(body, []string{"password"}); string(got) != string(body) {
		t.Fatalf("maskSensitiveFields = %q, want %q", got, body)
	}
}

func TestPanDomainMiddlewareRejectsUnusableRequests(t *testing.T) {
	tests := []struct {
		name  string
		host  string
		ua    string
		limit bool
	}{
		{name: "empty user agent", host: "panel.example.test", limit: true},
		{name: "host without subdomain", host: "localhost"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := app.NewContext(0)
			raw.Request.SetRequestURI("/")
			raw.Request.Header.SetHost(tc.host)
			raw.Request.Header.Set("User-Agent", tc.ua)
			ctx := hertzx.NewContext(context.Background(), raw)
			service := &svc.ServiceContext{}
			service.Config.Subscribe.PanDomain = true
			service.Config.Subscribe.UserAgentLimit = tc.limit
			PanDomainMiddleware(service)(ctx)
			if raw.Response.StatusCode() != http.StatusForbidden || string(raw.Response.Body()) != "Access denied" {
				t.Fatalf("response = %d %q, want forbidden", raw.Response.StatusCode(), raw.Response.Body())
			}
		})
	}
}
