package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func typeInto(p *windowPicker, text string) {
	for _, r := range text {
		p.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestTheSelectionsSessionIsOfferedFirstAndTheWindowGoesAfterIt(t *testing.T) {
	snap := fixture()
	p := newWindowPicker(snap, snap.Pane("%3"))
	if p.shown[0].Name != "soi" || p.shown[1].Name != "irc" {
		t.Fatalf("order: %v, %v", p.shown[0].Name, p.shown[1].Name)
	}
	spec := p.Spec()
	if spec.Profile != shellProfile || spec.Place != NewWindow || spec.Anchor != snap.Pane("%3") || spec.Dir != "~" {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestAnotherSessionGetsTheWindowAfterItsActiveOne(t *testing.T) {
	snap := fixture()
	p := newWindowPicker(snap, snap.Pane("%3"))
	typeInto(p, "ir")
	if len(p.shown) != 1 || p.shown[0].Name != "irc" {
		t.Fatalf("filter: %d shown", len(p.shown))
	}
	if spec := p.Spec(); spec.Place != NewWindow || spec.Anchor != snap.Pane("%4") || spec.Dir != "~" {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestANewSessionTakesTheDefaultNameUnlessItIsEdited(t *testing.T) {
	snap := fixture()
	p := newWindowPicker(snap, snap.Pane("%3"))
	typeInto(p, "scratch")
	if _, launch, _ := p.update(tea.KeyMsg{Type: tea.KeyEnter}); launch || !p.naming {
		t.Fatal("enter on the new session asks for its name first")
	}
	if p.name.Value() != "scratch" {
		t.Fatal("prefilled with the default: " + p.name.Value())
	}
	if _, launch, _ := p.update(tea.KeyMsg{Type: tea.KeyEnter}); !launch {
		t.Fatal("enter again takes it")
	}
	spec := p.Spec()
	if spec.Place != NewSession || spec.About != "scratch" || spec.Profile != shellProfile {
		t.Fatalf("spec = %+v", spec)
	}
	if got := actions(&fakeRunner{}).sessionName(spec); got != "scratch" {
		t.Fatal("the session gets the name the picker showed: " + got)
	}
}

func TestTheNewSessionsNameCanBeEdited(t *testing.T) {
	snap := fixture()
	p := newWindowPicker(snap, nil)
	typeInto(p, "so")
	p.update(tea.KeyMsg{Type: tea.KeyDown})
	p.update(tea.KeyMsg{Type: tea.KeyDown})
	p.update(tea.KeyMsg{Type: tea.KeyEnter})
	if !p.naming || p.name.Value() != "so" {
		t.Fatalf("naming %v %q", p.naming, p.name.Value())
	}
	p.update(tea.KeyMsg{Type: tea.KeyBackspace})
	p.update(tea.KeyMsg{Type: tea.KeyBackspace})
	typeInto(p, "notes")
	if spec := p.Spec(); spec.Place != NewSession || spec.About != "notes" {
		t.Fatalf("spec = %+v", spec)
	}
	p.update(tea.KeyMsg{Type: tea.KeyEsc})
	if p.naming || p.query.Value() != "so" {
		t.Fatal("esc goes back to the list as it was")
	}
}

func TestAnEmptyNameIsTheDefault(t *testing.T) {
	snap := fixture()
	p := newWindowPicker(snap, nil)
	p.pick = len(p.shown)
	p.update(tea.KeyMsg{Type: tea.KeyEnter})
	p.name.SetValue("  ")
	if spec := p.Spec(); spec.About != p.newName() {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestWOpensThePickerAndEnterMakesTheWindow(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir := t.TempDir()
	was := home
	home = dir
	t.Cleanup(func() { home = was })
	snap := fixture()
	r := &fakeRunner{reply: func(a []string) string { return "%9\n" }}
	m := newModel(Tmux{r: r}, Ais{r: r, bin: "ais"}, snap, Config{})
	m.cursor = m.paneRow(nil, "%4")
	m.key = m.rows[m.cursor].Key()
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if m.mode != modeWindow || m.picker.shown[0].Name != "irc" {
		t.Fatalf("mode %d picker %+v", m.mode, m.picker)
	}
	if !strings.Contains(strings.Join(m.picker.view(80, 20), "\n"), "irc") {
		t.Fatal("the picker lists the sessions")
	}
	msg := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})()
	if done, ok := msg.(doneMsg); !ok || done.err != nil || !done.out.Quit {
		t.Fatalf("%+v", msg)
	}
	made := r.find("new-window")
	if made == nil || !strings.Contains(strings.Join(made, " "), "-t @3") || !strings.Contains(strings.Join(made, " "), "-c "+dir) {
		t.Fatalf("calls: %v", r.calls)
	}
	if r.find("send-keys") != nil {
		t.Fatal("a shell needs nothing typed into it")
	}
}
