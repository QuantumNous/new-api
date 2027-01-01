package jsplugin

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pluginkit"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pluginkit owns the plugin contract's copies of these host values; they
// must not drift from new-api's.
func TestPluginkitConstantsMatchHost(t *testing.T) {
	assert.Equal(t, constant.ChannelTypeNewAPI, pluginkit.ChannelTypeNewAPI)
	assert.Equal(t, constant.ChannelTypeTaskPlugin, pluginkit.ChannelTypeTaskPlugin)
	assert.Equal(t, relaycommon.MaxTaskDurationSeconds, pluginkit.MaxUsageSeconds)
	assert.Equal(t, common.MaxQuota, pluginkit.MaxUsageQuota)
}

func TestEngineConsoleLogUsesDebugLoggerAndRequestContext(t *testing.T) {
	previousDebug := common.DebugEnabled
	common.DebugEnabled = false
	t.Cleanup(func() { common.DebugEnabled = previousDebug })

	var output bytes.Buffer
	common.LogWriterMu.Lock()
	previousWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &output
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previousWriter
		common.LogWriterMu.Unlock()
	})

	plugin, err := CompilePlugin(`
export const meta = {
  apiVersion: 1,
  key: "console-debug",
  name: "Console debug",
  version: "1.2.3",
  author: {name: "Test"},
  models: ["debug-model"],
  fetchMode: "per_task",
};
export function run(label) {
  console.log("checkpoint", label);
  return true;
}
export function buildSubmitRequest() { return {url: "https://example.com"}; }
export function parseSubmitResponse() { return {taskId: "one"}; }
export function buildQueryRequest() { return {url: "https://example.com"}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
`, Options{})
	require.NoError(t, err)
	engine := plugin.Engine

	disabledContext := context.WithValue(context.Background(), common.RequestIdKey, "plugin-console-disabled")
	_, err = engine.Call(disabledContext, "run", "disabled")
	require.NoError(t, err)
	assert.Empty(t, output.String())

	common.DebugEnabled = true
	contextA := context.WithValue(context.Background(), common.RequestIdKey, "plugin-console-request-a")
	_, err = engine.Call(contextA, "run", "context-a")
	require.NoError(t, err)
	logA := output.String()
	output.Reset()

	contextB := context.WithValue(context.Background(), common.RequestIdKey, "plugin-console-request-b")
	_, err = engine.Call(contextB, "run", "context-b")
	require.NoError(t, err)
	logB := output.String()
	output.Reset()

	_, err = engine.Call(context.Background(), "run", "background")
	require.NoError(t, err)
	logBackground := output.String()

	assert.Contains(t, logA, "plugin-console-request-a")
	assert.NotContains(t, logA, "plugin-console-request-b")
	assert.Contains(t, logA, "task_plugin subsystem=runtime event=console")
	assert.Contains(t, logA, "[plugin:console-debug@1.2.3] checkpoint context-a")
	assert.NotContains(t, logA, "disabled")

	assert.Contains(t, logB, "plugin-console-request-b")
	assert.NotContains(t, logB, "plugin-console-request-a")
	assert.Contains(t, logB, "[plugin:console-debug@1.2.3] checkpoint context-b")

	assert.Contains(t, logBackground, "| SYSTEM |")
	assert.NotContains(t, logBackground, "plugin-console-request-a")
	assert.NotContains(t, logBackground, "plugin-console-request-b")
	assert.Contains(t, logBackground, "[plugin:console-debug@1.2.3] checkpoint background")
}

func TestEngineMemoryLimitFollowsSetting(t *testing.T) {
	previous := constant.PluginMemoryLimitMB
	t.Cleanup(func() { constant.PluginMemoryLimitMB = previous })
	// Many small objects: past the limit the runtime stops the call, where a
	// single large ArrayBuffer would throw a RangeError instead.
	const source = `export function run(n) { const keep = []; for (let i = 0; i < n; i++) keep.push({i}); return keep.length; }`

	constant.PluginMemoryLimitMB = 8
	limited, err := Compile(source, Options{Key: "memory", Version: "1", Concurrency: 1})
	require.NoError(t, err)
	_, err = limited.Call(t.Context(), "run", 400_000)
	require.ErrorIs(t, err, moejs.ErrMemoryLimit)

	constant.PluginMemoryLimitMB = 0
	unlimited, err := Compile(source, Options{Key: "memory", Version: "1", Concurrency: 1})
	require.NoError(t, err)
	value, err := unlimited.Call(t.Context(), "run", 400_000)
	require.NoError(t, err, "0 means no limit")
	assert.Equal(t, int64(400_000), value)
}

