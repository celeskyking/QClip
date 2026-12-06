-- QClip SQLite schema v1
--
-- 与 schema.sql 等价，但使用 SQLite 的类型与非空/默认写法。
-- SQLite 只用于全新库（个人/单机），不执行 Postgres 的 ALTER 迁移；
-- 表结构直接建到最终形态。
--
-- 时间统一存 UTC，并且带 +00:00，保证字符串比较与 Postgres 语义一致。
-- scopes 用逗号串而不是 text[]；db.go 会在读写时做转换。

create table if not exists tenants (
  id            text primary key,
  handle        text not null unique,
  dek_wrapped   blob not null,
  password_hash text not null default '',
  ttl_hours     integer not null default 168,
  is_owner      boolean not null default 0,
  created_at    timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now'))
);

create table if not exists devices (
  id           text primary key,
  tenant_id    text not null references tenants(id) on delete cascade,
  name         text not null,
  platform     text not null,
  token_hash   text not null unique,
  scopes       text not null default 'read:self,write:self',
  created_at   timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  last_seen_at timestamp,
  revoked_at   timestamp
);
create index if not exists devices_tenant_idx on devices (tenant_id);

create table if not exists blobs (
  key        text primary key,
  tenant_id  text not null references tenants(id) on delete cascade,
  bytes      integer not null,
  sha256     text not null,
  created_at timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now'))
);
create index if not exists blobs_tenant_idx on blobs (tenant_id);

create table if not exists items (
  id           text primary key,
  tenant_id    text not null references tenants(id) on delete cascade,
  kind         text not null,
  title        text not null default '',
  mime         text not null default 'text/plain',
  bytes        integer not null default 0,
  sha256       text not null,
  blob_key     text not null default '',
  content_ct   blob,
  source_app   text not null default '',
  source_url   text not null default '',
  thread_id    text not null default '',
  state        text not null default 'transient',
  visibility   text not null default 'private',
  sensitivity  text not null default 'normal',
  cek_wrapped  blob not null,
  expires_at   timestamp,
  captured_at  timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  last_seen_at timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  seen_count   integer not null default 1,
  deleted_at   timestamp,
  search_tokens text not null default '',
  token_count   integer not null default 0,
  summary       text not null default '',
  summary_at    timestamp
);

create index if not exists items_tenant_time_idx
  on items (tenant_id, captured_at desc)
  where deleted_at is null;
create index if not exists items_tenant_sha_idx on items (tenant_id, sha256);
create index if not exists items_expiry_idx
  on items (expires_at)
  where expires_at is not null and deleted_at is null;
create index if not exists items_need_index_idx
  on items (tenant_id, captured_at desc)
  where search_tokens = '' and deleted_at is null;

create table if not exists audit_events (
  id         integer primary key autoincrement,
  tenant_id  text not null,
  actor_type text not null,
  actor_id   text not null,
  action     text not null,
  target     text not null default '',
  ts         timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now'))
);
create index if not exists audit_tenant_ts_idx on audit_events (tenant_id, ts desc);

create table if not exists threads (
  id         text primary key,
  tenant_id  text not null references tenants(id) on delete cascade,
  title      text not null,
  summary    text not null default '',
  created_at timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  updated_at timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  deleted_at timestamp
);
create index if not exists threads_tenant_idx on threads (tenant_id, updated_at desc);

create table if not exists thread_items (
  thread_id  text not null references threads(id) on delete cascade,
  item_id    text not null references items(id) on delete cascade,
  position   integer not null default 0,
  added_at   timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  primary key (thread_id, item_id)
);
create index if not exists thread_items_item_idx on thread_items (item_id);

create table if not exists grants (
  id             text primary key,
  grantor_tenant text not null references tenants(id) on delete cascade,
  resource_type  text not null,
  resource_id    text not null,
  grantee_type   text not null default 'tenant',
  grantee_id     text not null references tenants(id) on delete cascade,
  mode           text not null default 'read',
  live           boolean not null default 0,
  expires_at     timestamp,
  revoked_at     timestamp,
  created_at     timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now'))
);
create index if not exists grants_grantee_idx on grants (grantee_id, revoked_at);
create index if not exists grants_resource_idx on grants (resource_type, resource_id);

create table if not exists grant_items (
  grant_id text not null references grants(id) on delete cascade,
  item_id  text not null references items(id) on delete cascade,
  primary key (grant_id, item_id)
);

create table if not exists sessions (
  id           text primary key,
  id_hash      text not null unique,
  tenant_id    text not null references tenants(id) on delete cascade,
  device_label text not null default '',
  user_agent   text not null default '',
  ip           text not null default '',
  created_at   timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  last_seen_at timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  expires_at   timestamp not null,
  revoked_at   timestamp
);
create index if not exists sessions_tenant_idx on sessions (tenant_id, expires_at desc);

create table if not exists device_grants (
  id               text primary key,
  device_code_hash text not null unique,
  user_code        text not null unique,
  name             text not null default '',
  platform         text not null default '',
  tenant_id        text references tenants(id) on delete cascade,
  created_at       timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  expires_at       timestamp not null,
  approved_at      timestamp,
  consumed_at      timestamp
);
create index if not exists device_grants_user_code_idx on device_grants (user_code);
create index if not exists device_grants_expires_idx on device_grants (expires_at);

create table if not exists invites (
  id              text primary key,
  token_hash      text not null unique,
  inviter_tenant  text not null references tenants(id) on delete cascade,
  note            text not null default '',
  created_at      timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now')),
  expires_at      timestamp not null,
  accepted_at     timestamp,
  accepted_tenant text,
  revoked_at      timestamp
);
create index if not exists invites_inviter_idx on invites (inviter_tenant, created_at desc);

create table if not exists storage_config (
  id            integer primary key default 1 check (id = 1),
  provider      text not null default 'local',
  endpoint      text not null default '',
  region        text not null default '',
  bucket        text not null default '',
  access_key_ct blob,
  secret_key_ct blob,
  use_ssl       boolean not null default 1,
  path_style    boolean not null default 0,
  updated_at    timestamp not null default (strftime('%Y-%m-%d %H:%M:%f+00:00','now'))
);
