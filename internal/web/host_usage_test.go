package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func TestHostUsageShowsMemoryDiskAndLoad(t *testing.T) {
	now := time.Now().UTC()
	cases := map[string]func() []info.Metric{
		"canonical keys": func() []info.Metric {
			return []info.Metric{
				{Key: "cpu.percent", Unit: "percent", Value: 12.0},
				{Key: "mem.used_bytes", Unit: "bytes", Value: 4 << 30},
				{Key: "mem.total_bytes", Unit: "bytes", Value: 8 << 30},
				{Key: "disk.used_bytes", Unit: "bytes", Value: 100 << 30},
				{Key: "disk.total_bytes", Unit: "bytes", Value: 200 << 30},
				{Key: "load.1", Unit: "count", Value: 0.2},
				{Key: "load.5", Unit: "count", Value: 0.25},
				{Key: "load.15", Unit: "count", Value: 0.22},
			}
		},
		"legacy dot keys": func() []info.Metric {
			return []info.Metric{
				{Key: "cpu.percent", Unit: "percent", Value: 12.0},
				{Key: "mem.used.bytes", Unit: "bytes", Value: 4 << 30},
				{Key: "mem.total.bytes", Unit: "bytes", Value: 8 << 30},
				{Key: "disk.used.bytes", Unit: "bytes", Value: 100 << 30},
				{Key: "disk.total.bytes", Unit: "bytes", Value: 200 << 30},
				{Key: "load.1", Unit: "count", Value: 0.2},
				{Key: "load.5", Unit: "count", Value: 0.25},
				{Key: "load.15", Unit: "count", Value: 0.22},
			}
		},
	}
	for name, metrics := range cases {
		t.Run(name, func(t *testing.T) {
			srv, st := testServer(t, 60, now)
			host, _, err := st.CreateProject("host-a", "diy-host", 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
				Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
				Instance: info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
				Metrics:  metrics(),
			}, now); err != nil {
				t.Fatal(err)
			}

			page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+host.ID, nil))
			body := page.Body.String()
			for _, want := range []string{">RAM<", ">DISK<", "0.20 / 0.25 / 0.22"} {
				if !strings.Contains(body, want) {
					t.Errorf("host page missing %q", want)
				}
			}
			if strings.Contains(body, "no history yet") {
				t.Error("host usage still reports missing history")
			}

			list := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts", nil)).Body.String()
			for _, want := range []string{"Disk <b>", "Load <b>"} {
				if !strings.Contains(list, want) {
					t.Errorf("host list missing %q", want)
				}
			}
		})
	}
}
