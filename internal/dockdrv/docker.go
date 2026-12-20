// Package dockdrv adalah klien Docker Engine API di atas unix socket
// (hanya stdlib). Socket Docker setara root di host — paket ini hanya
// dipanggil dari proses agent dengan input terstruktur (bukan shell).
package dockdrv

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const defaultSocketPath = "/var/run/docker.sock"

// Client adalah klien Docker Engine API.
type Client struct {
	baseURL    string
	http       *http.Client
	socketPath string
	dialRaw    func(ctx context.Context) (net.Conn, error)
}

// NewClient membuat klien produksi yang berbicara lewat unix socket.
// socketPath kosong memakai env OGPVE_DOCKER_SOCKET atau default Docker.
func NewClient(socketPath string) *Client {
	if socketPath == "" {
		socketPath = os.Getenv("OGPVE_DOCKER_SOCKET")
	}
	if socketPath == "" {
		socketPath = defaultSocketPath
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		baseURL: "http://docker", http: &http.Client{Transport: tr}, socketPath: socketPath,
		dialRaw: func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
}

// NewClientWithHTTP membuat klien untuk test (baseURL httptest).
func NewClientWithHTTP(baseURL string, hc *http.Client) *Client {
	host := baseURL
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	return &Client{
		baseURL: baseURL, http: hc,
		dialRaw: func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", host)
		},
	}
}

// SocketPath melaporkan path socket yang dipakai (untuk logging/diagnostik).
func (c *Client) SocketPath() string { return c.socketPath }

// PortBinding adalah satu pemetaan port host→container.
type PortBinding struct {
	HostPort      int
	ContainerPort int
	Proto         string // tcp (default), udp, sctp
}

func (p PortBinding) proto() string {
	if p.Proto == "" {
		return "tcp"
	}
	return p.Proto
}

