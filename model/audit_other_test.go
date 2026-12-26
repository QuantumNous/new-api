package model

import (
	"encoding/json"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A ClickHouse JSON column reaches AuditOther.Scan as the driver's own value
// type, not as the text the other log databases return.
func TestAuditOtherScanClickHouseJSON(t *testing.T) {
	metadata := chcol.NewJSON()
	metadata.SetValueAtPath("login_method", chcol.NewDynamic("password"))
	metadata.SetValueAtPath("user_agent", "curl/8.5.0")
	metadata.SetValueAtPath("audit_info.method", chcol.NewDynamic("POST"))
	metadata.SetValueAtPath("root_info.page", chcol.NewDynamic(int64(12)))

	var other AuditOther
	require.NoError(t, other.Scan(metadata))
	assert.Equal(t, "password", other.LoginMethod)
	assert.Equal(t, "curl/8.5.0", other.UserAgent)
	require.NotNil(t, other.AuditInfo)
	assert.Equal(t, "POST", other.AuditInfo.Method)
	assert.Equal(t, "12", string(other.RootInfo["page"].(json.RawMessage)))
}

func TestAuditOtherScanClickHouseJSONNull(t *testing.T) {
	var nullJSON *chcol.JSON
	other := AuditOther{LoginMethod: "stale"}
	require.NoError(t, other.Scan(nullJSON))
	assert.Equal(t, AuditOther{}, other)
}
