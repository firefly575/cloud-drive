//go:build !windows

package manager

import (
	"errors"
	"os/exec"
)

const serviceName = "FireflyNetdisk"

var errUnsupported = errors.New("Windows service control is only available on Windows")

func hideCmdWindow(cmd *exec.Cmd)               {}
func serviceInstalled() (bool, error)           { return false, nil }
func serviceQuery() (string, error)             { return "", errUnsupported }
func serviceStart() error                       { return errUnsupported }
func serviceStop() error                        { return errUnsupported }
func serviceStartType() (string, error)         { return "", errUnsupported }
func serviceEnsureAuto() error                  { return errUnsupported }
func serviceInstall(exe, cfgPath string) error  { return errUnsupported }
func serviceUninstall() error                   { return errUnsupported }
