//go:build linux

package hostagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// detectVirtualization returns the guest hypervisor and evidence that this
// host itself runs virtual machines. Guest detection is reliable through
// systemd, DMI and the CPUID hypervisor flag. Hypervisor detection is
// evidence-based: Proxmox, Xen dom0, a running libvirt socket, or an active
// QEMU/VMware/VirtualBox process. A machine that merely supports KVM is not
// labelled a hypervisor.
func detectVirtualization() (string, string) {
	guest := guestFromSystemd()
	if guest == "" {
		guest = guestFromDMI("/sys")
	}
	if guest == "" {
		guest = guestFromXen("/sys")
	}
	if guest == "" {
		guest = guestFromCPUInfo("/proc")
	}
	return guest, hypervisorFromPaths("/etc", "/run", "/proc")
}

func guestFromSystemd() string {
	out, err := exec.Command("systemd-detect-virt", "--vm").Output()
	if err != nil {
		return ""
	}
	name := strings.ToLower(strings.TrimSpace(string(out)))
	switch name {
	case "", "none":
		return ""
	case "microsoft":
		return "hyperv"
	case "oracle":
		return "virtualbox"
	default:
		return name
	}
}

func guestFromDMI(sysRoot string) string {
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(sysRoot, "class", "dmi", "id", name))
		if err != nil {
			return ""
		}
		return string(data)
	}
	hay := strings.ToLower(read("product_name") + " " + read("sys_vendor") + " " + read("bios_vendor"))
	switch {
	case strings.Contains(hay, "vmware"):
		return "vmware"
	case strings.Contains(hay, "virtualbox") || strings.Contains(hay, "vbox"):
		return "virtualbox"
	case strings.Contains(hay, "xen"):
		return "xen"
	case strings.Contains(hay, "bochs"):
		return "bochs"
	case strings.Contains(hay, "parallels"):
		return "parallels"
	case strings.Contains(hay, "hyper-v") || (strings.Contains(hay, "microsoft") && strings.Contains(hay, "virtual machine")):
		return "hyperv"
	case strings.Contains(hay, "qemu"):
		return "qemu"
	case strings.Contains(hay, "kvm"):
		return "kvm"
	case strings.Contains(hay, "google"):
		return "gce"
	case strings.Contains(hay, "amazon"):
		return "ec2"
	case strings.Contains(hay, "openstack"):
		return "openstack"
	default:
		return ""
	}
}

func guestFromXen(sysRoot string) string {
	data, err := os.ReadFile(filepath.Join(sysRoot, "hypervisor", "type"))
	if err != nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(string(data)), "xen") {
		return "xen"
	}
	return ""
}

func guestFromCPUInfo(procRoot string) string {
	data, err := os.ReadFile(filepath.Join(procRoot, "cpuinfo"))
	if err != nil {
		return ""
	}
	if strings.Contains(strings.ToLower(string(data)), " hypervisor") {
		// The CPUID hypervisor present bit is set, but the hypervisor did not
		// expose a recognisable vendor through systemd or DMI.
		return "unknown"
	}
	return ""
}

func hypervisorFromPaths(etcRoot, runRoot, procRoot string) string {
	if info, err := os.Stat(filepath.Join(etcRoot, "pve")); err == nil && info.IsDir() {
		return "proxmox"
	}
	if data, err := os.ReadFile(filepath.Join(procRoot, "xen", "capabilities")); err == nil &&
		strings.Contains(string(data), "control_d") {
		return "xen"
	}
	if _, err := os.Stat(filepath.Join(runRoot, "libvirt", "libvirt-sock")); err == nil {
		return "libvirt"
	}
	if _, err := os.Stat(filepath.Join(runRoot, "libvirtd.pid")); err == nil {
		return "libvirt"
	}
	return vmProcess(procRoot)
}

func vmProcess(procRoot string) string {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(procRoot, name, "comm"))
		if err != nil {
			continue
		}
		switch process := strings.TrimSpace(string(comm)); {
		case strings.HasPrefix(process, "qemu-system") || process == "qemu-kvm":
			return "qemu"
		case process == "vmware-vmx":
			return "vmware"
		case process == "VBoxHeadless":
			return "virtualbox"
		case process == "prl_vm_app":
			return "parallels"
		}
	}
	return ""
}
