//go:build windows

package hardware

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

func collect() []string {
	parts := []string{"os=windows"}

	if key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		defer key.Close()
		if value, _, err := key.GetStringValue("MachineGuid"); err == nil {
			if v := normalize(value); v != "" {
				parts = append(parts, "machine-guid="+v)
			}
		}
	}

	if value := powershell(`(Get-CimInstance Win32_ComputerSystemProduct).UUID`); useful(normalize(value)) {
		parts = append(parts, "smbios-uuid="+normalize(value))
	}
	if value := powershell(`(Get-CimInstance Win32_BaseBoard).SerialNumber`); useful(normalize(value)) {
		parts = append(parts, "board-serial="+normalize(value))
	}
	if value := powershell(`(Get-CimInstance Win32_DiskDrive | Where-Object { $_.SerialNumber } | Select-Object -First 1 -ExpandProperty SerialNumber)`); useful(normalize(value)) {
		parts = append(parts, "disk-serial="+normalize(value))
	}
	return parts
}

func powershell(script string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
