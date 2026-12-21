package qemu

import (
	"strings"
	"testing"
)

func contains(t *testing.T, args []string, substr string) {
	t.Helper()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, substr) {
		t.Fatalf("argv tidak mengandung %q:\n%s", substr, joined)
	}
}

func countOccurrences(args []string, substr string) int {
	n := 0
	for _, a := range args {
		if strings.Contains(a, substr) {
			n++
		}
	}
	return n
}

func TestGenerateSimpleVirtioVM(t *testing.T) {
	args, err := Generate(Config{
		VMID: 100, Name: "uji-vm", Cores: 2, MemoryMB: 2048,
		Disks: []Disk{{Bus: "virtio", Position: 0, Path: "/var/lib/ogpve/images/100/disk-virtio0.qcow2", Format: "qcow2"}},
		NICs:  []NIC{{Model: "virtio-net-pci", Bridge: "vmbr0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "qemu-system-x86_64" {
		t.Fatalf("argv0 = %s", args[0])
	}
	contains(t, args, "-machine q35,accel=kvm")
	contains(t, args, "-cpu host")
	contains(t, args, "-smp 2")
	contains(t, args, "-m 2048")
	contains(t, args, "drive-virtio0,file=/var/lib/ogpve/images/100/disk-virtio0.qcow2,format=qcow2,cache=none")
	contains(t, args, "virtio-blk-pci,drive=drive-virtio0")
	contains(t, args, "bridge,id=net0,br=vmbr0")
	contains(t, args, "virtio-net-pci,netdev=net0")
	contains(t, args, "-pidfile /run/ogpve/qemu/100.pid")
	contains(t, args, "unix:/run/ogpve/qemu/100.qmp,server,nowait")
}

func TestGenerateSCSIControllerOnce(t *testing.T) {
	args, err := Generate(Config{
		VMID: 101, Name: "scsi-vm", Cores: 1, MemoryMB: 512, BootOrder: "scsi0;net0",
		Disks: []Disk{
			{Bus: "scsi", Position: 0, Path: "/srv100/disk-scsi0.qcow2", Format: "qcow2"},
			{Bus: "scsi", Position: 1, Path: "/srv100/disk-scsi1.raw", Format: "raw", Readonly: true},
		},
		NICs: []NIC{{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := countOccurrences(args, "virtio-scsi-pci,id=scsi0"); got != 1 {
		t.Fatalf("controller scsi muncul %d kali, harus 1: %v", got, args)
	}
	contains(t, args, "scsi-hd,drive=drive-scsi1,bus=scsi0.0")
	contains(t, args, "readonly=on")
	contains(t, args, "-boot order=cn")
}

func TestGenerateUEFIRequiresFirmwarePaths(t *testing.T) {
	_, err := Generate(Config{VMID: 102, Name: "uefi-vm", Cores: 1, MemoryMB: 512, BIOS: "ovmf"})
	if err == nil {
		t.Fatal("ovmf tanpa path firmware harus error")
	}
	args, err := Generate(Config{
		VMID: 102, Name: "uefi-vm", Cores: 1, MemoryMB: 512, BIOS: "ovmf",
		OVMFCodePath: "/usr/share/OVMF/OVMF_CODE_4M.fd", UEFIVarsPath: "/var/lib/ogpve/efi/102_vars.fd",
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd")
	contains(t, args, "if=pflash,format=raw,file=/var/lib/ogpve/efi/102_vars.fd")
}

func TestGenerateValidationErrors(t *testing.T) {
	cases := []Config{
		{VMID: 0, Name: "x", Cores: 1, MemoryMB: 512},
		{VMID: 103, Name: "x", Cores: 0, MemoryMB: 512},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 64},
		{VMID: 103, Name: "x,y", Cores: 1, MemoryMB: 512},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 512, Disks: []Disk{{Bus: "virtio", Path: "relatif.qcow2"}}},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 512, Disks: []Disk{{Bus: "nvme", Path: "/abs/d.qcow2"}}},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 512, Disks: []Disk{{Bus: "virtio", Path: "/abs/a,b.qcow2"}}},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 512, BIOS: "bios-aneh"},
		{VMID: 103, Name: "x", Cores: 1, MemoryMB: 512, Arch: "riscv64"},
	}
	for i, cfg := range cases {
		if _, err := Generate(cfg); err == nil {
			t.Fatalf("kasus %d harus error: %+v", i, cfg)
		}
	}
}

func TestGenerateNetModesAndVNC(t *testing.T) {
	base := Config{VMID: 104, Name: "net-vm", Cores: 1, MemoryMB: 512, NICs: []NIC{{Bridge: "vmbr0"}}}

	userCfg := base
	userCfg.NetMode = "user"
	userCfg.VNCPort = 6004 // TCP 6004 = display 104
	args, err := Generate(userCfg)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "-netdev user,id=net0")
	contains(t, args, "-vnc 127.0.0.1:104")

	noneCfg := base
	noneCfg.NetMode = "none"
	args, err = Generate(noneCfg)
	if err != nil {
		t.Fatal(err)
	}
	if countOccurrences(args, "netdev=") != 0 {
		t.Fatalf("mode none tidak boleh punya NIC: %v", args)
	}

	badCfg := base
	badCfg.NetMode = "aneh"
	if _, err := Generate(badCfg); err == nil {
		t.Fatal("netmode asing harus error")
	}
}

func TestGenerateCloudInitDrive(t *testing.T) {
	args, err := Generate(Config{
		VMID: 105, Name: "ci-vm", Cores: 1, MemoryMB: 512,
		CloudInitISO: "/run/ogpve/qemu/105-cloudinit.iso",
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "id=cloudinit,file=/run/ogpve/qemu/105-cloudinit.iso,format=raw,readonly=on")
	contains(t, args, "virtio-blk-pci,drive=cloudinit")
}

func TestGenerateGuestAgentChannel(t *testing.T) {
	args, err := Generate(Config{
		VMID: 106, Name: "qga-vm", Cores: 1, MemoryMB: 512, GuestAgent: true,
		RunDir: "/tmp/ogpve-qemu",
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "virtio-serial-pci,id=virtio-serial0")
	contains(t, args, "socket,id=charchannel0,path=/tmp/ogpve-qemu/106.qga.sock,server=on,wait=off")
	contains(t, args, "virtserialport,bus=virtio-serial0.0,nr=1,chardev=charchannel0,id=channel0,name=org.qemu.guest_agent.0")

	off, err := Generate(Config{VMID: 107, Name: "tanpa-qga", Cores: 1, MemoryMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	if countOccurrences(off, "guest_agent") != 0 {
		t.Fatalf("tanpa GuestAgent tidak boleh ada kanal: %v", off)
	}
}

func TestGenerateTapNetMode(t *testing.T) {
	args, err := Generate(Config{
		VMID: 100, Name: "tap-vm", Cores: 1, MemoryMB: 512, NetMode: "tap",
		NICs: []NIC{{Bridge: "vmbr0", IfName: "tapv100i0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "-netdev tap,id=net0,ifname=tapv100i0,script=no,downscript=no")

	_, err = Generate(Config{
		VMID: 100, Name: "tap-vm", Cores: 1, MemoryMB: 512, NetMode: "tap",
		NICs: []NIC{{Bridge: "vmbr0"}},
	})
	if err == nil {
		t.Fatal("mode tap tanpa IfName harus error")
	}
}

func TestGenerateUserNetHostFwd(t *testing.T) {
	args, err := Generate(Config{
		VMID: 108, Name: "fwd-vm", Cores: 1, MemoryMB: 512, NetMode: "user",
		NICs: []NIC{{Model: "virtio-net-pci", HostFwd: "2222:22,8006:80"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "user,id=net0,hostfwd=tcp:127.0.0.1:2222-:22,hostfwd=tcp:127.0.0.1:8006-:80")
}

func TestGenerateUserNetNoHostFwd(t *testing.T) {
	args, err := Generate(Config{
		VMID: 109, Name: "nofwd-vm", Cores: 1, MemoryMB: 512, NetMode: "user",
		NICs: []NIC{{Model: "virtio-net-pci"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "user,id=net0")
	if countOccurrences(args, "hostfwd") != 0 {
		t.Fatalf("tanpa HostFwd tidak boleh ada hostfwd: %v", args)
	}
}

func TestGenerateBridgeIgnoresHostFwd(t *testing.T) {
	args, err := Generate(Config{
		VMID: 110, Name: "bridge-fwd", Cores: 1, MemoryMB: 512, NetMode: "bridge",
		NICs: []NIC{{Model: "virtio-net-pci", Bridge: "vmbr0", HostFwd: "2222:22"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	contains(t, args, "bridge,id=net0,br=vmbr0")
	if countOccurrences(args, "hostfwd") != 0 {
		t.Fatalf("mode bridge tidak boleh menghasilkan hostfwd: %v", args)
	}
}

func TestGenerateUserNetInvalidHostFwd(t *testing.T) {
	_, err := Generate(Config{
		VMID: 111, Name: "badfwd-vm", Cores: 1, MemoryMB: 512, NetMode: "user",
		NICs: []NIC{{Model: "virtio-net-pci", HostFwd: "bukan-format"}},
	})
	if err == nil {
		t.Fatal("hostfwd tidak valid harus error")
	}
}

func TestBootOrderArg(t *testing.T) {
	cases := map[string]string{
		"":                "",
		"disk":            "c",
		"cdrom":           "d",
		"network":         "n",
		"scsi0;net0":      "cn",
		"scsi0;ide2;net0": "cdn",
		"disk;disk":       "c",
	}
	for in, want := range cases {
		if got := bootOrderArg(in); got != want {
			t.Errorf("bootOrderArg(%q) = %q, harap %q", in, got, want)
		}
	}
}
