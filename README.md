# Homematic CCU 本地 XML-RPC 计量监测与授权插座控制（P019 1.0.2）
Homematic IP 和 BidCos-RF 计量通道直接连接 CCU，无需 Home Assistant；现有 HA connector 接入 HA 自身 REST/WS entity API，不是此原生接口。免费插件。1.0.1仅固定 getParamset(address, VALUES) 监测功率、电量和可选开关状态；1.0.2 新增明确支持的 HmIP-PSM 普通插座开关，默认关闭。仅精确授权组件允许控制，无充电调度、门锁、安防或未知设备写入。
## 安装及配置
- 使用 Go 1.22+：go build -trimpath -o /tmp/homematic-local .；用 docker build -t homematic-local:local . 构建本地镜像；源码构建仅用于开发。正式安装使用 ThingsPanel 官方 Agent，从官方签名目录安装 1.0.2；不要使用本地构建替代官方安装包。必须配置 HOMEMATIC_ALLOWED_CIDRS 为管理员允许的精确 /32 或 /128 地址。SDK 托管运行身份、独立设备 MQTT token；示例无生产凭据。
- CCU 管理者确认 XML-RPC 访问所需网络权限及设备地址（序列/通道号）。grid: BidCos-RF 2001，默认示例 HM-ES-TX-WM channel 1；plug: HmIP 2010，HMIP-PSM channel 6；其他通道如 HMIP-FSM 5，由维护者按 CCU 界面确认。BidCos-RF 老款 HM-ES-PMSw1-Pl 监测：选 profile=plug、port=2001、meterchannel=2、switchchannel=1（兼容旧版 STATE 读取，不启用控制），填写实际序列号；该型号仅监测，不启用开关控制。可选 switchchannel 保留旧版 STATE 读取。独立 statechannel 用于实际输出反馈，明确 HmIP-PSM meterchannel=6、switchchannel=3、statechannel=2。旧未设置 statechannel 时保留原 switchchannel 监测，不隐式启用控制。
- 填写 host、scheme(http/https，HTTPS 验证证书、不跳过验证)、profile(grid/plug)、port、device、meterchannel、可选 switchchannel、可选独立只读 statechannel、可选成对 user/password、timeout_seconds、interval_seconds（建议30以上，避免 CCU duty cycle 问题）。旧 CCU 若只支持明文 HTTP，应严格隔离可信 LAN，禁止公网。
- 实际 getParamset 成功才发现设备，原始外部设备号由 CCU host:port + serial + meterchannel 哈希。平台命名空间 ID 与之分离，不在发现数据中返回原始凭据和序列。改变 CCU 地址/设备通道时先解绑、重新发现。
## 监测字段（只读）
grid：IEC_POWER → power_w（W），IEC_ENERGY_COUNTER → energy_kwh（kWh）；plug：POWER → power_w，ENERGY_COUNTER Wh÷1000→energy_kwh；CURRENT mA÷1000→current_a；VOLTAGE→voltage_v、FREQUENCY→frequency_hz（仅存在时）；可选独立开关通道 STATE→relay_on（bool）。必需字段缺失/故障不伪造零，保留真实0、负功率；上报 observed_at 接收时间。
## 边界
监测采用固定 XML-RPC read；明确授权的开关控制另见下节。解析限定 128KiB、拒绝 DOCTYPE/fault/重复成员/错误类型；支持 UTF-8 和 ISO-8859-1。禁止代理、跳转、任意 URL/方法；DNS 全地址允许列表、拒绝未指定/组播/链路本地；失联离线并退避恢复、解绑停止独立 worker。HM-ES-PMSw1-Pl 已在同一正式 1.0.2 镜像通过 ThingsPanel 1.4.10 模拟设备监测验证；控制仅限下节 HmIP-PSM。实际型号、固件及负载条件需现场核对；技术记录见 [验收记录](docs/acceptance.md)。

## 授权开关控制
原 1.0.1 监测功能保持兼容。1.0.2 对明确识别的 HmIP-PSM 普通计量插座提供 opt-in ON/OFF；控制默认关闭，仅在该设备绑定明确授权、可信 TLS、正确计量/执行/独立反馈通道及合法 CCU 凭据齐备时启用。每个设备绑定独立设置 control_enabled=true；控制仅允许确切 IP、可信 TLS、合法 CCU 凭据、meterchannel=6、switchchannel=3、statechannel=2，且只用于普通非关键负载。通过平台授权命令 set_power 下发布尔参数 value；仅独立输出状态读回一致时确认成功。超时或读回不一致时先检查状态，不自动重试。关闭该设备控制授权或解绑即可撤权。HM-ES-PMSw1-Pl 等其他型号保持监测，不提供控制。另见 [详细控制技术记录](docs/control-candidate.md)。

## 安装版本与参考
- 1.0.2 已纳入 [官方签名目录 v1.0.10](https://github.com/ThingsPanel/thingspanel-installer/releases/tag/plugin-connectors-v1.0.10)，支持 ThingsPanel 1.4.10 安装、计量监测及上述精确授权开关功能。监测与独立控制验证范围见 [验收记录](docs/acceptance.md)；实际型号、固件和非关键负载条件须现场核对。
- 正式签名目录与资源中心版本分别管理；安装时选择实际版本。第一方 Apache-2.0 许可及第三方原始条款见 [LICENSE_SCOPE.md](LICENSE_SCOPE.md)。

## 正式安装要求

管理员必须在 HOMEMATIC_ALLOWED_CIDRS 填写精确获准设备或 API 地址的 CIDR，无默认值，不允许 /0 或平台管理网络。正式镜像以非 root UID:GID 65534:65534 运行，绑定按 10s 刷新。
