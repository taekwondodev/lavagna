package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/taekwondodev/lavagna/internal/live"
	"github.com/taekwondodev/lavagna/internal/review"
	"github.com/taekwondodev/lavagna/internal/rex"
)

const helpText = `lavagna review [flags] [target...]   git diff (default), .md spec, visual, or mixed tabs
lavagna spec   [flags] [file.md...]  annotate Markdown spec/ADR/grilling (or stdin)
lavagna view   [flags] <path...>     visual/UI canvas (images, SVG, HTML, or dir)

Flags: --base REF | --diff | --goal TEXT | --ac TEXT (repeatable) | --findings FILE | --title TEXT | --within DUR
Output: one compact JSON line on stdout (verdict + annotated items only).
`

func main() { os.Exit(runCommand(os.Args[1:])) }

func runCommand(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprint(os.Stdout, helpText)
		return 0
	}

	switch args[0] {
	case "rex-panel":
		return runRexPanel(args[1:])

	case "review", "spec", "view":
		mode := review.Mode(args[0])
		return runReview(mode, args[1:])
	}

	return live.Usage(os.Stdout, "unknown command; use: lavagna review | spec | view (or lavagna --help)")
}

func runRexPanel(args []string) int {
	var mode, browser, pageURL string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if val, ok := takeFlag(args, &i, "--mode"); ok {
			mode = val
			continue
		}
		if val, ok := takeFlag(args, &i, "--browser"); ok {
			browser = val
			continue
		}
		if strings.HasPrefix(arg, "-") || pageURL != "" {
			return live.Usage(os.Stdout, "usage: lavagna rex-panel --mode MODE --browser PATH URL")
		}
		pageURL = arg
	}
	if err := rex.ValidateBrowser(browser); err != nil {
		return live.Usage(os.Stdout, err.Error())
	}
	if err := rex.ValidateLoopback(pageURL); err != nil {
		return live.Usage(os.Stdout, err.Error())
	}
	_, _ = os.Stdout.WriteString(rex.StatusSequence(mode))
	if err := syscall.Exec(browser, []string{browser, "open", pageURL}, rexPanelEnv(os.Environ())); err != nil {
		_, _ = os.Stdout.WriteString(rex.ClearStatusSequence)
		fmt.Fprintf(os.Stderr, "lavagna: cannot launch terminal-browser (%v)\n", err)
		return 1
	}
	return 0
}

func rexPanelEnv(base []string) []string {
	for _, kv := range base {
		if strings.HasPrefix(kv, "TERMINAL_BROWSER_NO_CHROME=") {
			return base
		}
	}
	out := make([]string, len(base), len(base)+1)
	copy(out, base)
	return append(out, "TERMINAL_BROWSER_NO_CHROME=1")
}

func runReview(mode review.Mode, args []string) int {
	req := review.Request{
		Mode:       mode,
		Stdin:      os.Stdin,
		StdinPiped: isStdinPiped(),
	}
	var within time.Duration

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			req.Targets = append(req.Targets, args[i+1:]...)
			break
		}
		if arg == "--help" || arg == "-h" {
			fmt.Fprint(os.Stdout, helpText)
			return 0
		}
		if arg == "--diff" {
			req.ForceDiff = true
			continue
		}
		if val, ok := takeFlag(args, &i, "--base"); ok {
			if val == "" {
				return live.Usage(os.Stdout, "--base requires a git ref or range")
			}
			req.Base = val
			continue
		}
		if val, ok := takeFlag(args, &i, "--goal"); ok {
			if val == "" {
				return live.Usage(os.Stdout, "--goal requires text")
			}
			req.Goal = val
			continue
		}
		if val, ok := takeFlag(args, &i, "--ac"); ok {
			if val == "" {
				return live.Usage(os.Stdout, "--ac requires text")
			}
			req.ACs = append(req.ACs, val)
			continue
		}
		if val, ok := takeFlag(args, &i, "--findings"); ok {
			if val == "" {
				return live.Usage(os.Stdout, "--findings requires a file path")
			}
			req.FindingsPath = val
			continue
		}
		if val, ok := takeFlag(args, &i, "--title"); ok {
			if val == "" {
				return live.Usage(os.Stdout, "--title requires text")
			}
			req.Title = val
			continue
		}
		if val, ok := takeFlag(args, &i, "--within"); ok {
			d, err := time.ParseDuration(val)
			if err != nil || d <= 0 {
				return live.Usage(os.Stdout, "--within requires a positive duration such as 10m or 600s")
			}
			within = d
			continue
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			return live.Usage(os.Stdout, "unknown flag "+arg+"; see lavagna --help")
		}
		req.Targets = append(req.Targets, arg)
	}

	return live.Run(req, live.Options{
		Getenv: os.Getenv,
		Out:    os.Stdout,
		Err:    os.Stderr,
		Within: within,
	})
}

func takeFlag(args []string, i *int, name string) (string, bool) {
	arg := args[*i]
	if arg == name {
		if *i+1 >= len(args) {
			return "", true
		}
		*i++
		return args[*i], true
	}
	if v, ok := strings.CutPrefix(arg, name+"="); ok {
		return v, true
	}
	return "", false
}

func isStdinPiped() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) == 0
}
