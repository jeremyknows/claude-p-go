package driver

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

var (
	fakeClaudeOnce sync.Once
	fakeClaudePath string
	fakeClaudeErr  error
)

// buildFakeClaude compiles cmd/fake-claude into a temp binary the test can
// pass as opts.ClaudePath. Built once per test run.
func buildFakeClaude(t *testing.T) string {
	t.Helper()
	fakeClaudeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "fake-claude-build-*")
		if err != nil {
			fakeClaudeErr = err
			return
		}
		name := "fake-claude"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		out := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", out, "github.com/jmadore-payfacto/claude-p-go/cmd/fake-claude")
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fakeClaudeErr = err
			return
		}
		fakeClaudePath = out
	})
	if fakeClaudeErr != nil {
		t.Fatalf("build fake-claude: %v", fakeClaudeErr)
	}
	return fakeClaudePath
}

func TestRunEndToEndHermetic(t *testing.T) {
	bin := buildFakeClaude(t)
	t.Setenv("FAKE_CLAUDE_REPLY", "pong")
	t.Setenv("FAKE_CLAUDE_SESSION_ID", "hermetic-1")

	res, err := Run(Options{
		Prompt:     "ping",
		ClaudePath: bin,
		TimeoutMs:  15000,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Summary.FinalText != "pong" {
		t.Fatalf("FinalText=%q want %q", res.Summary.FinalText, "pong")
	}
	if res.Summary.SessionID != "hermetic-1" {
		t.Fatalf("SessionID=%q", res.Summary.SessionID)
	}
	if res.Summary.IsError {
		t.Fatal("IsError true")
	}
	if res.ExitCode() != 0 {
		t.Fatalf("ExitCode=%d", res.ExitCode())
	}
}

func TestRunEndToEndTrustDialog(t *testing.T) {
	bin := buildFakeClaude(t)
	t.Setenv("FAKE_CLAUDE_TRUST_PROMPT", "1")
	t.Setenv("FAKE_CLAUDE_REPLY", "trusted")

	res, err := Run(Options{
		Prompt:     "hi",
		ClaudePath: bin,
		TimeoutMs:  15000,
	})
	if err != nil {
		t.Fatalf("Run with trust prompt: %v", err)
	}
	if res.Summary.FinalText != "trusted" {
		t.Fatalf("FinalText=%q", res.Summary.FinalText)
	}
}

func TestRunEndToEndReplyContainsPrompt(t *testing.T) {
	// With no FAKE_CLAUDE_REPLY override, fake-claude echoes the prompt
	// back. This verifies the parent→PTY prompt write path end-to-end.
	bin := buildFakeClaude(t)
	res, err := Run(Options{
		Prompt:     "echo-this-back",
		ClaudePath: bin,
		TimeoutMs:  15000,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(res.Summary.FinalText, "echo-this-back") {
		t.Fatalf("reply missing prompt echo: %q", res.Summary.FinalText)
	}
}

func TestRunEndToEndSequentialRunsAreIsolated(t *testing.T) {
	bin := buildFakeClaude(t)
	tmp := t.TempDir()
	t.Cleanup(func() {
		_ = os.Unsetenv("FAKE_CLAUDE_REPLY")
		_ = os.Unsetenv("FAKE_CLAUDE_SESSION_ID")
		_ = os.Unsetenv("FAKE_CLAUDE_ARGV_PATH")
	})

	type runCase struct {
		name      string
		prompt    string
		reply     string
		sessionID string
		model     string
		argvPath  string
		cwd       string
	}
	cases := []runCase{
		{
			name:      "route-a",
			prompt:    "prompt-for-route-a",
			reply:     "reply-from-route-a",
			sessionID: "atlas-route-a-session",
			model:     "model-a",
			argvPath:  filepath.Join(tmp, "route-a-argv.json"),
			cwd:       filepath.Join(tmp, "route-a-cwd"),
		},
		{
			name:      "route-b",
			prompt:    "prompt-for-route-b",
			reply:     "reply-from-route-b",
			sessionID: "atlas-route-b-session",
			model:     "model-b",
			argvPath:  filepath.Join(tmp, "route-b-argv.json"),
			cwd:       filepath.Join(tmp, "route-b-cwd"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.cwd, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Setenv("FAKE_CLAUDE_REPLY", tc.reply); err != nil {
				t.Fatal(err)
			}
			if err := os.Setenv("FAKE_CLAUDE_SESSION_ID", tc.sessionID); err != nil {
				t.Fatal(err)
			}
			if err := os.Setenv("FAKE_CLAUDE_ARGV_PATH", tc.argvPath); err != nil {
				t.Fatal(err)
			}

			res, err := Run(Options{
				Prompt:       tc.prompt,
				ClaudePath:   bin,
				TimeoutMs:    15000,
				Model:        tc.model,
				HasModel:     true,
				SessionID:    tc.sessionID,
				HasSessionID: true,
				Cwd:          tc.cwd,
				HasCwd:       true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Summary.FinalText != tc.reply {
				t.Fatalf("FinalText=%q want %q", res.Summary.FinalText, tc.reply)
			}
			if res.Summary.SessionID != tc.sessionID {
				t.Fatalf("SessionID=%q want %q", res.Summary.SessionID, tc.sessionID)
			}

			data, err := os.ReadFile(tc.argvPath)
			if err != nil {
				t.Fatalf("read fake argv: %v", err)
			}
			var argv []string
			if err := json.Unmarshal(data, &argv); err != nil {
				t.Fatalf("decode fake argv: %v", err)
			}
			if !slices.Contains(argv, "--model") || !slices.Contains(argv, tc.model) {
				t.Fatalf("argv missing model %q: %v", tc.model, argv)
			}
			if !slices.Contains(argv, "--session-id") || !slices.Contains(argv, tc.sessionID) {
				t.Fatalf("argv missing session %q: %v", tc.sessionID, argv)
			}
		})
	}
}
