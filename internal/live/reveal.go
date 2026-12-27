package live

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/taekwondodev/lavagna/internal/rex"
)

func reveal(ctx context.Context, getenv func(string) string, errw io.Writer, url, mode string, target *rex.Target) string {
	if ctx.Err() != nil {
		return ""
	}
	if target != nil {
		openCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		blockID, err := target.Open(openCtx, url, mode)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(errw, "lavagna: cannot open the Rex panel (%v); fix Rex or terminal-browser, or set BROWSER\n", err)
		}
		return blockID
	}
	cmd := exec.Command("open", url)
	if raw := strings.TrimSpace(getenv("BROWSER")); raw != "" {
		if info, err := os.Stat(raw); err == nil && !info.IsDir() {
			cmd = exec.Command(raw, url)
		} else if browser := strings.Fields(raw); len(browser) > 0 {
			cmd = exec.Command(browser[0], append(browser[1:], url)...)
		}
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(errw, "lavagna: cannot open the page (%v); open %s\n", err, url)
		return ""
	}
	go cmd.Wait()
	return ""
}
