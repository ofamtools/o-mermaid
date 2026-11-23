package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"ofam.dev/ochazuke/cli"
	"ofam.dev/ochazuke/core"
	"ofam.dev/oden"
)

// RunCLI builds the uniform Ochazuke v2 / Oden v2 CLI app and executes args.
func (a *App) RunCLI(ctx context.Context, args []string) error {
	app := a.newOdenApp(args)
	return app.Run(ctx)
}

func (a *App) newOdenApp(args []string) *oden.App {
	info := cli.AppInfo{
		Name:         "o-mermaid",
		Version:      Version,
		Summary:      "Convert Mermaid diagrams to SVG, PNG, and HTML and explore diagrams & themes",
		Modes:        func() []core.Mode { return modes },
		Bindings:     func() []core.Binding { return defaultBindings() },
		Specs:        func() []core.CommandSpec { return commandSpecs() },
		ExportConfig: a.exportConfig,
		RunTUI:       a.runTUIFromCLI,
		RunSmoke:     runSmoke,
		Manifest:     mermaidManifest(),
		Capabilities: &oden.Capabilities{
			Name:         "o-mermaid",
			Version:      Version,
			Summary:      "Mermaid diagram renderer (SVG, PNG, HTML) and theme/diagram explorer",
			Capabilities: []string{"query", "catalog", "tui"},
		},
		Query: a.mermaidQuery,
	}

	app := cli.NewApp(info, args, oden.WithStdio(a.Stdin, a.Stdout, a.Stderr))

	app.Add(
		a.cmdTheme(),
		a.cmdThemes(),
		a.cmdDiagram(),
		a.cmdConvert("convert", "", "render Mermaid source to svg, png, or html"),
		a.cmdConvert("svg", "svg", "render Mermaid source to SVG"),
		a.cmdConvert("png", "png", "render Mermaid source to PNG"),
		a.cmdConvert("html", "html", "render Mermaid source to screenshot-ready HTML"),
		a.cmdWrap(),
		a.cmdPick(),
		a.cmdTUI(),
	)

	app.HelpText = `o-mermaid — Mermaid diagram renderer (SVG, PNG, HTML) and theme/diagram explorer

Usage:
  o-mermaid [tui] [--dir PATH] [--theme NAME] [--view diagrams|themes] [--smoke]
  o-mermaid theme list | show NAME [--json]
  o-mermaid themes [--json]
  o-mermaid diagram list [--dir PATH] [--json]
  o-mermaid diagram convert|svg|png|html [INPUT.mmd] [--code SRC] [--output PATH|-] [--theme NAME] [--format svg|png|html]
  o-mermaid diagram wrap [INPUT.svg] [--output PATH] [--background COLOR] [--padding N] [--force]
  o-mermaid convert|svg|png|html|wrap ...     (shorthand aliases)
  o-mermaid pick [--kind file|dir|any] [--path PATH]
  o-mermaid catalog | query | capabilities | binding | inspect | config | version | smoke
`
	return app
}

// --- extension protocol: manifest + query + config export -------------------------

