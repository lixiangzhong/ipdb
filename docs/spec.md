# IPDB 规格说明

## 目标

IPDB 是一个只读 IP 归属查询库，用于把请求 IP 映射到归属信息。第一版支持从 CSV 加载 IPv4/IPv6 区间数据，构建完成后提供并发安全、无锁的查询能力。

## 查询结果

对外查询返回固定的五个字段：

```go
type Region struct {
	Country string
	Region  string
	City    string
	ISP     string
	ASN     string
}
```

字段规则：

- `Country`、`Region`、`City`、`ISP`、`ASN` 都允许为空字符串。
- `ASN` 按字符串原样保存，不强制解析成数字。
- 相同五字段记录在加载时去重成同一个内部 `regionID`。

## 公开 API

根包暴露用户 API，IPv4/IPv6 索引放在 `internal`，不作为公共接口。

```go
func LoadCSV(r io.Reader) (*DB, error)
func OpenCSV(path string) (*DB, error)

func (db *DB) Find(ip string) (Region, bool)
func (db *DB) FindAddr(addr netip.Addr) (Region, bool)
```

行为规则：

- `Find` 收到非法 IP 时返回 `Region{}, false`。
- 查询未命中时返回 `Region{}, false`。
- `FindAddr` 面向已经解析过 IP 的调用方，避免重复解析。
- `::ffff:192.168.1.1` 这类 IPv4-mapped IPv6 会归一成 IPv4 查询。

## CSV 格式

第一版只支持 `start_ip,end_ip` 区间格式，不支持 CIDR。

CSV 必须有表头，字段名大小写不敏感，字段顺序不固定，多余列会被忽略。必须存在以下列：

```csv
start_ip,end_ip,country,region,city,isp,asn
```

示例：

```csv
start_ip,end_ip,country,region,city,isp,asn
1.0.0.0,1.0.0.255,AU,Queensland,Brisbane,Cloudflare,AS13335
2001:db8::,2001:db8::ffff,ZZ,Example Region,Example City,Example ISP,AS64500
```

加载规则：

- `start_ip` 和 `end_ip` 使用字符串 IP。
- IPv4 和 IPv6 可以混在同一个 CSV 文件里。
- 同一行内 `start_ip` 和 `end_ip` 归一化后必须属于同一协议族。
- `start_ip > end_ip` 是数据错误。
- 错误信息需要包含 CSV 行号和关键字段名。

## 区间规则

区间为闭区间：

```text
[start_ip, end_ip]
```

重叠规则：

- 同协议族内的区间不允许重叠，加载阶段直接返回错误。
- 相邻区间允许存在。
- 相邻且五个归属字段完全一致时，索引构建阶段可以合并。
- IPv4 与 IPv6 区间互不影响。

不采用覆盖规则，也不采用最长/最小范围优先。重叠数据会导致归属不唯一，因此第一版直接拒绝。

## 并发模型

`DB` 加载完成后不可变：

- `Find` 和 `FindAddr` 可并发调用。
- 查询路径不加锁。
- 不支持动态新增、删除、更新区间。
- 数据更新由调用方重新加载一个新的 `*DB`，再在业务层替换引用。

## 内部索引

内部沿用分桶前缀索引：

- IPv4 用 `uint32` 表示地址。
- IPv6 用两个 `uint64` 表示地址。
- 索引只保存 `uint32 regionID`。
- `regionID` 再映射到去重后的 `[]Region`。

查询流程：

```text
IP
  -> 归一化和数值化
  -> 根据高位前缀定位 bucket
  -> 小 bucket 线性扫描
  -> 大 bucket 二分查找
  -> regionID
  -> Region
```

设计约束：

- 构建阶段可以分配内存、排序和合并。
- 查询阶段不分配归属数据结构。
- 底层索引位于 `internal/ipv4` 和 `internal/ipv6`。

## 后续扩展

后续支持专有 IP 库文件时，应新增 loader，而不是改变 `DB` 查询 API：

```go
func LoadXXX(r io.Reader) (*DB, error)
func OpenXXX(path string) (*DB, error)
```

如果未来需要 CIDR 导入，优先新增独立 loader 或兼容新的 CSV schema，避免影响当前 `start_ip,end_ip` 的确定性语义。

## 专用库文件 v1

专用库文件是默认发布格式，目标优先级是磁盘文件体积最小。第一版不做 mmap 或随机访问，打开文件时全量读取、解压、校验，再构建当前内存索引。

