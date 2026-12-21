// Package qemu membangun argumen baris-perintah qemu-system dari konfigurasi VM.
//
// Fungsi di paket ini MURNI (tanpa eksekusi proses atau I/O): input Config
// terstruktur, output []string argv. Driver runtime M5 yang menjalankannya
// sebagai proses dan menghubungkannya ke QMP — unit test di sini mengunci
// bentuk argv supaya perubahan tidak diam-diam mengubah arti VM.
package qemu

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

// Disk adalah satu drive untuk generator.
type Disk struct {
	Bus      string // "virtio" | "scsi" | "ide"
	Position int
	Path     string // path absolut berkas disk
	Format   string // "qcow2" | "raw"
	Cache    string // "none" | "writeback" | ... ; kosong = none
	Readonly bool
}

// NIC adalah satu antarmuka jaringan untuk generator.
// Jaringan runtime (tap/bridge helper) adalah tugas driver M5; generator
// hanya menyatakan perangkat + netdev bridge agar konfigurasi terbaca utuh.
type NIC struct {
	Model   string
	Bridge  string
	VLANTag *int
	MAC     string
	IfName  string // nama tap deterministik untuk NetMode "tap" (cth. tapv100i0)
	// HostFwd forward TCP host->guest "hostport:guestport[,...]"; hanya berarti
	// di NetMode "user" (SLiRP). Selalu bind ke 127.0.0.1 host (localhost-only).
	HostFwd string
}

// Config adalah input lengkap generator.
type Config struct {
	VMID        int
	Name        string
	Arch        string // "" atau "x86_64" -> qemu-system-x86_64; "aarch64" -> qemu-system-aarch64
	Cores       int
	MemoryMB    int
	MachineType string // "" -> q35 (x86) / virt (aarch64)
	BIOS        string // "seabios" | "ovmf"
	BootOrder   string // token: disk|cdrom|network atau gaya lama "scsi0;net0"
	Disks       []Disk
	NICs        []NIC
	// NetMode: "bridge" (default bila NIC ada; helper QEMU), "tap" (tap bernama
	// pasti dibuat runtime dan dipasang ke bridge — prasyarat firewall per-VM),
	// "user" (user-mode/SLiRP, tanpa privilese host — fallback dev),
	// "none" (tanpa jaringan sama sekali).
	NetMode      string
	CloudInitISO string // path ISO cloud-init (NoCloud); kosong = tanpa
	// Firmware UEFI:
	OVMFCodePath string
	UEFIVarsPath string // salinan per-VM yang boleh ditulis QEMU
	// GuestAgent memasang kanal virtio-serial org.qemu.guest_agent.0 dengan
	// socket di RunDir (dipakai QMP guest-* untuk IP/hostname/OS guest).
	GuestAgent bool
	// Runtime (diisi driver):
	RunDir    string // folder pidfile+qmp socket; "" -> /run/ogpve/qemu
	VNCPort   int    // port TCP VNC yang diinginkan (>=5900); nilai <5900 ditafsir display langsung; 0 = display none
	Daemonize bool
}

// BinaryName nama biner qemu-system untuk arsitektur.
func (c Config) BinaryName() string {
	if c.Arch == "aarch64" {
		return "qemu-system-aarch64"
	}
	return "qemu-system-x86_64"
}

func driveID(bus string, pos int) string {
	return fmt.Sprintf("drive-%s%d", bus, pos)
}

func checkSafe(kind, value string) error {
	if strings.ContainsAny(value, ",\"\n\r") {
		return fmt.Errorf("%s mengandung karakter terlarang (koma/kutip/baris baru): %q", kind, value)
	}
	return nil
}

