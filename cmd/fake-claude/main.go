// Command fake-claude is a hermetic stand-in for the real `claude` binary,
// used to drive claude-p's orchestration paths in e2e tests without needing
// a live Claude Code login or `claude` on $PATH.
//
// It speaks the parts of the protocol claude-p actually depends on:
//
//   - Parses --settings <json> to find the SessionStart and Stop hook
//     commands.
//   - Optionally prints a synthetic trust-dialog line first (controlled by
//     the FAKE_CLAUDE_TRUST_PROMPT env var) and waits for the parent's
//     dismissal \r.
//   - Fires SessionStart, then reads the prompt from stdin (terminated by
//     the parent's submit \r).
//   - Writes a minimal valid transcript JSONL file to disk.
//   - Fires Stop with `transcript_path` (and `last_assistant_message`) in
//     the payload, then exits.
//
// The reply text can be overridden via FAKE_CLAUDE_REPLY. The session id
// can be overridden via FAKE_CLAUDE_SESSION_ID.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type hookCommand struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type hookMatcher struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type settings struct {
	Hooks map[string][]hookMatcher `json:"hooks"`
}

func main() {
	if path := os.Getenv("FAKE_CLAUDE_ARGV_PATH"); path != "" {
		if err := writeArgv(path, os.Args[1:]); err != nil {
			die("write argv: %v", err)
		}
	}

	settingsJSON := findSettings(os.Args[1:])
	if settingsJSON == "" {
		die("missing --settings")
	}

	sessionStartCmd, stopCmd, err := parseHookCommands(settingsJSON)
	if err != nil {
		die("parse settings: %v", err)
	}

	if os.Getenv("FAKE_CLAUDE_TRUST_PROMPT") == "1" {
		// Print a line containing both "trust" and "folder" so the parent's
		// stripCSI + Contains check fires. Wait for the parent's \r.
		fmt.Fprintln(os.Stdout, "Is this a project you trust? Yes, I trust this folder")
		_, _ = bufio.NewReader(os.Stdin).ReadByte()
	}

	sessionID := envOr("FAKE_CLAUDE_SESSION_ID", "fake-session")

	if err := fireHook(sessionStartCmd, fmt.Sprintf(`{"session_id":%q,"source":"startup"}`, sessionID)); err != nil {
		die("fire SessionStart: %v", err)
	}

	prompt := readUntilSubmit(os.Stdin)

	reply := envOr("FAKE_CLAUDE_REPLY", "fake reply for: "+prompt)
	transcriptPath, err := writeTranscript(sessionID, reply)
	if err != nil {
		die("write transcript: %v", err)
	}
	if os.Getenv("FAKE_CLAUDE_MISSING_TRANSCRIPT") == "1" {
		transcriptPath = filepath.Join(os.TempDir(), "fake-claude-missing-transcript.jsonl")
		_ = os.Remove(transcriptPath)
	}

	stopPayload, err := json.Marshal(map[string]any{
		"session_id":             sessionID,
		"transcript_path":        transcriptPath,
		"last_assistant_message": reply,
	})
	if err != nil {
		die("marshal stop payload: %v", err)
	}
	if err := fireHook(stopCmd, string(stopPayload)); err != nil {
		die("fire Stop: %v", err)
	}
}

func writeArgv(path string, argv []string) error {
	data, err := json.MarshalIndent(argv, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func findSettings(argv []string) string {
	for i, a := range argv {
		if a == "--settings" && i+1 < len(argv) {
			return argv[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--settings="); ok {
			return v
		}
	}
	return ""
}

func parseHookCommands(jsonStr string) (sessionStart, stop hookCommand, err error) {
	var s settings
	if err := json.Unmarshal([]byte(jsonStr), &s); err != nil {
		return hookCommand{}, hookCommand{}, err
	}
	pick := func(event string) hookCommand {
		matchers := s.Hooks[event]
		if len(matchers) == 0 || len(matchers[0].Hooks) == 0 {
			return hookCommand{}
		}
		return matchers[0].Hooks[0]
	}
	sessionStart, stop = pick("SessionStart"), pick("Stop")
	if sessionStart.Command == "" || stop.Command == "" {
		return hookCommand{}, hookCommand{}, fmt.Errorf("missing SessionStart or Stop hook")
	}
	return sessionStart, stop, nil
}

// readUntilSubmit reads from r until the parent's terminating submit byte
// arrives. The PTY is typically in cooked mode (ICRNL), which translates
// the parent's \r to \n on input — we accept either as the terminator.
func readUntilSubmit(r *os.File) string {
	br := bufio.NewReader(r)
	var b strings.Builder
	for {
		c, err := br.ReadByte()
		if err != nil {
			break
		}
		if c == '\r' || c == '\n' {
			break
		}
		b.WriteByte(c)
	}
	return b.String()
}

func writeTranscript(sessionID, reply string) (string, error) {
	dir, err := os.MkdirTemp("", "fake-claude-transcript-*")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "session.jsonl")
	usage := map[string]any{
		"input_tokens":                envUint64("FAKE_CLAUDE_INPUT_TOKENS", 1),
		"output_tokens":               envUint64("FAKE_CLAUDE_OUTPUT_TOKENS", 1),
		"cache_read_input_tokens":     envUint64("FAKE_CLAUDE_CACHE_READ_INPUT_TOKENS", 0),
		"cache_creation_input_tokens": envUint64("FAKE_CLAUDE_CACHE_CREATION_INPUT_TOKENS", 0),
	}
	isError := os.Getenv("FAKE_CLAUDE_IS_ERROR") == "1"
	subtype := "success"
	if isError {
		subtype = "error"
	}
	lines := []map[string]any{
		{"type": "system", "subtype": "init", "session_id": sessionID},
		{
			"type":       "assistant",
			"session_id": sessionID,
			"message": map[string]any{
				"content": []map[string]any{{"type": "text", "text": reply}},
				"usage":   usage,
			},
		},
		{
			"type":            "result",
			"subtype":         subtype,
			"session_id":      sessionID,
			"result":          reply,
			"is_error":        isError,
			"num_turns":       1,
			"total_cost_usd":  envFloat64("FAKE_CLAUDE_TOTAL_COST_USD", 0),
			"duration_api_ms": envUint64("FAKE_CLAUDE_DURATION_API_MS", 0),
			"usage":           usage,
		},
	}
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, ln := range lines {
		if err := enc.Encode(ln); err != nil {
			return "", err
		}
	}
	return path, nil
}

func fireHook(h hookCommand, payload string) error {
	// Real Claude Code routes shell-form hooks through Git Bash on Windows.
	// Mirror that here: on Windows, run .sh scripts through `sh` so this
	// hermetic stand-in stays consistent with the production hook policy.
	name, args := h.Command, h.Args
	if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(name), ".sh") {
		args = append([]string{name}, args...)
		name = "sh"
	}
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(payload)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envUint64(key string, fallback uint64) uint64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func envFloat64(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "fake-claude: "+format+"\n", args...)
	os.Exit(1)
}
