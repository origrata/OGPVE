package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

func TestNextCronTime(t *testing.T) {
	from := time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
	next, err := nextCronTime("0 3 * * *", from)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next = %v, harap %v", next, want)
	}
	next, err = nextCronTime("*/15 * * * *", from)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 16, 10, 45, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next seperempat = %v, harap %v", next, want)
	}
	if _, err := nextCronTime("bukan-cron", from); err == nil {
		t.Fatal("cron rusak harus error")
	}
}

func TestSchedulesAndSchedulerTick(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "sched-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	hash, _ := auth.HashPassword("benar")
	if _, err := store.CreateUser(ctx, "admin", hash, "administrator"); err != nil {
		t.Fatal(err)
	}
	st, err := store.CreateStorage(ctx, "local", "dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vm, err := store.CreateVM(ctx, db.NewVM{Name: "vm-jadwal", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(store, "http://127.0.0.1:9", nil, nil)
	h := srv.Handler()
	cookie := loginCookie(t, h, "admin", "benar")
	base := "/api/v1/vms/" + itoa64(int64(vm.VM.VMID)) + "/schedules"

	// Cron rusak -> 400.
	rec := doJSON(t, h, cookie, http.MethodPost, base,
		`{"storage_id":`+itoa64(st.ID)+`,"cron":"salah semua","keep":2}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cron buruk -> %d %s", rec.Code, rec.Body.String())
	}

	// Buat jadwal valid -> 201 + next_run_at terisi.
	rec = doJSON(t, h, cookie, http.MethodPost, base,
		`{"storage_id":`+itoa64(st.ID)+`,"cron":"0 3 * * *","keep":2}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat jadwal -> %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"next_run_at":"`) {
		t.Fatalf("next_run_at kosong: %s", rec.Body.String())
	}
	var created db.BackupSchedule
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	// Paksa jatuh tempo lalu tick scheduler: task vm.backup harus terantre dan jadwal maju.
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := store.UpdateBackupScheduleRun(ctx, created.ID, "", past); err != nil {
		t.Fatal(err)
	}
	srv.tickSchedules(ctx)

	tasks, err := store.ListTasks(ctx, db.TaskQueued, 10, 0)
	if err != nil || len(tasks) != 1 || tasks[0].Type != "vm.backup" {
		t.Fatalf("task scheduler: %+v err=%v", tasks, err)
	}
	if !strings.Contains(tasks[0].ParamsJSON, `"schedule_id":`) {
		t.Fatalf("params task tanpa schedule_id: %s", tasks[0].ParamsJSON)
	}
	after, err := store.GetBackupSchedule(ctx, created.ID)
	if err != nil || after.NextRunAt == nil || *after.NextRunAt == "" || *after.NextRunAt <= past {
		t.Fatalf("jadwal sesudah tick: %+v err=%v", after, err)
	}
	if after.LastRunAt == nil || *after.LastRunAt == "" {
		t.Fatal("last_run_at harus terisi sesudah tick")
	}

	// Hapus jadwal.
	rec = doJSON(t, h, cookie, http.MethodDelete, base+"/"+itoa64(created.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("hapus jadwal -> %d %s", rec.Code, rec.Body.String())
	}
}
