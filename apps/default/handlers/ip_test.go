package handlers

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"noah/pkg/configkit"
	"noah/pkg/ipkit"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ipipdotnet/ipdb-go"
)

func buildHandlerTestIPDB(t *testing.T, ipStr, rec string) string {
	t.Helper()

	type trieNode struct{ left, right int }
	nodes := []trieNode{{0, 0}}

	var dataBuf bytes.Buffer
	dataBuf.Write([]byte{0, 0})
	dataOff := dataBuf.Len()
	var sz [2]byte
	binary.BigEndian.PutUint16(sz[:], uint16(len(rec)))
	dataBuf.Write(sz[:])
	dataBuf.WriteString(rec)

	ip16 := net.ParseIP(ipStr).To16()
	cur := 0
	for i := 0; i < 127; i++ {
		bit := ((0xFF & int(ip16[i>>3])) >> uint(7-(i%8))) & 1
		next := len(nodes)
		nodes = append(nodes, trieNode{})
		if bit == 0 {
			nodes[cur].left = next
		} else {
			nodes[cur].right = next
		}
		cur = next
	}
	nodeCount := len(nodes)
	for i := range nodes {
		if nodes[i].left == 0 {
			nodes[i].left = nodeCount
		}
		if nodes[i].right == 0 {
			nodes[i].right = nodeCount
		}
	}
	lastBit := ((0xFF & int(ip16[127>>3])) >> uint(7-(127%8))) & 1
	if lastBit == 0 {
		nodes[cur].left = nodeCount + dataOff
	} else {
		nodes[cur].right = nodeCount + dataOff
	}

	var nodeBuf bytes.Buffer
	var u32 [4]byte
	for _, n := range nodes {
		binary.BigEndian.PutUint32(u32[:], uint32(n.left))
		nodeBuf.Write(u32[:])
		binary.BigEndian.PutUint32(u32[:], uint32(n.right))
		nodeBuf.Write(u32[:])
	}

	meta := ipdb.MetaData{
		Build:     1700000000,
		IPVersion: ipdb.IPv4 | ipdb.IPv6,
		Languages: map[string]int{"CN": 0},
		NodeCount: nodeCount,
		TotalSize: nodeBuf.Len() + dataBuf.Len(),
		Fields:    []string{"country_name", "region_name", "city_name", "isp_domain"},
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	binary.BigEndian.PutUint32(u32[:], uint32(len(metaJSON)))
	out.Write(u32[:])
	out.Write(metaJSON)
	out.Write(nodeBuf.Bytes())
	out.Write(dataBuf.Bytes())

	path := filepath.Join(t.TempDir(), "handler_test.ipdb")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestIpJsonHandlerWithIPDBAndFallback(t *testing.T) {
	orig := configkit.GlobalConfig.Ipdb
	t.Cleanup(func() {
		configkit.GlobalConfig.Ipdb = orig
		ipkit.ResetDefaultIPDB()
	})

	dbPath := buildHandlerTestIPDB(t, "1.1.1.1", "Australia\tQueensland\tSouth Brisbane\tCloudflare")
	configkit.GlobalConfig.Ipdb = configkit.Ipdb{Path: dbPath}
	ipkit.ResetDefaultIPDB()

	mux := chi.NewMux()
	Register(registerDeps{Mux: mux})

	// 1. Explicit IP lookup via /{ip}/json
	req := httptest.NewRequest(http.MethodGet, "/1.1.1.1/json", nil)
	req.Header.Set("X-Real-IP", "203.0.113.10")
	req.Header.Set("User-Agent", "test-agent")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var resp IpResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.SearchIp != "1.1.1.1" || resp.ClientIp != "203.0.113.10" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if resp.IpInfo == nil || resp.IpInfo.Country != "Australia" || resp.IpInfo.ISP != "Cloudflare" {
		t.Fatalf("unexpected ip_info: %+v", resp.IpInfo)
	}

	// 2. Self IP lookup via /json
	reqSelf := httptest.NewRequest(http.MethodGet, "/json", nil)
	reqSelf.Header.Set("X-Real-IP", "1.1.1.1")
	recSelf := httptest.NewRecorder()
	mux.ServeHTTP(recSelf, reqSelf)

	var respSelf IpResponse
	if err := json.Unmarshal(recSelf.Body.Bytes(), &respSelf); err != nil {
		t.Fatalf("unmarshal self: %v", err)
	}
	if respSelf.IpInfo == nil || respSelf.IpInfo.City != "South Brisbane" {
		t.Fatalf("unexpected self ip_info: %+v", respSelf.IpInfo)
	}

	// 3. Graceful degradation when ipdb file does not exist
	configkit.GlobalConfig.Ipdb = configkit.Ipdb{Path: "/nonexistent/ip_dualstack.ipdb"}
	ipkit.ResetDefaultIPDB()

	reqMissing := httptest.NewRequest(http.MethodGet, "/1.1.1.1/json", nil)
	recMissing := httptest.NewRecorder()
	mux.ServeHTTP(recMissing, reqMissing)

	if recMissing.Code != http.StatusOK {
		t.Fatalf("missing db status = %d, want 200", recMissing.Code)
	}
	var respMissing IpResponse
	if err := json.Unmarshal(recMissing.Body.Bytes(), &respMissing); err != nil {
		t.Fatalf("unmarshal missing: %v", err)
	}
	if respMissing.IpInfo != nil {
		t.Fatalf("expected nil ip_info when db missing, got %+v", respMissing.IpInfo)
	}
}
