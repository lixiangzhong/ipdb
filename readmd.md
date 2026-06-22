# IPDB 使用说明

IPDB 是一个只读 IP 归属查询库，用于把 IPv4/IPv6 查询为固定五字段归属信息：

```go
type Region struct {
	Country string
	Region  string
	City    string
	ISP     string
	ASN     string
}
```

库支持两类输入：

- CSV：适合导入、测试、调试。
- 专用库文件：适合线上发布和加载，优先优化文件体积。

## 安装

```bash
go get github.com/lixiangzhong/ipdb
```

## CSV 格式

CSV 必须包含表头，字段名大小写不敏感，顺序不固定，多余列会被忽略。

必需列：

```csv
start_ip,end_ip,country,region,city,isp,asn
```

示例：

```csv
start_ip,end_ip,country,region,city,isp,asn
0.0.0.0,0.0.0.255,ZZ,Zero,Zero City,Zero ISP,AS0
0.0.1.0,255.255.255.255,AU,Queensland,Brisbane,Cloudflare,AS13335
::,0:0:0:0:ffff:ffff:ffff:ffff,ZZ,IPv6 Zero,Zero City,Zero ISP,AS0
0:0:0:1::,ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff,ZZ,IPv6 Rest,Rest City,Rest ISP,AS1
```

CSV 加载规则：

- `start_ip` 和 `end_ip` 是闭区间。
- IPv4 和 IPv6 可以混在一个 CSV 里。
- 同一行内 `start_ip` 和 `end_ip` 必须属于同一协议族。
- 同协议族区间不允许重叠。
- 地区字段允许为空。
- `ASN` 按字符串原样保存。

## 直接加载 CSV 查询

```go
package main

import (
	"fmt"
	"log"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	db, err := ipdb.OpenCSV("ip.csv")
	if err != nil {
		log.Fatal(err)
	}

	region, ok := db.Find("1.0.0.8")
	if !ok {
		fmt.Println("not found")
		return
	}

	fmt.Printf("%+v\n", region)
}
```

如果调用方已经解析过 IP，可以使用 `FindAddr` 避免重复解析：

```go
addr := netip.MustParseAddr("1.0.0.8")
region, ok := db.FindAddr(addr)
```

`Find` 和 `FindAddr` 规则：

- 非法 IP 返回 `Region{}, false`。
- 未命中返回 `Region{}, false`。
- IPv4-mapped IPv6 会按 IPv4 查询，例如 `::ffff:192.168.1.1`。
- `DB` 加载完成后只读，可并发查询。

## 生成专用库文件

专用库文件通过 `CompileCSV` 从 CSV 生成。项目目前提供库 API，不内置 CLI；可以写一个很小的生成工具。

示例：`cmd/compile-ipdb/main.go`

```go
package main

import (
	"log"
	"os"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatalf("usage: %s input.csv output.ipdb", os.Args[0])
	}

	input, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer input.Close()

	output, err := os.Create(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	defer output.Close()

	metadata := "example metadata"
	if err := ipdb.CompileCSV(output, input, metadata); err != nil {
		log.Fatal(err)
	}
}
```

运行：

```bash
go run ./cmd/compile-ipdb input.csv output.ipdb
```

## 专用库文件要求

专用库文件优先优化磁盘大小，读取时会全量加载、gzip 解压、校验，再构建内存索引。

生成专用库文件时，比普通 CSV 加载有更强约束：

- 如果 CSV 包含 IPv4，则 IPv4 必须完整连续覆盖 `0.0.0.0 ~ 255.255.255.255`。
- 如果 CSV 包含 IPv6，则 IPv6 必须完整连续覆盖全部 high 64 空间。
- IPv6 只保留高 64 位，等价 `/64` 粒度。
- IPv6 每段必须 `/64` 对齐：`start` 的低 64 位为 0，`end` 的低 64 位全为 1。
- 相邻且五字段完全相同的段会在编译阶段合并。
- 空洞、重叠、IPv6 非 `/64` 对齐都会返回 error，不自动补洞。

## 加载专用库文件查询

```go
package main

import (
	"fmt"
	"log"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	db, err := ipdb.Open("output.ipdb")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("metadata:", db.Metadata())

	region, ok := db.Find("8.8.8.8")
	if !ok {
		fmt.Println("not found")
		return
	}

	fmt.Printf("%+v\n", region)
}
```

只读取 metadata：

```go
file, err := os.Open("output.ipdb")
if err != nil {
	log.Fatal(err)
}
defer file.Close()

metadata, err := ipdb.ReadMetadata(file)
if err != nil {
	log.Fatal(err)
}
fmt.Println(metadata)
```

## 测试

项目内置了 CSV fixture，可验证 CSV 直载和专用文件编译加载的一致性。

```bash
go test . ./internal/ipv4 ./internal/ipv6
go vet ./...
```

关键测试覆盖：

- `OpenCSV -> Find`
- `CompileCSV -> Load -> Find`
- CSV 查询结果和专用库文件查询结果对比
- IPv4/IPv6 首尾边界
- IPv4-only 和 IPv6-only 文件
- IPv6 high 64 边界
- 空 Region
- 重叠、非完整覆盖、IPv6 非 `/64` 对齐等错误路径
