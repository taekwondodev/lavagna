package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/taekwondodev/lavagna/internal/rex"
)

const notifyGrace = 10 * time.Second

func notifier(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "Applications", "Lavagna.app", "Contents", "MacOS", "lavagna-notifier")
}

func announce(ctx context.Context, getenv func(string) string, errw io.Writer, pageURL string, target *rex.Target) {
	if ctx.Err() != nil {
		return
	}
	helper := notifier(getenv)
	if helper == "" {
		return
	}
	if _, err := os.Stat(helper); err != nil {
		return
	}
	notifyCtx, cancel := context.WithTimeout(ctx, notifyGrace)
	defer cancel()
	args := []string{"first", pageURL}
	if target != nil {
		args = append(args, "--rex", target.Encode())
	}
	err := exec.CommandContext(notifyCtx, helper, args...).Run()
	if ctx.Err() != nil {
		return
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() == 3:
		fmt.Fprintln(errw, "lavagna: notification not sent; allow Lavagna in System Settings > Notifications")
	case errors.As(err, &exit) && exit.ExitCode() == 4:
		fmt.Fprintln(errw, "lavagna: notification not sent; Lavagna notifications are off in System Settings > Notifications")
	default:
		fmt.Fprintf(errw, "lavagna: notification not sent (%v)\n", err)
	}
}