// Generate membangun argv lengkap (elemen pertama = nama biner).
func Generate(cfg Config) ([]string, error) {
	if cfg.VMID <= 0 {
		return nil, fmt.Errorf("vmid harus > 0")
	}
	if cfg.Cores <= 0 {
		return nil, fmt.Errorf("cores harus > 0")
	}
	if cfg.MemoryMB < 128 {
		return nil, fmt.Errorf("memory_mb minimal 128")
	}
	if err := checkSafe("nama VM", cfg.Name); err != nil {
		return nil, err
	}
	arch := cfg.Arch
	if arch == "" {
		arch = "x86_64"
	}
	if arch != "x86_64" && arch != "aarch64" {
		return nil, fmt.Errorf("arsitektur tidak didukung: %s", arch)
	}
	machine := cfg.MachineType
	if machine == "" {
		if arch == "aarch64" {
			machine = "virt"
		} else {
			machine = "q35"
		}
	}
	bios := cfg.BIOS
	if bios == "" {
		bios = "seabios"
	}
	if bios != "seabios" && bios != "ovmf" {
		return nil, fmt.Errorf("bios tidak dikenal: %s", bios)
	}
	runDir := cfg.RunDir
	if runDir == "" {
		runDir = "/run/ogpve/qemu"
	}

	args := []string{cfg.BinaryName()}
	args = append(args, "-name", cfg.Name)
	args = append(args, "-machine", machine+",accel=kvm")
	args = append(args, "-cpu", "host")
	args = append(args, "-device", "virtio-balloon-pci,id=balloon0")
	args = append(args, "-smp", fmt.Sprint(cfg.Cores))
	args = append(args, "-m", fmt.Sprint(cfg.MemoryMB))

	// Firmware
	switch bios {
	case "ovmf":
		if cfg.OVMFCodePath == "" || cfg.UEFIVarsPath == "" {
			return nil, fmt.Errorf("bios ovmf membutuhkan OVMFCodePath dan UEFIVarsPath (per VM)")
		}
		if err := checkSafe("path OVMF", cfg.OVMFCodePath); err != nil {
			return nil, err
		}
		if err := checkSafe("path OVMF vars", cfg.UEFIVarsPath); err != nil {
			return nil, err
		}
		args = append(args,
			"-drive", "if=pflash,format=raw,readonly=on,file="+cfg.OVMFCodePath,
			"-drive", "if=pflash,format=raw,file="+cfg.UEFIVarsPath,
		)
	}

	// Disk
	hasSCSI := false
	for _, d := range cfg.Disks {
		if d.Bus == "scsi" {
			hasSCSI = true
		}
	}
	if hasSCSI {
		args = append(args, "-device", "virtio-scsi-pci,id=scsi0")
	}
	for _, d := range cfg.Disks {
		driveArgs, deviceArgs, err := diskArgs(d)
		if err != nil {
			return nil, err
		}
		args = append(args, driveArgs...)
		args = append(args, deviceArgs...)
	}

	// Boot
	if order := bootOrderArg(cfg.BootOrder); order != "" {
		args = append(args, "-boot", "order="+order)
	}

	// NIC
	netMode := cfg.NetMode
	if netMode == "" {
		netMode = "bridge"
	}
	switch netMode {
	case "bridge", "user", "tap":
		for i, n := range cfg.NICs {
			na, err := nicArgs(i, n, netMode)
			if err != nil {
				return nil, err
			}
			args = append(args, na...)
		}
	case "none":
		// tanpa antarmuka jaringan
	default:
		return nil, fmt.Errorf("mode jaringan tidak dikenal: %s", netMode)
	}

	// Cloud-init ISO sebagai virtio-blk readonly (datasource NoCloud mengenali
	// label volume "cidata" di perangkat blok mana pun; juga portabel di q35).
	if cfg.CloudInitISO != "" {
		if !path.IsAbs(cfg.CloudInitISO) {
			return nil, fmt.Errorf("cloudinit iso harus path absolut: %s", cfg.CloudInitISO)
		}
		if err := checkSafe("path cloudinit", cfg.CloudInitISO); err != nil {
			return nil, err
		}
		args = append(args,
			"-drive", "if=none,id=cloudinit,file="+cfg.CloudInitISO+",format=raw,readonly=on",
			"-device", "virtio-blk-pci,drive=cloudinit",
		)
	}

	// Display
	if cfg.VNCPort > 0 {
		display := cfg.VNCPort
		if display >= 5900 {
			display = cfg.VNCPort - 5900
		}
		args = append(args, "-display", "none", "-vnc", fmt.Sprintf("127.0.0.1:%d", display))
	} else {
		args = append(args, "-display", "none")
	}

	// Guest agent channel (virtio-serial + socket QGA per VM)
	if cfg.GuestAgent {
		args = append(args,
			"-device", "virtio-serial-pci,id=virtio-serial0",
			"-chardev", fmt.Sprintf("socket,id=charchannel0,path=%s/%d.qga.sock,server=on,wait=off", runDir, cfg.VMID),
			"-device", "virtserialport,bus=virtio-serial0.0,nr=1,chardev=charchannel0,id=channel0,name=org.qemu.guest_agent.0",
		)
	}

	// Runtime agent (pidfile + QMP untuk driver M5; tetap ditulis pada preview M4)
	args = append(args,
		"-pidfile", fmt.Sprintf("%s/%d.pid", runDir, cfg.VMID),
		"-qmp", fmt.Sprintf("unix:%s/%d.qmp,server,nowait", runDir, cfg.VMID),
	)
	if cfg.Daemonize {
		args = append(args, "-daemonize")
	}
	return args, nil
}

