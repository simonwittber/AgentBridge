package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	latestReleaseURL = "https://api.github.com/repos/simonwittber/AgentBridge/releases/latest"
	checkEvery       = 24 * time.Hour
)

var versionNumberPattern = regexp.MustCompile(`\d+`)

// parseVersionTag turns a tag like "v0.6.0" into comparable numbers, so
// [0 10 0] sorts newer than [0 9 0].
func parseVersionTag(tag string) []int {
	matches := versionNumberPattern.FindAllString(tag, -1)
	nums := make([]int, len(matches))
	for i, m := range matches {
		nums[i], _ = strconv.Atoi(m)
	}
	return nums
}

// versionNewer reports whether a is a newer version than b.
func versionNewer(a, b []int) bool {
	for i := 0; i < len(a) || i < len(b); i++ {
		var av, bv int
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av != bv {
			return av > bv
		}
	}
	return false
}

func fetchLatestRelease() (string, error) {
	req, err := http.NewRequest("GET", latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "dffrnt-agent-update-check")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github returned %s", resp.Status)
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.TagName == "" {
		return "", fmt.Errorf("release has no tag_name")
	}
	return body.TagName, nil
}

func updateCheckFile() (string, error) {
	dir, err := registryDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "update-check.json"), nil
}

// loadUpdateState reads the cached update-check state: "checked" (RFC3339
// timestamp of the last GitHub lookup), "latest" (tag found), and "told"
// (date the MCP server last mentioned a newer release to the user).
func loadUpdateState() map[string]string {
	path, err := updateCheckFile()
	if err != nil {
		return map[string]string{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	var state map[string]string
	if json.Unmarshal(data, &state) != nil || state == nil {
		return map[string]string{}
	}
	return state
}

func saveUpdateState(state map[string]string) {
	path, err := updateCheckFile()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return
	}
	if data, err := json.MarshalIndent(state, "", "  "); err == nil {
		os.WriteFile(path, data, 0644)
	}
}

// latestRelease returns the newest release tag, checked at most once a day
// unless force is set. When GitHub cannot be reached, the attempt still
// counts, so an offline machine is not retried on every call.
func latestRelease(force bool) (string, error) {
	state := loadUpdateState()
	if !force {
		if checked, err := time.Parse(time.RFC3339, state["checked"]); err == nil {
			if time.Since(checked) < checkEvery {
				return state["latest"], nil
			}
		}
	}
	tag, err := fetchLatestRelease()
	state["checked"] = time.Now().Format(time.RFC3339)
	if err == nil {
		state["latest"] = tag
	}
	saveUpdateState(state)
	if err != nil {
		if force {
			return "", err
		}
		return state["latest"], nil
	}
	return tag, nil
}

// newerRelease returns the tag of a release newer than the running version,
// or "" when up to date, unreachable, or running a local dev build.
func newerRelease(force bool) string {
	tag, err := latestRelease(force)
	if err != nil || tag == "" || version == "dev" {
		return ""
	}
	if versionNewer(parseVersionTag(tag), parseVersionTag(version)) {
		return tag
	}
	return ""
}

// announceUpdate returns a newer release tag once a day, for the MCP server
// to mention, or "" when up to date, unreachable, or already told today.
func announceUpdate() string {
	tag := newerRelease(false)
	if tag == "" {
		return ""
	}
	state := loadUpdateState()
	today := time.Now().Format("2006-01-02")
	if state["told"] == today {
		return ""
	}
	state["told"] = today
	saveUpdateState(state)
	return tag
}
