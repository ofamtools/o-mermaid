package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"ofam.dev/ochazuke/config"
	"ofam.dev/ochazuke/core"
	otea "ofam.dev/ochazuke/tea"
	"ofam.dev/ochazuke/ui"
	"ofam.dev/ochazuke/widgets/input"
	"ofam.dev/ochazuke/widgets/picker"
	"ofam.dev/ochazuke/widgets/table"
)

// Frame, node, and view IDs.
const (
	pageID           = "main"
	nodeGrid         = "grid"
	nodeFilter       = "filter"
	modalPalette     = "palette"
	modalThemePicker = "themepicker"
	modalHelp        = "help"
	detailText       = "detail.text"
	detailTail       = "detail.tail"

	viewDiagrams = "diagrams"
	viewThemes   = "themes"
)

var (
	diagramSortKeys  = []string{"name", "kind", "size", "path"}
	themeSortKeys    = []string{"name", "bg", "fg"}
	diagramGroupKeys = []string{"", "kind"}
	themeGroupKeys   = []string{"", "tone"}
	densities        = []string{ui.DensityBalanced, ui.DensityCompact, ui.DensitySpacious}
)

var defaultSettings = map[string]any{
	"matchMode":   "substring",
	"detail":      true,
	"detailRatio": 0.52,
	"stackWidth":  96,
	"density":     "balanced",
	"theme":       "tokyo-night",
	"format":      "svg",
}

var modes = []core.Mode{
	{Name: "normal"},
	{Name: "input"},
	{Name: "palette"},
	{Name: "themepicker"},
	{Name: "help"},
}

// Page is the o-mermaid explorer TUI state stored by value in the page frame's Data.
type Page struct {
	View string // viewDiagrams or viewThemes
	Dir  string

	Diagrams []DiagramInfo
	Themes   []ThemeInfo
	Previews map[string]string // diagram path -> cached source text

	ActiveTheme  string // theme used when converting diagrams
	ActiveFormat string // output format used when converting diagrams (svg/png/html)
	Rendering    bool

	DiagramGrid table.Model
	ThemeGrid   table.Model

	Query     string
	QueryLine input.Line
	Typing    bool
	Match     table.MatchMode
	FilterErr string

	DiagramSort string
	DiagramDesc bool
	ThemeSort   string
	ThemeDesc   bool

	Detail    bool
	Ratio     float64
	DetailOff int
	detailKey string

	ThemeIdx int
	Density  string

	Banner, Tone string
}

func (p Page) clone() Page {
	p.Previews = maps.Clone(p.Previews)
	p.DiagramGrid = p.DiagramGrid.Copy()
	p.ThemeGrid = p.ThemeGrid.Copy()
	p.QueryLine.Text = slices.Clone(p.QueryLine.Text)
	return p
}

func pageOf(s core.State) Page {
	p, _ := s.Pages[pageID].Data.(Page)
	return p
}

func withPage(s core.State, p Page) core.State {
	f := s.Pages[pageID]
	f.Data = p
	s.Pages = maps.Clone(s.Pages)
	s.Pages[pageID] = f
	return s
}

func (p *Page) note(msg string) { p.Banner, p.Tone = msg, "success" }
func (p *Page) info(msg string) { p.Banner, p.Tone = msg, "info" }
func (p *Page) warn(msg string) { p.Banner, p.Tone = msg, "warning" }
func (p *Page) fail(msg string) { p.Banner, p.Tone = msg, "error" }

func (p *Page) curGrid() *table.Model {
	if p.View == viewThemes {
		return &p.ThemeGrid
	}
	return &p.DiagramGrid
}

var diagramColumns = []table.Column{
	{Key: "name", Title: "diagram"},
	{Key: "kind", Title: "kind"},
	{Key: "size", Title: "size", Align: "right"},
	{Key: "path", Title: "path"},
}

var themeColumns = []table.Column{
	{Key: "name", Title: "theme"},
	{Key: "bg", Title: "bg"},
	{Key: "fg", Title: "fg"},
	{Key: "accent", Title: "accent"},
	{Key: "tone", Title: "tone"},
}

func themeToneLabel(bg string) string {
	bg = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(bg)), "#")
	if len(bg) != 6 {
		return "custom"
	}
	hexByte := func(s string) int {
		var v int
		for _, c := range s {
			v *= 16
			switch {
			case c >= '0' && c <= '9':
				v += int(c - '0')
			case c >= 'a' && c <= 'f':
				v += int(c-'a') + 10
			}
		}
		return v
	}
	r, g, b := hexByte(bg[0:2]), hexByte(bg[2:4]), hexByte(bg[4:6])
	lum := (299*r + 587*g + 114*b) / 1000
	if lum < 128 {
		return "dark"
	}
	return "light"
}

