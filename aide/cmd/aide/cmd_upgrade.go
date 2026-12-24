// Package main provides the upgrade command for aide.
package main

import (
	"bufio"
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
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/jmylchreest/aide/aide/internal/version"
	"github.com/jmylchreest/aide/aide/pkg/httputil"
)

// GitHubRelease represents a GitHub release API response.
type GitHubRelease struct {
	TagName string        `json:"tag_name"`
	Name    string        `json:"name"`
	Assets  []GitHubAsset `json:"assets"`
}

// GitHubAsset represents a release asset.
type GitHubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

const (
	githubRepo    = "jmylchreest/aide"
	githubAPIURL  = "https://api.github.com/repos/" + githubRepo + "/releases"
	githubBaseURL = "https://github.com/" + githubRepo + "/releases/download"

	// upgradeHTTPTimeout is the per-request timeout for upgrade API/download calls.
	upgradeHTTPTimeout = 60 * time.Second
	// maxUpgradeBinarySize caps the download to 200MiB to prevent unbounded writes.
	maxUpgradeBinarySize int64 = 200 << 20
)

// upgradeClient is the shared HTTP client for upgrade operations.
var upgradeClient = httputil.NewClient(
	httputil.WithHTTPTimeout(upgradeHTTPTimeout),
)

func cmdUpgrade(args []string) error {
	if hasFlag(args, "--help") || hasFlag(args, "-h") {
		printUpgradeUsage()
		return nil
	}

	checkOnly := hasFlag(args, "--check")
	forceDownload := hasFlag(args, "--force")

	// Parse target version (optional)
	targetVersion := ""
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			targetVersion = arg
			break
		}
	}

	// Get current version
	currentVersion := version.Short()
	fmt.Printf("Current version: %s\n", currentVersion)

	// Resolve the target before downloading. --force only bypasses version comparison.
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("get executable path: %w", err)
	}
	execPath, installErr := standaloneUpgradePath(self, version.IsSnapshot())
	if !checkOnly && installErr != nil {
		return installErr
	}

	// Get release info
	var release *GitHubRelease

	if targetVersion != "" {
		// Specific version requested
		release, err = getRelease(targetVersion)
		if err != nil {
			return fmt.Errorf("failed to get release %s: %w", targetVersion, err)
		}
	} else {
		// Get latest release
		release, err = getLatestRelease()
		if err != nil {
			return fmt.Errorf("failed to check for updates: %w", err)
		}
	}

	latestVersion := release.TagName
	fmt.Printf("Latest version:  %s\n", latestVersion)

	// Compare using bare semver; version.Short() appends " (<commit>)" for display.
	needsUpdate := forceDownload
	if !forceDownload {
		comparison, err := compareVersions(version.Version, latestVersion)
		if err != nil {
			return fmt.Errorf("compare upgrade versions (use --force to install explicitly): %w", err)
		}
		needsUpdate = comparison < 0
	}

	if !needsUpdate {
		fmt.Println("\nYou're already on the latest version!")
		return nil
	}

	if checkOnly {
		fmt.Printf("\nUpdate available: %s -> %s\n", currentVersion, latestVersion)
		if installErr != nil {
			fmt.Println(installErr)
		} else {
			fmt.Println("Run 'aide upgrade' to install the update.")
		}
		return nil
	}

	// Find the right asset for this platform
	assetName := getBinaryName()
	var downloadURL string
	for _, asset := range release.Assets {
		if asset.Name == assetName {
			downloadURL = asset.BrowserDownloadURL
			break
		}
	}

	if downloadURL == "" {
		return fmt.Errorf("no binary available for %s/%s in release %s", runtime.GOOS, runtime.GOARCH, latestVersion)
	}

	fmt.Printf("\nDownloading %s...\n", assetName)

	// Download to temp file
	tmpFile, err := downloadFile(downloadURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(tmpFile)

	// Verify checksum against checksums.txt from the release
	checksumURL := fmt.Sprintf("%s/%s/checksums.txt", githubBaseURL, latestVersion)
	if err := verifyDownloadChecksum(tmpFile, assetName, checksumURL); err != nil {
		return fmt.Errorf("checksum verification failed: %w", err)
	}
	fmt.Println("Checksum verified.")

	// Stage on the destination filesystem, then publish the complete executable.
	// Existing processes retain their loaded image; future launches see the new one.
	fmt.Printf("Installing to %s...\n", execPath)
	if err := installUpgradeBinary(tmpFile, execPath); err != nil {
		return fmt.Errorf("failed to install new binary (the existing binary was retained): %w", err)
	}

	// Write version file
	versionFile := filepath.Join(filepath.Dir(execPath), ".aide-version")
	if err := os.WriteFile(versionFile, []byte(latestVersion), 0644); err != nil {
		// Non-fatal
		fmt.Printf("Warning: failed to write version file: %v\n", err)
	}

	fmt.Printf("\nSuccessfully installed %s!\n", latestVersion)
	fmt.Println("Running MCP sessions still use their loaded version. Restart all aide MCP sessions for the project to upgrade its shared primary.")
	return nil
}

func standaloneUpgradePath(self string, snapshot bool) (string, error) {
	if snapshot {
		return "", fmt.Errorf("development builds cannot self-upgrade. Rebuild the checkout or run the standalone release")
	}
	target, err := filepath.EvalSymlinks(self)
	if err != nil {
		return "", fmt.Errorf("resolve executable path: %w", err)
	}
	for _, part := range strings.Split(filepath.ToSlash(target), "/") {
		if strings.EqualFold(part, "node_modules") {
			return "", fmt.Errorf("package-managed builds cannot self-upgrade. Update the AIDE package through the host installer")
		}
	}
	return target, nil
}

