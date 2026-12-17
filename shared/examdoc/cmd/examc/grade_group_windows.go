package main

import "os/exec"

// ownGroup does nothing: runGrade refuses to run on Windows.
func ownGroup(*exec.Cmd) (end func()) { return func() {} }
