package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lixiangzhong/ipdb"
)

func createTestCSV(t *testing.T) string {
	t.Helper()

	csvData := `start_ip,end_ip,country,region,city,isp,asn
1.1.1.0,1.1.1.255,中国,浙江,杭州,电信,AS4134
8.8.8.8,8.8.8.8,美国,加利福尼亚,圣克拉拉,Google,AS15169
2001:db8::,2001:db8::ffff,中国,北京,北京,教育网,AS4538
`
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test.csv")
	if err := os.WriteFile(csvPath, []byte(csvData), 0644); err != nil {
		t.Fatalf("failed to write test csv: %v", err)
	}

	return csvPath
}

func createTestIPDB(t *testing.T) string {
	t.Helper()

	csvPath := filepath.Join("..", "..", "testdata", "full_coverage.csv")
	csvData, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatalf("failed to read fixture: %v", err)
	}

	tmpDir := t.TempDir()
	ipdbPath := filepath.Join(tmpDir, "test.ipdb")
	outFile, err := os.Create(ipdbPath)
	if err != nil {
		t.Fatalf("failed to create ipdb file: %v", err)
	}
	defer outFile.Close()

	if err := ipdb.CompileCSV(outFile, bytes.NewReader(csvData), "test metadata"); err != nil {
		t.Fatalf("CompileCSV failed: %v", err)
	}

	return ipdbPath
}

func TestFormatRegion(t *testing.T) {
	r1 := ipdb.Region{Country: "中国", Region: "浙江", City: "杭州", ISP: "电信", ASN: "AS4134"}
	if got := formatRegion(r1); got != "中国/浙江/杭州/电信/AS4134" {
		t.Errorf("expected '中国/浙江/杭州/电信/AS4134', got '%s'", got)
	}

	r2 := ipdb.Region{Country: "中国", ISP: "电信"}
	if got := formatRegion(r2); got != "中国/*/*/电信/*" {
		t.Errorf("expected '中国/*/*/电信/*', got '%s'", got)
	}

	r3 := ipdb.Region{}
	if got := formatRegion(r3); got != "*/*/*/*/*" {
		t.Errorf("expected '*/*/*/*/*', got '%s'", got)
	}
}

func TestProcessArgsText(t *testing.T) {
	csvPath := createTestCSV(t)
	db, err := loadDB(csvPath)
	if err != nil {
		t.Fatalf("loadDB failed: %v", err)
	}

	var buf bytes.Buffer
	args := []string{"1.1.1.1", "8.8.8.8", "2001:db8::1", "9.9.9.9", "invalid-ip"}
	if err := processArgs(db, args, false, &buf); err != nil {
		t.Fatalf("processArgs failed: %v", err)
	}

	output := buf.String()
	expectedLines := []string{
		"1.1.1.1: 中国/浙江/杭州/电信/AS4134",
		"8.8.8.8: 美国/加利福尼亚/圣克拉拉/Google/AS15169",
		"2001:db8::1: 中国/北京/北京/教育网/AS4538",
		"9.9.9.9: 未知",
		"invalid-ip: 非法IP",
	}

	for _, expected := range expectedLines {
		if !strings.Contains(output, expected) {
			t.Errorf("output missing expected string '%s'. Full output:\n%s", expected, output)
		}
	}
}

func TestProcessArgsJSON(t *testing.T) {
	csvPath := createTestCSV(t)
	db, err := loadDB(csvPath)
	if err != nil {
		t.Fatalf("loadDB failed: %v", err)
	}

	var buf bytes.Buffer
	args := []string{"1.1.1.1", "9.9.9.9"}
	if err := processArgs(db, args, true, &buf); err != nil {
		t.Fatalf("processArgs with json failed: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, `"ip": "1.1.1.1"`) || !strings.Contains(output, `"display": "中国/浙江/杭州/电信/AS4134"`) {
		t.Errorf("JSON output did not contain expected fields. Output:\n%s", output)
	}
}

func TestProcessStdin(t *testing.T) {
	csvPath := createTestCSV(t)
	db, err := loadDB(csvPath)
	if err != nil {
		t.Fatalf("loadDB failed: %v", err)
	}

	input := `Server 1.1.1.1 status OK.
DNS at 8.8.8.8 and IPv6 2001:db8::1 connected.
Unmapped IP 9.9.9.9 and version v1.2.3.4.5 here.`

	var buf bytes.Buffer
	processStdin(db, strings.NewReader(input), &buf)

	output := buf.String()
	expected := `Server 1.1.1.1(中国/浙江/杭州/电信/AS4134) status OK.
DNS at 8.8.8.8(美国/加利福尼亚/圣克拉拉/Google/AS15169) and IPv6 2001:db8::1(中国/北京/北京/教育网/AS4538) connected.
Unmapped IP 9.9.9.9(未知) and version v1.2.3.4.5 here.`

	if strings.TrimSpace(output) != strings.TrimSpace(expected) {
		t.Errorf("processStdin output mismatch.\nExpected:\n%s\nGot:\n%s", expected, output)
	}
}

func TestLoadBinaryIPDB(t *testing.T) {
	ipdbPath := createTestIPDB(t)
	db, err := loadDB(ipdbPath)
	if err != nil {
		t.Fatalf("loadDB binary ipdb failed: %v", err)
	}

	region, ok := db.Find("1.0.0.1")
	if !ok {
		t.Fatalf("Find(1.0.0.1) failed")
	}
	if region.Country != "AU" {
		t.Errorf("expected Country 'AU', got '%s'", region.Country)
	}
}

func TestLoadEmbeddedDB(t *testing.T) {
	t.Setenv("IPDB_FILE", "")
	db, err := loadDB("")
	if len(embeddedDBBytes) > 0 {
		if err != nil {
			t.Fatalf("loadDB with embedded dataset failed: %v", err)
		}
		if db == nil {
			t.Fatalf("expected non-nil db when loading embedded database")
		}
	} else {
		if err == nil {
			t.Fatalf("expected error when embedded dataset is empty")
		}
	}
}
