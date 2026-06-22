package ipdb

import (
	"bytes"
	"net/netip"
	"os"
	"testing"
)

// Testdata file names used by the public API and format tests.
const (
	testdataSparseMixed    = "testdata/sparse_mixed.csv"
	testdataFullCoverage   = "testdata/full_coverage.csv"
	testdataIPv4Single     = "testdata/full_ipv4_single.csv"
	testdataIPv6Single     = "testdata/full_ipv6_single.csv"
	testdataIPv4Boundaries = "testdata/full_ipv4_boundaries.csv"
	testdataIPv6Boundaries = "testdata/full_ipv6_boundaries.csv"
	testdataEmptyRegion    = "testdata/full_empty_region.csv"
	testdataOverlapIPv4    = "testdata/overlap_ipv4.csv"
	testdataIncompleteIPv4 = "testdata/incomplete_ipv4.csv"
	testdataIPv6Non64      = "testdata/ipv6_non64.csv"
)

// loadCSVFixture opens a testdata CSV fixture as a DB.
func loadCSVFixture(t *testing.T, path string) *DB {
	t.Helper()

	db, err := OpenCSV(path)
	if err != nil {
		t.Fatalf("OpenCSV(%q) error = %v", path, err)
	}
	return db
}

// compileCSVFixture compiles one CSV fixture into an in-memory dedicated file.
func compileCSVFixture(t *testing.T, path string, metadata string) []byte {
	t.Helper()

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open(%q) error = %v", path, err)
	}
	defer file.Close()

	var output bytes.Buffer
	if err := CompileCSV(&output, file, metadata); err != nil {
		t.Fatalf("CompileCSV(%q) error = %v", path, err)
	}
	return output.Bytes()
}

// TestLoadCSVFind verifies CSV loading, header mapping, mixed IP families, and string lookup.
func TestLoadCSVFind(t *testing.T) {
	db := loadCSVFixture(t, testdataSparseMixed)

	region, ok := db.Find("1.0.0.8")
	if !ok {
		t.Fatalf("Find() ok = false, want true")
	}
	want := Region{
		Country: "AU",
		Region:  "Queensland",
		City:    "Brisbane",
		ISP:     "Cloudflare",
		ASN:     "AS13335",
	}
	if region != want {
		t.Fatalf("Find() region = %#v, want %#v", region, want)
	}

	if _, ok := db.Find("1.0.1.1"); ok {
		t.Fatalf("Find() ok = true, want false for missing IP")
	}
}

// TestFindAddrAndIPv4Mapped verifies parsed-address lookup and IPv4-mapped IPv6 normalization.
func TestFindAddrAndIPv4Mapped(t *testing.T) {
	db := loadCSVFixture(t, testdataSparseMixed)

	ipv6Region, ok := db.FindAddr(netip.MustParseAddr("2001:db8::1234"))
	if !ok {
		t.Fatalf("FindAddr(IPv6) ok = false, want true")
	}
	if ipv6Region.ASN != "AS64500" {
		t.Fatalf("FindAddr(IPv6) ASN = %q, want %q", ipv6Region.ASN, "AS64500")
	}

	mappedRegion, ok := db.Find("::ffff:192.168.1.10")
	if !ok {
		t.Fatalf("Find(IPv4-mapped IPv6) ok = false, want true")
	}
	if mappedRegion.ISP != "Private ISP" {
		t.Fatalf("Find(IPv4-mapped IPv6) ISP = %q, want %q", mappedRegion.ISP, "Private ISP")
	}
}

// TestOpenCSV verifies the path-based loading helper.
func TestOpenCSV(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "ipdb-*.csv")
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	fixture, err := os.ReadFile(testdataSparseMixed)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", testdataSparseMixed, err)
	}
	if _, err := file.Write(fixture); err != nil {
		t.Fatalf("WriteString() error = %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if _, err := OpenCSV(file.Name()); err != nil {
		t.Fatalf("OpenCSV() error = %v", err)
	}
}

