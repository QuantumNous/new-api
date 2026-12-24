package controller

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

type ModelMappingAction struct {
	Action   string   `json:"action"`
	Alias    string   `json:"alias,omitempty"`
	Target   string   `json:"target,omitempty"`
	Upstream []string `json:"upstream,omitempty"`
	Selected []string `json:"selected,omitempty"`
}

func pendingMappingAliases(s dto.ChannelOtherSettings) map[string]string {
	result := map[string]string{}
	if r := s.UpstreamModelMappingRule; r != nil && r.Enabled {
		for _, name := range s.UpstreamModelUpdateLastDetectedModels {
			if alias := service.DeriveUpstreamModelAlias(name, r); alias != name {
				result[name] = alias
			}
		}
	}
	return result
}

func mappingPassthrough(ch *model.Channel, settings dto.ChannelOtherSettings) bool {
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return true
	}
	var connection dto.ChannelSettings
	if ch.Setting != nil && *ch.Setting != "" && (common.UnmarshalJsonStr(*ch.Setting, &connection) != nil || connection.PassThroughBodyEnabled) {
		return true
	}
	config := settings.AdvancedCustom
	if preset := common.GetAdvancedCustomPreset(ch.Type); preset != nil {
		config = preset
	}
	return config != nil && slices.ContainsFunc(config.Routes, func(r dto.AdvancedCustomRoute) bool { return r.PassThroughBodyEnabled })
}

