# ADR-002：向量索引放在哪（自建 / pgvector / 云向量桶）

- **状态**：**暂缓**（2026-12）。检索已改用 BM25，见 [ADR-004](adr-004-bm25-search.md)。本文件保留作为将来重启向量方案的依据。
- **相关**：[ADR-001 存储选型](adr-001-storage.md)、[spec-v1.md](spec-v1.md) §8
- **背景**：检索需要向量，但"向量算在哪、存在哪、谁去查"有三个独立问题，容易混在一起谈。

## 先厘清一件事

**"带向量的桶"不等于"省掉 embedding"。**

- 桶负责**存向量 + 近似最近邻查询**（ANN）；
- 向量本身仍要由 embedding 模型算出来——除非该产品另外提供"自动向量化"链路。

不同产品的差别正在这里：

| 产品 | 存/查向量 | 自动 embedding | 官方定位 |
|---|---|---|---|
| [AWS S3 Vectors](https://www.infoq.cn/article/xb5VDXD96B8sdi8dcqp0)（2026-01 GA） | ✅ 单索引 20 亿、高频查询 ~100ms、成本降约 90% | ❌ 需配 Bedrock Knowledge Bases 才自动 | 低频、大容量、价格敏感 |
| [火山 TOS Vector Bucket](https://xie.infoq.cn/article/927ddab1d47158ef3eda63edc) | ✅ 存算分离，索引自动沉降到对象存储 | 配 VikingDB + TOS-CDC/Flink 可做"上传即索引" | 大规模、长周期、**低频查询** |
| [Cloudflare Vectorize + R2](https://developers.cloudflare.com/vectorize/platform/pricing/) | ✅ 免费额度：500 万存储维度 / 3000 万查询维度 | ❌ 需用 Workers AI 自己调模型 | 边缘、低门槛 |
| Cloudflare AI Search（原 AutoRAG） | ✅ 自带存储与索引 | ✅ 上传文件即建索引 | 即插即用的搜索原语 |

## 我们的检索有什么特点

| 事实 | 对索引选型的影响 |
|---|---|
| 规模：沉降语料 ≤ 1–2 万条/年，热层 7 天内常驻几百条 | 远低于任何 ANN 索引的"有意义规模" |
| 查询延迟：面板唤起后要立刻出结果 | 本地暴力余弦 256 维 × 数千条 < 10ms；云向量桶 100ms 起步 |
| 过滤条件：tenant / 未删除 / 未过期 / sensitivity≠no_agent / grant 可见性 | 过滤必须在**检索时**生效，否则会泄露"存在但无权看"的结果 |
| 生命周期：TTL 自动删除、软删可撤销、共享授权秒级失效 | **派生索引必须与主库强一致**，否则孤儿向量 = 已删内容仍可被召回 = 隐私事故 |
| 加密：内容落盘加密，向量来自明文 | 向量是内容的语义指纹；放云上等于把派生数据交出去 |
| 部署：单台 VPS + compose | 多一个云服务 = 多一套 IAM、网络、对账脚本 |

## 三个选项

### A. 自建：Postgres 存 bytea + Go 内暴力余弦（当前计划）

- 优点：零外部依赖、与 TTL/授权/加密同库同事务、延迟最低、删除即消失。
- 缺点：规模上限约 10 万条（256 维）；没有 ANN，全量扫描。
- 适用：现在到 10 万条之前。

### B. pgvector 扩展

- 优点：仍在 Postgres 里，事务与过滤天然一致；有 HNSW/IVFFlat。
- 缺点：Postgres 需装扩展；1 万条以下收益不明显。
- 触发条件：热层 + 沉降层合计 > 5 万条，或需要按相似度做范围查询。

### C. 云向量桶（S3 Vectors / TOS Vector Bucket / Vectorize）

- 优点：不用自己维护索引；容量与成本随规模摊薄；若 VPS 与桶同区内网，延迟与流量成本都可控。
- **缺点（也是当前不选的原因）**：
  1. **删除对账**：TTL 清理、软删撤销、租户迁移都要同步删向量；漏删就是"删掉的内容还能被搜到"。
  2. **权限过滤的语义**：桶只做元数据过滤，`grant` 撤销必须秒级生效——这要求"先回表校验再返回"，会引入召回数量下降与分页复杂化。
  3. **延迟方向相反**：这类产品的卖点是"低频查询大容量便宜"，我们是"小容量、高频、低延迟"。
  4. **加密边界**：向量是明文派生数据，放云上就打破了"存储方看不到内容"的承诺（尽管只是低维投影）。
  5. **多一个服务**：IAM、网络出口、监控、故障域。

## 决策（提议）

1. **主存仍是 Postgres**（ADR-001 不变）；向量索引先在**同一个库**里做（A），并预留 `Index` 接口。
2. **只有当以下任一条件成立时才迁到 C**：
   - 沉降语料 > 10 万条，且需要 ANN；
   - 希望**外部 agent 直接查云桶**（比如让别的团队的 agent 只读访问你的沉降语料）；
   - VPS 与桶同区、内网可达，且你愿意承担"索引对账"这一层新运维。
3. 无论选哪个，**embedding 由服务端统一生成**，桶只接收向量，不承担模型职责。

## 接口预留

```go
// 无论本地还是云，检索层只依赖这个接口。
type Index interface {
    Upsert(ctx context.Context, tenantID, itemID string, vec []float32) error
    Delete(ctx context.Context, tenantID, itemID string) error
    // Query 必须带上可见性过滤，由实现方保证"无权/已删/已过期"的结果不返回。
    Query(ctx context.Context, tenantID string, vec []float32, opts QueryOptions) ([]Hit, error)
}
```

本地实现 = Postgres `bytea` + 暴力余弦；云实现 = S3 Vectors / TOS Vector Bucket 适配器。
切换只改一行装配代码，`ttl/授权/加密` 语义始终在 Postgres。

## 何时重新评估

- 沉降语料突破 10 万条；
- 需要把检索能力开放给外部 agent（此时云桶的"可被直接查询"变成优点）；
- 云厂商给出同区域、免流量的向量桶，且提供**事务性删除**（或 CDC 对账方案）。

## 参考

- S3 Vectors GA 与容量/延迟数据：<https://www.infoq.cn/article/xb5VDXD96B8sdi8dcqp0>
- 火山 TOS Vector Bucket 定位（低频、长周期、存算分离）：<https://xie.infoq.cn/article/927ddab1d47158ef3eda63edc>
- TOS-CDC + VikingDB 自动向量化链路：<https://www.shaqiu.cn/tracking/WX-VOLCAGENT-sig-042>
- Cloudflare Vectorize 免费额度：<https://developers.cloudflare.com/vectorize/platform/pricing/>

---

## 决策（2026-12 定稿）

**模型与桶同厂**，减少跨云鉴权、内网流量与对账复杂度：

| 组合 | embedding | 对象存储 / 向量桶 |
|---|---|---|
| **阿里云（首选）** | 百炼 `text-embedding-v4`（OpenAI 兼容，维度 2048/1536/1024/768/512/256/128/64） | OSS + **OSS Vectors**（专用 vector bucket，Standard / Fusion 两种索引模式） |
| **火山引擎（备选）** | 方舟 `doubao-embedding-text-240715`（2560 维，`/api/v3/embeddings`） | TOS + **TOS Vector Bucket**（存算分离，索引自动沉降到对象存储） |

### 分工

```
热层（Postgres）                        冷层（同厂桶）
全部捕获 + TTL + 授权 + 摘要             只放 promoted 的原始文件 + 向量
向量存 bytea，Go 内暴力余弦              OSS Vectors / TOS Vector Bucket
毫秒级、含未沉降内容                      按目录/语义给 agent 深挖
        │                                        ▲
        └───────── promote 时单向同步 ──────────┘
```

- **embedding 由服务端统一生成**（百炼/方舟），桶只接收向量或由桶侧自动向量化，不承担模型职责。
- 桶不可用时只影响"深度检索"，不影响捕获、时间线、粘贴与本地检索。
- 删除/过期仍以 Postgres 为准；桶侧同步删除由 promote 时的 outbox 记录驱动，允许最终一致（冷层不承载"秒级不可见"的承诺，共享授权仍只查热层）。

### 配置

```bash
# 阿里云百炼
CTX_EMBED_PROVIDER=bailian
CTX_EMBED_KEY=sk-xxxx
CTX_EMBED_MODEL=text-embedding-v4
CTX_EMBED_DIM=1024

# 或火山方舟
CTX_EMBED_PROVIDER=ark
CTX_EMBED_KEY=xxxx
CTX_EMBED_MODEL=doubao-embedding-text-240715
CTX_EMBED_DIM=2560
```

不配置时退回本地词法向量（`hash-bigram-256`），检索仍可用，只是不语义。

### 尚未完成

- OSS / TOS 的 blob 适配器（需要 AK/SK；S3 兼容程度不同，TOS 需 TOS4 签名）
- 沉降语料写入 vector bucket 的同步任务
- 换模型后的**全量重算**：`embed_model` 列已记录每条用的是哪个模型，重算时按该列筛选

