# Tsubasa 出站｜Mihomo 定制内核

本分支在 [Mihomo](https://github.com/MetaCubeX/mihomo) 中新增了 `type: tsubasa`。你可以把 Tsubasa 节点放进现有的策略组，按域名、IP 或进程分流，不需要另外运行 Yamabiko。**这是客户端内核，不提供节点或服务端。**

## 版本与兼容性

| 项目 | 版本 |
| --- | --- |
| Mihomo 上游基线 | `v1.19.36`，本仓库分支 `feat/tsubasa` |
| Tsubasa 协议库 | [v1.312.25](https://github.com/AFK-in-RL/tsubasa/tree/v1.312.25)，以 [go.mod](go.mod) 为准 |
| 线协议 | [Version 2](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/PROTOCOL.md)，不兼容 Version 1 |
| 构建工具链 | Go `1.27.5` 或更新版本 |

`v1.19.36` 是 Mihomo 的上游基线，不是 Tsubasa 的版本号。使用 ClashX Meta 等客户端时，请确认实际运行的是支持 `type: tsubasa` 的定制内核。

## 快速开始

**先确认服务端开启了 `-streams`。** 本出站把 TCP 连接交给 Tsubasa 可靠流，由服务端连接目标；UDP 则通过数据报转发。这不是原始 IP 包隧道，不支持流的服务端不能作为此出站的替代品。

已有节点可直接使用下方配置。自建时，可在具备 TUN 和网关权限的 Linux 服务器上使用同版本的 `tsubasa-tun`，例如：

```sh
TSUBASA_PASSWORD='replace-with-a-long-random-password' \
  tsubasa-tun -mode server -listen :15300 -tun-addr 10.9.0.1/24 -gateway -fec -streams
```

确认服务端允许入站 **UDP 15300**，并将示例密码换成长随机密码。完整部署说明见 [Tsubasa 上游文档](https://github.com/AFK-in-RL/tsubasa/tree/v1.312.25#quick-start)。

> **注意：放行监听端口不等于放行隧道转发。** 在 `tsubasa-tun 310.34`（线协议 v2）的 Linux 网关部署中，如果服务器启用了防火墙，还需允许隧道网段（上例为 `10.9.0.0/24`）向外网转发流量，并允许已建立连接的回包。请按实际网段和出口接口设置规则。
>
> 使用 firewalld 的 nftables 后端时，`inet firewalld` 表的 `filter_FORWARD` 链会拒绝未被策略放行的转发流量，包括经隧道转发的 UDP 包。即使 `-gateway` 已启用 IP 转发和 NAT，也要检查这条链。可用 `sudo nft list chain inet firewalld filter_FORWARD` 查看规则。此检查针对经过服务器转发的流量，不适用于由服务端进程直接发出的 UDP 请求。
>
> 如果信任隧道内的所有客户端，可在服务器上以 root 执行以下命令，将示例网段替换为实际隧道网段：
>
> ```sh
> firewall-cmd --permanent --zone=trusted --add-source=10.9.0.0/24
> firewall-cmd --reload
> ```
>
> `trusted` 也允许该网段访问服务器本机服务。若只需转发到外网，请改用限定出口的转发策略。`--reload` 会丢弃尚未持久化的运行时规则。

### 方式一：填写节点参数

将下面内容保存为 `config.yaml`，替换服务器地址、端口和密码。已有配置只需合并对应节点和规则，不要覆盖原有的 `proxies` 或 `rules`。

```yaml
mixed-port: 7897
mode: rule

proxies:
  - name: TS-01
    type: tsubasa
    server: 203.0.113.10
    port: 15300
    password: 'replace-with-a-long-random-password'
    udp: true

proxy-groups:
  - name: Proxy
    type: select
    proxies: [TS-01, DIRECT]

rules:
  - MATCH,Proxy
```

示例中的 `203.0.113.10` 是文档保留地址，不能直接连接。`MATCH,Proxy` 会把所有未匹配的请求交给 `Proxy` 组；只想代理部分网站时，请保留自己的分流规则。

### 方式二：使用 `tsubasa://` 分享链接

把上例的 `proxies` 段替换为以下内容。链接要加引号，密码中的 `@`、`#`、`%` 等特殊字符要做百分号编码。

```yaml
proxies:
  - name: TS-01
    type: tsubasa
    uri: 'tsubasa://replace-with-a-long-random-password@203.0.113.10:15300?obfs=tls#TS-01'
    udp: true
```

- `name` 仍须在 YAML 中填写。`uri` 只接收单条分享链接，不是订阅地址。
- 未填写 `server` 时，内核从链接同时读取主机和端口；若手动指定 `server`，也要写 `port`。显式填写的非空 `password` 优先于链接密码。
- 适配器会读取链接中的 `obfs`、`look` 和 `sni` 等信息，但不会自动套用 `transport`、`via`、`also`。传输方式请在 YAML 中单独设置。

## 编译与验证

在本仓库根目录执行。下面的命令使用当前工作区源码，生成名为 `tsubasa-core` 的内核：

```sh
go build -tags with_gvisor -trimpath -o ./tsubasa-core .
go version -m ./tsubasa-core | grep 'github.com/AFK-in-RL/tsubasa'
./tsubasa-core -t -f ./config.yaml
./tsubasa-core -f ./config.yaml
```

`go version -m` 显示内核实际链接的 Tsubasa 库版本。`-t` 只检查配置，不会验证密码、握手或服务端连通性。启动后，确认 `Proxy` 选中 `TS-01`，再从另一个终端测试：

```sh
curl --proxy socks5h://127.0.0.1:7897 --max-time 15 -o /dev/null -w 'HTTP %{http_code}\n' https://www.gstatic.com/generate_204
```

预期返回 `HTTP 204`，并在内核日志中看到 `using Proxy[TS-01]`。此测试验证 TCP，不代表 UDP 或 TUN 已通过验证。如果桌面客户端已占用 `7897`，请更换示例端口并同步修改测试命令。

## 节点参数

下面是 [Tsubasa 出站](adapter/outbound/tsubasa.go) 的配置项，不是服务端命令行参数。除节点名称、类型和连接凭据外，其他字段都可省略。

| 字段 | 默认值 | 用法 |
| --- | --- | --- |
| `name` / `type` | 必填 | 节点名称必须唯一，类型固定为 `tsubasa`。 |
| `server` / `port` / `password` | 必填，或使用 `uri` | 服务端域名或 IP、监听端口、双方约定的密码。 |
| `uri` | 空 | 单条 `tsubasa://` 链接。链接包含密码，请勿公开。 |
| `udp` | `false` | 是否允许应用的 UDP 流量走此节点。服务端也需支持数据报。 |
| `fec` | `true` | 前向纠错，用额外流量换取丢包恢复能力；服务端需配套开启。 |
| `obfs` / `obfs-prefix` | `true` / `none` | 开启混淆；前缀可选 `none` 或 `tls`。`none` 不等于关闭混淆。 |
| `look` / `look-name` | 空 | 设置握手外观和相应的服务名。使用 `look` 时须设 `obfs: false`。UDP 可用 `quic`，`tls` 仅适用于 `faketcp`。 |
| `paths` | `1` | 到同一服务端的并行路径数，范围 `1`–`16`。不代表同时使用多个代理节点。 |
| `calibrate` | `true` | 自动探测链路条件。 |
| `transport` | `udp` | 隧道底层传输，可选 `udp`、`faketcp`、`auto`。macOS 请用 `udp`；FakeTCP 仅支持 Linux 和 Windows，且需要相应权限和服务端支持。 |
| `max-rate` | 不限速 | 限制本端所有可靠流的合计发送速率，单位为 bit/s，如 `"100M"`、`"1.5G"`。不限制 UDP 数据报，也不是下载限速。 |
| `cc` | `false` | 开启路径测量和数据报发送节奏控制。 |
| `hop` | 由协议库决定 | 会话轮换间隔，如 `"15m"`；`"0"` 表示永不轮换。这不是定时切换代理节点。 |
| `block-ipv6` | `false` | 透传给协议库的 VPN 参数。此出站不直接处理原始 TUN 包，请勿依赖它阻断 Mihomo 的 IPv6 流量。 |

`udp` 和 `transport` 控制的是两件事。即使 `udp: false`，默认仍通过 UDP 连接 Tsubasa 服务端，只是不转发应用的 UDP 请求。

## TUN 与常见问题

TUN 由 Mihomo 接管，Tsubasa 只负责规则选中的出站连接。使用系统代理或 SOCKS 时无需开启 TUN。若已启用 TUN 的自动路由，建议同时开启 `tun.auto-detect-interface: true`，让内核识别物理出口，避免隧道自身的流量被再次送回 TUN。

| 现象 | 先检查什么 |
| --- | --- |
| 不认识 `type: tsubasa` | 检查客户端实际启动的内核是否包含本分支的适配器，而不只是查看 App 版本。 |
| `has unset fields: hop, maxRate` | 旧构建把内部缓存误当成必填字段。换用含修复的内核，不要在订阅里补 `maxRate`。 |
| `tsubasa handshake timeout` | 确认地址、端口、密码、底层传输和服务端 `-streams`；检查防火墙是否允许节点端口的 UDP 流量。 |
| `tsubasa server does not support datagrams` | 服务端未协商出数据报能力。检查服务端版本和启动选项；只需 TCP 时可关闭节点的 `udp`。 |
| 测延迟成功，浏览器仍打不开 | 查看连接日志，确认请求命中了预期节点。DNS 劫持返回 fake-ip 不代表远端 UDP 已经连通。 |

通用配置见 [Mihomo 文档](https://wiki.metacubex.one/) 和 [配置示例](docs/config.yaml)。本分支的 Tsubasa 字段以本页和实现为准。

## 来源与许可

本项目基于 [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo)，原项目采用 [GPL-3.0](LICENSE)。[Tsubasa](https://github.com/AFK-in-RL/tsubasa) 采用 [PolyForm Noncommercial 1.0.0](https://github.com/AFK-in-RL/tsubasa/blob/v1.312.25/LICENSE)，仅限非商业用途。分发集成内核前请核实两者的许可兼容性和授权要求。

**In addition, any downstream projects not affiliated with `MetaCubeX` shall not contain the word `mihomo` in their names.**
