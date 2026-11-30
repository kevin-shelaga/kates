//go:build !darwin && !linux

package main

import "os"

// redirectStderr does nothing on this platform; klog and gRPC output is still
// silenced by quietLogs. The terminal is os.Stderr.
func redirectStderr(string) (restore func(replay bool), terminal *os.File, err error) {
	return func(bool) {}, os.Stderr, nil
}