func (p *Page) rebuildDiagrams() {
	keep, hasKeep := p.focusedDiagramPath()
	base := make([]table.Row, len(p.Diagrams))
	for i, d := range p.Diagrams {
		base[i] = table.Row{
			ID:  d.Path,
			Ref: &core.Ref{Kind: "mermaid.diagram", ID: d.RelPath},
			Cells: map[string]any{
				"name":     d.Name,
				"kind":     d.Kind,
				"size":     humanBytes(d.Size),
				"size_num": d.Size,
				"path":     d.RelPath,
			},
		}
	}
	tmp := table.Model{Columns: diagramColumns, Rows: base, Query: p.Query, MatchMode: p.Match}
	rows := tmp.Filtered()
	if p.View == viewDiagrams {
		p.FilterErr = tmp.FilterErr
	}
	if tmp.FilterErr != "" {
		rows = nil
	}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b table.Row) int {
		var c int
		switch p.DiagramSort {
		case "kind":
			c = strings.Compare(table.Text(a.Cells["kind"]), table.Text(b.Cells["kind"]))
		case "size":
			sa, _ := a.Cells["size_num"].(int64)
			sb, _ := b.Cells["size_num"].(int64)
			switch {
			case sa < sb:
				c = -1
			case sa > sb:
				c = 1
			default:
				c = strings.Compare(table.Text(a.Cells["name"]), table.Text(b.Cells["name"]))
			}
		case "path":
			c = strings.Compare(table.Text(a.Cells["path"]), table.Text(b.Cells["path"]))
		default:
			c = strings.Compare(table.Text(a.Cells["name"]), table.Text(b.Cells["name"]))
		}
		if p.DiagramDesc {
			return -c
		}
		return c
	})
	p.DiagramGrid.Columns = diagramColumns
	p.DiagramGrid.Rows = rows
	if hasKeep {
		focusGridRow(&p.DiagramGrid, keep)
	}
	p.DiagramGrid.Focused()
}

func (p *Page) rebuildThemes() {
	keep, hasKeep := p.focusedThemeName()
	base := make([]table.Row, len(p.Themes))
	for i, th := range p.Themes {
		base[i] = table.Row{
			ID:  th.Name,
			Ref: &core.Ref{Kind: "mermaid.theme", ID: th.Name},
			Cells: map[string]any{
				"name":   th.Name,
				"bg":     th.BG,
				"fg":     th.FG,
				"accent": th.Accent,
				"line":   th.Line,
				"muted":  th.Muted,
				"tone":   themeToneLabel(th.BG),
			},
		}
	}
	tmp := table.Model{Columns: themeColumns, Rows: base, Query: p.Query, MatchMode: p.Match}
	rows := tmp.Filtered()
	if p.View == viewThemes {
		p.FilterErr = tmp.FilterErr
	}
	if tmp.FilterErr != "" {
		rows = nil
	}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b table.Row) int {
		var c int
		switch p.ThemeSort {
		case "bg":
			c = strings.Compare(table.Text(a.Cells["bg"]), table.Text(b.Cells["bg"]))
		case "fg":
			c = strings.Compare(table.Text(a.Cells["fg"]), table.Text(b.Cells["fg"]))
		default:
			c = strings.Compare(a.ID, b.ID)
		}
		if p.ThemeDesc {
			return -c
		}
		return c
	})
	p.ThemeGrid.Columns = themeColumns
	p.ThemeGrid.Rows = rows
	if hasKeep {
		focusGridRow(&p.ThemeGrid, keep)
	}
	p.ThemeGrid.Focused()
}

func (p *Page) reproject() {
	p.rebuildDiagrams()
	p.rebuildThemes()
}

func focusGridRow(g *table.Model, id string) bool {
	for i, it := range g.Items() {
		if !it.Header && it.Row.ID == id {
			g.SelectedIdx = i
			g.Focused()
			return true
		}
	}
	return false
}

func (p *Page) focusedDiagramPath() (string, bool) {
	r, ok := p.DiagramGrid.FocusedRow()
	return r.ID, ok
}

func (p *Page) focusedDiagram() (DiagramInfo, bool) {
	path, ok := p.focusedDiagramPath()
	if !ok {
		return DiagramInfo{}, false
	}
	for _, d := range p.Diagrams {
		if d.Path == path {
			return d, true
		}
	}
	return DiagramInfo{}, false
}

func (p *Page) focusedThemeName() (string, bool) {
	r, ok := p.ThemeGrid.FocusedRow()
	return r.ID, ok
}

func (p *Page) focusedTheme() (ThemeInfo, bool) {
	name, ok := p.focusedThemeName()
	if !ok {
		return ThemeInfo{}, false
	}
	for _, th := range p.Themes {
		if th.Name == name {
			return th, true
		}
	}
	return ThemeInfo{}, false
}

// --- UI configuration ------------------------------------------------------------

// UIConfig holds options for building the o-mermaid TUI.
type UIConfig struct {
	Dir      string
	View     string
	Theme    string
	Format   string
	Bindings []core.Binding
	UITheme  *ui.Theme
	Settings *config.Settings
	Notes    []string
}

// UI is the immutable configuration shared by engine handlers and views.
type UI struct {
	App         *App
	Km          *core.Keymap
	Bindings    []core.Binding
	Specs       []core.CommandSpec
	Themes      []ui.Theme
	Dir         string
	InitialView string
	InitTheme   string
	InitFormat  string
	Match       table.MatchMode
	Ratio       float64
	StackW      int
	Detail      bool
	Density     string
	Notes       []string
}

