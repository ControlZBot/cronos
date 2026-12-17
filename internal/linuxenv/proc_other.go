//go:build !unix

package linuxenv

import (
	"os"
	"os/exec"
)

// oNoFollow: no O_NOFOLLOW on this platform; extraction still clamps
// paths, dirs are created without following symlinked parents (checked
// in ensureNoSymlinkParents), so risk is contained differently.
const oNoFollow = os.O_CREATE

// setProcessGroup is a no-op on non-unix platforms; timeouts rely on
// CommandContext's default kill.
func setProcessGroup(c *exec.Cmd) {}

func killProcessGroup(c *exec.Cmd) {
	if c.Process != nil {
		_ = c.Process.Kill()
	}
}
