package live

import (
	"os"
	"testing"

	"github.com/taekwondodev/lavagna/internal/cdptest"
)

var testHome string

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "relay" {
		os.Exit(Relay(os.Stderr))
	}
	// Keep HOME under /tmp so relay.sock fits macOS's 104-byte Unix sun_path limit.
	home, err := os.MkdirTemp("/tmp", "lavagna-live-")
	if err != nil {
		panic(err)
	}
	testHome = home
	os.Setenv("HOME", home)
	stopChrome := cdptest.UseShared()
	code := m.Run()
	stopChrome()
	os.RemoveAll(home)
	os.Exit(code)
}