func newUI(app *App, cfg UIConfig) *UI {
	u := &UI{
		App:         app,
		Dir:         cfg.Dir,
		InitialView: cfg.View,
		InitTheme:   cfg.Theme,
		InitFormat:  cfg.Format,
		Notes:       cfg.Notes,
	}
	if u.Dir == "" {
		u.Dir = app.workDir()
	}
	if u.InitialView != viewThemes {
		u.InitialView = viewDiagrams
	}
	base := ui.DefaultDarkTheme()
	if cfg.UITheme != nil {
		base = *cfg.UITheme
	}
	u.Themes = []ui.Theme{base, ui.DefaultLightTheme(), ui.HighContrastDarkTheme()}
	set := cfg.Settings
	if set == nil {
		set, _ = config.LoadSettings(nil, defaultSettings)
	}
	if u.InitTheme == "" {
		u.InitTheme = set.String("theme", "tokyo-night")
	}
	if _, err := findTheme(u.InitTheme); err != nil {
		u.InitTheme = "default"
	}
	if u.InitFormat == "" {
		u.InitFormat = set.String("format", "svg")
	}
	if !slices.Contains(Formats, u.InitFormat) {
		u.InitFormat = "svg"
	}
	switch m := table.MatchMode(set.String("matchMode", "substring")); m {
	case table.MatchSubstring, table.MatchFuzzy, table.MatchRegex:
		u.Match = m
	default:
		u.Match = table.MatchSubstring
	}
	u.Ratio = min(max(set.Float("detailRatio", 0.52), 0.25), 0.8)
	u.StackW = set.Int("stackWidth", 96)
	u.Detail = set.Bool("detail", true)
	u.Density = set.String("density", ui.DensityBalanced)
	if !slices.Contains(densities, u.Density) {
		u.Density = ui.DensityBalanced
	}
	u.Specs = commandSpecs()
	u.Bindings = config.MergeBindings(defaultBindings(), cfg.Bindings)
	km, err := core.NewKeymap(modes, u.Bindings, u.Specs...)
	if err != nil {
		u.Notes = append(u.Notes, "bindings: "+strings.ReplaceAll(err.Error(), "\n", "; "))
		if km == nil {
			km, _ = core.NewKeymap(modes, defaultBindings(), u.Specs...)
		}
	}
	u.Km = km
	return u
}

func (u *UI) theme(p *Page) ui.Theme {
	t := u.Themes[p.ThemeIdx%len(u.Themes)]
	t.Density = p.Density
	return t
}

// --- commands and bindings -------------------------------------------------------

func commandSpecs() []core.CommandSpec {
	user := func(id, desc string) core.CommandSpec {
		return core.CommandSpec{ID: id, Description: desc, Tags: []string{"user"}}
	}
	internal := func(id, desc string) core.CommandSpec {
		return core.CommandSpec{ID: id, Description: desc}
	}
	specs := []core.CommandSpec{
		user("view.toggle", "Switch between Diagrams and Themes views"),
		user("view.diagrams", "Show the Diagrams view"),
		user("view.themes", "Show the Themes view"),
		user("filter.open", "Filter rows across every column"),
		user("filter.clear", "Clear the active filter"),
		user("filter.mode.cycle", "Cycle filter match mode: substring, fuzzy, regex"),
		user("sort.cycle", "Sort by the next field"),
		user("sort.reverse", "Reverse the sort order"),
		user("group.cycle", "Group rows by the next field"),
		user("group.collapse", "Collapse or expand the focused group"),
		user("detail.toggle", "Show or hide the preview pane"),
		user("detail.scroll.down", "Scroll the preview pane down"),
		user("detail.scroll.up", "Scroll the preview pane up"),
		user("split.grow", "Widen the list next to the preview pane"),
		user("split.shrink", "Narrow the list next to the preview pane"),
		user("split.reset", "Reset the preview split"),
		user("theme.pick", "Pick active Mermaid theme"),
		user("theme.use", "Use the focused theme as active Mermaid theme"),
		user("format.cycle", "Cycle output format: svg, png, html"),
		user("diagram.convert", "Convert the focused Mermaid diagram with active theme and format"),
		user("diagram.wrap", "Wrap the focused SVG file in screenshot-ready HTML"),
		user("diagrams.reload", "Rescan directory for diagrams"),
		user("ui.theme.cycle", "Cycle UI theme: dark, light, high contrast"),
		user("density.cycle", "Cycle density: balanced, compact, spacious"),
		user("palette.open", "Open the command palette"),
		user("help.open", "Show active key bindings"),
		user("app.close", "Quit"),

		internal("render.done", "Diagram conversion or wrap completed"),
		internal("input.insert", "Type into the filter"),
		internal("input.accept", "Keep the filter and return to the list"),
		internal("input.cancel", "Clear the filter and return to the list"),
		internal("palette.insert", "Type into the palette query"),
		internal("palette.backspace", "Delete the last palette query character"),
		internal("palette.close", "Close the palette"),
		internal("themepicker.insert", "Type into the theme picker query"),
		internal("themepicker.backspace", "Delete the last theme picker query character"),
		internal("themepicker.close", "Close the theme picker"),
		internal(picker.CmdConfirm, "Confirm picker selection"),
		internal(picker.CmdModeCycle, "Cycle picker match mode"),
		internal("help.close", "Close help"),
	}
	specs = append(specs, core.MotionSpecs()...)
	specs = append(specs, input.ReadlineSpecs()...)
	return specs
}

