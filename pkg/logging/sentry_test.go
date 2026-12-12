package logging

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/getsentry/sentry-go"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestSentryTraceIDHeaderSwitch(t *testing.T) {
	defer CloseSentry()
	const dsn = "http://test-key@127.0.0.1:1/42"
	if err := ConfigureSentryProducts(false, false, false, false, true, dsn, true); err != nil {
		t.Fatal(err)
	}
	_, finish, traceID := StartSentryRequest(context.Background(), "GET /trace-id")
	if len(traceID) != 32 {
		t.Fatalf("trace ID length = %d, want 32", len(traceID))
	}
	finish(200, true)
	if err := ConfigureSentryProducts(false, false, false, false, false, dsn, true); err != nil {
		t.Fatal(err)
	}
	_, finish, traceID = StartSentryRequest(context.Background(), "GET /trace-id")
	if traceID != "" {
		t.Fatalf("trace ID returned while header switch disabled: %q", traceID)
	}
	finish(200, true)
}

func TestSentryTransactionPayloadIsValid(t *testing.T) {
	events := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		events <- body
	}))
	defer server.Close()
	defer CloseSentry()
	dsn := strings.Replace(server.URL, "://", "://sdk-key@", 1) + "/42"
	if err := ConfigureSentryProducts(false, false, true, false, false, dsn, true); err != nil {
		t.Fatal(err)
	}
	_, finish, _ := StartSentryRequest(context.Background(), "GET /health")
	finish(200, true)
	select {
	case envelope := <-events:
		lines := bytes.Split(bytes.TrimSpace(envelope), []byte("\n"))
		if len(lines) < 3 || !bytes.Contains(lines[1], []byte(`"type":"transaction"`)) {
			t.Fatalf("unexpected transaction envelope: %s", envelope)
		}
		var event sentry.Event
		if err := json.Unmarshal(lines[2], &event); err != nil {
			t.Fatal(err)
		}
		if event.Type != "transaction" || event.Transaction != "GET /health" || event.StartTime.IsZero() || event.Timestamp.IsZero() || event.Timestamp.Before(event.StartTime) {
			t.Fatalf("invalid transaction payload: %s", lines[2])
		}
		if _, ok := event.Contexts["trace"]; !ok {
			t.Fatalf("transaction trace context missing: %s", lines[2])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for transaction envelope")
	}
}

func TestSentryReportsOnlySanitizedFailures(t *testing.T) {
	events := make(chan []byte, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/42/envelope/" {
			t.Errorf("unexpected project endpoint %s", r.URL.Path)
		}
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(reader)
			if err != nil {
				t.Error(err)
				return
			}
			defer gz.Close()
			reader = gz
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Error(err)
			return
		}
		events <- body
	}))
	defer server.Close()
	dsn := strings.Replace(server.URL, "://", "://sdk-key@", 1) + "/42"
	defer CloseSentry()
	local, logs := observer.New(zapcore.DebugLevel)
	restore := zap.ReplaceGlobals(zap.New(zapcore.NewTee(local, &backendSentry)))
	defer restore()
	logger := zap.L().With(zap.String("request_body", "private-field"))
	logger.Error("disabled-first")
	if err := ConfigureSentry(true, dsn, true); err != nil {
		t.Fatal(err)
	}
	requestCtx, finishRequest, _ := StartSentryRequest(context.Background(), "GET /test")
	RecordSentryRequestMetrics(requestCtx, "GET", "/test", 200, 12*time.Millisecond)
	logger.Info("HTTP Request", zap.Int("status", 200))
	logger.Info("service ready")
	previousHertzLogger := hlog.DefaultLogger()
	hlog.SetLogger(NewHertzLogger())
	defer hlog.SetLogger(previousHertzLogger)
	h := hlog.SystemLogger()
	h.Errorf(hlog.EngineErrorFormat, "error when reading request headers: malformed HTTP request. Buffer size=12, contents: \"SSH-2.0-Go\\r\\n\"", "untrusted-peer")
	logger.Warn("expected denial")
	h.Errorf(hlog.EngineErrorFormat, "error when reading request headers: unexpected reader failure. Buffer size=1, contents: private-payload", "untrusted-peer")
	logger.Error("HTTP Error", zap.String("token", "private-token"))
	finishRequest(200, true)
	if err := ConfigureSentry(false, "", false); err != nil {
		t.Fatal(err)
	}
	logger.Error("disabled-again")
	if len(events) != 5 {
		t.Fatalf("delivered %d envelopes, want two error events, one log, one transaction, and one metric envelope", len(events))
	}
	errorEvents := 0
	logEnvelopes := 0
	transactionEnvelopes := 0
	metricEnvelopes := 0
	for range 5 {
		envelope := <-events
		lines := bytes.Split(bytes.TrimSpace(envelope), []byte("\n"))
		if len(lines) < 3 {
			t.Fatal("missing envelope item")
		}
		payload := lines[2]
		if bytes.Contains(lines[1], []byte(`"type":"log"`)) {
			logEnvelopes++
			if bytes.Contains(payload, []byte(`"body":"HTTP Request"`)) {
				t.Fatal("HTTP Request was sent to Sentry Logs")
			}
			for _, body := range []string{`"body":"service ready"`, `"body":"HTTP Error"`} {
				if !bytes.Contains(payload, []byte(body)) {
					t.Errorf("Sentry Logs payload missing %s", body)
				}
			}
			if bytes.Contains(payload, []byte("private-token")) {
				t.Fatal("sensitive log attribute was not redacted")
			}
			continue
		}
		if bytes.Contains(lines[1], []byte(`"type":"transaction"`)) {
			transactionEnvelopes++
			continue
		}
		if bytes.Contains(lines[1], []byte(`"type":"trace_metric"`)) {
			metricEnvelopes++
			continue
		}
		for _, secret := range []string{"private-", "SSH-2.0", "untrusted-peer", "sdk-key", "request_body", `"server_name"`, `"abs_path"`} {
			if bytes.Contains(payload, []byte(secret)) {
				t.Fatalf("unexpected %q in event", secret)
			}
		}
		if !bytes.Contains(lines[1], []byte(`"type":"event"`)) {
			t.Fatalf("unexpected envelope header: %s", lines[1])
		}
		errorEvents++
		var event sentry.Event
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		if event.Level != sentry.LevelError || event.Environment != "development" || event.Release == "" || len(event.Exception) == 0 || event.Exception[0].Stacktrace == nil || len(event.Exception[0].Stacktrace.Frames) == 0 {
			t.Fatalf("incomplete event: %s", payload)
		}
	}
	if errorEvents != 2 || logEnvelopes != 1 || transactionEnvelopes != 1 || metricEnvelopes != 1 {
		t.Fatalf("got %d error events, %d log, %d transaction, and %d metric envelopes, want 2, 1, 1, and 1", errorEvents, logEnvelopes, transactionEnvelopes, metricEnvelopes)
	}
	if logs.FilterMessage("HTTP Request").FilterLevelExact(zapcore.InfoLevel).Len() != 1 {
		t.Fatal("HTTP Request was not logged locally at info level")
	}
	if logs.FilterLevelExact(zapcore.DebugLevel).Len() != 1 || logs.FilterLevelExact(zapcore.ErrorLevel).Len() != 4 {
		t.Fatal("unexpected local severity for malformed traffic or genuine failures")
	}
}

