// Command argutui is a k9s style terminal UI for Argo CD.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/logx"
	"github.com/Jack200062/ArguTUI/v2/internal/ui"
)

var (
	Version   = "dev"
	BuildDate = "unknown"
)

func main() {
	var (
		cfgPath  = flag.String("config", "", "config file (default ~/.config/argutui/config.yml, $CONFIG_PATH)")
		ctxName  = flag.String("context", "", "Argo CD instance (context) to open")
		readOnly = flag.Bool("readonly", false, "disable all mutating actions")
		command  = flag.String("command", "", `initial command, e.g. "apps health:degraded" or "projects"`)
		debug    = flag.Bool("debug", false, "verbose logging to the log file")
		version  = flag.Bool("version", false, "print version and exit")
		timeout  = flag.Duration("request-timeout", 60*time.Second, "API request timeout")
	)
	flag.StringVar(ctxName, "c", "", "shorthand for --context")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "ArguTUI %s - terminal UI for Argo CD\n\nUsage: argutui [flags]\n\nFlags:\n", Version)
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nEnvironment: CONFIG_PATH, ARGOCD_SERVER, ARGOCD_AUTH_TOKEN, ARGOCD_INSECURE\n")
	}
	if len(os.Args) > 1 && os.Args[1] == "version" {
		os.Args[1] = "--version"
	}
	flag.Parse()
	if *version {
		fmt.Printf("ArguTUI version %s (built at %s)\n", Version, BuildDate)
		return
	}
	logFile := logx.Setup(*debug)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "argutui:", err)
		os.Exit(1)
	}
	app := ui.New(ui.Options{Config: cfg, Version: Version, Instance: *ctxName, Command: *command,
		ReadOnly: *readOnly, HTTPTimeout: *timeout})
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "argutui: %v (log: %s)\n", err, logFile)
		os.Exit(1)
	}
}
