-- 01：建 New API 账号、网关只读账号、New API 自己的库。
-- 在哪跑：隔离区 PolarDB PG 16（vendor-iso-pg），连 postgres 库。
-- 谁跑：执行人，用 PolarDB 高权限账号（控制台「账号管理」建的那个）。
-- 时机：部署 New API 之前。
-- 密码：两处占位由执行人现场生成（建议 32 位以上随机串），不写进任何文件和工单；
--       生成后直接写进 k8s Secret（见 RUNBOOK 第 5 步），SQL 历史里不要留明文。
--       用 psql 时更稳的做法：把 PASSWORD 子句删掉，建完角色后执行 \password vendor_newapi 交互输入。
--       也可以整段改用控制台「账号管理 → 创建账号（普通账号）」和「数据库管理 → 创建数据库（所有者选 vendor_newapi）」。

-- New API 运行账号：是本库 owner，New API 启动时 AutoMigrate 建表、加列都靠它。
CREATE ROLE vendor_newapi LOGIN PASSWORD '<由执行人生成，存入 Secret>' CONNECTION LIMIT 60;

-- 网关只读账号：今晚网关不读，先建好；只给 CONNECT，表级授权见 03。
-- 夜A 推荐去掉它的 PASSWORD 子句（没有密码就登录不了），网关接入那天再 \password vendor_gateway_ro。
CREATE ROLE vendor_gateway_ro LOGIN PASSWORD '<由执行人生成，存入 Secret>' CONNECTION LIMIT 30;

-- PG16 起，非超级用户要把库建成别人所有，得能 SET ROLE 到那个角色。
-- 高权限账号建角色时自动拿到 ADMIN OPTION，可以把成员关系授给自己。
GRANT vendor_newapi TO CURRENT_USER WITH SET TRUE;

CREATE DATABASE vendor_newapi OWNER vendor_newapi ENCODING 'UTF8';

-- 默认 PUBLIC 可以连任何库，收回；只放行两个账号。
REVOKE ALL ON DATABASE vendor_newapi FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE vendor_newapi TO vendor_newapi;
GRANT CONNECT ON DATABASE vendor_newapi TO vendor_gateway_ro;

-- 用完收回高权限账号对 vendor_newapi 的成员关系（不影响库的 owner）。
REVOKE vendor_newapi FROM CURRENT_USER;
