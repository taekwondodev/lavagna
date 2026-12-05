package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/taekwondodev/lavagna/internal/live"
	"github.com/taekwondodev/lavagna/internal/rex"
)

const usage = `usage: lavagna check | round [--within DURATION] [DIR] | round --help [grammar] | feedback SUBMISSION [--question ID | --overview | --all] | feedback --help | close`

const withinUsage = `--within requires a positive duration such as 10m or 600s`

const feedbackHelp = `lavagna feedback SUBMISSION [--question ID | --overview | --all]
Read retained feedback before close. The reference is the round result's submission.
Default reprints the bounded deferred summary. --question ID returns that question's
choice or answer, messages and images; --overview returns Overview feedback; --all
returns the complete feedback record (at most 48 KiB). Selectors are mutually exclusive.
An unknown question, or a question with no feedback in that batch, is an error.
Read all relevant feedback and images before acting; counts do not contain the text.
`

func main() { os.Exit(runCommand(os.Args[1:])) }

func runCommand(args []string) int {
	if len(args) == 0 {
		return live.Usage(os.Stdout, usage)
	}
	switch args[0] {
	case "check":
		if len(args) == 1 {
			return live.Check(os.Getenv, os.Stdout)
		}
	case "close":
		if len(args) == 1 {
			return live.Close(os.Getenv, os.Stdout)
		}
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
	case "relay":
		if len(args) == 1 {
			return live.Relay(os.Stderr)
		}
	case "hermes-hook":
		if len(args) == 1 {
			return live.HermesHook(os.Stdin)
		}
	case "hermes-hooks":
		if len(args) == 2 && (args[1] == "install" || args[1] == "remove") {
			return live.HermesHooks(os.Getenv, os.Stdout, args[1] == "install")
		}
	case "--help":
		if len(args) == 1 {
			fmt.Fprintln(os.Stdout, usage)
			return 0
		}
	case "round":
		if len(args) >= 2 && args[1] == "--help" {
			if len(args) == 2 {
				return live.RoundHelp(os.Stdout, "")
			}
			if len(args) == 3 {
				return live.RoundHelp(os.Stdout, args[2])
			}
			break
		}
		dir, within := "", time.Duration(0)
		for i := 1; i < len(args); i++ {
			switch {
			case (args[i] == "--within" || strings.HasPrefix(args[i], "--within=")) && within == 0:
				var raw string
				if v, ok := strings.CutPrefix(args[i], "--within="); ok {
					raw = v
				} else {
					if i+1 >= len(args) {
						return live.Usage(os.Stdout, withinUsage)
					}
					i++
					raw = args[i]
				}
				d, err := time.ParseDuration(raw)
				if err != nil || d <= 0 {
					return live.Usage(os.Stdout, withinUsage)
				}
				within = d
			case strings.HasPrefix(args[i], "-") || dir != "":
				return live.Usage(os.Stdout, usage)
			default:
				dir = args[i]
			}
		}
		return live.PhaseRound(os.Getenv, os.Stdin, dir, within, os.Stdout, os.Stderr)
	case "feedback":
		if len(args) == 2 && args[1] == "--help" {
			fmt.Print(feedbackHelp)
			return 0
		}
		if len(args) < 2 {
			break
		}
		request := live.FeedbackRequest{Submission: args[1]}
		selected := false
		for i := 2; i < len(args); i++ {
			if selected {
				return live.Usage(os.Stdout, usage)
			}
			selected = true
			switch {
			case args[i] == "--all":
				request.All = true
			case args[i] == "--overview":
				request.Overview = true
			case args[i] == "--question":
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return live.Usage(os.Stdout, "--question requires an ID")
				}
				i++
				request.Question = args[i]
			case strings.HasPrefix(args[i], "--question="):
				id := strings.TrimPrefix(args[i], "--question=")
				if id == "" || strings.HasPrefix(id, "-") {
					return live.Usage(os.Stdout, "--question requires an ID")
				}
				request.Question = id
			default:
				return live.Usage(os.Stdout, usage)
			}
		}
		return live.Feedback(os.Getenv, os.Stdout, request)
	}
	return live.Usage(os.Stdout, usage)
}
