package ais

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	t0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	t1 = time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
)

// Claude Code repeats a message's usage on each of its content blocks: each
// message counts once. Messages outside the session's time (an earlier turn
// of the same conversation) do not count.
func TestClaudeUsage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	u1 := `"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":20}`
	u2 := `"usage":{"input_tokens":3,"output_tokens":7,"cache_read_input_tokens":130,"cache_creation_input_tokens":4}`
	writeLines(t, filepath.Join(dir, "projects", "-home-x", "conv-1.jsonl"),
		`{"type":"assistant","timestamp":"2026-12-07T11:00:00.000Z","message":{"id":"m0",`+u1+`}}`,
		`{"type":"user","timestamp":"2026-12-07T12:00:01.000Z","message":{"role":"user"}}`,
		`{"type":"assistant","timestamp":"2026-12-07T12:00:02.000Z","message":{"id":"m1",`+u1+`}}`,
		`{"type":"assistant","timestamp":"2026-12-07T12:00:02.500Z","message":{"id":"m1",`+u1+`}}`,
		`not json`,
		`{"type":"assistant","timestamp":"2026-12-07T12:30:00.000Z","message":{"id":"m2",`+u2+`}}`,
	)
	u := claudeUsage("conv-1", t0, t1)
	if u == nil {
		t.Fatal("no usage")
	}
	if u.Messages != 2 || u.Input != 13 || u.Output != 12 || u.CacheRead != 230 || u.CacheWrite != 24 || u.Context != 137 || u.CostUSD != nil {
		t.Errorf("usage = %+v", *u)
	}
	if claudeUsage("conv-missing", t0, t1) != nil {
		t.Error("a missing transcript gave usage")
	}
}

// pi records a cost on each message.
func TestPiUsage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	msg := func(at string, in, out, read int, cost float64) string {
		return `{"type":"message","timestamp":"` + at + `","message":{"role":"assistant","usage":{"input":` + itoa(in) + `,"output":` + itoa(out) + `,"cacheRead":` + itoa(read) + `,"cacheWrite":0,"cost":{"total":` + ftoa(cost) + `}}}}`
	}
	writeLines(t, filepath.Join(dir, "sessions", "--home-x--", "2026-12-07T12-00-00-000Z_conv-2.jsonl"),
		`{"type":"session","id":"conv-2"}`,
		`{"type":"message","timestamp":"2026-12-07T12:00:01.000Z","message":{"role":"user"}}`,
		msg("2026-12-07T12:00:02.000Z", 100, 10, 0, 0.5),
		msg("2026-12-07T12:01:00.000Z", 20, 30, 110, 0.25),
		msg("2026-12-07T14:00:00.000Z", 999, 999, 999, 9),
	)
	u := piUsage("conv-2", t0, t1)
	if u == nil {
		t.Fatal("no usage")
	}
	if u.Messages != 2 || u.Input != 120 || u.Output != 40 || u.CacheRead != 110 || u.Context != 130 || u.CostUSD == nil || *u.CostUSD != 0.75 {
		t.Errorf("usage = %+v", *u)
	}
}

func itoa(n int) string     { return strconv.Itoa(n) }
func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
