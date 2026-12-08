package acceptance

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

type runRow struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code"`
	Log      string `json:"log"`
}

func (l *Lab) Runs(args ...string) map[string]runRow {
	l.t.Helper()
	var rows []runRow
	must(l.t, json.Unmarshal([]byte(l.MustAis(nil, append([]string{"runs", "--json"}, args...)...).Stdout), &rows))
	out := map[string]runRow{}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

// A headless run needs no pane, prints to its log, and is listed, counted
// and readable like any other run, before and after prune.
func TestRunHeadless(t *testing.T) {
	l := NewLab(t)
	done := make(chan Result, 1)
	go func() {
		done <- l.AisIn(l.Home, []string{"TMUX=", "TMUX_PANE="}, "", "run", "fake", "--headless", "-d", "Nightly check", "--prompt", "look around")
	}()
	var sid string
	l.Eventually("the headless session is up", func() bool {
		for _, s := range l.State().Sessions {
			if s.Description == "Nightly check" && s.Status == "active" {
				sid = s.ID
			}
		}
		return sid != "" && fileExists(filepath.Join(l.Log, sid, "ready"))
	})
	s := l.Session(sid)
	if !s.Headless || s.Tmux.PaneID != "" || s.Log != filepath.Join(l.AisHome, "logs", sid+".log") {
		t.Errorf("headless session = %+v", s)
	}
	if f := l.Fake(sid); f.Prompt() != "look around" || indexOf(f.Argv, "-p") < 0 {
		t.Errorf("argv = %q", f.Argv)
	}
	// Reaping goes by the process: a live headless run stays active.
	l.MustAis(nil, "ls")
	if l.Session(sid).Status != "active" {
		t.Errorf("a live headless run was reaped")
	}
	if r := l.Ais(nil, "select", sid); r.Code == 0 {
		t.Errorf("select of a headless session succeeded")
	}
	if r := l.Runs("--active")[sid]; r.Kind != "headless" || r.Status != "active" {
		t.Errorf("runs --active: %+v", r)
	}

	l.WriteFile(filepath.Join(l.Log, sid, "exit"), "3")
	if r := <-done; r.Code != 3 {
		t.Errorf("ais run --headless exited %d, want the harness's 3\n%s", r.Code, r)
	}
	if out := l.MustAis(nil, "log", sid).Stdout; !strings.Contains(out, "fake: exiting 3") {
		t.Errorf("log = %q", out)
	}

	// An interactive one beside it, and a transcript for --full.
	pane := l.Start(l.Home, "run", "fake", "-d", "By hand")
	conv := deref(l.Session(pane.ID).Conversation)
	l.WriteFile(filepath.Join(l.Home, ".claude", "projects", "-lab", conv+".jsonl"),
		`{"type":"user","timestamp":"2026-11-21T10:00:00Z","message":{"role":"user","content":"hello there"}}`+"\n"+
			`{"type":"assistant","timestamp":"2026-11-21T10:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Looking."},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`+"\n"+
			`{"type":"summary","summary":"skipped"}`+"\n")
	l.Stop(pane, 0)
	if out := l.MustAis(nil, "log", pane.ID).Stdout; !strings.Contains(out, "── you") || !strings.Contains(out, "hello there") ||
		!strings.Contains(out, "Looking.") || !strings.Contains(out, `→ Bash {"command":"ls"}`) || strings.Contains(out, "skipped") {
		t.Errorf("transcript:\n%s", out)
	}

	check := func(when string) {
		runs := l.Runs()
		if r := runs[sid]; r.Kind != "headless" || r.ExitCode == nil || *r.ExitCode != 3 {
			t.Errorf("%s: headless run %+v", when, r)
		}
		if r := runs[pane.ID]; r.Kind != "interactive" || r.ExitCode == nil || *r.ExitCode != 0 {
			t.Errorf("%s: interactive run %+v", when, r)
		}
		var st struct {
			Kinds map[string]map[string]struct {
				Started, Failed int
			} `json:"kinds"`
		}
		must(t, json.Unmarshal([]byte(l.MustAis(nil, "stats", "--json").Stdout), &st))
		if c := st.Kinds["total"]["24h"]; c.Started != 2 || c.Failed != 1 {
			t.Errorf("%s: stats total 24h = %+v", when, c)
		}
		if c := st.Kinds["headless"]["1h"]; c.Started != 1 {
			t.Errorf("%s: stats headless 1h = %+v", when, c)
		}
	}
	check("before prune")
	l.MustAis(nil, "prune", "--all")
	if n := len(l.State().Sessions); n != 0 {
		t.Errorf("%d sessions left after prune --all", n)
	}
	check("after prune")
	if out := l.MustAis(nil, "log", sid).Stdout; !strings.Contains(out, "fake: exiting 3") {
		t.Errorf("log after prune = %q", out)
	}
	if r := l.Ais(nil, "runs", "--since", "nonsense"); r.Code == 0 {
		t.Errorf("runs --since nonsense succeeded")
	}
	if out := l.MustAis(nil, "runs", "--kind", "headless").Stdout; !strings.Contains(out, sid) || strings.Contains(out, pane.ID) {
		t.Errorf("runs --kind headless:\n%s", out)
	}
}

// ais run --resume: a new headless run of an ended session's conversation,
// in that session's directory, with the profile's resume flags; a headless
// run prints its id and nothing else.
func TestRunResumeHeadless(t *testing.T) {
	l := NewLab(t)
	repo := l.Repo("turns")
	first := l.Start(repo, "run", "fake", "-w", "-d", "Turns", "--", "--model", "opus")
	src := l.Session(first.ID)
	conv := deref(src.Conversation)
	if r := l.AisIn(l.Home, nil, "", "run", "--resume", first.ID, "--headless", "--prompt", "go on"); r.Code == 0 {
		t.Errorf("resume of a running session succeeded")
	}
	l.Stop(first, 0)

	done := make(chan Result, 1)
	go func() {
		done <- l.AisIn(l.Home, nil, "", "run", "--resume", first.ID, "--headless", "--prompt", "go on")
	}()
	var sid string
	l.Eventually("the resumed run is up", func() bool {
		for _, s := range l.State().Sessions {
			if s.ID != first.ID && s.Description == "Turns" && s.Status == "active" {
				sid = s.ID
			}
		}
		return sid != "" && fileExists(filepath.Join(l.Log, sid, "ready"))
	})
	got := l.Session(sid)
	if !got.Headless || got.Cwd != src.Cwd || got.Name != src.Name || deref(got.Conversation) != conv || deref(got.RestartOf) != first.ID {
		t.Errorf("resumed = %+v", got)
	}
	f := l.Fake(sid)
	if argv := strings.Join(f.Argv, " "); !strings.HasPrefix(argv, "--from-config --resume "+conv+" --model opus -p") || f.Prompt() != "go on" {
		t.Errorf("argv = %q", argv)
	}
	l.WriteFile(filepath.Join(l.Log, sid, "exit"), "0")
	r := <-done
	if r.Code != 0 || strings.TrimSpace(r.Stdout) != sid {
		t.Errorf("stdout = %q (code %d), want just %s\n%s", r.Stdout, r.Code, sid, r)
	}

	if r := l.AisIn(l.Home, nil, "", "run", "--resume", first.ID, "--cwd", "/tmp", "--headless", "--prompt", "x"); r.Code == 0 {
		t.Errorf("--resume with --cwd succeeded")
	}
}

// A take-over: the conversation of an ended session, resumed interactively in
// a new window of a named tmux session (what rudimentary's take over runs).
func TestRunResumeInTmuxSession(t *testing.T) {
	l := NewLab(t)
	repo := l.Repo("takeover")
	first := l.Start(repo, "run", "fake", "-w", "-d", "Take me")
	src := l.Session(first.ID)
	l.Stop(first, 0)

	_, exitFile := l.Window(l.Home, l.AisCommand("run", "--resume", first.ID, "--tmux-session", "other", "-d", "take over"))
	l.Eventually("the launching ais returns", func() bool { return fileExists(exitFile) })
	if code := strings.TrimSpace(l.ReadFile(exitFile)); code != "0" {
		t.Fatalf("launching ais exited %s", code)
	}
	var sid string
	l.Eventually("the resumed run is up", func() bool {
		for _, s := range l.State().Sessions {
			if s.ID != first.ID && s.Tmux.SessionName == "other" && s.Status == "active" {
				sid = s.ID
			}
		}
		return sid != "" && fileExists(filepath.Join(l.Log, sid, "ready"))
	})
	got := l.Session(sid)
	if got.Headless || got.Cwd != src.Cwd || deref(got.Conversation) != deref(src.Conversation) || deref(got.RestartOf) != first.ID || got.Description != "take over" {
		t.Errorf("resumed = %+v", got)
	}
}

// ais log reads a pi run's conversation from pi's own session files.
func TestLogPiTranscript(t *testing.T) {
	l := NewLab(t)
	// A pi conversation: ~/.pi/agent/sessions/<dir>/<time>_<conversation>.jsonl, in pi's own shape.
	piPane := l.Start(l.Home, "run", "fake", "-d", "By hand, pi")
	piConv := deref(l.Session(piPane.ID).Conversation)
	l.WriteFile(filepath.Join(l.Home, ".pi", "agent", "sessions", "--lab--", "2026-11-21T10-00-00-000Z_"+piConv+".jsonl"),
		`{"type":"session","version":3,"id":"x","cwd":"/lab"}`+"\n"+
			`{"type":"model_change","modelId":"skipped-model"}`+"\n"+
			`{"type":"message","timestamp":"2026-11-21T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"merge it"}]}}`+"\n"+
			`{"type":"message","timestamp":"2026-11-21T10:00:01Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"skipped thought"},{"type":"toolCall","name":"bash","arguments":{"command":"git merge"}}]}}`+"\n"+
			`{"type":"message","timestamp":"2026-11-21T10:00:02Z","message":{"role":"toolResult","isError":true,"content":[{"type":"text","text":"CONFLICT in a.ts"}]}}`+"\n"+
			`{"type":"message","timestamp":"2026-11-21T10:00:03Z","message":{"role":"assistant","content":[{"type":"text","text":"Resolved."}]}}`+"\n")
	l.Stop(piPane, 0)
	if out := l.MustAis(nil, "log", piPane.ID).Stdout; !strings.Contains(out, "── you") || !strings.Contains(out, "merge it") ||
		!strings.Contains(out, `→ bash {"command":"git merge"}`) || !strings.Contains(out, "✗ CONFLICT in a.ts") || !strings.Contains(out, "Resolved.") ||
		strings.Contains(out, "skipped") {
		t.Errorf("pi transcript:\n%s", out)
	}
}
