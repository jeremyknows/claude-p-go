package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	claudep "github.com/jmadore-payfacto/claude-p-go"
	"github.com/jmadore-payfacto/claude-p-go/internal/args"
)

func TestRealMainHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--help"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitSuccess {
		t.Fatalf("exit %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Usage:") {
		t.Fatalf("stdout missing help: %q", stdout.String())
	}
}

func TestRealMainVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--version"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitSuccess {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasPrefix(stdout.String(), "claude-p ") {
		t.Fatalf("stdout: %q", stdout.String())
	}
}

func TestRealMainBadArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--output-format", "yaml"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitWrapperError {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr.String(), "bad arguments") {
		t.Fatalf("stderr: %q", stderr.String())
	}
}

func TestRealMainEmptyPrompt(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := realMain(nil, strings.NewReader(""), &stdout, &stderr)
	if code != exitWrapperError {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr.String(), "empty prompt") {
		t.Fatalf("stderr: %q", stderr.String())
	}
}

func TestRealMainInputFileMissing(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--input-file", "/no/such/path/here"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitWrapperError {
		t.Fatalf("exit %d", code)
	}
}

func TestResolvePromptPositional(t *testing.T) {
	got, err := resolvePrompt(args.Options{HasPrompt: true, Prompt: "hi"}, strings.NewReader("from-stdin"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "hi" {
		t.Fatalf("got %q", got)
	}
}

func TestResolvePromptStdin(t *testing.T) {
	got, err := resolvePrompt(args.Options{}, strings.NewReader("from-stdin\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "from-stdin" {
		t.Fatalf("got %q", got)
	}
}

func TestResolvePromptStdinTrimsCRLF(t *testing.T) {
	got, err := resolvePrompt(args.Options{}, strings.NewReader("hello\r\n\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestResolvePromptInputFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(path, []byte("file-prompt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := resolvePrompt(args.Options{InputFile: path}, strings.NewReader("ignored"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "file-prompt" {
		t.Fatalf("got %q", got)
	}
}

func TestResolvePromptInputFileMissing(t *testing.T) {
	_, err := resolvePrompt(args.Options{InputFile: "/no/such/file"}, strings.NewReader(""))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestResolvePromptHonorsByteLimit(t *testing.T) {
	// Build a payload larger than maxPromptBytes; expect truncation, not error.
	oversize := strings.Repeat("a", maxPromptBytes+1024)
	got, err := resolvePrompt(args.Options{}, strings.NewReader(oversize))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxPromptBytes {
		t.Fatalf("len=%d want %d", len(got), maxPromptBytes)
	}
}

func buildFakeClaudeBinary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	name := "fake-claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", out, "github.com/jmadore-payfacto/claude-p-go/cmd/fake-claude")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake-claude: %v\n%s", err, output)
	}
	return out
}

func TestRealMainAtlasJSONFlagsWithFakeClaude(t *testing.T) {
	fakeClaude := buildFakeClaudeBinary(t)
	argvPath := filepath.Join(t.TempDir(), "argv.json")
	t.Setenv("FAKE_CLAUDE_ARGV_PATH", argvPath)
	t.Setenv("FAKE_CLAUDE_REPLY", "atlas-json-ok")
	t.Setenv("FAKE_CLAUDE_SESSION_ID", "atlas-session")

	workDir := t.TempDir()
	promptFile := filepath.Join(workDir, "system.md")
	mcpFile := filepath.Join(workDir, "mcp.json")
	if err := os.WriteFile(promptFile, []byte("system prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcpFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := realMain([]string{
		"--claude-path", fakeClaude,
		"--output-format", "json",
		"--model", "sonnet",
		"--max-turns", "3",
		"--allowed-tools", "Read,Edit",
		"--dangerously-skip-permissions",
		"--resume", "resume-session",
		"--continue",
		"--session-id", "atlas-session",
		"--cwd", workDir,
		"--verbose",
		"--append-system-prompt-file", promptFile,
		"--strict-mcp-config",
		"--mcp-config", mcpFile,
		"hello atlas",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != exitSuccess {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not json: %v\n%s", err, stdout.String())
	}
	if result["type"] != "result" || result["result"] != "atlas-json-ok" || result["session_id"] != "atlas-session" {
		t.Fatalf("unexpected result: %+v", result)
	}

	data, err := os.ReadFile(argvPath)
	if err != nil {
		t.Fatal(err)
	}
	var childArgv []string
	if err := json.Unmarshal(data, &childArgv); err != nil {
		t.Fatal(err)
	}
	wantInOrder := []string{
		"--settings",
		"--model", "sonnet",
		"--max-turns", "3",
		"--allowedTools", "Read,Edit",
		"--dangerously-skip-permissions",
		"--resume", "resume-session",
		"--continue",
		"--session-id", "atlas-session",
		"--verbose",
		"--append-system-prompt-file", promptFile,
		"--strict-mcp-config",
		"--mcp-config", mcpFile,
	}
	assertSubsequence(t, childArgv, wantInOrder)
}

func TestRealMainAtlasStreamJSONWithFakeClaude(t *testing.T) {
	fakeClaude := buildFakeClaudeBinary(t)
	t.Setenv("FAKE_CLAUDE_REPLY", "atlas-stream-ok")
	t.Setenv("FAKE_CLAUDE_SESSION_ID", "atlas-stream-session")

	var stdout, stderr bytes.Buffer
	code := realMain([]string{
		"--claude-path", fakeClaude,
		"--output-format=stream-json",
		"--verbose",
		"hello stream",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != exitSuccess {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected replay plus result lines, got %d: %q", len(lines), stdout.String())
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatalf("last line is not json: %v\n%s", err, lines[len(lines)-1])
	}
	if last["type"] != "result" || last["result"] != "atlas-stream-ok" {
		t.Fatalf("unexpected final result: %+v", last)
	}
}

func assertSubsequence(t *testing.T, got, want []string) {
	t.Helper()
	pos := 0
	for _, token := range got {
		if pos < len(want) && token == want[pos] {
			pos++
		}
	}
	if pos != len(want) {
		t.Fatalf("argv missing subsequence\nwant: %v\ngot:  %v", want, got)
	}
}

func TestMapErrorExit(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"session start timeout", claudep.ErrSessionStartTimeout, exitTimeout},
		{"stop timeout", claudep.ErrStopTimeout, exitTimeout},
		{"spawn failed", claudep.ErrSpawnFailed, exitWrapperError},
		{"transcript unavailable", claudep.ErrTranscriptUnavailable, exitWrapperError},
		{"unknown", errors.New("anything else"), exitWrapperError},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := mapErrorExit(tt.err); got != tt.want {
				t.Fatalf("got %d want %d", got, tt.want)
			}
		})
	}
}
