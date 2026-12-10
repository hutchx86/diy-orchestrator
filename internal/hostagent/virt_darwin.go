//go:build darwin

package hostagent

import (
	"os/exec"
	"strings"
)

func detectVirtualization() (string, string) {
	guest := ""
	if out, err := exec.Command("sysctl", "-n", "kern.hv_vmm_present").Output(); err == nil {
		if strings.TrimSpace(string(out)) == "1" {
			guest = "unknown"
		}
	}
	host := ""
	for _, probe := range []struct {
		process string
		kind    string
	}{
		{"qemu-system-x86_64", "qemu"},
		{"qemu-system-aarch64", "qemu"},
		{"vmware-vmx", "vmware"},
		{"VBoxHeadless", "virtualbox"},
		{"prl_vm_app", "parallels"},
	} {
		if err := exec.Command("pgrep", "-x", probe.process).Run(); err == nil {
			host = probe.kind
			break
		}
	}
	return guest, host
}
