package model

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
)

type PricingPluginVariant struct {
	// Nil keeps the model's groups. An empty slice means no enabled binding.
	EnableGroups         []string                             `json:"enable_groups,omitempty"`
	PluginKey            string                               `json:"plugin_key"`
	PluginName           string                               `json:"plugin_name"`
	Icon                 string                               `json:"icon,omitempty"`
	BillingExpr          string                               `json:"billing_expr"`
	BillingMode          string                               `json:"billing_mode"`
	BillingUsageSchema   map[string]jsplugin.UsageFieldSchema `json:"billing_usage_schema"`
	BillingUsageExamples []jsplugin.UsageExample              `json:"billing_usage_examples,omitempty"`
}

type Pricing struct {
	// Usage logs may refer to a provider that no longer offers a price.
	BillingPluginUsageSchemas map[string]map[string]jsplugin.UsageFieldSchema `json:"billing_plugin_usage_schemas,omitempty"`

	BillingPluginVariants  []PricingPluginVariant               `json:"billing_plugin_variants,omitempty"`
	ModelName              string                               `json:"model_name"`
	Description            string                               `json:"description,omitempty"`
	Icon                   string                               `json:"icon,omitempty"`
	Tags                   string                               `json:"tags,omitempty"`
	VendorID               int                                  `json:"vendor_id,omitempty"`
	QuotaType              int                                  `json:"quota_type"`
	ModelRatio             float64                              `json:"model_ratio"`
	ModelPrice             float64                              `json:"model_price"`
	OwnerBy                string                               `json:"owner_by"`
	CompletionRatio        float64                              `json:"completion_ratio"`
	CacheRatio             *float64                             `json:"cache_ratio,omitempty"`
	CreateCacheRatio       *float64                             `json:"create_cache_ratio,omitempty"`
	ImageRatio             *float64                             `json:"image_ratio,omitempty"`
	AudioRatio             *float64                             `json:"audio_ratio,omitempty"`
	AudioCompletionRatio   *float64                             `json:"audio_completion_ratio,omitempty"`
	EnableGroup            []string                             `json:"enable_groups"`
	SupportedEndpointTypes []constant.EndpointType              `json:"supported_endpoint_types"`
	BillingMode            string                               `json:"billing_mode,omitempty"`
	BillingExpr            string                               `json:"billing_expr,omitempty"`
	BillingUsageSchema     map[string]jsplugin.UsageFieldSchema `json:"billing_usage_schema,omitempty"`
	BillingUsageExamples   []jsplugin.UsageExample              `json:"billing_usage_examples,omitempty"`
	PricingVersion         string                               `json:"pricing_version,omitempty"`
	// OrdinaryPricing reports that requests outside the plugin variants still
	// pay the model-level price: chat requests to a plugin relaying the model,
	// or requests to ordinary channels.
	OrdinaryPricing       bool     `json:"ordinary_pricing,omitempty"`
	OrdinaryPricingGroups []string `json:"ordinary_pricing_groups,omitempty"`
	PriceUnavailable      bool     `json:"price_unavailable,omitempty"`
}

type PricingVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

var (
	pricingMap           []Pricing
	pricingMetadata      []Model
	vendorsList          []PricingVendor
	supportedEndpointMap map[string]common.EndpointInfo
	lastGetPricingTime   time.Time
	updatePricingLock    sync.Mutex

	// 缓存映射：模型名 -> 启用分组 / 计费类型
	modelEnableGroups     = make(map[string][]string)
	modelQuotaTypeMap     = make(map[string]int)
	modelEnableGroupsLock = sync.RWMutex{}
)

var (
	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	modelSupportEndpointsLock = sync.RWMutex{}
)

// PricingSnapshot holds read-only slices from the same catalog refresh.
// Invalidation replaces the slices, so readers can use them after unlocking.
type PricingSnapshot struct {
	Pricing  []Pricing
	Vendors  []PricingVendor
	metadata []Model
}

func GetPricingSnapshot() PricingSnapshot {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	if time.Since(lastGetPricingTime) > time.Minute || len(pricingMap) == 0 {
		modelSupportEndpointsLock.Lock()
		defer modelSupportEndpointsLock.Unlock()
		updatePricing()
	}
	return PricingSnapshot{Pricing: pricingMap, Vendors: vendorsList, metadata: pricingMetadata}
}

func GetPricing() []Pricing {
	return GetPricingSnapshot().Pricing
}

func InvalidatePricingCache() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	pricingMap = nil
	pricingMetadata = nil
	vendorsList = nil
	lastGetPricingTime = time.Time{}
}

