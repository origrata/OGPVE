package hypervisor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
	"ogpve/internal/lxcdrv"
	"ogpve/internal/task"
)

type fakeDockerDaemon struct {
	mu      sync.Mutex
	calls   []string
	byID    map[string]string // id atau nama -> status docker
	pullErr bool
}

func (f *fakeDockerDaemon) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeDockerDaemon) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("OK")) })
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Version":"27.0.3"}`))
	})
	mux.HandleFunc("/images/create", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /images/create?" + r.URL.RawQuery)
		if f.pullErr {
			w.Write([]byte(`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}` + "\n"))
			return
		}
		w.Write([]byte(`{"status":"Pulling from library/busybox"}` + "\n"))
		w.Write([]byte(`{"status":"Status: Downloaded newer image"}` + "\n"))
	})
	mux.HandleFunc("/containers/create", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /containers/create?name=" + r.URL.Query().Get("name"))
		f.mu.Lock()
		f.byID["dock123"] = "created"
		f.byID[r.URL.Query().Get("name")] = "created"
		f.mu.Unlock()
		w.Write([]byte(`{"Id":"dock123"}`))
	})
	mux.HandleFunc("/containers/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /containers/" + r.PathValue("id") + "/start")
		f.mu.Lock()
		f.byID[r.PathValue("id")] = "running"
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /containers/" + r.PathValue("id") + "/stop")
		f.mu.Lock()
		f.byID[r.PathValue("id")] = "exited"
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/{id}/pause", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /containers/" + r.PathValue("id") + "/pause")
		f.mu.Lock()
		f.byID[r.PathValue("id")] = "paused"
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/{id}/unpause", func(w http.ResponseWriter, r *http.Request) {
		f.record("POST /containers/" + r.PathValue("id") + "/unpause")
		f.mu.Lock()
		f.byID[r.PathValue("id")] = "running"
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		st, ok := f.byID[r.PathValue("id")]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"No such container"}`))
			return
		}
		w.Write([]byte(`{"State":{"Status":"` + st + `"}}`))
	})
	mux.HandleFunc("/containers/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record("DELETE /containers/" + r.PathValue("id") + "?" + r.URL.RawQuery)
		f.mu.Lock()
		delete(f.byID, r.PathValue("id"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func setupDockerManager(t *testing.T, fx *fakeDockerDaemon) (*db.Store, context.CancelFunc) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "docker-handler.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := httptest.NewServer(fx.handler())
	t.Cleanup(srv.Close)
	mgr := &ContainerManager{
		Store:  store,
		Driver: &lxcdrv.Driver{},
		Docker: dockdrv.NewClientWithHTTP(srv.URL, srv.Client()),
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker := &task.Worker{Store: store, Handlers: mgr.Handlers(), PollInterval: 20 * time.Millisecond}
	go worker.Run(ctx)
	return store, cancel
}

func enqueueAndWait(t *testing.T, store *db.Store, typ string, params map[string]any) db.Task {
	t.Helper()
	raw, _ := json.Marshal(params)
	if err := store.CreateTask(context.Background(), db.Task{
		ID: task.NewID("test", typ), Type: typ, ParamsJSON: string(raw),
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		tasks, err := store.ListTasks(context.Background(), "", 50, 0)
		if err == nil {
			for _, tk := range tasks {
				if tk.Type == typ && (tk.Status == "success" || tk.Status == "error" || tk.Status == "cancelled") {
					return tk
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("task %s tidak selesai", typ)
	return db.Task{}
}

func TestDockerCreateLifecycleDestroy(t *testing.T) {
	fx := &fakeDockerDaemon{byID: map[string]string{}}
	store, cancel := setupDockerManager(t, fx)
	defer cancel()

	tk := enqueueAndWait(t, store, "ct.create", map[string]any{
		"name": "ct-docker", "runtime": "docker", "docker_image": "busybox:latest",
		"docker_command": `["sleep","infinity"]`, "docker_env": "UJI=ok",
		"docker_ports": "18080:80", "docker_restart": "no",
		"docker_volumes": "/a:/b:ro",
		"cores":          1, "memory_mb": 512,
	})
	if tk.Status != "success" {
		t.Fatalf("create = %s err=%v", tk.Status, tk.Error)
	}
	cts, err := store.ListContainers(context.Background())
	if err != nil || len(cts) != 1 {
		t.Fatalf("containers = %v err=%v", cts, err)
	}
	c := cts[0]
	if c.Runtime != "docker" || c.RuntimeID != "dock123" || c.Status != "running" {
		t.Fatalf("hasil create salah: %+v", c)
	}
	// Regresi C1/I1: docker_volumes HARUS melewati batas task-params agent
	// (ctCreateParams → db.NewContainer) — bukan hilang diam-diam.
	if c.DockerVolumes != "/a:/b:ro" {
		t.Fatalf("docker_volumes hilang di batas task-params: %q", c.DockerVolumes)
	}
	fx.mu.Lock()
	calls := append([]string(nil), fx.calls...)
	fx.mu.Unlock()
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "/images/create?") || !strings.Contains(joined, "ogpve-200") {
		t.Fatalf("urutan daemon salah: %v", calls)
	}

	if tk := enqueueAndWait(t, store, "ct.stop", map[string]any{"ctid": c.CTID}); tk.Status != "success" {
		t.Fatalf("stop = %s err=%v", tk.Status, tk.Error)
	}
	if tk := enqueueAndWait(t, store, "ct.start", map[string]any{"ctid": c.CTID}); tk.Status != "success" {
		t.Fatalf("start = %s err=%v", tk.Status, tk.Error)
	}
	if tk := enqueueAndWait(t, store, "ct.snapshot.create", map[string]any{"ctid": c.CTID, "name": "snap1"}); tk.Status != "error" || !strings.Contains(tk.Error, "tidak didukung") {
		t.Fatalf("snapshot pada docker harus error tidak mendukung: %+v", tk)
	}
	if tk := enqueueAndWait(t, store, "ct.destroy", map[string]any{"ctid": c.CTID}); tk.Status != "success" {
		t.Fatalf("destroy = %s err=%v", tk.Status, tk.Error)
	}
	if _, err := store.GetContainer(context.Background(), c.CTID); err == nil {
		t.Fatal("baris container masih ada setelah destroy")
	}
}

func TestDockerCreatePullFailure(t *testing.T) {
	fx := &fakeDockerDaemon{byID: map[string]string{}, pullErr: true}
	store, cancel := setupDockerManager(t, fx)
	defer cancel()
	tk := enqueueAndWait(t, store, "ct.create", map[string]any{
		"name": "ct-gagal", "runtime": "docker", "docker_image": "busybox:latest",
		"cores": 1, "memory_mb": 128,
	})
	if tk.Status != "error" {
		t.Fatalf("create pull gagal harus error, dapat %s", tk.Status)
	}
	cts, _ := store.ListContainers(context.Background())
	if len(cts) != 0 {
		t.Fatalf("baris container tersisa setelah pull gagal: %+v", cts)
	}
}
