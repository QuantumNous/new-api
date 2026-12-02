-- 91：以网关账号的视角核对行级策略。90 通过后执行。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 gateway_pool 登录（只读，不写 key_stats）。
-- 期望：平台渠道（supplier_id = 0）一行都看不到；能看到的都是非候补的供应商渠道。
-- 不引用 pool_standby：行级策略已按它过滤，这里核对的就是策略本身（12-02 晚起网关读得到这一列，引用也不报错）。
-- 渠道表还没有数据时两个数都是 0，也算通过；A5 加了我方 key 之后再跑一次，supplier_rows 应大于 0。

SELECT count(*) FILTER (WHERE supplier_id = 0) AS platform_rows_visible_expect_0,
       count(*) FILTER (WHERE supplier_id > 0) AS supplier_rows
  FROM channels;

-- 12-02 配额组：网关能读 quota_groups、quota_group_limits、group_stats（表还空时都是 0，也算通过）。
SELECT count(id) AS quota_groups_visible FROM quota_groups;
SELECT count(*) AS quota_group_limits_visible FROM quota_group_limits;
SELECT count(*) AS group_stats_visible FROM group_stats;
SELECT count(*) FILTER (WHERE quota_group_id > 0) AS keys_in_groups FROM channels;
