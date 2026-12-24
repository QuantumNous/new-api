package model

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/reasoning"
	"gorm.io/gorm"
)

const (
	MappingBatch = "batch"
	MappingRule  = "rule"
)

type ManagedModelMapping struct {
	Target       string `json:"target"`
	Source       string `json:"source"`
	OwnsOriginal bool   `json:"owns_original,omitempty"`
}

type ChannelModelState struct {
	Models  []string                       `json:"models"`
	Mapping map[string]string              `json:"mapping"`
	Managed map[string]ManagedModelMapping `json:"managed"`
}

// ReadChannelSettings never repairs a malformed row during preview or sync.
func (ch *Channel) ReadChannelSettings() (dto.ChannelOtherSettings, error) {
	var s dto.ChannelOtherSettings
	if ch.OtherSettings != "" {
		if err := common.UnmarshalJsonStr(ch.OtherSettings, &s); err != nil || strings.TrimSpace(ch.OtherSettings) == "null" {
			return s, errors.New("Invalid channel settings")
		}
	}
	return s, nil
}

func (ch *Channel) ReadModelState() (*ChannelModelState, error) {
	s := &ChannelModelState{Models: ch.GetModels(), Mapping: map[string]string{}, Managed: map[string]ManagedModelMapping{}}
	if raw := strings.TrimSpace(ch.GetModelMapping()); raw != "" {
		if err := common.UnmarshalJsonStr(raw, &s.Mapping); err != nil || s.Mapping == nil {
			return nil, errors.New("Invalid model mapping format")
		}
	}
	if ch.ModelMappingManaged != nil && *ch.ModelMappingManaged != "" {
		if err := common.UnmarshalJsonStr(*ch.ModelMappingManaged, &s.Managed); err != nil || s.Managed == nil {
			return nil, errors.New("Invalid managed model mappings")
		}
		for alias, entry := range s.Managed {
			if entry.Target == "" || alias == "" || (entry.Source != MappingBatch && entry.Source != MappingRule) {
				return nil, errors.New("Invalid managed model mappings")
			}
			if s.Mapping[alias] != entry.Target {
				delete(s.Managed, alias)
			}
		}
	}
	return s, nil
}

func (s *ChannelModelState) WriteToChannel(ch *Channel) error {
	mapping, err := common.Marshal(s.Mapping)
	if err != nil {
		return err
	}
	managed, err := common.Marshal(s.Managed)
	if err != nil {
		return err
	}
	// Use the MySQL TEXT limit on all databases. Never allow silent truncation.
	if len(strings.Join(s.Models, ",")) > 65535 || len(mapping) > 65535 || len(managed) > 65535 {
		return errors.New("Model mapping exceeds storage capacity")
	}
	ch.Models = strings.Join(s.Models, ",")
	ch.ModelMapping = common.GetPointer(string(mapping))
	ch.ModelMappingManaged = nil
	if len(s.Managed) > 0 {
		ch.ModelMappingManaged = common.GetPointer(string(managed))
	}
	return nil
}

// Match the relay's direct-key-first and base-model fallback semantics.
func ResolveChannelModel(mapping map[string]string, alias string) (string, error) {
	seen := map[string]bool{}
	for {
		if seen[alias] {
			return "", errors.New("Model mapping contains a cycle")
		}
		seen[alias] = true
		next := mapping[alias]
		if next == "" {
			next = mapping[reasoning.BaseModelName(alias)]
		}
		if next == "" || next == alias {
			return alias, nil
		}
		alias = next
	}
}

// MappingReferences includes indirect lookups from reasoning modifiers.
func (s *ChannelModelState) MappingReferences() map[string]bool {
	refs := map[string]bool{}
	for _, target := range s.Mapping {
		refs[target] = true
		if s.Mapping[target] == "" {
			refs[reasoning.BaseModelName(target)] = true
		}
	}
	for _, name := range s.Models {
		if base := reasoning.BaseModelName(name); base != name && s.Mapping[name] == "" {
			refs[base] = true
		}
	}
	return refs
}

// RemoveManaged removes only the alias we still own. A raw name may be shared
// by several aliases, so transfer ownership before dropping its last publisher.
func (s *ChannelModelState) RemoveManaged(alias string) bool {
	entry, ok := s.Managed[alias]
	if !ok || entry.Target != s.Mapping[alias] {
		return false
	}
	if s.MappingReferences()[alias] {
		return false
	}
	delete(s.Managed, alias)
	delete(s.Mapping, alias)
	s.Models = slices.DeleteFunc(s.Models, func(v string) bool { return v == alias })
	if entry.OwnsOriginal {
		for other, m := range s.Managed {
			if m.Target == entry.Target {
				m.OwnsOriginal = true
				s.Managed[other] = m
				return true
			}
		}
		if _, mapped := s.Mapping[entry.Target]; !mapped {
			s.Models = slices.DeleteFunc(s.Models, func(v string) bool { return v == entry.Target })
		}
	}
	return true
}

// IgnoredModelID keeps a literal upstream ID distinct from a user-entered pattern.
func IgnoredModelID(name string) string {
	if strings.HasPrefix(name, "regex:") {
		return "regex:^" + regexp.QuoteMeta(name) + "$"
	}
	return name
}

