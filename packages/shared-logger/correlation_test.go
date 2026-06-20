package sharedlogger

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCorrelationIDFromHeader verifies that an inbound X-Correlation-ID header
// flows through the CorrelationID middleware and lands on the JSON log line
// emitted by a handler logging via LoggerFromContext(ctx).
func TestCorrelationIDFromHeader(t *testing.T) {
	var buf bytes.Buffer
	base := NewWithWriter("info", &buf)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		LoggerFromContext(r.Context()).Info("handled")
		w.WriteHeader(http.StatusOK)
	})

	mw := CorrelationID(base)
	srv := mw(handler)

	req := httptest.NewRequest(http.MethodGet, "/things", nil)
	req.Header.Set("X-Correlation-ID", "abc")
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, req)

	// The middleware must echo the inbound correlation id back on the response.
	if got := rec.Header().Get("X-Correlation-ID"); got != "abc" {
		t.Errorf("response X-Correlation-ID: got %q want %q", got, "abc")
	}

	line := decodeLastLogLine(t, &buf)
	if line["correlation_id"] != "abc" {
		t.Errorf("log correlation_id: got %v want %q", line["correlation_id"], "abc")
	}
	if line["path"] != "/things" {
		t.Errorf("log path: got %v want %q", line["path"], "/things")
	}
}

// TestCorrelationIDGeneratedWhenAbsent verifies that when no X-Correlation-ID
// header is present, the middleware generates a non-empty id, echoes it on the
// response header, and stamps it on the log line.
func TestCorrelationIDGeneratedWhenAbsent(t *testing.T) {
	var buf bytes.Buffer
	base := NewWithWriter("info", &buf)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		LoggerFromContext(r.Context()).Info("handled")
		w.WriteHeader(http.StatusOK)
	})

	srv := CorrelationID(base)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, req)

	respCID := rec.Header().Get("X-Correlation-ID")
	if respCID == "" {
		t.Fatal("expected a generated X-Correlation-ID on the response, got empty")
	}

	line := decodeLastLogLine(t, &buf)
	logCID, _ := line["correlation_id"].(string)
	if logCID == "" {
		t.Error("expected a generated correlation_id on the log line, got empty")
	}
	if logCID != respCID {
		t.Errorf("log correlation_id %q must match response header %q", logCID, respCID)
	}
}

// TestLoggerFromContextFallsBack verifies that LoggerFromContext returns a
// usable logger even when no correlation logger was injected.
func TestLoggerFromContextFallsBack(t *testing.T) {
	if LoggerFromContext(nil) == nil {
		t.Fatal("LoggerFromContext(nil) must not return nil")
	}
}

// decodeLastLogLine parses the final non-empty JSON line from buf.
func decodeLastLogLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var last map[string]any
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatalf("decode log line: %v", err)
		}
		last = m
	}
	if last == nil {
		t.Fatalf("no JSON log line emitted; buffer=%q", buf.String())
	}
	return last
}
