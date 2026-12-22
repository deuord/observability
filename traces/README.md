# traces（尚未开始）

计划：给 `logs` 里同一个 Go 示例服务接入 OTel Traces SDK，用真实 span context 替换当前的随机 `trace_id`，经 Alloy 转发到 Tempo，在 Grafana 中从日志的 `trace_id` 一键跳转到完整链路。

当前尚无代码；等 logs 部分稳定后再开工。
