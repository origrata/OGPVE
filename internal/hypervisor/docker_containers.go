package hypervisor

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
	"ogpve/internal/task"
)

// dockerClient mengembalikan klien Docker (default dari socket daemon).
func (cm *ContainerManager) dockerClient() *dockdrv.Client {
	if cm.Docker != nil {
		return cm.Docker
	}
	return dockdrv.NewClient("")
}

func dockerContainerName(ctid int) string { return fmt.Sprintf("ogpve-%d", ctid) }

func dockerTarget(c db.Container) string {
	if c.RuntimeID != "" {
		return c.RuntimeID
	}
	return dockerContainerName(c.CTID)
}

func parseDockerEnv(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func parseDockerCommand(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var cmd []string
	if err := json.Unmarshal([]byte(s), &cmd); err != nil {
		return nil, fmt.Errorf("docker_command harus array JSON string: %w", err)
	}
	return cmd, nil
}

func parseDockerPorts(s string) ([]dockdrv.PortBinding, error) {
	var out []dockdrv.PortBinding
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		proto := "tcp"
		main := line
		if i := strings.LastIndex(line, "/"); i >= 0 {
			main = line[:i]
			proto = strings.ToLower(line[i+1:])
			if proto != "tcp" && proto != "udp" && proto != "sctp" {
				return nil, fmt.Errorf("protokol port tidak dikenal: %s", line)
			}
		}
		parts := strings.Split(main, ":")
		if len(parts) != 2 {
			return nil, fmt.Errorf("format port harus host:container[/proto]: %s", line)
		}
		hostPort, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		contPort, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || hostPort < 1 || hostPort > 65535 || contPort < 1 || contPort > 65535 {
			return nil, fmt.Errorf("port tidak valid: %s", line)
		}
		out = append(out, dockdrv.PortBinding{HostPort: hostPort, ContainerPort: contPort, Proto: proto})
	}
	return out, nil
}

// dockerCreate menjalankan jalur create runtime docker: pull -> create ->
// start. Kegagalan membersihkan container daemon dan baris DB (pola
// kegagalan create LXC existing).
func (cm *ContainerManager) dockerCreate(tc *task.Context, c db.Container) error {
	ctx := tc.Ctx()
	client := cm.dockerClient()
	name := dockerContainerName(c.CTID)
	fail := func(err error) error {
		_ = client.Remove(ctx, name, true)
		_, _ = cm.Store.DeleteContainer(ctx, c.CTID)
		return err
	}
	tc.Log("pull image docker %s", c.DockerImage)
	tc.Progress(20)
	if err := client.PullImage(ctx, c.DockerImage, func(line string) { tc.Log("pull: %s", line) }); err != nil {
		return fail(fmt.Errorf("pull image %s: %w", c.DockerImage, err))
	}
	cmd, err := parseDockerCommand(c.DockerCommand)
	if err != nil {
		return fail(err)
	}
	ports, err := parseDockerPorts(c.DockerPorts)
	if err != nil {
		return fail(err)
	}
	var nanoCPUs int64
	if c.Cores > 0 {
		nanoCPUs = int64(c.Cores) * 1_000_000_000
	}
	tc.Progress(60)
	id, err := client.CreateContainer(ctx, name, c.DockerImage, cmd, parseDockerEnv(c.DockerEnv), ports, int64(c.MemoryMB), nanoCPUs, c.DockerRestart)
	if err != nil {
		return fail(fmt.Errorf("create container docker: %w", err))
	}
	if err := cm.Store.SetContainerRuntimeID(ctx, c.CTID, id); err != nil {
		return fail(fmt.Errorf("simpan runtime_id: %w", err))
	}
	tc.Progress(80)
	if err := client.Start(ctx, id); err != nil {
		return fail(fmt.Errorf("start container docker: %w", err))
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "running")
	tc.Log("container docker %s berjalan (id %s)", name, id)
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) dockerStart(tc *task.Context, c db.Container) error {
	ctx := tc.Ctx()
	tc.Log("start container docker %d (%s)", c.CTID, c.Name)
	tc.Progress(10)
	if err := cm.dockerClient().Start(ctx, dockerTarget(c)); err != nil {
		return err
	}
	_ = cm.Store.SetContainerStatus(ctx, c.CTID, "running")
	tc.Log("container docker running")
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) dockerLifecycle(tc *task.Context, c db.Container, action string) error {
	ctx := tc.Ctx()
	client := cm.dockerClient()
	target := dockerTarget(c)
	tc.Log("aksi %s pada container docker %d (%s)", action, c.CTID, c.Name)
	switch action {
	case "stop":
		if err := client.Stop(ctx, target); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "stopped")
	case "freeze":
		if err := client.Pause(ctx, target); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "frozen")
	case "unfreeze":
		if err := client.Unpause(ctx, target); err != nil {
			return err
		}
		_ = cm.Store.SetContainerStatus(ctx, c.CTID, "running")
	}
	tc.Progress(100)
	return nil
}

func (cm *ContainerManager) dockerDestroy(tc *task.Context, c db.Container) error {
	ctx := tc.Ctx()
	tc.Log("destroy container docker %d (%s)", c.CTID, c.Name)
	tc.Progress(10)
	if err := cm.dockerClient().Remove(ctx, dockerTarget(c), true); err != nil {
		return err
	}
	tc.Progress(80)
	if _, err := cm.Store.DeleteContainer(ctx, c.CTID); err != nil {
		return fmt.Errorf("hapus definisi container: %w", err)
	}
	tc.Log("container docker terhapus")
	tc.Progress(100)
	return nil
}

func errDockerUnsupported(op string) error {
	return fmt.Errorf("%s tidak didukung untuk runtime docker", op)
}