func (c *Client) do(req *http.Request) ([]byte, int, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func httpErr(op string, status int, body []byte) error {
	msg := strings.TrimSpace(string(body))
	if len(msg) > 512 {
		msg = msg[:512]
	}
	return fmt.Errorf("docker %s: HTTP %d: %s", op, status, msg)
}

// Available memeriksa daemon hidup dan mengembalikan versinya.
func (c *Client) Available(ctx context.Context) (bool, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/_ping", nil)
	if err != nil {
		return false, "", err
	}
	if _, status, err := c.do(req); err != nil || status != http.StatusOK {
		return false, "", err
	}
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/version", nil)
	if err != nil {
		return false, "", err
	}
	body, status, err := c.do(req2)
	if err != nil || status != http.StatusOK {
		return false, "", err
	}
	var v struct {
		Version string `json:"Version"`
	}
	_ = json.Unmarshal(body, &v)
	return true, v.Version, nil
}

// PullImage menarik image; onLine menerima baris статус/progres daemon.
func (c *Client) PullImage(ctx context.Context, ref string, onLine func(string)) error {
	fromImage, tag := splitImageRef(ref)
	q := url.Values{}
	q.Set("fromImage", fromImage)
	if tag != "" {
		q.Set("tag", tag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return httpErr("pull "+ref, resp.StatusCode, body)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Status      string `json:"status"`
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
			ProgressDetail struct {
				Current int64 `json:"current"`
				Total   int64 `json:"total"`
			} `json:"progressDetail"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Error != "" || ev.ErrorDetail.Message != "" {
			msg := ev.ErrorDetail.Message
			if msg == "" {
				msg = ev.Error
			}
			return fmt.Errorf("pull %s: %s", ref, msg)
		}
		text := ev.Status
		if ev.ProgressDetail.Total > 0 {
			text = fmt.Sprintf("%s %d/%d", text, ev.ProgressDetail.Current, ev.ProgressDetail.Total)
		}
		if onLine != nil && text != "" {
			onLine(text)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	return nil
}

func splitImageRef(ref string) (string, string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref, ""
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, "latest"
}

// CreateContainer membuat container dan mengembalikan ID daemon-nya.
func (c *Client) CreateContainer(ctx context.Context, name, image string, cmd, env []string, ports []PortBinding, memoryMB int64, nanoCPUs int64, restart string, binds []string) (string, error) {
	body := map[string]any{"Image": image}
	if len(cmd) > 0 {
		body["Cmd"] = cmd
	}
	if len(env) > 0 {
		body["Env"] = env
	}
	hc := map[string]any{}
	if len(ports) > 0 {
		exposed := map[string]any{}
		bindings := map[string]any{}
		for _, p := range ports {
			key := fmt.Sprintf("%d/%s", p.ContainerPort, p.proto())
			exposed[key] = map[string]any{}
			bindings[key] = []map[string]any{{"HostPort": fmt.Sprintf("%d", p.HostPort)}}
		}
		body["ExposedPorts"] = exposed
		hc["PortBindings"] = bindings
	}
	if memoryMB > 0 {
		hc["Memory"] = memoryMB << 20
	}
	if nanoCPUs > 0 {
		hc["NanoCPUs"] = nanoCPUs
	}
	if restart != "" && restart != "no" {
		hc["RestartPolicy"] = map[string]any{"Name": restart}
	}
	if len(binds) > 0 {
		hc["Binds"] = binds
	}
	if len(hc) > 0 {
		body["HostConfig"] = hc
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	u := c.baseURL + "/containers/create?name=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(raw)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	respBody, status, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("create container: %w", err)
	}
	if status < 200 || status >= 300 {
		return "", httpErr("create container", status, respBody)
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", fmt.Errorf("parse respons create: %w", err)
	}
	return out.ID, nil
}

func (c *Client) postAction(ctx context.Context, op, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	body, status, err := c.do(req)
	if err != nil {
		return fmt.Errorf("docker %s: %w", op, err)
	}
	if status < 200 || status >= 300 {
		return httpErr(op, status, body)
	}
	return nil
}

// Start memulai container.
func (c *Client) Start(ctx context.Context, id string) error {
	return c.postAction(ctx, "start", "/containers/"+url.PathEscape(id)+"/start")
}

// Stop menghentikan container dengan tenggang 10 detik.
func (c *Client) Stop(ctx context.Context, id string) error {
	return c.postAction(ctx, "stop", "/containers/"+url.PathEscape(id)+"/stop?t=10")
}

// Pause membekukan container.
func (c *Client) Pause(ctx context.Context, id string) error {
	return c.postAction(ctx, "pause", "/containers/"+url.PathEscape(id)+"/pause")
}

// Unpause melanjutkan container yang dibekukan.
func (c *Client) Unpause(ctx context.Context, id string) error {
	return c.postAction(ctx, "unpause", "/containers/"+url.PathEscape(id)+"/unpause")
}

// Remove menghapus container (dengan paksa bila diminta).
func (c *Client) Remove(ctx context.Context, id string, force bool) error {
	u := "/containers/" + url.PathEscape(id)
	if force {
		u += "?force=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+u, nil)
	if err != nil {
		return err
	}
	body, status, err := c.do(req)
	if err != nil {
		return fmt.Errorf("docker remove: %w", err)
	}
	if status == http.StatusNotFound {
		return nil // idempoten: sudah tidak ada di daemon
	}
	if status < 200 || status >= 300 {
		return httpErr("remove", status, body)
	}
	return nil
}

// InspectState memetakan status daemon ke status DB OGPVE.
// Container yang hilang di daemon (dihapus manual) dipetakan ke stopped.
func (c *Client) InspectState(ctx context.Context, idOrName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/containers/"+url.PathEscape(idOrName)+"/json", nil)
	if err != nil {
		return "", err
	}
	body, status, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("docker inspect: %w", err)
	}
	if status == http.StatusNotFound {
		return "stopped", nil
	}
	if status < 200 || status >= 300 {
		return "", httpErr("inspect", status, body)
	}
	var out struct {
		State struct {
			Status string `json:"Status"`
		} `json:"State"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("parse inspect: %w", err)
	}
	switch out.State.Status {
	case "running":
		return "running", nil
	case "paused":
		return "frozen", nil
	default: // created, restarting, exited, dead, removing
		return "stopped", nil
	}
}

// Logs membaca tail log container, mendemux frame stdcopy Docker.
func (c *Client) Logs(ctx context.Context, id string, tail int) (string, error) {
	if tail <= 0 {
		tail = 200
	}
	u := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1&tail=%d", c.baseURL, url.PathEscape(id), tail)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker logs: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", httpErr("logs", resp.StatusCode, body)
	}
	return demuxStdcopy(resp.Body)
}

func demuxStdcopy(r io.Reader) (string, error) {
	var sb strings.Builder
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return sb.String(), err
		}
		n := binary.BigEndian.Uint32(header[4:8])
		if n > 0 {
			payload := make([]byte, n)
			if _, err := io.ReadFull(r, payload); err != nil {
				return sb.String(), err
			}
			sb.Write(payload)
		}
	}
	return sb.String(), nil
}