func diskArgs(d Disk) (drive []string, device []string, err error) {
	if !path.IsAbs(d.Path) {
		return nil, nil, fmt.Errorf("path disk harus absolut: %q", d.Path)
	}
	if err := checkSafe("path disk", d.Path); err != nil {
		return nil, nil, err
	}
	bus := d.Bus
	if bus == "" {
		bus = "virtio"
	}
	format := d.Format
	if format == "" {
		format = "qcow2"
	}
	cache := d.Cache
	if cache == "" {
		cache = "none"
	}
	driveOpt := fmt.Sprintf("if=none,id=%s,file=%s,format=%s,cache=%s", driveID(bus, d.Position), d.Path, format, cache)
	if d.Readonly {
		driveOpt += ",readonly=on"
	}
	switch bus {
	case "virtio":
		return []string{"-drive", driveOpt},
			[]string{"-device", fmt.Sprintf("virtio-blk-pci,drive=%s", driveID(bus, d.Position))}, nil
	case "scsi":
		return []string{"-drive", driveOpt},
			[]string{"-device", fmt.Sprintf("scsi-hd,drive=%s,bus=scsi0.0", driveID(bus, d.Position))}, nil
	case "ide":
		if d.Readonly {
			// CD-ROM instalasi: media cdrom readonly (indeks 2 = ide2/CD pertama).
			return []string{"-drive", fmt.Sprintf("if=ide,index=%d,media=cdrom,readonly=on,format=raw,file=%s", d.Position, d.Path)},
				nil, nil
		}
		return []string{"-drive", fmt.Sprintf("if=ide,index=%d,media=disk,format=%s,file=%s", d.Position, format, d.Path)},
			nil, nil
	default:
		return nil, nil, fmt.Errorf("bus disk tidak dikenal: %s", bus)
	}
}

// parseHostFwd mem-parsing field hostfwd NIC ("hostport:guestport[,...]") menjadi
// daftar aturan QEMU "tcp:127.0.0.1:HP-:GP" (bind localhost saja demi keamanan).
// Error bila ada entri berformat salah atau port di luar 1..65535.
func parseHostFwd(s string) ([]string, error) {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		colon := strings.Index(part, ":")
		if colon <= 0 {
			return nil, fmt.Errorf("hostfwd tidak valid %q (format hostport:guestport)", part)
		}
		hp, err1 := strconv.Atoi(strings.TrimSpace(part[:colon]))
		gp, err2 := strconv.Atoi(strings.TrimSpace(part[colon+1:]))
		if err1 != nil || err2 != nil || hp < 1 || hp > 65535 || gp < 1 || gp > 65535 {
			return nil, fmt.Errorf("hostfwd tidak valid %q (port harus 1..65535)", part)
		}
		out = append(out, fmt.Sprintf("tcp:127.0.0.1:%d-:%d", hp, gp))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("hostfwd tidak valid %q (tidak ada entri)", s)
	}
	return out, nil
}

