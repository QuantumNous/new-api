package rediscluster

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// InstallFastCodecs registers reflection-free hash codecs for hot-path structs
// (*model.UserBase and *model.Token) on common.FastRedisHSetObj / FastRedisHGetObj.
func InstallFastCodecs() func() {
	prevSet := common.FastRedisHSetObj
	prevGet := common.FastRedisHGetObj
	common.FastRedisHSetObj = fastHSetObj
	common.FastRedisHGetObj = fastHGetObj
	return func() {
		common.FastRedisHSetObj = prevSet
		common.FastRedisHGetObj = prevGet
	}
}

func fastHSetObj(key string, obj any, expiration time.Duration) (bool, error) {
	if common.RDB == nil {
		return false, nil
	}
	var fields map[string]any
	switch v := obj.(type) {
	case *model.UserBase:
		if v == nil {
			return false, nil
		}
		fields = encodeUserBase(v)
	case *model.Token:
		if v == nil {
			return false, nil
		}
		fields = encodeToken(v)
	default:
		return false, nil
	}

	ctx := context.Background()
	txn := common.RDB.TxPipeline()
	txn.HSet(ctx, key, fields)
	if expiration > 0 {
		txn.Expire(ctx, key, expiration)
	}
	if _, err := txn.Exec(ctx); err != nil {
		return true, fmt.Errorf("failed to execute transaction: %w", err)
	}
	return true, nil
}

func fastHGetObj(key string, obj any) (bool, error) {
	if common.RDB == nil {
		return false, nil
	}
	switch v := obj.(type) {
	case *model.UserBase:
		if v == nil {
			return false, nil
		}
		result, err := common.RDB.HGetAll(context.Background(), key).Result()
		if err != nil {
			return true, fmt.Errorf("failed to load hash from Redis: %w", err)
		}
		if len(result) == 0 {
			return true, fmt.Errorf("key %s not found in Redis", key)
		}
		return true, decodeUserBase(result, v)
	case *model.Token:
		if v == nil {
			return false, nil
		}
		result, err := common.RDB.HGetAll(context.Background(), key).Result()
		if err != nil {
			return true, fmt.Errorf("failed to load hash from Redis: %w", err)
		}
		if len(result) == 0 {
			return true, fmt.Errorf("key %s not found in Redis", key)
		}
		return true, decodeToken(result, v)
	default:
		return false, nil
	}
}

func encodeUserBase(u *model.UserBase) map[string]any {
	return map[string]any{
		"Id":             strconv.Itoa(u.Id),
		"Group":          u.Group,
		"Email":          u.Email,
		"Quota":          strconv.Itoa(u.Quota),
		"Status":         strconv.Itoa(u.Status),
		"Role":           strconv.Itoa(u.Role),
		"Username":       u.Username,
		"Setting":        u.Setting,
		"AuthVersion":    strconv.FormatInt(u.AuthVersion, 10),
		"CacheSchema":    strconv.Itoa(u.CacheSchema),
		"CacheExpiresAt": strconv.FormatInt(u.CacheExpiresAt, 10),
		"CacheMAC":       u.CacheMAC,
	}
}

func decodeUserBase(m map[string]string, u *model.UserBase) error {
	var err error
	if v, ok := m["Id"]; ok {
		if u.Id, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Id: %w", err)
		}
	}
	if v, ok := m["Group"]; ok {
		u.Group = v
	}
	if v, ok := m["Email"]; ok {
		u.Email = v
	}
	if v, ok := m["Quota"]; ok {
		if u.Quota, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Quota: %w", err)
		}
	}
	if v, ok := m["Status"]; ok {
		if u.Status, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Status: %w", err)
		}
	}
	if v, ok := m["Role"]; ok {
		if u.Role, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Role: %w", err)
		}
	}
	if v, ok := m["Username"]; ok {
		u.Username = v
	}
	if v, ok := m["Setting"]; ok {
		u.Setting = v
	}
	if v, ok := m["AuthVersion"]; ok {
		if u.AuthVersion, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field AuthVersion: %w", err)
		}
	}
	if v, ok := m["CacheSchema"]; ok {
		if u.CacheSchema, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field CacheSchema: %w", err)
		}
	}
	if v, ok := m["CacheExpiresAt"]; ok {
		if u.CacheExpiresAt, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field CacheExpiresAt: %w", err)
		}
	}
	if v, ok := m["CacheMAC"]; ok {
		u.CacheMAC = v
	}
	return nil
}