func bind(mode, keys, cmd, hint string) core.Binding {
	return core.Binding{Mode: mode, Keys: strings.Fields(keys), Command: cmd, Hint: hint}
}

func bindClass(mode, cls, cmd string, args map[string]any, hint string) core.Binding {
	return core.Binding{Mode: mode, Class: cls, Command: cmd, Args: args, Hint: hint}
}

var unusedMotions = []string{
	"motion.left", "motion.right", "motion.start", "motion.end",
	"motion.word.next", "motion.word.prev", "motion.word.end",
	"motion.group.next", "motion.group.prev",
}

func standardMotions(mode string) []core.Binding {
	var out []core.Binding
	for _, bd := range core.StandardBindings(mode) {
		if !slices.Contains(unusedMotions, bd.Command) {
			out = append(out, bd)
		}
	}
	return out
}

func defaultBindings() []core.Binding {
	text := map[string]any{"text": "$text"}
	out := []core.Binding{
		bind("normal", "tab", "view.toggle", "switch view"),
		bind("normal", "1", "view.diagrams", "diagrams"),
		bind("normal", "2", "view.themes", "themes"),
		bind("normal", "/", "filter.open", "filter"),
		bind("normal", "esc", "filter.clear", "clear filter"),
		bind("normal", "alt+m", "filter.mode.cycle", "match mode"),
		bind("normal", "o", "sort.cycle", "sort"),
		bind("normal", "O", "sort.reverse", "reverse sort"),
		bind("normal", "g b", "group.cycle", "group"),
		bind("normal", "z a", "group.collapse", "fold group"),
		bind("normal", "enter", "detail.toggle", "preview"),
		bind("normal", "J", "detail.scroll.down", "scroll preview down"),
		bind("normal", "K", "detail.scroll.up", "scroll preview up"),
		bind("normal", ">", "split.grow", "wider list"),
		bind("normal", "<", "split.shrink", "narrower list"),
		bind("normal", "=", "split.reset", "reset split"),
		bind("normal", "t", "theme.pick", "pick theme"),
		bind("normal", "u", "theme.use", "use theme"),
		bind("normal", "f", "format.cycle", "format"),
		bind("normal", "c", "diagram.convert", "convert"),
		bind("normal", "w", "diagram.wrap", "wrap svg"),
		bind("normal", "R", "diagrams.reload", "reload"),
		bind("normal", "g t", "ui.theme.cycle", "ui theme"),
		bind("normal", "g d", "density.cycle", "density"),
		bind("normal", ":", "palette.open", "commands"),
		bind("normal", "?", "help.open", "help"),
		bind("normal", "q", "app.close", "quit"),
	}
	out = append(out, standardMotions("normal")...)

	out = append(out,
		// Filter input mode
		bindClass("input", core.ClassPrintable, "input.insert", text, "type"),
		bindClass("input", core.ClassPaste, "input.insert", text, "paste"),
		bind("input", "backspace", input.CmdBackspace, "delete"),
		bind("input", "enter", "input.accept", "keep filter"),
		bind("input", "esc", "input.cancel", "clear filter"),
		bind("input", "alt+m", "filter.mode.cycle", "match mode"),
		bind("input", "tab", "filter.mode.cycle", "match mode"),
		bind("input", "down", "motion.down", "next row"),
		bind("input", "ctrl+n", "motion.down", "next row"),
		bind("input", "up", "motion.up", "previous row"),
		bind("input", "ctrl+p", "motion.up", "previous row"),

		// Command palette mode
		bindClass("palette", core.ClassPrintable, "palette.insert", text, "type"),
		bindClass("palette", core.ClassPaste, "palette.insert", text, "paste"),
		bind("palette", "backspace", "palette.backspace", "delete"),
		bind("palette", "enter", picker.CmdConfirm, "run"),
		bind("palette", "esc", "palette.close", "close"),
		bind("palette", "alt+m", picker.CmdModeCycle, "match mode"),
		bind("palette", "tab", picker.CmdModeCycle, "match mode"),
		bind("palette", "down", "motion.down", "next"),
		bind("palette", "ctrl+n", "motion.down", "next"),
		bind("palette", "up", "motion.up", "previous"),
		bind("palette", "ctrl+p", "motion.up", "previous"),

		// Theme picker mode
		bindClass("themepicker", core.ClassPrintable, "themepicker.insert", text, "type"),
		bindClass("themepicker", core.ClassPaste, "themepicker.insert", text, "paste"),
		bind("themepicker", "backspace", "themepicker.backspace", "delete"),
		bind("themepicker", "enter", picker.CmdConfirm, "select"),
		bind("themepicker", "esc", "themepicker.close", "close"),
		bind("themepicker", "alt+m", picker.CmdModeCycle, "match mode"),
		bind("themepicker", "tab", picker.CmdModeCycle, "match mode"),
		bind("themepicker", "down", "motion.down", "next"),
		bind("themepicker", "ctrl+n", "motion.down", "next"),
		bind("themepicker", "up", "motion.up", "previous"),
		bind("themepicker", "ctrl+p", "motion.up", "previous"),

		// Help modal
		bind("help", "esc", "help.close", "close"),
		bind("help", "q", "help.close", "close"),
		bind("help", "?", "help.close", "close"),
	)

	// Attach full Readline bindings on every text/filter/picker mode without collisions.
	for _, mode := range []string{"input", "palette", "themepicker"} {
		taken := map[string]bool{}
		for _, bd := range out {
			if bd.Mode == mode && len(bd.Keys) > 0 {
				taken[strings.Join(bd.Keys, " ")] = true
			}
		}
		for _, rb := range input.ReadlineBindings(mode, "") {
			if k := strings.Join(rb.Keys, " "); !taken[k] {
				taken[k] = true
				out = append(out, rb)
			}
		}
	}

	out = append(out, standardMotions("help")...)
	return out
}

