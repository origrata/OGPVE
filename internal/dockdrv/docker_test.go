package dockdrv

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDocker struct {
	mu         sync.Mutex
	createBody map[string]any
	createName string
	pullQuery  url.Values
	actions    []string
}

func startFakeDocker(t *testing.T, fx *fakeDocker) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Version":"27.0.3"}`))
	})
	mux.HandleFunc("/images/create", func(w http.ResponseWriter, r *http.Request) {
		fx.pullQuery = r.URL.Query()
		fl := w.(http.Flusher)
		lines := []string{
			`{"status":"Pulling from library/busybox"}`,
			`{"status":"Downloading","progressDetail":{"current":50,"total":100}}`,
			`{"status":"Status: Downloaded newer image for busybox:latest"}`,
		}
		for _, l := range lines {
			w.Write([]byte(l + "\n"))
			fl.Flush()
		}
	})
	mux.HandleFunc("/containers/create", func(w http.ResponseWriter, r *http.Request) {
		fx.createName = r.URL.Query().Get("name")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		fx.createBody = body
		w.Write([]byte(`{"Id":"abc123container","Warnings":[]}`))
	})
	mux.HandleFunc("/containers/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// /containers/{id}[/{action}]
		if len(parts) == 3 && parts[2] == "json" {
			if parts[1] == "hilang" {
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"message":"No such container"}`))
				return
			}
			status := "paused"
			if parts[1] == "jalan" {
				status = "running"
			}
			w.Write([]byte(`{"State":{"Status":"` + status + `"}}`))
			return
		}
		if len(parts) == 3 {
			fx.mu.Lock()
			fx.actions = append(fx.actions, r.Method+" "+parts[2]+"?"+r.URL.RawQuery)
			fx.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if len(parts) == 2 {
			fx.mu.Lock()
			fx.actions = append(fx.actions, r.Method+" ?"+r.URL.RawQuery)
			fx.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/containers/jalan/logs", func(w http.ResponseWriter, r *http.Request) {
		frame := func(stream byte, payload string) []byte {
			b := make([]byte, 8+len(payload))
			b[0] = stream
			binary.BigEndian.PutUint32(b[4:8], uint32(len(payload)))
			copy(b[8:], payload)
			return b
		}
		w.Write(frame(1, "halo dari stdout\n"))
		w.Write(frame(2, "dan stderr\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testClient(srv *httptest.Server) *Client {
	return NewClientWithHTTP(srv.URL, srv.Client())
}

func TestAvailable(t *testing.T) {
	fx := &fakeDocker{}
	srv := startFakeDocker(t, fx)
	ok, ver, err := testClient(srv).Available(context.Background())
	if !ok || ver != "27.0.3" || err != nil {
		t.Fatalf("Available = %v %q %v", ok, ver, err)
	}
	dead := NewClientWithHTTP("http://127.0.0.1:9", &http.Client{Timeout: time.Second})
	if ok, _, _ := dead.Available(context.Background()); ok {
		t.Fatal("daemon mati harus tidak tersedia")
	}
}

func TestPullImage(t *testing.T) {
	fx := &fakeDocker{}
	srv := startFakeDocker(t, fx)
	var lines []string
	err := testClient(srv).PullImage(context.Background(), "busybox:1.36", func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 {
		t.Fatalf("baris progres = %d: %v", len(lines), lines)
	}
	if fx.pullQuery.Get("fromImage") != "busybox" || fx.pullQuery.Get("tag") != "1.36" {
		t.Fatalf("query pull salah: %v", fx.pullQuery)
	}
	if !strings.Contains(lines[1], "50") {
		t.Fatalf("baris progres tanpa angka: %q", lines[1])
	}
}

func TestCreateContainerBody(t *testing.T) {
	fx := &fakeDocker{}
	srv := startFakeDocker(t, fx)
	id, err := testClient(srv).CreateContainer(context.Background(), "ogpve-200", "busybox:latest",
		[]string{"sleep", "infinity"}, []string{"UJI=ok"},
		[]PortBinding{{HostPort: 8080, ContainerPort: 80, Proto: "tcp"}},
		512, 2_000_000_000, "unless-stopped", []string{"/h:/c:ro"})
	if err != nil {
		t.Fatal(err)
	}
	if id != "abc123container" || fx.createName != "ogpve-200" {
		t.Fatalf("id/name salah: %q %q", id, fx.createName)
	}
	b := fx.createBody
	if b["Image"] != "busybox:latest" {
		t.Fatalf("Image = %v", b["Image"])
	}
	if fmt.Sprint(b["Cmd"]) != "[sleep infinity]" {
		t.Fatalf("Cmd = %v", b["Cmd"])
	}
	hc, _ := b["HostConfig"].(map[string]any)
	if hc == nil {
		t.Fatalf("HostConfig kosong: %v", b)
	}
	if int64(hc["Memory"].(float64)) != 512<<20 {
		t.Fatalf("Memory = %v", hc["Memory"])
	}
	rp, _ := hc["RestartPolicy"].(map[string]any)
	if rp == nil || rp["Name"] != "unless-stopped" {
		t.Fatalf("RestartPolicy = %v", hc["RestartPolicy"])
	}
	pb, _ := hc["PortBindings"].(map[string]any)
	entry, _ := pb["80/tcp"].([]any)
	if len(entry) != 1 || entry[0].(map[string]any)["HostPort"] != "8080" {
		t.Fatalf("PortBindings salah: %v", hc["PortBindings"])
	}
	binds, _ := hc["Binds"].([]any)
	if len(binds) != 1 || binds[0] != "/h:/c:ro" {
		t.Fatalf("Binds = %v", hc["Binds"])
	}
	// Fase 2 regresi: tanpa binds/memory/cpu/ports/restart → HostConfig sama sekali
	// TIDAK ADA di body (container existing tanpa volume tidak terpengaruh).
	if _, err := testClient(srv).CreateContainer(context.Background(), "ogpve-201", "busybox:latest",
		nil, nil, nil, 0, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := fx.createBody["HostConfig"]; ok {
		t.Fatalf("HostConfig tidak boleh ada saat semua kosong: %v", fx.createBody)
	}
}

func TestParseVolumes(t *testing.T) {
	cases := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{in: "/a:/b", want: []string{"/a:/b"}},
		{in: "/a:/b:ro", want: []string{"/a:/b:ro"}},
		{in: "/a:/b:rw", want: []string{"/a:/b"}},
		{in: "/a:/b:RO", want: []string{"/a:/b:ro"}},
		{in: "/a:/b\n/c:/d:ro\n", want: []string{"/a:/b", "/c:/d:ro"}},
		{in: "  \n /a:/b \n", want: []string{"/a:/b"}},
		{in: "", want: nil},
		{in: "a:/b", wantErr: true},
		{in: "/a:b", wantErr: true},
		{in: "/a:b:c:d", wantErr: true},
		{in: "/a:/b:x", wantErr: true},
		{in: "/a:/b:ro:extra", wantErr: true},
	}
	for _, c := range cases {
		got, err := ParseVolumes(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVolumes(%q) = %v, harusnya error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVolumes(%q) error tak terduga: %v", c.in, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("ParseVolumes(%q) = %v, harap %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ParseVolumes(%q)[%d] = %q, harap %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestInspectStateAndLifecyclePaths(t *testing.T) {
	fx := &fakeDocker{}
	srv := startFakeDocker(t, fx)
	c := testClient(srv)
	ctx := context.Background()
	st, err := c.InspectState(ctx, "jalan")
	if err != nil || st != "running" {
		t.Fatalf("jalan = %q %v", st, err)
	}
	st, err = c.InspectState(ctx, "apaaja")
	if err != nil || st != "frozen" {
		t.Fatalf("paused = %q %v", st, err)
	}
	st, err = c.InspectState(ctx, "hilang")
	if err != nil || st != "stopped" {
		t.Fatalf("404 harus stopped tanpa error: %q %v", st, err)
	}
	if err := c.Stop(ctx, "jalan"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, "jalan", true); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST stop?t=10", "DELETE ?force=true"}
	if len(fx.actions) != 2 {
		t.Fatalf("actions = %v", fx.actions)
	}
	for i, wnt := range want {
		if !strings.Contains(fx.actions[i], strings.Split(wnt, "?")[0]) {
			t.Fatalf("action[%d] = %q, harap mengandung %q", i, fx.actions[i], wnt)
		}
	}
}

func TestLogsDemux(t *testing.T) {
	fx := &fakeDocker{}
	srv := startFakeDocker(t, fx)
	out, err := testClient(srv).Logs(context.Background(), "jalan", 100)
	if err != nil {
		t.Fatal(err)
	}
	if out != "halo dari stdout\ndan stderr\n" {
		t.Fatalf("demux salah: %q", out)
	}
}

// SocketPath default: env mengalahkan default.
func TestSocketPathResolution(t *testing.T) {
	t.Setenv("OGPVE_DOCKER_SOCKET", "/tmp/custom.sock")
	if got := NewClient("").SocketPath(); got != "/tmp/custom.sock" {
		t.Fatalf("env socket = %q", got)
	}
	if got := NewClient("/explicit.sock").SocketPath(); got != "/explicit.sock" {
		t.Fatalf("explicit socket = %q", got)
	}
}

func TestExecAttachHijack(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/containers/abc/exec", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Id":"exec1"}`))
	})
	mux.HandleFunc("/exec/exec1/start", func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		conn, bufrw, err := hj.Hijack()
		if err != nil {
			return
		}
		bufrw.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nUpgrade: tcp\r\n\r\nhello-from-container")
		bufrw.Flush()
		conn.Close()
	})
	mux.HandleFunc("/exec/exec1/resize", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("h") != "24" || r.URL.Query().Get("w") != "80" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sess, err := testClient(srv).ExecAttach(context.Background(), "abc", []string{"/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Conn.Close()
	buf := make([]byte, 64)
	n, err := sess.Conn.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "hello-from-container" {
		t.Fatalf("stream = %q", buf[:n])
	}
	if sess.ExecID != "exec1" {
		t.Fatalf("ExecID = %q", sess.ExecID)
	}
	if err := sess.Resize(context.Background(), 24, 80); err != nil {
		t.Fatal(err)
	}
}
