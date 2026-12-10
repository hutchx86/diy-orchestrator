package hostagent

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Stats is one host snapshot. Optional readings are nil or zero when the
// platform does not expose them.
type Stats struct {
	CPUPercent  *float64
	MemUsed     uint64
	MemTotal    uint64
	DiskUsed    uint64
	DiskTotal   uint64
	TempCelsius *float64
	Load1       *float64
	Load5       *float64
	Load15      *float64
	OS          string
	Kernel      string
	Arch        string
	Uptime      int64
	// Guest is the hypervisor this host runs under, such as kvm or vmware.
	// Hypervisor is evidence that this host runs virtual machines, such as
	// proxmox or libvirt. VirtKnown separates "detected bare metal" from an
	// older agent that did not look at all.
	Guest      string
	Hypervisor string
	VirtKnown  bool
}

// Collector reads host statistics from procfs and sysfs. Fields are exported so
// tests can point at a fixture tree.
type Collector struct {
	ProcStat      string
	ProcMeminfo   string
	ProcUptime    string
	ProcLoadavg   string
	OSRelease     string
	KernelRelease string
	DiskPath      string
	ThermalGlobs  []string
	Statfs        func(string, *syscall.Statfs_t) error
	// Virt is injected so tests do not read the real machine. Production sets
	// detectVirtualization.
	Virt func() (guest, hypervisor string)

	mu      sync.Mutex
	prevCPU *cpuSample
}

type cpuSample struct {
	total uint64
	idle  uint64
}

// NewCollector returns a collector for the running Linux host.
func NewCollector() *Collector {
	return &Collector{
		ProcStat:      "/proc/stat",
		ProcMeminfo:   "/proc/meminfo",
		ProcUptime:    "/proc/uptime",
		ProcLoadavg:   "/proc/loadavg",
		OSRelease:     "/etc/os-release",
		KernelRelease: "/proc/sys/kernel/osrelease",
		DiskPath:      "/",
		ThermalGlobs: []string{
			"/sys/class/thermal/thermal_zone*/temp",
			"/sys/class/hwmon/hwmon*/temp*_input",
		},
		Statfs: syscall.Statfs,
		Virt:   detectVirtualization,
	}
}

// Collect reads one snapshot. A missing CPU baseline is not an error: the first
// call records it and later calls return a percentage. Temperature and the
// static OS facts are optional; CPU, memory and disk failures are returned.
func (c *Collector) Collect() (Stats, error) {
	if c == nil {
		return Stats{}, errors.New("hostagent: nil collector")
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if runtime.GOOS == "darwin" {
		st, err := c.collectDarwin()
		if c.Virt != nil {
			st.Guest, st.Hypervisor = c.Virt()
			st.VirtKnown = true
		}
		return st, err
	}

	var errs []error
	st := Stats{Arch: runtime.GOARCH}

	cpu, err := c.cpuPercent()
	if err != nil {
		errs = append(errs, err)
	} else {
		st.CPUPercent = cpu
	}

	used, total, err := c.memory()
	if err != nil {
		errs = append(errs, err)
	} else {
		st.MemUsed, st.MemTotal = used, total
	}

	used, total, err = c.disk()
	if err != nil {
		errs = append(errs, err)
	} else {
		st.DiskUsed, st.DiskTotal = used, total
	}

	temp, err := c.temperature()
	if err != nil {
		errs = append(errs, err)
	} else {
		st.TempCelsius = temp
	}

	if load1, load5, load15, ok := c.loadAverage(); ok {
		st.Load1, st.Load5, st.Load15 = &load1, &load5, &load15
	}
	st.OS = c.osDistribution()
	st.Kernel = c.kernel()
	st.Uptime = c.uptime()
	if c.Virt != nil {
		st.Guest, st.Hypervisor = c.Virt()
		st.VirtKnown = true
	}

	return st, errors.Join(errs...)
}

func (c *Collector) cpuPercent() (*float64, error) {
	data, err := os.ReadFile(c.ProcStat)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", c.ProcStat, err)
	}
	cur, err := parseCPUStat(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", c.ProcStat, err)
	}
	prev := c.prevCPU
	c.prevCPU = &cur
	if prev == nil || cur.total <= prev.total {
		return nil, nil
	}
	total := cur.total - prev.total
	idle := uint64(0)
	if cur.idle > prev.idle {
		idle = cur.idle - prev.idle
	}
	if idle > total {
		idle = total
	}
	pct := float64(total-idle) / float64(total) * 100
	pct = math.Round(pct*10) / 10
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return &pct, nil
}

