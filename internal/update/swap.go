package update

import (
	"fmt"
	"os"
	"path/filepath"
)

// ApplyStaged performs the pending swap at process start:
//   - if <exeDir>/cognos.new exists → move current exe to <exe>.bak,
//     move cognos.new into place, fsync dir.
//   - if a previous swap left <exe>.bak and the new binary failed its
//     health probe (signalled by <exeDir>/cognos.update-failed marker),
//     restore .bak and clear the marker.
//
// Returns (swapped bool, versionNote string). Safe to call on every boot.
func ApplyStaged() (bool, string) {
	exe, err := os.Executable()
	if err != nil {
		return false, ""
	}
	dir := filepath.Dir(exe)
	staged := filepath.Join(dir, "cognos.new")
	if _, err := os.Stat(staged); err != nil {
		return false, ""
	}
	bak := exe + ".bak"
	failedMarker := filepath.Join(dir, "cognos.update-failed")

	// Rollback path: previous boot's new binary wrote the failed marker.
	if _, err := os.Stat(failedMarker); err == nil {
		if _, err := os.Stat(bak); err == nil {
			_ = os.Rename(bak, exe)
			_ = os.Chmod(exe, 0o755)
			_ = os.Remove(failedMarker)
			_ = os.Remove(staged)
			return true, "rolled back to previous binary after failed health probe"
		}
		_ = os.Remove(failedMarker)
	}

	// Normal swap path.
	if err := os.Rename(exe, bak); err != nil {
		// Running binary may be locked on some OSes; try copy+replace.
		if err := copyFile(exe, bak); err != nil {
			return false, fmt.Sprintf("backup current binary: %v", err)
		}
	}
	if err := os.Rename(staged, exe); err != nil {
		_ = os.Rename(bak, exe)
		return false, fmt.Sprintf("install staged binary: %v (previous binary restored)", err)
	}
	_ = os.Chmod(exe, 0o755)
	_ = fsyncFile(exe)
	// Mark that this boot must pass a health probe; main clears it after
	// /health succeeds once (see MarkHealthy). If the process dies before
	// that, the next boot sees the marker + .bak and rolls back.
	_ = os.WriteFile(failedMarker, []byte("pending-health\n"), 0o600)
	return true, "update applied: " + exe
}

// MarkHealthy clears the pending-health marker after a successful boot probe.
func MarkHealthy() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	marker := filepath.Join(filepath.Dir(exe), "cognos.update-failed")
	_ = os.Remove(marker)
}

// StagedPath returns the staging path for the current executable.
func StagedPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "cognos.new")
}

// HasStagedUpdate reports whether a staged binary awaits next boot.
func HasStagedUpdate() bool {
	p := StagedPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}
