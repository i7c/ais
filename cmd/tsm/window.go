package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// windowPicker is the "w" screen: a plain shell in a new window of some
// session, or in a session of its own, without the questions "n" asks.
type windowPicker struct {
	snap     *Snapshot
	host     *Host // where it is made; nil for this host
	sessions []*Session
	shown    []*Session
	query    textinput.Model
	pick     int // into shown, and len(shown) for a new session
	dir      string
	anchor   *Pane // the selection, which a window in its session goes after
	err      string
}

func newWindowPicker(snap *Snapshot, anchor *Pane, dir string) *windowPicker {
	p := &windowPicker{snap: snap, anchor: anchor, dir: dir}
	if anchor != nil {
		p.sessions = append(p.sessions, anchor.Window.Session)
	}
	for _, s := range snap.Sessions {
		if anchor == nil || s != anchor.Window.Session {
			p.sessions = append(p.sessions, s)
		}
	}
	p.query = textinput.New()
	p.query.Prompt = "/ "
	p.query.Placeholder = "a session, or the name of a new one"
	p.query.Focus()
	p.refilter()
	return p
}

func (p *windowPicker) refilter() {
	terms := strings.Fields(strings.ToLower(p.query.Value()))
	p.shown = nil
	for _, s := range p.sessions {
		if matches(terms, strings.ToLower(s.Name)) {
			p.shown = append(p.shown, s)
		}
	}
	p.pick = 0
}

// newName is what a new session would be called.
func (p *windowPicker) newName() string {
	return uniqueSession(p.snap, sessionBase(shellProfile, p.query.Value(), p.dir, nil))
}

func (p *windowPicker) Spec() CreateSpec {
	spec := CreateSpec{Profile: shellProfile, Dir: p.dir, Place: NewSession}
	if p.pick >= len(p.shown) {
		spec.About = strings.TrimSpace(p.query.Value())
		return spec
	}
	s := p.shown[p.pick]
	spec.Place = NewWindow
	if p.anchor != nil && p.anchor.Window.Session == s {
		spec.Anchor = p.anchor
	} else if w := s.ActiveWindow(); w != nil {
		spec.Anchor = w.ActivePane()
	}
	return spec
}

func (p *windowPicker) update(msg tea.KeyMsg) (cmd tea.Cmd, launch, cancel bool) {
	p.err = ""
	switch msg.String() {
	case "esc":
		return nil, false, true
	case "enter":
		return nil, true, false
	case "up", "ctrl+p", "ctrl+k", "shift+tab":
		p.pick = max(0, p.pick-1)
		return nil, false, false
	case "down", "ctrl+n", "ctrl+j", "tab":
		p.pick = min(len(p.shown), p.pick+1)
		return nil, false, false
	}
	before := p.query.Value()
	p.query, cmd = p.query.Update(msg)
	if p.query.Value() != before {
		p.refilter()
	}
	return cmd, false, false
}

func (p *windowPicker) view(w, h int) []string {
	head := []string{
		lipgloss.NewStyle().Bold(true).Foreground(cAccent).Render("NEW WINDOW") +
			fg(cRule).Render(" "+strings.Repeat("─", max(0, w-11))),
		"",
		fg(cDim).Render(fmt.Sprintf("%-10s", "in")) + fg(cMuted).Render(shortDir(p.dir, max(10, w-10))),
		fg(cDim).Render(fmt.Sprintf("%-10s", "session")) + p.query.View(),
	}
	var entries []string
	line := func(i int, text, why string) {
		mark, st := "  ", fg(cMuted)
		if i == p.pick {
			mark, st = fg(cAccent).Render("▸ "), lipgloss.NewStyle().Foreground(cText).Bold(true)
		}
		entries = append(entries, strings.Repeat(" ", 10)+mark+st.Render(text)+"  "+fg(cDim).Render(why))
	}
	for i, s := range p.shown {
		why := fmt.Sprintf("%d windows", len(s.Windows))
		if len(s.Windows) == 1 {
			why = "1 window"
		}
		if p.anchor != nil && p.anchor.Window.Session == s {
			why += " · after " + p.anchor.Window.Name
		}
		line(i, s.Name, why)
	}
	line(len(p.shown), p.newName(), "new session")

	tail := []string{""}
	if p.err != "" {
		tail = append(tail, fg(cWant).Render(p.err))
	}
	room := max(1, h-len(head)-len(tail))
	start := 0
	if p.pick >= room {
		start = p.pick - room + 1
	}
	end := min(len(entries), start+room)
	return append(append(head, entries[start:end]...), tail...)
}

// pickerDir is where a "w" shell starts: the selection's directory, else
// the one an ended session ran in, else yours, else home.
func pickerDir(r Row, ok bool, here *Pane) string {
	switch {
	case ok && r.Kind == RowResumable && r.Ais != nil && r.Ais.Cwd != "":
		return r.Ais.Cwd
	case ok && r.Target() != nil:
		return r.Target().Dir()
	case r.Host == nil && here != nil:
		return here.Dir()
	}
	return home
}

func sessionBase(profile, about, dir string, nameOf func(string) string) string {
	base := ""
	if profile != shellProfile && nameOf != nil {
		base = nameOf(about) // what ais will call the work
	}
	if base == "" {
		base = slug(about)
	}
	if base == "" {
		base = slug(filepath.Base(dir))
	}
	if base == "" {
		base = "tsm"
	}
	return base
}

func uniqueSession(snap *Snapshot, base string) string {
	taken := map[string]bool{}
	for _, s := range snap.Sessions {
		taken[s.Name] = true
	}
	name := base
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}