// GetVendors 返回当前定价接口使用到的供应商信息
func GetVendors() []PricingVendor {
	return GetPricingSnapshot().Vendors
}

// ResolveModelVendors applies the catalog rules even when a model is hidden
// or has no enabled channel. Default vendors stay local to this lookup.
func (s PricingSnapshot) ResolveModelVendors(names []string) map[string]*Vendor {
	if len(names) == 0 {
		return nil
	}

	byID := make(map[int]*Vendor, len(s.Vendors))
	for _, v := range s.Vendors {
		byID[v.ID] = &Vendor{Id: v.ID, Name: v.Name, Icon: v.Icon}
	}
	resolved := resolveModelMetadata(s.metadata, names)
	initDefaultVendorMapping(resolved, byID, names)

	result := make(map[string]*Vendor, len(names))
	for _, name := range names {
		if vendor := byID[resolved[name].VendorID]; vendor != nil {
			result[name] = vendor
		}
	}
	return result
}

func GetModelSupportEndpointTypes(model string) []constant.EndpointType {
	if model == "" {
		return make([]constant.EndpointType, 0)
	}
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	if endpoints, ok := modelSupportEndpointTypes[model]; ok {
		return endpoints
	}
	return make([]constant.EndpointType, 0)
}

func getPricingEndpointTypesForAbility(ability AbilityWithChannel, advancedCustomConfigs map[int]*dto.AdvancedCustomConfig) []constant.EndpointType {
	if !pricingUsesRelayRoutes(ability.ChannelType) {
		return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
	}
	if config := advancedCustomConfigs[ability.ChannelId]; config != nil {
		endpoints := config.SupportedEndpointTypesForModel(ability.Model)
		// A task plugin channel also serves the task models of its plugin,
		// which its relay routes may leave out.
		if len(endpoints) > 0 || ability.ChannelType == constant.ChannelTypeAdvancedCustom {
			return endpoints
		}
	}
	return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
}

// A plugin's task protocols can be absent from its relay routes. Show only
// model-specific relays alongside an explicitly declared task protocol.
func (scope *priceScope) pluginEndpointTypes(a AbilityWithChannel, config *dto.AdvancedCustomConfig, fallback []constant.EndpointType) []constant.EndpointType {
	var endpoints []constant.EndpointType
	claimed := false
	for _, p := range scope.plugins {
		if !slices.Contains(scope.providers[p.Meta.Key].ids, a.ChannelId) {
			continue
		}
		_, explicit := jsplugin.TaskModelBinding(p.Meta, scope.declared)
		if !explicit {
			continue
		}
		claimed = true
		for _, claim := range p.Meta.Protocols {
			if len(claim.Models) > 0 && !slices.Contains(claim.Models, scope.declared) {
				continue
			}
			switch claim.Name {
			case jsplugin.ProtocolOpenAIImage:
				endpoints = append(endpoints, constant.EndpointTypeImageGeneration)
			case "openai_video":
				endpoints = append(endpoints, constant.EndpointTypeOpenAIVideo)
			case "openai_responses":
				endpoints = append(endpoints, constant.EndpointTypeOpenAIResponse)
			}
		}
	}
	if !claimed {
		return fallback
	}
	if config != nil && slices.Contains(scope.ordinary.ids, a.ChannelId) {
		for _, route := range config.Routes {
			if len(route.Models) > 0 {
				routes := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{route}}
				endpoints = append(endpoints, routes.SupportedEndpointTypesForModel(a.Model)...)
			}
		}
	}
	return endpoints
}

// pricingUsesRelayRoutes reports a channel type whose endpoints come from its
// relay routes: Advanced Custom settings, or a task plugin's meta.relay.
func pricingUsesRelayRoutes(channelType int) bool {
	return channelType == constant.ChannelTypeAdvancedCustom || channelType == constant.ChannelTypeTaskPlugin
}

