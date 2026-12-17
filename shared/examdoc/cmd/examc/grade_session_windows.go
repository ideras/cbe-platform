package main

import "os/exec"

// ownSession does nothing: runGrade refuses to run on Windows.
func ownSession(*exec.Cmd) (end func()) { return func() {} }