// ValidateHostFwd memeriksa apakah s adalah spesifikasi hostfwd NIC yang valid
// ("hostport:guestport[,...]", port 1..65535). Dipakai lapisan API untuk
// menolak input buruk di boundary (400), bukan belakangan saat start.
func ValidateHostFwd(s string) error {
	_, err := parseHostFwd(s)
	return err
}

func nicArgs(index int, n NIC, netMode string) ([]string, error) {
	model := n.Model
	if model == "" {
		model = "virtio-net-pci"
	}
	bridge := n.Bridge
	if bridge == "" {
		bridge = "vmbr0"
	}
	if err := checkSafe("bridge", bridge); err != nil {
		return nil, err
	}
	if err := checkSafe("mac", n.MAC); err != nil {
		return nil, err
	}
	if n.VLANTag != nil && (*n.VLANTag < 0 || *n.VLANTag > 4094) {
		return nil, fmt.Errorf("vlan_tag di luar rentang 0..4094: %d", *n.VLANTag)
	}
	netdevID := fmt.Sprintf("net%d", index)
	device := fmt.Sprintf("%s,netdev=%s", model, netdevID)
	if n.MAC != "" {
		device += ",mac=" + n.MAC
	}
	netdev := fmt.Sprintf("bridge,id=%s,br=%s", netdevID, bridge)
	if netMode == "user" {
		// User-mode (SLiRP): tanpa privilese host, guest ter-NAT di 10.0.2.x.
		netdev = fmt.Sprintf("user,id=%s", netdevID)
		// hostfwd: forward port host->guest (bind 127.0.0.1), hanya mode user.
		if n.HostFwd != "" {
			fwds, ferr := parseHostFwd(n.HostFwd)
			if ferr != nil {
				return nil, ferr
			}
			for _, f := range fwds {
				netdev += ",hostfwd=" + f
			}
		}
	}
	if netMode == "tap" {
		if err := checkSafe("ifname", n.IfName); err != nil {
			return nil, err
		}
		if n.IfName == "" || len(n.IfName) > 15 {
			return nil, fmt.Errorf("mode tap membutuhkan nama interface (maks 15 karakter): %q", n.IfName)
		}
		// Tap dibuat runtime (script=no) dan sudah dipasang ke bridge di sisi host.
		netdev = fmt.Sprintf("tap,id=%s,ifname=%s,script=no,downscript=no", netdevID, n.IfName)
	}
	return []string{
		"-netdev", netdev,
		"-device", device,
	}, nil
}

// bootOrderArg memetakan token konfigurasi ke huruf order QEMU (c/d/n...).
// Mendukung "disk", "cdrom", "network" maupun gaya lama "scsi0;ide2;net0".
func bootOrderArg(order string) string {
	if strings.TrimSpace(order) == "" {
		return ""
	}
	var letters []string
	seen := map[string]bool{}
	add := func(l string) {
		if !seen[l] {
			seen[l] = true
			letters = append(letters, l)
		}
	}
	for _, tok := range strings.FieldsFunc(order, func(r rune) bool { return r == ';' || r == ',' }) {
		switch strings.TrimSpace(strings.ToLower(tok)) {
		case "disk", "scsi0", "virtio0", "ide0", "sata0":
			add("c")
		case "cdrom", "ide2", "iso":
			add("d")
		case "network", "net0":
			add("n")
		default:
			// token gaya huruf langsung ("c", "d", "n") diteruskan apa adanya
			if len(tok) == 1 {
				add(tok)
			}
		}
	}
	return strings.Join(letters, "")
}
