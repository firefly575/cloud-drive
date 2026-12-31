//go:build windows

package service

import (
	"context"
	"log"
	"time"

	"golang.org/x/sys/windows/svc"
)

const Name = "FireflyNetdisk"

// IsWindowsService reports whether the process was started by the Service Control Manager.
func IsWindowsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

type handler struct {
	run  func(ctx context.Context) error
	logf func(format string, args ...any)
}

func (h *handler) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	changes <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case err := <-done:
			if err != nil {
				h.logf("service run loop exited: %v", err)
			}
			changes <- svc.Status{State: svc.StopPending}
			return false, 0
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(12 * time.Second):
					h.logf("service shutdown timed out")
				}
				return false, 0
			}
		}
	}
}

// RunAsService blocks while running under the Windows Service Control Manager.
func RunAsService(run func(ctx context.Context) error) error {
	h := &handler{run: run, logf: log.Printf}
	return svc.Run(Name, h)
}
