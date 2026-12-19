package vmimg

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestResizeRawAndQcow2(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "d.raw")
	if err := Create(raw, "raw", 1); err != nil {
		t.Fatal(err)
	}
	if err := Resize(raw, "raw", 2); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(raw); info.Size() != int64(2)<<30 {
		t.Fatalf("raw size = %d, harap %d", info.Size(), int64(2)<<30)
	}
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img tidak ada")
	}
	q := filepath.Join(dir, "d.qcow2")
	if err := Create(q, "qcow2", 1); err != nil {
		t.Fatal(err)
	}
	if err := Resize(q, "qcow2", 2); err != nil {
		t.Fatal(err)
	}
	if got := VirtualSizeGib(q); got != 2 {
		t.Fatalf("qcow2 virtual = %d, harap 2", got)
	}
	if err := Resize(filepath.Join(dir, "tidak-ada.raw"), "raw", 2); err == nil {
		t.Fatal("resize berkas tidak ada harus error")
	}
}

func TestResizeQcow2Shrink(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img tidak ada")
	}
	dir := t.TempDir()
	q := filepath.Join(dir, "d.qcow2")
	if err := Create(q, "qcow2", 2); err != nil {
		t.Fatal(err)
	}
	if err := Resize(q, "qcow2", 1); err != nil {
		t.Fatalf("shrink qcow2 harus berhasil (rollback path): %v", err)
	}
	if got := VirtualSizeGib(q); got != 1 {
		t.Fatalf("virtual setelah shrink = %d, harap 1", got)
	}
}
