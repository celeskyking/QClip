// Package id 生成 UUIDv7，用作所有资源的主键。
//
// 选 v7 而不是 v4 的原因：前 48 位是毫秒时间戳，天然按时间排序，
// 既避免了自增 id 被枚举的问题，又让 "recent" 查询不必依赖二级索引排序。
package id

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// New 返回一个 UUIDv7 字符串（36 字符，带连字符）。
func New() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())

	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)

	if _, err := rand.Read(b[6:]); err != nil {
		// crypto/rand 失败意味着系统已经不可用，没有降级的意义。
		panic(fmt.Sprintf("id: read random: %v", err))
	}

	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122

	return format(b)
}

// Valid 做形状校验：36 字符、连字符位置正确、能被 hex 解出 16 字节。
func Valid(s string) bool {
	if len(s) != 36 {
		return false
	}
	if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	_, err := hex.DecodeString(s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36])
	return err == nil
}

func format(b [16]byte) string {
	var out [36]byte
	const h = "0123456789abcdef"
	hexAt := func(pos int, group []byte) {
		for i, v := range group {
			out[pos+i*2] = h[v>>4]
			out[pos+i*2+1] = h[v&0x0f]
		}
	}
	hexAt(0, b[0:4])
	out[8] = '-'
	hexAt(9, b[4:6])
	out[13] = '-'
	hexAt(14, b[6:8])
	out[18] = '-'
	hexAt(19, b[8:10])
	out[23] = '-'
	hexAt(24, b[10:16])
	return string(out[:])
}
