// Package update implements in-app self-update: check the latest GitHub
// release, download the platform asset through the download manager,
// verify SHA-256 against the release checksums.txt (labelled
// unverified-size-only when the release doesn't publish one), stage the new
// binary next to the running one, and swap on next boot with a .bak kept for
// rollback. The swap runs at process start (main), never mid-request.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"cognos/internal/download"
	"cognos/internal/version"
)

// Release is the parsed latest-release view.
type Release struct {
	TagName     string  `json:"tag_name"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	HTMLURL     string  `json:"html_url"`
	PublishedAt string  `json:"published_at"`
	Assets      []Asset `json:"assets"`
}

// Asset is one release file.
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// Repo is the GitHub repo checked for releases (overridable in tests).
var Repo = "cognos/cognos"

// Check fetches the latest release (network; honest error when unreachable).
func Check(ctx context.Context) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, "GET",
		"https://api.github.com/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "cognos")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("no releases published for %s yet", Repo)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("github releases: HTTP %d", resp.StatusCode)
	}
	var rel Release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// IsNewer reports whether remote tag (vX.Y.Z) beats the running version.
func IsNewer(remoteTag, current string) bool {
	r := parseVer(remoteTag)
	c := parseVer(current)
	for i := 0; i < 3; i++ {
		if r[i] != c[i] {
			return r[i] > c[i]
		}
	}
	return false
}

func parseVer(s string) [3]int {
	s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
	// Drop pre-release suffixes (-dev, -rc1, +build).
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

// PlatformAsset picks the release asset for this OS/arch
// (cognos-<ver>-<os>-<arch>.tar.gz, or the raw binary).
func PlatformAsset(rel *Release) *Asset {
	want := "cognos-" + strings.TrimPrefix(rel.TagName, "v") + "-" + runtime.GOOS + "-" + runtime.GOARCH
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if strings.HasPrefix(a.Name, want) {
			return a
		}
	}
	// Fallback: any asset mentioning both os and arch.
	for i := range rel.Assets {
		a := &rel.Assets[i]
		ln := strings.ToLower(a.Name)
		if strings.Contains(ln, runtime.GOOS) && strings.Contains(ln, runtime.GOARCH) && strings.HasPrefix(ln, "cognos") {
			return a
		}
	}
	return nil
}

// FetchChecksums downloads the release checksums.txt (if present) and returns
// name→sha256hex. Empty map when the release publishes none (honest
// unverified labelling upstream).
func FetchChecksums(ctx context.Context, rel *Release) map[string]string {
	for _, a := range rel.Assets {
		if a.Name == "checksums.txt" || a.Name == "checksums.sha256" {
			req, err := http.NewRequestWithContext(ctx, "GET", a.BrowserDownloadURL, nil)
			if err != nil {
				return nil
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			out := map[string]string{}
			for _, line := range strings.Split(string(b), "\n") {
				f := strings.Fields(line)
				if len(f) >= 2 && len(f[0]) == 64 {
					out[f[1]] = strings.ToLower(f[0])
				}
			}
			return out
		}
	}
	return nil
}

// SHA256File computes the hex SHA-256 of a file.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// StageResult is the outcome of preparing an update.
type StageResult struct {
	ReleaseTag string `json:"release_tag"`
	AssetName  string `json:"asset_name"`
	Path       string `json:"staged_path"`
	Verified   string `json:"verified"` // sha256:<hex> | unverified-size-only
	Size       int64  `json:"size"`
}

// Stage downloads the platform asset (via the manager's fetch machinery
// through a synthetic job), verifies it, and leaves the new binary staged at
// <exeDir>/cognos.new (fsynced). For tar.gz assets the inner `cognos` binary
// is extracted. Swap happens at next boot (ApplyStaged called from main).
func Stage(ctx context.Context, mgr *download.Manager, rel *Release) (*StageResult, error) {
	asset := PlatformAsset(rel)
	if asset == nil {
		return nil, fmt.Errorf("no release asset for %s/%s in %s", runtime.GOOS, runtime.GOARCH, rel.TagName)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exeDir := filepath.Dir(exe)
	archiveDest := filepath.Join(exeDir, "cognos-update-"+strings.TrimPrefix(rel.TagName, "v")+".tar.gz")
	if !strings.HasSuffix(asset.Name, ".tar.gz") {
		archiveDest = filepath.Join(exeDir, "cognos-update.bin")
	}
	// Download via a synthetic catalog item so progress/resume apply.
	item := download.Item{
		ID: "update-" + rel.TagName, Kind: "model", Name: "cognos update " + rel.TagName,
		SourceURL: asset.BrowserDownloadURL, Filename: asset.Name, SizeBytes: asset.Size,
	}
	_ = item
	if err := downloadFetch(ctx, mgr, asset.BrowserDownloadURL, archiveDest, asset.Size); err != nil {
		return nil, err
	}
	info, err := os.Stat(archiveDest)
	if err != nil {
		return nil, err
	}
	if asset.Size > 0 && info.Size() != asset.Size {
		return nil, fmt.Errorf("downloaded size %d != release size %d (truncated?)", info.Size(), asset.Size)
	}
	// Verify against checksums.txt when published.
	verified := "unverified-size-only"
	sums := FetchChecksums(ctx, rel)
	if sums != nil {
		if want, ok := sums[asset.Name]; ok {
			got, err := SHA256File(archiveDest)
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(got, want) {
				_ = os.Remove(archiveDest)
				return nil, fmt.Errorf("SHA-256 mismatch for %s: got %s want %s (refusing to stage)", asset.Name, got, want)
			}
			verified = "sha256:" + got
		}
	}
	// Extract the binary.
	staged := filepath.Join(exeDir, "cognos.new")
	if strings.HasSuffix(asset.Name, ".tar.gz") {
		if _, err := download.ExtractNamedBinary(archiveDest, exeDir, "cognos"); err != nil {
			return nil, err
		}
		// ExtractNamedBinary writes <exeDir>/cognos; rename to staging name.
		extracted := filepath.Join(exeDir, "cognos")
		if runtime.GOOS == "windows" {
			extracted += ".exe"
		}
		if extracted != exe {
			if err := os.Rename(extracted, staged); err != nil {
				return nil, err
			}
		} else {
			// We extracted over the running binary name — copy to staging.
			if err := copyFile(extracted, staged); err != nil {
				return nil, err
			}
		}
		_ = os.Remove(archiveDest)
	} else {
		if err := os.Rename(archiveDest, staged); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(staged, 0o755); err != nil {
		return nil, err
	}
	if err := fsyncFile(staged); err != nil {
		return nil, err
	}
	return &StageResult{
		ReleaseTag: rel.TagName, AssetName: asset.Name,
		Path: staged, Verified: verified, Size: info.Size(),
	}, nil
}

func downloadFetch(ctx context.Context, mgr *download.Manager, url, dest string, size int64) error {
	jid, err := mgr.StartSynthetic(url, dest, size)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	snap, err := mgr.WaitJob(wctx, jid)
	if err != nil {
		return err
	}
	if snap.Status != download.StatusDone {
		return fmt.Errorf("update download failed: %s %s", snap.Status, snap.Error)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func fsyncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// CurrentVersion returns the running build version.
func CurrentVersion() string { return version.Version }
