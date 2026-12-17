package main

import (
	"regexp"
	"strings"
	"time"

	gopsprocess "github.com/shirou/gopsutil/v3/process"
)

// serveCommandPattern matches `dffrnt-agent serve`, also as
// `dffrnt-agent.exe serve` or inside a shell wrapper such as
// `cmd /c "dffrnt-agent^ serve"`.
var serveCommandPattern = regexp.MustCompile(`(?i)dffrnt-agent(\.exe)?["^]*\s+serve["]*\s*$`)

// runningServers returns every running "dffrnt-agent serve" process, from
// all Unity project sessions, excluding the given pid (the update command's
// own process, which never runs in serve mode but is excluded for safety).
func runningServers(excludePID int32) []*gopsprocess.Process {
	procs, err := gopsprocess.Processes()
	if err != nil {
		return nil
	}
	var found []*gopsprocess.Process
	for _, p := range procs {
		if p.Pid == excludePID {
			continue
		}
		cmdline, err := p.Cmdline()
		if err != nil || cmdline == "" {
			continue
		}
		if serveCommandPattern.MatchString(strings.TrimSpace(cmdline)) {
			found = append(found, p)
		}
	}
	return found
}

// stopProcesses asks each process to terminate, then force-kills any that
// are still alive after a few seconds.
func stopProcesses(procs []*gopsprocess.Process) {
	for _, p := range procs {
		p.Terminate()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		anyAlive := false
		for _, p := range procs {
			if alive, _ := p.IsRunning(); alive {
				anyAlive = true
			}
		}
		if !anyAlive {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, p := range procs {
		if alive, _ := p.IsRunning(); alive {
			p.Kill()
		}
	}
}
