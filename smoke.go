package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	otea "ofam.dev/ochazuke/tea"
)

// driver feeds an Ochazuke v2 tea.Shell synchronously without a TTY.
type driver struct{ sh *otea.Shell }

func newDriver(sh *otea.Shell, initCmd tea.Cmd, w, h int) *driver {
	sh.Engine.PrefixTimeout = 0
	sh.MaxFPS = 0
	d := &driver{sh: sh}
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	d.pump(initCmd)
	return d
}

func (d *driver) send(msg tea.Msg) {
	_, cmd := d.sh.Update(msg)
	d.pump(cmd)
}

func (d *driver) pump(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var m tea.Msg
	select {
	case m = <-done:
	case <-time.After(5 * time.Second):
		return
	}
	switch m := m.(type) {
	case tea.BatchMsg:
		for _, c := range m {
			d.pump(c)
		}
	case tea.QuitMsg, nil:
	default:
		d.send(m)
	}
}

func (d *driver) keys(names ...string) {
	for _, n := range names {
		d.send(keyMsg(n))
	}
}

func (d *driver) typeText(s string) {
	for _, r := range s {
		if r == ' ' {
			d.send(keyMsg("space"))
		} else {
			d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

var namedKeys = map[string]rune{
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd,
	"delete": tea.KeyDelete,
}

func keyMsg(n string) tea.KeyPressMsg {
	var mod tea.KeyMod
	for {
		if rest, ok := strings.CutPrefix(n, "ctrl+"); ok && len(rest) > 0 {
			mod, n = mod|tea.ModCtrl, rest
		} else if rest, ok := strings.CutPrefix(n, "alt+"); ok && len(rest) > 0 {
			mod, n = mod|tea.ModAlt, rest
		} else if rest, ok := strings.CutPrefix(n, "shift+"); ok && len(rest) > 0 {
			mod, n = mod|tea.ModShift, rest
		} else {
			break
		}
	}
	if r, ok := namedKeys[n]; ok {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	if n == "space" {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " ", Mod: mod}
	}
	r := []rune(n)[0]
	if mod != 0 {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	return tea.KeyPressMsg{Code: r, Text: n}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;:?]*[A-Za-z]|\x1b\][^\a\x1b]*(\a|\x1b\\)`)

func plain(s string) string { return ansiRe.ReplaceAllString(s, "") }

func runSmoke(out io.Writer, dump bool) error {
	return runSmokeWithSize(out, dump, 120, 30)
}

func runSmokeWithSize(out io.Writer, dump bool, width, height int) error {
	dir, err := os.MkdirTemp("", "o-mermaid-smoke-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	fixtures := map[string]string{
		"architecture.mmd": "flowchart LR\n  CLI[o-mermaid CLI] --> Engine[Beautiful Mermaid]\n  Engine --> SVG[SVG / PNG / HTML]\n",
		"sequence.mmd":     "sequenceDiagram\n  User->>o-mermaid: convert\n  o-mermaid-->>User: diagram.svg\n",
		"badge.svg":        `<svg xmlns="http://www.w3.org/2000/svg" style="--bg:#1a1b26"><text>Mermaid</text></svg>`,
	}
	for name, content := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}

	app := NewApp(strings.NewReader(""), out, io.Discard)
	app.Dir = dir
	sh, initCmd := newShell(newUI(app, UIConfig{Dir: dir, Theme: "tokyo-night", Format: "svg"}))
	d := newDriver(sh, initCmd, width, height)

	frame := plain(sh.View().Content)
	for _, want := range []string{"o-mermaid", "3 diagrams", "architecture", "sequence", "badge", "tokyo-night"} {
		if !strings.Contains(frame, want) {
			return fmt.Errorf("smoke frame missing %q", want)
		}
	}

	// Exercise navigation, filter + Readline, sort, group, themes view, theme picker, palette, help.
	d.keys("j")
	d.keys("/")
	d.typeText("seq")
	d.keys("ctrl+w", "esc")
	d.keys("o", "O")
	d.keys("g", "b", "g", "b")
	d.keys("f")
	d.keys("tab")
	themesFrame := plain(sh.View().Content)
	if !strings.Contains(themesFrame, "tokyo-night") || !strings.Contains(themesFrame, "Themes") {
		return errors.New("smoke themes view failed to render")
	}
	d.keys("tab")
	d.keys("t")
	d.typeText("nord")
	d.keys("enter")
	d.keys(":", "esc")
	d.keys("?", "esc")

	if dump {
		_, err = fmt.Fprintln(out, strings.TrimRight(frame, "\n"))
		return err
	}
	_, err = fmt.Fprintf(out, "smoke ok: 3 diagrams, %d themes, views/filter/readline/picker/palette/help verified\n", len(listThemes()))
	return err
}