// TestLoadCSVRejectsOverlap verifies that overlapping ranges fail during loading.
func TestLoadCSVRejectsOverlap(t *testing.T) {
	_, err := OpenCSV(testdataOverlapIPv4)
	if err == nil {
		t.Fatalf("LoadCSV() error = nil, want overlap error")
	}
	if !containsAll(err.Error(), "line 3", "overlapping IPv4 range") {
		t.Fatalf("LoadCSV() error = %q, want line 3 overlap context", err)
	}
}

// TestLoadCSVReportsInvalidIPWithLine verifies that parse errors include useful row and field context.
func TestLoadCSVReportsInvalidIPWithLine(t *testing.T) {
	input := []byte(`start_ip,end_ip,country,region,city,isp,asn
1.0.0.0,1.0.0.255,AU,Queensland,Brisbane,Cloudflare,AS13335
1.0.0.999,1.0.1.255,AU,Queensland,Brisbane,Cloudflare,AS13335
`)

	_, err := LoadCSV(bytes.NewReader(input))
	if err == nil {
		t.Fatalf("LoadCSV() error = nil, want invalid IP error")
	}
	if !containsAll(err.Error(), "line 3", "start_ip") {
		t.Fatalf("LoadCSV() error = %q, want line and start_ip context", err)
	}
}

// TestLoadCSVRejectsMixedFamilyRange verifies that one row cannot span IPv4 and IPv6.
func TestLoadCSVRejectsMixedFamilyRange(t *testing.T) {
	input := []byte(`start_ip,end_ip,country,region,city,isp,asn
1.0.0.0,2001:db8::1,AU,Queensland,Brisbane,Cloudflare,AS13335
`)

	_, err := LoadCSV(bytes.NewReader(input))
	if err == nil {
		t.Fatalf("LoadCSV() error = nil, want mixed-family error")
	}
	if !containsAll(err.Error(), "same IP family") {
		t.Fatalf("LoadCSV() error = %q, want same IP family context", err)
	}
}

// TestCompileCSVLoad verifies the dedicated file round trip and metadata handling.
func TestCompileCSVLoad(t *testing.T) {
	output := compileCSVFixture(t, testdataFullCoverage, "test metadata")

	metadata, err := ReadMetadata(bytes.NewReader(output))
	if err != nil {
		t.Fatalf("ReadMetadata() error = %v", err)
	}
	if metadata != "test metadata" {
		t.Fatalf("ReadMetadata() = %q, want %q", metadata, "test metadata")
	}

	db, err := Load(bytes.NewReader(output))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if db.Metadata() != "test metadata" {
		t.Fatalf("Metadata() = %q, want %q", db.Metadata(), "test metadata")
	}

	ipv4Region, ok := db.Find("8.8.8.8")
	if !ok || ipv4Region.ASN != "AS13335" {
		t.Fatalf("Find(8.8.8.8) = (%#v, %v), want ASN AS13335", ipv4Region, ok)
	}

	ipv6Region, ok := db.Find("0:0:0:1::1234")
	if !ok || ipv6Region.Region != "IPv6 Rest" {
		t.Fatalf("Find(IPv6) = (%#v, %v), want IPv6 Rest", ipv6Region, ok)
	}
}