公开 API：

```go
func CompileCSV(w io.Writer, r io.Reader, metadata string) error

func Load(r io.Reader) (*DB, error)
func Open(path string) (*DB, error)
func ReadMetadata(r io.Reader) (string, error)

func (db *DB) Metadata() string
```

保留 CSV API：

```go
func LoadCSV(r io.Reader) (*DB, error)
func OpenCSV(path string) (*DB, error)
```

### 文件头

文件头不压缩，payload 固定使用 gzip 压缩。

```text
magic[4]             = "IPDB"
version byte         = 1
flags uvarint
uncompressed_size uvarint
payload_crc32c       = uint32 little endian，校验解压后的 payload
gzip_payload         = bytes until EOF
```

flags：

```text
bit 0: has_ipv4
bit 1: has_ipv6
```

读取规则：

- magic 不匹配时报错。
- version 不是 1 时报错。
- flags 出现未知 bit 时报错。
- payload 解压后长度必须等于 `uncompressed_size`。
- payload CRC32C 必须匹配。

### Payload 编码

payload 内所有整数使用 unsigned varint。字符串统一使用 UTF-8，编码为：

```text
uvarint byte_length
raw bytes
```

payload 顺序：

```text
metadata string

country dictionary
region dictionary
city dictionary
isp dictionary
asn dictionary

region records

ipv4 segments if has_ipv4
ipv6 segments if has_ipv6
```

五个字段分别做列级字典压缩。每个字段字典的 ID 0 固定为空字符串，文件里不写这个空字符串，只写 ID 1 之后的字符串：

```text
uvarint count_without_empty
repeated string
```

`regionID=0` 固定表示五字段全为空的 `Region{}`，文件里不写这条空记录。普通 region 从 ID 1 开始：

```text
uvarint region_record_count_without_empty
repeated:
  country_id uvarint
  region_id  uvarint
  city_id    uvarint
  isp_id     uvarint
  asn_id     uvarint
```

### IPv4 段

IPv4 在专用库文件中必须完整连续覆盖 `0.0.0.0 ~ 255.255.255.255`。编译器从 CSV 自动推断是否包含 IPv4；如果包含，则必须满足完整覆盖。

相邻同 `regionID` 段必须在编译阶段合并。文件只保存归属发生变化的起点：

```text
uvarint segment_count
repeated:
  start_delta uvarint
  region_id   uvarint
```

其中第一段 `start` 必须为 `0`。每段结束位置由下一段 `start - 1` 推导，最后一段结束于 `255.255.255.255`。

### IPv6 段

IPv6 在专用库文件中只保留高 64 位，等价于 `/64` 粒度。编译器从 CSV 自动推断是否包含 IPv6；如果包含，则必须完整连续覆盖全部 high 64 空间。

编译校验：

- `start.Lo == 0`
- `end.Lo == ^uint64(0)`
- 第一段 `start.Hi == 0`
- 每段 `start.Hi == previousEnd.Hi + 1`
- 最后一段 `end.Hi == ^uint64(0)`

文件只保存 high 64 起点和 `regionID`：

```text
uvarint segment_count
repeated:
  start_hi_delta uvarint
  region_id      uvarint
```

加载专用文件后，IPv6 段会扩展为当前 128 位内存索引：

```text
start = {Hi: segmentHi, Lo: 0}
end   = {Hi: nextSegmentHi - 1, Lo: ^uint64(0)}
```

最后一段结束于 `{Hi: ^uint64(0), Lo: ^uint64(0)}`。

### 编译规则

`CompileCSV` 从 CSV 直接编译专用库文件，不从 `*DB` 反向写出。原因是 `DB` 已经是查询索引结构，不保留最小连续段所需的原始边界。

编译流程：

```text
CSV
  -> 解析和行号错误
  -> 自动推断 has_ipv4/has_ipv6
  -> 校验至少包含一个协议族
  -> 校验每个存在协议族完整连续覆盖
  -> 校验 IPv6 /64 对齐
  -> 五字段列级字典化
  -> 相邻同 Region 段合并
  -> payload varint 编码
  -> CRC32C
  -> gzip
  -> 写文件头和 gzip payload
```

连续覆盖失败、重叠、空洞、IPv6 非 `/64` 对齐都直接返回错误，不自动补洞。
