// Package uiview formats reported values for the admin templates. The core
// pages and the integration packages share it so a metric renders the same
// wherever it appears.
package uiview

import (
	"fmt"
	"math"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

// Metric renders one reported metric using its unit.
func Metric(m info.Metric) string {
	f, ok := info.Number(m.Value)
	if !ok {
		return fmt.Sprint(m.Value)
	}
	switch m.Unit {
	case "percent":
		return Num(f) + "%"
	case "bytes":
		return Bytes(f)
	case "bytes_per_second":
		return Rate(f)
	case "celsius":
		return Num(f) + " °C"
	case "seconds":
		return Duration(time.Duration(f * float64(time.Second)))
	case "hertz":
		return Num(f) + " Hz"
	case "ratio":
		return fmt.Sprintf("%.0f%%", f*100)
	case "count":
		if f == math.Trunc(f) {
			return fmt.Sprintf("%.0f", f)
		}
		return fmt.Sprintf("%.2f", f)
	}
	return Num(f)
}

// State renders a reported boolean or value.
func State(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "yes"
		}
		return "no"
	}
	return fmt.Sprint(v)
}

// HealthClass maps a health value to the template class.
func HealthClass(h string) string {
	switch h {
	case "ok":
		return "ok"
	case "degraded":
		return "warn"
	case "error":
		return "bad"
	}
	return "warn"
}

// HealthLabel maps a health value to display text.
func HealthLabel(h string) string {
	switch h {
	case "ok":
		return "Healthy"
	case "degraded":
		return "Degraded"
	case "error":
		return "Error"
	}
	return "Unknown"
}

// Duration renders a short duration such as 5s, 3m or 2d.
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%ds", int(d/time.Second))
}

// Num renders a number with a precision suited to its magnitude.
func Num(f float64) string {
	a := math.Abs(f)
	switch {
	case a >= 100:
		return fmt.Sprintf("%.0f", f)
	case a >= 10:
		return fmt.Sprintf("%.1f", f)
	default:
		return fmt.Sprintf("%.2f", f)
	}
}

// Bytes renders a byte count with binary units.
func Bytes(f float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for math.Abs(f) >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// Rate renders a byte-per-second rate with decimal units.
func Rate(f float64) string {
	units := []string{"B", "K", "M", "G", "T"}
	i := 0
	for math.Abs(f) >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f%s/s", f, units[i])
	}
	return fmt.Sprintf("%.1f%s/s", f, units[i])
}