// --- engine & handlers -----------------------------------------------------------

type pageFn func(s core.State, p *Page, c core.Command) (core.State, []core.Effect)

func (u *UI) wrap(f pageFn) core.Handler {
	return func(s core.State, c core.Command) core.StepResult {
		p := pageOf(s).clone()
		if c.Actor.Kind != "system" {
			p.Banner, p.Tone = "", ""
		}
		rows := u.geometry(&p, s.Width, s.Height).rows
		p.DiagramGrid.PageSize = rows
		p.ThemeGrid.PageSize = rows
		s, effects := f(s, &p, c)
		curKey := p.currentDetailKey()
		if !p.Detail {
			p.DetailOff = 0
		} else if curKey != p.detailKey {
			p.detailKey, p.DetailOff = curKey, 0
		}
		return core.Next(withPage(s, p), effects...)
	}
}

func (p *Page) currentDetailKey() string {
	if p.View == viewThemes {
		id, _ := p.focusedThemeName()
		return "theme:" + id
	}
	id, _ := p.focusedDiagramPath()
	return "diagram:" + id
}

func setPage(s core.State, mode, focus string) core.State {
	f := s.Pages[pageID]
	f.Mode, f.FocusID = mode, focus
	s.Pages = maps.Clone(s.Pages)
	s.Pages[pageID] = f
	return s
}

func openModal(s core.State, id, mode string, data any) core.State {
	s = closeModal(s, id)
	s.Modals = append(slices.Clone(s.Modals), core.Frame{ID: id, Kind: core.FrameModal, Mode: mode, FocusID: id, Data: data})
	return s
}

func closeModal(s core.State, id string) core.State {
	if i := slices.IndexFunc(s.Modals, func(f core.Frame) bool { return f.ID == id }); i >= 0 {
		s.Modals = slices.Delete(slices.Clone(s.Modals), i, i+1)
	}
	return s
}

func modalData(s core.State, id string) any {
	if i := slices.IndexFunc(s.Modals, func(f core.Frame) bool { return f.ID == id }); i >= 0 {
		return s.Modals[i].Data
	}
	return nil
}

func setModalData(s core.State, id string, data any) core.State {
	if i := slices.IndexFunc(s.Modals, func(f core.Frame) bool { return f.ID == id }); i >= 0 {
		s.Modals = slices.Clone(s.Modals)
		s.Modals[i].Data = data
	}
	return s
}

func dispatch(c core.Command) core.Effect { return core.CustomEffect{Kind: "dispatch", Data: c} }

type renderTask struct {
	Kind   string // "convert" or "wrap"
	Input  string
	Theme  string
	Format string
}

type renderResult struct {
	Res Converted
	Err error
}

func (u *UI) loadFromDisk(p *Page) {
	p.Diagrams = scanDiagrams(p.Dir)
	p.Themes = listThemes()
	if p.Previews == nil {
		p.Previews = map[string]string{}
	}
	for _, d := range p.Diagrams {
		p.Previews[d.Path] = readDiagramPreview(d.Path, 8192)
	}
	p.reproject()
}

