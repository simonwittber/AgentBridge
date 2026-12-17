// agent — send a command to the Unity AgentBridge and wait for the response.
//
// Usage:
//
//	agent [--project <path>] [--timeout <s>] <cmd> [key=value ...]
//	agent [--project <path>] serve
//
// Exit codes (CLI mode):
//
//	0  status == "ok"
//	1  status == "error" (Unity returned an error)
//	2  Unity not running (session check failed)
//	3  timeout or I/O error
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	defaultProject = "."
	defaultTimeout = 120.0
)

func main() {
	cfg := Config{
		Project: defaultProject,
		Timeout: defaultTimeout,
	}
	var argsJSON string
	var cmd string
	var yes bool
	extra := map[string]any{}

	i := 1
	for i < len(os.Args) {
		a := os.Args[i]
		switch a {
		case "--project", "-p":
			i++
			if i >= len(os.Args) {
				die("--project requires a value")
			}
			cfg.Project = os.Args[i]
		case "--timeout", "-t":
			i++
			if i >= len(os.Args) {
				die("--timeout requires a value")
			}
			t, err := strconv.ParseFloat(os.Args[i], 64)
			if err != nil {
				die("--timeout: not a number")
			}
			cfg.Timeout = t
		case "--unity":
			i++
			if i >= len(os.Args) {
				die("--unity requires a value")
			}
			cfg.UnityPath = os.Args[i]
		case "--agent-id":
			i++
			if i >= len(os.Args) {
				die("--agent-id requires a value")
			}
			cfg.AgentID = os.Args[i]
		case "--args":
			i++
			if i >= len(os.Args) {
				die("--args requires a value")
			}
			argsJSON = os.Args[i]
		case "--yes", "-y":
			yes = true
		default:
			if strings.HasPrefix(a, "-") {
				die("unknown flag: " + a)
			}
			if cmd == "" {
				cmd = a
			} else if k, v, ok := strings.Cut(a, "="); ok {
				extra[k] = v
			} else {
				die("unexpected argument: " + a)
			}
		}
		i++
	}

	if cmd == "" {
		fmt.Fprintln(os.Stderr, "Usage: agent [--project <path>] [--timeout <s>] <cmd> [key=value ...]")
		fmt.Fprintln(os.Stderr, "       agent [--project <path>] serve")
		fmt.Fprintln(os.Stderr, "       agent update [--yes]")
		os.Exit(1)
	}

	if cfg.Project == defaultProject {
		if found := findUnityProject(); found != "" {
			cfg.Project = found
		}
	}

	if cmd == "serve" {
		runServe(cfg)
		return
	}

	if cmd == "update" {
		runUpdateCLI(yes)
		return
	}

	// CLI mode
	if argsJSON != "" {
		var m map[string]any
		if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
			die("--args: invalid JSON: " + err.Error())
		}
		for k, v := range m {
			extra[k] = v
		}
	}

	if err := checkSession(cfg.sessionPath()); err != nil {
		fmt.Fprintf(os.Stderr, "Unity not ready: %v\n", err)
		os.Exit(2)
	}

	resp, err := send(cfg, cmd, extra)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: %v\n", err)
		os.Exit(3)
	}

	out, _ := json.MarshalIndent(resp, "", "  ")
	fmt.Println(string(out))
	if s, _ := resp["status"].(string); s == "ok" {
		os.Exit(0)
	}
	os.Exit(1)
}

func die(msg string) {
	fmt.Fprintln(os.Stderr, "agent: "+msg)
	os.Exit(1)
}

func runUpdateCLI(yes bool) {
	reader := bufio.NewReader(os.Stdin)
	confirm := func(question string) bool {
		fmt.Println(question)
		if yes {
			return true
		}
		fmt.Print("Continue? [y/N] ")
		answer, _ := reader.ReadString('\n')
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes"
	}
	msg, err := runUpdate(confirm)
	if err != nil {
		fmt.Fprintf(os.Stderr, "update: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(msg)
}
