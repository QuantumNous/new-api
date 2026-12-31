package controller

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/providerplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// ReadPluginResource terminates the native route before task distribution.
// Only the public request and the authorized result reach native hooks.
func ReadPluginResource(c *gin.Context) {
	pinned, ok := common.GetContextKeyType[jsplugin.PinnedRoute](c, jsplugin.ContextKeyPinnedRoute)
	if !ok || pinned.Plugin == nil || pinned.Route.Type != jsplugin.RouteTypeRead || c.Request.Method != http.MethodGet {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	hasBody := c.Request.ContentLength > 0
	if c.Request.ContentLength < 0 && c.Request.Body != nil && c.Request.Body != http.NoBody {
		// A chunked GET can stall before the first byte or the final chunk.
		// A context deadline alone cannot interrupt a socket read.
		rc := http.NewResponseController(c.Writer)
		deadline := time.Now().Add(5 * time.Second)
		if end, ok := c.Request.Context().Deadline(); ok && end.Before(deadline) {
			deadline = end
		}
		if err := rc.SetReadDeadline(deadline); err != nil {
			hasBody = true // Cannot safely probe an unknown-length body.
		} else {
			_, err := io.CopyN(io.Discard, c.Request.Body, 1)
			if err == io.EOF {
				_ = rc.SetReadDeadline(time.Time{})
			}
			if errors.Is(err, os.ErrDeadlineExceeded) {
				c.AbortWithStatusJSON(http.StatusRequestTimeout, gin.H{"code": "request_timeout"})
				return
			}
			hasBody = err != io.EOF
		}
	}
	if hasBody {
		// net/http can drain an unread body even after the handler returns.
		if c.Request.ProtoMajor == 1 {
			c.Header("Connection", "close")
			_ = http.NewResponseController(c.Writer).SetReadDeadline(time.Now())
		}
		c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"code": "invalid_request", "message": "This route requires a bodyless GET"})
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
		return
	}
	route, plugin := pinned.Route, pinned.Plugin
	params := jsplugin.RouteParams(c.Params, route)
	request := map[string]any{
		"method": http.MethodGet, "path": c.Request.URL.Path, "params": params, "query": query,
		"body": map[string]any{"kind": "none"},
	}
	groups, err := getModelListGroups(c)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "server_error"})
		return
	}
	upstream := route.Source == "upstream"
	// A vendor resource is opaque. Model restrictions can be enforced on
	// gateway model lists, but not on arbitrary upstream JSON.
	if upstream && common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		logger.LogWarn(c, common.LogText("plugin read denied: plugin=%s reason=model_limit", plugin.Meta.Key))
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": "permission_denied"})
		return
	}
	pin, pinnedChannel, _ := service.GetChannelConstraints(c).ResolvedPin()
	if pinnedChannel && pin.ChannelId <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"code": "invalid_channel"})
		return
	}
	channels, abilities, err := model.PluginReadChannels(c.Request.Context(), groups.ownerGroups, pin.ChannelId)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "server_error"})
		return
	}
	var policy modelListPolicy
	if !upstream {
		policy = requestModelListPolicy(c)
	}
	candidates, models := pluginReadScope(pinned, params, groups.ownerGroups, channels, abilities, policy)
	if len(candidates) == 0 {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"code": "resource_not_found"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	var input any
	if upstream {
		path, err := plugin.CallBuildReadPath(ctx, route.Build, request)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		input, err = readPluginUpstream(ctx, c, plugin, path, groups.ownerGroups, candidates)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"code": "upstream_error"})
			return
		}
	} else {
		list := make([]any, 0, len(models))
		for _, name := range slices.Sorted(maps.Keys(models)) {
			list = append(list, map[string]any{"id": name, "supportsChat": models[name]})
		}
		input = list
	}
	reply, err := plugin.Engine.CallPath(ctx, "native", []string{route.Render}, request, input)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "render_failed"})
		return
	}
	// A client may send its api-key header on a redirect. Do not let the
	// renderer issue Location headers on these routes.
	wrapper, _ := reply.(map[string]any)
	_, hasStatus := wrapper["__status"]
	_, hasHeaders := wrapper["__headers"]
	if hasStatus && hasHeaders {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "render_failed"})
		return
	}
	if err := middleware.WriteNativeReply(c, http.StatusOK, reply); err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "render_failed"})
	}
}

