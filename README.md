# IPDB

[![Go Reference](https://pkg.go.dev/badge/github.com/lixiangzhong/ipdb.svg)](https://pkg.go.dev/github.com/lixiangzhong/ipdb)
[![Go Report Card](https://goreportcard.com/badge/github.com/lixiangzhong/ipdb)](https://goreportcard.com/report/github.com/lixiangzhong/ipdb)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

IPDB 是一个用 Go 实现的高性能、轻量级、只读 IP 归属查询库。它能够高效地将 IPv4 和 IPv6 地址映射到包含国家、省份、城市、运营商和 ASN 等五个固定维度的归属信息：

```go
type Region struct {
	Country string // 国家
	Region  string // 省份/地区
	City    string // 城市
	ISP     string // 运营商
	ASN     string // 自治系统号 (Autonomous System Number)
}
```

本项目支持两种数据源模式：
1. **CSV 直接加载模式**：适合快速原型开发、测试和调试。
2. **专用二进制库模式**：使用专用紧凑格式，支持 Gzip 压缩与列级字典压缩，在保证超小磁盘空间的同时，全量载入内存以提供并发安全的超高性能查询。

---

## 特性

- **轻量且无第三方依赖**：仅使用 Go 标准库。
- **极致的性能与低内存分配**：查询路径上经过专门优化，尽量避免不必要的内存分配。
- **并发安全**：数据加载完毕后，`DB` 对象为只读状态，支持高并发安全查询。
- **灵活的数据存储**：支持直接加载 CSV，或者通过 `CompileCSV` 工具编译为紧凑的只读二进制文件。
- **智能映射**：自动对 IPv4-mapped IPv6 地址进行 `Unmap()` 解包，无缝回落到 IPv4 进行查询。

---

## 安装

```bash
go get github.com/lixiangzhong/ipdb
```

---

## 快速开始

### 1. CSV 格式要求

CSV 文件必须包含表头，列顺序不固定，多余的列会自动忽略。

**必需的列头**（大小写不敏感）：
```csv
start_ip,end_ip,country,region,city,isp,asn
```

**示例数据 (`ip.csv`)**：
```csv
start_ip,end_ip,country,region,city,isp,asn
0.0.0.0,0.0.0.255,ZZ,Zero,Zero City,Zero ISP,AS0
0.0.1.0,255.255.255.255,AU,Queensland,Brisbane,Cloudflare,AS13335
::,0:0:0:0:ffff:ffff:ffff:ffff,ZZ,IPv6 Zero,Zero City,Zero ISP,AS0
0:0:0:1::,ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff,ZZ,IPv6 Rest,Rest City,Rest ISP,AS1
```

*CSV 加载规则*：
- `start_ip` 与 `end_ip` 表示闭区间。
- 同一行的 `start_ip` 与 `end_ip` 必须属于同一协议族（不能混用 IPv4 和 IPv6）。
- 同一协议族的 IP 区间在 CSV 中不得重叠。
- 地区字段允许留空。
- `ASN` 字段会作为字符串原样保存。

### 2. 直接加载 CSV 进行查询

```go
package main

import (
	"fmt"
	"log"
	"net/netip"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	// 从 CSV 文件加载数据库
	db, err := ipdb.OpenCSV("ip.csv")
	if err != nil {
		log.Fatal(err)
	}

	// 使用 IP 字符串进行查询
	region, ok := db.Find("1.0.0.8")
	if !ok {
		fmt.Println("未找到该 IP 归属地")
		return
	}
	fmt.Printf("查询结果: %+v\n", region)

	// 如果您已经解析过 netip.Addr，可以使用 FindAddr 避免重复解析
	addr := netip.MustParseAddr("1.0.0.8")
	if region, ok = db.FindAddr(addr); ok {
		fmt.Printf("直接使用 Addr 查询结果: %+v\n", region)
	}
}
```

### 3. 编译并使用专用二进制文件 (IPDB v1)

专用库文件（扩展名通常为 `.ipdb`）设计为极简发布格式。它在编译时进行了列级字典压缩与合并，最终生成 gzip 压缩的只读文件。

#### 编译 CSV 至二进制文件

你可以编写一个简单的编译工具（例如 `cmd/compile-ipdb/main.go`）：

```go
package main

import (
	"log"
	"os"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatalf("用法: %s <输入.csv> <输出.ipdb>", os.Args[0])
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

	// 编译时可以附带自定义 metadata 字符串，例如版本号或生成日期
	metadata := "Version: 20260623 | Built by Antigravity"
	if err := ipdb.CompileCSV(output, input, metadata); err != nil {
		log.Fatal(err)
	}
	log.Println("IPDB 二进制库文件编译成功！")
}
```

运行编译命令：
```bash
go run ./cmd/compile-ipdb input.csv output.ipdb
```

#### 专用库文件 (IPDB) 的核心约束
与 CSV 相比，二进制编译拥有更严格的一致性检查：
- **IPv4 完整覆盖**：如果包含 IPv4 数据，IP 段必须**无缝且完整连续地覆盖**整个 `0.0.0.0 ~ 255.255.255.255` 空间。
- **IPv6 完整覆盖**：如果包含 IPv6 数据，IP 段必须**无缝且完整连续地覆盖**全部 High 64 位空间。
- **IPv6 粒度**：只保留 High 64 位（等价于 `/64` 粒度）。
- **IPv6 `/64` 对齐**：所有 IPv6 段的 `start` 必须以低 64 位全 0 开始，`end` 必须以低 64 位全 1 结束。
- **去重合并**：相邻且 Region 五个字段完全相同的区间，在编译时会被自动合并。
- **禁止补洞/重叠**：存在空洞、重叠、或未对齐的段将直接报错，拒绝编译。

#### 加载二进制文件并查询

```go
package main

import (
	"fmt"
	"log"

	"github.com/lixiangzhong/ipdb"
)

func main() {
	// 加载专用二进制库文件
	db, err := ipdb.Open("output.ipdb")
	if err != nil {
		log.Fatal(err)
	}

	// 读取元数据信息
	fmt.Println("Metadata:", db.Metadata())

	// 查询 IP
	region, ok := db.Find("8.8.8.8")
	if ok {
		fmt.Printf("归属地信息: %+v\n", region)
	}
}
```

如果仅需读取 Metadata，而无需全量加载库文件，可以使用 `ReadMetadata`：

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
fmt.Println("仅读取 Metadata:", metadata)
```

---

## 自动化测试

项目包含完整的单元测试，用来验证 CSV 解析、编译、校验和查询结果的一致性。

你可以通过以下命令运行测试：

```bash
# 运行单元测试
go test . ./internal/ipv4 ./internal/ipv6

# 静态代码检查
go vet ./...
```

测试会全面覆盖以下场景：
- CSV 直接加载查询与二进制库编译加载查询的结果一致性对比
- IPv4 与 IPv6 的首尾边界条件
- 空 Region 数据处理
- 异常边界（例如重叠区间、非完整覆盖、IPv6 未 `/64` 对齐等）的错误抛出

---

## 许可证

本项目基于 [MIT 许可证](LICENSE) 开源。
