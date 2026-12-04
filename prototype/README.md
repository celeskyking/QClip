# 可交互原型

纯前端、假数据，用来验收画面与交互，不连后端。

```bash
open prototype/index.html        # 直接双击也行
```

## 直达某个画面

| 地址 | 画面 |
|---|---|
| `index.html` | 登录（未认证时的唯一界面） |
| `index.html#app` | 时间线（三栏：导航 / 列表 / 检查器） |
| `index.html#shared` | 共享给我 |
| `index.html#admin/overview` | 管理 · 概览 |
| `index.html#admin/devices` | 管理 · 设备与令牌 |
| `index.html#admin/members` | 管理 · 成员（仅 owner） |
| `index.html#admin/retention` | 管理 · 保留策略 |
| `index.html#audit` | 审计 |
| `panel.html` | Mac 面板（⌥⌘V）设计稿 |

## 可以点的东西

- 登录（任意 ≥8 位密码）
- 左导航切换；⌘K 聚焦搜索；↑↓ 选择；Enter 复制；Esc 取消选中
- 条目：复制 / 保留（寿命标签立刻变"永久"）/ 分享（弹层选成员、快照或实时、有效期）/ 删除（toast 带 5 秒撤销）
- 管理：新建令牌（一次展示 + 复制）、撤销设备、添加成员、修改保留时长
- 审计：按 人 / agent 过滤
- 窄窗口（<1080px）时检查器收起，点条目改为弹出详情

## 已经合并进真实前端

这套设计（三栏、寿命条、检查器、管理五页、邀请、审计、搜索片段）已经落到服务端自带的 Web：
`internal/web/` 下的 `index.html / app.css / app.js` 就是它的实现。
原型保留在这里作为设计基准，改动设计时先改原型再同步实现。
