# 镜像同步用：一次性 psql 运维 Pod（RUNBOOK 第 6、9 步）的客户端镜像，只用里面的 psql。
# postgres:16 多架构索引 digest（2026-12-01 本机已拉取镜像的 RepoDigests，服务端版本 16.15）。
FROM postgres@sha256:f9a7b9ebf6f56201f949db745e47bc423c0f0f8294bafe991cc10bf74b029657
