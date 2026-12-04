//go:build darwin

package hostagent

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	darwinCPUIdle = regexp.MustCompile(`([0-9.]+)% idle`)
	darwinBootSec = regexp.MustCompile(`sec = ([0-9]+)`)
)

// collectDarwin reads the native counters available on macOS. It uses the
// standard command-line tools because the sysctl and vm_stat APIs are not
// exposed by the standard library.
func (c *Collector) collectDarwin() (Stats, error) {
	var errs []error
	st := Stats{Arch: runtime.GOARCH}

	if pct, err := darwinCPUPercent(); err != nil {
		errs = append(errs, err)
	} else {
		st.CPUPercent = pct
	}
	if used, total, err := darwinMemory(); err != nil {
		errs = append(errs, err)
	} else {
		st.MemUsed, st.MemTotal = used, total
	}
	if used, total, err := darwinDisk(); err != nil {
		errs = append(errs, err)
	} else {
		st.DiskUsed, st.DiskTotal = used, total
	}
	if load1, load5, load15, ok := darwinLoadAverage(); ok {
		st.Load1, st.Load5, st.Load15 = &load1, &load5, &load15
	}
	st.OS = darwinOS()
	st.Kernel = commandString("uname", "-r")
	st.Uptime = darwinUptime()
	return st, errors.Join(errs...)
}

func darwinCPUPercent() (*float64, error) {
	out, err := exec.Command("top", "-l", "1", "-n", "0").Output()
	if err != nil {
		return nil, fmt.Errorf("top: %w", err)
	}
	m := darwinCPUIdle.FindStringSubmatch(string(out))
	if len(m) != 2 {
		return nil, errors.New("top: idle percentage not found")
	}
	idle, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil, fmt.Errorf("top idle: %w", err)
	}
	pct := math.Round((100-idle)*10) / 10
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return &pct, nil
}

func darwinMemory() (used, total uint64, err error) {
	raw, err := commandUint("sysctl", "-n", "hw.memsize")
	if err != nil {
		return 0, 0, fmt.Errorf("hw.memsize: %w", err)
	}
	total = raw
	pageSize, err := commandUint("sysctl", "-n", "hw.pagesize")
	if err != nil || pageSize == 0 {
		pageSize = 4096
	}
	out, err := exec.Command("vm_stat").Output()
	if err != nil {
		return 0, 0, fmt.Errorf("vm_stat: %w", err)
	}
	freePages, err := darwinFreePages(string(out))
	if err != nil {
		return 0, 0, err
	}
	free := freePages * pageSize
	if free > total {
		free = total
	}
	return total - free, total, nil
}

func darwinFreePages(raw string) (uint64, error) {
	wanted := map[string]uint64{"Pages free": 1, "Pages inactive": 1, "Pages speculative": 1}
	var free uint64
	found := false
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if wanted[key] == 0 {
			continue
		}
		value = strings.TrimSuffix(strings.TrimSpace(value), ".")
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("vm_stat %s: %w", key, err)
		}
		free += n
		found = true
	}
	if !found {
		return 0, errors.New("vm_stat: no free/inactive/speculative pages")
	}
	return free, nil
}

func darwinDisk() (used, total uint64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return 0, 0, fmt.Errorf("statfs /: %w", err)
	}
	total = stat.Blocks * uint64(stat.Bsize)
	free := stat.Bfree * uint64(stat.Bsize)
	if free > total {
		free = total
	}
	return total - free, total, nil
}

func darwinLoadAverage() (load1, load5, load15 float64, ok bool) {
	raw, err := commandStringErr("sysctl", "-n", "vm.loadavg")
	if err != nil {
		return 0, 0, 0, false
	}
	fields := strings.Fields(strings.Trim(strings.TrimSpace(raw), "{}"))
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

func darwinOS() string {
	name := commandString("sw_vers", "-productName")
	version := commandString("sw_vers", "-productVersion")
	switch {
	case name != "" && version != "":
		return name + " " + version
	case name != "":
		return name
	default:
		return "macOS"
	}
}

func darwinUptime() int64 {
	raw, err := commandStringErr("sysctl", "-n", "kern.boottime")
	if err != nil {
		return 0
	}
	m := darwinBootSec.FindStringSubmatch(raw)
	if len(m) != 2 {
		return 0
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || sec <= 0 {
		return 0
	}
	uptime := time.Now().Unix() - sec
	if uptime < 0 {
		return 0
	}
	return uptime
}

func commandString(name string, args ...string) string {
	out, err := commandStringErr(name, args...)
	if err != nil {
		return ""
	}
	return out
}

func commandStringErr(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func commandUint(name string, args ...string) (uint64, error) {
	raw, err := commandStringErr(name, args...)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
}
