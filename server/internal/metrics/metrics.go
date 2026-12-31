package metrics

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var latencyBuckets = []float64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000}

// Metrics is a lightweight, dependency-free metrics collector.
type Metrics struct {
	Start time.Time

	reqTotal   atomic.Int64
	reqErrors  atomic.Int64
	inFlight   atomic.Int64
	uploadB    atomic.Int64
	downloadB  atomic.Int64
	uploadReqs atomic.Int64
	downReqs   atomic.Int64

	mu       sync.Mutex
	samples  []float64 // sliding window of request latencies in ms
	sampleIx int
	buckets  []uint64
	sumMs    float64
	count    uint64
}

func New() *Metrics {
	return &Metrics{
		Start:   time.Now(),
		samples: make([]float64, 4096),
		buckets: make([]uint64, len(latencyBuckets)+1),
	}
}

func (m *Metrics) ObserveRequest(d time.Duration, status int) {
	ms := float64(d.Microseconds()) / 1000.0
	m.reqTotal.Add(1)
	if status >= 500 {
		m.reqErrors.Add(1)
	}
	m.mu.Lock()
	m.samples[m.sampleIx%len(m.samples)] = ms
	m.sampleIx++
	m.sumMs += ms
	m.count++
	for i, b := range latencyBuckets {
		if ms <= b {
			m.buckets[i]++
			m.mu.Unlock()
			return
		}
	}
	m.buckets[len(latencyBuckets)]++
	m.mu.Unlock()
}

func (m *Metrics) InFlight(delta int64) { m.inFlight.Add(delta) }
func (m *Metrics) AddUploadBytes(n int64) {
	if n > 0 {
		m.uploadB.Add(n)
	}
}
func (m *Metrics) AddDownloadBytes(n int64) {
	if n > 0 {
		m.downloadB.Add(n)
	}
}
func (m *Metrics) UploadRequest()   { m.uploadReqs.Add(1) }
func (m *Metrics) DownloadRequest() { m.downReqs.Add(1) }