func mermaidManifest() *oden.ExtManifest {
	return &oden.ExtManifest{
		Name:    "o-mermaid",
		Version: Version,
		Schemas: []oden.ExtSchema{
			{
				Kind:           "mermaid.diagram",
				Title:          "Diagram",
				Plural:         "Diagrams",
				DefaultColumns: []string{"name", "kind", "size", "path"},
				SummaryField:   "name",
				UniqueFields:   []string{"path"},
				Fields: []oden.ExtField{
					{Name: "name", Type: "string", Required: true, Description: "Diagram stem name"},
					{Name: "kind", Type: "string", Description: "File kind: mmd or svg"},
					{Name: "size", Type: "int", Description: "File size in bytes"},
					{Name: "path", Type: "string", Required: true, Description: "Relative path from workspace directory"},
				},
			},
			{
				Kind:           "mermaid.theme",
				Title:          "Theme",
				Plural:         "Themes",
				DefaultColumns: []string{"name", "bg", "fg", "accent", "line", "muted"},
				SummaryField:   "name",
				UniqueFields:   []string{"name"},
				Fields: []oden.ExtField{
					{Name: "name", Type: "string", Required: true, Description: "Theme name accepted by --theme"},
					{Name: "bg", Type: "string", Description: "Background hex color"},
					{Name: "fg", Type: "string", Description: "Foreground hex color"},
					{Name: "line", Type: "string", Description: "Edge/line hex color"},
					{Name: "accent", Type: "string", Description: "Accent hex color"},
					{Name: "muted", Type: "string", Description: "Muted hex color"},
					{Name: "tone", Type: "string", Description: "Computed dark or light tone"},
				},
			},
		},
		Commands: []oden.ExtCommand{
			{ID: "mermaid.theme.list", Description: "List embedded Beautiful Mermaid themes", Tags: []string{"read"}},
			{ID: "mermaid.theme.show", Description: "Show color tokens for one theme", Tags: []string{"read"}},
			{ID: "mermaid.diagram.list", Description: "List .mmd/.mermaid/.svg diagrams in workspace", Tags: []string{"read"}},
			{ID: "mermaid.diagram.convert", Description: "Render Mermaid source to SVG, PNG, or HTML", Tags: []string{"write"}},
			{ID: "mermaid.diagram.wrap", Description: "Wrap an SVG file in screenshot-ready HTML", Tags: []string{"write"}},
		},
	}
}

func (a *App) mermaidQuery(_ context.Context, kind string, args []string) (oden.ExtQueryResult, error) {
	needle := strings.ToLower(strings.TrimSpace(strings.Join(args, " ")))
	matches := func(hay ...string) bool {
		if needle == "" {
			return true
		}
		for _, h := range hay {
			if strings.Contains(strings.ToLower(h), needle) {
				return true
			}
		}
		return false
	}

	switch kind {
	case "", "mermaid.theme", "theme":
		themes := listThemes()
		items := make([]oden.ExtRecord, 0, len(themes))
		for _, th := range themes {
			tone := themeToneLabel(th.BG)
			if !matches(th.Name, th.BG, th.FG, th.Accent, th.Line, th.Muted, tone) {
				continue
			}
			items = append(items, oden.ExtRecord{
				Kind: "mermaid.theme",
				ID:   th.Name,
				Fields: map[string]any{
					"name":   th.Name,
					"bg":     th.BG,
					"fg":     th.FG,
					"line":   th.Line,
					"accent": th.Accent,
					"muted":  th.Muted,
					"tone":   tone,
				},
			})
		}
		return oden.ExtQueryResult{Items: items, Total: len(items)}, nil

	case "mermaid.diagram", "diagram":
		diagrams := scanDiagrams(a.workDir())
		items := make([]oden.ExtRecord, 0, len(diagrams))
		for _, d := range diagrams {
			if !matches(d.Name, d.Kind, d.RelPath) {
				continue
			}
			items = append(items, oden.ExtRecord{
				Kind: "mermaid.diagram",
				ID:   d.RelPath,
				Fields: map[string]any{
					"name": d.Name,
					"kind": d.Kind,
					"size": d.Size,
					"path": d.RelPath,
				},
			})
		}
		return oden.ExtQueryResult{Items: items, Total: len(items)}, nil

	default:
		return oden.ExtQueryResult{}, fmt.Errorf("unknown kind %q (expected mermaid.diagram or mermaid.theme)", kind)
	}
}

