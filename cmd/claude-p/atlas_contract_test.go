package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRealMainAtlasJSONResultShapeAndUsageWithFakeClaude(t *testing.T) {
	fakeClaude := buildFakeClaudeBinary(t)
	t.Setenv("FAKE_CLAUDE_REPLY", "atlas-contract-ok")
	t.Setenv("FAKE_CLAUDE_SESSION_ID", "atlas-contract-session")
	t.Setenv("FAKE_CLAUDE_INPUT_TOKENS", "11")
	t.Setenv("FAKE_CLAUDE_OUTPUT_TOKENS", "7")
	t.Setenv("FAKE_CLAUDE_CACHE_READ_INPUT_TOKENS", "5")
	t.Setenv("FAKE_CLAUDE_CACHE_CREATION_INPUT_TOKENS", "3")
	t.Setenv("FAKE_CLAUDE_TOTAL_COST_USD", "0.1234")
	t.Setenv("FAKE_CLAUDE_DURATION_API_MS", "4567")

	var stdout, stderr bytes.Buffer
	code := realMain([]string{
		"--claude-path", fakeClaude,
		"--output-format", "json",
		"hello atlas contract",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != exitSuccess {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	var result struct {
		Type              string            `json:"type"`
		Subtype           string            `json:"subtype"`
		SessionID         string            `json:"session_id"`
		Result            string            `json:"result"`
		IsError           bool              `json:"is_error"`
		DurationMs        uint64            `json:"duration_ms"`
		DurationAPIMs     uint64            `json:"duration_api_ms"`
		NumTurns          uint32            `json:"num_turns"`
		TotalCostUSD      float64           `json:"total_cost_usd"`
		Usage             map[string]uint64 `json:"usage"`
		PermissionDenials []json.RawMessage `json:"permission_denials"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not json: %v\n%s", err, stdout.String())
	}
	if result.Type != "result" || result.Subtype != "success" || result.SessionID != "atlas-contract-session" || result.Result != "atlas-contract-ok" || result.IsError {
		t.Fatalf("unexpected result identity: %+v", result)
	}
	if result.DurationMs == 0 || result.DurationAPIMs != 4567 || result.NumTurns != 1 || result.TotalCostUSD != 0.1234 {
		t.Fatalf("unexpected telemetry: duration_ms=%d duration_api_ms=%d num_turns=%d total_cost_usd=%f", result.DurationMs, result.DurationAPIMs, result.NumTurns, result.TotalCostUSD)
	}
	wantUsage := map[string]uint64{
		"input_tokens":                11,
		"output_tokens":               7,
		"cache_read_input_tokens":     5,
		"cache_creation_input_tokens": 3,
	}
	for key, want := range wantUsage {
		if got := result.Usage[key]; got != want {
			t.Fatalf("usage[%s]=%d want %d (all usage=%+v)", key, got, want, result.Usage)
		}
	}
	if result.PermissionDenials == nil || len(result.PermissionDenials) != 0 {
		t.Fatalf("permission_denials should be an empty array, got %#v", result.PermissionDenials)
	}
}

func TestRealMainAtlasErrorResultMapsExitAndJSONWithFakeClaude(t *testing.T) {
	fakeClaude := buildFakeClaudeBinary(t)
	t.Setenv("FAKE_CLAUDE_REPLY", "atlas provider failed closed")
	t.Setenv("FAKE_CLAUDE_SESSION_ID", "atlas-error-session")
	t.Setenv("FAKE_CLAUDE_IS_ERROR", "1")

	var stdout, stderr bytes.Buffer
	code := realMain([]string{
		"--claude-path", fakeClaude,
		"--output-format", "json",
		"hello error contract",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not json: %v\n%s", err, stdout.String())
	}
	if result["type"] != "result" || result["subtype"] != "error" || result["is_error"] != true || result["result"] != "atlas provider failed closed" || result["session_id"] != "atlas-error-session" {
		t.Fatalf("unexpected error result: %+v", result)
	}
}

func TestRealMainAtlasMissingTranscriptFailsClosedWithFakeClaude(t *testing.T) {
	fakeClaude := buildFakeClaudeBinary(t)
	t.Setenv("FAKE_CLAUDE_REPLY", "must-not-fallback")
	t.Setenv("FAKE_CLAUDE_MISSING_TRANSCRIPT", "1")

	var stdout, stderr bytes.Buffer
	code := realMain([]string{
		"--claude-path", fakeClaude,
		"--output-format", "json",
		"hello missing transcript",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != exitWrapperError {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("missing transcript must not emit fallback stdout: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "transcript unavailable") {
		t.Fatalf("stderr missing fail-closed error: %q", stderr.String())
	}
}