// ChangesManagedMapping also covers list edits that would detach an alias
// without an explicit change to the mapping document.
func (ch *Channel) ChangesManagedMapping(models string, mapping *string) bool {
	if ch.ModelMappingManaged == nil {
		return false
	}
	if mapping != nil && *mapping != ch.GetModelMapping() {
		return true
	}
	if models == "" || models == ch.Models {
		return false
	}
	state, err := ch.ReadModelState()
	if err != nil {
		return true
	}
	kept := make(map[string]bool)
	for name := range strings.SplitSeq(models, ",") {
		kept[name] = true
	}
	for _, name := range state.Models {
		if _, managed := state.Managed[name]; managed && !kept[name] {
			return true
		}
	}
	return false
}

// ReconcileModelList handles explicit edits outside the channel form. Only
// aliases previously published by this channel may be detached by a list edit.
func (ch *Channel) ReconcileModelList(tx *gorm.DB, models string, mapping *string) error {
	settings, err := ch.ReadChannelSettings()
	if err != nil {
		return err
	}
	before, err := ch.ReadModelState()
	if err != nil {
		return err
	}
	if mapping != nil {
		ch.ModelMapping = mapping
	}
	state, err := ch.ReadModelState()
	if err != nil {
		return err
	}
	state.Models = (&Channel{Models: models}).GetModels()
	// Drop all selected links before checking references, so a chain removed
	// in a single edit cannot depend on map iteration order.
	var removed []string
	for _, alias := range before.Models {
		entry, managed := before.Managed[alias]
		if !managed || slices.Contains(state.Models, alias) {
			continue
		}
		if state.Mapping[alias] == entry.Target {
			delete(state.Mapping, alias)
		}
		delete(state.Managed, alias)
		removed = append(removed, alias)
		target, err := ResolveChannelModel(before.Mapping, alias)
		if err != nil {
			return err
		}
		target = IgnoredModelID(target)
		if !slices.Contains(settings.UpstreamModelUpdateIgnoredModels, target) {
			settings.UpstreamModelUpdateIgnoredModels = append(settings.UpstreamModelUpdateIgnoredModels, target)
		}
	}
	refs := state.MappingReferences()
	for _, alias := range removed {
		if refs[alias] && state.Mapping[alias] == "" {
			return errors.New("Model mapping is still referenced")
		}
	}
	ResetMappingDetection(&settings)
	ch.SetOtherSettings(settings)
	if err := state.WriteToChannel(ch); err != nil {
		return err
	}
	return tx.Model(&Channel{}).Where("id = ?", ch.Id).Updates(map[string]any{"models": ch.Models, "model_mapping": ch.ModelMapping, "model_mapping_managed": ch.ModelMappingManaged, "settings": ch.OtherSettings}).Error
}

func ResetMappingDetection(s *dto.ChannelOtherSettings) {
	s.UpstreamModelMappingPending = nil
	s.UpstreamModelMappingMissing = nil
	s.UpstreamModelMappingConflicts = nil
	s.UpstreamModelUpdateLastDetectedModels = nil
	s.UpstreamModelUpdateLastRemovedModels = nil
	s.UpstreamModelUpdateLastCheckTime = 0
}

func sameText(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

// Compare against the snapshot taken before discovery, not a second network
// request inside the transaction. This also protects manual channel edits.
func lockChannelModelState(tx *gorm.DB, before *Channel, checkKey bool) (*Channel, error) {
	var current Channel
	if err := lockForUpdate(tx).First(&current, before.Id).Error; err != nil {
		return nil, err
	}
	credentialsChanged := checkKey && (current.Key != before.Key || current.ChannelInfo.IsMultiKey != before.ChannelInfo.IsMultiKey ||
		!maps.Equal(current.ChannelInfo.MultiKeyStatusList, before.ChannelInfo.MultiKeyStatusList))
	if current.Models != before.Models || !sameText(current.ModelMapping, before.ModelMapping) || !sameText(current.ModelMappingManaged, before.ModelMappingManaged) || current.OtherSettings != before.OtherSettings || current.Type != before.Type || current.Other != before.Other || !sameText(current.Setting, before.Setting) || !sameText(current.BaseURL, before.BaseURL) || !sameText(current.HeaderOverride, before.HeaderOverride) || credentialsChanged || current.Status != before.Status {
		return nil, errors.New("Channel changed. Reload and retry.")
	}
	return &current, nil
}

func (ch *Channel) SaveModelState(tx *gorm.DB) error {
	updates := map[string]any{"models": ch.Models, "model_mapping": ch.ModelMapping, "model_mapping_managed": ch.ModelMappingManaged, "settings": ch.OtherSettings}
	if err := tx.Model(&Channel{}).Where("id = ?", ch.Id).Updates(updates).Error; err != nil {
		return err
	}
	return ch.UpdateAbilities(tx)
}

func CommitChannelModelSync(before, after *Channel, changed bool) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockChannelModelState(tx, before, true)
		if err != nil {
			return err
		}
		if !changed {
			return tx.Model(&Channel{}).Where("id = ?", before.Id).Update("settings", after.OtherSettings).Error
		}
		current.Models, current.ModelMapping, current.ModelMappingManaged, current.OtherSettings = after.Models, after.ModelMapping, after.ModelMappingManaged, after.OtherSettings
		return current.SaveModelState(tx)
	})
	if err == nil && changed {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}
