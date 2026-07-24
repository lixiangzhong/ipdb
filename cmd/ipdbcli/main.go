package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/lixiangzhong/ipdb"
)

const version = "v0.1.0"

//go:embed default.ipdb
var embeddedDBBytes []byte

// ipCandidateRegex matches potential IPv4 or IPv6 candidates in text.
// Substrings matched by regex are further validated via netip.ParseAddr.
var ipCandidateRegex = regexp.MustCompile(`(?i)\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|\b(?:[0-9a-f:]+::[0-9a-f:]*|[0-9a-f:]+:[0-9a-f:]+)\b`)

type resultItem struct {
	IP      string      `json:"ip"`
	Valid   bool        `json:"valid"`
	Found   bool        `json:"found"`
	Region  ipdb.Region `json:"region,omitempty"`
	Display string      `json:"display,omitempty"`
}

func main() {
	var (
		dbPath  string
		jsonOpt bool
		verOpt  bool
	)

	flag.StringVar(&dbPath, "db", "", "path to IP database file (.ipdb or .csv)")
	flag.BoolVar(&jsonOpt, "json", false, "output lookup result in JSON format (args mode)")
	flag.BoolVar(&verOpt, "version", false, "show version information")
	flag.Usage = usage
	flag.Parse()

	if verOpt {
		fmt.Printf("ipdbcli version %s\n", version)
		os.Exit(0)
	}

	args := flag.Args()
	stdinIsTerminal := isTerminal(os.Stdin)

	// If no args provided and stdin is interactive terminal, display help and exit.
	if len(args) == 0 && stdinIsTerminal {
		flag.Usage()
		os.Exit(0)
	}

	db, err := loadDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if len(args) > 0 {
		if err := processArgs(db, args, jsonOpt, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	} else {
		processStdin(db, os.Stdin, os.Stdout)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `ipdbcli - IP Ownership Lookup CLI

Usage:
  1. Stream mode (stdin):
     cat ip.txt | ipdbcli [-db path]

  2. Direct query mode (args):
     ipdbcli [-db path] [-json] <ip1> [ip2 ...]

Options:
`)
	flag.PrintDefaults()
}

func loadDB(customPath string) (*ipdb.DB, error) {
	if customPath != "" {
		return loadDBFromFile(customPath)
	}

	if envPath := os.Getenv("IPDB_FILE"); envPath != "" {
		return loadDBFromFile(envPath)
	}

	if len(embeddedDBBytes) == 0 {
		return nil, errors.New("no database file specified and no embedded database present")
	}

	return ipdb.Load(bytes.NewReader(embeddedDBBytes))
}

func loadDBFromFile(filePath string) (*ipdb.DB, error) {
	if _, err := os.Stat(filePath); err != nil {
		return nil, fmt.Errorf("database file not found at %s: %w", filePath, err)
	}

	if strings.EqualFold(filepath.Ext(filePath), ".csv") {
		return ipdb.OpenCSV(filePath)
	}

	return ipdb.Open(filePath)
}

func formatRegion(r ipdb.Region) string {
	fields := [5]string{r.Country, r.Region, r.City, r.ISP, r.ASN}
	for i, f := range fields {
		if f == "" {
			fields[i] = "*"
		}
	}
	return strings.Join(fields[:], "/")
}

func processArgs(db *ipdb.DB, args []string, jsonFormat bool, w io.Writer) error {
	var items []resultItem

	for _, rawIP := range args {
		addr, err := netip.ParseAddr(rawIP)
		if err != nil {
			items = append(items, resultItem{
				IP:    rawIP,
				Valid: false,
				Found: false,
			})
			continue
		}

		region, found := db.FindAddr(addr)
		item := resultItem{
			IP:    rawIP,
			Valid: true,
			Found: found,
		}
		if found {
			item.Region = region
			item.Display = formatRegion(region)
		} else {
			item.Display = "未知"
		}
		items = append(items, item)
	}

	if jsonFormat {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(items)
	}

	for _, item := range items {
		if !item.Valid {
			fmt.Fprintf(w, "%s: 非法IP\n", item.IP)
		} else if !item.Found {
			fmt.Fprintf(w, "%s: 未知\n", item.IP)
		} else {
			fmt.Fprintf(w, "%s: %s\n", item.IP, item.Display)
		}
	}

	return nil
}

func processStdin(db *ipdb.DB, r io.Reader, w io.Writer) {
	scanner := bufio.NewScanner(r)

	for scanner.Scan() {
		line := scanner.Text()
		modifiedLine := replaceIPsInLine(db, line)
		fmt.Fprintln(w, modifiedLine)
	}
}

func replaceIPsInLine(db *ipdb.DB, line string) string {
	matches := ipCandidateRegex.FindAllStringIndex(line, -1)
	if len(matches) == 0 {
		return line
	}

	var sb strings.Builder
	lastIdx := 0

	for _, m := range matches {
		start, end := m[0], m[1]

		if !isIPBoundary(line, start, end) {
			sb.WriteString(line[lastIdx:end])
			lastIdx = end
			continue
		}

		candidate := line[start:end]

		addr, err := netip.ParseAddr(candidate)
		if err != nil {
			// Not a valid IP, write as is
			sb.WriteString(line[lastIdx:end])
			lastIdx = end
			continue
		}

		// Valid IP found
		sb.WriteString(line[lastIdx:end])
		region, found := db.FindAddr(addr)
		if found {
			sb.WriteString("(" + formatRegion(region) + ")")
		} else {
			sb.WriteString("(未知)")
		}

		lastIdx = end
	}

	sb.WriteString(line[lastIdx:])
	return sb.String()
}

func isIPBoundary(line string, start, end int) bool {
	if start > 0 {
		prev := line[start-1]
		if isAlphaNum(prev) {
			return false
		}
		if prev == '.' && start >= 2 && isDigit(line[start-2]) {
			return false
		}
	}

	if end < len(line) {
		next := line[end]
		if isAlphaNum(next) {
			return false
		}
		if next == '.' && end+1 < len(line) && isDigit(line[end+1]) {
			return false
		}
	}

	return true
}

func isAlphaNum(b byte) bool {
	return isDigit(b) || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isTerminal(f *os.File) bool {
	stat, err := f.Stat()
	if err != nil {
		return false
	}
	return (stat.Mode() & os.ModeCharDevice) != 0
}