func TestEngineLimitsFollowSettingsAfterCompile(t *testing.T) {
	prevConcurrency := constant.PluginConcurrency
	prevMaxParked := constant.PluginMaxParked
	prevIdlePool := constant.PluginIdlePoolSize
	t.Cleanup(func() {
		constant.PluginConcurrency = prevConcurrency
		constant.PluginMaxParked = prevMaxParked
		constant.PluginIdlePoolSize = prevIdlePool
	})

	// Compile before host env settings are loaded, as embedded built-in plugins
	// do in init() before common.InitEnv().
	var initialized atomic.Int64
	entered := make(chan struct{}, 4)
	releaseNow := make(chan struct{})
	engine, err := Compile(`
console.log("init");
export function slow() { utils.unixNow(); return 1; }
export function fetchOnce() { return utils.fetch({url: "https://api.example/slow"}).status; }
export function plain() { return 42; }
`, Options{
		Key:     "host-limits",
		Version: "1",
		Log:     func(string) { initialized.Add(1) },
		Now: func() time.Time {
			entered <- struct{}{}
			<-releaseNow
			return time.Unix(1, 0)
		},
	})
	require.NoError(t, err)

	constant.PluginConcurrency = 2
	constant.PluginMaxParked = 3
	constant.PluginIdlePoolSize = 1

	// Concurrency setting caps active JS calls at 2 even though engine was
	// compiled before PluginConcurrency was set.
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, callErr := engine.Call(t.Context(), "slow")
			assert.NoError(t, callErr)
		})
	}
	for range 2 {
		<-entered
	}
	_, err = engine.CallPathWithAdmissionTimeout(t.Context(), time.Nanosecond, "plain", nil)
	require.ErrorIs(t, err, ErrCallAdmissionTimeout)
	close(releaseNow)
	wg.Wait()

	// IdlePoolSize = 1 retained only one of the two runtimes; running 2
	// concurrent calls again must initialize one new runtime.
	assert.Equal(t, int64(2), initialized.Load())
	releaseNow = make(chan struct{})
	for range 2 {
		wg.Go(func() {
			_, callErr := engine.Call(t.Context(), "slow")
			assert.NoError(t, callErr)
		})
	}
	for range 2 {
		<-entered
	}
	close(releaseNow)
	wg.Wait()
	assert.Equal(t, int64(3), initialized.Load())

	// MaxParked = 3 lets 3 fetches park concurrently while both JS slots stay
	// free; 2 more fetches fill the 2 JS slots and block a 6th call.
	fetchEntered := make(chan struct{}, 5)
	fetchRelease := make(chan struct{})
	fetchCtx := WithFetcher(t.Context(), func(context.Context, FetchRequest) (FetchResponse, error) {
		fetchEntered <- struct{}{}
		<-fetchRelease
		return FetchResponse{Status: http.StatusOK}, nil
	})
	var fetchWG sync.WaitGroup
	for range 3 {
		fetchWG.Go(func() {
			_, callErr := engine.Call(fetchCtx, "fetchOnce")
			assert.NoError(t, callErr)
		})
	}
	for range 3 {
		<-fetchEntered
	}

	releaseNow = make(chan struct{})
	for range 2 {
		wg.Go(func() {
			_, callErr := engine.Call(t.Context(), "slow")
			assert.NoError(t, callErr)
		})
	}
	for range 2 {
		<-entered
	}
	close(releaseNow)
	wg.Wait()

	for range 2 {
		fetchWG.Go(func() {
			_, callErr := engine.Call(fetchCtx, "fetchOnce")
			assert.NoError(t, callErr)
		})
	}
	for range 2 {
		<-fetchEntered
	}
	_, err = engine.CallPathWithAdmissionTimeout(t.Context(), time.Nanosecond, "plain", nil)
	require.ErrorIs(t, err, ErrCallAdmissionTimeout)

	close(fetchRelease)
	fetchWG.Wait()
	value, err := engine.Call(t.Context(), "plain")
	require.NoError(t, err)
	assert.Equal(t, int64(42), value)
}
