package acceptance

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// modelConfig gives the fake profile a model flag and a check that reads the
// models it may use from a file, and adds "branch", a profile whose fork
// names the new conversation itself ({new}).
func modelConfig(l *Lab) (available string) {
	available = filepath.Join(l.Dir, "models")
	fake := filepath.Join(l.Bin, "fake")
	l.WriteConfig(fmt.Sprintf(`[profile.fake.model]
flag = ["--model", "{model}"]
check = ["sh", "-c", "echo {model} >> %[1]s.checked; grep -qxF \"$AIS_MODEL\" %[1]s"]

[profile.branch]
command = [%[2]q]
batch = ["-p", "--", "{prompt}"]

[profile.branch.session]
new = ["--session-id", "{id}"]
resume = ["--resume", "{id}"]
fork = ["--resume", "{id}", "--fork-session", "--session-id", "{new}"]
`, available, fake))
	l.WriteFile(available, "sonnet\nterra\n")
	return available
}

// sessionModel reads model and model_requested from ais state, which the
// lab's Session type predates.
func sessionModel(l *Lab, id string) (model, requested string) {
	r := l.MustAis(nil, "state")
	var st struct {
		Sessions []struct {
			ID             string `json:"id"`
			Model          string `json:"model"`
			ModelRequested string `json:"model_requested"`
		} `json:"sessions"`
	}
	must(l.t, json.Unmarshal([]byte(r.Stdout), &st))
	for _, s := range st.Sessions {
		if s.ID == id {
			return s.Model, s.ModelRequested
		}
	}
	l.t.Fatalf("no session %s in ais state", id)
	return "", ""
}

// headless starts "ais run ... --headless" in the background and returns
// the session id it prints and a channel with its result.
func headless(l *Lab, args ...string) (string, chan Result) {
	done := make(chan Result, 1)
	before := map[string]bool{}
	for _, s := range l.State().Sessions {
		before[s.ID] = true
	}
	go func() { done <- l.AisIn(l.Home, nil, "", args...) }()
	var sid string
	l.Eventually("the headless run is up", func() bool {
		for _, s := range l.State().Sessions {
			if !before[s.ID] && s.Status == "active" {
				sid = s.ID
			}
		}
		return sid != "" && fileExists(filepath.Join(l.Log, sid, "ready"))
	})
	return sid, done
}

// --model passes the profile's model flag and records the model; a model
// that is not available falls back along --model-fallback, "default" meaning
// no flag at all; with no fallback left, ais exits 4 and starts nothing.
func TestRunModel(t *testing.T) {
	l := NewLab(t)
	available := modelConfig(l)

	s := l.Start(l.Home, "run", "fake", "--model", "sonnet", "--", "--extra")
	if argv := strings.Join(l.Fake(s.ID).Argv, " "); !strings.Contains(argv, "--model sonnet --extra") {
		t.Errorf("argv = %q, want the model flag before the typed args", argv)
	}
	if m, req := sessionModel(l, s.ID); m != "sonnet" || req != "sonnet" {
		t.Errorf("model = %q requested %q", m, req)
	}
	l.Stop(s, 0)

	fb := l.Start(l.Home, "run", "fake", "--model", "fable", "--model-fallback", "opus,terra")
	if argv := strings.Join(l.Fake(fb.ID).Argv, " "); !strings.Contains(argv, "--model terra") {
		t.Errorf("fallback argv = %q", argv)
	}
	if m, req := sessionModel(l, fb.ID); m != "terra" || req != "fable" {
		t.Errorf("fallback model = %q requested %q", m, req)
	}
	l.Stop(fb, 0)

	def := l.Start(l.Home, "run", "fake", "--model", "fable", "--model-fallback", "default")
	if argv := strings.Join(l.Fake(def.ID).Argv, " "); strings.Contains(argv, "--model") {
		t.Errorf("default fallback argv = %q, want no model flag", argv)
	}
	if m, req := sessionModel(l, def.ID); m != "" || req != "fable" {
		t.Errorf("default fallback model = %q requested %q", m, req)
	}
	l.Stop(def, 0)

	n := len(l.State().Sessions)
	r := l.AisIn(l.Home, nil, "", "run", "fake", "--headless", "--model", "fable", "--prompt", "x")
	if r.Code != 4 || !strings.Contains(r.Stderr, "model unavailable") {
		t.Errorf("strict unavailable model: code %d\n%s", r.Code, r)
	}
	if got := len(l.State().Sessions); got != n {
		t.Errorf("a refused model recorded a session")
	}

	// A model found available is not checked again while the cache holds.
	before := strings.Count(l.ReadFile(available+".checked"), "sonnet")
	s2 := l.Start(l.Home, "run", "fake", "--model", "sonnet")
	l.Stop(s2, 0)
	if after := strings.Count(l.ReadFile(available+".checked"), "sonnet"); after != before {
		t.Errorf("sonnet checked again within the cache (%d → %d)", before, after)
	}

	if r := l.AisIn(l.Home, nil, "", "run", "fake", "--model-fallback", "opus", "--headless", "--prompt", "x"); r.Code == 0 {
		t.Errorf("--model-fallback without --model succeeded")
	}
	if r := l.AisIn(l.Home, nil, "", "run", "plain", "--model", "sonnet", "--headless", "--prompt", "x"); r.Code == 0 {
		t.Errorf("a model for a profile with no model flag succeeded")
	}
}