func newEngine(u *UI) *core.Engine {
	e := core.NewEngine(u.Km)
	h := func(id string, f pageFn) { e.Handle(id, u.wrap(f)) }
	scoped := func(scope, id string, f pageFn) { e.HandleScope(scope, id, u.wrap(f)) }

	for _, id := range []string{
		"motion.down", "motion.up", "motion.top", "motion.bottom",
		"motion.page.down", "motion.page.up", "motion.half.down", "motion.half.up",
		"motion.block.next", "motion.block.prev",
	} {
		scoped("grid", id, func(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
			g := p.curGrid()
			if (c.ID == "motion.bottom" || c.ID == "motion.top") && c.Count > 0 {
				g.SelectedIdx = c.Count - 1
				g.Focused()
				return s, nil
			}
			g.HandleCommand(c)
			return s, nil
		})
		scoped("palette", id, u.paletteCmd)
		scoped("themepicker", id, u.themePickerCmd)
		scoped("help", id, u.scrollHelp)
	}

	// --- view switching
	h("view.toggle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		if p.View == viewDiagrams {
			p.View = viewThemes
			p.info("Themes view")
		} else {
			p.View = viewDiagrams
			p.info("Diagrams view")
		}
		p.reproject()
		return s, nil
	})
	h("view.diagrams", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.View = viewDiagrams
		p.reproject()
		return s, nil
	})
	h("view.themes", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.View = viewThemes
		p.reproject()
		return s, nil
	})

	// --- filter
	h("filter.open", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Typing = true
		p.QueryLine.Sync(p.Query)
		return setPage(s, "input", nodeFilter), nil
	})
	h("filter.mode.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		m := table.Model{MatchMode: p.Match}
		m.CycleMatchMode()
		p.Match = m.MatchMode
		p.reproject()
		p.info("match mode: " + string(p.Match))
		return s, nil
	})
	h("filter.clear", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		if p.Query != "" {
			p.Query = ""
			p.QueryLine.Set("")
			p.reproject()
			p.info("filter cleared")
		}
		return s, nil
	})
	editQuery := func(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
		p.QueryLine.Sync(p.Query)
		changed := false
		if c.ID == "input.insert" {
			changed = p.QueryLine.Insert(c.Arg("text"))
		} else {
			changed, _ = p.QueryLine.HandleCommand(c)
		}
		if changed {
			p.Query = p.QueryLine.Value()
			p.reproject()
		}
		return s, nil
	}
	h("input.insert", editQuery)
	for _, id := range input.ReadlineCommandIDs() {
		h(id, editQuery)
		scoped("palette", id, u.paletteCmd)
		scoped("themepicker", id, u.themePickerCmd)
	}
	h("input.accept", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Typing = false
		return setPage(s, "normal", nodeGrid), nil
	})
	h("input.cancel", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Typing, p.Query = false, ""
		p.QueryLine.Set("")
		p.reproject()
		return setPage(s, "normal", nodeGrid), nil
	})

	// --- sort, group, detail, split
	h("sort.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		if p.View == viewThemes {
			i := slices.Index(themeSortKeys, p.ThemeSort)
			p.ThemeSort = themeSortKeys[(i+1)%len(themeSortKeys)]
			p.ThemeDesc = false
		} else {
			i := slices.Index(diagramSortKeys, p.DiagramSort)
			p.DiagramSort = diagramSortKeys[(i+1)%len(diagramSortKeys)]
			p.DiagramDesc = p.DiagramSort == "size"
		}
		p.reproject()
		p.info(sortLabel(p))
		return s, nil
	})
	h("sort.reverse", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		if p.View == viewThemes {
			p.ThemeDesc = !p.ThemeDesc
		} else {
			p.DiagramDesc = !p.DiagramDesc
		}
		p.reproject()
		p.info(sortLabel(p))
		return s, nil
	})
	h("group.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		g := p.curGrid()
		keys := diagramGroupKeys
		if p.View == viewThemes {
			keys = themeGroupKeys
		}
		i := slices.Index(keys, g.GroupField)
		g.GroupField = keys[(i+1)%len(keys)]
		g.Collapsed = nil
		g.SelectedIdx = 0
		g.Focused()
		if g.GroupField == "" {
			p.info("ungrouped")
		} else {
			p.info("grouped by " + g.GroupField)
		}
		return s, nil
	})
	h("group.collapse", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		g := p.curGrid()
		it, ok := g.Focused()
		if !ok || g.GroupField == "" {
			return s, nil
		}
		grp := it.Group
		if !it.Header {
			grp = table.Text(it.Row.Cells[g.GroupField])
		}
		if g.Collapsed == nil {
			g.Collapsed = map[string]bool{}
		}
		g.Collapsed[grp] = !g.Collapsed[grp]
		g.Focused()
		return s, nil
	})
	h("detail.toggle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Detail = !p.Detail
		return s, nil
	})
	h("detail.scroll.down", func(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
		p.Detail = true
		p.DetailOff += max(c.Count, 1) * 3
		return s, nil
	})
	h("detail.scroll.up", func(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
		p.DetailOff = max(0, p.DetailOff-max(c.Count, 1)*3)
		return s, nil
	})
	h("split.grow", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Ratio = min(p.Ratio+0.05, 0.8)
		return s, nil
	})
	h("split.shrink", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Ratio = max(p.Ratio-0.05, 0.25)
		return s, nil
	})
	h("split.reset", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.Ratio = u.Ratio
		return s, nil
	})

	// --- mermaid domain actions
	h("theme.pick", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		items := make([]picker.Item, len(p.Themes))
		for i, th := range p.Themes {
			sub := fmt.Sprintf("bg %s · fg %s", th.BG, th.FG)
			if th.Accent != "" {
				sub += " · accent " + th.Accent
			}
			var badges []ui.Badge
			if th.Name == p.ActiveTheme {
				badges = []ui.Badge{{Text: "active", Tone: "accent"}}
			}
			items[i] = picker.Item{
				ID:       th.Name,
				Title:    th.Name,
				Subtitle: sub,
				Badges:   badges,
				Ref:      &core.Ref{Kind: "mermaid.theme", ID: th.Name},
			}
		}
		m := picker.New("Mermaid theme", items)
		m.MatchMode = picker.MatchFuzzy
		return openModal(s, modalThemePicker, "themepicker", m), nil
	})
	h("theme.use", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		if th, ok := p.focusedTheme(); ok {
			p.ActiveTheme = th.Name
			p.note("active theme: " + th.Name)
		} else {
			p.info("switch to Themes view or press t to pick a theme")
		}
		return s, nil
	})
	h("format.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		i := slices.Index(Formats, p.ActiveFormat)
		p.ActiveFormat = Formats[(i+1)%len(Formats)]
		p.info("output format: " + p.ActiveFormat)
		return s, nil
	})
	h("diagram.convert", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		d, ok := p.focusedDiagram()
		if !ok {
			p.warn("no diagram focused")
			return s, nil
		}
		if d.Kind != "mmd" {
			p.warn(d.RelPath + " is an SVG; press w to wrap as HTML")
			return s, nil
		}
		if p.Rendering {
			p.warn("conversion already running")
			return s, nil
		}
		p.Rendering = true
		p.info(fmt.Sprintf("converting %s -> %s (%s)…", d.RelPath, p.ActiveFormat, p.ActiveTheme))
		return s, []core.Effect{core.CustomEffect{
			Kind: "render",
			Data: renderTask{Kind: "convert", Input: d.Path, Theme: p.ActiveTheme, Format: p.ActiveFormat},
		}}
	})
	h("diagram.wrap", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		d, ok := p.focusedDiagram()
		if !ok {
			p.warn("no diagram focused")
			return s, nil
		}
		if d.Kind != "svg" {
			p.warn(d.RelPath + " is a Mermaid file; press c to convert")
			return s, nil
		}
		if p.Rendering {
			p.warn("conversion already running")
			return s, nil
		}
		p.Rendering = true
		p.info("wrapping " + d.RelPath + " -> html…")
		return s, []core.Effect{core.CustomEffect{
			Kind: "render",
			Data: renderTask{Kind: "wrap", Input: d.Path},
		}}
	})
	h("render.done", func(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
		p.Rendering = false
		res, _ := c.Args["result"].(renderResult)
		if res.Err != nil {
			p.fail(res.Err.Error())
			return s, nil
		}
		u.loadFromDisk(p)
		p.note(fmt.Sprintf("wrote %s (%s, %s)", res.Res.Path, res.Res.Format, humanBytes(int64(res.Res.Bytes))))
		return s, nil
	})
	h("diagrams.reload", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		u.loadFromDisk(p)
		p.info(fmt.Sprintf("loaded %d diagrams, %d themes", len(p.Diagrams), len(p.Themes)))
		return s, nil
	})

	// --- UI chrome, palette, help, quit
	h("ui.theme.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		p.ThemeIdx = (p.ThemeIdx + 1) % len(u.Themes)
		t := u.theme(p)
		p.info("ui theme: " + t.Name)
		return s, []core.Effect{core.CustomEffect{Kind: "theme", Data: t}}
	})
	h("density.cycle", func(s core.State, p *Page, _ core.Command) (core.State, []core.Effect) {
		i := slices.Index(densities, p.Density)
		p.Density = densities[(i+1)%len(densities)]
		p.info("density: " + p.Density)
		return s, []core.Effect{core.CustomEffect{Kind: "theme", Data: u.theme(p)}}
	})
	h("palette.open", func(s core.State, _ *Page, _ core.Command) (core.State, []core.Effect) {
		keys := keysByCommand(u, "normal")
		var items []picker.Item
		for _, sp := range u.Specs {
			if !sp.HasTag("user") {
				continue
			}
			var badges []ui.Badge
			if ks := keys[sp.ID]; len(ks) > 0 {
				badges = []ui.Badge{{Text: strings.Join(ks, ", "), Tone: "accent"}}
			}
			items = append(items, picker.Item{
				ID:       sp.ID,
				Title:    sp.ID,
				Subtitle: sp.Description,
				Badges:   badges,
			})
		}
		m := picker.New("Commands", items)
		m.MatchMode = picker.MatchFuzzy
		return openModal(s, modalPalette, "palette", m), nil
	})
	h("palette.insert", u.paletteCmd)
	h("palette.backspace", u.paletteCmd)
	h("palette.close", u.paletteCmd)
	scoped("palette", picker.CmdConfirm, u.paletteCmd)
	scoped("palette", picker.CmdModeCycle, u.paletteCmd)

	h("themepicker.insert", u.themePickerCmd)
	h("themepicker.backspace", u.themePickerCmd)
	h("themepicker.close", u.themePickerCmd)
	scoped("themepicker", picker.CmdConfirm, u.themePickerCmd)
	scoped("themepicker", picker.CmdModeCycle, u.themePickerCmd)

	h("help.open", func(s core.State, _ *Page, _ core.Command) (core.State, []core.Effect) {
		return openModal(s, modalHelp, "help", 0), nil
	})
	h("help.close", func(s core.State, _ *Page, _ core.Command) (core.State, []core.Effect) {
		return closeModal(s, modalHelp), nil
	})
	h("app.close", func(s core.State, _ *Page, _ core.Command) (core.State, []core.Effect) {
		return s, []core.Effect{core.QuitEffect{}}
	})

	return e
}

