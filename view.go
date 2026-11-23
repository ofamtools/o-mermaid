package main

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/ochazuke/core"
	"ofam.dev/ochazuke/ui"
	"ofam.dev/ochazuke/widgets/markdown"
	"ofam.dev/ochazuke/widgets/picker"
	"ofam.dev/ochazuke/widgets/table"
)

type geom struct {
	tableW, tableH, rows int
	side                 bool
}

func (u *UI) geometry(p *Page, w, h int) geom {
	if w <= 0 || h <= 0 {
		w, h = 120, 30
	}
	body := h - 3
	if p.Typing {
		body--
	}
	body = max(body, 3)
	g := geom{tableW: w, tableH: body}
	if p.Detail {
		if w >= u.StackW {
			g.side = true
			g.tableW = int(math.Round(float64(max(0, w-1)) * p.Ratio))
		} else {
			g.tableH = int(math.Round(float64(max(0, body-1)) * p.Ratio))
		}
	}
	g.rows = max(g.tableH-2, 1)
	return g
}

func textNode(t, tone string) ui.ViewNode {
	return ui.ViewNode{Kind: ui.KindText, Tone: tone, Props: map[string]any{"text": t}}
}

func clip(s string, w int) string {
	if r := []rune(s); w > 1 && len(r) > w {
		return string(r[:w-1]) + "…"
	}
	return s
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func (u *UI) view(s core.State) ui.ViewNode {
	p := pageOf(s)
	w := s.Width
	if w <= 0 {
		w = 120
	}
	g := u.geometry(&p, s.Width, s.Height)

	var grid table.Model
	var sortField string
	var sortDesc bool
	var baseCols []table.Column
	var listTitle string
	if p.View == viewThemes {
		grid = p.ThemeGrid.Copy()
		sortField, sortDesc = p.ThemeSort, p.ThemeDesc
		baseCols = themeColumns
		listTitle = fmt.Sprintf("Themes %d", len(p.Themes))
	} else {
		grid = p.DiagramGrid.Copy()
		sortField, sortDesc = p.DiagramSort, p.DiagramDesc
		baseCols = diagramColumns
		listTitle = fmt.Sprintf("Diagrams %d", len(p.Diagrams))
	}
	grid.PageSize = g.rows
	grid.Columns = make([]table.Column, len(baseCols))
	for i, c := range baseCols {
		if c.Key == sortField {
			if sortDesc {
				c.Title += " ▼"
			} else {
				c.Title += " ▲"
			}
		}
		grid.Columns[i] = c
	}

	body := grid.View(nodeGrid)
	body.Title = listTitle
	if p.Detail {
		split := ui.ViewNode{ID: "body", Kind: ui.KindSplit, Ratio: p.Ratio, Gap: 1, Props: map[string]any{"axis": "horizontal"}}
		if !g.side {
			split.Props["axis"] = "vertical"
		}
		split.Children = []ui.ViewNode{body, u.detailNode(&p, &grid)}
		body = split
	}

	children := []ui.ViewNode{u.titleLine(&p, w), body}
	if p.Typing {
		children = append(children, p.inputNode())
	}
	children = append(children, p.infoLine(s, &grid, w), statusLine(&p, w))

	root := ui.ViewNode{ID: "root", Kind: ui.KindVStack, Children: []ui.ViewNode{
		{ID: "page", Kind: ui.KindVStack, Scope: "grid", Children: children},
	}}
	for _, m := range s.Modals {
		root.Children = append(root.Children, u.modalView(s, m))
	}
	return root
}

func (u *UI) titleLine(p *Page, w int) ui.ViewNode {
	tabLabel := "[1 Diagrams]  2 Themes"
	if p.View == viewThemes {
		tabLabel = " 1 Diagrams  [2 Themes]"
	}
	parts := []string{
		" o-mermaid",
		tabLabel,
		fmt.Sprintf("%d diagrams", len(p.Diagrams)),
		fmt.Sprintf("%d themes", len(p.Themes)),
		fmt.Sprintf("theme:%s", p.ActiveTheme),
		fmt.Sprintf("fmt:%s", p.ActiveFormat),
	}
	if p.Rendering {
		parts = append(parts, "rendering…")
	}
	parts = append(parts, tildePath(p.Dir))
	return textNode(clip(strings.Join(parts, " · "), w), "title")
}

func (p *Page) inputNode() ui.ViewNode {
	line := p.QueryLine
	line.Sync(p.Query)
	return ui.ViewNode{
		ID:        nodeFilter,
		Kind:      ui.KindInput,
		Focusable: true,
		Title:     "/ filter [" + string(p.Match) + "]",
		Props: map[string]any{
			"value":       p.Query,
			"cursor":      line.Cursor,
			"placeholder": "type to filter · enter keeps · esc clears · tab match mode · ctrl+a/e/w/u edit",
		},
	}
}

func (p *Page) infoLine(s core.State, grid *table.Model, w int) ui.ViewNode {
	var parts []string
	items := grid.Items()
	total := len(p.Diagrams)
	if p.View == viewThemes {
		total = len(p.Themes)
	}
	pos := "no rows"
	if len(items) > 0 {
		pos = fmt.Sprintf("row %d/%d", grid.SelectedIdx+1, len(items))
	}
	if len(grid.Rows) != total {
		pos += fmt.Sprintf(" (%d of %d match)", len(grid.Rows), total)
	}
	parts = append(parts, pos, sortLabel(p))
	tone := "muted"
	if p.Query != "" || p.Typing {
		parts = append(parts, fmt.Sprintf("filter %s %q", p.Match, p.Query))
	}
	if p.FilterErr != "" {
		parts = append(parts, "regex error: "+p.FilterErr)
		tone = "error"
	}
	if grid.GroupField != "" {
		parts = append(parts, "grouped by "+grid.GroupField)
	}
	if in := s.Input; in.Count != nil || len(in.Prefix) > 0 {
		pre := strings.Join(in.Prefix, " ")
		if in.Count != nil {
			pre = strconv.Itoa(*in.Count) + " " + pre
		}
		parts = append(parts, "pending "+strings.TrimSpace(pre))
	}
	return textNode(clip(" "+strings.Join(parts, " · "), w), tone)
}

func statusLine(p *Page, w int) ui.ViewNode {
	if p.Banner != "" {
		return textNode(clip(" "+strings.ReplaceAll(p.Banner, "\n", " "), w), p.Tone)
	}
	hint := " ? help · : commands · tab view · / filter · t theme · f format · c convert · w wrap · o/O sort · g b group · R reload · q quit"
	return textNode(clip(hint, w), "muted")
}

func (u *UI) detailNode(p *Page, grid *table.Model) ui.ViewNode {
	title := "Preview"
	it, ok := grid.Focused()
	var mdSource string
	switch {
	case !ok && p.View == viewDiagrams:
		mdSource = "No `.mmd`, `.mermaid`, or `.svg` files found in this directory.\n\nPress `2` or `tab` to explore themes, or run:\n\n```sh\no-mermaid svg --code \"graph TD; A-->B\" --output diagram.svg\n```"
	case !ok:
		mdSource = "No themes match the current filter."
	case it.Header:
		title = "Group"
		mdSource = fmt.Sprintf("### %s = %s\n\n%d item(s) · `z a` folds/expands group", grid.GroupField, it.Group, it.Count)
	case p.View == viewThemes:
		if th, found := p.focusedTheme(); found {
			title = "Theme · " + th.Name
			mdSource = themeDetailMarkdown(th, p.ActiveTheme)
		}
	default:
		if d, found := p.focusedDiagram(); found {
			title = "Diagram · " + d.Name
			mdSource = diagramDetailMarkdown(d, p)
		}
	}

	md := markdown.New(title, mdSource)
	md.Offset = p.DetailOff
	mdNode := ui.ViewNode{
		ID:    detailText,
		Kind:  ui.KindMarkdown,
		Props: map[string]any{"markdown": window(md.Source, p.DetailOff)},
	}
	tail := textNode(" ", "text")
	tail.ID = detailTail
	return ui.ViewNode{
		ID:    "detail",
		Kind:  ui.KindPanel,
		Title: title,
		Children: []ui.ViewNode{
			{ID: "detail.scroll", Kind: ui.KindScroll, Props: map[string]any{"offset": p.DetailOff}, Children: []ui.ViewNode{mdNode, tail}},
		},
	}
}

func diagramDetailMarkdown(d DiagramInfo, p *Page) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\n", d.Name)
	fmt.Fprintf(&b, "- **file**: `%s`\n", d.RelPath)
	fmt.Fprintf(&b, "- **kind**: `%s` · **size**: %s\n", d.Kind, humanBytes(d.Size))
	if d.Kind == "mmd" {
		fmt.Fprintf(&b, "- **target**: `%s` with theme `%s` (press `c` to convert, `t` to change theme, `f` to cycle format)\n", p.ActiveFormat, p.ActiveTheme)
		fmt.Fprintf(&b, "- **cli**: `o-mermaid %s %s --theme %s`\n", p.ActiveFormat, d.RelPath, p.ActiveTheme)
	} else {
		fmt.Fprintf(&b, "- **action**: press `w` to wrap SVG in screenshot-ready HTML\n")
		fmt.Fprintf(&b, "- **cli**: `o-mermaid wrap %s`\n", d.RelPath)
	}
	if src := strings.TrimSpace(p.Previews[d.Path]); src != "" {
		lang := "mermaid"
		if d.Kind == "svg" {
			lang = "xml"
		}
		fmt.Fprintf(&b, "\n### Source\n\n```%s\n%s\n```\n", lang, src)
	}
	return strings.TrimRight(b.String(), "\n")
}

