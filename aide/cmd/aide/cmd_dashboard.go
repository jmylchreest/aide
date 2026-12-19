// Package main provides the dashboard command for managing the aide-web binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/anchor"

	"github.com/jmylchreest/aide/aide/internal/version"
)

func cmdDashboard(args []string) error {
	if hasFlag(args, "--help") || hasFlag(args, "-h") {
		printDashboardUsage()
		return nil
	}

	// Determine subcommand; default is "run".
	sub := "run"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		subArgs = args[1:]
	}

	switch sub {
	case "run":
		return dashboardRun(subArgs)
	case "download":
		return dashboardDownload(subArgs)
	case "upgrade":
		return dashboardUpgrade(subArgs)
	case "version":
		return dashboardVersion()
	default:
		return fmt.Errorf("unknown dashboard subcommand: %s", sub)
	}
}

// dashboardRun ensures aide-web is installed and executes it, passing through
// any remaining flags (--port, --addr, --open, etc.).
func dashboardRun(args []string) error {
	webPath, err := aideWebRunPath()
	if err != nil {
		return err
	}

	// Auto-download if not present.
	if _, err := os.Stat(webPath); os.IsNotExist(err) {
		fmt.Println("aide-web not found, downloading...")
		if err := downloadAideWeb("", webPath); err != nil {
			return fmt.Errorf("auto-download failed: %w", err)
		}
	}

	// Execute aide-web with the provided arguments. `aide dashboard` opens the
	// browser by default; --open is prepended so a later explicit --open=false
	// in the user's args still wins (flag parsing is last-write).
	cmd := exec.Command(webPath, append([]string{"--open"}, args...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		// Propagate child exit code without printing a redundant error.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		return err
	}
	return nil
}

// dashboardDownload downloads a specific (or current) version of aide-web.
func dashboardDownload(args []string) error {
	if hasFlag(args, "--help") || hasFlag(args, "-h") {
		fmt.Println(`aide dashboard download - Download the aide-web binary

Usage:
  aide dashboard download [VERSION]

Arguments:
  VERSION    Version to download (default: current aide version)`)
		return nil
	}

	// Parse optional version argument.
	targetVersion := ""
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			targetVersion = arg
			break
		}
	}

	webPath, err := aideWebPath()
	if err != nil {
		return err
	}

	return downloadAideWeb(targetVersion, webPath)
}

// dashboardUpgrade checks if a newer aide-web is available and downloads it.
func dashboardUpgrade(args []string) error {
	if hasFlag(args, "--help") || hasFlag(args, "-h") {
		fmt.Println(`aide dashboard upgrade - Upgrade aide-web to the latest version

Usage:
  aide dashboard upgrade [options]

Options:
  --force    Force download even if already up to date`)
		return nil
	}

	forceDownload := hasFlag(args, "--force")

	webPath, err := aideWebPath()
	if err != nil {
		return err
	}

	installedVersion := getInstalledAideWebVersion(webPath)
	if installedVersion != "" {
		fmt.Printf("Installed aide-web version: %s\n", installedVersion)
	} else {
		fmt.Println("aide-web is not installed.")
	}

	release, err := getLatestRelease()
	if err != nil {
		return fmt.Errorf("failed to check for updates: %w", err)
	}

	latestVersion := release.TagName
	fmt.Printf("Latest version:              %s\n", latestVersion)

	if !forceDownload && installedVersion != "" {
		installed := strings.TrimPrefix(installedVersion, "v")
		latest := strings.TrimPrefix(latestVersion, "v")
		comparison, err := compareVersions(installed, latest)
		if err != nil {
			return fmt.Errorf("compare dashboard versions (use --force to install explicitly): %w", err)
		}
		if comparison >= 0 {
			fmt.Println("\naide-web is already up to date!")
			return nil
		}
	}

	fmt.Println()
	return downloadAideWeb("", webPath)
}

// dashboardVersion prints the installed aide-web version.
func dashboardVersion() error {
	webPath, err := aideWebRunPath()
	if err != nil {
		return err
	}

	ver := getInstalledAideWebVersion(webPath)
	if ver == "" {
		fmt.Println("aide-web: not installed")
	} else {
		fmt.Printf("aide-web: %s\n", ver)
	}
	return nil
}