func (u *UI) paletteCmd(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
	pm, ok := modalData(s, modalPalette).(*picker.Model)
	if !ok || pm == nil {
		return s, nil
	}
	m := *pm
	switch c.ID {
	case "palette.insert":
		m.AppendQuery(c.Arg("text"))
	case "palette.backspace":
		m.BackspaceQuery()
	case "palette.close":
		return closeModal(s, modalPalette), nil
	default:
		m.PageSize = max(s.Height*70/100-4, 1)
		picked, _ := m.HandleCommand(c)
		if picked != nil {
			s = closeModal(s, modalPalette)
			return s, []core.Effect{dispatch(core.Command{
				ID:     picked.ID,
				Source: "palette",
				Actor:  core.Actor{Kind: "user"},
			})}
		}
	}
	if m.FilterErr != "" {
		p.warn("regex: " + m.FilterErr)
	}
	return setModalData(s, modalPalette, &m), nil
}

func (u *UI) themePickerCmd(s core.State, p *Page, c core.Command) (core.State, []core.Effect) {
	pm, ok := modalData(s, modalThemePicker).(*picker.Model)
	if !ok || pm == nil {
		return s, nil
	}
	m := *pm
	switch c.ID {
	case "themepicker.insert":
		m.AppendQuery(c.Arg("text"))
	case "themepicker.backspace":
		m.BackspaceQuery()
	case "themepicker.close":
		return closeModal(s, modalThemePicker), nil
	default:
		m.PageSize = max(s.Height*70/100-4, 1)
		picked, _ := m.HandleCommand(c)
		if picked != nil {
			p.ActiveTheme = picked.ID
			p.note("active theme: " + picked.ID)
			return closeModal(s, modalThemePicker), nil
		}
	}
	if m.FilterErr != "" {
		p.warn("regex: " + m.FilterErr)
	}
	return setModalData(s, modalThemePicker, &m), nil
}

