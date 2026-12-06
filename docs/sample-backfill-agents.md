# Report sample backfill: agent patches

The orchestrator accepts buffered metrics in a report since commit `b720bef`.
The host agent implements the buffer. The three device agents still do not send
it, so their charts keep the gap empty. Their repos are read-only from this
project; apply these patches in their own sessions.

## Wire contract

```json
"samples": [
  {
    "collected_at": "2026-12-06T03:00:00Z",
    "metrics": {"cpu.percent": 31.2, "npu.percent": 6.0}
  }
]
```

- At most 480 samples per report.
- At most 64 numeric keys per sample.
- Each sample no older than 7 days and no more than 5 minutes after the
  report's `collected_at`.
- Whole body still capped at 256 KiB.
- `samples` carries prior failed attempts only. The current reading is the
  top-level `metrics` field and the orchestrator inserts it separately.
- Keep the existing `outage` object. It draws the gap; the samples fill it.

The buffer is in memory. A process restart drops it, which is the same lifetime
as the outage state for diy-port and diy-key; diy-sdwan already persists its
outage separately.

## diy-port

File: `diyport/stage6_orchestrator/reporter.py`.

Add to `_LoopState.__init__`:

```python
self.samples = []
```

Add a helper:

```python
def _numeric_sample(report):
    metrics = {}
    for metric in report.get("metrics", []):
        value = metric.get("value")
        if isinstance(value, bool):
            continue
        if isinstance(value, (int, float)):
            key = str(metric.get("key") or "")
            if key:
                metrics[key] = float(value)
    return metrics
```

In `_report_cycle`, after `payload.build_report(...)` and before
`client.post_report(...)`:

```python
sample = {
    "collected_at": report["collected_at"],
    "metrics": _numeric_sample(report),
}
if sample["metrics"]:
    loop.samples.append(sample)
    del loop.samples[:-480]
    if len(loop.samples) > 1:
        report["samples"] = list(loop.samples[:-1])
```

In the success path, after the post is accepted and before returning the normal
interval:

```python
loop.samples.clear()
```

Failure paths leave the buffer untouched. `client.IntegrationUnavailable` and
`client.UnknownIntegration` already return without a report; they keep the
buffer.

Test in `diyport/tests/test_orchestrator.py`: make the first two posts fail with
a 5xx, then accept the third. Assert the third JSON body has the first two
samples at their original `collected_at` values, and that a fourth accepted post
has no `samples`. Run `cd diyport && python3 -m unittest discover -s tests`.

## diy-key

File: `diykey/stage6_orchestrator/reporter.py`.

This project is off limits until Hutch lifts it. The patch is the same shape as
diy-port, with the loop state in `report_loop`:

- Add `state["samples"] = []` where `state = {"backoff": 30}` is created.
- Add `_numeric_sample(report)` as above.
- In `_report_once`, after `payload.build_report(...)` and before
  `client.post_report(...)`, append the sample to `state["samples"]`, cap at
  480, and set `report["samples"]` to the prior samples.
- Clear `state["samples"]` on the success path.
- Test with two failed posts and a successful third.

Run `cd diykey && python3 -m unittest discover -s tests`.

## diy-sdwan

Files: `internal/reporter/reporter.go` (report type) and the run loop in the
same file.

Add to `Report`:

```go
Samples []Sample `json:"samples,omitempty"`
```

Add:

```go
type Sample struct {
    CollectedAt string             `json:"collected_at"`
    Metrics     map[string]float64 `json:"metrics"`
}

const maxSamples = 480
```

Add a helper using the local `Metric` type:

```go
func sampleMetrics(report Report) map[string]float64 {
    out := make(map[string]float64, len(report.Metrics))
    for _, metric := range report.Metrics {
        switch value := metric.Value.(type) {
        case float64:
            out[metric.Key] = value
        case float32:
            out[metric.Key] = float64(value)
        case int:
            out[metric.Key] = float64(value)
        case int64:
            out[metric.Key] = float64(value)
        case json.Number:
            if number, err := value.Float64(); err == nil {
                out[metric.Key] = number
            }
        }
    }
    return out
}
```

In the run loop, before the retry loop:

```go
var samples []Sample
```

After `report := snapshot()` and before `json.Marshal`:

```go
if metrics := sampleMetrics(report); len(metrics) > 0 {
    samples = append(samples, Sample{
        CollectedAt: report.CollectedAt,
        Metrics:     metrics,
    })
    if len(samples) > maxSamples {
        samples = samples[len(samples)-maxSamples:]
    }
    if len(samples) > 1 {
        report.Samples = append([]Sample(nil), samples[:len(samples)-1]...)
    }
}
```

On `res.Status == http.StatusAccepted`, set `samples = nil` after
`clearOutage()`. Failure paths leave the buffer intact.

The working tree already has unrelated review changes. Do not revert or
reformat them. Test: two failed posts then one accepted; the accepted body
carries the prior samples; a later accepted body has none. Run `go test ./...`.

## Verification after an agent update

1. Stop the agent, or block its report endpoint, for a few minutes.
2. Let it reconnect and send one report.
3. The deployment page should show the outage gap label and points inside that
   range. The orchestrator log has no sample rejection.
4. A second report should not repeat the backfilled samples.

The orchestrator validates the samples before storing them; a bad payload gets
`400` and is not persisted.
