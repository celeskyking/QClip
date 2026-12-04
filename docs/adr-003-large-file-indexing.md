# ADR-003：大文件的向量化策略

- **状态**：**暂缓**（2026-12）。当前用 BM25 + 1MB 截断；分块方案在大文件检索成为真实痛点时再启动。见 [ADR-004](adr-004-bm25-search.md)。
- **相关**：[ADR-002 向量索引](adr-002-vector-index.md)、[spec-v1.md](spec-v1.md) §8
- **背景**：现在的索引管道只处理"内联文本 / ≤1MB 的 blob"，超过就跳过。
  一个 50MB 的 PDF、一个扫描件、一段会议录音，目前是**完全搜不到**的。

## 先算清楚量级

以一份 50MB / 500 页的 PDF 为例：

| 指标 | 估算 |
|---|---|
| 抽取文本 | 约 25 万词 ≈ 35 万 token |
| 分块（800 token / 15% overlap） | 约 440 块 |
| embedding 成本（百炼 text-embedding-v4，$0.07/1M） | **约 $0.03** |
| 向量存储（1024 维 × 4B） | 约 1.8 MB |
| 解析耗时（`pdftotext`） | 1–3 秒 |

**结论：成本与存储都不是瓶颈，真正的约束是"什么时候解析、怎么保证健壮、以及扫不出来怎么办"。**
所以策略的核心不是省钱，而是**闸门**：只在值得的时候（promote）做全量解析，并给路径长度设上限。

## 策略：按大小与类型分级

| 输入 | 策略 | 索引粒度 |
|---|---|---|
| 内联文本 ≤ 256KB | 直接整条 embedding（现状） | item |
| 文本类文件 ≤ 20MB（md/txt/json/code/csv） | 直接切块 | chunk |
| 文档类 ≤ 20MB（PDF/DOCX/PPTX） | 抽文本 → 切块，最多 500 块 | chunk |
| 文档类 20–200MB | 只抽目录 + 前 50 页 + 元数据 | 部分 chunk |
| 任意 > 200MB | **不解析正文**，只索引元数据（文件名/类型/来源/大小） | item 元数据 |
| 图片 / 扫描件 | 默认只索引元数据；用户可手动触发 OCR 或多模态 embedding | item |
| 音视频 | 默认只索引元数据；可选 ASR 转写后再切块 | chunk |
| 压缩包 | 不自动解包（zip 炸弹）；只索引文件名列表 | item 元数据 |

**为什么只在 promote 时全量解析**：transient 内容 7 天就删了，为它跑一遍 PDF 解析是纯浪费。
捕获时只做"轻索引"（标题 + ≤1MB 正文），promote 时才排队做全量。

## 关键设计

### 1. 分块而不是整条向量

- 按结构切：Markdown 按标题、代码按函数、PDF 按页内段落；
- 每块 512–800 token，15% 重叠，保留 `page` 与 `offset` 以便**回链原文**；
- 检索是 **chunk 级召回 → item 级聚合**（item 分数 = 命中的最大 chunk 分数，返回命中的片段）。

### 2. 解析必须可插拔

```go
type Extractor interface {
    Supports(mime, name string) bool
    // 返回按页/按段落的文本切片；offset 用于回链。
    Extract(ctx context.Context, data []byte) ([]Section, error)
}
```

第一版实现：`text`（直接透传）、`pdf`（`pdftotext -layout`，Dockerfile 里装 poppler-utils）、`docx`（zip + XML）。
OCR / ASR 走**外部服务**（百炼多模态、火山 ASR），不放进主进程：失败或超时不能拖垮服务。

### 3. 必须走持久化任务队列

大文件解析是秒级到分钟级、且可能失败的活，**不能放在 HTTP 请求里，也不能只放裸 goroutine**（进程重启就丢）。

```
index_jobs(id, tenant_id, item_id, kind, status, attempts, next_attempt_at, error)
   └─ worker: select ... for update skip locked limit 1 → 解析 → 切块 → embed → 写 chunk
```

- 状态机：`pending → running → done | failed(retry)`
- 超时（单文件 120s）+ 最大重试 3 次 + 指数退避
- 幂等：以 `(item_id, model, seq)` 去重

### 4. 加密与随机读的矛盾

现在的 blob 是 **AES-GCM 整块加密**，无法按页随机读。命中第 200 页时，要么：

- **A（先做）**：解密全文 → 按 offset 切片（≤50MB 可在内存里做，延迟可接受）；
- **B（长期）**：改为**分块加密**（每块独立 nonce/CEK 派生），支持随机读，也能流式解密。

A 够用，B 是规模化后的必要优化；先记录在案，不提前做。

### 5. 安全闸门（防解析攻击）

解析不可信文件是经典的攻击面：PDF 炸弹、超大压缩比、畸形字体。

- 解析在**独立子进程**里跑，带 `timeout` 与 `rlimit`（内存/CPU）；
- 页数上限（如 2000 页）、解压后大小上限；
- 压缩包不解包；
- 失败只影响该条目的索引状态，不影响服务。

### 6. 成本闸门

- 单租户每月 embedding token 配额（默认 2000 万，约 $1.4）；
- 单文件 chunk 上限（500），超出只索引前 N + 生成摘要；
- 换模型后用 `embed_model` 列筛出旧条目重算，而不是全量重建。

### 7. 用户体验

- 列表/详情里显示索引状态：`排队中` / `解析中` / `已索引 312 段` / `失败（原因）+ 重试`
- 搜索命中大文件时返回**页码/段落**，点开可跳到原文件对应位置
- 大文件（>200MB）明确标注"未索引"，而不是让用户以为搜不到是 bug

## 落地顺序

1. `item_chunks` 表 + 切块 + chunk 检索聚合（先只支持纯文本，验证召回）
2. `index_jobs` 队列 + worker + 状态展示
3. `Extractor` 接口 + PDF（pdftotext）/ DOCX
4. 20MB 以上与超限文件的降级策略
5. OCR / ASR 作为可选外部服务（M3 之后）

## 现状差距（诚实记录）

- 当前 `plaintextForIndex` 对 **>1MB 的文件直接返回 nil**，即大文件根本没索引；
- 没有 chunk 表，检索只到 item 级；
- 没有任务队列，索引是裸 goroutine，进程重启会丢；
- 没有解析子进程与限流，一旦接了 PDF 解析必须先补第 5 节。