func (u *UI) scrollHelp(s core.State, _ *Page, c core.Command) (core.State, []core.Effect) {
	off, _ := modalData(s, modalHelp).(int)
	step := max(c.Count, 1)
	switch c.ID {
	case "motion.down":
		off += step
	case "motion.up":
		off = max(0, off-step)
	case "motion.top":
		off = 0
	case "motion.bottom":
		off = max(0, len(u.helpLines())-10)
	case "motion.page.down":
		off += 10
	case "motion.page.up":
		off = max(0, off-10)
	case "motion.half.down":
		off += 5
	case "motion.half.up":
		off = max(0, off-5)
	}
	return setModalData(s, modalHelp, off), nil
}

func sortLabel(p *Page) string {
	field, desc := p.DiagramSort, p.DiagramDesc
	if p.View == viewThemes {
		field, desc = p.ThemeSort, p.ThemeDesc
	}
	dir := "asc"
	if desc {
		dir = "desc"
	}
	return fmt.Sprintf("sort %s %s", field, dir)
}

// --- shell construction ----------------------------------------------------------

func newShell(u *UI) (*otea.Shell, tea.Cmd) {
	p := Page{
		View:         u.InitialView,
		Dir:          u.Dir,
		Previews:     map[string]string{},
		ActiveTheme:  u.InitTheme,
		ActiveFormat: u.InitFormat,
		Match:        u.Match,
		Ratio:        u.Ratio,
		Detail:       u.Detail,
		Density:      u.Density,
		DiagramSort:  "name",
		ThemeSort:    "name",
	}
	p.DiagramGrid = *table.New(diagramColumns, nil)
	p.ThemeGrid = *table.New(themeColumns, nil)
	u.loadFromDisk(&p)
	if len(u.Notes) > 0 {
		p.warn(strings.Join(u.Notes, " · "))
	}
	initial := core.NewState(core.Frame{ID: pageID, FocusID: nodeGrid, Mode: "normal", Data: p})
	sh := otea.New(newEngine(u), initial, u.view, u.theme(&p))
	sh.OnPassThrough = func(e core.PassToWidgetEffect) tea.Cmd {
		if e.Mouse == nil || e.NodeID != nodeGrid {
			return nil
		}
		id := map[string]string{"wheeldown": "motion.down", "wheelup": "motion.up"}[e.Mouse.Button]
		if id == "" {
			return nil
		}
		return func() tea.Msg { return core.CommandEvent{Command: core.Command{ID: id, Count: 3, Source: "mouse"}} }
	}
	sh.OnCustom = func(e core.CustomEffect) tea.Cmd {
		switch d := e.Data.(type) {
		case core.Command:
			if e.Kind == "dispatch" {
				return func() tea.Msg { return core.CommandEvent{Command: d} }
			}
		case ui.Theme:
			sh.Theme = d
		case renderTask:
			if e.Kind == "render" {
				return func() tea.Msg {
					var rr renderResult
					if d.Kind == "wrap" {
						rr.Res, rr.Err = u.App.Wrap(WrapOptions{Input: d.Input, Padding: 40, Force: true})
					} else {
						o := DefaultConvert()
						o.Input = d.Input
						o.Theme = d.Theme
						o.Format = d.Format
						o.Force = true
						rr.Res, _, rr.Err = u.App.Convert(context.Background(), o)
					}
					return core.CommandEvent{Command: core.Command{
						ID:     "render.done",
						Args:   map[string]any{"result": rr},
						Source: "render",
						Actor:  core.Actor{Kind: "system"},
					}}
				}
			}
		}
		return nil
	}
	return sh, nil
}

type startup struct {
	*otea.Shell
	cmd tea.Cmd
}

func (s startup) Init() tea.Cmd { return s.cmd }

func runTUI(ctx context.Context, a *App, cfg UIConfig) error {
	sh, cmd := newShell(newUI(a, cfg))
	_, err := tea.NewProgram(startup{sh, cmd}, tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}
