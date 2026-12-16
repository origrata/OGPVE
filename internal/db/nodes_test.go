package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNodeCRUDAndWorkloadCount(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	// Daftar node via UpsertNode (semua agent yang me-restart tetap upsert).
	if err := store.UpsertNode(ctx, "n1", "http://agent-n1:8080", `{"hostname":"n1"}`); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Hostname != "n1" || !nodes[0].Enabled {
		t.Fatalf("list node = %+v err=%v", nodes, err)
	}

	// Upsert lagi (agent restart) jangan ubah flag enabled.
	n, err := store.SetNodeEnabled(ctx, "n1", false)
	if err != nil || n.Enabled {
		t.Fatalf("set enabled false gagal: %+v", n)
	}
	if err := store.UpsertNode(ctx, "n1", "http://agent-n1:8081", `{"hostname":"n1"}`); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetNode(ctx, "n1")
	if err != nil || got.Enabled || got.AgentURL != "http://agent-n1:8081" {
		t.Fatalf("upsert mengubah enabled: %+v err=%v", got, err)
	}

	// TouchNode memperbarui last_seen + info.
	if err := store.TouchNode(ctx, "n1", `{"hostname":"n1"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNode(ctx, "n1"); err != nil {
		t.Fatal(err)
	}

	// VM tanpa node_id tidak dihitung; VM dengan node_id "n1" dihitung.
	if _, err := store.CreateVM(ctx, NewVM{Name: "vm-lokal"}); err != nil {
		t.Fatal(err)
	}
	v, err := store.CreateVM(ctx, NewVM{Name: "vm-n1", NodeID: "n1"})
	if err != nil {
		t.Fatal(err)
	}
	count, err := store.CountWorkloadsOnNode(ctx, "n1")
	if err != nil || count != 1 {
		t.Fatalf("count node n1 = %d err=%v, harap 1", count, err)
	}
	count, err = store.CountWorkloadsOnNode(ctx, "n2")
	if err != nil || count != 0 {
		t.Fatalf("count node n2 = %d err=%v, harap 0", count, err)
	}
	// node_id VM harus tersimpan.
	gotVM, err := store.GetVM(ctx, v.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if gotVM.VM.NodeID != "n1" {
		t.Fatalf("VM node_id = %q, harap n1", gotVM.VM.NodeID)
	}

	// Hapus node tanpa workload sukses; yang punya workload tetap ada.
	if err := store.DeleteNode(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNode(ctx, "n1"); err == nil {
		t.Fatal("node n1 harus hilang setelah hapus")
	}
}
