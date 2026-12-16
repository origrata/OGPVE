package lxcdrv

import (
	"context"
	"fmt"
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
	// snapshot/copy palsu
	snaps     map[string][]string
	comments  map[string]string
	snapEmpty bool
	copyEmpty bool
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
	case "lxc-snapshot":
		return f.fakeSnapshot(args)
	case "lxc-copy":
		return f.fakeCopy(args)
	case "lxc-destroy":
		nameArg := argValue(args, "-n")
		_ = os.RemoveAll(filepath.Join(f.home, ".local", "share", "lxc", nameArg))
	}
	return "", nil
}

func (f *fakeRunner) cdir(name string) string {
	return filepath.Join(f.home, ".local", "share", "lxc", name)
}

func (f *fakeRunner) fakeSnapshot(args []string) (string, error) {
	if f.snaps == nil {
		f.snaps = map[string][]string{}
	}
	if f.comments == nil {
		f.comments = map[string]string{}
	}
	name := argValue(args, "-n")
	switch {
	case containsArg(args, "-L"):
		list := f.snaps[name]
		if len(list) == 0 {
			return "No snapshots\n", nil
		}
		out := ""
		for _, s := range list {
			comment := f.comments[name+"\x00"+s]
			if comment == "" {
				comment = "null"
			}
			out += fmt.Sprintf("%s (%s) (%s)\n", s, filepath.Join(f.cdir(name), "snaps"), comment)
		}
		return out, nil
	case containsArg(args, "-d"):
		snap := argValue(args, "-d")
		kept := []string{}
		for _, s := range f.snaps[name] {
			if s != snap {
				kept = append(kept, s)
			}
		}
		f.snaps[name] = kept
		_ = os.RemoveAll(filepath.Join(f.cdir(name), "snaps", snap))
		return "", nil
	case containsArg(args, "-r"):
		// restore in-place: rootfs bawaan terisi lagi
		rootfs := filepath.Join(f.cdir(name), "rootfs")
		_ = os.MkdirAll(filepath.Join(rootfs, "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(rootfs, "etc", "os-release"), []byte("restored\n"), 0o644)
		return "", nil
	default: // create
		snap := fmt.Sprintf("snap%d", len(f.snaps[name]))
		f.snaps[name] = append(f.snaps[name], snap)
		if cf := argValue(args, "-c"); cf != "" {
			if data, err := os.ReadFile(cf); err == nil {
				f.comments[name+"\x00"+snap] = string(data)
			}
		}
		rootfs := filepath.Join(f.cdir(name), "snaps", snap, "rootfs")
		_ = os.MkdirAll(rootfs, 0o755)
		if !f.snapEmpty {
			_ = os.MkdirAll(filepath.Join(rootfs, "etc"), 0o755)
			_ = os.WriteFile(filepath.Join(rootfs, "etc", "os-release"), []byte("snap\n"), 0o644)
		}
		_ = os.WriteFile(filepath.Join(f.cdir(name), "snaps", snap, "config"), []byte("# snap\n"), 0o644)
		return "", nil
	}
}

func containsArg(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func (f *fakeRunner) fakeCopy(args []string) (string, error) {
	src := argValue(args, "-n")
	dst := argValue(args, "-N")
	_ = os.MkdirAll(f.cdir(dst), 0o755)
	conf := "lxc.uts.name = " + src + "\nlxc.rootfs.path = dir:/pool/" + src + "/rootfs\n"
	_ = os.WriteFile(filepath.Join(f.cdir(dst), "config"), []byte(conf), 0o644)
	if !f.copyEmpty {
		_ = os.MkdirAll(filepath.Join(f.cdir(dst), "rootfs", "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(f.cdir(dst), "rootfs", "etc", "os-release"), []byte("clone\n"), 0o644)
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
