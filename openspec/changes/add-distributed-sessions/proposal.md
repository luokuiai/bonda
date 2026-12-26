# Proposal

## Why

Header 模式的会话只存在于签发实例的内存中。负载均衡切换实例或网关重启后，浏览器仍持有 Cookie，却无法继续访问，其他实例也无法及时通知原实例关闭会话关联的流。

## What Changes

- 保留默认内存模式，允许同一网关集群通过 Redis 共享有固定期限的会话。
- 加密并校验会话内容，隔离集群、服务和用户凭据。保持浏览器协议和业务授权职责不变。
- 轮换、撤销和过期时关闭关联流。存储故障时拒绝访问，控制接口返回 503。

## Capabilities

### New Capabilities

- `distributed-sessions` 覆盖跨实例会话、凭据保护、故障处理和流撤销。

### Modified Capabilities

无。

## Impact

涉及网关配置与生命周期、会话控制、代理授权、流管理、联调文档和测试。引入 Go Redis 客户端。仅 Redis 部署需要额外的存储服务和集群共享密钥。
