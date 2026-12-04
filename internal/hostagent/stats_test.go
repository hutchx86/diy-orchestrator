package hostagent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func fakeStatfs(_ string, stat *syscall.Statfs_t) error {
	*stat = syscall.Statfs_t{Bsize: 4096, Blocks: 1000, Bfree: 250}
	return nil
}

func testCollector(t *testing.T) *Collector {
	t.Helper()
	dir := t.TempDir()
	c := &Collector{
		ProcStat:      filepath.Join(dir, "stat"),
		ProcMeminfo:   filepath.Join(dir, "meminfo"),
		ProcUptime:    filepath.Join(dir, "uptime"),
		ProcLoadavg:   filepath.Join(dir, "loadavg"),
		OSRelease:     filepath.Join(dir, "os-release"),
		KernelRelease: filepath.Join(dir, "osrelease"),
		DiskPath:      "/",
		ThermalGlobs:  []string{filepath.Join(dir, "temp")},
		Statfs:        fakeStatfs,
	}
	writeFixture(t, c.ProcStat, "cpu  100 0 100 800 0 0 0 0 0 0\n")
	writeFixture(t, c.ProcMeminfo, "MemTotal:       1000 kB\nMemAvailable:    400 kB\n")
	writeFixture(t, c.ProcUptime, "12345.67 2000.00\n")
	writeFixture(t, c.ProcLoadavg, "0.50 0.75 1.25 1/100 1234\n")
	writeFixture(t, c.OSRelease, "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nNAME=\"Debian GNU/Linux\"\nVERSION_ID=\"13\"\n")
	writeFixture(t, c.KernelRelease, "6.12.0-test\n")
	writeFixture(t, c.ThermalGlobs[0], "45000\n")
	return c
}

func TestCollectStats(t *testing.T) {
	c := testCollector(t)

	first, err := c.Collect()
	if err != nil {
		t.Fatalf("first Collect: %v", err)
	}
	if first.CPUPercent != nil {
		t.Fatalf("first CPU sample = %v, want nil until a baseline exists", *first.CPUPercent)
	}
	if first.MemTotal != 1000*1024 || first.MemUsed != 600*1024 {
		t.Fatalf("memory = %d/%d, want %d/%d", first.MemUsed, first.MemTotal, 600*1024, 1000*1024)
	}
	if first.Load1 == nil || *first.Load1 != 0.5 || first.Load5 == nil || *first.Load5 != 0.75 || first.Load15 == nil || *first.Load15 != 1.25 {
		t.Fatalf("load = %v/%v/%v", first.Load1, first.Load5, first.Load15)
	}
	if first.DiskTotal != 1000*4096 || first.DiskUsed != 750*4096 {
		t.Fatalf("disk = %d/%d, want %d/%d", first.DiskUsed, first.DiskTotal, 750*4096, 1000*4096)
	}
	if first.TempCelsius == nil || *first.TempCelsius != 45 {
		t.Fatalf("temp = %v, want 45", first.TempCelsius)
	}
	if first.OS != "Debian GNU/Linux 13 (trixie)" {
		t.Fatalf("OS = %q", first.OS)
	}
	if first.Kernel != "6.12.0-test" {
		t.Fatalf("kernel = %q", first.Kernel)
	}
	if first.Arch != runtime.GOARCH {
		t.Fatalf("arch = %q, want %q", first.Arch, runtime.GOARCH)
	}
	if first.Uptime != 12345 {
		t.Fatalf("uptime = %d, want 12345", first.Uptime)
	}

	writeFixture(t, c.ProcStat, "cpu  200 0 200 1400 0 0 0 0 0 0\n")
	second, err := c.Collect()
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if second.CPUPercent == nil || *second.CPUPercent != 25 {
		t.Fatalf("CPU = %v, want 25", second.CPUPercent)
	}
}

func TestCollectReportsCoreFailure(t *testing.T) {
	c := testCollector(t)
	if err := os.Remove(c.ProcMeminfo); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Collect(); err == nil || !strings.Contains(err.Error(), "meminfo") {
		t.Fatalf("Collect error = %v, want a meminfo error", err)
	}
}

func TestMemoryFallsBackWhenMemAvailableMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meminfo")
	writeFixture(t, path, "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 100 kB\nSReclaimable: 50 kB\n")
	c := &Collector{ProcMeminfo: path}
	used, total, err := c.memory()
	if err != nil {
		t.Fatal(err)
	}
	if total != 1000*1024 || used != 700*1024 {
		t.Fatalf("memory = %d/%d, want %d/%d", used, total, 700*1024, 1000*1024)
	}
}

func TestParseTemperature(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"45000\n", 45, true},
		{"-5000\n", -5, true},
		{"45.5\n", 45.5, true},
		{"nope\n", 0, false},
		{"200000\n", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, err := parseTemperature(c.in)
		if (err == nil) != c.ok {
			t.Errorf("parseTemperature(%q) error = %v, want ok=%v", c.in, err, c.ok)
			continue
		}
		if c.ok && got != c.want {
			t.Errorf("parseTemperature(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseOSRelease(t *testing.T) {
	got := parseOSRelease([]byte("NAME=\"Alpine Linux\"\nVERSION_ID=3.20\n"))
	if got != "Alpine Linux 3.20" {
		t.Fatalf("parseOSRelease = %q", got)
	}
	got = parseOSRelease([]byte("PRETTY_NAME='Custom OS'\n"))
	if got != "Custom OS" {
		t.Fatalf("parseOSRelease pretty = %q", got)
	}
}
