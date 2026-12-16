package db

import (
	"context"
	"time"
)

// Metric adalah satu titik sampel metrik VM pada satu waktu.
type Metric struct {
	VMID           int     `json:"vmid"`
	TS             string  `json:"ts"`
	CPUPercent     float64 `json:"cpu_percent"`
	MemRSSBytes    int64   `json:"mem_rss_bytes"`
	MemGuestBytes  int64   `json:"mem_guest_bytes"`
	DiskReadBytes  int64   `json:"disk_read_bytes"`
	DiskWriteBytes int64   `json:"disk_write_bytes"`
	DiskReadBps    float64 `json:"disk_read_bps"`
	DiskWriteBps   float64 `json:"disk_write_bps"`
}

const metricTimeLayout = "2006-01-02 15:04:05"

// InsertMetric menyimpan satu sampel (TS diisi sekarang bila kosong).
func (s *Store) InsertMetric(ctx context.Context, m Metric) error {
	if m.TS == "" {
		m.TS = time.Now().UTC().Format(metricTimeLayout)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO vm_metrics(vmid, ts, cpu_percent, mem_rss_bytes, mem_guest_bytes,
			disk_read_bytes, disk_write_bytes, disk_read_bps, disk_write_bps)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.VMID, m.TS, m.CPUPercent, m.MemRSSBytes, m.MemGuestBytes,
		m.DiskReadBytes, m.DiskWriteBytes, m.DiskReadBps, m.DiskWriteBps)
	return err
}

// ListMetrics mengembalikan hingga limit titik terbaru untuk VM, urut waktu naik.
func (s *Store) ListMetrics(ctx context.Context, vmid int, limit int) ([]Metric, error) {
	if limit <= 0 || limit > 5000 {
		limit = 120
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT vmid, ts, cpu_percent, mem_rss_bytes, mem_guest_bytes,
			disk_read_bytes, disk_write_bytes, disk_read_bps, disk_write_bps
		FROM vm_metrics WHERE vmid = ? ORDER BY ts DESC, id DESC LIMIT ?`, vmid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var desc []Metric
	for rows.Next() {
		var m Metric
		if err := rows.Scan(&m.VMID, &m.TS, &m.CPUPercent, &m.MemRSSBytes, &m.MemGuestBytes,
			&m.DiskReadBytes, &m.DiskWriteBytes, &m.DiskReadBps, &m.DiskWriteBps); err != nil {
			return nil, err
		}
		desc = append(desc, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Metric, len(desc))
	for i, m := range desc {
		out[len(desc)-1-i] = m
	}
	return out, nil
}

// PruneMetrics menghapus sampel lebih tua dari batas waktu (retensi collector).
func (s *Store) PruneMetrics(ctx context.Context, before time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM vm_metrics WHERE ts < ?`, before.UTC().Format(metricTimeLayout))
	return err
}
