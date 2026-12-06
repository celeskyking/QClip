-- ctxd schema v1（M0）
--
-- 设计约束：
--   1. 所有业务表都带 tenant_id，查询一律显式过滤；M1 在此基础上开 RLS。
--   2. 内容永不以明文入库：content_ct 是密文，大文件走 blobs。
--   3. id 用 UUIDv7 文本（不可枚举 + 天然按时间排序）。

create table if not exists tenants (
  id           text primary key,
  handle       text not null unique,
  dek_wrapped  bytea not null,
  created_at   timestamptz not null default now()
);

create table if not exists devices (
  id           text primary key,
  tenant_id    text not null references tenants(id) on delete cascade,
  name         text not null,
  platform     text not null,
  token_hash   text not null unique,
  scopes       text[] not null default array['read:self','write:self'],
  created_at   timestamptz not null default now(),
  last_seen_at timestamptz,
  revoked_at   timestamptz
);
-- 老库升级：已有设备保持原来的完整权限，新签发的 agent token 才会显式只读。
alter table devices add column if not exists scopes text[] not null default array['read:self','write:self'];
create index if not exists devices_tenant_idx on devices (tenant_id);

create table if not exists blobs (
  key        text primary key,
  tenant_id  text not null references tenants(id) on delete cascade,
  bytes      bigint not null,
  sha256     text not null,
  created_at timestamptz not null default now()
);
create index if not exists blobs_tenant_idx on blobs (tenant_id);

create table if not exists items (
  id           text primary key,
  tenant_id    text not null references tenants(id) on delete cascade,
  kind         text not null,
  title        text not null default '',
  mime         text not null default 'text/plain',
  bytes        bigint not null default 0,
  sha256       text not null,
  blob_key     text not null default '',
  content_ct   bytea,
  source_app   text not null default '',
  source_url   text not null default '',
  thread_id    text not null default '',
  state        text not null default 'transient',
  visibility   text not null default 'private',
  sensitivity  text not null default 'normal',
  cek_wrapped  bytea not null,
  expires_at   timestamptz,
  captured_at  timestamptz not null default now(),
  last_seen_at timestamptz not null default now(),
  seen_count   int not null default 1,
  deleted_at   timestamptz
);

-- recent() 的主查询路径：按租户倒序取前 N 条。
create index if not exists items_tenant_time_idx
  on items (tenant_id, captured_at desc)
  where deleted_at is null;

-- 去重与内容寻址。
create index if not exists items_tenant_sha_idx on items (tenant_id, sha256);

-- TTL 清理扫描。
create index if not exists items_expiry_idx
  on items (expires_at)
  where expires_at is not null and deleted_at is null;

create table if not exists audit_events (
  id         bigserial primary key,
  tenant_id  text not null,
  actor_type text not null,
  actor_id   text not null,
  action     text not null,
  target     text not null default '',
  ts         timestamptz not null default now()
);
create index if not exists audit_tenant_ts_idx on audit_events (tenant_id, ts desc);

-- M1 会补：ops（同步 op log）、threads、selections、grants、drafts、jobs。

-- ========== M2：线程、共享、快照 ==========

create table if not exists threads (
  id         text primary key,
  tenant_id  text not null references tenants(id) on delete cascade,
  title      text not null,
  summary    text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  deleted_at timestamptz
);
create index if not exists threads_tenant_idx on threads (tenant_id, updated_at desc);

create table if not exists thread_items (
  thread_id  text not null references threads(id) on delete cascade,
  item_id    text not null references items(id) on delete cascade,
  position   int  not null default 0,
  added_at   timestamptz not null default now(),
  primary key (thread_id, item_id)
);
create index if not exists thread_items_item_idx on thread_items (item_id);

-- 共享授权。
--   resource_type: item | thread
--   grantee_type:  tenant（M2 只有用户对用户）
--   live=false：创建时对 thread 做快照，之后新增的条目不会自动可见
--   live=true ：实时视图
create table if not exists grants (
  id            text primary key,
  grantor_tenant text not null references tenants(id) on delete cascade,
  resource_type text not null,
  resource_id   text not null,
  grantee_type  text not null default 'tenant',
  grantee_id    text not null references tenants(id) on delete cascade,
  mode          text not null default 'read',
  live          boolean not null default false,
  expires_at    timestamptz,
  revoked_at    timestamptz,
  created_at    timestamptz not null default now()
);
create index if not exists grants_grantee_idx on grants (grantee_id, revoked_at);
create index if not exists grants_resource_idx on grants (resource_type, resource_id);

