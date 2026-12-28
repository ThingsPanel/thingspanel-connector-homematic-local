# Homematic CCU 本地 XML-RPC 计量监测与授权插座控制（P019 1.0.2 候选）
Homematic IP 和 BidCos-RF 计量通道直接连接 CCU，无需 Home Assistant；现有 HA connector 接入 HA 自身 REST/WS entity API，不是此原生接口。免费任务。正式1.0.1仅固定 getParamset(address, VALUES) 监测功率、电量和可选开关状态；本1.0.2候选新增明确支持的 HmIP-PSM 普通插座开关，默认关闭。仅精确授权组件允许控制，无充电调度、门锁、安防或未知设备写入。
## 安装及配置
- 使用 Go 1.22+：go build -trimpath -o /tmp/homematic-local .；用 docker build -t homematic-local:local . 构建本地镜像；目录示例中的镜像 ID/架构需替换真实构建结果，签名后使用 ThingsPanel 官方 Agent 安装。必须配置 HOMEMATIC_ALLOWED_CIDRS 为管理员允许的精确 /32 或 /128 地址。SDK 托管运行身份、独立设备 MQTT token；示例无生产凭据。
- CCU 管理者确认 XML-RPC 访问所需网络权限及设备地址（序列/通道号）。grid: BidCos-RF 2001，默认示例 HM-ES-TX-WM channel 1；plug: HmIP 2010，HMIP-PSM channel 6；其他通道如 HMIP-FSM 5，由维护者按 CCU 界面确认。可选 switchchannel 保留旧版 STATE 读取。独立 statechannel 用于实际输出反馈，明确 HmIP-PSM meterchannel=6、switchchannel=3、statechannel=2。旧未设置 statechannel 时保留原 switchchannel 监测，不隐式启用控制。
- 填写 host、scheme(http/https，HTTPS 验证证书、不跳过验证)、profile(grid/plug)、port、device、meterchannel、可选 switchchannel、可选独立只读 statechannel、可选成对 user/password、timeout_seconds、interval_seconds（建议30以上，避免 CCU duty cycle 问题）。旧 CCU 若只支持明文 HTTP，应严格隔离可信 LAN，禁止公网。
- 实际 getParamset 成功才发现设备，原始外部设备号由 CCU host:port + serial + meterchannel 哈希。平台命名空间 ID 与之分离，不在发现数据中返回原始凭据和序列。改变 CCU 地址/设备通道时先解绑、重新发现。
## 字段（无写入）
grid：IEC_POWER → power_w（W），IEC_ENERGY_COUNTER → energy_kwh（kWh）；plug：POWER → power_w，ENERGY_COUNTER Wh÷1000→energy_kwh；CURRENT mA÷1000→current_a；VOLTAGE→voltage_v、FREQUENCY→frequency_hz（仅存在时）；可选独立开关通道 STATE→relay_on（bool）。必需字段缺失/故障不伪造零，保留真实0、负功率；上报 observed_at 接收时间。
## 边界
固定 XML-RPC read，解析限定 128KiB、拒绝 DOCTYPE/fault/重复成员/错误类型；支持 UTF-8 和 ISO-8859-1。禁止代理、跳转、任意 URL/方法；DNS 全地址允许列表、拒绝未指定/组播/链路本地；失联离线并退避恢复、解绑停止独立 worker。物理设备和实际平台验收状态见 docs/acceptance.md，未正式发布。

## 监测 + 开关控制升级候选（仅本地评审）
当前正式 1.0.1 的原功能和许可范围保持不变。本独立候选增加 HmIP-PSM 普通计量插座 opt-in 开关控制；指定通道、设备及平台授权、TLS 和独立输出状态读回见 [控制候选及验收](docs/control-candidate.md)。精确源码02294fe在原版 ThingsPanel 1.4.10合成平台 CI52343865689 验收通过：真实授权ON/OFF持久回执、独立模拟输出读回/当前/历史/在线、跨租户拒绝、错误指令、撤销解绑；GRID/PLUG监测及恢复。该次为独立测试CA层（非正式版本镜像），真实设备、1.0.2正式签名目录/精确镜像和资源中心批准未完成。不作为已发布控制能力宣传。
