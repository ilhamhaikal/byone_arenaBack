//go:build !windows

package hardware

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func collect() []string {
	parts := []string{"os=" + runtime.GOOS}

	addFile := func(label, path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		if value := normalize(string(data)); useful(value) {
			parts = append(parts, label+"="+value)
		}
	}

	addFile("machine-id", "/etc/machine-id")
	addFile("smbios-uuid", "/sys/class/dmi/id/product_uuid")
	addFile("board-serial", "/sys/class/dmi/id/board_serial")
	addFile("product-serial", "/sys/class/dmi/id/product_serial")

	disks, _ := filepath.Glob("/sys/block/*/device/serial")
	for _, path := range disks {
		base := filepath.Base(filepath.Dir(filepath.Dir(path)))
		if strings.HasPrefix(base, "loop") || strings.HasPrefix(base, "dm-") {
			continue
		}
		addFile("disk-serial", path)
		break
	}

	if runtime.GOOS == "darwin" {
		if value := command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice"); value != "" {
			for _, line := range strings.Split(value, "\n") {
				if strings.Contains(line, "IOPlatformUUID") {
					if idx := strings.LastIndex(line, "="); idx >= 0 {
						uuid := strings.Trim(strings.TrimSpace(line[idx+1:]), `"`)
						if useful(normalize(uuid)) {
							parts = append(parts, "platform-uuid="+normalize(uuid))
						}
					}
				}
			}
		}
	}
	return parts
}

func command(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