// Every error-level record used to leave as "Backend error", so unrelated
// failures landed in one Sentry issue that named nothing. The static message
// and the task type are what tell them apart.
func TestSentryErrorEventNamesTheFailure(t *testing.T) {
	events := make(chan []byte, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		events <- body
	}))
	defer server.Close()
	dsn := strings.Replace(server.URL, "://", "://sdk-key@", 1) + "/42"
	defer CloseSentry()
	local, _ := observer.New(zapcore.DebugLevel)
	restore := zap.ReplaceGlobals(zap.New(zapcore.NewTee(local, &backendSentry)))
	defer restore()
	if err := ConfigureSentry(true, dsn, true); err != nil {
		t.Fatal(err)
	}

	zap.L().Named("asynq").Error("task retries exhausted",
		zap.String("task_type", "defer:order:close"),
		zap.String("task_id", "cbe5ef1d-115f-4a84-ac4b-870a48507c80"),
		zap.String("err", "order checkout is in progress"),
	)
	zap.L().Named("asynq").Error("task retries exhausted",
		zap.String("task_type", "scheduler:traffic:flush"),
		zap.String("err", "asynq: task lease expired"),
	)
	zap.L().Named("startup").Error("service failed")

	type seen struct {
		title, detail string
		tags          map[string]string
	}
	var got []seen
	for range 3 {
		select {
		case envelope := <-events:
			lines := bytes.Split(bytes.TrimSpace(envelope), []byte("\n"))
			var event sentry.Event
			if err := json.Unmarshal(lines[2], &event); err != nil {
				t.Fatal(err)
			}
			got = append(got, seen{event.Exception[0].Type, event.Exception[0].Value, event.Tags})
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for error envelopes")
		}
	}
	if len(got) != 3 {
		t.Fatalf("received %d events, want 3", len(got))
	}
	byTask := map[string]seen{}
	var untitled int
	for _, event := range got {
		switch event.tags["task_type"] {
		case "defer:order:close", "scheduler:traffic:flush":
			byTask[event.tags["task_type"]] = event
		default:
			if event.title == "service failed" {
				untitled++
			}
		}
	}
	closeTask := byTask["defer:order:close"]
	if closeTask.title != "task retries exhausted" || closeTask.detail != "order checkout is in progress" {
		t.Fatalf("close-task event = %+v, want the static message as title and the error text as detail", closeTask)
	}
	flushTask := byTask["scheduler:traffic:flush"]
	if flushTask.title != "task retries exhausted" || flushTask.detail != "asynq: task lease expired" {
		t.Fatalf("flush-task event = %+v", flushTask)
	}
	if untitled != 1 {
		t.Fatalf("events without a task type = %d, want the one startup failure", untitled)
	}
	for _, event := range got {
		for _, value := range []string{event.title, event.detail, event.tags["task_type"]} {
			if strings.Contains(value, "cbe5ef1d") {
				t.Fatalf("task id leaked into the issue title or tags: %+v", event)
			}
		}
	}
}

func TestHertzLoggerClassifiesConnectionTimeoutAsDebug(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := zap.ReplaceGlobals(zap.New(core))
	defer restore()

	NewHertzLogger().Errorf(hlog.EngineErrorFormat, "connection read timeout 192.0.2.1:1234", "192.0.2.1:1234")

	if logs.FilterMessage("hertz expected request error ignored").FilterLevelExact(zapcore.DebugLevel).Len() != 1 {
		t.Fatalf("connection timeout was not downgraded to debug: %+v", logs.All())
	}
	if logs.FilterLevelExact(zapcore.ErrorLevel).Len() != 0 {
		t.Fatalf("connection timeout still emitted an error: %+v", logs.All())
	}
}