func parseCPUStat(data []byte) (cpuSample, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || fields[0] != "cpu" {
			continue
		}
		if len(fields) < 5 {
			return cpuSample{}, fmt.Errorf("cpu line has %d fields", len(fields))
		}
		var total uint64
		for i := 1; i < len(fields) && i <= 8; i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				return cpuSample{}, fmt.Errorf("field %d: %w", i, err)
			}
			total += v
		}
		idle, err := strconv.ParseUint(fields[4], 10, 64)
		if err != nil {
			return cpuSample{}, fmt.Errorf("idle: %w", err)
		}
		if len(fields) > 5 {
			iowait, err := strconv.ParseUint(fields[5], 10, 64)
			if err != nil {
				return cpuSample{}, fmt.Errorf("iowait: %w", err)
			}
			idle += iowait
		}
		return cpuSample{total: total, idle: idle}, nil
	}
	if err := sc.Err(); err != nil {
		return cpuSample{}, err
	}
	return cpuSample{}, errors.New("no aggregate cpu line")
}

func (c *Collector) memory() (used, total uint64, err error) {
	data, err := os.ReadFile(c.ProcMeminfo)
	if err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", c.ProcMeminfo, err)
	}
	vals, err := parseMeminfo(data)
	if err != nil {
		return 0, 0, fmt.Errorf("parse %s: %w", c.ProcMeminfo, err)
	}
	totalKB := vals["MemTotal"]
	if totalKB == 0 {
		return 0, 0, errors.New("MemTotal is missing")
	}
	availKB, ok := vals["MemAvailable"]
	if !ok {
		availKB = vals["MemFree"] + vals["Buffers"] + vals["Cached"] + vals["SReclaimable"]
	}
	if availKB > totalKB {
		availKB = totalKB
	}
	return (totalKB - availKB) * 1024, totalKB * 1024, nil
}

func parseMeminfo(data []byte) (map[string]uint64, error) {
	vals := make(map[string]uint64)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		vals[key] = v
	}
	return vals, sc.Err()
}

func (c *Collector) disk() (used, total uint64, err error) {
	var stat syscall.Statfs_t
	fn := c.Statfs
	if fn == nil {
		fn = syscall.Statfs
	}
	path := c.DiskPath
	if path == "" {
		path = "/"
	}
	if err := fn(path, &stat); err != nil {
		return 0, 0, fmt.Errorf("statfs %s: %w", path, err)
	}
	total = uint64(stat.Blocks) * uint64(stat.Bsize)
	free := uint64(stat.Bfree) * uint64(stat.Bsize)
	if free > total {
		free = total
	}
	return total - free, total, nil
}

func (c *Collector) temperature() (*float64, error) {
	for _, pattern := range c.ThermalGlobs {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("thermal glob %s: %w", pattern, err)
		}
		sort.Strings(matches)
		for _, path := range matches {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			temp, err := parseTemperature(string(data))
			if err != nil {
				continue
			}
			return &temp, nil
		}
	}
	return nil, nil
}

func parseTemperature(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("empty temperature")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if math.Abs(v) > 1000 {
		v /= 1000
	}
	if v < -40 || v > 150 {
		return 0, fmt.Errorf("temperature %g outside plausible range", v)
	}
	return math.Round(v*10) / 10, nil
}

func (c *Collector) osDistribution() string {
	data, err := os.ReadFile(c.OSRelease)
	if err != nil {
		return ""
	}
	return parseOSRelease(data)
}

func parseOSRelease(data []byte) string {
	vals := make(map[string]string)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vals[key] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	if pretty := vals["PRETTY_NAME"]; pretty != "" {
		return pretty
	}
	name := vals["NAME"]
	version := vals["VERSION_ID"]
	switch {
	case name != "" && version != "":
		return name + " " + version
	case name != "":
		return name
	case version != "":
		return version
	default:
		return ""
	}
}

func (c *Collector) kernel() string {
	data, err := os.ReadFile(c.KernelRelease)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (c *Collector) loadAverage() (load1, load5, load15 float64, ok bool) {
	data, err := os.ReadFile(c.ProcLoadavg)
	if err != nil {
		return 0, 0, 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0, false
	}
	values := make([]float64, 3)
	for i := range values {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || v < 0 {
			return 0, 0, 0, false
		}
		values[i] = v
	}
	return values[0], values[1], values[2], true
}

func (c *Collector) uptime() int64 {
	data, err := os.ReadFile(c.ProcUptime)
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(v)
}
