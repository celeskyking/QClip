// Package model 放跨层共享的数据结构。
// 这一层刻意不含任何数据库或 HTTP 依赖，方便 store / httpapi / mcp 各自演进。
package model

import "time"

// Kind 是 item 的类型，决定了前端怎么渲染、agent 怎么理解。
type Kind string

const (
	KindText  Kind = "text"
	KindLink  Kind = "link"
	KindFile  Kind = "file"
	KindImage Kind = "image"
	KindNote  Kind = "note"
)

// ValidKind 校验 kind 是否在允许集合内，顺带挡住脏数据。
func ValidKind(k Kind) bool {
	switch k {
	case KindText, KindLink, KindFile, KindImage, KindNote:
		return true
	}
	return false
}

// State 是生命周期状态。
type State string

const (
	StateTransient State = "transient" // 会被 TTL 清掉
	StatePromoted  State = "promoted"  // 人显式保留
	StateArchived  State = "archived"
)

// Sensitivity 控制内容是否允许进入 agent 的可见集合。
type Sensitivity string

const (
	SensitivityNormal  Sensitivity = "normal"
	SensitivityNoAgent Sensitivity = "no_agent" // 所有 agent 工具都看不到
)

// Item 是一条捕获。
//
// 敏感字段（CEK、密文）标了 json:"-"，不允许被序列化到 API 响应里。
type Item struct {
	ID          string `json:"id"`
	TenantID    string `json:"-"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Mime        string `json:"mime"`
	Bytes       int64  `json:"bytes"`
	Sha256      string `json:"sha256"`
	BlobKey     string `json:"-"`
	SourceApp   string `json:"source_app,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	ThreadID    string `json:"thread_id,omitempty"`
	State       string `json:"state"`
	Visibility  string `json:"visibility"`
	Sensitivity string `json:"sensitivity"`
	Summary     string `json:"summary,omitempty"`

	CEKWrapped []byte `json:"-"` // 用租户 DEK 包裹的 CEK
	ContentCT  []byte `json:"-"` // 内联密文；大文件走 BlobKey

	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CapturedAt time.Time  `json:"captured_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	SeenCount  int        `json:"seen_count"`
}

// IndexCard 是喂给 agent 的轻量卡片。
// 刻意不含正文：agent 先看卡片，再决定用 get 读哪一条，避免上下文爆炸。
type IndexCard struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title"`
	SourceApp   string    `json:"source_app,omitempty"`
	CapturedAt  time.Time `json:"captured_at"`
	Excerpt     string    `json:"excerpt,omitempty"`
	Bytes       int64     `json:"bytes"`
	ThreadID    string    `json:"thread_id,omitempty"`
	AlreadyRead bool      `json:"already_read"`
}

// Principal 是认证之后挂在请求上下文里的身份。
type Principal struct {
	TokenID   string
	TenantID  string
	DeviceID  string
	SessionID string // 非空表示这次请求是用 Web 会话 cookie 认证的
	Scopes    []string
}

// CanRead 判断这个凭据是否允许读内容。
func (p Principal) CanRead() bool {
	return p.hasScope("read:self")
}

// CanWrite 判断这个凭据是否允许写入。
// Agent / MCP 专用令牌只发 read:self，因此不能建条目、删条目或再签发令牌。
func (p Principal) CanWrite() bool {
	return p.hasScope("write:self")
}

func (p Principal) hasScope(want string) bool {
	for _, s := range p.Scopes {
		if s == want {
			return true
		}
	}
	return false
}

// Thread 是"一次调研"的容器，用来把若干条捕获组织成可交付的一组。
type Thread struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary"`
	ItemCount int       `json:"item_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Grant 是一条显式共享授权。
//
// 共享是"授权"而不是"复制"：撤销即刻失效，也不会产生第二份明文。
type Grant struct {
	ID            string     `json:"id"`
	ResourceType  string     `json:"resource_type"` // item | thread
	ResourceID    string     `json:"resource_id"`
	ResourceTitle string     `json:"resource_title,omitempty"`
	GranteeID     string     `json:"grantee_id"`
	GranteeHandle string     `json:"grantee_handle,omitempty"`
	Mode          string     `json:"mode"`
	Live          bool       `json:"live"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// SharedResource 是"共享给我"列表里的一项。
type SharedResource struct {
	GrantID       string     `json:"grant_id"`
	ResourceType  string     `json:"resource_type"`
	ResourceID    string     `json:"resource_id"`
	Title         string     `json:"title"`
	ItemCount     int        `json:"item_count"`
	GrantorHandle string     `json:"grantor_handle"`
	Live          bool       `json:"live"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// AuditEvent 是一条审计记录。
//
// 多用户系统里它的价值不在"合规"，而在于能回答两个具体问题：
// 谁读过我的东西？我的 agent 到底访问了什么？
type AuditEvent struct {
	ID        int64     `json:"id"`
	ActorType string    `json:"actor_type"`
	ActorID   string    `json:"actor_id"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	TS        time.Time `json:"ts"`
}

// Stats 是管理页的汇总数据。
type Stats struct {
	Items         int        `json:"items"`
	Promoted      int        `json:"promoted"`
	Bytes         int64      `json:"bytes"`
	Threads       int        `json:"threads"`
	GrantsOut     int        `json:"grants_out"`
	SharedIn      int        `json:"shared_in"`
	Devices       int        `json:"devices"`
	LastCaptureAt *time.Time `json:"last_capture_at,omitempty"`
}

// Device 是一台装了客户端或被签发过令牌的设备。
type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Session 是一条 Web 登录会话（只暴露非敏感字段）。
type Session struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"user_agent"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// TenantSummary 是成员列表里的一行。
type TenantSummary struct {
	ID        string    `json:"id"`
	Handle    string    `json:"handle"`
	TtlHours  int       `json:"ttl_hours"`
	IsOwner   bool      `json:"is_owner"`
	Items     int       `json:"items"`
	CreatedAt time.Time `json:"created_at"`
}

// Invite 是一枚邀请（不含明文 token）。
type Invite struct {
	ID         string     `json:"id"`
	Note       string     `json:"note,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// InvitePreview 是接受页能看到的公开信息。
type InvitePreview struct {
	InviterHandle string    `json:"inviter"`
	ExpiresAt     time.Time `json:"expires_at"`
}
