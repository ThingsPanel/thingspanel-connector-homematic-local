# TP-819-v2 P019 1.0.2 授权开关控制说明

**状态**：1.0.2 已纳入正式签名目录 v1.0.10，catalog 1.6.6 默认生效。原始签名 AMD64 镜像通过 ThingsPanel 1.4.10 按需安装与合成 GRID/PLUG 监测验收（CI52363211495）；同一生产应用在独立合成测试 CA 层通过原版平台的两条授权 ON/OFF 和独立反馈（CI52350444665）。两类验收分别记录，不把测试 CA 派生镜像当作原始签名控制验收；真机、实际固件及负载未验，本记录形成时资源中心 1.0.2 更新仍待提交审批。原任务两个条目 charger/homematic 和 meter/homematic 都是免费、开关插座；仅明确授权的普通 HmIP-PSM 范围，不扩大到其他项目或高风险负载。

## 范围和安装配置
- 默认保持原只读监测。设备 CFG 的 `control_enabled=true` 为每设备独立显式授权开关，不使用接入点 voucher 全局授权，只有普通 HmIP-PSM（不包括后缀/其他型号）的计量插座、已绑定的原厂序列、meterchannel 6、switchchannel 3、statechannel 2（独立只读输出反馈），使用可信 TLS（IP SAN 且 CA 可信）、确切 IP /32 或 /128 的 HOMEMATIC_ALLOWED_CIDRS、真实用户凭据、控制超时不超过10秒。不能关闭 TLS 验证，不能使用默认账号、群组、虚拟/非授权地址、未知型号、其他通道、门锁、安防、加热、安全关键设备或专用充电/其他高风险电气负载。不要控制没有正确负载确认的真机。
- 原厂 [CCU WebUI 手册，图110](https://homematic-ip.com/sites/default/files/downloads/webui-handbuch-eq-3.pdf#page=171) 显示 HmIP-PSM channel 2 是开关输出状态；channel 3 是开关执行通道。原始任务指向 EVCC 458a0261... [charger/homematic.yaml](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/charger/homematic.yaml)：PSM 计量6/开关3。没有复制 EVCC 程序。独立 statechannel 与是否启用控制无关：发现、默认只读监测、已授权控制均读取已明确配置的反馈通道；旧配置未填 statechannel 时保持原 switchchannel 监测语义。授权写入要求准确 6/3/2；不得将执行通道的请求当作实际输出状态。
- 厂商 [XML-RPC v2.16 §3.2、§3.4、§4.2.3–4.2.4、§4.2.8–4.2.9](https://homematic-ip.com/sites/default/files/downloads/HM_XmlRpc_API.pdf) 和 [HmIP addendum §2.3.5](https://homematic-ip.com/sites/default/files/downloads/HMIP_XmlRpc_API_Addendum.pdf)：先验证设备描述 TYPE/ADDRESS、两个通道的 PARENT/PARENT_TYPE/INDEX；明确 VALUES.STATE 的 BOOL、read/write 操作位、MIN=false/MAX=true，通道3写入、通道2只读（任何不匹配失败关闭）。仅执行一次固定 setValue(<serial>:3,STATE,bool)，严格解析空 void 应答、独立 getValue(<serial>:2,STATE)；仅一致读回成功。错误、超时、读回不匹配不重试，不宣称设备已执行。厂商 void 的真实固件线形态和缓存更新延迟仍需授权真机确认；目前保守只接受空值/空字符串，不记录真机通过。
- 受控设备的 relay_on 监测也读取物理输出通道2，旧只读 profile 不变；电表字段/状态继续原路径。

## ThingsPanel 命令与安全契约
- 固定 SDK v1.1.0 的 HTTP CommandHandler 缺入站鉴权（见项目进度中的惰性探针），本实现**不实现**该接口，SDK HTTP 写路径继续拒绝。
- 实际 stock 1.4.10 所用 CE v1.4.9 源 333504939eac3723af937ed5e5171f3ecc3a0dc1，owner.go 436–542 和 plugin_owner.go 156–189 等包含每设备 voucher 专属 scope；项目 manifest 固定 prefix `plugin/homematic-local/`。实现只接受 service identifier 精确为 homematic-local；设备绑定时平台 SDK 鉴权 list 的外层 device_number、enabled、active 由独立字段接收，不信任 voucher 内仿造的权限字段。每设备原有 MQTT token 的 clean session 连接仅订阅 `plugin/homematic-local/devices/command/<actual platform device_number>/+`。正确命令：`{"method":"set_power","params":{"value":true}}`（只允许 boolean true/false），从独立 ThingsPanel 设备命令定义触发；不允许任意 method/参数/通道。回执到 `devices/command/response/<message_id>`，ACK 0 仅独立读回后，失败 ACK 1 not_confirmed。
- 每次请求先以实际 runtime Bearer 重新获取 service/access/list，验证当前设备 ID、外层设备号、状态、原 voucher/配置、设备 token 全部一致，再在厂家元数据验证后、setValue 前重新取一次。认证失败立即停止该控制会话。解绑/配置/凭据轮换取消 worker。保留消息、错误topic、重复ID、无效 JSON、额外键/重复字段/越权 target、并发排队均拒绝；最多4096个ID/绑定会话，满后失败关闭，避免内存无界（由管理员刷新绑定/更新会话）。Broker 自身保护命令 TTL；20秒有界命令，无自动重试。
- 平台自身 broker 真正 voucher ACL、stock 插件安装、ThingsPanel UI 创建命令、路由/回执、current/history/online/解绑和跨租户/撤销拒绝在此候选中已在源码02294fe的 stock v1.4.10 合成设备 CI52343865689 通过；实际两次开/关命令持久回执、独立读回/当前/历史/在线与权限拒绝，未声称直接观测前置 SUBACK 或真实设备。该次测试含临时测试CA层，不是已签名发布镜像验收。后续同生产应用精确候选在独立 CA 测试层复验（CI52350444665），原始签名独立安装和监测验收（CI52363211495）不包含正向控制。

## 测试
- `go test -race -count=1 -v ./...`：真实 localhost TLS CCU 合成协议 on/off 和独立物理输出&监测读取；错误通道/型号/父设备/不可写操作位/非BOOL/值域/错误ACK/fault/不匹配/超时/读回类型/凭据/序列/明文/宽CIDR/证书/写前撤销拒绝，单次写无重试。
- 真实本机隔离 Mosquitto 用三个测试身份 ACL 模拟 scoped route；foreign voucher 命令被阻止，平台允许命令收到唯一 ACK，重复不二次写。SDK 鉴权 list 模拟绑定状态和取消，HTTP SDK 不接受写。实际 CE 安全契约源来自上述 tag；并非真实 CE 运行结果。
- `go vet ./...`、`go build`，原只读回归与 MQTT 监测均保留。没有真实 CCU 调用。

### Scoped broker grant timing
A successful Paho SUBACK packet does not necessarily grant its topic filter (return code 0x80 means denied). Control readiness requires the exact one-filter QoS1 result; rejection does not stop telemetry or permanently cancel an otherwise authorized binding. Each ordinary bounded telemetry polling cycle retries the same exact scoped filter if needed, and incoming command packets are ignored until the current connection has a granted subscription. No command retry is added. A real loopback Paho packet test denies the first subscription, grants the second, proves the denied-path packet cannot mutate the vendor simulator, then confirms one successful command/receipt on the unchanged connection.