// installUpgradeBinary never exposes a missing or partially copied executable.
// Windows can reject replacement of an in-use image; leave the old file intact
// in that case so the user can stop its sessions and retry.
func installUpgradeBinary(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	staged, err := os.CreateTemp(filepath.Dir(dst), ".aide-upgrade-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if _, err := io.Copy(staged, source); err != nil {
		return err
	}
	if err := staged.Chmod(0755); err != nil {
		return err
	}
	if err := staged.Sync(); err != nil {
		return err
	}
	if err := staged.Close(); err != nil {
		return err
	}
	return os.Rename(staged.Name(), dst)
}

func getLatestRelease() (*GitHubRelease, error) {
	ctx := context.Background()
	resp, err := upgradeClient.Get(ctx, githubAPIURL+"/latest")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned %d", resp.StatusCode)
	}

	var release GitHubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}

	return &release, nil
}

func getRelease(version string) (*GitHubRelease, error) {
	// Ensure version has 'v' prefix
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}

	ctx := context.Background()
	url := fmt.Sprintf("%s/tags/%s", githubAPIURL, version)
	resp, err := upgradeClient.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("version %s not found", version)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned %d", resp.StatusCode)
	}

	var release GitHubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}

	return &release, nil
}

func getBinaryName() string {
	goos := runtime.GOOS
	goarch := runtime.GOARCH

	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}

	return fmt.Sprintf("aide-%s-%s%s", goos, goarch, ext)
}

func downloadFile(url string) (string, error) {
	ctx := context.Background()
	resp, err := upgradeClient.Get(ctx, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "aide-upgrade-*")
	if err != nil {
		return "", err
	}
	defer tmpFile.Close()

	// Limit download size to prevent unbounded writes from a compromised URL.
	limited := io.LimitReader(resp.Body, maxUpgradeBinarySize+1)
	n, err := io.Copy(tmpFile, limited)
	if err != nil {
		os.Remove(tmpFile.Name())
		return "", err
	}
	if n > maxUpgradeBinarySize {
		os.Remove(tmpFile.Name())
		return "", fmt.Errorf("download exceeds maximum size of %d bytes", maxUpgradeBinarySize)
	}

	return tmpFile.Name(), nil
}

// verifyDownloadChecksum downloads the checksums file, finds the expected
// SHA256 for assetName, computes the actual SHA256 of localPath, and returns
// an error if they don't match.
func verifyDownloadChecksum(localPath, assetName, checksumURL string) error {
	expectedHash, err := fetchExpectedChecksum(checksumURL, assetName)
	if err != nil {
		return fmt.Errorf("could not fetch checksums: %w", err)
	}

	actualHash, err := sha256File(localPath)
	if err != nil {
		return fmt.Errorf("could not hash downloaded file: %w", err)
	}

	if actualHash != expectedHash {
		return fmt.Errorf("sha256 mismatch for %s: expected %s, got %s", assetName, expectedHash, actualHash)
	}
	return nil
}

// fetchExpectedChecksum downloads checksumURL and returns the hex SHA256
// for the given asset name. The file is expected to be in sha256sum format:
// "<hex>  <filename>" or "<hex> <filename>".
func fetchExpectedChecksum(checksumURL, assetName string) (string, error) {
	ctx := context.Background()
	resp, err := upgradeClient.Get(ctx, checksumURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksums download returned %d", resp.StatusCode)
	}

	// Limit to 1MiB to prevent abuse.
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for scanner.Scan() {
		line := scanner.Text()
		// sha256sum output: "<hex>  <filename>" (two spaces) or "<hex> <filename>"
		parts := strings.Fields(line)
		if len(parts) >= 2 && parts[len(parts)-1] == assetName {
			return strings.ToLower(parts[0]), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading checksums: %w", err)
	}
	return "", fmt.Errorf("no checksum entry found for %s", assetName)
}

// sha256File returns the lowercase hex SHA256 of the file at path.
func sha256File(path string) (string, error) {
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

func copyFile(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	dest, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dest.Close()

	_, err = io.Copy(dest, source)
	return err
}

func printUpgradeUsage() {
	fmt.Println(`aide upgrade - Check for updates and upgrade to latest version

Usage:
  aide upgrade [VERSION] [options]

Arguments:
  VERSION            Target version to install (default: latest)

Options:
  --check            Check for updates without installing
  --force            Force download even if already up to date

Only standalone releases can self-upgrade. Development and npm builds support
--check. Restart every aide MCP session in the project after upgrading.

Examples:
  aide upgrade                  # Upgrade to latest
  aide upgrade --check          # Check for updates only
  aide upgrade v0.0.5           # Install specific version
  aide upgrade --force          # Force re-download`)
}

// compareVersions validates versions before comparing semantic precedence.
func compareVersions(a, b string) (int, error) {
	a = "v" + strings.TrimPrefix(a, "v")
	b = "v" + strings.TrimPrefix(b, "v")
	if !semver.IsValid(a) || !semver.IsValid(b) {
		return 0, fmt.Errorf("invalid semantic versions %q and %q", a, b)
	}
	return semver.Compare(a, b), nil
}
