// Command o-mermaid converts Mermaid diagrams to SVG, PNG and HTML with the
// embedded Beautiful Mermaid engine, using headless Chrome, and provides an
// Ochazuke v2 diagram & theme explorer TUI.
//
//	o-mermaid [tui] [--dir PATH] [--theme NAME] [--view diagrams|themes] [--smoke]
//	o-mermaid theme list|show NAME
//	o-mermaid themes
//	o-mermaid diagram list|convert|svg|png|html|wrap ...
//	o-mermaid convert|svg|png|html [INPUT.mmd] [--code SRC] [--output PATH|-] [--theme NAME] [--format svg|png|html]
//	o-mermaid wrap [INPUT.svg] [--output PATH] [--background COLOR] [--padding N] [--force]
//	o-mermaid pick [--kind file|dir|any] [--path PATH]
//	o-mermaid catalog | query | capabilities | binding | inspect | config | version | smoke
package main

import (
	"context"
	"io"
	"os"
	"os/signal"

	"ofam.dev/oden"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	os.Exit(oden.Report(os.Stderr, progName(), Main(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)))
}

func progName() string {
	if parent := os.Getenv("ODEN_PARENT"); parent != "" {
		return parent + " mermaid"
	}
	return "o-mermaid"
}

// Main runs one invocation of o-mermaid.
func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	a := NewApp(stdin, stdout, stderr)
	return a.RunCLI(ctx, args)
}
