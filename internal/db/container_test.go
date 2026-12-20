package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCreateContainerDockerVolumesRoundtrip(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	c1, err := store.CreateContainer(ctx, NewContainer{
		Name: "ct-vol", Cores: 1, MemoryMB: 512,
		Runtime: "docker", DockerImage: "busybox:latest",
		DockerVolumes: "/a:/b:ro",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c1.CTID < 200 {
		t.Fatalf("CTID tidak dialokasikan dari 200: %d", c1.CTID)
	}
	if c1.DockerVolumes != "/a:/b:ro" {
		t.Fatalf("DockerVolumes hasil create = %q, harap %q", c1.DockerVolumes, "/a:/b:ro")
	}
	got, err := store.GetContainer(ctx, c1.CTID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DockerVolumes != "/a:/b:ro" {
		t.Fatalf("roundtrip GetContainer = %q, harap %q", got.DockerVolumes, "/a:/b:ro")
	}

	// Container tanpa volume → kolom default '' (migrasi aman untuk data existing).
	c2, err := store.CreateContainer(ctx, NewContainer{Name: "ct-plain", Cores: 1, MemoryMB: 256})
	if err != nil {
		t.Fatal(err)
	}
	if c2.DockerVolumes != "" {
		t.Fatalf("DockerVolumes tanpa volume = %q, harap ''", c2.DockerVolumes)
	}
}