// loadPricingAdvancedCustomConfigs runs inside updatePricing while
// updatePricingLock is held, and nests channelSyncLock.RLock. This defines the
// global lock order updatePricingLock -> channelSyncLock: any code path holding
// channelSyncLock must release it before touching the pricing cache (see
// InitChannelCache / CacheUpdateChannel), otherwise it deadlocks.
// The returned configs are pointers shared with the channel cache; they are
// replaced wholesale on update and never mutated in place, so reading them after
// RUnlock is safe.
func loadPricingAdvancedCustomConfigs(enableAbilities []AbilityWithChannel) map[int]*dto.AdvancedCustomConfig {
	channelIDs := make([]int, 0)
	seen := make(map[int]struct{})
	for _, ability := range enableAbilities {
		if !pricingUsesRelayRoutes(ability.ChannelType) {
			continue
		}
		if _, exists := seen[ability.ChannelId]; exists {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		channelIDs = append(channelIDs, ability.ChannelId)
	}
	if len(channelIDs) == 0 {
		return nil
	}

	configs := make(map[int]*dto.AdvancedCustomConfig, len(channelIDs))
	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		defer channelSyncLock.RUnlock()
		for _, channelID := range channelIDs {
			if config := channel2advancedCustomConfig[channelID]; config != nil {
				configs[channelID] = config
			} else if channel := channelsIDM[channelID]; channel != nil {
				if config := channelRelayConfig(channel); config != nil {
					configs[channelID] = config
				}
			}
		}
		return configs
	}

	for _, channelID := range channelIDs {
		channel, err := CacheGetChannel(channelID)
		if err != nil {
			common.SysLog(common.LogText("load advanced custom channel settings error: channel_id=%d, error=%v", channelID, err))
			continue
		}
		if config := channelRelayConfig(channel); config != nil {
			configs[channelID] = config
			continue
		}
		if channel.Type != constant.ChannelTypeAdvancedCustom {
			continue
		}
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			configs[channelID] = config
		}
	}
	return configs
}

func appendPricingEndpoint(endpoints []string, endpoint string) []string {
	if endpoint == "" || common.StringsContains(endpoints, endpoint) {
		return endpoints
	}
	return append(endpoints, endpoint)
}

