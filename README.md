# Homematic CCU 本地 XML-RPC 只读插件（TP-819-v2 P019）
Homematic IP 和 BidCos-RF 计量通道直接连接 CCU，无需 Home Assistant；现有 HA connector 接入 HA 自身 REST/WS entity API，不是此原生接口。免费任务，仅固定 getParamset(address, VALUES) 读取功率、电量和可选开关状态；不提供 setValue、充电调度或任何控制。
## 安装及配置
- 使用 Go 1.22+：go build -trimpath -o /tmp/homematic-local .；用 docker build -t homematic-local:local . 构建本地镜像；目录示例中的镜像 ID/架构需替换真实构建结果，签名后使用 ThingsPanel 官方 Agent 安装。必须配置 HOMEMATIC_ALLOWED_CIDRS 为管理员允许的精确 /32 或 /128 地址。SDK 托管运行身份、独立设备 MQTT token；示例无生产凭据。
- CCU 管理者确认 XML-RPC 访问所需网络权限及设备地址（序列/通道号）。grid: BidCos-RF 2001，默认示例 HM-ES-TX-WM channel 1；plug: HmIP 2010，HMIP-PSM channel 6；其他通道如 HMIP-FSM 5，由维护者按 CCU 界面确认。可选 switchchannel 仅 STATE 读取。
- 填写 host、scheme(http/https，HTTPS 验证证书、不跳过验证)、profile(grid/plug)、port、device、meterchannel、可选 switchchannel、可选成对 user/password、timeout_seconds、interval_seconds（建议30以上，避免 CCU duty cycle 问题）。旧 CCU 若只支持明文 HTTP，应严格隔离可信 LAN，禁止公网。
- 实际 getParamset 成功才发现设备，原始外部设备号由 CCU host:port + serial + meterchannel 哈希。平台命名空间 ID 与之分离，不在发现数据中返回原始凭据和序列。改变 CCU 地址/设备通道时先解绑、重新发现。
## 字段（无写入）
grid：IEC_POWER → power_w（W），IEC_ENERGY_COUNTER → energy_kwh（kWh）；plug：POWER → power_w，ENERGY_COUNTER Wh÷1000→energy_kwh；CURRENT mA÷1000→current_a；VOLTAGE→voltage_v、FREQUENCY→frequency_hz（仅存在时）；可选独立开关通道 STATE→relay_on（bool）。必需字段缺失/故障不伪造零，保留真实0、负功率；上报 observed_at 接收时间。
## 边界
固定 XML-RPC read，解析限定 128KiB、拒绝 DOCTYPE/fault/重复成员/错误类型；支持 UTF-8 和 ISO-8859-1。禁止代理、跳转、任意 URL/方法；DNS 全地址允许列表、拒绝未指定/组播/链路本地；失联离线并退避恢复、解绑停止独立 worker。物理设备和实际平台验收状态见 docs/acceptance.md，未正式发布。

## 1.0.1 stock-installer compatibility candidate
Test-only candidate based on accepted licensed source 10ed1071f57107de54ccce1099653f4b79c6e939; not a release. Nonroot runtime UID:GID 65534:65534 for stock v1.4.10 importer. Operator must explicitly configure HOMEMATIC_ALLOWED_CIDRS with authorized destination CIDR(s) before installing; no default and universal /0 forbidden. Read-only data scope and license notices unchanged. Synthetic platform evidence and physical hardware acceptance remain distinct.