func encodeToken(t *model.Token) map[string]any {
	allowIps := ""
	if t.AllowIps != nil {
		allowIps = *t.AllowIps
	}
	return map[string]any{
		"Id":                  strconv.Itoa(t.Id),
		"UserId":              strconv.Itoa(t.UserId),
		"Key":                 t.Key,
		"Status":              strconv.Itoa(t.Status),
		"Name":                t.Name,
		"CreatedTime":         strconv.FormatInt(t.CreatedTime, 10),
		"AccessedTime":        strconv.FormatInt(t.AccessedTime, 10),
		"ExpiredTime":         strconv.FormatInt(t.ExpiredTime, 10),
		"RemainQuota":         strconv.Itoa(t.RemainQuota),
		"UnlimitedQuota":      strconv.FormatBool(t.UnlimitedQuota),
		"ModelLimitsEnabled":  strconv.FormatBool(t.ModelLimitsEnabled),
		"ModelLimits":         t.ModelLimits,
		"AllowIps":            allowIps,
		"UsedQuota":           strconv.Itoa(t.UsedQuota),
		"Group":               t.Group,
		"CrossGroupRetry":     strconv.FormatBool(t.CrossGroupRetry),
		"AutoGroups":          t.AutoGroups,
		"AllowUserQuotaQuery": strconv.FormatBool(t.AllowUserQuotaQuery),
		"CacheExpiresAt":      strconv.FormatInt(t.CacheExpiresAt, 10),
		"CacheMAC":            t.CacheMAC,
	}
}

func decodeToken(m map[string]string, t *model.Token) error {
	var err error
	if v, ok := m["Id"]; ok {
		if t.Id, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Id: %w", err)
		}
	}
	if v, ok := m["UserId"]; ok {
		if t.UserId, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field UserId: %w", err)
		}
	}
	if v, ok := m["Key"]; ok {
		t.Key = v
	}
	if v, ok := m["Status"]; ok {
		if t.Status, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field Status: %w", err)
		}
	}
	if v, ok := m["Name"]; ok {
		t.Name = v
	}
	if v, ok := m["CreatedTime"]; ok {
		if t.CreatedTime, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field CreatedTime: %w", err)
		}
	}
	if v, ok := m["AccessedTime"]; ok {
		if t.AccessedTime, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field AccessedTime: %w", err)
		}
	}
	if v, ok := m["ExpiredTime"]; ok {
		if t.ExpiredTime, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field ExpiredTime: %w", err)
		}
	}
	if v, ok := m["RemainQuota"]; ok {
		if t.RemainQuota, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field RemainQuota: %w", err)
		}
	}
	if v, ok := m["UnlimitedQuota"]; ok {
		if t.UnlimitedQuota, err = strconv.ParseBool(v); err != nil {
			return fmt.Errorf("failed to parse bool field UnlimitedQuota: %w", err)
		}
	}
	if v, ok := m["ModelLimitsEnabled"]; ok {
		if t.ModelLimitsEnabled, err = strconv.ParseBool(v); err != nil {
			return fmt.Errorf("failed to parse bool field ModelLimitsEnabled: %w", err)
		}
	}
	if v, ok := m["ModelLimits"]; ok {
		t.ModelLimits = v
	}
	if v, ok := m["AllowIps"]; ok && v != "" {
		s := v
		t.AllowIps = &s
	}
	if v, ok := m["UsedQuota"]; ok {
		if t.UsedQuota, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("failed to parse int field UsedQuota: %w", err)
		}
	}
	if v, ok := m["Group"]; ok {
		t.Group = v
	}
	if v, ok := m["CrossGroupRetry"]; ok {
		if t.CrossGroupRetry, err = strconv.ParseBool(v); err != nil {
			return fmt.Errorf("failed to parse bool field CrossGroupRetry: %w", err)
		}
	}
	if v, ok := m["AutoGroups"]; ok {
		t.AutoGroups = v
	}
	if v, ok := m["AllowUserQuotaQuery"]; ok {
		if t.AllowUserQuotaQuery, err = strconv.ParseBool(v); err != nil {
			return fmt.Errorf("failed to parse bool field AllowUserQuotaQuery: %w", err)
		}
	}
	if v, ok := m["CacheExpiresAt"]; ok {
		if t.CacheExpiresAt, err = strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("failed to parse int field CacheExpiresAt: %w", err)
		}
	}
	if v, ok := m["CacheMAC"]; ok {
		t.CacheMAC = v
	}
	return nil
}
