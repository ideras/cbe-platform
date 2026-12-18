package main

import (
	"os"
	"strconv"
	"strings"
)

// sessionMembers returns the processes of the session, as /proc gives them, which is where they are found also when they made a process group
// of their own (as GNU timeout does).
func sessionMembers(session int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var members []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (name) state ppid pgrp session ...: the name may hold spaces and parentheses, so the fields are counted after the last ')'.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) > 3 && fields[3] == strconv.Itoa(session) {
			members = append(members, pid)
		}
	}
	return members
}
