//go:build windows

package manager

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "FireflyNetdisk"

func hideCmdWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// openReadOnlyService opens the SCM and the service with query-only rights.
// A non-elevated manager cannot call mgr.Connect() (SC_MANAGER_ALL_ACCESS) or
// m.OpenService() (SERVICE_ALL_ACCESS), but it can still observe service state.
func openReadOnlyService() (windows.Handle, *mgr.Service, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, nil, err
	}
	name, err := windows.UTF16PtrFromString(serviceName)
	if err != nil {
		_ = windows.CloseServiceHandle(m)
		return 0, nil, err
	}
	h, err := windows.OpenService(m, name, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		_ = windows.CloseServiceHandle(m)
		return 0, nil, err
	}
	return m, &mgr.Service{Name: serviceName, Handle: h}, nil
}

func serviceInstalled() (bool, error) {
	m, s, err := openReadOnlyService()
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return false, nil
		}
		// Fallback for elevated contexts where the read-only handle is unavailable.
		mgrConn, cerr := mgr.Connect()
		if cerr != nil {
			return false, err
		}
		defer mgrConn.Disconnect()
		if svcHandle, oerr := mgrConn.OpenService(serviceName); oerr == nil {
			_ = svcHandle.Close()
			return true, nil
		} else if errors.Is(oerr, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return false, nil
		}
		return false, err
	}
	_ = s.Close()
	_ = windows.CloseServiceHandle(m)
	return true, nil
}

func serviceQuery() (string, error) {
	m, s, err := openReadOnlyService()
	if err != nil {
		return "", err
	}
	defer s.Close()
	defer windows.CloseServiceHandle(m)
	st, err := s.Query()
	if err != nil {
		return "", err
	}
	switch st.State {
	case svc.Running:
		return "running", nil
	case svc.Stopped:
		return "stopped", nil
	case svc.StartPending:
		return "start_pending", nil
	case svc.StopPending:
		return "stop_pending", nil
	case svc.Paused:
		return "paused", nil
	default:
		return "unknown", nil
	}
}

func waitServiceState(want svc.State, timeout time.Duration) error {
	m, s, err := openReadOnlyService()
	if err != nil {
		return err
	}
	defer s.Close()
	defer windows.CloseServiceHandle(m)
	deadline := time.Now().Add(timeout)
	last := svc.State(0)
	for {
		st, err := s.Query()
		if err == nil {
			last = st.State
			if st.State == want {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service did not reach state %d (currently %d)", want, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func serviceStart() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	st, err := s.Query()
	if err == nil && st.State == svc.Running {
		return nil
	}
	if err := s.Start(); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "already running") {
			return nil
		}
		return err
	}
	return waitServiceState(svc.Running, 10*time.Second)
}

func serviceStop() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	st, err := s.Query()
	if err == nil && st.State == svc.Stopped {
		return nil
	}
	if _, err := s.Control(svc.Stop); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not started") || strings.Contains(strings.ToLower(err.Error()), "stopped") {
			return nil
		}
		return err
	}
	return waitServiceState(svc.Stopped, 12*time.Second)
}

func serviceStartType() (string, error) {
	m, s, err := openReadOnlyService()
	if err != nil {
		return "", err
	}
	defer s.Close()
	defer windows.CloseServiceHandle(m)
	cfg, err := s.Config()
	if err != nil {
		return "", err
	}
	switch cfg.StartType {
	case mgr.StartAutomatic:
		return "automatic", nil
	case mgr.StartManual:
		return "manual", nil
	case mgr.StartDisabled:
		return "disabled", nil
	default:
		return "unknown", nil
	}
}

func serviceEnsureAuto() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return err
	}
	if cfg.StartType != mgr.StartAutomatic {
		cfg.StartType = mgr.StartAutomatic
		if err := s.UpdateConfig(cfg); err != nil {
			return err
		}
	}
	st, err := s.Query()
	if err == nil && st.State != svc.Running {
		_ = s.Start()
	}
	_ = waitServiceState(svc.Running, 8*time.Second)
	return nil
}

func serviceInstall(exe, cfgPath string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		s.Close()
		return serviceEnsureAuto()
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "Firefly Netdisk",
		Description: "Firefly 自托管网盘服务端（HTTP + WebDAV + SQLite）",
		StartType:   mgr.StartAutomatic,
	}, "-config", cfgPath)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		// Fall back to waiting for the service to be reported running.
		if werr := waitServiceState(svc.Running, 10*time.Second); werr != nil {
			return fmt.Errorf("service installed but failed to start: %v (%v)", err, werr)
		}
	}
	return waitServiceState(svc.Running, 10*time.Second)
}

func serviceUninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return err
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		_, _ = s.Control(svc.Stop)
		_ = waitServiceState(svc.Stopped, 12*time.Second)
	}
	return s.Delete()
}
