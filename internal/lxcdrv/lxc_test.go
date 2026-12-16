package lxcdrv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls     []string
	home      string
	state     string
	createErr bool
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch name {
	case "lxc-create":
		if f.createErr {
			return "gagal total", errFake
		}
		// tiru template: rootfs di path dari config -f bila ada, else lxc home;
		// config container dibuat dari isi berkas -f (atau kosong)
		nameArg := argValue(args, "-n")
		rootfs := filepath.Join(f.home, ".local", "share", "lxc", nameArg, "rootfs")
		confContent := []byte("# bawaan\n")
		if confPath := argValue(args, "-f"); confPath != "" {
			if data, err := os.ReadFile(confPath); err == nil {
				confContent = data
				for _, line := range strings.Split(string(data), "\n") {
					if strings.HasPrefix(line, "lxc.rootfs.path = dir:") {
						rootfs = strings.TrimSpace(strings.TrimPrefix(line, "lxc.rootfs.path = dir:"))
					}
				}
			}
		}
		_ = os.MkdirAll(filepath.Join(rootfs, "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(rootfs, "etc", "os-release"), []byte("NAME=uji\n"), 0o644)
		_ = os.MkdirAll(filepath.Dir(filepath.Join(f.home, ".local", "share", "lxc", nameArg, "config")), 0o755)
		_ = os.WriteFile(filepath.Join(f.home, ".local", "share", "lxc", nameArg, "config"), confContent, 0o644)
	case "lxc-info":
		return "Name: x\nState:          " + f.state + "\n", nil
	case "lxc-start":
		f.state = "RUNNING"
	case "lxc-stop":
		f.state = "STOPPED"
	}
	return "", nil
}

var errFake = &fakeError{}

type fakeError struct{}

func (*fakeError) Error() string { return "fake error" }

func argValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func TestCreateMovesRootfsAndAppendsConfig(t *testing.T) {
	home := t.TempDir()
	pool := filepath.Join(t.TempDir(), "containers", "200", "rootfs")
	fr := &fakeRunner{home: home, state: "STOPPED"}
	d := &Driver{Run: fr, EUID: 1000, UnsetEUID: false, HomeDir: home, Username: "uji",
		BridgeExists: func(string) bool { return false }}

	// default.conf subuid: tulis /etc/subuid tidak bisa di test — Driver.ensureUserDefaultConf membaca aslinya.
	// Di mesin uji user adalah pemilik test; bila subuid user ini tidak ada, Create gagal di langkah itu.
	// Maka dalam test ini kita praseed default.conf agar ensureUserDefaultConf no-op.
	confDir := filepath.Join(home, ".config", "lxc")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "default.conf"), []byte("# uji\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := d.Create(context.Background(), CreateConfig{
		CTID: 200, Distro: "ubuntu", RootfsPath: pool, Bridge: "vmbr0",
		Cores: 2, MemoryMB: 1024, Unprivileged: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pool, "etc", "os-release")); err != nil {
		t.Fatalf("rootfs tidak pindah ke pool: %v", err)
	}
	if len(fr.calls) == 0 || !strings.Contains(fr.calls[0], "lxc-create -n ogpve-200") ||
		!strings.Contains(fr.calls[0], "-f ") ||
		!strings.Contains(fr.calls[0], "-t download -- -d ubuntu -r resolute -a amd64") {
		t.Fatalf("argumen create: %v", fr.calls)
	}
	cfgBytes, err := os.ReadFile(d.ConfigPath("ogpve-200"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(cfgBytes)
	for _, want := range []string{
		"lxc.uts.name = ogpve-200",
		"lxc.rootfs.path = dir:" + pool,
		"lxc.net.0.type = none", // bridge tidak ada di test ini
		"lxc.apparmor.profile = unconfined",
		"lxc.cgroup2.cpu.max = 200000 100000",
		"lxc.cgroup2.memory.max = 1073741824",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("config tidak memuat %q:\n%s", want, cfg)
		}
	}
}

func TestLifecycleWithFakeRunner(t *testing.T) {
	home := t.TempDir()
	fr := &fakeRunner{home: home, state: "STOPPED"}
	d := &Driver{Run: fr, EUID: 1000, UnsetEUID: false, HomeDir: home, Username: "uji"}
	ctx := context.Background()

	if err := d.Start(ctx, "ogpve-201"); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.State(ctx, "ogpve-201"); got != "running" {
		t.Fatalf("state sesudah start = %s", got)
	}
	if err := d.Stop(ctx, "ogpve-201"); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.State(ctx, "ogpve-201"); got != "stopped" {
		t.Fatalf("state sesudah stop = %s", got)
	}
}

func TestParseStateAndSubuid(t *testing.T) {
	if got := ParseState("Name: x\nState:          FROZEN\n"); got != "frozen" {
		t.Fatalf("state = %s", got)
	}
	start, count, ok := parseSubuid("root:100000:65536\nuji:200000:131072\n", "uji")
	if !ok || start != 200000 || count != 131072 {
		t.Fatalf("subuid: %d %d %v", start, count, ok)
	}
}

func TestRenderAppendBridgeAndRootIdmap(t *testing.T) {
	lines := RenderAppendConfig(CreateConfig{
		RootfsPath: "/pool/rootfs", Bridge: "vmbr0", Cores: 1, Unprivileged: true,
	}, "ogpve-202", true, 0)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"lxc.net.0.link = vmbr0",
		"lxc.idmap = u 0 100000 65536",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tidak memuat %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "unconfined") {
		t.Fatal("mode root tidak boleh unconfined")
	}
}
