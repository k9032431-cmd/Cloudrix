package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// dbHolders lists the other processes that have the database open, as
// "pid (command line)". An old read snapshot in one of them is the only thing
// that keeps SQLite from emptying the write-ahead log. Linux only; elsewhere,
// or without permission to look, it returns nothing.
func dbHolders(dbPath string) []string {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil
	}
	files := map[string]bool{abs: true, abs + "-wal": true, abs + "-shm": true}
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []string
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil || pid == self {
			continue
		}
		fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
			if err != nil || !files[target] {
				continue
			}
			cmd, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			out = append(out, fmt.Sprintf("%d (%s)", pid, strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " "))))
			break
		}
	}
	return out
}
