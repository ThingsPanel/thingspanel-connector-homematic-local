# P019 验收记录
- 查重：GitHub ThingsPanel 261 repos；无 Homematic native，发现已存在 thingspanel-device-connector-homeassistant（HA REST /api/states/ + HA WebSocket state_changed；不是直接 CCU XML-RPC），开放 PR 0；本机无同名；公开市场可见20条无 native CCU（未公开记录不可排除），P001 HTTP GET 无固定 XML-RPC POST。
- 官方说明 https://homematic-ip.com/sites/default/files/downloads/HM_XmlRpc_API.pdf §4.2.6 getParamset(address,VALUES)；补充 HMIP_XmlRpc_API_Addendum.pdf。同 EVCC 458a0261dd771587cf944ce4dc2971eade9f9942 templates/definition/meter/homematic.yaml、charger/homematic.yaml、meter/homematic/connection.go、types_test.go：BidCos-RF 网表 IEC_POWER W、IEC_ENERGY_COUNTER kWh，HmIP POWER W、ENERGY_COUNTER Wh、CURRENT mA、可选 STATE。仅计量/状态，不复刻写入方法。
- XML 真实编码、grid/plug 单位倍率、负功率、0 与缺字段区别、XML fault/重复/异常响应拒绝；实际模拟原生 POST getParamset 固定方法和独立地址/通道、Basic 凭据、禁止跳转或未授权地址。
- SDK 真实 HTTP health/form/discovery 控制拒绝，身份隔离；模拟平台认证/namespace/device token 轮换/断线恢复/解绑，真实本机隔离 Mosquitto telemetry/online。
- 离线测试证据见 test-results.txt；物理真机、正式平台签名安装/完整历史等尚未验收；正式镜像未发布，未提交市场。
