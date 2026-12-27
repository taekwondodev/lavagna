package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/taekwondodev/lavagna/internal/live"
	"github.com/taekwondodev/lavagna/internal/review"
	"github.com/taekwondodev/lavagna/internal/rex"
)

const helpText = `lavagna review [flags] [target...]   diff (default), .md spec, visual, or mixed tabs
lavagna spec   [flags] [file.md...]  annotate Markdown spec/ADR/grilling (or piped stdin)
lavagna view   [flags] <path...>     visual/UI canvas for images, SVG, HTML, or dirs

Flags (all optional):
  --base REF         git base ref or range (e.g. main, HEAD~2, main..HEAD)
  --diff             include git diff tab alongside explicit file/visual targets
  --goal TEXT        1-line session goal pinned in the Compass bar
  --ac TEXT          acceptance criterion (repeatable)
  --findings FILE    JSON findings / review_gate manifest
  --title TEXT       override workbench title
  --within DURATION  exit with {"lavagna":"timeout"} after duration (e.g. 10m)

Output: one compact JSON line on stdout (verdict + only annotated items).
`

func main() { os.Exit(runCommand(os.Args[1:])) }

func runCommand(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprint(os.Stdout, helpText)
		return 0
	}

	switch args[0] {
	case "rex-click":
		if len(args) == 3 {
			target, err := rex.Decode(args[2])
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				err = target.Open(ctx, args[1], true)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "lavagna: cannot show the Rex panel (%v)\n", err)
				return 1
			}
			return 0
		}
		return live.Usage(os.Stdout, "usage: lavagna rex-click URL TARGET")

	case "review", "spec", "view":
		mode := review.Mode(args[0])
		return runReview(mode, args[1:])
	}

	return live.Usage(os.Stdout, "unknown command; use: lavagna review | spec | view (or lavagna --help)")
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
