package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMetricsInsertListPrune(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if err := store.InsertMetric(ctx, Metric{VMID: 100, CPUPercent: float64(i * 10)}); err != nil {
			t.Fatal(err)
		}
	}
	points, err := store.ListMetrics(ctx, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 {
		t.Fatalf("points = %d, harap 3 (limit)", len(points))
	}
	// urut naik waktu: cpu terakhir adalah yang terbesar
	if points[2].CPUPercent != 40 {
		t.Fatalf("titik terakhir = %+v", points[2])
	}
	if points[0].TS == "" {
		t.Fatal("TS harus terisi otomatis")
	}
	// VM lain kosong
	other, _ := store.ListMetrics(ctx, 999, 10)
	if len(other) != 0 {
		t.Fatalf("metrik VM lain = %+v", other)
	}
}
