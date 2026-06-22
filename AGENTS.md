# AGENTS.md

## 项目概览

本项目是 Go 实现的只读 IP 归属查询库，模块名为 `github.com/lixiangzhong/ipdb`。核心目标是把 IPv4/IPv6 地址映射到固定五字段归属信息：

```go
type Region struct {
	Country string
	Region  string
	City    string
	ISP     string
	ASN     string
}
```

完整行为和专用文件格式以 `docs/spec.md` 为准。修改接口、文件格式、CSV 语义或 IPv6 粒度前，必须先同步更新 spec。

## 目录职责

- 根包 `ipdb`：只暴露用户 API，包括 CSV 加载、专用文件加载、查询和 metadata。
- `internal/ipv4`：IPv4 分桶索引实现，不对外暴露。
- `internal/ipv6`：IPv6 128 位分桶索引实现，不对外暴露。
- `testdata`：CSV fixture，必须可被测试稳定复现。
- `docs/spec.md`：产品语义、公开 API、CSV 格式、专用库文件 v1 格式的权威说明。

## 公开 API 约束

保留以下主路径：

```go
func LoadCSV(r io.Reader) (*DB, error)
func OpenCSV(path string) (*DB, error)

func CompileCSV(w io.Writer, r io.Reader, metadata string) error
func Load(r io.Reader) (*DB, error)
func Open(path string) (*DB, error)
func ReadMetadata(r io.Reader) (string, error)

func (db *DB) Metadata() string
func (db *DB) Find(ip string) (Region, bool)
func (db *DB) FindAddr(addr netip.Addr) (Region, bool)
```

查询 API 规则：

- 非法 IP 返回 `Region{}, false`。
- 未命中返回 `Region{}, false`。
- IPv4-mapped IPv6 先 `Unmap()`，按 IPv4 查询。
- `DB` 加载后只读，查询并发安全，不支持动态增删区间。

## CSV 规则

CSV 第一版只支持 `start_ip,end_ip` 闭区间，不支持 CIDR。

必需列：

```csv
start_ip,end_ip,country,region,city,isp,asn
```

要求：

- 表头大小写不敏感，顺序不固定，多余列忽略。
- `start_ip` 和 `end_ip` 归一化后必须属于同一协议族。
- 同协议族区间不允许重叠。
- 错误信息应包含行号和关键字段名。
- 地区字段允许为空字符串。
- `ASN` 按字符串原样保存。

## 专用库文件 v1 约束

专用库文件优先优化磁盘大小，不做 mmap 或随机访问。读取时全量加载、gzip 解压、CRC32C 校验，再构建内存索引。

固定规则：

- magic 为 `IPDB`。
- version 为 `1`。
- payload 固定 gzip。
- payload 内整数统一 unsigned varint。
- 字符串 UTF-8，五字段做列级字典压缩。
- `regionID=0` 固定表示五字段全为空的 `Region{}`。
- IPv4 文件段只存 `start_delta + region_id`，要求完整覆盖 `0.0.0.0 ~ 255.255.255.255`。
- IPv6 文件段只存 high 64 位，等价 `/64` 粒度，要求完整覆盖全部 high 64 空间。
- 编译时必须合并相邻同 Region 段。
- 连续覆盖失败、重叠、IPv6 非 `/64` 对齐都直接报错，不自动补洞。

## 实现原则

- 优先保持根包 API 简洁，底层索引和编码细节放在内部实现。
- 不引入第三方依赖，除非 spec 明确变更。
- 查询路径避免不必要分配；构建和加载阶段可以分配、排序、压缩。
- 文件格式变更必须通过 version 或 spec 明确说明，不能隐式破坏兼容。
- 不要把专用文件格式和内存索引强绑定；专用文件是紧凑发布格式，内存索引是查询结构。
- IPv6 专用文件只保留 high 64 位这一点是格式语义，不要悄悄改成 128 位。

## 测试要求

修改行为后至少运行：

```bash
go test . ./internal/ipv4 ./internal/ipv6
go vet ./...
```

涉及专用格式时，需要覆盖：

- `CompileCSV -> Load -> Find`。
- 与 `OpenCSV -> Find` 的结果对比。
- IPv4 首尾边界。
- IPv6 high 64 边界。
- IPv4-only 和 IPv6-only 文件。
- 空 Region。
- 错误路径：重叠、非完整覆盖、IPv6 非 `/64` 对齐、非法 IP。

新增 fixture 优先放入 `testdata`，不要把大段 CSV 内联进测试，除非只用于非常小的错误分支。

## 代码风格

- 使用 Go 1.26，优先标准库。
- 函数职责和文件职责保持一致，避免超长函数。
- 全局常量和变量必须有注释说明。
- 复杂逻辑分支需要简短注释解释意图。
- 重复字符串优先抽常量。
- 错误信息要可定位，尤其是 loader 和 compiler。
- 提交信息使用 Conventional Commits。