func updatePricing() {
	//modelRatios := common.GetModelRatios()
	enableAbilities, err := GetAllEnableAbilityWithChannels()
	if err != nil {
		common.SysLog(common.LogText("GetAllEnableAbilityWithChannels error: %v", err))
		return
	}
	// 预加载模型元数据与供应商一次，避免循环查询
	var allMeta []Model
	_ = DB.Find(&allMeta).Error
	names := make([]string, 0, len(enableAbilities))
	for _, ability := range enableAbilities {
		names = append(names, ability.Model)
	}
	metaMap := resolveModelMetadata(allMeta, names)

	// 预加载供应商
	var vendors []Vendor
	_ = DB.Find(&vendors).Error
	vendorMap := make(map[int]*Vendor)
	for i := range vendors {
		vendorMap[vendors[i].Id] = &vendors[i]
	}

	// 初始化默认供应商映射
	initDefaultVendorMapping(metaMap, vendorMap, names)
	pricingMetadata = allMeta

	// 构建对前端友好的供应商列表
	vendorsList = make([]PricingVendor, 0, len(vendorMap))
	for _, v := range vendorMap {
		vendorsList = append(vendorsList, PricingVendor{
			ID:          v.Id,
			Name:        v.Name,
			Description: v.Description,
			Icon:        v.Icon,
		})
	}

	modelGroupsMap := make(map[string]*types.Set[string])
	pluginGeneration := jsplugin.DefaultRegistry.Generation()
	scopes := pricingScopes(pluginGeneration, enableAbilities)
	for _, ability := range enableAbilities {
		groups, ok := modelGroupsMap[ability.Model]
		if !ok {
			groups = types.NewSet[string]()
			modelGroupsMap[ability.Model] = groups
		}
		groups.Add(ability.Group)
	}

	//这里使用切片而不是Set，因为一个模型可能支持多个端点类型，并且第一个端点是优先使用端点
	modelSupportEndpointsStr := make(map[string][]string)
	advancedCustomConfigs := loadPricingAdvancedCustomConfigs(enableAbilities)

	// 先根据已有能力填充原生端点
	for _, ability := range enableAbilities {
		endpoints := modelSupportEndpointsStr[ability.Model]
		channelTypes := getPricingEndpointTypesForAbility(ability, advancedCustomConfigs)
		if ability.ChannelType == constant.ChannelTypeTaskPlugin {
			channelTypes = scopes[ability.Model].pluginEndpointTypes(ability, advancedCustomConfigs[ability.ChannelId], channelTypes)
		}
		for _, channelType := range channelTypes {
			if !common.StringsContains(endpoints, string(channelType)) {
				endpoints = append(endpoints, string(channelType))
			}
		}
		modelSupportEndpointsStr[ability.Model] = endpoints
	}

	// 再补充模型自定义端点：若配置有效则追加到已有推断，不再裁剪渠道真实能力
	for modelName, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]any
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			endpoints := modelSupportEndpointsStr[modelName]
			for k, v := range raw {
				switch v.(type) {
				case string, map[string]any:
					endpoints = appendPricingEndpoint(endpoints, k)
				}
			}
			if len(endpoints) > 0 {
				modelSupportEndpointsStr[modelName] = endpoints
			}
		}
	}

	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	for model, endpoints := range modelSupportEndpointsStr {
		supportedEndpoints := make([]constant.EndpointType, 0)
		for _, endpointStr := range endpoints {
			endpointType := constant.EndpointType(endpointStr)
			supportedEndpoints = append(supportedEndpoints, endpointType)
		}
		modelSupportEndpointTypes[model] = supportedEndpoints
	}

	// 构建全局 supportedEndpointMap（默认 + 自定义覆盖）
	supportedEndpointMap = make(map[string]common.EndpointInfo)
	// 1. 默认端点
	for _, endpoints := range modelSupportEndpointTypes {
		for _, et := range endpoints {
			if info, ok := common.GetDefaultEndpointInfo(et); ok {
				if _, exists := supportedEndpointMap[string(et)]; !exists {
					supportedEndpointMap[string(et)] = info
				}
			}
		}
	}
	// 2. 自定义端点（models 表）覆盖默认
	for _, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]any
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					supportedEndpointMap[k] = common.EndpointInfo{Path: val, Method: "POST"}
				case map[string]any:
					ep := common.EndpointInfo{Method: "POST"}
					if p, ok := val["path"].(string); ok {
						ep.Path = p
					}
					if m, ok := val["method"].(string); ok {
						ep.Method = strings.ToUpper(m)
					}
					supportedEndpointMap[k] = ep
				default:
					// ignore unsupported types
				}
			}
		}
	}

	pricingMap = make([]Pricing, 0)
	for model, groups := range modelGroupsMap {
		pricing := Pricing{
			ModelName:              model,
			EnableGroup:            groups.Items(),
			OrdinaryPricingGroups:  scopes[model].ordinary.groups,
			SupportedEndpointTypes: modelSupportEndpointTypes[model],
		}

		// 补充模型元数据（描述、标签、供应商、状态）
		if meta, ok := metaMap[model]; ok {
			// 若模型被禁用(status!=1)，则直接跳过，不返回给前端
			if meta.Status != 1 {
				continue
			}
			pricing.Description = meta.Description
			pricing.Icon = meta.Icon
			pricing.Tags = meta.Tags
			pricing.VendorID = meta.VendorID
		}
		modelPrice, hasOrdinaryPrice := ratio_setting.GetModelPrice(model, false)
		if hasOrdinaryPrice {
			pricing.ModelPrice = modelPrice
			pricing.QuotaType = 1
		} else {
			pricing.ModelRatio, hasOrdinaryPrice, _ = ratio_setting.GetModelRatio(model)
			pricing.CompletionRatio = ratio_setting.GetCompletionRatio(model)
			pricing.QuotaType = 0
		}
		if cacheRatio, ok := ratio_setting.GetCacheRatio(model); ok {
			pricing.CacheRatio = &cacheRatio
		}
		if createCacheRatio, ok := ratio_setting.GetCreateCacheRatio(model); ok {
			pricing.CreateCacheRatio = &createCacheRatio
		}
		if imageRatio, ok := ratio_setting.GetImageRatio(model); ok {
			pricing.ImageRatio = &imageRatio
		}
		if ratio_setting.ContainsAudioRatio(model) {
			audioRatio := ratio_setting.GetAudioRatio(model)
			pricing.AudioRatio = &audioRatio
		}
		if ratio_setting.ContainsAudioCompletionRatio(model) {
			audioCompletionRatio := ratio_setting.GetAudioCompletionRatio(model)
			pricing.AudioCompletionRatio = &audioCompletionRatio
		}
		if billingMode := billing_setting.GetBillingMode(model); billingMode == "tiered_expr" {
			if expr, ok := billing_setting.GetBillingExpr(model); ok && strings.TrimSpace(expr) != "" {
				pricing.BillingMode = billingMode
				pricing.BillingExpr = expr
			}
		} else if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved && target.Declared != "" {
			if tailMode := billing_setting.GetBillingMode(target.Declared); tailMode == "tiered_expr" {
				if expr, ok := billing_setting.GetBillingExpr(target.Declared); ok && strings.TrimSpace(expr) != "" {
					pricing.BillingMode = tailMode
					pricing.BillingExpr = expr
				}
			}
		}
		usageModel := model
		plugin, ok := pluginGeneration.GetByModel(model)
		if !ok {
			if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved {
				plugin, ok = pluginGeneration.Get(target.PluginKey)
				usageModel = target.Declared
			}
		}
		if ok && plugin != nil {
			usageSchema, usageExamples := plugin.Meta.UsageForModel(usageModel)
			pricing.BillingUsageSchema = jsplugin.CloneUsageSchema(usageSchema)
			pricing.BillingUsageExamples = jsplugin.CloneUsageExamples(usageExamples)
		}
		scope := scopes[model]
		providers := scope.plugins
		// Keep the compact model-level display for one compatible task
		// expression or a shared per-call rate. Split the display if channels
		// use different prices, have different usage contracts or lack a rate.
		prices := make([]billing_setting.TaskPrice, len(providers))
		listVariants := len(providers) > 1 && pricing.BillingMode == billing_setting.BillingModeTieredExpr
		for i, provider := range providers {
			relays := provider.Meta.RelaysModel(model)
			price := billing_setting.ResolveTaskPrice(provider.Meta.Key, model, scope.declared, relays)
			prices[i] = price
			bound := len(scope.providers[provider.Meta.Key].ids) > 0
			schema, _ := provider.Meta.UsageForModels(scope.declared, model)
			needsSeparateExpression := price.Tiered && (!bound || len(scope.ordinary.ids) > 0 || price.Issue(relays, schema) != "")
			if price.Source == billing_setting.TaskSourcePlugin || needsSeparateExpression || (bound && (relays || price.Source == "")) {
				listVariants = true
			}
		}
		if !listVariants && len(providers) > 1 {
			// A shared per-call price has no provider rows. Logs still need
			// the units declared by the provider that served each task.
			pricing.BillingPluginUsageSchemas = make(map[string]map[string]jsplugin.UsageFieldSchema, len(providers))
			for _, provider := range providers {
				schema, _ := provider.Meta.UsageForModels(scope.declared, model)
				if schema == nil {
					schema = map[string]jsplugin.UsageFieldSchema{}
				}
				pricing.BillingPluginUsageSchemas[provider.Meta.Key] = jsplugin.CloneUsageSchema(schema)
			}
		}
		if listVariants {
			for i, provider := range providers {
				schema, examples := provider.Meta.UsageForModels(scope.declared, model)
				if schema == nil {
					schema = map[string]jsplugin.UsageFieldSchema{}
				}
				relaysModel := provider.Meta.RelaysModel(model)
				price := prices[i]
				mode, expression := billing_setting.BillingModeRatio, price.Expression
				if price.Tiered || price.Source == "" {
					mode = billing_setting.BillingModeTieredExpr
				}
				if price.Issue(relaysModel, schema) != "" {
					expression = ""
				}
				groups := append([]string{}, scope.providers[provider.Meta.Key].groups...)
				pricing.BillingPluginVariants = append(pricing.BillingPluginVariants, PricingPluginVariant{
					EnableGroups: groups,
					PluginKey:    provider.Meta.Key, PluginName: provider.Meta.Name, Icon: provider.Meta.Icon,
					BillingExpr: expression, BillingMode: mode,
					BillingUsageSchema: jsplugin.CloneUsageSchema(schema), BillingUsageExamples: jsplugin.CloneUsageExamples(examples),
				})
			}
			pricing.OrdinaryPricing = len(scope.ordinary.ids) > 0 && billing_setting.CurrentPrice(model, "").Ordinary()
		}
		pricingMap = append(pricingMap, pricing)
	}

	// 防止大更新后数据不通用
	if len(pricingMap) > 0 {
		pricingMap[0].PricingVersion = "5a90f2b86c08bd983a9a2e6d66c255f4eaef9c4bc934386d2b6ae84ef0ff1f1f"
	}

	// 刷新缓存映射，供高并发快速查询
	modelEnableGroupsLock.Lock()
	modelEnableGroups = make(map[string][]string)
	modelQuotaTypeMap = make(map[string]int)
	for _, p := range pricingMap {
		modelEnableGroups[p.ModelName] = p.EnableGroup
		modelQuotaTypeMap[p.ModelName] = p.QuotaType
	}
	modelEnableGroupsLock.Unlock()

	lastGetPricingTime = time.Now()
}

// GetSupportedEndpointMap 返回全局端点到路径的映射
func GetSupportedEndpointMap() map[string]common.EndpointInfo {
	return supportedEndpointMap
}