func themeDetailMarkdown(th ThemeInfo, activeTheme string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\n", th.Name)
	if th.Name == activeTheme {
		b.WriteString("_active conversion theme_\n\n")
	} else {
		b.WriteString("_press `u` to set as active conversion theme_\n\n")
	}
	b.WriteString("| Token | Value |\n|---|---|\n")
	for _, k := range []string{"bg", "fg", "line", "accent", "muted"} {
		if v := th.Colors[k]; v != "" {
			fmt.Fprintf(&b, "| %s | `%s` |\n", k, v)
		}
	}
	b.WriteString("\n### Example CLI\n\n```sh\n")
	fmt.Fprintf(&b, "o-mermaid svg diagram.mmd --theme %s\n", th.Name)
	fmt.Fprintf(&b, "o-mermaid png diagram.mmd --theme %s --padding 40\n", th.Name)
	b.WriteString("```\n")
	return strings.TrimRight(b.String(), "\n")
}

func window(textBody string, off int) string {
	lines := strings.Split(textBody, "\n")
	off = min(max(off, 0), len(lines))
	return strings.Join(lines[off:], "\n")
}

func (u *UI) modalView(_ core.State, f core.Frame) ui.ViewNode {
	switch f.ID {
	case modalPalette:
		m, _ := f.Data.(*picker.Model)
		if m == nil {
			break
		}
		return ui.ViewNode{
			ID: "palette.overlay", Kind: ui.KindOverlay, Scope: "palette",
			Title: "Command palette · " + string(m.MatchMode),
			Props: map[string]any{"widthPct": 70, "heightPct": 70},
			Children: []ui.ViewNode{
				m.View(modalPalette),
				textNode("enter runs · esc closes · tab match mode · ↑↓ move · ctrl+a/e/w/u edit", "muted"),
			},
		}
	case modalThemePicker:
		m, _ := f.Data.(*picker.Model)
		if m == nil {
			break
		}
		return ui.ViewNode{
			ID: "themepicker.overlay", Kind: ui.KindOverlay, Scope: "themepicker",
			Title: "Pick Mermaid theme · " + string(m.MatchMode),
			Props: map[string]any{"widthPct": 65, "heightPct": 70},
			Children: []ui.ViewNode{
				m.View(modalThemePicker),
				textNode("enter selects · esc closes · tab match mode · ↑↓ move · ctrl+a/e/w/u edit", "muted"),
			},
		}
	case modalHelp:
		off, _ := f.Data.(int)
		return ui.ViewNode{
			ID: modalHelp, Kind: ui.KindOverlay, Scope: "help", Focusable: true,
			Title:    "Help · active key bindings",
			Props:    map[string]any{"widthPct": 80, "heightPct": 85},
			Children: []ui.ViewNode{textNode(window(strings.Join(u.helpLines(), "\n"), off), "text")},
		}
	}
	return textNode("", "muted")
}

