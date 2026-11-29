//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"
)

// isWindowsService mendeteksi apakah proses dijalankan oleh Service Control
// Manager (SCM), bukan dari console.
func isWindowsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// runWindowsService menjalankan server di bawah SCM. Service harus dibuat
// dengan `sc create` (dilakukan installer) dan binary ini yang menangani
// protokol start/stop.
func runWindowsService() error {
	err := svc.Run(serviceName, &serviceHandler{})
	if err != nil {
		writeServiceError(err)
	}
	return err
}

type serviceHandler struct{}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown

	changes <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- runServer(ctx)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: accepted}

	for {
		select {
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending, Accepts: accepted}
				cancel()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
				}
				return false, 0
			}
		case err := <-done:
			if err != nil {
				writeServiceError(err)
				return false, 1
			}
			return false, 0
		}
	}
}

// writeServiceError menyimpan kegagalan startup ke file karena stdout service
// tidak terlihat. File ini juga dibaca installer saat health check gagal.
func writeServiceError(err error) {
	base := os.Getenv("PROGRAMDATA")
	if base == "" {
		base = `C:\ProgramData`
	}
	path := filepath.Join(base, "ByoneArena", "logs", "service-error.log")
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		return
	}
	file, openErr := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if openErr != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %v\n", time.Now().Format(time.RFC3339), err)
}