func (a *App) exportConfig(jsonl bool) ([]byte, error) {
	cfg := map[string]any{
		"name":     "o-mermaid",
		"version":  Version,
		"formats":  Formats,
		"themes":   len(listThemes()),
		"settings": defaultSettings,
	}
	if jsonl {
		var b strings.Builder
		for _, k := range []string{"name", "version", "formats", "themes", "settings"} {
			line, err := json.Marshal(map[string]any{"key": k, "value": cfg[k]})
			if err != nil {
				return nil, err
			}
			b.Write(line)
			b.WriteByte('\n')
		}
		return []byte(b.String()), nil
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// --- theme commands --------------------------------------------------------------

func (a *App) cmdTheme() oden.Command {
	return oden.Command{
		Name:    "theme",
		Summary: "inspect embedded Beautiful Mermaid themes",
		Children: []oden.Command{
			{
				Name:    "list",
				Aliases: []string{"ls"},
				Summary: "list available themes and their colors",
				Usage:   "[--json|--format json|table]",
				Handle:  a.handleThemeList,
			},
			{
				Name:    "show",
				Aliases: []string{"get"},
				Summary: "show colors for one theme",
				Usage:   "<name> [--json|--format json|table]",
				Handle:  a.handleThemeShow,
			},
		},
	}
}

func (a *App) cmdThemes() oden.Command {
	return oden.Command{
		Name:    "themes",
		Summary: "list available themes and their colors",
		Usage:   "[--json|--format json|table]",
		Handle:  a.handleThemeList,
	}
}

func (a *App) handleThemeList(c *oden.Ctx) error {
	p, err := c.Parse(nil)
	if err != nil {
		return err
	}
	themes := listThemes()
	if p.Format() == "json" {
		return c.WriteJSON(themes)
	}
	rows := make([][]string, 0, len(themes))
	for _, th := range themes {
		rows = append(rows, []string{th.Name, th.BG, th.FG, th.Accent, themeToneLabel(th.BG)})
	}
	return c.WriteTable([]string{"theme", "bg", "fg", "accent", "tone"}, rows)
}

func (a *App) handleThemeShow(c *oden.Ctx) error {
	p, err := c.Parse(nil)
	if err != nil {
		return err
	}
	query := p.Arg(0, "")
	th, err := findTheme(query)
	if err != nil {
		themes := listThemes()
		cand, rerr := c.Resolve(query, themeCandidates(themes), "theme")
		if rerr != nil {
			return err
		}
		th = cand.Data.(ThemeInfo)
	}
	if p.Format() == "json" {
		return c.WriteJSON(th)
	}
	rows := [][]string{
		{"name", th.Name},
		{"bg", th.BG},
		{"fg", th.FG},
		{"tone", themeToneLabel(th.BG)},
	}
	if th.Line != "" {
		rows = append(rows, []string{"line", th.Line})
	}
	if th.Accent != "" {
		rows = append(rows, []string{"accent", th.Accent})
	}
	if th.Muted != "" {
		rows = append(rows, []string{"muted", th.Muted})
	}
	return c.WriteTable([]string{"token", "value"}, rows)
}

// --- diagram commands ------------------------------------------------------------

func (a *App) cmdDiagram() oden.Command {
	return oden.Command{
		Name:    "diagram",
		Summary: "list, convert, and wrap Mermaid diagrams",
		Children: []oden.Command{
			a.cmdDiagramList(),
			a.cmdConvert("convert", "", "render Mermaid source to svg, png, or html"),
			a.cmdConvert("svg", "svg", "render Mermaid source to SVG"),
			a.cmdConvert("png", "png", "render Mermaid source to PNG"),
			a.cmdConvert("html", "html", "render Mermaid source to screenshot-ready HTML"),
			a.cmdWrap(),
		},
	}
}

func (a *App) cmdDiagramList() oden.Command {
	params := []oden.Parameter{
		{Name: "dir", Type: "string", Description: "Directory to scan for .mmd/.mermaid/.svg files (default: cwd)"},
	}
	return oden.Command{
		Name:       "list",
		Aliases:    []string{"ls"},
		Summary:    "list discovered diagram files in a directory",
		Usage:      "[--dir PATH] [--json|--format json|table]",
		Parameters: params,
		Handle: func(c *oden.Ctx) error {
			p, err := c.Parse(params)
			if err != nil {
				return err
			}
			dir := p.String("dir")
			if dir == "" {
				dir = a.workDir()
			}
			diagrams := scanDiagrams(dir)
			if p.Format() == "json" {
				return c.WriteJSON(diagrams)
			}
			rows := make([][]string, 0, len(diagrams))
			for _, d := range diagrams {
				rows = append(rows, []string{d.Name, d.Kind, humanBytes(d.Size), d.RelPath})
			}
			return c.WriteTable([]string{"diagram", "kind", "size", "path"}, rows)
		},
	}
}

func convertParams(includeFormat bool) []oden.Parameter {
	params := []oden.Parameter{
		{Name: "input", Type: "string", Description: "Mermaid input file (- reads stdin)"},
		{Name: "code", Type: "string", Description: "Inline Mermaid source, instead of a file"},
		{Name: "output", Short: "o", Type: "string", Description: "Output path, existing folder, or - for stdout"},
		{Name: "theme", Short: "t", Type: "string", Description: "Theme name (see theme list; default default)"},
		{Name: "chrome", Type: "string", Description: "Chrome or Chromium executable path"},
		{Name: "background", Type: "string", Description: "HTML or PNG background color"},
		{Name: "padding", Type: "int", Description: "HTML and PNG padding in pixels (default 40)"},
		{Name: "force", Short: "f", Type: "bool", Description: "Overwrite an existing output file"},
		{Name: "timeout", Type: "string", Description: "Render timeout duration (default 1m)"},
	}
	if includeFormat {
		params = append(params, oden.Parameter{
			Name:        "format",
			Type:        "string",
			Description: "Output diagram format: svg (default), png, or html",
		})
	}
	return params
}

func (a *App) cmdConvert(name, fixedFormat, summary string) oden.Command {
	params := convertParams(fixedFormat == "")
	usage := "[INPUT.mmd] [--code SRC] [--output PATH|-] [--theme NAME]"
	if fixedFormat == "" {
		usage += " [--format svg|png|html]"
	}
	return oden.Command{
		Name:       name,
		Summary:    summary,
		Usage:      usage,
		Parameters: params,
		Handle: func(c *oden.Ctx) error {
			p, err := c.Parse(params)
			if err != nil {
				return err
			}
			o := DefaultConvert()
			if fixedFormat != "" {
				o.Format = fixedFormat
			} else if p.Has("format") {
				o.Format = p.String("format")
			}
			o.Input = p.String("input")
			if o.Input == "" {
				o.Input = p.Arg(0, "")
			}
			o.Code = p.String("code")
			o.Output = p.String("output")
			if p.Has("theme") {
				o.Theme = p.String("theme")
			}
			o.Chrome = p.String("chrome")
			o.Background = p.String("background")
			if p.Has("padding") {
				o.Padding = p.Int("padding")
			}
			o.Force = p.Bool("force")
			if p.Has("timeout") {
				d, err := time.ParseDuration(p.String("timeout"))
				if err != nil {
					return err
				}
				o.Timeout = d
			}
			res, data, err := a.Convert(c.Context, o)
			if err != nil {
				return err
			}
			if data != nil {
				_, err = c.Stdout.Write(data)
				return err
			}
			if p.Bool("json") || (fixedFormat != "" && p.Format() == "json") {
				return c.WriteJSON(res)
			}
			return c.WriteTable([]string{"path", "format", "bytes"}, [][]string{
				{res.Path, res.Format, fmt.Sprintf("%d", res.Bytes)},
			})
		},
	}
}

func (a *App) cmdWrap() oden.Command {
	params := []oden.Parameter{
		{Name: "input", Type: "string", Description: "Input SVG file"},
		{Name: "svg", Type: "string", Description: "Alias for --input"},
		{Name: "output", Short: "o", Type: "string", Description: "Output HTML path or existing folder"},
		{Name: "background", Type: "string", Description: "Page background color (default: SVG's)"},
		{Name: "padding", Type: "int", Description: "Padding in pixels (default 40)"},
		{Name: "force", Short: "f", Type: "bool", Description: "Overwrite an existing output file"},
	}
	return oden.Command{
		Name:       "wrap",
		Summary:    "wrap an existing SVG file in screenshot-ready HTML",
		Usage:      "[INPUT.svg] [--output PATH] [--background COLOR] [--padding N] [--force]",
		Parameters: params,
		Handle: func(c *oden.Ctx) error {
			p, err := c.Parse(params)
			if err != nil {
				return err
			}
			o := WrapOptions{
				Input:      p.String("input"),
				Output:     p.String("output"),
				Background: p.String("background"),
				Padding:    40,
				Force:      p.Bool("force"),
			}
			if o.Input == "" {
				o.Input = p.String("svg")
			}
			if o.Input == "" {
				o.Input = p.Arg(0, "")
			}
			if p.Has("padding") {
				o.Padding = p.Int("padding")
			}
			res, err := a.Wrap(o)
			if err != nil {
				return err
			}
			if p.Format() == "json" {
				return c.WriteJSON(res)
			}
			return c.WriteTable([]string{"path", "format", "bytes"}, [][]string{
				{res.Path, res.Format, fmt.Sprintf("%d", res.Bytes)},
			})
		},
	}
}

// --- pick & TUI commands ---------------------------------------------------------

func (a *App) cmdPick() oden.Command {
	params := []oden.Parameter{
		{Name: "kind", Type: "string", Description: "Entry kind to pick: file (default), dir, or any"},
		{Name: "path", Type: "string", Description: "Initial directory or path"},
	}
	return oden.Command{
		Name:       "pick",
		Summary:    "choose a file or folder with Ochazuke pathpicker and print its path",
		Usage:      "[--kind file|dir|any] [--path PATH]",
		Parameters: params,
		Handle: func(c *oden.Ctx) error {
			p, err := c.Parse(params)
			if err != nil {
				return err
			}
			kind := p.String("kind")
			if kind == "" {
				kind = "file"
			}
			return runPick(c.Context, p.String("path"), kind, c.Stdout)
		},
	}
}

func (a *App) cmdTUI() oden.Command {
	params := []oden.Parameter{
		{Name: "dir", Type: "string", Description: "Workspace directory to scan for diagrams"},
		{Name: "theme", Type: "string", Description: "Initial active Mermaid theme"},
		{Name: "view", Type: "string", Description: "Initial view: diagrams or themes"},
		{Name: "format", Type: "string", Description: "Initial output format: svg, png, or html"},
	}
	return oden.Command{
		Name:       "tui",
		Summary:    "launch the interactive Mermaid diagram & theme explorer TUI",
		Usage:      "[--dir PATH] [--theme NAME] [--view diagrams|themes] [--format svg|png|html]",
		Parameters: params,
		Handle: func(c *oden.Ctx) error {
			p, err := c.Parse(params)
			if err != nil {
				return err
			}
			return runTUI(c.Context, a, UIConfig{
				Dir:    p.String("dir"),
				Theme:  p.String("theme"),
				View:   p.String("view"),
				Format: p.String("format"),
			})
		},
	}
}

func (a *App) runTUIFromCLI(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("o-mermaid", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "workspace directory")
	theme := fs.String("theme", "", "initial theme")
	view := fs.String("view", "", "initial view (diagrams|themes)")
	format := fs.String("format", "", "initial format (svg|png|html)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return runTUI(ctx, a, UIConfig{
		Dir:    *dir,
		Theme:  *theme,
		View:   *view,
		Format: *format,
	})
}