// Running may select a local build independently of the download destination.
func aideWebRunPath() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	devPath, err := readDashboardDevPath(filepath.Join(homeDir, ".aide", "dashboard-dev.path"))
	if err != nil || devPath != "" {
		return devPath, err
	}
	return aideWebPath()
}

func readDashboardDevPath(pointer string) (string, error) {
	data, err := os.ReadFile(pointer)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read dashboard dev path: %w", err)
	}
	path := strings.TrimSpace(string(data))
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("invalid dashboard dev path in %s; re-run aide-dev-toggle.sh dev or prod", pointer)
	}
	info, err := os.Stat(path)
	// A deleted checkout cannot supply the build. A live checkout missing its
	// binary still needs a rebuild, so do not silently run a different version.
	if errors.Is(err, os.ErrNotExist) && filepath.Base(filepath.Dir(path)) == "bin" && (filepath.Base(path) == "aide-web" || filepath.Base(path) == "aide-web.exe") {
		if _, rootErr := os.Stat(filepath.Dir(filepath.Dir(path))); errors.Is(rootErr, os.ErrNotExist) {
			return "", nil
		}
	}
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("dashboard dev build missing at %s; re-run aide-dev-toggle.sh dev or prod", path)
	}
	return path, nil
}

// A local aide binary can sit beside the selected dashboard. Keep downloads
// from replacing that build, including when either path uses a symlink.
func validateDashboardDownloadPath(destPath, pointer string) error {
	devPath, err := readDashboardDevPath(pointer)
	if err != nil || devPath == "" {
		return err
	}
	devInfo, devErr := os.Stat(devPath)
	destInfo, destErr := os.Stat(destPath)
	if filepath.Clean(destPath) == filepath.Clean(devPath) ||
		(devErr == nil && destErr == nil && os.SameFile(devInfo, destInfo)) {
		return fmt.Errorf("refusing to overwrite selected dashboard dev build at %s; switch to prod before downloading", devPath)
	}
	return nil
}

// aideWebPath returns the expected path for the aide-web binary.
// It looks next to the running aide binary first. If aide is running from a
// temp directory (e.g. via `go run`), it falls back to .aide/bin/ in the
// project root so the download persists across runs.
func aideWebPath() (string, error) {
	name := "aide-web"
	if runtime.GOOS == "windows" {
		name = "aide-web.exe"
	}

	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("failed to get executable path: %w", err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return "", fmt.Errorf("failed to resolve executable path: %w", err)
	}

	dir := filepath.Dir(self)

	// If the binary is in a temp directory (go run), use .aide/bin/ instead
	// so the download persists. Compared by identity, not prefix: on macOS
	// os.TempDir() reports /var/folders/... while the directory really lives
	// at /private/var/folders/..., so a string prefix never matches there.
	if anchor.Contains(os.TempDir(), dir) {
		projectRoot, hasMarker := findProjectRoot()
		if hasMarker {
			binDir := filepath.Join(projectRoot, ".aide", "bin")
			_ = os.MkdirAll(binDir, 0o755)
			return filepath.Join(binDir, name), nil
		}
	}

	return filepath.Join(dir, name), nil
}

// getAideWebBinaryName returns the platform-specific asset name for aide-web
// releases (e.g. "aide-web-linux-amd64").
func getAideWebBinaryName() string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return fmt.Sprintf("aide-web-%s-%s%s", runtime.GOOS, runtime.GOARCH, ext)
}

