package model

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
)

// Price scopes describe possible paths, never the winner of a request. In
// particular, registering a provider does not bind a channel to its prices.
type priceScope struct {
	ordinary  priceBindings
	providers map[string]*priceBindings
	declared  string
	plugins   []*jsplugin.LoadedPlugin
}

type priceBindings struct {
	ids    []int
	groups []string
}

func (b *priceBindings) add(a AbilityWithChannel) {
	if !slices.Contains(b.ids, a.ChannelId) {
		b.ids = append(b.ids, a.ChannelId)
	}
	if !slices.Contains(b.groups, a.Group) {
		b.groups = append(b.groups, a.Group)
	}
}

func pricingProviders(g *jsplugin.RoutingGeneration, name string) (string, []*jsplugin.LoadedPlugin) {
	declared, ok := g.CanonicalModel(name)
	if !ok {
		if target, found := ResolveTaskModelAlias(g, name); found && target.Declared != "" {
			declared = target.Declared
		} else {
			return name, nil
		}
	}
	return declared, g.PluginsByModel(declared)
}

// ChannelServesTaskPlugin applies the same binding rule to a live endpoint
// candidate and to the channel metadata read alongside enabled abilities.
func ChannelServesTaskPlugin(channelType int, setting dto.ChannelSettings, plugin *jsplugin.LoadedPlugin) bool {
	if channelType == constant.ChannelTypeTaskPlugin || channelType == constant.ChannelTypeNewAPI {
		return setting.BindsTaskPlugin(plugin.Meta.Key)
	}
	return slices.Contains(plugin.Meta.ChannelTypes, channelType)
}

func pricingScopes(g *jsplugin.RoutingGeneration, abilities []AbilityWithChannel) map[string]*priceScope {
	scopes := make(map[string]*priceScope)
	settings := make(map[int]dto.ChannelSettings)
	routeToggles := make(map[int]map[string]bool)
	for _, a := range abilities {
		scope := scopes[a.Model]
		if scope == nil {
			declared, providers := pricingProviders(g, a.Model)
			scope = &priceScope{declared: declared, plugins: providers, providers: make(map[string]*priceBindings, len(providers))}
			for _, p := range providers {
				scope.providers[p.Meta.Key] = &priceBindings{}
			}
			scopes[a.Model] = scope
		}
		setting, loaded := settings[a.ChannelId]
		if !loaded && a.TaskSetting != nil && *a.TaskSetting != "" {
			if err := common.UnmarshalJsonStr(*a.TaskSetting, &setting); err != nil {
				common.SysLog(common.LogText("failed to unmarshal setting: channel_id=%d, error=%v", a.ChannelId, err))
				continue
			}
			if a.PluginSettings != nil && *a.PluginSettings != "" {
				var other dto.ChannelOtherSettings
				if err := common.UnmarshalJsonStr(*a.PluginSettings, &other); err != nil {
					common.SysLog(common.LogText("failed to unmarshal setting: channel_id=%d, error=%v", a.ChannelId, err))
					continue
				}
				routeToggles[a.ChannelId] = other.PluginRoutes
			}
			settings[a.ChannelId] = setting
		}
		claimed, relays := false, false
		for _, p := range scope.plugins {
			if !ChannelServesTaskPlugin(a.ChannelType, setting, p) {
				continue
			}
			claimed = true
			relays = relays || len(jsplugin.ModelRelayRoutes(p.Meta, routeToggles[a.ChannelId], a.Model, scope.declared)) > 0
			scope.providers[p.Meta.Key].add(a)
		}
		if !claimed && a.ChannelType == constant.ChannelTypeTaskPlugin {
			if p, ok := g.Get(setting.TaskPluginKey); ok {
				relays = len(jsplugin.ModelRelayRoutes(p.Meta, routeToggles[a.ChannelId], a.Model, scope.declared)) > 0
			}
		}
		if relays || (!claimed && a.ChannelType != constant.ChannelTypeTaskPlugin) {
			scope.ordinary.add(a)
		}
	}
	return scopes
}

// PricedTaskModels only returns entries for models that can use task pricing.
// Scope the bindings to the request's groups before combining providers.
func PricedTaskModels(names, groups []string, pinnedID int) (map[string]bool, error) {
	g := jsplugin.DefaultRegistry.Generation()
	priced := make(map[string]bool)
	if len(groups) == 0 || len(g.Plugins()) == 0 {
		return priced, nil
	}
	var tasks []string
	for _, name := range names {
		if _, providers := pricingProviders(g, name); len(providers) > 0 {
			tasks = append(tasks, name)
			priced[name] = false
		}
	}
	if len(tasks) == 0 {
		return priced, nil
	}
	abilities, err := enabledPricingAbilities(tasks, groups)
	if err != nil {
		return nil, err
	}
	if pinnedID != 0 {
		abilities = slices.DeleteFunc(abilities, func(a AbilityWithChannel) bool { return a.ChannelId != pinnedID })
	}
	for name, scope := range pricingScopes(g, abilities) {
		if len(scope.plugins) == 0 {
			continue
		}
		if len(scope.ordinary.ids) > 0 && billing_setting.CurrentPrice(name, "").Ordinary() {
			priced[name] = true
			continue
		}
		for _, p := range scope.plugins {
			if len(scope.providers[p.Meta.Key].ids) > 0 && ProviderTaskPriced(p, name, scope.declared) {
				priced[name] = true
				break
			}
		}
	}
	return priced, nil
}

// ProviderTaskPriced checks a single executing provider, without borrowing a price from another group.
func ProviderTaskPriced(p *jsplugin.LoadedPlugin, name, mapped string) bool {
	relays := p.Meta.RelaysModel(name)
	price := billing_setting.ResolveTaskPrice(p.Meta.Key, name, mapped, relays)
	schema, _ := p.Meta.UsageForModels(mapped, name)
	return price.Issue(relays, schema) == ""
}