// pluginReadScope matches the plugin and project before combining public
// model names. A multi-group channel participates in its first group only.
func pluginReadScope(pinned jsplugin.PinnedRoute, params map[string]string, groups []string, channels []model.Channel, abilities map[int][]model.Ability, policy modelListPolicy) (map[string][]*model.Channel, map[string]bool) {
	plugin, route := pinned.Plugin, pinned.Route
	models := make(map[string]bool)
	candidates := make(map[string][]*model.Channel)
	for i := range channels {
		channel := &channels[i]
		var setting dto.ChannelSettings
		var other dto.ChannelOtherSettings
		if channel.Setting == nil || common.UnmarshalJsonStr(*channel.Setting, &setting) != nil || setting.TaskPluginKey != plugin.Meta.Key {
			continue
		}
		if channel.OtherSettings != "" && common.UnmarshalJsonStr(channel.OtherSettings, &other) != nil {
			continue
		}
		if name := route.MatchParam; name != "" {
			var config map[string]any
			if params[name] == "" || common.Unmarshal(plugin.ChannelConfigFor(other.PluginConfig), &config) != nil || config[name] != params[name] {
				continue
			}
		}
		// Recheck membership against the channel snapshot too, in case a
		// channel changed between the ability and channel reads.
		channelGroups := channel.GetGroups()
		channelModels := make(map[string]bool)
		for name := range strings.SplitSeq(channel.Models, ",") {
			channelModels[name] = true
		}
		eligible := make(map[string]bool)
		for _, ability := range abilities[channel.Id] {
			if !slices.Contains(channelGroups, ability.Group) || !channelModels[ability.Model] {
				continue
			}
			eligible[ability.Group] = true
			if route.Source != "models" {
				continue
			}
			priced := policy.acceptUnsetPrice || helper.HasModelBillingConfig(ability.Model)
			served, declared, known := model.ResolveTaskPluginModel(pinned.Generation, ability.Model, plugin.Meta.Models)
			relay := dto.AdvancedCustomConfig{Routes: jsplugin.ModelRelayRoutes(plugin.Meta, other.PluginRoutes, ability.Model, declared)}
			if task, _ := jsplugin.TaskModelBinding(plugin.Meta, declared); known && task && !policy.acceptUnsetPrice {
				priced = (priced && len(relay.Routes) > 0) || model.ProviderTaskPriced(plugin, served, declared)
			}
			if !policy.allows(ability.Model, priced) {
				continue
			}
			_, chat := relay.MatchPathForModel("/v1/chat/completions", ability.Model)
			models[ability.Model] = models[ability.Model] || chat
		}
		for _, group := range groups {
			if eligible[group] {
				candidates[group] = append(candidates[group], channel)
				break
			}
		}
	}
	return candidates, models
}

// readPluginUpstream tries each eligible channel at most once, in Auto
// group order, highest priority first and by weight within a priority.
func readPluginUpstream(ctx context.Context, c *gin.Context, plugin *jsplugin.LoadedPlugin, path string, groups []string, candidates map[string][]*model.Channel) (any, error) {
	attempts := 0
	for _, group := range groups {
		remaining := candidates[group]
		slices.SortFunc(remaining, func(a, b *model.Channel) int {
			return cmp.Compare(b.GetPriority(), a.GetPriority())
		})
		for len(remaining) > 0 && attempts <= common.RetryTimes && ctx.Err() == nil {
			n := 1
			for n < len(remaining) && remaining[n].GetPriority() == remaining[0].GetPriority() {
				n++
			}
			channel, err := model.PickWeightedChannel(remaining[:n])
			if err != nil {
				return nil, err
			}
			index := slices.Index(remaining, channel)
			remaining = slices.Delete(remaining, index, index+1)
			attempts++
			status, raw, err := fetchPluginResource(ctx, plugin, channel, path)
			if err == nil {
				var body any
				if err := common.Unmarshal(raw, &body); err != nil {
					return nil, err
				}
				return map[string]any{"status": status, "body": body}, nil
			}
			logger.LogWarn(c, common.LogText("plugin read failed: plugin=%s channel_id=%d status=%d", plugin.Meta.Key, channel.Id, status))
			if status != 0 && !operation_setting.ShouldRetryByStatusCode(status) {
				return nil, err
			}
		}
		if attempts > 0 && !common.GetContextKeyBool(c, constant.ContextKeyTokenCrossGroupRetry) {
			break
		}
	}
	return nil, errors.New("no plugin channel could serve the read")
}

func fetchPluginResource(ctx context.Context, plugin *jsplugin.LoadedPlugin, candidate *model.Channel, path string) (int, []byte, error) {
	channel, err := candidate.PluginReadSnapshot(ctx)
	if err != nil {
		return 0, nil, err
	}
	base, err := url.Parse(channel.GetBaseURL())
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil || base.Fragment != "" || base.RawQuery != "" {
		return 0, nil, errors.New("read route requires an HTTPS channel base URL")
	}
	line, index, err := service.PluginManagementKey(channel, plugin)
	if err != nil {
		return 0, nil, err
	}
	key, err := service.FreshPluginCredentialLine(ctx, plugin, channel.Id, index, line)
	if err != nil {
		return 0, nil, err
	}
	settings := channel.GetSetting()
	settings.TLSInsecureSkipVerify = false
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return 0, nil, err
	}
	noRedirects := *client
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:          channel.Type,
		ChannelId:            channel.Id,
		ChannelBaseUrl:       channel.GetBaseURL(),
		ChannelIsMultiKey:    channel.ChannelInfo.IsMultiKey,
		ChannelMultiKeyIndex: index,
		ApiKey:               key,
		ChannelSetting:       settings,
		ChannelOtherSettings: channel.GetOtherSettings(),
	}}
	return providerplugin.ReadResource(ctx, plugin, info, path, providerplugin.ManagementClient{
		Override: func(headers http.Header, apiKey string) error {
			return applyFetchModelsHeaderOverrides(channel, apiKey, headers)
		},
		Send: func(req *http.Request) (*http.Response, error) {
			// Both proactive refresh and a 401 retry can obtain credentials
			// from a newer channel row. Check the binding before either send.
			if plugin.HasProviderHook("refresh") || plugin.HasProviderHook("exchangeKey") {
				current, err := channel.PluginReadSnapshot(ctx)
				if err != nil {
					return nil, err
				}
				stored, slot, err := service.PluginManagementKey(current, plugin)
				if err != nil || slot != index || stored != info.ApiKey ||
					lo.FromPtr(current.HeaderOverride) != lo.FromPtr(channel.HeaderOverride) {
					return nil, model.ErrChannelKeyChanged
				}
			}
			return noRedirects.Do(req)
		},
	})
}