// --- help generation -------------------------------------------------------------

func keysByCommand(u *UI, mode string) map[string][]string {
	out := map[string][]string{}
	for _, bd := range u.Bindings {
		if bd.Mode != mode || bd.Hidden || bd.Unbind || len(bd.Keys) == 0 {
			continue
		}
		k := strings.Join(bd.Keys, " ")
		if !slices.Contains(out[bd.Command], k) {
			out[bd.Command] = append(out[bd.Command], k)
		}
	}
	return out
}

func (u *UI) helpLines() []string {
	desc := map[string]string{}
	for _, sp := range u.Specs {
		desc[sp.ID] = sp.Description
	}
	keys := keysByCommand(u, "normal")
	var lines []string
	lines = append(lines, "o-mermaid — active key bindings (j/k scroll · esc/q/? close)", "")
	for _, sp := range u.Specs {
		if !sp.HasTag("user") {
			continue
		}
		ks := strings.Join(keys[sp.ID], ", ")
		lines = append(lines, fmt.Sprintf("  %-14s  %-22s  %s", ks, sp.ID, desc[sp.ID]))
	}
	lines = append(lines, "", "Text / Filter / Picker Readline keys:",
		"  ctrl+a / ctrl+e   line start / end",
		"  alt+b  / alt+f    word left / right",
		"  ctrl+w / ctrl+u   kill word / line backward",
		"  ctrl+k / ctrl+y   kill line forward / yank")
	return lines
}