// Snapshot is the JSON representation consumed by the manager and the UI.
type Snapshot struct {
	RequestsTotal   int64   `json:"requests_total"`
	RequestsErrors  int64   `json:"requests_errors"`
	RequestsInFlight int64  `json:"requests_in_flight"`
	LatencyAvgMs    float64 `json:"latency_avg_ms"`
	LatencyP50Ms    float64 `json:"latency_p50_ms"`
	LatencyP95Ms    float64 `json:"latency_p95_ms"`
	LatencyP99Ms    float64 `json:"latency_p99_ms"`
	UploadBytes     int64   `json:"upload_bytes_total"`
	DownloadBytes   int64   `json:"download_bytes_total"`
	UploadRequests  int64   `json:"upload_chunk_requests_total"`
	DownloadReqs    int64   `json:"download_requests_total"`
	UptimeSeconds   float64 `json:"uptime_seconds"`
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func (m *Metrics) Snapshot() Snapshot {
	m.mu.Lock()
	n := m.sampleIx
	if n > len(m.samples) {
		n = len(m.samples)
	}
	vals := make([]float64, n)
	copy(vals, m.samples[:n])
	avg := 0.0
	if m.count > 0 {
		avg = m.sumMs / float64(m.count)
	}
	m.mu.Unlock()
	sort.Float64s(vals)
	return Snapshot{
		RequestsTotal:    m.reqTotal.Load(),
		RequestsErrors:   m.reqErrors.Load(),
		RequestsInFlight: m.inFlight.Load(),
		LatencyAvgMs:     round3(avg),
		LatencyP50Ms:     round3(quantile(vals, 0.50)),
		LatencyP95Ms:     round3(quantile(vals, 0.95)),
		LatencyP99Ms:     round3(quantile(vals, 0.99)),
		UploadBytes:      m.uploadB.Load(),
		DownloadBytes:    m.downloadB.Load(),
		UploadRequests:   m.uploadReqs.Load(),
		DownloadReqs:     m.downReqs.Load(),
		UptimeSeconds:    math.Round(time.Since(m.Start).Seconds()*10) / 10,
	}
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// Prometheus renders the text exposition format.
func (m *Metrics) Prometheus(activeUploads, activeDownloads int, diskTotal, diskUsed, diskFree uint64) string {
	var b strings.Builder
	s := m.Snapshot()
	b.WriteString("# HELP firefly_uptime_seconds Process uptime in seconds.\n# TYPE firefly_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "firefly_uptime_seconds %.3f\n", s.UptimeSeconds)
	b.WriteString("# HELP firefly_http_requests_total Total HTTP requests handled.\n# TYPE firefly_http_requests_total counter\n")
	fmt.Fprintf(&b, "firefly_http_requests_total %d\n", s.RequestsTotal)
	b.WriteString("# HELP firefly_http_request_errors_total HTTP 5xx responses.\n# TYPE firefly_http_request_errors_total counter\n")
	fmt.Fprintf(&b, "firefly_http_request_errors_total %d\n", s.RequestsErrors)
	b.WriteString("# HELP firefly_http_requests_in_flight Requests currently being served.\n# TYPE firefly_http_requests_in_flight gauge\n")
	fmt.Fprintf(&b, "firefly_http_requests_in_flight %d\n", s.RequestsInFlight)
	b.WriteString("# HELP firefly_http_request_duration_ms Request latency in milliseconds.\n# TYPE firefly_http_request_duration_ms histogram\n")
	m.mu.Lock()
	var cumulative uint64
	for i, bound := range latencyBuckets {
		cumulative = m.buckets[i]
		label := fmt.Sprintf("%g", bound)
		if bound == float64(int(bound)) {
			label = fmt.Sprintf("%d", int(bound))
		}
		fmt.Fprintf(&b, "firefly_http_request_duration_ms_bucket{le=\"%s\"} %d\n", label, cumulative)
	}
	b.WriteString(fmt.Sprintf("firefly_http_request_duration_ms_bucket{le=\"+Inf\"} %d\n", m.buckets[len(latencyBuckets)]))
	m.mu.Unlock()
	fmt.Fprintf(&b, "firefly_http_request_duration_ms_sum %.3f\n", s.LatencyAvgMs*float64(s.RequestsTotal))
	fmt.Fprintf(&b, "firefly_http_request_duration_ms_count %d\n", s.RequestsTotal)
	fmt.Fprintf(&b, "firefly_http_request_latency_avg_ms %.3f\nfirefly_http_request_latency_p95_ms %.3f\nfirefly_http_request_latency_p99_ms %.3f\n", s.LatencyAvgMs, s.LatencyP95Ms, s.LatencyP99Ms)
	b.WriteString("# HELP firefly_upload_bytes_total Bytes accepted by chunk uploads.\n# TYPE firefly_upload_bytes_total counter\n")
	fmt.Fprintf(&b, "firefly_upload_bytes_total %d\n", s.UploadBytes)
	b.WriteString("# HELP firefly_download_bytes_total Bytes served by download endpoints.\n# TYPE firefly_download_bytes_total counter\n")
	fmt.Fprintf(&b, "firefly_download_bytes_total %d\n", s.DownloadBytes)
	b.WriteString("# HELP firefly_active_upload_sessions Active resumable upload sessions.\n# TYPE firefly_active_upload_sessions gauge\n")
	fmt.Fprintf(&b, "firefly_active_upload_sessions %d\n", activeUploads)
	b.WriteString("# HELP firefly_active_downloads Active download streams.\n# TYPE firefly_active_downloads gauge\n")
	fmt.Fprintf(&b, "firefly_active_downloads %d\n", activeDownloads)
	b.WriteString("# HELP firefly_disk_total_bytes Total bytes on the storage volume.\n# TYPE firefly_disk_total_bytes gauge\n")
	fmt.Fprintf(&b, "firefly_disk_total_bytes %d\n", diskTotal)
	b.WriteString("# HELP firefly_disk_used_bytes Used bytes on the storage volume.\n# TYPE firefly_disk_used_bytes gauge\n")
	fmt.Fprintf(&b, "firefly_disk_used_bytes %d\n", diskUsed)
	b.WriteString("# HELP firefly_disk_free_bytes Free bytes on the storage volume.\n# TYPE firefly_disk_free_bytes gauge\n")
	fmt.Fprintf(&b, "firefly_disk_free_bytes %d\n", diskFree)
	b.WriteString("# HELP firefly_disk_usage_ratio Used/total ratio on the storage volume.\n# TYPE firefly_disk_usage_ratio gauge\n")
	ratio := 0.0
	if diskTotal > 0 {
		ratio = float64(diskUsed) / float64(diskTotal)
	}
	fmt.Fprintf(&b, "firefly_disk_usage_ratio %.5f\n", ratio)
	return b.String()
}

func WriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