// Preview runs only against the submitted discovery snapshot. No outbound
// requests, settings repairs, cache updates or writes happen on this path.
func PreviewChannelModelMapping(c *gin.Context) {
	var req struct {
		ChannelID int                           `json:"channel_id"`
		Models    *string                       `json:"models"`
		Mapping   *string                       `json:"model_mapping"`
		Rule      *dto.UpstreamModelMappingRule `json:"rule"`
		Upstream  []string                      `json:"upstream_models"`
		Selected  []string                      `json:"selected"`
		Ignored   []string                      `json:"ignored_models"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Rule == nil || !req.Rule.Enabled {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ch := &model.Channel{}
	if req.ChannelID > 0 {
		var err error
		ch, err = model.GetChannelById(req.ChannelID, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if req.Models != nil {
		ch.Models = *req.Models
	}
	if req.Mapping != nil {
		ch.ModelMapping = req.Mapping
	}
	state, err := ch.ReadModelState()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	settings, err := ch.ReadChannelSettings()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if req.Selected != nil && !reflect.DeepEqual(settings.UpstreamModelMappingRule, req.Rule) {
		common.ApiErrorT(c, "Channel changed. Reload and retry.")
		return
	}
	settings.UpstreamModelMappingRule = req.Rule
	if req.Ignored != nil {
		settings.UpstreamModelUpdateIgnoredModels = req.Ignored
	}
	plan, err := applyChannelRule(state, settings, normalizeModelNames(req.Upstream), req.Selected, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := state.WriteToChannel(ch); err != nil {
		common.ApiError(c, err)
		return
	}
	var unpriced []string
	for _, name := range plan.Add {
		alias := plan.Aliases[name]
		if !helper.HasModelBillingConfig(alias) {
			unpriced = append(unpriced, alias)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"state": state, "plan": plan, "unpriced": unpriced, "passthrough": mappingPassthrough(ch, settings)}})
}

func applyChannelRule(state *model.ChannelModelState, settings dto.ChannelOtherSettings, upstream, selected []string, restore bool) (service.ChannelModelMappingPlan, error) {
	var empty service.ChannelModelMappingPlan
	// A selection only adds new aliases. Check collisions against the entire
	// upstream snapshot without rebuilding or removing existing rule entries.
	if selected != nil {
		if len(selected) == 0 || len(subtractModelNames(selected, upstream)) != 0 || len(normalizeModelNames(selected)) != len(selected) {
			return empty, errors.New("Invalid parameters")
		}
		plan, err := service.BuildChannelModelMappingPlan(state, upstream, settings)
		if err != nil {
			return empty, err
		}
		plan.Add = intersectModelNames(plan.Add, selected)
		plan.Conflicts = intersectModelNames(plan.Conflicts, selected)
		plan.Ignored = intersectModelNames(plan.Ignored, selected)
		plan.Remove, plan.Targets = nil, nil
		for target := range plan.Aliases {
			if !slices.Contains(plan.Add, target) {
				delete(plan.Aliases, target)
			}
		}
		return plan, service.ApplyChannelModelMappingPlan(state, plan, settings.UpstreamModelMappingRule, plan.Add, nil)
	}
	// Re-applying a rule must not bypass the removal grace period for a missing target.
	available := map[string]bool{}
	for _, name := range upstream {
		available[name] = true
	}
	for alias, e := range state.Managed {
		if e.Source != model.MappingRule || (!restore && !available[e.Target]) {
			continue
		}
		if !state.RemoveManaged(alias) {
			return empty, errors.New("Model mapping is still referenced")
		}
		if restore && !slices.Contains(state.Models, e.Target) {
			state.Models = append(state.Models, e.Target)
		}
	}
	if restore {
		return empty, nil
	}
	plan, err := service.BuildChannelModelMappingPlan(state, upstream, settings)
	if err != nil {
		return empty, err
	}
	rule := settings.UpstreamModelMappingRule
	if !rule.KeepOriginal {
		state.Models = subtractModelNames(state.Models, plan.Add)
	}
	err = service.ApplyChannelModelMappingPlan(state, plan, rule, plan.Add, nil)
	return plan, err
}

// Mapping ownership is never accepted as a client-supplied database field.
// A batch must be tied to a real upstream ID. Discovery is outside the write lock.
func prepareChannelModelEdit(next, old *model.Channel, actions []ModelMappingAction) error {
	settings, err := next.ReadChannelSettings()
	if err != nil {
		return err
	}
	previous, err := old.ReadChannelSettings()
	if err != nil {
		return err
	}
	next.ModelMappingManaged = old.ModelMappingManaged
	if old.Id == 0 {
		model.ResetMappingDetection(&settings)
	} else {
		settings.UpstreamModelMappingPending = previous.UpstreamModelMappingPending
		settings.UpstreamModelMappingMissing = previous.UpstreamModelMappingMissing
		settings.UpstreamModelMappingConflicts = previous.UpstreamModelMappingConflicts
		settings.UpstreamModelUpdateLastDetectedModels = previous.UpstreamModelUpdateLastDetectedModels
		settings.UpstreamModelUpdateLastRemovedModels = previous.UpstreamModelUpdateLastRemovedModels
		settings.UpstreamModelUpdateLastCheckTime = previous.UpstreamModelUpdateLastCheckTime
	}
	if previous.UpstreamModelMappingRule != nil && settings.UpstreamModelMappingRule == nil {
		var fields map[string]any
		if err := common.UnmarshalJsonStr(next.OtherSettings, &fields); err != nil {
			return err
		}
		if _, specified := fields["upstream_model_mapping_rule"]; !specified {
			settings.UpstreamModelMappingRule = previous.UpstreamModelMappingRule
		}
	}
	rule := settings.UpstreamModelMappingRule
	if err := service.ValidateUpstreamModelMappingRule(rule); err != nil {
		return err
	}
	if !settings.UpstreamModelUpdateCheckEnabled || !settings.UpstreamModelUpdateAutoSyncEnabled {
		settings.UpstreamModelUpdateAutoRemoveManaged = false
	}
	if !settings.UpstreamModelUpdateAutoRemoveManaged {
		settings.UpstreamModelMappingMissing = nil
	}
	if len(actions) == 0 && old.ModelMappingManaged == nil && previous.UpstreamModelMappingRule == nil && rule == nil {
		if settings.UpstreamModelMappingPending != nil || strings.Contains(next.OtherSettings, "upstream_model_mapping_") || strings.Contains(next.OtherSettings, "upstream_model_update_auto_remove_managed") {
			next.SetOtherSettings(settings)
		}
		return nil
	}
	state, err := next.ReadModelState()
	if err != nil {
		return err
	}
	original, err := old.ReadModelState()
	if err != nil {
		return err
	}
	sourceChanged := old.Type != next.Type || old.Other != next.Other || old.Key != next.Key ||
		!equalStringPtr(old.BaseURL, next.BaseURL) || !equalStringPtr(old.HeaderOverride, next.HeaderOverride) || !equalStringPtr(old.Setting, next.Setting) ||
		!reflect.DeepEqual(settings.AdvancedCustom, previous.AdvancedCustom) || !slices.Equal(settings.PluginConfig, previous.PluginConfig)
	if sourceChanged || len(actions) > 0 || old.Models != next.Models || old.GetModelMapping() != next.GetModelMapping() ||
		!reflect.DeepEqual(settings.UpstreamModelMappingRule, previous.UpstreamModelMappingRule) || !slices.Equal(settings.UpstreamModelUpdateIgnoredModels, previous.UpstreamModelUpdateIgnoredModels) {
		model.ResetMappingDetection(&settings)
	}
	var upstream []string
	if slices.ContainsFunc(actions, func(a ModelMappingAction) bool {
		return a.Action == "track" || a.Action == "adopt" || a.Action == "apply_rule"
	}) {
		if mappingPassthrough(next, settings) {
			return errors.New("Disable request body passthrough before tracking model mappings")
		}
		upstream, err = fetchChannelUpstreamModelIDs(next)
		if err != nil {
			return err
		}
		if len(upstream) == 0 {
			return errors.New("No upstream models returned")
		}
	}
	var applied, restore bool
	var selected []string
	for _, a := range actions {
		switch a.Action {
		case "apply_rule":
			if rule == nil || !rule.Enabled || applied {
				return errors.New("Invalid model naming rule")
			}
			expected := normalizeModelNames(a.Upstream)
			slices.Sort(expected)
			actual := slices.Clone(upstream)
			slices.Sort(actual)
			if !slices.Equal(expected, actual) {
				return errors.New("Channel changed. Reload and retry.")
			}
			upstream = normalizeModelNames(a.Upstream)
			if a.Selected != nil && !reflect.DeepEqual(previous.UpstreamModelMappingRule, rule) {
				return errors.New("Channel changed. Reload and retry.")
			}
			selected = a.Selected
			applied = true
		case "restore":
			if rule != nil || previous.UpstreamModelMappingRule == nil {
				return errors.New("Invalid model naming rule")
			}
			restore = true
		case "release", "exclude":
			entry, ok := original.Managed[a.Alias]
			if !ok || entry.Target != a.Target {
				return errors.New("Channel changed. Reload and retry.")
			}
			if a.Action == "exclude" {
				// The drawer may already have removed this row from its draft.
				// Restore ownership temporarily so dependency and original-name
				// checks also apply to that form of the request.
				if target, exists := state.Mapping[a.Alias]; exists && target != entry.Target {
					return errors.New("Model mapping conflict")
				}
				state.Mapping[a.Alias] = entry.Target
				state.Managed[a.Alias] = entry
				target, err := model.ResolveChannelModel(original.Mapping, a.Alias)
				if err != nil {
					return err
				}
				if !state.RemoveManaged(a.Alias) {
					return errors.New("Model mapping is still referenced")
				}
				settings.UpstreamModelUpdateIgnoredModels = mergeModelNames(settings.UpstreamModelUpdateIgnoredModels, []string{model.IgnoredModelID(target)})
			}
			delete(state.Managed, a.Alias)
		case "track", "adopt":
			if !service.ValidChannelModelName(a.Alias) || !service.ValidChannelModelName(a.Target) || a.Alias == a.Target || state.Mapping[a.Alias] != a.Target {
				return errors.New("Invalid managed model mappings")
			}
			final, err := model.ResolveChannelModel(state.Mapping, a.Alias)
			if err != nil {
				return err
			}
			if !slices.Contains(upstream, final) {
				return errors.New("Upstream model is unavailable")
			}
			_, alreadyMapped := original.Mapping[a.Alias]
			_, alreadyManaged := original.Managed[a.Alias]
			if alreadyManaged || (a.Action == "track" && alreadyMapped) || (a.Action == "adopt" && original.Mapping[a.Alias] != a.Target) {
				return errors.New("Model mapping conflict")
			}
			state.Managed[a.Alias] = model.ManagedModelMapping{Source: model.MappingBatch, Target: a.Target}
		default:
			return errors.New("Invalid managed model mappings")
		}
	}
	if applied || restore {
		plan, err := applyChannelRule(state, settings, upstream, selected, restore)
		if err != nil {
			return err
		}
		settings.UpstreamModelMappingConflicts = plan.Conflicts
	} else if rule == nil {
		for alias, e := range state.Managed {
			if e.Source == model.MappingRule {
				delete(state.Managed, alias)
			}
		}
	} else if rule.Enabled && !reflect.DeepEqual(previous.UpstreamModelMappingRule, rule) {
		return errors.New("Preview the mapping rule before saving")
	}
	if (applied || restore || len(actions) > 0) && len(state.Models) == 0 {
		return errors.New("No models selected")
	}
	if err := state.WriteToChannel(next); err != nil {
		return err
	}
	next.SetOtherSettings(settings)
	return nil
}
