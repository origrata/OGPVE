package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"ogpve/internal/db"
)

func TestNodeEndpoints(t *testing.T) {
	agentSrv := fakeAgent(t)
	defer agentSrv.Close()
	h := testServer(t, agentSrv.URL)
	cookie := loginCookie(t, h, "admin", "benar")

	// Tanpa auth -> 401.
	rec := doJSON(t, h, nil, http.MethodGet, "/api/v1/nodes", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa login -> %d, harap 401", rec.Code)
	}

	// List kosong.
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/nodes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list -> %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Nodes []db.Node `json:"nodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Nodes) != 0 {
		t.Fatalf("nodes = %+v, harap kosong", listResp.Nodes)
	}

	// Hostname/agent_url tidak valid -> 400.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/nodes", `{"hostname":"!bad","agent_url":"http://x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("hostname invalid -> %d, harap 400", rec.Code)
	}

	// Buat node n1.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/nodes",
		`{"hostname":"n1","agent_url":"`+agentSrv.URL+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat node -> %d %s", rec.Code, rec.Body.String())
	}
	var nodeResp db.Node
	if err := json.Unmarshal(rec.Body.Bytes(), &nodeResp); err != nil {
		t.Fatal(err)
	}
	if nodeResp.Hostname != "n1" || nodeResp.AgentURL != agentSrv.URL {
		t.Fatalf("node = %+v", nodeResp)
	}

	// VM dengan node_id "ghost" -> 400 (node tidak ada).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms", `{"name":"vm-x","node_id":"ghost"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("node_id ghost -> %d, harap 400", rec.Code)
	}

	// VM dengan node_id n1 -> 201, VM node_id = n1.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms", `{"name":"vm-n1","node_id":"n1","cores":1,"memory_mb":512}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat VM dengan node -> %d %s", rec.Code, rec.Body.String())
	}
	var vmDetailResp struct {
		VM db.VM `json:"vm"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &vmDetailResp); err != nil {
		t.Fatal(err)
	}
	if vmDetailResp.VM.NodeID != "n1" {
		t.Fatalf("VM node_id = %q, harap n1", vmDetailResp.VM.NodeID)
	}

	// Task vm.start dengan params vmid -> node_id otomatis n1 (dari VM).
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/tasks", `{"type":"vm.start","params":{"vmid":100}}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("task vm.start -> %d %s", rec.Code, rec.Body.String())
	}
	var task db.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.NodeID == nil || *task.NodeID != "n1" {
		t.Fatalf("task node_id = %v, harap n1", task.NodeID)
	}

	// Task dengan node_id "ghost" -> 400.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/tasks",
		`{"type":"node.inventory.refresh","node_id":"ghost"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("task node_id ghost -> %d, harap 400", rec.Code)
	}

	// Task dengan node_id n1 -> 202, task node_id n1.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/tasks",
		`{"type":"node.inventory.refresh","node_id":"n1"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("task node.inventory.refresh -> %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.NodeID == nil || *task.NodeID != "n1" {
		t.Fatalf("task node_id = %v, harap n1", task.NodeID)
	}

	// Container dengan node_id n1 -> 202 task ct.create, task node_id = n1.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/containers",
		`{"name":"ct-n1","node_id":"n1","distro":"ubuntu","cores":0,"memory_mb":0,"unprivileged":false}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("buat container dengan node -> %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.NodeID == nil || *task.NodeID != "n1" {
		t.Fatalf("task ct.create node_id = %v, harap n1", task.NodeID)
	}

	// Node dengan workload (VM vm-n1) -> hapus 409.
	rec = doJSON(t, h, cookie, http.MethodDelete, "/api/v1/nodes/n1", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("hapus node dengan workload -> %d, harap 409", rec.Code)
	}

	// Nonaktifkan node n1 -> VM dengan node_id n1 -> 400.
	rec = doJSON(t, h, cookie, http.MethodPut, "/api/v1/nodes/n1", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update node -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms", `{"name":"vm-x2","node_id":"n1","cores":1,"memory_mb":512}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("VM di node nonaktif -> %d, harap 400", rec.Code)
	}

	// Aktifkan lagi.
	rec = doJSON(t, h, cookie, http.MethodPut, "/api/v1/nodes/n1", `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update node enabled -> %d %s", rec.Code, rec.Body.String())
	}

	// Refresh node n1 (agent masih hidup) -> 200, node online.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/nodes/n1/refresh", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh node -> %d %s", rec.Code, rec.Body.String())
	}
	var refreshResp struct {
		Node struct {
			Hostname string `json:"hostname"`
			Online   bool   `json:"online"`
		} `json:"node"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refreshResp); err != nil {
		t.Fatal(err)
	}
	if refreshResp.Node.Hostname != "n1" || !refreshResp.Node.Online {
		t.Fatalf("node n1 harus online setelah refresh: %+v", refreshResp.Node)
	}

	// Node n2 tanpa workload: refresh lalu hapus -> 200.
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/nodes",
		`{"hostname":"n2","agent_url":"`+agentSrv.URL+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("buat node n2 -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodPost, "/api/v1/nodes/n2/refresh", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh node n2 -> %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, cookie, http.MethodDelete, "/api/v1/nodes/n2", "")
	if rec.Code != http.StatusOK || !contains(rec.Body.String(), `"deleted"`) {
		t.Fatalf("hapus node tanpa workload -> %d %s", rec.Code, rec.Body.String())
	}
	// Get node yang hilang -> 404.
	rec = doJSON(t, h, cookie, http.MethodGet, "/api/v1/nodes/n2", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get node hilang -> %d, harap 404", rec.Code)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
