# P019 验收记录
- 查重：GitHub ThingsPanel 261 repos；无 Homematic native，发现已存在 thingspanel-device-connector-homeassistant（HA REST /api/states/ + HA WebSocket state_changed；不是直接 CCU XML-RPC），开放 PR 0；本机无同名；公开市场可见20条无 native CCU（未公开记录不可排除），P001 HTTP GET 无固定 XML-RPC POST。
- 官方说明 https://homematic-ip.com/sites/default/files/downloads/HM_XmlRpc_API.pdf §4.2.6 getParamset(address,VALUES)；补充 HMIP_XmlRpc_API_Addendum.pdf。同 EVCC 458a0261dd771587cf944ce4dc2971eade9f9942 templates/definition/meter/homematic.yaml、charger/homematic.yaml、meter/homematic/connection.go、types_test.go：BidCos-RF 网表 IEC_POWER W、IEC_ENERGY_COUNTER kWh，HmIP POWER W、ENERGY_COUNTER Wh、CURRENT mA、可选 STATE。该初期监测范围仅计量/状态；1.0.2 独立新增窄范围控制说明见 [control-candidate.md](control-candidate.md)。
- XML 真实编码、grid/plug 单位倍率、负功率、0 与缺字段区别、XML fault/重复/异常响应拒绝；实际模拟原生 POST getParamset 固定方法和独立地址/通道、Basic 凭据、禁止跳转或未授权地址。
- SDK 真实 HTTP health/form/discovery 控制拒绝，身份隔离；模拟平台认证/namespace/device token 轮换/断线恢复/解绑，真实本机隔离 Mosquitto telemetry/online。
- 初期离线测试证据见 test-results.txt。以下是 1.0.2 的后续发布及验收记录。


## 1.0.2 已完成的独立验收（2026-12-29）
- 源码 a1ab86ebeb09bb52fa2e065ebaf937877c458489，源 PR #1 合并 3d7aec8f512f9ca15490c6412fd4db6cd93dde29，源树一致。双架构不可变镜像：索引 `sha256:bb76a8e0b90f566832c57bf357c4e62d208333c63c682bdf481888021ad66137`。
- 1.0.2 原始正式签名镜像：官方 v1.0.10/catalog 1.6.6 默认 Pages 实际下载及按需安装；[CI 52363211495](https://github.com/ThingsPanel/thingspanel-installer/actions/runs/52363211495)（原版 ThingsPanel 1.4.10，AMD64），实际安装 enabled/healthy，缺少 CIDR 时不启动，拒绝非法网段（包含 IPv4/IPv6 /0），接受明确授权的隔离目标 CIDR；原始镜像非 root、只读运行，无测试 CA 覆盖、应用字节与候选一致。GRID/PLUG 两原始合成监测 profile 的发现/绑定、当前值/历史、在线、恢复及解绑通过。独立归档 SHA-256 `07ca9f3ba06351c09dd2c7b9c6496a19cc98bd0bbc1a73734659faa66702cda5`；验收记录 SHA-256 `80190c07cba46766de4315921f702d00d5881e54041e68af0356ccad2214d781`。
- 同一生产应用二进制的合成控制：在独立测试 CA 派生环境中，[CI 52350444665](https://github.com/ThingsPanel/thingspanel-connector-homematic-local/actions/runs/52350444665) 通过真实原版平台的两条授权 ON/OFF 持久回执、独立合成输出反馈，错字段/非布尔/跨租户/撤权拒绝及监测恢复解绑；生产应用 SHA-256 `ecafb85bc5b85d15f5887eb083803cfaf1bd384bcd27d02797a0554904f571e5` 不变。直接前置 SUBACK 未观测，不能据此宣称原始签名镜像正向 HTTPS 控制测试通过。验收记录 SHA-256 `6da92a42dc1f8f7f18fe127032c7b7c8a1f9694323e90911eae206cf6f6be53b`。
- 真机、实际固件与现场负载及独立实际断线控制拒绝尚未验收；原始签名镜像的正向 HTTPS 控制亦未验证。正式签名目录发布不同于资源中心版本审批，该历史记录形成后，1.0.2 已获资源中心正式审批。


## 2026-12-31：HM-ES-PMSw1-Pl 监测扩展验证（模拟）

- 原厂 [eQ-3 CCU WebUI 手册图111](https://www.eq-3.de/Downloads/eq3/download%20bereich/handbuecher/HomeMatic_WebUI_Handbuch_eQ-3.pdf#page=173) 与 [官方设备数据点文档 pp190–193](https://www.eq-3.de/Downloads/eq3/download%20bereich/hm_web_ui_doku/hm_devices_Endkunden.pdf#page=191) 确认普通 HM-ES-PMSw1-Pl meterchannel=2、switchchannel=1（STATE 读取），POWER W、ENERGY_COUNTER Wh、CURRENT mA、VOLTAGE V、FREQUENCY Hz；以 plug profile 映射原始单位，不改运行代码。仅此精确型号监测，不推断其他后缀、开关控制或现场负载。
- [实际官方 stock 1.4.10 CI 52861425712](https://github.com/ThingsPanel/thingspanel-connector-homematic-local/actions/runs/52861425712) attempt1 SUCCESS，job 163643665095，artifact 18285903115，测试专用提交 02a4e5d110bf362ae4fbc8b2436ada1b5397c476。ZIP SHA256 2878c54447d15b22885450322cdc00ac64f7072b96a5e46cef60a950632e381b；acceptance.txt SHA256 2d9de74f0e0fa1577ba6f4fe42956440b8b062cd3f43b305594a3d7507f69a6f。
- 实际默认签名目录 v1.0.17/catalog 1.6.13 使用原版 Agent 按需安装现有 1.0.2：正式源 a1ab86ebeb09bb52fa2e065ebaf937877c458489；AMD64 config sha256:9ed8de5f732821172cd67545b536ec935bc93c3810b1cc25045a7ba0ac09166b，应用 SHA256 ecafb85bc5b85d15f5887eb083803cfaf1bd384bcd27d02797a0554904f571e5，归档 SHA256 07ca9f3ba06351c09dd2c7b9c6496a19cc98bd0bbc1a73734659faa66702cda5。原始镜像、应用及许可通知字节匹配，rootless/只读和健康通过，无 CA 叠层或重建。
- 实际租户发现、绑定、当前值、历史和在线通过；缺必需字段与模拟 RPC 503 不新增数据，恢复后零功率/零电流/false 状态和历史通过，解绑及正常停用插件完成。独立本地源与模拟器测试验证固定读取通道、真实缩放、拒绝错误字段与非监测操作。未做真机、实际负载及固件验收；HM-ES-PMSw1-Pl 无控制，原 HmIP-PSM 控制范围不变。未修改产品镜像、签名目录或资源中心文案。