-- 快照式共享的条目清单，让"当时的版本"可复现。
create table if not exists grant_items (
  grant_id text not null references grants(id) on delete cascade,
  item_id  text not null references items(id) on delete cascade,
  primary key (grant_id, item_id)
);

-- ========== 登录与会话 ==========

-- 账号密码。存的是 pbkdf2 编码串，不是明文，也不是可逆加密。
alter table tenants add column if not exists password_hash text not null default '';

-- Web 会话。主键存的是 token 的哈希：库被拖走也拿不到能用的 cookie。
create table if not exists sessions (
  id           text primary key,
  id_hash      text not null unique,
  tenant_id    text not null references tenants(id) on delete cascade,
  device_label text not null default '',
  user_agent   text not null default '',
  ip           text not null default '',
  created_at   timestamptz not null default now(),
  last_seen_at timestamptz not null default now(),
  expires_at   timestamptz not null,
  revoked_at   timestamptz
);
create index if not exists sessions_tenant_idx on sessions (tenant_id, expires_at desc);

-- ========== 设备码登录（QClip.app 浏览器授权） ==========
create table if not exists device_grants (
  id               text primary key,
  device_code_hash text not null unique,
  user_code        text not null unique,
  name             text not null default '',
  platform         text not null default '',
  tenant_id        text references tenants(id) on delete cascade,
  created_at       timestamptz not null default now(),
  expires_at       timestamptz not null,
  approved_at      timestamptz,
  consumed_at      timestamptz
);
create index if not exists device_grants_user_code_idx on device_grants (user_code);
create index if not exists device_grants_expires_idx on device_grants (expires_at);

-- ========== 时间线与成员 ==========

-- transient 条目的保留时长：按租户可配，默认 7 天。
alter table tenants add column if not exists ttl_hours int not null default 168;

-- 第一个租户是 owner：只有 owner 能创建成员账号。
alter table tenants add column if not exists is_owner boolean not null default false;

-- 已有库里把最早创建的租户标记为 owner（幂等）。
update tenants set is_owner = true
 where id = (select id from tenants order by created_at limit 1)
   and not exists (select 1 from tenants where is_owner);

-- ========== 邀请制 ==========

-- 只有 owner 能发邀请；邀请链接一次性、有有效期、可撤销。
-- 库里只存 token 的哈希，拖库也换不到能用的链接。
create table if not exists invites (
  id              text primary key,
  token_hash      text not null unique,
  inviter_tenant  text not null references tenants(id) on delete cascade,
  note            text not null default '',
  created_at      timestamptz not null default now(),
  expires_at      timestamptz not null,
  accepted_at     timestamptz,
  accepted_tenant text,
  revoked_at      timestamptz
);
create index if not exists invites_inviter_idx on invites (inviter_tenant, created_at desc);

-- ========== 检索（BM25）与沉降摘要 ==========
-- 中文按字符 bigram 预切好存成空格串，再交给 Postgres 的 simple 配置建 GIN 索引。
-- 这样不需要 zhparser/pg_jieba 扩展，docker compose 起一层就能用。
alter table items add column if not exists search_tokens text not null default '';
alter table items add column if not exists token_count int not null default 0;
alter table items add column if not exists summary text not null default '';
alter table items add column if not exists summary_at timestamptz;

create index if not exists items_fts_idx on items using gin (to_tsvector('simple', search_tokens));
create index if not exists items_need_index_idx on items (tenant_id, captured_at desc)
  where search_tokens = '' and deleted_at is null;

-- ========== 对象存储配置（单行） ==========
-- 未配置时回退本地目录；配置后切到 S3 兼容存储。
-- access/secret key 用 KEK 加密后落库，接口永远不回显明文。
create table if not exists storage_config (
  id            boolean primary key default true,
  provider      text not null default 'local',   -- local | s3
  endpoint      text not null default '',
  region        text not null default '',
  bucket        text not null default '',
  access_key_ct bytea,
  secret_key_ct bytea,
  use_ssl       boolean not null default true,
  path_style    boolean not null default false,
  updated_at    timestamptz not null default now(),
  constraint storage_config_singleton check (id)
);
