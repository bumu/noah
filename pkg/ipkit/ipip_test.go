package ipkit

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"net"
	"noah/pkg/configkit"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/ipipdotnet/ipdb-go"
)

// buildTestDualStackIPDB builds a valid binary .ipdb file with both IPv4 and IPv6
// records so tests can verify FileIPDB against ipdb-go's reference reader.
func buildTestDualStackIPDB(t *testing.T, records map[string]string) string {
	t.Helper()

	type trieNode struct {
		left, right int
	}
	nodes := []trieNode{{0, 0}}

	var dataBuf bytes.Buffer
	// Reserve 2 zero bytes at offset 0 (empty sentinel for node == nodeCount).
	dataBuf.Write([]byte{0, 0})

	recordOffset := func(rec string) int {
		off := dataBuf.Len()
		var sz [2]byte
		binary.BigEndian.PutUint16(sz[:], uint16(len(rec)))
		dataBuf.Write(sz[:])
		dataBuf.WriteString(rec)
		return off
	}

	// Collect leaf assignments so we can fill leaf values after nodeCount is final.
	type leafRef struct {
		nodeIdx int
		bit     int
		dataOff int
	}
	var leaves []leafRef

	for ipStr, rec := range records {
		ip := net.ParseIP(ipStr)
		if ip == nil {
			t.Fatalf("invalid test ip %q", ipStr)
		}
		ip16 := ip.To16()
		off := recordOffset(rec)

		cur := 0
		for i := 0; i < 127; i++ {
			bit := ((0xFF & int(ip16[i>>3])) >> uint(7-(i%8))) & 1
			var next int
			if bit == 0 {
				next = nodes[cur].left
			} else {
				next = nodes[cur].right
			}
			if next == 0 {
				next = len(nodes)
				nodes = append(nodes, trieNode{})
				if bit == 0 {
					nodes[cur].left = next
				} else {
					nodes[cur].right = next
				}
			}
			cur = next
		}
		lastBit := ((0xFF & int(ip16[127>>3])) >> uint(7-(127%8))) & 1
		leaves = append(leaves, leafRef{nodeIdx: cur, bit: lastBit, dataOff: off})
	}

	nodeCount := len(nodes)
	// Point unset child pointers to nodeCount (empty sentinel).
	for i := range nodes {
		if nodes[i].left == 0 {
			nodes[i].left = nodeCount
		}
		if nodes[i].right == 0 {
			nodes[i].right = nodeCount
		}
	}
	for _, lf := range leaves {
		val := nodeCount + lf.dataOff
		if lf.bit == 0 {
			nodes[lf.nodeIdx].left = val
		} else {
			nodes[lf.nodeIdx].right = val
		}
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

	path := filepath.Join(t.TempDir(), "test_dualstack.ipdb")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFileIPDBMatchesReferenceForIPv4AndIPv6(t *testing.T) {
	path := buildTestDualStackIPDB(t, map[string]string{
		"1.1.1.1":              "Australia\tQueensland\tSouth Brisbane\tCloudflare",
		"8.8.8.8":              "United States\tCalifornia\tMountain View\tGoogle",
		"2606:4700:4700::1111": "United States\tCalifornia\tSan Francisco\tCloudflare",
	})

	ref, err := ipdb.NewCity(path)
	if err != nil {
		t.Fatalf("reference ipdb.NewCity failed: %v", err)
	}

	db, err := OpenFileIPDB(path, 2)
	if err != nil {
		t.Fatalf("OpenFileIPDB failed: %v", err)
	}
	defer db.Close()

	if !db.IsIPv4() || !db.IsIPv6() {
		t.Fatalf("expected dual-stack support, got ipv4=%v ipv6=%v", db.IsIPv4(), db.IsIPv6())
	}

	for _, addr := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		want, err := ref.FindInfo(addr, "CN")
		if err != nil {
			t.Fatalf("ref.FindInfo(%s): %v", addr, err)
		}
		got, err := db.FindInfo(addr, "CN")
		if err != nil {
			t.Fatalf("db.FindInfo(%s): %v", addr, err)
		}
		if got.CountryName != want.CountryName ||
			got.RegionName != want.RegionName ||
			got.CityName != want.CityName ||
			got.IspDomain != want.IspDomain {
			t.Fatalf("FindInfo(%s) = %+v, want %+v", addr, got, want)
		}
	}

	// Verify LRU cache size bound is respected after 3 distinct lookups with cacheMax=2.
	db.cacheMu.Lock()
	cacheLen := db.cacheOrder.Len()
	db.cacheMu.Unlock()
	if cacheLen != 2 {
		t.Fatalf("cacheLen = %d, want 2", cacheLen)
	}

	// Invalid IP format returns ErrIPFormat.
	if _, err := db.FindInfo("not-an-ip", "CN"); err != ipdb.ErrIPFormat {
		t.Fatalf("invalid ip err = %v, want ErrIPFormat", err)
	}

	// Unmapped IP returns ErrDataNotExists.
	if _, err := db.FindInfo("203.0.113.99", "CN"); err != ipdb.ErrDataNotExists {
		t.Fatalf("unmapped ip err = %v, want ErrDataNotExists", err)
	}
}

func TestFileIPDBConcurrentReads(t *testing.T) {
	path := buildTestDualStackIPDB(t, map[string]string{
		"1.1.1.1":              "Australia\tQueensland\tSouth Brisbane\tCloudflare",
		"2606:4700:4700::1111": "United States\tCalifornia\tSan Francisco\tCloudflare",
	})

	db, err := OpenFileIPDB(path, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			addr := "1.1.1.1"
			if id%2 == 1 {
				addr = "2606:4700:4700::1111"
			}
			for j := 0; j < 20; j++ {
				info, err := db.FindInfo(addr, "CN")
				if err != nil {
					t.Errorf("concurrent FindInfo(%s): %v", addr, err)
					return
				}
				if info.IspDomain != "Cloudflare" {
					t.Errorf("unexpected IspDomain %q", info.IspDomain)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestIpdbFindUsesGlobalConfigPath(t *testing.T) {
	path := buildTestDualStackIPDB(t, map[string]string{
		"1.1.1.1": "Australia\tQueensland\tSouth Brisbane\tCloudflare",
	})

	orig := configkit.GlobalConfig.Ipdb
	t.Cleanup(func() {
		configkit.GlobalConfig.Ipdb = orig
		ResetDefaultIPDB()
	})

	configkit.GlobalConfig.Ipdb = configkit.Ipdb{Path: path}
	ResetDefaultIPDB()

	info, err := IpdbFind("1.1.1.1")
	if err != nil {
		t.Fatalf("IpdbFind failed: %v", err)
	}
	if info.CityName != "South Brisbane" || info.IspDomain != "Cloudflare" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestFileIPDBMatchesRealFileWhenProvided(t *testing.T) {
	realPath := os.Getenv("IPDB_REAL_FILE")
	if realPath == "" {
		t.Skip("set IPDB_REAL_FILE to verify against a real .ipdb file")
	}

	ref, err := ipdb.NewCity(realPath)
	if err != nil {
		t.Fatalf("ref ipdb.NewCity: %v", err)
	}
	db, err := OpenFileIPDB(realPath, 64)
	if err != nil {
		t.Fatalf("OpenFileIPDB: %v", err)
	}
	defer db.Close()

	for _, addr := range []string{"1.1.1.1", "8.8.8.8", "114.114.114.114", "223.5.5.5", "118.28.8.8"} {
		want, wantErr := ref.FindInfo(addr, "CN")
		got, gotErr := db.FindInfo(addr, "CN")
		if (wantErr != nil) != (gotErr != nil) {
			t.Fatalf("FindInfo(%s) err mismatch: got=%v want=%v", addr, gotErr, wantErr)
		}
		if wantErr == nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("FindInfo(%s) mismatch:\n got=%+v\nwant=%+v", addr, got, want)
		}
	}
}
