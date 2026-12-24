package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	binaryName         = "downbad-agent.exe"
	serviceName        = "DownBadAgent"
	serviceDisplayName = "down bad Agent"
)

func agentDir() (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "DownBadAgent"), nil
}

func createServiceDirectory(dir string, sid *windows.SID) error {
	// Protect the ACL from ProgramData inheritance. The service may read its
	// credential and run its executable, and only administrators may change them.
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;GRGX;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	return windows.CreateDirectory(path, &sa)
}

func connectManager() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errors.New("open PowerShell as Administrator to manage the down bad service")
	}
	return m, err
}

func install(dir string, e enrollment) (err error) {
	if e.Docker {
		return errors.New("Windows service installs support host metrics and private checks. Clear Docker monitoring and get a fresh install command")
	}
	if base := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(base) {
		if _, err := os.Stat(filepath.Join(base, "DownBadAgent", "agent.json")); err == nil {
			return errors.New("uninstall the down bad login agent from the original Windows account before installing the service")
		}
	}
	m, err := connectManager()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.CreateService(serviceName, filepath.Join(dir, binaryName), mgr.Config{
		DisplayName:      serviceDisplayName,
		Description:      "Reports host resource usage and configured private checks to down bad. Starts at boot and runs when users sign out.",
		ServiceStartName: `NT AUTHORITY\LocalService`,
		SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
		StartType:        mgr.StartDisabled,
		ErrorControl:     mgr.ErrorNormal,
	}, "service")
	if err != nil {
		return fmt.Errorf("register %s (use start or uninstall for an existing installation): %w", serviceDisplayName, err)
	}
	defer s.Close()
	ready := false
	defer func() {
		if !ready {
			err = errors.Join(err, s.Delete())
		}
	}()
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+serviceName)
	if err != nil {
		return fmt.Errorf("look up service identity: %w", err)
	}
	if err = createServiceDirectory(dir, sid); err != nil {
		return fmt.Errorf("create protected installation folder %s: %w", dir, err)
	}
	defer func() {
		if !ready {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	if err = eventlog.InstallAsEventCreate(serviceName, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
		return fmt.Errorf("register the Windows Application log source: %w", err)
	}
	defer func() {
		if !ready {
			err = errors.Join(err, eventlog.Remove(serviceName))
		}
	}()
	if err = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
		{Type: mgr.NoAction},
	}, 86400); err != nil {
		return err
	}
	if err = writeInstall(dir, e); err != nil {
		return err
	}
	ready = true
	fmt.Println("Installed the down bad Agent Windows service in", dir)
	if err = startService(s); err != nil {
		return fmt.Errorf("installed, but the service could not start. Run start from the installed executable to retry: %w", err)
	}
	return nil
}

func openService(m *mgr.Mgr, dir string) (*mgr.Service, error) {
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil, err
	}
	c, err := s.Config()
	if err == nil {
		var args []string
		args, err = windows.DecomposeCommandLine(c.BinaryPathName)
		if err == nil && (len(args) != 2 || !strings.EqualFold(args[0], filepath.Join(dir, binaryName)) || args[1] != "service") {
			err = errors.New("the registered DownBadAgent service points to a different installation")
		}
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func setStartup(s *mgr.Service, startType uint32) error {
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, startType, windows.SERVICE_NO_CHANGE,
		nil, nil, nil, nil, nil, nil, nil)
}

func start(dir string) error {
	if _, err := loadConfig(dir); err != nil {
		return err
	}
	m, err := connectManager()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := openService(m, dir)
	if err != nil {
		return err
	}
	defer s.Close()
	return startService(s)
}

func startService(s *mgr.Service) error {
	if err := setStartup(s, mgr.StartAutomatic); err != nil {
		return err
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	if err := waitService(s, svc.Running, svc.Stopped); err != nil {
		return err
	}
	fmt.Println("down bad Agent is running and starts at boot. Check Infrastructure for the first report.")
	return nil
}

func waitService(s *mgr.Service, want, fail svc.State) error {
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == want {
			return nil
		}
		if status.State == fail {
			return errors.New("down bad Agent stopped during startup. Check the Windows Application log")
		}
	}
	return errors.New("timed out waiting for down bad Agent. Check the Windows Application log")
}

func uninstall(dir string) error {
	m, err := connectManager()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := openService(m, dir)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := setStartup(s, mgr.StartDisabled); err != nil {
		return err
	}
	status, err := s.Query()
	if err != nil {
		return err
	}
	if status.State == svc.StartPending {
		if err := waitService(s, svc.Running, svc.Stopped); err != nil {
			// Startup may have failed and left the already-disabled service stopped.
			if status, queryErr := s.Query(); queryErr != nil || status.State != svc.Stopped {
				return err
			}
		}
	}
	if status.State != svc.Stopped && status.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return err
		}
	}
	if err := waitService(s, svc.Stopped, 0); err != nil {
		return err
	}
	if err := removeLocalConfig(dir); err != nil {
		return err
	}
	if err := eventlog.Remove(serviceName); err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return err
	}
	if err := s.Delete(); err != nil {
		return err
	}
	fmt.Println("Windows service and local credentials removed. Remove the application folder after exit:", dir)
	return nil
}

func runService(dir string) error {
	return svc.Run(serviceName, agentService{dir: dir})
}

type agentService struct{ dir string }

func (s agentService) Execute(_ []string, requests <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	statuses <- svc.Status{State: svc.StartPending}
	events, err := eventlog.Open(serviceName)
	if err != nil {
		return false, uint32(windows.ERROR_OPEN_FAILED)
	}
	defer events.Close()
	c, err := loadConfig(s.dir)
	if err != nil {
		events.Error(3, "down bad Agent could not read its configuration. Check the installation folder and permissions.")
		return false, uint32(windows.ERROR_INVALID_DATA)
	}
	return serve(requests, statuses, func(ctx context.Context) {
		events.Info(1, "down bad Agent started. It reports host metrics and configured private checks every 30 seconds.")
		defer events.Info(2, "down bad Agent stopped.")
		var lastWarning time.Time
		run(ctx, s.dir, c, func(error) {
			if time.Since(lastWarning) >= 5*time.Minute {
				events.Warning(4, "down bad Agent could not collect or send a report. Check the machine and its connection to the dashboard.")
				lastWarning = time.Now()
			}
		})
	})
}

func serve(requests <-chan svc.ChangeRequest, statuses chan<- svc.Status, monitor func(context.Context)) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		monitor(ctx)
	}()
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	statuses <- status
	for {
		select {
		case <-finished:
			return false, uint32(windows.ERROR_PROCESS_ABORTED)
		case request, ok := <-requests:
			if !ok || request.Cmd == svc.Stop || request.Cmd == svc.Shutdown {
				statuses <- svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 5000}
				cancel()
				<-finished
				return false, 0
			}
			if request.Cmd == svc.Interrogate {
				statuses <- status
			}
		}
	}
}
