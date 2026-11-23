package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"ofam.dev/ochazuke/core"
	otea "ofam.dev/ochazuke/tea"
	"ofam.dev/ochazuke/ui"
	"ofam.dev/ochazuke/widgets/input"
	"ofam.dev/ochazuke/widgets/pathpicker"
)

type pickerState struct {
	PP       *pathpicker.Model
	Selected string
	Title    string
}

func newPathPickerShell(startPath, kind string) (*otea.Shell, *string, error) {
	mode := pathpicker.PickFile
	switch kind {
	case "", "file":
		mode = pathpicker.PickFile
	case "dir":
		mode = pathpicker.PickDir
	case "any":
		mode = pathpicker.PickAny
	default:
		return nil, nil, fmt.Errorf("kind must be file, dir or any")
	}
	dir := startPath
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			dir = "."
		}
	} else if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	pp, err := pathpicker.New(pathpicker.OSFS{}, dir, mode)
	if err != nil {
		return nil, nil, err
	}
	pp.ShowPreview = true

	selected := new(string)
	pModes := []core.Mode{{Name: "pick"}}
	specs := []core.CommandSpec{
		{ID: "pick.insert", Description: "Type into the path filter"},
		{ID: "pick.backspace", Description: "Delete last character"},
		{ID: "pick.cancel", Description: "Cancel selection"},
		{ID: pathpicker.CmdOpen, Description: "Open directory or select file"},
		{ID: pathpicker.CmdSelect, Description: "Select highlighted entry"},
		{ID: pathpicker.CmdParent, Description: "Go to parent directory"},
		{ID: pathpicker.CmdHome, Description: "Jump to home directory"},
		{ID: pathpicker.CmdHiddenToggle, Description: "Toggle dotfiles"},
		{ID: pathpicker.CmdPreviewToggle, Description: "Toggle preview"},
		{ID: pathpicker.CmdModeCycle, Description: "Cycle match mode"},
	}
	specs = append(specs, core.MotionSpecs()...)
	specs = append(specs, input.ReadlineSpecs()...)

	text := map[string]any{"text": "$text"}
	bs := []core.Binding{
		bindClass("pick", core.ClassPrintable, "pick.insert", text, "type"),
		bindClass("pick", core.ClassPaste, "pick.insert", text, "paste"),
		bind("pick", "backspace", "pick.backspace", "delete"),
		bind("pick", "enter", pathpicker.CmdOpen, "open/select"),
		bind("pick", "ctrl+s", pathpicker.CmdSelect, "select"),
		bind("pick", "alt+up", pathpicker.CmdParent, "parent"),
		bind("pick", "ctrl+h", pathpicker.CmdHiddenToggle, "hidden"),
		bind("pick", "tab", pathpicker.CmdModeCycle, "match mode"),
		bind("pick", "esc", "pick.cancel", "cancel"),
		bind("pick", "down", "motion.down", "next"),
		bind("pick", "ctrl+n", "motion.down", "next"),
		bind("pick", "up", "motion.up", "prev"),
		bind("pick", "ctrl+p", "motion.up", "prev"),
	}
	km, err := core.NewKeymap(pModes, bs, specs...)
	if err != nil {
		return nil, nil, err
	}

	e := core.NewEngine(km)
	handle := func(id string) {
		e.Handle(id, func(s core.State, c core.Command) core.StepResult {
			st, _ := s.Pages["pick"].Data.(pickerState)
			switch c.ID {
			case "pick.insert":
				st.PP.AppendQuery(c.Arg("text"))
			case "pick.backspace":
				st.PP.BackspaceQuery()
			case "pick.cancel":
				return core.Next(s, core.QuitEffect{})
			default:
				picked, _ := st.PP.HandleCommand(c)
				if picked != nil {
					*selected = picked.Path
					st.Selected = picked.Path
					f := s.Pages["pick"]
					f.Data = st
					s.Pages = maps.Clone(s.Pages)
					s.Pages["pick"] = f
					return core.Next(s, core.QuitEffect{})
				}
			}
			f := s.Pages["pick"]
			f.Data = st
			s.Pages = maps.Clone(s.Pages)
			s.Pages["pick"] = f
			return core.Next(s)
		})
	}
	for _, sp := range specs {
		handle(sp.ID)
	}

	title := "o-mermaid pick (" + string(mode) + ") · enter open/select · alt+up parent · ctrl+h hidden · esc cancel"
	initial := core.NewState(core.Frame{
		ID:      "pick",
		FocusID: "pathpicker",
		Mode:    "pick",
		Data:    pickerState{PP: pp, Title: title},
	})
	view := func(s core.State) ui.ViewNode {
		st, _ := s.Pages["pick"].Data.(pickerState)
		w := s.Width
		if w <= 0 {
			w = 100
		}
		return ui.ViewNode{
			ID:   "root",
			Kind: ui.KindVStack,
			Children: []ui.ViewNode{
				textNode(clip(" "+st.Title, w), "title"),
				st.PP.View("pathpicker"),
			},
		}
	}
	sh := otea.New(e, initial, view, ui.DefaultDarkTheme())
	return sh, selected, nil
}

func runPick(ctx context.Context, startPath, kind string, stdout io.Writer) error {
	sh, selected, err := newPathPickerShell(startPath, kind)
	if err != nil {
		return err
	}
	if _, err := tea.NewProgram(sh, tea.WithContext(ctx), tea.WithOutput(os.Stderr)).Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		return err
	}
	if strings.TrimSpace(*selected) == "" {
		return errors.New("selection cancelled")
	}
	_, err = fmt.Fprintln(stdout, *selected)
	return err
}
