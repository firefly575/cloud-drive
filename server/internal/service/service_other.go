//go:build !windows

package service

import (
	"context"
	"errors"
)

const Name = "FireflyNetdisk"

func IsWindowsService() bool { return false }

func RunAsService(run func(ctx context.Context) error) error {
	return errors.New("windows service mode is only supported on Windows")
}