// ExecSession adalah sesi exec interaktif yang sudah ter-hijack.
type ExecSession struct {
	Conn   net.Conn
	ExecID string
	client *Client
}

// Resize mengubah ukuran terminal exec (h=tinggi baris, w=lebar kolom).
func (s *ExecSession) Resize(ctx context.Context, h, w int) error {
	return s.client.postAction(ctx, "exec resize",
		fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", url.PathEscape(s.ExecID), h, w))
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// ExecAttach membuat exec interaktif (TTY) dan mengembalikan koneksi stream
// mentahnya untuk dijembatani ke WebSocket console.
func (c *Client) ExecAttach(ctx context.Context, containerID string, cmd []string) (*ExecSession, error) {
	createBody := map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true,
		"Tty": true, "Cmd": cmd,
	}
	raw, err := json.Marshal(createBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/containers/"+url.PathEscape(containerID)+"/exec", strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	respBody, status, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("exec create: %w", err)
	}
	if status < 200 || status >= 300 {
		return nil, httpErr("exec create", status, respBody)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(respBody, &created); err != nil || created.ID == "" {
		return nil, fmt.Errorf("parse exec create: %v", err)
	}

	if c.dialRaw == nil {
		return nil, fmt.Errorf("dial mentah tidak terkonfigurasi")
	}
	conn, err := c.dialRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("dial exec: %w", err)
	}
	startBody, _ := json.Marshal(map[string]any{"Detach": false, "Tty": true})
	var sb strings.Builder
	fmt.Fprintf(&sb, "POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s",
		url.PathEscape(created.ID), len(startBody), startBody)
	if _, err := conn.Write([]byte(sb.String())); err != nil {
		conn.Close()
		return nil, fmt.Errorf("tulis exec start: %w", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("baca respons exec start: %w", err)
	}
	if !strings.Contains(statusLine, "101") {
		rest, _ := io.ReadAll(io.LimitReader(br, 512))
		conn.Close()
		return nil, fmt.Errorf("exec start ditolak: %s %s", strings.TrimSpace(statusLine), strings.TrimSpace(string(rest)))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("baca header exec start: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	return &ExecSession{Conn: &bufferedConn{Conn: conn, r: br}, ExecID: created.ID, client: c}, nil
}

// ParsePorts mem-parsing baris-baris "host:container[/proto]" menjadi binding.
func ParsePorts(s string) ([]PortBinding, error) {
	var out []PortBinding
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
		out = append(out, PortBinding{HostPort: hostPort, ContainerPort: contPort, Proto: proto})
	}
	return out, nil
}

// ParseVolumes mem-parsing baris-baris "host:container[:ro|rw]" menjadi bind spec
// Docker (HostConfig.Binds). Path harus absolut; ':' di dalam path tidak didukung
// (batasan sintaks Docker). Mode "rw" dinormalkan ke bentuk 2-bagian; baris kosong
// di-skip; string kosong → nil tanpa error.
func ParseVolumes(s string) ([]string, error) {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 2 || len(parts) > 3 {
			return nil, fmt.Errorf("format volume harus host:container[:ro] (':' tidak boleh di dalam path): %s", line)
		}
		host, cont := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if !strings.HasPrefix(host, "/") || !strings.HasPrefix(cont, "/") {
			return nil, fmt.Errorf("path host/container harus absolut: %s", line)
		}
		mode := ""
		if len(parts) == 3 {
			m := strings.ToLower(strings.TrimSpace(parts[2]))
			if m != "ro" && m != "rw" {
				return nil, fmt.Errorf("mode volume harus ro|rw: %s", line)
			}
			if m == "ro" {
				mode = ":ro"
			}
		}
		out = append(out, host+":"+cont+mode)
	}
	return out, nil
}
