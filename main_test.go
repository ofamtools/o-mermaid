package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/ochazuke/widgets/pathpicker"
	"ofam.dev/oden"
)

// run is one o-mermaid invocation with empty standard input; its output is
// discarded.
func run(args []string) error {
	return Main(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard)
}

func TestWrapAndOverwriteProtection(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "a&b.svg")
	output := filepath.Join(dir, "a&b.html")
	svg := `<svg xmlns="http://www.w3.org/2000/svg" style="--bg:#282a36"><text>Hello</text></svg>`
	if err := os.WriteFile(input, []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"wrap", input, "--output", dir, "--padding", "0"}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	document, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<title>a&amp;b</title>", "padding:0px", "background:#282a36", base64.StdEncoding.EncodeToString([]byte(svg))} {
		if !strings.Contains(string(document), want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if err := run(args); err == nil {
		t.Fatal("overwrote output without --force")
	}
	if err := run(append(args, "--force")); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"wrap", input, "--output", input, "--force"}); err == nil {
		t.Fatal("allowed overwriting input")
	}
	alias := filepath.Join(dir, "alias.html")
	if err := os.Symlink(input, alias); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"wrap", input, "--output", alias, "--force"}); err == nil {
		t.Fatal("allowed overwriting input through symlink")
	}
	after, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != svg {
		t.Fatalf("input changed: %s", after)
	}
}

func TestThemeWordsAndFormatAliases(t *testing.T) {
	var out bytes.Buffer
	if err := Main(context.Background(), []string{"themes", "--json"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var themes []ThemeInfo
	if err := json.Unmarshal(out.Bytes(), &themes); err != nil || len(themes) < 2 {
		t.Fatalf("themes %q %v", out.String(), err)
	}
	out.Reset()
	if err := Main(context.Background(), []string{"theme", "show", "tokyo-night"}, strings.NewReader(""), &out, io.Discard); err != nil || !strings.Contains(out.String(), "#1a1b26") {
		t.Fatalf("theme show %q %v", out.String(), err)
	}
	err := run([]string{"svg", "--code", "graph TD", "--theme", "missing"})
	if err == nil || !strings.Contains(err.Error(), "unknown theme") {
		t.Fatalf("svg reached convert: %v", err)
	}
}

func TestInvalidConversionDoesNotWrite(t *testing.T) {
	output := filepath.Join(t.TempDir(), "diagram.svg")
	for _, args := range [][]string{
		{"convert", "--code", "graph TD", "--format", "pdf"},
		{"svg", "--code", "graph TD", "--theme", "missing"},
		{"svg", "--code", "graph TD", "--input", "missing.mmd"},
		{"svg", "--code", "graph TD", "--timeout", "0s"},
		{"png", "--code", "graph TD", "--padding", "-1"},
	} {
		if err := run(append(args, "--output", output)); err == nil {
			t.Errorf("accepted invalid arguments: %v", args)
		}
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("invalid conversion created output: %v", err)
	}
	if err := save(output, []byte("original"), false); err != nil {
		t.Fatal(err)
	}
	if err := save(output, []byte("replacement"), false); err == nil {
		t.Fatal("save replaced existing file")
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatalf("file changed: %s", data)
	}
}

func TestCLISurfaceAndProtocol(t *testing.T) {
	var out bytes.Buffer

	// --version
	if err := Main(context.Background(), []string{"--version"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("--version: %v", err)
	}
	if !strings.Contains(out.String(), "o-mermaid "+Version) {
		t.Fatalf("unexpected version output: %q", out.String())
	}

	// binding check
	out.Reset()
	if err := Main(context.Background(), []string{"binding", "check", "--json"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("binding check: %v\n%s", err, out.String())
	}
	var report struct {
		OK       bool `json:"ok"`
		Checked  int  `json:"checked"`
		Errors   int  `json:"errors"`
		Warnings int  `json:"warnings"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("binding check json: %v", err)
	}
	if !report.OK || report.Errors != 0 || report.Checked == 0 {
		t.Fatalf("binding check unexpected report: %+v", report)
	}

	// inspect actions
	out.Reset()
	if err := Main(context.Background(), []string{"inspect", "actions", "--json"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("inspect actions: %v", err)
	}
	if !strings.Contains(out.String(), "diagram.convert") || !strings.Contains(out.String(), "theme.pick") {
		t.Fatalf("inspect actions missing expected commands: %q", out.String())
	}

	// catalog
	out.Reset()
	if err := Main(context.Background(), []string{"catalog"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if !strings.Contains(out.String(), "mermaid.diagram") || !strings.Contains(out.String(), "mermaid.theme") {
		t.Fatalf("catalog missing schemas: %q", out.String())
	}

	// query mermaid.theme
	out.Reset()
	if err := Main(context.Background(), []string{"query", "--kind", "mermaid.theme", "tokyo"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("query mermaid.theme: %v", err)
	}
	var qres oden.ExtQueryResult
	if err := json.Unmarshal(out.Bytes(), &qres); err != nil {
		t.Fatalf("query json: %v", err)
	}
	if qres.Total == 0 {
		t.Fatalf("expected tokyo themes in query result")
	}

	// query mermaid.diagram
	diagDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(diagDir, "sample.mmd"), []byte("graph TD; A-->B\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appDiag := NewApp(strings.NewReader(""), &out, io.Discard)
	appDiag.Dir = diagDir
	out.Reset()
	if err := appDiag.RunCLI(context.Background(), []string{"query", "--kind", "mermaid.diagram", "sample"}); err != nil {
		t.Fatalf("query mermaid.diagram: %v", err)
	}
	var dres oden.ExtQueryResult
	if err := json.Unmarshal(out.Bytes(), &dres); err != nil {
		t.Fatalf("query diagram json: %v", err)
	}
	if dres.Total != 1 || dres.Items[0].Kind != "mermaid.diagram" {
		t.Fatalf("unexpected diagram query result: %+v", dres)
	}

	// capabilities
	out.Reset()
	if err := Main(context.Background(), []string{"capabilities", "--json"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if !strings.Contains(out.String(), "o-mermaid") {
		t.Fatalf("capabilities missing name: %q", out.String())
	}
}

func TestSmokeOffline(t *testing.T) {
	var out bytes.Buffer
	if err := Main(context.Background(), []string{"--smoke"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatalf("--smoke: %v", err)
	}
	if !strings.Contains(out.String(), "smoke ok:") {
		t.Fatalf("unexpected smoke output: %q", out.String())
	}
}

func TestPathPickerShellSelectsFileAndDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "flow.mmd")
	if err := os.WriteFile(file, []byte("graph TD; A-->B\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sh, sel, err := newPathPickerShell(dir, "file")
	if err != nil {
		t.Fatal(err)
	}
	d := newDriver(sh, nil, 100, 24)
	d.typeText("flow")
	d.keys("enter")
	if *sel != file {
		t.Fatalf("file picker selected %q; want %q", *sel, file)
	}

	shDir, selDir, err := newPathPickerShell(dir, "dir")
	if err != nil {
		t.Fatal(err)
	}
	dDir := newDriver(shDir, nil, 100, 24)
	dDir.keys("up", "enter")
	if *selDir != dir {
		t.Fatalf("dir picker selected %q; want %q", *selDir, dir)
	}
	_ = pathpicker.PickFile
}
