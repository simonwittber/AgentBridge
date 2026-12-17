// The `dffrnt-agent update` command: stop running serve processes and
// replace this binary with the newest GitHub release asset.
package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const releaseAssetBaseURL = "https://github.com/simonwittber/AgentBridge/releases/download"

// releaseAssetName returns the asset filename for this OS/arch, matching the
// build matrix in .github/workflows/release.yml.
func releaseAssetName() (string, error) {
	switch {
	case runtime.GOOS == "windows" && runtime.GOARCH == "amd64":
		return "dffrnt-agent-windows-amd64.exe", nil
	case runtime.GOOS == "linux" && runtime.GOARCH == "amd64":
		return "dffrnt-agent-linux-amd64", nil
	case runtime.GOOS == "darwin" && runtime.GOARCH == "amd64":
		return "dffrnt-agent-darwin-amd64", nil
	case runtime.GOOS == "darwin" && runtime.GOARCH == "arm64":
		return "dffrnt-agent-darwin-arm64", nil
	default:
		return "", fmt.Errorf("no prebuilt dffrnt-agent release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
}

// downloadAsset fetches the release asset for tag into a temp file and
// returns its path. The caller is responsible for removing it.
func downloadAsset(tag string) (string, error) {
	asset, err := releaseAssetName()
	if err != nil {
		return "", err
	}
	url := fmt.Sprintf("%s/%s/%s", releaseAssetBaseURL, tag, asset)
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %s returned %s", url, resp.Status)
	}

	tmp, err := os.CreateTemp("", "dffrnt-agent-update-*")
	if err != nil {
		return "", err
	}
	defer tmp.Close()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("writing download: %w", err)
	}
	if info, err := tmp.Stat(); err != nil || info.Size() == 0 {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("downloaded asset is empty")
	}
	if err := os.Chmod(tmp.Name(), 0755); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// replaceSelf swaps the running executable for the one at newPath.
func replaceSelf(newPath string) (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate running executable: %w", err)
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return "", err
	}

	if runtime.GOOS != "windows" {
		if err := os.Rename(newPath, exePath); err != nil {
			return "", fmt.Errorf("replacing binary: %w", err)
		}
		return "Reinstalled dffrnt-agent.", nil
	}

	// Windows locks the running exe, so a detached helper waits for this
	// process (and any serve processes that respawn, e.g. Claude Code
	// restarting its MCP client) to exit before it can overwrite the file.
	logDir, err := registryDir()
	if err != nil {
		logDir = os.TempDir()
	}
	logPath := filepath.Join(logDir, "update.log")
	waitPID := os.Getpid()
	escapedNew := strings.ReplaceAll(newPath, "'", "''")
	escapedExe := strings.ReplaceAll(exePath, "'", "''")
	escapedLog := strings.ReplaceAll(logPath, "'", "''")
	stopServers := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -match 'dffrnt-agent\S*\s+serve\W*$' } ` +
		`| ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	script := fmt.Sprintf(
		"Wait-Process -Id %d -ErrorAction SilentlyContinue; %s; Start-Sleep -Milliseconds 500; "+
			"Move-Item -Force '%s' '%s' *>&1 | Out-File -Encoding utf8 '%s'",
		waitPID, stopServers, escapedNew, escapedExe, escapedLog,
	)
	// DETACHED_PROCESS is left out on purpose: PowerShell does not start with it.
	cmd := exec.Command("powershell", "-NoProfile", "-Command", script)
	cmd.SysProcAttr = detachedSysProcAttr()
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("could not start update helper: %w", err)
	}
	return fmt.Sprintf("Reinstalling dffrnt-agent in the background. Its output goes to %s.", logPath), nil
}

// runUpdate checks for a newer release, confirms with the user, stops any
// running serve processes, and replaces this binary. confirm is asked once,
// before anything is stopped.
func runUpdate(confirm func(string) bool) (string, error) {
	tag, err := latestRelease(true)
	if err != nil {
		return "", fmt.Errorf("could not reach GitHub to look for a new release: %w", err)
	}
	if tag == "" {
		return "", fmt.Errorf("could not find a release on GitHub")
	}
	if version != "dev" && !versionNewer(parseVersionTag(tag), parseVersionTag(version)) {
		return fmt.Sprintf("dffrnt-agent %s is up to date.", version), nil
	}

	servers := runningServers(int32(os.Getpid()))
	question := fmt.Sprintf(
		"Update dffrnt-agent %s to %s?\n"+
			"This stops %d running dffrnt-agent serve process(es), in every Unity/Claude Code session.\n"+
			"Those sessions lose their Unity tools until the MCP client is restarted.\n",
		version, tag, len(servers),
	)
	if !confirm(question) {
		return "Nothing changed.", nil
	}

	newPath, err := downloadAsset(tag)
	if err != nil {
		return "", err
	}
	// On Windows, replaceSelf hands newPath to a detached helper that moves it
	// after this process exits, so it must not be removed here. Everywhere
	// else, replaceSelf renames it synchronously and there is nothing left to clean up.
	if runtime.GOOS != "windows" {
		defer os.Remove(newPath)
	}

	stopProcesses(servers)

	msg, err := replaceSelf(newPath)
	if err != nil {
		return "", err
	}
	return msg + "\nRestart Unity's MCP client to use the new version.", nil
}