// downloadAideWeb downloads the aide-web binary for the given version (or
// the current aide version when targetVersion is empty) and installs it to
// destPath.
func downloadAideWeb(targetVersion, destPath string) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := validateDashboardDownloadPath(destPath, filepath.Join(homeDir, ".aide", "dashboard-dev.path")); err != nil {
		return err
	}
	var release *GitHubRelease

	switch {
	case targetVersion != "":
		release, err = getRelease(targetVersion)
		if err != nil {
			return fmt.Errorf("failed to get release %s: %w", targetVersion, err)
		}
	case version.IsRelease():
		// Use the matching release for this aide version.
		release, err = getRelease("v" + version.Version)
		if err != nil {
			fmt.Printf("Release v%s not found, falling back to latest...\n", version.Version)
			release, err = getLatestRelease()
			if err != nil {
				return fmt.Errorf("failed to get latest release: %w", err)
			}
		}
	default:
		// Dev/snapshot build — use latest release.
		fmt.Println("Dev build detected, fetching latest release...")
		release, err = getLatestRelease()
		if err != nil {
			return fmt.Errorf("failed to get latest release: %w", err)
		}
	}

	releaseTag := release.TagName
	assetName := getAideWebBinaryName()

	// Find the asset in the release.
	var downloadURL string
	for _, asset := range release.Assets {
		if asset.Name == assetName {
			downloadURL = asset.BrowserDownloadURL
			break
		}
	}

	if downloadURL == "" {
		return fmt.Errorf("no aide-web binary available for %s/%s in release %s", runtime.GOOS, runtime.GOARCH, releaseTag)
	}

	fmt.Printf("Downloading %s from %s...\n", assetName, releaseTag)

	// Download to temp file.
	tmpFile, err := downloadFile(downloadURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(tmpFile)

	// Verify checksum.
	checksumURL := fmt.Sprintf("%s/%s/checksums.txt", githubBaseURL, releaseTag)
	if err := verifyDownloadChecksum(tmpFile, assetName, checksumURL); err != nil {
		return fmt.Errorf("checksum verification failed: %w", err)
	}
	fmt.Println("Checksum verified.")

	// Install: if an existing binary is present, remove it first.
	if _, err := os.Stat(destPath); err == nil {
		oldPath := destPath + ".old"
		os.Remove(oldPath)
		if err := os.Rename(destPath, oldPath); err != nil {
			return fmt.Errorf("failed to move old aide-web binary: %w", err)
		}
		defer os.Remove(oldPath)
	}

	if err := copyFile(tmpFile, destPath); err != nil {
		return fmt.Errorf("failed to install aide-web binary: %w", err)
	}

	if err := os.Chmod(destPath, 0755); err != nil {
		return fmt.Errorf("failed to set permissions: %w", err)
	}

	fmt.Printf("Installed aide-web %s to %s\n", releaseTag, destPath)
	return nil
}

// getInstalledAideWebVersion runs "aide-web version" and returns the version
// string, or "" if aide-web is not installed or the command fails.
func getInstalledAideWebVersion(webPath string) string {
	if _, err := os.Stat(webPath); os.IsNotExist(err) {
		return ""
	}

	// Older dashboards did not implement `version` and would start a server.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, webPath, "version")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}

	ver := strings.TrimSpace(string(out))
	// The output might be multi-line or prefixed; take the first line.
	if idx := strings.IndexByte(ver, '\n'); idx >= 0 {
		ver = ver[:idx]
	}
	return ver
}

func printDashboardUsage() {
	fmt.Println(`aide dashboard - Manage aide-web dashboard (run, download, upgrade)

Usage:
  aide dashboard [command] [options]

Commands:
  run        Start the aide-web dashboard (default if no command given)
  download   Download the aide-web binary
  upgrade    Upgrade aide-web to the latest version
  version    Show installed aide-web version

Run options (passed through to aide-web):
  --port PORT    Port to listen on (default: 8080)
  --addr ADDR    Address to bind to (default: 127.0.0.1)
  --open[=false] Open browser on startup (default: true for 'aide dashboard')
  --dev          Enable development mode

Examples:
  aide dashboard                     # Start the dashboard and open a browser
  aide dashboard run --port 3000     # Start on a specific port
  aide dashboard run --open=false    # Start without opening a browser
  aide dashboard download            # Download aide-web
  aide dashboard download v0.0.50    # Download a specific version
  aide dashboard upgrade             # Upgrade to latest version
  aide dashboard upgrade --force     # Force re-download
  aide dashboard version             # Show installed version`)
}
