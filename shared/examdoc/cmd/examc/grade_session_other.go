//go:build !linux && !windows

package main

// sessionMembers finds nothing where there is no /proc: the programs of grade's process group are ended, and one that made a group of its own
// (as GNU timeout does) is left to end by itself.
func sessionMembers(int) []int { return nil }
