//go:build linux

package hostagent

import (
	"os"
	"path/filepath"
	"testing"
)

func writeVirtFixture(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGuestFromDMI(t *testing.T) {
	for _, tc := range []struct {
		name    string
		product string
		vendor  string
		want    string
	}{
		{"kvm", "KVM", "Red Hat", "kvm"},
		{"qemu", "Standard PC (Q35 + ICH9, 2009)", "QEMU", "qemu"},
		{"vmware", "VMware Virtual Platform", "VMware, Inc.", "vmware"},
		{"virtualbox", "VirtualBox", "innotek GmbH", "virtualbox"},
		{"hyperv", "Virtual Machine", "Microsoft Corporation", "hyperv"},
		{"bare", "PowerEdge R650", "Dell Inc.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeVirtFixture(t, root, "class/dmi/id/product_name", tc.product+"\n")
			writeVirtFixture(t, root, "class/dmi/id/sys_vendor", tc.vendor+"\n")
			if got := guestFromDMI(root); got != tc.want {
				t.Fatalf("guestFromDMI = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGuestFromCPUInfo(t *testing.T) {
	root := t.TempDir()
	writeVirtFixture(t, root, "cpuinfo", "flags : fpu vme hypervisor\n")
	if got := guestFromCPUInfo(root); got != "unknown" {
		t.Fatalf("guestFromCPUInfo = %q", got)
	}
	writeVirtFixture(t, root, "cpuinfo", "flags : fpu vme vmx\n")
	if got := guestFromCPUInfo(root); got != "" {
		t.Fatalf("bare metal guestFromCPUInfo = %q", got)
	}
}

func TestHypervisorFromPaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(etc, run, proc string)
		want string
	}{
		{"proxmox", func(etc, run, proc string) {
			if err := os.MkdirAll(filepath.Join(etc, "pve"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "proxmox"},
		{"xen", func(etc, run, proc string) {
			writeVirtFixture(t, proc, "xen/capabilities", "control_d\n")
		}, "xen"},
		{"libvirt", func(etc, run, proc string) {
			writeVirtFixture(t, run, "libvirt/libvirt-sock", "")
		}, "libvirt"},
		{"qemu", func(etc, run, proc string) {
			writeVirtFixture(t, proc, "4242/comm", "qemu-system-x86\n")
		}, "qemu"},
		{"bare", func(etc, run, proc string) {}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			etc, run, proc := t.TempDir(), t.TempDir(), t.TempDir()
			tc.set(etc, run, proc)
			if got := hypervisorFromPaths(etc, run, proc); got != tc.want {
				t.Fatalf("hypervisorFromPaths = %q, want %q", got, tc.want)
			}
		})
	}
}
