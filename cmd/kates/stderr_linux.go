package main

import "golang.org/x/sys/unix"

// dupFD makes newfd a copy of oldfd. Dup3 is used because Dup2 does not exist
// on every linux architecture (arm64 has only dup3).
func dupFD(oldfd, newfd int) error { return unix.Dup3(oldfd, newfd, 0) }