// A resume keeps the model of the conversation it continues, unless it is
// given another one.
func TestResumeKeepsModel(t *testing.T) {
	l := NewLab(t)
	modelConfig(l)
	first := l.Start(l.Home, "run", "fake", "--model", "sonnet")
	l.Stop(first, 0)

	sid, done := headless(l, "run", "--resume", first.ID, "--headless", "--prompt", "go on")
	if argv := strings.Join(l.Fake(sid).Argv, " "); !strings.Contains(argv, "--model sonnet") {
		t.Errorf("resume argv = %q, want the source's model", argv)
	}
	l.WriteFile(filepath.Join(l.Log, sid, "exit"), "0")
	<-done

	sid2, done2 := headless(l, "run", "--resume", sid, "--headless", "--model", "terra", "--prompt", "again")
	if argv := strings.Join(l.Fake(sid2).Argv, " "); !strings.Contains(argv, "--model terra") || strings.Contains(argv, "sonnet") {
		t.Errorf("resume with --model argv = %q", argv)
	}
	if m, _ := sessionModel(l, sid2); m != "terra" {
		t.Errorf("resumed model = %q", m)
	}
	l.WriteFile(filepath.Join(l.Log, sid2, "exit"), "0")
	<-done2
}

// A fork runs headless with a prompt; with {new} in session.fork ais names
// the fork's conversation, so the fork can be resumed in turn.
func TestForkHeadlessWithPrompt(t *testing.T) {
	l := NewLab(t)
	modelConfig(l)
	src := l.Start(l.Home, "run", "branch")
	conv := deref(l.Session(src.ID).Conversation)
	l.Stop(src, 0)

	sid, done := headless(l, "run", "--fork", src.ID, "--headless", "--prompt", "look back")
	got := l.Session(sid)
	newConv := deref(got.Conversation)
	if deref(got.ForkOf) != src.ID || !got.Headless || newConv == "" || newConv == conv {
		t.Errorf("fork = %+v", got)
	}
	f := l.Fake(sid)
	want := "--resume " + conv + " --fork-session --session-id " + newConv + " -p"
	if argv := strings.Join(f.Argv, " "); !strings.HasPrefix(argv, want) || f.Prompt() != "look back" {
		t.Errorf("fork argv = %q, want prefix %q", argv, want)
	}
	l.WriteFile(filepath.Join(l.Log, sid, "exit"), "0")
	if r := <-done; r.Code != 0 || strings.TrimSpace(r.Stdout) != sid {
		t.Errorf("stdout = %q (code %d)", r.Stdout, r.Code)
	}

	again, done2 := headless(l, "run", "--resume", sid, "--headless", "--prompt", "more")
	if argv := strings.Join(l.Fake(again).Argv, " "); !strings.HasPrefix(argv, "--resume "+newConv) {
		t.Errorf("resume of the fork argv = %q", argv)
	}
	l.WriteFile(filepath.Join(l.Log, again, "exit"), "0")
	<-done2
}

// With --tmux-session the model is checked before the window opens, so a
// missing one fails the launcher, not just the window.
func TestTmuxSessionChecksModel(t *testing.T) {
	l := NewLab(t)
	modelConfig(l)
	r := l.AisIn(l.Home, nil, "", "run", "fake", "--tmux-session", "elsewhere", "--model", "fable")
	if r.Code != 4 {
		t.Errorf("launcher with a missing model exited %d\n%s", r.Code, r)
	}
}

// When a session ends, ais reads what it used from the harness's transcript
// (here Claude Code's format, under the lab's HOME) and reports it, already
// when the session first shows as dead.
func TestUsageFromTranscript(t *testing.T) {
	l := NewLab(t)
	fake := filepath.Join(l.Bin, "fake")
	l.WriteConfig(fmt.Sprintf(`[profile.branch]
command = [%q]
batch = ["-p", "--", "{prompt}"]
usage = "claude"

[profile.branch.session]
new = ["--session-id", "{id}"]
resume = ["--resume", "{id}"]
`, fake))
	sid, done := headless(l, "run", "branch", "--headless", "--prompt", "go")
	conv := deref(l.Session(sid).Conversation)
	if conv == "" {
		t.Fatal("no conversation id")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	u := `"usage":{"input_tokens":5,"output_tokens":40,"cache_read_input_tokens":1000,"cache_creation_input_tokens":200}`
	l.WriteFile(filepath.Join(l.Home, ".claude", "projects", "-lab", conv+".jsonl"),
		`{"type":"assistant","timestamp":"`+now+`","message":{"id":"m1",`+u+`}}`+"\n"+
			`{"type":"assistant","timestamp":"`+now+`","message":{"id":"m1",`+u+`}}`+"\n")
	l.WriteFile(filepath.Join(l.Log, sid, "exit"), "0")
	<-done

	r := l.MustAis(nil, "state")
	var st struct {
		Sessions []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Usage  *struct {
				Input, Output, CacheRead, CacheWrite, Context int64
				Messages                                      int
				CostUSD                                       *float64 `json:"cost_usd"`
			} `json:"usage"`
		} `json:"sessions"`
	}
	must(t, json.Unmarshal([]byte(r.Stdout), &st))
	for _, s := range st.Sessions {
		if s.ID != sid {
			continue
		}
		if s.Status != "dead" || s.Usage == nil {
			t.Fatalf("session %s: status %s, usage %v", sid, s.Status, s.Usage)
		}
		if s.Usage.Messages != 1 || s.Usage.Input != 5 || s.Usage.Output != 40 || s.Usage.Context != 1205 || s.Usage.CostUSD != nil {
			t.Errorf("usage = %+v", *s.Usage)
		}
		return
	}
	t.Fatalf("no session %s", sid)
}
