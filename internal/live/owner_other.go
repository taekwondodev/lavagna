//go:build !darwin

package live

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func ownerPID() (int, error) {
	pgrp := syscall.Getpgrp()
	if pgrp == os.Getpid() {
		ppid := os.Getppid()
		if ppid <= 1 {
			return 0, fmt.Errorf("cannot identify the call's owner")
		}
		return ppid, nil
	}
	if _, ppid, _, ok := procStat(pgrp); ok {
		if ppid <= 1 {
			return 0, fmt.Errorf("cannot identify the call's owner")
		}
		return ppid, nil
	}
	cmd := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pgrp))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 1 {
		return 0, fmt.Errorf("cannot identify the call's owner")
	}
	return pid, nil
}

func ownerExecutable() string {
	pid, err := ownerPID()
	if err != nil {
		return ""
	}
	if target, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil && target != "" {
		return target
	}
	cmd := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func procStat(pid int) (state byte, ppid int, start string, ok bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, "", false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 >= len(s) {
		return 0, 0, "", false
	}
	fields := strings.Fields(s[i+2:])
	if len(fields) < 20 {
		return 0, 0, "", false
	}
	pp, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, "", false
	}
	return fields[0][0], pp, fields[19], true
}

func processStart(pid int) (string, error) {
	if state, _, start, ok := procStat(pid); ok {
		if state == 'Z' {
			return "", fmt.Errorf("call owner is no longer running")
		}
		return start, nil
	}
	cmd := exec.Command("ps", "-o", "lstart=", "-o", "stat=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 6 || strings.HasPrefix(fields[5], "Z") {
		return "", fmt.Errorf("call owner is no longer running")
	}
	return strings.Join(fields[:5], " "), nil
}

func (o relayOwner) follow(stop <-chan struct{}) <-chan struct{} {
	gone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			started, err := processStart(o.PID)
			if err != nil || started != o.Started {
				close(gone)
				return
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return gone
}
