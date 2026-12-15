//go:build !windows

package netprobe

import "os/exec"

func configureProbeCmd(_ *exec.Cmd) {}
