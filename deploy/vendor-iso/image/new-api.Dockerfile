# 镜像同步用：把上游原版镜像按 digest 原样转存到 ACR，不加任何层。
# calciumion/new-api:v1.0.0-rc.52 的多架构索引 digest（2026-12-01 从 Docker Hub 实拉核对，
# 与上游发布流水线 QuantumNous/new-api run 46042739742 推送日志一致）。
# 在 linux/amd64 构建机上构建时取索引里的 amd64 子镜像。
FROM calciumion/new-api@sha256:3015ce453f9a0cc1b4f332e145b5006a813f0b9a03e7c7573fde9a6ae528f015