// TestCompileCSVLoadMatchesCSVLookup compares direct CSV lookup with compiled-file lookup.
func TestCompileCSVLoadMatchesCSVLookup(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		lookupIPs []string
	}{
		{
			name: "dual family merged boundaries",
			path: testdataFullCoverage,
			lookupIPs: []string{
				"0.0.0.0",
				"0.0.0.255",
				"0.0.1.0",
				"0.0.2.0",
				"8.8.8.8",
				"255.255.255.255",
				"::",
				"::ffff:ffff:ffff:ffff",
				"0:0:0:1::",
				"0:0:0:1:ffff:ffff:ffff:ffff",
				"0:0:0:2::",
				"2001:db8::1",
				"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
			},
		},
		{
			name: "ipv4 single full range",
			path: testdataIPv4Single,
			lookupIPs: []string{
				"0.0.0.0",
				"1.2.3.4",
				"255.255.255.255",
				"::",
				"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
			},
		},
		{
			name: "ipv6 single full range",
			path: testdataIPv6Single,
			lookupIPs: []string{
				"0.0.0.0",
				"255.255.255.255",
				"::",
				"2001:db8::1",
				"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
			},
		},
		{
			name: "ipv4 transition boundaries",
			path: testdataIPv4Boundaries,
			lookupIPs: []string{
				"0.0.0.0",
				"0.0.0.1",
				"127.255.255.255",
				"128.0.0.0",
				"255.255.255.254",
				"255.255.255.255",
				"::ffff:128.0.0.0",
			},
		},
		{
			name: "ipv6 high64 transition boundaries",
			path: testdataIPv6Boundaries,
			lookupIPs: []string{
				"::",
				"::1",
				"0:0:0:0:ffff:ffff:ffff:ffff",
				"0:0:0:1::",
				"7fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
				"8000::",
				"ffff:ffff:ffff:fffe:ffff:ffff:ffff:ffff",
				"ffff:ffff:ffff:ffff::",
				"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
			},
		},
		{
			name: "empty region",
			path: testdataEmptyRegion,
			lookupIPs: []string{
				"0.0.0.0",
				"203.0.113.10",
				"255.255.255.255",
				"::",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertCompiledMatchesCSV(t, tt.path, tt.lookupIPs)
		})
	}
}

// assertCompiledMatchesCSV compares direct CSV lookup with compiled dedicated-file lookup.
func assertCompiledMatchesCSV(t *testing.T, path string, lookupIPs []string) {
	t.Helper()

	csvDB := loadCSVFixture(t, path)
	compiledBytes := compileCSVFixture(t, path, "compare metadata")
	compiledDB, err := Load(bytes.NewReader(compiledBytes))
	if err != nil {
		t.Fatalf("Load(compiled %q) error = %v", path, err)
	}

	for _, lookupIP := range lookupIPs {
		csvRegion, csvOK := csvDB.Find(lookupIP)
		compiledRegion, compiledOK := compiledDB.Find(lookupIP)
		if csvOK != compiledOK || csvRegion != compiledRegion {
			t.Fatalf("Find(%q) mismatch for %s: csv=(%#v, %v), compiled=(%#v, %v)", lookupIP, path, csvRegion, csvOK, compiledRegion, compiledOK)
		}
	}
}

// TestCompileCSVRejectsIncompleteIPv4 verifies dedicated files require full IPv4 coverage.
func TestCompileCSVRejectsIncompleteIPv4(t *testing.T) {
	var output bytes.Buffer
	file, openErr := os.Open(testdataIncompleteIPv4)
	if openErr != nil {
		t.Fatalf("Open(%q) error = %v", testdataIncompleteIPv4, openErr)
	}
	defer file.Close()

	err := CompileCSV(&output, file, "")
	if err == nil {
		t.Fatalf("CompileCSV() error = nil, want incomplete IPv4 error")
	}
	if !containsAll(err.Error(), "255.255.255.255") {
		t.Fatalf("CompileCSV() error = %q, want full coverage context", err)
	}
}

// TestCompileCSVRejectsIPv6Non64 verifies v1 IPv6 input must align to /64 boundaries.
func TestCompileCSVRejectsIPv6Non64(t *testing.T) {
	var output bytes.Buffer
	file, openErr := os.Open(testdataIPv6Non64)
	if openErr != nil {
		t.Fatalf("Open(%q) error = %v", testdataIPv6Non64, openErr)
	}
	defer file.Close()

	err := CompileCSV(&output, file, "")
	if err == nil {
		t.Fatalf("CompileCSV() error = nil, want IPv6 alignment error")
	}
	if !containsAll(err.Error(), "/64 aligned") {
		t.Fatalf("CompileCSV() error = %q, want /64 alignment context", err)
	}
}

// containsAll reports whether text contains every provided substring.
func containsAll(text string, substrings ...string) bool {
	for _, substring := range substrings {
		if !bytes.Contains([]byte(text), []byte(substring)) {
			return false
		}
	}

	return true
}
