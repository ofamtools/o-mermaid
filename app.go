package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ofam.dev/o-mermaid/renderer"
	"ofam.dev/oden"
)

// Version is the application and catalog version.
const Version = "0.2.0"

// Namespace is the singular namespace o-mermaid declares.
const Namespace = "mermaid"

// App holds o-mermaid's runtime dependencies shared by the CLI and the TUI.
type App struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Dir            string
}

// NewApp constructs an App with the provided streams.
func NewApp(stdin io.Reader, stdout, stderr io.Writer) *App {
	if stdin == nil {
		stdin = os.Stdin
	}
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	return &App{
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
	}
}

// ThemeInfo describes one embedded Beautiful Mermaid theme.
type ThemeInfo struct {
	Name   string            `json:"name"`
	BG     string            `json:"bg"`
	FG     string            `json:"fg"`
	Line   string            `json:"line,omitempty"`
	Accent string            `json:"accent,omitempty"`
	Muted  string            `json:"muted,omitempty"`
	Colors map[string]string `json:"colors"`
}

// DiagramInfo describes a Mermaid or SVG diagram file discovered in a directory.
type DiagramInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	RelPath string    `json:"relPath"`
	Kind    string    `json:"kind"` // "mmd" or "svg"
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Preview string    `json:"preview,omitempty"`
}

func listThemes() []ThemeInfo {
	raw := renderer.Themes()
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ThemeInfo, len(names))
	for i, name := range names {
		c := raw[name]
		out[i] = ThemeInfo{
			Name:   name,
			BG:     c["bg"],
			FG:     c["fg"],
			Line:   c["line"],
			Accent: c["accent"],
			Muted:  c["muted"],
			Colors: c,
		}
	}
	return out
}

func findTheme(name string) (ThemeInfo, error) {
	raw := renderer.Themes()
	c, ok := raw[name]
	if !ok {
		return ThemeInfo{}, fmt.Errorf("unknown theme %q; run theme list", name)
	}
	return ThemeInfo{
		Name:   name,
		BG:     c["bg"],
		FG:     c["fg"],
		Line:   c["line"],
		Accent: c["accent"],
		Muted:  c["muted"],
		Colors: c,
	}, nil
}

func themeCandidates(themes []ThemeInfo) []oden.Candidate {
	out := make([]oden.Candidate, 0, len(themes))
	for _, th := range themes {
		sub := fmt.Sprintf("bg %s · fg %s", th.BG, th.FG)
		if th.Accent != "" {
			sub += " · accent " + th.Accent
		}
		out = append(out, oden.Candidate{
			ID:       th.Name,
			Title:    th.Name,
			Subtitle: sub,
			Data:     th,
		})
	}
	return out
}

func (a *App) workDir() string {
	if a.Dir != "" {
		return a.Dir
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd
	}
	return "."
}

// scanDiagrams walks root (up to depth 3, skipping hidden/vendor/node_modules)
// and returns discovered .mmd, .mermaid, and .svg diagram files.
func scanDiagrams(root string) []DiagramInfo {
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	var out []DiagramInfo
	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			rel = d.Name()
		}
		if d.IsDir() {
			if path == absRoot {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "dist" {
				return filepath.SkipDir
			}
			if strings.Count(rel, string(filepath.Separator)) >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		var kind string
		switch ext {
		case ".mmd", ".mermaid":
			kind = "mmd"
		case ".svg":
			kind = "svg"
		default:
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		out = append(out, DiagramInfo{
			Name:    strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())),
			Path:    path,
			RelPath: rel,
			Kind:    kind,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].RelPath < out[j].RelPath
	})
	return out
}

func readDiagramPreview(path string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 8192
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)))
	if err != nil {
		return ""
	}
	return string(b)
}

func humanBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
