# Homematic CCU 本地 XML-RPC 计量监测与授权插座控制（P019 1.0.2）
Homematic IP 和 BidCos-RF 计量通道直接连接 CCU，无需 Home Assistant；现有 HA connector 接入 HA 自身 REST/WS entity API，不是此原生接口。免费任务。正式1.0.1仅固定 getParamset(address, VALUES) 监测功率、电量和可选开关状态；1.0.2 新增明确支持的 HmIP-PSM 普通插座开关，默认关闭。仅精确授权组件允许控制，无充电调度、门锁、安防或未知设备写入。
## 安装及配置
- 使用 Go 1.22+：go build -trimpath -o /tmp/homematic-local .；用 docker build -t homematic-local:local . 构建本地镜像；源码构建仅用于开发。正式安装使用 ThingsPanel 官方 Agent，从签名目录 v1.0.10（catalog 1.6.6）按需安装 1.0.2；不要使用本地构建替代官方安装包。必须配置 HOMEMATIC_ALLOWED_CIDRS 为管理员允许的精确 /32 或 /128 地址。SDK 托管运行身份、独立设备 MQTT token；示例无生产凭据。
- CCU 管理者确认 XML-RPC 访问所需网络权限及设备地址（序列/通道号）。grid: BidCos-RF 2001，默认示例 HM-ES-TX-WM channel 1；plug: HmIP 2010，HMIP-PSM channel 6；其他通道如 HMIP-FSM 5，由维护者按 CCU 界面确认。可选 switchchannel 保留旧版 STATE 读取。独立 statechannel 用于实际输出反馈，明确 HmIP-PSM meterchannel=6、switchchannel=3、statechannel=2。旧未设置 statechannel 时保留原 switchchannel 监测，不隐式启用控制。
- 填写 host、scheme(http/https，HTTPS 验证证书、不跳过验证)、profile(grid/plug)、port、device、meterchannel、可选 switchchannel、可选独立只读 statechannel、可选成对 user/password、timeout_seconds、interval_seconds（建议30以上，避免 CCU duty cycle 问题）。旧 CCU 若只支持明文 HTTP，应严格隔离可信 LAN，禁止公网。
- 实际 getParamset 成功才发现设备，原始外部设备号由 CCU host:port + serial + meterchannel 哈希。平台命名空间 ID 与之分离，不在发现数据中返回原始凭据和序列。改变 CCU 地址/设备通道时先解绑、重新发现。
## 监测字段（只读）
grid：IEC_POWER → power_w（W），IEC_ENERGY_COUNTER → energy_kwh（kWh）；plug：POWER → power_w，ENERGY_COUNTER Wh÷1000→energy_kwh；CURRENT mA÷1000→current_a；VOLTAGE→voltage_v、FREQUENCY→frequency_hz（仅存在时）；可选独立开关通道 STATE→relay_on（bool）。必需字段缺失/故障不伪造零，保留真实0、负功率；上报 observed_at 接收时间。
## 边界
监测采用固定 XML-RPC read；明确授权的开关控制另见下节。解析限定 128KiB、拒绝 DOCTYPE/fault/重复成员/错误类型；支持 UTF-8 和 ISO-8859-1。禁止代理、跳转、任意 URL/方法；DNS 全地址允许列表、拒绝未指定/组播/链路本地；失联离线并退避恢复、解绑停止独立 worker。平台和物理设备验收范围见 [验收记录](docs/acceptance.md)。

## 授权开关控制
原 1.0.1 监测功能保持兼容。1.0.2 对明确识别的 HmIP-PSM 普通计量插座提供 opt-in ON/OFF；控制默认关闭，仅在该设备绑定明确授权、可信 TLS、正确计量/执行/独立反馈通道及合法 CCU 凭据齐备时启用。详细操作和边界见 [开关控制说明](docs/control-candidate.md)。

## 发布及验收
- 1.0.2 已纳入 [官方签名目录 v1.0.10](https://github.com/ThingsPanel/thingspanel-installer/releases/tag/plugin-connectors-v1.0.10)，catalog 1.6.6 实际默认 Pages 生效；正式原始 AMD64 镜像在原版 ThingsPanel 1.4.10 实际按需安装、CIDR 配置、GRID/PLUG 合成监测/当前/历史/在线/恢复/解绑验收通过（[CI 52363211495](https://github.com/ThingsPanel/thingspanel-installer/actions/runs/52363211495)）；没有添加测试 CA 或覆写应用。
- 同一生产应用二进制的独立合成测试 CA 层，通过原版 ThingsPanel 1.4.10 的两条授权 ON/OFF 持久回执、独立模拟输出反馈，以及错误命令、跨租户和解绑撤权拒绝（[CI 52350444665](https://github.com/ThingsPanel/thingspanel-connector-homematic-local/actions/runs/52350444665)）。这项证据不是原始签名镜像的 HTTPS 控制验收，不应据此宣称真机、实际固件或现场负载已测试。
- 资源中心 1.0.2 更新审批与正式签名安装是不同事项；本记录形成时资源中心更新尚待提交及审批。真机验收尚未执行。第一方 Apache-2.0 许可范围及第三方原始条款见 [LICENSE_SCOPE.md](LICENSE_SCOPE.md)。
