package info

import "testing"

func valid() DeviceInfo {
	return DeviceInfo{
		Schema: SchemaV1,
		Kind:   "diy-key",
		Instance: Instance{
			ID:     "key-1",
			Name:   "Key 1",
			Health: "ok",
		},
		Metrics: []Metric{
			{Key: "cpu.percent", Label: "CPU", Unit: "percent", Value: 12.0},
		},
		States: []State{
			{Key: "adopted", Label: "Adopted", Value: true, Severity: "ok"},
		},
		Entities: []Entity{
			{
				ID:     "queue-1",
				Kind:   "queue",
				Name:   "Queue",
				Health: "ok",
				Metrics: []Metric{
					{Key: "running", Label: "Running", Unit: "count", Value: 1.0},
				},
			},
		},
	}
}

func TestValidateOK(t *testing.T) {
	d := valid()
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	tests := []struct {
		name string
		edit func(*DeviceInfo)
	}{
		{"bad schema", func(d *DeviceInfo) { d.Schema = "diy.info/v2" }},
		{"empty kind", func(d *DeviceInfo) { d.Kind = "" }},
		{"empty instance id", func(d *DeviceInfo) { d.Instance.ID = "" }},
		{"bad health", func(d *DeviceInfo) { d.Instance.Health = "fine" }},
		{"bad unit", func(d *DeviceInfo) { d.Metrics[0].Unit = "cubits" }},
		{"bad severity", func(d *DeviceInfo) { d.States[0].Severity = "meh" }},
		{"bad entity health", func(d *DeviceInfo) { d.Entities[0].Health = "fine" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := valid()
			tt.edit(&d)
			if err := d.Validate(); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestNumber(t *testing.T) {
	cases := []struct {
		in   any
		want float64
		ok   bool
	}{
		{12.5, 12.5, true},
		{float32(3), 3, true},
		{7, 7, true},
		{int64(9), 9, true},
		{"nope", 0, false},
		{true, 0, false},
	}
	for _, c := range cases {
		got, ok := Number(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("Number(%v) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
