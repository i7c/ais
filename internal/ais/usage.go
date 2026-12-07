package ais

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/i7c/ais/internal/api"
)

// The harnesses' transcripts are their own formats and change with their
// releases: a reader that finds nothing it understands reports nothing,
// never an error.

// usageReaders read one conversation's transcript and add up the assistant
// messages stamped between from and to.
var usageReaders = map[string]func(conversation string, from, to time.Time) *api.Usage{
	"claude": claudeUsage,
	"pi":     piUsage,
}

// usageKind is [profile.<name>] usage, else the built-in reader of a
// harness ais knows (by profile name or command), else "" (none).
func usageKind(v any, harness string, command []string) string {
	if s, ok := v.(string); ok {
		if s != "" && s != "none" {
			if _, known := usageReaders[s]; !known {
				die(`config: usage for %s must be "claude", "pi" or "none"`, harness)
			}
			return s
		}
		return ""
	}
	if v != nil {
		die(`config: usage for %s must be "claude", "pi" or "none"`, harness)
	}
	for _, name := range []string{harness, filepath.Base(command[0])} {
		if _, known := usageReaders[filepath.Base(name)]; known {
			return filepath.Base(name)
		}
	}
	return ""
}

// sessionUsage reads what a finished session used, or nil.
func sessionUsage(r *Record, kind string) *api.Usage {
	read := usageReaders[kind]
	conv := r.conversation()
	if read == nil || conv == "" {
		return nil
	}
	from, err := time.Parse(time.RFC3339, r.StartedAt)
	if err != nil {
		return nil
	}
	to := time.Now()
	if r.EndedAt != nil {
		if t, err := time.Parse(time.RFC3339, *r.EndedAt); err == nil {
			to = t
		}
	}
	// Stamps are to the millisecond, ais's to the second: a little slack either side.
	return read(conv, from.Add(-2*time.Second), to.Add(2*time.Second))
}

// eachLine calls fn with every JSON line of the files matching pattern.
func eachLine(pattern string, fn func([]byte)) bool {
	files, _ := filepath.Glob(pattern)
	for _, f := range files {
		h, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(h)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			fn(sc.Bytes())
		}
		h.Close()
	}
	return len(files) > 0
}

func within(stamp string, from, to time.Time) bool {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil && !t.Before(from) && !t.After(to)
}

// claudeUsage: ~/.claude/projects/<dir>/<conversation>.jsonl. Claude Code
// writes a line per content block, each with the message's usage: count each
// message id once, its last line.
func claudeUsage(conv string, from, to time.Time) *api.Usage {
	type usage struct {
		Input      int64 `json:"input_tokens"`
		Output     int64 `json:"output_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
	}
	var line struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Message   struct {
			ID    string `json:"id"`
			Usage *usage `json:"usage"`
		} `json:"message"`
	}
	byID := map[string]usage{}
	var order []string
	found := eachLine(filepath.Join(claudeDir(), "projects", "*", conv+".jsonl"), func(b []byte) {
		line.Type, line.Timestamp, line.Message.ID, line.Message.Usage = "", "", "", nil
		if json.Unmarshal(b, &line) != nil || line.Type != "assistant" || line.Message.Usage == nil || !within(line.Timestamp, from, to) {
			return
		}
		if _, seen := byID[line.Message.ID]; !seen {
			order = append(order, line.Message.ID)
		}
		byID[line.Message.ID] = *line.Message.Usage
	})
	if !found || len(order) == 0 {
		return nil
	}
	u := &api.Usage{Messages: len(order)}
	for _, id := range order {
		m := byID[id]
		u.Input += m.Input
		u.Output += m.Output
		u.CacheRead += m.CacheRead
		u.CacheWrite += m.CacheWrite
		u.Context = m.Input + m.CacheRead + m.CacheWrite
	}
	return u
}

// piUsage: ~/.pi/agent/sessions/<dir>/<time>_<conversation>.jsonl, one line
// per message, with its cost.
func piUsage(conv string, from, to time.Time) *api.Usage {
	var line struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Message   struct {
			Role  string `json:"role"`
			Usage *struct {
				Input      int64 `json:"input"`
				Output     int64 `json:"output"`
				CacheRead  int64 `json:"cacheRead"`
				CacheWrite int64 `json:"cacheWrite"`
				Cost       *struct {
					Total float64 `json:"total"`
				} `json:"cost"`
			} `json:"usage"`
		} `json:"message"`
	}
	u := &api.Usage{}
	var cost float64
	costed := false
	found := eachLine(filepath.Join(piDir(), "sessions", "*", "*_"+conv+".jsonl"), func(b []byte) {
		line.Type, line.Timestamp, line.Message.Role, line.Message.Usage = "", "", "", nil
		if json.Unmarshal(b, &line) != nil || line.Type != "message" || line.Message.Role != "assistant" || line.Message.Usage == nil || !within(line.Timestamp, from, to) {
			return
		}
		m := line.Message.Usage
		u.Messages++
		u.Input += m.Input
		u.Output += m.Output
		u.CacheRead += m.CacheRead
		u.CacheWrite += m.CacheWrite
		u.Context = m.Input + m.CacheRead + m.CacheWrite
		if m.Cost != nil {
			cost += m.Cost.Total
			costed = true
		}
	})
	if !found || u.Messages == 0 {
		return nil
	}
	if costed {
		u.CostUSD = &cost
	}
	return u
}

// recordUsage reads what a session that just ended used (its harness has
// exited; the record is not marked dead yet) and keeps it on its record. The
// transcript is read outside the lock on sessions.json.
func recordUsage(id, kind string) {
	if kind == "" {
		return
	}
	var snap Record
	if !update(id, func(r *Record) { snap = *r }) {
		return
	}
	if u := sessionUsage(&snap, kind); u != nil {
		update(id, func(r *Record) { r.Usage = u })
	}
}
